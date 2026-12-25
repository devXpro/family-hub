// Package tunneld is the tunnel daemon of cmd/fh-tunnel: a small long-running process in the host's network
// namespace, with NET_ADMIN and NET_RAW only, no Docker socket and a read-only root. It reads the config the deployer
// writes into the tunnel directory, keeps the WireGuard interfaces, their routing tables, the ip rules and the
// netfilter chain FAMILY-HUB-TUN in place, every Config.Every and whenever the config changes, and writes the status
// back: handshakes, bytes, each tunnel's state and where each route's rule sends its traffic. With the kill switch
// off it moves a route to the main table while its tunnel is down and back after a fresh handshake. It also runs the
// exit checks the deployer asks for.
//
// It never tears anything down on its own: stopping it leaves the host as it is, so a pinned route stays pinned.
// Only an empty config makes it remove everything of its own.
package tunneld

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.uber.org/zap"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// maxChecks bounds the exit checks that run at once.
const maxChecks = 4

// checkTTL is how long a request without an answer stays before it is dropped as stale.
const checkTTL = time.Minute

// Daemon keeps one host's tunnels.
type Daemon struct {
	dir      string
	instance string
	k        Kernel
	log      *zap.Logger
	now      func() time.Time

	mu    sync.Mutex // guards cfg: the exit checks read it
	cfg   *tunnel.Config
	stamp stamp
	// cfgErr says why the last config could not be read; the status carries it.
	cfgErr string

	tuns   map[string]*tunState
	routes map[netip.Prefix]*routeState
	// hostNets is the last list of the host's own networks HostNets gave, hostAddrs of its own addresses (HostAddrs):
	// a round that cannot read them goes on with them. Nil before the first.
	hostNets  []netip.Prefix
	hostAddrs []netip.Addr
	// hostAddrs6 are the host's own IPv6 addresses (HostAddrs6), the same way; noV6 is why the host has no IPv6, as
	// last logged ("" while it has it).
	hostAddrs6 []netip.Addr
	noV6       string
	last       time.Time // the last round
	// applied is the seq of the config the last round applied: a change found while it stays is a repair.
	applied uint64

	checks   chan struct{} // a slot per running check
	checking sync.Map      // nonce -> true while it runs
	wg       sync.WaitGroup
}

type tunState struct {
	appliedAt   time.Time
	downSince   *time.Time
	state       string
	setEndpoint string
}

type routeState struct {
	via    string
	tunnel string
	owner  string
	since  time.Time
}

// New returns a Daemon over the tunnel directory dir. instance is the token the deployer gave the container; the
// status carries it.
func New(dir, instance string, k Kernel, log *zap.Logger) *Daemon {
	if log == nil {
		log = zap.NewNop()
	}
	return &Daemon{
		dir: dir, instance: instance, k: k, log: log, now: time.Now,
		tuns: map[string]*tunState{}, routes: map[netip.Prefix]*routeState{},
		checks: make(chan struct{}, maxChecks),
	}
}

// Run keeps the tunnels until ctx ends. It reads the config every second and runs a round when it changed or
// Config.Every has passed; it also answers the exit checks.
func (d *Daemon) Run(ctx context.Context) error {
	d.restore()
	d.loadConfig()
	d.round()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			d.wg.Wait()
			return nil
		case <-t.C:
		}
		changed := d.loadConfig()
		d.serveChecks(ctx)
		if changed || d.now().Sub(d.last) >= d.config().Every() {
			d.round()
		}
	}
}

func (d *Daemon) config() tunnel.Config {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfg == nil {
		return tunnel.Config{}
	}
	return *d.cfg
}

// restore takes up what the last process's status said (the deployer moved it aside, tunnel.StatusPrevFile): since
// when each tunnel was built and down, the endpoint last set, and where each route went, through which tunnel and for
// which owner, so a route that moved meanwhile has its connections forgotten at the first round. A new process goes on
// from there instead of starting every grace again; whatever the kernel lost meanwhile (a reboot) is built again
// anyway.
func (d *Daemon) restore() {
	var st tunnel.DaemonStatus
	if err := tunnel.ReadJSON(filepath.Join(d.dir, tunnel.StatusPrevFile), &st); err != nil {
		if err := tunnel.ReadJSON(filepath.Join(d.dir, tunnel.StatusFile), &st); err != nil {
			return
		}
	}
	for _, t := range st.Tunnels {
		d.tuns[t.ID] = &tunState{appliedAt: t.AppliedAt, downSince: t.DownSince, state: t.State, setEndpoint: t.SetEndpoint}
	}
	for _, r := range st.Routes {
		if r.Via != "" {
			d.routes[r.Source] = &routeState{via: r.Via, tunnel: r.Tunnel, owner: r.Owner, since: r.Since}
		}
	}
}

// stamp identifies a version of the config file: the deployer replaces it by a rename.
type stamp struct {
	size  int64
	mtime time.Time
	ino   uint64
}

func stampOf(fi os.FileInfo) stamp {
	s := stamp{size: fi.Size(), mtime: fi.ModTime()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		s.ino = st.Ino
	}
	return s
}

