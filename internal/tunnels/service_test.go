package tunnels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/pkg/contract"
)

var bg = context.Background()

func ptr(v bool) *bool { return &v }

// fakeRegistry is core.ModuleRegistry over a map.
type fakeRegistry struct {
	mu      sync.Mutex
	mods    map[core.ModuleID]core.Module
	enabled map[string]bool // account|module
}

func newRegistry() *fakeRegistry {
	return &fakeRegistry{mods: map[core.ModuleID]core.Module{}, enabled: map[string]bool{}}
}

// put adds a running module whose manifest declares the kill switch ks (nil: no tunnel section), and workers when
// asked.
func (f *fakeRegistry) put(t *testing.T, id core.ModuleID, ks *bool, workers ...string) {
	t.Helper()
	man := contract.Manifest{Contract: 1, ID: string(id), Name: strings.ToUpper(string(id[:1])) + string(id[1:])}
	if ks != nil {
		man.Tunnel = &contract.Tunnel{KillSwitch: ks}
	}
	for _, w := range workers {
		if man.Workers == nil {
			man.Workers = map[string]contract.Worker{}
		}
		man.Workers[w] = contract.Worker{Command: []string{"/app/worker"}, Max: 2}
	}
	raw, err := json.Marshal(man)
	require.NoError(t, err)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mods[id] = core.Module{ID: id, Name: man.Name, Manifest: raw, State: core.ModuleRunning,
		Visibility: core.Visibility{All: true}}
}

func (f *fakeRegistry) Get(_ context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) {
	f.mu.Lock()
	m, ok := f.mods[id]
	f.mu.Unlock()
	if !ok {
		return core.Module{}, contract.Manifest{}, core.ErrNotFound
	}
	man, err := modules.ManifestOf(m)
	return m, man, err
}

func (f *fakeRegistry) List(context.Context) ([]core.Module, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []core.Module
	for _, m := range f.mods {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b core.Module) int { return strings.Compare(string(a.ID), string(b.ID)) })
	return out, nil
}

func (f *fakeRegistry) Enabled(_ context.Context, a core.AccountID, m core.ModuleID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled[string(a)+"|"+string(m)], nil
}

func (f *fakeRegistry) Allowed(context.Context, core.Person, core.ModuleID) (bool, error) {
	return true, nil
}

func (f *fakeRegistry) May(ctx context.Context, p core.Person, m core.ModuleID) (bool, error) {
	return f.Enabled(ctx, p.AccountID, m)
}

// testClock is a settable clock.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type testEnv struct {
	t    *testing.T
	st   *MemStore
	reg  *fakeRegistry
	dep  *FakeDeployer
	ntf  *FakeNotifier
	adm  *FakeAdmin
	hub  *admintest.Store
	clk  *testClock
	svc  *Service
	logs *observer.ObservedLogs
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	e := &testEnv{t: t, st: NewMemStore(), reg: newRegistry(), dep: NewFakeDeployer(), ntf: &FakeNotifier{},
		adm: &FakeAdmin{}, hub: admintest.NewStore(), clk: &testClock{t: time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)}}
	e.restart()
	return e
}

// restart makes a new Service over the same store, deployer and fakes: what a restart of the hub keeps.
func (e *testEnv) restart() {
	obs, logs := observer.New(zapcore.DebugLevel)
	e.logs = logs
	e.svc = New(Deps{Store: e.st, Hub: e.hub, Registry: e.reg, Deployer: e.dep, Notifier: e.ntf, Admin: e.adm,
		Log: zap.New(obs), Clock: e.clk.now}, Options{})
}

func (e *testEnv) hubProfile() Profile {
	e.t.Helper()
	p, problems, ok := ParseProfile(fullConf(), ParseOptions{})
	require.True(e.t, ok, "%v", problems)
	return p
}

func (e *testEnv) setProfile(key string, a core.AccountID) {
	e.t.Helper()
	p := e.hubProfile()
	require.NoError(e.t, e.st.SetProfile(bg, key, a, p, FactsOf(p, nil), Change{By: "per_xaaaaaaaaaaaaaaa", At: e.clk.now()}))
}

func (e *testEnv) setRow(key string, row ModuleRow) {
	e.t.Helper()
	require.NoError(e.t, e.st.SetModule(bg, key, "", row, Change{At: e.clk.now()}))
}

func TestKillSwitchPrecedence(t *testing.T) {
	on, off := ptr(true), ptr(false)
	man := func(ks *bool) *contract.Manifest {
		m := &contract.Manifest{ID: "m"}
		if ks != nil {
			m.Tunnel = &contract.Tunnel{KillSwitch: ks}
		}
		return m
	}
	tests := []struct {
		name     string
		override *bool
		man      *contract.Manifest
		general  bool
		want     Value
	}{
		{"the override on wins", on, man(off), false, Value{true, SourceOverride}},
		{"the override off wins", off, man(on), true, Value{false, SourceOverride}},
		{"the module's default on", nil, man(on), false, Value{true, SourceModule}},
		{"the module's default off beats the tunnel's on", nil, man(off), true, Value{false, SourceModule}},
		{"a module that declares nothing takes the tunnel's", nil, man(nil), true, Value{true, SourceTunnel}},
		{"the tunnel's default is off", nil, man(nil), false, Value{false, SourceTunnel}},
		{"a module the hub does not know takes the tunnel's", nil, nil, true, Value{true, SourceTunnel}},
		{"a tunnel section without its switch is nothing", nil, &contract.Manifest{Tunnel: &contract.Tunnel{}}, true,
			Value{true, SourceTunnel}},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, KillSwitch(ModuleRow{KillSwitch: tt.override}, tt.man, tt.general), tt.name)
	}
}

func TestLANPrecedence(t *testing.T) {
	assert.Equal(t, Value{true, SourceOverride}, LAN(ModuleRow{LAN: ptr(true)}, false))
	assert.Equal(t, Value{false, SourceOverride}, LAN(ModuleRow{LAN: ptr(false)}, true))
	assert.Equal(t, Value{true, SourceTunnel}, LAN(ModuleRow{}, true))
	assert.Equal(t, Value{false, SourceTunnel}, LAN(ModuleRow{}, false), "default deny")
}

func TestWireID(t *testing.T) {
	assert.Equal(t, "hub", WireID(HubKey))
	a, b := WireID(AccountKey("acc_aaaaaaaaaaaaaaaa")), WireID(AccountKey("acc_bbbbbbbbbbbbbbbb"))
	assert.Regexp(t, `^f-[0-9a-f]{16}$`, a)
	assert.NotEqual(t, a, b)
	assert.Equal(t, a, WireID(AccountKey("acc_aaaaaaaaaaaaaaaa")), "stable")
	assert.NotContains(t, a, "aaaa", "no account id lands on the host")
}

func TestEligibleForFamily(t *testing.T) {
	assert.False(t, EligibleForFamily(contract.Manifest{ID: "browser", Tunnel: &contract.Tunnel{KillSwitch: ptr(true)}}),
		"a module without workers serves every family at once")
	assert.True(t, EligibleForFamily(contract.Manifest{ID: "browser",
		Workers: map[string]contract.Worker{"browser": {Command: []string{"/app/worker"}, Max: 2}}}),
		"its workers serve one family each")
}

