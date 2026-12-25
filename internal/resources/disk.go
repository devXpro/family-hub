package resources

import (
	"cmp"
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The answer of GET /api/admin/resources/disk.
type (
	diskJSON struct {
		MeasuredAt  time.Time             `json:"measured_at"`
		Disk        deployapi.DiskTotals  `json:"disk"`
		Hub         hubDiskJSON           `json:"hub"`
		Other       uint64                `json:"other"`
		Modules     []moduleDiskEntryJSON `json:"modules"`
		Core        []deployapi.DiskItem  `json:"core"`
		Reclaimable deployapi.Reclaimable `json:"reclaimable"`
		Families    familiesJSON          `json:"families"`
		Clean       cleanJSON             `json:"clean"`
	}
	hubDiskJSON struct {
		Total      uint64 `json:"total"`
		BuildCache uint64 `json:"build_cache"`
		Images     uint64 `json:"images"`
		Data       uint64 `json:"data"`
		Files      uint64 `json:"files"`
	}
	moduleDiskEntryJSON struct {
		ID core.ModuleID `json:"id"`
		moduleDiskJSON
	}
	familiesJSON struct {
		Items        []familyJSON    `json:"items"`
		Shared       uint64          `json:"shared"`
		NotReporting []core.ModuleID `json:"not_reporting"`
	}
	familyJSON struct {
		FamilyID core.AccountID     `json:"family_id"`
		Name     string             `json:"name"`
		Bytes    uint64             `json:"bytes"`
		Modules  []familyModuleJSON `json:"modules"`
	}
	familyModuleJSON struct {
		ID    core.ModuleID `json:"id"`
		Bytes uint64        `json:"bytes"`
	}
	cleanJSON struct {
		Running bool           `json:"running"`
		Job     *string        `json:"job"`
		Last    *cleanLastJSON `json:"last"`
	}
	cleanLastJSON struct {
		At    time.Time `json:"at"`
		Freed uint64    `json:"freed"`
	}
)

// getDisk is GET /api/admin/resources/disk: the deployer's measure, the modules sorted by their total, and the
// families from the modules' usage reports.
func (s *Service) getDisk(c *gin.Context) {
	if s.d.Deployer == nil {
		s.unavailable(c, nil)
		return
	}
	ctx := c.Request.Context()
	d, err := s.d.Deployer.Disk(ctx)
	if err != nil {
		s.unavailable(c, err)
		return
	}
	fams, err := s.families(ctx, d)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, diskOf(d, fams))
}

func diskOf(d deployapi.Disk, fams familiesJSON) diskJSON {
	k := d.Kinds
	hub := hubDiskJSON{Total: k.BuildCache + k.Images + k.Data + k.Files, BuildCache: k.BuildCache, Images: k.Images,
		Data: k.Data, Files: k.Files}
	out := diskJSON{MeasuredAt: d.MeasuredAt, Disk: d.Disk, Hub: hub, Other: sub(d.Disk.Used, hub.Total),
		Modules: make([]moduleDiskEntryJSON, 0, len(d.Modules)), Core: d.Core, Reclaimable: d.Reclaimable,
		Families: fams}
	for _, m := range d.Modules {
		out.Modules = append(out.Modules, moduleDiskEntryJSON{ID: core.ModuleID(m.Module), moduleDiskJSON: moduleDiskOf(m)})
	}
	slices.SortFunc(out.Modules, func(a, b moduleDiskEntryJSON) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.ID, b.ID))
	})
	if out.Core == nil {
		out.Core = []deployapi.DiskItem{}
	}
	if out.Reclaimable.Items == nil {
		out.Reclaimable.Items = []deployapi.DiskItem{}
	}
	if d.Clean.Job != "" {
		job := d.Clean.Job
		out.Clean.Running, out.Clean.Job = true, &job
	}
	if l := d.Clean.Last; l != nil {
		out.Clean.Last = &cleanLastJSON{At: l.At, Freed: l.Freed}
	}
	return out
}

// report is a module's last usage report, or its failure (ok false), and when it was asked.
type report struct {
	at    time.Time
	ok    bool
	usage contract.Usage
}

// usageCache keeps the modules' reports; one refresh runs at a time.
type usageCache struct {
	mu      sync.Mutex
	reports map[core.ModuleID]report
	running chan struct{} // closed when the refresh in flight ends; nil when none runs
}

