//go:build linux

package tunneld

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/mdlayher/genetlink"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/wgctrl"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// iptablesTimeout bounds one iptables command.
const iptablesTimeout = 30 * time.Second

var reIface = regexp.MustCompile(`^` + tunnel.IfacePrefix + `[0-9]{1,2}$`)

// linuxKernel is Kernel on Linux: rtnetlink for links, addresses, routes and rules, the WireGuard generic netlink
// family for devices, and the iptables commands of the backend that holds Docker's DOCKER-USER chain.
type linuxKernel struct {
	h   *netlink.Handle
	wg  *wgctrl.Client
	ipt string // iptables-nft or iptables-legacy, once found
}

// NewKernel opens the host's netlink sockets. The process must run in the host's network namespace with NET_ADMIN.
func NewKernel() (Kernel, error) {
	h, err := netlink.NewHandle()
	if err != nil {
		return nil, fmt.Errorf("open rtnetlink: %w", err)
	}
	wg, err := wgctrl.New()
	if err != nil {
		h.Close()
		return nil, fmt.Errorf("open the WireGuard control: %w", err)
	}
	return &linuxKernel{h: h, wg: wg}, nil
}

func (k *linuxKernel) WireGuard() error {
	c, err := genetlink.Dial(nil)
	if err != nil {
		return fmt.Errorf("generic netlink: %w", err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.GetFamily(unix.WG_GENL_NAME); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("the kernel has no wireguard module loaded (modprobe wireguard)")
		}
		return fmt.Errorf("look up WireGuard's netlink family: %w", err)
	}
	return nil
}

// dump runs a netlink dump again when the kernel interrupted it because its table changed meanwhile (Docker adding a
// container's veth, say), at most twice more.
func dump[T any](f func() ([]T, error)) ([]T, error) {
	out, err := f()
	for i := 0; i < 2 && errors.Is(err, netlink.ErrDumpInterrupted); i++ {
		out, err = f()
	}
	return out, err
}

func (k *linuxKernel) Links() ([]Link, error) {
	all, err := dump(k.h.LinkList)
	if err != nil {
		return nil, err
	}
	var out []Link
	for _, l := range all {
		a := l.Attrs()
		if !reIface.MatchString(a.Name) {
			continue
		}
		addrs, err := dump(func() ([]netlink.Addr, error) { return k.h.AddrList(l, netlink.FAMILY_V4) })
		if err != nil {
			return nil, fmt.Errorf("list the addresses of %s: %w", a.Name, err)
		}
		link := Link{Name: a.Name, WireGuard: l.Type() == "wireguard", MTU: a.MTU, Up: a.Flags&net.FlagUp != 0}
		for _, ad := range addrs {
			if p, ok := prefixOf(ad.IPNet); ok {
				link.Addrs = append(link.Addrs, p)
			}
		}
		out = append(out, link)
	}
	return out, nil
}

func (k *linuxKernel) link(name string) (netlink.Link, error) {
	l, err := k.h.LinkByName(name)
	if err != nil {
		return nil, fmt.Errorf("find the link %s: %w", name, err)
	}
	return l, nil
}

func (k *linuxKernel) AddLink(name string, mtu int) error {
	return k.h.LinkAdd(&netlink.Wireguard{LinkAttrs: netlink.LinkAttrs{Name: name, MTU: mtu}})
}

func (k *linuxKernel) DeleteLink(name string) error {
	l, err := k.link(name)
	if err != nil {
		return err
	}
	return k.h.LinkDel(l)
}

func (k *linuxKernel) SetMTU(name string, mtu int) error {
	l, err := k.link(name)
	if err != nil {
		return err
	}
	return k.h.LinkSetMTU(l, mtu)
}

func (k *linuxKernel) SetAddress(name string, addr netip.Prefix) error {
	l, err := k.link(name)
	if err != nil {
		return err
	}
	have, err := k.h.AddrList(l, netlink.FAMILY_V4)
	if err != nil {
		return err
	}
	want := &netlink.Addr{IPNet: ipNet(addr), Flags: unix.IFA_F_NOPREFIXROUTE}
	if err := k.h.AddrReplace(l, want); err != nil {
		return err
	}
	for _, a := range have {
		if p, ok := prefixOf(a.IPNet); ok && p != addr {
			if err := k.h.AddrDel(l, &a); err != nil {
				return err
			}
		}
	}
	return nil
}

