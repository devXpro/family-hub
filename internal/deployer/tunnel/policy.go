package tunnel

import (
	"fmt"
	"net/netip"
	"strings"
)

// IsFamily tells whether a tunnel is a family's (f-<16 hex>): its profile comes from a family owner, not the
// superadmin.
func IsFamily(id string) bool { return strings.HasPrefix(id, "f-") }

// The ranges a tunnel's own address may come from: RFC 1918 and the shared address space, which no host or service
// on the internet uses.
var tunnelAddrRanges = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"),
}

// metadataAddrs are cloud metadata services inside the ranges above (Alibaba Cloud's).
var metadataAddrs = []netip.Addr{netip.MustParseAddr("100.100.100.200")}

// AddressProblem says why a tunnel's own address may not go on an interface of the host; "" when it may. Linux takes
// every interface address for the host's own, in the local routing table that comes before every rule, so a public
// address there would turn the host's and every container's traffic to it (a resolver, an edge, a push service) back
// to the host. Only private and shared addresses are given, never a network's or a broadcast address, nor a metadata
// service. The host's own networks, Docker's, the module pool and the other tunnels' addresses are checked where they
// are known (the deployer's compile and the daemon).
func AddressProblem(p netip.Prefix) string {
	a := p.Addr()
	private := false
	for _, r := range tunnelAddrRanges {
		private = private || r.Contains(a)
	}
	switch {
	case !a.Is4() || !private:
		return fmt.Sprintf("the address %s is not a private one (10/8, 172.16/12, 192.168/16 or 100.64/10): the host "+
			"would take every packet to it for its own", a)
	case p.Bits() < 31 && (a == p.Masked().Addr() || a == lastAddr(p)):
		return fmt.Sprintf("the address %s is the network or broadcast address of %s", a, p.Masked())
	}
	for _, m := range metadataAddrs {
		if a == m {
			return fmt.Sprintf("the address %s is a cloud's metadata service", a)
		}
	}
	return ""
}

// The ranges no family endpoint may be in, besides Private4: the unspecified, loopback, multicast and reserved space.
var noEndpoint = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("224.0.0.0/3"),
}

// EndpointProblem says why tunnel id may not send its WireGuard packets to a; "" when it may. A family's peer must
// be a public address: a private, loopback, link-local, shared-space or metadata one would let a family owner make the
// server send its handshakes into networks inside or next to it. The hub's tunnel is the superadmin's and may use a
// private peer (a VPN server on the same network).
func EndpointProblem(id string, a netip.Addr) string {
	if !IsFamily(id) {
		return ""
	}
	a = a.Unmap()
	bad := !a.Is4()
	for _, r := range append(append([]netip.Prefix(nil), Private4...), noEndpoint...) {
		bad = bad || r.Contains(a)
	}
	if bad {
		return fmt.Sprintf("the peer's address %s is not public: a family tunnel's peer must be", a)
	}
	return ""
}
