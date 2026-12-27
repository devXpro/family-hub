// Package resources is the superadmin's «Ресурсы» page on the hub's side (docs/DESIGN.md §8.7): the memory and CPU of
// the server and of every container of the hub, grouped into the hub's core and one group per module; the disk by
// kind, by module and by family; and the clean job that removes what the hub no longer needs. The deployer measures
// (GET /v1/resources and /v1/resources/disk) and cleans (POST /v1/disk/clean); this package groups, names the workers'
// people, sums, asks the modules that declare usage for their bytes per family (docs/CONTRACT.md "Usage") and serves
// the JSON of /api/admin/resources (superadmin only; the clean needs step-up and is audited).
//
// It knows no module: a module is its id, and the clients name it from the admin module list. Sizes and counts are
// metadata; nothing here reads a module's data.
package resources

import (
	"cmp"
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	gkpeople "github.com/devXpro/mcp-gatekeeper/people"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/workers"
	"github.com/devXpro/family-hub/pkg/contract"
)

// ActionClean audits the clean: once when it starts, with the job's id, and once when it ends, with its state and
// the bytes freed.
const ActionClean = "resources.clean"

// Deployer is the deployer's resources API and its jobs; internal/deployclient's Client has it.
type Deployer interface {
	Resources(ctx context.Context, history, watch bool) (deployapi.Resources, error)
	Disk(ctx context.Context) (deployapi.Disk, error)
	CleanDisk(ctx context.Context) (deployapi.Job, error)
	Job(ctx context.Context, id string) (deployapi.Job, error)
}

// UsageCaller asks a module for its usage report (GET /hub/v1/usage); internal/gateway's Caller has it.
type UsageCaller interface {
	Usage(ctx context.Context, m core.ModuleID) (contract.Usage, error)
}

// Module finds both by a type assertion, which would turn the page off quietly if a signature drifted.
var (
	_ Deployer    = (*deployclient.Client)(nil)
	_ UsageCaller = (*gateway.Caller)(nil)
)

// WorkerRecords are the hub's records of the workers (workers.Store), which name a worker's person.
type WorkerRecords interface {
	ListWorkers(ctx context.Context) ([]workers.Record, error)
}

// Deps are what the Service works with.
type Deps struct {
	Deployer Deployer // nil: every route answers 503 deployer_unavailable
	Registry core.ModuleRegistry
	Workers  WorkerRecords // nil: no worker is named
	Store    core.Store    // the accounts, the people and the audit
	Caller   UsageCaller   // nil: no module reports its usage
	Sessions core.Sessions
	Site     core.Site
	Log      *zap.Logger // nil discards
	Now      core.Clock  // nil is time.Now
}

// Options tune the Service; the zero value is the production setting.
type Options struct {
	UsageEvery time.Duration // how long a module's report is kept; 10 minutes
	UsageRetry time.Duration // how long a failed report waits before it is asked again; 1 minute
	UsageWait  time.Duration // how long GET /disk waits for the reports due; 3 s, then it answers with what it has
	UsageCall  time.Duration // bounds one module's call; 10 s
	JobPoll    time.Duration // how often the clean job is read while it runs; 2 s
	JobLimit   time.Duration // how long the clean job is followed at most; 30 minutes
}

func (o Options) withDefaults() Options {
	o.UsageEvery = cmp.Or(o.UsageEvery, 10*time.Minute)
	o.UsageRetry = cmp.Or(o.UsageRetry, time.Minute)
	o.UsageWait = cmp.Or(o.UsageWait, 3*time.Second)
	o.UsageCall = cmp.Or(o.UsageCall, 10*time.Second)
	o.JobPoll = cmp.Or(o.JobPoll, 2*time.Second)
	o.JobLimit = cmp.Or(o.JobLimit, 30*time.Minute)
	return o
}