// normalize fills in the defaults the deployer may leave out.
func normalize(c *tunnel.Config) {
	for i := range c.Tunnels {
		if c.Tunnels[i].MTU == 0 {
			c.Tunnels[i].MTU = tunnel.DefaultMTU
		}
		if c.Tunnels[i].Keepalive == 0 {
			c.Tunnels[i].Keepalive = tunnel.DefaultKeepalive
		}
	}
}

// loadConfig reads config.json when it changed and tells whether there is a new config.
func (d *Daemon) loadConfig() bool {
	path := filepath.Join(d.dir, tunnel.ConfigFile)
	fi, err := os.Stat(path)
	if err != nil {
		if d.cfgErr == "" {
			d.log.Warn("no config to apply yet", zap.Error(err))
		}
		d.cfgErr = "no config: " + err.Error()
		return false
	}
	s := stampOf(fi)
	if s == d.stamp {
		return false
	}
	d.stamp = s
	var c tunnel.Config
	if err := tunnel.ReadJSON(path, &c); err != nil {
		d.cfgErr = "the config cannot be read: " + err.Error()
		d.log.Error("the config cannot be read; the last one stays", zap.Error(err))
		return false
	}
	if c.Version != tunnel.FileVersion {
		d.cfgErr = fmt.Sprintf("the config is version %d, this daemon reads %d", c.Version, tunnel.FileVersion)
		d.log.Error(d.cfgErr)
		return false
	}
	normalize(&c)
	d.mu.Lock()
	d.cfg = &c
	d.mu.Unlock()
	d.cfgErr = ""
	d.log.Info("read the config", zap.Uint64("seq", c.Seq), zap.Int64("generation", c.Generation),
		zap.Int("tunnels", len(c.Tunnels)), zap.Int("routes", len(c.Routes)))
	return true
}

// round applies the config and writes the status.
func (d *Daemon) round() {
	d.last = d.now()
	st := d.apply()
	if err := tunnel.WriteJSON(filepath.Join(d.dir, tunnel.StatusFile), st); err != nil {
		d.log.Error("write the status", zap.Error(err))
	}
}

// changes collects what a round had to change on the host, for its log line.
type changes struct {
	list []string
	// switched are the rule changes of routes that switched between their tunnel and the direct way this round: the
	// daemon's own decision, never a repair.
	switched []string
}

func (c *changes) add(format string, args ...any) {
	c.list = append(c.list, fmt.Sprintf(format, args...))
}

