package tunneld

import (
	"cmp"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// fakeKernel is the host's networking in memory, with the semantics the daemon relies on.
type fakeKernel struct {
	mu        sync.Mutex
	noWG      error
	links     map[string]*Link
	devs      map[string]*Device
	routes    []Route
	main      []netip.Prefix
	rules     []tunnel.RuleSpec
	chains    map[string][]string // table -> rules as -S lists them (the fingerprint rule first)
	jumps     map[string]bool     // "table hook"
	flushed   []netip.Prefix
	flushes   int // the calls of FlushConntrack
	calls     []string
	check     tunnel.Check
	failChain error
	failRule  error          // what DeleteRule answers, when set
	rulesErr  error          // what Rules answers, when set
	host      []netip.Prefix // what HostNets lists
	addrs     []netip.Addr   // what HostAddrs lists
	// noV6 is what IPv6 answers (nil: the host has IPv6); chains6, jumps6, failChain6 and addrs6 are chains, jumps,
	// failChain and addrs of ip6tables and IPv6.
	noV6       error
	chains6    map[string][]string
	jumps6     map[string]bool
	failChain6 error
	addrs6     []netip.Addr
	hostErr    error
}

// hostNets is the fake's host: loopback, an uplink in 10.0.0.0/24 with its gateway, a gateway outside any network
// of the host (as some clouds give one, on-link), Docker's default bridge and a LAN behind a static route.
var hostNets = []netip.Prefix{
	netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.5/32"), netip.MustParsePrefix("10.0.0.0/24"), netip.MustParsePrefix("10.0.0.1/32"),
	netip.MustParsePrefix("172.31.1.1/32"),
	netip.MustParsePrefix("172.17.0.1/32"), netip.MustParsePrefix("172.17.0.0/16"),
	netip.MustParsePrefix("192.168.50.0/24"),
}

func newFakeKernel() *fakeKernel {
	return &fakeKernel{links: map[string]*Link{}, devs: map[string]*Device{}, chains: map[string][]string{},
		jumps: map[string]bool{}, main: []netip.Prefix{netip.MustParsePrefix("172.17.0.0/16")}, host: hostNets,
		chains6: map[string][]string{}, jumps6: map[string]bool{}}
}

func (f *fakeKernel) call(format string, args ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

func (f *fakeKernel) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeKernel) resetCalls() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
}

func (f *fakeKernel) WireGuard() error { f.mu.Lock(); defer f.mu.Unlock(); return f.noWG }

func (f *fakeKernel) Links() ([]Link, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Link
	for _, l := range f.links {
		c := *l
		c.Addrs = slices.Clone(l.Addrs)
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Link) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (f *fakeKernel) AddLink(name string, mtu int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("add link %s mtu %d", name, mtu)
	f.links[name] = &Link{Name: name, WireGuard: true, MTU: mtu}
	f.devs[name] = &Device{}
	return nil
}

func (f *fakeKernel) DeleteLink(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("delete link %s", name)
	delete(f.links, name)
	delete(f.devs, name)
	// The kernel drops the routes through a deleted link.
	f.routes = slices.DeleteFunc(f.routes, func(r Route) bool { return r.Dev == name })
	return nil
}

func (f *fakeKernel) withLink(name string, fn func(l *Link)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.links[name]
	if l == nil {
		return errors.New("no such link")
	}
	fn(l)
	return nil
}

func (f *fakeKernel) SetMTU(name string, mtu int) error {
	return f.withLink(name, func(l *Link) { f.call("mtu %s %d", name, mtu); l.MTU = mtu })
}

func (f *fakeKernel) SetAddress(name string, addr netip.Prefix) error {
	return f.withLink(name, func(l *Link) { f.call("address %s %s", name, addr); l.Addrs = []netip.Prefix{addr} })
}

func (f *fakeKernel) SetUp(name string) error {
	return f.withLink(name, func(l *Link) { f.call("up %s", name); l.Up = true })
}

func (f *fakeKernel) Device(name string) (Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.devs[name]
	if d == nil {
		return Device{}, errors.New("no such device")
	}
	c := *d
	c.Peers = slices.Clone(d.Peers)
	return c, nil
}

func (f *fakeKernel) Configure(name string, s Setup) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.devs[name]
	if d == nil {
		return errors.New("no such device")
	}
	var what []string
	if s.PrivateKey != nil {
		// The kernel keeps a private key clamped (wg_noise_set_static_identity_private_key) and reads it back so.
		d.PrivateKey = kernelClamp(*s.PrivateKey)
		what = append(what, "key")
	}
	if s.FirewallMark != nil {
		d.FirewallMark = *s.FirewallMark
		what = append(what, fmt.Sprintf("mark %#x", *s.FirewallMark))
	}
	if s.Peer {
		if s.Replace {
			d.Peers = []Peer{{PublicKey: s.PublicKey}}
			what = append(what, "replace")
		}
		p := &d.Peers[0]
		if s.PresharedKey != nil {
			p.PresharedKey = *s.PresharedKey
			what = append(what, "psk")
		}
		if s.Keepalive != nil {
			p.Keepalive = *s.Keepalive
			what = append(what, "keepalive")
		}
		if s.Endpoint != nil {
			p.Endpoint = *s.Endpoint
			what = append(what, "endpoint "+s.Endpoint.String())
		}
		if s.FullTunnel {
			p.AllowedIPs = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}
			what = append(what, "full")
		}
	}
	f.call("configure %s %s", name, strings.Join(what, ","))
	return nil
}

// handshake sets the peer's latest handshake.
func (f *fakeKernel) handshake(at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.devs["fhwg-1"].Peers[0].LastHandshake = at
}

func (f *fakeKernel) Routes() ([]Route, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.routes), nil
}

func (f *fakeKernel) MainPrivate() ([]netip.Prefix, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.main), nil
}

func (f *fakeKernel) HostNets() ([]netip.Prefix, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.host), f.hostErr
}

func (f *fakeKernel) HostAddrs() ([]netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.addrs), f.hostErr
}

func (f *fakeKernel) AddRoute(r tunnel.RouteSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Dev != "" && f.links[r.Dev] == nil {
		return errors.New("no such device")
	}
	f.call("add route %d %q %d", r.Table, r.Dev, r.Metric)
	f.routes = append(f.routes, Route{Table: r.Table, Dev: r.Dev, Metric: r.Metric, Dst: netip.MustParsePrefix("0.0.0.0/0")})
	return nil
}

func (f *fakeKernel) DeleteRoute(r Route) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("delete route %d %q %d", r.Table, r.Dev, r.Metric)
	f.routes = slices.DeleteFunc(f.routes, func(x Route) bool { return x == r })
	return nil
}

func (f *fakeKernel) Rules() ([]tunnel.RuleSpec, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rulesErr != nil {
		return nil, f.rulesErr
	}
	return slices.Clone(f.rules), nil
}

func (f *fakeKernel) AddRule(r tunnel.RuleSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("add rule %s", r)
	f.rules = append(f.rules, r)
	return nil
}

func (f *fakeKernel) DeleteRule(r tunnel.RuleSpec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("delete rule %s", r)
	if f.failRule != nil {
		return f.failRule
	}
	i := slices.Index(f.rules, r)
	if i < 0 {
		return errors.New("no such rule")
	}
	f.rules = slices.Delete(f.rules, i, i+1)
	return nil
}

func (f *fakeKernel) Chain(table string) ([]string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rules, ok := f.chains[table]
	return slices.Clone(rules), ok, nil
}

func (f *fakeKernel) RestoreChain(table string, rules []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failChain != nil {
		return f.failChain
	}
	f.call("restore %s %d", table, len(rules))
	f.chains[table] = append([]string{tunnel.FingerprintRule(rules)}, rules...)
	return nil
}

func (f *fakeKernel) Jump(table, hook string, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.jumps[table+" "+hook] != on {
		f.call("jump %s %s %t", table, hook, on)
	}
	f.jumps[table+" "+hook] = on
	return nil
}

func (f *fakeKernel) DropChain(table string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("drop %s", table)
	delete(f.chains, table)
	return nil
}

func (f *fakeKernel) FlushConntrack(srcs []netip.Prefix) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.flushed = append(f.flushed, srcs...)
	f.flushes++
	return nil
}

func (f *fakeKernel) Check(_ context.Context, iface, _ string) tunnel.Check {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("check %s", iface)
	return f.check
}

func (f *fakeKernel) IPv6() error { f.mu.Lock(); defer f.mu.Unlock(); return f.noV6 }

func (f *fakeKernel) HostAddrs6() ([]netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.addrs6), f.hostErr
}

func (f *fakeKernel) Chain6(table string) ([]string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rules, ok := f.chains6[table]
	return slices.Clone(rules), ok, nil
}

func (f *fakeKernel) RestoreChain6(table string, rules []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failChain6 != nil {
		return f.failChain6
	}
	f.call("restore6 %s %d", table, len(rules))
	f.chains6[table] = append([]string{tunnel.FingerprintRule(rules)}, rules...)
	return nil
}

func (f *fakeKernel) Jump6(table, hook string, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.jumps6[table+" "+hook] != on {
		f.call("jump6 %s %s %t", table, hook, on)
	}
	f.jumps6[table+" "+hook] = on
	return nil
}

func (f *fakeKernel) DropChain6(table string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("drop6 %s", table)
	delete(f.chains6, table)
	return nil
}

var _ Kernel = (*fakeKernel)(nil)

// denv is one daemon over a fake kernel, with a clock the test moves.
type denv struct {
	t    *testing.T
	dir  string
	k    *fakeKernel
	d    *Daemon
	now  time.Time
	logs *observer.ObservedLogs
	priv wgtypes.Key
	pub  wgtypes.Key
	seq  uint64
}

