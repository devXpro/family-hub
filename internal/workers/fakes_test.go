package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
)

// memStore is Store in memory, with the semantics of internal/store's.
type memStore struct {
	mu     sync.Mutex
	recs   map[string]Record
	limits map[string]int // module|kind
}

func newMemStore() *memStore { return &memStore{recs: map[string]Record{}, limits: map[string]int{}} }

func (m *memStore) PutWorker(_ context.Context, r Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recs[r.ID] = r
	return nil
}

func (m *memStore) GetWorker(_ context.Context, id string) (Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recs[id]
	if !ok {
		return Record{}, fmt.Errorf("worker %s: %w", id, core.ErrNotFound)
	}
	return r, nil
}

func (m *memStore) ListWorkers(context.Context) ([]Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Collect(maps.Values(m.recs))
	slices.SortFunc(out, func(a, b Record) int {
		if c := a.StartedAt.Compare(b.StartedAt); c != 0 {
			return c
		}
		if a.ID < b.ID {
			return -1
		}
		return 1
	})
	return out, nil
}

func (m *memStore) MarkWorkerRunning(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recs[id]
	if !ok || r.State != contract.WorkerStarting {
		return false, nil
	}
	r.State = contract.WorkerRunning
	m.recs[id] = r
	return true, nil
}

func (m *memStore) MarkWorkerReleased(_ context.Context, id string, at time.Time, reason string) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recs[id]
	if !ok {
		return Record{}, false, fmt.Errorf("worker %s: %w", id, core.ErrNotFound)
	}
	if r.State == contract.WorkerStopping {
		return Record{}, false, nil
	}
	r.State, r.ReleasedAt, r.Reason = contract.WorkerStopping, &at, reason
	m.recs[id] = r
	return r, true, nil
}

func (m *memStore) DeleteWorker(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.recs, id)
	return nil
}

func (m *memStore) SetWorkerLAN(_ context.Context, id string, lan bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.recs[id]; ok {
		r.Route.LAN = lan
		m.recs[id] = r
	}
	return nil
}

func (m *memStore) SetWorkerHold(_ context.Context, id string, mod core.ModuleID, until *time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recs[id]
	if !ok || r.Module != mod {
		return false, nil
	}
	r.HoldUntil = until
	m.recs[id] = r
	return true, nil
}

func (m *memStore) WorkerLimits(_ context.Context, mod core.ModuleID) (map[string]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]int{}
	for k, v := range m.limits {
		if len(k) > len(mod) && k[:len(mod)+1] == string(mod)+"|" {
			out[k[len(mod)+1:]] = v
		}
	}
	return out, nil
}

func (m *memStore) SetWorkerLimit(_ context.Context, mod core.ModuleID, kind string, limit int, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.limits[string(mod)+"|"+kind] = limit
	return nil
}

func (m *memStore) DeleteWorkerLimits(_ context.Context, mod core.ModuleID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.limits {
		if strings.HasPrefix(k, string(mod)+"|") {
			delete(m.limits, k)
		}
	}
	return nil
}

func (m *memStore) get(id string) (Record, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.recs[id]
	return r, ok
}

func (m *memStore) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.recs)
}

// fakeDeployer runs workers in a map.
type fakeDeployer struct {
	mu        sync.Mutex
	running   map[string]deployapi.WorkerInfo
	requests  []deployapi.WorkerRequest
	deleted   []string
	createErr error
	deleteErr error
	listErr   error
}

func newFakeDeployer() *fakeDeployer {
	return &fakeDeployer{running: map[string]deployapi.WorkerInfo{}}
}

func (d *fakeDeployer) CreateWorker(_ context.Context, req deployapi.WorkerRequest) (deployapi.WorkerStarted, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requests = append(d.requests, req)
	if d.createErr != nil {
		return deployapi.WorkerStarted{}, d.createErr
	}
	d.running[req.ID] = deployapi.WorkerInfo{ID: req.ID, Module: req.Module, Worker: req.Worker, Account: req.Account,
		State: "running"}
	return deployapi.WorkerStarted{IP: "10.231.3.128"}, nil
}

func (d *fakeDeployer) DeleteWorker(_ context.Context, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.deleteErr != nil {
		return d.deleteErr
	}
	d.deleted = append(d.deleted, id)
	delete(d.running, id)
	return nil
}

func (d *fakeDeployer) Workers(context.Context) ([]deployapi.WorkerInfo, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.listErr != nil {
		return nil, d.listErr
	}
	return slices.Collect(maps.Values(d.running)), nil
}

func (d *fakeDeployer) has(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.running[id]
	return ok
}

