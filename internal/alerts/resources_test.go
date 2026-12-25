package alerts_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
)

const (
	gib = 1 << 30
	mb  = 1_000_000
)

// fakeSource is the deployer's resources API with settable answers.
type fakeSource struct {
	mu         sync.Mutex
	containers []deployapi.ContainerResources
	disk       deployapi.DiskTotals
	err        error
	histories  []bool
	watches    []bool
}

func (f *fakeSource) Resources(_ context.Context, history, watch bool) (deployapi.Resources, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.histories = append(f.histories, history)
	f.watches = append(f.watches, watch)
	return deployapi.Resources{Containers: append([]deployapi.ContainerResources(nil), f.containers...)}, f.err
}

func (f *fakeSource) Disk(context.Context) (deployapi.Disk, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return deployapi.Disk{Disk: f.disk}, f.err
}

// worker sets one worker container of module browser with a limit of 2000 MB at mem, and history when given.
func (f *fakeSource) worker(mem uint64, history ...uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := deployapi.ContainerResources{Name: "fh-mod-browser.w-7f3a", Group: deployapi.GroupModule, Module: "browser",
		Role: deployapi.RoleWorker, Worker: "w-7f3a", Mem: mem, MemLimit: 2000 * mb}
	if history != nil {
		c.History = &deployapi.History{StepS: 10, Mem: history}
	}
	f.containers = []deployapi.ContainerResources{c}
}

func (f *fakeSource) setDisk(freePercent uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disk = deployapi.DiskTotals{Total: 100 * gib, Free: freePercent * gib, Used: (100 - freePercent) * gib}
}