var t0 = time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)

func newDenv(t *testing.T) *denv {
	t.Helper()
	priv, err := wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	peer, err := wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	core, logs := observer.New(zapcore.DebugLevel)
	e := &denv{t: t, dir: t.TempDir(), k: newFakeKernel(), now: t0, logs: logs, priv: priv, pub: peer.PublicKey()}
	e.d = New(e.dir, "inst-1", e.k, zap.New(core))
	e.d.now = func() time.Time { return e.now }
	e.writeKeys("hub", priv, wgtypes.Key{})
	return e
}

func (e *denv) writeKeys(id string, priv, psk wgtypes.Key) {
	e.t.Helper()
	k := tunnel.Keys{PrivateKey: priv.String()}
	if psk != (wgtypes.Key{}) {
		k.PresharedKey = psk.String()
	}
	require.NoError(e.t, tunnel.WriteJSON(filepath.Join(e.dir, tunnel.KeysDir, id+".json"), k))
}

var (
	srcA = netip.MustParsePrefix("10.231.3.0/24") // kill switch on
	srcB = netip.MustParsePrefix("10.231.4.0/24") // kill switch off, lan
)

func (e *denv) config(edit ...func(c *tunnel.Config)) tunnel.Config {
	e.seq++
	c := tunnel.Config{
		Version: tunnel.FileVersion, Seq: e.seq, Generation: 42, Pool: netip.MustParsePrefix("10.231.0.0/16"),
		Tunnels: []tunnel.LinkConfig{{ID: "hub", N: 1, Address: netip.MustParsePrefix("10.5.5.2/32"), MTU: 1420,
			PublicKey: e.pub.String(), Endpoint: "198.51.100.7:51820", Keepalive: 25}},
		Routes: []tunnel.RouteConfig{
			{Source: srcA, Kind: tunnel.KindModule, Tunnel: "hub", KillSwitch: true},
			{Source: srcB, Kind: tunnel.KindModule, Tunnel: "hub", LAN: true},
		},
		Exclude: []netip.Prefix{netip.MustParsePrefix("10.231.0.0/16")},
	}
	for _, ed := range edit {
		ed(&c)
	}
	return c
}

// apply writes the config and runs one round, as the loop does when the file changed.
func (e *denv) apply(c tunnel.Config) tunnel.DaemonStatus {
	e.t.Helper()
	require.NoError(e.t, tunnel.WriteJSON(filepath.Join(e.dir, tunnel.ConfigFile), c))
	require.True(e.t, e.d.loadConfig(), "a new config is read")
	return e.round()
}

func (e *denv) round() tunnel.DaemonStatus {
	e.t.Helper()
	e.d.round()
	var st tunnel.DaemonStatus
	require.NoError(e.t, tunnel.ReadJSON(filepath.Join(e.dir, tunnel.StatusFile), &st))
	return st
}

func route(st tunnel.DaemonStatus, src netip.Prefix) tunnel.RouteReport {
	for _, r := range st.Routes {
		if r.Source == src {
			return r
		}
	}
	return tunnel.RouteReport{}
}

func TestApplyBuildsEverything(t *testing.T) {
	e := newDenv(t)
	st := e.apply(e.config())

	assert.Equal(t, "inst-1", st.Instance)
	assert.Equal(t, uint64(1), st.Seq)
	assert.Equal(t, int64(42), st.Generation)
	assert.True(t, st.Available)
	assert.Empty(t, st.Error)
	l := e.k.links["fhwg-1"]
	require.NotNil(t, l)
	assert.Equal(t, Link{Name: "fhwg-1", WireGuard: true, MTU: 1420, Up: true, Addrs: []netip.Prefix{netip.MustParsePrefix("10.5.5.2/32")}}, *l)
	dev := e.k.devs["fhwg-1"]
	assert.Equal(t, e.priv, dev.PrivateKey)
	require.Len(t, dev.Peers, 1)
	p := dev.Peers[0]
	assert.Equal(t, e.pub, p.PublicKey)
	assert.Equal(t, wgtypes.Key{}, p.PresharedKey)
	assert.Equal(t, 25*time.Second, p.Keepalive)
	assert.Equal(t, netip.MustParseAddrPort("198.51.100.7:51820"), p.Endpoint)
	assert.Equal(t, []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}, p.AllowedIPs)

	assert.ElementsMatch(t, []Route{
		{Table: 47001, Dev: "fhwg-1", Dst: netip.MustParsePrefix("0.0.0.0/0")},
		{Table: 47001, Metric: tunnel.UnreachableMetric, Dst: netip.MustParsePrefix("0.0.0.0/0")},
	}, e.k.routes)
	pool := netip.MustParsePrefix("10.231.0.0/16")
	assert.ElementsMatch(t, []tunnel.RuleSpec{
		{Priority: tunnel.PrioExclude, Src: pool, Dst: pool, Table: tunnel.MainTable},
		{Priority: tunnel.PrioExclude, Src: pool, Dst: netip.MustParsePrefix("172.17.0.0/16"), Table: tunnel.MainTable},
		{Priority: tunnel.PrioModule, Src: srcA, Table: 47001},
		{Priority: tunnel.PrioModule, Src: srcB, Table: 47001}, // applying: in its tunnel
	}, e.k.rules)
	for _, table := range []string{"filter", "mangle", "nat"} {
		assert.NotEmpty(t, e.k.chains[table], table)
	}
	assert.Equal(t, []string{
		"-A FAMILY-HUB-TUN -i fhwg-+ -m conntrack ! --ctstate RELATED,ESTABLISHED -j DROP",
		"-A FAMILY-HUB-TUN -i fhwg-1 -d 10.5.5.2/32 -j RETURN",
		"-A FAMILY-HUB-TUN -i fhwg-+ -j DROP",
	}, e.k.chains["mangle"][1:], "replies only, and only to the tunnel's own address")
	assert.True(t, e.k.jumps["mangle PREROUTING"])
	assert.True(t, e.k.jumps["nat POSTROUTING"])
	assert.NotContains(t, e.k.jumps, "filter FORWARD", "fh-firewall jumps to the filter chain, never the daemon")
	// The inbound drop is in place before the interface exists.
	calls := e.k.Calls()
	assert.Less(t, slices.Index(calls, "restore mangle 3"), slices.Index(calls, "add link fhwg-1 mtu 1420"))
	// The rules come after the tables and the filter chain.
	assert.Less(t, slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, "restore filter") }),
		slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, "add rule") }))

	require.Len(t, st.Tunnels, 1)
	assert.Equal(t, tunnel.LinkReport{ID: "hub", Iface: "fhwg-1", State: tunnel.StateApplying, AppliedAt: t0,
		SetEndpoint: "198.51.100.7:51820"}, st.Tunnels[0])
	assert.Equal(t, tunnel.RouteReport{Source: srcA, Tunnel: "hub", Via: tunnel.ViaTunnel, Pinned: true, Since: t0}, route(st, srcA))
	assert.Equal(t, tunnel.RouteReport{Source: srcB, Tunnel: "hub", Via: tunnel.ViaTunnel, Since: t0}, route(st, srcB),
		"the kill switch off: never pinned")
	entries := e.logs.FilterMessage("applied the config").All()
	require.Len(t, entries, 1)
	for _, entry := range e.logs.All() {
		assert.NotContains(t, fmt.Sprint(entry.Message, entry.ContextMap()), e.priv.String(), "never a key in the log")
	}

	// Nothing changes when nothing has to: no churn that would reset a session.
	e.k.resetCalls()
	e.now = e.now.Add(15 * time.Second)
	st = e.round()
	assert.Empty(t, e.k.Calls())
	assert.Empty(t, e.logs.FilterMessage("put back what was removed or changed on the host").All())
	assert.Equal(t, tunnel.StateApplying, st.Tunnels[0].State)
}

