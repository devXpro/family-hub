package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// testHost is the peer's hostname in the tests' states.
const testHost = "vpn.example.net"

// resolver is a fake DNS for testHost: the test sets its answer.
type resolver struct {
	mu    sync.Mutex
	hosts map[string][]netip.Addr
	asked []string
	slow  map[string]chan struct{} // a host whose answer waits until its channel is closed
}

// set makes testHost resolve to addrs; none: it does not resolve.
func (r *resolver) set(addrs ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var as []netip.Addr
	for _, a := range addrs {
		as = append(as, netip.MustParseAddr(a))
	}
	if len(as) == 0 {
		delete(r.hosts, testHost)
		return
	}
	r.hosts[testHost] = as
}

func (r *resolver) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	r.asked = append(r.asked, host)
	gate := r.slow[host]
	r.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	as, ok := r.hosts[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	return as, nil
}

// times counts the lookups of testHost.
func (r *resolver) times() int { return r.timesOf(testHost) }

// timesOf counts the lookups of host.
func (r *resolver) timesOf(host string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, h := range r.asked {
		if h == host {
			n++
		}
	}
	return n
}

// tenv is a unit env with tunnels: a fake resolver, a WireGuard module that exists, short timeouts, and rounds the
// test runs itself.
type tenv struct {
	*uenv
	dns    *resolver
	wgPath string // the path that says WireGuard is there
	priv   wgtypes.Key
}

func newTunnelUnit(t *testing.T) *tenv {
	t.Helper()
	e := &tenv{dns: &resolver{hosts: map[string][]netip.Addr{}}, wgPath: filepath.Join(t.TempDir(), "wireguard")}
	require.NoError(t, os.Mkdir(e.wgPath, 0o700))
	e.uenv = newUnit(t, func(c *Config) {
		c.Tunnels = TunnelOptions{Every: -1, GateTimeout: time.Second, Resolve: e.dns.resolve, Module: e.wgPath}
	})
	k, err := wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	e.priv = k
	e.dns.set("198.51.100.7")
	return e
}

func peerKey(t *testing.T) string {
	t.Helper()
	k, err := wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	return k.PublicKey().String()
}

// state is a desired state with the hub tunnel and the given routes.
func (e *tenv) state(gen int64, routes ...tunnel.Route) tunnel.State {
	return tunnel.State{Generation: gen,
		Tunnels: []tunnel.Tunnel{{ID: "hub", Type: "wireguard", WireGuard: &tunnel.WireGuard{
			PrivateKey: e.priv.String(), Address: "10.5.5.2/32",
			Peer: tunnel.Peer{PublicKey: peerKey(e.t), Endpoint: "vpn.example.net:51820"},
		}}},
		Routes: routes}
}

func (e *tenv) put(s tunnel.State) {
	e.t.Helper()
	ack, err := e.rt.PutTunnels(e.t.Context(), s)
	require.NoError(e.t, err)
	assert.Equal(e.t, s.Generation, ack.Generation)
}

func (e *tenv) config() tunnel.Config {
	e.t.Helper()
	var c tunnel.Config
	require.NoError(e.t, tunnel.ReadJSON(filepath.Join(e.stack, dirTunnel, tunnel.ConfigFile), &c))
	return c
}

func (e *tenv) daemonBox() *fakeContainer { return e.d.byName("fh-tunnel-" + e.h.stackID()) }

// answer writes the status the daemon would write for the config in place: every tunnel up, every route in its
// tunnel and pinned with the kill switch on, as edit leaves it.
func (e *tenv) answer(edit func(c tunnel.Config, st *tunnel.DaemonStatus)) {
	e.t.Helper()
	// The round that wrote the config may still be starting the daemon (a start moves the old status aside first).
	require.Eventually(e.t, func() bool {
		b := e.daemonBox()
		return b != nil && e.d.isRunning(b.name)
	}, 5*time.Second, 10*time.Millisecond, "the daemon runs")
	c := e.config()
	box := e.daemonBox()
	now := time.Now().UTC()
	st := tunnel.DaemonStatus{Version: tunnel.FileVersion, Instance: instanceOf(box.cfg.Cmd), Seq: c.Seq,
		Generation: c.Generation, At: now, Available: true, Clean: c.Empty()}
	for _, tc := range c.Tunnels {
		st.Tunnels = append(st.Tunnels, tunnel.LinkReport{ID: tc.ID, Iface: tunnel.Iface(tc.N), State: tunnel.StateUp,
			AppliedAt: now, LatestHandshake: &now})
	}
	for _, r := range c.Routes {
		st.Routes = append(st.Routes, tunnel.RouteReport{Source: r.Source, Tunnel: r.Tunnel, Via: tunnel.ViaTunnel,
			Pinned: r.KillSwitch, Since: now})
	}
	if edit != nil {
		edit(c, &st)
	}
	require.NoError(e.t, tunnel.WriteJSON(filepath.Join(e.stack, dirTunnel, tunnel.StatusFile), st))
}

func (e *tenv) round() { e.rt.tun.round(e.t.Context()) }

func (e *tenv) runtimeJSON() string {
	e.t.Helper()
	raw, err := os.ReadFile(filepath.Join(e.stack, "data", "deployer", StoreFile))
	require.NoError(e.t, err)
	return string(raw)
}

func (e *tenv) tunnelsJSON() string {
	e.t.Helper()
	raw, err := os.ReadFile(filepath.Join(e.stack, "data", "deployer", TunnelsFile))
	require.NoError(e.t, err)
	return string(raw)
}

// stepClock gives the runtime a clock that moves only when the test calls the func it returns: the endpoints'
// lookups (at most one a round interval) and the guard follow it.
func (e *tenv) stepClock() func(time.Duration) {
	var mu sync.Mutex
	now := time.Now()
	e.rt.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	return func(d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(d)
	}
}

func (e *tenv) record() *tunnelRecord {
	e.t.Helper()
	rec, err := e.rt.tun.record()
	require.NoError(e.t, err)
	return rec
}

// With no tunnel the host is exactly what it is without the feature: no daemon, no file, no --tun, nothing in
// runtime.json; a state without tunnels keeps only its generation, in tunnels.json.
func TestTunnelsNoOp(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	s := e.module("plain", "a", nil)
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.Start(ctx, s))
	e.round()
	e.rt.tun.guard(ctx)
	assert.NotContains(t, e.h.fwArgs, "--tun")
	assert.Zero(t, e.countCalls("create fh-tunnel-"))
	assert.NoDirExists(t, filepath.Join(e.stack, dirTunnel))
	assert.NoFileExists(t, filepath.Join(e.stack, "data", "deployer", TunnelsFile))
	before := e.runtimeJSON()
	assert.NotContains(t, before, "tunnels")
	st := e.rt.Tunnels(ctx)
	assert.Equal(t, tunnel.Status{AppliedGeneration: new(int64), Available: true, Tunnels: []tunnel.LinkStatus{},
		Routes: []tunnel.RouteStatus{}}, st)

	e.put(tunnel.State{Generation: 3})
	e.round()
	require.NoError(t, e.h.applyFirewall(ctx, true))
	assert.NotContains(t, e.h.fwArgs, "--tun")
	assert.Zero(t, e.countCalls("create fh-tunnel-"))
	assert.NoDirExists(t, filepath.Join(e.stack, dirTunnel))
	assert.Equal(t, int64(3), e.rt.Tunnels(ctx).Generation, "the hub sees its generation kept")
	assert.Contains(t, e.tunnelsJSON(), `"generation": 3`)
	assert.Equal(t, before, e.runtimeJSON(), "runtime.json never holds the tunnels: an older deployer reads it as before")
	require.NoError(t, e.rt.Stop(ctx, s))
	require.NoError(t, e.rt.Start(ctx, s), "a start without a route waits for nothing")
}

