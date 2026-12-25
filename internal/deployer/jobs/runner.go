// Package jobs runs the deployer's operations and keeps the modules' records in
// data/deployer/state.json.
//
// Every operation on a module is a job: one at a time per module, a list of steps, and a log tail that holds only
// build and check output, with secret values redacted. Jobs run in the background; their records are kept in
// data/deployer/jobs. Containers are the Runtime's business; the runner decides what to run and when.
//
// On start the runner reconciles the runtime and starts every module whose desired state is running, rebuilding
// a missing image from its recorded commit and sandboxing it again. On stop it cancels running jobs and stops every
// module.
//
// A module id is bound to the repo of its first deploy: a deploy from another repo is refused until the
// id is removed with its data. A removal that keeps the data leaves a tombstone in state.json that keeps the
// binding; a later removal with wipe deletes the kept data from the id alone.
//
// A new deploy always builds the repo's root (check.RootOnly). A module deployed from a directory of its
// repo before keeps that directory for the versions it recorded: a start, the rebuild of a missing image and a
// rollback use the path of the version they run, and the next deploy moves the module to the root of the same repo.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/allow"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/internal/deployer/release"
	"github.com/devXpro/family-hub/internal/deployer/source"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Step names.
const (
	StepFetch   = "fetch"
	StepCheck   = "check"
	StepBuild   = "build"
	StepImage   = "image"
	StepSandbox = "sandbox"
	StepSwap    = "swap"
	StepStart   = "start"
	StepStop    = "stop"
	StepRemove  = "remove"
)

const (
	// PrefixJob is the prefix of job ids.
	PrefixJob = "job"
	// ShutdownGrace bounds stopping every module when the deployer stops.
	ShutdownGrace = 90 * time.Second
	// discardGrace bounds removing a build's stage tag, also after its job was canceled.
	discardGrace = 30 * time.Second
	// grantTimeout bounds checking a commit's grant at a start or a rollback (as a release check).
	grantTimeout = 45 * time.Second
	// jobWait bounds waiting for canceled jobs when the deployer stops.
	jobWait        = 15 * time.Second
	jobRetention   = 30 * 24 * time.Hour
	finishedKept   = 100
	maxSecrets     = 64
	maxSecretBytes = 64 << 10
	maxDetail      = 300
)

var reSecret = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// Fetcher checks a repo out, or only checks a commit's grant; *source.Fetcher is one.
type Fetcher interface {
	Fetch(ctx context.Context, repo allow.Repo, ref, dst string, log io.Writer) (string, error)
	Granted(ctx context.Context, repo allow.Repo, commit, dst string, log io.Writer) error
}

// Builder builds and checks images; *build.Builder is one.
type Builder interface {
	Build(ctx context.Context, req build.Request, log io.Writer) (string, error)
	CheckImage(ctx context.Context, req build.Request, port int) ([]deployapi.Problem, error)
	Promote(ctx context.Context, req build.Request) error
	Discard(ctx context.Context, req build.Request) error
	Exists(ctx context.Context, module, commit string) (bool, error)
	Prune(ctx context.Context, module string, keep ...string) error
}

// Planner runs plans; *check.Planner is one.
type Planner interface {
	Plan(ctx context.Context, req deployapi.PlanRequest) (deployapi.PlanResponse, error)
}

// Allowlist is the repo allowlist; *allow.File is one.
type Allowlist interface {
	Allowed(repo allow.Repo) (bool, error)
	List() ([]string, error)
}

// Releases checks whether a module has an update; *release.Checker is one.
type Releases interface {
	Check(ctx context.Context, m deployapi.ModuleInfo, refresh bool) deployapi.Release
}

// Config says where the runner keeps its files.
type Config struct {
	StateFile string // data/deployer/state.json
	JobsDir   string // data/deployer/jobs
	WorkDir   string // data/deployer/work: checkouts while a job runs
}

// Deps are the runner's collaborators.
type Deps struct {
	Planner  Planner
	Fetcher  Fetcher
	Builder  Builder
	Allow    Allowlist
	Runtime  Runtime
	Releases Releases    // nil: every release check answers unknown
	Cleaner  DiskCleaner // nil: no clean job (clean.go)
	Log      *zap.Logger
	Now      core.Clock // time.Now when nil
}

// Runner runs jobs.
type Runner struct {
	cfg Config
	d   Deps

	ctx    context.Context // jobs run under it; Close cancels it
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	st       *state
	active   map[string]string // module id -> the job holding it
	live     map[string]*job
	finished []deployapi.Job // the newest last
	closed   bool

	readyMu sync.Mutex
	ready   bool

	onFinish func(deployapi.Job) // tests only: called when a job ends
}

