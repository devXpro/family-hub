package notify

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Ids of the fixtures: the forms core.NewID makes.
const (
	accA     core.AccountID = "acc_aaaaaaaaaaaaaaaa"
	accB     core.AccountID = "acc_bbbbbbbbbbbbbbbb"
	alice    core.PersonID  = "per_aliceaaaaaaaaaaa"
	bella    core.PersonID  = "per_bellaaaaaaaaaaaa"
	carlos   core.PersonID  = "per_carlosaaaaaaaaaa"
	dana     core.PersonID  = "per_danaaaaaaaaaaaaa" // of account B
	bob      core.PersonID  = "per_bobaaaaaaaaaaaaa" // of account A: a member the owner picks for a module
	carol    core.PersonID  = "per_carolaaaaaaaaaaa" // of account A: a member the owner leaves out of a module
	hubURL                  = "https://hub.example.com"
	iosApp                  = "com.example.familyhub"
	watchApp                = "com.example.familyhub.watchkitapp"
)

// memStore is Store in memory.
type memStore struct {
	mu       sync.Mutex
	devices  map[string]Device
	switches map[string]Switch
	items    map[string]Item
	failNext error // the next call fails with it
}

func newMemStore() *memStore {
	return &memStore{devices: map[string]Device{}, switches: map[string]Switch{}, items: map[string]Item{}}
}

func (m *memStore) fail() error {
	err := m.failNext
	m.failNext = nil
	return err
}

func cloneItem(it Item) Item {
	it.Targets = slices.Clone(it.Targets)
	if it.Call != nil {
		c := *it.Call
		it.Call = &c
	}
	if it.Result != nil {
		r := *it.Result
		if r.Confirm != nil {
			a := *r.Confirm
			r.Confirm = &a
		}
		it.Result = &r
	}
	if it.Confirm != nil {
		c := *it.Confirm
		it.Confirm = &c
	}
	return it
}

func (m *memStore) PutDevice(_ context.Context, d Device) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail(); err != nil {
		return err
	}
	m.devices[d.ID] = d
	return nil
}

func (m *memStore) AddDevice(_ context.Context, d Device, limit int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail(); err != nil {
		return err
	}
	if _, ok := m.devices[d.ID]; ok {
		return core.ErrConflict
	}
	n := 0
	for _, o := range m.devices {
		if o.Person == d.Person {
			n++
		}
	}
	if n >= limit {
		return ErrTooManyDevices
	}
	m.devices[d.ID] = d
	return nil
}

func (m *memStore) GetDevice(_ context.Context, id string) (Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok {
		return Device{}, core.ErrNotFound
	}
	return d, nil
}

func (m *memStore) ListDevices(_ context.Context, p core.PersonID) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Device
	for _, d := range m.devices {
		if d.Person == p {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *memStore) DeleteDevice(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.devices[id]; !ok {
		return core.ErrNotFound
	}
	delete(m.devices, id)
	return nil
}

func (m *memStore) DeleteDeviceWithVoIPToken(_ context.Context, id, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; !ok || d.VoIPToken != token {
		return core.ErrNotFound
	}
	delete(m.devices, id)
	return nil
}

func (m *memStore) DeleteDeviceWithFCMToken(_ context.Context, id, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; !ok || token == "" || d.FCMToken != token {
		return core.ErrNotFound
	}
	delete(m.devices, id)
	return nil
}

func (m *memStore) BoundDevices(context.Context) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Device
	for _, d := range m.devices {
		if len(d.CredentialID) > 0 {
			out = append(out, Device{ID: d.ID, Account: d.Account, Person: d.Person, CredentialID: d.CredentialID})
		}
	}
	return out, nil
}