func TestPutTunnels(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	s := e.state(42, tunnel.Route{Source: tunnel.ModuleSource("librus"), Tunnel: "hub", KillSwitch: true})
	psk, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	s.Tunnels[0].WireGuard.Peer.PresharedKey = psk.String()
	e.put(s)

	keyFile := filepath.Join(e.stack, dirTunnel, tunnel.KeysDir, "hub.json")
	fi, err := os.Stat(keyFile)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	var keys tunnel.Keys
	require.NoError(t, tunnel.ReadJSON(keyFile, &keys))
	assert.Equal(t, tunnel.Keys{PrivateKey: e.priv.String(), PresharedKey: psk.String()}, keys)
	js := e.tunnelsJSON()
	assert.NotContains(t, js, e.priv.String(), "tunnels.json never holds a key")
	assert.NotContains(t, js, psk.String())
	assert.Contains(t, js, `"generation": 42`)
	fi, err = os.Stat(filepath.Join(e.stack, "data", "deployer", TunnelsFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	assert.NoFileExists(t, filepath.Join(e.stack, "data", "deployer", StoreFile), "a PUT never writes runtime.json")
	rec := e.record()
	assert.Equal(t, map[string]int{"hub": 1}, rec.N)
	assert.Empty(t, rec.State.Tunnels[0].WireGuard.PrivateKey)

	// The same state again: fine; another one under its generation, or an older one: a conflict.
	_, err = e.rt.PutTunnels(ctx, s)
	require.NoError(t, err)
	other := s
	other.Routes = nil
	_, err = e.rt.PutTunnels(ctx, other)
	require.ErrorIs(t, err, core.ErrConflict)
	other.Generation = 41
	_, err = e.rt.PutTunnels(ctx, other)
	require.ErrorIs(t, err, core.ErrConflict)
	assert.Equal(t, int64(42), e.record().Generation)

	// Refused whole: a bad state. An address this host may not take is no such thing: that tunnel alone is in error
	// (TestTunnelRefusals).
	bad := e.state(43)
	bad.Tunnels[0].Type = "openvpn"
	_, err = e.rt.PutTunnels(ctx, bad)
	require.ErrorIs(t, err, tunnel.ErrInvalid)

	// A second tunnel takes the next number; removing the first frees its key file and keeps the other's number.
	two := e.state(44)
	two.Tunnels = append(two.Tunnels, tunnel.Tunnel{ID: "f-0123456789abcdef", Type: "wireguard",
		WireGuard: &tunnel.WireGuard{PrivateKey: e.priv.String(), Address: "10.5.5.3/32",
			Peer: tunnel.Peer{PublicKey: peerKey(t), Endpoint: "198.51.100.8:51820"}}})
	e.put(two)
	assert.Equal(t, map[string]int{"hub": 1, "f-0123456789abcdef": 2}, e.record().N)
	one := two
	one.Generation = 45
	one.Tunnels = two.Tunnels[1:]
	e.put(one)
	assert.Equal(t, map[string]int{"f-0123456789abcdef": 2}, e.record().N)
	assert.NoFileExists(t, keyFile)
	assert.FileExists(t, filepath.Join(e.stack, dirTunnel, tunnel.KeysDir, "f-0123456789abcdef.json"))

	// A number out of range, another version, a field this deployer does not know: damaged.
	for _, damage := range [][2]string{
		{`"f-0123456789abcdef": 2`, `"f-0123456789abcdef": 99`},
		{`"version": 1`, `"version": 2`},
		{`"version": 1`, `"version": 1, "extra": true`},
	} {
		path := filepath.Join(t.TempDir(), TunnelsFile)
		require.NoError(t, os.WriteFile(path, []byte(strings.Replace(e.tunnelsJSON(), damage[0], damage[1], 1)), 0o600))
		_, err = readTunnels(path)
		assert.ErrorContains(t, err, "damaged", damage[1])
	}
}

// A damaged tunnels.json fails closed: it might hold a kill-switch route for any module, so none starts, is revived or
// unpaused, the firewall keeps its jump and the hub reads "not available"; the hub's next state replaces it.
func TestTunnelsDamagedRecord(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	s := e.module("plain", "a", nil)
	path := filepath.Join(e.stack, "data", "deployer", TunnelsFile)
	require.NoError(t, os.WriteFile(path, []byte(`{"version": 1, "generation": `), 0o600))

	err := e.rt.Start(ctx, s)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "module:plain does not start while the tunnels' record cannot be read")
	assert.Nil(t, e.d.byName(MainName("plain")))
	assert.True(t, e.rt.tun.holds("plain"))
	assert.True(t, e.h.tunnelsActive(), "the firewall keeps its jump to the tunnels' chain")
	st := e.rt.Tunnels(ctx)
	assert.False(t, st.Available)
	assert.Contains(t, st.Reason, "cannot be read")
	_, err = e.rt.CheckTunnel(ctx, "hub")
	require.Error(t, err)

	e.put(e.state(7))
	rec := e.record()
	assert.Equal(t, int64(7), rec.Generation)
	assert.True(t, rec.Active, "the host may hold tunnels the damaged record named")
	require.NoError(t, e.rt.Start(ctx, s), "a module without a route starts again")
}

// A PUT and a round each change their own part of the record: neither writes the other's back.
func TestTunnelRecordUpdates(t *testing.T) {
	e := newTunnelUnit(t)
	require.NoError(t, e.rt.Reconcile(t.Context(), nil))
	e.put(e.state(1))
	e.round()
	e.answer(nil)
	// A new state arrives while a round has the old one in hand: the round's write of the applied generation must not
	// bring the old state back.
	e.put(e.state(2, tunnel.Route{Source: tunnel.ModuleSource("librus"), Tunnel: "hub"}))
	e.round()
	rec := e.record()
	assert.Equal(t, int64(2), rec.Generation)
	assert.Len(t, rec.State.Routes, 1)
	assert.True(t, rec.Active)
}

// A round turns the record into the daemon's config, starts the daemon in its box, and the firewall jumps to the
// tunnels' chain.
func TestTunnelsRound(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	e.put(e.state(7,
		tunnel.Route{Source: tunnel.ModuleSource("librus"), Tunnel: "hub", KillSwitch: true},
		tunnel.Route{Source: tunnel.ModuleSource("school"), Tunnel: "hub", LAN: true},
		tunnel.Route{Source: tunnel.WorkerSource("w-0123456789abcdef"), Tunnel: "hub"},
	))
	librus := e.module("librus", "a", nil)
	require.NoError(t, e.h.ensureNetwork(ctx, moduleNetworks(librus.ID, false)[0]))
	require.NoError(t, e.h.attachHub(ctx, librus.ID))
	e.d.mu.Lock()
	e.d.containerLocked("fh-hub").nets[NetworkName("librus")].IPAddress = netip.MustParseAddr("10.231.0.3")
	e.d.mu.Unlock()
	e.round()

	assert.Contains(t, e.h.fwArgs, "--tun", "the firewall jumps to FAMILY-HUB-TUN")
	c := e.config()
	assert.Equal(t, uint64(1), c.Seq)
	assert.Equal(t, int64(7), c.Generation)
	assert.Equal(t, DefaultSubnetPool, c.Pool)
	require.Len(t, c.Tunnels, 1)
	assert.Equal(t, tunnel.LinkConfig{ID: "hub", N: 1, Address: netip.MustParsePrefix("10.5.5.2/32"), MTU: 1420,
		PublicKey: e.record().State.Tunnels[0].WireGuard.Peer.PublicKey, Endpoint: "198.51.100.7:51820",
		Keepalive: 25}, c.Tunnels[0])
	sub, err := e.h.store.Subnets()
	require.NoError(t, err)
	librusNet := sub[NetworkName("librus")]
	assert.Equal(t, []tunnel.RouteConfig{{Source: librusNet, Kind: tunnel.KindModule, Tunnel: "hub", KillSwitch: true,
		Owner: "librus"}}, c.Routes, "a module without a network and a worker the workers do not know are left out: pending")
	assert.Contains(t, c.Exclude, DefaultSubnetPool)
	assert.Contains(t, c.Exclude, netip.MustParsePrefix("172.17.0.0/16"), "Docker's networks")
	assert.Contains(t, c.Exclude, netip.MustParsePrefix("192.168.65.7/32"), "a private resolver")
	assert.True(t, slices.IsSortedFunc(c.Exclude, comparePrefix) && len(slices.Compact(slices.Clone(c.Exclude))) == len(c.Exclude),
		"sorted and once each: Docker lists its networks in no fixed order, and the config must not change with it")
	assert.Equal(t, []netip.Addr{netip.MustParseAddr("10.231.0.3")}, c.ExcludeFrom, "the hub's own address there")
	assert.Equal(t, tunnel.DefaultCheckURL, c.CheckURL)

	box := e.daemonBox()
	require.NotNil(t, box)
	assert.Equal(t, network.NetworkHost, string(box.host.NetworkMode))
	assert.Equal(t, []string{"ALL"}, box.host.CapDrop)
	assert.Equal(t, []string{"NET_ADMIN", "NET_RAW"}, box.host.CapAdd)
	assert.False(t, box.host.Privileged)
	assert.True(t, box.host.ReadonlyRootfs)
	assert.Equal(t, []string{"no-new-privileges:true"}, box.host.SecurityOpt)
	assert.Equal(t, "no", string(box.host.RestartPolicy.Name))
	require.Len(t, box.host.Mounts, 1, "the tunnel directory only: no Docker socket, no stack folder")
	assert.Equal(t, "/srv/stack/"+dirTunnel, box.host.Mounts[0].Source)
	assert.Equal(t, tunnel.DaemonDir, box.host.Mounts[0].Target)
	assert.Equal(t, "0:0", box.cfg.User)
	assert.Equal(t, []string{TunnelCommand}, box.cfg.Entrypoint)
	assert.Equal(t, "sha256:deployer-image", box.cfg.Image, "the helpers' image")
	assert.Equal(t, RoleTunnel, box.cfg.Labels[LabelRole])
	assert.Len(t, instanceOf(box.cfg.Cmd), 16)
	assert.True(t, e.record().Active)

	// Nothing changed: the config stays as it is, and so does the daemon.
	e.round()
	assert.Equal(t, uint64(1), e.config().Seq)
	assert.Equal(t, 1, e.countCalls("create fh-tunnel-"))

	// The workers know the worker now: its /32 comes in.
	e.rt.SetWorkerLookup(workers{"w-0123456789abcdef": netip.MustParseAddr("10.231.0.130")})
	e.round()
	c = e.config()
	assert.Equal(t, uint64(2), c.Seq)
	assert.Contains(t, c.Routes, tunnel.RouteConfig{Source: netip.MustParsePrefix("10.231.0.130/32"),
		Kind: tunnel.KindWorker, Tunnel: "hub", Owner: "w-0123456789abcdef"})

	// Reconcile leaves the daemon alone.
	require.NoError(t, e.rt.Reconcile(ctx, []jobs.Spec{librus}))
	assert.NotNil(t, e.daemonBox())

	// A new image of the deployer: the daemon's container is made again.
	e.d.addImage("sha256:deployer-image-2", "0")
	e.h.mu.Lock()
	e.h.self.Image = "sha256:deployer-image-2"
	e.h.mu.Unlock()
	e.round()
	assert.Equal(t, "sha256:deployer-image-2", e.daemonBox().cfg.Image)
	assert.Equal(t, 2, e.countCalls("create fh-tunnel-"))

	// It stopped: it starts again, with a backoff.
	e.d.exit(e.daemonBox().name, 1)
	e.round()
	assert.True(t, e.daemonBox().running)
	assert.Contains(t, e.logged(zapcore.WarnLevel), "started the tunnel daemon again")
	e.d.exit(e.daemonBox().name, 1)
	e.round()
	assert.False(t, e.daemonBox().running, "not before its backoff")
}

// workers is a fake WorkerLookup.
type workers map[string]netip.Addr

func (w workers) WorkerIP(id string) (netip.Addr, bool) {
	a, ok := w[id]
	return a, ok
}

// startAsync runs Start in the background and returns its result channel.
func (e *tenv) startAsync(s jobs.Spec) <-chan error {
	done := make(chan error, 1)
	go func() { done <- e.rt.Start(context.Background(), s) }()
	return done
}

// waitRoute waits until the config holds a route for the module's network.
func (e *tenv) waitRoute(id string) {
	e.t.Helper()
	require.Eventually(e.t, func() bool {
		var c tunnel.Config
		if err := tunnel.ReadJSON(filepath.Join(e.stack, dirTunnel, tunnel.ConfigFile), &c); err != nil {
			return false
		}
		sub, err := e.h.store.Subnets()
		if err != nil {
			return false
		}
		for _, r := range c.Routes {
			if r.Source == sub[NetworkName(id)] {
				return true
			}
		}
		return false
	}, 5*time.Second, 20*time.Millisecond)
}

// A module whose route has the kill switch on starts only once the daemon reports its route pinned; without that it
// does not start at all. With the kill switch off it waits as well, and starts direct after the timeout.
func TestTunnelGate(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	ks := e.module("librus", "a", nil)
	off := e.module("school", "b", nil)
	e.put(e.state(1,
		tunnel.Route{Source: tunnel.ModuleSource("librus"), Tunnel: "hub", KillSwitch: true},
		tunnel.Route{Source: tunnel.ModuleSource("school"), Tunnel: "hub"}))

	done := e.startAsync(ks)
	e.waitRoute("librus")
	select {
	case err := <-done:
		t.Fatalf("started before its route was pinned: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	assert.Nil(t, e.d.byName(MainName("librus")), "nothing of it runs yet")
	e.answer(nil)
	require.NoError(t, <-done)
	assert.True(t, e.d.byName(MainName("librus")).running)

	// The daemon reports it not pinned: the start fails, and creates nothing.
	require.NoError(t, e.rt.Stop(ctx, ks))
	require.NoError(t, e.rt.Remove(ctx, ks, false))
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) {
		for i := range st.Routes {
			st.Routes[i].Pinned = false
		}
	})
	err := e.rt.Start(ctx, ks)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "module:librus does not start: its route's kill switch is on")
	assert.Nil(t, e.d.byName(MainName("librus")))

	// The kill switch off: no rules within the timeout, a warning, and it starts.
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) { st.Routes = nil })
	require.NoError(t, e.rt.Start(ctx, off))
	assert.Contains(t, e.logged(zapcore.WarnLevel), "starts without its tunnel: its route's kill switch is off and "+
		"the tunnel daemon did not report its rules in place within 1s")

	// Without WireGuard on the host the kill-switch route refuses at once.
	require.NoError(t, os.Remove(e.wgPath))
	err = e.rt.Start(ctx, ks)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "modprobe wireguard")
}

