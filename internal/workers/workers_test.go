package workers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/tunnels"
	"github.com/devXpro/family-hub/pkg/contract"
)

// A create starts the worker at the deployer and answers its id and token; the hub keeps only the token's hash,
// and the deployer gets the account's hash, never the account id.
func TestCreate(t *testing.T) {
	e := newTenv(t)
	c := e.mustCreate("per_member")
	assert.Regexp(t, `^w-[0-9a-f]{16}$`, c.ID)
	assert.Len(t, c.Token, 43, "32 bytes in base64url")
	assert.Equal(t, e.clk.now(), c.StartedAt)

	require.Len(t, e.dep.requests, 1)
	req := e.dep.requests[0]
	assert.Equal(t, deployapi.WorkerRequest{Module: "browser", Worker: "browser", ID: c.ID, Account: AccountHash("acc_a"),
		Token: c.Token}, req, "direct: no route")
	assert.Regexp(t, `^[0-9a-f]{16}$`, req.Account)
	assert.NotContains(t, req.Account, "acc_a")

	rec, ok := e.store.get(c.ID)
	require.True(t, ok)
	sum := sha256.Sum256([]byte(c.Token))
	assert.Equal(t, sum[:], rec.TokenHash)
	assert.Equal(t, contract.WorkerRunning, rec.State)
	assert.Equal(t, core.AccountID("acc_a"), rec.Account)
	assert.Equal(t, core.PersonID("per_member"), rec.Person)
	stored, err := json.Marshal(rec)
	require.NoError(t, err)
	assert.NotContains(t, string(stored), c.Token, "the token itself is never kept")
}

func TestCreateRefuses(t *testing.T) {
	e := newTenv(t)
	ctx := t.Context()
	ask := func(m core.ModuleID, a, p, w string) Reply {
		return e.s.Create(ctx, m, "", contract.WorkerCreate{Worker: w, Account: a, Person: p})
	}
	for name, tc := range map[string]struct {
		r      Reply
		status int
		code   string
	}{
		"unknown worker":            {ask("browser", "acc_a", "per_member", "camera"), 400, "unknown_worker"},
		"a module without workers":  {ask("notes", "acc_a", "per_member", "browser"), 400, "unknown_worker"},
		"no account":                {ask("browser", "", "per_member", "browser"), 400, "invalid"},
		"a person id of no shape":   {ask("browser", "acc_a", "../x", "browser"), 400, "invalid"},
		"the person of another one": {ask("browser", "acc_a", "per_other", "browser"), 403, "no_access"},
		"a person who is not":       {ask("browser", "acc_a", "per_nobody", "browser"), 403, "no_access"},
		"an unknown module":         {ask("absent", "acc_a", "per_member", "browser"), 503, "unavailable"},
	} {
		assert.Equal(t, tc.status, tc.r.Status, name)
		assert.Equal(t, tc.code, tc.r.Error, name)
	}
	// The person may not use the module (switched off for the family, or left out by the owner).
	e.reg.setDeny("per_member", true)
	assert.Equal(t, http.StatusForbidden, e.create("per_member").Status)
	e.reg.setDeny("per_member", false)
	// A disabled person.
	off := time.Now()
	p := e.ppl["per_member"]
	p.DisabledAt = &off
	e.ppl["per_member"] = p
	assert.Equal(t, http.StatusForbidden, e.create("per_member").Status)
	p.DisabledAt = nil
	e.ppl["per_member"] = p
	// The module does not run.
	e.reg.setState("browser", core.ModuleStopped)
	r := e.create("per_member")
	assert.Equal(t, http.StatusServiceUnavailable, r.Status)
	assert.Equal(t, contract.WorkerUnavailable{Reason: "the module is stopped"}, r.Result)
	e.reg.setState("browser", core.ModuleRunning)
	assert.Empty(t, e.dep.requests, "nothing reached the deployer")
	assert.Equal(t, 0, e.store.count())
}

