package tunnels

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/notify"
)

// MemStore is Store in memory, with the semantics of internal/store's (targeted writes, no record made by an
// incident). The tests of this package and of tunnels_test use it.
type MemStore struct {
	mu   sync.Mutex
	recs map[string]Record
	gen  int64
	Fail error // every call fails with it while set
}

// NewMemStore returns an empty MemStore.
func NewMemStore() *MemStore { return &MemStore{recs: map[string]Record{}} }

var _ Store = (*MemStore)(nil)

func cloneRecord(r Record) Record {
	if r.Profile != nil {
		p := *r.Profile
		r.Profile = &p
	}
	if r.Facts != nil {
		f := *r.Facts
		f.Warnings = slices.Clone(f.Warnings)
		r.Facts = &f
	}
	r.Modules = maps.Clone(r.Modules)
	if r.Modules == nil {
		r.Modules = map[core.ModuleID]ModuleRow{}
	}
	r.Events = slices.Clone(r.Events)
	if r.Incident != nil {
		inc := *r.Incident
		if inc.RecoveredAt != nil {
			t := *inc.RecoveredAt
			inc.RecoveredAt = &t
		}
		r.Incident = &inc
	}
	if r.Check != nil {
		c := *r.Check
		r.Check = &c
	}
	return r
}

// MarkUnreadable makes the stored profile of key one this hub cannot open.
func (m *MemStore) MarkUnreadable(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.recs[key]
	r.Profile, r.Unreadable = nil, true
	m.recs[key] = r
}

func (m *MemStore) Tunnel(_ context.Context, key string) (Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return Record{}, m.Fail
	}
	r, ok := m.recs[key]
	if !ok {
		return Record{}, core.ErrNotFound
	}
	return cloneRecord(r), nil
}

func (m *MemStore) Tunnels(context.Context) ([]Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return nil, m.Fail
	}
	var out []Record
	for _, r := range m.recs {
		out = append(out, cloneRecord(r))
	}
	slices.SortFunc(out, func(a, b Record) int { return cmp.Compare(a.Key, b.Key) })
	return out, nil
}

// edit changes the record of key, making it when create and there is none.
func (m *MemStore) edit(key string, a core.AccountID, create bool, ch Change, fn func(*Record)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return m.Fail
	}
	r, ok := m.recs[key]
	if !ok {
		if !create {
			return nil
		}
		r = Record{Key: key, Account: a, Modules: map[core.ModuleID]ModuleRow{}}
	}
	fn(&r)
	r.UpdatedAt, r.UpdatedBy = ch.At, ch.By
	m.recs[key] = r
	return nil
}

func pushEvent(r *Record, ev Event) {
	r.Events = append(r.Events, ev)
	if len(r.Events) > MaxEvents {
		r.Events = r.Events[len(r.Events)-MaxEvents:]
	}
}

func (m *MemStore) SetProfile(_ context.Context, key string, a core.AccountID, p Profile, f Facts, ch Change) error {
	return m.edit(key, a, true, ch, func(r *Record) {
		r.Profile, r.Facts, r.Unreadable, r.ProfileAt, r.Incident, r.Check = &p, &f, false, ch.At, nil, nil
		pushEvent(r, Event{Kind: EventProfile, At: ch.At})
	})
}

func (m *MemStore) SetCheck(_ context.Context, key string, c Check) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return m.Fail
	}
	r, ok := m.recs[key]
	if !ok {
		return core.ErrNotFound
	}
	r.Check = &c
	m.recs[key] = r
	return nil
}

func (m *MemStore) SetSwitches(_ context.Context, key string, a core.AccountID, killSwitch, lan bool,
	ch Change) error {
	return m.edit(key, a, true, ch, func(r *Record) { r.KillSwitch, r.LAN = killSwitch, lan })
}

func (m *MemStore) SetModule(_ context.Context, key string, a core.AccountID, row ModuleRow, ch Change) error {
	return m.edit(key, a, !row.empty(), ch, func(r *Record) {
		if row.empty() {
			delete(r.Modules, row.ID)
			return
		}
		r.Modules[row.ID] = row
	})
}

func (m *MemStore) SetIncident(_ context.Context, key string, inc *Incident, alerts *AlertCount, ev *Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return m.Fail
	}
	r, ok := m.recs[key]
	if !ok {
		return core.ErrNotFound
	}
	if inc == nil {
		r.Incident = nil
	} else {
		c := *inc
		r.Incident = &c
	}
	if alerts != nil {
		r.Alerts = *alerts
	}
	if ev != nil {
		pushEvent(&r, *ev)
	}
	m.recs[key] = r
	return nil
}

func (m *MemStore) DeleteTunnel(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.recs, key)
	return m.Fail
}

func (m *MemStore) DeleteModule(_ context.Context, id core.ModuleID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, r := range m.recs {
		delete(r.Modules, id)
		m.recs[k] = r
	}
	return m.Fail
}

func (m *MemStore) NextGeneration(_ context.Context, after int64) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Fail != nil {
		return 0, m.Fail
	}
	m.gen = max(m.gen, after) + 1
	return m.gen, nil
}

// FakeDeployer is Deployer with the deployer's rules (internal/deployer/runtime): it keeps the last state it took,
// refuses (409) a generation older than that or another state under the same one, reports the generation it keeps in
// generation and the one it applied in applied_generation (Apply), and answers the checks it is given.
type FakeDeployer struct {
	mu       sync.Mutex
	puts     []deployclient.TunnelState
	kept     *deployclient.TunnelState
	status   deployclient.TunnelsStatus
	check    deployclient.TunnelCheck
	checks   []string
	refuseID string // Refuse
	refuseAs string
	refusals int
	PutErr   error
	ReadErr  error
	CheckErr error
}