// TestDesired: the flat state the deployer gets, every precedence resolved.
func TestDesired(t *testing.T) {
	e := newTestEnv(t)
	st, broken, err := e.svc.desired(bg)
	require.NoError(t, err)
	assert.Empty(t, broken)
	raw, err := json.Marshal(st)
	require.NoError(t, err)
	assert.JSONEq(t, `{"generation":0,"tunnels":[],"routes":[]}`, string(raw), "no tunnels: an empty state")

	e.reg.put(t, "portal", ptr(true))
	e.reg.put(t, "school", nil)
	e.reg.put(t, "photos", ptr(false))
	e.setProfile(HubKey, "")
	require.NoError(t, e.st.SetSwitches(bg, HubKey, "", false, false, Change{At: e.clk.now()}))
	e.setRow(HubKey, ModuleRow{ID: "portal", On: true})
	e.setRow(HubKey, ModuleRow{ID: "school", On: true, LAN: ptr(true)})
	e.setRow(HubKey, ModuleRow{ID: "photos", KillSwitch: ptr(true)}) // off: no route
	e.setRow(HubKey, ModuleRow{ID: "gone", On: true})                // not deployed now: kept, the tunnel's switch
	fam := core.AccountID("acc_famaaaaaaaaaaaaa")
	e.setProfile(AccountKey(fam), fam)
	e.setRow(AccountKey(fam), ModuleRow{ID: "portal", On: true}) // a family's tunnel routes no module

	st, _, err = e.svc.desired(bg)
	require.NoError(t, err)
	p := e.hubProfile()
	wg := &deployclient.WireGuard{PrivateKey: p.PrivateKey, Address: "10.66.0.2/32", MTU: 1420,
		Peer: deployclient.WireGuardPeer{PublicKey: p.PeerKey, PresharedKey: p.PresharedKey,
			Endpoint: "vpn.example.net:51820", Keepalive: 25}}
	famID := WireID(AccountKey(fam))
	assert.Equal(t, []deployclient.TunnelSpec{{ID: famID, Type: "wireguard", WireGuard: wg},
		{ID: "hub", Type: "wireguard", WireGuard: wg}}, st.Tunnels)
	assert.Equal(t, []deployclient.TunnelRoute{
		{Source: deployclient.RouteSource{Module: "gone"}, Tunnel: "hub"},
		{Source: deployclient.RouteSource{Module: "portal"}, Tunnel: "hub", KillSwitch: true},
		{Source: deployclient.RouteSource{Module: "school"}, Tunnel: "hub", LAN: true},
	}, st.Routes)

	// The tunnel's general kill switch reaches the modules that declare nothing, not one that says off.
	require.NoError(t, e.st.SetSwitches(bg, HubKey, "", true, false, Change{At: e.clk.now()}))
	e.setRow(HubKey, ModuleRow{ID: "photos", On: true})
	st, _, err = e.svc.desired(bg)
	require.NoError(t, err)
	ks := map[string]bool{}
	for _, r := range st.Routes {
		ks[r.Source.Module] = r.KillSwitch
	}
	assert.Equal(t, map[string]bool{"gone": true, "portal": true, "school": true, "photos": false}, ks)

	// The workers' routes join, only to a tunnel the state holds.
	e.svc.Extra = extraRoutes{{Source: deployclient.RouteSource{Worker: "w-1"}, Tunnel: famID, KillSwitch: true},
		{Source: deployclient.RouteSource{Worker: "w-2"}, Tunnel: "f-ffffffffffffffff"}}
	st, _, err = e.svc.desired(bg)
	require.NoError(t, err)
	assert.Equal(t, deployclient.TunnelRoute{Source: deployclient.RouteSource{Worker: "w-1"}, Tunnel: famID,
		KillSwitch: true}, st.Routes[0])
	for _, r := range st.Routes {
		assert.NotEqual(t, "w-2", r.Source.Worker)
	}

	// The content hash ignores the generation and nothing else.
	h1, err := hashOf(st)
	require.NoError(t, err)
	st.Generation = 99
	h2, _ := hashOf(st)
	assert.Equal(t, h1, h2)
	st.Routes[0].LAN = true
	h3, _ := hashOf(st)
	assert.NotEqual(t, h1, h3)

	// A profile that does not open leaves that tunnel out, and only that one; its routes stay, so the deployer holds a
	// kill-switch one (its tunnel is not in the state) and lets the rest go direct.
	e.st.MarkUnreadable(AccountKey(fam))
	st, broken, err = e.svc.desired(bg)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{AccountKey(fam): BrokenUnreadable}, whys(broken))
	require.Len(t, st.Tunnels, 1)
	assert.Equal(t, "hub", st.Tunnels[0].ID)
	assert.Equal(t, deployclient.TunnelRoute{Source: deployclient.RouteSource{Worker: "w-1"}, Tunnel: famID,
		KillSwitch: true}, st.Routes[0], "the left-out tunnel's kill-switch route stays")

	// An invalid stored profile (a store that lets one through) is left out the same way.
	bad := e.hubProfile()
	bad.PeerKey = ""
	require.NoError(t, e.st.SetProfile(bg, HubKey, "", bad, FactsOf(bad, nil), Change{At: e.clk.now()}))
	st, broken, err = e.svc.desired(bg)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{AccountKey(fam): BrokenUnreadable, HubKey: BrokenInvalid}, whys(broken))
	assert.Empty(t, st.Tunnels)
	assert.NotEmpty(t, st.Routes, "the hub's routes stay: their modules are held, not let out")
}

type extraRoutes []deployclient.TunnelRoute

func (x extraRoutes) TunnelRoutes(context.Context) ([]deployclient.TunnelRoute, error) { return x, nil }

func TestDesiredCapsTunnels(t *testing.T) {
	e := newTestEnv(t)
	e.setProfile(HubKey, "")
	for i := range MaxTunnels {
		a := core.AccountID(fmt.Sprintf("acc_%016d", i))
		e.setProfile(AccountKey(a), a)
	}
	st, broken, err := e.svc.desired(bg)
	require.NoError(t, err)
	assert.Len(t, st.Tunnels, MaxTunnels)
	assert.Equal(t, map[string]string{AccountKey(core.AccountID(fmt.Sprintf("acc_%016d", MaxTunnels-1))): BrokenTooMany},
		whys(broken), "the hub's tunnel first, then the families by key")
	assert.Contains(t, st.Tunnels, spec(HubKey, e.hubProfile()))
}

// TestDesiredCapsRoutes (SR2 I6): the state never holds more routes than the deployer takes, which would refuse it
// as a whole: the hub tunnel's module routes and the oldest workers' go, the newest workers' are left out (they do not
// start), and that is logged once, until it holds every route again.
func TestDesiredCapsRoutes(t *testing.T) {
	e := newTestEnv(t)
	e.setProfile(HubKey, "")
	e.reg.put(t, "portal", nil)
	e.setRow(HubKey, ModuleRow{ID: "portal", On: true})
	var extra extraRoutes
	for i := range MaxRoutes + 5 {
		extra = append(extra, deployclient.TunnelRoute{Source: deployclient.RouteSource{Worker: fmt.Sprintf("w-%016x", i)},
			Tunnel: HubKey})
	}
	e.svc.Extra = extra
	desired := func() deployclient.TunnelState {
		e.svc.syncMu.Lock()
		defer e.svc.syncMu.Unlock()
		st, _, err := e.svc.desired(bg)
		require.NoError(t, err)
		return st
	}
	st := desired()
	require.Len(t, st.Routes, MaxRoutes)
	assert.Contains(t, st.Routes, deployclient.TunnelRoute{Source: deployclient.RouteSource{Module: "portal"},
		Tunnel: HubKey})
	assert.Contains(t, st.Routes, extra[0], "the oldest worker's")
	assert.NotContains(t, st.Routes, extra[len(extra)-1], "the newest worker's is left out")
	desired()
	assert.Len(t, e.logs.FilterMessageSnippet("as many routes as the deployer takes").All(), 1, "logged once")

	e.svc.Extra = extra[:10]
	assert.Len(t, desired().Routes, 11)
	assert.Len(t, e.logs.FilterMessageSnippet("holds every route again").All(), 1)
}