// The cap: min(max, 2) by default, the superadmin's limit (never above max) once set, per kind; 429 busy says how
// many run at what limit. A worker that goes frees its place.
func TestCap(t *testing.T) {
	e := newTenv(t)
	ctx := t.Context()
	first := e.mustCreate("per_owner")
	e.mustCreate("per_member")
	r := e.create("per_other")
	assert.Equal(t, Reply{Status: http.StatusTooManyRequests, Error: "busy",
		Result: contract.WorkerBusy{Running: 2, Limit: 2}}, r)
	assert.Equal(t, http.StatusNoContent, e.s.Delete(ctx, "browser", contract.WorkerDelete{ID: first.ID}).Status)
	e.mustCreate("per_other")

	require.NoError(t, e.store.SetWorkerLimit(ctx, "browser", "browser", 3, e.clk.now()))
	e.mustCreate("per_owner")
	assert.Equal(t, http.StatusTooManyRequests, e.create("per_owner").Status)
	require.NoError(t, e.store.SetWorkerLimit(ctx, "browser", "browser", 9, e.clk.now()))
	e.mustCreate("per_owner")
	r = e.create("per_owner")
	assert.Equal(t, contract.WorkerBusy{Running: 4, Limit: 4}, r.Result, "never above the manifest's max")

	// Many at once never pass the limit.
	e2 := newTenv(t)
	results := make(chan int, 10)
	for range 10 {
		go func() { results <- e2.create("per_owner").Status }()
	}
	created := 0
	for range 10 {
		if <-results == http.StatusCreated {
			created++
		}
	}
	assert.Equal(t, 2, created)
}

// A module hears a fixed text for each refusal of the deployer, by its message, never the deployer's words.
func TestDeployerReason(t *testing.T) {
	refused := func(msg string) error {
		return &deployclient.Error{Status: http.StatusConflict, Code: "conflict", Message: msg}
	}
	for _, c := range []struct{ msg, want string }{
		{"conflict: worker:w-0123456789abcdef does not start: its route's kill switch is on and the tunnel daemon " +
			"did not report its rules in place within 30s",
			"the worker's tunnel is not in place, and its kill switch keeps it from going without"},
		{"conflict: worker w-0123456789abcdef does not start while the tunnels' record cannot be read (open " +
			"/stack/data/deployer/tunnels.json: permission denied)", "the server's tunnels cannot be read"},
		{"conflict: worker w-0123456789abcdef is to go through the tunnel f-0011223344556677, and this deployer " +
			"runs no tunnels", "the worker's tunnel is not on the server yet"},
		{"conflict: the tunnel daemon did not drop the route of an earlier worker on 10.231.1.128/32 within 30s",
			"the server still takes down the route of an earlier worker"},
		{"conflict: 2 workers browser of module browser run, its manifest's max",
			"as many workers of the kind run as the manifest allows"},
		{"conflict: module browser has no free worker address in 10.231.1.0/24",
			"the module's network has no free address for another worker"},
		{"conflict: the firewall could not be applied again: the modules are paused until it is (the deployer's " +
			"log says why)", "the server's firewall is down"},
		{"conflict: worker w-0123456789abcdef was deleted while it started", "the worker was deleted while it started"},
		{"conflict: module browser does not run", "the module does not run on the server"},
	} {
		assert.Equal(t, "the deployer refused: "+c.want, deployerReason(refused(c.msg)), c.msg)
	}
	assert.Equal(t, "the deployer refused the worker", deployerReason(refused("conflict: worker w-1 exists on 10.231.1.130")))
	assert.Equal(t, "the deployer did not start the worker", deployerReason(&deployclient.Error{
		Status: http.StatusInternalServerError, Code: "internal", Message: "internal error"}))
	assert.Equal(t, "the deployer did not start the worker", deployerReason(errors.New("dial unix: no such file")))
}

