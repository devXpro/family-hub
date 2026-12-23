package tunnel

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// Private4 are the ranges the firewall (deploy/firewall/fh-firewall.sh) drops for module sources: RFC 1918,
// link-local (the metadata service of most clouds), Azure's host agent and the shared address space. A kill-switch
// backstop leaves traffic to them to the firewall.
var Private4 = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("100.64.0.0/10"),
}

// LAN4 are the private ranges a route with lan: true may reach, only out of its tunnel's interface. Link-local, the
// shared address space and metadata stay dropped always.
var LAN4 = Private4[:3]

// IsPrivate tells whether all of p lies in one of Private4.
func IsPrivate(p netip.Prefix) bool {
	for _, r := range Private4 {
		if r.Contains(p.Addr()) && p.Bits() >= r.Bits() {
			return true
		}
	}
	return false
}

// RuleSpec is one ip rule of the daemon's: from Src (all when invalid) to Dst (all when invalid), look up Table.
type RuleSpec struct {
	Priority int
	Src, Dst netip.Prefix
	Table    int
}

func (r RuleSpec) String() string {
	from, to := "all", "all"
	if r.Src.IsValid() {
		from = r.Src.String()
	}
	if r.Dst.IsValid() {
		to = r.Dst.String()
	}
	return fmt.Sprintf("%d: from %s to %s lookup %d", r.Priority, from, to, r.Table)
}

// RouteSpec is one route of a tunnel's table: the default route out of Dev with metric 0, or, with Dev empty, the
// unreachable default route behind it, which keeps a pinned route from falling through to the main table when the
// interface is gone.
type RouteSpec struct {
	Table  int
	Dev    string
	Metric int
}

// UnreachableMetric is the metric of a table's unreachable default route: behind any real one.
const UnreachableMetric = 1<<31 - 1

// PlanInput is what a plan needs besides the config, as the daemon found it this round.
type PlanInput struct {
	// Via is where each route's rule sends its traffic (ViaTunnel or ViaDirect), by source.
	Via map[netip.Prefix]string
	// Links are the tunnels, by id, whose interface is in place.
	Links map[string]bool
	// MainPrivate are the main table's private destinations: the host's own networks.
	MainPrivate []netip.Prefix
	// Endpoints are the peers' addresses as the kernel sends to them now, by tunnel id: after the peer roamed, not
	// the config's.
	Endpoints map[string]netip.Addr
	// HostAddrs are the host's own addresses, IPv4 and IPv6 (the raw chains' guards drop a family's packets to them).
	HostAddrs []netip.Addr
}

// Plan is everything the daemon keeps in place for a config.
type Plan struct {
	Rules  []RuleSpec
	Routes []RouteSpec
	// Filter, Mangle, Nat and Raw are the rules of Chain in each table, without the fingerprint (ChainRules adds it);
	// Raw6 is ip6tables' raw table's.
	Filter, Mangle, Nat, Raw, Raw6 []string
}

// The fixed rules of the mangle and nat chains.
const (
	// mangleDrop: nothing may start from a tunnel; only replies and what relates to them come in (to the host and to
	// the containers alike). A peer may send any source address: AllowedIPs is 0.0.0.0/0.
	mangleDrop = "-A " + Chain + " -i " + IfacePrefix + "+ -m conntrack ! --ctstate RELATED,ESTABLISHED -j DROP"
	// mangleOther drops what comes in from a tunnel to anything but that tunnel's own address (BuildPlan puts each
	// tunnel's RETURN before it).
	mangleOther = "-A " + Chain + " -i " + IfacePrefix + "+ -j DROP"
	natMasq     = "-A " + Chain + " -o " + IfacePrefix + "+ -j MASQUERADE"
	// filterMSS clamps the MSS of connections that leave through a tunnel to its MTU, so that a far server never
	// sends segments the tunnel cannot carry when path MTU discovery is broken on the way.
	filterMSS = "-A " + Chain + " -o " + IfacePrefix + "+ -p tcp -m tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu"
)