// apply makes the host what the config says and reports it.
func (d *Daemon) apply() tunnel.DaemonStatus {
	now := d.now()
	st := tunnel.DaemonStatus{Version: tunnel.FileVersion, Instance: d.instance, At: now.UTC(), Error: d.cfgErr}
	d.mu.Lock()
	cfgp := d.cfg
	d.mu.Unlock()
	if cfgp == nil {
		return st
	}
	cfg := *cfgp
	st.Seq, st.Generation = cfg.Seq, cfg.Generation
	wgErr := d.k.WireGuard()
	st.Available = wgErr == nil
	if wgErr != nil {
		st.Reason = wgErr.Error()
	}
	var ch changes
	repair := cfg.Seq == d.applied
	defer func() {
		d.applied = cfg.Seq
		switch {
		case !repair && len(ch.list)+len(ch.switched) > 0:
			d.log.Info("applied the config", zap.Uint64("seq", cfg.Seq),
				zap.Strings("changes", slices.Concat(ch.list, ch.switched)))
		case repair && len(ch.list) > 0:
			// A route's switch is no repair: "a route switched between its tunnel and the direct way" told it.
			d.log.Warn("put back what was removed or changed on the host", zap.Strings("changes", ch.list))
		}
	}()

	if cfg.Empty() {
		err := d.cleanup(&ch)
		st.Clean = err == nil
		if err != nil {
			st.Error = join(st.Error, err.Error())
		}
		d.tuns, d.routes = map[string]*tunState{}, map[netip.Prefix]*routeState{}
		return st
	}
	if wgErr != nil {
		// Nothing changes on a host without WireGuard: every tunnel is an error and no route has a rule.
		for _, t := range sortedTunnels(cfg.Tunnels) {
			st.Tunnels = append(st.Tunnels, tunnel.LinkReport{ID: t.ID, Iface: tunnel.Iface(t.N), State: tunnel.StateError,
				Error: "WireGuard is not available: " + wgErr.Error(), Code: deployapi.TunnelCodeError})
		}
		for _, r := range cfg.Routes {
			st.Routes = append(st.Routes, tunnel.RouteReport{Source: r.Source, Tunnel: r.Tunnel, Since: now.UTC()})
		}
		return st
	}

	// 1. What may be built: a tunnel the daemon refuses is from here on one the deployer sent in error.
	if nets, err := d.k.HostNets(); err != nil {
		st.Error = join(st.Error, "list the host's networks: "+err.Error())
	} else {
		d.hostNets = nets
	}
	if addrs, err := d.k.HostAddrs(); err != nil {
		st.Error = join(st.Error, "list the host's addresses: "+err.Error())
	} else {
		d.hostAddrs = addrs
	}
	if d.hostNets != nil {
		cfg.Tunnels = refuse(cfg, d.hostNets, d.hostAddrs)
	}
	v6 := d.ipv6()
	if v6 {
		if addrs, err := d.k.HostAddrs6(); err != nil {
			st.Error = join(st.Error, "list the host's IPv6 addresses: "+err.Error())
		} else {
			d.hostAddrs6 = addrs
		}
	}

	// 2. The mangle, nat and raw chains come first: nothing may come in from a tunnel before its interface exists,
	// nor leave a family's device for an address its peer may not have. Without them no interface is built; the
	// routes are still pinned.
	fixedErr := d.fixedChains(cfg, v6, &ch)
	if fixedErr != nil {
		st.Error = join(st.Error, fixedErr.Error())
	}

	// 3. The interfaces.
	links, err := d.k.Links()
	if err != nil {
		st.Error = join(st.Error, "list the links: "+err.Error())
	}
	byName := map[string]Link{}
	for _, l := range links {
		byName[l.Name] = l
	}
	tunErr := map[string]string{}
	tunCode := map[string]string{} // what each error of tunErr is; deployapi.TunnelCodeError when not said
	up := map[string]bool{}
	want := map[string]bool{}
	for _, t := range sortedTunnels(cfg.Tunnels) {
		name := tunnel.Iface(t.N)
		want[name] = true
		ts := d.tunState(t.ID, now)
		switch {
		case t.Error != "":
			tunErr[t.ID], tunCode[t.ID] = t.Error, t.Code
			d.dropLink(byName, name, &ch)
		case fixedErr != nil:
			tunErr[t.ID] = "not built: the netfilter chains are not in place"
		case err != nil:
			tunErr[t.ID] = "the links cannot be listed"
		case d.hostNets == nil:
			tunErr[t.ID] = "not built: the host's networks cannot be read"
		default:
			if e := d.ensureTunnel(t, byName, ts, now, &ch); e != nil {
				tunErr[t.ID] = e.Error()
			} else {
				up[t.ID] = true
			}
		}
	}
	for _, l := range links {
		if !want[l.Name] && l.WireGuard {
			d.dropLink(byName, l.Name, &ch)
		}
	}

	// 4. Each tunnel's health, and where its routes go.
	reports := map[string]*tunnel.LinkReport{}
	endpoints := map[string]netip.Addr{}
	for _, t := range sortedTunnels(cfg.Tunnels) {
		ts := d.tunState(t.ID, now)
		rep := &tunnel.LinkReport{ID: t.ID, Iface: tunnel.Iface(t.N), AppliedAt: ts.appliedAt.UTC(), SetEndpoint: ts.setEndpoint}
		state := tunnel.StateError
		if e, bad := tunErr[t.ID]; bad {
			rep.Error, rep.Code = e, cmp.Or(tunCode[t.ID], deployapi.TunnelCodeError)
		} else if dev, e := d.k.Device(tunnel.Iface(t.N)); e != nil || len(dev.Peers) != 1 {
			rep.Error, rep.Code = "read the WireGuard device", deployapi.TunnelCodeError
			if e != nil {
				rep.Error += ": " + e.Error()
			}
		} else {
			p := dev.Peers[0]
			if p.Endpoint.IsValid() {
				endpoints[t.ID] = p.Endpoint.Addr()
			}
			state = tunnel.Health(now, ts.appliedAt, p.LastHandshake, cfg.Grace())
			if !p.LastHandshake.IsZero() {
				hs := p.LastHandshake.UTC()
				rep.LatestHandshake = &hs
			}
			rep.RxBytes, rep.TxBytes = p.RxBytes, p.TxBytes
		}
		if state != ts.state {
			d.log.Info("a tunnel changed its state", zap.String("tunnel", t.ID), zap.String("from", ts.state),
				zap.String("to", state))
		}
		switch {
		case state == tunnel.StateDown && ts.downSince == nil:
			at := now.UTC()
			ts.downSince = &at
		case state != tunnel.StateDown:
			ts.downSince = nil
		}
		ts.state = state
		rep.State, rep.DownSince = state, ts.downSince
		reports[t.ID] = rep
		st.Tunnels = append(st.Tunnels, *rep)
	}
	via := map[netip.Prefix]string{}
	// flush are the sources whose connections are forgotten once the plan is in place (conntrack), so none keeps the
	// translation of a way it no longer takes, nor takes late replies of one: a route that moved between its tunnel
	// and the main table, went to another tunnel or to another owner (a worker on the address of one that went), or
	// went.
	flush := map[netip.Prefix]bool{}
	n := map[string]int{}
	for _, t := range cfg.Tunnels {
		n[t.ID] = t.N
	}
	// switching are the ip rules a route's switch between its tunnel and the main table adds and deletes: no repair.
	switching := map[tunnel.RuleSpec]bool{}
	for _, r := range cfg.Routes {
		rep, ok := reports[r.Tunnel]
		if !ok || !r.Source.IsValid() {
			continue
		}
		rs := d.routes[r.Source]
		cur := ""
		if rs != nil {
			cur = rs.via
		}
		next := tunnel.NextVia(r.KillSwitch, rep.State, cur)
		via[r.Source] = next
		if next != cur && cur != "" {
			flush[r.Source] = true
			d.log.Info("a route switched between its tunnel and the direct way", zap.String("source", r.Source.String()),
				zap.String("tunnel", r.Tunnel), zap.String("tunnel_state", rep.State), zap.String("from", cur),
				zap.String("to", next))
			for _, v := range []string{cur, next} {
				switching[routeRule(r, v, n[r.Tunnel])] = true
			}
		}
		if rs != nil && rs.tunnel != "" && rs.tunnel != r.Tunnel {
			flush[r.Source] = true
			d.log.Info("a route went to another tunnel", zap.String("source", r.Source.String()),
				zap.String("from", rs.tunnel), zap.String("to", r.Tunnel))
		}
		if rs != nil && rs.owner != "" && r.Owner != "" && rs.owner != r.Owner {
			flush[r.Source] = true
			d.log.Info("a route's source has another owner", zap.String("source", r.Source.String()))
		}
	}
	for src := range d.routes {
		if _, ok := via[src]; !ok {
			flush[src] = true // its route went
		}
	}

	// 5. The plan: the filter chain, then the tables, then the rules, so that traffic is steered only once its
	// way is ready.
	mainPrivate, err := d.k.MainPrivate()
	if err != nil {
		st.Error = join(st.Error, "list the main table: "+err.Error())
	}
	plan := tunnel.BuildPlan(cfg, tunnel.PlanInput{Via: via, Links: up, MainPrivate: mainPrivate, Endpoints: endpoints})
	filterOK := d.syncChain("filter", plan.Filter, &ch) == nil
	if !filterOK {
		st.Error = join(st.Error, "the filter chain "+tunnel.Chain+" is not in place")
	}
	if e := d.syncRoutes(plan.Routes, &ch); e != nil {
		st.Error = join(st.Error, e.Error())
	}
	if e := d.syncRules(plan.Rules, switching, &ch); e != nil {
		st.Error = join(st.Error, e.Error())
	}
	if len(flush) > 0 {
		srcs := slices.SortedFunc(maps.Keys(flush), func(a, b netip.Prefix) int {
			return cmp.Or(a.Addr().Compare(b.Addr()), a.Bits()-b.Bits())
		})
		if e := d.k.FlushConntrack(srcs); e != nil {
			d.log.Warn("forget the connections of the routes that moved or went", zap.Int("sources", len(srcs)),
				zap.Error(e))
		}
	}

	// 6. The routes as the kernel has them now.
	rules, rerr := d.k.Rules()
	tables, terr := d.k.Routes()
	unreachable := map[int]bool{}
	for _, r := range tables {
		if r.Dev == "" && r.Dst.Bits() == 0 {
			unreachable[r.Table] = true
		}
	}
	routed := map[netip.Prefix]bool{}
	for _, r := range cfg.Routes {
		routed[r.Source] = true
	}
	if rerr != nil {
		st.RulesUnread = true
	} else {
		st.Leftover = leftover(rules, routed)
	}
	for _, r := range cfg.Routes {
		rep := tunnel.RouteReport{Source: r.Source, Tunnel: r.Tunnel, Owner: r.Owner}
		tn, known := n[r.Tunnel]
		switch {
		case !known || !r.Source.IsValid():
			rep.Error = "no such tunnel in the config"
		case rerr != nil || terr != nil:
			rep.Error = "the rules cannot be read"
		default:
			rep.Via, rep.Error = ruleVia(rules, r, tunnel.Table(tn))
			rep.Pinned = r.KillSwitch && rep.Via == tunnel.ViaTunnel && filterOK && unreachable[tunnel.Table(tn)]
			if !filterOK && rep.Error == "" {
				rep.Error = "the filter chain " + tunnel.Chain + " is not in place" // every route has its rules there
			}
		}
		rs := d.routes[r.Source]
		if rs == nil || rs.via != rep.Via {
			rs = &routeState{via: rep.Via, since: now.UTC()}
			d.routes[r.Source] = rs
		}
		rs.tunnel, rs.owner = r.Tunnel, r.Owner
		rep.Since = rs.since
		st.Routes = append(st.Routes, rep)
	}
	for src := range d.routes {
		if _, ok := via[src]; !ok {
			delete(d.routes, src)
		}
	}
	for id := range d.tuns {
		if _, ok := n[id]; !ok {
			delete(d.tuns, id)
		}
	}
	return st
}

