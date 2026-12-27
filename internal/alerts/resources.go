package alerts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
)

// The resource alerts (docs/DESIGN.md §8.7, «Ресурсы»): a container of the hub at or above 90 % of its own memory
// limit for 3 minutes, until it stays below 85 % for 3 minutes, and the server's disk with less than 10 % free, until
// it has more than 12 %. Each sends one Telegram message when it starts and one when it clears, and shows in the admin
// alerts while it lasts. They hold a module id, a container's name and role and percentages, never a person's or a
// family's name. They live in memory: after a restart of the hub a condition that still holds starts again.

// Kinds of an alert (GET /api/admin/alerts).
const (
	KindModule = "module" // a watched module that does not work for a family (core.ModuleAlert)
	KindMemory = "memory" // a container near its memory limit
	KindDisk   = "disk"   // the server's disk near full
)

// The thresholds of the resource alerts, in percent.
const (
	MemoryStartPercent = 90 // of the container's own limit, for ResourceAfter
	MemoryClearPercent = 85 // below it for ResourceAfter
	DiskStartPercent   = 10 // free below it
	DiskClearPercent   = 12 // free above it
)

// ResourceSource is the deployer's resources API: internal/deployclient's Client has it.
type ResourceSource interface {
	Resources(ctx context.Context, history, watch bool) (deployapi.Resources, error)
	Disk(ctx context.Context) (deployapi.Disk, error)
}

// Module finds it by a type assertion, which would turn the resource alerts off quietly if a signature drifted.
var _ ResourceSource = (*deployclient.Client)(nil)

// ResourceAlert is an active resource alert. Module, Role and Container are those of a memory alert (Module empty for
// the hub's own containers), FreePercent that of a disk alert.
type ResourceAlert struct {
	Kind        string
	Module      core.ModuleID
	Role        string
	Container   string
	Percent     int // the memory share of its limit at the last sample
	FreePercent int
	Since       time.Time
}

// resAlert is one condition the watcher tracks: overSince is when its current run above the start threshold began
// (zero while below it), underSince when its current run below the clear threshold began.
type resAlert struct {
	ResourceAlert
	overSince  time.Time
	underSince time.Time
	started    bool // the condition held long enough: the alert is on
	notified   bool // its start message reached Telegram
	cleared    bool // it ended; it stays only until its clear message goes out
	clearedAt  time.Time
}

// resources is the Watcher's state of the resource alerts.
type resources struct {
	mu     sync.Mutex
	alerts map[string]*resAlert // by container name, and diskKey
}

const diskKey = "\x00disk"

func (o Options) resourceDefaults() Options {
	o.ResourceEvery = cmp.Or(o.ResourceEvery, 3*time.Minute)
	o.DiskEvery = cmp.Or(o.DiskEvery, 5*time.Minute)
	o.ResourceAfter = cmp.Or(o.ResourceAfter, 3*time.Minute)
	return o
}

// runResources checks the memory every ResourceEvery and the disk every DiskEvery until ctx ends. The memory is read
// with each container's last hour, so a check that comes every few minutes still sees whether the whole of the last
// ResourceAfter was above the limit, and the deployer's fast sampling (while someone watches) is not kept on.
func (w *Watcher) runResources(ctx context.Context) {
	mem := time.NewTicker(w.opts.ResourceEvery)
	defer mem.Stop()
	disk := time.NewTicker(w.opts.DiskEvery)
	defer disk.Stop()
	w.roundResources(ctx, true, true)
	for {
		select {
		case <-ctx.Done():
			return
		case <-mem.C:
			w.roundResources(ctx, true, false)
		case <-disk.C:
			w.roundResources(ctx, false, true)
		}
	}
}

func (w *Watcher) roundResources(ctx context.Context, memory, disk bool) {
	var err error
	if memory {
		err = w.CheckMemory(ctx)
	}
	if disk {
		err = errors.Join(err, w.CheckDisk(ctx))
	}
	err = errors.Join(err, w.deliverResources(ctx))
	if err != nil && ctx.Err() == nil {
		w.log.Warn("alerts: a resource check failed", zap.Error(err))
	}
}

