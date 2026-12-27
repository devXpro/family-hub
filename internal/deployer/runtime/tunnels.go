package runtime

// The host side of the hub's WireGuard tunnels (docs/SECURITY.md §5, "Tunnels").
//
// The hub sends a flat desired state (PUT /v1/tunnels, internal/deployer/tunnel). The runtime keeps it: the keys in
// 0600 files under data/deployer/tunnel/keys, the rest in data/deployer/tunnels.json (tunnels_store.go). It resolves
// the peers' endpoints, turns every route's source into an address (a module's /24, a worker's /32) and writes the
// tunnel daemon's config. The daemon
// (cmd/fh-tunnel, internal/deployer/tunneld) runs in a container of its own in the host's network namespace with
// NET_ADMIN and NET_RAW only, and keeps the interfaces, tables, rules and chains in place. The runtime starts it,
// keeps it running and reads its status. A module whose route has the kill switch on starts only once the daemon
// reports its route pinned, and one that runs is paused while it is not (tunnels_gate.go).
//
// Without any tunnel none of this runs: no container, no file, the firewall exactly as without tunnels.

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
)

// TunnelCommand is the tunnel daemon in the helpers' image.
const TunnelCommand = "/usr/local/bin/fh-tunnel"

// dirTunnel is the tunnel directory under the stack folder, which the daemon's container mounts.
const dirTunnel = "data/deployer/tunnel"

// RoleTunnel is the role of the tunnel daemon's container.
const RoleTunnel = "tunnel"

// defaultGateTimeout bounds how long a module's start waits for its route's rules.
const defaultGateTimeout = 30 * time.Second

// resolveTimeout bounds one resolution of a peer's hostname.
const resolveTimeout = 5 * time.Second

// resolveWait bounds how long a round waits for the lookups it started, all together: one that takes longer goes on
// in the background and its tunnel keeps the address it had. So a family's dead resolver delays no round, and no
// start, of anyone by more than that.
const resolveWait = time.Second

// Every endpoint is looked up at most once per round interval (Every), whatever the answer, so a name that answers
// something new each time drives no loop. After a lookup that failed or was refused the next waits resolveRetry,
// doubled with each such lookup in a row up to resolveRetryMax, if that is longer.
const (
	resolveRetry    = 5 * time.Second
	resolveRetryMax = time.Minute
)

// TunnelOptions configures the tunnels; every field has a default.
type TunnelOptions struct {
	// Image runs the tunnel daemon (FD_TUNNEL_IMAGE); the helpers' image when empty (FD_FIREWALL_IMAGE or the
	// deployer's own, which carries fh-tunnel).
	Image string
	// Every is the round of the runtime and of the daemon: status, fallback, repairs. tunnel.DefaultEvery when zero;
	// when negative the runtime runs no loop of its own (tests run rounds themselves) and the daemon uses the default.
	Every time.Duration
	// Grace is how long a tunnel without a handshake since it was built counts as applying; tunnel.DefaultGrace
	// when zero.
	Grace time.Duration
	// GateTimeout bounds how long a module's start waits for its route's rules; 30 s when zero.
	GateTimeout time.Duration
	// CheckURL is what the exit check asks; tunnel.DefaultCheckURL when empty.
	CheckURL string
	// Resolve returns a hostname's IPv4 addresses; the system's resolver when nil.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	// Module is the path that exists when the kernel has WireGuard; /sys/module/wireguard when empty (sysfs is the
	// host's in the deployer's container).
	Module string
}

func (o TunnelOptions) withDefaults() TunnelOptions {
	if o.Every == 0 {
		o.Every = tunnel.DefaultEvery
	}
	if o.Grace <= 0 {
		o.Grace = tunnel.DefaultGrace
	}
	if o.GateTimeout <= 0 {
		o.GateTimeout = defaultGateTimeout
	}
	if o.CheckURL == "" {
		o.CheckURL = tunnel.DefaultCheckURL
	}
	if o.Resolve == nil {
		o.Resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
		}
	}
	if o.Module == "" {
		o.Module = "/sys/module/wireguard"
	}
	return o
}

// WorkerLookup finds a worker's fixed address on its module's network (docs/CONTRACT.md, "Workers"). The workers code
// implements it (*Host, workers.go); until it is set (SetWorkerLookup), a route of a worker stays pending.
type WorkerLookup interface {
	WorkerIP(id string) (netip.Addr, bool)
}