// A module that runs with a kill-switch route that stays unpinned is paused, and runs again once it is pinned. The
// firewall's own resume leaves it paused meanwhile, and the supervisor restarts none of its containers.
func TestTunnelGuard(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	now := time.Now()
	e.rt.now = func() time.Time { return now }
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	ks := e.module("librus", "a", nil)
	plain := e.module("plain", "b", nil)
	require.NoError(t, e.rt.Start(ctx, ks))
	require.NoError(t, e.rt.Start(ctx, plain))

	// A new state puts the running module behind its tunnel, with the kill switch on, but nothing pins it.
	e.put(e.state(2, tunnel.Route{Source: tunnel.ModuleSource("librus"), Tunnel: "hub", KillSwitch: true}))
	e.round()
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) { st.Routes[0].Pinned = false })
	e.rt.tun.readStatus()
	assert.True(t, e.rt.tun.holds("librus"))
	assert.False(t, e.rt.tun.holds("plain"))
	e.rt.tun.guard(ctx)
	assert.True(t, e.d.byName(MainName("librus")).running, "not before GateTimeout")
	now = now.Add(time.Second)
	e.rt.tun.guard(ctx)
	assert.True(t, e.d.byName(MainName("librus")).paused, "paused once it stayed unpinned")
	assert.False(t, e.d.byName(MainName("plain")).paused)
	assert.Contains(t, e.logged(zapcore.ErrorLevel), "a module's kill-switch route is not pinned: its containers are paused until it is")

	// The firewall's resume does not unpause it, and a crashed container of it is not restarted.
	e.rt.resumeModules(ctx)
	assert.True(t, e.d.byName(MainName("librus")).paused)
	before := e.countCalls("start " + MainName("librus"))
	e.rt.revive(ctx, ks)
	assert.Equal(t, before, e.countCalls("start "+MainName("librus")))

	// Pinned: it runs again.
	e.answer(nil)
	e.rt.tun.readStatus()
	e.rt.tun.guard(ctx)
	assert.False(t, e.d.byName(MainName("librus")).paused)
	assert.False(t, e.rt.tun.holds("librus"))

	// A report of a config before the one in which the route last changed, or with an error of the route's own, pins
	// nothing.
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) { st.Seq-- })
	e.rt.tun.readStatus()
	assert.True(t, e.rt.tun.holds("librus"), "a report of an older config")
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) {
		st.Routes[0].Error = "add the ip rule 9200: operation not permitted"
	})
	e.rt.tun.readStatus()
	assert.True(t, e.rt.tun.holds("librus"), "an error of the route's own")
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) { st.Error = "list the main table: no buffer space" })
	e.rt.tun.readStatus()
	assert.False(t, e.rt.tun.holds("librus"), "a failure of the daemon's that is not the route's")
	e.answer(nil)
	e.rt.tun.readStatus()
	assert.False(t, e.rt.tun.holds("librus"))

	// The daemon's container is gone: after GateTimeout the module is paused again (fail closed).
	e.d.drop(e.daemonBox().name)
	e.d.addImage("sha256:missing", "0")
	e.rt.tun.o.Image = "no-such-image"
	e.round()
	e.rt.tun.readStatus()
	e.rt.tun.guard(ctx)
	now = now.Add(2 * time.Second)
	e.rt.tun.guard(ctx)
	assert.True(t, e.d.byName(MainName("librus")).paused)

	// The hub turns the kill switch off: the guard lets it run again.
	e.put(e.state(3, tunnel.Route{Source: tunnel.ModuleSource("librus"), Tunnel: "hub"}))
	e.rt.tun.guard(ctx)
	assert.False(t, e.d.byName(MainName("librus")).paused)
}