// CheckMemory reads every container of the hub with its last hour and updates the memory alerts. A container whose
// alert is on and that stays gone for ResourceAfter clears it.
func (w *Watcher) CheckMemory(ctx context.Context) error {
	if w.opts.Resources == nil {
		return nil
	}
	r, err := w.opts.Resources.Resources(ctx, true, false) // a background check: it must not speed the sampling up
	if err != nil {
		return fmt.Errorf("alerts: the resources: %w", err)
	}
	now := w.now()
	w.res.mu.Lock()
	defer w.res.mu.Unlock()
	seen := map[string]bool{}
	for _, c := range r.Containers {
		if c.MemLimit == 0 || c.Name == "" {
			continue
		}
		seen[c.Name] = true
		a := w.res.alerts[c.Name]
		if a == nil {
			a = &resAlert{ResourceAlert: ResourceAlert{Kind: KindMemory}}
			w.res.alerts[c.Name] = a
		}
		a.Module, a.Role, a.Container = core.ModuleID(c.Module), c.Role, c.Name
		a.Percent = percent(c.Mem, c.MemLimit)
		a.overSince = runSince(c, now, a.overSince,
			func(mem uint64) bool { return mem*100 >= c.MemLimit*MemoryStartPercent })
		a.underSince = runSince(c, now, a.underSince,
			func(mem uint64) bool { return mem*100 < c.MemLimit*MemoryClearPercent })
		w.step(a, now)
	}
	for k, a := range w.res.alerts {
		if a.Kind != KindMemory || seen[k] {
			continue
		}
		w.gone(k, a, now)
	}
	return nil
}

// runSince is since when mem has met ok without a break, up to now (zero when the current sample does not). With
// the container's history that is its newest points that meet ok, one step each; without it, the watcher's own record
// of earlier checks (prev) stands, so a source without history still starts an alert after ResourceAfter.
func runSince(c deployapi.ContainerResources, now, prev time.Time, ok func(uint64) bool) time.Time {
	if !ok(c.Mem) {
		return time.Time{}
	}
	h := c.History
	if h == nil || h.StepS <= 0 || len(h.Mem) == 0 {
		if prev.IsZero() {
			return now
		}
		return prev
	}
	n := 0
	for i := len(h.Mem) - 1; i >= 0 && ok(h.Mem[i]); i-- {
		n++
	}
	return now.Add(-time.Duration(n) * time.Duration(h.StepS) * time.Second)
}

// step starts or clears a by its runs above and below the thresholds.
func (w *Watcher) step(a *resAlert, now time.Time) {
	switch {
	case !a.started && !a.overSince.IsZero() && now.Sub(a.overSince) >= w.opts.ResourceAfter:
		a.started, a.cleared, a.Since = true, false, a.overSince
	case a.started && !a.cleared && !a.underSince.IsZero() && now.Sub(a.underSince) >= w.opts.ResourceAfter:
		a.cleared, a.clearedAt = true, now
	}
}

// gone handles a container missing from a check: one whose alert never started goes silently; an alert that is on
// counts its absence as time below the clear threshold, so it clears only after the container stayed away (or below)
// for ResourceAfter, and a sample that merely missed it (a stats timeout) clears nothing.
func (w *Watcher) gone(k string, a *resAlert, now time.Time) {
	if !a.started {
		delete(w.res.alerts, k)
		return
	}
	if a.underSince.IsZero() {
		a.underSince = now
	}
	w.step(a, now)
}

// CheckDisk reads the disk and updates the disk alert: it starts below DiskStartPercent free and clears above
// DiskClearPercent.
func (w *Watcher) CheckDisk(ctx context.Context) error {
	if w.opts.Resources == nil {
		return nil
	}
	d, err := w.opts.Resources.Disk(ctx)
	if err != nil {
		return fmt.Errorf("alerts: the disk: %w", err)
	}
	if d.Disk.Total == 0 {
		return nil
	}
	now := w.now()
	w.res.mu.Lock()
	defer w.res.mu.Unlock()
	free := percent(d.Disk.Free, d.Disk.Total)
	a := w.res.alerts[diskKey]
	switch {
	case a == nil && d.Disk.Free*100 < d.Disk.Total*DiskStartPercent:
		w.res.alerts[diskKey] = &resAlert{ResourceAlert: ResourceAlert{Kind: KindDisk, FreePercent: free, Since: now},
			started: true}
	case a == nil:
	case a.cleared:
		if d.Disk.Free*100 < d.Disk.Total*DiskStartPercent {
			a.cleared, a.FreePercent = false, free // back before its clear went out: the same alert goes on
		}
	case d.Disk.Free*100 > d.Disk.Total*DiskClearPercent:
		a.cleared, a.clearedAt, a.FreePercent = true, now, free
	default:
		a.FreePercent = free
	}
	return nil
}

