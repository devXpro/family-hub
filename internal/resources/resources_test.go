package resources_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/resources"
	"github.com/devXpro/family-hub/pkg/contract"
)

var (
	started = time.Date(2026, 12, 25, 0, 30, 0, 0, time.UTC)
	sampled = time.Date(2026, 12, 25, 5, 30, 12, 0, time.UTC)
)

// sample is the deployer's answer with the hub's core, browser (a main container and two workers, one whose record is
// gone) and librus (main, a process and its database), in a shuffled order.
func sample() deployapi.Resources {
	return deployapi.Resources{SampledAt: sampled, IntervalS: 2,
		Host: deployapi.HostResources{CPUs: 4, MemTotal: 8000, MemUsed: 3000, CPU: 14.3},
		Containers: []deployapi.ContainerResources{
			{Name: "fh-mod-librus.db", Group: deployapi.GroupModule, Module: "librus", Role: deployapi.RoleDB,
				Mem: 200, MemLimit: 1000, CPU: 0.1},
			{Name: "fh-mod-browser.w-7f3a", Group: deployapi.GroupModule, Module: "browser",
				Role: deployapi.RoleWorker, Worker: "w-7f3a", Mem: 1600, MemCache: 12, MemLimit: 2000, CPU: 10.5,
				StartedAt: started, PeakMem1h: 1793, PeakCPU1h: 34.6,
				History: &deployapi.History{StepS: 10, Mem: []uint64{0, 1200}, CPU: []float64{0, 22.5}}},
			{Name: "fh-modules", Group: deployapi.GroupCore, Role: deployapi.RoleBuilder, Mem: 160, MemCache: 1500,
				MemLimit: 2000},
			{Name: "fh-hub", Group: deployapi.GroupCore, Role: deployapi.RoleService, Service: "hub", Mem: 28,
				MemLimit: 256, CPU: 0.35, StartedAt: started, PeakMem1h: 30, PeakCPU1h: 2.1},
			{Name: "fh-mod-librus", Group: deployapi.GroupModule, Module: "librus", Role: deployapi.RoleMain,
				Mem: 50, MemLimit: 300, CPU: 0.04},
			{Name: "fh-mod-librus.sync", Group: deployapi.GroupModule, Module: "librus",
				Role: deployapi.RoleProcess, Process: "sync", Mem: 60, MemLimit: 300, CPU: 0.1},
			{Name: "fh-mod-browser", Group: deployapi.GroupModule, Module: "browser", Role: deployapi.RoleMain,
				Mem: 9, MemLimit: 400, CPU: 0.03},
			{Name: "fh-mod-browser.w-gone", Group: deployapi.GroupModule, Module: "browser",
				Role: deployapi.RoleWorker, Worker: "w-gone", Mem: 1, MemLimit: 2000},
			{Name: "fh-cloudflared", Group: deployapi.GroupCore, Role: deployapi.RoleService,
				Service: "cloudflared", Mem: 20, MemLimit: 128, CPU: 0.2},
		}}
}

