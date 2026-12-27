package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/pkg/contract"
)

// requestsModule is a module "photos" that serves the request channel and a live session's WebSocket, and checks
// every call with pkg/contract's verifier, as a module does.
type requestsModule struct {
	t        *testing.T
	verifier *contract.Verifier
	answer   string // the body of GET /hub/v1/requests

	mu      sync.Mutex
	queries []string
	results map[string]contract.RequestResult
	claims  []contract.IdentityClaims
}

func (m *requestsModule) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	scope := contract.ScopeRequests
	if strings.HasPrefix(r.URL.Path, "/hub/v1/live/") {
		scope = contract.ScopeLive
	}
	body, _ := io.ReadAll(r.Body)
	claims, err := m.verifier.Verify(r, body, scope)
	if !assert.NoError(m.t, err, r.URL.Path) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	m.mu.Lock()
	m.claims = append(m.claims, claims)
	m.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == contract.PathRequests:
		m.mu.Lock()
		m.queries = append(m.queries, r.URL.RawQuery)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, m.answer)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/hub/v1/requests/"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/hub/v1/requests/"), "/result")
		var res contract.RequestResult
		require.NoError(m.t, json.Unmarshal(body, &res))
		m.mu.Lock()
		m.results[id] = res
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == contract.LivePath("l-0123456789abcdef"):
		c, err := websocket.Accept(w, r, nil)
		if !assert.NoError(m.t, err) {
			return
		}
		ctx := context.Background()
		typ, msg, err := c.Read(ctx)
		if err == nil {
			_ = c.Write(ctx, typ, msg) // echo once
		}
		_ = c.Close(websocket.StatusNormalClosure, "")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newRequestsModule(t *testing.T, h *harness) *requestsModule {
	t.Helper()
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: filepath.Join(h.keysDir, identity.JWKSFile),
		Issuer: hubURL, ModuleID: "photos"})
	require.NoError(t, err)
	m := &requestsModule{t: t, verifier: v, results: map[string]contract.RequestResult{}}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	man := helloManifest()
	man.ID, man.Requests = "photos", true
	h.registry.put(core.Module{ID: "photos", Name: "Photos", State: core.ModuleRunning, Upstream: srv.URL}, man)
	return m
}

func TestCallerRequests(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newRequestsModule(t, h)
	m.answer = `{"requests":[{"id":"r-0123456789abcdef","op":"live.create","args":{"account":"acc_a"}}]}`
	ctx := context.Background()

	out, err := h.caller.Requests(ctx, "photos", 0)
	require.NoError(t, err)
	require.Len(t, out.Requests, 1)
	assert.Equal(t, "r-0123456789abcdef", out.Requests[0].ID)
	assert.Equal(t, contract.OpLiveCreate, out.Requests[0].Op)
	assert.JSONEq(t, `{"account":"acc_a"}`, string(out.Requests[0].Args))
	_, err = h.caller.Requests(ctx, "photos", 99)
	require.NoError(t, err)

	res := contract.RequestResult{Status: http.StatusCreated, Result: json.RawMessage(`{"session":"l-0123456789abcdef"}`)}
	require.NoError(t, h.caller.RequestResult(ctx, "photos", "r-0123456789abcdef", res))
	require.Error(t, h.caller.RequestResult(ctx, "photos", "../status", res), "only an id of the contract's form")

	m.answer = `not json`
	_, err = h.caller.Requests(ctx, "photos", 0)
	var ue *UpstreamError
	require.ErrorAs(t, err, &ue)

	m.mu.Lock()
	defer m.mu.Unlock()
	assert.Equal(t, []string{"wait_s=0", "wait_s=25", "wait_s=0"}, m.queries, "the wait is bounded by the contract")
	assert.Equal(t, map[string]contract.RequestResult{"r-0123456789abcdef": res}, m.results)
	require.Len(t, m.claims, 4)
	for _, c := range m.claims {
		assert.Equal(t, contract.ScopeRequests, c.Scope)
		assert.Equal(t, contract.ClientHub, c.Client)
		assert.Empty(t, c.Subject+c.Account+c.Name+c.Role+c.App, "a call of the request channel names nobody")
	}
}

func TestCallerDialLive(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newRequestsModule(t, h)
	ctx := context.Background()
	alice := viewerOf(h.people.people["per_alice"], "acc_a")

	conn, err := h.caller.DialLive(ctx, "photos", alice, "l-0123456789abcdef")
	require.NoError(t, err)
	time.Sleep(10 * time.Millisecond) // the handshake's context is over: the connection lives on
	require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(`{"t":"hello","w":1,"h":1}`)))
	typ, msg, err := conn.Read(ctx)
	require.NoError(t, err)
	assert.Equal(t, websocket.MessageText, typ)
	assert.JSONEq(t, `{"t":"hello","w":1,"h":1}`, string(msg))
	_, _, err = conn.Read(ctx)
	assert.Equal(t, websocket.StatusNormalClosure, websocket.CloseStatus(err))

	m.mu.Lock()
	c := m.claims[len(m.claims)-1]
	m.mu.Unlock()
	assert.Equal(t, contract.ScopeLive, c.Scope)
	assert.Equal(t, contract.ClientHub, c.Client)
	assert.Equal(t, "acc_a", c.Account)
	assert.Equal(t, "per_alice", c.Subject)
	assert.Equal(t, "Alice", c.Name)
	assert.Equal(t, http.MethodGet, c.Method)
	assert.Equal(t, contract.LivePath("l-0123456789abcdef"), c.Target)

	_, err = h.caller.DialLive(ctx, "photos", alice, "l-ffffffffffffffff")
	var ue *UpstreamError
	require.ErrorAs(t, err, &ue)
	assert.Equal(t, http.StatusNotFound, ue.Status)
	assert.True(t, errors.Is(err, ErrLiveUnknown), "a 404 is a session the module does not know")

	_, err = h.caller.DialLive(ctx, "stopped", alice, "l-0123456789abcdef")
	require.ErrorAs(t, err, &ue, "a module that does not run")
	_, err = h.caller.DialLive(ctx, "photos", alice, "../../status")
	assert.Error(t, err, "only an id of the contract's form")
	_, err = h.caller.DialLive(ctx, "photos", core.Viewer{}, "l-0123456789abcdef")
	assert.Error(t, err, "a viewer without a person")
}