func (m *memStore) DevicesWithToken(_ context.Context, token string) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Device
	for _, d := range m.devices {
		if d.VoIPToken == token || d.AlertToken == token {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *memStore) DevicesWithFCMToken(_ context.Context, token string) ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Device
	for _, d := range m.devices {
		if d.FCMToken == token {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *memStore) ClearToken(_ context.Context, id, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; ok {
		if d.VoIPToken == token {
			d.VoIPToken = ""
		}
		if d.AlertToken == token {
			d.AlertToken = ""
		}
		m.devices[id] = d
	}
	return nil
}

func (m *memStore) ClearFCMToken(_ context.Context, id, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; ok && d.FCMToken == token {
		d.FCMToken = ""
		m.devices[id] = d
	}
	return nil
}

func (m *memStore) TouchDevice(_ context.Context, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; ok {
		d.LastUsedAt = at
		m.devices[id] = d
	}
	return nil
}

func (m *memStore) ClearAlertToken(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.devices[id]; ok {
		d.AlertToken = ""
		m.devices[id] = d
	}
	return nil
}

func (m *memStore) ListSwitches(_ context.Context, a core.AccountID, p core.PersonID) ([]Switch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Switch
	for _, s := range m.switches {
		if s.Account == a && s.Person == p {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memStore) PutSwitch(_ context.Context, s Switch) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.switches[string(s.Account)+"|"+string(s.Person)+"|"+string(s.Module)] = s
	return nil
}

func (m *memStore) InsertItem(_ context.Context, it Item) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.fail(); err != nil {
		return err
	}
	for _, o := range m.items {
		if o.ID == it.ID || o.Module == it.Module && o.ItemID == it.ItemID {
			return core.ErrConflict
		}
	}
	m.items[it.ID] = cloneItem(it)
	return nil
}

func (m *memStore) GetItem(_ context.Context, id string) (Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.items[id]
	if !ok {
		return Item{}, core.ErrNotFound
	}
	return cloneItem(it), nil
}

func (m *memStore) UpdateItem(_ context.Context, it Item) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.items[it.ID]
	if !ok || cur.Version != it.Version {
		return core.ErrConflict
	}
	it = cloneItem(it)
	it.Version++
	m.items[it.ID] = it
	return nil
}

func (m *memStore) list(keep func(Item) bool, less func(a, b Item) bool, limit int) []Item {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Item
	for _, it := range m.items {
		if keep(it) {
			out = append(out, cloneItem(it))
		}
	}
	sort.Slice(out, func(i, j int) bool { return less(out[i], out[j]) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (m *memStore) DueModules(_ context.Context, now time.Time) ([]core.ModuleID, error) {
	seen := map[core.ModuleID]bool{}
	var out []core.ModuleID
	for _, it := range m.list(func(it Item) bool { return it.State != StateDone && !it.NextAt.After(now) },
		func(a, b Item) bool { return a.Module < b.Module }, 0) {
		if !seen[it.Module] {
			seen[it.Module] = true
			out = append(out, it.Module)
		}
	}
	return out, nil
}

func (m *memStore) ListDue(_ context.Context, mod core.ModuleID, now time.Time, limit int) ([]Item, error) {
	return m.list(func(it Item) bool { return it.Module == mod && it.State != StateDone && !it.NextAt.After(now) },
		func(a, b Item) bool { return a.NextAt.Before(b.NextAt) }, limit), nil
}

func (m *memStore) ListResultsDue(_ context.Context, mod core.ModuleID, now time.Time, limit int) ([]Item, error) {
	return m.list(func(it Item) bool { return it.Module == mod && it.ResultPending && !it.ResultNextAt.After(now) },
		func(a, b Item) bool { return a.ResultNextAt.Before(b.ResultNextAt) }, limit), nil
}

func (m *memStore) CountOpen(_ context.Context, mod core.ModuleID, limit int) (int, error) {
	return len(m.list(func(it Item) bool { return it.Module == mod && it.State != StateDone },
		func(a, b Item) bool { return a.ID < b.ID }, limit)), nil
}

func (m *memStore) ListOpen(_ context.Context, a core.AccountID, p core.PersonID) ([]Item, error) {
	return m.list(func(it Item) bool { return it.Account == a && it.Person == p && it.State != StateDone },
		func(a, b Item) bool { return a.ID < b.ID }, 0), nil
}

func (m *memStore) PurgeCaps(_ context.Context, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, it := range m.items {
		if it.CapsUntil != nil && it.CapsUntil.Before(now) {
			for i := range it.Targets {
				it.Targets[i].CapHash = nil
			}
			it.CapsUntil = nil
			it.Version++
			m.items[id] = it
		}
	}
	return nil
}

func (m *memStore) DropPerson(_ context.Context, a core.AccountID, p core.PersonID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, d := range m.devices {
		if d.Account == a && d.Person == p {
			delete(m.devices, id)
		}
	}
	for k, s := range m.switches {
		if s.Account == a && s.Person == p {
			delete(m.switches, k)
		}
	}
	return nil
}

func (m *memStore) DropModule(_ context.Context, mod core.ModuleID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, it := range m.items {
		if it.Module == mod {
			delete(m.items, id)
		}
	}
	for k, s := range m.switches {
		if s.Module == mod {
			delete(m.switches, k)
		}
	}
	return nil
}

func (m *memStore) ModuleIDs(context.Context) ([]core.ModuleID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[core.ModuleID]bool{}
	for _, it := range m.items {
		if it.Module != "" {
			seen[it.Module] = true
		}
	}
	for _, s := range m.switches {
		seen[s.Module] = true
	}
	var out []core.ModuleID
	for id := range seen {
		out = append(out, id)
	}
	slices.Sort(out)
	return out, nil
}

func (m *memStore) item(t *testing.T, id string) Item {
	t.Helper()
	it, err := m.GetItem(context.Background(), id)
	require.NoError(t, err)
	return it
}

// byItemID returns the item of module mod with the module's id itemID.
func (m *memStore) byItemID(t *testing.T, mod core.ModuleID, itemID string) Item {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, it := range m.items {
		if it.Module == mod && it.ItemID == itemID {
			return cloneItem(it)
		}
	}
	t.Fatalf("no item %s of %s", itemID, mod)
	return Item{}
}

// fakeRegistry is core.ModuleRegistry.
type fakeRegistry struct {
	mu      sync.Mutex
	modules map[core.ModuleID]core.Module
	enabled map[string]bool              // account|module
	access  map[string]core.ModuleAccess // account|module; absent: the whole family
	failMay error                        // Allowed and May fail with it
}

// leaveOut opens module m of account A to the owner and the people named only (nil: the whole family again).
func (r *fakeRegistry) leaveOut(m core.ModuleID, people []core.PersonID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := string(accA) + "|" + string(m)
	if people == nil {
		delete(r.access, key)
		return
	}
	r.access[key] = core.ModuleAccess{Selected: true, People: people}
}

func (r *fakeRegistry) put(m core.Module, man contract.Manifest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, _ := json.Marshal(man)
	m.Manifest = b
	r.modules[m.ID] = m
}

func (r *fakeRegistry) remove(id core.ModuleID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.modules, id)
}

func (r *fakeRegistry) enable(a core.AccountID, m core.ModuleID, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.enabled[string(a)+"|"+string(m)] = on
}

func (r *fakeRegistry) Get(_ context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.modules[id]
	if !ok {
		return core.Module{}, contract.Manifest{}, core.ErrNotFound
	}
	var man contract.Manifest
	_ = json.Unmarshal(m.Manifest, &man)
	return m, man, nil
}

func (r *fakeRegistry) List(context.Context) ([]core.Module, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []core.Module
	for _, m := range r.modules {
		out = append(out, m)
	}
	return out, nil
}

func (r *fakeRegistry) Enabled(_ context.Context, a core.AccountID, m core.ModuleID) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.modules[m]
	return ok && r.enabled[string(a)+"|"+string(m)], nil
}

// Allowed is the hub's rule (modules.AllowedBy) over the fake's access lists.
func (r *fakeRegistry) Allowed(_ context.Context, p core.Person, m core.ModuleID) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failMay != nil {
		return false, r.failMay
	}
	key := string(p.AccountID) + "|" + string(m)
	return modules.AllowedBy(core.AccountModule{AccountID: p.AccountID, ModuleID: m, Access: r.access[key]}, p), nil
}

// May is Enabled for p's account and Allowed for p.
func (r *fakeRegistry) May(ctx context.Context, p core.Person, m core.ModuleID) (bool, error) {
	on, err := r.Enabled(ctx, p.AccountID, m)
	if err != nil || !on {
		return false, err
	}
	return r.Allowed(ctx, p, m)
}

// fakeHub is the hub's store with people and passkeys only.
type fakeHub struct {
	core.Store
	mu       sync.Mutex
	people   map[core.PersonID]core.Person
	passkeys map[string]core.Passkey // by credential id
	audit    []core.AuditEntry
}

func (h *fakeHub) People() core.PersonStore    { return fakePeople{h: h} }
func (h *fakeHub) Passkeys() core.PasskeyStore { return fakePasskeys{h: h} }
func (h *fakeHub) Audit() core.AuditStore      { return fakeAudit{h: h} }

func (h *fakeHub) audited() []core.AuditEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.audit)
}