func TestFallbackAndReturn(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	e.now = t0.Add(30 * time.Second)
	e.k.handshake(e.now)
	st := e.round()
	assert.Equal(t, tunnel.StateUp, st.Tunnels[0].State)
	require.NotNil(t, st.Tunnels[0].LatestHandshake)
	assert.Equal(t, e.now, *st.Tunnels[0].LatestHandshake)

	// 180 s without a handshake: down. The kill switch off goes direct, the kill switch on stays pinned.
	e.now = t0.Add(30*time.Second + tunnel.HandshakeMaxAge + time.Second)
	st = e.round()
	assert.Equal(t, tunnel.StateDown, st.Tunnels[0].State)
	require.NotNil(t, st.Tunnels[0].DownSince)
	downAt := e.now
	assert.Equal(t, downAt, *st.Tunnels[0].DownSince)
	assert.Equal(t, tunnel.ViaDirect, route(st, srcB).Via)
	assert.Equal(t, downAt, route(st, srcB).Since)
	assert.Contains(t, e.k.rules, tunnel.RuleSpec{Priority: tunnel.PrioModule, Src: srcB, Table: tunnel.MainTable})
	assert.NotContains(t, e.k.rules, tunnel.RuleSpec{Priority: tunnel.PrioModule, Src: srcB, Table: 47001})
	assert.Equal(t, tunnel.ViaTunnel, route(st, srcA).Via)
	assert.True(t, route(st, srcA).Pinned)
	assert.Equal(t, []netip.Prefix{srcB}, e.k.flushed, "the connections of the route that moved are forgotten")
	calls := e.k.Calls()
	assert.Less(t, slices.Index(calls, "add rule 9200: from 10.231.4.0/24 to all lookup 254"),
		slices.Index(calls, "delete rule 9200: from 10.231.4.0/24 to all lookup 47001"), "the new rule before the old one goes")

	// Still down a round later: down_since stays.
	e.now = e.now.Add(15 * time.Second)
	st = e.round()
	assert.Equal(t, downAt, *st.Tunnels[0].DownSince)

	// A fresh handshake: up, and the route goes back into the tunnel.
	e.now = e.now.Add(15 * time.Second)
	e.k.handshake(e.now)
	st = e.round()
	assert.Equal(t, tunnel.StateUp, st.Tunnels[0].State)
	assert.Nil(t, st.Tunnels[0].DownSince)
	assert.Equal(t, tunnel.ViaTunnel, route(st, srcB).Via)
	assert.Equal(t, []netip.Prefix{srcB, srcB}, e.k.flushed)

	// The switches are the daemon's own decisions, said at info in their own words, never as a repair.
	assert.Empty(t, e.logs.FilterMessage("put back what was removed or changed on the host").All())
	switched := e.logs.FilterMessage("a route switched between its tunnel and the direct way").All()
	require.Len(t, switched, 2)
	for i, want := range [][3]string{{tunnel.ViaTunnel, tunnel.ViaDirect, tunnel.StateDown},
		{tunnel.ViaDirect, tunnel.ViaTunnel, tunnel.StateUp}} {
		assert.Equal(t, zapcore.InfoLevel, switched[i].Level)
		m := switched[i].ContextMap()
		assert.Equal(t, srcB.String(), m["source"])
		assert.Equal(t, [3]string{want[0], want[1], want[2]}, [3]string{fmt.Sprint(m["from"]), fmt.Sprint(m["to"]),
			fmt.Sprint(m["tunnel_state"])})
	}

	// A rule that goes in a round of no switch is still put back as a repair.
	e.k.mu.Lock()
	e.k.rules = slices.DeleteFunc(e.k.rules, func(r tunnel.RuleSpec) bool { return r.Src == srcB })
	e.k.mu.Unlock()
	e.now = e.now.Add(15 * time.Second)
	e.round()
	warns := e.logs.FilterMessage("put back what was removed or changed on the host").All()
	require.Len(t, warns, 1)
	assert.Equal(t, zapcore.WarnLevel, warns[0].Level)
	assert.Equal(t, []any{"the ip rule 9200: from 10.231.4.0/24 to all lookup 47001"}, warns[0].ContextMap()["changes"])
}

// The connections of a route that goes to another tunnel, or goes, are forgotten (conntrack) once the plan is in
// place, so none keeps the translation of its old tunnel or takes a late reply through it; once each.
func TestRouteChangeForgetsTheConnections(t *testing.T) {
	e := newDenv(t)
	id := "f-0123456789abcdef"
	e.writeKeys(id, e.priv, wgtypes.Key{})
	family := tunnel.LinkConfig{ID: id, N: 2, Address: netip.MustParsePrefix("10.5.6.2/32"), MTU: 1420,
		PublicKey: e.pub.String(), Endpoint: "198.51.100.20:51820", Keepalive: 25}
	both := func(edit func(c *tunnel.Config)) tunnel.Config {
		return e.config(func(c *tunnel.Config) {
			c.Tunnels = append(c.Tunnels, family)
			edit(c)
		})
	}
	e.apply(both(func(*tunnel.Config) {}))
	require.Empty(t, e.k.flushed)
	e.apply(both(func(c *tunnel.Config) { c.Routes[0].Tunnel = id }))
	assert.Equal(t, []netip.Prefix{srcA}, e.k.flushed, "a route to another tunnel")
	e.apply(both(func(c *tunnel.Config) { c.Routes = c.Routes[:1]; c.Routes[0].Tunnel = id }))
	assert.Equal(t, []netip.Prefix{srcA, srcB}, e.k.flushed, "a route that went")
	e.round()
	assert.Len(t, e.k.flushed, 2, "once")

	// Another owner of the same source and tunnel (a worker on the address of one that went, in one step of the
	// daemon's): its connections start afresh. One without an owner yet (a config of an older deployer) is no change.
	w := netip.MustParsePrefix("10.231.3.130/32")
	worker := func(owner string) func(c *tunnel.Config) {
		return func(c *tunnel.Config) {
			c.Routes = []tunnel.RouteConfig{{Source: w, Kind: tunnel.KindWorker, Tunnel: id, KillSwitch: true,
				Owner: owner}}
		}
	}
	e.apply(both(worker("")))
	e.apply(both(worker("w-0000000000000001")))
	assert.Equal(t, []netip.Prefix{srcA, srcB, srcA}, e.k.flushed, "the module's route went; no owner before is no change")
	e.apply(both(worker("w-0000000000000002")))
	assert.Equal(t, w, e.k.flushed[len(e.k.flushed)-1], "another owner")
	e.round()
	assert.Len(t, e.k.flushed, 4)
}

// The sources whose connections go in one round are forgotten in one pass over the table.
func TestConntrackFlushedOncePerRound(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	e.k.mu.Lock()
	before := e.k.flushes
	e.k.mu.Unlock()
	e.apply(e.config(func(c *tunnel.Config) { c.Routes = nil }))
	e.k.mu.Lock()
	defer e.k.mu.Unlock()
	assert.Equal(t, []netip.Prefix{srcA, srcB}, e.k.flushed, "both routes went")
	assert.Equal(t, before+1, e.k.flushes, "in one call")
}

// ruleVia takes the first rule of a route's source and priority, as the kernel does: one of another table is an
// error, whatever follows it.
func TestRuleVia(t *testing.T) {
	r := tunnel.RouteConfig{Source: srcA, Kind: tunnel.KindModule, Tunnel: "hub", KillSwitch: true}
	rule := func(table int) tunnel.RuleSpec {
		return tunnel.RuleSpec{Priority: tunnel.PrioModule, Src: srcA, Table: table}
	}
	for _, c := range []struct {
		rules    []tunnel.RuleSpec
		via, bad string
	}{
		{[]tunnel.RuleSpec{rule(47001)}, tunnel.ViaTunnel, ""},
		{[]tunnel.RuleSpec{rule(tunnel.MainTable), rule(47001)}, tunnel.ViaDirect, ""},
		{[]tunnel.RuleSpec{rule(47009), rule(47001)}, "", "its ip rule names table 47009, not its tunnel's"},
		{[]tunnel.RuleSpec{{Priority: tunnel.PrioWorker, Src: srcA, Table: 47009},
			{Priority: tunnel.PrioModule, Src: srcB, Table: 47009},
			{Priority: tunnel.PrioModule, Src: srcA, Dst: netip.MustParsePrefix("10.0.0.0/8"), Table: 47009},
			rule(47001)}, tunnel.ViaTunnel, ""},
		{nil, "", ""},
	} {
		via, bad := ruleVia(c.rules, r, 47001)
		assert.Equal(t, c.via, via, "%v", c.rules)
		assert.Equal(t, c.bad, bad, "%v", c.rules)
	}
}

// A rule of a route's source that names another table and cannot be deleted comes before the route's own: the route
// is in error and not pinned.
func TestStrayRuleIsAnError(t *testing.T) {
	e := newDenv(t)
	st := e.apply(e.config())
	require.True(t, route(st, srcA).Pinned)
	e.k.mu.Lock()
	e.k.rules = append([]tunnel.RuleSpec{{Priority: tunnel.PrioModule, Src: srcA, Table: 47009}}, e.k.rules...)
	e.k.failRule = errors.New("operation not permitted")
	e.k.mu.Unlock()
	st = e.round()
	rep := route(st, srcA)
	assert.Equal(t, "its ip rule names table 47009, not its tunnel's", rep.Error)
	assert.Empty(t, rep.Via)
	assert.False(t, rep.Pinned)
	assert.Contains(t, st.Error, "delete the ip rule")
}

func TestNoHandshakeWithinGrace(t *testing.T) {
	e := newDenv(t)
	st := e.apply(e.config(func(c *tunnel.Config) { c.GraceMS = 10_000 }))
	assert.Equal(t, tunnel.StateApplying, st.Tunnels[0].State)
	e.now = t0.Add(10 * time.Second)
	st = e.round()
	assert.Equal(t, tunnel.StateDown, st.Tunnels[0].State, "none since the build plus the grace")
	assert.Equal(t, tunnel.ViaDirect, route(st, srcB).Via)
	assert.Equal(t, tunnel.ViaTunnel, route(st, srcA).Via)
}

func TestEndpointChangeKeepsTheSession(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	e.now = t0.Add(5 * time.Second)
	e.k.handshake(e.now)
	e.round()

	// The kernel roamed: the deployer's endpoint is the same, so it is left alone. The route without lan follows the
	// peer: its new address is dropped out of the tunnel too.
	peerDrop := func(addr string) string {
		return "-A FAMILY-HUB-TUN -s " + srcA.String() + " -o fhwg-1 -d " + addr + "/32 -j DROP"
	}
	assert.Contains(t, e.k.chains["filter"], peerDrop("198.51.100.7"))
	e.k.mu.Lock()
	e.k.devs["fhwg-1"].Peers[0].Endpoint = netip.MustParseAddrPort("198.51.100.9:51820")
	e.k.mu.Unlock()
	e.k.resetCalls()
	e.round()
	assert.Equal(t, []string{"restore filter 15"}, e.k.Calls(), "roaming is not undone")
	assert.Contains(t, e.k.chains["filter"], peerDrop("198.51.100.7"))
	assert.Contains(t, e.k.chains["filter"], peerDrop("198.51.100.9"))
	assert.NotContains(t, strings.Join(e.k.chains["filter"], "\n"), "-s "+srcB.String()+" -o fhwg-1 -d 198.51.100", "lan on: the home's own address too")

	// The deployer re-resolved a new address: only the endpoint changes; the peer and its session stay.
	e.k.resetCalls()
	st := e.apply(e.config(func(c *tunnel.Config) { c.Tunnels[0].Endpoint = "198.51.100.8:51820" }))
	assert.Equal(t, []string{"configure fhwg-1 endpoint 198.51.100.8:51820", "restore filter 14"}, e.k.Calls())
	assert.Equal(t, t0, st.Tunnels[0].AppliedAt, "no new grace for a new endpoint")
	assert.Equal(t, "198.51.100.8:51820", st.Tunnels[0].SetEndpoint)
	assert.Contains(t, e.k.chains["filter"], peerDrop("198.51.100.8"))
	assert.NotContains(t, e.k.chains["filter"], peerDrop("198.51.100.9"))
}

