package api_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/deployer/api"
	"github.com/devXpro/family-hub/internal/deployer/check"
)

// fakeWorkers records the worker calls and answers what it is told.
type fakeWorkers struct {
	mu    sync.Mutex
	got   []deployapi.WorkerRequest
	gone  []string
	err   error
	known []deployapi.WorkerInfo
}

func (f *fakeWorkers) CreateWorker(_ context.Context, req deployapi.WorkerRequest) (deployapi.WorkerStarted, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, req)
	if f.err != nil {
		return deployapi.WorkerStarted{}, f.err
	}
	return deployapi.WorkerStarted{IP: "10.231.3.128"}, nil
}

func (f *fakeWorkers) DeleteWorker(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gone = append(f.gone, id)
	return f.err
}

func (f *fakeWorkers) Workers(context.Context) ([]deployapi.WorkerInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.known, f.err
}

const workerToken = "c2VjcmV0LXRva2VuLW9mLXRoZS13b3JrZXItMDEyMzQ" //nolint:gosec // G101: a test token of 43 characters

// The hub's client and the deployer's worker routes agree, over the real socket; the token reaches the runtime and
// never a log.
func TestWorkerRoutes(t *testing.T) {
	w := &fakeWorkers{known: []deployapi.WorkerInfo{{ID: "w-0123456789abcdef", Module: "web", Worker: "browser",
		Account: "00112233445566aa", IP: "10.231.3.128", State: "running", StartedAt: time.Unix(1_700_000_000, 0).UTC()}}}
	e := newEnv(t, api.WithWorkers(w))
	c := e.start(t)
	ctx := t.Context()

	req := deployapi.WorkerRequest{Module: "web", Worker: "browser", ID: "w-0123456789abcdef", Account: "00112233445566aa",
		Token: workerToken, Route: &deployapi.WorkerRoute{Source: deployapi.WorkerRouteSource{Worker: "w-0123456789abcdef"},
			Tunnel: "f-00112233445566aa", KillSwitch: true}}
	got, err := c.CreateWorker(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, "10.231.3.128", got.IP)
	require.Len(t, w.got, 1)
	assert.Equal(t, req, w.got[0], "every field arrives, the route in the tunnel state's format")

	list, err := c.Workers(ctx)
	require.NoError(t, err)
	assert.Equal(t, w.known, list)

	require.NoError(t, c.DeleteWorker(ctx, "w-0123456789abcdef"))
	assert.Equal(t, []string{"w-0123456789abcdef"}, w.gone)

	for _, entry := range e.logs.All() {
		assert.NotContains(t, fmt.Sprint(entry.Message, entry.ContextMap()), workerToken, "a worker's token is never logged")
	}
}

func TestWorkerRouteErrors(t *testing.T) {
	w := &fakeWorkers{}
	e := newEnv(t, api.WithWorkers(w))
	c := e.start(t)
	ctx := t.Context()
	for _, tt := range []struct {
		err    error
		status int
		core   error
	}{
		{fmt.Errorf("%w: bad worker id", check.ErrInvalid), http.StatusBadRequest, nil},
		{fmt.Errorf("%w: module web does not run", core.ErrConflict), http.StatusConflict, core.ErrConflict},
		{errors.New("docker went away"), http.StatusInternalServerError, nil},
	} {
		w.mu.Lock()
		w.err = tt.err
		w.mu.Unlock()
		_, err := c.CreateWorker(ctx, deployapi.WorkerRequest{Module: "web"})
		var de *deployclient.Error
		require.ErrorAs(t, err, &de)
		assert.Equal(t, tt.status, de.Status, tt.err.Error())
		if tt.core != nil {
			assert.ErrorIs(t, err, tt.core)
		}
		if tt.status == http.StatusInternalServerError {
			assert.Equal(t, "internal error", de.Message, "the cause stays in the deployer's log")
		}
	}

	// A body with an unknown field is refused before the runtime sees it.
	r := e.signed(t, http.MethodPost, "/v1/workers", `{"module":"web","worker":"browser","id":"w-0123456789abcdef","ports":[80]}`)
	assert.Equal(t, http.StatusBadRequest, e.serve(r).Code)
	// Unsigned: 401, like every route.
	r = e.signed(t, http.MethodGet, "/v1/workers", "")
	r.Header.Del("X-Hub-Deploy")
	assert.Equal(t, http.StatusUnauthorized, e.serve(r).Code)
}

// A deployer without workers has no worker routes.
func TestNoWorkerRoutes(t *testing.T) {
	e := newEnv(t)
	assert.Equal(t, http.StatusNotFound, e.serve(e.signed(t, http.MethodGet, "/v1/workers", "")).Code)
}