// BuildPlan turns a config into the rules, routes and chains that make it, a pure function of its inputs: the same
// inputs give the same plan, in the same order.
func BuildPlan(c Config, in PlanInput) Plan {
	n := map[string]int{}
	peers := map[string][]netip.Addr{}
	for _, t := range c.Tunnels {
		n[t.ID] = t.N
		peers[t.ID] = peerAddrs(t, in.Endpoints[t.ID])
	}
	var p Plan
	for _, t := range sortedTunnels(c.Tunnels) {
		if in.Links[t.ID] {
			p.Routes = append(p.Routes, RouteSpec{Table: Table(t.N), Dev: Iface(t.N)})
		}
		p.Routes = append(p.Routes, RouteSpec{Table: Table(t.N), Metric: UnreachableMetric})
	}
	routes := sortedRoutes(c.Routes, n)
	if len(routes) > 0 {
		for _, x := range mergePrefixes(append(slices.Clone(c.Exclude), in.MainPrivate...)) {
			p.Rules = append(p.Rules, RuleSpec{Priority: PrioExclude, Src: c.Pool, Dst: x, Table: MainTable})
		}
		from := slices.Clone(c.ExcludeFrom)
		slices.SortFunc(from, netip.Addr.Compare)
		for _, a := range slices.Compact(from) {
			p.Rules = append(p.Rules, RuleSpec{Priority: PrioExclude, Src: netip.PrefixFrom(a, a.BitLen()), Table: MainTable})
		}
	}
	p.Filter = []string{filterMSS}
	for _, r := range routes {
		table := MainTable
		if in.Via[r.Source] == ViaTunnel || r.KillSwitch {
			table = Table(n[r.Tunnel])
		}
		prio := PrioModule
		if r.Kind == KindWorker {
			prio = PrioWorker
		}
		p.Rules = append(p.Rules, RuleSpec{Priority: prio, Src: r.Source, Table: table})
		p.Filter = append(p.Filter, filterRules(r, Iface(n[r.Tunnel]), peers[r.Tunnel])...)
	}
	p.Mangle = mangleRules(c.Tunnels)
	p.Nat = []string{natMasq}
	p.Raw, p.Raw6 = EgressGuard(in.HostAddrs), EgressGuard6(in.HostAddrs)
	return p
}

// EgressGuard is the raw table's chain, jumped to from OUTPUT: what a family's WireGuard device sends (FamilyMark) to
// an address no family's peer may have is dropped before it leaves: Private4 (the server's own networks, Docker's,
// link-local and metadata services, the shared space), the unspecified, loopback, multicast and reserved space, and
// the host's own addresses. A peer may roam the device to any source address it sends one authenticated packet from,
// a spoofed one too, again right after each repair; this holds whatever address the device sends to meanwhile. The
// hub's tunnel is the superadmin's and has no mark: it may have a private peer.
func EgressGuard(own []netip.Addr) []string {
	return guard(append(append([]netip.Prefix(nil), Private4...), noEndpoint...), own, 32, netip.Addr.Is4)
}