// The status the hub reads: per tunnel the daemon's report, per route its state from where its rule sends the
// traffic and how its tunnel is, pending until its source runs, an error for a route that cannot be applied.
func TestTunnelStatus(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	step := e.stepClock()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	var unknown tunnel.Source
	require.NoError(t, unknown.UnmarshalJSON([]byte(`{"family": "f-1"}`)))
	e.put(e.state(5,
		tunnel.Route{Source: tunnel.ModuleSource("librus"), Tunnel: "hub", KillSwitch: true},
		tunnel.Route{Source: tunnel.ModuleSource("school"), Tunnel: "hub"},
		tunnel.Route{Source: tunnel.ModuleSource("notes"), Tunnel: "hub"},
		tunnel.Route{Source: unknown, Tunnel: "hub"},
		tunnel.Route{Source: tunnel.ModuleSource("gone"), Tunnel: "f-0123456789abcdef"},
	))
	st := e.rt.Tunnels(ctx)
	assert.Equal(t, int64(5), st.Generation)
	assert.True(t, st.Available)
	require.Len(t, st.Tunnels, 1)
	assert.Equal(t, tunnel.StateApplying, st.Tunnels[0].State)
	assert.Equal(t, "fhwg-1", st.Tunnels[0].Interface)
	assert.Contains(t, st.Tunnels[0].Error, "the tunnel daemon is not running yet")
	assert.Equal(t, deployapi.TunnelCodeError, st.Tunnels[0].Code)

	for _, id := range []string{"librus", "school"} {
		done := e.startAsync(e.module(id, "a", nil))
		e.waitRoute(id)
		e.answer(nil)
		require.NoError(t, <-done)
	}
	hs := time.Date(2026, 12, 21, 20, 15, 2, 0, time.UTC)
	down := hs.Add(4 * time.Minute)
	e.answer(func(c tunnel.Config, st *tunnel.DaemonStatus) {
		st.Tunnels[0].State, st.Tunnels[0].LatestHandshake, st.Tunnels[0].DownSince = tunnel.StateDown, &hs, &down
		st.Tunnels[0].RxBytes, st.Tunnels[0].TxBytes = 123456, 65432
		for i, r := range st.Routes {
			if !c.Routes[i].KillSwitch {
				st.Routes[i].Via = tunnel.ViaDirect
			}
			_ = r
		}
	})
	e.rt.tun.readStatus()
	st = e.rt.Tunnels(ctx)
	assert.Equal(t, tunnel.LinkStatus{ID: "hub", Interface: "fhwg-1", State: tunnel.StateDown,
		LatestHandshake: deployapi.NullTime{Time: hs}, DownSince: deployapi.NullTime{Time: down}, RxBytes: 123456,
		TxBytes: 65432}, st.Tunnels[0])
	states := []string{}
	for _, r := range st.Routes {
		states = append(states, r.State)
	}
	assert.Equal(t, []string{tunnel.RouteBlocked, tunnel.RouteDirect, tunnel.RoutePending, tunnel.RouteError,
		tunnel.RouteError}, states)
	assert.Contains(t, st.Routes[3].Error, "unknown source kind")
	assert.Contains(t, st.Routes[4].Error, `no tunnel "f-0123456789abcdef"`)
	for i, r := range st.Routes {
		want := ""
		if r.Error != "" {
			want = deployapi.RouteCodeRefused
		}
		assert.Equal(t, want, r.Code, i)
	}
	raw, err := json.Marshal(st.Routes[3].Source)
	require.NoError(t, err)
	assert.JSONEq(t, `{"family": "f-1"}`, string(raw), "the source comes back as it was sent")
	since := st.Routes[0].Since
	assert.False(t, since.IsZero())
	assert.Equal(t, since, e.rt.Tunnels(ctx).Routes[0].Since, "since stays while the state does")

	// The endpoint cannot be resolved: the error says so, the last address stays in use.
	e.dns.set()
	step(time.Minute)
	e.round()
	st = e.rt.Tunnels(ctx)
	assert.Contains(t, st.Tunnels[0].Error, "cannot resolve vpn.example.net")
	assert.Equal(t, deployapi.TunnelCodeEndpointUnresolved, st.Tunnels[0].Code)
	assert.Equal(t, "198.51.100.7:51820", e.config().Tunnels[0].Endpoint)

	// No WireGuard on the host: not available, with the reason, and every tunnel and route an error.
	require.NoError(t, os.Remove(e.wgPath))
	st = e.rt.Tunnels(ctx)
	assert.False(t, st.Available)
	assert.Contains(t, st.Reason, "modprobe wireguard")
	assert.Equal(t, tunnel.StateError, st.Tunnels[0].State)
	assert.Equal(t, deployapi.TunnelCodeEndpointUnresolved, st.Tunnels[0].Code,
		"its name still does not resolve, which a person can do something about: that code comes first")
	assert.Equal(t, tunnel.RouteError, st.Routes[0].State)
	assert.Equal(t, deployapi.RouteCodeError, st.Routes[0].Code)
}