// families sums the modules' usage reports by family. A module counts when its manifest declares usage, it runs and
// its last report came; the others are not reporting. A family is each account the hub has, its bytes the sum of its
// accounts' bytes over the modules. Shared is, per reporting module, the larger of what it calls shared (plus the
// bytes of accounts the hub no longer has) and its database's and files' bytes that no family claims.
func (s *Service) families(ctx context.Context, d deployapi.Disk) (familiesJSON, error) {
	mods, err := s.d.Registry.List(ctx)
	if err != nil {
		return familiesJSON{}, err
	}
	var asks []core.ModuleID
	out := familiesJSON{Items: []familyJSON{}, NotReporting: []core.ModuleID{}}
	for _, m := range mods {
		man, _ := modules.ManifestOf(m)
		if man.Usage && m.State == core.ModuleRunning && s.d.Caller != nil {
			asks = append(asks, m.ID)
		}
	}
	reports := s.reports(asks)
	accounts, err := s.d.Store.Accounts().List(ctx)
	if err != nil {
		return familiesJSON{}, err
	}
	fams := map[core.AccountID]*familyJSON{}
	for _, a := range accounts {
		fams[a.ID] = &familyJSON{FamilyID: a.ID, Name: a.Name, Modules: []familyModuleJSON{}}
	}
	disk := map[core.ModuleID]deployapi.ModuleDisk{}
	for _, m := range d.Modules {
		disk[core.ModuleID(m.Module)] = m
	}
	for _, m := range mods {
		r, ok := reports[m.ID]
		if !ok || !r.ok {
			out.NotReporting = append(out.NotReporting, m.ID)
			continue
		}
		md, measured := disk[m.ID]
		stored := satAdd(md.DB, md.Files)
		scale := capTo(r.usage, stored, measured)
		var known, unknown uint64
		for _, a := range r.usage.Accounts {
			b := scale(nonNegative(a.Bytes))
			f := fams[core.AccountID(a.Account)]
			if f == nil {
				unknown = satAdd(unknown, b)
				continue
			}
			known = satAdd(known, b)
			if b > 0 {
				f.Bytes = satAdd(f.Bytes, b)
				f.Modules = append(f.Modules, familyModuleJSON{ID: m.ID, Bytes: b})
			}
		}
		out.Shared = satAdd(out.Shared, max(satAdd(scale(nonNegative(r.usage.Shared)), unknown), sub(stored, known)))
	}
	for _, f := range fams {
		slices.SortFunc(f.Modules, func(a, b familyModuleJSON) int {
			return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.ID, b.ID))
		})
		out.Items = append(out.Items, *f)
	}
	slices.SortFunc(out.Items, func(a, b familyJSON) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Name, b.Name), cmp.Compare(a.FamilyID, b.FamilyID))
	})
	slices.Sort(out.NotReporting)
	return out, nil
}

// capTo scales a module's report down so its total (its accounts and shared) is at most what its database and files
// take on disk, when the deployer measured them (measured): a module cannot claim more than it stores.
func capTo(u contract.Usage, stored uint64, measured bool) func(uint64) uint64 {
	total := float64(nonNegative(u.Shared)) // in floats: a sum that saturated would scale unevenly
	for _, a := range u.Accounts {
		total += float64(nonNegative(a.Bytes))
	}
	if !measured || total <= float64(stored) {
		return func(b uint64) uint64 { return b }
	}
	ratio := float64(stored) / total
	return func(b uint64) uint64 { return min(uint64(float64(b)*ratio), stored) }
}

// satAdd is a + b, at most the largest uint64.
func satAdd(a, b uint64) uint64 {
	if s := a + b; s >= a {
		return s
	}
	return math.MaxUint64
}

func nonNegative(v int64) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(v)
}

// reports returns the reports of ids. The ones due (none yet, older than UsageEvery, or failed longer than UsageRetry
// ago) are asked in the background; it waits up to UsageWait for them, then answers with what it has.
func (s *Service) reports(ids []core.ModuleID) map[core.ModuleID]report {
	now := s.now()
	s.usage.mu.Lock()
	var due []core.ModuleID
	for _, id := range ids {
		r, ok := s.usage.reports[id]
		switch {
		case !ok, r.ok && now.Sub(r.at) >= s.opts.UsageEvery, !r.ok && now.Sub(r.at) >= s.opts.UsageRetry:
			due = append(due, id)
		}
	}
	wait := s.usage.running
	if len(due) > 0 && wait == nil {
		done := make(chan struct{})
		if s.goBackground(func(ctx context.Context) { s.refresh(ctx, due, done) }) {
			s.usage.running, wait = done, done
		}
	}
	s.usage.mu.Unlock()
	if wait != nil {
		t := time.NewTimer(s.opts.UsageWait)
		select {
		case <-wait:
		case <-t.C:
		}
		t.Stop()
	}
	s.usage.mu.Lock()
	defer s.usage.mu.Unlock()
	out := make(map[core.ModuleID]report, len(ids))
	for _, id := range ids {
		if r, ok := s.usage.reports[id]; ok {
			out[id] = r
		}
	}
	return out
}

