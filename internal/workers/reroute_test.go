package workers

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
)

// swRouter is a Router whose answer the test changes, as a change of the tunnels does.
type swRouter struct {
	mu    sync.Mutex
	route Route
}

func (r *swRouter) RouteForWorker(context.Context, core.AccountID, core.ModuleID) (Route, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.route, nil
}

func (r *swRouter) set(route Route) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.route = route
}

// A worker's route is fixed for its life: a change that gives it another one releases it (reason route), its route
// stays in the desired state until it goes, and it is released once; a worker whose route stays is left alone. The
// reconcile releases a worker whose route moved another way.
func TestReroute(t *testing.T) {
	fam := Route{Tunnel: "f-0011223344556677", KillSwitch: true}
	e := newTenv(t)
	router := &swRouter{route: fam}
	e.s.SetRouting(router, &fakeSync{s: e.s, dep: e.dep})
	a := e.mustCreate("per_owner")
	e.s.Reroute(t.Context())
	assert.Empty(t, e.rel.all(), "the same route: nothing")

	router.set(Route{Tunnel: fam.Tunnel}) // the family's kill switch goes off
	e.s.Reroute(t.Context())
	calls := e.waitReleases(1)
	assert.Equal(t, a.ID, calls[0].id)
	assert.Equal(t, contract.ReleaseRoute, calls[0].reason)
	routes, err := e.s.TunnelRoutes(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []deployapi.WorkerRoute{{Source: deployapi.WorkerRouteSource{Worker: a.ID}, Tunnel: fam.Tunnel,
		KillSwitch: true}}, routes, "its route stays as it started until it goes")
	e.s.Reroute(t.Context())
	time.Sleep(50 * time.Millisecond)
	assert.Len(t, e.rel.all(), 1, "released once")

	b := e.mustCreate("per_member") // the new route
	rec, _ := e.store.get(b.ID)
	assert.Equal(t, Route{Tunnel: fam.Tunnel}, rec.Route)
	router.set(Route{}) // the family takes the module out of its tunnel
	e.s.reconcile(t.Context())
	calls = e.waitReleases(2)
	assert.Equal(t, b.ID, calls[1].id)
	assert.Equal(t, contract.ReleaseRoute, calls[1].reason)
}

// gateRouter is a swRouter whose first answer waits for gate, once it said so on entered.
type gateRouter struct {
	swRouter
	entered, gate chan struct{}
	once          sync.Once
}

func (r *gateRouter) RouteForWorker(ctx context.Context, a core.AccountID, m core.ModuleID) (Route, error) {
	route, err := r.swRouter.RouteForWorker(ctx, a, m)
	r.once.Do(func() {
		close(r.entered)
		<-r.gate
	})
	return route, err
}

// A create that races a change of the tunnels: it resolves its route under capMu, where Reroute lists the workers,
// so the Reroute after a change stored while the create resolved the old route waits for its record and releases it.
func TestRerouteWaitsForACreate(t *testing.T) {
	fam := Route{Tunnel: "f-0011223344556677", KillSwitch: true}
	e := newTenv(t)
	router := &gateRouter{swRouter: swRouter{route: fam}, entered: make(chan struct{}), gate: make(chan struct{})}
	e.s.SetRouting(router, &fakeSync{s: e.s, dep: e.dep})
	created := make(chan Reply, 1)
	go func() { created <- e.create("per_owner") }()
	<-router.entered
	router.set(Route{Tunnel: "hub"}) // the change is stored while the create holds the old route
	rerouted := make(chan struct{})
	go func() {
		e.s.Reroute(t.Context())
		close(rerouted)
	}()
	select {
	case <-rerouted:
		t.Fatal("Reroute listed the workers while a create resolved its route")
	case <-time.After(200 * time.Millisecond):
	}
	close(router.gate)
	r := <-created
	require.Equal(t, http.StatusCreated, r.Status)
	<-rerouted
	calls := e.waitReleases(1)
	assert.Equal(t, r.Result.(contract.WorkerCreated).ID, calls[0].id)
	assert.Equal(t, contract.ReleaseRoute, calls[0].reason)
}

// DrainTunnel releases the workers through one tunnel (reason route) and returns once they are gone; workers of
// another tunnel stay. Until it returns no worker starts through that tunnel; one through another does. A module that
// ignores the release has its workers removed at the deadline, and the drain returns then.
func TestDrainTunnel(t *testing.T) {
	fam := Route{Tunnel: "f-0011223344556677", KillSwitch: true}
	hub := Route{Tunnel: "hub"}
	e := newTenv(t)
	ctx := t.Context()
	require.NoError(t, e.store.SetWorkerLimit(ctx, "browser", "browser", 4, e.clk.now()))
	router := &swRouter{route: fam}
	e.s.SetRouting(router, &fakeSync{s: e.s, dep: e.dep})
	a := e.mustCreate("per_owner")
	router.set(hub)
	h := e.mustCreate("per_other")
	router.set(fam)

	// The module saves and deletes each worker it is told to release.
	e.rel.onRelease = func(c releaseCall) {
		go e.s.Delete(context.Background(), c.module, contract.WorkerDelete{ID: c.id})
	}
	began := time.Now()
	done := e.s.DrainTunnel(ctx, fam.Tunnel)
	assert.Less(t, time.Since(began), 5*time.Second, "it returned once the module had deleted the worker")
	r := e.create("per_owner")
	assert.Equal(t, http.StatusServiceUnavailable, r.Status, "closed until the caller's change is stored and sent")
	done()
	done()
	assert.False(t, e.dep.has(a.ID))
	assert.True(t, e.dep.has(h.ID), "another tunnel's worker stays")
	calls := e.rel.all()
	require.Len(t, calls, 1)
	assert.Equal(t, releaseCall{module: "browser", account: "acc_a", person: "per_owner", id: a.ID,
		reason: contract.ReleaseRoute}, calls[0])

	// A module that ignores the release: no worker starts through the tunnel until the drain is over.
	e.rel.onRelease = nil
	b := e.mustCreate("per_member")
	returned := make(chan struct{})
	go func() {
		e.s.DrainTunnel(ctx, fam.Tunnel)()
		close(returned)
	}()
	e.waitReleases(2)
	r = e.create("per_owner")
	assert.Equal(t, http.StatusServiceUnavailable, r.Status)
	assert.Equal(t, contract.WorkerUnavailable{Reason: "the worker's tunnel is being changed"}, r.Result)
	router.set(hub)
	e.mustCreate("per_owner") // through another tunnel
	select {
	case <-returned:
		t.Fatal("the drain returned before the worker was gone")
	case <-time.After(300 * time.Millisecond):
	}
	e.clk.add(30 * time.Second)
	e.s.removeDue(ctx)
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("the drain did not return after the forced removal")
	}
	assert.False(t, e.dep.has(b.ID))
	router.set(fam)
	e.mustCreate("per_owner") // the tunnel is open again

	// No worker through it: at once.
	e.s.DrainTunnel(ctx, "f-ffffffffffffffff")()
}