// TestTunnelErrorsClearOnceUp: an error that no longer holds goes once the tunnel is up. The daemon's silence is
// measured on the runtime's own clock: after a host's wall clock stepped by minutes (a laptop's Docker VM that slept),
// the report read a moment ago is no silence, whatever its At says. A daemon that does fall silent is said so, and
// that goes at its next report. A lookup of the peer's name that failed while the tunnel was down goes once it is up
// at the address it has, and comes back if it is down again and the name still does not resolve.
func TestTunnelErrorsClearOnceUp(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	e.rt.tun.o.Every = 15 * time.Second // the status checks the daemon's silence (no loop runs: the test rounds)
	e.put(e.state(1))
	e.round()
	clean := func(what string) {
		t.Helper()
		st := e.rt.Tunnels(ctx)
		require.Len(t, st.Tunnels, 1)
		assert.Equal(t, tunnel.StateUp, st.Tunnels[0].State, what)
		assert.Empty(t, st.Tunnels[0].Error, what)
		assert.Empty(t, st.Tunnels[0].Code, what)
	}
	e.answer(nil)
	e.rt.tun.readStatus()
	clean("up")

	// The wall clock stepped 6 minutes forward between the daemon's last round and this read: its report says a time
	// 6 minutes back.
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) { st.At = time.Now().UTC().Add(-6 * time.Minute) })
	e.rt.tun.readStatus()
	clean("a report just read is no silence, whatever its At")

	// A daemon that says nothing new for four rounds: its last state stays, with the error; its next report clears it.
	step := e.stepClock()
	e.rt.tun.readStatus()
	step(4*e.rt.tun.o.Every + time.Second)
	e.rt.tun.readStatus() // the same report again
	st := e.rt.Tunnels(ctx)
	assert.Equal(t, tunnel.StateUp, st.Tunnels[0].State)
	assert.Contains(t, st.Tunnels[0].Error, "the tunnel daemon has not reported since")
	assert.Equal(t, deployapi.TunnelCodeError, st.Tunnels[0].Code)
	e.answer(nil)
	e.rt.tun.readStatus()
	clean("the daemon reported again")

	// Down, and the name no longer resolves: the error says so and the last address stays in use.
	down := func() {
		e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) { st.Tunnels[0].State = tunnel.StateDown })
		e.rt.tun.readStatus()
	}
	down()
	e.dns.set()
	step(time.Minute)
	e.round()
	st = e.rt.Tunnels(ctx)
	assert.Equal(t, tunnel.StateDown, st.Tunnels[0].State)
	assert.Contains(t, st.Tunnels[0].Error, "cannot resolve vpn.example.net")
	assert.Equal(t, deployapi.TunnelCodeEndpointUnresolved, st.Tunnels[0].Code)
	assert.Equal(t, "198.51.100.7:51820", e.config().Tunnels[0].Endpoint)

	// Up again at that address: the next round clears the lookup's error, and looks the name up no more.
	e.answer(nil)
	e.rt.tun.readStatus()
	lookups := e.dns.times()
	step(time.Minute)
	e.round()
	clean("up again at the address it has")
	assert.Equal(t, lookups, e.dns.times(), "no lookup while it is up")

	// Down again with the name still unresolvable: looked up again, and the error is back.
	down()
	step(time.Minute)
	e.round()
	st = e.rt.Tunnels(ctx)
	assert.Contains(t, st.Tunnels[0].Error, "cannot resolve vpn.example.net")
	assert.Equal(t, deployapi.TunnelCodeEndpointUnresolved, st.Tunnels[0].Code)
}

// TestTunnelStartWithoutError: until the daemon's first report a tunnel is applying without an error for as long as a
// silence may last, counted from the tunnels' start (the first state with a tunnel, here an hour after the deployer's)
// and from the deployer's own start (a deploy, with a daemon to start anew), so a family reads no error after every
// deploy. A daemon that still says nothing then is said so, and its first report clears it.
func TestTunnelStartWithoutError(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	step := e.stepClock()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	e.rt.tun.o.Every = 15 * time.Second // the status checks the daemon's silence (no loop runs: the test rounds)
	quiet := func(rt *Runtime, what string) {
		t.Helper()
		st := rt.Tunnels(ctx)
		require.Len(t, st.Tunnels, 1)
		assert.Equal(t, tunnel.StateApplying, st.Tunnels[0].State, what)
		assert.Empty(t, st.Tunnels[0].Error, what)
		assert.Empty(t, st.Tunnels[0].Code, what)
	}
	step(time.Hour)
	e.put(e.state(1))
	e.round()
	quiet(e.rt, "the tunnels just started")
	step(4 * e.rt.tun.o.Every)
	quiet(e.rt, "as long as a silence may last")
	step(time.Second)
	st := e.rt.Tunnels(ctx)
	assert.Equal(t, tunnel.StateApplying, st.Tunnels[0].State)
	assert.Equal(t, "the tunnel daemon is not running yet", st.Tunnels[0].Error)
	assert.Equal(t, deployapi.TunnelCodeError, st.Tunnels[0].Code)
	e.answer(nil)
	e.rt.tun.readStatus()
	st = e.rt.Tunnels(ctx)
	assert.Equal(t, tunnel.StateUp, st.Tunnels[0].State)
	assert.Empty(t, st.Tunnels[0].Error, "its first report clears it")

	// A deploy: a new deployer process over the same Docker and stack folder, whose daemon starts anew.
	e.rt.Close()
	e.d.drop(e.daemonBox().name)
	h2, err := NewHost(e.h.cfg, e.d, zap.NewNop())
	require.NoError(t, err)
	h2.needRoot = false
	rt2 := New(h2, zap.NewNop())
	t.Cleanup(rt2.Close)
	rt2.tun.o.Every = 15 * time.Second
	require.NoError(t, rt2.Reconcile(ctx, nil))
	require.NotNil(t, e.daemonBox(), "the new process started the daemon")
	quiet(rt2, "the deployer just started")
}

// TestTunnelAppliesAfterAPut (J1 fix 1): a tunnel that has just appeared, or whose spec has just changed, is applying,
// without an error, until the daemon's first report of a config with it, also when the hub asks right after its PUT,
// before any round, of a deployer that has been up longer than a silence may last: the silence counts only from the
// moment tunnels exist. What the daemon said of the tunnel before its change says nothing of it now.
func TestTunnelAppliesAfterAPut(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	step := e.stepClock()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	e.rt.tun.o.Every = 15 * time.Second // the status checks the daemon's silence (no loop runs: the test rounds)
	status := func() tunnel.LinkStatus {
		t.Helper()
		st := e.rt.Tunnels(ctx)
		require.Len(t, st.Tunnels, 1)
		return st.Tunnels[0]
	}
	applying := func(what string) {
		t.Helper()
		ts := status()
		assert.Equal(t, tunnel.StateApplying, ts.State, what)
		assert.Empty(t, ts.Error, what)
		assert.Empty(t, ts.Code, what)
	}
	step(time.Hour) // the deployer has been up an hour

	e.put(e.state(1))
	applying("the hub's read right after its PUT, before any round")
	e.round()
	applying("the round started the daemon, which has not reported yet")
	e.answer(nil)
	e.rt.tun.readStatus()
	assert.Equal(t, tunnel.StateUp, status().State)

	// The daemon said the tunnel is in error; the hub sends another spec (a new peer): applying again, not the old
	// word, until the daemon reports the config with it.
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) {
		st.Tunnels[0].State, st.Tunnels[0].Error = tunnel.StateError, "configure the WireGuard device fhwg-1: invalid"
	})
	e.rt.tun.readStatus()
	assert.Equal(t, tunnel.StateError, status().State)
	e.put(e.state(2))
	applying("the hub's read right after its PUT of the new spec")
	e.round()
	applying("the config with it is written; the daemon's last report is of the one before")
	e.answer(nil)
	e.rt.tun.readStatus()
	assert.Equal(t, tunnel.StateUp, status().State, "the daemon's first report after the change")

	// Another change the daemon says nothing of for as long as a silence may last: its last report counts again,
	// with the silence's error.
	e.put(e.state(3))
	e.round()
	step(4*e.rt.tun.o.Every + time.Second)
	ts := status()
	assert.Equal(t, tunnel.StateUp, ts.State, "the change is older than a silence: the last report counts")
	assert.Contains(t, ts.Error, "the tunnel daemon has not reported since")
}

// The endpoint is resolved when it is new and every round while its tunnel is down, at most once a round interval,
// never while it is up.
func TestTunnelEndpointResolution(t *testing.T) {
	e := newTunnelUnit(t)
	step := e.stepClock()
	require.NoError(t, e.rt.Reconcile(t.Context(), nil))
	e.put(e.state(1))
	e.round()
	assert.Equal(t, "198.51.100.7:51820", e.config().Tunnels[0].Endpoint)
	e.answer(nil)
	e.dns.set("198.51.100.9")
	e.round()
	e.round()
	assert.Equal(t, 1, e.dns.times(), "up: no lookups")
	assert.Equal(t, "198.51.100.7:51820", e.config().Tunnels[0].Endpoint)

	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) { st.Tunnels[0].State = tunnel.StateDown })
	e.round() // reads the status: down
	e.round() // within the round interval of the last lookup: none
	assert.Equal(t, 1, e.dns.times(), "once a round interval at most")
	step(tunnel.DefaultEvery)
	e.round() // resolves again
	assert.Equal(t, "198.51.100.9:51820", e.config().Tunnels[0].Endpoint, "the new home address")
	assert.Contains(t, e.logged(zapcore.InfoLevel), "a peer's address changed")
	n := e.dns.times()

	// A multi-address answer that still holds the current one keeps it.
	e.dns.set("198.51.100.1", "198.51.100.9")
	step(tunnel.DefaultEvery)
	e.round()
	assert.Greater(t, e.dns.times(), n)
	assert.Equal(t, "198.51.100.9:51820", e.config().Tunnels[0].Endpoint)

	// An IPv4 literal is never looked up.
	lit := e.state(2)
	lit.Tunnels[0].WireGuard.Peer.Endpoint = "203.0.113.5:51820"
	e.put(lit)
	n = e.dns.times()
	e.round()
	assert.Equal(t, n, e.dns.times())
	assert.Equal(t, "203.0.113.5:51820", e.config().Tunnels[0].Endpoint)
}