// New returns a Runner; Open loads its state and starts the modules.
func New(cfg Config, d Deps) *Runner {
	if d.Log == nil {
		d.Log = zap.NewNop()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Runner{
		cfg: cfg, d: d, ctx: ctx, cancel: cancel,
		st:     newState(),
		active: map[string]string{}, live: map[string]*job{},
	}
}

// Params are what Module needs from the graph.
type Params struct {
	fx.In
	Config    Config
	Log       *zap.Logger
	Planner   *check.Planner
	Fetcher   *source.Fetcher
	Builder   *build.Builder
	Allow     *allow.File
	Runtime   Runtime
	Releases  *release.Checker
	Cleaner   DiskCleaner `optional:"true"`
	Lifecycle fx.Lifecycle
}

// Module provides *Runner and ties it to the app's lifecycle.
var Module = fx.Module("jobs", fx.Provide(func(p Params) *Runner {
	r := New(p.Config, Deps{
		Planner: p.Planner, Fetcher: p.Fetcher, Builder: p.Builder, Allow: p.Allow, Runtime: p.Runtime,
		Releases: p.Releases, Cleaner: p.Cleaner, Log: p.Log.Named("jobs"),
	})
	p.Lifecycle.Append(fx.Hook{OnStart: r.Open, OnStop: r.Close})
	return r
}))

func (r *Runner) now() time.Time { return r.d.Now().UTC() }

// Open loads state.json, cleans what a crashed run left behind and, in the background, reconciles the runtime
// and starts the modules that should run.
func (r *Runner) Open(context.Context) error {
	st, err := loadState(r.cfg.StateFile)
	if err != nil {
		return err
	}
	for _, rec := range st.Modules {
		if rec.State == core.ModuleDeploying { // a swap was cut short
			rec.State, rec.Since = core.ModuleFailed, r.now()
		}
	}
	r.mu.Lock()
	r.st = st
	r.mu.Unlock()
	r.cleanWork()
	r.recoverJobs()

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.boot()
	}()
	return nil
}

func (r *Runner) boot() {
	if err := r.ensureReady(r.ctx); err != nil {
		r.d.Log.Error("the runtime did not reconcile; module jobs retry it", zap.Error(err))
	}
	r.mu.Lock()
	var ids []string
	for id, rec := range r.st.Modules {
		if rec.Desired == core.ModuleRunning {
			ids = append(ids, id)
		}
	}
	r.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		if _, err := r.Start(id); err != nil && !errors.Is(err, core.ErrConflict) {
			r.d.Log.Error("restore a module", zap.String("module", id), zap.Error(err))
		}
	}
}

// Close cancels running jobs, waits for them a little, and stops every module within ShutdownGrace.
func (r *Runner) Close(ctx context.Context) error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.cancel()

	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(jobWait):
		r.d.Log.Warn("jobs still running at shutdown")
	case <-ctx.Done():
	}

	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownGrace)
	defer cancel()
	r.mu.Lock()
	var specs []Spec
	for _, rec := range r.st.Modules {
		specs = append(specs, rec.spec())
	}
	r.mu.Unlock()
	var wg sync.WaitGroup
	stopped := make(chan string, len(specs))
	for _, s := range specs {
		wg.Go(func() {
			if err := r.d.Runtime.Stop(sctx, s); err != nil {
				r.d.Log.Error("stop a module at shutdown", zap.String("module", s.ID), zap.Error(err))
				return
			}
			stopped <- s.ID
		})
	}
	wg.Wait()
	close(stopped)
	r.mutate(func(st *state) {
		for id := range stopped {
			if rec := st.Modules[id]; rec != nil {
				rec.State, rec.Since = core.ModuleStopped, r.now() // Desired stays: the next start restores it
			}
		}
	})
	return nil
}

// ensureReady reconciles the runtime once; a failure is retried by the next caller. Later it fails while the
// runtime's firewall is down.
func (r *Runner) ensureReady(ctx context.Context) error {
	r.readyMu.Lock()
	defer r.readyMu.Unlock()
	if r.ready {
		return r.firewallDown()
	}
	r.mu.Lock()
	specs := make([]Spec, 0, len(r.st.Modules))
	for _, rec := range r.st.Modules {
		specs = append(specs, rec.spec())
	}
	r.mu.Unlock()
	sort.Slice(specs, func(i, j int) bool { return specs[i].ID < specs[j].ID })
	if err := r.d.Runtime.Reconcile(ctx, specs); err != nil {
		return fmt.Errorf("the runtime is not ready: %w", err)
	}
	r.ready = true
	return nil
}