// TestResources: the containers grouped (core first, then the modules by memory, each in role order), the workers'
// people named with their family colour, the hub's sums and the rest of the server; history only when asked.
func TestResources(t *testing.T) {
	e := newTenv(t)
	e.dep.set(func(f *fakeDeployer) { f.res = sample() })
	code, body := e.call(http.MethodGet, "/api/admin/resources")
	require.Equal(t, http.StatusOK, code, body)
	assert.JSONEq(t, `{
	  "sampled_at": "2026-12-25T05:30:12Z", "interval_s": 2,
	  "host": {"cpus": 4, "mem_total": 8000, "mem_used": 3000, "mem_free": 5000, "cpu": 14.3},
	  "hub": {"mem": 2128, "cpu": 11.32, "containers": 9},
	  "other": {"mem": 872, "cpu": 2.98},
	  "groups": [
	    {"kind": "core", "mem": 208, "cpu": 0.55, "containers": [
	      {"name": "fh-cloudflared", "role": "service", "service": "cloudflared", "mem": 20, "mem_cache": 0,
	       "mem_limit": 128, "cpu": 0.2},
	      {"name": "fh-hub", "role": "service", "service": "hub", "mem": 28, "mem_cache": 0, "mem_limit": 256,
	       "cpu": 0.35, "started_at": "2026-12-25T00:30:00Z", "peak_mem_1h": 30, "peak_cpu_1h": 2.1},
	      {"name": "fh-modules", "role": "builder", "mem": 160, "mem_cache": 1500, "mem_limit": 2000, "cpu": 0}
	    ]},
	    {"kind": "module", "id": "browser", "mem": 1610, "cpu": 10.53, "containers": [
	      {"name": "fh-mod-browser", "role": "main", "mem": 9, "mem_cache": 0, "mem_limit": 400, "cpu": 0.03},
	      {"name": "fh-mod-browser.w-7f3a", "role": "worker", "worker": "w-7f3a",
	       "person": {"name": "Roman", "color": 4}, "mem": 1600, "mem_cache": 12, "mem_limit": 2000, "cpu": 10.5,
	       "started_at": "2026-12-25T00:30:00Z", "peak_mem_1h": 1793, "peak_cpu_1h": 34.6},
	      {"name": "fh-mod-browser.w-gone", "role": "worker", "worker": "w-gone", "mem": 1, "mem_cache": 0,
	       "mem_limit": 2000, "cpu": 0}
	    ]},
	    {"kind": "module", "id": "librus", "mem": 310, "cpu": 0.24, "containers": [
	      {"name": "fh-mod-librus", "role": "main", "mem": 50, "mem_cache": 0, "mem_limit": 300, "cpu": 0.04},
	      {"name": "fh-mod-librus.sync", "role": "process", "process": "sync", "mem": 60, "mem_cache": 0,
	       "mem_limit": 300, "cpu": 0.1},
	      {"name": "fh-mod-librus.db", "role": "db", "mem": 200, "mem_cache": 0, "mem_limit": 1000, "cpu": 0.1}
	    ]}
	  ]}`, body)
	assert.Equal(t, 4, contract.FamilyColorIndex(1), "Roman joined second: the colour above")
	assert.Equal(t, []bool{false}, e.dep.histories)
	assert.Equal(t, []bool{false}, e.dep.watches, "a one-off read (the admin row) does not watch")

	code, body = e.call(http.MethodGet, "/api/admin/resources?history=1")
	require.Equal(t, http.StatusOK, code, body)
	assert.Contains(t, body, `"history":{"step_s":10,"mem":[0,1200],"cpu":[0,22.5]}`)
	assert.Equal(t, []bool{false, true}, e.dep.histories)
	assert.Equal(t, []bool{false, false}, e.dep.watches)

	code, body = e.call(http.MethodGet, "/api/admin/resources?watch=1")
	require.Equal(t, http.StatusOK, code, body)
	assert.Equal(t, []bool{false, false, true}, e.dep.watches, "the page's live poll: the deployer samples fast")
}

// The rest of the server never goes below zero; an empty hub has the core group alone, with no containers.
func TestResourcesClamps(t *testing.T) {
	e := newTenv(t)
	e.dep.set(func(f *fakeDeployer) {
		f.res = deployapi.Resources{Host: deployapi.HostResources{MemTotal: 100, MemUsed: 120, CPU: 1},
			Containers: []deployapi.ContainerResources{{Name: "fh-hub", Group: deployapi.GroupCore,
				Role: deployapi.RoleService, Service: "hub", Mem: 200, CPU: 3}}}
	})
	code, body := e.call(http.MethodGet, "/api/admin/resources")
	require.Equal(t, http.StatusOK, code, body)
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	assert.Equal(t, map[string]any{"mem": 0.0, "cpu": 0.0}, got["other"])
	assert.Equal(t, 0.0, got["host"].(map[string]any)["mem_free"])

	e.dep.set(func(f *fakeDeployer) { f.res = deployapi.Resources{} })
	_, body = e.call(http.MethodGet, "/api/admin/resources")
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	assert.Equal(t, []any{map[string]any{"kind": "core", "mem": 0.0, "cpu": 0.0, "containers": []any{}}}, got["groups"])
}