// A family's resolver that does not answer delays no round, and so no start of anyone, by more than resolveWait: its
// lookup goes on in the background, one at a time, its tunnel has no endpoint meanwhile while the others have theirs,
// and its answer asks for another round. A lookup that fails is tried again only after resolveRetry.
func TestTunnelSlowResolver(t *testing.T) {
	e := newTunnelUnit(t)
	require.NoError(t, e.rt.Reconcile(t.Context(), nil))
	const slow, dead = "home.example.net", "gone.example.net"
	gate := make(chan struct{})
	e.dns.mu.Lock()
	e.dns.slow = map[string]chan struct{}{slow: gate}
	e.dns.hosts[slow] = []netip.Addr{netip.MustParseAddr("203.0.113.20")}
	e.dns.mu.Unlock()
	st := e.state(1)
	st.Tunnels = append(st.Tunnels, e.familyTunnel(1, "10.5.6.2/32", slow+":51820"),
		e.familyTunnel(2, "10.5.7.2/32", dead+":51820"))
	e.put(st)
	endpoints := func() map[string]string {
		out := map[string]string{}
		for _, tc := range e.config().Tunnels {
			out[tc.ID] = tc.Endpoint
		}
		return out
	}
	fam1, fam2 := st.Tunnels[1].ID, st.Tunnels[2].ID

	began := time.Now()
	e.round()
	assert.Less(t, time.Since(began), resolveWait+500*time.Millisecond, "the round waits resolveWait at most")
	assert.Equal(t, map[string]string{"hub": "198.51.100.7:51820", fam1: "", fam2: ""}, endpoints())
	began = time.Now()
	e.round()
	assert.Less(t, time.Since(began), resolveWait/2, "a lookup in flight is not waited for again")
	assert.Equal(t, 1, e.dns.timesOf(slow), "one lookup at a time")
	assert.Equal(t, 1, e.dns.timesOf(dead), "a failed one waits for its retry")

	select {
	case <-e.rt.tun.kick:
	default:
	}
	close(gate)
	require.Eventually(t, func() bool { return len(e.rt.tun.kick) == 1 }, 5*time.Second, 10*time.Millisecond,
		"the late answer asks for a round")
	e.round()
	assert.Equal(t, "203.0.113.20:51820", endpoints()[fam1])
	assert.Contains(t, e.rt.Tunnels(t.Context()).Tunnels[2].Error, "cannot resolve "+dead)
}

// spinResolver answers every lookup with a new address, as a name in a zone a family controls may.
func spinResolver(n *atomic.Int64) func(context.Context, string) ([]netip.Addr, error) {
	return func(context.Context, string) ([]netip.Addr, error) {
		i := n.Add(1)
		return []netip.Addr{netip.AddrFrom4([4]byte{203, 0, byte(i >> 8 & 0xff), byte(i & 0xff)})}, nil
	}
}

// fakeDaemonLoop writes, every period until ctx ends, the status a daemon would write for the config in place: the
// hub's tunnel up, a family's down (its router never answers), every route pinned with the kill switch on.
func (e *tenv) fakeDaemonLoop(ctx context.Context, period time.Duration) {
	for ctx.Err() == nil {
		var c tunnel.Config
		box := e.daemonBox()
		if err := tunnel.ReadJSON(filepath.Join(e.stack, dirTunnel, tunnel.ConfigFile), &c); err == nil && box != nil {
			now := time.Now().UTC()
			st := tunnel.DaemonStatus{Version: tunnel.FileVersion, Instance: instanceOf(box.cfg.Cmd), Seq: c.Seq,
				Generation: c.Generation, At: now, Available: true}
			for _, tc := range c.Tunnels {
				state := tunnel.StateUp
				if tunnel.IsFamily(tc.ID) {
					state = tunnel.StateDown
				}
				st.Tunnels = append(st.Tunnels, tunnel.LinkReport{ID: tc.ID, Iface: tunnel.Iface(tc.N), State: state,
					AppliedAt: now, LatestHandshake: &now})
			}
			for _, r := range c.Routes {
				st.Routes = append(st.Routes, tunnel.RouteReport{Source: r.Source, Tunnel: r.Tunnel,
					Via: tunnel.ViaTunnel, Pinned: r.KillSwitch, Since: now})
			}
			_ = tunnel.WriteJSON(filepath.Join(e.stack, dirTunnel, tunnel.StatusFile), st)
		}
		select {
		case <-ctx.Done():
		case <-time.After(period):
		}
	}
}

// TestTunnelEndpointSpin (SR2 N1): a family's name that answers a new address on every lookup, while its router is
// away, is looked up at most once a round interval: however many rounds run, the config changes at most once per
// interval, and no answer asks for another round.
func TestTunnelEndpointSpin(t *testing.T) {
	e := newTunnelUnit(t)
	step := e.stepClock()
	require.NoError(t, e.rt.Reconcile(t.Context(), nil))
	var n atomic.Int64
	e.rt.tun.o.Resolve = spinResolver(&n)
	s := e.state(1)
	s.Tunnels = append(s.Tunnels, e.familyTunnel(1, "10.5.5.3/32", "home.example.net:51820"))
	e.put(s)
	e.round()
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) {
		for i := range st.Tunnels {
			if tunnel.IsFamily(st.Tunnels[i].ID) {
				st.Tunnels[i].State = tunnel.StateDown
			}
		}
	})
	select {
	case <-e.rt.tun.kick:
	default:
	}
	lookups, seq := n.Load(), e.config().Seq
	for range 20 {
		e.round()
	}
	assert.Equal(t, lookups, n.Load(), "no lookup within the round interval")
	assert.Equal(t, seq, e.config().Seq, "and no new config")
	for i := range 3 {
		step(tunnel.DefaultEvery)
		for range 5 {
			e.round()
		}
		assert.Equal(t, lookups+int64(i)+1, n.Load(), "one lookup an interval")
		assert.LessOrEqual(t, e.config().Seq, seq+uint64(i)+1, "the config changes once an interval at most")
	}
	assert.Empty(t, e.rt.tun.kick, "a changed address asks for no round")
}

// TestTunnelEndpointSpinSparesOthers (SR2 N1): with such a name spinning and the runtime's own loop running, a
// kill-switch module through the hub's tunnel starts as fast as without it: its route is in place once the daemon
// reports the config in which it last changed, whatever came after.
func TestTunnelEndpointSpinSparesOthers(t *testing.T) {
	for _, hostile := range []bool{false, true} {
		e := newTunnelUnit(t)
		require.NoError(t, e.rt.Reconcile(t.Context(), nil))
		var n atomic.Int64
		if hostile {
			e.rt.tun.o.Resolve = spinResolver(&n)
		}
		ks := e.module("librus", "a", nil)
		s := e.state(1, tunnel.Route{Source: tunnel.ModuleSource("librus"), Tunnel: "hub", KillSwitch: true})
		s.Tunnels = append(s.Tunnels, e.familyTunnel(1, "10.5.5.3/32", "home.example.net:51820"))
		e.put(s)
		e.round()
		ctx, cancel := context.WithCancel(t.Context())
		go e.fakeDaemonLoop(ctx, 300*time.Millisecond)
		time.Sleep(700 * time.Millisecond)
		e.rt.tun.o.Every = 15 * time.Second
		loopDone := make(chan struct{})
		go func() {
			defer close(loopDone)
			e.rt.tun.loop(ctx)
		}()
		time.Sleep(500 * time.Millisecond)
		seq, lookups := e.config().Seq, n.Load()
		began := time.Now()
		err := e.rt.Start(t.Context(), ks)
		took := time.Since(began)
		cancel()
		<-loopDone
		require.NoError(t, err, "hostile=%v", hostile)
		assert.Less(t, took, e.rt.tun.o.GateTimeout, "hostile=%v: the gate did not wait for its timeout", hostile)
		assert.LessOrEqual(t, n.Load()-lookups, int64(1), "hostile=%v: lookups", hostile)
		assert.LessOrEqual(t, e.config().Seq-seq, uint64(1), "hostile=%v: config writes", hostile)
	}
}

