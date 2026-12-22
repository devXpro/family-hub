// Package runtime runs the hub's modules under the profile of docs/SECURITY.md §5: their containers, networks,
// files, managed databases and the firewall, and supervises them (§5.7). It implements jobs.Runtime.
//
// What runs, per module:
//   - fh-mod-<id>, the main container, on the network fh-mod-<id>, which the hub joins: the module answers at
//     http://fh-mod-<id>:<http.port>;
//   - fh-mod-<id>_<process> for every process of the manifest, from the same image;
//   - with a managed database, fh-mod-<id>.db on the internal network fh-mod-<id>-db, as "db".
//
// Every container gets the module profile: the image's numeric user, a read-only root, a tmpfs /tmp, no
// capabilities, no new privileges, the manifest's limits, no ports and no restart policy, so the deployer is the
// only supervisor. Everything carries the family-hub.* labels, set by the runtime itself, and the stack's id from
// data/deployer/runtime.json, so the runtime never touches what is not its own.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/sandbox"
	"github.com/devXpro/family-hub/internal/deployer/tunnel"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Runtime implements jobs.Runtime.
type Runtime struct {
	h       *Host
	sandbox *sandbox.Sandbox
	log     *zap.Logger

	locksMu sync.Mutex
	locks   map[string]chan struct{} // one per module: the runner's calls and the supervisor

	wantMu sync.Mutex
	want   map[string]jobs.Spec // the modules that should run: what the supervisor restarts

	sup supervisor
	now func() time.Time // the supervisor's clock; tests move it

	fwDown atomic.Bool // the firewall could not be applied again: the modules are paused (fwdown.go)
	// ready: Reconcile removed the workers a deployer before this one left; until then no firewall is applied, since
	// it would hold none of their rules (applyFirewall).
	ready atomic.Bool

	tun    *tunnels     // the hub's WireGuard tunnels (tunnels.go)
	egress WorkerEgress // the tunnel code's part in the workers' lives (workers.go); direct only without tunnels
}

var (
	_ jobs.Runtime       = (*Runtime)(nil)
	_ jobs.CrashReporter = (*Runtime)(nil)
	_ jobs.FirewallGuard = (*Runtime)(nil)
)

// New returns a Runtime over h.
func New(h *Host, log *zap.Logger) *Runtime {
	if log == nil {
		log = zap.NewNop()
	}
	r := &Runtime{
		h: h, log: log, sandbox: sandbox.New(h, log.Named("sandbox")),
		locks: map[string]chan struct{}{}, want: map[string]jobs.Spec{},
		sup: supervisor{backoff: map[string]*restarts{}, crashes: map[string]*crashes{}}, now: time.Now,
	}
	r.tun = newTunnels(r)
	r.egress = tunnelEgress{t: r.tun} // the workers' routes (tunnels_workers.go)
	r.SetWorkerLookup(h)              // the tunnels find a worker's /32 by its id
	return r
}

// lock takes the module's slot, or gives up with ctx.
func (r *Runtime) lock(ctx context.Context, id string) (func(), error) {
	r.locksMu.Lock()
	ch := r.locks[id]
	if ch == nil {
		ch = make(chan struct{}, 1)
		r.locks[id] = ch
	}
	r.locksMu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%s is busy: %w", id, ctx.Err())
	}
}

// tryLock takes the module's slot only when it is free.
func (r *Runtime) tryLock(id string) (func(), bool) {
	r.locksMu.Lock()
	ch := r.locks[id]
	if ch == nil {
		ch = make(chan struct{}, 1)
		r.locks[id] = ch
	}
	r.locksMu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, true
	default:
		return nil, false
	}
}

// setWant records what the supervisor keeps running of module id: s, or nothing. Every change starts the module's
// crash count over.
func (r *Runtime) setWant(id string, s *jobs.Spec) {
	r.forgetCrashes(id)
	r.wantMu.Lock()
	defer r.wantMu.Unlock()
	if s == nil {
		delete(r.want, id)
		return
	}
	r.want[id] = *s
}

