package tunnel

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

func key(t *testing.T) string {
	t.Helper()
	k, err := wgtypes.GeneratePrivateKey()
	require.NoError(t, err)
	return k.String()
}

func goodState(t *testing.T) State {
	t.Helper()
	return State{
		Generation: 42,
		Tunnels: []Tunnel{{ID: "hub", Type: "wireguard", WireGuard: &WireGuard{
			PrivateKey: key(t), Address: "10.5.5.2/32",
			Peer: Peer{PublicKey: key(t), Endpoint: "vpn.example.net:51820", Keepalive: 25},
		}}},
		Routes: []Route{{Source: ModuleSource("librus"), Tunnel: "hub", KillSwitch: true}},
	}
}

func TestSourceJSON(t *testing.T) {
	for in, want := range map[string]struct{ kind, key, problem string }{
		`{"module": "librus"}`:             {KindModule, "module:librus", ""},
		`{"worker": "w-0123456789abcdef"}`: {KindWorker, "worker:w-0123456789abcdef", ""},
		`{"family": "x"}`:                  {"", "", `unknown source kind "family"`},
		`{"module": "a", "worker": "b"}`:   {"", "", "exactly one"},
		`{"module": 5}`:                    {"", "", "not a string"},
		`{}`:                               {"", "", "exactly one"},
		`"librus"`:                         {"", "", "a JSON object"},
		`null`:                             {"", "", "a JSON object"},
		`[1]`:                              {"", "", "a JSON object"},
	} {
		var s Source
		require.NoError(t, json.Unmarshal([]byte(in), &s), "a source never fails the decoding: %s", in)
		assert.Equal(t, want.kind, s.Kind(), in)
		assert.Equal(t, want.key, s.Key(), in)
		if want.problem == "" {
			assert.Empty(t, s.Problem(), in)
		} else {
			assert.Contains(t, s.Problem(), want.problem, in)
		}
	}

	// A route of an unknown kind leaves the state decodable, and comes back as it came.
	var st State
	body := `{"generation": 1, "tunnels": [], "routes": [{"source": {"family": "f-1"}, "tunnel": "hub"},
		{"source": {"module": "librus"}, "tunnel": "hub", "kill_switch": true}]}`
	require.NoError(t, json.Unmarshal([]byte(body), &st))
	out, err := json.Marshal(st.Routes)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"source": {"family": "f-1"}, "tunnel": "hub", "kill_switch": false, "lan": false},
		{"source": {"module": "librus"}, "tunnel": "hub", "kill_switch": true, "lan": false}]`, string(out))

	// A huge unknown source is not echoed whole.
	var big Source
	require.NoError(t, json.Unmarshal([]byte(`{"x": "`+strings.Repeat("a", 2000)+`"}`), &big))
	out, err = json.Marshal(big)
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(out))
}

func TestValidate(t *testing.T) {
	require.NoError(t, goodState(t).Validate())
	require.NoError(t, State{}.Validate(), "an empty state is valid: no tunnels")

	tests := map[string]func(s *State){
		"negative generation": func(s *State) { s.Generation = -1 },
		"bad id":              func(s *State) { s.Tunnels[0].ID = "home" },
		"bad family id":       func(s *State) { s.Tunnels[0].ID = "f-0123" },
		"twice": func(s *State) {
			s.Tunnels = append(s.Tunnels, s.Tunnels[0])
		},
		"unknown type":      func(s *State) { s.Tunnels[0].Type = "openvpn" },
		"no wireguard":      func(s *State) { s.Tunnels[0].WireGuard = nil },
		"bad private key":   func(s *State) { s.Tunnels[0].WireGuard.PrivateKey = "c2hvcnQ=" },
		"zero private key":  func(s *State) { s.Tunnels[0].WireGuard.PrivateKey = wgtypes.Key{}.String() },
		"ipv6 address":      func(s *State) { s.Tunnels[0].WireGuard.Address = "fd00::2/128" },
		"no mask":           func(s *State) { s.Tunnels[0].WireGuard.Address = "10.5.5.2" },
		"small mtu":         func(s *State) { s.Tunnels[0].WireGuard.MTU = 500 },
		"bad peer key":      func(s *State) { s.Tunnels[0].WireGuard.Peer.PublicKey = "x" },
		"bad psk":           func(s *State) { s.Tunnels[0].WireGuard.Peer.PresharedKey = "x" },
		"no port":           func(s *State) { s.Tunnels[0].WireGuard.Peer.Endpoint = "vpn.example.net" },
		"bad port":          func(s *State) { s.Tunnels[0].WireGuard.Peer.Endpoint = "vpn.example.net:0" },
		"ipv6 endpoint":     func(s *State) { s.Tunnels[0].WireGuard.Peer.Endpoint = "[2001:db8::1]:51820" },
		"bad host":          func(s *State) { s.Tunnels[0].WireGuard.Peer.Endpoint = "vpn_example:51820" },
		"numeric host":      func(s *State) { s.Tunnels[0].WireGuard.Peer.Endpoint = "1234:51820" },
		"loopback endpoint": func(s *State) { s.Tunnels[0].WireGuard.Peer.Endpoint = "127.0.0.1:51820" },
		"keepalive":         func(s *State) { s.Tunnels[0].WireGuard.Peer.Keepalive = 70000 },
		"too many tunnels": func(s *State) {
			for range MaxTunnels {
				s.Tunnels = append(s.Tunnels, s.Tunnels[0])
			}
		},
	}
	for name, edit := range tests {
		s := goodState(t)
		edit(&s)
		err := s.Validate()
		require.ErrorIs(t, err, ErrInvalid, name)
		pk := s.Tunnels[0].WireGuard
		if pk != nil {
			assert.NotContains(t, err.Error(), pk.PrivateKey, "%s: never a key in a message", name)
		}
	}

	// An address or a peer the host may not take is that tunnel's error alone, never a reason to refuse the state.
	s := goodState(t)
	s.Tunnels[0].WireGuard.Address = "1.1.1.1/32"
	s.Tunnels[0].ID = "f-0123456789abcdef"
	s.Tunnels[0].WireGuard.Peer.Endpoint = "192.168.1.1:51820"
	s.Routes = nil
	require.NoError(t, s.Validate())
}

func TestAddressProblem(t *testing.T) {
	for _, a := range []string{"10.5.5.2/32", "172.16.0.2/32", "172.31.255.254/32", "192.168.7.2/24", "100.64.0.2/32",
		"100.127.255.254/32", "10.5.5.0/32", "10.5.5.1/31"} {
		assert.Empty(t, AddressProblem(netip.MustParsePrefix(a)), a)
	}
	for a, want := range map[string]string{
		"1.1.1.1/32":         "not a private one",
		"198.51.100.7/32":    "not a private one",
		"127.0.0.2/32":       "not a private one",
		"169.254.169.254/32": "not a private one",
		"0.0.0.1/32":         "not a private one",
		"224.0.0.1/32":       "not a private one",
		"172.32.0.1/32":      "not a private one",
		"100.128.0.1/32":     "not a private one",
		"10.5.5.0/24":        "network or broadcast address of 10.5.5.0/24",
		"10.5.5.255/24":      "network or broadcast address",
		"100.100.100.200/32": "metadata",
	} {
		assert.Contains(t, AddressProblem(netip.MustParsePrefix(a)), want, a)
	}
}

func TestEndpointProblem(t *testing.T) {
	const fam = "f-0123456789abcdef"
	for _, a := range []string{"10.0.0.1", "192.168.1.1", "169.254.169.254", "100.100.100.200"} {
		assert.Empty(t, EndpointProblem("hub", netip.MustParseAddr(a)), "the hub's tunnel may have a private peer: %s", a)
	}
	for _, a := range []string{"198.51.100.7", "203.0.113.9", "8.8.8.8", "172.32.0.1", "100.128.0.1"} {
		assert.Empty(t, EndpointProblem(fam, netip.MustParseAddr(a)), a)
	}
	for _, a := range []string{"10.0.0.1", "172.16.5.5", "192.168.1.1", "169.254.169.254", "100.64.0.1",
		"100.100.100.200", "168.63.129.16", "127.0.0.1", "0.0.0.0", "224.0.0.1", "255.255.255.255", "::ffff:10.0.0.1",
		"2001:db8::1"} {
		assert.Contains(t, EndpointProblem(fam, netip.MustParseAddr(a)), "is not public", a)
	}
}

func TestRouteProblem(t *testing.T) {
	s := goodState(t)
	s.Routes = append(s.Routes,
		Route{Source: ModuleSource("Librus"), Tunnel: "hub"},
		Route{Source: WorkerSource("w-xyz"), Tunnel: "hub"},
		Route{Source: ModuleSource("school"), Tunnel: "f-0123456789abcdef"},
		Route{Source: ModuleSource("librus"), Tunnel: "hub"},
		Route{Source: WorkerSource("w-0123456789abcdef"), Tunnel: "hub"},
	)
	var unknown Source
	require.NoError(t, json.Unmarshal([]byte(`{"family": "x"}`), &unknown))
	s.Routes = append(s.Routes, Route{Source: unknown, Tunnel: "hub"})
	require.NoError(t, s.Validate(), "bad routes never refuse the state")
	want := []string{"", "not a module id", "not a worker id", `no tunnel "f-0123456789abcdef"`,
		"routes[0] has the same source", "", "unknown source kind"}
	for i, w := range want {
		if w == "" {
			assert.Empty(t, s.RouteProblem(i), i)
		} else {
			assert.Contains(t, s.RouteProblem(i), w, i)
		}
		assert.Equal(t, i == 3, s.MissingTunnel(i), "only a good source whose tunnel is not in the state: %d", i)
	}
	s.Routes = append(s.Routes, Route{Source: ModuleSource("school"), Tunnel: "f-0123456789abcdef"})
	assert.False(t, s.MissingTunnel(len(s.Routes)-1), "the second route of a source is a problem of its own")
}

func TestParseEndpoint(t *testing.T) {
	e, err := ParseEndpoint("VPN.Example.NET.:51820")
	require.NoError(t, err)
	assert.Equal(t, Endpoint{Host: "vpn.example.net", Port: 51820}, e)
	assert.Equal(t, "vpn.example.net:51820", e.String())
	e, err = ParseEndpoint("198.51.100.7:51820")
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("198.51.100.7"), e.Addr)
	assert.Empty(t, e.Host)
	assert.Equal(t, "198.51.100.7:51820", e.String())
}

func TestHealth(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	grace := DefaultGrace
	at := t0.Add
	assert.Equal(t, StateApplying, Health(at(time.Second), t0, time.Time{}, grace), "just built")
	assert.Equal(t, StateApplying, Health(at(59*time.Second), t0, time.Time{}, grace))
	assert.Equal(t, StateDown, Health(at(60*time.Second), t0, time.Time{}, grace), "no handshake within the grace")
	assert.Equal(t, StateUp, Health(at(time.Minute), t0, at(5*time.Second), grace))
	assert.Equal(t, StateUp, Health(at(185*time.Second), t0, at(5*time.Second), grace), "180 s after the handshake")
	assert.Equal(t, StateDown, Health(at(186*time.Second), t0, at(5*time.Second), grace), "and no longer")
	// Rebuilt (a new key) after an old handshake: applying again for the grace, then down.
	assert.Equal(t, StateUp, Health(at(10*time.Minute), at(9*time.Minute), at(8*time.Minute), grace),
		"a handshake within 180 s still counts")
	assert.Equal(t, StateApplying, Health(at(12*time.Minute), at(11*time.Minute+30*time.Second), at(8*time.Minute), grace))
	assert.Equal(t, StateDown, Health(at(13*time.Minute), at(11*time.Minute), at(8*time.Minute), grace))
}

func TestNextVia(t *testing.T) {
	for _, state := range []string{StateApplying, StateUp, StateDown, StateError} {
		for _, cur := range []string{"", ViaTunnel, ViaDirect} {
			assert.Equal(t, ViaTunnel, NextVia(true, state, cur), "the kill switch pins: %s %s", state, cur)
		}
	}
	assert.Equal(t, ViaTunnel, NextVia(false, StateUp, ViaDirect), "back with a fresh handshake")
	assert.Equal(t, ViaDirect, NextVia(false, StateDown, ViaTunnel), "direct once down")
	assert.Equal(t, ViaDirect, NextVia(false, StateError, ""), "direct while broken")
	assert.Equal(t, ViaTunnel, NextVia(false, StateApplying, ""), "a new route starts in its tunnel")
	assert.Equal(t, ViaDirect, NextVia(false, StateApplying, ViaDirect), "a route that went direct waits for a handshake")
	assert.Equal(t, ViaTunnel, NextVia(false, StateApplying, ViaTunnel))

	assert.Equal(t, RouteTunnel, RouteState(ViaTunnel, StateUp))
	assert.Equal(t, RouteTunnel, RouteState(ViaTunnel, StateApplying))
	assert.Equal(t, RouteBlocked, RouteState(ViaTunnel, StateDown))
	assert.Equal(t, RouteBlocked, RouteState(ViaTunnel, StateError))
	assert.Equal(t, RouteDirect, RouteState(ViaDirect, StateDown))
	assert.Equal(t, RoutePending, RouteState("", StateUp))
}

func TestParseTrace(t *testing.T) {
	c, err := ParseTrace("fl=1f1\nh=1.1.1.1\nip=203.0.113.7\nts=1766347200.000\nvisit_scheme=https\nloc=PL\ncolo=WAW\nhttp=http/1.1\n")
	require.NoError(t, err)
	assert.Equal(t, Check{OK: true, ExitIP: "203.0.113.7", Country: "PL", Colo: "WAW"}, c)
	c, err = ParseTrace("ip=2001:db8::7\nloc=<script>\ncolo=waw\n")
	require.NoError(t, err)
	assert.Equal(t, Check{OK: true, ExitIP: "2001:db8::7"}, c, "odd values are left out")
	_, err = ParseTrace("<html>blocked</html>")
	assert.Error(t, err)
}

func planConfig() Config {
	return Config{
		Pool: netip.MustParsePrefix("10.231.0.0/16"),
		Tunnels: []LinkConfig{
			{ID: "f-0123456789abcdef", N: 2, Address: netip.MustParsePrefix("10.5.6.2/32"), Endpoint: "198.51.100.20:51820"},
			{ID: "hub", N: 1, Address: netip.MustParsePrefix("10.5.5.2/24"), Endpoint: "203.0.113.9:51820"},
		},
		Routes: []RouteConfig{
			{Source: netip.MustParsePrefix("10.231.3.0/24"), Kind: KindModule, Tunnel: "hub", KillSwitch: true},
			{Source: netip.MustParsePrefix("10.231.4.0/24"), Kind: KindModule, Tunnel: "hub", LAN: true},
			{Source: netip.MustParsePrefix("10.231.3.130/32"), Kind: KindWorker, Tunnel: "f-0123456789abcdef", LAN: true, KillSwitch: true},
			{Source: netip.MustParsePrefix("10.231.9.0/24"), Kind: KindModule, Tunnel: "gone"}, // never planned
		},
		Exclude: []netip.Prefix{netip.MustParsePrefix("10.231.0.0/16"), netip.MustParsePrefix("10.231.3.0/24"),
			netip.MustParsePrefix("10.230.0.0/24"), netip.MustParsePrefix("192.168.65.7/32")},
		ExcludeFrom: []netip.Addr{netip.MustParseAddr("10.231.4.3"), netip.MustParseAddr("10.231.3.3"), netip.MustParseAddr("10.231.3.3")},
	}
}

func TestBuildPlan(t *testing.T) {
	c := planConfig()
	in := PlanInput{
		Via: map[netip.Prefix]string{
			netip.MustParsePrefix("10.231.3.0/24"): ViaDirect, // ignored: the kill switch pins
			netip.MustParsePrefix("10.231.4.0/24"): ViaDirect,
		},
		Links:       map[string]bool{"hub": true},
		MainPrivate: []netip.Prefix{netip.MustParsePrefix("172.17.0.0/16"), netip.MustParsePrefix("10.231.7.0/24"), netip.MustParsePrefix("192.168.65.0/24")},
		Endpoints:   map[string]netip.Addr{"hub": netip.MustParseAddr("203.0.113.10")}, // the hub's peer roamed
	}
	p := BuildPlan(c, in)
	rules := make([]string, len(p.Rules))
	for i, r := range p.Rules {
		rules[i] = r.String()
	}
	assert.Equal(t, []string{
		"9000: from 10.231.0.0/16 to 10.230.0.0/24 lookup 254",
		"9000: from 10.231.0.0/16 to 10.231.0.0/16 lookup 254",
		"9000: from 10.231.0.0/16 to 172.17.0.0/16 lookup 254",
		"9000: from 10.231.0.0/16 to 192.168.65.0/24 lookup 254", // covers the resolver's /32
		"9000: from 10.231.3.3/32 to all lookup 254",
		"9000: from 10.231.4.3/32 to all lookup 254",
		"9100: from 10.231.3.130/32 to all lookup 47002", // a worker before its module, in its family's tunnel
		"9200: from 10.231.3.0/24 to all lookup 47001",   // kill switch on: pinned
		"9200: from 10.231.4.0/24 to all lookup 254",     // kill switch off and the tunnel down: direct
	}, rules)
	assert.Equal(t, []RouteSpec{
		{Table: 47001, Dev: "fhwg-1"}, {Table: 47001, Metric: UnreachableMetric},
		{Table: 47002, Metric: UnreachableMetric}, // no interface: unreachable only
	}, p.Routes)
	assert.Equal(t, []string{
		filterMSS,
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -o fhwg-2 -d 10.0.0.0/8 -j ACCEPT",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -o fhwg-2 -d 172.16.0.0/12 -j ACCEPT",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -o fhwg-2 -d 192.168.0.0/16 -j ACCEPT",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -o fhwg-2 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -d 10.0.0.0/8 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -d 172.16.0.0/12 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -d 192.168.0.0/16 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -d 169.254.0.0/16 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -d 168.63.129.16/32 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -d 100.64.0.0/10 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -j DROP",
		// LAN off: the peer's own address is the home too, the one resolved and the one it roamed to.
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -o fhwg-1 -d 203.0.113.9/32 -j DROP",
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -o fhwg-1 -d 203.0.113.10/32 -j DROP",
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -o fhwg-1 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -d 10.0.0.0/8 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -d 172.16.0.0/12 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -d 192.168.0.0/16 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -d 169.254.0.0/16 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -d 168.63.129.16/32 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -d 100.64.0.0/10 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -j DROP",
		"-A FAMILY-HUB-TUN -s 10.231.4.0/24 -o fhwg-1 -d 10.0.0.0/8 -j ACCEPT",
		"-A FAMILY-HUB-TUN -s 10.231.4.0/24 -o fhwg-1 -d 172.16.0.0/12 -j ACCEPT",
		"-A FAMILY-HUB-TUN -s 10.231.4.0/24 -o fhwg-1 -d 192.168.0.0/16 -j ACCEPT",
		"-A FAMILY-HUB-TUN -s 10.231.4.0/24 -j RETURN",
	}, p.Filter)
	assert.Equal(t, []string{
		mangleDrop,
		"-A FAMILY-HUB-TUN -i fhwg-1 -d 10.5.5.2/32 -j RETURN", // the interface's own /32, whatever the prefix
		"-A FAMILY-HUB-TUN -i fhwg-2 -d 10.5.6.2/32 -j RETURN",
		"-A FAMILY-HUB-TUN -i fhwg-+ -j DROP",
	}, p.Mangle, "each interface takes replies to its own address only")
	assert.Equal(t, []string{natMasq}, p.Nat)
	assert.Equal(t, p, BuildPlan(c, in), "the same inputs, the same plan")

	// A tunnel in error takes nothing in, should its interface be left.
	broken := planConfig()
	broken.Tunnels[0].Error = "its address is another tunnel's already"
	assert.Equal(t, []string{mangleDrop, "-A FAMILY-HUB-TUN -i fhwg-1 -d 10.5.5.2/32 -j RETURN", mangleOther},
		BuildPlan(broken, in).Mangle)
	assert.Equal(t, []string{mangleDrop, mangleOther}, BuildPlan(Config{}, PlanInput{}).Mangle)

	// LAN off without the kill switch: the peer is dropped out of the tunnel's interface all the same. A peer the
	// kernel sends to where the deployer resolved it is dropped once; an endpoint not resolved yet is none.
	lanOff := planConfig()
	lanOff.Routes[2].LAN, lanOff.Routes[2].KillSwitch = false, false
	lanOff.Tunnels[1].Endpoint = ""
	assert.Equal(t, []string{
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -o fhwg-2 -d 198.51.100.20/32 -j DROP",
		"-A FAMILY-HUB-TUN -s 10.231.3.130/32 -j RETURN",
		"-A FAMILY-HUB-TUN -s 10.231.3.0/24 -o fhwg-1 -d 203.0.113.9/32 -j DROP",
	}, BuildPlan(lanOff, PlanInput{Endpoints: map[string]netip.Addr{"f-0123456789abcdef": netip.MustParseAddr("198.51.100.20"),
		"hub": netip.MustParseAddr("203.0.113.9")}}).Filter[1:4])

	// The kill switch off and the tunnel up: the route's rule names the tunnel's table.
	in.Via[netip.MustParsePrefix("10.231.4.0/24")] = ViaTunnel
	assert.Contains(t, BuildPlan(c, in).Rules, RuleSpec{Priority: PrioModule, Src: netip.MustParsePrefix("10.231.4.0/24"), Table: 47001})

	// Tunnels without routes: no exclusions and no route rules, only the tables and the fixed chains.
	c.Routes = nil
	p = BuildPlan(c, in)
	assert.Empty(t, p.Rules)
	assert.Equal(t, []string{filterMSS}, p.Filter)
	assert.Len(t, p.Routes, 3)
	assert.Equal(t, EgressGuard(nil), p.Raw, "the raw chain is the egress guard")
}

// TestEgressGuard: what a family's device sends (FamilyMark) is dropped towards every address EndpointProblem refuses
// for a family's peer and the host's own public addresses; a public address of no one's is let through.
func TestEgressGuard(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("203.0.113.40"), netip.MustParseAddr("10.0.0.5"),
		netip.MustParseAddr("203.0.113.40"), netip.MustParseAddr("198.51.100.1"), netip.MustParseAddr("2001:db8::5")}
	rules := EgressGuard(own)
	rule := func(p string) string { return "-A FAMILY-HUB-TUN -d " + p + " -m mark --mark 0xfa000000 -j DROP" }
	assert.Equal(t, []string{
		rule("10.0.0.0/8"), rule("172.16.0.0/12"), rule("192.168.0.0/16"), rule("169.254.0.0/16"),
		rule("168.63.129.16/32"), rule("100.64.0.0/10"), rule("0.0.0.0/8"), rule("127.0.0.0/8"), rule("224.0.0.0/3"),
		rule("198.51.100.1/32"), rule("203.0.113.40/32"),
	}, rules, "a private own address is in its range already; each public one once; IPv4 only")
	dropped := func(a netip.Addr) bool {
		for _, r := range rules {
			p := netip.MustParsePrefix(strings.Fields(r)[3])
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	for _, a := range []string{"10.0.0.1", "172.16.5.5", "192.168.1.1", "169.254.169.254", "100.64.0.1",
		"100.100.100.200", "168.63.129.16", "127.0.0.1", "0.0.0.0", "224.0.0.1", "255.255.255.255"} {
		addr := netip.MustParseAddr(a)
		require.NotEmpty(t, EndpointProblem("f-0123456789abcdef", addr), a)
		assert.True(t, dropped(addr), "every address a family's peer may not have: %s", a)
	}
	for _, a := range []string{"203.0.113.40", "198.51.100.1"} {
		assert.True(t, dropped(netip.MustParseAddr(a)), "the host's own: %s", a)
	}
	for _, a := range []string{"198.51.100.7", "203.0.113.9", "8.8.8.8", "172.32.0.1", "100.128.0.1"} {
		assert.False(t, dropped(netip.MustParseAddr(a)), "a public peer: %s", a)
	}
}

func TestChainInPlace(t *testing.T) {
	rules := []string{mangleDrop}
	fp := FingerprintRule(rules)
	assert.True(t, ChainInPlace([]string{fp, mangleDrop}, rules))
	assert.True(t, ChainInPlace([]string{strings.ReplaceAll(fp, `"`, ""), mangleDrop}, rules), "unquoted comments too")
	assert.False(t, ChainInPlace([]string{fp}, rules), "a rule is missing")
	assert.False(t, ChainInPlace([]string{fp, mangleDrop, natMasq}, rules), "one too many")
	assert.False(t, ChainInPlace([]string{FingerprintRule([]string{natMasq}), mangleDrop}, rules), "other rules")
	assert.False(t, ChainInPlace(nil, rules), "no chain")
	assert.NotEqual(t, Fingerprint([]string{"a"}), Fingerprint([]string{"b"}))
}

