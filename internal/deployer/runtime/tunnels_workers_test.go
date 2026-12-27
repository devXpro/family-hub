package runtime

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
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
		KillSwitch: true, Owner: w1})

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

// blackholed are the sources the config holds in the blackhole, and whether the blackhole is a tunnel of it.
func blackholed(c tunnel.Config) ([]netip.Prefix, bool) {
	var out []netip.Prefix
	for _, r := range c.Routes {
		if r.Tunnel == tunnel.Blackhole {
			out = append(out, r.Source)
		}
	}
	has := false
	for _, tc := range c.Tunnels {
		if tc.ID == tunnel.Blackhole {
			has = tc.N == tunnel.BlackholeN && tc.Error != ""
		}
	}
	return out, has
}

// A kill-switch route never leaks when its tunnel is gone from the state: a module's that the hub still sends (its
// tunnel left out: unreadable, invalid, refused, past the cap) and a worker's, also once the hub no longer sends it,
// are held in the blackhole (a tunnel in error of its own: an unreachable table, the backstop) until the module's
// route goes or the worker is gone; a route without the kill switch is simply dropped. A state without tunnels keeps
// the daemon while something is held.
func TestTunnelBlackhole(t *testing.T) {
	e := workerTunnelUnit(t)
	ctx := t.Context()
	w1, w2 := "w-0000000000000001", "w-0000000000000002"
	family := "f-0000000000000009"
	e.put(e.state(1, workerRoute(w1, true), tunnel.Route{Source: tunnel.WorkerSource(w2), Tunnel: "hub"},
		tunnel.Route{Source: tunnel.ModuleSource("web"), Tunnel: "hub", KillSwitch: true}))
	e.round()
	e.answer(nil)
	r1 := workerRoute(w1, true)
	req := workerReq(w1)
	req.Route = &r1
	done := e.createWorkerAsync(req)
	e.waitConfig(netip.MustParsePrefix("10.231.1.128/32"))
	e.answer(nil)
	require.NoError(t, <-done)
	r2 := tunnel.Route{Source: tunnel.WorkerSource(w2), Tunnel: "hub"}
	req = workerReq(w2)
	req.Route = &r2
	done = e.createWorkerAsync(req)
	e.waitConfig(netip.MustParsePrefix("10.231.1.129/32"))
	e.answer(nil)
	require.NoError(t, <-done)
	web := e.config().Routes[len(e.config().Routes)-1].Source // the module's /24: the state's last route
	src1, src2 := netip.MustParsePrefix("10.231.1.128/32"), netip.MustParsePrefix("10.231.1.129/32")

	// The hub tunnel is left out at the hub (its routes stay, to a tunnel the state does not hold): the kill-switch
	// routes go into the blackhole, the other one goes.
	s := e.state(2, tunnel.Route{Source: tunnel.WorkerSource(w1), Tunnel: family, KillSwitch: true},
		tunnel.Route{Source: tunnel.WorkerSource(w2), Tunnel: family},
		tunnel.Route{Source: tunnel.ModuleSource("web"), Tunnel: family, KillSwitch: true})
	e.put(s)
	e.round()
	held, has := blackholed(e.config())
	assert.ElementsMatch(t, []netip.Prefix{src1, web}, held)
	assert.True(t, has, "the blackhole is a tunnel in error of its own")
	assert.False(t, routesTo(ptrTo(e.config()), src2), "without the kill switch: no route, its module's way")
	st := e.rt.Tunnels(ctx)
	assert.Contains(t, st.Routes[0].Error, "its kill switch holds it with no way out")
	assert.NotContains(t, st.Routes[1].Error, "kill switch")

	// The hub no longer sends the worker's route (the tunnel was removed): the worker stays held while it runs; the
	// module's route went with the hub, and with it the module's hold.
	e.put(e.state(3))
	e.round()
	held, has = blackholed(e.config())
	assert.Equal(t, []netip.Prefix{src1}, held)
	assert.True(t, has)

	// No tunnel at all: the daemon stays for the worker held.
	e.put(tunnel.State{Generation: 4})
	e.round()
	held, _ = blackholed(e.config())
	assert.Equal(t, []netip.Prefix{src1}, held)
	assert.NotNil(t, e.daemonBox(), "no cleanup while something is held")

	// The worker goes: nothing is held, and the host is cleaned up.
	require.NoError(t, e.rt.DeleteWorker(ctx, w1))
	e.round()
	assert.True(t, e.config().Empty(), "an empty config: the daemon cleans up")
}

func ptrTo(c tunnel.Config) *tunnel.Config { return &c }

