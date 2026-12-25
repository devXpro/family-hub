package runtime

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployapi"
)

func TestParseMemInfo(t *testing.T) {
	m, err := parseMemInfo([]byte("MemTotal:        8131760 kB\nMemFree:  100 kB\nMemAvailable:    6291456 kB\n"))
	require.NoError(t, err)
	assert.Equal(t, memInfo{Total: 8131760 * 1024, Available: 6291456 * 1024}, m)

	_, err = parseMemInfo([]byte("MemTotal: 1 kB\n"))
	assert.Error(t, err, "without MemAvailable there is no honest used")
}

func TestParseProcStat(t *testing.T) {
	// user nice system idle iowait irq softirq steal guest guest_nice
	a, err := parseProcStat([]byte("cpu  100 0 50 800 50 0 0 0 30 0\ncpu0 1 2 3 4\n"))
	require.NoError(t, err)
	assert.Equal(t, cpuTimes{Busy: 150, Total: 1000}, a, "idle and iowait are not busy; guest is inside user")
	b, err := parseProcStat([]byte("cpu  200 0 100 1500 100 0 0 0 0 0\n"))
	require.NoError(t, err)
	assert.InDelta(t, 150.0/900*100, cpuPercent(a, b), 0.001)
	assert.Zero(t, cpuPercent(b, a), "a counter that went back is no load")
	_, err = parseProcStat([]byte("intr 1 2\n"))
	assert.Error(t, err)
}

// clock is a settable clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// resEnv is a Sampler over the fake Docker, a fake /proc and a stack folder, with the hub's stack "s1".
type resEnv struct {
	d     *fakeDocker
	h     *Host
	s     *Sampler
	clk   *clock
	proc  string
	stack string
}

func newResEnv(t *testing.T) *resEnv {
	t.Helper()
	e := &resEnv{d: newFakeDocker(), clk: &clock{t: time.Date(2026, 12, 25, 5, 30, 0, 0, time.UTC)},
		proc: t.TempDir(), stack: t.TempDir()}
	h, err := NewHost(Config{StackDir: e.stack, Hub: "fh-hub"}, e.d, zap.NewNop())
	require.NoError(t, err)
	h.stack = "s1"
	e.h = h
	e.d.res().ncpu = 4
	e.setProc(t, 8<<30, 6<<30, "cpu  100 0 0 900 0 0 0 0 0 0\n")
	e.s = NewSampler(h, SamplerConfig{ProcRoot: e.proc, Now: e.clk.now,
		Statfs: func(string) (deployapi.DiskTotals, error) {
			return deployapi.DiskTotals{Total: 100 << 30, Used: 60 << 30, Free: 35 << 30, Reserved: 5 << 30}, nil
		}}, zap.NewNop())
	t.Cleanup(e.s.bg.Wait) // a disk measure a test started ends before its folders go
	return e
}

// disk measures the disk in the background, as the loop does, waits for it and reads it.
func (e *resEnv) disk(t *testing.T) (deployapi.Disk, error) {
	t.Helper()
	e.s.mu.Lock()
	done := e.s.startDisk()
	e.s.mu.Unlock()
	<-done
	return e.s.Disk(t.Context())
}

