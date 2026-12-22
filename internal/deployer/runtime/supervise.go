package runtime

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
)

// Restart backoff of a crashed container: 1 s, 2 s, 4 s … up to 5 minutes; a container that ran for 10 minutes
// starts over at 1 s.
const (
	backoffMax   = 5 * time.Minute
	backoffReset = 10 * time.Minute
)

// A module crash-loops after crashLimit restarts of its containers within crashWindow, until it has run for
// crashWindow without one: the jobs runner then shows it as failed.
const (
	crashLimit  = 3
	crashWindow = 10 * time.Minute
)

// restarts is the supervisor's memory of one container's crashes.
type restarts struct {
	count int
	next  time.Time
}

// crashes is the supervisor's memory of one module's restarts.
type crashes struct {
	at       []time.Time // the restarts of its containers within the last crashWindow
	crashing bool
}

// supervisor is the supervisor's state, kept apart from the Runtime's locks.
type supervisor struct {
	mu      sync.Mutex
	backoff map[string]*restarts // by container name
	cancel  context.CancelFunc
	done    chan struct{}
	once    sync.Once

	crashMu sync.Mutex          // apart from mu: Crashing answers every API read and never waits for Docker
	crashes map[string]*crashes // by module id
}

// startSupervisor starts the supervisor once, after the first successful Reconcile. Module
// containers have no restart policy, so it restarts the crashed ones itself. And `docker compose up` recreates
// the hub's container without the module networks, so it joins the hub to them again: at once on Docker's start
// event of the hub, and on every round as a fallback. Apart from its rounds it applies the firewall again every
// minute.
func (r *Runtime) startSupervisor() {
	if r.h.cfg.SuperviseEvery < 0 {
		return
	}
	r.sup.once.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		r.sup.mu.Lock()
		r.sup.cancel, r.sup.done = cancel, done
		r.sup.mu.Unlock()
		go func() {
			defer close(done)
			var wg sync.WaitGroup
			wg.Go(func() { r.watchHub(ctx) })
			wg.Go(func() { r.guardFirewall(ctx) })
			wg.Go(func() { r.tun.loop(ctx) }) // tunnels.go: a no-op without tunnels
			t := time.NewTicker(r.h.cfg.SuperviseEvery)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					wg.Wait()
					return
				case <-t.C:
					r.supervise(ctx)
				}
			}
		}()
	})
}

// guardFirewall applies the firewall again every FirewallEvery (docs/SECURITY.md §5). Anything that
// rewrites the host's filter table while modules run (`iptables -F`, a netfilter-persistent or firewalld reload)
// removes it, and nothing else would notice until the deployer restarts.
func (r *Runtime) guardFirewall(ctx context.Context) {
	if r.h.cfg.FirewallEvery < 0 {
		return
	}
	t := time.NewTicker(r.h.cfg.FirewallEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.recheckFirewall(ctx)
		}
	}
}

// recheckFirewall is one check: the build network is made again when it is gone, then the firewall is applied. The
// helper writes only what is not in place, and the warning says what was missing. When it cannot be applied, the
// modules are paused until it is (fwdown.go).
func (r *Runtime) recheckFirewall(ctx context.Context) {
	if !r.ready.Load() {
		return // Reconcile applies it first
	}
	if err := r.h.ensureNetwork(ctx, r.h.buildNet()); err != nil {
		r.log.Error("make the build network", zap.Error(err))
	}
	if err := r.applyFirewall(ctx, true); err != nil {
		r.log.Error("apply the firewall again; it is tried again in a minute", zap.Error(err))
		r.pauseModules(ctx)
		return
	}
	r.resumeModules(ctx)
}

// hubRetry is how long the hub watcher waits before it subscribes to Docker's events again.
const hubRetry = 5 * time.Second