func TestRouteForWorker(t *testing.T) {
	e := newTestEnv(t)
	fam := core.AccountID("acc_famaaaaaaaaaaaaa")
	e.reg.put(t, "browser", ptr(true))
	e.reg.enabled[string(fam)+"|browser"] = true

	r, err := e.svc.RouteForWorker(bg, fam, "browser")
	require.NoError(t, err)
	assert.True(t, r.Direct(), "no tunnel: direct")

	// A module without workers is no family's to route, so the family's row does not win.
	e.setProfile(AccountKey(fam), fam)
	e.setRow(AccountKey(fam), ModuleRow{ID: "browser", On: true})
	r, err = e.svc.RouteForWorker(bg, fam, "browser")
	require.NoError(t, err)
	assert.True(t, r.Direct())

	e.setProfile(HubKey, "")
	e.setRow(HubKey, ModuleRow{ID: "browser", On: true, LAN: ptr(true)})
	r, err = e.svc.RouteForWorker(bg, fam, "browser")
	require.NoError(t, err)
	assert.Equal(t, WorkerRoute{Tunnel: "hub", KillSwitch: true, LAN: true}, r, "the hub's tunnel, the module's default")

	e.setRow(HubKey, ModuleRow{ID: "browser", On: true, KillSwitch: ptr(false)})
	r, _ = e.svc.RouteForWorker(bg, fam, "browser")
	assert.Equal(t, WorkerRoute{Tunnel: "hub"}, r, "the override")

	require.NoError(t, e.st.DeleteTunnel(bg, HubKey))
	r, _ = e.svc.RouteForWorker(bg, fam, "browser")
	assert.True(t, r.Direct(), "a row without a profile routes nothing")

	_, err = e.svc.RouteForWorker(bg, fam, "nothing")
	assert.ErrorIs(t, err, core.ErrNotFound)

	// A module with workers: the family's own tunnel beats the hub's, with the family's switches; a family that
	// has the module off, or did not tick it, gets the hub's; another family too.
	e.reg.put(t, "browser", ptr(true), "browser")
	e.setProfile(HubKey, "")
	e.setRow(HubKey, ModuleRow{ID: "browser", On: true})
	r, _ = e.svc.RouteForWorker(bg, fam, "browser")
	assert.Equal(t, WorkerRoute{Tunnel: WireID(AccountKey(fam)), KillSwitch: true}, r, "the family's tunnel wins")
	require.NoError(t, e.st.SetSwitches(bg, AccountKey(fam), fam, false, true, Change{At: e.clk.now()}))
	e.setRow(AccountKey(fam), ModuleRow{ID: "browser", On: true, KillSwitch: ptr(false)})
	r, _ = e.svc.RouteForWorker(bg, fam, "browser")
	assert.Equal(t, WorkerRoute{Tunnel: WireID(AccountKey(fam)), LAN: true}, r, "its override and its LAN switch")
	e.reg.enabled[string(fam)+"|browser"] = false
	r, _ = e.svc.RouteForWorker(bg, fam, "browser")
	assert.Equal(t, WorkerRoute{Tunnel: "hub", KillSwitch: true}, r, "the module off for the family: the hub's tunnel")
	e.reg.enabled[string(fam)+"|browser"] = true
	e.setRow(AccountKey(fam), ModuleRow{ID: "browser"})
	r, _ = e.svc.RouteForWorker(bg, fam, "browser")
	assert.Equal(t, WorkerRoute{Tunnel: "hub", KillSwitch: true}, r, "not ticked: the hub's tunnel")
	other := core.AccountID("acc_othaaaaaaaaaaaaa")
	e.reg.enabled[string(other)+"|browser"] = true
	r, _ = e.svc.RouteForWorker(bg, other, "browser")
	assert.Equal(t, WorkerRoute{Tunnel: "hub", KillSwitch: true}, r, "another family: never this family's tunnel")
}

// TestSyncGenerations: the state goes to the deployer on start and on every change, never twice for nothing, again
// when the deployer lost it (after a grace), above the deployer's generation when it is ahead, and with a new
// generation after the deployer refused one (409).
func TestSyncGenerations(t *testing.T) {
	e := newTestEnv(t)
	e.reg.put(t, "portal", ptr(true))

	e.svc.Round(bg)
	require.Len(t, e.dep.Puts(), 1, "on start, also with nothing to route")
	assert.EqualValues(t, 1, e.dep.Last().Generation)
	e.svc.Round(bg)
	assert.False(t, e.svc.applied(), "kept, not applied yet")
	e.dep.Apply(e.clk.now())
	e.svc.Round(bg)
	e.svc.Round(bg)
	require.Len(t, e.dep.Puts(), 1, "in step: nothing sent")
	assert.True(t, e.svc.applied())

	e.setProfile(HubKey, "")
	e.setRow(HubKey, ModuleRow{ID: "portal", On: true})
	require.NoError(t, e.svc.Sync(bg))
	require.Len(t, e.dep.Puts(), 2)
	assert.EqualValues(t, 2, e.dep.Last().Generation)
	assert.Len(t, e.dep.Last().Routes, 1)
	e.svc.Round(bg)
	assert.False(t, e.svc.applied(), "kept, not applied yet")
	e.dep.Apply(e.clk.now())
	e.svc.Round(bg)
	assert.True(t, e.svc.applied())

	// The deployer lost its state: within the grace nothing is sent again; after it the same state goes again.
	e.dep.Forget()
	e.svc.Round(bg)
	require.Len(t, e.dep.Puts(), 2)
	e.clk.add(3 * time.Minute)
	e.svc.Round(bg)
	require.Len(t, e.dep.Puts(), 3)
	assert.EqualValues(t, 2, e.dep.Last().Generation, "the same generation again")
	e.dep.Apply(e.clk.now())
	e.svc.Round(bg)
	require.Len(t, e.dep.Puts(), 3)

	// The deployer is ahead (this hub's counter went back): the next state goes above it.
	e.dep.Keep(10)
	e.svc.Round(bg)
	require.Len(t, e.dep.Puts(), 4)
	assert.EqualValues(t, 11, e.dep.Last().Generation)
	e.dep.Apply(e.clk.now())

	// Without a fresh status the hub may send a generation the deployer refuses: each try takes a new one, and once
	// the status reads again the next goes above the deployer's.
	e.dep.Keep(50)
	e.setRow(HubKey, ModuleRow{ID: "portal", On: true, LAN: ptr(true)})
	require.ErrorIs(t, e.svc.Sync(bg), core.ErrConflict)
	require.ErrorIs(t, e.svc.Sync(bg), core.ErrConflict)
	e.svc.Round(bg)
	require.Len(t, e.dep.Puts(), 5)
	assert.EqualValues(t, 51, e.dep.Last().Generation)
	e.dep.Apply(e.clk.now())

	// A send that fails is tried again with the same generation; a restart sends on start.
	e.dep.PutErr = errors.New("deployer: dial unix: no such file")
	e.setRow(HubKey, ModuleRow{ID: "portal", On: true})
	require.Error(t, e.svc.Sync(bg))
	require.Error(t, e.svc.Sync(bg))
	e.dep.PutErr = nil
	e.svc.Round(bg)
	require.Len(t, e.dep.Puts(), 6)
	assert.EqualValues(t, 52, e.dep.Last().Generation, "one generation for the failed tries")
	e.dep.Apply(e.clk.now())
	e.restart()
	e.svc.Round(bg)
	require.Len(t, e.dep.Puts(), 7, "a restart sends the state again")
	assert.EqualValues(t, 53, e.dep.Last().Generation)

	// A profile that does not open leaves that tunnel out of the next state, and is logged once; the rest goes on.
	e.dep.Apply(e.clk.now())
	e.st.MarkUnreadable(HubKey)
	require.NoError(t, e.svc.Sync(bg))
	e.svc.Round(bg)
	require.Len(t, e.dep.Puts(), 8)
	assert.Empty(t, e.dep.Last().Tunnels)
	assert.Len(t, e.dep.Last().Routes, 1, "its kill-switch route stays: the deployer holds its module")
	assert.Equal(t, map[string]string{HubKey: BrokenUnreadable}, whys(e.svc.published().broken))
	warns := 0
	for _, l := range e.logs.All() {
		if l.Message == "tunnels: a tunnel is left out of the desired state; the others go on" {
			warns++
		}
	}
	assert.Equal(t, 1, warns, "logged once")
}