// deliverResources sends the start messages not sent yet and the clear messages, and drops the alerts that ended.
// Without Telegram settings the alerts show in the admin list only, and the ended ones go.
func (w *Watcher) deliverResources(ctx context.Context) error {
	tg, err := w.st.Settings().Telegram(ctx)
	configured := err == nil && tg.BotToken != "" && tg.ChatID != ""
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return fmt.Errorf("alerts: the Telegram settings: %w", err)
	}
	type due struct {
		key  string
		text string
		end  bool
	}
	var list []due
	w.res.mu.Lock()
	for k, a := range w.res.alerts {
		switch {
		case a.cleared && !a.notified:
			delete(w.res.alerts, k) // never announced: it ends silently
		case !a.started:
		case a.cleared && !configured:
			delete(w.res.alerts, k)
		case a.cleared:
			list = append(list, due{key: k, text: resourceClearText(a.ResourceAlert, a.clearedAt), end: true})
		case !a.notified && configured:
			list = append(list, due{key: k, text: resourceStartText(a.ResourceAlert)})
		}
	}
	w.res.mu.Unlock()
	slices.SortFunc(list, func(x, y due) int { return cmp.Compare(x.key, y.key) })
	var errs []error
	for _, d := range list {
		if err := w.tg.Send(ctx, tg.BotToken, tg.ChatID, d.text); err != nil {
			errs = append(errs, fmt.Errorf("alerts: send a resource alert: %w", err))
			continue
		}
		w.res.mu.Lock()
		if a := w.res.alerts[d.key]; a != nil {
			if d.end && a.cleared {
				delete(w.res.alerts, d.key)
			} else if !d.end {
				a.notified = true
			}
		}
		w.res.mu.Unlock()
		w.log.Info("alerts: resource message sent", zap.Bool("cleared", d.end))
	}
	return errors.Join(errs...)
}

// ActiveResources returns the resource alerts that are on: the disk first, then by container name.
func (w *Watcher) ActiveResources() []ResourceAlert {
	w.res.mu.Lock()
	defer w.res.mu.Unlock()
	var out []ResourceAlert
	for _, a := range w.res.alerts {
		if a.started && !a.cleared {
			out = append(out, a.ResourceAlert)
		}
	}
	slices.SortFunc(out, func(x, y ResourceAlert) int {
		return cmp.Or(cmp.Compare(kindRank(x.Kind), kindRank(y.Kind)), cmp.Compare(x.Container, y.Container))
	})
	return out
}

func kindRank(k string) int {
	if k == KindDisk {
		return 0
	}
	return 1
}

// owner names whose container it is in a message: a module by its id, else the hub itself.
func owner(a ResourceAlert) string {
	if a.Module != "" {
		return "module " + string(a.Module) + ", " + a.Role
	}
	return "hub core, " + a.Role
}

func resourceStartText(a ResourceAlert) string {
	if a.Kind == KindDisk {
		return "Family Hub: the server's disk has " + strconv.Itoa(a.FreePercent) + " % free since " + msgTime(a.Since)
	}
	return "Family Hub: container " + a.Container + " (" + owner(a) + ") uses " + strconv.Itoa(a.Percent) +
		" % of its memory limit since " + msgTime(a.Since)
}

func resourceClearText(a ResourceAlert, at time.Time) string {
	if a.Kind == KindDisk {
		return "Family Hub: the server's disk has " + strconv.Itoa(a.FreePercent) + " % free again at " + msgTime(at)
	}
	return "Family Hub: container " + a.Container + " (" + owner(a) + ") is back below its memory limit at " +
		msgTime(at)
}

// percent is part of whole in whole percent, rounded down and capped at 1000; whole is not 0.
func percent(part, whole uint64) int {
	return int(min(part/whole*100+part%whole*100/whole, 1000))
}