func TestNewKeysRebuild(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	priv, err := wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	psk, err := wgtypes.GenerateKey()
	require.NoError(t, err)
	e.writeKeys("hub", priv, psk)
	e.now = t0.Add(time.Minute)
	e.k.resetCalls()
	st := e.apply(e.config())
	assert.Equal(t, []string{"configure fhwg-1 key,psk"}, e.k.Calls())
	assert.Equal(t, priv, e.k.devs["fhwg-1"].PrivateKey)
	assert.Equal(t, psk, e.k.devs["fhwg-1"].Peers[0].PresharedKey)
	assert.Equal(t, e.now, st.Tunnels[0].AppliedAt, "a new private key starts the grace again")

	// Another peer: the old one goes.
	peer, err := wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	e.k.resetCalls()
	e.apply(e.config(func(c *tunnel.Config) { c.Tunnels[0].PublicKey = peer.PublicKey().String() }))
	assert.Equal(t, []string{"configure fhwg-1 replace,psk,keepalive,endpoint 198.51.100.7:51820,full"}, e.k.Calls())
}

func TestRepairs(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	// Something on the host removes a rule, the mangle chain's rules, a route and the nat jump.
	e.k.mu.Lock()
	e.k.rules = slices.DeleteFunc(e.k.rules, func(r tunnel.RuleSpec) bool { return r.Src == srcA })
	e.k.chains["mangle"] = nil
	e.k.routes = e.k.routes[:1]
	e.k.jumps["nat POSTROUTING"] = false
	e.k.mu.Unlock()
	e.now = t0.Add(15 * time.Second)
	e.round()
	assert.Contains(t, e.k.rules, tunnel.RuleSpec{Priority: tunnel.PrioModule, Src: srcA, Table: 47001})
	assert.Len(t, e.k.chains["mangle"], 4)
	assert.Len(t, e.k.routes, 2)
	assert.True(t, e.k.jumps["nat POSTROUTING"])
	warns := e.logs.FilterMessage("put back what was removed or changed on the host").All()
	require.Len(t, warns, 1)
	assert.Equal(t, zapcore.WarnLevel, warns[0].Level)

	// A deleted link is built again, with a new grace.
	require.NoError(t, e.k.DeleteLink("fhwg-1"))
	e.now = t0.Add(30 * time.Second)
	st := e.round()
	assert.NotNil(t, e.k.links["fhwg-1"])
	assert.Equal(t, e.now, st.Tunnels[0].AppliedAt)
}

func TestWithoutWireGuardNothingChanges(t *testing.T) {
	e := newDenv(t)
	e.k.noWG = errors.New("the kernel has no wireguard module loaded (modprobe wireguard)")
	st := e.apply(e.config())
	assert.False(t, st.Available)
	assert.Contains(t, st.Reason, "modprobe wireguard")
	assert.Empty(t, e.k.Calls(), "a host without WireGuard is never changed")
	require.Len(t, st.Tunnels, 1)
	assert.Equal(t, tunnel.StateError, st.Tunnels[0].State)
	for _, r := range st.Routes {
		assert.Empty(t, r.Via)
		assert.False(t, r.Pinned)
	}
}

func TestBrokenTunnelStaysPinned(t *testing.T) {
	e := newDenv(t)
	st := e.apply(e.config(func(c *tunnel.Config) { c.Tunnels[0].Error = "the address lies in a Docker network" }))
	assert.Nil(t, e.k.links["fhwg-1"], "no interface for a tunnel the deployer could not configure")
	assert.Equal(t, tunnel.StateError, st.Tunnels[0].State)
	assert.Equal(t, "the address lies in a Docker network", st.Tunnels[0].Error)
	assert.Equal(t, []Route{{Table: 47001, Metric: tunnel.UnreachableMetric, Dst: netip.MustParsePrefix("0.0.0.0/0")}}, e.k.routes)
	a := route(st, srcA)
	assert.Equal(t, tunnel.ViaTunnel, a.Via, "the kill switch on: pinned to an unreachable table")
	assert.True(t, a.Pinned)
	assert.Equal(t, tunnel.ViaDirect, route(st, srcB).Via)

	// A link of the name that is not WireGuard is never touched.
	e2 := newDenv(t)
	e2.k.links["fhwg-1"] = &Link{Name: "fhwg-1", MTU: 1500}
	st = e2.apply(e2.config())
	assert.Equal(t, tunnel.StateError, st.Tunnels[0].State)
	assert.Contains(t, st.Tunnels[0].Error, "is not WireGuard")
	assert.Equal(t, 1500, e2.k.links["fhwg-1"].MTU)
}

func TestChainFailureLeavesNoPin(t *testing.T) {
	e := newDenv(t)
	e.k.failChain = errors.New("iptables-restore: line 2 failed")
	st := e.apply(e.config())
	assert.Contains(t, st.Error, "not in place")
	assert.Nil(t, e.k.links["fhwg-1"], "without the inbound drop no interface is built")
	a := route(st, srcA)
	assert.Equal(t, tunnel.ViaTunnel, a.Via, "the rule still pins it to an unreachable table")
	assert.False(t, a.Pinned, "but without the backstop it does not count as pinned")
	for _, r := range st.Routes {
		assert.Equal(t, "the filter chain FAMILY-HUB-TUN is not in place", r.Error, "every route's own error: %s", r.Source)
	}
}

// A rule the daemon could not delete is reported as a leftover of its source; rules that cannot be read say so: the
// deployer judges a source that lost its route by these, not by the daemon's other errors (cleared).
func TestLeftoverRules(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	e.k.mu.Lock()
	e.k.failRule = errors.New("operation not permitted")
	e.k.mu.Unlock()
	st := e.apply(e.config(func(c *tunnel.Config) { c.Routes = c.Routes[:1] }))
	assert.Contains(t, st.Error, "delete the ip rule")
	assert.Equal(t, []netip.Prefix{srcB}, st.Leftover)
	assert.False(t, st.RulesUnread)
	e.k.mu.Lock()
	e.k.failRule = nil
	e.k.mu.Unlock()
	st = e.round()
	assert.Empty(t, st.Leftover, "deleted at the next round")
	e.k.mu.Lock()
	e.k.rulesErr = errors.New("netlink: no buffer space")
	e.k.mu.Unlock()
	st = e.round()
	assert.True(t, st.RulesUnread)
	assert.Empty(t, st.Leftover)
}

// A daemon after a restart takes up each route's tunnel and owner from the status of the process before, so a route
// that went to another tunnel or owner while no daemon ran has its connections forgotten at the first round.
func TestRestoreKeepsTheRoutesTunnelAndOwner(t *testing.T) {
	e := newDenv(t)
	w := netip.MustParsePrefix("10.231.3.130/32")
	prev := tunnel.DaemonStatus{Version: tunnel.FileVersion, Instance: "inst-0", Seq: 7, Routes: []tunnel.RouteReport{
		{Source: srcA, Tunnel: "hub", Via: tunnel.ViaTunnel, Owner: "librus"},
		{Source: w, Tunnel: "hub", Via: tunnel.ViaTunnel, Owner: "w-0000000000000001"},
	}}
	require.NoError(t, tunnel.WriteJSON(filepath.Join(e.dir, tunnel.StatusPrevFile), prev))
	e.d.restore()
	e.apply(e.config(func(c *tunnel.Config) {
		c.Routes = []tunnel.RouteConfig{
			{Source: srcA, Kind: tunnel.KindModule, Tunnel: "hub", KillSwitch: true, Owner: "librus"},
			{Source: w, Kind: tunnel.KindWorker, Tunnel: "hub", KillSwitch: true, Owner: "w-0000000000000002"},
		}
	}))
	assert.Equal(t, []netip.Prefix{w}, e.k.flushed, "another owner took the worker's address meanwhile")
	st := e.round()
	assert.Equal(t, "w-0000000000000002", route(st, w).Owner, "the status names the owner, for the next process")
}

func TestCleanup(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	e.k.links["eth0"] = &Link{Name: "eth0"} // never listed by the real Links, never touched
	st := e.apply(tunnel.Config{Version: tunnel.FileVersion, Seq: 99})
	assert.True(t, st.Clean)
	assert.Empty(t, st.Error)
	assert.Empty(t, e.k.rules)
	assert.Empty(t, e.k.routes)
	assert.Equal(t, []string{"eth0"}, func() []string {
		var names []string
		for n := range e.k.links {
			names = append(names, n)
		}
		return names
	}())
	assert.Empty(t, e.k.chains)
	assert.False(t, e.k.jumps["mangle PREROUTING"])
	assert.False(t, e.k.jumps["nat POSTROUTING"])
	e.k.resetCalls()
	st = e.round()
	assert.True(t, st.Clean)
	assert.Empty(t, e.k.Calls(), "a clean host stays as it is")
}

