// Package tunnel holds what the deployer's WireGuard tunnels are made of, apart from Docker and the kernel: the
// hub ⇄ deployer wire types of PUT and GET /v1/tunnels and POST /v1/tunnels/{id}/check and their validation, the
// files the deployer and its tunnel daemon (cmd/fh-tunnel) share, and the pure functions both sides use: the rules a
// desired state turns into, a tunnel's health and the exit check's answer.
//
// The hub is the policy brain: it resolves every precedence rule and sends a flat desired state. The deployer keeps
// it (keys in 0600 files, the rest in runtime.json), resolves the endpoints, turns the routes' sources into
// addresses and hands the daemon a config without secrets; the daemon, in the host's network namespace, keeps the
// interfaces, routing tables, ip rules and netfilter chains in place and reports their state (docs/SECURITY.md §5,
// "Tunnels").
package tunnel

import (
	"strconv"
	"time"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// Limits and defaults of the tunnels' API.
const (
	MaxTunnels       = deployapi.MaxTunnels
	MaxRoutes        = deployapi.MaxRoutes
	DefaultMTU       = 1420
	DefaultKeepalive = 25
)

// Timing of a tunnel's health and of the daemon's rounds.
const (
	// HandshakeMaxAge is how old the latest handshake may be for a tunnel to count as up. WireGuard renews its
	// session every 2 minutes while packets flow (keepalives count), and refuses one older than 180 s.
	HandshakeMaxAge = 180 * time.Second
	// DefaultGrace is how long a tunnel without a handshake since it was configured counts as applying.
	DefaultGrace = 60 * time.Second
	// DefaultEvery is the daemon's status round: handshakes, the kill switch's fallback, repairs.
	DefaultEvery = 15 * time.Second
	// CheckTimeout bounds the exit check.
	CheckTimeout = 10 * time.Second
)

// DefaultCheckURL is what the exit check asks, through the tunnel's interface.
const DefaultCheckURL = "https://1.1.1.1/cdn-cgi/trace"

// Tunnel states (GET /v1/tunnels).
const (
	StateApplying = deployapi.TunnelApplying // just configured, no handshake yet
	StateUp       = deployapi.TunnelUp       // a handshake within HandshakeMaxAge
	StateDown     = deployapi.TunnelDown     // none for HandshakeMaxAge, or none since it was configured plus the grace
	StateError    = deployapi.TunnelError    // it could not be configured
)

// Route states (GET /v1/tunnels).
const (
	RoutePending = deployapi.RoutePending // the module (or worker) does not run yet, or its rules are not applied yet
	RouteTunnel  = deployapi.RouteTunnel  // its traffic goes through the tunnel
	RouteDirect  = deployapi.RouteDirect  // the tunnel is down and the kill switch off: the server's own line
	RouteBlocked = deployapi.RouteBlocked // the tunnel is down and the kill switch on: the traffic fails
	RouteError   = deployapi.RouteError
)

// Where a route's rule sends its traffic, as the daemon reports it.
const (
	ViaTunnel = "tunnel" // the tunnel's routing table
	ViaDirect = "direct" // the main table
)

// Source kinds.
const (
	KindModule = deployapi.SourceModule
	KindWorker = deployapi.SourceWorker
)

// Names and numbers on the host. Every tunnel gets a number n (1..MaxTunnels) that the deployer keeps for its id:
// the interface Iface(n) and the routing table Table(n).
const (
	IfacePrefix = "fhwg-"
	// TableBase + n is the routing table of tunnel n.
	TableBase = 47000
	// MainTable is the kernel's main routing table: direct.
	MainTable = 254
	// The priority bands of the ip rules: exclusions (to the main table) first, then a worker's /32, then a
	// module's /24. A smaller number is looked at first.
	PrioExclude = 9000
	PrioWorker  = 9100
	PrioModule  = 9200
	// RuleProtocol marks the daemon's ip rules (FRA_PROTOCOL), so that it only ever touches its own.
	RuleProtocol = 70
	// Chain is the netfilter chain of the tunnels, in the filter table (jumped to from FAMILY-HUB by fh-firewall
	// --tun), the mangle table (from PREROUTING), the nat table (from POSTROUTING) and the raw table (from OUTPUT).
	Chain = "FAMILY-HUB-TUN"
	// FamilyMark is the firewall mark of a family's WireGuard device: every UDP packet its socket sends carries it,
	// and the raw table's chain drops those to an address no family's peer may have (EgressGuard), wherever the
	// peer roamed. Bits no common host software sets or matches (Docker, kube-proxy's 0xc000, Tailscale's 0xff0000).
	FamilyMark = 0xfa000000
)

// The blackhole: a pseudo-tunnel of the deployer's own, number BlackholeN, that holds the kill-switch routes whose
// tunnel is gone from the state (unreadable, invalid, refused or past the cap at the hub, or removed): it is always in
// error, so it has no interface, and its table holds nothing but the unreachable route. A source routed to it reaches
// nothing outside (its backstop drops what would leave another way) but what the exclusions keep on the main table
// (its own module's network), until its route goes: a module's when the hub no longer sends it, a worker's when the
// worker is gone.
const (
	Blackhole  = "blackhole"
	BlackholeN = MaxTunnels + 1
)

// Iface is the interface of tunnel n.
func Iface(n int) string { return IfacePrefix + strconv.Itoa(n) }

// Table is the routing table of tunnel n.
func Table(n int) int { return TableBase + n }