// tunnels is the runtime's side of the tunnels.
type tunnels struct {
	r   *Runtime
	h   *Host
	o   TunnelOptions
	log *zap.Logger

	roundMu sync.Mutex  // one round at a time: the loop's, a PUT's, a module start's
	file    *tunnelFile // tunnels.json

	mu      sync.Mutex
	written *tunnel.Config // the last config written, nil before the first
	// routeSeq is, by source, the seq of the config in which the route's spec (routeSpec) last changed; goneSeq the
	// seq of the config that dropped a source's route. A route is in place only in a status of that seq or later.
	routeSeq map[netip.Prefix]uint64
	goneSeq  map[netip.Prefix]uint64
	status   *tunnel.DaemonStatus // the last status read
	// reported is when, on the runtime's clock, a new report of the daemon was last read (a status with another At),
	// or the wait for one began: the runtime's start, the tunnels' (the first state with a tunnel). The daemon's
	// silence is measured from it, not from At: At is the daemon's wall clock, which a host that slept may step by
	// minutes, and a daemon that reported a round ago would look silent all the while.
	reported time.Time
	// changes are, by tunnel id, the last change of each tunnel's spec this process took (tunnelChange): until the
	// daemon reports a config with it, the tunnel is applying, whatever the daemon said of it before.
	changes  map[string]*tunnelChange
	instance string // the token of the daemon container that runs; "" when none does
	resolved map[string]*resolution
	unpinned map[string]time.Time // module id -> since when its kill-switch route is seen unpinned while it runs
	paused   map[string]bool      // modules whose containers the guard paused; nil until its first round
	marks    map[string]routeMark // route key -> its state and since when, for the status
	workers  WorkerLookup
	// pinned are the workers a kill-switch route was applied for: one whose route goes from the state while it runs
	// stays in the blackhole until it is gone (holdWorkers).
	pinned   map[string]bool
	checking map[string]bool // tunnels with an exit check running
	daemon   restarts        // the backoff of the daemon's restarts
	kick     chan struct{}
}

// tunnelChange is the last change of one tunnel's spec (it appeared, or its WireGuard settings or keys changed): the
// digest of the spec, the generation of the state that brought it and when it came, and the seq of the first config
// written for that state (0 until a round wrote one). The daemon's report of that seq or a later one is its first
// word on the tunnel as it is now.
type tunnelChange struct {
	digest string
	gen    int64
	since  time.Time
	seq    uint64
}

// noteChanges takes the tunnels of state s, just kept: a new one or one whose spec changed is applying from now until
// the daemon reports it. The first tunnel after none starts the wait for the daemon's report (reported) too, so the
// daemon's silence counts only from the moment tunnels exist. t.mu is held.
func (t *tunnels) noteChanges(s tunnel.State, hadTunnels bool) {
	now := t.r.now()
	if !hadTunnels && len(s.Tunnels) > 0 {
		t.reported = now
	}
	seen := map[string]bool{}
	for _, tun := range s.Tunnels {
		raw, _ := json.Marshal(tun) // its keys too: a new key is a change; the digest stays in memory
		sum := sha256.Sum256(raw)
		digest := hex.EncodeToString(sum[:])
		seen[tun.ID] = true
		if c := t.changes[tun.ID]; c == nil || c.digest != digest {
			t.changes[tun.ID] = &tunnelChange{digest: digest, gen: s.Generation, since: now}
		}
	}
	for id := range t.changes {
		if !seen[id] {
			delete(t.changes, id)
		}
	}
}

// writtenFor notes seq, the config written for the state of generation gen, as the first config of every change that
// state holds; t.mu is held.
func (t *tunnels) writtenFor(gen int64, seq uint64) {
	for _, c := range t.changes {
		if c.seq == 0 && c.gen <= gen {
			c.seq = seq
		}
	}
}

// reflects tells whether ds, the daemon's status, says something of tunnel id as it is now: a status of the first
// config written after its last change or later, or any once that change is older than a silence may last.
func (t *tunnels) reflects(ds *tunnel.DaemonStatus, id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.changes[id]
	switch {
	case c == nil:
		return true
	case c.seq != 0 && ds.Seq >= c.seq:
		return true
	}
	return t.o.Every > 0 && t.r.now().Sub(c.since) > 4*t.o.Every
}

// resolution is what the runtime knows of one tunnel's endpoint.
type resolution struct {
	endpoint string     // host:port as the hub sent it
	addr     netip.Addr // the last address that resolved and the tunnel may use; invalid while none did
	err      string     // the last failure or refusal
	// refused says that the last answer had addresses, but none the tunnel may use (tunnel.EndpointProblem): with no
	// address before it, the tunnel is in error.
	refused bool
	// busy is closed when the lookup in flight ends; nil while none runs. fails counts the lookups in a row that
	// failed or were refused, and next is when the next lookup may start.
	busy  chan struct{}
	fails int
	next  time.Time
}

// routeMark is a route's state as last shown, and since when.
type routeMark struct {
	state string
	since time.Time
}

func newTunnels(r *Runtime) *tunnels {
	return &tunnels{
		r: r, h: r.h, o: r.h.cfg.Tunnels.withDefaults(), log: r.log.Named("tunnels"),
		file:     &tunnelFile{path: r.h.tunnelsPath()},
		resolved: map[string]*resolution{}, unpinned: map[string]time.Time{}, marks: map[string]routeMark{},
		changes: map[string]*tunnelChange{},
		pinned:  map[string]bool{}, routeSeq: map[netip.Prefix]uint64{}, goneSeq: map[netip.Prefix]uint64{},
		checking: map[string]bool{}, kick: make(chan struct{}, 1), reported: r.now(),
	}
}

// SetWorkerLookup gives the tunnels the workers' addresses (New gives them the Host's).
func (r *Runtime) SetWorkerLookup(l WorkerLookup) {
	r.tun.mu.Lock()
	r.tun.workers = l
	r.tun.mu.Unlock()
	r.tun.poke()
}

// record is tunnels.json: nil when the hub never sent a state. A damaged one is an error, and every caller fails
// closed on it: no module starts, none is revived or unpaused, the status says the tunnels are not available.
func (t *tunnels) record() (*tunnelRecord, error) { return t.file.get() }