// watchHub joins the hub to every module network whenever Docker starts the hub's container.
func (r *Runtime) watchHub(ctx context.Context) {
	if r.h.cfg.Hub == "" {
		return
	}
	for ctx.Err() == nil {
		sub, cancel := context.WithCancel(ctx)
		events := r.h.docker.Events(sub, client.EventsListOptions{Filters: make(client.Filters).
			Add("type", "container").Add("event", "start").Add("container", r.h.cfg.Hub)})
		func() {
			defer cancel()
			for {
				select {
				case <-ctx.Done():
					return
				case _, ok := <-events.Messages:
					if !ok {
						return
					}
					r.joinHub(ctx)
				case err := <-events.Err:
					if err != nil && ctx.Err() == nil {
						r.log.Warn("watch the hub's container", zap.Error(err))
					}
					return
				}
			}
		}()
		select {
		case <-ctx.Done():
		case <-time.After(hubRetry):
		}
	}
}

// joinHub joins the hub to the network of every module of the stack.
func (r *Runtime) joinHub(ctx context.Context) {
	nets, err := r.h.docker.NetworkList(ctx, client.NetworkListOptions{
		Filters: make(client.Filters).Add("label", LabelStack+"="+r.h.stackID()).Add("label", LabelRole+"="+roleNetModule),
	})
	if err != nil {
		r.log.Warn("list the module networks", zap.Error(err))
		return
	}
	var ids []string
	for _, n := range nets.Items {
		if n.Labels[LabelSandbox] == "" && n.Labels[LabelModule] != "" {
			ids = append(ids, n.Labels[LabelModule])
		}
	}
	if err := r.h.attachHub(ctx, ids...); err != nil {
		r.log.Warn("join the hub to the module networks", zap.Error(err))
	}
}

// Close stops the supervisor. The deployer stops the modules before, through the jobs runner.
func (r *Runtime) Close() {
	r.sup.mu.Lock()
	cancel, done := r.sup.cancel, r.sup.done
	r.sup.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	r.tun.stop()
}

// supervise is one round: the hub's keys copied for the modules again, the hub on every module network, and the
// crashed containers of the modules that should run started again. A module busy with a job is left to it, and
// while the firewall is down nothing starts.
func (r *Runtime) supervise(ctx context.Context) {
	r.h.refreshJWKS()
	r.joinHub(ctx)
	r.reapWorkers(ctx)
	if r.fwDown.Load() {
		return
	}
	r.wantMu.Lock()
	want := maps.Clone(r.want)
	r.wantMu.Unlock()
	for _, id := range slices.Sorted(maps.Keys(want)) {
		unlock, ok := r.tryLock(id)
		if !ok {
			continue
		}
		r.revive(ctx, want[id])
		unlock()
	}
}

// revive starts the stopped containers of m again, each after its backoff, and counts the restarts for Crashing.
// It never shows their output. A module's database comes first: its other containers start again only while the
// database accepts connections, so after a database that was down they wait for a later round (a module that asks
// its database once at start would exit again).
func (r *Runtime) revive(ctx context.Context, m jobs.Spec) {
	r.wantMu.Lock()
	cur, still := r.want[m.ID]
	r.wantMu.Unlock()
	if !still || cur.Commit != m.Commit || r.tun.holds(m.ID) {
		return // a kill-switch route that is not pinned: nothing of it starts (tunnels_gate.go)
	}
	cs, err := r.h.owned(ctx, map[string]string{LabelModule: m.ID})
	if err != nil {
		r.log.Warn("list a module's containers", zap.String("module", m.ID), zap.Error(err))
		return
	}
	now := r.now()
	running := 0
	dbReady, checked := m.Manifest.Storage.Database == "", false
	for _, c := range cs {
		l := c.Labels
		if l[LabelSandbox] != "" || l[LabelRole] == RoleWorker || (l[LabelRole] != RoleDB && l[LabelCommit] != m.Commit) {
			continue // a worker is never restarted: reapWorkers removes one that ended
		}
		name := strings.TrimPrefix(firstName(c.Names), "/")
		if c.State == container.StateRunning {
			running++
			continue
		}
		if c.State != container.StateExited && c.State != container.StateCreated {
			continue
		}
		if l[LabelRole] != RoleDB && !checked {
			dbReady, checked = dbReady || r.h.dbAccepts(ctx, m), true
		}
		if l[LabelRole] != RoleDB && !dbReady {
			continue // its database first
		}
		r.sup.mu.Lock()
		b := r.sup.backoff[name]
		if b == nil {
			b = &restarts{}
			r.sup.backoff[name] = b
		}
		if now.Before(b.next) {
			r.sup.mu.Unlock()
			continue
		}
		if r.ranLong(ctx, c.ID) {
			b.count = 0
		}
		delay := min(time.Second<<min(b.count, 9), backoffMax)
		b.count++
		b.next = now.Add(delay)
		r.sup.mu.Unlock()
		r.noteRestart(m.ID, now) // a restart that fails counts too: the module is down either way
		if _, err := r.h.docker.ContainerStart(ctx, c.ID, client.ContainerStartOptions{}); err != nil {
			r.log.Warn("restart a crashed container", zap.String("container", name), zap.Error(err))
			continue
		}
		r.log.Info("restarted a crashed container", zap.String("container", name), zap.String("was", c.Status))
	}
	want := 1 + len(m.Manifest.Processes)
	if m.Manifest.Storage.Database != "" {
		want++
	}
	if running >= want {
		r.settleCrashes(m.ID, now)
	}
}