func TestChecks(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	e.k.check = tunnel.Check{OK: true, ExitIP: "203.0.113.7", Country: "PL", Colo: "WAW"}
	dir := filepath.Join(e.dir, tunnel.ChecksDir)
	require.NoError(t, tunnel.WriteJSON(filepath.Join(dir, "aaaaaaaaaaaaaaaa.json"), tunnel.CheckRequest{Tunnel: "hub"}))
	require.NoError(t, tunnel.WriteJSON(filepath.Join(dir, "bbbbbbbbbbbbbbbb.json"), tunnel.CheckRequest{Tunnel: "f-0123456789abcdef"}))
	require.NoError(t, tunnel.WriteJSON(filepath.Join(dir, "cccccccccccccccc.json"), tunnel.CheckRequest{Tunnel: "hub"}))
	old := e.now.Add(-2 * time.Minute)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "cccccccccccccccc.json"), old, old))
	e.now = time.Now()
	e.d.serveChecks(context.Background())
	e.d.wg.Wait()
	var got tunnel.Check
	require.NoError(t, tunnel.ReadJSON(filepath.Join(dir, "aaaaaaaaaaaaaaaa.result.json"), &got))
	assert.Equal(t, e.k.check, got)
	assert.Contains(t, e.k.Calls(), "check fhwg-1")
	require.NoError(t, tunnel.ReadJSON(filepath.Join(dir, "bbbbbbbbbbbbbbbb.result.json"), &got))
	assert.False(t, got.OK)
	assert.Contains(t, got.Error, "no such tunnel")
	_, err := os.Stat(filepath.Join(dir, "cccccccccccccccc.json"))
	assert.True(t, os.IsNotExist(err), "a stale request is dropped")
	_, err = os.Stat(filepath.Join(dir, "cccccccccccccccc.result.json"))
	assert.True(t, os.IsNotExist(err))
	// An answered request is not run again.
	e.k.resetCalls()
	e.d.serveChecks(context.Background())
	e.d.wg.Wait()
	assert.Empty(t, e.k.Calls())
}

func TestRestoreGoesOn(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	e.now = t0.Add(5 * time.Second)
	e.k.handshake(e.now)
	e.round()

	// A new process of the daemon (the deployer moved the last status aside): it goes on from it, and changes nothing.
	require.NoError(t, os.Rename(filepath.Join(e.dir, tunnel.StatusFile), filepath.Join(e.dir, tunnel.StatusPrevFile)))
	core, _ := observer.New(zapcore.DebugLevel)
	d2 := New(e.dir, "inst-2", e.k, zap.New(core))
	d2.now = func() time.Time { return e.now }
	e.d = d2
	d2.restore()
	require.True(t, d2.loadConfig())
	e.k.resetCalls()
	st := e.round()
	assert.Empty(t, e.k.Calls())
	assert.Equal(t, "inst-2", st.Instance)
	assert.Equal(t, t0, st.Tunnels[0].AppliedAt)
	assert.Equal(t, t0, route(st, srcA).Since)
	assert.Equal(t, tunnel.StateUp, st.Tunnels[0].State)

	// After a reboot the kernel lost everything: the old timers do not stop it from building it all again, with a
	// new grace, and a route that had gone direct waits there for a fresh handshake.
	require.NoError(t, os.Rename(filepath.Join(e.dir, tunnel.StatusFile), filepath.Join(e.dir, tunnel.StatusPrevFile)))
	fresh := newFakeKernel()
	d3 := New(e.dir, "inst-3", fresh, zap.New(core))
	e.now = t0.Add(10 * time.Minute)
	d3.now = func() time.Time { return e.now }
	d3.restore()
	d3.routes[srcB] = &routeState{via: tunnel.ViaDirect, since: t0}
	require.True(t, d3.loadConfig())
	e.d, e.k = d3, fresh
	st = e.round()
	assert.NotNil(t, fresh.links["fhwg-1"])
	assert.Equal(t, e.now, st.Tunnels[0].AppliedAt)
	assert.Equal(t, tunnel.StateApplying, st.Tunnels[0].State)
	assert.Equal(t, tunnel.ViaDirect, route(st, srcB).Via)
	assert.True(t, route(st, srcA).Pinned)
}

func TestBadConfigKeepsTheLast(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	require.NoError(t, os.WriteFile(filepath.Join(e.dir, tunnel.ConfigFile), []byte(`{"version": 9}`), 0o600))
	assert.False(t, e.d.loadConfig())
	st := e.round()
	assert.Contains(t, st.Error, "version 9")
	assert.Equal(t, uint64(1), st.Seq, "the last good config stays applied")
	assert.NotNil(t, e.k.links["fhwg-1"])
}

// family is a family's tunnel numbered n, its keys written.
func (e *denv) family(n int, addr, endpoint string) tunnel.LinkConfig {
	e.t.Helper()
	id := fmt.Sprintf("f-%016x", n)
	e.writeKeys(id, e.priv, wgtypes.Key{})
	return tunnel.LinkConfig{ID: id, N: n, Address: netip.MustParsePrefix(addr), MTU: 1420, PublicKey: e.pub.String(),
		Endpoint: endpoint, Keepalive: 25}
}

func linkReport(st tunnel.DaemonStatus, id string) tunnel.LinkReport {
	for _, r := range st.Tunnels {
		if r.ID == id {
			return r
		}
	}
	return tunnel.LinkReport{}
}

func TestRefusedTunnels(t *testing.T) {
	e := newDenv(t)
	srcC := netip.MustParsePrefix("10.231.5.0/24")
	refused := map[int]string{
		2:  "taken on the host",                   // the host's own address
		3:  "taken on the host",                   // in the host's uplink network
		4:  "taken on the host",                   // its on-link gateway
		5:  "taken on the host",                   // in the module pool, one of the config's exclusions
		6:  "another tunnel's already",            // the hub tunnel's address: the tunnel numbered first keeps it
		7:  "not a private one",                   // a real address on the internet
		8:  "is the network or broadcast address", // of its own prefix
		9:  "is not public",                       // a family's peer in a private network
		11: "one of this server's own",            // a family's peer at the host's own public address
	}
	codes := map[int]string{9: deployapi.TunnelCodeEndpointRefused, 11: deployapi.TunnelCodeEndpointRefused}
	e.k.mu.Lock()
	e.k.addrs = []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("203.0.113.40")} // public too
	// A route of the host to a family's peer (198.51.100.9) is no address of its own: those tunnels are built.
	e.k.host = append(slices.Clone(hostNets), netip.MustParsePrefix("203.0.113.40/32"),
		netip.MustParsePrefix("198.51.100.9/32"))
	e.k.mu.Unlock()
	st := e.apply(e.config(func(c *tunnel.Config) {
		c.Tunnels = append(c.Tunnels,
			e.family(2, "10.0.0.5/32", "198.51.100.9:51820"),
			e.family(3, "10.0.0.77/32", "198.51.100.9:51820"),
			e.family(4, "172.31.1.1/32", "198.51.100.9:51820"),
			e.family(5, "10.231.9.9/32", "198.51.100.9:51820"),
			e.family(6, "10.5.5.2/32", "198.51.100.9:51820"),
			e.family(7, "203.0.113.9/32", "198.51.100.9:51820"),
			e.family(8, "10.6.6.0/24", "198.51.100.9:51820"),
			e.family(9, "10.6.6.2/32", "192.168.1.1:51820"),
			e.family(10, "10.6.6.3/32", "198.51.100.9:51820"),
			e.family(11, "10.6.6.4/32", "203.0.113.40:51820"),
		)
		c.Routes = append(c.Routes, tunnel.RouteConfig{Source: srcC, Kind: tunnel.KindModule,
			Tunnel: "f-0000000000000002", KillSwitch: true})
	}))
	for n, want := range refused {
		id := fmt.Sprintf("f-%016x", n)
		rep := linkReport(st, id)
		assert.Equal(t, tunnel.StateError, rep.State, id)
		assert.Contains(t, rep.Error, want, id)
		assert.Equal(t, cmp.Or(codes[n], deployapi.TunnelCodeAddressRefused), rep.Code, id)
		assert.Nil(t, e.k.links[tunnel.Iface(n)], "no interface for %s", id)
	}
	for _, id := range []string{"hub", "f-000000000000000a"} {
		assert.Equal(t, tunnel.StateApplying, linkReport(st, id).State, "the other tunnels are built: %s", id)
	}
	assert.NotNil(t, e.k.links["fhwg-1"])
	assert.NotNil(t, e.k.links["fhwg-10"])
	assert.Equal(t, []string{
		"-A FAMILY-HUB-TUN -i fhwg-+ -m conntrack ! --ctstate RELATED,ESTABLISHED -j DROP",
		"-A FAMILY-HUB-TUN -i fhwg-1 -d 10.5.5.2/32 -j RETURN",
		"-A FAMILY-HUB-TUN -i fhwg-10 -d 10.6.6.3/32 -j RETURN",
		"-A FAMILY-HUB-TUN -i fhwg-+ -j DROP",
	}, e.k.chains["mangle"][1:], "each interface takes replies to its own address only; a refused one none")
	c := route(st, srcC)
	assert.Equal(t, tunnel.ViaTunnel, c.Via, "the kill switch on: pinned to the refused tunnel's unreachable table")
	assert.True(t, c.Pinned)
	for _, entry := range e.logs.All() {
		assert.NotContains(t, fmt.Sprint(entry.Message, entry.ContextMap()), e.priv.String(), "never a key in the log")
	}
}