// active tells whether the host has or may have tunnels: then the daemon runs and the firewall jumps to
// FAMILY-HUB-TUN.
func active(rec *tunnelRecord) bool {
	return rec != nil && (len(rec.State.Tunnels) > 0 || rec.Active)
}

// tunnelsActive is active for tunnels.json (firewall.go); a damaged file keeps the jump to the tunnels' chain.
func (h *Host) tunnelsActive() bool {
	rec, err := readTunnels(h.tunnelsPath())
	return err != nil || active(rec)
}

// fwTun tells whether the firewall last applied jumps to FAMILY-HUB-TUN.
func (h *Host) fwTun() bool {
	h.fwMu.Lock()
	defer h.fwMu.Unlock()
	return slices.Contains(h.fwArgs, "--tun")
}

func (t *tunnels) dir() string { return t.h.local(dirTunnel) }

// redo writes the config last written again, as it is (its seq too), so the daemon reads a new file and runs a round
// at once: what something else removed of its rules, routes and chains is back within a second, not at its next round.
func (t *tunnels) redo() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.written == nil {
		return
	}
	if err := tunnel.WriteJSON(filepath.Join(t.dir(), tunnel.ConfigFile), *t.written); err != nil {
		t.log.Warn("write the tunnels' config again for the daemon", zap.Error(err))
	}
}

// available tells whether the host can run WireGuard tunnels, and if not, why.
func (t *tunnels) available() (bool, string) {
	if _, err := os.Stat(t.o.Module); err != nil {
		return false, "the kernel has no wireguard module loaded: load it with `modprobe wireguard` (the installer " +
			"loads it at boot; docs/INSTALL.md)"
	}
	return true, ""
}

// poke asks the loop for a round soon.
func (t *tunnels) poke() {
	select {
	case t.kick <- struct{}{}:
	default:
	}
}

// loop runs a round every Every and whenever poked, until ctx ends (supervise.go).
func (t *tunnels) loop(ctx context.Context) {
	if t.o.Every < 0 {
		return
	}
	tick := time.NewTicker(t.o.Every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-t.kick:
		}
		t.round(ctx)
		t.guard(ctx)
		t.statusOf() // the routes' "since" follows each round, not only the hub's reads
	}
}

// boot is Reconcile's step: a round before any module starts, so the persisted state is on its way to the host
// (every start of a module with a route then waits for its own rules). It does nothing without tunnels.
func (t *tunnels) boot(ctx context.Context) {
	rec, err := t.record()
	if err != nil {
		t.log.Error("the tunnels' record cannot be read: no module starts until it can", zap.Error(err))
		return
	}
	if active(rec) {
		t.round(ctx)
	}
}

// round brings the host one step closer to the record: the firewall's jump, the daemon's config, the daemon
// itself, its status, and after a state without tunnels the cleanup. Without a record it does nothing at all.
func (t *tunnels) round(ctx context.Context) {
	t.roundMu.Lock()
	defer t.roundMu.Unlock()
	rec, err := t.record()
	if err != nil {
		t.log.Error("read the tunnels' record", zap.Error(err))
		return
	}
	if !active(rec) {
		return
	}
	if ok, _ := t.available(); !ok && len(rec.State.Tunnels) > 0 {
		return // nothing changes on a host without WireGuard; the status says so
	}
	if !t.h.fwTun() {
		if err := t.r.applyFirewall(ctx, false); err != nil {
			t.log.Error("apply the firewall with the tunnels' chain", zap.Error(err))
			return
		}
	}
	t.resolve(ctx, rec)
	cfg, err := t.compile(ctx, rec)
	if err != nil {
		t.log.Error("compile the tunnels' config", zap.Error(err))
		return
	}
	seq, err := t.write(cfg)
	if err != nil {
		t.log.Error("write the tunnels' config", zap.Error(err))
		return
	}
	t.mu.Lock()
	t.writtenFor(rec.Generation, seq)
	t.mu.Unlock()
	if !rec.Active && len(rec.State.Tunnels) > 0 {
		// Before the daemon starts: from here on the host may hold tunnels until a daemon reports it clean.
		err := t.file.update(func(cur *tunnelRecord, err error) (*tunnelRecord, error) {
			if err != nil || cur == nil || cur.Active {
				return nil, err
			}
			cur.Active = true
			return cur, nil
		})
		if err != nil {
			t.log.Error("record the tunnels as active", zap.Error(err))
			return
		}
		t.mu.Lock()
		t.reported = t.r.now() // the daemon's first report is awaited from here
		t.mu.Unlock()
	}
	if err := t.ensureDaemon(ctx); err != nil {
		t.log.Error("run the tunnel daemon", zap.Error(err))
	}
	st := t.readStatus()
	if st == nil || st.Seq != seq {
		return
	}
	if cfg.Empty() {
		if st.Clean {
			t.finishCleanup(ctx)
		}
		return
	}
	if st.Error == "" && st.Generation > rec.Applied {
		err := t.file.update(func(cur *tunnelRecord, err error) (*tunnelRecord, error) {
			if err != nil || cur == nil || st.Generation <= cur.Applied {
				return nil, err
			}
			cur.Applied = st.Generation
			return cur, nil
		})
		if err != nil {
			t.log.Error("record the applied generation", zap.Error(err))
		}
	}
}