func (e *resEnv) setProc(t *testing.T, total, avail uint64, stat string) {
	t.Helper()
	mi := []byte("MemTotal: " + itoa(total/1024) + " kB\nMemAvailable: " + itoa(avail/1024) + " kB\n")
	require.NoError(t, os.WriteFile(filepath.Join(e.proc, "meminfo"), mi, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(e.proc, "stat"), []byte(stat), 0o600))
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

// stats is a sample of a container: usage with file cache, the limit, and the CPU counters.
func stats(usage, file, limit, cpuTotal, system uint64) container.StatsResponse {
	return container.StatsResponse{
		Read:        time.Now(),
		MemoryStats: container.MemoryStats{Usage: usage, Limit: limit, Stats: map[string]uint64{"file": file, "anon": usage - file}},
		CPUStats:    container.CPUStats{CPUUsage: container.CPUUsage{TotalUsage: cpuTotal}, SystemUsage: system},
	}
}

// hubStack adds what runs on a hub: its compose services, the module builder, a module with a process, a database
// and a worker, the tunnel daemon, and what is not the hub's.
func (e *resEnv) hubStack() {
	compose := func(svc string) map[string]string {
		return map[string]string{labelCompose: "family-hub", labelService: svc}
	}
	e.d.addContainer("fh-hub", compose("hub"))
	e.d.addContainer("fh-mongo", compose("mongo"))
	e.d.addContainer("fh-deployer", compose("deployer"))
	e.d.addContainer("fh-modules", map[string]string{LabelRole: roleBuilder})
	mod := func(role string, extra ...string) map[string]string {
		l := map[string]string{LabelStack: "s1", LabelModule: "librus", LabelRole: role}
		for i := 0; i+1 < len(extra); i += 2 {
			l[extra[i]] = extra[i+1]
		}
		return l
	}
	e.d.addContainer("fh-mod-librus", mod(RoleMain))
	e.d.addContainer("fh-mod-librus_worker", mod(RoleProcess, LabelProcess, "worker"))
	e.d.addContainer("fh-mod-librus.db", mod(RoleDB))
	e.d.addContainer("fh-mod-librus.w-0123456789abcdef", mod(RoleWorker, LabelWorkerID, "w-0123456789abcdef"))
	e.d.addContainer("fh-tunnel-s1", map[string]string{LabelStack: "s1", LabelRole: RoleTunnel})
	// Not the hub's: a firewall helper, a sandbox, another stack's module, another compose project, another builder.
	e.d.addContainer("fh-firewall-1", map[string]string{LabelStack: "s1", LabelRole: RoleFirewall})
	e.d.addContainer("fh-sbx-run1", map[string]string{LabelStack: "s1", LabelModule: "librus", LabelRole: RoleMain,
		LabelSandbox: "run1"})
	e.d.addContainer("fh-mod-other", map[string]string{LabelStack: "s2", LabelModule: "other", LabelRole: RoleMain})
	e.d.addContainer("pushrelay", map[string]string{labelCompose: "pushrelay", labelService: "relay"})
	e.d.addContainer("buildx_buildkit_default", map[string]string{LabelRole: roleBuilder})
}

func names(r deployapi.Resources) map[string]deployapi.ContainerResources {
	out := map[string]deployapi.ContainerResources{}
	for _, c := range r.Containers {
		out[c.Name] = c
	}
	return out
}

func TestSamplerFindsTheHubsContainers(t *testing.T) {
	e := newResEnv(t)
	e.hubStack()
	r, err := e.s.Resources(t.Context(), false, false)
	require.NoError(t, err)
	got := names(r)
	assert.Len(t, got, 9, "the compose services, the builder, the module's four and the tunnel daemon: %v", got)
	want := map[string]deployapi.ContainerResources{
		"fh-hub":        {Group: deployapi.GroupCore, Role: deployapi.RoleService, Service: "hub"},
		"fh-mongo":      {Group: deployapi.GroupCore, Role: deployapi.RoleService, Service: "mongo"},
		"fh-deployer":   {Group: deployapi.GroupCore, Role: deployapi.RoleService, Service: "deployer"},
		"fh-modules":    {Group: deployapi.GroupCore, Role: deployapi.RoleBuilder},
		"fh-tunnel-s1":  {Group: deployapi.GroupCore, Role: deployapi.RoleTunnel, Tunnel: "wireguard"},
		"fh-mod-librus": {Group: deployapi.GroupModule, Module: "librus", Role: deployapi.RoleMain},
		"fh-mod-librus_worker": {Group: deployapi.GroupModule, Module: "librus", Role: deployapi.RoleProcess,
			Process: "worker"},
		"fh-mod-librus.db": {Group: deployapi.GroupModule, Module: "librus", Role: deployapi.RoleDB},
		"fh-mod-librus.w-0123456789abcdef": {Group: deployapi.GroupModule, Module: "librus", Role: deployapi.RoleWorker,
			Worker: "w-0123456789abcdef"},
	}
	for name, w := range want {
		g := got[name]
		assert.Equal(t, w, deployapi.ContainerResources{Group: g.Group, Module: g.Module, Role: g.Role,
			Process: g.Process, Worker: g.Worker, Service: g.Service, Tunnel: g.Tunnel}, name)
	}
	assert.Equal(t, 4, r.Host.CPUs)
	assert.Equal(t, uint64(8<<30), r.Host.MemTotal)
	assert.Equal(t, uint64(2<<30), r.Host.MemUsed, "total − available")
}

func TestSamplerHonestMemoryAndCPUDeltas(t *testing.T) {
	e := newResEnv(t)
	e.hubStack()
	// The builder holds 1.4 GiB of build cache in its 1.6 GiB.
	e.d.setStats("fh-modules", stats(1600<<20, 1400<<20, 2<<30, 1_000, 100_000))
	e.d.setStats("fh-hub", stats(30<<20, 2<<20, 256<<20, 5_000, 100_000))
	require.NoError(t, e.s.sample(t.Context()))
	r, err := e.s.Resources(t.Context(), false, false)
	require.NoError(t, err)
	b := names(r)["fh-modules"]
	assert.Equal(t, uint64(200<<20), b.Mem, "usage − file")
	assert.Equal(t, uint64(1400<<20), b.MemCache)
	assert.Equal(t, uint64(2<<30), b.MemLimit)
	assert.Zero(t, b.CPU, "no CPU before a second sample")

	// 10 s later: the hub used 2 % of the machine's time; the host 25 %.
	e.clk.add(10 * time.Second)
	e.d.setStats("fh-modules", stats(1600<<20, 1400<<20, 2<<30, 1_000, 1_100_000))
	e.d.setStats("fh-hub", stats(40<<20, 2<<20, 256<<20, 25_000, 1_100_000))
	e.setProc(t, 8<<30, 6<<30, "cpu  350 0 0 1650 0 0 0 0 0 0\n")
	require.NoError(t, e.s.sample(t.Context()))
	r, err = e.s.Resources(t.Context(), true, false)
	require.NoError(t, err)
	h := names(r)["fh-hub"]
	assert.InDelta(t, 2.0, h.CPU, 0.0001, "Δ total_usage / Δ system_cpu_usage: a share of the whole machine")
	assert.Zero(t, names(r)["fh-modules"].CPU)
	assert.InDelta(t, 25.0, r.Host.CPU, 0.0001)
	assert.Equal(t, uint64(38<<20), h.Mem)
	assert.Equal(t, uint64(38<<20), h.PeakMem1h)
	assert.InDelta(t, 2.0, h.PeakCPU1h, 0.0001)
	require.NotNil(t, h.History)
	assert.Equal(t, 10, h.History.StepS)
	assert.Equal(t, []uint64{28 << 20, 38 << 20}, h.History.Mem, "oldest first")
	assert.Len(t, h.History.CPU, 2)
}

// Shared memory (tmpfs, /dev/shm) is in cgroup v2's file but the kernel cannot drop it: a browser worker holding
// 1 GiB in /dev/shm holds it, while the builder's page cache stays out.
func TestSamplerCountsSharedMemory(t *testing.T) {
	e := newResEnv(t)
	e.hubStack()
	w := stats(1200<<20, 1100<<20, 2<<30, 0, 0)
	w.MemoryStats.Stats["shmem"] = 1 << 30
	e.d.setStats("fh-mod-librus.w-0123456789abcdef", w)
	e.d.setStats("fh-modules", stats(1600<<20, 1400<<20, 2<<30, 0, 0))
	require.NoError(t, e.s.sample(t.Context()))
	r, err := e.s.Resources(t.Context(), false, false)
	require.NoError(t, err)
	wk := names(r)["fh-mod-librus.w-0123456789abcdef"]
	assert.Equal(t, uint64(1124<<20), wk.Mem, "usage − (file − shmem): the shared memory counts")
	assert.Equal(t, uint64(76<<20), wk.MemCache, "file − shmem")
	assert.Equal(t, uint64(200<<20), names(r)["fh-modules"].Mem, "the builder's page cache stays out")
}

func TestHonestMemoryCgroupV1(t *testing.T) {
	m := func(stats map[string]uint64) container.MemoryStats {
		return container.MemoryStats{Usage: 1000, Stats: stats}
	}
	mem, cache := honestMemory(m(map[string]uint64{"total_cache": 600, "total_shmem": 400, "total_inactive_file": 50}))
	assert.Equal(t, [2]uint64{800, 200}, [2]uint64{mem, cache}, "total_cache − total_shmem")
	mem, cache = honestMemory(m(map[string]uint64{"total_cache": 600, "total_inactive_file": 150}))
	assert.Equal(t, [2]uint64{850, 150}, [2]uint64{mem, cache}, "without shmem: usage − total_inactive_file")
	mem, cache = honestMemory(m(map[string]uint64{"file": 300, "shmem": 500}))
	assert.Equal(t, [2]uint64{1000, 0}, [2]uint64{mem, cache}, "clamped")
	mem, cache = honestMemory(m(map[string]uint64{"file": 3000}))
	assert.Equal(t, [2]uint64{0, 1000}, [2]uint64{mem, cache}, "never below zero")
}

func TestSamplerHistoryAndPeaksKeepAnHour(t *testing.T) {
	e := newResEnv(t)
	e.d.addContainer("fh-hub", map[string]string{labelCompose: "family-hub", labelService: "hub"})
	var cpu uint64
	for i := range 400 { // 400 samples, 10 s apart: more than an hour
		mem := uint64(10<<20) + uint64(i)
		if i == 5 {
			mem = 500 << 20 // a peak that leaves the window
		}
		cpu += 1000
		e.d.setStats("fh-hub", stats(mem, 0, 256<<20, cpu, uint64(i+1)*100_000))
		require.NoError(t, e.s.sample(t.Context()))
		e.clk.add(10 * time.Second)
	}
	e.clk.add(-10 * time.Second)
	r, err := e.s.Resources(t.Context(), true, false)
	require.NoError(t, err)
	h := names(r)["fh-hub"]
	assert.Len(t, h.History.Mem, 360, "one hour of 10 s steps")
	assert.Equal(t, uint64(10<<20)+399, h.PeakMem1h, "the peak of an hour ago is gone")
	assert.InDelta(t, 1.0, h.PeakCPU1h, 0.0001)

	// Two samples in one step count once, with their highest.
	e.clk.add(10 * time.Second)
	e.clk.t = e.clk.t.Truncate(HistoryStep)
	e.d.setStats("fh-hub", stats(900<<20, 0, 256<<20, cpu+1000, 401*100_000))
	require.NoError(t, e.s.sample(t.Context()))
	e.clk.add(2 * time.Second)
	e.d.setStats("fh-hub", stats(20<<20, 0, 256<<20, cpu+2000, 402*100_000))
	require.NoError(t, e.s.sample(t.Context()))
	r, err = e.s.Resources(t.Context(), true, false)
	require.NoError(t, err)
	h = names(r)["fh-hub"]
	assert.Len(t, h.History.Mem, 360)
	assert.Equal(t, uint64(900<<20), h.History.Mem[359])
	assert.Equal(t, uint64(20<<20), h.Mem)
}

func TestSamplerIsFastWhileWatched(t *testing.T) {
	e := newResEnv(t)
	assert.Equal(t, SampleEvery, e.s.interval(), "nobody watches")
	r, err := e.s.Resources(t.Context(), true, false)
	require.NoError(t, err)
	assert.Equal(t, 10, r.IntervalS, "a call without watch (the hub's alert check) is no watcher")
	assert.Equal(t, SampleEvery, e.s.interval())
	select {
	case <-e.s.poke:
		t.Fatal("a call without watch leaves the loop at its pace")
	default:
	}
	r, err = e.s.Resources(t.Context(), false, true)
	require.NoError(t, err)
	assert.Equal(t, 2, r.IntervalS)
	assert.Equal(t, SampleWatched, e.s.interval())
	select {
	case <-e.s.poke:
	default:
		t.Fatal("the first call pokes the loop out of its slow wait")
	}
	e.clk.add(20 * time.Second)
	_, err = e.s.Resources(t.Context(), true, false)
	require.NoError(t, err)
	e.clk.add(9 * time.Second)
	assert.Equal(t, SampleWatched, e.s.interval())
	e.clk.add(2 * time.Second)
	assert.Equal(t, SampleEvery, e.s.interval(), "30 s after the last watching call it is slow again")
}

// docker restart keeps the container's id: its start is read again when its CPU counter goes back.
func TestSamplerReadsTheStartAgainAfterARestart(t *testing.T) {
	e := newResEnv(t)
	e.d.addContainer("fh-hub", map[string]string{labelCompose: "family-hub", labelService: "hub"})
	first := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC)
	setStarted := func(at time.Time) {
		e.d.mu.Lock()
		defer e.d.mu.Unlock()
		e.d.containerLocked("fh-hub").started = at
	}
	setStarted(first)
	e.d.setStats("fh-hub", stats(10<<20, 0, 256<<20, 50_000_000, 1_000_000))
	require.NoError(t, e.s.sample(t.Context()))
	e.d.setStats("fh-hub", stats(10<<20, 0, 256<<20, 60_000_000, 2_000_000))
	require.NoError(t, e.s.sample(t.Context()))
	r, err := e.s.Resources(t.Context(), false, false)
	require.NoError(t, err)
	assert.Equal(t, first, names(r)["fh-hub"].StartedAt)

	again := time.Date(2026, 12, 25, 5, 0, 0, 0, time.UTC)
	setStarted(again)
	e.d.setStats("fh-hub", stats(10<<20, 0, 256<<20, 1_000, 3_000_000))
	require.NoError(t, e.s.sample(t.Context()))
	r, err = e.s.Resources(t.Context(), false, false)
	require.NoError(t, err)
	assert.Equal(t, again, names(r)["fh-hub"].StartedAt, "the restart is seen")
	assert.Zero(t, names(r)["fh-hub"].CPU, "no CPU across the restart")

	// A restart whose counter did not go back is seen once the start is a minute old.
	third := time.Date(2026, 12, 25, 5, 20, 0, 0, time.UTC)
	setStarted(third)
	e.d.setStats("fh-hub", stats(10<<20, 0, 256<<20, 2_000, 4_000_000))
	require.NoError(t, e.s.sample(t.Context()))
	r, err = e.s.Resources(t.Context(), false, false)
	require.NoError(t, err)
	assert.Equal(t, again, names(r)["fh-hub"].StartedAt, "inspected at most once a minute")
	e.clk.add(startRecheck)
	e.d.setStats("fh-hub", stats(10<<20, 0, 256<<20, 3_000, 5_000_000))
	require.NoError(t, e.s.sample(t.Context()))
	r, err = e.s.Resources(t.Context(), false, false)
	require.NoError(t, err)
	assert.Equal(t, third, names(r)["fh-hub"].StartedAt, "the inspect's start changed")
}

func TestSamplerLeavesOutAStoppedContainer(t *testing.T) {
	e := newResEnv(t)
	e.hubStack()
	e.d.exit("fh-mod-librus_worker", 1)
	r, err := e.s.Resources(t.Context(), false, false)
	require.NoError(t, err)
	assert.NotContains(t, names(r), "fh-mod-librus_worker")
}

func TestSamplerStartStop(t *testing.T) {
	e := newResEnv(t)
	e.hubStack()
	require.NoError(t, e.s.Start(t.Context()))
	require.Eventually(t, func() bool {
		e.s.mu.Lock()
		defer e.s.mu.Unlock()
		return e.s.sampled && e.s.disk != nil
	}, 5*time.Second, 10*time.Millisecond, "a sample and a disk measure at once")
	require.NoError(t, e.s.Stop(t.Context()))
}