// leftover are the sources of the daemon's route rules (the module and worker bands) that routed does not hold:
// rules it could not delete, which still send those sources somewhere.
func leftover(rules []tunnel.RuleSpec, routed map[netip.Prefix]bool) []netip.Prefix {
	var out []netip.Prefix
	for _, x := range rules {
		if (x.Priority == tunnel.PrioModule || x.Priority == tunnel.PrioWorker) && x.Src.IsValid() && !routed[x.Src] &&
			!slices.Contains(out, x.Src) {
			out = append(out, x.Src)
		}
	}
	slices.SortFunc(out, func(a, b netip.Prefix) int { return cmp.Or(a.Addr().Compare(b.Addr()), a.Bits()-b.Bits()) })
	return out
}

// ruleVia is where the kernel's rule for a route sends it: its tunnel's table, the main table or nowhere. It is the
// first rule of the route's source and priority, as the kernel takes them in order; one that names another table is
// an error (bad), and the route goes nowhere it should.
func ruleVia(rules []tunnel.RuleSpec, r tunnel.RouteConfig, table int) (via, bad string) {
	prio := tunnel.PrioModule
	if r.Kind == tunnel.KindWorker {
		prio = tunnel.PrioWorker
	}
	for _, x := range rules {
		if x.Priority != prio || x.Src != r.Source || x.Dst.IsValid() {
			continue
		}
		switch x.Table {
		case table:
			return tunnel.ViaTunnel, ""
		case tunnel.MainTable:
			return tunnel.ViaDirect, ""
		}
		return "", fmt.Sprintf("its ip rule names table %d, not its tunnel's", x.Table)
	}
	return "", ""
}

