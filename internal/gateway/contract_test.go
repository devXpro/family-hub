package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/pkg/contract"
)

// TestTheContractMiddlewareAcceptsWhatTheHubSends puts pkg/contract's Verifier middleware in front of every endpoint
// of a module, as a module author would, and drives it through the MCP door and the Caller, across a key rotation.
func TestTheContractMiddlewareAcceptsWhatTheHubSends(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	verifier, err := contract.NewVerifier(contract.VerifierConfig{
		JWKSFile: filepath.Join(h.keysDir, identity.JWKSFile), Issuer: hubURL, ModuleID: "hello",
	})
	require.NoError(t, err)

	var mu sync.Mutex
	var seen []contract.IdentityClaims
	answer := func(w http.ResponseWriter, r *http.Request) {
		claims, ok := contract.ClaimsFromContext(r.Context())
		assert.True(t, ok)
		mu.Lock()
		seen = append(seen, claims)
		mu.Unlock()
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case contract.PathStatus:
			_, _ = io.WriteString(w, `{"configured":true,"healthy":true}`)
		case contract.PathSetup:
			_, _ = io.WriteString(w, `{"fields":{"login":true},"configured":true}`)
		case contract.PathAccount:
			w.WriteHeader(http.StatusNoContent)
		default:
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
		}
	}
	mux := http.NewServeMux()
	for pattern, scope := range map[string]string{
		"/mcp": contract.ScopeMCP, "/mcp/": contract.ScopeMCP,
		contract.PathStatus: contract.ScopeStatus, contract.PathSetup: contract.ScopeSetup,
		contract.PathAccount: contract.ScopeDelete,
	} {
		mux.Handle(pattern, verifier.Middleware(scope)(http.HandlerFunc(answer)))
	}
	module := httptest.NewServer(mux)
	t.Cleanup(module.Close)
	h.registry.put(core.Module{ID: "hello", State: core.ModuleRunning, Upstream: module.URL}, helloManifest())

	round := func(t *testing.T) {
		t.Helper()
		for _, c := range []struct{ method, path, auth, body string }{
			{http.MethodPost, "/mcp/hello?x=1", "Bearer tok-alice", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`},
			{http.MethodPost, "/mcp/hello/sub", "Bearer tok-bob", `{"jsonrpc":"2.0","id":2,"method":"ping"}`},
			{http.MethodGet, "/mcp/hello", "Bearer tok-alice", ""},
			{http.MethodDelete, "/mcp/hello", "Bearer tok-alice", ""},
		} {
			a := h.do(t, h.request(t, c.method, c.path, c.auth, strings.NewReader(c.body)))
			require.Equal(t, http.StatusOK, a.status, "%s %s: %s", c.method, c.path, a.body)
		}
		ctx := context.Background()
		_, err := h.caller.Status(ctx, "hello", h.alice())
		require.NoError(t, err)
		_, err = h.caller.GetSetup(ctx, "hello", h.alice())
		require.NoError(t, err)
		_, err = h.caller.PutSetup(ctx, "hello", h.alice(), map[string]string{"login": "l"})
		require.NoError(t, err)
		require.NoError(t, h.caller.DeleteAccount(ctx, "hello", "acc_a", "per_alice"))
	}

	round(t)
	_, err = h.keys.Rotate()
	require.NoError(t, err)
	round(t)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, seen, 16)
	assert.Equal(t, contract.ScopeMCP, seen[3].Scope)
	assert.Equal(t, contract.ClientChatGPT, seen[3].Client)
	assert.Equal(t, contract.ScopeDelete, seen[7].Scope)
	assert.Equal(t, "acc_a", seen[7].Account)
}