// Superadmin only; the clean needs step-up; the deployer down, missing or without the API is 503.
func TestGuardsAndUnavailable(t *testing.T) {
	e := newTenv(t)
	e.as("per_anna", true)
	for _, target := range []string{"/api/admin/resources", "/api/admin/resources/disk",
		"/api/admin/modules/librus/resources"} {
		code, _ := e.call(http.MethodGet, target)
		assert.Equal(t, http.StatusForbidden, code, target)
	}
	code, _ := e.call(http.MethodPost, "/api/admin/resources/disk/clean")
	assert.Equal(t, http.StatusForbidden, code)
	e.as("per_root", false)
	code, body := e.call(http.MethodPost, "/api/admin/resources/disk/clean")
	assert.Equal(t, http.StatusForbidden, code)
	assert.Contains(t, body, "step_up_required")

	e.dep.set(func(f *fakeDeployer) { f.err = assert.AnError })
	e.as("per_root", true)
	for _, target := range []string{"/api/admin/resources", "/api/admin/resources/disk",
		"/api/admin/modules/librus/resources"} {
		code, body := e.call(http.MethodGet, target)
		assert.Equal(t, http.StatusServiceUnavailable, code, target)
		assert.Contains(t, body, `"error":"deployer_unavailable"`)
	}

	none := resources.New(resources.Deps{Sessions: e.sess, Registry: nil, Store: e.st}, resources.Options{})
	e.engine = ginEngine(none)
	code, body = e.call(http.MethodGet, "/api/admin/resources")
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.Contains(t, body, `"error":"deployer_unavailable"`)
	code, _ = e.call(http.MethodPost, "/api/admin/resources/disk/clean")
	assert.Equal(t, http.StatusServiceUnavailable, code)
}

// diskSample is the deployer's disk: kindergarten and librus on disk, browser with only its image.
func diskSample() deployapi.Disk {
	return deployapi.Disk{MeasuredAt: time.Date(2026, 12, 25, 5, 25, 0, 0, time.UTC),
		Disk:  deployapi.DiskTotals{Total: 78000, Used: 47000, Free: 27000, Reserved: 4000},
		Kinds: deployapi.DiskKinds{BuildCache: 21000, Images: 19000, Data: 2500, Files: 500},
		Modules: []deployapi.ModuleDisk{
			{Module: "librus", Image: 2500, ImageVersions: 2, DB: 500},
			{Module: "kindergarten", Image: 4200, ImageVersions: 2, Files: 2},
			{Module: "reminders", Image: 300, ImageVersions: 1, DB: 450},
		},
		Core: []deployapi.DiskItem{{Item: deployapi.ItemBuildCache, Bytes: 13000},
			{Item: deployapi.ItemBuilderCache, Bytes: 8000}},
		Reclaimable: deployapi.Reclaimable{Total: 19000, Items: []deployapi.DiskItem{
			{Item: deployapi.ItemBuildCache, Bytes: 12000}, {Item: deployapi.ItemImagesDangling, Bytes: 7000}}},
	}
}