func (k *linuxKernel) SetUp(name string) error {
	l, err := k.link(name)
	if err != nil {
		return err
	}
	return k.h.LinkSetUp(l)
}

func (k *linuxKernel) Device(name string) (Device, error) {
	d, err := k.wg.Device(name)
	if err != nil {
		return Device{}, err
	}
	out := Device{PrivateKey: d.PrivateKey, FirewallMark: d.FirewallMark}
	for _, p := range d.Peers {
		peer := Peer{PublicKey: p.PublicKey, PresharedKey: p.PresharedKey, Keepalive: p.PersistentKeepaliveInterval,
			LastHandshake: p.LastHandshakeTime, RxBytes: p.ReceiveBytes, TxBytes: p.TransmitBytes}
		if p.Endpoint != nil {
			peer.Endpoint = p.Endpoint.AddrPort()
		}
		for _, n := range p.AllowedIPs {
			if pfx, ok := prefixOf(&n); ok {
				peer.AllowedIPs = append(peer.AllowedIPs, pfx)
			}
		}
		out.Peers = append(out.Peers, peer)
	}
	return out, nil
}

func (k *linuxKernel) Configure(name string, s Setup) error {
	cfg := wgtypes.Config{PrivateKey: s.PrivateKey, FirewallMark: s.FirewallMark}
	if s.Peer {
		pc := wgtypes.PeerConfig{
			PublicKey: s.PublicKey, UpdateOnly: !s.Replace, PresharedKey: s.PresharedKey,
			PersistentKeepaliveInterval: s.Keepalive,
		}
		if s.Endpoint != nil {
			pc.Endpoint = net.UDPAddrFromAddrPort(*s.Endpoint)
		}
		if s.FullTunnel {
			pc.ReplaceAllowedIPs = true
			pc.AllowedIPs = []net.IPNet{{IP: net.IPv4zero.To4(), Mask: net.CIDRMask(0, 32)}}
		}
		cfg.ReplacePeers = s.Replace
		cfg.Peers = []wgtypes.PeerConfig{pc}
	}
	return k.wg.ConfigureDevice(name, cfg)
}

// tables lists the routes of every table at once.
func (k *linuxKernel) tables() ([]netlink.Route, error) {
	return dump(func() ([]netlink.Route, error) {
		return k.h.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{Table: unix.RT_TABLE_UNSPEC}, netlink.RT_FILTER_TABLE)
	})
}

func ours(table int) bool {
	return table > tunnel.TableBase && table <= tunnel.TableBase+tunnel.BlackholeN
}

func (k *linuxKernel) Routes() ([]Route, error) {
	all, err := k.tables()
	if err != nil {
		return nil, err
	}
	names := map[int]string{}
	var out []Route
	for _, r := range all {
		if !ours(r.Table) {
			continue
		}
		dst := netip.MustParsePrefix("0.0.0.0/0")
		if p, ok := prefixOf(r.Dst); ok {
			dst = p
		}
		route := Route{Table: r.Table, Metric: r.Priority, Dst: dst}
		if r.Type != unix.RTN_UNREACHABLE && r.LinkIndex > 0 {
			name, ok := names[r.LinkIndex]
			if !ok {
				if l, err := k.h.LinkByIndex(r.LinkIndex); err == nil {
					name = l.Attrs().Name
				}
				names[r.LinkIndex] = name
			}
			route.Dev = name
			if name == "" {
				route.Dev = "?"
			}
		}
		out = append(out, route)
	}
	return out, nil
}