// finishCleanup runs once the daemon reported the host clean after a state without tunnels: the firewall loses its
// jump and the chain, the daemon's container and the tunnel directory go, and the record keeps only the generation.
// A state with tunnels that came meanwhile cancels it.
func (t *tunnels) finishCleanup(ctx context.Context) {
	cleared := false
	err := t.file.update(func(cur *tunnelRecord, err error) (*tunnelRecord, error) {
		if err != nil || cur == nil || len(cur.State.Tunnels) > 0 {
			return nil, err
		}
		cur.Active, cur.Applied, cleared = false, cur.Generation, true
		return cur, nil
	})
	if err != nil || !cleared {
		if err != nil {
			t.log.Error("record the tunnels as cleaned up", zap.Error(err))
		}
		return
	}
	if err := t.r.applyFirewall(ctx, false); err != nil {
		t.log.Error("apply the firewall without the tunnels' chain", zap.Error(err))
	}
	if err := t.h.removeContainer(ctx, t.daemonName()); err != nil {
		t.log.Error("remove the tunnel daemon", zap.Error(err))
	}
	if err := os.RemoveAll(t.dir()); err != nil {
		t.log.Error("remove the tunnel directory", zap.Error(err))
	}
	t.mu.Lock()
	t.written, t.status, t.instance = nil, nil, ""
	t.resolved = map[string]*resolution{}
	t.routeSeq, t.goneSeq = map[netip.Prefix]uint64{}, map[netip.Prefix]uint64{}
	t.mu.Unlock()
	t.log.Info("no tunnels any more: their interfaces, rules, routes and chains are gone")
}

// resolve resolves the endpoints that need it: a new or changed one, and every round one whose tunnel is neither up
// nor applying (a dynamic home address may have changed), but not before its retry after a failed lookup. The lookups
// run in the background, one per endpoint at a time, and the round waits for those it started at most resolveWait.
// An address stays until another resolves. Every answer is checked again: a family's peer must be a public address
// (tunnel.EndpointProblem), so a name that gives only private, loopback, link-local, shared or metadata addresses is
// refused, and the address before it stays.
func (t *tunnels) resolve(ctx context.Context, rec *tunnelRecord) {
	t.mu.Lock()
	st := t.status
	t.mu.Unlock()
	states := map[string]string{}
	if st != nil {
		for _, r := range st.Tunnels {
			states[r.ID] = r.State
		}
	}
	keep := map[string]bool{}
	var started []chan struct{}
	now := t.r.now()
	for _, tun := range rec.State.Tunnels {
		keep[tun.ID] = true
		ep, err := tunnel.ParseEndpoint(tun.WireGuard.Peer.Endpoint)
		if err != nil {
			continue // Validate refused it already
		}
		t.mu.Lock()
		res := t.resolved[tun.ID]
		if res == nil || res.endpoint != tun.WireGuard.Peer.Endpoint {
			res = &resolution{endpoint: tun.WireGuard.Peer.Endpoint}
			t.resolved[tun.ID] = res
		}
		state := states[tun.ID]
		switch {
		case ep.Host == "":
			if p := tunnel.EndpointProblem(tun.ID, ep.Addr); p != "" {
				res.addr, res.err, res.refused = netip.Addr{}, p, true
			} else {
				res.addr, res.err, res.refused = ep.Addr, "", false
			}
		case res.addr.IsValid() && state == tunnel.StateUp:
			// Up at the address it has: a lookup that failed or was refused meanwhile no longer says anything of the
			// tunnel, and its error goes. Down again, the name is looked up again and says so anew.
			res.err, res.refused, res.fails = "", false, 0
		case res.addr.IsValid() && (state == tunnel.StateApplying || state == ""):
		case res.busy != nil || now.Before(res.next):
		default:
			done := make(chan struct{})
			res.busy, res.next = done, now.Add(t.lookupEvery()) // at most one a round interval, whatever it answers
			started = append(started, done)
			go t.lookup(context.WithoutCancel(ctx), tun.ID, ep.Host, res, done)
		}
		t.mu.Unlock()
	}
	wait := time.NewTimer(resolveWait)
	defer wait.Stop()
waiting:
	for _, done := range started {
		select {
		case <-done:
		case <-wait.C:
			break waiting
		case <-ctx.Done():
			break waiting
		}
	}
	t.mu.Lock()
	for id := range t.resolved {
		if !keep[id] {
			delete(t.resolved, id)
		}
	}
	t.mu.Unlock()
}

// lookupEvery is the least time between two lookups of one endpoint: the round interval.
func (t *tunnels) lookupEvery() time.Duration {
	if t.o.Every > 0 {
		return t.o.Every
	}
	return tunnel.DefaultEvery
}