func TestCreateWhenTheDeployerRefuses(t *testing.T) {
	e := newTenv(t)
	e.dep.createErr = &deployclient.Error{Status: http.StatusConflict, Code: "conflict",
		Message: "conflict: the host does not pass bridged traffic through iptables"}
	r := e.create("per_owner")
	assert.Equal(t, http.StatusServiceUnavailable, r.Status)
	assert.Equal(t, contract.WorkerUnavailable{
		Reason: "the deployer refused: the server cannot keep a worker apart from the rest of its module's network"},
		r.Result, "a fixed text, never the deployer's words")
	assert.Equal(t, 0, e.store.count(), "the record goes again")
	e.dep.createErr = errors.New("dial unix: no such file")
	r = e.create("per_owner")
	assert.Equal(t, contract.WorkerUnavailable{Reason: "the deployer did not start the worker"}, r.Result,
		"a failure's cause stays in the log")
	e.dep.createErr = nil
	e.mustCreate("per_owner")
	e.mustCreate("per_owner")
	assert.Equal(t, http.StatusTooManyRequests, e.create("per_owner").Status, "the failures took no place")
}

// A worker through a tunnel: its route is in the desired tunnel state (TunnelRoutes, sent with TunnelSync) before the
// deployer starts it, and inline in the start in the tunnel state's format, its source the new worker; once it went,
// the state is sent again without it. A direct worker sends nothing.
func TestRoute(t *testing.T) {
	route := Route{Tunnel: "f-0011223344556677", KillSwitch: true}
	e := newTenv(t)
	sync := &fakeSync{s: e.s, dep: e.dep}
	e.s.SetRouting(fakeRouter{route: route}, sync)
	c := e.mustCreate("per_owner")
	require.Len(t, e.dep.requests, 1)
	want := deployapi.WorkerRoute{Source: deployapi.WorkerRouteSource{Worker: c.ID}, Tunnel: "f-0011223344556677",
		KillSwitch: true}
	assert.Equal(t, &want, e.dep.requests[0].Route)
	assert.Equal(t, []string{"0: [" + c.ID + "]"}, sync.all(), "the state held the route before the start")
	rec, _ := e.store.get(c.ID)
	assert.Equal(t, route, rec.Route)
	routes, err := e.s.TunnelRoutes(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []deployapi.WorkerRoute{want}, routes)
	listed, err := e.s.RouteWorkers(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []tunnels.RouteWorker{{ID: c.ID, Module: "browser", Account: rec.Account, Person: "per_owner",
		Tunnel: "f-0011223344556677"}}, listed, "the tunnel cards' session, with its route's tunnel")

	assert.Equal(t, http.StatusNoContent, e.s.Delete(t.Context(), "browser", contract.WorkerDelete{ID: c.ID}).Status)
	require.Eventually(t, func() bool { return len(sync.all()) == 2 }, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, "1: []", sync.all()[1], "sent again without it")

	// The state cannot be sent: no start, no record.
	sync.err = errors.New("the deployer has no tunnels")
	r := e.create("per_owner")
	assert.Equal(t, contract.WorkerUnavailable{Reason: "the hub could not hand the worker's route to the deployer"},
		r.Result)
	assert.Len(t, e.dep.requests, 1, "no second start")
	assert.Equal(t, 0, e.store.count())

	// Direct: nothing to send.
	direct := newTenv(t)
	dsync := &fakeSync{s: direct.s, dep: direct.dep}
	direct.s.SetRouting(nil, dsync)
	dc := direct.mustCreate("per_owner")
	assert.Nil(t, direct.dep.requests[0].Route)
	assert.Empty(t, dsync.all())
	listed, err = direct.s.RouteWorkers(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, dc.ID, listed[0].ID)
	assert.Empty(t, listed[0].Tunnel, "a direct worker is listed too, through no tunnel")

	failing := newTenv(t, func(d *Deps) { d.Router = fakeRouter{err: errors.New("no tunnel record")} })
	r = failing.create("per_owner")
	assert.Equal(t, http.StatusServiceUnavailable, r.Status)
	assert.Empty(t, failing.dep.requests, "no route, no start")
	assert.Equal(t, 0, failing.store.count())
}