type fakeAudit struct {
	core.AuditStore
	h *fakeHub
}

func (a fakeAudit) Append(_ context.Context, e core.AuditEntry) error {
	a.h.mu.Lock()
	defer a.h.mu.Unlock()
	a.h.audit = append(a.h.audit, e)
	return nil
}

type fakePeople struct {
	core.PersonStore
	h *fakeHub
}

func (p fakePeople) Get(_ context.Context, id core.PersonID) (core.Person, error) {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	v, ok := p.h.people[id]
	if !ok {
		return core.Person{}, core.ErrNotFound
	}
	return v, nil
}

type fakePasskeys struct {
	core.PasskeyStore
	h *fakeHub
}

func (p fakePasskeys) GetByCredentialID(_ context.Context, id []byte) (core.Passkey, error) {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	v, ok := p.h.passkeys[string(id)]
	if !ok {
		return core.Passkey{}, core.ErrNotFound
	}
	return v, nil
}

// fakeModules is ModuleClient: a module's outbox and the results it got.
type fakeModules struct {
	mu        sync.Mutex
	outbox    map[core.ModuleID][]contract.OutboxItem
	outboxErr error
	polls     int
	acks      map[core.ModuleID][][]string
	results   []sentResult
	resultErr error
	ackErr    error         // OutboxAck fails with it
	slow      core.ModuleID // NotifyResult of this module never answers
	inFlight  int
	maxFlight int
}

