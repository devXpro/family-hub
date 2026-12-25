package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/api"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/runtime"
)

// fakeResources answers what it is told and records the history and watch flags.
type fakeResources struct {
	mu      sync.Mutex
	history []bool
	watch   []bool
	disk    deployapi.Disk
	diskErr error
}

func (f *fakeResources) Resources(_ context.Context, history, watch bool) (deployapi.Resources, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.history = append(f.history, history)
	f.watch = append(f.watch, watch)
	r := deployapi.Resources{SampledAt: time.Unix(1_700_000_000, 0).UTC(), IntervalS: 2,
		Host: deployapi.HostResources{CPUs: 4, MemTotal: 8 << 30, MemUsed: 2 << 30, CPU: 14.3},
		Containers: []deployapi.ContainerResources{{Name: "fh-mod-web", Group: deployapi.GroupModule, Module: "web",
			Role: deployapi.RoleMain, Mem: 9 << 20, MemLimit: 384 << 20, CPU: 0.03}}}
	if history {
		r.Containers[0].History = &deployapi.History{StepS: 10, Mem: []uint64{1, 2}, CPU: []float64{0, 0.5}}
	}
	return r, nil
}

func (f *fakeResources) Disk(context.Context) (deployapi.Disk, error) { return f.disk, f.diskErr }

func TestResourceRoutes(t *testing.T) {
	res := &fakeResources{disk: deployapi.Disk{Disk: deployapi.DiskTotals{Total: 100}, Clean: deployapi.DiskClean{
		Job: "job_aaaaaaaaaaaaaaaa", Last: &deployapi.CleanDone{At: time.Unix(1_700_000_000, 0).UTC(),
			CleanResult: deployapi.CleanResult{Freed: 7, Items: []deployapi.DiskItem{{Item: deployapi.ItemBuildCache, Bytes: 7}}}}}}}
	var cleanErr error
	cleans := 0
	clean := func() (deployapi.Job, error) {
		cleans++
		return deployapi.Job{ID: "job_bbbbbbbbbbbbbbbb", Kind: jobs.JobClean, State: deployapi.JobRunning}, cleanErr
	}
	e := newEnv(t, api.WithResources(res, clean))

	w := e.serve(e.signed(t, http.MethodGet, "/v1/resources", ""))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var r deployapi.Resources
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &r))
	assert.Equal(t, 4, r.Host.CPUs)
	assert.Nil(t, r.Containers[0].History)
	assert.NotContains(t, w.Body.String(), `"history"`)

	w = e.serve(e.signed(t, http.MethodGet, "/v1/resources?history=1", ""))
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &r))
	require.NotNil(t, r.Containers[0].History)
	assert.Equal(t, []bool{false, true}, res.history)
	assert.Equal(t, []bool{false, false}, res.watch, "only ?watch=1 watches")

	w = e.serve(e.signed(t, http.MethodGet, "/v1/resources?watch=1", ""))
	require.Equal(t, http.StatusOK, w.Code)
	w = e.serve(e.signed(t, http.MethodGet, "/v1/resources?history=1&watch=1", ""))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []bool{false, true, false, true}, res.history)
	assert.Equal(t, []bool{false, false, true, true}, res.watch)

	for _, q := range []string{"history=yes", "watch=true"} {
		w = e.serve(e.signed(t, http.MethodGet, "/v1/resources?"+q, ""))
		assert.Equal(t, http.StatusBadRequest, w.Code, q)
	}
	assert.Len(t, res.watch, 4, "a bad flag never reaches the sampler")

	w = e.serve(e.signed(t, http.MethodGet, "/v1/resources/disk", ""))
	require.Equal(t, http.StatusOK, w.Code)
	var d deployapi.Disk
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &d))
	assert.Equal(t, res.disk, d)

	for _, body := range []string{"", "{}"} {
		w = e.serve(e.signed(t, http.MethodPost, "/v1/disk/clean", body))
		require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
		var j deployapi.Job
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &j))
		assert.Equal(t, "clean", j.Kind)
	}
	w = e.serve(e.signed(t, http.MethodPost, "/v1/disk/clean", `{"all":true}`))
	assert.Equal(t, http.StatusBadRequest, w.Code, "no options")
	assert.Equal(t, 2, cleans)

	cleanErr = fmt.Errorf("%w: a deploy job runs", jobs.ErrBusy)
	w = e.serve(e.signed(t, http.MethodPost, "/v1/disk/clean", ""))
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.JSONEq(t, `{"error":"busy","message":"conflict: busy: a deploy job runs"}`, w.Body.String())
	cleanErr = fmt.Errorf("the disk clean: %w", core.ErrNotFound)
	w = e.serve(e.signed(t, http.MethodPost, "/v1/disk/clean", ""))
	assert.Equal(t, http.StatusNotFound, w.Code)

	// Unsigned: 401, as everywhere.
	req := httptest.NewRequest(http.MethodGet, "/v1/resources", http.NoBody)
	assert.Equal(t, http.StatusUnauthorized, e.serve(req).Code)
}

func TestResourceRoutesNeedTheOption(t *testing.T) {
	e := newEnv(t)
	for _, target := range []string{"/v1/resources", "/v1/resources/disk"} {
		assert.Equal(t, http.StatusNotFound, e.serve(e.signed(t, http.MethodGet, target, "")).Code, target)
	}
	assert.Equal(t, http.StatusNotFound, e.serve(e.signed(t, http.MethodPost, "/v1/disk/clean", "")).Code)
}

// Before the disk was ever measured the answer is 503, which the hub shows as the deployer not answering yet.
func TestDiskNotMeasuredIs503(t *testing.T) {
	res := &fakeResources{diskErr: runtime.ErrDiskNotMeasured}
	e := newEnv(t, api.WithResources(res, func() (deployapi.Job, error) { return deployapi.Job{}, nil }))
	w := e.serve(e.signed(t, http.MethodGet, "/v1/resources/disk", ""))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.JSONEq(t, `{"error":"unavailable","message":"the disk is not measured yet"}`, w.Body.String())
}