func validSpec(m jobs.Spec) error {
	switch {
	case !reID.MatchString(m.ID):
		return fmt.Errorf("bad module id %q", m.ID)
	case m.Manifest.ID != m.ID:
		return fmt.Errorf("the manifest's id %q is not the module's %q", m.Manifest.ID, m.ID)
	case len(m.Commit) != 40 || m.Image == "":
		return fmt.Errorf("module %s has no commit or image", m.ID)
	case m.Manifest.HTTP.Port < 1024 || m.Manifest.HTTP.Port > 65535:
		return fmt.Errorf("module %s has no valid http.port", m.ID)
	}
	if m.Manifest.Storage.Database != "" {
		if _, ok := dbKinds[m.Manifest.Storage.Database]; !ok {
			return fmt.Errorf("module %s asks for the unknown database %q", m.ID, m.Manifest.Storage.Database)
		}
	}
	for name := range m.Manifest.Processes {
		if !reProcess.MatchString(name) {
			return fmt.Errorf("module %s has a bad process name %q", m.ID, name)
		}
	}
	return nil
}

// errNotReconciled refuses a firewall apply before Reconcile removed the workers a deployer before this one left.
var errNotReconciled = errors.New("the firewall is not applied before the runtime's reconcile: workers a deployer " +
	"before this one left may still run")

// applyFirewall applies the firewall (Host.applyFirewall) once the runtime is ready (Reconcile): before that, workers
// a crashed deployer left may still run, and the firewall would hold none of their rules.
func (r *Runtime) applyFirewall(ctx context.Context, recheck bool) error {
	if !r.ready.Load() {
		return errNotReconciled
	}
	return r.h.applyFirewall(ctx, recheck)
}

// Reconcile removes the workers a deployer before this one left, makes the build network, applies the firewall,
// removes what else a crashed run or a removed module left behind, and makes sure every module's networks exist with
// the hub on them. It is idempotent.
func (r *Runtime) Reconcile(ctx context.Context, modules []jobs.Spec) error {
	for _, m := range modules {
		if err := validSpec(m); err != nil {
			return err
		}
	}
	if err := r.h.prepare(ctx); err != nil {
		return err
	}
	if err := r.removeLeftoverWorkers(ctx); err != nil {
		return err // the rules the deployer before this one applied stay as they are
	}
	r.ready.Store(true)
	if err := r.h.ensureNetwork(ctx, r.h.buildNet()); err != nil {
		return err
	}
	if err := r.applyFirewall(ctx, false); err != nil {
		return err
	}
	r.tun.boot(ctx)      // the persisted tunnels before any module starts; nothing without tunnels
	r.resumeModules(ctx) // what a deployer before this one paused while the firewall was down
	known := map[string]jobs.Spec{}
	for _, m := range modules {
		known[m.ID] = m
	}
	if err := r.cleanup(ctx, known); err != nil {
		return err
	}
	for _, m := range modules {
		for _, n := range moduleNetworks(m.ID, m.Manifest.Storage.Database != "") {
			if err := r.h.ensureNetwork(ctx, n); err != nil {
				return err
			}
		}
	}
	if err := r.h.attachHub(ctx, slices.Sorted(maps.Keys(known))...); err != nil {
		return err
	}
	r.startSupervisor()
	return nil
}

// cleanup removes sandboxes, firewall helpers and the containers and networks of modules that are not in the
// state any more, and the stale versions of known modules; it takes the deployer off every network of the stack.
func (r *Runtime) cleanup(ctx context.Context, known map[string]jobs.Spec) error {
	cs, err := r.h.owned(ctx, nil)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range cs {
		l := c.Labels
		if l[LabelRole] == RoleTunnel {
			continue // the tunnel daemon is no module's: tunnels.go keeps it
		}
		m, isKnown := known[l[LabelModule]]
		_, ownWorker := r.h.workers.get(l[LabelWorkerID])
		stale := l[LabelSandbox] != "" || l[LabelRole] == RoleFirewall || !isKnown ||
			(l[LabelRole] == RoleWorker && !ownWorker) || // at the deployer's start: every worker
			(l[LabelRole] != RoleDB && l[LabelCommit] != m.Commit)
		if !stale {
			continue
		}
		name := strings.TrimPrefix(firstName(c.Names), "/")
		r.log.Info("removing a leftover container", zap.String("container", name))
		errs = append(errs, r.h.removeContainer(ctx, c.ID))
	}
	nets, err := r.h.docker.NetworkList(ctx, client.NetworkListOptions{
		Filters: make(client.Filters).Add("label", LabelStack+"="+r.h.stackID()),
	})
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("list networks: %w", err))...)
	}
	self := r.h.selfInfo().ID
	for _, n := range nets.Items {
		if n.Labels[LabelRole] == roleNetBuild {
			continue // kept: the modules' BuildKit lives on it, and the deployer never joins it
		}
		m, isKnown := known[n.Labels[LabelModule]]
		gone := n.Labels[LabelSandbox] != "" || !isKnown ||
			(n.Labels[LabelRole] == roleNetDB && m.Manifest.Storage.Database == "")
		if gone {
			r.log.Info("removing a leftover network", zap.String("network", n.Name))
			errs = append(errs, r.h.removeNetwork(ctx, n.Name))
			continue
		}
		_, err := r.h.docker.NetworkDisconnect(ctx, n.Name, client.NetworkDisconnectOptions{Container: self, Force: true})
		if err != nil && !cerrdefs.IsNotFound(err) && !notConnected(err) {
			errs = append(errs, fmt.Errorf("take the deployer off %s: %w", n.Name, err))
		}
	}
	errs = append(errs, r.h.cleanSandboxFiles())
	return errors.Join(errs...)
}