type sentResult struct {
	Module  core.ModuleID
	Account core.AccountID
	Person  core.PersonID
	Result  contract.NotifyResult
}

func (f *fakeModules) Outbox(ctx context.Context, m core.ModuleID, _ int) (contract.Outbox, error) {
	f.mu.Lock()
	f.polls++
	f.inFlight++
	f.maxFlight = max(f.maxFlight, f.inFlight)
	items, err := slices.Clone(f.outbox[m]), f.outboxErr
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inFlight--
		f.mu.Unlock()
	}()
	if err != nil {
		return contract.Outbox{}, err
	}
	if len(items) == 0 {
		select { // a module that waits for an item
		case <-ctx.Done():
			return contract.Outbox{}, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return contract.Outbox{Items: items}, nil
}

func (f *fakeModules) OutboxAck(_ context.Context, m core.ModuleID, ids []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ackErr != nil {
		return f.ackErr
	}
	f.acks[m] = append(f.acks[m], ids)
	f.outbox[m] = slices.DeleteFunc(f.outbox[m], func(it contract.OutboxItem) bool { return slices.Contains(ids, it.ID) })
	return nil
}

func (f *fakeModules) NotifyResult(ctx context.Context, m core.ModuleID, a core.AccountID, p core.PersonID,
	r contract.NotifyResult) error {
	if m == f.slow {
		<-ctx.Done() // a module that never answers in time
		return ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.resultErr != nil {
		return f.resultErr
	}
	f.results = append(f.results, sentResult{Module: m, Account: a, Person: p, Result: r})
	return nil
}

func (f *fakeModules) gotResults() []sentResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.results)
}

// fakeRelay is Relay: it records every push and answers per token (default 200).
type fakeRelay struct {
	mu      sync.Mutex
	sent    []pushrelay.SendRequest
	answers map[string][]relayAnswer // by token: answered in order, the last one again
	// info and infoErr answer Info.
	info      pushrelay.Info
	infoErr   error
	infoReads int
}

type relayAnswer struct {
	ans pushrelay.Answer
	err error
}

// relayRefusal is the relay client's refusal of code, with Retry-After wait.
func relayRefusal(code string, wait time.Duration) error {
	status := map[string]int{pushrelay.RefusedRateLimited: 429, pushrelay.RefusedKey: 502,
		pushrelay.RefusedUnreachable: 502, pushrelay.RefusedUnauthorized: 401, pushrelay.RefusedTopic: 403}[code]
	return &pushrelay.RefusalError{Status: status, Refusal: pushrelay.Refusal{Error: code}, RetryAfter: wait}
}

func (f *fakeRelay) answer(token string, a ...relayAnswer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[token] = a
}

