package runtime

// The resources of the hub for the superadmin's «Ресурсы» page (GET /v1/resources, GET /v1/resources/disk,
// POST /v1/disk/clean): the Sampler reads the memory and CPU of the machine and of every container of the hub, every
// 10 s and every 2 s while someone watches, and keeps an hour of it per container in memory (nothing is stored); it
// measures the disk every 5 minutes (disk.go) and runs the clean job's work (clean.go).
//
// The hub's containers are the stack's (family-hub.stack: the modules' main, process, database and worker
// containers and the tunnel daemon; never the one-shot firewall and DNS helpers or a sandbox), the module builder,
// and every container of the hub's own compose project, the com.docker.compose.project of FD_HUB_CONTAINER.
//
// Memory is what a container holds without its droppable file cache: cgroup memory.current − (file − shmem)
// (Docker's memory_stats.usage − (stats.file − stats.shmem)), with that cache apart; tmpfs and /dev/shm count as
// memory, since the kernel cannot drop them (honestMemory). CPU is a share of the whole machine: the
// difference of cpu_usage.total_usage between two samples over that of system_cpu_usage.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/build"
)

// Defaults of SamplerConfig.
const (
	SampleEvery     = 10 * time.Second // the background sampling
	SampleWatched   = 2 * time.Second  // while watched
	WatchWindow     = 30 * time.Second // a GET /v1/resources?watch=1 keeps the sampling fast this long
	HistoryStep     = 10 * time.Second // one point of a container's history
	HistoryWindow   = time.Hour
	DiskEvery       = 5 * time.Minute // the background disk measure
	DiskAtMostEvery = time.Minute     // a measure on demand: at most this often
	statsParallel   = 8
	statsTimeout    = 5 * time.Second
	labelCompose    = "com.docker.compose.project"
	labelService    = "com.docker.compose.service"
	tunnelWireGuard = "wireguard" // the Tunnel of the deployer's tunnel daemon
	roleBuilder     = "builder"   // the module builder's family-hub.role (internal/deployer/build)
)

// SamplerConfig configures a Sampler; zero values take the defaults.
type SamplerConfig struct {
	ProcRoot     string // /proc; the host's meminfo and stat
	Builder      string // the module builder's container: build.DefaultBuilder
	BuilderImage string // its image: build.DefaultBuildKitImage
	Every        time.Duration
	WatchedEvery time.Duration
	WatchFor     time.Duration
	DiskEvery    time.Duration
	DiskMin      time.Duration
	// Statfs reads the file system of a folder; unix statfs when nil.
	Statfs func(path string) (deployapi.DiskTotals, error)
	Now    func() time.Time
}