func TestIsPrivate(t *testing.T) {
	for p, want := range map[string]bool{
		"10.0.0.0/8": true, "10.231.3.0/24": true, "172.17.0.0/16": true, "192.168.65.0/24": true,
		"100.64.0.0/10": true, "169.254.0.0/16": true, "168.63.129.16/32": true,
		"0.0.0.0/0": false, "8.0.0.0/7": false, "198.51.100.0/24": false, "172.0.0.0/8": false,
	} {
		assert.Equal(t, want, IsPrivate(netip.MustParsePrefix(p)), p)
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/sub/" + ConfigFile
	c := planConfig()
	c.Version, c.Seq = FileVersion, 7
	require.NoError(t, WriteJSON(path, c))
	var got Config
	require.NoError(t, ReadJSON(path, &got))
	assert.Equal(t, c, got)
	var unknown struct{ Version int }
	require.Error(t, ReadJSON(path, &unknown), "unknown fields are errors")
	assert.True(t, IsNotExist(ReadJSON(dir+"/none.json", &got)))
	assert.True(t, ValidNonce("abcdefghij234567"))
	assert.False(t, ValidNonce("../../etc/passwd"))
	assert.Equal(t, DefaultEvery, Config{}.Every())
	assert.Equal(t, 2*time.Second, Config{EveryMS: 2000}.Every())
	assert.Equal(t, DefaultGrace, Config{}.Grace())
	assert.True(t, Config{}.Empty())
	assert.False(t, c.Empty())
	assert.Equal(t, "fhwg-7", Iface(7))
	assert.Equal(t, 47007, Table(7))
}

// TestEgressGuard6: IPv6's guard drops a family's marked packets to every range next to or inside the server and the
// host's own IPv6 addresses (a link-local one, with its zone, is in fe80::/10 already); a public peer is let through.
func TestEgressGuard6(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("3fff::5"), netip.MustParseAddr("fe80::1%eth0"),
		netip.MustParseAddr("3fff::5"), netip.MustParseAddr("198.51.100.1"), netip.MustParseAddr("::ffff:203.0.113.40")}
	rules := EgressGuard6(own)
	rule := func(p string) string { return "-A FAMILY-HUB-TUN -d " + p + " -m mark --mark 0xfa000000 -j DROP" }
	assert.Equal(t, []string{
		rule("::/128"), rule("::1/128"), rule("::ffff:0.0.0.0/96"), rule("64:ff9b::/96"), rule("64:ff9b:1::/48"),
		rule("fc00::/7"), rule("fe80::/10"), rule("ff00::/8"), rule("100::/64"), rule("2001:db8::/32"),
		rule("3fff::5/128"),
	}, rules, "each public own address once; IPv4 and IPv4-mapped ones are IPv4's guard's")
	dropped := func(a netip.Addr) bool {
		for _, r := range rules {
			if netip.MustParsePrefix(strings.Fields(r)[3]).Contains(a) {
				return true
			}
		}
		return false
	}
	for _, a := range []string{"::", "::1", "::ffff:10.0.0.1", "64:ff9b::a00:1", "64:ff9b:1::1", "fd77::9", "fc00::1",
		"fe80::1", "ff02::1", "100::1", "2001:db8::1", "3fff::5"} {
		assert.True(t, dropped(netip.MustParseAddr(a)), a)
	}
	for _, a := range []string{"2606:4700::1111", "2a00:1450::1", "3fff::6"} {
		assert.False(t, dropped(netip.MustParseAddr(a)), "a public address: %s", a)
	}
	assert.Equal(t, rules, BuildPlan(Config{}, PlanInput{HostAddrs: own}).Raw6)
}