func TestHostTakesATunnelsAddress(t *testing.T) {
	e := newDenv(t)
	e.apply(e.config())
	require.NotNil(t, e.k.links["fhwg-1"])

	// A network of the host's comes to hold the tunnel's address (a VPN of the host's own, say): the link goes, and
	// with it the address from the host's local table; the kill switch on stays pinned, the kill switch off goes direct.
	e.k.mu.Lock()
	e.k.host = append(slices.Clone(hostNets), netip.MustParsePrefix("10.5.0.0/16"))
	e.k.mu.Unlock()
	e.now = t0.Add(15 * time.Second)
	st := e.round()
	assert.Nil(t, e.k.links["fhwg-1"])
	assert.Equal(t, tunnel.StateError, st.Tunnels[0].State)
	assert.Contains(t, st.Tunnels[0].Error, "its address 10.5.5.2 is taken on the host")
	assert.True(t, route(st, srcA).Pinned)
	assert.Equal(t, tunnel.ViaDirect, route(st, srcB).Via)
	assert.NotContains(t, strings.Join(e.k.chains["mangle"], "\n"), "RETURN")

	// It is gone again: the tunnel is built again.
	e.k.mu.Lock()
	e.k.host = hostNets
	e.k.mu.Unlock()
	e.now = t0.Add(30 * time.Second)
	st = e.round()
	assert.NotNil(t, e.k.links["fhwg-1"])
	assert.Equal(t, tunnel.StateApplying, st.Tunnels[0].State)
	assert.Contains(t, strings.Join(e.k.chains["mangle"], "\n"), "-i fhwg-1 -d 10.5.5.2/32 -j RETURN")
}

func TestHostNetsUnreadable(t *testing.T) {
	e := newDenv(t)
	setErr := func(err error) {
		e.k.mu.Lock()
		e.k.hostErr = err
		e.k.mu.Unlock()
	}
	setErr(errors.New("netlink: dump interrupted"))
	st := e.apply(e.config())
	assert.Nil(t, e.k.links["fhwg-1"], "nothing is built before the host's networks were read once")
	assert.Contains(t, st.Error, "list the host's networks")
	assert.Equal(t, tunnel.StateError, st.Tunnels[0].State)
	assert.Contains(t, st.Tunnels[0].Error, "the host's networks cannot be read")
	assert.True(t, route(st, srcA).Pinned)

	setErr(nil)
	e.now = t0.Add(15 * time.Second)
	st = e.round()
	assert.NotNil(t, e.k.links["fhwg-1"])
	assert.Empty(t, st.Error)

	// Once they were read, a round that cannot read them goes on with the last list: nothing changes.
	setErr(errors.New("netlink: dump interrupted"))
	e.k.resetCalls()
	e.now = t0.Add(30 * time.Second)
	st = e.round()
	assert.Empty(t, e.k.Calls())
	assert.Equal(t, tunnel.StateApplying, st.Tunnels[0].State)
	assert.Contains(t, st.Error, "list the host's networks")
}

func TestFamilyPeerStaysPublic(t *testing.T) {
	// The hub's tunnel may have a private peer, and roam to one.
	h := newDenv(t)
	h.apply(h.config(func(c *tunnel.Config) { c.Tunnels[0].Endpoint = "192.168.50.7:51820" }))
	assert.Equal(t, netip.MustParseAddrPort("192.168.50.7:51820"), h.k.devs["fhwg-1"].Peers[0].Endpoint)
	h.k.mu.Lock()
	h.k.devs["fhwg-1"].Peers[0].Endpoint = netip.MustParseAddrPort("10.0.0.9:4444")
	h.k.mu.Unlock()
	h.k.resetCalls()
	h.round()
	assert.Equal(t, []string{"restore filter 15"}, h.k.Calls(), "left as it is; the route without lan drops it too")

	// A family's peer never: its endpoint goes back to the deployer's, its session stays.
	e := newDenv(t)
	id := "f-0123456789abcdef"
	e.writeKeys(id, e.priv, wgtypes.Key{})
	fam := func(endpoint string) func(c *tunnel.Config) {
		return func(c *tunnel.Config) {
			c.Tunnels[0].ID, c.Tunnels[0].Endpoint = id, endpoint
			for i := range c.Routes {
				c.Routes[i].Tunnel = id
			}
		}
	}
	e.apply(e.config(fam("198.51.100.7:51820")))
	roam := func(to string) {
		e.k.mu.Lock()
		e.k.devs["fhwg-1"].Peers[0].Endpoint = netip.MustParseAddrPort(to)
		e.k.mu.Unlock()
		e.k.resetCalls()
	}
	roam("203.0.113.50:4444")
	e.round()
	assert.Equal(t, []string{"restore filter 15"}, e.k.Calls(), "to another public address it is the kernel's own "+
		"roaming, which only the drop of the peer's address follows")
	for i, to := range []string{"10.0.0.9:4444", "100.100.100.200:80", "169.254.169.254:80", "127.0.0.1:51820"} {
		roam(to)
		st := e.round()
		want := []string{"configure fhwg-1 endpoint 198.51.100.7:51820"}
		if i == 0 {
			want = append(want, "restore filter 14") // no longer the public address it roamed to before
		}
		assert.Equal(t, want, e.k.Calls(), to)
		assert.Equal(t, t0, st.Tunnels[0].AppliedAt, "the session stays: %s", to)
	}

	// Without an endpoint of the deployer's (its name gave none it may use yet) the peer is made anew, with none. That
	// is a repair, not a new peer: it puts back the peer the config names, without an address, so the grace goes on.
	e.now = t0.Add(time.Minute)
	roam("192.168.50.20:4444")
	st := e.apply(e.config(fam("")))
	assert.Equal(t, []string{"configure fhwg-1 replace,psk,keepalive,full", "restore filter 13",
		"add rule 9200: from 10.231.4.0/24 to all lookup 254", "delete rule 9200: from 10.231.4.0/24 to all lookup 47001"},
		e.k.Calls(), "no peer's address to drop; the kill switch off goes direct")
	assert.False(t, e.k.devs["fhwg-1"].Peers[0].Endpoint.IsValid())
	assert.Equal(t, t0, st.Tunnels[0].AppliedAt, "a repair: applied_at stays")
	assert.Equal(t, tunnel.StateDown, st.Tunnels[0].State, "no handshake since the build plus the grace")
	assert.True(t, route(st, srcA).Pinned)

	// A new peer is another one in the config (another public key): it is made anew too, and its grace starts.
	other, err := wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	e.now = t0.Add(2 * time.Minute)
	e.k.resetCalls()
	st = e.apply(e.config(fam(""), func(c *tunnel.Config) { c.Tunnels[0].PublicKey = other.PublicKey().String() }))
	assert.Equal(t, []string{"configure fhwg-1 replace,psk,keepalive,full"}, e.k.Calls())
	assert.Equal(t, e.now, st.Tunnels[0].AppliedAt, "a new peer, a new grace")
	assert.Equal(t, tunnel.StateApplying, st.Tunnels[0].State)
}

// TestRoamingPeerReachesDown: a family's router whose name gives no address the server may use and which reaches the
// server only from a private one (it handshakes from there before every round) has its peer put back without an
// address every round. Those are repairs: applied_at and down_since stay, so the tunnel is down once the grace has
// passed, with the kill switch on pinned and off direct, and its family is told, though the router keeps answering.
func TestRoamingPeerReachesDown(t *testing.T) {
	e := newDenv(t)
	e.apply(e.stackFamily(stackKey(t), ""))
	var downAt time.Time
	for i := 1; i <= 8; i++ {
		e.now = t0.Add(time.Duration(i) * tunnel.DefaultEvery)
		e.k.mu.Lock()
		p := &e.k.devs["fhwg-1"].Peers[0]
		p.Endpoint, p.LastHandshake = netip.MustParseAddrPort("192.168.50.20:4444"), e.now.Add(-time.Second)
		e.k.mu.Unlock()
		e.k.resetCalls()
		st := e.round()
		rep := st.Tunnels[0]
		assert.Equal(t, []string{"configure fhwg-1 replace,psk,keepalive,full"}, e.k.deviceCalls(),
			"round %d: the peer is put back without the address", i)
		assert.False(t, e.k.devs["fhwg-1"].Peers[0].Endpoint.IsValid(), "round %d", i)
		assert.Equal(t, t0, rep.AppliedAt, "round %d: applied_at stays", i)
		assert.True(t, route(st, wOn).Pinned, "round %d", i)
		if e.now.Sub(t0) < tunnel.DefaultGrace {
			assert.Equal(t, tunnel.StateApplying, rep.State, "round %d", i)
			continue
		}
		assert.Equal(t, tunnel.StateDown, rep.State, "round %d", i)
		if downAt.IsZero() {
			downAt = e.now
		}
		if assert.NotNil(t, rep.DownSince, "round %d", i) {
			assert.Equal(t, downAt, *rep.DownSince, "round %d: down_since stays", i)
		}
		assert.Equal(t, tunnel.ViaDirect, route(st, wOff).Via, "round %d", i)
	}
	assert.Equal(t, t0.Add(tunnel.DefaultGrace), downAt, "down once the grace has passed")
	assert.NotEmpty(t, e.logs.FilterMessage("put back what was removed or changed on the host").All(),
		"a repair is logged as one")
}

// kernelClamp is what WireGuard's kernel makes of a private key it is given (curve25519_clamp_secret): the key it
// keeps and reads back.
func kernelClamp(k wgtypes.Key) wgtypes.Key {
	k[0] &= 248
	k[31] = k[31]&127 | 64
	return k
}