func TestDeleteAndList(t *testing.T) {
	e := newTenv(t)
	ctx := t.Context()
	a := e.mustCreate("per_owner")
	e.clk.add(time.Second)
	b := e.mustCreate("per_member")

	list := e.s.List(ctx, "browser")
	require.Equal(t, http.StatusOK, list.Status)
	got := list.Result.(contract.WorkerList)
	assert.Equal(t, 2, got.Limit)
	assert.Equal(t, map[string]int{"browser": 2}, got.Limits)
	require.Len(t, got.Workers, 2)
	assert.Equal(t, contract.WorkerInfo{ID: a.ID, Worker: "browser", Account: "acc_a", Person: "per_owner",
		StartedAt: a.StartedAt, State: contract.WorkerRunning}, got.Workers[0])
	assert.Equal(t, b.ID, got.Workers[1].ID)
	none := e.s.List(ctx, "notes").Result.(contract.WorkerList)
	assert.Empty(t, none.Workers, "a module sees only its own workers")
	assert.Equal(t, 0, none.Limit)

	// Another module can never touch them.
	assert.Equal(t, http.StatusNoContent, e.s.Delete(ctx, "notes", contract.WorkerDelete{ID: a.ID}).Status)
	assert.True(t, e.dep.has(a.ID), "another module's delete does nothing")
	assert.Equal(t, http.StatusNoContent, e.s.Delete(ctx, "browser", contract.WorkerDelete{ID: a.ID}).Status)
	assert.False(t, e.dep.has(a.ID))
	_, ok := e.store.get(a.ID)
	assert.False(t, ok)
	assert.Equal(t, http.StatusNoContent, e.s.Delete(ctx, "browser", contract.WorkerDelete{ID: a.ID}).Status,
		"idempotent")
	assert.Equal(t, http.StatusBadRequest, e.s.Delete(ctx, "browser", contract.WorkerDelete{ID: "../b"}).Status)
	e.dep.deleteErr = errors.New("deployer down")
	assert.Equal(t, http.StatusServiceUnavailable, e.s.Delete(ctx, "browser", contract.WorkerDelete{ID: b.ID}).Status)
	_, ok = e.store.get(b.ID)
	assert.True(t, ok, "a delete that failed keeps the record")
}

// The release: the module hears it at once with the worker's account and person, and 30 s later the worker is
// removed whatever the module did. Released twice, it keeps its first deadline.
func TestReleaseThenForcedRemoval(t *testing.T) {
	e := newTenv(t)
	ctx := t.Context()
	c := e.mustCreate("per_member")
	require.NoError(t, e.s.Release(ctx, c.ID, contract.ReleaseAdmin))
	calls := e.waitReleases(1)
	assert.Equal(t, releaseCall{module: "browser", account: "acc_a", person: "per_member", id: c.ID,
		reason: contract.ReleaseAdmin}, calls[0])
	rec, _ := e.store.get(c.ID)
	assert.Equal(t, contract.WorkerStopping, rec.State)
	listed := e.s.List(ctx, "browser").Result.(contract.WorkerList)
	assert.Equal(t, contract.WorkerStopping, listed.Workers[0].State)

	e.clk.add(20 * time.Second)
	require.NoError(t, e.s.Release(ctx, c.ID, contract.ReleaseModule), "again: no second call, the same deadline")
	e.s.removeDue(ctx)
	assert.True(t, e.dep.has(c.ID), "within the grace the module may still save and delete it")
	e.clk.add(10 * time.Second)
	e.s.removeDue(ctx)
	assert.False(t, e.dep.has(c.ID), "removed at 30 s")
	_, ok := e.store.get(c.ID)
	assert.False(t, ok)
	assert.Len(t, e.rel.all(), 1)
	assert.ErrorIs(t, e.s.Release(ctx, c.ID, contract.ReleaseAdmin), core.ErrNotFound)

	// A module that deletes its worker in time: no forced removal, and nothing breaks at the deadline.
	d := e.mustCreate("per_member")
	require.NoError(t, e.s.Release(ctx, d.ID, contract.ReleaseAdmin))
	e.waitReleases(2)
	assert.Equal(t, http.StatusNoContent, e.s.Delete(ctx, "browser", contract.WorkerDelete{ID: d.ID}).Status)
	e.clk.add(31 * time.Second)
	e.s.removeDue(ctx)
	assert.Equal(t, 1, e.dep.deletes(d.ID), "the module's delete only")

	// A forced removal the deployer refuses is tried again on the next tick.
	f := e.mustCreate("per_member")
	require.NoError(t, e.s.Release(ctx, f.ID, contract.ReleaseAdmin))
	e.clk.add(31 * time.Second)
	e.dep.deleteErr = errors.New("busy")
	e.s.removeDue(ctx)
	_, ok = e.store.get(f.ID)
	assert.True(t, ok)
	e.dep.deleteErr = nil
	e.s.removeDue(ctx)
	_, ok = e.store.get(f.ID)
	assert.False(t, ok)
}

