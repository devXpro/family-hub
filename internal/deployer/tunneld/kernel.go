package tunneld

import (
	"context"
	"net/netip"
	"time"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// Kernel is the host's networking as the daemon changes it: links, WireGuard devices, the tunnels' routing tables,
// ip rules and the netfilter chain Chain. kernel_linux.go is the real one (netlink, wgctrl, iptables); the tests
// use a fake.
type Kernel interface {
	// WireGuard returns nil when the kernel has WireGuard, else why not.
	WireGuard() error

	// Links are the links whose names are interfaces of tunnels (fhwg-<n>), of any type.
	Links() ([]Link, error)
	AddLink(name string, mtu int) error // a new WireGuard link, down
	DeleteLink(name string) error
	SetMTU(name string, mtu int) error
	// SetAddress makes addr (a /32) the link's only IPv4 address, without a route to its prefix.
	SetAddress(name string, addr netip.Prefix) error
	SetUp(name string) error

	// Device is a WireGuard link's configuration and its peers' counters.
	Device(name string) (Device, error)
	Configure(name string, s Setup) error

	// Routes are the routes of the tunnels' tables, TableBase+1 to TableBase+MaxTunnels, and the blackhole's
	// (TableBase+BlackholeN).
	Routes() ([]Route, error)
	// MainPrivate are the main table's routes to private destinations (tunnel.IsPrivate): the host's own networks.
	MainPrivate() ([]netip.Prefix, error)
	// HostNets are what the host has and reaches by itself: every IPv4 address of a link that is no tunnel's, as a
	// /32, and in every table but the tunnels' own the destination of each route that reaches something (default
	// routes aside) and each gateway, as a /32. Routes out of a tunnel's link are left out.
	HostNets() ([]netip.Prefix, error)
	// HostAddrs are the host's own addresses: every IPv4 address of a link that is no tunnel's.
	HostAddrs() ([]netip.Addr, error)
	AddRoute(r tunnel.RouteSpec) error
	DeleteRoute(r Route) error

	// Rules are the ip rules of tunnel.RuleProtocol.
	Rules() ([]tunnel.RuleSpec, error)
	AddRule(r tunnel.RuleSpec) error
	DeleteRule(r tunnel.RuleSpec) error

	// Chain lists the rules of tunnel.Chain in a table ("filter", "mangle", "nat" or "raw") as `iptables -S` does; ok is
	// false when the chain does not exist.
	Chain(table string) (rules []string, ok bool, err error)
	// RestoreChain replaces the chain's rules in one transaction, its fingerprint rule first, making the chain.
	RestoreChain(table string, rules []string) error
	// Jump makes `-j tunnel.Chain` a rule of the built-in chain hook of table (on), or removes every such rule.
	Jump(table, hook string, on bool) error
	// DropChain empties the chain and deletes it; in the filter table it stays, empty, while FAMILY-HUB jumps to it
	// (fh-firewall deletes it there).
	DropChain(table string) error

	// IPv6 returns nil when the host's network namespace has IPv6 (an IPv6 socket opens), else why not.
	IPv6() error
	// HostAddrs6 are the host's own IPv6 addresses: every one of a link that is no tunnel's.
	HostAddrs6() ([]netip.Addr, error)
	// Chain6, RestoreChain6, Jump6 and DropChain6 are Chain, RestoreChain, Jump and DropChain in ip6tables' tables
	// (of the same backend).
	Chain6(table string) (rules []string, ok bool, err error)
	RestoreChain6(table string, rules []string) error
	Jump6(table, hook string, on bool) error
	DropChain6(table string) error

	// FlushConntrack forgets the connections that any of srcs opened, in one pass over the table, so none of them
	// keeps a translation of the way it went before.
	FlushConntrack(srcs []netip.Prefix) error

	// Check asks url once through the link iface, within tunnel.CheckTimeout.
	Check(ctx context.Context, iface, url string) tunnel.Check
}

// Link is a link as Links lists it.
type Link struct {
	Name      string
	WireGuard bool // its type is wireguard
	MTU       int
	Up        bool
	Addrs     []netip.Prefix // IPv4
}

// Device is a WireGuard link as the kernel has it.
type Device struct {
	PrivateKey wgtypes.Key
	// FirewallMark is the mark of every packet the device's own socket sends; 0: none.
	FirewallMark int
	Peers        []Peer
}

// Peer is one peer of a Device.
type Peer struct {
	PublicKey     wgtypes.Key
	PresharedKey  wgtypes.Key // zero: none
	Endpoint      netip.AddrPort
	Keepalive     time.Duration
	AllowedIPs    []netip.Prefix
	LastHandshake time.Time // zero: none yet
	RxBytes       int64
	TxBytes       int64
}

// Setup is a change of a Device: only what is set is changed.
type Setup struct {
	PrivateKey   *wgtypes.Key
	FirewallMark *int // 0: none
	// Peer says whether the peer below is touched at all. With Replace every other peer goes and the peer is
	// made whole; without, it is updated in place (its session stays).
	Peer         bool
	Replace      bool
	PublicKey    wgtypes.Key
	PresharedKey *wgtypes.Key // zero: none
	Endpoint     *netip.AddrPort
	Keepalive    *time.Duration
	FullTunnel   bool // AllowedIPs becomes exactly 0.0.0.0/0
}

// Route is a route of a tunnel's table.
type Route struct {
	Table  int
	Dev    string // "" for an unreachable route
	Metric int
	Dst    netip.Prefix
}

// spec is the route as the plan names it; ok is false for one the daemon never makes (another destination).
func (r Route) spec() (tunnel.RouteSpec, bool) {
	if r.Dst.Bits() != 0 {
		return tunnel.RouteSpec{}, false
	}
	return tunnel.RouteSpec{Table: r.Table, Dev: r.Dev, Metric: r.Metric}, true
}