// lookup resolves host, tunnel id's endpoint, into res, and closes done. The first address an endpoint gets asks for
// another round, since the round that started the lookup may not have waited for it and the tunnel cannot be built
// without one; a later change waits for the next round, so no answer drives the loop.
func (t *tunnels) lookup(ctx context.Context, id, host string, res *resolution, done chan struct{}) {
	defer close(done)
	rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	addrs, err := t.o.Resolve(rctx, host)
	cancel()
	var v4 []netip.Addr
	refused := ""
	for _, a := range addrs {
		if a = a.Unmap(); !a.Is4() || a.IsUnspecified() || a.IsLoopback() || a.IsMulticast() {
			continue
		}
		if p := tunnel.EndpointProblem(id, a); p != "" {
			refused = cmp.Or(refused, p)
			continue
		}
		v4 = append(v4, a)
	}
	t.mu.Lock()
	before := *res
	switch {
	case err != nil || (len(v4) == 0 && refused == ""):
		msg := "no IPv4 address"
		if err != nil {
			msg = err.Error()
		}
		res.err, res.refused = "cannot resolve "+host+": "+cutText(msg), false
	case len(v4) == 0:
		res.err, res.refused = host+" gives no address this tunnel may use: "+refused, true
	case slices.Contains(v4, res.addr):
		res.err, res.refused = "", false
	default:
		if res.addr.IsValid() {
			t.log.Info("a peer's address changed", zap.String("tunnel", id), zap.String("host", host),
				zap.String("from", res.addr.String()), zap.String("to", v4[0].String()))
		}
		res.addr, res.err, res.refused = v4[0], "", false
	}
	if res.err != "" { // failed or refused
		res.fails++
		if retry := t.r.now().Add(min(resolveRetry<<min(res.fails-1, 10), resolveRetryMax)); retry.After(res.next) {
			res.next = retry
		}
	} else {
		res.fails = 0
	}
	res.busy = nil
	first := !before.addr.IsValid() && res.addr.IsValid()
	t.mu.Unlock()
	if first {
		t.poke()
	}
}

// compile turns the record into the daemon's config: the endpoints as resolved, the routes whose source has an
// address now, and the exclusions.
func (t *tunnels) compile(ctx context.Context, rec *tunnelRecord) (tunnel.Config, error) {
	cfg := tunnel.Config{
		Version: tunnel.FileVersion, Generation: rec.Generation, Pool: t.h.cfg.SubnetPool, CheckURL: t.o.CheckURL,
		GraceMS: t.o.Grace.Milliseconds(),
	}
	if t.o.Every > 0 {
		cfg.EveryMS = t.o.Every.Milliseconds()
	}
	if len(rec.State.Tunnels) == 0 && !t.mayHold(rec) {
		return cfg, nil // the cleanup
	}
	subnets, err := t.h.store.Subnets()
	if err != nil {
		return cfg, err
	}
	nets, err := t.h.docker.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return cfg, fmt.Errorf("list networks: %w", err)
	}
	type named struct {
		name string
		p    netip.Prefix
	}
	var docker []named
	cfg.Exclude = []netip.Prefix{t.h.cfg.SubnetPool}
	for _, n := range nets.Items {
		for _, c := range n.IPAM.Config {
			if c.Subnet.IsValid() && c.Subnet.Addr().Is4() {
				docker = append(docker, named{n.Name, c.Subnet.Masked()})
				cfg.Exclude = append(cfg.Exclude, c.Subnet.Masked())
			}
		}
	}
	dns := t.h.selfInfo().DNS
	for _, d := range dns {
		if p := netip.PrefixFrom(d, 32); tunnel.IsPrivate(p) {
			cfg.Exclude = append(cfg.Exclude, p)
		}
	}
	// Docker lists its networks in no fixed order: sorted, the same networks make the same config.
	slices.SortFunc(cfg.Exclude, comparePrefix)
	cfg.Exclude = slices.Compact(cfg.Exclude)
	slices.SortFunc(docker, func(a, b named) int { return cmp.Compare(a.name, b.name) })
	cfg.ExcludeFrom = t.hubAddrs(ctx)

	ids := make([]tunnel.Tunnel, len(rec.State.Tunnels))
	copy(ids, rec.State.Tunnels)
	slices.SortFunc(ids, func(a, b tunnel.Tunnel) int { return cmp.Compare(rec.N[a.ID], rec.N[b.ID]) })
	// A tunnel whose address the host may not take is in error, alone (the daemon checks the host's own networks
	// too): the address must be a private one and none the host or its containers use, and the tunnel numbered first
	// keeps an address two tunnels name.
	held := map[netip.Addr]bool{}
	for _, tun := range ids {
		w := tun.WireGuard
		addr, _ := tunnel.ParseAddress(w.Address)
		a := addr.Addr()
		tc := tunnel.LinkConfig{ID: tun.ID, N: rec.N[tun.ID], Address: addr, MTU: cmp.Or(w.MTU, tunnel.DefaultMTU),
			PublicKey: w.Peer.PublicKey, Keepalive: cmp.Or(w.Peer.Keepalive, tunnel.DefaultKeepalive)}
		tc.Error = tunnel.AddressProblem(addr)
		switch {
		case tc.Error != "":
		case t.h.inPool(netip.PrefixFrom(a, 32)):
			tc.Error = fmt.Sprintf("its address %s lies in the module pool %s", a, t.h.cfg.SubnetPool)
		case slices.Contains(dns, a):
			tc.Error = fmt.Sprintf("its address %s is a resolver of the host's", a)
		case held[a]:
			tc.Error = fmt.Sprintf("its address %s is another tunnel's already", a)
		}
		held[a] = true
		for _, d := range docker {
			if tc.Error == "" && d.p.Contains(a) {
				tc.Error = fmt.Sprintf("its address %s lies in the Docker network %s (%s)", a, d.name, d.p)
			}
		}
		if tc.Error != "" {
			tc.Code = deployapi.TunnelCodeAddressRefused
		}
		t.mu.Lock()
		if res := t.resolved[tun.ID]; res != nil && res.addr.IsValid() {
			ep, _ := tunnel.ParseEndpoint(w.Peer.Endpoint)
			tc.Endpoint = netip.AddrPortFrom(res.addr, ep.Port).String()
		} else if res != nil && res.refused && tc.Error == "" {
			// a family's peer that is no public address, and none before it
			tc.Error, tc.Code = res.err, deployapi.TunnelCodeEndpointRefused
		}
		t.mu.Unlock()
		cfg.Tunnels = append(cfg.Tunnels, tc)
	}
	routed := map[string]bool{} // the workers with a route of the state
	for i, r := range rec.State.Routes {
		via := r.Tunnel
		if rec.State.RouteProblem(i) != "" {
			if !r.KillSwitch || !rec.State.MissingTunnel(i) {
				continue
			}
			via = tunnel.Blackhole // its tunnel is gone from the state: the kill switch holds it with no way out
		}
		src, ok := t.source(r.Source, subnets)
		if !ok {
			continue
		}
		cfg.Routes = append(cfg.Routes, tunnel.RouteConfig{Source: src, Kind: r.Source.Kind(), Tunnel: via,
			KillSwitch: r.KillSwitch, LAN: r.LAN && via != tunnel.Blackhole, Owner: r.Source.Worker + r.Source.Module})
		if r.Source.Kind() == tunnel.KindWorker {
			routed[r.Source.Worker] = true
			if r.KillSwitch {
				t.mu.Lock()
				t.pinned[r.Source.Worker] = true
				t.mu.Unlock()
			}
		}
	}
	cfg.Routes = append(cfg.Routes, t.holdWorkers(routed)...)
	if slices.ContainsFunc(cfg.Routes, func(r tunnel.RouteConfig) bool { return r.Tunnel == tunnel.Blackhole }) {
		cfg.Tunnels = append(cfg.Tunnels, tunnel.LinkConfig{ID: tunnel.Blackhole, N: tunnel.BlackholeN,
			Error: "the deployer's blackhole: kill-switch routes whose tunnel is gone", Code: deployapi.TunnelCodeError})
	}
	return cfg, nil
}