// routeRule is the ip rule of route r while it goes via (tunnel.ViaTunnel: its tunnel's table n, else the main
// table), as tunnel.BuildPlan makes it.
func routeRule(r tunnel.RouteConfig, via string, n int) tunnel.RuleSpec {
	prio, table := tunnel.PrioModule, tunnel.MainTable
	if r.Kind == tunnel.KindWorker {
		prio = tunnel.PrioWorker
	}
	if via == tunnel.ViaTunnel || r.KillSwitch {
		table = tunnel.Table(n)
	}
	return tunnel.RuleSpec{Priority: prio, Src: r.Source, Table: table}
}

func (d *Daemon) tunState(id string, now time.Time) *tunState {
	ts := d.tuns[id]
	if ts == nil {
		ts = &tunState{appliedAt: now}
		d.tuns[id] = ts
	}
	return ts
}

func sortedTunnels(ts []tunnel.LinkConfig) []tunnel.LinkConfig {
	out := slices.Clone(ts)
	slices.SortFunc(out, func(a, b tunnel.LinkConfig) int { return a.N - b.N })
	return out
}

// refuse returns the config's tunnels with an error on each one the daemon may not build, which the deployer checks
// too but only the daemon sees the host for: an address that is not a private one (tunnel.AddressProblem); one the
// host has or reaches by itself (nets: its addresses, gateways and networks, and the config's exclusions, Docker's
// networks, the module pool and the private resolvers among them), which would take the traffic to a real address;
// one a tunnel numbered before it has (that one keeps it, whatever else is wrong with it); a family's peer that is no
// public address (tunnel.EndpointProblem), or is one of the host's own addresses (own), where a family would aim the
// server's handshakes at a port of the server's own.
func refuse(cfg tunnel.Config, nets []netip.Prefix, own []netip.Addr) []tunnel.LinkConfig {
	out := slices.Clone(cfg.Tunnels)
	order := make([]int, len(out))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(i, j int) int { return out[i].N - out[j].N })
	nets = append(slices.Clone(nets), cfg.Exclude...)
	held := map[netip.Addr]bool{}
	for _, i := range order {
		t := &out[i]
		a := t.Address.Addr()
		dup := held[a]
		held[a] = true
		if t.Error != "" {
			continue
		}
		if t.Error = tunnel.AddressProblem(t.Address); t.Error != "" {
			t.Code = deployapi.TunnelCodeAddressRefused
			continue
		}
		for _, p := range nets {
			if p.Contains(a) {
				t.Error = fmt.Sprintf("its address %s is taken on the host: one of its addresses, gateways, resolvers "+
					"or networks", a)
				break
			}
		}
		if t.Error == "" && dup {
			t.Error = fmt.Sprintf("its address %s is another tunnel's already", a)
		}
		if t.Error != "" {
			t.Code = deployapi.TunnelCodeAddressRefused
			continue
		}
		if ap, err := netip.ParseAddrPort(t.Endpoint); err == nil {
			if t.Error = tunnel.EndpointProblem(t.ID, ap.Addr()); t.Error == "" && tunnel.IsFamily(t.ID) &&
				slices.Contains(own, ap.Addr().Unmap()) {
				t.Error = fmt.Sprintf("the peer's address %s is one of this server's own", ap.Addr())
			}
			if t.Error != "" {
				t.Code = deployapi.TunnelCodeEndpointRefused
			}
		}
	}
	return out
}

// fixedChains puts the mangle, nat and raw chains in place, with their jumps: replies only from a tunnel and only to
// its own address, every connection out of one masqueraded to that address, and nothing of a family's device's own to
// an address its peer may not have (tunnel.EgressGuard). With IPv6 (v6) the guard is in ip6tables' raw table too
// (tunnel.EgressGuard6); without it, no packet of IPv6 can leave, and there is none.
func (d *Daemon) fixedChains(cfg tunnel.Config, v6 bool, ch *changes) error {
	plan := tunnel.BuildPlan(cfg, tunnel.PlanInput{HostAddrs: slices.Concat(d.hostAddrs, d.hostAddrs6)})
	type fixed struct {
		nf          netfilter
		table, hook string
		rules       []string
	}
	all := []fixed{{d.v4(), "mangle", "PREROUTING", plan.Mangle}, {d.v4(), "nat", "POSTROUTING", plan.Nat},
		{d.v4(), "raw", "OUTPUT", plan.Raw}}
	if v6 {
		all = append(all, fixed{d.v6(), "raw", "OUTPUT", plan.Raw6})
	}
	var errs []error
	for _, x := range all {
		if err := d.syncIn(x.nf, x.table, x.rules, ch); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := x.nf.jump(x.table, x.hook, true); err != nil {
			errs = append(errs, fmt.Errorf("the jump from %s%s %s to %s: %w", x.nf.name, x.table, x.hook, tunnel.Chain,
				err))
		}
	}
	return errors.Join(errs...)
}