// Modules returns the deployer's record of every module, by id.
func (r *Runner) Modules() []deployapi.ModuleInfo {
	r.mu.Lock()
	out := make([]deployapi.ModuleInfo, 0, len(r.st.Modules))
	for _, rec := range r.st.Modules {
		out = append(out, rec.info())
	}
	r.mu.Unlock()
	for i := range out {
		r.showCrash(&out[i])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Module returns the record of one module, or core.ErrNotFound.
func (r *Runner) Module(id string) (deployapi.ModuleInfo, error) {
	r.mu.Lock()
	rec := r.st.Modules[id]
	if rec == nil {
		r.mu.Unlock()
		return deployapi.ModuleInfo{}, fmt.Errorf("module %q: %w", id, core.ErrNotFound)
	}
	info := rec.info()
	r.mu.Unlock()
	r.showCrash(&info)
	return info, nil
}

// showCrash shows a running module that crash-loops, or is paused because the firewall is down,
// as failed. It is called without r.mu: the runtime has locks of its own.
func (r *Runner) showCrash(info *deployapi.ModuleInfo) {
	if info.State != string(core.ModuleRunning) {
		return
	}
	cr, ok := r.d.Runtime.(CrashReporter)
	if ok && cr.Crashing(info.ID) || r.firewallDown() != nil {
		info.State = string(core.ModuleFailed)
	}
}

// firewallDown is the runtime's FirewallDown; nil for a runtime without it.
func (r *Runner) firewallDown() error {
	if g, ok := r.d.Runtime.(FirewallGuard); ok {
		return g.FirewallDown()
	}
	return nil
}

// Plan runs a plan; it is not a job.
func (r *Runner) Plan(ctx context.Context, req deployapi.PlanRequest) (deployapi.PlanResponse, error) {
	return r.d.Planner.Plan(ctx, req)
}

// Release says whether module id has an update: its record against the latest release of its repo. It is
// not a job; an unknown module is core.ErrNotFound, and a repo that cannot be read is the state unknown.
func (r *Runner) Release(ctx context.Context, id string, refresh bool) (deployapi.Release, error) {
	info, err := r.Module(id)
	if err != nil {
		return deployapi.Release{}, err
	}
	if r.d.Releases == nil {
		return deployapi.Release{Module: id, State: deployapi.ReleaseUnknown, Message: "no release checks here",
			Installed: deployapi.ReleaseRef{Commit: info.Commit, Tag: info.Tag, Version: info.Manifest.Version}}, nil
	}
	return r.d.Releases.Check(ctx, info, refresh), nil
}

// Allowlist returns the allowlist's patterns.
func (r *Runner) Allowlist() ([]string, error) { return r.d.Allow.List() }

// Job returns a job by id, or core.ErrNotFound.
func (r *Runner) Job(id string) (deployapi.Job, error) {
	if !reJob.MatchString(id) {
		return deployapi.Job{}, fmt.Errorf("job %q: %w", id, core.ErrNotFound)
	}
	r.mu.Lock()
	if j := r.live[id]; j != nil {
		r.mu.Unlock()
		return j.snapshot(), nil
	}
	for _, j := range r.finished {
		if j.ID == id {
			r.mu.Unlock()
			return j, nil
		}
	}
	r.mu.Unlock()
	data, err := os.ReadFile(filepath.Join(r.cfg.JobsDir, id+".json")) //nolint:gosec // G304: id is checked above
	if err != nil {
		return deployapi.Job{}, fmt.Errorf("job %q: %w", id, core.ErrNotFound)
	}
	var j deployapi.Job
	if err := json.Unmarshal(data, &j); err != nil {
		return deployapi.Job{}, fmt.Errorf("job %q: %w", id, err)
	}
	return j, nil
}

// Deploy starts a deploy job of module id at an exact commit of its repo's root: fetch, check, build, image,
// sandbox, swap. A request with a path is refused (check.RootOnly), and so is one for the commit the module runs.
// With a release tag the fetch resolves the tag, which must still name the commit, and the manifest's
// version must be the tag's; the tag is recorded with the version.
func (r *Runner) Deploy(id string, req deployapi.DeployRequest) (deployapi.Job, error) {
	if err := validModule(id); err != nil {
		return deployapi.Job{}, err
	}
	repo, err := allow.ParseRepo(req.Repo)
	if err != nil {
		return deployapi.Job{}, fmt.Errorf("%w: %w", check.ErrInvalid, err)
	}
	if !source.IsCommit(req.Commit) {
		return deployapi.Job{}, fmt.Errorf("%w: commit must be 40 lower-case hex characters", check.ErrInvalid)
	}
	if _, ok := source.ReleaseTag(req.Tag); req.Tag != "" && !ok {
		return deployapi.Job{}, fmt.Errorf("%w: tag %q is not a release tag vMAJOR.MINOR.PATCH", check.ErrInvalid, req.Tag)
	}
	if err := check.RootOnly(req.Path); err != nil {
		return deployapi.Job{}, err
	}
	if err := validSecrets(req.Secrets); err != nil {
		return deployapi.Job{}, err
	}
	ok, err := r.d.Allow.Allowed(repo)
	if err != nil {
		return deployapi.Job{}, err
	}
	if !ok {
		return deployapi.Job{}, fmt.Errorf("%w: %s does not match the allowlist", core.ErrForbidden, repo)
	}
	req.Repo = repo.String()
	r.mu.Lock()
	err = r.st.checkBinding(id, req.Repo)
	if err == nil {
		err = r.st.checkInstalled(id, req.Commit, req.Path)
	}
	r.mu.Unlock()
	if err != nil {
		return deployapi.Job{}, err // the swap checks both again, under the same lock as it changes the record
	}
	secrets := maps.Clone(req.Secrets)
	steps := []string{StepFetch, StepCheck, StepBuild, StepImage, StepSandbox, StepSwap}
	return r.launch(deployapi.JobDeploy, id, steps, func(ctx context.Context, x *jobRun) error {
		return r.deploy(ctx, x, id, repo, req, secrets)
	})
}

func (r *Runner) deploy(ctx context.Context, x *jobRun, id string, repo allow.Repo, req deployapi.DeployRequest,
	secrets map[string]string) error {
	x.j.log.Redact(slices.Collect(maps.Values(secrets))...)
	dir, cleanup, err := r.workdir()
	if err != nil {
		return x.fail(StepFetch, err)
	}
	defer cleanup()
	src := filepath.Join(dir, "src")

	if err := x.step(StepFetch, func() (string, error) {
		if req.Tag == "" {
			return r.d.Fetcher.Fetch(ctx, repo, req.Commit, src, x.j.log)
		}
		commit, err := r.d.Fetcher.Fetch(ctx, repo, req.Tag, src, x.j.log)
		if err == nil && commit != req.Commit {
			err = fmt.Errorf("the tag %s names commit %s now, not %s: plan the update again", req.Tag, commit, req.Commit)
		}
		return commit, err
	}); err != nil {
		return err
	}
	var m contract.Manifest
	if err := x.step(StepCheck, func() (string, error) {
		var ps []deployapi.Problem
		m, ps = check.Inspect(src, req.Path)
		if m.ID != id && !check.HasFatal(ps) {
			ps = append(ps, deployapi.Problem{Code: "manifest.id", Fatal: true,
				Message: fmt.Sprintf("the manifest's id is %q, but the deploy is for %q", m.ID, id)})
		}
		if req.Tag != "" {
			ps = check.ReleaseVersion(req.Tag, m, ps)
		}
		for _, name := range slices.Sorted(maps.Keys(secrets)) {
			if !slices.Contains(m.Secrets, name) {
				ps = append(ps, deployapi.Problem{Code: "secret.unknown", Fatal: true,
					Message: fmt.Sprintf("%s is not a secret of the manifest", name)})
			}
		}
		return x.problems(ps)
	}); err != nil {
		return err
	}
	moduleDir, err := check.ModuleDir(src, req.Path)
	if err != nil {
		return x.fail(StepBuild, err)
	}
	// The build goes under the job's own tag; the module's tag moves to it only after the image checks and the
	// sandbox, so a redeploy that fails them leaves the image a rollback uses as it was.
	breq := build.Request{Module: id, Commit: req.Commit, Context: moduleDir, Stage: x.j.data.ID}
	defer r.discard(ctx, breq)
	var image string
	if err := x.step(StepBuild, func() (string, error) {
		if err := r.ensureReady(ctx); err != nil { // the runtime makes the builder's network
			return "", err
		}
		image, err = r.d.Builder.Build(ctx, breq, x.j.log)
		return image, err
	}); err != nil {
		return err
	}
	if err := x.step(StepImage, func() (string, error) {
		ps, err := r.d.Builder.CheckImage(ctx, breq, m.HTTP.Port)
		if err != nil {
			return "", err
		}
		return x.problems(ps)
	}); err != nil {
		return err
	}
	next := version{Repo: req.Repo, Path: req.Path, Commit: req.Commit, Tag: req.Tag, Manifest: m, DeployedAt: r.now()}
	if err := x.step(StepSandbox, func() (string, error) {
		if err := r.ensureReady(ctx); err != nil {
			return "", err
		}
		staged := specOf(id, next)
		staged.Image = image
		if err := r.d.Runtime.Sandbox(ctx, staged, x.j.log); err != nil {
			return "", err
		}
		return "conformance passed", r.d.Builder.Promote(ctx, breq)
	}); err != nil {
		return err
	}
	if err := x.step(StepSwap, func() (string, error) { return r.swapIn(ctx, x, id, next, secrets, true) }); err != nil {
		return err
	}
	r.prune(ctx, id)
	return nil
}

// swapIn makes v the running version of module id, writing secrets first. The record changes only when the swap
// succeeds: v becomes current and the old current becomes previous. A deploy (fresh) is refused when v is the version
// that runs; a rollback swaps whatever the record holds.
func (r *Runner) swapIn(ctx context.Context, x *jobRun, id string, v version, secrets map[string]string,
	fresh bool) (string, error) {
	if err := r.ensureReady(ctx); err != nil {
		return "", err
	}
	next := specOf(id, v)
	var cur *Spec
	var before core.ModuleState
	var bound error
	r.mutate(func(st *state) {
		if bound = st.checkBinding(id, v.Repo); bound != nil {
			return
		}
		if fresh {
			if bound = st.checkInstalled(id, v.Commit, v.Path); bound != nil {
				return
			}
		}
		if rec := st.Modules[id]; rec != nil {
			s := rec.spec()
			cur, before = &s, rec.State
			rec.State, rec.Since = core.ModuleDeploying, r.now()
		}
	})
	if bound != nil {
		return "", bound
	}
	if len(secrets) > 0 {
		if err := r.d.Runtime.SetSecrets(ctx, next, secrets); err != nil {
			r.setState(id, before)
			return "", fmt.Errorf("secrets: %w", err)
		}
	}
	restored, err := r.d.Runtime.Swap(ctx, cur, next, x.j.log)
	if err != nil {
		if cur != nil {
			if restored {
				r.setState(id, core.ModuleRunning)
				return "", fmt.Errorf("%w; the previous version runs again", err)
			}
			r.setState(id, core.ModuleFailed)
		}
		return "", err
	}
	r.mutate(func(st *state) {
		rec := st.Modules[id]
		if rec == nil {
			rec = &record{ID: id}
			st.Modules[id] = rec
			delete(st.Kept, id) // the tombstone becomes the record
		} else {
			prev := rec.Current
			rec.Previous = &prev
		}
		rec.Current = v
		rec.Desired, rec.State, rec.Since = core.ModuleRunning, core.ModuleRunning, r.now()
	})
	return next.Upstream(), nil
}

// Rollback swaps the previous version back in; a second rollback goes forward again.
func (r *Runner) Rollback(id string) (deployapi.Job, error) {
	rec, err := r.record(id)
	if err != nil {
		return deployapi.Job{}, err
	}
	if rec.Previous == nil {
		return deployapi.Job{}, fmt.Errorf("%w: %s has no previous version", core.ErrConflict, id)
	}
	return r.launch(deployapi.JobRollback, id, []string{StepImage, StepSwap}, func(ctx context.Context, x *jobRun) error {
		rec, err := r.record(id)
		if err != nil || rec.Previous == nil {
			return x.fail(StepImage, errors.New("the previous version is gone"))
		}
		prev := *rec.Previous
		if err := x.step(StepImage, func() (string, error) { return r.ensureImage(ctx, x, specOf(id, prev)) }); err != nil {
			return err
		}
		if err := x.step(StepSwap, func() (string, error) { return r.swapIn(ctx, x, id, prev, nil, false) }); err != nil {
			return err
		}
		r.prune(ctx, id)
		return nil
	})
}

// Start starts the module's current version and makes running its desired state.
func (r *Runner) Start(id string) (deployapi.Job, error) {
	if _, err := r.record(id); err != nil {
		return deployapi.Job{}, err
	}
	return r.launch(deployapi.JobStart, id, []string{StepImage, StepStart}, func(ctx context.Context, x *jobRun) error {
		rec, err := r.record(id)
		if err != nil {
			return x.fail(StepImage, err)
		}
		spec := rec.spec()
		if err := x.step(StepImage, func() (string, error) { return r.ensureImage(ctx, x, spec) }); err != nil {
			r.setState(id, core.ModuleFailed) // it stays down: not allowed, or a rebuild that failed its checks
			return err
		}
		return x.step(StepStart, func() (string, error) {
			r.setDesired(id, core.ModuleRunning)
			if err := r.ensureReady(ctx); err != nil {
				r.setState(id, core.ModuleFailed)
				return "", err
			}
			if err := r.d.Runtime.Start(ctx, spec); err != nil {
				r.setState(id, core.ModuleFailed)
				return "", err
			}
			r.setState(id, core.ModuleRunning)
			return spec.Upstream(), nil
		})
	})
}

// Stop stops the module and makes stopped its desired state.
func (r *Runner) Stop(id string) (deployapi.Job, error) {
	if _, err := r.record(id); err != nil {
		return deployapi.Job{}, err
	}
	return r.launch(deployapi.JobStop, id, []string{StepStop}, func(ctx context.Context, x *jobRun) error {
		rec, err := r.record(id)
		if err != nil {
			return x.fail(StepStop, err)
		}
		return x.step(StepStop, func() (string, error) {
			r.setDesired(id, core.ModuleStopped)
			if err := r.d.Runtime.Stop(ctx, rec.spec()); err != nil {
				r.setState(id, core.ModuleFailed)
				return "", err
			}
			r.setState(id, core.ModuleStopped)
			return "", nil
		})
	})
}

// Remove removes the module's containers, its record and its images; wipeData also deletes its data and secrets.
// Without wipeData the id stays bound to its repo through a tombstone in state.json. With wipeData, an
// id that has no record but kept data (a tombstone, or files of an older removal) gets a wipe-only job; an id with
// nothing kept is core.ErrNotFound either way.
func (r *Runner) Remove(id string, wipeData bool) (deployapi.Job, error) {
	if _, err := r.record(id); err != nil {
		if !errors.Is(err, core.ErrNotFound) || !wipeData {
			return deployapi.Job{}, err
		}
		kept, kerr := r.kept(id)
		if kerr != nil {
			return deployapi.Job{}, kerr
		}
		if !kept {
			return deployapi.Job{}, err
		}
	}
	return r.launch(deployapi.JobRemove, id, []string{StepRemove}, func(ctx context.Context, x *jobRun) error {
		rec, err := r.record(id) // read again: a deploy may have finished in between
		deployed := err == nil
		spec := Spec{ID: id} // a wipe of kept data: the runtime needs only the id
		switch {
		case deployed:
			spec = rec.spec()
		case !wipeData:
			return x.fail(StepRemove, err)
		}
		if err := x.step(StepRemove, func() (string, error) {
			if err := r.d.Runtime.Remove(ctx, spec, wipeData); err != nil {
				if deployed {
					r.setState(id, core.ModuleFailed)
				}
				return "", err
			}
			r.mutate(func(st *state) {
				delete(st.Modules, id)
				if wipeData {
					delete(st.Kept, id)
				} else {
					st.Kept[id] = &tombstone{Repo: rec.Current.Repo, Path: rec.Current.Path,
						Commit: rec.Current.Commit, RemovedAt: r.now()}
				}
			})
			switch {
			case !deployed:
				return "its kept data is wiped", nil
			case wipeData:
				return "removed with its data", nil
			}
			return "removed; its data is kept", nil
		}); err != nil {
			return err
		}
		if err := r.d.Builder.Prune(ctx, id); err != nil {
			r.d.Log.Warn("remove the module's images", zap.String("module", id), zap.Error(err))
		}
		return nil
	})
}

// SetSecrets stores manifest secrets of a deployed module. It is not a job, but it takes the module's slot while
// it writes, so it never races a deploy.
func (r *Runner) SetSecrets(ctx context.Context, id string, values map[string]string) error {
	if err := validModule(id); err != nil {
		return err
	}
	if err := validSecrets(values); err != nil {
		return err
	}
	r.mu.Lock()
	rec := r.st.Modules[id]
	if rec == nil {
		r.mu.Unlock()
		return fmt.Errorf("module %q: %w", id, core.ErrNotFound)
	}
	if holder, busy := r.active[id]; busy {
		r.mu.Unlock()
		return fmt.Errorf("%w: %s is busy with %s", core.ErrConflict, id, holder)
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if !slices.Contains(rec.Current.Manifest.Secrets, name) {
			r.mu.Unlock()
			return fmt.Errorf("%w: %s is not a secret of the manifest", check.ErrInvalid, name)
		}
	}
	spec := rec.spec()
	r.active[id] = "secrets"
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.active, id)
		r.mu.Unlock()
	}()
	return r.d.Runtime.SetSecrets(ctx, spec, maps.Clone(values))
}