// A job that replaces or stops the module drains its workers first: each is released, and the drain returns once
// they are gone; meanwhile no new worker starts, and after the job they do again.
func TestDrain(t *testing.T) {
	e := newTenv(t)
	ctx := t.Context()
	a := e.mustCreate("per_owner")
	b := e.mustCreate("per_member")
	// The module saves and deletes each worker it is told to release.
	e.rel.onRelease = func(c releaseCall) {
		go e.s.Delete(context.Background(), c.module, contract.WorkerDelete{ID: c.id})
	}
	began := time.Now()
	done := e.s.Drain(ctx, "browser", "module.deploy")
	assert.Less(t, time.Since(began), 5*time.Second, "it returned once the module had deleted them")
	assert.False(t, e.dep.has(a.ID))
	assert.False(t, e.dep.has(b.ID))
	reasons := map[string]string{}
	for _, c := range e.rel.all() {
		reasons[c.id] = c.reason
	}
	assert.Equal(t, map[string]string{a.ID: contract.ReleaseModule, b.ID: contract.ReleaseModule}, reasons)
	r := e.create("per_owner")
	assert.Equal(t, http.StatusServiceUnavailable, r.Status, "no new worker while the job runs")
	assert.Equal(t, contract.WorkerUnavailable{Reason: "the module is being updated or stopped"}, r.Result)
	done()
	e.mustCreate("per_owner")

	// A module that ignores the release: the drain waits for the forced removal at the deadline.
	e.rel.onRelease = nil
	ignored := newTenv(t)
	w := ignored.mustCreate("per_owner")
	returned := make(chan func())
	go func() { returned <- ignored.s.Drain(ctx, "browser", "module.stop") }()
	ignored.waitReleases(1)
	select {
	case <-returned:
		t.Fatal("the drain returned before the worker was gone")
	case <-time.After(300 * time.Millisecond):
	}
	ignored.clk.add(30 * time.Second)
	ignored.s.removeDue(ctx)
	select {
	case d := <-returned:
		d()
	case <-time.After(5 * time.Second):
		t.Fatal("the drain did not return after the forced removal")
	}
	assert.False(t, ignored.dep.has(w.ID))

	// Nothing to drain: at once.
	empty := newTenv(t)
	empty.s.Drain(ctx, "browser", "module.rollback")()
}

