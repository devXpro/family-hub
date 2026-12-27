package tunnels

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testKey is a made-up WireGuard key of the tests (32 bytes of a hash), never a real one.
func testKey(seed string) string {
	sum := sha256.Sum256([]byte("family-hub tunnels test key " + seed))
	return base64.StdEncoding.EncodeToString(sum[:])
}

var (
	privKey = testKey("private")
	peerKey = testKey("peer")
	pskKey  = testKey("psk")
)

// fullConf is a profile as a home router writes one, with what the hub drops (IPv6, DNS) and a comment.
func fullConf() string {
	return strings.Join([]string{
		"[Interface]",                           // 1
		"PrivateKey = " + privKey,               // 2
		"Address = 10.66.0.2/24, fd00:5::2/128", // 3
		"DNS = 10.66.0.1",                       // 4
		"MTU = 1420",                            // 5
		"",                                      // 6
		"[Peer] # the router",                   // 7
		"PublicKey = " + peerKey,                // 8
		"PresharedKey = " + pskKey,              // 9
		"AllowedIPs = 0.0.0.0/0, ::/0",          // 10
		"Endpoint = vpn.example.net:51820",      // 11
		"PersistentKeepalive = 25",              // 12
	}, "\n") + "\n"
}

// minimalConf is the smallest profile the hub takes.
func minimalConf() string {
	return "[Interface]\nPrivateKey = " + privKey + "\nAddress = 10.66.0.3\n[Peer]\nPublicKey = " + peerKey +
		"\nEndpoint = 198.51.100.20:51820\nAllowedIPs = 0.0.0.0/0\n"
}

func codes(ps []Problem) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = fmt.Sprintf("%s@%d", p.Code, p.Line)
	}
	return out
}

func TestParseProfileFull(t *testing.T) {
	p, problems, ok := ParseProfile(fullConf(), ParseOptions{PublicEndpoint: true})
	require.True(t, ok, "%v", problems)
	assert.Equal(t, Profile{PrivateKey: privKey, Address: netip.MustParsePrefix("10.66.0.2/32"), MTU: 1420,
		PeerKey: peerKey, PresharedKey: pskKey, EndpointHost: "vpn.example.net", EndpointPort: 51820, Keepalive: 25}, p)
	assert.Equal(t, []string{"conf_ipv6_dropped@3", "conf_dns_ignored@4", "conf_ipv6_dropped@10"}, codes(problems))
	for _, w := range problems {
		assert.True(t, w.Warning, w.Code)
		assert.NotEmpty(t, w.Message)
	}

	f := FactsOf(p, problems)
	assert.Equal(t, Facts{Address: "10.66.0.2/32", EndpointHost: "vpn.example.net", EndpointPort: 51820,
		PeerFingerprint: peerKey[:8], PresharedKey: true, Keepalive: 25, MTU: 1420, Warnings: problems}, f)
}

func TestParseProfileMinimalAndForms(t *testing.T) {
	p, problems, _ := ParseProfile(minimalConf(), ParseOptions{})
	require.Empty(t, problems)
	assert.Equal(t, netip.MustParsePrefix("10.66.0.3/32"), p.Address, "a bare address is a /32")
	assert.Equal(t, "198.51.100.20", p.EndpointHost)
	assert.Zero(t, p.MTU)
	assert.Zero(t, p.Keepalive)
	assert.Empty(t, p.PresharedKey)

	// What a QR code or a Windows editor gives: a byte order mark, CRLF, any case, spaces, comments, a trailing dot.
	qr := "\xef\xbb\xbf  [interface]  \r\n" +
		"privatekey=" + privKey + "   # mine\r\n" +
		"ADDRESS =10.66.0.4/32\r\n" +
		"\r\n" +
		"[PEER]\r\n" +
		"publicKey= " + peerKey + "\r\n" +
		"endpoint = VPN.Example.NET.:443\r\n" +
		"allowedips = 0.0.0.0/0\r\n" +
		"PersistentKeepalive = off\r\n"
	p, problems, _ = ParseProfile(qr, ParseOptions{})
	require.Empty(t, problems)
	assert.Equal(t, "vpn.example.net", p.EndpointHost)
	assert.Equal(t, 443, p.EndpointPort)
	assert.Zero(t, p.Keepalive)

	// 0.0.0.0/0 written with host bits, and next to narrower prefixes, is a full tunnel too.
	conf := strings.Replace(minimalConf(), "AllowedIPs = 0.0.0.0/0", "AllowedIPs = 10.0.0.0/8, 0.0.0.1/0", 1)
	_, problems, _ = ParseProfile(conf, ParseOptions{})
	assert.Empty(t, problems)

	// AllowedIPs and Address may come on several lines.
	conf = strings.Replace(minimalConf(), "AllowedIPs = 0.0.0.0/0", "AllowedIPs = ::/0\nAllowedIPs = 0.0.0.0/0", 1)
	_, problems, _ = ParseProfile(conf, ParseOptions{})
	assert.Equal(t, []string{"conf_ipv6_dropped@7"}, codes(problems))
}