// noEndpoint6 are the IPv6 ranges no family's peer may be in: a family's peer is IPv4 (EndpointProblem), so an IPv6
// endpoint is one its device roamed to, and these are the ones next to or inside the server: unspecified, loopback,
// IPv4-mapped, NAT64 (well-known and local-use), unique local, link-local, multicast, discard-only and documentation.
var noEndpoint6 = []netip.Prefix{
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("::ffff:0:0/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
}

// EgressGuard6 is EgressGuard for IPv6, in ip6tables' raw table: what a family's device sends to noEndpoint6 or to one
// of the host's own IPv6 addresses is dropped.
func EgressGuard6(own []netip.Addr) []string {
	return guard(noEndpoint6, own, 128, func(a netip.Addr) bool { return a.Is6() && !a.Is4In6() })
}

// guard is the drops of a family's marked packets to fixed and to each address of own that is of the family (is) and
// in none of fixed, as a /bits.
func guard(fixed []netip.Prefix, own []netip.Addr, bits int, is func(netip.Addr) bool) []string {
	dsts := slices.Clone(fixed)
	addrs := slices.Clone(own)
	slices.SortFunc(addrs, netip.Addr.Compare)
	for _, a := range slices.Compact(addrs) {
		if a = a.WithZone(""); bits == 32 {
			a = a.Unmap()
		}
		if is(a) && !slices.ContainsFunc(dsts, func(p netip.Prefix) bool { return p.Contains(a) }) {
			dsts = append(dsts, netip.PrefixFrom(a, bits))
		}
	}
	out := make([]string, 0, len(dsts))
	for _, d := range dsts {
		out = append(out, fmt.Sprintf("-A %s -d %s -m mark --mark %#x -j DROP", Chain, d, FamilyMark))
	}
	return out
}

// mangleRules bind every tunnel's replies to its own interface. Conntrack matches a reply by its addresses and ports
// alone, whatever interface it comes in by, so without them the router of one tunnel could send replies into the
// connections of another. Every connection out of a tunnel is masqueraded to that tunnel's address, which no other
// tunnel has (the deployer and the daemon refuse a second one), and mangle comes before the nat that turns a reply's
// destination back: a reply in by fhwg-N to anything but fhwg-N's address is dropped, and so the connections of
// fhwg-N are the only ones its replies can reach. An ICMP error relates to a connection only when its outer
// destination is that connection's own (the kernel checks it since Linux 5.2; WireGuard needs 5.6), so the same holds
// for what is RELATED. A tunnel in error has no RETURN: nothing of its interface, should one be left, comes in.
func mangleRules(tunnels []LinkConfig) []string {
	out := []string{mangleDrop}
	for _, t := range sortedTunnels(tunnels) {
		if t.Error == "" && t.Address.IsValid() {
			out = append(out, fmt.Sprintf("-A %s -i %s -d %s/32 -j RETURN", Chain, Iface(t.N), t.Address.Addr()))
		}
	}
	return append(out, mangleOther)
}

// peerAddrs are the IPv4 addresses of tunnel t's peer: the one the deployer resolved its endpoint to and the one
// the kernel sends to now (now; it differs after the peer roamed), sorted.
func peerAddrs(t LinkConfig, now netip.Addr) []netip.Addr {
	var out []netip.Addr
	if ap, err := netip.ParseAddrPort(t.Endpoint); err == nil && ap.Addr().Unmap().Is4() {
		out = append(out, ap.Addr().Unmap())
	}
	if now = now.Unmap(); now.Is4() && !slices.Contains(out, now) {
		out = append(out, now)
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return out
}

// filterRules are a route's rules in the filter chain, which FAMILY-HUB jumps to before its drops of private ranges:
// with lan, RFC 1918 out of its own tunnel's interface is accepted; without it, the tunnel's peer (peers) is dropped
// out of that interface, since the peer's own public address is the home too (its router's web interface, its DNS,
// what it forwards to the LAN); with the kill switch on, what does not leave by its tunnel and is no private
// destination (which FAMILY-HUB decides) is dropped, even if its ip rule were gone. Every route's rules end in a
// decision for its source, so a worker's /32 is never judged by its module's /24 below it.
func filterRules(r RouteConfig, dev string, peers []netip.Addr) []string {
	s := r.Source.String()
	var out []string
	if r.LAN {
		for _, d := range LAN4 {
			out = append(out, fmt.Sprintf("-A %s -s %s -o %s -d %s -j ACCEPT", Chain, s, dev, d))
		}
	} else {
		for _, a := range peers {
			out = append(out, fmt.Sprintf("-A %s -s %s -o %s -d %s/32 -j DROP", Chain, s, dev, a))
		}
	}
	if !r.KillSwitch {
		return append(out, fmt.Sprintf("-A %s -s %s -j RETURN", Chain, s))
	}
	out = append(out, fmt.Sprintf("-A %s -s %s -o %s -j RETURN", Chain, s, dev))
	for _, d := range Private4 {
		out = append(out, fmt.Sprintf("-A %s -s %s -d %s -j RETURN", Chain, s, d))
	}
	return append(out, fmt.Sprintf("-A %s -s %s -j DROP", Chain, s))
}

func sortedTunnels(ts []LinkConfig) []LinkConfig {
	out := slices.Clone(ts)
	slices.SortFunc(out, func(a, b LinkConfig) int { return cmp.Compare(a.N, b.N) })
	return out
}

// sortedRoutes are the routes with a source and a known tunnel: workers first, then modules, each by source.
func sortedRoutes(rs []RouteConfig, n map[string]int) []RouteConfig {
	var out []RouteConfig
	for _, r := range rs {
		if _, ok := n[r.Tunnel]; ok && r.Source.IsValid() && r.Source.Addr().Is4() {
			out = append(out, r)
		}
	}
	rank := func(k string) int {
		if k == KindWorker {
			return 0
		}
		return 1
	}
	slices.SortFunc(out, func(a, b RouteConfig) int {
		return cmp.Or(cmp.Compare(rank(a.Kind), rank(b.Kind)), comparePrefix(a.Source, b.Source))
	})
	return out
}

func comparePrefix(a, b netip.Prefix) int {
	return cmp.Or(a.Addr().Compare(b.Addr()), cmp.Compare(a.Bits(), b.Bits()))
}

// mergePrefixes sorts IPv4 prefixes, masks them and drops every one that a broader one of the list covers.
func mergePrefixes(ps []netip.Prefix) []netip.Prefix {
	var in []netip.Prefix
	for _, p := range ps {
		if p.IsValid() && p.Addr().Is4() {
			in = append(in, p.Masked())
		}
	}
	slices.SortFunc(in, func(a, b netip.Prefix) int {
		return cmp.Or(cmp.Compare(a.Bits(), b.Bits()), a.Addr().Compare(b.Addr()))
	})
	var out []netip.Prefix
	for _, p := range in {
		covered := false
		for _, q := range out {
			covered = covered || (q.Bits() <= p.Bits() && q.Contains(p.Addr()))
		}
		if !covered {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, comparePrefix)
	return out
}

// Fingerprint is the first 16 hex characters of the rules' sha256.
func Fingerprint(rules []string) string {
	sum := sha256.Sum256([]byte(strings.Join(rules, "\n") + "\n"))
	return hex.EncodeToString(sum[:])[:16]
}

// FingerprintRule is the comment rule that starts a chain and names the fingerprint of the rules after it.
func FingerprintRule(rules []string) string {
	return fmt.Sprintf("-A %s -m comment --comment \"fh-tunnel:%s\"", Chain, Fingerprint(rules))
}

// ChainInPlace tells whether got, the chain's rules as `iptables -S` lists them, is rules as written: the same count
// after the fingerprint rule, which comes first. Some iptables versions print the comment without quotes.
func ChainInPlace(got, rules []string) bool {
	if len(got) != len(rules)+1 {
		return false
	}
	want := FingerprintRule(rules)
	return got[0] == want || got[0] == strings.ReplaceAll(want, `"`, "")
}