func (k *linuxKernel) MainPrivate() ([]netip.Prefix, error) {
	all, err := k.tables()
	if err != nil {
		return nil, err
	}
	var out []netip.Prefix
	for _, r := range all {
		if r.Table != unix.RT_TABLE_MAIN || r.Type != unix.RTN_UNICAST {
			continue
		}
		if p, ok := prefixOf(r.Dst); ok && p.Bits() > 0 && tunnel.IsPrivate(p) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (k *linuxKernel) HostNets() ([]netip.Prefix, error) {
	tun, err := k.tunnelLinks()
	if err != nil {
		return nil, err
	}
	own, err := k.hostAddrs(tun)
	if err != nil {
		return nil, err
	}
	routes, err := k.tables()
	if err != nil {
		return nil, err
	}
	out := []netip.Prefix{} // never nil once read: the daemon takes nil for "not read yet"
	host := func(ip net.IP) {
		if a, ok := netip.AddrFromSlice(ip); ok && a.Unmap().Is4() {
			out = append(out, netip.PrefixFrom(a.Unmap(), 32))
		}
	}
	for _, a := range own {
		out = append(out, netip.PrefixFrom(a, 32))
	}
	for _, r := range routes {
		if ours(r.Table) || tun[r.LinkIndex] {
			continue
		}
		switch r.Type {
		case unix.RTN_UNICAST, unix.RTN_LOCAL, unix.RTN_BROADCAST, unix.RTN_ANYCAST:
		default:
			continue // blackhole, unreachable, prohibit, throw: nothing is reached there
		}
		if p, ok := prefixOf(r.Dst); ok && p.Bits() > 0 {
			out = append(out, p.Masked())
		}
		host(r.Gw)
		for _, h := range r.MultiPath {
			host(h.Gw)
		}
	}
	return out, nil
}

func (k *linuxKernel) HostAddrs() ([]netip.Addr, error) {
	tun, err := k.tunnelLinks()
	if err != nil {
		return nil, err
	}
	return k.hostAddrs(tun)
}

// tunnelLinks are the indexes of the tunnels' WireGuard links.
func (k *linuxKernel) tunnelLinks() (map[int]bool, error) {
	links, err := dump(k.h.LinkList)
	if err != nil {
		return nil, err
	}
	tun := map[int]bool{}
	for _, l := range links {
		if a := l.Attrs(); reIface.MatchString(a.Name) && l.Type() == "wireguard" {
			tun[a.Index] = true
		}
	}
	return tun, nil
}

// hostAddrs are the IPv4 addresses of every link but the tunnels' (tun).
func (k *linuxKernel) hostAddrs(tun map[int]bool) ([]netip.Addr, error) {
	addrs, err := dump(func() ([]netlink.Addr, error) { return k.h.AddrList(nil, netlink.FAMILY_V4) })
	if err != nil {
		return nil, err
	}
	out := []netip.Addr{}
	for _, a := range addrs {
		if a.IPNet == nil || tun[a.LinkIndex] {
			continue
		}
		if ip, ok := netip.AddrFromSlice(a.IP); ok && ip.Unmap().Is4() {
			out = append(out, ip.Unmap())
		}
	}
	return out, nil
}

var defaultRoute = &net.IPNet{IP: net.IPv4zero.To4(), Mask: net.CIDRMask(0, 32)}

func (k *linuxKernel) route(r tunnel.RouteSpec) (*netlink.Route, error) {
	nr := &netlink.Route{Table: r.Table, Dst: defaultRoute, Priority: r.Metric, Family: netlink.FAMILY_V4}
	if r.Dev == "" {
		nr.Type = unix.RTN_UNREACHABLE
		return nr, nil
	}
	l, err := k.link(r.Dev)
	if err != nil {
		return nil, err
	}
	nr.LinkIndex, nr.Scope = l.Attrs().Index, netlink.SCOPE_LINK
	return nr, nil
}

func (k *linuxKernel) AddRoute(r tunnel.RouteSpec) error {
	nr, err := k.route(r)
	if err != nil {
		return err
	}
	return k.h.RouteReplace(nr)
}

func (k *linuxKernel) DeleteRoute(r Route) error {
	nr := &netlink.Route{Table: r.Table, Dst: ipNet(r.Dst), Priority: r.Metric, Family: netlink.FAMILY_V4}
	if r.Dev == "" {
		nr.Type = unix.RTN_UNREACHABLE
	} else if l, err := k.h.LinkByName(r.Dev); err == nil {
		nr.LinkIndex = l.Attrs().Index
	}
	return k.h.RouteDel(nr)
}

func (k *linuxKernel) Rules() ([]tunnel.RuleSpec, error) {
	all, err := dump(func() ([]netlink.Rule, error) { return k.h.RuleList(netlink.FAMILY_V4) })
	if err != nil {
		return nil, err
	}
	var out []tunnel.RuleSpec
	for _, r := range all {
		if r.Protocol != tunnel.RuleProtocol {
			continue
		}
		s := tunnel.RuleSpec{Priority: r.Priority, Table: r.Table}
		if p, ok := prefixOf(r.Src); ok {
			s.Src = p
		}
		if p, ok := prefixOf(r.Dst); ok {
			s.Dst = p
		}
		out = append(out, s)
	}
	return out, nil
}

func rule(s tunnel.RuleSpec) *netlink.Rule {
	r := netlink.NewRule()
	r.Family = netlink.FAMILY_V4
	r.Priority, r.Table, r.Protocol = s.Priority, s.Table, tunnel.RuleProtocol
	if s.Src.IsValid() {
		r.Src = ipNet(s.Src)
	}
	if s.Dst.IsValid() {
		r.Dst = ipNet(s.Dst)
	}
	return r
}

func (k *linuxKernel) AddRule(s tunnel.RuleSpec) error    { return k.h.RuleAdd(rule(s)) }
func (k *linuxKernel) DeleteRule(s tunnel.RuleSpec) error { return k.h.RuleDel(rule(s)) }

func (k *linuxKernel) FlushConntrack(srcs []netip.Prefix) error {
	if len(srcs) == 0 {
		return nil
	}
	filters := make([]netlink.CustomConntrackFilter, 0, len(srcs))
	for _, src := range srcs {
		f := &netlink.ConntrackFilter{}
		if err := f.AddIPNet(netlink.ConntrackOrigSrcIP, ipNet(src)); err != nil {
			return err
		}
		filters = append(filters, f)
	}
	_, err := k.h.ConntrackDeleteFilters(netlink.ConntrackTable, unix.AF_INET, filters...)
	return err
}

// xtables runs one command of the backend's, of ip6tables with v6, and returns its output.
func (k *linuxKernel) xtables(v6 bool, stdin string, suffix string, args ...string) (string, error) {
	b, err := k.backend()
	if err != nil {
		return "", err
	}
	if v6 {
		b = strings.Replace(b, "iptables", "ip6tables", 1) // ip6tables-nft or ip6tables-legacy
	}
	return run(stdin, b+suffix, args...)
}

// IPv6 opens an IPv6 socket: a kernel without IPv6 (ipv6.disable=1) has no such family.
func (k *linuxKernel) IPv6() error {
	fd, err := unix.Socket(unix.AF_INET6, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("no IPv6 in the host's network namespace: %w", err)
	}
	return unix.Close(fd)
}

func (k *linuxKernel) HostAddrs6() ([]netip.Addr, error) {
	tun, err := k.tunnelLinks()
	if err != nil {
		return nil, err
	}
	addrs, err := dump(func() ([]netlink.Addr, error) { return k.h.AddrList(nil, netlink.FAMILY_V6) })
	if err != nil {
		return nil, err
	}
	out := []netip.Addr{}
	for _, a := range addrs {
		if a.IPNet == nil || tun[a.LinkIndex] {
			continue
		}
		if ip, ok := netip.AddrFromSlice(a.IP); ok && ip.Is6() && !ip.Is4In6() {
			out = append(out, ip)
		}
	}
	return out, nil
}

func run(stdin, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), iptablesTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: the iptables commands of the image, fixed arguments
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), nil
}