// TestParseProfileRefusals: every rule, with its code and line.
func TestParseProfileRefusals(t *testing.T) {
	pool := []netip.Prefix{netip.MustParsePrefix("10.231.0.0/16")}
	replace := func(old, repl string) string {
		conf := fullConf()
		require.Contains(t, conf, old)
		return strings.Replace(conf, old, repl, 1)
	}
	tests := []struct {
		name   string
		conf   string
		opts   ParseOptions
		want   []string
		inText string // a word the first refusal's message holds
	}{
		{name: "PostUp", conf: replace("MTU = 1420", "PostUp = iptables -F"), want: []string{"conf_unknown_key@5"},
			inText: "PostUp"},
		{name: "PreUp", conf: replace("MTU = 1420", "PreUp = true"), want: []string{"conf_unknown_key@5"}},
		{name: "PostDown", conf: replace("MTU = 1420", "PostDown = true"), want: []string{"conf_unknown_key@5"}},
		{name: "PreDown", conf: replace("MTU = 1420", "PreDown = true"), want: []string{"conf_unknown_key@5"}},
		{name: "Table", conf: replace("MTU = 1420", "Table = off"), want: []string{"conf_unknown_key@5"}},
		{name: "FwMark", conf: replace("MTU = 1420", "FwMark = 0x1"), want: []string{"conf_unknown_key@5"}},
		{name: "SaveConfig", conf: replace("MTU = 1420", "SaveConfig = true"), want: []string{"conf_unknown_key@5"}},
		{name: "a peer key in the interface", conf: replace("MTU = 1420", "Endpoint = vpn.example.net:1"),
			want: []string{"conf_unknown_key@5"}, inText: "[Interface]"},
		{name: "an interface key in the peer", conf: replace("PersistentKeepalive = 25", "MTU = 1420"),
			want: []string{"conf_unknown_key@12"}, inText: "[Peer]"},
		{name: "a key name the message does not quote", conf: replace("MTU = 1420", "Post-Up;rm = x"),
			want: []string{"conf_unknown_key@5"}, inText: "this key"},
		{name: "no interface", conf: "[Peer]\nPublicKey = " + peerKey + "\nEndpoint = vpn.example.net:1\nAllowedIPs = 0.0.0.0/0\n",
			want: []string{"conf_missing_section@0"}},
		{name: "no peer", conf: "[Interface]\nPrivateKey = " + privKey + "\nAddress = 10.66.0.2/32\n",
			want: []string{"conf_missing_section@0"}},
		{name: "two peers", conf: fullConf() + "[Peer]\nPublicKey = " + peerKey + "\n",
			want: []string{"conf_multiple_peers@13"}},
		{name: "two interfaces", conf: fullConf() + "[Interface]\nPrivateKey = " + privKey + "\n",
			want: []string{"conf_multiple_interfaces@13"}},
		{name: "no private key", conf: replace("PrivateKey = "+privKey, "# no key"), want: []string{"conf_missing_key@1"}},
		{name: "no address", conf: replace("Address = 10.66.0.2/24, fd00:5::2/128", ""),
			want: []string{"conf_missing_key@1", "conf_dns_ignored@4"}},
		{name: "no public key", conf: replace("PublicKey = "+peerKey, ""), want: []string{"conf_missing_key@7"}},
		{name: "no endpoint", conf: replace("Endpoint = vpn.example.net:51820", ""),
			want: []string{"conf_missing_key@7"}, inText: "Endpoint"},
		{name: "no allowed ips", conf: replace("AllowedIPs = 0.0.0.0/0, ::/0", ""), want: []string{"conf_missing_key@7"}},
		{name: "a split tunnel", conf: replace("AllowedIPs = 0.0.0.0/0, ::/0", "AllowedIPs = 10.0.0.0/8, 192.168.0.0/16"),
			want: []string{"conf_not_full_tunnel@10"}},
		{name: "the two halves are no full tunnel", conf: replace("AllowedIPs = 0.0.0.0/0, ::/0",
			"AllowedIPs = 0.0.0.0/1, 128.0.0.0/1"), want: []string{"conf_not_full_tunnel@10"}},
		{name: "an IPv6 tunnel only", conf: replace("AllowedIPs = 0.0.0.0/0, ::/0", "AllowedIPs = ::/0"),
			want: []string{"conf_ipv6_dropped@10", "conf_not_full_tunnel@10"}},
		{name: "allowed ips that do not parse", conf: replace("AllowedIPs = 0.0.0.0/0, ::/0", "AllowedIPs = 0.0.0.0/0, all"),
			want: []string{"conf_parse@10"}},
		{name: "an endpoint without a port", conf: replace("vpn.example.net:51820", "vpn.example.net"),
			want: []string{"conf_bad_endpoint@11"}},
		{name: "an IPv6 endpoint", conf: replace("vpn.example.net:51820", "[2001:db8::1]:51820"),
			want: []string{"conf_bad_endpoint@11"}, inText: "IPv6"},
		{name: "port 0", conf: replace("vpn.example.net:51820", "vpn.example.net:0"), want: []string{"conf_bad_endpoint@11"}},
		{name: "port 70000", conf: replace("vpn.example.net:51820", "vpn.example.net:70000"),
			want: []string{"conf_bad_endpoint@11"}},
		{name: "localhost", conf: replace("vpn.example.net:51820", "localhost:51820"), want: []string{"conf_bad_endpoint@11"}},
		{name: "a local name", conf: replace("vpn.example.net:51820", "router.local:51820"),
			want: []string{"conf_bad_endpoint@11"}},
		{name: "one label", conf: replace("vpn.example.net:51820", "router:51820"), want: []string{"conf_bad_endpoint@11"}},
		{name: "a numeric name", conf: replace("vpn.example.net:51820", "127.1:51820"), want: []string{"conf_bad_endpoint@11"}},
		{name: "a bad label", conf: replace("vpn.example.net:51820", "vpn_1.example.net:51820"),
			want: []string{"conf_bad_endpoint@11"}},
		{name: "loopback", conf: replace("vpn.example.net:51820", "127.0.0.1:51820"), want: []string{"conf_bad_endpoint@11"}},
		{name: "the metadata address", conf: replace("vpn.example.net:51820", "169.254.169.254:80"),
			want: []string{"conf_bad_endpoint@11"}},
		{name: "a private endpoint of a family", conf: replace("vpn.example.net:51820", "192.168.1.1:51820"),
			opts: ParseOptions{PublicEndpoint: true}, want: []string{"conf_bad_endpoint@11"}, inText: "public"},
		{name: "a shared address endpoint of a family", conf: replace("vpn.example.net:51820", "100.64.1.1:51820"),
			opts: ParseOptions{PublicEndpoint: true}, want: []string{"conf_bad_endpoint@11"}},
		{name: "an address that does not parse", conf: replace("10.66.0.2/24, fd00:5::2/128", "10.66.0.2/33"),
			want: []string{"conf_bad_address@3"}},
		{name: "IPv6 only", conf: replace("10.66.0.2/24, fd00:5::2/128", "fd00:5::2/128"),
			want: []string{"conf_bad_address@3", "conf_ipv6_dropped@3"}},
		{name: "two IPv4 addresses", conf: replace("10.66.0.2/24, fd00:5::2/128", "10.66.0.2/32, 10.6.6.2/32"),
			want: []string{"conf_bad_address@3"}},
		{name: "two IPv4 addresses on two lines", conf: replace("DNS = 10.66.0.1", "Address = 10.6.6.2"),
			want: []string{"conf_bad_address@4", "conf_ipv6_dropped@3"}},
		{name: "a loopback address", conf: replace("10.66.0.2/24, fd00:5::2/128", "127.0.0.2/32"),
			want: []string{"conf_bad_address@3"}},
		{name: "a multicast address", conf: replace("10.66.0.2/24, fd00:5::2/128", "224.0.0.1"),
			want: []string{"conf_bad_address@3"}},
		{name: "the broadcast address", conf: replace("10.66.0.2/24, fd00:5::2/128", "255.255.255.255"),
			want: []string{"conf_bad_address@3"}},
		{name: "an address in the module pool", conf: replace("10.66.0.2/24, fd00:5::2/128", "10.231.4.9/32"),
			opts: ParseOptions{Reserved: pool}, want: []string{"conf_bad_address@3"}},
		{name: "a private key that is no base64", conf: replace(privKey, "not-a-key"), want: []string{"conf_bad_key@2"}},
		{name: "a private key of 31 bytes", conf: replace(privKey,
			base64.StdEncoding.EncodeToString(make([]byte, 31))), want: []string{"conf_bad_key@2"}},
		{name: "a private key of zeros", conf: replace(privKey,
			base64.StdEncoding.EncodeToString(make([]byte, 32))), want: []string{"conf_bad_key@2"}},
		{name: "a public key without padding", conf: replace(peerKey, strings.TrimRight(peerKey, "=")),
			want: []string{"conf_bad_key@8"}},
		{name: "a bad preshared key", conf: replace(pskKey, "AAAA"), want: []string{"conf_bad_key@9"}},
		{name: "a private key twice", conf: replace("MTU = 1420", "PrivateKey = "+privKey),
			want: []string{"conf_duplicate_key@5"}},
		{name: "an endpoint twice", conf: replace("PersistentKeepalive = 25", "Endpoint = vpn.example.net:1"),
			want: []string{"conf_duplicate_key@12"}},
		{name: "MTU too large", conf: replace("MTU = 1420", "MTU = 9000"), want: []string{"conf_bad_value@5"}},
		{name: "MTU not a number", conf: replace("MTU = 1420", "MTU = auto"), want: []string{"conf_bad_value@5"}},
		{name: "a negative keepalive", conf: replace("PersistentKeepalive = 25", "PersistentKeepalive = -1"),
			want: []string{"conf_bad_value@12"}},
		{name: "a line without =", conf: replace("MTU = 1420", "MTU 1420"), want: []string{"conf_parse@5"}},
		{name: "a key before any section", conf: "MTU = 1420\n" + fullConf(), want: []string{"conf_parse@1"}},
		{name: "an unknown section", conf: fullConf() + "[Tunnel]\nKey = value\n", want: []string{"conf_parse@13"}},
		{name: "an open section header", conf: replace("[Peer] # the router", "[Peer"), want: []string{"conf_parse@7",
			"conf_missing_section@0"}},
		{name: "too large", conf: fullConf() + strings.Repeat("# padding\n", 1000), want: []string{"conf_parse@0"}},
		{name: "not UTF-8", conf: fullConf() + "\xff\n", want: []string{"conf_parse@0"}},
		{name: "a NUL byte", conf: fullConf() + "\x00\n", want: []string{"conf_parse@0"}},
		{name: "empty", conf: "", want: []string{"conf_missing_section@0", "conf_missing_section@0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, problems, ok := ParseProfile(tt.conf, tt.opts)
			require.False(t, ok, "%v", problems)
			assert.Equal(t, Profile{}, p, "a refused profile gives nothing")
			got := codes(problems)
			for _, w := range tt.want {
				assert.Contains(t, got, w)
			}
			var refusals int
			for _, pr := range problems {
				if !pr.Warning {
					refusals++
					assert.NotContains(t, pr.Message, privKey)
					assert.NotContains(t, pr.Message, peerKey)
					assert.NotContains(t, pr.Message, pskKey)
				}
			}
			assert.Positive(t, refusals)
			if tt.inText != "" {
				var first Problem
				for _, pr := range problems {
					if !pr.Warning {
						first = pr
						break
					}
				}
				assert.Contains(t, first.Message, tt.inText)
			}
		})
	}
}