func (f *fakeRelay) Send(_ context.Context, req pushrelay.SendRequest) (pushrelay.Answer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, req)
	a := f.answers[req.Token]
	if len(a) == 0 {
		return pushrelay.Answer{Status: 200, APNsID: "apns"}, nil
	}
	next := a[0]
	if len(a) > 1 {
		f.answers[req.Token] = a[1:]
	}
	return next.ans, next.err
}

func (f *fakeRelay) Info(context.Context) (pushrelay.Info, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.infoReads++
	return f.info, f.infoErr
}

func (f *fakeRelay) pushes() []pushrelay.SendRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sent)
}

// clock is a settable clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// env is a Service over the fakes, with module "notes" (alert and call) on for account A, and people Alice (the
// owner), Bella, Carlos, Bob and Carol in A and Dana in B.
type env struct {
	t       *testing.T
	clk     *clock
	st      *memStore
	reg     *fakeRegistry
	hub     *fakeHub
	mods    *fakeModules
	relay   *fakeRelay
	svc     *Service
	logs    *observer.ObservedLogs
	cred    []byte // what the credential hook gives
	engine  *gin.Engine
	devKeys map[string][]byte // the seal key of each device the env registered
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, "https://push.example.com")
}

func newEnvWith(t *testing.T, relay string) *env {
	t.Helper()
	cfg, err := ParseConfig(relay, "ios:"+iosApp+",watchos:"+watchApp)
	require.NoError(t, err)
	e := &env{t: t, clk: &clock{t: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}, st: newMemStore(),
		reg: &fakeRegistry{modules: map[core.ModuleID]core.Module{}, enabled: map[string]bool{},
			access: map[string]core.ModuleAccess{}},
		hub:   &fakeHub{people: map[core.PersonID]core.Person{}, passkeys: map[string]core.Passkey{}},
		mods:  &fakeModules{outbox: map[core.ModuleID][]contract.OutboxItem{}, acks: map[core.ModuleID][][]string{}},
		relay: &fakeRelay{answers: map[string][]relayAnswer{}}, devKeys: map[string][]byte{}}
	e.reg.put(core.Module{ID: "notes", Name: "Hello notes", State: core.ModuleRunning},
		contract.Manifest{ID: "notes", Name: "Hello notes", Notify: []string{contract.NotifyAlert, contract.NotifyCall}})
	e.reg.enable(accA, "notes", true)
	for _, p := range []core.Person{
		{ID: alice, AccountID: accA, Name: "Alice", Role: core.RoleOwner}, {ID: bella, AccountID: accA, Name: "Bella"},
		{ID: carlos, AccountID: accA, Name: "Carlos"}, {ID: dana, AccountID: accB, Name: "Dana"},
		{ID: bob, AccountID: accA, Name: "Bob"}, {ID: carol, AccountID: accA, Name: "Carol"},
	} {
		e.hub.people[p.ID] = p
	}
	zc, logs := observer.New(zap.DebugLevel)
	e.logs = logs
	e.svc = New(Deps{Config: cfg, Site: gk.Site{PublicURL: hubURL, ClientIP: gk.ClientIPRemote}, Store: e.st,
		Hub: e.hub, Registry: e.reg, Modules: e.mods, Relay: e.relay,
		Key:      RelayKey{Private: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, 32)), Cap: bytes.Repeat([]byte{4}, 32)},
		Sessions: fakeSessions{hub: e.hub}, Credential: func(core.Viewer) []byte { return e.cred }, Log: zap.New(zc)},
		Options{Now: e.clk.now})
	gin.SetMode(gin.TestMode)
	e.engine = gin.New()
	e.svc.RegisterRoutes(e.engine)
	return e
}

var ctx = context.Background()

// item is a valid outbox item of kind for person p of account A, made now.
func (e *env) item(id, kind string, p core.PersonID) contract.OutboxItem {
	return contract.OutboxItem{ID: id, Account: string(accA), Person: string(p), Kind: kind, Title: "Pills",
		Body: "Take the pills.", CreatedAt: e.clk.now().Format(time.RFC3339)}
}

// take stores items of module notes as the outbox loop does and returns their notification ids.
func (e *env) take(items ...contract.OutboxItem) []string {
	e.t.Helper()
	ids, err := e.svc.Take(ctx, "notes", items)
	require.NoError(e.t, err)
	require.Len(e.t, ids, len(items))
	var out []string
	for _, oi := range items {
		out = append(out, e.st.byItemID(e.t, "notes", oi.ID).ID)
	}
	return out
}