// ipv6 tells whether the host's network namespace has IPv6, logging once when it has none: then no packet of IPv6
// can leave, and there is no IPv6 guard to keep.
func (d *Daemon) ipv6() bool {
	err := d.k.IPv6()
	if err == nil {
		d.noV6 = ""
		return true
	}
	if err.Error() != d.noV6 {
		d.noV6 = err.Error()
		d.log.Info("the host has no IPv6: the egress guard is IPv4's only", zap.Error(err))
	}
	return false
}

// netfilter is one IP family's tables of the kernel: IPv4's (iptables) or IPv6's (ip6tables).
type netfilter struct {
	name    string // how the log names its tables: "" or "IPv6 "
	chain   func(table string) ([]string, bool, error)
	restore func(table string, rules []string) error
	jump    func(table, hook string, on bool) error
	drop    func(table string) error
}

func (d *Daemon) v4() netfilter {
	return netfilter{"", d.k.Chain, d.k.RestoreChain, d.k.Jump, d.k.DropChain}
}

func (d *Daemon) v6() netfilter {
	return netfilter{"IPv6 ", d.k.Chain6, d.k.RestoreChain6, d.k.Jump6, d.k.DropChain6}
}

// syncChain makes the chain of table hold rules, writing only when it does not.
func (d *Daemon) syncChain(table string, rules []string, ch *changes) error {
	return d.syncIn(d.v4(), table, rules, ch)
}

// syncIn is syncChain in the tables of nf.
func (d *Daemon) syncIn(nf netfilter, table string, rules []string, ch *changes) error {
	got, ok, err := nf.chain(table)
	if err == nil && ok && tunnel.ChainInPlace(got, rules) {
		return nil
	}
	if err := nf.restore(table, rules); err != nil {
		d.log.Error("write a netfilter chain", zap.String("table", nf.name+table), zap.Error(err))
		return fmt.Errorf("write the %s%s chain %s: %w", nf.name, table, tunnel.Chain, err)
	}
	if ok {
		ch.add("the %s%s chain %s", nf.name, table, tunnel.Chain)
	} else {
		ch.add("the %s%s chain %s (it was missing)", nf.name, table, tunnel.Chain)
	}
	return nil
}

// ensureTunnel builds or corrects one tunnel's link and WireGuard device. A link of the name that is not WireGuard
// is never touched.
func (d *Daemon) ensureTunnel(t tunnel.LinkConfig, links map[string]Link, ts *tunState, now time.Time, ch *changes) error {
	name := tunnel.Iface(t.N)
	keys, err := d.keys(t.ID)
	if err != nil {
		return err
	}
	pub, err := tunnel.ParseKey(t.PublicKey)
	if err != nil {
		return fmt.Errorf("the peer's public key: %w", err)
	}
	rebuilt := false
	l, ok := links[name]
	switch {
	case ok && !l.WireGuard:
		return fmt.Errorf("a link named %s exists and is not WireGuard: it is left alone", name)
	case !ok:
		if err := d.k.AddLink(name, t.MTU); err != nil {
			return fmt.Errorf("add the link %s: %w", name, err)
		}
		ch.add("the link %s", name)
		l = Link{Name: name, WireGuard: true, MTU: t.MTU}
		rebuilt = true
	}
	if l.MTU != t.MTU {
		if err := d.k.SetMTU(name, t.MTU); err != nil {
			return fmt.Errorf("set the MTU of %s: %w", name, err)
		}
		ch.add("the MTU of %s", name)
	}
	addr := netip.PrefixFrom(t.Address.Addr(), 32)
	if !slices.Equal(l.Addrs, []netip.Prefix{addr}) {
		if err := d.k.SetAddress(name, addr); err != nil {
			return fmt.Errorf("set the address of %s: %w", name, err)
		}
		ch.add("the address of %s", name)
	}
	dev, err := d.k.Device(name)
	if err != nil {
		return fmt.Errorf("read the WireGuard device %s: %w", name, err)
	}
	s := Setup{PublicKey: pub}
	if dev.PrivateKey != keys.priv {
		s.PrivateKey = &keys.priv
		rebuilt = true
	}
	// A family's device marks what its socket sends, so the raw chain holds it to addresses its peer may have
	// (tunnel.EgressGuard); the hub's has no mark.
	mark := 0
	if tunnel.IsFamily(t.ID) {
		mark = tunnel.FamilyMark
	}
	if dev.FirewallMark != mark {
		s.FirewallMark = &mark
	}
	keepalive := time.Duration(t.Keepalive) * time.Second
	var peer *Peer
	if len(dev.Peers) == 1 && dev.Peers[0].PublicKey == pub {
		peer = &dev.Peers[0]
	}
	if peer == nil {
		s.Peer, s.Replace, s.FullTunnel = true, true, true
		s.PresharedKey, s.Keepalive = &keys.psk, &keepalive
		rebuilt = true
	} else {
		if peer.PresharedKey != keys.psk {
			s.Peer, s.PresharedKey = true, &keys.psk
		}
		if peer.Keepalive != keepalive {
			s.Peer, s.Keepalive = true, &keepalive
		}
		if !slices.Equal(peer.AllowedIPs, []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}) {
			s.Peer, s.FullTunnel = true, true
		}
	}
	// The endpoint is set when the deployer names a new one, or with a new peer; never to undo the kernel's own
	// roaming otherwise, unless a family's peer roamed to an address it may not have (tunnel.EndpointProblem): then
	// the endpoint goes back to the deployer's, or without one the peer is made anew, with none. Either is a repair
	// that puts back what the config says, not a new peer: applied_at and down_since stay, so a peer that keeps
	// reaching the server only from such an address is down once the grace has passed, and its family is told. The
	// repair only cleans up what the device shows: a peer can roam it again with its next packet, and what the device
	// sends meanwhile is held by the egress guard (the mark above), not by this.
	roamed := peer != nil && peer.Endpoint.IsValid() && tunnel.EndpointProblem(t.ID, peer.Endpoint.Addr()) != ""
	if roamed && t.Endpoint == "" {
		s.Peer, s.Replace, s.FullTunnel = true, true, true
		s.PresharedKey, s.Keepalive = &keys.psk, &keepalive
	}
	if t.Endpoint != "" && (t.Endpoint != ts.setEndpoint || s.Replace || roamed) {
		ap, err := netip.ParseAddrPort(t.Endpoint)
		if err != nil || !ap.Addr().Is4() {
			return fmt.Errorf("the endpoint %q is not ip:port", t.Endpoint)
		}
		s.Peer, s.Endpoint = true, &ap
	}
	if s.PrivateKey != nil || s.FirewallMark != nil || s.Peer {
		if err := d.k.Configure(name, s); err != nil {
			return fmt.Errorf("configure the WireGuard device %s: %w", name, err)
		}
		ch.add("the WireGuard device %s", name)
		if s.Endpoint != nil {
			ts.setEndpoint = t.Endpoint
		}
	}
	if !l.Up {
		if err := d.k.SetUp(name); err != nil {
			return fmt.Errorf("bring %s up: %w", name, err)
		}
		ch.add("%s up", name)
	}
	// A build starts the grace again: a new link (also after the host lost it, a reboot), a new private key, a new peer
	// (another one in the config, or none left in the kernel). Nothing else does.
	if rebuilt {
		ts.appliedAt = now
		ts.downSince = nil
	}
	return nil
}