// stackKey is a family's private key as the local stack's home router writes it into the profile: crypto/ecdh's
// X25519 key, whose bytes are the raw scalar, not clamped, which every WireGuard implementation takes. It is made
// unclamped for sure (one random key in 32 is clamped already).
func stackKey(t *testing.T) wgtypes.Key {
	t.Helper()
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)
	key, err := wgtypes.NewKey(k.Bytes())
	require.NoError(t, err)
	key[0] |= 7
	require.NotEqual(t, kernelClamp(key), key)
	return key
}

// The workers of the stack's family tunnel: one with the kill switch on (the browser module's), one without.
var (
	wOn  = netip.MustParsePrefix("10.231.3.130/32")
	wOff = netip.MustParsePrefix("10.231.3.131/32")
)

// stackFamily is the family's tunnel as the local stack (e2e/localstack) has it: the only tunnel, fhwg-1, its
// private key as the profile carries it, its peer at the home's public address (or none while its name gives none),
// keepalive 25 and no preshared key, and the two workers through it.
func (e *denv) stackFamily(priv wgtypes.Key, endpoint string) tunnel.Config {
	e.t.Helper()
	id := "f-0123456789abcdef"
	e.writeKeys(id, priv, wgtypes.Key{})
	return e.config(func(c *tunnel.Config) {
		c.Tunnels = []tunnel.LinkConfig{{ID: id, N: 1, Address: netip.MustParsePrefix("10.5.5.3/32"), MTU: 1420,
			PublicKey: e.pub.String(), Endpoint: endpoint, Keepalive: 25}}
		c.Routes = []tunnel.RouteConfig{
			{Source: wOn, Kind: tunnel.KindWorker, Tunnel: id, KillSwitch: true, Owner: "w-0000000000000001"},
			{Source: wOff, Kind: tunnel.KindWorker, Tunnel: id, Owner: "w-0000000000000002"},
		}
	})
}

// deviceCalls are the calls of the fake that touch a link or its WireGuard device: those that reset a session or
// count as a build.
func (f *fakeKernel) deviceCalls() []string {
	return slices.DeleteFunc(f.Calls(), func(c string) bool {
		for _, p := range []string{"configure ", "add link ", "delete link ", "mtu ", "address ", "up "} {
			if strings.HasPrefix(c, p) {
				return false
			}
		}
		return true
	})
}

// TestDownPeerReachesDown is the stack's family tunnel whose router never answers, at an address nobody answers at
// or with a name that gives none yet: it is built once and then left alone, so it is down once the grace has passed,
// down_since stays, the kill switch on stays pinned and the kill switch off goes direct. The bug it guards: the key
// the kernel keeps clamped was taken for a new one every round, the device was configured again (which also ends
// its session) and applied_at moved with it, so the tunnel stayed applying and no alert ever went out.
func TestDownPeerReachesDown(t *testing.T) {
	for name, endpoint := range map[string]string{"unreachable": "203.0.113.200:51820", "unresolved": ""} {
		t.Run(name, func(t *testing.T) {
			e := newDenv(t)
			priv := stackKey(t)
			st := e.apply(e.stackFamily(priv, endpoint))
			require.Len(t, st.Tunnels, 1)
			assert.Equal(t, tunnel.StateApplying, st.Tunnels[0].State)
			dev := e.k.devs["fhwg-1"]
			assert.Equal(t, kernelClamp(priv), dev.PrivateKey, "the kernel holds the key clamped")
			assert.Equal(t, priv.PublicKey(), dev.PrivateKey.PublicKey(), "which is the same key")

			var downAt time.Time
			for i := 1; i <= 8; i++ {
				e.k.resetCalls()
				e.now = t0.Add(time.Duration(i) * tunnel.DefaultEvery)
				st = e.round()
				rep := st.Tunnels[0]
				assert.Empty(t, e.k.deviceCalls(), "round %d: the device is left alone", i)
				assert.Equal(t, t0, rep.AppliedAt, "round %d: applied_at stays", i)
				on, off := route(st, wOn), route(st, wOff)
				assert.Equal(t, tunnel.ViaTunnel, on.Via, "round %d: the kill switch on stays in its tunnel", i)
				assert.True(t, on.Pinned, "round %d: and pinned", i)
				if e.now.Sub(t0) < tunnel.DefaultGrace {
					assert.Equal(t, tunnel.StateApplying, rep.State, "round %d", i)
					assert.Equal(t, tunnel.ViaTunnel, off.Via, "round %d", i)
					continue
				}
				assert.Equal(t, tunnel.StateDown, rep.State, "round %d", i)
				if downAt.IsZero() {
					downAt = e.now
				}
				if assert.NotNil(t, rep.DownSince, "round %d", i) {
					assert.Equal(t, downAt, *rep.DownSince, "round %d: down_since stays", i)
				}
				assert.Equal(t, tunnel.ViaDirect, off.Via, "round %d: the kill switch off goes direct", i)
			}
			assert.Equal(t, t0.Add(tunnel.DefaultGrace), downAt, "down once the grace has passed")
			assert.Empty(t, e.logs.FilterMessage("put back what was removed or changed on the host").All())
		})
	}
}

// TestPeerAwayAndBack is the stack's router that answered and then stops (vm home peer-down), and comes back: up
// while its last handshake is at most 180 s old, then down with the kill switch on pinned and the kill switch off
// direct, and up again at a fresh handshake, the kill switch off back in the tunnel; the device is never touched and
// applied_at never moves meanwhile.
func TestPeerAwayAndBack(t *testing.T) {
	e := newDenv(t)
	e.apply(e.stackFamily(stackKey(t), "203.0.113.200:51820"))
	hs := t0.Add(10 * time.Second)
	e.k.handshake(hs)

	var downAt time.Time
	for i := 1; e.now.Sub(hs) <= tunnel.HandshakeMaxAge+2*tunnel.DefaultEvery; i++ {
		e.k.resetCalls()
		e.now = t0.Add(time.Duration(i) * tunnel.DefaultEvery)
		st := e.round()
		rep := st.Tunnels[0]
		assert.Empty(t, e.k.deviceCalls(), "%s: the device is left alone", e.now)
		assert.Equal(t, t0, rep.AppliedAt, "%s: applied_at stays", e.now)
		assert.True(t, route(st, wOn).Pinned, "%s", e.now)
		if e.now.Sub(hs) <= tunnel.HandshakeMaxAge {
			assert.Equal(t, tunnel.StateUp, rep.State, "%s", e.now)
			assert.Equal(t, tunnel.ViaTunnel, route(st, wOff).Via, "%s", e.now)
			continue
		}
		assert.Equal(t, tunnel.StateDown, rep.State, "%s", e.now)
		if downAt.IsZero() {
			downAt = e.now
		}
		if assert.NotNil(t, rep.DownSince, "%s", e.now) {
			assert.Equal(t, downAt, *rep.DownSince, "%s", e.now)
		}
		assert.Equal(t, tunnel.ViaDirect, route(st, wOff).Via, "%s", e.now)
	}
	require.False(t, downAt.IsZero(), "the tunnel went down")
	assert.Equal(t, tunnel.StateDown, linkReport(e.round(), "f-0123456789abcdef").State)

	// The router is back: a fresh handshake.
	e.now = e.now.Add(tunnel.DefaultEvery)
	e.k.handshake(e.now.Add(-time.Second))
	e.k.resetCalls()
	st := e.round()
	rep := st.Tunnels[0]
	assert.Equal(t, tunnel.StateUp, rep.State)
	assert.Nil(t, rep.DownSince)
	assert.Equal(t, t0, rep.AppliedAt)
	assert.Empty(t, e.k.deviceCalls())
	assert.Equal(t, tunnel.ViaTunnel, route(st, wOff).Via, "back in the tunnel")
	assert.True(t, route(st, wOn).Pinned)
	assert.Empty(t, e.logs.FilterMessage("put back what was removed or changed on the host").All())
}

// TestAppliedAtMovesOnlyOnARealApply: the same tunnel written again (a new seq: the firewall's resume writes the
// config again) changes nothing and keeps applied_at; a new private key is configured once, starts the grace once,
// and is then left alone too.
func TestAppliedAtMovesOnlyOnARealApply(t *testing.T) {
	e := newDenv(t)
	priv := stackKey(t)
	e.apply(e.stackFamily(priv, "203.0.113.200:51820"))

	e.now = t0.Add(tunnel.DefaultEvery)
	e.k.resetCalls()
	st := e.apply(e.stackFamily(priv, "203.0.113.200:51820"))
	assert.Equal(t, uint64(2), st.Seq)
	assert.Empty(t, e.k.Calls(), "the same tunnel again changes nothing")
	assert.Equal(t, t0, st.Tunnels[0].AppliedAt)

	e.now = t0.Add(2 * tunnel.DefaultEvery)
	next := stackKey(t)
	e.k.resetCalls()
	st = e.apply(e.stackFamily(next, "203.0.113.200:51820"))
	assert.Equal(t, []string{"configure fhwg-1 key"}, e.k.Calls())
	assert.Equal(t, kernelClamp(next), e.k.devs["fhwg-1"].PrivateKey)
	assert.Equal(t, e.now, st.Tunnels[0].AppliedAt, "a new private key starts the grace again")
	applied := e.now

	for range 3 {
		e.now = e.now.Add(tunnel.DefaultEvery)
		e.k.resetCalls()
		st = e.round()
		assert.Empty(t, e.k.Calls(), "%s", e.now)
		assert.Equal(t, applied, st.Tunnels[0].AppliedAt, "%s", e.now)
	}
	assert.Len(t, e.logs.FilterMessage("applied the config").All(), 2, "the build and the new key")
	assert.Empty(t, e.logs.FilterMessage("put back what was removed or changed on the host").All())
}