// TestParseProfileListenPort: a router's ListenPort is taken and ignored with a warning, however often it comes and
// whatever it says; the keys that act on the host stay refused.
func TestParseProfileListenPort(t *testing.T) {
	conf := strings.Replace(fullConf(), "MTU = 1420", "ListenPort = 51820\nlistenport = auto", 1)
	p, problems, ok := ParseProfile(conf, ParseOptions{})
	require.True(t, ok, "%v", problems)
	assert.Zero(t, p.MTU, "the MTU line made way for it")
	assert.Equal(t, []string{"conf_ipv6_dropped@3", "conf_dns_ignored@4", "conf_listen_port_ignored@5",
		"conf_ipv6_dropped@11"}, codes(problems))
	for _, key := range []string{"PostUp", "PreUp", "PostDown", "PreDown", "Table", "FwMark", "SaveConfig"} {
		_, problems, _ := ParseProfile(strings.Replace(fullConf(), "MTU = 1420", key+" = x", 1), ParseOptions{})
		assert.Equal(t, []string{"conf_unknown_key@5"}, slicesWithout(codes(problems), "conf_ipv6_dropped@3",
			"conf_dns_ignored@4", "conf_ipv6_dropped@10"), key)
	}
}

// slicesWithout is list without the values of drop.
func slicesWithout(list []string, drop ...string) []string {
	var out []string
	for _, v := range list {
		if !slices.Contains(drop, v) {
			out = append(out, v)
		}
	}
	return out
}