func (c SamplerConfig) withDefaults() SamplerConfig {
	c.ProcRoot = cmp.Or(c.ProcRoot, "/proc")
	c.Builder = cmp.Or(c.Builder, build.DefaultBuilder)
	c.BuilderImage = cmp.Or(c.BuilderImage, build.DefaultBuildKitImage)
	c.Every = cmp.Or(c.Every, SampleEvery)
	c.WatchedEvery = cmp.Or(c.WatchedEvery, SampleWatched)
	c.WatchFor = cmp.Or(c.WatchFor, WatchWindow)
	c.DiskEvery = cmp.Or(c.DiskEvery, DiskEvery)
	c.DiskMin = cmp.Or(c.DiskMin, DiskAtMostEvery)
	if c.Statfs == nil {
		c.Statfs = statfs
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return c
}

// Sampler samples the hub's resources; see the top of this file.
type Sampler struct {
	h   *Host
	cfg SamplerConfig
	log *zap.Logger

	sampleMu sync.Mutex // one sample at a time; guards the fields below it
	prevCPU  map[string]cpuSample
	prevHost *cpuTimes
	started  map[string]startRead // a container's start, by id
	cpus     int
	failing  bool // the last sample failed: its warning is logged once per streak

	projectMu sync.Mutex
	project   string // the hub's compose project, once found (hubProject)

	mu        sync.Mutex // guards what the API reads
	latest    deployapi.Resources
	sampled   bool
	rings     map[string]*ring // by container name, so a module's history outlives a restart
	watchedAt time.Time

	disk      *deployapi.Disk      // under mu: the last measure
	cleanJob  string               // under mu: the clean job that runs
	lastClean *deployapi.CleanDone // under mu: the last clean that ended

	diskMu      sync.Mutex                 // one disk measure at a time
	diskRun     chan struct{}              // under mu: closed when the background measure in flight ends; nil when none runs
	diskTried   time.Time                  // under mu: when the last background measure started
	diskFailing bool                       // under mu: the last background measure failed; its warning is logged once per streak
	life        context.Context            // the Sampler's own context, which the background disk measures run on
	bg          sync.WaitGroup             // the background disk measures
	cleanMu     sync.Mutex                 // one clean at a time
	versions    func() map[string][]string // the tags of each module's current and previous version (jobs.Runner)

	poke   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
}

type cpuSample struct{ total, system uint64 }

// NewSampler returns a Sampler over h; Start runs it in the background.
func NewSampler(h *Host, cfg SamplerConfig, log *zap.Logger) *Sampler {
	if log == nil {
		log = zap.NewNop()
	}
	return &Sampler{
		h: h, cfg: cfg.withDefaults(), log: log,
		prevCPU: map[string]cpuSample{}, started: map[string]startRead{}, rings: map[string]*ring{},
		poke: make(chan struct{}, 1), versions: func() map[string][]string { return nil }, life: context.Background(),
	}
}

// SetModules gives the Sampler the tags of each module's current and previous image, which the clean job keeps:
// jobs.Runner.KeptImages. Call it before Start.
func (s *Sampler) SetModules(versions func() map[string][]string) { s.versions = versions }

// Start samples in the background until Stop.
func (s *Sampler) Start(context.Context) error {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.done = cancel, make(chan struct{})
	s.mu.Lock()
	s.life = ctx
	s.mu.Unlock()
	go func() {
		defer close(s.done)
		var wg sync.WaitGroup
		wg.Go(func() { s.loop(ctx) })
		wg.Go(func() { s.diskLoop(ctx) })
		wg.Wait()
	}()
	return nil
}

// Stop ends the background sampling and waits for it.
func (s *Sampler) Stop(context.Context) error {
	if s.cancel != nil {
		s.cancel()
		<-s.done
	}
	s.bg.Wait()
	return nil
}

func (s *Sampler) loop(ctx context.Context) {
	for {
		if err := s.sample(ctx); err != nil && ctx.Err() == nil {
			s.warn(&s.failing, "sample the resources", err)
		} else {
			s.failing = false
		}
		t := time.NewTimer(s.interval())
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-s.poke:
			t.Stop()
		}
	}
}

func (s *Sampler) warn(streak *bool, what string, err error) {
	if !*streak {
		s.log.Warn(what+"; retrying", zap.Error(err))
	}
	*streak = true
}

// watched reports whether the resources were asked for with watch within WatchFor.
func (s *Sampler) watched() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.watchedAt.IsZero() && s.cfg.Now().Sub(s.watchedAt) < s.cfg.WatchFor
}

func (s *Sampler) interval() time.Duration {
	if s.watched() {
		return s.cfg.WatchedEvery
	}
	return s.cfg.Every
}