type keyPair struct{ priv, psk wgtypes.Key }

// keys reads a tunnel's keys from its file, the private key clamped. Errors never hold a key.
func (d *Daemon) keys(id string) (keyPair, error) {
	var k tunnel.Keys
	if err := tunnel.ReadJSON(filepath.Join(d.dir, tunnel.KeysDir, id+".json"), &k); err != nil {
		return keyPair{}, errors.New("the tunnel's keys cannot be read")
	}
	priv, err := tunnel.ParseKey(k.PrivateKey)
	if err != nil {
		return keyPair{}, fmt.Errorf("the tunnel's private key: %w", err)
	}
	var out keyPair
	// The kernel keeps a private key clamped and reads it back so. A profile's key that is not clamped (crypto/ecdh's
	// X25519 keys are not, and every WireGuard implementation takes one) is the same key: compared unclamped, every
	// round would take it for a new one and set it again, which ends the peer's session and starts the grace anew, so
	// a tunnel whose peer is away would never be down.
	out.priv = clamp(priv)
	if k.PresharedKey != "" {
		if out.psk, err = tunnel.ParseKey(k.PresharedKey); err != nil {
			return keyPair{}, fmt.Errorf("the tunnel's preshared key: %w", err)
		}
	}
	return out, nil
}

// clamp is a Curve25519 private key in the form X25519 uses it (RFC 7748 §5): the same key, as the kernel keeps it.
func clamp(k wgtypes.Key) wgtypes.Key {
	k[0] &= 248
	k[31] = k[31]&127 | 64
	return k
}

func (d *Daemon) dropLink(links map[string]Link, name string, ch *changes) {
	l, ok := links[name]
	if !ok || !l.WireGuard {
		return
	}
	if err := d.k.DeleteLink(name); err != nil {
		d.log.Error("delete a link", zap.String("link", name), zap.Error(err))
		return
	}
	ch.add("deleted the link %s", name)
}

// syncRoutes makes the tunnels' tables hold exactly want.
func (d *Daemon) syncRoutes(want []tunnel.RouteSpec, ch *changes) error {
	have, err := d.k.Routes()
	if err != nil {
		return fmt.Errorf("list the tunnels' tables: %w", err)
	}
	var errs []error
	got := map[tunnel.RouteSpec]bool{}
	for _, r := range have {
		if s, ok := r.spec(); ok {
			got[s] = true
		}
	}
	for _, r := range want {
		if got[r] {
			continue
		}
		if err := d.k.AddRoute(r); err != nil {
			errs = append(errs, fmt.Errorf("add a route to table %d: %w", r.Table, err))
			continue
		}
		ch.add("a route of table %d", r.Table)
	}
	for _, r := range have {
		if s, ok := r.spec(); ok && slices.Contains(want, s) {
			continue
		}
		if err := d.k.DeleteRoute(r); err != nil {
			errs = append(errs, fmt.Errorf("delete a route of table %d: %w", r.Table, err))
			continue
		}
		ch.add("deleted a route of table %d", r.Table)
	}
	return errors.Join(errs...)
}