// A route's seq follows its own spec only: the route as configured (its owner too) and its tunnel's number, address
// and whether it can be built; not its tunnel's peer, nor another route, nor the exclusions. A route that goes keeps
// the seq of the config that dropped it, and a source this process never saw takes the last config's.
func TestRouteSeqs(t *testing.T) {
	tn := &tunnels{routeSeq: map[netip.Prefix]uint64{}, goneSeq: map[netip.Prefix]uint64{}}
	a, b := netip.MustParsePrefix("10.231.3.0/24"), netip.MustParsePrefix("10.231.4.130/32")
	cfg := func(seq uint64, edit func(c *tunnel.Config)) *tunnel.Config {
		c := &tunnel.Config{Seq: seq,
			Tunnels: []tunnel.LinkConfig{{ID: "hub", N: 1, Address: netip.MustParsePrefix("10.5.5.2/32"),
				Endpoint: "198.51.100.7:51820"}},
			Routes: []tunnel.RouteConfig{{Source: a, Kind: tunnel.KindModule, Tunnel: "hub", KillSwitch: true,
				Owner: "librus"}, {Source: b, Kind: tunnel.KindWorker, Tunnel: "hub", Owner: "w-0000000000000001"}}}
		if edit != nil {
			edit(c)
		}
		return c
	}
	write := func(c *tunnel.Config) {
		tn.noteSpecs(tn.written, c)
		tn.written = c
	}
	assert.Equal(t, uint64(0), tn.seqOf(a), "nothing written")
	write(cfg(1, nil))
	assert.Equal(t, uint64(1), tn.seqOf(a))
	write(cfg(2, func(c *tunnel.Config) {
		c.Exclude = []netip.Prefix{netip.MustParsePrefix("172.29.1.0/24")}
		c.Tunnels[0].Endpoint = "198.51.100.8:51820"
		c.Tunnels[0].PublicKey = "another peer"
	}))
	assert.Equal(t, uint64(1), tn.seqOf(a), "the exclusions and the tunnel's peer are not the route")
	write(cfg(3, func(c *tunnel.Config) { c.Routes[1].Owner = "w-0000000000000002" }))
	assert.Equal(t, uint64(1), tn.seqOf(a))
	assert.Equal(t, uint64(3), tn.seqOf(b), "another owner")
	write(cfg(4, func(c *tunnel.Config) { c.Routes[0].LAN = true }))
	assert.Equal(t, uint64(4), tn.seqOf(a))
	write(cfg(5, func(c *tunnel.Config) { c.Routes[0].LAN = true; c.Tunnels[0].Error = "refused" }))
	assert.Equal(t, uint64(5), tn.seqOf(a), "its tunnel cannot be built any more")
	write(cfg(6, func(c *tunnel.Config) {
		c.Routes = c.Routes[:1]
		c.Routes[0].LAN = true
		c.Tunnels[0].Error = "refused"
	}))
	assert.Equal(t, uint64(6), tn.seqOf(b), "the config that dropped it")
	assert.Equal(t, uint64(6), tn.seqOf(netip.MustParsePrefix("10.231.9.0/24")), "one never seen: the last config's")
}

// TestTunnelGuardLag (SR2 N2): a round that writes a new config for something else (a Docker network, a worker that
// went, another tunnel) reads the daemon's status before the daemon applied it; the guard, right after it, still
// counts a pinned kill-switch route in place, so pass after pass of such writes never pauses its module.
func TestTunnelGuardLag(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	now := time.Now()
	e.rt.now = func() time.Time { return now }
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	ks := e.module("librus", "a", nil)
	require.NoError(t, e.rt.Start(ctx, ks))
	e.put(e.state(2, tunnel.Route{Source: tunnel.ModuleSource("librus"), Tunnel: "hub", KillSwitch: true}))
	e.round()
	e.answer(nil) // the daemon applied it: pinned
	e.rt.tun.readStatus()
	e.rt.tun.o.GateTimeout = 30 * time.Second // production's
	e.rt.tun.guard(ctx)
	for pass := 1; pass <= 4; pass++ {
		e.d.addNetwork(fmt.Sprintf("x%d", pass), fmt.Sprintf("172.29.%d.0/24", pass), nil, false)
		now = now.Add(15 * time.Second)
		before := e.config().Seq
		e.round() // writes a new config, and reads the daemon's status of the one before
		require.Greater(t, e.config().Seq, before, "pass %d: a new config", pass)
		e.rt.tun.guard(ctx) // the loop's very next step
		assert.False(t, e.rt.tun.holds("librus"), "pass %d", pass)
		assert.False(t, e.d.byName(MainName("librus")).paused, "pass %d", pass)
		e.answer(nil) // the daemon applies it
	}
}

// familyTunnel is a family's tunnel numbered n by its id.
func (e *tenv) familyTunnel(n int, addr, endpoint string) tunnel.Tunnel {
	return tunnel.Tunnel{ID: fmt.Sprintf("f-%016x", n), Type: "wireguard", WireGuard: &tunnel.WireGuard{
		PrivateKey: e.priv.String(), Address: addr, Peer: tunnel.Peer{PublicKey: peerKey(e.t), Endpoint: endpoint}}}
}

// The deployer is the authority on its host: a tunnel whose address the host may not take, or a family's whose peer
// is no public address, is in error alone; the state is accepted and every other tunnel is built.
func TestTunnelRefusals(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	e.dns.mu.Lock()
	e.dns.hosts["lan.example.net"] = []netip.Addr{netip.MustParseAddr("10.0.0.9"), netip.MustParseAddr("127.0.0.1")}
	e.dns.mu.Unlock()
	s := e.state(3)
	s.Tunnels = append(s.Tunnels,
		e.familyTunnel(1, "10.231.9.9/32", "198.51.100.8:51820"),
		e.familyTunnel(2, "172.17.0.9/32", "198.51.100.8:51820"),
		e.familyTunnel(3, "192.168.65.7/32", "198.51.100.8:51820"),
		e.familyTunnel(4, "10.5.5.2/24", "198.51.100.8:51820"),
		e.familyTunnel(5, "203.0.113.9/32", "198.51.100.8:51820"),
		e.familyTunnel(6, "10.6.6.3/32", "192.168.1.1:51820"),
		e.familyTunnel(7, "10.6.6.4/32", "lan.example.net:51820"),
		e.familyTunnel(8, "10.6.6.5/32", "198.51.100.8:51820"),
	)
	e.put(s)
	e.round()
	want := map[string]string{
		"hub":                "",
		"f-0000000000000001": "its address 10.231.9.9 lies in the module pool 10.231.0.0/16",
		"f-0000000000000002": "lies in the Docker network bridge (172.17.0.0/16)",
		"f-0000000000000003": "its address 192.168.65.7 is a resolver of the host's",
		"f-0000000000000004": "its address 10.5.5.2 is another tunnel's already",
		"f-0000000000000005": "the address 203.0.113.9 is not a private one",
		"f-0000000000000006": "the peer's address 192.168.1.1 is not public",
		"f-0000000000000007": "lan.example.net gives no address this tunnel may use: the peer's address 10.0.0.9 is not public",
		"f-0000000000000008": "",
	}
	// The code of each refusal, which the hub shows a family instead of the words.
	codes := map[string]string{
		"f-0000000000000001": deployapi.TunnelCodeAddressRefused, "f-0000000000000002": deployapi.TunnelCodeAddressRefused,
		"f-0000000000000003": deployapi.TunnelCodeAddressRefused, "f-0000000000000004": deployapi.TunnelCodeAddressRefused,
		"f-0000000000000005": deployapi.TunnelCodeAddressRefused, "f-0000000000000006": deployapi.TunnelCodeEndpointRefused,
		"f-0000000000000007": deployapi.TunnelCodeEndpointRefused,
	}
	c := e.config()
	require.Len(t, c.Tunnels, len(want))
	for _, tc := range c.Tunnels {
		if want[tc.ID] == "" {
			assert.Empty(t, tc.Error, tc.ID)
		} else {
			assert.Contains(t, tc.Error, want[tc.ID], tc.ID)
		}
		assert.Equal(t, codes[tc.ID], tc.Code, tc.ID)
	}
	assert.Empty(t, c.Tunnels[6].Endpoint, "a refused peer is never the daemon's")
	assert.Empty(t, c.Tunnels[7].Endpoint)

	// The hub reads each refusal as that tunnel's error, once, with its code.
	e.answer(func(c tunnel.Config, st *tunnel.DaemonStatus) {
		for i, tc := range c.Tunnels {
			if tc.Error != "" {
				st.Tunnels[i].State, st.Tunnels[i].Error, st.Tunnels[i].Code = tunnel.StateError, tc.Error, tc.Code
			}
		}
	})
	e.rt.tun.readStatus()
	st := e.rt.Tunnels(ctx)
	for _, ts := range st.Tunnels {
		assert.Equal(t, codes[ts.ID], ts.Code, ts.ID)
		if want[ts.ID] == "" {
			assert.Equal(t, tunnel.StateUp, ts.State, ts.ID)
			continue
		}
		assert.Equal(t, tunnel.StateError, ts.State, ts.ID)
		assert.Equal(t, 1, strings.Count(ts.Error, want[ts.ID]), "%s: %s", ts.ID, ts.Error)
	}

	// A daemon that says no code (one before the codes): its error is the general one.
	e.answer(func(_ tunnel.Config, st *tunnel.DaemonStatus) {
		st.Tunnels[len(st.Tunnels)-1].State, st.Tunnels[len(st.Tunnels)-1].Error = tunnel.StateError, "set the address"
	})
	e.rt.tun.readStatus()
	last := e.rt.Tunnels(ctx).Tunnels[len(c.Tunnels)-1]
	assert.Equal(t, "f-0000000000000008", last.ID)
	assert.Equal(t, deployapi.TunnelCodeError, last.Code)
}

