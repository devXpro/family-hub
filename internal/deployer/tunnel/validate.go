package tunnel

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// ErrInvalid marks a desired state that is refused whole. Its messages never hold a key.
var ErrInvalid = errors.New("invalid tunnel state")

var (
	reTunnelID = regexp.MustCompile(`^(hub|f-[0-9a-f]{16})$`)
	reModuleID = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`) // as the manifest's id (pkg/contract)
	reWorkerID = regexp.MustCompile(`^w-[0-9a-f]{16}$`)       // a worker's id (docs/CONTRACT.md, "Workers")
	reLabel    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// Limits of a tunnel's numbers.
const (
	minMTU = 576
	maxMTU = 9000
)

// Validate checks the state as a whole: anything wrong here refuses it (ErrInvalid, 400). Routes are checked one by
// one (RouteProblem): a bad route fails alone.
func (s State) Validate() error {
	if s.Generation < 0 {
		return fmt.Errorf("%w: generation %d is negative", ErrInvalid, s.Generation)
	}
	if len(s.Tunnels) > MaxTunnels {
		return fmt.Errorf("%w: %d tunnels, at most %d", ErrInvalid, len(s.Tunnels), MaxTunnels)
	}
	if len(s.Routes) > MaxRoutes {
		return fmt.Errorf("%w: %d routes, at most %d", ErrInvalid, len(s.Routes), MaxRoutes)
	}
	seen := map[string]bool{}
	for i, t := range s.Tunnels {
		if !reTunnelID.MatchString(t.ID) {
			return fmt.Errorf("%w: tunnels[%d]: the id %q is not hub or f-<16 hex>", ErrInvalid, i, cut(t.ID))
		}
		if seen[t.ID] {
			return fmt.Errorf("%w: the tunnel %s is there twice", ErrInvalid, t.ID)
		}
		seen[t.ID] = true
		if err := validateTunnel(t); err != nil {
			return fmt.Errorf("%w: the tunnel %s: %w", ErrInvalid, t.ID, err)
		}
	}
	return nil
}

func validateTunnel(t Tunnel) error {
	if t.Type != deployapi.TunnelTypeWireGuard {
		return fmt.Errorf("unknown type %q: only wireguard exists", cut(t.Type))
	}
	w := t.WireGuard
	if w == nil {
		return errors.New("a wireguard tunnel needs its wireguard settings")
	}
	if _, err := ParseKey(w.PrivateKey); err != nil {
		return fmt.Errorf("private_key: %w", err)
	}
	if _, err := ParseAddress(w.Address); err != nil {
		return fmt.Errorf("address: %w", err)
	}
	if w.MTU != 0 && (w.MTU < minMTU || w.MTU > maxMTU) {
		return fmt.Errorf("mtu %d is outside %d to %d (0 is %d)", w.MTU, minMTU, maxMTU, DefaultMTU)
	}
	p := w.Peer
	if _, err := ParseKey(p.PublicKey); err != nil {
		return fmt.Errorf("peer.public_key: %w", err)
	}
	if p.PresharedKey != "" {
		if _, err := ParseKey(p.PresharedKey); err != nil {
			return fmt.Errorf("peer.preshared_key: %w", err)
		}
	}
	if _, err := ParseEndpoint(p.Endpoint); err != nil {
		return fmt.Errorf("peer.endpoint: %w", err)
	}
	if p.Keepalive < 0 || p.Keepalive > 65535 {
		return fmt.Errorf("peer.keepalive %d is outside 0 to 65535 seconds", p.Keepalive)
	}
	return nil
}

// MissingTunnel tells whether route i of the state names a tunnel the state does not hold, and nothing else is wrong
// with it: the source is a good one, and the first route of its source. A kill-switch route of that kind is held in the
// blackhole (Blackhole).
func (s State) MissingTunnel(i int) bool {
	r := s.Routes[i]
	if r.Source.Problem() != "" {
		return false
	}
	switch r.Source.Kind() {
	case KindModule:
		if !reModuleID.MatchString(r.Source.Module) {
			return false
		}
	case KindWorker:
		if !reWorkerID.MatchString(r.Source.Worker) {
			return false
		}
	}
	for _, t := range s.Tunnels {
		if t.ID == r.Tunnel {
			return false
		}
	}
	for j := range i {
		if s.Routes[j].Source.Key() == r.Source.Key() {
			return false
		}
	}
	return true
}

// RouteProblem says why route i of the state cannot be applied; "" when it can. A route that repeats an earlier
// route's source is a problem; the earlier one stands.
func (s State) RouteProblem(i int) string {
	r := s.Routes[i]
	if p := r.Source.Problem(); p != "" {
		return p
	}
	switch r.Source.Kind() {
	case KindModule:
		if !reModuleID.MatchString(r.Source.Module) {
			return fmt.Sprintf("%q is not a module id", cut(r.Source.Module))
		}
	case KindWorker:
		if !reWorkerID.MatchString(r.Source.Worker) {
			return fmt.Sprintf("%q is not a worker id (w-<16 hex>)", cut(r.Source.Worker))
		}
	}
	found := false
	for _, t := range s.Tunnels {
		found = found || t.ID == r.Tunnel
	}
	if !found {
		return fmt.Sprintf("no tunnel %q in this state", cut(r.Tunnel))
	}
	for j := range i {
		if s.Routes[j].Source.Key() == r.Source.Key() {
			return fmt.Sprintf("routes[%d] has the same source already", j)
		}
	}
	return ""
}

// ParseKey reads a WireGuard key: 32 bytes in standard base64, not all zero. Its errors never quote the key.
func ParseKey(s string) (wgtypes.Key, error) {
	k, err := wgtypes.ParseKey(s)
	if err != nil {
		return wgtypes.Key{}, errors.New("not a WireGuard key (32 bytes in base64)")
	}
	if k == (wgtypes.Key{}) {
		return wgtypes.Key{}, errors.New("the key is all zero")
	}
	return k, nil
}

// ParseAddress reads a tunnel's own address as the hub sends it: an IPv4 CIDR. Whether the host may take it is
// AddressProblem's to say, for that tunnel alone. The interface gets it as a /32 (no route to the rest of the prefix
// ever goes into the main table).
func ParseAddress(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is4() || p.Bits() == 0 {
		return netip.Prefix{}, fmt.Errorf("%q is not an IPv4 CIDR such as 10.5.5.2/32", cut(s))
	}
	return p, nil
}

// lastAddr is the highest address of an IPv4 prefix: every host bit set.
func lastAddr(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().As4()
	for i := range a {
		switch net := p.Bits() - 8*i; {
		case net <= 0:
			a[i] = 0xff
		case net < 8:
			a[i] |= 0xff >> net
		}
	}
	return netip.AddrFrom4(a)
}

// Endpoint is a peer's endpoint: a hostname the deployer resolves, or an IPv4 literal.
type Endpoint struct {
	Host string     // the hostname, lower case; "" for a literal
	Addr netip.Addr // the literal; invalid for a hostname
	Port uint16
}

// String is host:port as given.
func (e Endpoint) String() string {
	if e.Host != "" {
		return net.JoinHostPort(e.Host, strconv.Itoa(int(e.Port)))
	}
	return netip.AddrPortFrom(e.Addr, e.Port).String()
}

// ParseEndpoint reads host:port with a hostname or an IPv4 literal.
func ParseEndpoint(s string) (Endpoint, error) {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return Endpoint{}, fmt.Errorf("%q is not host:port", cut(s))
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return Endpoint{}, fmt.Errorf("the port of %q is not 1 to 65535", cut(s))
	}
	if a, err := netip.ParseAddr(host); err == nil {
		switch {
		case !a.Is4():
			return Endpoint{}, errors.New("an IPv6 endpoint is not supported: tunnels are IPv4 only")
		case a.IsUnspecified() || a.IsLoopback() || a.IsMulticast():
			return Endpoint{}, fmt.Errorf("%s is not an endpoint", a)
		}
		return Endpoint{Addr: a, Port: uint16(n)}, nil
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !validHostname(host) {
		return Endpoint{}, fmt.Errorf("%q is neither a hostname nor an IPv4 address", cut(host))
	}
	return Endpoint{Host: host, Port: uint16(n)}, nil
}

// validHostname tells whether h is a DNS hostname of RFC 1123 (lower case), not all digits.
func validHostname(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	digits := true
	for label := range strings.SplitSeq(h, ".") {
		if !reLabel.MatchString(label) {
			return false
		}
		digits = digits && strings.Trim(label, "0123456789") == ""
	}
	return !digits
}

// cut shortens a value of the hub's for a message.
func cut(s string) string {
	if len(s) > 64 {
		return s[:64] + "…"
	}
	return s
}
