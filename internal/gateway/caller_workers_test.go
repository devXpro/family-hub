package gateway

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

// The release reaches the module with the worker's account and person under scope workers, no name or role, and
// the reason in the body; a module that does not know the worker (404) took it too.
func TestCallerReleaseWorker(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.module.handle(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == contract.WorkerReleasePath("w-0123456789abcdef") {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	require.NoError(t, h.caller.ReleaseWorker(context.Background(), "hello", "acc_a", "per_bob", "w-0123456789abcdef",
		contract.ReleaseAdmin))
	got := h.module.only(t)
	assert.Equal(t, http.MethodPost, got.method)
	assert.Equal(t, "/hub/v1/workers/w-0123456789abcdef/release", got.uri)
	assert.JSONEq(t, `{"reason":"admin"}`, string(got.body))
	c := got.claims
	assert.Equal(t, contract.ScopeWorkers, c.Scope)
	assert.Equal(t, contract.ClientHub, c.Client)
	assert.Equal(t, "acc_a", c.Account)
	assert.Equal(t, "per_bob", c.Subject, "the worker's person")
	assert.Empty(t, c.Name)
	assert.Empty(t, c.Role)
	assert.Equal(t, contract.BodyHash(got.body), c.BodyHash)

	require.NoError(t, h.caller.ReleaseWorker(context.Background(), "hello", "acc_a", "per_bob", "w-ffffffffffffffff",
		contract.ReleaseModule), "404: a worker the module does not know")

	h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "boom")
	})
	err := h.caller.ReleaseWorker(context.Background(), "hello", "acc_a", "per_bob", "w-0123456789abcdef",
		contract.ReleaseAdmin)
	require.ErrorIs(t, err, ErrUpstream)
	assert.Error(t, h.caller.ReleaseWorker(context.Background(), "hello", "", "per_bob", "w-0123456789abcdef",
		contract.ReleaseAdmin), "a release needs the account")
}