// TestDeployerRefusesOneTunnel: a state the deployer refuses because of one tunnel goes again at once without it; the
// tunnel stays out until it changes or refusedFor passes, and the others are never held back.
func TestDeployerRefusesOneTunnel(t *testing.T) {
	e := newTestEnv(t)
	e.setProfile(HubKey, "")
	fam := core.AccountID("acc_famaaaaaaaaaaaaa")
	famKey := AccountKey(fam)
	other := e.hubProfile()
	other.Address = netip.MustParsePrefix("10.66.0.9/32")
	require.NoError(t, e.st.SetProfile(bg, famKey, fam, other, FactsOf(other, nil), Change{At: e.clk.now()}))
	e.dep.Refuse(WireID(famKey), "invalid tunnel state: the tunnel "+WireID(famKey)+": 10.66.0.9 is the server's own")

	require.NoError(t, e.svc.Sync(bg))
	puts := e.dep.Puts()
	require.Len(t, puts, 1, "the refused state was not kept")
	require.Len(t, puts[0].Tunnels, 1)
	assert.Equal(t, "hub", puts[0].Tunnels[0].ID)
	assert.Equal(t, map[string]string{famKey: BrokenRefused}, whys(e.svc.published().broken))

	// The next rounds leave it out without asking the deployer again; once refusedFor has passed it is offered again.
	e.svc.Round(bg)
	assert.Len(t, e.dep.Puts(), 1)
	assert.Equal(t, 1, e.dep.Refusals())
	e.clk.add(refusedFor + time.Minute)
	e.svc.Round(bg)
	assert.Equal(t, 2, e.dep.Refusals(), "offered again, refused again")
	assert.Len(t, e.dep.Puts(), 1, "and the rest unchanged")

	// A new profile of that family is offered again at once.
	other.Address = netip.MustParsePrefix("10.66.0.10/32")
	require.NoError(t, e.st.SetProfile(bg, famKey, fam, other, FactsOf(other, nil), Change{At: e.clk.now()}))
	e.dep.Refuse("", "")
	require.NoError(t, e.svc.Sync(bg))
	require.Len(t, e.dep.Last().Tunnels, 2)
	assert.Empty(t, e.svc.published().broken)

	// A refusal that names no tunnel holds the whole state back, as before, and is retried.
	e.dep.Refuse("", "invalid tunnel state: 70 tunnels, at most 64")
	e.setRow(HubKey, ModuleRow{ID: "portal", On: true})
	require.Error(t, e.svc.Sync(bg))
	assert.Len(t, e.dep.Puts(), 2)
}

func TestSyncWithoutDeployer(t *testing.T) {
	svc := New(Deps{Store: NewMemStore(), Registry: newRegistry()}, Options{})
	assert.ErrorIs(t, svc.Sync(bg), ErrUnavailable)
	svc.Round(bg) // nothing to do
	require.NoError(t, svc.OnStart(bg))
	require.NoError(t, svc.OnStop(bg))
}

// --- incidents ---

// downHub makes the deployer report the hub tunnel down since since, its routes in state.
func (e *testEnv) downHub(since time.Time, state string) {
	const id = HubKey
	st := e.dep.Status()
	for i := range st.Tunnels {
		if st.Tunnels[i].ID == id {
			st.Tunnels[i].State, st.Tunnels[i].DownSince = deployclient.TunnelDown, deployclient.NullTime{Time: since}
		}
	}
	for i := range st.Routes {
		if st.Routes[i].Tunnel == id {
			st.Routes[i].State, st.Routes[i].Since = state, deployclient.NullTime{Time: since.Add(3 * time.Minute)}
		}
	}
	e.dep.SetStatus(st)
}

// hubEvents are the kinds of the hub tunnel's events, the oldest first.
func (e *testEnv) hubEvents() []string {
	e.t.Helper()
	rec, err := e.st.Tunnel(bg, HubKey)
	require.NoError(e.t, err)
	var out []string
	for _, ev := range rec.Events {
		out = append(out, ev.Kind)
	}
	return out
}

// hubTunnelUp sets up the hub's tunnel with portal and school on, sent and applied.
func (e *testEnv) hubTunnelUp() {
	e.t.Helper()
	e.reg.put(e.t, "portal", ptr(true))
	e.reg.put(e.t, "school", nil)
	e.setProfile(HubKey, "")
	e.setRow(HubKey, ModuleRow{ID: "portal", On: true})
	e.setRow(HubKey, ModuleRow{ID: "school", On: true})
	e.svc.Round(bg)
	e.dep.Apply(e.clk.now())
	e.svc.Round(bg)
}

// hubIncident is one whole incident of the hub's tunnel: down now, back a minute later, settled RestoreAfter after
// that, and a minute more.
func (e *testEnv) hubIncident() {
	e.t.Helper()
	e.downHub(e.clk.now(), deployclient.RouteBlocked)
	e.svc.Round(bg)
	e.clk.add(time.Minute)
	e.dep.Apply(e.clk.now())
	e.svc.Round(bg)
	e.clk.add(10 * time.Minute)
	e.svc.Round(bg)
	e.clk.add(time.Minute)
}