func TestParseProfileHubEndpoints(t *testing.T) {
	// The superadmin's own profile may point at a private address (a gateway in the server's own network); a family's
	// may not. Neither may point at loopback or link-local.
	conf := strings.Replace(minimalConf(), "198.51.100.20:51820", "10.0.0.5:51820", 1)
	_, problems, _ := ParseProfile(conf, ParseOptions{})
	assert.Empty(t, problems)
	_, problems, _ = ParseProfile(conf, ParseOptions{PublicEndpoint: true})
	assert.Equal(t, []string{"conf_bad_endpoint@6"}, codes(problems))
}

// TestParseProfileCapsProblems: at most maxProblems refusals are listed, and one warning of each kind and key.
func TestParseProfileCapsProblems(t *testing.T) {
	conf := fullConf() + strings.Repeat("junk\n", 60)
	_, problems, ok := ParseProfile(conf, ParseOptions{})
	assert.False(t, ok)
	refusals, warnings := 0, 0
	for _, p := range problems {
		if p.Warning {
			warnings++
		} else {
			refusals++
		}
	}
	assert.Equal(t, maxProblems, refusals)
	assert.Equal(t, 3, warnings, "IPv6 of Address, IPv6 of AllowedIPs, DNS")
}

// TestParseProfileRefusalsPastTheList (SR1 H1): warnings that once filled the list let a later refusal through, with
// the parser's empty defaults as the profile. Now any refusal refuses, listed or not, and many lines of one warning
// are one warning.
func TestParseProfileRefusalsPastTheList(t *testing.T) {
	base := "[Interface]\nPrivateKey = " + privKey + "\nAddress = 10.66.0.2/32\n" +
		strings.Repeat("Address = fd00::2/128\n", 25) +
		"[Peer]\nPublicKey = " + peerKey + "\nEndpoint = vpn.example.net:51820\nAllowedIPs = 0.0.0.0/0\n" +
		strings.Repeat("AllowedIPs = ::/0\n", 25)
	_, problems, ok := ParseProfile(base, ParseOptions{})
	require.True(t, ok, "the flood alone is warnings: %v", problems)
	require.Len(t, problems, 2, "one warning per key, however many lines")

	pool := []netip.Prefix{netip.MustParsePrefix("10.231.0.0/16")}
	for name, tt := range map[string]struct {
		conf string
		opts ParseOptions
		code string
	}{
		"a bad public key": {conf: strings.Replace(base, "PublicKey = "+peerKey, "PublicKey = AAAA", 1),
			code: CodeBadKey},
		"IPv6 addresses only": {conf: strings.Replace(base, "Address = 10.66.0.2/32\n", "", 1),
			code: CodeBadAddress},
		"an empty private key": {conf: strings.Replace(base, "PrivateKey = "+privKey, "PrivateKey =", 1),
			code: CodeBadKey},
		"a private endpoint of a family": {conf: strings.Replace(base, "vpn.example.net:51820", "192.168.1.1:51820", 1),
			opts: ParseOptions{PublicEndpoint: true}, code: CodeBadEndpoint},
		"an address in the module pool": {conf: strings.Replace(base, "10.66.0.2/32", "10.231.0.9/32", 1),
			opts: ParseOptions{Reserved: pool}, code: CodeBadAddress},
		"a split tunnel": {conf: strings.Replace(base, "AllowedIPs = 0.0.0.0/0\n", "AllowedIPs = 10.0.0.0/8\n", 1),
			code: CodeNotFullTunnel},
		"a second interface": {conf: base + "[Interface]\n", code: CodeMultipleInterfaces},
		"PostUp in the interface": {conf: strings.Replace(base, "Address = 10.66.0.2/32\n",
			"Address = 10.66.0.2/32\nPostUp = iptables -F\n", 1), code: CodeUnknownKey},
	} {
		p, problems, ok := ParseProfile(tt.conf, tt.opts)
		assert.False(t, ok, name)
		assert.Equal(t, Profile{}, p, name)
		assert.Contains(t, codes(problems), tt.code+"@"+fmt.Sprint(lineOf(problems, tt.code)), name)
	}

	// More refusals than the list holds still refuse, the listed ones first.
	many := base + strings.Repeat("junk\n", 3*maxProblems)
	_, problems, ok = ParseProfile(many, ParseOptions{})
	assert.False(t, ok)
	assert.Len(t, problems, maxProblems+2)
}