// A direct worker on the address of a worker whose route went waits only for what concerns that address, as a gate
// does: a rule of it the daemon could not delete (a leftover), or rules it cannot read; an error of the daemon's that is
// not the address's holds nothing up (SR2 R2).
func TestReusedAddressWaitsForItsOwnRuleOnly(t *testing.T) {
	e := workerTunnelUnit(t)
	w1, w2 := "w-0000000000000001", "w-0000000000000002"
	first := netip.MustParsePrefix("10.231.1.128/32")
	e.put(e.state(1, workerRoute(w1, true)))
	e.round()
	e.answer(nil)
	r1 := workerRoute(w1, true)
	req := workerReq(w1)
	req.Route = &r1
	done := e.createWorkerAsync(req)
	e.waitConfig(first)
	e.answer(nil)
	require.NoError(t, <-done)
	require.NoError(t, e.rt.DeleteWorker(t.Context(), w1))
	e.round()
	require.False(t, routesTo(ptrTo(e.config()), first))

	status := func(edit func(st *tunnel.DaemonStatus)) bool {
		e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) { edit(st) })
		e.rt.tun.readStatus()
		return e.rt.tun.cleared(first)
	}
	assert.True(t, status(func(st *tunnel.DaemonStatus) { st.Error = "list the main table: no buffer space" }),
		"an error of the daemon's that is not the address's")
	assert.False(t, status(func(st *tunnel.DaemonStatus) { st.Leftover = []netip.Prefix{first} }), "its rule is left")
	assert.False(t, status(func(st *tunnel.DaemonStatus) { st.RulesUnread = true }), "the rules cannot be read")
	assert.True(t, status(func(st *tunnel.DaemonStatus) {
		st.Leftover = []netip.Prefix{netip.MustParsePrefix("10.231.1.129/32")}
	}), "another address's leftover")

	// The direct worker starts while the daemon reports an error that is not its address's.
	status(func(st *tunnel.DaemonStatus) { st.Error = "list the main table: no buffer space" })
	_, err := e.rt.CreateWorker(t.Context(), workerReq(w2))
	require.NoError(t, err)
	got, ok := e.h.WorkerIP(w2)
	require.True(t, ok)
	assert.Equal(t, first.Addr(), got)
}

// The firewall's resume rewrites the tunnels' config as it is, so the daemon reads a new file and puts back at once
// what flushed the firewall may have flushed of its chains, before the workers run again.
func TestResumeRewritesTheTunnelsConfig(t *testing.T) {
	e := workerTunnelUnit(t)
	w1 := "w-0000000000000001"
	first := netip.MustParsePrefix("10.231.1.128/32")
	e.put(e.state(1, workerRoute(w1, true)))
	e.round()
	e.answer(nil)
	r1 := workerRoute(w1, true)
	req := workerReq(w1)
	req.Route = &r1
	done := e.createWorkerAsync(req)
	e.waitConfig(first)
	e.answer(nil)
	require.NoError(t, <-done)
	path := filepath.Join(e.stack, dirTunnel, tunnel.ConfigFile)
	before, err := os.Stat(path)
	require.NoError(t, err)
	seq := e.config().Seq
	e.rt.pauseModules(t.Context())
	require.True(t, e.d.byName(WorkerName("web", w1)).paused)
	e.rt.resumeModules(t.Context())
	after, err := os.Stat(path)
	require.NoError(t, err)
	assert.False(t, os.SameFile(before, after), "a new file: the daemon reads it and runs a round")
	assert.Equal(t, seq, e.config().Seq, "the config as it was")
	assert.False(t, e.d.byName(WorkerName("web", w1)).paused)
}

// A deployer that crashed leaves a kill-switch worker running, paused because its firewall was down. The next one
// knows nothing of the worker, so it kills and removes it before its first firewall apply and its first tunnels'
// round: while the worker's container exists, the firewall keeps the worker's rules and the daemon's config keeps
// its route, as the crashed deployer applied them, and the worker is never unpaused.
func TestRestartRemovesLeftoverWorkers(t *testing.T) {
	e := workerTunnelUnit(t)
	w1 := "w-0000000000000001"
	first := netip.MustParsePrefix("10.231.1.128/32")
	e.put(e.state(1, workerRoute(w1, true)))
	e.round()
	e.answer(nil)
	r1 := workerRoute(w1, true)
	req := workerReq(w1)
	req.Route = &r1
	done := e.createWorkerAsync(req)
	e.waitConfig(first)
	e.answer(nil)
	require.NoError(t, <-done)
	require.Contains(t, e.h.fwArgs, "--worker")
	before := e.config()
	e.d.mu.Lock()
	e.d.containerLocked(WorkerName("web", w1)).paused = true
	e.d.mu.Unlock()
	e.rt.wantMu.Lock()
	s := e.rt.want["web"]
	e.rt.wantMu.Unlock()

	// The crash: a new process over the same Docker and stack folder.
	h2, err := NewHost(e.h.cfg, e.d, zap.NewNop())
	require.NoError(t, err)
	h2.needRoot = false
	rt2 := New(h2, zap.NewNop())
	t.Cleanup(rt2.Close)
	var atRemoval *tunnel.Config
	e.d.mu.Lock()
	e.d.onRemove = func(name string) {
		if name == WorkerName("web", w1) {
			var c tunnel.Config
			require.NoError(t, tunnel.ReadJSON(filepath.Join(e.stack, dirTunnel, tunnel.ConfigFile), &c))
			atRemoval = &c
		}
	}
	e.d.mu.Unlock()
	mark := len(e.d.Calls())
	require.NoError(t, rt2.Reconcile(t.Context(), []jobs.Spec{s}))
	e.d.mu.Lock()
	e.d.onRemove = nil
	e.d.mu.Unlock()

	calls := e.d.Calls()[mark:]
	removed := slices.Index(calls, "remove "+WorkerName("web", w1))
	fw := slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, "create fh-firewall-") })
	require.NotEqual(t, -1, removed, "the leftover worker is removed: %v", calls)
	require.NotEqual(t, -1, fw, "the firewall is applied: %v", calls)
	assert.Less(t, removed, fw, "before the firewall without its rules: %v", calls)
	assert.NotContains(t, calls, "unpause "+WorkerName("web", w1))
	require.NotNil(t, atRemoval)
	assert.Equal(t, before.Seq, atRemoval.Seq, "before a tunnels' config without its route")
	assert.True(t, routesTo(atRemoval, first))
	assert.Nil(t, e.d.byName(WorkerName("web", w1)))
	assert.NotContains(t, h2.fwArgs, "--worker")
	after := e.config()
	assert.False(t, routesTo(&after, first), "the new deployer's config drops the route of the worker that went")
}