// holdWorkers are the blackhole's routes of the pinned workers that run without a route in the state (routed): a
// worker started with a kill-switch route keeps it for its life (the hub releases it before the route could move),
// so one whose route went with its tunnel reaches nothing until it is gone. A pinned worker that is gone is forgotten.
func (t *tunnels) holdWorkers(routed map[string]bool) []tunnel.RouteConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []tunnel.RouteConfig
	for _, id := range slices.Sorted(maps.Keys(t.pinned)) {
		a, ok := netip.Addr{}, false
		if t.workers != nil {
			a, ok = t.workers.WorkerIP(id)
		}
		switch {
		case !ok || !a.Is4():
			delete(t.pinned, id)
		case !routed[id]:
			out = append(out, tunnel.RouteConfig{Source: netip.PrefixFrom(a, 32), Kind: tunnel.KindWorker,
				Tunnel: tunnel.Blackhole, KillSwitch: true, Owner: id})
		}
	}
	return out
}

// mayHold tells whether a state without tunnels still holds something in the blackhole: a kill-switch route whose
// tunnel is gone, or a pinned worker that runs.
func (t *tunnels) mayHold(rec *tunnelRecord) bool {
	for i, r := range rec.State.Routes {
		if r.KillSwitch && rec.State.MissingTunnel(i) {
			return true
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for id := range t.pinned {
		if t.workers != nil {
			if _, ok := t.workers.WorkerIP(id); ok {
				return true
			}
		}
	}
	return false
}

// source is the address of a route's source now: a module's /24 once its network exists, a worker's /32 once the
// workers know it.
func (t *tunnels) source(s tunnel.Source, subnets map[string]netip.Prefix) (netip.Prefix, bool) {
	switch s.Kind() {
	case tunnel.KindModule:
		p, ok := subnets[NetworkName(s.Module)]
		return p, ok && t.h.inPool(p)
	case tunnel.KindWorker:
		t.mu.Lock()
		l := t.workers
		t.mu.Unlock()
		if l == nil {
			return netip.Prefix{}, false
		}
		a, ok := l.WorkerIP(s.Worker)
		p := netip.PrefixFrom(a, 32)
		return p, ok && a.Is4() && t.h.inPool(p)
	}
	return netip.Prefix{}, false
}

// hubAddrs are the hub's own addresses on the module networks: its traffic from them never enters a tunnel, even
// if the hub lost its own default route.
func (t *tunnels) hubAddrs(ctx context.Context) []netip.Addr {
	if t.h.cfg.Hub == "" {
		return nil
	}
	res, err := t.h.docker.ContainerInspect(ctx, t.h.cfg.Hub, client.ContainerInspectOptions{})
	if err != nil || res.Container.NetworkSettings == nil {
		return nil
	}
	var out []netip.Addr
	for name, ep := range res.Container.NetworkSettings.Networks {
		if ep != nil && strings.HasPrefix(name, "fh-mod-") && ep.IPAddress.Is4() && t.h.inPool(netip.PrefixFrom(ep.IPAddress, 32)) {
			out = append(out, ep.IPAddress)
		}
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return out
}

// write writes cfg as the daemon's config when it differs from the last one written, under the next seq, and
// returns the seq of the config in place.
func (t *tunnels) write(cfg tunnel.Config) (uint64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.written == nil {
		var last tunnel.Config
		if err := tunnel.ReadJSON(filepath.Join(t.dir(), tunnel.ConfigFile), &last); err == nil {
			t.written = &last // a deployer before this one wrote it: go on from its seq
		}
	}
	if t.written != nil {
		cfg.Seq = t.written.Seq
		if reflect.DeepEqual(normalized(cfg), normalized(*t.written)) {
			return t.written.Seq, nil
		}
		cfg.Seq = t.written.Seq + 1
	} else {
		cfg.Seq = 1
	}
	if err := tunnel.WriteJSON(filepath.Join(t.dir(), tunnel.ConfigFile), cfg); err != nil {
		return 0, err
	}
	t.noteSpecs(t.written, &cfg)
	t.written = &cfg
	return cfg.Seq, nil
}

// routeSpec is what a route's rules depend on: the route as configured, and its tunnel's number, address and whether
// it can be built. A change of it is a change of the route (routeSeq); the tunnel's peer (its endpoint and keys) and
// the config's other parts are not.
type routeSpec struct {
	route  tunnel.RouteConfig
	n      int
	addr   netip.Prefix
	broken bool
}

// routeSpecs are the routes of config c by source.
func routeSpecs(c *tunnel.Config) map[netip.Prefix]routeSpec {
	out := map[netip.Prefix]routeSpec{}
	if c == nil {
		return out
	}
	links := map[string]tunnel.LinkConfig{}
	for _, l := range c.Tunnels {
		links[l.ID] = l
	}
	for _, r := range c.Routes {
		l := links[r.Tunnel]
		out[r.Source] = routeSpec{route: r, n: l.N, addr: l.Address, broken: l.Error != ""}
	}
	return out
}

// noteSpecs records the seqs of config c, written after prev, in routeSeq and goneSeq; t.mu is held.
func (t *tunnels) noteSpecs(prev, c *tunnel.Config) {
	before, now := routeSpecs(prev), routeSpecs(c)
	for src, spec := range now {
		if old, ok := before[src]; !ok || old != spec || t.routeSeq[src] == 0 {
			t.routeSeq[src] = c.Seq
		}
		delete(t.goneSeq, src)
	}
	for src := range before {
		if _, ok := now[src]; !ok {
			t.goneSeq[src] = c.Seq
			delete(t.routeSeq, src)
		}
	}
}

// seqOf is the seq a status must reflect for what it says of source src to count: of the config in which src's route
// last changed (or went), the last config's when this process has not seen it change; t.mu is held.
func (t *tunnels) seqOf(src netip.Prefix) uint64 {
	if s, ok := t.routeSeq[src]; ok {
		return s
	}
	if s, ok := t.goneSeq[src]; ok {
		return s
	}
	if t.written != nil {
		return t.written.Seq
	}
	return 0
}

// normalized is a config as it compares: JSON round trips turn empty lists into nil.
func normalized(c tunnel.Config) tunnel.Config {
	if len(c.Tunnels) == 0 {
		c.Tunnels = nil
	}
	if len(c.Routes) == 0 {
		c.Routes = nil
	}
	if len(c.Exclude) == 0 {
		c.Exclude = nil
	}
	if len(c.ExcludeFrom) == 0 {
		c.ExcludeFrom = nil
	}
	return c
}

// readStatus reads the daemon's status; nil when there is none of the daemon that runs.
func (t *tunnels) readStatus() *tunnel.DaemonStatus {
	var st tunnel.DaemonStatus
	err := tunnel.ReadJSON(filepath.Join(t.dir(), tunnel.StatusFile), &st)
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case err != nil && !tunnel.IsNotExist(err):
		t.log.Warn("read the tunnel daemon's status", zap.Error(err))
		return nil
	case err != nil:
		return nil
	case t.instance == "" || st.Instance != t.instance:
		return nil // an older container's, or one from before a reboot: it says nothing about the host now
	}
	if t.status == nil || !t.status.At.Equal(st.At) {
		t.reported = t.r.now()
	}
	t.status = &st
	return &st
}

// current is the last status read of the daemon that runs; nil when none.
func (t *tunnels) current() *tunnel.DaemonStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status == nil || t.instance == "" || t.status.Instance != t.instance {
		return nil
	}
	return t.status
}

// silence is how long the daemon that runs has said nothing new, on the runtime's clock (reported).
func (t *tunnels) silence() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.r.now().Sub(t.reported)
}