// Service serves the routes and keeps the modules' usage reports.
type Service struct {
	d    Deps
	opts Options
	log  *zap.Logger

	usage usageCache

	life   sync.Mutex
	ctx    context.Context // background work: the usage calls and the clean job's follow-up
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New returns a Service.
func New(d Deps, o Options) *Service {
	if d.Log == nil {
		d.Log = zap.NewNop()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{d: d, opts: o.withDefaults(), log: d.Log, usage: usageCache{reports: map[core.ModuleID]report{}},
		ctx: ctx, cancel: cancel}
}

func (s *Service) now() time.Time { return s.d.Now().UTC() }

// OnStop stops the background work and waits for it.
func (s *Service) OnStop(context.Context) error {
	s.life.Lock()
	s.cancel()
	s.life.Unlock()
	s.wg.Wait()
	return nil
}

// goBackground runs fn on the background context unless the Service stopped.
func (s *Service) goBackground(fn func(ctx context.Context)) bool {
	s.life.Lock()
	defer s.life.Unlock()
	if s.ctx.Err() != nil {
		return false
	}
	s.wg.Go(func() { fn(s.ctx) })
	return true
}

// Params is what the fx module needs.
type Params struct {
	fx.In

	Lifecycle fx.Lifecycle
	Site      core.Site
	Sessions  core.Sessions
	Store     core.Store
	Registry  core.ModuleRegistry
	Workers   workers.Store
	Deployer  core.Deployer
	Caller    core.ModuleCaller
	Log       *zap.Logger
	Clock     core.Clock `optional:"true"`
}

// Results are the service and its routes (group "routes").
type Results struct {
	fx.Out

	Service *Service
	Routes  core.RouteRegistrar `group:"routes"`
}

// Module provides the Service and its routes. The deployer client must have the resources API (Deployer:
// internal/deployclient's Client has it) and the module caller the usage call (UsageCaller: internal/gateway's Caller
// has it); without them the routes answer 503 and no module reports.
var Module = fx.Module("resources", fx.Provide(func(p Params) Results {
	log := p.Log.Named("resources")
	dep, ok := p.Deployer.(Deployer)
	if !ok {
		log.Warn("the deployer client has no resources API: the resources page is off")
	}
	caller, _ := p.Caller.(UsageCaller)
	s := New(Deps{Deployer: dep, Registry: p.Registry, Workers: p.Workers, Store: p.Store, Caller: caller,
		Sessions: p.Sessions, Site: p.Site, Log: log, Now: p.Clock}, Options{})
	p.Lifecycle.Append(fx.Hook{OnStop: s.OnStop})
	return Results{Service: s, Routes: s}
}))

// RegisterRoutes implements core.RouteRegistrar: the superadmin's routes behind a session and the superadmin role; the
// clean needs step-up too, like the module actions.
func (s *Service) RegisterRoutes(r *gin.Engine) {
	adm := r.Group("/api/admin", httpx.Middleware(gkpeople.NoStore), httpx.Middleware(s.d.Sessions.RequireViewer),
		httpx.Middleware(gkpeople.RequireSuperadmin))
	adm.GET("/resources", s.getResources)
	adm.GET("/resources/disk", s.getDisk)
	adm.POST("/resources/disk/clean", httpx.Middleware(s.d.Sessions.RequireStepUp), s.postClean)
	adm.GET("/modules/:id/resources", s.getModule)
}

// unavailable answers 503 deployer_unavailable: the deployer is down, not configured or has no resources API.
func (s *Service) unavailable(c *gin.Context, err error) {
	if err != nil {
		if httpx.ClientGone(c, s.log, err) {
			return
		}
		s.log.Warn("resources: the deployer did not answer", zap.String("route", c.FullPath()), zap.Error(err))
	}
	httpx.Error(c, http.StatusServiceUnavailable, "deployer_unavailable", "the deployer is not available")
}

func (s *Service) internal(c *gin.Context, err error) {
	if httpx.ClientGone(c, s.log, err) {
		return
	}
	s.log.Error("resources: a request failed", zap.String("route", c.FullPath()), zap.Error(err))
	httpx.Error(c, http.StatusInternalServerError, "internal", "internal error")
}

// The answer of GET /api/admin/resources (docs: RES-API, the hub's admin API).
type (
	resourcesJSON struct {
		SampledAt time.Time   `json:"sampled_at"`
		IntervalS int         `json:"interval_s"`
		Host      hostJSON    `json:"host"`
		Hub       hubJSON     `json:"hub"`
		Other     otherJSON   `json:"other"`
		Groups    []groupJSON `json:"groups"`
	}
	hostJSON struct {
		CPUs     int     `json:"cpus"`
		MemTotal uint64  `json:"mem_total"`
		MemUsed  uint64  `json:"mem_used"`
		MemFree  uint64  `json:"mem_free"`
		CPU      float64 `json:"cpu"`
	}
	hubJSON struct {
		Mem        uint64  `json:"mem"`
		CPU        float64 `json:"cpu"`
		Containers int     `json:"containers"`
	}
	otherJSON struct {
		Mem uint64  `json:"mem"`
		CPU float64 `json:"cpu"`
	}
	groupJSON struct {
		Kind       string          `json:"kind"` // deployapi.GroupCore or GroupModule
		ID         core.ModuleID   `json:"id,omitempty"`
		Mem        uint64          `json:"mem"`
		CPU        float64         `json:"cpu"`
		Containers []containerJSON `json:"containers"`
	}
	containerJSON struct {
		Name      string             `json:"name"`
		Role      string             `json:"role"`
		Service   string             `json:"service,omitempty"`
		Process   string             `json:"process,omitempty"`
		Worker    string             `json:"worker,omitempty"`
		Tunnel    string             `json:"tunnel,omitempty"`
		Person    *personJSON        `json:"person,omitempty"`
		Mem       uint64             `json:"mem"`
		MemCache  uint64             `json:"mem_cache"`
		MemLimit  uint64             `json:"mem_limit"`
		CPU       float64            `json:"cpu"`
		StartedAt time.Time          `json:"started_at,omitzero"`
		PeakMem1h uint64             `json:"peak_mem_1h,omitempty"`
		PeakCPU1h float64            `json:"peak_cpu_1h,omitempty"`
		History   *deployapi.History `json:"history,omitempty"`
	}
	// personJSON is a worker's person: the name, and the colour, the contract.PeoplePalette index in their family's
	// order (core.FamilyColors), null when it cannot be read.
	personJSON struct {
		Name  string `json:"name"`
		Color *int   `json:"color"`
	}
)

// getResources is GET /api/admin/resources[?history=1][&watch=1]. Only watch=1 (the page's live poll) asks the
// deployer to sample fast; a one-off read (the admin row) leaves its pace alone.
func (s *Service) getResources(c *gin.Context) {
	if s.d.Deployer == nil {
		s.unavailable(c, nil)
		return
	}
	ctx := c.Request.Context()
	r, err := s.d.Deployer.Resources(ctx, c.Query("history") == "1", c.Query("watch") == "1")
	if err != nil {
		s.unavailable(c, err)
		return
	}
	c.JSON(http.StatusOK, s.view(ctx, r))
}

// view groups the containers: the hub's core first, then the modules by memory, the most first.
func (s *Service) view(ctx context.Context, r deployapi.Resources) resourcesJSON {
	people := s.workerPeople(ctx)
	hubCore := groupJSON{Kind: deployapi.GroupCore, Containers: []containerJSON{}}
	mods := map[string]*groupJSON{}
	var hub hubJSON
	for _, ct := range r.Containers {
		g := &hubCore
		if ct.Group == deployapi.GroupModule && ct.Module != "" {
			if g = mods[ct.Module]; g == nil {
				g = &groupJSON{Kind: deployapi.GroupModule, ID: core.ModuleID(ct.Module), Containers: []containerJSON{}}
				mods[ct.Module] = g
			}
		}
		j := containerOf(ct)
		if ct.Role == deployapi.RoleWorker {
			if p, ok := people[ct.Worker]; ok {
				j.Person = &p
			}
		}
		g.Containers = append(g.Containers, j)
		g.Mem += ct.Mem
		g.CPU += ct.CPU
		hub.Mem += ct.Mem
		hub.CPU += ct.CPU
		hub.Containers++
	}
	groups := []groupJSON{hubCore}
	for _, g := range mods {
		groups = append(groups, *g)
	}
	slices.SortFunc(groups[1:], func(a, b groupJSON) int { return cmp.Or(cmp.Compare(b.Mem, a.Mem), cmp.Compare(a.ID, b.ID)) })
	for i := range groups {
		sortContainers(groups[i].Containers)
		groups[i].CPU = round2(groups[i].CPU)
	}
	host := hostJSON{CPUs: r.Host.CPUs, MemTotal: r.Host.MemTotal, MemUsed: r.Host.MemUsed, CPU: round2(r.Host.CPU)}
	host.MemFree = sub(r.Host.MemTotal, r.Host.MemUsed)
	hub.CPU = round2(hub.CPU)
	other := otherJSON{Mem: sub(r.Host.MemUsed, hub.Mem), CPU: round2(math.Max(r.Host.CPU-hub.CPU, 0))}
	return resourcesJSON{SampledAt: r.SampledAt, IntervalS: r.IntervalS, Host: host, Hub: hub, Other: other,
		Groups: groups}
}

func containerOf(ct deployapi.ContainerResources) containerJSON {
	return containerJSON{Name: ct.Name, Role: ct.Role, Service: ct.Service, Process: ct.Process, Worker: ct.Worker,
		Tunnel: ct.Tunnel, Mem: ct.Mem, MemCache: ct.MemCache, MemLimit: ct.MemLimit, CPU: round2(ct.CPU),
		StartedAt: ct.StartedAt, PeakMem1h: ct.PeakMem1h, PeakCPU1h: round2(ct.PeakCPU1h), History: ct.History}
}

// roleRank orders a group's containers: the hub's services, the builder and the tunnels; a module's main container,
// its processes, its database and its workers.
var roleRank = map[string]int{deployapi.RoleService: 0, deployapi.RoleBuilder: 1, deployapi.RoleMain: 2,
	deployapi.RoleProcess: 3, deployapi.RoleDB: 4, deployapi.RoleWorker: 5, deployapi.RoleTunnel: 6}

func sortContainers(list []containerJSON) {
	rank := func(role string) int {
		if r, ok := roleRank[role]; ok {
			return r
		}
		return len(roleRank)
	}
	slices.SortFunc(list, func(a, b containerJSON) int {
		return cmp.Or(cmp.Compare(rank(a.Role), rank(b.Role)), cmp.Compare(a.Name, b.Name))
	})
}

// workerPeople maps each worker's id to its person, from the hub's records: the name and the colour in the family's
// order. A worker whose record or person is gone is not in it.
func (s *Service) workerPeople(ctx context.Context) map[string]personJSON {
	out := map[string]personJSON{}
	if s.d.Workers == nil {
		return out
	}
	recs, err := s.d.Workers.ListWorkers(ctx)
	if err != nil {
		s.log.Warn("resources: cannot read the workers' records", zap.Error(err))
		return out
	}
	colors := map[core.AccountID]map[core.PersonID]int{}
	for _, r := range recs {
		p, err := s.d.Store.People().Get(ctx, r.Person)
		if err != nil {
			continue
		}
		if _, ok := colors[r.Account]; !ok {
			if list, err := s.d.Store.People().ListByAccount(ctx, r.Account); err == nil {
				colors[r.Account] = core.FamilyColors(list)
			} else {
				colors[r.Account] = nil
			}
		}
		pj := personJSON{Name: p.Name}
		if col, ok := colors[r.Account][r.Person]; ok {
			pj.Color = &col
		}
		out[r.ID] = pj
	}
	return out
}

// moduleJSON is GET /api/admin/modules/{id}/resources.
type moduleJSON struct {
	ID         core.ModuleID   `json:"id"`
	Mem        uint64          `json:"mem"`
	CPU        float64         `json:"cpu"`
	MemLimit   uint64          `json:"mem_limit"`
	Disk       moduleDiskJSON  `json:"disk"`
	Containers []containerJSON `json:"containers"`
}

type moduleDiskJSON struct {
	Total         uint64 `json:"total"`
	Image         uint64 `json:"image"`
	ImageVersions int    `json:"image_versions"`
	DB            uint64 `json:"db"`
	Files         uint64 `json:"files"`
}

func moduleDiskOf(m deployapi.ModuleDisk) moduleDiskJSON {
	return moduleDiskJSON{Total: m.Image + m.DB + m.Files, Image: m.Image, ImageVersions: m.ImageVersions, DB: m.DB,
		Files: m.Files}
}

// getModule is GET /api/admin/modules/{id}/resources: one module's containers now, their sums and its disk. 404 for a
// module the hub does not have.
func (s *Service) getModule(c *gin.Context) {
	ctx, id := c.Request.Context(), core.ModuleID(c.Param("id"))
	if _, _, err := s.d.Registry.Get(ctx, id); errors.Is(err, core.ErrNotFound) {
		httpx.Error(c, http.StatusNotFound, "not_found", "no such module")
		return
	} else if err != nil {
		s.internal(c, err)
		return
	}
	if s.d.Deployer == nil {
		s.unavailable(c, nil)
		return
	}
	r, err := s.d.Deployer.Resources(ctx, false, false)
	if err != nil {
		s.unavailable(c, err)
		return
	}
	d, err := s.d.Deployer.Disk(ctx)
	if err != nil {
		s.unavailable(c, err)
		return
	}
	out := moduleJSON{ID: id, Containers: []containerJSON{}}
	for _, g := range s.view(ctx, r).Groups {
		if g.Kind != deployapi.GroupModule || g.ID != id {
			continue
		}
		out.Mem, out.CPU, out.Containers = g.Mem, g.CPU, g.Containers
		for _, ct := range g.Containers {
			out.MemLimit += ct.MemLimit
		}
	}
	for _, m := range d.Modules {
		if core.ModuleID(m.Module) == id {
			out.Disk = moduleDiskOf(m)
		}
	}
	c.JSON(http.StatusOK, out)
}

// sub is a − b, or 0 when b is larger.
func sub(a, b uint64) uint64 {
	if b > a {
		return 0
	}
	return a - b
}

// round2 rounds a percentage to two decimals.
func round2(v float64) float64 { return math.Round(v*100) / 100 }