// lineOf is the line of the first problem of code, for the test's messages.
func lineOf(ps []Problem, code string) int {
	for _, p := range ps {
		if p.Code == code {
			return p.Line
		}
	}
	return -1
}

// TestProfileCheck: every invariant of a profile, so nothing malformed is stored, opened or sent.
func TestProfileCheck(t *testing.T) {
	good, _, ok := ParseProfile(fullConf(), ParseOptions{})
	require.True(t, ok)
	require.NoError(t, good.Check())
	assert.Error(t, Profile{}.Check(), "the zero profile")
	bad := func(edit func(*Profile)) Profile {
		p := good
		edit(&p)
		return p
	}
	for name, p := range map[string]Profile{
		"no private key":        bad(func(p *Profile) { p.PrivateKey = "" }),
		"a short private key":   bad(func(p *Profile) { p.PrivateKey = "AAAA" }),
		"a non-canonical key":   bad(func(p *Profile) { p.PeerKey = strings.TrimRight(p.PeerKey, "=") }),
		"no peer key":           bad(func(p *Profile) { p.PeerKey = "" }),
		"a zero preshared key":  bad(func(p *Profile) { p.PresharedKey = base64.StdEncoding.EncodeToString(make([]byte, 32)) }),
		"no address":            bad(func(p *Profile) { p.Address = netip.Prefix{} }),
		"an IPv6 address":       bad(func(p *Profile) { p.Address = netip.MustParsePrefix("fd00::2/128") }),
		"a /24":                 bad(func(p *Profile) { p.Address = netip.MustParsePrefix("10.66.0.2/24") }),
		"a loopback address":    bad(func(p *Profile) { p.Address = netip.MustParsePrefix("127.0.0.2/32") }),
		"a metadata service":    bad(func(p *Profile) { p.Address = netip.MustParsePrefix("100.100.100.200/32") }),
		"no endpoint host":      bad(func(p *Profile) { p.EndpointHost = "" }),
		"a bad endpoint host":   bad(func(p *Profile) { p.EndpointHost = "vpn_1.example.net" }),
		"a loopback endpoint":   bad(func(p *Profile) { p.EndpointHost = "127.0.0.1" }),
		"no port":               bad(func(p *Profile) { p.EndpointPort = 0 }),
		"a port out of range":   bad(func(p *Profile) { p.EndpointPort = 70000 }),
		"an MTU out of range":   bad(func(p *Profile) { p.MTU = 9000 }),
		"a negative keepalive":  bad(func(p *Profile) { p.Keepalive = -1 }),
		"a keepalive too large": bad(func(p *Profile) { p.Keepalive = 70000 }),
	} {
		assert.Error(t, p.Check(), name)
	}
	// FactsOf never slices past a key's end, whatever it is handed.
	assert.NotPanics(t, func() { _ = FactsOf(Profile{}, nil) })
	assert.Equal(t, peerKey[:8], FactsOf(good, nil).PeerFingerprint)
}