func firstName(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// Sandbox runs the conformance suite against m in a sandbox (internal/deployer/sandbox).
func (r *Runtime) Sandbox(ctx context.Context, m jobs.Spec, log jobs.Log) error {
	if err := validSpec(m); err != nil {
		return err
	}
	if err := r.h.prepare(ctx); err != nil {
		return err
	}
	return r.sandbox.Run(ctx, m, log)
}

// Swap replaces cur with next: it stops cur's containers with 30 s of grace, starts next's and
// waits up to 60 s for its health check. When next fails, its containers go and cur is started again; restored
// says whether cur passed its health check again.
func (r *Runtime) Swap(ctx context.Context, cur *jobs.Spec, next jobs.Spec, log jobs.Log) (restored bool, err error) {
	if err := validSpec(next); err != nil {
		return false, err
	}
	if cur != nil {
		if err := validSpec(*cur); err != nil {
			return false, err
		}
		if cur.ID != next.ID {
			return false, fmt.Errorf("cannot swap %s for %s", cur.ID, next.ID)
		}
	}
	if err := r.FirewallDown(); err != nil {
		return false, err // before anything changes: cur stays as it is, paused
	}
	if err := r.h.prepare(ctx); err != nil {
		return false, err
	}
	unlock, err := r.lock(ctx, next.ID)
	if err != nil {
		return false, err
	}
	defer unlock()
	r.setWant(next.ID, nil)
	r.h.redactModule(next, log)

	startErr := r.up(ctx, next, log)
	if startErr == nil {
		r.setWant(next.ID, &next)
		if next.Manifest.Storage.Database == "" {
			r.dropDatabase(ctx, next.ID)
		}
		_, _ = fmt.Fprintf(log, "swap: %s runs %s and is healthy\n", next.ID, next.Commit[:12])
		return false, nil
	}
	_, _ = fmt.Fprintf(log, "swap: %s at %s failed: %v\n", next.ID, next.Commit[:12], startErr)
	bg := context.WithoutCancel(ctx)
	if err := r.down(bg, next.ID, false); err != nil {
		r.log.Warn("remove the failed version", zap.String("module", next.ID), zap.Error(err))
	}
	if cur == nil {
		r.forget(bg, next)
		return false, startErr
	}
	rctx, cancel := context.WithTimeout(bg, 2*r.h.cfg.HealthTimeout)
	defer cancel()
	if err := r.up(rctx, *cur, log); err != nil {
		_, _ = fmt.Fprintf(log, "swap: starting %s at %s again failed too: %v\n", cur.ID, cur.Commit[:12], err)
		return false, fmt.Errorf("%w; starting the previous version again failed too: %w", startErr, err)
	}
	r.setWant(cur.ID, cur)
	_, _ = fmt.Fprintf(log, "swap: %s runs %s again\n", cur.ID, cur.Commit[:12])
	return true, startErr
}

// forget removes what a failed first deploy made besides the data and secrets: its networks and database.
func (r *Runtime) forget(ctx context.Context, m jobs.Spec) {
	r.dropDatabase(ctx, m.ID)
	if err := r.h.detachHub(ctx, NetworkName(m.ID)); err != nil {
		r.log.Warn("take the hub off a failed module", zap.String("module", m.ID), zap.Error(err))
	}
	if err := r.h.removeNetwork(ctx, NetworkName(m.ID)); err != nil {
		r.log.Warn("remove a failed module's network", zap.String("module", m.ID), zap.Error(err))
	}
}

// dropDatabase stops and removes the module's database container and its network, keeping its files: a version
// without a database runs, and a rollback to one with it starts it again.
func (r *Runtime) dropDatabase(ctx context.Context, id string) {
	if err := r.h.stopContainer(ctx, DBName(id)); err != nil {
		r.log.Warn("stop a database", zap.String("module", id), zap.Error(err))
	}
	if err := r.h.removeContainer(ctx, DBName(id)); err != nil {
		r.log.Warn("remove a database", zap.String("module", id), zap.Error(err))
	}
	if err := r.h.removeNetwork(ctx, DBNetworkName(id)); err != nil {
		r.log.Warn("remove a database network", zap.String("module", id), zap.Error(err))
	}
}

// Start starts m, its database first (up to DBReadyTimeout until it accepts connections), and waits up to 60 s for its
// health check. Containers of m that already run this version are left alone.
func (r *Runtime) Start(ctx context.Context, m jobs.Spec) error {
	if err := validSpec(m); err != nil {
		return err
	}
	if err := r.h.prepare(ctx); err != nil {
		return err
	}
	unlock, err := r.lock(ctx, m.ID)
	if err != nil {
		return err
	}
	defer unlock()
	if err := r.up(ctx, m, nil); err != nil {
		return err
	}
	r.setWant(m.ID, &m)
	return nil
}

// up brings m to running: files, networks, the hub on them, the database and the wait until it accepts connections,
// then the main container and the processes; containers that already run this version stay. It waits for the health
// check.
func (r *Runtime) up(ctx context.Context, m jobs.Spec, log jobs.Log) error {
	if err := r.FirewallDown(); err != nil {
		return err
	}
	if r.h.cfg.Issuer == "" {
		return errors.New("FD_HUB_ISSUER is not set: a module cannot check the hub's identity tokens without it")
	}
	u, volumes, err := r.h.moduleImage(ctx, m)
	if err != nil {
		return err
	}
	if err := r.h.moduleFiles(m.Manifest, m.ID, u); err != nil {
		return err
	}
	if log != nil {
		r.h.redactModule(m, log)
	}
	db := m.Manifest.Storage.Database != ""
	networks := moduleNetworks(m.ID, db)
	for _, n := range networks {
		if err := r.h.ensureNetwork(ctx, n); err != nil {
			return err
		}
	}
	if err := r.h.attachHub(ctx, m.ID); err != nil {
		return err
	}
	if err := r.tun.gate(ctx, tunnel.ModuleSource(m.ID)); err != nil {
		return err // its network has its /24 now; with the kill switch on nothing starts before its rules
	}
	if db {
		if err := r.upDatabase(ctx, m); err != nil {
			return err
		}
		if log != nil {
			_, _ = fmt.Fprintf(log, "start: waiting for %s's database to accept connections\n", m.ID)
		}
		if err := r.h.waitDatabase(ctx, DBNetworkName(m.ID), DBName(m.ID), dbKinds[m.Manifest.Storage.Database]); err != nil {
			return err
		}
	}
	boxes := r.boxes(m, u, volumes)
	have, err := r.h.owned(ctx, map[string]string{LabelModule: m.ID})
	if err != nil {
		return err
	}
	wanted := map[string]bool{}
	for _, b := range boxes {
		wanted[b.name] = true
	}
	var stale []string
	var staleWorkers []container.Summary
	for _, c := range have {
		name := strings.TrimPrefix(firstName(c.Names), "/")
		if c.Labels[LabelRole] == RoleDB || c.Labels[LabelSandbox] != "" {
			continue
		}
		if c.Labels[LabelRole] == RoleWorker {
			// A worker always runs the module's current image: one of another version goes, one of this stays.
			if c.Labels[LabelCommit] != m.Commit {
				staleWorkers = append(staleWorkers, c)
			}
			continue
		}
		if wanted[name] && c.Labels[LabelCommit] == m.Commit && c.State == container.StateRunning && mountsHubDir(c) {
			delete(wanted, name) // already runs this version
			continue
		}
		stale = append(stale, c.ID)
	}
	if err := r.retireWorkers(ctx, staleWorkers, WorkerStopGrace); err != nil {
		return err
	}
	if err := r.h.retire(ctx, stale); err != nil {
		return err
	}
	for _, b := range boxes {
		if !wanted[b.name] {
			continue
		}
		opts, err := b.create()
		if err != nil {
			return err
		}
		if err := r.h.run(ctx, opts); err != nil {
			return err
		}
	}
	return r.h.waitHealthy(ctx, NetworkName(m.ID), MainName(m.ID), m.Manifest)
}

// boxes are the module's containers: the main one first, then the processes by name.
func (r *Runtime) boxes(m jobs.Spec, u user, volumes map[string]struct{}) []moduleBox {
	db := m.Manifest.Storage.Database != ""
	nets := []string{NetworkName(m.ID)}
	if db {
		nets = append(nets, DBNetworkName(m.ID))
	}
	base := moduleBox{
		spec: m, user: u, volumes: volumes, issuer: r.h.cfg.Issuer, stack: r.h.stackID(), networks: nets,
		hub:     r.h.hostPath(dirJWKS),
		secrets: r.h.hostPath(rel(dirSecrets, m.ID)),
		data:    r.h.hostPath(rel(dirModules, m.ID, "data")),
	}
	main := base
	main.name = MainName(m.ID)
	out := []moduleBox{main}
	names := slices.Sorted(maps.Keys(m.Manifest.Processes))
	for _, p := range names {
		b := base
		b.process, b.name = p, ProcessName(m.ID, p)
		out = append(out, b)
	}
	return out
}

// upDatabase starts the module's database unless it already runs from the pinned image.
func (r *Runtime) upDatabase(ctx context.Context, m jobs.Spec) error {
	kind := dbKinds[m.Manifest.Storage.Database]
	res, err := r.h.docker.ContainerInspect(ctx, DBName(m.ID), client.ContainerInspectOptions{})
	switch {
	case err == nil:
		c := res.Container
		ours := c.Config != nil && c.Config.Labels[LabelStack] == r.h.stackID() && c.Config.Labels[LabelModule] == m.ID
		if !ours {
			return fmt.Errorf("a container named %s exists but is not this stack's database of %s", DBName(m.ID), m.ID)
		}
		if c.Config.Image == kind.image && c.State != nil && c.State.Running {
			return nil
		}
		if err := r.h.removeContainer(ctx, c.ID); err != nil {
			return err
		}
	case !cerrdefs.IsNotFound(err):
		return fmt.Errorf("inspect %s: %w", DBName(m.ID), err)
	}
	if err := r.h.pull(ctx, kind.image); err != nil {
		return err
	}
	box := dbBox{
		kind: kind, spec: m, stack: r.h.stackID(), name: DBName(m.ID), network: DBNetworkName(m.ID),
		auth: r.h.hostPath(rel(dirDBSecrets, m.ID)),
		data: r.h.hostPath(rel(dirModules, m.ID, "db")),
	}
	return r.h.run(ctx, box.create())
}

// Stop stops m with 30 s of grace: the main container and the processes together, the database last.
func (r *Runtime) Stop(ctx context.Context, m jobs.Spec) error {
	if !reID.MatchString(m.ID) {
		return fmt.Errorf("bad module id %q", m.ID)
	}
	unlock, err := r.lock(ctx, m.ID)
	if err != nil {
		return err
	}
	defer unlock()
	r.setWant(m.ID, nil)
	return r.down(ctx, m.ID, true)
}

// down stops the module's main container and processes together, each with 30 s of grace. With withDB it then
// stops the database and keeps the stopped containers; without, it removes them and leaves the database running,
// as a swap needs. A paused container (the firewall is down) is killed at once: Docker would unpause it for the
// grace.
func (r *Runtime) down(ctx context.Context, id string, withDB bool) error {
	stack, err := r.h.known()
	if err != nil || stack == "" {
		return err // nothing of this stack exists yet
	}
	cs, err := r.h.owned(ctx, map[string]string{LabelModule: id})
	if err != nil {
		return err
	}
	var apps, dbs []string
	var workers []container.Summary
	paused := map[string]bool{}
	for _, c := range cs {
		switch {
		case c.Labels[LabelSandbox] != "":
		case c.Labels[LabelRole] == RoleDB:
			dbs = append(dbs, c.ID)
		case c.Labels[LabelRole] == RoleWorker:
			workers = append(workers, c)
		default:
			apps = append(apps, c.ID)
			paused[c.ID] = c.State == container.StatePaused
		}
	}
	// The workers go first, each with its grace, while the main process still runs and can take what it needs from
	// them; a worker is never kept, stopped or not.
	if err := r.retireWorkers(ctx, workers, WorkerStopGrace); err != nil {
		return err
	}
	for _, c := range apps {
		if paused[c] {
			if err := r.h.killContainer(ctx, c); err != nil {
				return err
			}
		}
	}
	if !withDB {
		return r.h.retire(ctx, apps)
	}
	errs := make([]error, len(apps))
	var wg sync.WaitGroup
	for i, c := range apps {
		if !paused[c] { // killed above
			wg.Go(func() { errs[i] = r.h.stopContainer(ctx, c) })
		}
	}
	wg.Wait()
	for _, db := range dbs {
		errs = append(errs, r.h.stopContainer(ctx, db))
	}
	return errors.Join(errs...)
}

// Remove stops m and removes its containers and networks, the hub's join included. With wipeData it also deletes
// data/modules/<id>, its secrets and its database's credentials.
func (r *Runtime) Remove(ctx context.Context, m jobs.Spec, wipeData bool) error {
	if !reID.MatchString(m.ID) {
		return fmt.Errorf("bad module id %q", m.ID)
	}
	unlock, err := r.lock(ctx, m.ID)
	if err != nil {
		return err
	}
	defer unlock()
	r.setWant(m.ID, nil)
	stack, err := r.h.known()
	if err != nil {
		return err
	}
	if stack != "" {
		if err := r.down(ctx, m.ID, true); err != nil {
			return err
		}
		cs, err := r.h.owned(ctx, map[string]string{LabelModule: m.ID})
		if err != nil {
			return err
		}
		for _, c := range cs {
			if c.Labels[LabelSandbox] == "" {
				if err := r.h.removeContainer(ctx, c.ID); err != nil {
					return err
				}
			}
		}
		if err := r.h.detachHub(ctx, NetworkName(m.ID)); err != nil {
			return err
		}
		for _, n := range []string{NetworkName(m.ID), DBNetworkName(m.ID)} {
			if err := r.h.removeNetwork(ctx, n); err != nil {
				return err
			}
		}
	}
	if wipeData {
		return r.h.wipe(m.ID)
	}
	return nil
}

// SetSecrets writes values as the module's secret files, 0400 and owned by its image's user. Reserved names and
// names outside the manifest are refused; values are never logged.
func (r *Runtime) SetSecrets(ctx context.Context, m jobs.Spec, values map[string]string) error {
	if !reID.MatchString(m.ID) {
		return fmt.Errorf("bad module id %q", m.ID)
	}
	for name := range values {
		if !reSecretName.MatchString(name) || name == contract.SecretKEK || name == contract.SecretDBURL ||
			!slices.Contains(m.Manifest.Secrets, name) {
			return fmt.Errorf("%s is not a secret of the module", name)
		}
	}
	u := user{UID: 0, GID: 0, Spec: "0"} // fixed by the next start when the image is not there
	if got, _, err := r.h.imageUser(ctx, m.Image); err == nil {
		u = got
	}
	dir := r.h.local(rel(dirSecrets, m.ID))
	if err := ensureDir(dir, u); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if err := writeSecret(dir, name, []byte(values[name]), u); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}

// redactModule hands the module's stored secret values to log, so no error or line written to it shows them.
func (h *Host) redactModule(m jobs.Spec, log jobs.Log) {
	dir := h.local(rel(dirSecrets, m.ID))
	names := append([]string{contract.SecretKEK, contract.SecretDBURL}, m.Manifest.Secrets...)
	var values []string
	for _, name := range names {
		if v, err := readSecret(dir, name); err == nil && v != nil {
			values = append(values, string(v))
			if name == contract.SecretDBURL {
				if kind, ok := dbKinds[m.Manifest.Storage.Database]; ok {
					if p, err := urlPassword(string(v), kind); err == nil {
						values = append(values, p)
					}
				}
			}
		}
	}
	log.Redact(values...)
}
