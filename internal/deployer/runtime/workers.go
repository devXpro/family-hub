package runtime

// Workers (docs/SECURITY.md, "Workers"): a module's throw-away containers, one per person, started on demand from
// the module's current image. A worker gets the module profile without anything of the module's: no /run/secrets, no
// HUB_KEK_FILE, no /data, no /run/hub, no database network. It runs on the module's bridge with a fixed address in
// the upper half of the module's /24, and the firewall (FAMILY-HUB-WRK) lets it reach only the module's main process
// on http.port inside that /24, besides DNS and the internet as for the module (or its tunnel route, WorkerEgress).
//
// The deployer keeps a record of the workers it started (workerSet). The supervisor removes every worker container
// that is not in it (a leftover of an earlier run or of a crash), whose module does not run or runs another version,
// or that has ended; a worker is never restarted.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The role and the labels of a worker container, besides the stack's, the module's and the commit's.
const (
	RoleWorker    = "worker"
	LabelWorker   = "family-hub.worker"    // the worker's kind, a key of the manifest's workers
	LabelWorkerID = "family-hub.worker-id" // w-<16 hex>
	LabelAccount  = "family-hub.account"   // the hash of the family's account id (16 hex), never the id itself
)

// Graces of a worker's stop. When the deployer stops a module (or itself), its workers go first with
// WorkerStopGrace, while the main process still runs and can take what it needs from them. A worker the hub removes
// has had its release already: it gets workerDeleteGrace.
const (
	WorkerStopGrace   = 10 * time.Second
	workerDeleteGrace = 5 * time.Second
)

// The hosts of a module's /24 that hold its workers' fixed addresses: .128 to .254.
const (
	workerFirstHost = 128
	workerLastHost  = 254
)