// ensureImage checks that s's repo still matches the allowlist (a repo removed from it can no
// longer start or roll back its modules) and that an allowed ref still reaches s's commit, and rebuilds the image of
// s when it is missing (after a move, or a prune): fetch, check, build, the image checks and the sandbox. A rebuild
// takes fresh network inputs (base images by tag, packages), so it is not the image that passed the sandbox at the
// deploy.
func (r *Runner) ensureImage(ctx context.Context, x *jobRun, s Spec) (string, error) {
	repo, err := allow.ParseRepo(s.Repo)
	if err != nil {
		return "", err
	}
	allowed, err := r.d.Allow.Allowed(repo)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "", fmt.Errorf("%w: %s no longer matches the allowlist", core.ErrForbidden, repo)
	}
	ok, err := r.d.Builder.Exists(ctx, s.ID, s.Commit)
	if err != nil {
		return "", err
	}
	if ok {
		if err := r.granted(ctx, x, repo, s.Commit); err != nil {
			return "", err
		}
		return s.Image, nil
	}
	_, _ = fmt.Fprintf(x.j.log, "%s is missing; rebuilding it from %s at %s\n", s.Image, s.Repo, s.Commit)
	dir, cleanup, err := r.workdir()
	if err != nil {
		return "", err
	}
	defer cleanup()
	src := filepath.Join(dir, "src")
	if _, err := r.d.Fetcher.Fetch(ctx, repo, s.Commit, src, x.j.log); err != nil {
		return "", err
	}
	m, ps := check.InspectRecorded(src, s.Path)
	if m.ID != s.ID && !check.HasFatal(ps) {
		ps = append(ps, deployapi.Problem{Code: "manifest.id", Fatal: true, Message: "the manifest's id changed"})
	}
	if _, err := x.problems(ps); err != nil {
		return "", err
	}
	moduleDir, err := check.ModuleDir(src, s.Path)
	if err != nil {
		return "", err
	}
	breq := build.Request{Module: s.ID, Commit: s.Commit, Context: moduleDir, Stage: x.j.data.ID} // as in deploy
	defer r.discard(ctx, breq)
	if err := r.ensureReady(ctx); err != nil {
		return "", err
	}
	image, err := r.d.Builder.Build(ctx, breq, x.j.log)
	if err != nil {
		return "", err
	}
	ps, err = r.d.Builder.CheckImage(ctx, breq, s.Manifest.HTTP.Port)
	if err != nil {
		return "", err
	}
	if _, err := x.problems(ps); err != nil {
		return "", err
	}
	staged := s
	staged.Image = image
	if err := r.d.Runtime.Sandbox(ctx, staged, x.j.log); err != nil {
		return "", fmt.Errorf("the rebuilt image failed the sandbox: %w", err)
	}
	if err := r.d.Builder.Promote(ctx, breq); err != nil {
		return "", err
	}
	return "rebuilt " + s.Image + "; conformance passed", nil
}

