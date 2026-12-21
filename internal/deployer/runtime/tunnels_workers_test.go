package runtime

import (
	"context"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// workerTunnelUnit is a tunnel unit env with a running module "web" that has workers, and the firewall reporting
// bridged traffic on.
func workerTunnelUnit(t *testing.T) *tenv {
	t.Helper()
	e := newTunnelUnit(t)
	e.d.output["fh-firewall-"] = fwBridgedOn
	s := e.module("web", "a", browserManifest)
	require.NoError(t, e.rt.Reconcile(t.Context(), nil))
	require.NoError(t, e.rt.Start(t.Context(), s))
	e.d.mu.Lock()
	e.d.containerLocked(MainName("web")).nets[NetworkName("web")].IPAddress = netip.MustParseAddr("10.231.1.2")
	e.d.mu.Unlock()
	return e
}

// workerRoute is a worker's route through the hub tunnel, as the hub sends it inline and in the state.
func workerRoute(id string, killSwitch bool) tunnel.Route {
	return tunnel.Route{Source: tunnel.WorkerSource(id), Tunnel: "hub", KillSwitch: killSwitch}
}

func (e *tenv) createWorkerAsync(req deployapi.WorkerRequest) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := e.rt.CreateWorker(context.Background(), req)
		done <- err
	}()
	return done
}

// waitConfig waits until the daemon's config holds a route of p.
func (e *tenv) waitConfig(p netip.Prefix) {
	e.t.Helper()
	require.Eventually(e.t, func() bool {
		var c tunnel.Config
		if err := tunnel.ReadJSON(filepath.Join(e.stack, dirTunnel, tunnel.ConfigFile), &c); err != nil {
			return false
		}
		return routesTo(&c, p)
	}, 5*time.Second, 20*time.Millisecond)
}

// A worker through a tunnel: its /32 comes into the daemon's config before its container exists, and with the kill
// switch on the container is made only once the daemon reports the route pinned; without that it does not start. A
// route the hub sent inline but not in the state is refused. A worker that goes takes its /32 with it, and a new
// worker on its address waits until the daemon has dropped the old route before its container is made.
func TestWorkersThroughTunnels(t *testing.T) {
	e := workerTunnelUnit(t)
	ctx := t.Context()
	w1, w2, w3, w4 := "w-0000000000000001", "w-0000000000000002", "w-0000000000000003", "w-0000000000000004"
	first := netip.MustParsePrefix("10.231.1.128/32")
	e.put(e.state(1, workerRoute(w1, true), workerRoute(w2, true)))
	e.round()
	e.answer(nil)

	// The kill switch on: pinned first, the container after.
	r1 := workerRoute(w1, true)
	req := workerReq(w1)
	req.Route = &r1
	done := e.createWorkerAsync(req)
	e.waitConfig(first)
	select {
	case err := <-done:
		t.Fatalf("started before its route was pinned: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	assert.Nil(t, e.d.byName(WorkerName("web", w1)), "no container before its route is pinned")
	e.answer(nil)
	require.NoError(t, <-done)
	assert.True(t, e.d.byName(WorkerName("web", w1)).running)
	assert.Contains(t, e.config().Routes, tunnel.RouteConfig{Source: first, Kind: tunnel.KindWorker, Tunnel: "hub",
		KillSwitch: true})

	// The daemon never pins it: no container, and the hub hears a refusal.
	r2 := workerRoute(w2, true)
	req = workerReq(w2)
	req.Route = &r2
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) {
		for i := range st.Routes {
			st.Routes[i].Pinned = false
		}
	})
	_, err := e.rt.CreateWorker(ctx, req)
	require.ErrorIs(t, err, core.ErrConflict)
	assert.Contains(t, err.Error(), "worker:"+w2+" does not start: its route's kill switch is on")
	assert.Nil(t, e.d.byName(WorkerName("web", w2)))
	_, has := e.h.workers.get(w2)
	assert.False(t, has, "and no record")

	// A route the hub sent inline, and the state does not hold: refused.
	r3 := workerRoute(w3, false)
	req = workerReq(w3)
	req.Route = &r3
	_, err = e.rt.CreateWorker(ctx, req)
	require.ErrorIs(t, err, core.ErrConflict)
	assert.Contains(t, err.Error(), "the deployer's tunnel state holds no route of it")
	assert.Nil(t, e.d.byName(WorkerName("web", w3)))

	// The worker goes: its /32 leaves the config with the next round.
	require.NoError(t, e.rt.DeleteWorker(ctx, w1))
	e.round()
	c := e.config()
	assert.False(t, routesTo(&c, first))

	// A new worker, direct, on the same address, while the daemon's last status is of the config before, with the
	// old route: its container waits until the daemon reports the config without it.
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) {
		st.Seq--
		st.Routes = append(st.Routes, tunnel.RouteReport{Source: first, Tunnel: "hub", Via: tunnel.ViaTunnel,
			Pinned: true})
	})
	e.rt.tun.readStatus()
	done = e.createWorkerAsync(workerReq(w4))
	select {
	case err := <-done:
		t.Fatalf("started on an address the daemon still routes: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	assert.Nil(t, e.d.byName(WorkerName("web", w4)))
	e.answer(nil)
	require.NoError(t, <-done)
	got, ok := e.h.WorkerIP(w4)
	require.True(t, ok)
	assert.Equal(t, first.Addr(), got, "the address of the worker that went")
	assert.True(t, e.d.byName(WorkerName("web", w4)).running)
}