func TestHubIncident(t *testing.T) {
	e := newTestEnv(t)
	e.hubTunnelUp()
	since := e.clk.now()
	e.downHub(since, deployclient.RouteBlocked)
	st := e.dep.Status()
	st.Routes[1].State = deployclient.RouteDirect // school: the tunnel's kill switch is off for it
	e.dep.SetStatus(st)
	e.clk.add(4 * time.Minute)

	e.svc.Round(bg)
	texts, quiet := e.adm.Texts()
	require.Len(t, texts, 1)
	assert.Equal(t, "Family Hub: the hub tunnel is down since 2026-12-21 20:00 UTC; held back by the kill switch: "+
		"portal; going over the server's own line: school", texts[0])
	assert.Equal(t, []bool{false}, quiet)
	assert.Equal(t, []string{EventProfile, EventDownBlocked}, e.hubEvents())

	// One alert per incident, also across a restart of the hub.
	e.svc.Round(bg)
	e.restart()
	e.svc.Round(bg)
	texts, _ = e.adm.Texts()
	require.Len(t, texts, 1)

	// Back: the "restored" waits until the routes have been back for ten minutes, then comes quietly.
	e.clk.add(10 * time.Minute)
	e.dep.Apply(e.clk.now())
	e.svc.Round(bg)
	texts, _ = e.adm.Texts()
	require.Len(t, texts, 1, "not settled yet")
	e.clk.add(9 * time.Minute)
	e.svc.Round(bg)
	texts, _ = e.adm.Texts()
	require.Len(t, texts, 1, "nine minutes are not ten")
	e.clk.add(time.Minute)
	e.svc.Round(bg)
	texts, quiet = e.adm.Texts()
	require.Len(t, texts, 2)
	assert.Equal(t, "Family Hub: the hub tunnel is back at 2026-12-21 20:14 UTC; its traffic goes through it again",
		texts[1])
	assert.Equal(t, []bool{false, true}, quiet)
	rec, _ := e.st.Tunnel(bg, HubKey)
	assert.Nil(t, rec.Incident)
	assert.Equal(t, []string{EventProfile, EventDownBlocked, EventRestored}, e.hubEvents())

	// Once its "restored" went out, a new incident alerts at once, however soon: the owner believes it works.
	e.clk.add(time.Minute)
	e.downHub(e.clk.now(), deployclient.RouteDirect)
	e.svc.Round(bg)
	texts, _ = e.adm.Texts()
	require.Len(t, texts, 3)
	assert.Contains(t, texts[2], "going over the server's own line: portal, school")
	assert.NotContains(t, texts[2], "kill switch")
}

// TestRestoredIsDebounced: back for less than RestoreAfter and down again is the same incident, with no new alert and
// no "restored"; the wait survives a restart, and one "restored" ends it.
func TestRestoredIsDebounced(t *testing.T) {
	e := newTestEnv(t)
	e.hubTunnelUp()
	first := e.clk.now()
	e.downHub(first, deployclient.RouteBlocked)
	e.svc.Round(bg)
	for range 3 { // a flapping line: back for five minutes, down again
		e.clk.add(time.Minute)
		e.dep.Apply(e.clk.now())
		e.svc.Round(bg)
		e.clk.add(5 * time.Minute)
		e.svc.Round(bg)
		e.downHub(e.clk.now(), deployclient.RouteBlocked)
		e.svc.Round(bg)
	}
	texts, _ := e.adm.Texts()
	require.Len(t, texts, 1, "one alert for the whole flapping")
	rec, _ := e.st.Tunnel(bg, HubKey)
	require.NotNil(t, rec.Incident)
	assert.Equal(t, first, rec.Incident.Since, "the same incident")
	assert.Equal(t, []string{EventProfile, EventDownBlocked}, e.hubEvents())

	e.clk.add(time.Minute)
	back := e.clk.now()
	e.dep.Apply(back)
	e.svc.Round(bg)
	e.clk.add(6 * time.Minute)
	e.restart()
	e.svc.Round(bg)
	texts, _ = e.adm.Texts()
	require.Len(t, texts, 1)
	e.clk.add(4 * time.Minute)
	e.svc.Round(bg)
	texts, quiet := e.adm.Texts()
	require.Len(t, texts, 2)
	assert.Equal(t, []bool{false, true}, quiet)
	assert.Contains(t, texts[1], "back at "+msgTime(back))
	assert.Equal(t, []string{EventProfile, EventDownBlocked, EventRestored}, e.hubEvents())
}

// TestDailyAlertCap: at most MaxAlertsPerDay alerts a tunnel a day of Europe/Warsaw, "restored" included, the last of
// them saying that the rest of the day is muted; an incident past them sends nothing, its end neither; the count
// survives a restart, and the day turns at midnight in Warsaw.
func TestDailyAlertCap(t *testing.T) {
	e := newTestEnv(t)
	e.clk.set(time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)) // 09:00 in Warsaw
	e.hubTunnelUp()
	e.hubIncident() // alerts 1 and 2
	e.hubIncident() // 3 and 4
	e.restart()
	e.hubIncident() // 5 and 6: the count survived the restart
	texts, quiet := e.adm.Texts()
	require.Len(t, texts, MaxAlertsPerDay)
	assert.Equal(t, []bool{false, true, false, true, false, true}, quiet)
	for _, text := range texts[:5] {
		assert.NotContains(t, text, "muted")
	}
	assert.Contains(t, texts[5], "the hub tunnel is back at")
	assert.True(t, strings.HasSuffix(texts[5], ". "+lastNote), texts[5])
	rec, _ := e.st.Tunnel(bg, HubKey)
	assert.Equal(t, AlertCount{Day: "2026-12-21", Sent: MaxAlertsPerDay}, rec.Alerts)

	// A seventh alert's incident the same day: recorded, nothing sent, its end neither.
	e.hubIncident()
	texts, _ = e.adm.Texts()
	require.Len(t, texts, MaxAlertsPerDay)
	ev := e.hubEvents()
	assert.Equal(t, []string{EventDownBlocked, EventRestored}, ev[len(ev)-2:])
	rec, _ = e.st.Tunnel(bg, HubKey)
	assert.Nil(t, rec.Incident)

	// 23:30 UTC is already the next day in Warsaw: alerts again.
	e.clk.set(time.Date(2026, 12, 21, 23, 30, 0, 0, time.UTC))
	e.downHub(e.clk.now(), deployclient.RouteBlocked)
	e.svc.Round(bg)
	texts, _ = e.adm.Texts()
	require.Len(t, texts, MaxAlertsPerDay+1)
	assert.NotContains(t, texts[MaxAlertsPerDay], "muted")
	rec, _ = e.st.Tunnel(bg, HubKey)
	assert.Equal(t, AlertCount{Day: "2026-12-22", Sent: 1}, rec.Alerts)
}

// TestDailyAlertCapOnADown: when the day's last alert is an incident's alert, that one says so, and its end sends
// nothing.
func TestDailyAlertCapOnADown(t *testing.T) {
	e := newTestEnv(t)
	e.hubTunnelUp()
	// One incident whose routes went away while it was down: its alert counts, it has no "restored".
	e.downHub(e.clk.now(), deployclient.RouteBlocked)
	e.svc.Round(bg)
	st := e.dep.Status()
	routes := st.Routes
	st.Routes = nil
	e.dep.SetStatus(st)
	e.svc.Round(bg)
	st.Routes = routes
	e.dep.SetStatus(st)
	e.dep.Apply(e.clk.now())
	e.svc.Round(bg)
	e.hubIncident() // 2 and 3
	e.hubIncident() // 4 and 5
	e.downHub(e.clk.now(), deployclient.RouteBlocked)
	e.svc.Round(bg) // 6: the incident's alert, the day's last
	texts, _ := e.adm.Texts()
	require.Len(t, texts, MaxAlertsPerDay)
	assert.Contains(t, texts[5], "the hub tunnel is down since")
	assert.True(t, strings.HasSuffix(texts[5], ". "+lastNote), texts[5])
	e.clk.add(time.Minute)
	e.dep.Apply(e.clk.now())
	e.svc.Round(bg)
	e.clk.add(10 * time.Minute)
	e.svc.Round(bg)
	texts, _ = e.adm.Texts()
	assert.Len(t, texts, MaxAlertsPerDay, "its end is past the day's alerts")
	rec, _ := e.st.Tunnel(bg, HubKey)
	assert.Nil(t, rec.Incident, "ended without a word")
}