// noteRestart counts a restart of one of module id's containers.
func (r *Runtime) noteRestart(id string, now time.Time) {
	r.sup.crashMu.Lock()
	defer r.sup.crashMu.Unlock()
	c := r.sup.crashes[id]
	if c == nil {
		c = &crashes{}
		r.sup.crashes[id] = c
	}
	c.at = append(slices.DeleteFunc(c.at, func(t time.Time) bool { return now.Sub(t) >= crashWindow }), now)
	if len(c.at) >= crashLimit && !c.crashing {
		c.crashing = true
		r.log.Warn("a module keeps crashing: it shows as failed until it has run for 10 minutes",
			zap.String("module", id), zap.Int("restarts", len(c.at)), zap.Duration("within", crashWindow))
	}
}

// settleCrashes runs when every container of module id runs: once none restarted for crashWindow, its crash loop
// is over.
func (r *Runtime) settleCrashes(id string, now time.Time) {
	r.sup.crashMu.Lock()
	defer r.sup.crashMu.Unlock()
	c := r.sup.crashes[id]
	if c == nil {
		return
	}
	c.at = slices.DeleteFunc(c.at, func(t time.Time) bool { return now.Sub(t) >= crashWindow })
	if len(c.at) > 0 {
		return
	}
	if c.crashing {
		r.log.Info("a module that kept crashing has run for 10 minutes", zap.String("module", id))
	}
	delete(r.sup.crashes, id)
}

// forgetCrashes starts module id's count over: it was started, stopped, swapped or removed.
func (r *Runtime) forgetCrashes(id string) {
	r.sup.crashMu.Lock()
	defer r.sup.crashMu.Unlock()
	delete(r.sup.crashes, id)
}

// Crashing tells whether module id crash-loops: crashLimit restarts within crashWindow, until it has run for
// crashWindow without one (jobs.CrashReporter). It only reads the supervisor's count; it never calls Docker.
func (r *Runtime) Crashing(id string) bool {
	r.sup.crashMu.Lock()
	defer r.sup.crashMu.Unlock()
	c := r.sup.crashes[id]
	return c != nil && c.crashing
}

// ranLong tells whether the stopped container ran for backoffReset before it stopped.
func (r *Runtime) ranLong(ctx context.Context, id string) bool {
	res, err := r.h.docker.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil || res.Container.State == nil {
		return false
	}
	started, err1 := time.Parse(time.RFC3339Nano, res.Container.State.StartedAt)
	finished, err2 := time.Parse(time.RFC3339Nano, res.Container.State.FinishedAt)
	return err1 == nil && err2 == nil && finished.Sub(started) >= backoffReset
}