// Resources is GET /v1/resources: the latest sample, with each container's last hour when history is set. A call with
// watch (a page that shows the numbers live) keeps the sampling fast for WatchFor; one without (the hub's alert
// checks) leaves the pace as it is. Before the first background sample it samples at once.
func (s *Sampler) Resources(ctx context.Context, history, watch bool) (deployapi.Resources, error) {
	s.mu.Lock()
	wasWatched := !s.watchedAt.IsZero() && s.cfg.Now().Sub(s.watchedAt) < s.cfg.WatchFor
	if watch {
		s.watchedAt = s.cfg.Now()
	}
	sampled := s.sampled
	s.mu.Unlock()
	if !sampled {
		if err := s.sample(ctx); err != nil {
			return deployapi.Resources{}, err
		}
	}
	if watch && !wasWatched {
		select { // the loop switches to the fast interval now, not after its slow one
		case s.poke <- struct{}{}:
		default:
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.latest
	out.IntervalS = int(s.interval0().Seconds())
	out.Containers = slices.Clone(s.latest.Containers)
	for i := range out.Containers {
		c := &out.Containers[i]
		r := s.rings[c.Name]
		if r == nil {
			continue
		}
		c.PeakMem1h, c.PeakCPU1h = r.peaks(s.cfg.Now())
		if history {
			c.History = r.history(s.cfg.Now())
		}
	}
	return out, nil
}

// interval0 is interval with s.mu held.
func (s *Sampler) interval0() time.Duration {
	if !s.watchedAt.IsZero() && s.cfg.Now().Sub(s.watchedAt) < s.cfg.WatchFor {
		return s.cfg.WatchedEvery
	}
	return s.cfg.Every
}

// hubContainer is a running container of the hub, as sample reads it.
type hubContainer struct {
	id  string
	res deployapi.ContainerResources // its name, group and role
}

// hubContainers lists the hub's running containers: the stack's, the module builder and the hub's compose project.
func (s *Sampler) hubContainers(ctx context.Context) ([]hubContainer, error) {
	var out []hubContainer
	seen := map[string]bool{}
	add := func(c container.Summary, res deployapi.ContainerResources) {
		if seen[c.ID] {
			return
		}
		seen[c.ID] = true
		res.Name = strings.TrimPrefix(firstName(c.Names), "/")
		out = append(out, hubContainer{id: c.ID, res: res})
	}
	stack, err := s.h.known()
	if err != nil {
		return nil, err
	}
	if stack != "" {
		res, err := s.h.docker.ContainerList(ctx, client.ContainerListOptions{
			Filters: make(client.Filters).Add("label", LabelStack+"="+stack),
		})
		if err != nil {
			return nil, fmt.Errorf("list containers: %w", err)
		}
		for _, c := range res.Items {
			if r, ok := stackRole(c.Labels); ok {
				add(c, r)
			}
		}
	}
	res, err := s.h.docker.ContainerList(ctx, client.ContainerListOptions{
		Filters: make(client.Filters).Add("label", LabelRole+"="+roleBuilder),
	})
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	for _, c := range res.Items {
		if strings.TrimPrefix(firstName(c.Names), "/") == s.cfg.Builder {
			add(c, deployapi.ContainerResources{Group: deployapi.GroupCore, Role: deployapi.RoleBuilder})
		}
	}
	compose, err := s.composeContainers(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range compose {
		add(c, deployapi.ContainerResources{Group: deployapi.GroupCore, Role: deployapi.RoleService,
			Service: cmp.Or(c.Labels[labelService], strings.TrimPrefix(firstName(c.Names), "/"))})
	}
	slices.SortFunc(out, func(a, b hubContainer) int { return strings.Compare(a.res.Name, b.res.Name) })
	return out, nil
}

// stackRole is a stack container's place on the page; false for the one-shot helpers, sandboxes and the unknown.
func stackRole(l map[string]string) (deployapi.ContainerResources, bool) {
	if l[LabelSandbox] != "" {
		return deployapi.ContainerResources{}, false
	}
	m := deployapi.ContainerResources{Group: deployapi.GroupModule, Module: l[LabelModule]}
	switch l[LabelRole] {
	case RoleMain:
		m.Role = deployapi.RoleMain
	case RoleProcess:
		m.Role, m.Process = deployapi.RoleProcess, l[LabelProcess]
	case RoleDB:
		m.Role = deployapi.RoleDB
	case RoleWorker:
		m.Role, m.Worker = deployapi.RoleWorker, l[LabelWorkerID]
	case RoleTunnel:
		return deployapi.ContainerResources{Group: deployapi.GroupCore, Role: deployapi.RoleTunnel, Tunnel: tunnelWireGuard}, true
	default:
		return deployapi.ContainerResources{}, false
	}
	return m, m.Module != ""
}

// composeContainers lists the running containers of the hub's compose project: that of FD_HUB_CONTAINER. Without
// a compose label it is the hub's container alone; without FD_HUB_CONTAINER, nothing.
func (s *Sampler) composeContainers(ctx context.Context) ([]container.Summary, error) {
	if s.h.cfg.Hub == "" {
		return nil, nil
	}
	project, err := s.hubProject(ctx)
	if err != nil {
		return nil, err
	}
	if project == "" {
		res, err := s.h.docker.ContainerInspect(ctx, s.h.cfg.Hub, client.ContainerInspectOptions{})
		switch {
		case cerrdefs.IsNotFound(err):
			return nil, nil // the hub's container is being made again
		case err != nil:
			return nil, fmt.Errorf("inspect the hub's container: %w", err)
		}
		c := res.Container
		if c.State == nil || !c.State.Running {
			return nil, nil
		}
		return []container.Summary{{ID: c.ID, Names: []string{c.Name}}}, nil
	}
	res, err := s.h.docker.ContainerList(ctx, client.ContainerListOptions{
		Filters: make(client.Filters).Add("label", labelCompose+"="+project),
	})
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	return res.Items, nil
}

// sample reads the machine and every container of the hub once.
func (s *Sampler) sample(ctx context.Context) error {
	s.sampleMu.Lock()
	defer s.sampleMu.Unlock()
	now := s.cfg.Now()
	host, err := s.host(ctx)
	if err != nil {
		return err
	}
	cs, err := s.hubContainers(ctx)
	if err != nil {
		return err
	}
	stats := make([]*container.StatsResponse, len(cs))
	sem := make(chan struct{}, statsParallel)
	var wg sync.WaitGroup
	for i, c := range cs {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			st, err := s.stats(ctx, c.id)
			if err != nil {
				s.log.Debug("read a container's stats", zap.String("container", c.res.Name), zap.Error(err))
				return // it stopped meanwhile: left out
			}
			stats[i] = st
		})
	}
	wg.Wait()

	out := deployapi.Resources{SampledAt: now.UTC(), Host: host}
	alive := map[string]bool{}
	for i, c := range cs {
		st := stats[i]
		if st == nil {
			continue
		}
		alive[c.id] = true
		r := c.res
		r.Mem, r.MemCache = honestMemory(st.MemoryStats)
		r.MemLimit = st.MemoryStats.Limit
		cur := cpuSample{total: st.CPUStats.CPUUsage.TotalUsage, system: st.CPUStats.SystemUsage}
		if prev, ok := s.prevCPU[c.id]; ok {
			switch {
			case cur.total < prev.total: // its CPU counter went back: restarted with the same id (docker restart)
				delete(s.started, c.id)
			case cur.system > prev.system:
				r.CPU = clampPercent(float64(cur.total-prev.total) / float64(cur.system-prev.system) * 100)
			}
		}
		s.prevCPU[c.id] = cur
		r.StartedAt = s.startedAt(ctx, c.id)
		out.Containers = append(out.Containers, r)
	}
	for id := range s.prevCPU {
		if !alive[id] {
			delete(s.prevCPU, id)
			delete(s.started, id)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for _, c := range out.Containers {
		seen[c.Name] = true
		r := s.rings[c.Name]
		if r == nil {
			r = &ring{}
			s.rings[c.Name] = r
		}
		r.add(now, c.Mem, c.CPU)
	}
	for name, r := range s.rings {
		if !seen[name] && r.stale(now) {
			delete(s.rings, name)
		}
	}
	s.latest, s.sampled = out, true
	return nil
}

// honestMemory is what the container holds without its page cache, and that cache. The cache is the file pages
// that are not shared memory: cgroup v2's file includes shmem (tmpfs, /dev/shm), which the kernel cannot drop, so
// mem = usage − (file − shmem) and cache = file − shmem. cgroup v1 has total_cache and total_shmem; without
// total_shmem the cache is total_inactive_file, the part the kernel reclaims first.
func honestMemory(m container.MemoryStats) (mem, cache uint64) {
	stat := func(keys ...string) (uint64, bool) {
		for _, k := range keys {
			if v, ok := m.Stats[k]; ok {
				return v, true
			}
		}
		return 0, false
	}
	if file, ok := stat("file"); ok { // cgroup v2
		shmem, _ := stat("shmem")
		cache = file - min(shmem, file)
	} else if total, ok := stat("total_cache", "cache"); ok { // cgroup v1
		if shmem, ok := stat("total_shmem", "shmem"); ok {
			cache = total - min(shmem, total)
		} else {
			cache, _ = stat("total_inactive_file", "inactive_file")
		}
	}
	cache = min(cache, m.Usage)
	return m.Usage - cache, cache
}

func (s *Sampler) stats(ctx context.Context, id string) (*container.StatsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, statsTimeout)
	defer cancel()
	res, err := s.h.docker.ContainerStats(ctx, id, client.ContainerStatsOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	var st container.StatsResponse
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&st); err != nil {
		return nil, err
	}
	if st.Read.IsZero() && st.MemoryStats.Usage == 0 && st.CPUStats.SystemUsage == 0 {
		return nil, fmt.Errorf("container %s does not run", shortID(id))
	}
	return &st, nil
}

// startRead is a container's start and when it was inspected.
type startRead struct{ at, read time.Time }

// startRecheck is how long a container's start is trusted: a docker restart keeps the id, so it is inspected again
// after this long, and at once when its CPU counter goes back (sample).
const startRecheck = time.Minute

// startedAt is when the container started, inspected once per container id and startRecheck.
func (s *Sampler) startedAt(ctx context.Context, id string) time.Time {
	now := s.cfg.Now()
	if st, ok := s.started[id]; ok && now.Sub(st.read) < startRecheck {
		return st.at
	}
	res, err := s.h.docker.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil || res.Container.State == nil {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, res.Container.State.StartedAt)
	if t.Year() < 2000 {
		t = time.Time{}
	}
	s.started[id] = startRead{at: t.UTC(), read: now}
	return t.UTC()
}

// host reads the machine's memory and CPU from /proc and its cores from Docker.
func (s *Sampler) host(ctx context.Context) (deployapi.HostResources, error) {
	data, err := os.ReadFile(filepath.Join(s.cfg.ProcRoot, "meminfo"))
	if err != nil {
		return deployapi.HostResources{}, err
	}
	mi, err := parseMemInfo(data)
	if err != nil {
		return deployapi.HostResources{}, err
	}
	data, err = os.ReadFile(filepath.Join(s.cfg.ProcRoot, "stat"))
	if err != nil {
		return deployapi.HostResources{}, err
	}
	ct, err := parseProcStat(data)
	if err != nil {
		return deployapi.HostResources{}, err
	}
	h := deployapi.HostResources{MemTotal: mi.Total, MemUsed: mi.Total - mi.Available}
	if s.prevHost != nil {
		h.CPU = cpuPercent(*s.prevHost, ct)
	}
	s.prevHost = &ct
	if s.cpus == 0 {
		info, err := s.h.docker.Info(ctx, client.InfoOptions{})
		if err != nil {
			return deployapi.HostResources{}, fmt.Errorf("docker info: %w", err)
		}
		s.cpus = info.Info.NCPU
	}
	h.CPUs = s.cpus
	return h, nil
}

// ring is a container's last hour, one point per HistoryStep: the highest memory and CPU sampled in it.
type ring struct {
	points []point
}

type point struct {
	at  time.Time // the step's start
	mem uint64
	cpu float64
}

func (r *ring) add(now time.Time, mem uint64, cpu float64) {
	at := now.Truncate(HistoryStep)
	if n := len(r.points); n > 0 && r.points[n-1].at.Equal(at) {
		p := &r.points[n-1]
		p.mem, p.cpu = max(p.mem, mem), max(p.cpu, cpu)
	} else {
		r.points = append(r.points, point{at: at, mem: mem, cpu: cpu})
	}
	r.trim(now)
}

// trim drops what is older than HistoryWindow.
func (r *ring) trim(now time.Time) {
	cut := now.Add(-HistoryWindow)
	i := 0
	for i < len(r.points) && !r.points[i].at.After(cut) {
		i++
	}
	if i > 0 {
		r.points = slices.Delete(r.points, 0, i)
	}
}

// stale reports whether the ring holds nothing of the last hour.
func (r *ring) stale(now time.Time) bool {
	r.trim(now)
	return len(r.points) == 0
}

func (r *ring) peaks(now time.Time) (uint64, float64) {
	r.trim(now)
	var m uint64
	var c float64
	for _, p := range r.points {
		m, c = max(m, p.mem), max(c, p.cpu)
	}
	return m, c
}

func (r *ring) history(now time.Time) *deployapi.History {
	r.trim(now)
	h := &deployapi.History{StepS: int(HistoryStep.Seconds()), Mem: make([]uint64, 0, len(r.points)),
		CPU: make([]float64, 0, len(r.points))}
	for _, p := range r.points {
		h.Mem = append(h.Mem, p.mem)
		h.CPU = append(h.CPU, p.cpu)
	}
	return h
}