var (
	reWorkerID    = regexp.MustCompile(`^w-[0-9a-f]{16}$`)
	reAccountHash = regexp.MustCompile(`^[0-9a-f]{16}$`)
	reWorkerToken = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`) // 32 bytes in base64url without padding
	reTunnelID    = regexp.MustCompile(`^(hub|f-[0-9a-f]{16})$`)
)

// WorkerName is a worker's container, fh-mod-<module>.<worker id>. Neither module ids nor process names hold ".", and
// the database's is <module>.db, so a worker's name is never another container's.
func WorkerName(module, id string) string { return "fh-mod-" + module + "." + id }

// WorkerNet is a new worker's place on its module's network: what the tunnel code routes.
type WorkerNet struct {
	ID     string
	Module string
	IP     netip.Addr
	Subnet netip.Prefix
	// Route is the route the hub sent with the worker (the tunnel state's format); nil: direct, unless the tunnel
	// state names the worker itself.
	Route *deployapi.WorkerRoute
}

// WorkerEgress is the tunnel code's part in a worker's life. Prepare runs once the worker's address is allocated and
// the firewall's rules for it are in place, and before its container is created: the route of its /32 holds from its
// first packet, and an error keeps the worker from starting. Release runs once its container is gone. Neither may take
// the Runtime's locks (CreateWorker holds the module's); WorkerLookup gives the address of a worker that runs. The
// runtime's own tunnels are one (tunnelEgress).
type WorkerEgress interface {
	Prepare(ctx context.Context, w WorkerNet) error
	Release(ctx context.Context, id string) error
}

// *Host is the tunnel code's WorkerLookup (tunnels.go): the tunnel code routes a worker's /32 by its address when the
// tunnel state changes while the worker runs.
var _ WorkerLookup = (*Host)(nil)

// SetWorkerEgress makes e the tunnel code's part in the workers' lives; nil is the runtime's own tunnels
// (tunnels_workers.go), which New sets. Call it before the first worker starts.
func (r *Runtime) SetWorkerEgress(e WorkerEgress) {
	if e == nil {
		e = tunnelEgress{t: r.tun}
	}
	r.egress = e
}

// workerEntry is one worker the deployer started or is starting.
type workerEntry struct {
	id, module, kind, account, commit string
	ip                                netip.Addr
	subnet                            netip.Prefix
	port                              int // the module's http.port
	started                           time.Time
	ready                             bool // its container has started; until then only its create touches it
	cancelled                         bool // deleted before it was ready: its create undoes it and drops the record
}

// workerSet is the record of the workers this deployer started: every other worker container is a leftover.
type workerSet struct {
	mu    sync.Mutex
	byID  map[string]*workerEntry
	dirty bool // a worker went without the firewall applied again: the supervisor's next round does it
}

// reserve records a new worker of spec with the lowest free address of .128-.254 of subnet that no endpoint of the
// network (used) and no other worker holds. It refuses an id it has and a kind at its manifest's max.
func (s *workerSet) reserve(req deployapi.WorkerRequest, spec jobs.Spec, ceiling int, subnet netip.Prefix,
	used map[netip.Addr]bool) (workerEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID == nil {
		s.byID = map[string]*workerEntry{}
	}
	if _, ok := s.byID[req.ID]; ok {
		return workerEntry{}, fmt.Errorf("%w: worker %s exists", core.ErrConflict, req.ID)
	}
	kind := 0
	for _, e := range s.byID {
		if e.module == spec.ID {
			used[e.ip] = true
			if e.kind == req.Worker {
				kind++
			}
		}
	}
	if kind >= ceiling {
		return workerEntry{}, fmt.Errorf("%w: %d workers %s of module %s run, its manifest's max", core.ErrConflict, kind,
			req.Worker, spec.ID)
	}
	ip, ok := freeWorkerIP(subnet, used)
	if !ok {
		return workerEntry{}, fmt.Errorf("%w: module %s has no free worker address in %s", core.ErrConflict, spec.ID,
			subnet)
	}
	e := &workerEntry{id: req.ID, module: spec.ID, kind: req.Worker, account: req.Account, commit: spec.Commit,
		ip: ip, subnet: subnet, port: spec.Manifest.HTTP.Port}
	s.byID[e.id] = e
	return *e, nil
}

// freeWorkerIP is the lowest host of .128-.254 of subnet, a /24, that used does not hold.
func freeWorkerIP(subnet netip.Prefix, used map[netip.Addr]bool) (netip.Addr, bool) {
	base := subnet.Masked().Addr().As4()
	for host := workerFirstHost; host <= workerLastHost; host++ {
		a := base
		a[3] = byte(host)
		if ip := netip.AddrFrom4(a); !used[ip] {
			return ip, true
		}
	}
	return netip.Addr{}, false
}

// markReady records that worker id's container started, unless the worker was deleted meanwhile: false then.
func (s *workerSet) markReady(id string, at time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byID[id]
	if e == nil || e.cancelled {
		return false
	}
	e.ready, e.started = true, at
	return true
}

// cancel marks worker id deleted while its create runs, and reports whether it did. The record stays, its rules and
// its route with it, until the create has removed what it made.
func (s *workerSet) cancel(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byID[id]
	if e == nil || e.ready {
		return false
	}
	e.cancelled = true
	return true
}

// isCancelled tells whether worker id was deleted while its create runs.
func (s *workerSet) isCancelled(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byID[id]
	return e != nil && e.cancelled
}

// drop forgets worker id and reports whether it was recorded.
func (s *workerSet) drop(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[id]; !ok {
		return false
	}
	delete(s.byID, id)
	s.dirty = true
	return true
}

func (s *workerSet) get(id string) (workerEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byID[id]
	if e == nil {
		return workerEntry{}, false
	}
	return *e, true
}

// list returns the recorded workers by address.
func (s *workerSet) list() []workerEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]workerEntry, 0, len(s.byID))
	for _, e := range s.byID {
		out = append(out, *e)
	}
	slices.SortFunc(out, func(a, b workerEntry) int { return a.ip.Compare(b.ip) })
	return out
}

// markDirty asks the supervisor's next round to apply the firewall again.
func (s *workerSet) markDirty() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirty = true
}

// takeDirty reports whether a worker went since the last call, and clears it.
func (s *workerSet) takeDirty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.dirty
	s.dirty = false
	return d
}

// WorkerIP implements WorkerLookup: the address of a worker this deployer started (or is starting).
func (h *Host) WorkerIP(id string) (netip.Addr, bool) {
	e, ok := h.workers.get(id)
	return e.ip, ok
}

// workerBox is one worker container to create.
type workerBox struct {
	spec    jobs.Spec
	kind    string
	sizes   contract.WorkerSizes
	user    user
	volumes map[string]struct{} // the image's VOLUMEs
	entry   workerEntry
	token   string
	stack   string
}

// create returns the worker's configuration: the module profile (hardened) with the worker's limits, a tmpfs
// WorkerDir and /tmp, a private /dev/shm of the manifest's size, the module's bridge alone with the worker's fixed
// address, and no mount of the module's: no /run/secrets, /run/hub or /data, and no restart policy.
func (b workerBox) create() client.ContainerCreateOptions {
	m := b.spec.Manifest
	owner := ",uid=" + strconv.Itoa(b.user.UID) + ",gid=" + strconv.Itoa(b.user.GID)
	tmpfs := map[string]string{
		mountTmp:           "rw,noexec,nosuid,nodev,size=" + strconv.FormatInt(contract.WorkerTmpBytes, 10),
		contract.WorkerDir: "rw,noexec,nosuid,nodev,size=" + strconv.FormatInt(b.sizes.TmpfsBytes, 10) + ",mode=0700" + owner,
	}
	if _, ok := b.volumes[mountData]; ok {
		// An image that declares VOLUME /data would get an anonymous volume there: an empty, read-only tmpfs instead.
		tmpfs[mountData] = "ro,noexec,nosuid,nodev,size=4k,mode=0500" + owner
	}
	env := []string{
		contract.EnvModuleID + "=" + b.spec.ID,
		contract.EnvWorkerName + "=" + b.kind,
		contract.EnvWorkerID + "=" + b.entry.id,
		contract.EnvWorkerToken + "=" + b.token,
		contract.EnvModuleURL + "=" + b.spec.Upstream(),
	}
	l := limits{memory: b.sizes.MemoryBytes, nanoCPUs: int64(b.sizes.CPUs * 1e9), pids: int64(b.sizes.PIDs)}
	hc := hardened(NetworkName(b.spec.ID), l, tmpfs, nil)
	hc.ShmSize = b.sizes.ShmBytes
	return client.ContainerCreateOptions{
		Name: WorkerName(b.spec.ID, b.entry.id),
		Config: &container.Config{
			Image: b.spec.Image,
			User:  b.user.Spec,
			Env:   env,
			Labels: map[string]string{
				LabelStack: b.stack, LabelModule: b.spec.ID, LabelCommit: b.spec.Commit, LabelRole: RoleWorker,
				LabelWorker: b.kind, LabelWorkerID: b.entry.id, LabelAccount: b.entry.account,
			},
			// The command is the whole argv: an empty, non-nil entrypoint clears the image's.
			Entrypoint:  []string{},
			Cmd:         slices.Clone(m.Workers[b.kind].Command),
			Healthcheck: &container.HealthConfig{Test: []string{"NONE"}},
			StopTimeout: ptr(int(WorkerStopGrace.Seconds())),
		},
		HostConfig: hc,
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
			NetworkName(b.spec.ID): {IPAMConfig: &network.EndpointIPAMConfig{IPv4Address: b.entry.ip}},
		}},
	}
}

// validWorkerRequest checks what the hub sent before anything is made of it.
func validWorkerRequest(req deployapi.WorkerRequest) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", check.ErrInvalid, fmt.Sprintf(format, args...))
	}
	switch {
	case !reID.MatchString(req.Module):
		return bad("bad module id %q", req.Module)
	case !reProcess.MatchString(req.Worker):
		return bad("bad worker name %q", req.Worker)
	case !reWorkerID.MatchString(req.ID):
		return bad("bad worker id %q", req.ID)
	case !reAccountHash.MatchString(req.Account):
		return bad("the account must be its 16-hex hash")
	case !reWorkerToken.MatchString(req.Token):
		return bad("the token must be 32 bytes in base64url") // never the value
	}
	if r := req.Route; r != nil {
		switch {
		case r.Source.Worker != req.ID || r.Source.Module != "":
			return bad("the route's source must be the worker %s", req.ID)
		case r.Tunnel != "" && !reTunnelID.MatchString(r.Tunnel):
			return bad("bad tunnel id %q", r.Tunnel)
		}
	}
	return nil
}

// CreateWorker starts worker req.ID of req.Module from the module's current image and answers its address. The order
// keeps its traffic in bounds from its first packet: the fixed address, the firewall's rules for it (and the check
// that bridged traffic meets them), its route (WorkerEgress), then the container, created and started. Whatever fails
// on the way is undone.
func (r *Runtime) CreateWorker(ctx context.Context, req deployapi.WorkerRequest) (deployapi.WorkerStarted, error) {
	if err := validWorkerRequest(req); err != nil {
		return deployapi.WorkerStarted{}, err
	}
	if err := r.h.prepare(ctx); err != nil {
		return deployapi.WorkerStarted{}, err
	}
	unlock, err := r.lock(ctx, req.Module)
	if err != nil {
		return deployapi.WorkerStarted{}, err
	}
	defer unlock()
	r.wantMu.Lock()
	spec, running := r.want[req.Module]
	r.wantMu.Unlock()
	if !running {
		return deployapi.WorkerStarted{}, fmt.Errorf("%w: module %s does not run", core.ErrConflict, req.Module)
	}
	if err := r.FirewallDown(); err != nil {
		return deployapi.WorkerStarted{}, fmt.Errorf("%w: %w", core.ErrConflict, err)
	}
	w, ok := spec.Manifest.Workers[req.Worker]
	if !ok {
		return deployapi.WorkerStarted{}, fmt.Errorf("%w: module %s has no worker %q", check.ErrInvalid, spec.ID, req.Worker)
	}
	sizes, err := w.Sizes()
	if err != nil {
		return deployapi.WorkerStarted{}, fmt.Errorf("%w: worker %s of module %s: %w", check.ErrInvalid, req.Worker, spec.ID, err)
	}
	u, volumes, err := r.h.moduleImage(ctx, spec)
	if err != nil {
		return deployapi.WorkerStarted{}, err
	}
	subnet, used, err := r.h.moduleSubnet(ctx, spec.ID)
	if err != nil {
		return deployapi.WorkerStarted{}, err
	}
	e, err := r.h.workers.reserve(req, spec, w.Max, subnet, used)
	if err != nil {
		return deployapi.WorkerStarted{}, err
	}
	containerID, started := "", false
	defer func() {
		if !started {
			r.undoWorker(context.WithoutCancel(ctx), e, containerID)
		}
	}()

	if err := r.h.applyFirewall(ctx, false); err != nil {
		return deployapi.WorkerStarted{}, fmt.Errorf("apply the firewall for worker %s: %w", e.id, err)
	}
	if !r.h.bridgeFiltered() {
		return deployapi.WorkerStarted{}, fmt.Errorf("%w: the host does not pass bridged traffic through iptables "+
			"(br_netfilter with net.bridge.bridge-nf-call-iptables=1), so the firewall could not keep a worker from "+
			"the rest of its module's network", core.ErrConflict)
	}
	if err := r.egress.Prepare(ctx, WorkerNet{ID: e.id, Module: e.module, IP: e.ip, Subnet: e.subnet,
		Route: req.Route}); err != nil {
		return deployapi.WorkerStarted{}, err
	}
	if r.h.workers.isCancelled(e.id) {
		return deployapi.WorkerStarted{}, errDeletedWhileStarting(e.id)
	}
	box := workerBox{spec: spec, kind: req.Worker, sizes: sizes, user: u, volumes: volumes, entry: e, token: req.Token,
		stack: r.h.stackID()}
	created, err := r.h.docker.ContainerCreate(ctx, box.create())
	if err != nil {
		return deployapi.WorkerStarted{}, fmt.Errorf("create %s: %w", WorkerName(e.module, e.id), err)
	}
	containerID = created.ID
	if _, err := r.h.docker.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		return deployapi.WorkerStarted{}, fmt.Errorf("start %s: %w", WorkerName(e.module, e.id), err)
	}
	if !r.h.workers.markReady(e.id, r.now().UTC()) {
		return deployapi.WorkerStarted{}, errDeletedWhileStarting(e.id)
	}
	started = true
	r.log.Info("started a worker", zap.String("module", e.module), zap.String("worker", e.kind),
		zap.String("id", e.id), zap.Stringer("ip", e.ip))
	return deployapi.WorkerStarted{IP: e.ip.String()}, nil
}

func errDeletedWhileStarting(id string) error {
	return fmt.Errorf("%w: worker %s was deleted while it started", core.ErrConflict, id)
}

// undoWorker takes back what a failed CreateWorker made: the container, the route, the record and the rules.
func (r *Runtime) undoWorker(ctx context.Context, e workerEntry, containerID string) {
	if containerID != "" {
		if err := r.h.removeContainer(ctx, containerID); err != nil {
			r.log.Warn("remove a worker that did not start", zap.String("id", e.id), zap.Error(err))
		}
	}
	r.forgetWorker(ctx, e.id)
	if err := r.h.applyFirewall(ctx, false); err != nil {
		r.log.Warn("apply the firewall after a worker that did not start; the supervisor tries again",
			zap.String("id", e.id), zap.Error(err))
	}
}

// forgetWorker drops a worker's record and its route.
func (r *Runtime) forgetWorker(ctx context.Context, id string) {
	if !r.h.workers.drop(id) {
		return
	}
	if err := r.egress.Release(ctx, id); err != nil {
		r.log.Warn("release a worker's route", zap.String("id", id), zap.Error(err))
	}
}

// DeleteWorker stops and removes worker id, which has had its release: what is left of it goes within
// workerDeleteGrace. A worker that is gone already is no error. One whose create runs is marked so: its create
// removes what it made, also a container that started meanwhile, and its record, rules and route go only with it.
func (r *Runtime) DeleteWorker(ctx context.Context, id string) error {
	if !reWorkerID.MatchString(id) {
		return fmt.Errorf("%w: bad worker id %q", check.ErrInvalid, id)
	}
	stack, err := r.h.known()
	if err != nil || stack == "" {
		return err
	}
	if r.h.workers.cancel(id) {
		r.log.Info("a worker is deleted while it starts: its start is undone", zap.String("id", id))
		return nil
	}
	cs, err := r.h.owned(ctx, map[string]string{LabelRole: RoleWorker, LabelWorkerID: id})
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range cs {
		errs = append(errs, r.stopWorker(ctx, c, workerDeleteGrace))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if _, known := r.h.workers.get(id); !known && len(cs) == 0 {
		return nil
	}
	r.forgetWorker(ctx, id)
	if err := r.h.applyFirewall(ctx, false); err != nil {
		r.log.Warn("apply the firewall after a worker went; the supervisor tries again", zap.String("id", id), zap.Error(err))
	}
	r.log.Info("removed a worker", zap.String("id", id))
	return nil
}

// stopWorker stops a worker container with grace, at once when it is paused (the firewall is down, and Docker would
// unpause it for the grace), and removes it.
func (r *Runtime) stopWorker(ctx context.Context, c container.Summary, grace time.Duration) error {
	if c.State == container.StatePaused {
		if err := r.h.killContainer(ctx, c.ID); err != nil {
			return err
		}
	} else if _, err := r.h.docker.ContainerStop(ctx, c.ID, client.ContainerStopOptions{Timeout: ptr(int(grace.Seconds()))}); err != nil &&
		!cerrdefs.IsNotFound(err) {
		return fmt.Errorf("stop %s: %w", firstName(c.Names), err)
	}
	return r.h.removeContainer(ctx, c.ID)
}

// retireWorkers stops the given worker containers together, each with grace, removes them and forgets them. The
// firewall drops their rules on the supervisor's next round.
func (r *Runtime) retireWorkers(ctx context.Context, cs []container.Summary, grace time.Duration) error {
	errs := make([]error, len(cs))
	var wg sync.WaitGroup
	for i, c := range cs {
		wg.Go(func() {
			if errs[i] = r.stopWorker(ctx, c, grace); errs[i] == nil {
				r.forgetWorker(ctx, c.Labels[LabelWorkerID])
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Workers lists every worker container of the stack, also one the supervisor is about to remove.
func (r *Runtime) Workers(ctx context.Context) ([]deployapi.WorkerInfo, error) {
	stack, err := r.h.known()
	if err != nil || stack == "" {
		return []deployapi.WorkerInfo{}, err
	}
	cs, err := r.h.owned(ctx, map[string]string{LabelRole: RoleWorker})
	if err != nil {
		return nil, err
	}
	out := make([]deployapi.WorkerInfo, 0, len(cs))
	for _, c := range cs {
		l := c.Labels
		info := deployapi.WorkerInfo{ID: l[LabelWorkerID], Module: l[LabelModule], Worker: l[LabelWorker],
			Account: l[LabelAccount], State: string(c.State)}
		if e, ok := r.h.workers.get(info.ID); ok {
			info.IP, info.StartedAt = e.ip.String(), e.started
		} else if c.NetworkSettings != nil {
			if ep := c.NetworkSettings.Networks[NetworkName(info.Module)]; ep != nil && ep.IPAddress.IsValid() {
				info.IP = ep.IPAddress.String()
			}
		}
		if info.StartedAt.IsZero() && c.Created > 0 {
			info.StartedAt = time.Unix(c.Created, 0).UTC()
		}
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b deployapi.WorkerInfo) int {
		return cmp.Or(strings.Compare(a.Module, b.Module), strings.Compare(a.ID, b.ID))
	})
	return out, nil
}

// removeLeftoverWorkers kills and removes every worker container of the stack that is not in the record: at the
// deployer's start, every one. What keeps a worker in its place lives in the memory of the deployer that started it
// (its rules in the firewall, its route in the tunnels' config and its kill switch's hold), so a new deployer's
// first firewall apply and first tunnels' round would drop them while a worker its crashed predecessor left ran on.
func (r *Runtime) removeLeftoverWorkers(ctx context.Context) error {
	cs, err := r.h.owned(ctx, map[string]string{LabelRole: RoleWorker})
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range cs {
		if _, own := r.h.workers.get(c.Labels[LabelWorkerID]); own {
			continue
		}
		r.log.Info("removing a worker a deployer before this one left", zap.String("container", firstName(c.Names)))
		errs = append(errs, r.h.removeContainer(ctx, c.ID))
	}
	return errors.Join(errs...)
}

// reapWorkers is the supervisor's round over the workers: it removes every worker container that is not in the
// record (a leftover), whose module does not run or runs another version, or that ended; it forgets a recorded worker
// whose container is gone; and it applies the firewall again when a worker went or a module's main process moved
// (a restart may give it another address).
func (r *Runtime) reapWorkers(ctx context.Context) {
	cs, err := r.h.owned(ctx, map[string]string{LabelRole: RoleWorker})
	if err != nil {
		r.log.Warn("list the workers", zap.Error(err))
		return
	}
	r.wantMu.Lock()
	want := maps.Clone(r.want)
	r.wantMu.Unlock()
	seen := map[string]bool{}
	for _, c := range cs {
		l := c.Labels
		id := l[LabelWorkerID]
		seen[id] = true
		e, known := r.h.workers.get(id)
		if known && !e.ready {
			continue // its create runs
		}
		spec, wanted := want[l[LabelModule]]
		why := ""
		switch {
		case !known:
			why = "a worker this deployer did not start"
		case !wanted:
			why = "its module does not run"
		case l[LabelCommit] != spec.Commit:
			why = "its module runs another version"
		case c.State == container.StateExited || c.State == container.StateDead || c.State == container.StateCreated:
			why = "it ended"
		}
		if why == "" {
			continue
		}
		r.log.Info("removing a worker: "+why, zap.String("container", firstName(c.Names)))
		if err := r.h.removeContainer(ctx, c.ID); err != nil {
			r.log.Warn("remove a worker", zap.String("container", firstName(c.Names)), zap.Error(err))
			continue
		}
		r.forgetWorker(ctx, id)
	}
	for _, e := range r.h.workers.list() {
		if e.ready && !seen[e.id] {
			r.log.Info("a worker's container is gone", zap.String("id", e.id))
			r.forgetWorker(ctx, e.id)
		}
	}
	dirty := r.h.workers.takeDirty()
	if r.fwDown.Load() {
		return // recheckFirewall applies it, with the workers as they are then
	}
	if dirty || !slices.Equal(r.h.workerArgs(ctx), r.h.lastWorkerArgs()) {
		if err := r.h.applyFirewall(ctx, false); err != nil {
			r.log.Warn("apply the firewall for the workers; the next round tries again", zap.Error(err))
			r.h.workers.markDirty()
		}
	}
}

// moduleSubnet returns the /24 of module id's network and the addresses its endpoints hold. The network must be this
// stack's.
func (h *Host) moduleSubnet(ctx context.Context, id string) (netip.Prefix, map[netip.Addr]bool, error) {
	res, err := h.docker.NetworkInspect(ctx, NetworkName(id), client.NetworkInspectOptions{})
	if err != nil {
		return netip.Prefix{}, nil, fmt.Errorf("inspect network %s: %w", NetworkName(id), err)
	}
	n := res.Network
	if n.Labels[LabelStack] != h.stackID() || n.Labels[LabelModule] != id || n.Labels[LabelRole] != roleNetModule {
		return netip.Prefix{}, nil, fmt.Errorf("network %s is not this stack's network of module %s", n.Name, id)
	}
	var subnet netip.Prefix
	for _, c := range n.IPAM.Config {
		if c.Subnet.Addr().Is4() {
			subnet = c.Subnet.Masked()
			break
		}
	}
	if !subnet.IsValid() || subnet.Bits() != 24 {
		return netip.Prefix{}, nil, fmt.Errorf("network %s has no IPv4 /24 for workers", n.Name)
	}
	used := map[netip.Addr]bool{}
	for _, ep := range n.Containers {
		if ep.IPv4Address.IsValid() {
			used[ep.IPv4Address.Addr()] = true
		}
	}
	return subnet, used, nil
}

// workerArgs are the firewall helper's --worker arguments of the recorded workers, by address: each with its module's
// /24 and, while the module's main container runs, its address and http.port. A worker whose main process is not
// there reaches nothing of its /24.
func (h *Host) workerArgs(ctx context.Context) []string {
	ws := h.workers.list()
	if len(ws) == 0 {
		return nil
	}
	mains := map[string]netip.Addr{}
	var args []string
	for _, e := range ws {
		main, ok := mains[e.module]
		if !ok {
			main = h.mainIP(ctx, e.module)
			mains[e.module] = main
		}
		arg := e.ip.String() + "=" + e.subnet.String()
		if main.IsValid() && e.subnet.Contains(main) {
			arg += "," + main.String() + ":" + strconv.Itoa(e.port)
		}
		args = append(args, "--worker", arg)
	}
	return args
}

// mainIP is the address of module id's main container on its network while it runs; invalid otherwise.
func (h *Host) mainIP(ctx context.Context, id string) netip.Addr {
	res, err := h.docker.ContainerInspect(ctx, MainName(id), client.ContainerInspectOptions{})
	if err != nil {
		return netip.Addr{}
	}
	c := res.Container
	if c.Config == nil || c.Config.Labels[LabelStack] != h.stackID() || c.Config.Labels[LabelRole] != RoleMain ||
		c.State == nil || !c.State.Running || c.NetworkSettings == nil {
		return netip.Addr{}
	}
	if ep := c.NetworkSettings.Networks[NetworkName(id)]; ep != nil {
		return ep.IPAddress
	}
	return netip.Addr{}
}