func (d *fakeDeployer) deletes(id string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, g := range d.deleted {
		if g == id {
			n++
		}
	}
	return n
}

// releaseCall is one release a module got.
type releaseCall struct {
	module     core.ModuleID
	account    core.AccountID
	person     core.PersonID
	id, reason string
}

// fakeReleaser records the releases; onRelease plays the module's part.
type fakeReleaser struct {
	mu        sync.Mutex
	calls     []releaseCall
	err       error
	onRelease func(c releaseCall)
	got       chan releaseCall
}

func (f *fakeReleaser) ReleaseWorker(_ context.Context, m core.ModuleID, a core.AccountID, p core.PersonID, id,
	reason string) error {
	c := releaseCall{module: m, account: a, person: p, id: id, reason: reason}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	on, err, got := f.onRelease, f.err, f.got
	f.mu.Unlock()
	if on != nil {
		on(c)
	}
	if got != nil {
		got <- c
	}
	return err
}

func (f *fakeReleaser) all() []releaseCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// fakeRegistry is core.ModuleRegistry over a few modules; may says who may use what.
type fakeRegistry struct {
	mu   sync.Mutex
	mods map[core.ModuleID]core.Module
	mans map[core.ModuleID]contract.Manifest
	deny map[core.PersonID]bool
}

func (r *fakeRegistry) Get(_ context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.mods[id]
	if !ok {
		return core.Module{}, contract.Manifest{}, fmt.Errorf("module %s: %w", id, core.ErrNotFound)
	}
	return m, r.mans[id], nil
}

func (r *fakeRegistry) List(context.Context) ([]core.Module, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Collect(maps.Values(r.mods)), nil
}

func (r *fakeRegistry) Enabled(context.Context, core.AccountID, core.ModuleID) (bool, error) {
	return true, nil
}

func (r *fakeRegistry) Allowed(_ context.Context, p core.Person, _ core.ModuleID) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.deny[p.ID], nil
}

func (r *fakeRegistry) May(ctx context.Context, p core.Person, m core.ModuleID) (bool, error) {
	return r.Allowed(ctx, p, m)
}

func (r *fakeRegistry) setState(id core.ModuleID, st core.ModuleState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := r.mods[id]
	m.State = st
	r.mods[id] = m
}

func (r *fakeRegistry) setDeny(p core.PersonID, deny bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deny[p] = deny
}

type fakePeople map[core.PersonID]core.Person

func (f fakePeople) Get(_ context.Context, id core.PersonID) (core.Person, error) {
	p, ok := f[id]
	if !ok {
		return core.Person{}, fmt.Errorf("person %s: %w", id, core.ErrNotFound)
	}
	return p, nil
}

func (f fakePeople) ListByAccount(_ context.Context, a core.AccountID) ([]core.Person, error) {
	var out []core.Person
	for _, p := range f {
		if p.AccountID == a {
			out = append(out, p)
		}
	}
	return out, nil
}

type fakeAccounts map[core.AccountID]core.Account

func (f fakeAccounts) Get(_ context.Context, id core.AccountID) (core.Account, error) {
	a, ok := f[id]
	if !ok {
		return core.Account{}, fmt.Errorf("account %s: %w", id, core.ErrNotFound)
	}
	return a, nil
}

// fakeAudit keeps what is appended.
type fakeAudit struct {
	mu      sync.Mutex
	entries []core.AuditEntry
}

func (a *fakeAudit) Append(_ context.Context, e core.AuditEntry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	return nil
}

func (a *fakeAudit) ListByAccount(context.Context, core.AccountID, string, int) ([]core.AuditEntry, error) {
	return nil, nil
}

func (a *fakeAudit) ListSystem(context.Context, string, int) ([]core.AuditEntry, error) {
	return nil, nil
}

// fakeRouter answers a route, or an error.
type fakeRouter struct {
	route Route
	err   error
}

func (f fakeRouter) RouteForWorker(context.Context, core.AccountID, core.ModuleID) (Route, error) {
	return f.route, f.err
}

// fakeSync stands in for the tunnels' Sync: it records, with the deployer's starts so far, which worker routes the
// desired state held.
type fakeSync struct {
	mu    sync.Mutex
	s     *Service
	dep   *fakeDeployer
	syncs []string // "<starts so far>: <worker ids with a tunnel route>"
	err   error
}