// TestHubIncidentWaitsForTelegram: without Telegram the alert waits, and goes once it is set up while the tunnel is
// still down; a send that fails is tried again.
func TestHubIncidentWaitsForTelegram(t *testing.T) {
	e := newTestEnv(t)
	e.hubTunnelUp()
	e.downHub(e.clk.now(), deployclient.RouteBlocked)
	e.adm.Err = alerts.ErrNotConfigured
	e.svc.Round(bg)
	e.svc.Round(bg)
	texts, _ := e.adm.Texts()
	assert.Empty(t, texts)
	for _, l := range e.logs.All() {
		assert.NotEqual(t, zapcore.WarnLevel, l.Level, "nowhere to send is no failure: %s", l.Message)
	}
	e.adm.Err = errors.New("telegram: the Bot API answered 502")
	e.svc.Round(bg)
	e.adm.Err = nil
	e.svc.Round(bg)
	texts, _ = e.adm.Texts()
	assert.Len(t, texts, 1)
	rec, _ := e.st.Tunnel(bg, HubKey)
	assert.Equal(t, 1, rec.Alerts.Sent, "a send that failed does not count")
}

// TestIncidentEnds: a tunnel whose routes went away ends its incident without a word; one down again before its
// "restored" went out is the same incident.
func TestIncidentEnds(t *testing.T) {
	e := newTestEnv(t)
	e.hubTunnelUp()
	e.downHub(e.clk.now(), deployclient.RouteBlocked)
	e.svc.Round(bg)
	texts, _ := e.adm.Texts()
	require.Len(t, texts, 1)

	// Back for good, but the quiet message fails; down again before it went: the same incident, no new alert.
	e.dep.Apply(e.clk.now())
	e.svc.Round(bg)
	e.clk.add(10 * time.Minute)
	e.adm.Err = errors.New("telegram: down")
	e.svc.Round(bg)
	e.adm.Err = nil
	e.downHub(e.clk.now(), deployclient.RouteBlocked)
	e.svc.Round(bg)
	texts, _ = e.adm.Texts()
	require.Len(t, texts, 1)
	rec, _ := e.st.Tunnel(bg, HubKey)
	require.NotNil(t, rec.Incident)
	assert.Nil(t, rec.Incident.RecoveredAt)

	// The routes go (the modules unticked): the incident ends without a word.
	st := e.dep.Status()
	st.Routes = nil
	e.dep.SetStatus(st)
	e.svc.Round(bg)
	rec, _ = e.st.Tunnel(bg, HubKey)
	assert.Nil(t, rec.Incident)
	texts, _ = e.adm.Texts()
	assert.Len(t, texts, 1)
}

func TestFamilyIncident(t *testing.T) {
	e := newTestEnv(t)
	acc := core.Account{ID: core.AccountID(core.NewID(core.PrefixAccount)), Name: "Family", CreatedAt: e.clk.now()}
	require.NoError(t, e.hub.Accounts().Create(bg, acc))
	person := func(name string, role core.Role, disabled bool) core.Person {
		p := core.Person{ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: acc.ID, Name: name, Role: role,
			CreatedAt: e.clk.now()}
		if disabled {
			at := e.clk.now().Add(-time.Hour)
			p.DisabledAt = &at
		}
		require.NoError(t, e.hub.People().Create(bg, p))
		return p
	}
	owner, second := person("Owner", core.RoleOwner, false), person("Second", core.RoleOwner, false)
	person("Member", core.RoleMember, false)
	person("Gone", core.RoleOwner, true)

	key := AccountKey(acc.ID)
	id := WireID(key)
	e.setProfile(key, acc.ID)
	e.svc.Round(bg)
	// A worker's route through the family's tunnel, as the deployer reports it.
	e.dep.SetStatus(deployclient.TunnelsStatus{Generation: e.dep.Last().Generation, Available: true,
		Tunnels: []deployclient.TunnelStatus{{ID: id, State: deployclient.TunnelDown,
			DownSince: deployclient.NullTime{Time: e.clk.now()}}},
		Routes: []deployclient.RouteStatus{{Source: deployclient.RouteSource{Worker: "w-1"}, Tunnel: id,
			State: deployclient.RouteBlocked}}})
	e.clk.add(4 * time.Minute)
	e.svc.Round(bg)

	sent := e.ntf.Alerts()
	require.Len(t, sent, 1)
	a := sent[0]
	assert.Equal(t, acc.ID, a.Account)
	assert.ElementsMatch(t, []core.PersonID{owner.ID, second.ID}, a.People, "the active owners only")
	assert.Equal(t, "tunnel|"+id+"|"+fmt.Sprint(time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC).UnixMilli())+"|down", a.Key)
	assert.Equal(t, "The tunnel is down", a.Title)
	assert.Equal(t, "Your router hasn't answered since\u00a021:00. Services wait for the tunnel to come back.", a.Body,
		"the Warsaw clock")
	assert.Equal(t, "Роутер не отвечает с\u00a021:00. Сервисы ждут, пока туннель вернётся.", a.Texts["ru"].Body)
	assert.Len(t, a.Texts, 13, "every other language of the hub")
	group := "tunnel|" + id + "|" + fmt.Sprint(time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC).UnixMilli())
	assert.Equal(t, group, a.Group, "the incident's alerts are one group")
	assert.False(t, a.Quiet)
	assert.Equal(t, 6*time.Hour, a.TTL)
	assert.True(t, a.OwnersOnly, "checked again when it goes out")
	texts, _ := e.adm.Texts()
	assert.Empty(t, texts, "a family's tunnel never tells the superadmin")

	e.svc.Round(bg)
	assert.Len(t, e.ntf.Alerts(), 1)

	e.dep.SetStatus(deployclient.TunnelsStatus{Generation: e.dep.Last().Generation, Available: true,
		Tunnels: []deployclient.TunnelStatus{{ID: id, State: deployclient.TunnelUp}},
		Routes: []deployclient.RouteStatus{{Source: deployclient.RouteSource{Worker: "w-1"}, Tunnel: id,
			State: deployclient.RouteTunnel}}})
	e.svc.Round(bg)
	assert.Len(t, e.ntf.Alerts(), 1, "back, not settled yet")
	e.clk.add(10 * time.Minute)
	e.svc.Round(bg)
	sent = e.ntf.Alerts()
	require.Len(t, sent, 2)
	assert.True(t, sent[1].Quiet)
	assert.Equal(t, "The tunnel works again", sent[1].Title)
	assert.Equal(t, "Traffic goes through your router again since\u00a021:04.", sent[1].Body)
	assert.True(t, strings.HasSuffix(sent[1].Key, "|restored"))
	assert.Equal(t, group, sent[1].Group, "the restored replaces the down")
	for _, s := range sent {
		for _, text := range []string{s.Title, s.Body} {
			assert.NotContains(t, text, string(acc.ID))
			assert.NotContains(t, text, "Family")
			assert.NotContains(t, text, "Owner")
		}
	}
}