// A family's peer is checked again on every resolution: an answer with no public address is refused, and the address
// before it stays; the hub's tunnel may have a private peer.
func TestTunnelFamilyEndpointResolution(t *testing.T) {
	e := newTunnelUnit(t)
	step := e.stepClock()
	require.NoError(t, e.rt.Reconcile(t.Context(), nil))
	s := e.state(1)
	s.Tunnels = append(s.Tunnels, e.familyTunnel(1, "10.5.5.3/32", testHost+":51820"))
	e.put(s)
	e.round()
	assert.Equal(t, "198.51.100.7:51820", e.config().Tunnels[1].Endpoint)

	down := func(_ tunnel.Config, st *tunnel.DaemonStatus) {
		for i := range st.Tunnels {
			st.Tunnels[i].State = tunnel.StateDown
		}
	}
	for _, private := range []string{"10.0.0.9", "100.100.100.200", "169.254.169.254", "192.168.1.1"} {
		e.dns.set(private)
		e.answer(down)
		e.round() // reads the status: down
		step(time.Minute)
		e.round() // resolves again: a refusal waits for its retry (up to a minute), like a failure
		c := e.config()
		assert.Equal(t, private+":51820", c.Tunnels[0].Endpoint, "the hub's tunnel takes a private peer")
		assert.Equal(t, "198.51.100.7:51820", c.Tunnels[1].Endpoint, "a family's keeps the public one before it")
		assert.Empty(t, c.Tunnels[1].Error, "with an address before it, no error for the daemon")
		ts := e.rt.Tunnels(t.Context()).Tunnels[1]
		assert.Contains(t, ts.Error, "the peer's address "+private+" is not public", private)
	}

	// An answer that holds a public address too: that one.
	e.dns.set("10.0.0.9", "203.0.113.7")
	step(time.Minute)
	e.round()
	assert.Equal(t, "203.0.113.7:51820", e.config().Tunnels[1].Endpoint)
	assert.NotContains(t, e.rt.Tunnels(t.Context()).Tunnels[1].Error, "not public")
}

// Removing every tunnel: the daemon gets an empty config; once it reports the host clean the firewall loses its
// jump, the daemon's container and the tunnel directory go, and only the generation stays.
func TestTunnelCleanup(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	e.put(e.state(1))
	e.round()
	e.answer(nil)
	e.round()
	assert.Equal(t, int64(1), e.record().Applied)

	e.put(tunnel.State{Generation: 2})
	e.round()
	assert.True(t, e.config().Empty())
	assert.Contains(t, e.h.fwArgs, "--tun", "the jump stays until the daemon is done")
	assert.NotNil(t, e.daemonBox())
	assert.NoFileExists(t, filepath.Join(e.stack, dirTunnel, tunnel.KeysDir, "hub.json"), "the keys go at once")
	e.answer(nil) // clean
	e.round()
	assert.NotContains(t, e.h.fwArgs, "--tun")
	assert.Nil(t, e.daemonBox())
	assert.NoDirExists(t, filepath.Join(e.stack, dirTunnel))
	rec := e.record()
	assert.False(t, rec.Active)
	assert.Equal(t, int64(2), rec.Applied)
	e.round()
	assert.Equal(t, 1, e.countCalls("create fh-tunnel-"), "nothing more runs")
	st := e.rt.Tunnels(ctx)
	assert.Equal(t, int64(2), st.Generation)
	assert.Empty(t, st.Tunnels)
}

// The exit check goes through the daemon: a request file in, its answer back.
func TestTunnelCheck(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	_, err := e.rt.CheckTunnel(ctx, "hub")
	require.ErrorIs(t, err, core.ErrNotFound)
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	e.put(e.state(1))
	c, err := e.rt.CheckTunnel(ctx, "hub")
	require.NoError(t, err)
	assert.Equal(t, "the tunnel daemon is not running yet", c.Error)
	e.round()
	e.answer(nil)
	e.rt.tun.readStatus()

	dir := filepath.Join(e.stack, dirTunnel, tunnel.ChecksDir)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() { // the daemon: one answer per request
		defer close(stopped)
		answered := map[string]bool{}
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			entries, _ := os.ReadDir(dir)
			for _, en := range entries {
				name, ok := strings.CutSuffix(en.Name(), ".json")
				if !ok || strings.HasSuffix(name, ".result") || !tunnel.ValidNonce(name) || answered[name] {
					continue
				}
				var req tunnel.CheckRequest
				if tunnel.ReadJSON(filepath.Join(dir, en.Name()), &req) == nil && req.Tunnel == "hub" {
					answered[name] = true
					_ = tunnel.WriteJSON(filepath.Join(dir, name+".result.json"),
						tunnel.Check{OK: true, ExitIP: "203.0.113.7", Country: "PL", Colo: "WAW"})
				}
			}
		}
	}()
	c, err = e.rt.CheckTunnel(ctx, "hub")
	close(stop)
	<-stopped
	require.NoError(t, err)
	assert.Equal(t, tunnel.Check{OK: true, ExitIP: "203.0.113.7", Country: "PL", Colo: "WAW"}, c)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, entries, "the request and its answer go")
}

// After a reboot the daemon's container is started again with its old token: what it wrote before does not pin
// anything until the new process reports.
func TestTunnelStatusOfAnotherProcess(t *testing.T) {
	e := newTunnelUnit(t)
	ctx := t.Context()
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	ks := e.module("librus", "a", nil)
	e.put(e.state(1, tunnel.Route{Source: tunnel.ModuleSource("librus"), Tunnel: "hub", KillSwitch: true}))
	done := e.startAsync(ks)
	e.waitRoute("librus")
	e.answer(nil)
	require.NoError(t, <-done)
	assert.False(t, e.rt.tun.holds("librus"))

	e.d.exit(e.daemonBox().name, 0) // the host went down with it
	e.round()                       // and the deployer starts it again
	assert.True(t, e.daemonBox().running)
	dir := filepath.Join(e.stack, dirTunnel)
	assert.NoFileExists(t, filepath.Join(dir, tunnel.StatusFile))
	assert.FileExists(t, filepath.Join(dir, tunnel.StatusPrevFile), "kept aside for the new process's timers")
	assert.True(t, e.rt.tun.holds("librus"), "the status from before the restart pins nothing")
	e.answer(nil)
	e.rt.tun.readStatus()
	assert.False(t, e.rt.tun.holds("librus"))
}