func (f *fakeSync) Sync(ctx context.Context) error {
	routes, err := f.s.TunnelRoutes(ctx)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(routes))
	for _, r := range routes {
		ids = append(ids, r.Source.Worker)
	}
	slices.Sort(ids)
	f.dep.mu.Lock()
	starts := len(f.dep.requests)
	f.dep.mu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.syncs = append(f.syncs, fmt.Sprintf("%d: %v", starts, ids))
	return f.err
}

func (f *fakeSync) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.syncs)
}

// fakeSessions lets a set viewer in, with or without a fresh step-up.
type fakeSessions struct {
	mu     sync.Mutex
	viewer *core.Viewer
	stepUp bool
}

func (f *fakeSessions) Viewer(*http.Request) (core.Viewer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.viewer == nil {
		return core.Viewer{}, core.ErrNoSession
	}
	return *f.viewer, nil
}

func (f *fakeSessions) RequireViewer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := f.Viewer(r)
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "no_session"})
			return
		}
		next.ServeHTTP(w, r.WithContext(core.WithViewer(r.Context(), v)))
	})
}

func (f *fakeSessions) RequireStepUp(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		ok := f.stepUp
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "step_up_required"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (f *fakeSessions) SameOrigin(next http.Handler) http.Handler { return next }

// clock is a test's time, moved by hand.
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

// tenv is a Service over the fakes: module "browser" runs with the worker kind "browser" (max 4) and module "notes"
// without workers; account acc_a has the owner per_owner and the member per_member, account acc_b per_other.
type tenv struct {
	t     *testing.T
	s     *Service
	store *memStore
	dep   *fakeDeployer
	rel   *fakeReleaser
	reg   *fakeRegistry
	audit *fakeAudit
	sess  *fakeSessions
	clk   *clock
	ppl   fakePeople
}

func newTenv(t *testing.T, edit ...func(d *Deps)) *tenv {
	t.Helper()
	e := &tenv{t: t, store: newMemStore(), dep: newFakeDeployer(), rel: &fakeReleaser{}, audit: &fakeAudit{},
		sess: &fakeSessions{}, clk: &clock{t: time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)}}
	browser := contract.Manifest{ID: "browser", Workers: map[string]contract.Worker{
		"browser": {Command: []string{"/app/worker"}, Max: 4}}}
	e.reg = &fakeRegistry{
		mods: map[core.ModuleID]core.Module{
			"browser": {ID: "browser", State: core.ModuleRunning}, "notes": {ID: "notes", State: core.ModuleRunning}},
		mans: map[core.ModuleID]contract.Manifest{"browser": browser, "notes": {ID: "notes"}},
		deny: map[core.PersonID]bool{},
	}
	e.ppl = fakePeople{
		"per_owner": {ID: "per_owner", AccountID: "acc_a", Name: "Owner", Role: core.RoleOwner,
			CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		"per_member": {ID: "per_member", AccountID: "acc_a", Name: "Member", Role: core.RoleMember,
			CreatedAt: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)},
		"per_other": {ID: "per_other", AccountID: "acc_b", Name: "Other", Role: core.RoleOwner},
		"per_admin": {ID: "per_admin", AccountID: "acc_c", Name: "Admin", Role: core.RoleOwner, Superadmin: true},
	}
	d := Deps{Store: e.store, People: e.ppl, Accounts: fakeAccounts{"acc_a": {ID: "acc_a", Name: "Family A"},
		"acc_b": {ID: "acc_b", Name: "Family B"}}, Audit: e.audit, Modules: e.reg, Deployer: e.dep, Releaser: e.rel,
		Sessions: e.sess, Now: e.clk.now}
	for _, ed := range edit {
		ed(&d)
	}
	e.s = New(d, Options{})
	t.Cleanup(func() { require.NoError(t, e.s.OnStop(context.Background())) })
	return e
}

func (e *tenv) create(person core.PersonID) Reply {
	e.t.Helper()
	acc := e.ppl[person].AccountID
	return e.s.Create(e.t.Context(), "browser", "", contract.WorkerCreate{Worker: "browser", Account: string(acc),
		Person: string(person)})
}

func (e *tenv) mustCreate(person core.PersonID) contract.WorkerCreated {
	e.t.Helper()
	r := e.create(person)
	require.Equal(e.t, http.StatusCreated, r.Status, "%+v", r)
	c, ok := r.Result.(contract.WorkerCreated)
	require.True(e.t, ok)
	return c
}

// waitReleases waits for n releases to have reached the module (they run in the background).
func (e *tenv) waitReleases(n int) []releaseCall {
	e.t.Helper()
	require.Eventually(e.t, func() bool { return len(e.rel.all()) >= n }, 5*time.Second, 5*time.Millisecond)
	return e.rel.all()
}