// NewFakeDeployer returns a deployer that can run tunnels and has applied nothing.
func NewFakeDeployer() *FakeDeployer {
	var zero int64
	return &FakeDeployer{status: deployclient.TunnelsStatus{Available: true, AppliedGeneration: &zero}}
}

func (f *FakeDeployer) PutTunnels(_ context.Context, st deployclient.TunnelState) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.PutErr != nil {
		return 0, f.PutErr
	}
	if f.refuseAs != "" && (f.refuseID == "" || slices.ContainsFunc(st.Tunnels, func(t deployclient.TunnelSpec) bool { return t.ID == f.refuseID })) {
		f.refusals++
		return 0, &deployclient.Error{Status: http.StatusBadRequest, Code: "invalid", Message: f.refuseAs}
	}
	if k := f.kept; k != nil && (st.Generation < k.Generation || st.Generation == k.Generation && !sameState(st, *k)) {
		return 0, &deployclient.Error{Status: http.StatusConflict, Code: "conflict",
			Message: "the generation is older than the deployer's, or another state already"}
	}
	f.puts = append(f.puts, st)
	f.kept = &st
	f.status.Generation = st.Generation
	return st.Generation, nil
}

func sameState(a, b deployclient.TunnelState) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

// Forget makes the deployer lose its state, as a fresh data directory would.
func (f *FakeDeployer) Forget() {
	f.mu.Lock()
	defer f.mu.Unlock()
	var zero int64
	f.kept, f.status.Generation, f.status.AppliedGeneration = nil, 0, &zero
}

// Keep makes the deployer keep generation gen, of a state the hub never sent (its counter went back).
func (f *FakeDeployer) Keep(gen int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kept = &deployclient.TunnelState{Generation: gen}
	f.status.Generation = gen
}

func (f *FakeDeployer) Tunnels(context.Context) (deployclient.TunnelsStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ReadErr != nil {
		return deployclient.TunnelsStatus{}, f.ReadErr
	}
	st := f.status
	st.Tunnels, st.Routes = slices.Clone(st.Tunnels), slices.Clone(st.Routes)
	return st, nil
}

func (f *FakeDeployer) CheckTunnel(_ context.Context, id string) (deployclient.TunnelCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks = append(f.checks, id)
	return f.check, f.CheckErr
}

// Puts returns the states the deployer was sent, in order.
func (f *FakeDeployer) Puts() []deployclient.TunnelState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.puts)
}

// Last is the last state the deployer was sent.
func (f *FakeDeployer) Last() deployclient.TunnelState {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.puts) == 0 {
		return deployclient.TunnelState{}
	}
	return f.puts[len(f.puts)-1]
}

// Apply makes the deployer report the state it keeps applied, with every tunnel up and every route in its tunnel.
func (f *FakeDeployer) Apply(at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := deployclient.TunnelsStatus{Available: true}
	if last := f.kept; last != nil {
		applied := last.Generation
		st.Generation, st.AppliedGeneration = last.Generation, &applied
		for _, t := range last.Tunnels {
			st.Tunnels = append(st.Tunnels, deployclient.TunnelStatus{ID: t.ID, Interface: "fhwg-1",
				State: deployclient.TunnelUp, LatestHandshake: deployclient.NullTime{Time: at}})
		}
		for _, r := range last.Routes {
			st.Routes = append(st.Routes, deployclient.RouteStatus{Source: r.Source, Tunnel: r.Tunnel,
				State: deployclient.RouteTunnel, Since: deployclient.NullTime{Time: at}})
		}
	}
	f.status = st
}

// SetStatus sets what the status answers.
func (f *FakeDeployer) SetStatus(st deployclient.TunnelsStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = st
}

// Status is what the status answers now.
func (f *FakeDeployer) Status() deployclient.TunnelsStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

// SetCheck sets what an exit check answers.
func (f *FakeDeployer) SetCheck(c deployclient.TunnelCheck, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.check, f.CheckErr = c, err
}

// Checks are the tunnels checked, in order.
func (f *FakeDeployer) Checks() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.checks)
}

// FakeNotifier is FamilyNotifier: it keeps the alerts, or fails with Err. During, when set, runs at the start of each
// send.
type FakeNotifier struct {
	mu     sync.Mutex
	alerts []notify.HubAlert
	Err    error
	During func()
}

func (f *FakeNotifier) SendHubAlert(_ context.Context, a notify.HubAlert) error {
	if f.During != nil {
		f.During()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	f.alerts = append(f.alerts, a)
	return nil
}

// Alerts returns the alerts sent.
func (f *FakeNotifier) Alerts() []notify.HubAlert {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.alerts)
}

// FakeAdmin is AdminNotifier: it keeps the texts (and whether they were quiet), or fails with Err. During, when set,
// runs at the start of each send.
type FakeAdmin struct {
	mu     sync.Mutex
	texts  []string
	quiet  []bool
	Err    error
	During func()
}

func (f *FakeAdmin) Send(_ context.Context, text string, quiet bool) error {
	if f.During != nil {
		f.During()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	f.texts, f.quiet = append(f.texts, text), append(f.quiet, quiet)
	return nil
}

// Texts returns the messages sent and whether each was quiet.
func (f *FakeAdmin) Texts() ([]string, []bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.texts), slices.Clone(f.quiet)
}

// Refuse makes the deployer answer 400 with message msg to every state that holds tunnel id ("": to every state), as
// its State.Validate does; msg "" stops it.
func (f *FakeDeployer) Refuse(id, msg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuseID, f.refuseAs = id, msg
}

// Refusals counts the states the deployer refused (Refuse).
func (f *FakeDeployer) Refusals() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refusals
}
