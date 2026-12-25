package resources_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/resources"
	"github.com/devXpro/family-hub/internal/workers"
	"github.com/devXpro/family-hub/pkg/contract"
)

func init() { gin.SetMode(gin.TestMode) }

// fakeDeployer is the deployer's resources API and its jobs, with settable answers.
type fakeDeployer struct {
	mu        sync.Mutex
	res       deployapi.Resources
	disk      deployapi.Disk
	err       error
	cleanErr  error
	job       deployapi.Job
	jobReads  int
	histories []bool
	watches   []bool
}

func (f *fakeDeployer) Resources(_ context.Context, history, watch bool) (deployapi.Resources, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.histories = append(f.histories, history)
	f.watches = append(f.watches, watch)
	r := f.res
	if !history {
		r.Containers = append([]deployapi.ContainerResources(nil), r.Containers...)
		for i := range r.Containers {
			r.Containers[i].History = nil
		}
	}
	return r, f.err
}

func (f *fakeDeployer) Disk(context.Context) (deployapi.Disk, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.disk, f.err
}

func (f *fakeDeployer) CleanDisk(context.Context) (deployapi.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cleanErr != nil {
		return deployapi.Job{}, f.cleanErr
	}
	f.job = deployapi.Job{ID: "job_clean", Kind: "clean", State: deployapi.JobRunning,
		StartedAt: time.Date(2026, 12, 25, 7, 0, 0, 0, time.UTC)}
	f.disk.Clean.Job = f.job.ID
	return f.job, nil
}

func (f *fakeDeployer) Job(_ context.Context, id string) (deployapi.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.jobReads++
	if id != f.job.ID {
		return deployapi.Job{}, core.ErrNotFound
	}
	return f.job, nil
}

// finishClean ends the clean job with freed bytes, as the deployer then reports it in the disk.
func (f *fakeDeployer) finishClean(freed uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.job.State = deployapi.JobSucceeded
	f.job.FinishedAt = time.Date(2026, 12, 25, 7, 10, 0, 0, time.UTC)
	f.disk.Clean = deployapi.DiskClean{Last: &deployapi.CleanDone{At: f.job.FinishedAt,
		CleanResult: deployapi.CleanResult{Freed: freed, Items: []deployapi.DiskItem{
			{Item: deployapi.ItemImagesDangling, Bytes: freed}}}}}
}

func (f *fakeDeployer) set(fn func(f *fakeDeployer)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

// fakeUsage answers the modules' usage reports.
type fakeUsage struct {
	mu      sync.Mutex
	reports map[core.ModuleID]contract.Usage
	fail    map[core.ModuleID]bool
	delay   time.Duration
	calls   []core.ModuleID
}

func (f *fakeUsage) Usage(ctx context.Context, m core.ModuleID) (contract.Usage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, m)
	u, fail, delay := f.reports[m], f.fail[m], f.delay
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return contract.Usage{}, ctx.Err()
		}
	}
	if fail {
		return contract.Usage{}, errors.New("the module did not answer")
	}
	return u, nil
}

func (f *fakeUsage) callsOf() []core.ModuleID {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.ModuleID(nil), f.calls...)
}

// fakeWorkers is the hub's records of the workers.
type fakeWorkers struct{ recs []workers.Record }

func (f fakeWorkers) ListWorkers(context.Context) ([]workers.Record, error) { return f.recs, nil }

// fakeSessions lets a set viewer in, with or without a fresh step-up.
type fakeSessions struct {
	mu     sync.Mutex
	viewer *core.Viewer
	stepUp bool
}

func (f *fakeSessions) Viewer(*http.Request) (core.Viewer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.viewer == nil {
		return core.Viewer{}, core.ErrNoSession
	}
	return *f.viewer, nil
}

func (f *fakeSessions) RequireViewer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := f.Viewer(r)
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "no_session"})
			return
		}
		next.ServeHTTP(w, r.WithContext(core.WithViewer(r.Context(), v)))
	})
}