// The reconcile: a container the hub does not know goes; a record whose container is gone goes, but a young
// starting one stays; a stopping record of before a restart gets its deadline back; a person who lost the module gets
// their worker released.
func TestReconcile(t *testing.T) {
	e := newTenv(t)
	ctx := t.Context()
	kept := e.mustCreate("per_owner")
	lost := e.mustCreate("per_member")
	e.dep.running["w-00000000000000aa"] = deployapi.WorkerInfo{ID: "w-00000000000000aa", Module: "browser"}
	require.NoError(t, e.store.PutWorker(ctx, Record{ID: "w-00000000000000bb", Module: "browser", Kind: "browser",
		Account: "acc_a", Person: "per_owner", State: contract.WorkerRunning, StartedAt: e.clk.now()}))
	require.NoError(t, e.store.PutWorker(ctx, Record{ID: "w-00000000000000cc", Module: "browser", Kind: "browser",
		Account: "acc_a", Person: "per_owner", State: contract.WorkerStarting, StartedAt: e.clk.now()}))
	e.reg.setDeny("per_member", true)

	e.s.reconcile(ctx)
	assert.Equal(t, 1, e.dep.deletes("w-00000000000000aa"), "the hub does not know it")
	_, ok := e.store.get("w-00000000000000bb")
	assert.False(t, ok, "its container is gone")
	_, ok = e.store.get("w-00000000000000cc")
	assert.True(t, ok, "a start in flight")
	_, ok = e.store.get(kept.ID)
	assert.True(t, ok)
	calls := e.waitReleases(1)
	assert.Equal(t, releaseCall{module: "browser", account: "acc_a", person: "per_member", id: lost.ID,
		reason: contract.ReleaseAccess}, calls[0], "access ended")

	e.clk.add(3 * time.Minute)
	e.s.reconcile(ctx)
	_, ok = e.store.get("w-00000000000000cc")
	assert.False(t, ok, "a start that never made a container")

	// The hub restarts while the worker is released: the new service removes it at its old deadline.
	restarted := newTenv(t, func(d *Deps) {
		d.Store, d.Deployer, d.Now = e.store, e.dep, e.clk.now
	})
	restarted.s.reconcile(ctx)
	e.clk.add(29 * time.Second)
	restarted.s.removeDue(ctx)
	assert.False(t, e.dep.has(lost.ID), "released 3 min ago: overdue at once")

	// The deployer cannot be asked: nothing is dropped.
	e.dep.listErr = errors.New("down")
	before := e.store.count()
	e.s.reconcile(ctx)
	assert.Equal(t, before, e.store.count())
}