// deliver runs one round of the item.
func (e *env) deliver(id string) Item {
	e.t.Helper()
	require.NoError(e.t, e.svc.Deliver(ctx, id))
	return e.st.item(e.t, id)
}

// device stores a device of person p (iPhone with both tokens, or a watch with a VoIP token).
func (e *env) device(id string, p core.PersonID, watch bool) Device {
	e.t.Helper()
	person := e.hub.people[p]
	key := bytes.Repeat([]byte{byte(len(e.devKeys) + 1)}, 32) //nolint:gosec // G115: a handful of devices
	d := Device{ID: id, Account: person.AccountID, Person: p, Platform: PlatformIOS, Bundle: iosApp,
		Env: pushrelay.EnvProduction, VoIPToken: tokenHex(id, "v"), AlertToken: tokenHex(id, "a"), SealKey: key,
		Name: DeviceIPhone, Ring: true, CreatedAt: e.clk.now()}
	if watch {
		d.Platform, d.Bundle, d.AlertToken, d.Name = PlatformWatchOS, watchApp, "", DeviceWatch
	}
	require.NoError(e.t, e.st.PutDevice(ctx, d))
	e.devKeys[id] = key
	return d
}

// alertWatch stores a watch of person p that has its own alert token too.
func (e *env) alertWatch(id string, p core.PersonID) Device {
	e.t.Helper()
	d := e.device(id, p, true)
	d.AlertToken = tokenHex(id, "a")
	require.NoError(e.t, e.st.PutDevice(ctx, d))
	return d
}

// tokenHex is a made-up 32-byte token of a device.
func tokenHex(device, kind string) string {
	return fmt.Sprintf("%x", []byte(strings.Repeat(kind+device, 4)[:32]))
}

// open opens the sealed payload of a push to the device it names.
func (e *env) open(req pushrelay.SendRequest) (Plain, map[string]any) {
	e.t.Helper()
	var outer map[string]any
	require.NoError(e.t, json.Unmarshal(req.Payload, &outer))
	dev, _ := outer["r"].(string)
	s, _ := outer["s"].(string)
	d, err := e.st.GetDevice(ctx, dev)
	bundle := d.Bundle
	if err != nil { // dropped meanwhile: the bundle from the topic
		bundle = strings.TrimSuffix(req.Topic, voipSuffix)
	}
	padded, err := Open(e.devKeys[dev], AAD(bundle, dev), s)
	require.NoError(e.t, err)
	require.Zero(e.t, len(padded)%PadBlock)
	var p Plain
	require.NoError(e.t, json.Unmarshal(Unpad(padded), &p))
	return p, outer
}

// fakeSessions is core.Sessions: the person of X-Test-Person with the session kind of X-Test-Kind, and the role hub
// knows for them (when it is set).
type fakeSessions struct{ hub *fakeHub }

func (f fakeSessions) Viewer(r *http.Request) (core.Viewer, error) {
	p := core.PersonID(r.Header.Get("X-Test-Person"))
	acc := r.Header.Get("X-Test-Account")
	if p == "" {
		return core.Viewer{}, core.ErrNoSession
	}
	var role core.Role
	if f.hub != nil {
		f.hub.mu.Lock()
		role = f.hub.people[p].Role
		f.hub.mu.Unlock()
	}
	stepUp, _ := time.Parse(time.RFC3339, r.Header.Get("X-Test-Step-Up")) // until when the session has a step-up
	return core.Viewer{Person: core.Person{ID: p, AccountID: core.AccountID(acc), Role: role},
		Account: core.Account{ID: core.AccountID(acc)},
		Session: core.Session{Kind: gk.SessionKind(r.Header.Get("X-Test-Kind")), StepUpUntil: stepUp}}, nil
}

func (f fakeSessions) RequireViewer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := f.Viewer(r)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"no_session"}`))
			return
		}
		next.ServeHTTP(w, r.WithContext(core.WithViewer(r.Context(), v)))
	})
}

func (f fakeSessions) RequireStepUp(next http.Handler) http.Handler { return next }
func (f fakeSessions) SameOrigin(next http.Handler) http.Handler    { return next }

var errBoom = errors.New("boom")

// b64 is standard base64.
func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