// granted checks that an allowed ref of repo still reaches commit, so an image that is still here does not let a
// start or a rollback run a version whose ref the allowlist has dropped; a rebuild checks the same through its fetch.
// Only a definite answer refuses: when the repo cannot be read, the job logs a warning and the image is used, so an
// outage of the git host never keeps the modules down.
func (r *Runner) granted(ctx context.Context, x *jobRun, repo allow.Repo, commit string) error {
	dir, cleanup, err := r.workdir()
	if err != nil {
		return err
	}
	defer cleanup()
	gctx, cancel := context.WithTimeout(ctx, grantTimeout)
	defer cancel()
	err = r.d.Fetcher.Granted(gctx, repo, commit, filepath.Join(dir, "src"), x.j.log)
	if err == nil || errors.Is(err, source.ErrNoRef) || errors.Is(err, source.ErrBadRef) || ctx.Err() != nil {
		return err
	}
	_, _ = fmt.Fprintf(x.j.log, "warning: could not read %s to check that an allowed ref still reaches %s: %v; "+
		"the image is used as it is\n", repo, commit, err)
	r.d.Log.Warn("check a module's commit against the allowed refs", zap.String("module", x.j.data.Module),
		zap.Error(err))
	return nil
}

// discard removes the stage tag of a build, whether or not it was promoted; a failure only costs disk space until
// the module's next prune.
func (r *Runner) discard(ctx context.Context, req build.Request) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discardGrace)
	defer cancel()
	if err := r.d.Builder.Discard(ctx, req); err != nil {
		r.d.Log.Warn("remove a build's stage tag", zap.String("module", req.Module), zap.Error(err))
	}
}