func repeat(v uint64, n int) []uint64 {
	out := make([]uint64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func newResEnv(t *testing.T) (*env, *fakeSource) {
	t.Helper()
	e := newEnv(t)
	src := &fakeSource{}
	src.setDisk(50)
	e.w = alerts.New(e.st, e.caller, e.mods, alerts.NewTelegram(e.tg.srv.URL), nil, e.clk.now,
		alerts.Options{Resources: src})
	return e, src
}

// resTick checks the memory and the disk and delivers, then moves the clock a minute on.
func resTick(t *testing.T, e *env) {
	t.Helper()
	require.NoError(t, e.w.CheckMemory(t.Context()))
	require.NoError(t, e.w.CheckDisk(t.Context()))
	require.NoError(t, alerts.DeliverResources(t.Context(), e.w))
	e.clk.minute()
}

// A container at 94 % of its limit without history starts its alert after 3 minutes of checks, with one message;
// below 85 % for 3 minutes it clears with one more. Nothing names a person.
func TestMemoryAlertStartsAndClears(t *testing.T) {
	e, src := newResEnv(t)
	src.worker(1880 * mb) // 94 %
	for range 3 {
		resTick(t, e)
	}
	assert.Empty(t, e.tg.messages(), "not yet 3 minutes")
	assert.Empty(t, e.w.ActiveResources())
	resTick(t, e)
	require.Len(t, e.tg.messages(), 1)
	assert.Equal(t, "Family Hub: container fh-mod-browser.w-7f3a (module browser, worker) uses 94 % of its memory "+
		"limit since 2026-11-30 14:05 UTC", e.tg.messages()[0])
	act := e.w.ActiveResources()
	require.Len(t, act, 1)
	assert.Equal(t, alerts.ResourceAlert{Kind: alerts.KindMemory, Module: "browser", Role: deployapi.RoleWorker,
		Container: "fh-mod-browser.w-7f3a", Percent: 94, Since: time.Date(2026, 11, 30, 14, 5, 0, 0, time.UTC)}, act[0])
	for range 5 {
		resTick(t, e)
	}
	assert.Len(t, e.tg.messages(), 1, "one message while it lasts")

	src.worker(1760 * mb) // 88 %: below the start, not below the clear
	for range 5 {
		resTick(t, e)
	}
	assert.Len(t, e.tg.messages(), 1, "88 % is no clear")
	src.worker(1000 * mb) // 50 %
	for range 3 {
		resTick(t, e)
	}
	assert.Len(t, e.tg.messages(), 1)
	resTick(t, e)
	require.Len(t, e.tg.messages(), 2)
	assert.Equal(t, "Family Hub: container fh-mod-browser.w-7f3a (module browser, worker) is back below its memory "+
		"limit at 2026-11-30 14:22 UTC", e.tg.messages()[1])
	assert.Empty(t, e.w.ActiveResources())
	resTick(t, e)
	assert.Len(t, e.tg.messages(), 2)
}

// The history decides in one check: 3 minutes of points above 90 % start the alert at once, with its start in the
// past; a dip in the last 3 minutes does not.
func TestMemoryAlertFromHistory(t *testing.T) {
	e, src := newResEnv(t)
	high := uint64(1900 * mb) // 95 %
	low := uint64(1000 * mb)
	src.worker(high, append(repeat(low, 10), repeat(high, 17)...)...)
	resTick(t, e)
	assert.Empty(t, e.w.ActiveResources(), "170 s is under 3 minutes")
	src.worker(high, append(repeat(low, 10), repeat(high, 18)...)...)
	resTick(t, e)
	act := e.w.ActiveResources()
	require.Len(t, act, 1)
	assert.Equal(t, time.Date(2026, 11, 30, 14, 3, 0, 0, time.UTC), act[0].Since, "3 minutes back from the check")
	assert.Len(t, e.tg.messages(), 1)

	src.worker(low, append(repeat(high, 5), repeat(low, 18)...)...)
	resTick(t, e)
	assert.Empty(t, e.w.ActiveResources(), "3 minutes under 85 % in the history clear it")
	assert.Len(t, e.tg.messages(), 2)

	src.mu.Lock()
	assert.NotContains(t, src.histories, false, "the memory is always read with its history")
	assert.NotContains(t, src.watches, true, "a background check never keeps the deployer sampling fast")
	src.mu.Unlock()
}

// A short peak, a container without a limit, or one that goes before its alert started, say nothing.
func TestMemoryAlertSilences(t *testing.T) {
	e, src := newResEnv(t)
	src.worker(1900 * mb)
	resTick(t, e)
	resTick(t, e)
	src.worker(1000 * mb)
	for range 5 {
		resTick(t, e)
	}
	src.mu.Lock()
	src.containers = []deployapi.ContainerResources{{Name: "fh-hub", Group: deployapi.GroupCore,
		Role: deployapi.RoleService, Service: "hub", Mem: 5 * gib}}
	src.mu.Unlock()
	for range 5 {
		resTick(t, e)
	}
	assert.Empty(t, e.tg.messages())
	assert.Empty(t, e.w.ActiveResources())
}

// A container whose alert is on and that stays gone for 3 minutes clears it; a hub container is named as the hub's.
func TestMemoryAlertOfAContainerThatGoes(t *testing.T) {
	e, src := newResEnv(t)
	src.mu.Lock()
	src.containers = []deployapi.ContainerResources{{Name: "fh-mongo", Group: deployapi.GroupCore,
		Role: deployapi.RoleService, Service: "mongo", Mem: 950, MemLimit: 1000}}
	src.mu.Unlock()
	for range 4 {
		resTick(t, e)
	}
	require.Len(t, e.tg.messages(), 1)
	assert.Contains(t, e.tg.messages()[0], "container fh-mongo (hub core, service) uses 95 %")
	src.mu.Lock()
	src.containers = nil
	src.mu.Unlock()
	for range 3 {
		resTick(t, e)
	}
	assert.Len(t, e.tg.messages(), 1, "gone for less than 3 minutes")
	resTick(t, e)
	require.Len(t, e.tg.messages(), 2)
	assert.Contains(t, e.tg.messages()[1], "fh-mongo (hub core, service) is back below its memory limit")
}

// A container missing from one sample (its stats timed out) keeps its alert: no clear, no second start.
func TestMemoryAlertSurvivesAMissedSample(t *testing.T) {
	e, src := newResEnv(t)
	src.worker(1880 * mb)
	for range 4 {
		resTick(t, e)
	}
	require.Len(t, e.tg.messages(), 1)
	for range 3 {
		src.mu.Lock()
		kept := src.containers
		src.containers = nil
		src.mu.Unlock()
		resTick(t, e)
		src.mu.Lock()
		src.containers = kept
		src.mu.Unlock()
		resTick(t, e)
	}
	assert.Len(t, e.tg.messages(), 1, "no clear and no new start")
	require.Len(t, e.w.ActiveResources(), 1)
}

// The disk alert starts below 10 % free and clears above 12 %, with one message each.
func TestDiskAlert(t *testing.T) {
	e, src := newResEnv(t)
	src.setDisk(10)
	resTick(t, e)
	assert.Empty(t, e.w.ActiveResources(), "10 % is not below 10 %")
	src.setDisk(8)
	resTick(t, e)
	require.Len(t, e.tg.messages(), 1)
	assert.Equal(t, "Family Hub: the server's disk has 8 % free since 2026-11-30 14:06 UTC", e.tg.messages()[0])
	act := e.w.ActiveResources()
	require.Len(t, act, 1)
	assert.Equal(t, alerts.ResourceAlert{Kind: alerts.KindDisk, FreePercent: 8,
		Since: time.Date(2026, 11, 30, 14, 6, 0, 0, time.UTC)}, act[0])
	src.setDisk(11)
	resTick(t, e)
	src.setDisk(12)
	resTick(t, e)
	assert.Len(t, e.tg.messages(), 1, "up to 12 % it stays")
	assert.Equal(t, 12, e.w.ActiveResources()[0].FreePercent)
	src.setDisk(13)
	resTick(t, e)
	require.Len(t, e.tg.messages(), 2)
	assert.Equal(t, "Family Hub: the server's disk has 13 % free again at 2026-11-30 14:09 UTC", e.tg.messages()[1])
	assert.Empty(t, e.w.ActiveResources())
}

// A refused message is sent again; without Telegram settings the alert still shows and ends without a word.
func TestResourceAlertDelivery(t *testing.T) {
	e, src := newResEnv(t)
	e.tg.setFail(true)
	src.setDisk(5)
	require.NoError(t, e.w.CheckDisk(t.Context()))
	require.Error(t, alerts.DeliverResources(t.Context(), e.w))
	assert.Len(t, e.w.ActiveResources(), 1)
	e.tg.setFail(false)
	require.NoError(t, alerts.DeliverResources(t.Context(), e.w))
	assert.Len(t, e.tg.messages(), 1)
	require.NoError(t, alerts.DeliverResources(t.Context(), e.w))
	assert.Len(t, e.tg.messages(), 1, "sent once")

	require.NoError(t, e.st.Settings().PutTelegram(t.Context(), core.TelegramSettings{}))
	src.setDisk(50)
	resTick(t, e)
	src.setDisk(5)
	resTick(t, e)
	assert.Len(t, e.w.ActiveResources(), 1, "shown without Telegram")
	src.setDisk(50)
	resTick(t, e)
	assert.Empty(t, e.w.ActiveResources())
	assert.Len(t, e.tg.messages(), 1)
}

// A failing source is an error of the check and changes nothing; without a source there is nothing to check.
func TestResourceSourceFails(t *testing.T) {
	e, src := newResEnv(t)
	src.setDisk(5)
	resTick(t, e)
	src.mu.Lock()
	src.err = errors.New("deployer down")
	src.mu.Unlock()
	require.Error(t, e.w.CheckDisk(t.Context()))
	require.Error(t, e.w.CheckMemory(t.Context()))
	assert.Len(t, e.w.ActiveResources(), 1)

	none := alerts.New(e.st, e.caller, e.mods, alerts.NewTelegram(e.tg.srv.URL), nil, e.clk.now, alerts.Options{})
	require.NoError(t, none.CheckDisk(t.Context()))
	require.NoError(t, none.CheckMemory(t.Context()))
	assert.Empty(t, none.ActiveResources())
}

// OnStart runs the resource checks in the background.
func TestResourceChecksRunInTheBackground(t *testing.T) {
	e, src := newResEnv(t)
	src.setDisk(5)
	w := alerts.New(e.st, e.caller, e.mods, alerts.NewTelegram(e.tg.srv.URL), nil, e.clk.now,
		alerts.Options{Resources: src, Every: time.Hour, ResourceEvery: 10 * time.Millisecond,
			DiskEvery: 10 * time.Millisecond})
	require.NoError(t, w.OnStart(context.Background()))
	assert.Eventually(t, func() bool { return len(e.tg.messages()) == 1 }, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, w.OnStop(context.Background()))
	assert.Len(t, w.ActiveResources(), 1)
}