// TestFamilyEgressGuard (SR3 L1): a family's device marks what its socket sends, the hub's does not, and the raw
// table's chain, jumped to from OUTPUT and in place before any interface exists, drops what is marked towards every
// address a family's peer may not have and the host's own: a peer that roams the device to such an address with a
// spoofed packet, again right after each repair, gets nothing sent there. The chain follows the host's addresses, a
// mark taken off the device is put back (no new grace, the session stays), and an empty config takes it all away.
func TestFamilyEgressGuard(t *testing.T) {
	e := newDenv(t)
	own := []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("203.0.113.40")}
	e.k.mu.Lock()
	e.k.addrs = own
	e.k.mu.Unlock()
	family := e.family(2, "10.5.6.2/32", "198.51.100.20:51820")
	st := e.apply(e.config(func(c *tunnel.Config) { c.Tunnels = append(c.Tunnels, family) }))
	require.Equal(t, tunnel.StateApplying, linkReport(st, family.ID).State)
	assert.Equal(t, tunnel.FamilyMark, e.k.devs["fhwg-2"].FirewallMark, "the family's device is marked")
	assert.Zero(t, e.k.devs["fhwg-1"].FirewallMark, "the hub's is not: it may have a private peer")
	assert.Equal(t, tunnel.EgressGuard(own), e.k.chains["raw"][1:])
	assert.Contains(t, e.k.chains["raw"][1:], "-A FAMILY-HUB-TUN -d 203.0.113.40/32 -m mark --mark 0xfa000000 -j DROP")
	assert.True(t, e.k.jumps["raw OUTPUT"])
	calls := e.k.Calls()
	require.Contains(t, calls, "restore raw 10")
	assert.Less(t, slices.Index(calls, "restore raw 10"), slices.Index(calls, "add link fhwg-1 mtu 1420"),
		"the guard is in place before any interface")
	assert.Contains(t, calls, "configure fhwg-2 key,mark 0xfa000000,replace,psk,keepalive,endpoint 198.51.100.20:51820,full",
		"marked in the configuration that makes it")

	// The repair after a roam only cleans up the endpoint shown; the guard is there all the while, unchanged.
	e.k.mu.Lock()
	e.k.devs["fhwg-2"].Peers[0].Endpoint = netip.MustParseAddrPort("10.77.0.9:51821")
	e.k.mu.Unlock()
	e.k.resetCalls()
	e.now = t0.Add(15 * time.Second)
	e.round()
	assert.Contains(t, e.k.Calls(), "configure fhwg-2 endpoint 198.51.100.20:51820")
	assert.False(t, slices.ContainsFunc(e.k.Calls(), func(c string) bool { return strings.HasPrefix(c, "restore raw") }))

	// The host gets another address: the guard follows.
	e.k.mu.Lock()
	e.k.addrs = append(slices.Clone(own), netip.MustParseAddr("198.51.100.1"))
	e.k.mu.Unlock()
	e.now = t0.Add(30 * time.Second)
	e.round()
	assert.Contains(t, e.k.chains["raw"], "-A FAMILY-HUB-TUN -d 198.51.100.1/32 -m mark --mark 0xfa000000 -j DROP")

	// The mark taken off the device is put back, as a repair: the peer and its session stay, and the grace too.
	e.k.mu.Lock()
	e.k.devs["fhwg-2"].FirewallMark = 0
	e.k.mu.Unlock()
	e.k.resetCalls()
	e.now = t0.Add(45 * time.Second)
	st = e.round()
	assert.Equal(t, []string{"configure fhwg-2 mark 0xfa000000"}, e.k.deviceCalls())
	assert.Equal(t, t0, linkReport(st, family.ID).AppliedAt)
	warns := e.logs.FilterMessage("put back what was removed or changed on the host").All()
	require.NotEmpty(t, warns)
	assert.Equal(t, []any{"the WireGuard device fhwg-2"}, warns[len(warns)-1].ContextMap()["changes"])

	// The jump from OUTPUT removed: put back.
	e.k.mu.Lock()
	e.k.jumps["raw OUTPUT"] = false
	e.k.mu.Unlock()
	e.now = t0.Add(time.Minute)
	e.round()
	assert.True(t, e.k.jumps["raw OUTPUT"])

	// No tunnels: no guard either.
	e.apply(tunnel.Config{Version: tunnel.FileVersion, Seq: 99, Generation: 43})
	assert.False(t, e.k.jumps["raw OUTPUT"])
	assert.NotContains(t, e.k.chains, "raw")
}

// TestFamilyEgressGuard6: on a host with IPv6 the guard is in ip6tables' raw table too, in place before any interface
// and put back every round, following the host's IPv6 addresses, and gone with the tunnels. A host whose IPv6 chain
// cannot be put in place builds no interface (fail closed, as IPv4's); a host without IPv6 has none to keep, and says
// so once.
func TestFamilyEgressGuard6(t *testing.T) {
	e := newDenv(t)
	own6 := []netip.Addr{netip.MustParseAddr("3fff::5"), netip.MustParseAddr("fe80::1")}
	e.k.mu.Lock()
	e.k.addrs6 = own6
	e.k.mu.Unlock()
	family := e.family(2, "10.5.6.2/32", "198.51.100.20:51820")
	withFamily := func(c *tunnel.Config) { c.Tunnels = append(c.Tunnels, family) }
	e.apply(e.config(withFamily))
	require.Contains(t, e.k.chains6, "raw", "the IPv6 guard")
	assert.Equal(t, tunnel.EgressGuard6(own6), e.k.chains6["raw"][1:])
	assert.Contains(t, e.k.chains6["raw"], "-A FAMILY-HUB-TUN -d 3fff::5/128 -m mark --mark 0xfa000000 -j DROP")
	assert.True(t, e.k.jumps6["raw OUTPUT"])
	calls := e.k.Calls()
	require.Contains(t, calls, "restore6 raw 11")
	assert.Less(t, slices.Index(calls, "restore6 raw 11"), slices.Index(calls, "add link fhwg-1 mtu 1420"),
		"in place before any interface")
	assert.Equal(t, tunnel.FamilyMark, e.k.devs["fhwg-2"].FirewallMark)

	// Nothing changes when nothing has to.
	e.k.resetCalls()
	e.now = t0.Add(15 * time.Second)
	e.round()
	assert.Empty(t, e.k.Calls())

	// The host gets another IPv6 address: the guard follows. Its jump taken away is put back.
	e.k.mu.Lock()
	e.k.addrs6 = append(slices.Clone(own6), netip.MustParseAddr("3fff::7"))
	e.k.jumps6["raw OUTPUT"] = false
	e.k.mu.Unlock()
	e.now = t0.Add(30 * time.Second)
	e.round()
	assert.Contains(t, e.k.chains6["raw"], "-A FAMILY-HUB-TUN -d 3fff::7/128 -m mark --mark 0xfa000000 -j DROP")
	assert.True(t, e.k.jumps6["raw OUTPUT"])

	// No tunnels: no IPv6 guard either.
	e.apply(tunnel.Config{Version: tunnel.FileVersion, Seq: 99, Generation: 43})
	assert.False(t, e.k.jumps6["raw OUTPUT"])
	assert.NotContains(t, e.k.chains6, "raw")

	// A host with IPv6 whose IPv6 chain cannot be written: no interface is built, the kill switch stays pinned.
	f := newDenv(t)
	f.k.mu.Lock()
	f.k.failChain6 = errors.New("ip6tables-restore: line 2 failed")
	f.k.mu.Unlock()
	st := f.apply(f.config(func(c *tunnel.Config) {
		c.Tunnels = append(c.Tunnels, f.family(2, "10.5.6.2/32", "198.51.100.20:51820"))
	}))
	assert.Empty(t, f.k.links, "fail closed: no interface")
	for _, rep := range st.Tunnels {
		assert.Equal(t, tunnel.StateError, rep.State, rep.ID)
		assert.Equal(t, "not built: the netfilter chains are not in place", rep.Error, rep.ID)
	}
	assert.Contains(t, st.Error, "write the IPv6 raw chain FAMILY-HUB-TUN")
	assert.True(t, route(st, srcA).Pinned)

	// A host without IPv6: the interfaces are built with IPv4's guard alone, nothing of ip6tables is touched, and the
	// log says it once.
	g := newDenv(t)
	g.k.mu.Lock()
	g.k.noV6 = errors.New("no IPv6 in the host's network namespace: address family not supported by protocol")
	g.k.mu.Unlock()
	g.apply(g.config(func(c *tunnel.Config) {
		c.Tunnels = append(c.Tunnels, g.family(2, "10.5.6.2/32", "198.51.100.20:51820"))
	}))
	for i := 1; i <= 3; i++ {
		g.now = t0.Add(time.Duration(i) * tunnel.DefaultEvery)
		g.round()
	}
	assert.NotNil(t, g.k.links["fhwg-2"])
	assert.Empty(t, g.k.chains6)
	assert.False(t, slices.ContainsFunc(g.k.Calls(), func(c string) bool {
		return strings.HasPrefix(c, "restore6 ") || strings.HasPrefix(c, "jump6 ") || strings.HasPrefix(c, "drop6 ")
	}),
		"no ip6tables call: %v", g.k.Calls())
	assert.Len(t, g.logs.FilterMessage("the host has no IPv6: the egress guard is IPv4's only").All(), 1)
}