// kept reports whether module id, which has no record, left something behind: a tombstone, or one of the
// runtime's directories of it under the stack folder (state.json is <stack>/data/deployer/state.json).
func (r *Runner) kept(id string) (bool, error) {
	r.mu.Lock()
	tomb := r.st.Kept[id] != nil
	r.mu.Unlock()
	if tomb {
		return true, nil
	}
	deployerDir := filepath.Dir(r.cfg.StateFile)
	dirs := []string{
		filepath.Join(filepath.Dir(deployerDir), "modules", id), // data/modules/<id>
		filepath.Join(deployerDir, "secrets", id),               // data/deployer/secrets/<id>
		filepath.Join(deployerDir, "dbauth", id),                // data/deployer/dbauth/<id>
	}
	for _, d := range dirs {
		_, err := os.Lstat(d)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("kept data of %s: %w", id, err)
		}
	}
	return false, nil
}

// prune removes the module's images other than its current and previous ones.
func (r *Runner) prune(ctx context.Context, id string) {
	rec, err := r.record(id)
	if err != nil {
		return
	}
	keep := []string{build.Tag(id, rec.Current.Commit)}
	if rec.Previous != nil {
		keep = append(keep, build.Tag(id, rec.Previous.Commit))
	}
	if err := r.d.Builder.Prune(ctx, id, keep...); err != nil {
		r.d.Log.Warn("prune old images", zap.String("module", id), zap.Error(err))
	}
}