func (f *fakeSessions) RequireStepUp(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		ok := f.stepUp
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "step_up_required"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (f *fakeSessions) SameOrigin(next http.Handler) http.Handler { return next }

// clock is a test's time, moved by hand.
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

// tenv is the routes over a real module registry (modules.Service on the in-memory store) with the modules
// "browser" (workers, no usage), "librus" (usage, a database), "reminders" (usage) and "kindergarten" (no usage),
// two families, and a superadmin.
type tenv struct {
	t      *testing.T
	st     *admintest.Store
	dep    *fakeDeployer
	usage  *fakeUsage
	sess   *fakeSessions
	clk    *clock
	svc    *resources.Service
	engine *gin.Engine
	ppl    map[string]core.Person
	accs   map[string]core.Account
}

func newTenv(t *testing.T) *tenv { return newTenvWith(t, resources.Options{}) }

func newTenvWith(t *testing.T, o resources.Options) *tenv {
	t.Helper()
	st, md := admintest.NewStore(), admintest.NewDeployer()
	for id, usage := range map[string]bool{"browser": false, "librus": true, "reminders": true, "kindergarten": false} {
		md.SetInfo(deployapi.ModuleInfo{ID: id, Commit: strings.Repeat("1", 40), State: "running",
			Manifest: contract.Manifest{ID: id, Name: id, Usage: usage}})
	}
	mods := modules.New(st, md, nil, nil, modules.Options{})
	t.Cleanup(func() { _ = mods.OnStop(context.Background()) })
	require.NoError(t, mods.Sync(t.Context()))

	e := &tenv{t: t, st: st, dep: &fakeDeployer{}, usage: &fakeUsage{reports: map[core.ModuleID]contract.Usage{},
		fail: map[core.ModuleID]bool{}}, sess: &fakeSessions{},
		clk: &clock{t: time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC)}, ppl: map[string]core.Person{},
		accs: map[string]core.Account{}}
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, a := range []struct{ acc, name string }{{"acc_a", "Kowalscy"}, {"acc_b", "Nowakowie"}, {"acc_root", "Admins"}} {
		acc := core.Account{ID: core.AccountID(a.acc), Name: a.name, CreatedAt: created}
		require.NoError(t, st.Accounts().Create(t.Context(), acc))
		e.accs[a.acc] = acc
	}
	for i, p := range []struct{ id, acc, name string }{{"per_anna", "acc_a", "Anna"}, {"per_roman", "acc_a", "Roman"},
		{"per_owner_b", "acc_b", "Ola"}, {"per_root", "acc_root", "Root"}} {
		role := core.RoleMember
		if i != 1 {
			role = core.RoleOwner
		}
		pp := core.Person{ID: core.PersonID(p.id), AccountID: core.AccountID(p.acc), Name: p.name, Role: role,
			Superadmin: p.id == "per_root", CreatedAt: created.Add(time.Duration(i) * time.Hour)}
		require.NoError(t, st.People().Create(t.Context(), pp))
		e.ppl[p.id] = pp
	}
	recs := fakeWorkers{recs: []workers.Record{
		{ID: "w-7f3a", Module: "browser", Account: "acc_a", Person: "per_roman"},
		{ID: "w-gone", Module: "browser", Account: "acc_a", Person: "per_nobody"},
	}}
	e.svc = resources.New(resources.Deps{Deployer: e.dep, Registry: mods, Workers: recs, Store: st, Caller: e.usage,
		Sessions: e.sess, Site: core.Site{PublicURL: "https://hub.test", ClientIP: core.ClientIPRemote},
		Now: e.clk.now}, o)
	t.Cleanup(func() { _ = e.svc.OnStop(context.Background()) })
	e.engine = gin.New()
	e.svc.RegisterRoutes(e.engine)
	e.as("per_root", false)
	return e
}

func (e *tenv) as(person string, stepUp bool) {
	p := e.ppl[person]
	e.sess.mu.Lock()
	defer e.sess.mu.Unlock()
	e.sess.viewer = &core.Viewer{Person: p, Account: e.accs[string(p.AccountID)]}
	e.sess.stepUp = stepUp
}

func (e *tenv) call(method, target string) (int, string) {
	req := httptest.NewRequest(method, target, nil)
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, req)
	body, _ := io.ReadAll(w.Body)
	return w.Code, string(body)
}