// TestFamilyIncidentWithoutOwner: a family without an active owner gets nothing and nothing is logged as a failure.
func TestFamilyIncidentWithoutOwner(t *testing.T) {
	e := newTestEnv(t)
	acc := core.AccountID("acc_lonelyaaaaaaaaaa")
	key := AccountKey(acc)
	id := WireID(key)
	e.setProfile(key, acc)
	e.dep.SetStatus(deployclient.TunnelsStatus{Available: true,
		Routes: []deployclient.RouteStatus{{Source: deployclient.RouteSource{Worker: "w-1"}, Tunnel: id,
			State: deployclient.RouteDirect}}})
	e.svc.Round(bg)
	assert.Empty(t, e.ntf.Alerts())
	rec, _ := e.st.Tunnel(bg, key)
	require.NotNil(t, rec.Incident)
	assert.False(t, rec.Incident.Notified)
	for _, l := range e.logs.All() {
		assert.Less(t, l.Level, zapcore.WarnLevel, l.Message)
	}
}

// TestAlertsGoWithoutTheLock: an alert goes out with writeMu released, so a slow Telegram or push holds back no upload
// and no switch. A profile replaced while it goes ends the incident and the alert still counts; a tunnel removed while
// it goes is not made again.
func TestAlertsGoWithoutTheLock(t *testing.T) {
	e := newTestEnv(t)
	e.hubTunnelUp()
	free := false
	e.adm.During = func() {
		if e.svc.writeMu.TryLock() {
			free = true
			e.svc.writeMu.Unlock()
		}
		e.setProfile(HubKey, "")
	}
	e.downHub(e.clk.now(), deployclient.RouteBlocked)
	e.svc.Round(bg)
	texts, _ := e.adm.Texts()
	require.Len(t, texts, 1)
	assert.True(t, free, "writeMu is free while the alert goes")
	rec, err := e.st.Tunnel(bg, HubKey)
	require.NoError(t, err)
	assert.Nil(t, rec.Incident, "the new profile ended the incident")
	assert.Equal(t, 1, rec.Alerts.Sent, "the alert counts")

	// Still down with the new profile: a new incident, whose tunnel is removed while its alert goes.
	e.adm.During = func() { require.NoError(t, e.st.DeleteTunnel(bg, HubKey)) }
	e.svc.Round(bg)
	texts, _ = e.adm.Texts()
	require.Len(t, texts, 2)
	_, err = e.st.Tunnel(bg, HubKey)
	assert.ErrorIs(t, err, core.ErrNotFound, "not made again")

	// A family's push goes without the lock too.
	acc := core.AccountID("acc_freeaaaaaaaaaaaa")
	require.NoError(t, e.hub.People().Create(bg, core.Person{ID: "per_freeaaaaaaaaaaaa", AccountID: acc,
		Name: "Owner", Role: core.RoleOwner, CreatedAt: e.clk.now()}))
	key := AccountKey(acc)
	e.setProfile(key, acc)
	free = false
	e.ntf.During = func() {
		if e.svc.writeMu.TryLock() {
			free = true
			e.svc.writeMu.Unlock()
		}
	}
	e.dep.SetStatus(deployclient.TunnelsStatus{Available: true, Routes: []deployclient.RouteStatus{{
		Source: deployclient.RouteSource{Worker: "w-1"}, Tunnel: WireID(key), State: deployclient.RouteBlocked}}})
	e.svc.Round(bg)
	require.Len(t, e.ntf.Alerts(), 1)
	assert.True(t, free)
	rec, _ = e.st.Tunnel(bg, key)
	require.NotNil(t, rec.Incident)
	assert.True(t, rec.Incident.Notified)
}

// TestNoSecretInLogs: a full run (upload, sync, incident, restart) leaves no key in the logs.
func TestNoSecretInLogs(t *testing.T) {
	e := newTestEnv(t)
	e.hubTunnelUp()
	e.downHub(e.clk.now(), deployclient.RouteBlocked)
	e.svc.Round(bg)
	e.dep.PutErr = errors.New("deployer: refused")
	e.setRow(HubKey, ModuleRow{ID: "school"})
	_ = e.svc.Sync(bg)
	p := e.hubProfile()
	for _, l := range e.logs.All() {
		line := l.Message
		for k, v := range l.ContextMap() {
			line += " " + k + "=" + fmt.Sprint(v)
		}
		assert.NotContains(t, line, p.PrivateKey)
		assert.NotContains(t, line, p.PresharedKey)
	}
}

// TestFamilyTextsFitAPush: every family push, in every language, the day's last with its note included, is an item
// notify takes, with the time on the Warsaw clock joined to its word by a no-break space.
func TestFamilyTextsFitAPush(t *testing.T) {
	warsaw, err := time.LoadLocation(alertZone)
	require.NoError(t, err)
	since := time.Date(2026, 12, 22, 11, 12, 0, 0, time.UTC) // 12:12 in Warsaw
	back := since.Add(19 * time.Minute)
	require.Len(t, familyAlertTexts, 14, "the web app's languages")
	for _, inc := range []Incident{{Since: since, Blocked: true}, {Since: since}, {Since: since, RecoveredAt: &back}} {
		for _, last := range []bool{false, true} {
			en, others, _, _ := familyText(inc, inc.RecoveredAt != nil, last, warsaw)
			require.Len(t, others, 13)
			for lang, tx := range map[string]notify.HubText{"en": en, "ru": others["ru"], "zh-Hant": others["zh-Hant"],
				"ar": others["ar"], "pl": others["pl"], "tr": others["tr"]} {
				assert.NotEmpty(t, tx.Title, lang)
				assert.LessOrEqual(t, utf8.RuneCountInString(tx.Title), contract.ItemMaxTitle, lang)
				assert.LessOrEqual(t, utf8.RuneCountInString(tx.Body), contract.ItemMaxBody, lang)
			}
			for lang, tx := range others {
				w := familyAlertTexts[lang]
				assert.Equal(t, last, strings.HasSuffix(tx.Body, w.muted), "%s: %s", lang, tx.Body)
				assert.NotContains(t, tx.Body, "%", lang)
				want := "\u00a012:12"
				if inc.RecoveredAt != nil {
					want = "\u00a012:31"
				}
				assert.Contains(t, tx.Body, want, "%s: the Warsaw time after a no-break space", lang)
			}
		}
	}

	// The words of the mock-ups (FORKS Part A), exactly.
	en, others, kind, _ := familyText(Incident{Since: since, Blocked: true}, false, false, warsaw)
	assert.Equal(t, "down", kind)
	assert.Equal(t, notify.HubText{Title: "The tunnel is down",
		Body: "Your router hasn't answered since\u00a012:12. Services wait for the tunnel to come back."}, en)
	assert.Equal(t, notify.HubText{Title: "Туннель не работает",
		Body: "Роутер не отвечает с\u00a012:12. Сервисы ждут, пока туннель вернётся."}, others["ru"])
	_, others, _, _ = familyText(Incident{Since: since}, false, false, warsaw)
	assert.Equal(t, "Роутер не отвечает с\u00a012:12. Пока туннель не вернётся, сервисы идут напрямую с сервера.",
		others["ru"].Body)
	_, others, kind, _ = familyText(Incident{Since: since, RecoveredAt: &back}, true, false, warsaw)
	assert.Equal(t, "restored", kind)
	assert.Equal(t, notify.HubText{Title: "Туннель снова работает",
		Body: "Трафик снова идёт через ваш роутер с\u00a012:31."}, others["ru"])
	_, others, _, _ = familyText(Incident{Since: since, Blocked: true}, false, true, warsaw)
	assert.Equal(t, "Роутер не отвечает с\u00a012:12. Сервисы ждут. Сегодня много обрывов: следующие оповещения — завтра.",
		others["ru"].Body)
	_, others, _, _ = familyText(Incident{Since: since}, false, true, warsaw)
	assert.Equal(t, "Роутер не отвечает с\u00a012:12. Сервисы идут напрямую. Сегодня много обрывов: следующие оповещения — завтра.",
		others["ru"].Body)
}