// syncRules makes the daemon's ip rules exactly want: the missing ones first, then the extra ones go, so that a
// route that changes its table never loses its rule in between. The rules of switching are those of routes that
// switched between their tunnel and the main table: their changes are no repair.
func (d *Daemon) syncRules(want []tunnel.RuleSpec, switching map[tunnel.RuleSpec]bool, ch *changes) error {
	have, err := d.k.Rules()
	if err != nil {
		return fmt.Errorf("list the ip rules: %w", err)
	}
	note := func(r tunnel.RuleSpec, format string) {
		if switching[r] {
			ch.switched = append(ch.switched, fmt.Sprintf(format, r))
		} else {
			ch.add(format, r)
		}
	}
	var errs []error
	for _, r := range want {
		if slices.Contains(have, r) {
			continue
		}
		if err := d.k.AddRule(r); err != nil {
			errs = append(errs, fmt.Errorf("add the ip rule %s: %w", r, err))
			continue
		}
		note(r, "the ip rule %s")
	}
	for _, r := range have {
		if slices.Contains(want, r) {
			continue
		}
		if err := d.k.DeleteRule(r); err != nil {
			errs = append(errs, fmt.Errorf("delete the ip rule %s: %w", r, err))
			continue
		}
		note(r, "deleted the ip rule %s")
	}
	return errors.Join(errs...)
}

// cleanup removes everything of the daemon's from the host: rules, routes, links and chains.
func (d *Daemon) cleanup(ch *changes) error {
	var errs []error
	if err := d.syncRules(nil, nil, ch); err != nil {
		errs = append(errs, err)
	}
	if err := d.syncRoutes(nil, ch); err != nil {
		errs = append(errs, err)
	}
	links, err := d.k.Links()
	if err != nil {
		errs = append(errs, fmt.Errorf("list the links: %w", err))
	}
	for _, l := range links {
		if !l.WireGuard {
			continue
		}
		if err := d.k.DeleteLink(l.Name); err != nil {
			errs = append(errs, fmt.Errorf("delete the link %s: %w", l.Name, err))
			continue
		}
		ch.add("deleted the link %s", l.Name)
	}
	type fixed struct {
		nf          netfilter
		table, hook string
	}
	all := []fixed{{d.v4(), "mangle", "PREROUTING"}, {d.v4(), "nat", "POSTROUTING"}, {d.v4(), "raw", "OUTPUT"},
		{d.v4(), "filter", ""}}
	if d.ipv6() {
		all = append(all, fixed{d.v6(), "raw", "OUTPUT"})
	}
	for _, x := range all {
		if x.hook != "" {
			if err := x.nf.jump(x.table, x.hook, false); err != nil {
				errs = append(errs, fmt.Errorf("remove the jump from %s%s %s: %w", x.nf.name, x.table, x.hook, err))
				continue
			}
		}
		_, ok, err := x.nf.chain(x.table)
		if err != nil || !ok {
			continue
		}
		if err := x.nf.drop(x.table); err != nil {
			errs = append(errs, fmt.Errorf("remove the %s%s chain %s: %w", x.nf.name, x.table, tunnel.Chain, err))
			continue
		}
		ch.add("removed the %s%s chain %s", x.nf.name, x.table, tunnel.Chain)
	}
	return errors.Join(errs...)
}

// serveChecks starts the exit checks the deployer asked for and drops stale requests.
func (d *Daemon) serveChecks(ctx context.Context) {
	dir := filepath.Join(d.dir, tunnel.ChecksDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	for _, e := range entries {
		nonce, ok := strings.CutSuffix(e.Name(), ".json")
		if base, isResult := strings.CutSuffix(nonce, ".result"); ok && isResult && tunnel.ValidNonce(base) {
			// An answer the deployer never took (it gave up): dropped once it is stale.
			if fi, err := e.Info(); err == nil && d.now().Sub(fi.ModTime()) > checkTTL {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
			continue
		}
		if !ok || !tunnel.ValidNonce(nonce) || names[nonce+".result.json"] {
			continue
		}
		if _, busy := d.checking.Load(nonce); busy {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if fi, err := e.Info(); err == nil && d.now().Sub(fi.ModTime()) > checkTTL {
			_ = os.Remove(path)
			continue
		}
		select {
		case d.checks <- struct{}{}:
		default:
			return // all slots busy: the next second
		}
		d.checking.Store(nonce, true)
		d.wg.Go(func() {
			defer func() {
				<-d.checks
				d.checking.Delete(nonce)
			}()
			res := d.check(ctx, path)
			if err := tunnel.WriteJSON(filepath.Join(dir, nonce+".result.json"), res); err != nil {
				d.log.Error("write a check's result", zap.Error(err))
			}
		})
	}
}

// check runs one exit check request.
func (d *Daemon) check(ctx context.Context, path string) tunnel.Check {
	var req tunnel.CheckRequest
	if err := tunnel.ReadJSON(path, &req); err != nil {
		return tunnel.Check{Error: "the request cannot be read"}
	}
	cfg := d.config()
	for _, t := range cfg.Tunnels {
		if t.ID != req.Tunnel {
			continue
		}
		url := cfg.CheckURL
		if url == "" {
			url = tunnel.DefaultCheckURL
		}
		c := d.k.Check(ctx, tunnel.Iface(t.N), url)
		d.log.Info("an exit check", zap.String("tunnel", t.ID), zap.Bool("ok", c.OK), zap.String("error", c.Error))
		return c
	}
	return tunnel.Check{Error: "no such tunnel in the config"}
}

func join(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}