func (t *tunnels) daemonName() string { return "fh-tunnel-" + t.h.stackID() }

// daemonBox is the tunnel daemon's container: the host's network namespace, NET_ADMIN and NET_RAW, a read-only root
// with tmpfs /run and /tmp, no new privileges, Docker's default seccomp and AppArmor, small limits, no restart policy
// (the runtime supervises it) and one mount, the tunnel directory. No Docker socket, no stack folder.
func daemonBox(name, image, stack, dir, instance string) client.ContainerCreateOptions {
	pids := int64(128)
	return client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image:      image,
			User:       "0:0",
			Entrypoint: []string{TunnelCommand},
			Cmd:        []string{"run", "--dir", tunnel.DaemonDir, "--instance", instance},
			Labels:     map[string]string{LabelStack: stack, LabelRole: RoleTunnel},
		},
		HostConfig: &container.HostConfig{
			NetworkMode:    network.NetworkHost,
			RestartPolicy:  container.RestartPolicy{Name: container.RestartPolicyDisabled},
			ReadonlyRootfs: true,
			Tmpfs:          map[string]string{"/run": "rw,noexec,nosuid,size=1m", mountTmp: "rw,noexec,nosuid,size=16m"},
			CapDrop:        []string{"ALL"},
			CapAdd:         []string{"NET_ADMIN", "NET_RAW"},
			SecurityOpt:    []string{"no-new-privileges:true"},
			Mounts:         []mount.Mount{bind(dir, tunnel.DaemonDir, false)},
			Resources:      container.Resources{Memory: 128 << 20, MemorySwap: 128 << 20, NanoCPUs: 5e8, PidsLimit: &pids},
			LogConfig:      container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "5m", "max-file": "2"}},
		},
	}
}