// TestParseProfileAddressRules (SR1 H2): a tunnel's address is a private one (the server makes it its own), never the
// module pool's, and every tunnel's is its own on the server.
func TestParseProfileAddressRules(t *testing.T) {
	family := ParseOptions{PublicEndpoint: true, PrivateAddress: true,
		Reserved: []netip.Prefix{netip.MustParsePrefix("10.231.0.0/16")},
		Taken:    []netip.Addr{netip.MustParseAddr("10.66.0.7")}}
	with := func(addr string) string {
		return strings.Replace(fullConf(), "10.66.0.2/24, fd00:5::2/128", addr, 1)
	}
	for addr, want := range map[string]string{
		"198.51.100.20/32": "conf_bad_address@3",
		"203.0.113.5/32":   "conf_bad_address@3",
		"192.0.2.8":        "conf_bad_address@3",
		"10.231.4.4/32":    "conf_bad_address@3",
		"10.66.0.7/32":     "conf_address_taken@3",
		"100.100.100.200":  "conf_bad_address@3", // a cloud's metadata service, inside 100.64/10
		"100.100.100.201":  "",
		"10.66.0.8/32":     "",
		"172.16.9.2/32":    "",
		"192.168.200.2":    "",
		"100.64.0.2/32":    "",
		"100.127.255.1/32": "",
	} {
		_, problems, ok := ParseProfile(with(addr), family)
		if want == "" {
			assert.True(t, ok, "%s: %v", addr, problems)
			continue
		}
		assert.False(t, ok, addr)
		assert.Contains(t, codes(problems), want, addr)
	}
	// Without PrivateAddress (a profile read for anything but storing it) a public address passes; a taken one never.
	_, _, ok := ParseProfile(with("198.51.100.20/32"), ParseOptions{})
	assert.True(t, ok)
	_, problems, ok := ParseProfile(with("10.66.0.7/32"), ParseOptions{Taken: family.Taken})
	assert.False(t, ok)
	assert.Contains(t, codes(problems), "conf_address_taken@3")
}

// TestProfileNeverPrints: a Profile carries the private key, and no print or JSON of it shows the key.
func TestProfileNeverPrints(t *testing.T) {
	p, problems, ok := ParseProfile(fullConf(), ParseOptions{})
	require.True(t, ok, "%v", problems)
	raw, err := json.Marshal(struct{ P Profile }{p})
	require.NoError(t, err)
	for _, s := range []string{fmt.Sprint(p), fmt.Sprintf("%v %+v %#v %s", p, p, p, p), string(raw)} {
		assert.NotContains(t, s, privKey)
		assert.NotContains(t, s, pskKey)
		assert.Contains(t, s, "redacted")
	}
}