// backend is the iptables backend whose filter table holds Docker's DOCKER-USER chain, as fh-firewall picks it. The
// legacy tables are read only when the kernel has them already.
func (k *linuxKernel) backend() (string, error) {
	if k.ipt != "" {
		return k.ipt, nil
	}
	if out, err := run("", "iptables-nft-save", "-t", "filter"); err == nil && strings.Contains("\n"+out, "\n:DOCKER-USER ") {
		k.ipt = "iptables-nft"
		return k.ipt, nil
	}
	names, _ := os.ReadFile("/proc/net/ip_tables_names")
	if strings.Contains("\n"+string(names), "\nfilter\n") {
		if out, err := run("", "iptables-legacy-save", "-t", "filter"); err == nil && strings.Contains("\n"+out, "\n:DOCKER-USER ") {
			k.ipt = "iptables-legacy"
			return k.ipt, nil
		}
	}
	return "", errors.New("no DOCKER-USER chain was found: the tunnels need Docker's iptables firewall backend")
}

func (k *linuxKernel) Chain(table string) ([]string, bool, error)  { return k.chain(false, table) }
func (k *linuxKernel) Chain6(table string) ([]string, bool, error) { return k.chain(true, table) }
func (k *linuxKernel) RestoreChain(table string, rules []string) error {
	return k.restore(false, table, rules)
}
func (k *linuxKernel) RestoreChain6(table string, rules []string) error {
	return k.restore(true, table, rules)
}
func (k *linuxKernel) Jump(table, hook string, on bool) error  { return k.jump(false, table, hook, on) }
func (k *linuxKernel) Jump6(table, hook string, on bool) error { return k.jump(true, table, hook, on) }
func (k *linuxKernel) DropChain(table string) error            { return k.drop(false, table) }
func (k *linuxKernel) DropChain6(table string) error           { return k.drop(true, table) }