// instanceOf is the instance token in a daemon container's command.
func instanceOf(cmd []string) string {
	for i := 0; i+1 < len(cmd); i++ {
		if cmd[i] == "--instance" {
			return cmd[i+1]
		}
	}
	return ""
}

// ensureDaemon keeps the daemon's container running from the helpers' image: made when missing, made again from a
// new image, started again after it stopped (with the supervisor's backoff). A paused one is left as it is. While no
// daemon runs, no status counts: a kill-switch route is pinned only while a daemon says so.
func (t *tunnels) ensureDaemon(ctx context.Context) error {
	image := t.o.Image
	if image == "" {
		image = t.h.helperImage(ctx)
	}
	if image == "" {
		t.setInstance("")
		return errors.New("no image for the tunnel daemon")
	}
	name := t.daemonName()
	res, err := t.h.docker.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	switch {
	case cerrdefs.IsNotFound(err):
		t.setInstance("")
		return t.createDaemon(ctx, name, image)
	case err != nil:
		return fmt.Errorf("inspect %s: %w", name, err)
	}
	c := res.Container
	if c.Config == nil || c.Config.Labels[LabelStack] != t.h.stackID() || c.Config.Labels[LabelRole] != RoleTunnel {
		t.setInstance("")
		return fmt.Errorf("a container named %s exists but is not this stack's tunnel daemon", name)
	}
	if c.Config.Image != image {
		t.log.Info("the tunnel daemon's image changed: its container is made again")
		t.setInstance("")
		if err := t.h.removeContainer(ctx, c.ID); err != nil {
			return err
		}
		return t.createDaemon(ctx, name, image)
	}
	if c.State != nil && (c.State.Running || c.State.Paused) {
		t.setInstance(instanceOf(c.Config.Cmd))
		return nil
	}
	t.setInstance("")
	now := t.r.now()
	t.mu.Lock()
	if now.Before(t.daemon.next) {
		t.mu.Unlock()
		return nil
	}
	delay := min(time.Second<<min(t.daemon.count, 9), backoffMax)
	t.daemon.count++
	t.daemon.next = now.Add(delay)
	t.mu.Unlock()
	if err := t.dropStatus(); err != nil {
		return err
	}
	if _, err := t.h.docker.ContainerStart(ctx, c.ID, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start %s: %w", name, err)
	}
	t.setInstance(instanceOf(c.Config.Cmd))
	t.log.Warn("started the tunnel daemon again")
	return nil
}

// dropStatus moves the status aside before a daemon process starts. A container started again keeps its instance
// token, and its last status may be from before a reboot, when the host still had the rules it names: only what the
// new process writes may count. The new process reads the old one for its timers (tunnel.StatusPrevFile).
func (t *tunnels) dropStatus() error {
	err := os.Rename(filepath.Join(t.dir(), tunnel.StatusFile), filepath.Join(t.dir(), tunnel.StatusPrevFile))
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("move the tunnel daemon's last status aside: %w", err)
	}
	t.mu.Lock()
	t.status = nil
	t.mu.Unlock()
	return nil
}

func (t *tunnels) setInstance(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.instance != s {
		t.instance, t.status = s, nil
	}
}

func (t *tunnels) createDaemon(ctx context.Context, name, image string) error {
	if err := ensureDir(t.dir(), rootUser); err != nil {
		return err
	}
	if err := t.dropStatus(); err != nil {
		return err
	}
	instance := strings.ToLower(rand.Text())[:16]
	box := daemonBox(name, image, t.h.stackID(), t.h.hostPath(dirTunnel), instance)
	if err := t.h.run(ctx, box); err != nil {
		_ = t.h.removeContainer(context.WithoutCancel(ctx), name)
		return err
	}
	t.setInstance(instance)
	t.mu.Lock()
	t.daemon = restarts{}
	t.mu.Unlock()
	t.log.Info("started the tunnel daemon", zap.String("container", name))
	return nil
}

// stop stops the daemon's container when the deployer stops: the host keeps its tunnels as they are, and the
// modules are stopped already. The next start starts it again.
func (t *tunnels) stop() {
	if rec, err := t.record(); t.h.stackID() == "" || (err == nil && !active(rec)) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := t.h.stopContainer(ctx, t.daemonName()); err != nil {
		t.log.Warn("stop the tunnel daemon", zap.Error(err))
	}
}

// keysDir is where the tunnels' keys are, as this process sees it.
func (t *tunnels) keysDir() string { return filepath.Join(t.dir(), tunnel.KeysDir) }

func cutText(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}