// The ops of the requests channel take strict args and give the same replies.
func TestOps(t *testing.T) {
	e := newTenv(t)
	ctx := t.Context()
	ops := e.s.Ops()
	require.Len(t, ops, 4)
	r := ops[contract.OpWorkersCreate](ctx, "browser", "r-00000000000000a1", json.RawMessage(`{"worker":"browser","account":"acc_a","person":"per_owner"}`))
	require.Equal(t, http.StatusCreated, r.Status, "%+v", r)
	created := r.Result.(contract.WorkerCreated)
	body, err := json.Marshal(r)
	require.NoError(t, err)
	assert.Contains(t, string(body), `{"status":201,"result":{"id":"`+created.ID+`","token":"`)

	r = ops[contract.OpWorkersCreate](ctx, "browser", "r-00000000000000a2", json.RawMessage(`{"worker":"browser","account":"acc_a","person":"per_owner","module":"notes"}`))
	assert.Equal(t, Reply{Status: http.StatusBadRequest, Error: "invalid"}, r, "an unknown field: the module is the polled one, never the args'")
	for _, raw := range []string{``, `null`, `{}`} {
		assert.Equal(t, http.StatusOK, ops[contract.OpWorkersList](ctx, "browser", "r-00000000000000a3", json.RawMessage(raw)).Status, raw)
	}
	assert.Equal(t, http.StatusBadRequest, ops[contract.OpWorkersList](ctx, "browser", "r-00000000000000a4", json.RawMessage(`[]`)).Status)
	r = ops[contract.OpWorkersDelete](ctx, "browser", "r-00000000000000a5", json.RawMessage(`{"id":"`+created.ID+`"}`))
	assert.Equal(t, Reply{Status: http.StatusNoContent}, r)
	body, err = json.Marshal(r)
	require.NoError(t, err)
	assert.JSONEq(t, `{"status":204}`, string(body))

	busy := e.s.Create(ctx, "browser", "", contract.WorkerCreate{Worker: "browser", Account: "acc_a", Person: "per_owner"})
	require.Equal(t, http.StatusCreated, busy.Status)
	e.mustCreate("per_owner")
	body, err = json.Marshal(e.create("per_owner"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"status":429,"error":"busy","result":{"running":2,"limit":2}}`, string(body))
	assert.False(t, strings.Contains(string(body), "token"))
}

func TestAccountHash(t *testing.T) {
	assert.Equal(t, AccountHash("acc_a"), AccountHash("acc_a"), "stable")
	assert.NotEqual(t, AccountHash("acc_a"), AccountHash("acc_b"))
	assert.Regexp(t, `^[0-9a-f]{16}$`, AccountHash("acc_a"))
}

// A workers.create offered again with the same request id (the hub restarted before its answer went out, and the
// module still waits for it) removes the worker of the first offer and makes a fresh one: a lost answer never holds a
// place of the limit. Another module's request of the same id is not touched.
func TestCreateOfferedAgain(t *testing.T) {
	e := newTenv(t)
	ctx := t.Context()
	args := contract.WorkerCreate{Worker: "browser", Account: "acc_a", Person: "per_owner"}
	first := e.s.Create(ctx, "browser", "r-0000000000000001", args)
	require.Equal(t, http.StatusCreated, first.Status, "%+v", first)
	lost := first.Result.(contract.WorkerCreated)
	rec, ok := e.store.get(lost.ID)
	require.True(t, ok)
	assert.Equal(t, "r-0000000000000001", rec.RequestID)
	e.mustCreate("per_member") // the limit is 2: both places are taken now

	again := e.s.Create(ctx, "browser", "r-0000000000000001", args)
	require.Equal(t, http.StatusCreated, again.Status, "the first offer's place is free again: %+v", again)
	fresh := again.Result.(contract.WorkerCreated)
	assert.NotEqual(t, lost.ID, fresh.ID, "a new worker")
	assert.NotEqual(t, lost.Token, fresh.Token)
	assert.False(t, e.dep.has(lost.ID), "the first offer's worker is gone from the deployer")
	_, ok = e.store.get(lost.ID)
	assert.False(t, ok, "and from the records")
	assert.True(t, e.dep.has(fresh.ID))
	assert.Equal(t, 2, e.store.count())
	assert.Equal(t, http.StatusTooManyRequests, e.s.Create(ctx, "browser", "r-0000000000000002", args).Status,
		"a new request still meets the limit")

	// The deployer cannot remove the first offer's worker: the new one is not made, so nothing leaks twice.
	e.dep.deleteErr = errors.New("busy")
	r := e.s.Create(ctx, "browser", "r-0000000000000001", args)
	assert.Equal(t, http.StatusServiceUnavailable, r.Status)
	e.dep.deleteErr = nil

	// Request ids are per module.
	other := newTenv(t)
	mine := other.s.Create(ctx, "browser", "r-00000000000000ff", args)
	require.Equal(t, http.StatusCreated, mine.Status)
	other.reg.mods["notes"] = core.Module{ID: "notes", State: core.ModuleRunning}
	assert.Equal(t, http.StatusBadRequest, other.s.Create(ctx, "notes", "r-00000000000000ff", args).Status,
		"notes has no workers")
	assert.True(t, other.dep.has(mine.Result.(contract.WorkerCreated).ID), "another module's request id is not this one's")

	assert.Equal(t, http.StatusBadRequest, e.s.Create(ctx, "browser", "req-1", args).Status, "a request id of no shape")
}