// whys is broken without the hashes: key → why.
func whys(broken map[string]brokenMark) map[string]string {
	out := make(map[string]string, len(broken))
	for k, m := range broken {
		out[k] = m.why
	}
	return out
}

// TestBrokenReasonIsAboutOneProfile: a compile's "refused" is about the profile it judged: one stored since is not
// broken until a compile judges it, so the superadmin's removal never takes a profile nobody judged.
func TestBrokenReasonIsAboutOneProfile(t *testing.T) {
	e := newTestEnv(t)
	fam := core.AccountID("acc_famaaaaaaaaaaaaa")
	key := AccountKey(fam)
	p := e.hubProfile()
	p.Address = netip.MustParsePrefix("10.66.0.9/32")
	require.NoError(t, e.st.SetProfile(bg, key, fam, p, FactsOf(p, nil), Change{At: e.clk.now()}))
	e.dep.Refuse(WireID(key), "invalid tunnel state: the tunnel "+WireID(key)+": its address is the server's")
	require.NoError(t, e.svc.Sync(bg))
	rec, err := e.st.Tunnel(bg, key)
	require.NoError(t, err)
	assert.Equal(t, BrokenRefused, e.svc.brokenReason(rec))

	p.Address = netip.MustParsePrefix("10.66.0.10/32")
	require.NoError(t, e.st.SetProfile(bg, key, fam, p, FactsOf(p, nil), Change{At: e.clk.now()}))
	rec, err = e.st.Tunnel(bg, key)
	require.NoError(t, err)
	assert.Empty(t, e.svc.brokenReason(rec), "not judged yet")
}

// TestSaid: a family gets the fixed text for what the deployer says, the superadmin its words cut short, and nothing
// is nothing for both.
func TestSaid(t *testing.T) {
	fam, hub := scope{key: AccountKey("acc_famaaaaaaaaaaaaa"), account: "acc_famaaaaaaaaaaaaa"}, scope{key: HubKey}
	long := "nft: table inet fh_tunnels: " + strings.Repeat("x", 300)
	assert.Equal(t, familyRouteError, said(fam, long, familyRouteError))
	assert.Equal(t, cut(long), said(hub, long, familyRouteError))
	assert.Len(t, said(hub, long, familyRouteError), 200)
	assert.Empty(t, said(fam, "", familyRouteError))
	assert.Empty(t, said(hub, "", familyRouteError))
}

// TestTunnelErrorCode: the deployer's code of a tunnel's error is the hub's error_code, whatever its words say; a code
// this hub does not know is the general one; only a deployer that says no code (one before the codes) has its words
// sorted. Every code the deployer says has a family's text.
func TestTunnelErrorCode(t *testing.T) {
	pool := "its address 10.231.4.4 lies in the module pool 10.231.0.0/16"
	for _, tc := range []struct{ code, text, want string }{
		{"", "", ""},
		{deployclient.TunnelCodeAddressRefused, "words of a newer deployer", TunnelErrorAddress},
		{deployclient.TunnelCodeEndpointRefused, pool, TunnelErrorEndpoint},
		{deployclient.TunnelCodeEndpointUnresolved, pool, TunnelErrorUnresolved},
		{deployclient.TunnelCodeError, pool, TunnelErrorOther},
		{"a_code_of_tomorrow", pool, TunnelErrorOther},
		{"", pool, TunnelErrorAddress},
		{"", "cannot resolve home.example.net: no IPv4 address", TunnelErrorUnresolved},
	} {
		assert.Equal(t, tc.want, tunnelErrorCode(deployclient.TunnelStatus{Code: tc.code, Error: tc.text}),
			"%q %q", tc.code, tc.text)
	}
	for _, code := range []string{deployclient.TunnelCodeAddressRefused, deployclient.TunnelCodeEndpointRefused,
		deployclient.TunnelCodeEndpointUnresolved, deployclient.TunnelCodeError} {
		assert.NotEmpty(t, familyTunnelErrors[code], code)
	}
}

// TestRouteErrorCode: a route's error_code is the deployer's code; a code this hub does not know, or an error without
// one, is the general one.
func TestRouteErrorCode(t *testing.T) {
	for _, tc := range []struct{ code, text, want string }{
		{"", "", ""},
		{deployclient.RouteCodeRefused, "unknown source kind \"family\"", RouteErrorRefused},
		{deployclient.RouteCodeError, "the rules cannot be read", RouteErrorOther},
		{"a_code_of_tomorrow", "x", RouteErrorOther},
		{"", "the rules cannot be read", RouteErrorOther},
	} {
		assert.Equal(t, tc.want, routeErrorCode(deployclient.RouteStatus{Code: tc.code, Error: tc.text}),
			"%q %q", tc.code, tc.text)
	}
}

// TestTunnelErrorCodeOf: the words of the deployer's refusals of one tunnel, alone or joined, sort into their codes;
// anything else, a kernel's failure that names an address among them, is the general code.
func TestTunnelErrorCodeOf(t *testing.T) {
	for text, want := range map[string]string{
		"": "",
		"the address 198.51.100.7 is not a private one (10/8, 172.16/12, 192.168/16 or 100.64/10): the host would " +
			"take every packet to it for its own": TunnelErrorAddress,
		"the address 100.100.100.200 is a cloud's metadata service":                               TunnelErrorAddress,
		"its address 10.231.4.4 lies in the module pool 10.231.0.0/16":                            TunnelErrorAddress,
		"its address 172.18.0.5 lies in the Docker network fh-edge (172.18.0.0/16)":               TunnelErrorAddress,
		"its address 10.66.0.2 is a resolver of the host's":                                       TunnelErrorAddress,
		"its address 10.66.0.2 is another tunnel's already":                                       TunnelErrorAddress,
		"its address 192.168.1.2 is taken on the host: one of its addresses, gateways":            TunnelErrorAddress,
		"the tunnel daemon is not running yet; its address 10.66.0.2 is another tunnel's already": TunnelErrorAddress,
		"home.example.net gives no address this tunnel may use: the peer's address 10.0.0.5 is not public: a " +
			"family tunnel's peer must be": TunnelErrorEndpoint,
		"the peer's address 192.168.1.1 is not public: a family tunnel's peer must be":               TunnelErrorEndpoint,
		"cannot resolve home.example.net: lookup home.example.net on 192.0.2.53:53: no such host":    TunnelErrorUnresolved,
		"the tunnel daemon is not running yet; cannot resolve home.example.net: no IPv4 address":     TunnelErrorUnresolved,
		"set the address of fhwg-1: operation not permitted":                                         TunnelErrorOther,
		"the tunnel daemon is not running yet":                                                       TunnelErrorOther,
		"configure the WireGuard device fhwg-2: the address 10.66.0.2 of the peer could not be read": TunnelErrorOther,
	} {
		assert.Equal(t, want, tunnelErrorCodeOf(text), text)
		if want != "" {
			assert.NotEmpty(t, familyTunnelErrors[want], want)
		}
	}
}