// TestDisk: the hub's total by kind and the rest of the disk, the modules by their total, and the families from the
// modules' reports: an account the hub no longer has and the unclaimed database bytes count as shared; a module
// without usage or with a failed report is not reporting.
func TestDisk(t *testing.T) {
	e := newTenv(t)
	e.dep.set(func(f *fakeDeployer) { f.disk = diskSample() })
	e.usage.reports["librus"] = contract.Usage{Accounts: []contract.AccountUsage{{Account: "acc_a", Bytes: 120},
		{Account: "acc_b", Bytes: 30}, {Account: "acc_deleted", Bytes: 7}}, Shared: 10}
	e.usage.reports["reminders"] = contract.Usage{Accounts: []contract.AccountUsage{{Account: "acc_b", Bytes: 200},
		{Account: "acc_a", Bytes: 5}, {Account: "acc_root", Bytes: -3}}, Shared: 200}
	code, body := e.call(http.MethodGet, "/api/admin/resources/disk")
	require.Equal(t, http.StatusOK, code, body)
	assert.JSONEq(t, `{
	  "measured_at": "2026-12-25T05:25:00Z",
	  "disk": {"total": 78000, "used": 47000, "free": 27000, "reserved": 4000},
	  "hub": {"total": 43000, "build_cache": 21000, "images": 19000, "data": 2500, "files": 500},
	  "other": 4000,
	  "modules": [
	    {"id": "kindergarten", "total": 4202, "image": 4200, "image_versions": 2, "db": 0, "files": 2},
	    {"id": "librus", "total": 3000, "image": 2500, "image_versions": 2, "db": 500, "files": 0},
	    {"id": "reminders", "total": 750, "image": 300, "image_versions": 1, "db": 450, "files": 0}
	  ],
	  "core": [{"item": "build_cache", "bytes": 13000}, {"item": "builder_cache", "bytes": 8000}],
	  "reclaimable": {"total": 19000, "items": [{"item": "build_cache", "bytes": 12000},
	    {"item": "images_dangling", "bytes": 7000}]},
	  "families": {
	    "items": [
	      {"family_id": "acc_b", "name": "Nowakowie", "bytes": 230,
	       "modules": [{"id": "reminders", "bytes": 200}, {"id": "librus", "bytes": 30}]},
	      {"family_id": "acc_a", "name": "Kowalscy", "bytes": 125,
	       "modules": [{"id": "librus", "bytes": 120}, {"id": "reminders", "bytes": 5}]},
	      {"family_id": "acc_root", "name": "Admins", "bytes": 0, "modules": []}
	    ],
	    "shared": 595,
	    "not_reporting": ["browser", "kindergarten"]
	  },
	  "clean": {"running": false, "job": null, "last": null}
	}`, body)

	// Shared above: librus max(10 + 7 of a gone account, 500 − 150) = 350, reminders max(200, 450 − 205) = 245.
	e.usage.fail["reminders"] = true
	e.clk.add(11 * time.Minute)
	_, body = e.call(http.MethodGet, "/api/admin/resources/disk")
	var got struct {
		Families struct {
			Shared       uint64          `json:"shared"`
			NotReporting []core.ModuleID `json:"not_reporting"`
		} `json:"families"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	assert.Equal(t, []core.ModuleID{"browser", "kindergarten", "reminders"}, got.Families.NotReporting)
	assert.Equal(t, uint64(350), got.Families.Shared)
}

// A module's report never adds up past what it stores: negative bytes count as none, huge ones saturate instead of
// wrapping, and a report larger than the module's measured database and files is scaled down to them.
func TestUsageSumsAreBounded(t *testing.T) {
	e := newTenv(t)
	e.dep.set(func(f *fakeDeployer) { f.disk = diskSample() })
	e.usage.reports["librus"] = contract.Usage{Accounts: []contract.AccountUsage{
		{Account: "acc_a", Bytes: math.MaxInt64}, {Account: "acc_a", Bytes: math.MaxInt64},
		{Account: "acc_b", Bytes: -1 << 40}}, Shared: math.MaxInt64}
	e.usage.reports["reminders"] = contract.Usage{Accounts: []contract.AccountUsage{{Account: "acc_b", Bytes: 900}},
		Shared: 900}
	code, body := e.call(http.MethodGet, "/api/admin/resources/disk")
	require.Equal(t, http.StatusOK, code, body)
	var got struct {
		Families struct {
			Items []struct {
				FamilyID string `json:"family_id"`
				Bytes    uint64 `json:"bytes"`
				Modules  []struct {
					ID    string `json:"id"`
					Bytes uint64 `json:"bytes"`
				} `json:"modules"`
			} `json:"items"`
			Shared uint64 `json:"shared"`
		} `json:"families"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	bytes := map[string]uint64{}
	for _, f := range got.Families.Items {
		for _, m := range f.Modules {
			bytes[f.FamilyID+"/"+m.ID] += m.Bytes
		}
	}
	// librus stores 500: its three huge parts are scaled to a third each (166); reminders stores 450 and claims 1800.
	assert.Equal(t, map[string]uint64{"acc_a/librus": 332, "acc_b/reminders": 225}, bytes)
	assert.LessOrEqual(t, got.Families.Shared, uint64(500+450))
	assert.Equal(t, uint64((500-332)+225), got.Families.Shared, "librus: what no family claims of its 500")
}

// The reports are asked at most every 10 minutes, a failed one again after a minute, and only of the running modules
// that declare usage.
func TestUsageIsCached(t *testing.T) {
	e := newTenv(t)
	e.dep.set(func(f *fakeDeployer) { f.disk = diskSample() })
	e.usage.reports["librus"] = contract.Usage{Accounts: []contract.AccountUsage{}}
	e.usage.fail["reminders"] = true
	get := func() {
		code, body := e.call(http.MethodGet, "/api/admin/resources/disk")
		require.Equal(t, http.StatusOK, code, body)
	}
	get()
	assert.ElementsMatch(t, []core.ModuleID{"librus", "reminders"}, e.usage.callsOf())
	get()
	assert.Len(t, e.usage.callsOf(), 2, "cached")
	e.clk.add(time.Minute)
	get()
	assert.Len(t, e.usage.callsOf(), 3, "the failed one again after a minute")
	assert.Equal(t, core.ModuleID("reminders"), e.usage.callsOf()[2])
	e.clk.add(9 * time.Minute)
	get()
	assert.Len(t, e.usage.callsOf(), 5, "both after 10 minutes")
}

// A slow module does not hold the answer past UsageWait: the families answer without it, and its report counts once it
// came.
func TestSlowUsageDoesNotHoldTheDisk(t *testing.T) {
	e := newTenvWith(t, resources.Options{UsageWait: 50 * time.Millisecond})
	e.dep.set(func(f *fakeDeployer) { f.disk = diskSample() })
	e.usage.reports["librus"] = contract.Usage{Accounts: []contract.AccountUsage{{Account: "acc_a", Bytes: 9}}}
	e.usage.delay = 300 * time.Millisecond
	start := time.Now()
	_, body := e.call(http.MethodGet, "/api/admin/resources/disk")
	assert.Less(t, time.Since(start), 250*time.Millisecond)
	assert.Contains(t, body, `"not_reporting":["browser","kindergarten","librus","reminders"]`)
	assert.Eventually(t, func() bool {
		_, body := e.call(http.MethodGet, "/api/admin/resources/disk")
		return contains(body, `"not_reporting":["browser","kindergarten"]`)
	}, 3*time.Second, 50*time.Millisecond)
}

// TestModuleResources: one module's containers, sums, limit and disk; 404 for a module the hub does not have.
func TestModuleResources(t *testing.T) {
	e := newTenv(t)
	e.dep.set(func(f *fakeDeployer) { f.res, f.disk = sample(), diskSample() })
	code, body := e.call(http.MethodGet, "/api/admin/modules/librus/resources")
	require.Equal(t, http.StatusOK, code, body)
	assert.JSONEq(t, `{"id": "librus", "mem": 310, "cpu": 0.24, "mem_limit": 1600,
	  "disk": {"total": 3000, "image": 2500, "image_versions": 2, "db": 500, "files": 0},
	  "containers": [
	    {"name": "fh-mod-librus", "role": "main", "mem": 50, "mem_cache": 0, "mem_limit": 300, "cpu": 0.04},
	    {"name": "fh-mod-librus.sync", "role": "process", "process": "sync", "mem": 60, "mem_cache": 0,
	     "mem_limit": 300, "cpu": 0.1},
	    {"name": "fh-mod-librus.db", "role": "db", "mem": 200, "mem_cache": 0, "mem_limit": 1000, "cpu": 0.1}
	  ]}`, body)

	code, body = e.call(http.MethodGet, "/api/admin/modules/reminders/resources")
	require.Equal(t, http.StatusOK, code, body)
	assert.JSONEq(t, `{"id": "reminders", "mem": 0, "cpu": 0, "mem_limit": 0,
	  "disk": {"total": 750, "image": 300, "image_versions": 1, "db": 450, "files": 0}, "containers": []}`, body,
		"a module that runs no container now")

	e.dep.mu.Lock()
	assert.Equal(t, []bool{false, false}, e.dep.watches, "a module's page reads once; it does not watch")
	e.dep.mu.Unlock()

	code, _ = e.call(http.MethodGet, "/api/admin/modules/nope/resources")
	assert.Equal(t, http.StatusNotFound, code)
}

// TestClean: step-up → 202 with the job, audited with its id; the disk shows it running; once it ends, the end is
// audited with the bytes freed, and the disk shows the last clean. 409 busy while a job runs. Nothing names a family.
func TestClean(t *testing.T) {
	e := newTenvWith(t, resources.Options{JobPoll: 10 * time.Millisecond})
	e.dep.set(func(f *fakeDeployer) { f.disk = diskSample() })
	e.as("per_root", true)
	code, body := e.call(http.MethodPost, "/api/admin/resources/disk/clean")
	require.Equal(t, http.StatusAccepted, code, body)
	assert.JSONEq(t, `{"job":"job_clean"}`, body)

	_, body = e.call(http.MethodGet, "/api/admin/resources/disk")
	assert.Contains(t, body, `"clean":{"running":true,"job":"job_clean","last":null}`)

	e.dep.finishClean(18200)
	assert.Eventually(t, func() bool { return len(cleanEntries(e)) == 2 }, 3*time.Second, 10*time.Millisecond)
	entries := cleanEntries(e)
	assert.Equal(t, map[string]string{"job": "job_clean", "state": "started"}, entries[0].Detail)
	assert.Equal(t, map[string]string{"job": "job_clean", "state": "succeeded", "freed": "18200"}, entries[1].Detail)
	for _, a := range entries {
		assert.Equal(t, core.PersonID("per_root"), a.Actor)
		assert.Equal(t, "disk", a.Target)
	}
	_, body = e.call(http.MethodGet, "/api/admin/resources/disk")
	assert.Contains(t, body, `"clean":{"running":false,"job":null,"last":{"at":"2026-12-25T07:10:00Z","freed":18200}}`)

	e.dep.set(func(f *fakeDeployer) { f.cleanErr = assert.AnError })
	code, _ = e.call(http.MethodPost, "/api/admin/resources/disk/clean")
	assert.Equal(t, http.StatusServiceUnavailable, code)
	e.dep.set(func(f *fakeDeployer) { f.cleanErr = errConflict })
	code, body = e.call(http.MethodPost, "/api/admin/resources/disk/clean")
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, body, `"error":"busy"`)
	assert.Len(t, cleanEntries(e), 2, "a refused clean is not audited")
}

func cleanEntries(e *tenv) []core.AuditEntry {
	var out []core.AuditEntry
	for _, a := range e.st.AuditEntries() {
		if a.Action == resources.ActionClean {
			out = append(out, a)
		}
	}
	return out
}

var errConflict = fmt.Errorf("deployer: 409 busy: %w", core.ErrConflict)

func ginEngine(s *resources.Service) *gin.Engine {
	r := gin.New()
	s.RegisterRoutes(r)
	return r
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
