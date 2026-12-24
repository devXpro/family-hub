//go:build integration

package runtime

// Workers through the tunnels, on the fixtures of TestIntegrationTunnels (the fake homes, the far and direct targets)
// and of the workers' tests (the probe image, the worker box): a worker exits through its family's home, the hub's
// tunnel and the direct line, whichever its route says, and its /32 rule lives exactly as long as it does.

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
	"github.com/devXpro/family-hub/pkg/contract"
)

// pinCheck is the runtime's own egress for the workers, and records from the host what is in place at the moment it
// lets a worker's container be made: the ip rule of the worker's /32, its kill switch's backstop in FAMILY-HUB-TUN,
// and whether the container exists yet.
type pinCheck struct {
	inner WorkerEgress
	mu    sync.Mutex
	facts map[string]string // worker id -> what was found
}

func (p *pinCheck) Prepare(ctx context.Context, w WorkerNet) error {
	if err := p.inner.Prepare(ctx, w); err != nil {
		return err
	}
	out, err := hostTool(ctx, "ip rule show; iptables -S FAMILY-HUB-TUN")
	var facts []string
	switch {
	case err != nil:
		facts = append(facts, "host failed: "+out)
	default:
		if strings.Contains(out, "from "+w.IP.String()+" lookup 4700") {
			facts = append(facts, "rule")
		}
		if strings.Contains(out, "-A FAMILY-HUB-TUN -s "+w.IP.String()+"/32 -j DROP") {
			facts = append(facts, "backstop")
		}
	}
	if _, err := dockerAPI.ContainerInspect(ctx, WorkerName(w.Module, w.ID), client.ContainerInspectOptions{}); err == nil {
		facts = append(facts, "container")
	} else {
		facts = append(facts, "no container")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.facts == nil {
		p.facts = map[string]string{}
	}
	p.facts[w.ID] = strings.Join(facts, ", ")
	return nil
}

func (p *pinCheck) Release(ctx context.Context, id string) error { return p.inner.Release(ctx, id) }

func (p *pinCheck) fact(id string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.facts[id]
}

// tunnelWorkerModule is a probe module with two kinds of workers: probe serves, early tries the direct target from
// its first instant (one dial, then the same connection every 200 ms).
func (f *tunnelFixture) tunnelWorkerModule(id string) jobs.Spec {
	f.t.Helper()
	return f.probeSpec(id, []string{"serve", ":8080", "--version", "main"}, func(m *contract.Manifest) {
		m.Requests = true
		m.Workers = map[string]contract.Worker{
			"probe": {Command: []string{"/probe", "serve", ":9090", "--version", "worker"}, Max: 3},
			"early": {Command: []string{"/probe", "hold", "http://" + directIP + ":8080/ip", "8s"}, Max: 1},
		}
	})
}

// worker starts a worker of kind for the test account, with route as the hub sends it inline (nil: direct).
func (f *tunnelFixture) worker(spec jobs.Spec, kind, id string, route *tunnel.Route) string {
	f.t.Helper()
	got, err := f.rt.CreateWorker(f.t.Context(), deployapi.WorkerRequest{Module: spec.ID, Worker: kind, ID: id,
		Account: "0123456789abcdef", Token: newToken(f.t), Route: route})
	require.NoError(f.t, err)
	return got.IP
}

// workerRouteVia is worker id's route through tunnel, kill switch ks.
func workerRouteVia(id, tun string, ks bool) tunnel.Route {
	return tunnel.Route{Source: tunnel.WorkerSource(id), Tunnel: tun, KillSwitch: ks}
}

// TestIntegrationWorkerTunnels: a worker of a module the family put through its tunnel exits through the family's
// home, and with the kill switch on its container is made only once its /32 is pinned, so not one packet of it goes
// direct; the family's tunnel beats the hub's, which routes the module's own processes and a worker without a route
// of its own; a module the family did not put there has its workers go direct; a worker that goes takes its /32
// rule with it.
func TestIntegrationWorkerTunnels(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		t.Skip("real tunnels: run it on a Mac or a Linux box (docs/TESTING.md)")
	}
	if out, err := dockerCLI("run", "--rm", "--label", testLabel+"=wg-check", "--cap-add", "NET_ADMIN", "--entrypoint",
		"ip", toolImage, "link", "add", "fht42wg", "type", "wireguard"); err != nil {
		t.Skipf("the Docker daemon's kernel has no WireGuard (%v: %s): the tunnels cannot be tested here", err,
			strings.TrimSpace(out))
	}
	e := newEnv(t)
	ctx := t.Context()
	tunImg, _ := tunnelImages(t)
	f := &tunnelFixture{env: e, dns: &resolver{hosts: map[string][]netip.Addr{}}, keys: t.TempDir(),
		hubKey: key(t), famKey: key(t), home1Key: key(t), home2Key: key(t), wan: "fh-t42-wan-" + e.tag}
	psk, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	f.psk = psk
	// The family's home answers at its public address (home2Pub): the drop of a route without LAN is aimed at it.
	f.dns.hosts["home2.t42.invalid"] = []netip.Addr{netip.MustParseAddr(home2Pub)}
	wg := filepath.Join(t.TempDir(), "wireguard") // the Mac has no /sys: the VM's kernel has WireGuard built in
	require.NoError(t, os.Mkdir(wg, 0o700))
	f.opts = TunnelOptions{Image: tunImg, Every: 2 * time.Second, Grace: 10 * time.Second, GateTimeout: 20 * time.Second,
		Resolve: f.dns.resolve, Module: wg}
	f.useTunnels(f.opts)
	pins := &pinCheck{inner: tunnelEgress{t: f.rt.tun}}
	f.rt.SetWorkerEgress(pins)
	t.Cleanup(func() {
		if out, err := hostTool(context.Background(), tunnelWipe); err != nil {
			t.Logf("wipe the tunnels: %v: %s", err, out)
		}
	})
	e.standIns()
	e.cli("network", "create", "--label", testLabel+"="+e.tag, "--subnet", wanNet, f.wan)
	e.cli("run", "-d", "--name", "fh-t42-direct-"+e.tag, "--label", testLabel+"="+e.tag, "--network", "host",
		"--privileged", "-v", probeBin+":/probe:ro", "--entrypoint", "bash", toolImage, "-c", directScript)
	t.Cleanup(func() { _, _ = hostTool(context.Background(), "ip link del fht42d0 2>/dev/null || true") })
	f.home("home1", home1IP, f.home1Key, f.hubKey, "10.5.5.2", far1GW, &psk)
	home2 := f.home("home2", home2IP, f.home2Key, f.famKey, "10.5.5.3", far2GW, nil)
	pub, ok := e.exec(home2, "ip", "addr", "add", home2Pub+"/32", "dev", "lo")
	require.True(t, ok, pub)
	t.Cleanup(func() { _, _ = hostTool(context.Background(), "ip route del "+home2Pub+"/32 2>/dev/null || true") })
	pub, err = hostTool(ctx, "ip route replace "+home2Pub+"/32 via "+home2IP)
	require.NoError(t, err, pub)

	// The module with workers is behind the hub's tunnel as a whole; the other module is behind none.
	m := f.tunnelWorkerModule(moduleID("t42wm"))
	u := f.tunnelWorkerModule(moduleID("t42wu"))
	st := f.state(1, home1IP+":51820", tunnel.Route{Source: tunnel.ModuleSource(m.ID), Tunnel: "hub", KillSwitch: true})
	st.Tunnels = append(st.Tunnels, f.family())
	f.put(st)
	require.NoError(t, f.rt.Reconcile(ctx, nil))
	require.NoError(t, f.rt.Start(ctx, m))
	require.NoError(t, f.rt.Start(ctx, u))
	if !e.h.bridgeFiltered() {
		t.Skip("this host does not pass bridged traffic through iptables (bridge-nf-call-iptables): workers are " +
			"refused here, as they must be")
	}
	f.waitTunnel("hub", tunnel.StateUp, 60*time.Second)
	main := MainName(m.ID)
	assert.Equal(t, far1GW, f.sees(main, farIP), "the module's own process: the hub's tunnel")

	// The family put the module through its tunnel: the hub sends the worker's route in the state first, then
	// inline in the start. The worker exits through the family's home, never the hub's or the direct line.
	w1 := newWorkerID(t)
	r1 := workerRouteVia(w1, familyID, true)
	st.Generation, st.Routes = 2, append(st.Routes, r1)
	f.put(st)
	ip1 := f.worker(m, "probe", w1, &r1)
	assert.Equal(t, "rule, backstop, no container", pins.fact(w1),
		"its /32 was routed and pinned before its container was made")
	f.waitTunnel(familyID, tunnel.StateUp, 60*time.Second)
	name1 := WorkerName(m.ID, w1)
	require.Eventually(t, func() bool { return f.sees(name1, farIP) == far2GW }, 30*time.Second, time.Second,
		"the worker exits through the family's home")
	assert.False(t, e.reach(name1, directIP+":8080"), "never the direct line")
	assert.False(t, e.reach(name1, home2Pub+":"+homePort), "LAN off: nor its home's router itself")
	assert.Equal(t, far1GW, f.sees(main, farIP), "the family's tunnel beats the hub's for the worker alone")

	// The module's own LAN switch opens and closes the home network while the worker runs: the state's route takes
	// the new switch, the firewall follows within the daemon's round, and the worker's container is neither restarted
	// nor made again; its way out stays the family's home.
	before := e.inspect(name1).Container
	st.Routes[1].LAN, st.Generation = true, 3
	f.put(st)
	require.Eventually(t, func() bool { return e.reach(name1, home2Pub+":"+homePort) }, 30*time.Second, time.Second,
		"LAN on, live: its home's router")
	assert.True(t, e.reach(name1, lanIP+":8080"), "LAN on, live: its home's LAN")
	assert.Equal(t, far2GW, f.sees(name1, farIP), "the same way out")
	st.Routes[1].LAN, st.Generation = false, 4
	f.put(st)
	require.Eventually(t, func() bool { return !e.reach(name1, lanIP+":8080") }, 30*time.Second, time.Second,
		"LAN off, live: its home's LAN")
	assert.False(t, e.reach(name1, home2Pub+":"+homePort), "LAN off, live: nor its home's router")
	assert.Equal(t, far2GW, f.sees(name1, farIP), "the same way out")
	after := e.inspect(name1).Container
	assert.Equal(t, before.ID, after.ID, "the same container")
	assert.Equal(t, before.State.StartedAt, after.State.StartedAt, "never restarted")
	assert.True(t, after.State.Running)

	// Its own module's main process stays reachable on the bridge, and nothing else of the /24 is.
	got, ok := e.exec(name1, "/probe", "get", "http://"+main+":8080/")
	assert.True(t, ok, got)
	assert.Equal(t, "version main", got)
	assert.False(t, e.reach(name1, e.ipOn(e.hub, NetworkName(m.ID))+":8080"), "not the hub's address on the /24")

	// A worker of the same module without a route of its own goes as its module does: the hub's tunnel.
	w3 := newWorkerID(t)
	f.worker(m, "probe", w3, nil)
	require.Eventually(t, func() bool { return f.sees(WorkerName(m.ID, w3), farIP) == far1GW }, 30*time.Second,
		time.Second, "the module's /24: the hub's tunnel")

	// The kill switch on from the first instant: a worker that tries the direct line before anything else never
	// gets through, not even once.
	early := newWorkerID(t)
	re := workerRouteVia(early, familyID, true)
	st.Generation, st.Routes = 5, append(st.Routes, re)
	f.put(st)
	f.worker(m, "early", early, &re)
	assert.Equal(t, "rule, backstop, no container", pins.fact(early))
	earlyName := WorkerName(m.ID, early)
	require.Eventually(t, func() bool { return !e.inspect(earlyName).Container.State.Running }, 30*time.Second,
		time.Second, "the early worker ends by itself")
	logs := e.cli("logs", earlyName)
	assert.Contains(t, logs, "fail:", "its tries failed")
	for line := range strings.Lines(logs) {
		assert.NotEqual(t, "ok", strings.TrimSpace(line), "not one request went direct: %s", logs)
	}

	// A module the family did not put through its tunnel: its worker goes direct, as the module does.
	w2 := newWorkerID(t)
	f.worker(u, "probe", w2, nil)
	name2 := WorkerName(u.ID, w2)
	require.Eventually(t, func() bool { return f.sees(name2, directIP) == directGW }, 30*time.Second, time.Second,
		"the server's own line")
	assert.Equal(t, "", f.sees(name2, farIP), "no tunnel")
	assert.Equal(t, "no container", pins.fact(w2), "no rule of its own")
	// The positive control of the early worker: the same command, direct, gets through at once.
	direct := newWorkerID(t)
	f.worker(u, "early", direct, nil)
	directName := WorkerName(u.ID, direct)
	require.Eventually(t, func() bool { return !e.inspect(directName).Container.State.Running }, 30*time.Second,
		time.Second, "the direct early worker ends by itself")
	assert.Contains(t, e.cli("logs", directName), "ok\n", "a direct worker reaches the direct target from its start")

	// The kill switch holds without the daemon: with the daemon paused and the worker's ip rule deleted, its backstop
	// in FAMILY-HUB-TUN still drops what it sends, also through its module's tunnel. The backstop is what holds it:
	// deleted too, the worker leaves by its module's way. The daemon, back, puts both again.
	daemon := "fh-tunnel-" + e.h.stackID()
	e.cli("pause", daemon)
	out, err := hostTool(ctx, "ip rule del from "+ip1+"/32 priority 9100")
	require.NoError(t, err, out)
	rules, err := hostTool(ctx, "ip rule show")
	require.NoError(t, err, rules)
	require.NotContains(t, rules, "from "+ip1+" lookup", "the worker's rule is gone")
	assert.Equal(t, "", f.sees(name1, farIP), "the backstop drops it: not through the family's tunnel, nor the hub's")
	assert.False(t, e.reach(name1, directIP+":8080"), "nor direct")
	out, err = hostTool(ctx, "iptables -D FAMILY-HUB-TUN -s "+ip1+"/32 -j DROP")
	require.NoError(t, err, out)
	assert.Equal(t, far1GW, f.sees(name1, farIP), "without the backstop it would leave by its module's way")
	e.cli("unpause", daemon)
	require.Eventually(t, func() bool { return f.sees(name1, farIP) == far2GW }, 30*time.Second, time.Second,
		"the daemon puts the rule and the backstop back")
	out, err = hostTool(ctx, "ip rule show; iptables -S FAMILY-HUB-TUN")
	require.NoError(t, err, out)
	assert.Contains(t, out, "from "+ip1+" lookup")
	assert.Contains(t, out, "-A FAMILY-HUB-TUN -s "+ip1+"/32 -j DROP")

	// A tunnel that drops out of the state while its workers run: the worker with the kill switch is held in the
	// blackhole and reaches nothing, neither a tunnel nor the direct line, only its own main process, until it is
	// gone; one without the kill switch goes its module's way (the positive control). That one has LAN on: its home's
	// LAN and its home's router itself, through the tunnel.
	w5 := newWorkerID(t)
	r5 := workerRouteVia(w5, familyID, false)
	r5.LAN = true
	st.Generation, st.Routes = 6, append(st.Routes, r5)
	f.put(st)
	f.worker(m, "probe", w5, &r5)
	name5 := WorkerName(m.ID, w5)
	require.Eventually(t, func() bool { return f.sees(name5, farIP) == far2GW }, 30*time.Second, time.Second)
	assert.True(t, e.reach(name5, lanIP+":8080"), "LAN on: its home's LAN")
	assert.True(t, e.reach(name5, home2Pub+":"+homePort), "LAN on: its home's router itself, through the tunnel")
	// The family's tunnel left out at the hub (its profile does not open, say): its routes come, to a tunnel the
	// state does not hold.
	f.put(f.state(7, home1IP+":51820", st.Routes...))
	require.Eventually(t, func() bool { return f.sees(name5, farIP) == far1GW }, 30*time.Second, time.Second,
		"without the kill switch: its module's way, the hub's tunnel")
	heldNowhere := func(why string) {
		t.Helper()
		assert.Equal(t, "", f.sees(name1, farIP), "%s: no tunnel", why)
		assert.False(t, e.reach(name1, directIP+":8080"), "%s: never direct", why)
		got, ok := e.exec(name1, "/probe", "get", "http://"+main+":8080/")
		assert.True(t, ok, got)
		assert.Equal(t, "version main", got, "%s: its own main process still", why)
		out, err := hostTool(ctx, "ip rule show")
		require.NoError(t, err, out)
		assert.Contains(t, out, "from "+ip1+" lookup 47065", "%s: the blackhole's table", why)
	}
	require.Eventually(t, func() bool {
		out, _ := hostTool(ctx, "ip rule show")
		return strings.Contains(out, "from "+ip1+" lookup 47065")
	}, 30*time.Second, time.Second, "the worker goes into the blackhole")
	heldNowhere("the tunnel left out")
	// The tunnel removed: the hub sends neither it nor the worker's route; the worker stays held while it runs.
	f.put(f.state(8, home1IP+":51820", st.Routes[0]))
	time.Sleep(3 * f.opts.Every)
	heldNowhere("the tunnel removed")
	assert.Equal(t, far1GW, f.sees(name5, farIP))

	// The worker goes: its /32 rule and its rules in FAMILY-HUB-TUN and FAMILY-HUB-WRK go with it, and the state the
	// hub sends without it changes nothing more.
	require.NoError(t, f.rt.DeleteWorker(ctx, w1))
	require.Eventually(t, func() bool {
		out, err := hostTool(ctx, "ip rule show; iptables -S FAMILY-HUB-TUN")
		return err == nil && !strings.Contains(out, " "+ip1+" ") && !strings.Contains(out, ip1+"/32")
	}, 30*time.Second, time.Second, "the worker's /32 is no longer routed")
	assert.NotContains(t, e.show(), ip1+"/32", "nor in the workers' chain")
	st.Generation, st.Routes = 9, []tunnel.Route{st.Routes[0], re}
	f.put(st)
	assert.Equal(t, directGW, f.sees(name2, directIP), "the others are as they were")
	assert.Equal(t, far1GW, f.sees(WorkerName(m.ID, w3), farIP))

	for _, s := range []jobs.Spec{m, u} {
		require.NoError(t, f.rt.Stop(ctx, s))
	}
	f.put(tunnel.State{Generation: 10})
	require.Eventually(t, func() bool {
		_, err := dockerAPI.ContainerInspect(ctx, daemon, client.ContainerInspectOptions{})
		return err != nil
	}, 60*time.Second, time.Second, "the daemon goes once it reported the host clean")
}