// refresh asks each of ids for its report at once, each call bounded by UsageCall, and stores the answers.
func (s *Service) refresh(ctx context.Context, ids []core.ModuleID, done chan struct{}) {
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			cctx, cancel := context.WithTimeout(ctx, s.opts.UsageCall)
			defer cancel()
			u, err := s.d.Caller.Usage(cctx, id)
			if err != nil {
				s.log.Debug("resources: a usage report failed", zap.String("module", string(id)), zap.Error(err))
			}
			s.usage.mu.Lock()
			s.usage.reports[id] = report{at: s.now(), ok: err == nil, usage: u}
			s.usage.mu.Unlock()
		})
	}
	wg.Wait()
	s.usage.mu.Lock()
	s.usage.running = nil
	s.usage.mu.Unlock()
	close(done)
}

// postClean is POST /api/admin/resources/disk/clean (step-up) → 202 {"job"}: the deployer's clean job, which the
// clients follow with GET /api/admin/jobs/{id}. 409 busy while a deploy or a clean runs. It is audited when it starts
// and, with the bytes freed, when it ends.
func (s *Service) postClean(c *gin.Context) {
	if s.d.Deployer == nil {
		s.unavailable(c, nil)
		return
	}
	j, err := s.d.Deployer.CleanDisk(c.Request.Context())
	if errors.Is(err, core.ErrConflict) {
		httpx.Error(c, http.StatusConflict, "busy", "a deploy or a clean runs")
		return
	}
	if err != nil {
		s.unavailable(c, err)
		return
	}
	v, _ := core.ViewerFrom(c.Request.Context())
	ip := core.ClientIP(c.Request, s.d.Site.ClientIP)
	s.audit(c.Request.Context(), v.Person.ID, ip, map[string]string{"job": j.ID, "state": "started"})
	s.goBackground(func(ctx context.Context) { s.follow(ctx, j, v.Person.ID, ip) })
	c.JSON(http.StatusAccepted, gin.H{"job": j.ID})
}

// follow waits for the clean job to end and audits its end with the bytes freed, which the disk's last clean
// tells (deployapi.DiskClean.Last).
func (s *Service) follow(ctx context.Context, j deployapi.Job, actor core.PersonID, ip string) {
	deadline := time.NewTimer(s.opts.JobLimit)
	defer deadline.Stop()
	tick := time.NewTicker(s.opts.JobPoll)
	defer tick.Stop()
	for j.State != deployapi.JobSucceeded && j.State != deployapi.JobFailed {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			s.log.Warn("resources: the clean job did not end in time", zap.String("job", j.ID))
			return
		case <-tick.C:
		}
		next, err := s.d.Deployer.Job(ctx, j.ID)
		if err != nil {
			s.log.Debug("resources: cannot read the clean job", zap.String("job", j.ID), zap.Error(err))
			continue
		}
		next.StartedAt = cmp.Or(next.StartedAt, j.StartedAt)
		j = next
	}
	detail := map[string]string{"job": j.ID, "state": j.State, "freed": "0"}
	if d, err := s.d.Deployer.Disk(ctx); err != nil {
		s.log.Warn("resources: cannot read the clean's result", zap.String("job", j.ID), zap.Error(err))
	} else if l := d.Clean.Last; l != nil && !l.At.Before(j.StartedAt) {
		detail["freed"] = strconv.FormatUint(l.Freed, 10)
	}
	s.audit(ctx, actor, ip, detail)
	s.log.Info("resources: the clean ended", zap.String("job", j.ID), zap.String("state", j.State),
		zap.String("freed", detail["freed"]))
}

// audit records the clean; the hub's store stamps the actor's name. It holds the job, its state and bytes only.
func (s *Service) audit(ctx context.Context, actor core.PersonID, ip string, detail map[string]string) {
	e := core.AuditEntry{At: s.now(), Actor: actor, Action: ActionClean, Target: "disk", Detail: detail, IP: ip}
	if err := s.d.Store.Audit().Append(ctx, e); err != nil {
		s.log.Error("resources: cannot audit", zap.Error(err))
	}
}