func (k *linuxKernel) chain(v6 bool, table string) ([]string, bool, error) {
	if _, err := k.backend(); err != nil {
		return nil, false, err
	}
	out, err := k.xtables(v6, "", "", "-t", table, "-S", tunnel.Chain)
	if err != nil {
		return nil, false, nil // no such chain
	}
	var rules []string
	for line := range strings.Lines(out) {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "-A ") {
			rules = append(rules, line)
		}
	}
	return rules, true, nil
}

func (k *linuxKernel) restore(v6 bool, table string, rules []string) error {
	var in strings.Builder
	fmt.Fprintf(&in, "*%s\n:%s - [0:0]\n%s\n", table, tunnel.Chain, tunnel.FingerprintRule(rules))
	for _, r := range rules {
		in.WriteString(r + "\n")
	}
	in.WriteString("COMMIT\n")
	_, err := k.xtables(v6, in.String(), "-restore", "--noflush")
	return err
}

func (k *linuxKernel) jump(v6 bool, table, hook string, on bool) error {
	has := func() bool {
		_, err := k.xtables(v6, "", "", "-t", table, "-C", hook, "-j", tunnel.Chain)
		return err == nil
	}
	if on {
		if has() {
			return nil
		}
		_, err := k.xtables(v6, "", "", "-t", table, "-I", hook, "1", "-j", tunnel.Chain)
		return err
	}
	for range 16 {
		if !has() {
			return nil
		}
		if _, err := k.xtables(v6, "", "", "-t", table, "-D", hook, "-j", tunnel.Chain); err != nil {
			return err
		}
	}
	return fmt.Errorf("the jump from %s %s keeps coming back", table, hook)
}

func (k *linuxKernel) drop(v6 bool, table string) error {
	if _, err := k.xtables(v6, "", "", "-t", table, "-F", tunnel.Chain); err != nil {
		return err
	}
	if _, err := k.xtables(v6, "", "", "-t", table, "-X", tunnel.Chain); err != nil && table != "filter" {
		return err // in the filter table FAMILY-HUB may still jump to it: fh-firewall deletes it
	}
	return nil
}

// Check asks url once with a socket bound to the tunnel's interface (SO_BINDTODEVICE): the kernel then sends it out
// of that interface whatever the routing tables say, with its address as the source. No proxy, no redirect, no
// connection kept.
func (k *linuxKernel) Check(ctx context.Context, iface, url string) tunnel.Check {
	ctx, cancel := context.WithTimeout(ctx, tunnel.CheckTimeout)
	defer cancel()
	dialer := &net.Dialer{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			serr = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, iface)
		})
		return errors.Join(err, serr)
	}}
	tr := &http.Transport{Proxy: nil, DialContext: dialer.DialContext, DisableKeepAlives: true,
		TLSHandshakeTimeout: tunnel.CheckTimeout, ResponseHeaderTimeout: tunnel.CheckTimeout}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return tunnel.Check{Error: "the check's address is not a URL"}
	}
	resp, err := client.Do(req)
	if err != nil {
		return tunnel.Check{Error: "no answer through the tunnel: " + errText(err)}
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, tunnel.MaxTraceBytes))
	if err != nil {
		return tunnel.Check{Error: "the answer was cut: " + errText(err)}
	}
	if resp.StatusCode != http.StatusOK {
		return tunnel.Check{Error: fmt.Sprintf("the answer was %d", resp.StatusCode)}
	}
	c, err := tunnel.ParseTrace(string(body))
	if err != nil {
		return tunnel.Check{Error: err.Error()}
	}
	return c
}

// errText is an error's message, cut short.
func errText(err error) string {
	s := err.Error()
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func ipNet(p netip.Prefix) *net.IPNet {
	return &net.IPNet{IP: p.Addr().AsSlice(), Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen())}
}

func prefixOf(n *net.IPNet) (netip.Prefix, bool) {
	if n == nil {
		return netip.Prefix{}, false
	}
	a, ok := netip.AddrFromSlice(n.IP)
	if !ok {
		return netip.Prefix{}, false
	}
	a = a.Unmap()
	if !a.Is4() {
		return netip.Prefix{}, false
	}
	bits, _ := n.Mask.Size()
	if len(n.Mask) == net.IPv6len {
		bits -= 96
	}
	return netip.PrefixFrom(a, bits), bits >= 0
}