// record returns a copy of a module's record, or core.ErrNotFound.
func (r *Runner) record(id string) (record, error) {
	if err := validModule(id); err != nil {
		return record{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rec := r.st.Modules[id]
	if rec == nil {
		return record{}, fmt.Errorf("module %q: %w", id, core.ErrNotFound)
	}
	return *rec, nil
}

// mutate changes the state under the lock and saves it.
func (r *Runner) mutate(fn func(st *state)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(r.st)
	if err := r.st.save(r.cfg.StateFile); err != nil {
		r.d.Log.Error("save the state", zap.Error(err))
	}
}

func (r *Runner) setState(id string, s core.ModuleState) {
	r.mutate(func(st *state) {
		if rec := st.Modules[id]; rec != nil && rec.State != s {
			rec.State, rec.Since = s, r.now()
		}
	})
}

func (r *Runner) setDesired(id string, s core.ModuleState) {
	r.mutate(func(st *state) {
		if rec := st.Modules[id]; rec != nil {
			rec.Desired = s
		}
	})
}

// workdir makes a fresh directory for one checkout.
func (r *Runner) workdir() (string, func(), error) {
	if err := os.MkdirAll(r.cfg.WorkDir, 0o700); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(r.cfg.WorkDir, "job-")
	if err != nil {
		return "", nil, err
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

// cleanWork removes the checkouts of a crashed run (jobs, plans and release checks): only what the deployer itself
// makes there.
func (r *Runner) cleanWork() {
	entries, err := os.ReadDir(r.cfg.WorkDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		for _, prefix := range []string{"job-", "plan-", release.WorkPrefix} {
			if strings.HasPrefix(e.Name(), prefix) {
				_ = os.RemoveAll(filepath.Join(r.cfg.WorkDir, e.Name()))
			}
		}
	}
}

func validModule(id string) error {
	if !reModule.MatchString(id) {
		return fmt.Errorf("%w: module id %q", check.ErrInvalid, id)
	}
	return nil
}

// validSecrets checks names and sizes; errors name the secret, never its value.
func validSecrets(values map[string]string) error {
	if len(values) > maxSecrets {
		return fmt.Errorf("%w: at most %d secrets", check.ErrInvalid, maxSecrets)
	}
	for name, v := range values {
		if !reSecret.MatchString(name) || name == contract.SecretKEK || name == contract.SecretDBURL {
			return fmt.Errorf("%w: secret name %q", check.ErrInvalid, name)
		}
		if len(v) > maxSecretBytes {
			return fmt.Errorf("%w: secret %s is longer than %d KiB", check.ErrInvalid, name, maxSecretBytes>>10)
		}
	}
	return nil
}
