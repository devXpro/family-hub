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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The Caller makes the notification service's calls.
var _ notify.ModuleClient = (*Caller)(nil)

// outboxModule is a module "photos" that serves the notification endpoints and checks every call with
// pkg/contract's verifier, as a module does.
type outboxModule struct {
	t        *testing.T
	verifier *contract.Verifier
	answer   string // the body of GET /hub/v1/outbox

	mu      sync.Mutex
	queries []string
	acks    []contract.OutboxAck
	results []contract.NotifyResult
	claims  []contract.IdentityClaims
}

func (m *outboxModule) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	scope := contract.ScopeOutbox
	if r.URL.Path == contract.PathNotifyResult {
		scope = contract.ScopeNotify
	}
	claims, err := m.verifier.Verify(r, body, scope)
	if !assert.NoError(m.t, err, r.URL.Path) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.claims = append(m.claims, claims)
	switch r.Method + " " + r.URL.Path {
	case "GET " + contract.PathOutbox:
		m.queries = append(m.queries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, m.answer)
	case "POST " + contract.PathOutboxAck:
		var a contract.OutboxAck
		require.NoError(m.t, json.Unmarshal(body, &a))
		m.acks = append(m.acks, a)
		w.WriteHeader(http.StatusNoContent)
	case "POST " + contract.PathNotifyResult:
		var res contract.NotifyResult
		require.NoError(m.t, json.Unmarshal(body, &res))
		m.results = append(m.results, res)
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newOutboxModule(t *testing.T, h *harness) *outboxModule {
	t.Helper()
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: filepath.Join(h.keysDir, identity.JWKSFile),
		Issuer: hubURL, ModuleID: "photos"})
	require.NoError(t, err)
	m := &outboxModule{t: t, verifier: v}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	h.registry.put(core.Module{ID: "photos", Name: "Photos", State: core.ModuleRunning, Upstream: srv.URL},
		helloManifest())
	return m
}

func TestCallerOutbox(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newOutboxModule(t, h)
	m.answer = `{"items":[{"id":"r1","acc":"acc_a","person":"per_alice","kind":"call","title":"Pills",` +
		`"created_at":"2026-12-10T09:00:00Z"}]}`
	ctx := context.Background()

	out, err := h.caller.Outbox(ctx, "photos", 0)
	require.NoError(t, err)
	require.Len(t, out.Items, 1)
	assert.Equal(t, contract.OutboxItem{ID: "r1", Account: "acc_a", Person: "per_alice", Kind: contract.NotifyCall,
		Title: "Pills", CreatedAt: "2026-12-10T09:00:00Z"}, out.Items[0])
	_, err = h.caller.Outbox(ctx, "photos", 99)
	require.NoError(t, err)
	require.NoError(t, h.caller.OutboxAck(ctx, "photos", []string{"r1"}))
	require.NoError(t, h.caller.OutboxAck(ctx, "photos", nil), "nothing to acknowledge sends nothing")
	require.Error(t, h.caller.OutboxAck(ctx, "photos", make([]string, contract.OutboxMaxAck+1)))

	r := contract.NotifyResult{ID: "r1", State: contract.ResultAnswered, Device: "iPhone", At: "2026-12-10T09:00:10Z"}
	require.NoError(t, h.caller.NotifyResult(ctx, "photos", "acc_a", "per_alice", r))
	require.Error(t, h.caller.NotifyResult(ctx, "photos", "", "per_alice", r))

	m.mu.Lock()
	defer m.mu.Unlock()
	assert.Equal(t, []string{"wait=0", "wait=25"}, m.queries, "the wait is bounded by the contract")
	assert.Equal(t, []contract.OutboxAck{{IDs: []string{"r1"}}}, m.acks)
	assert.Equal(t, []contract.NotifyResult{r}, m.results)
	require.Len(t, m.claims, 4)
	for _, c := range m.claims[:3] {
		assert.Equal(t, contract.ScopeOutbox, c.Scope)
		assert.Equal(t, contract.ClientHub, c.Client)
		assert.Empty(t, c.Subject+c.Account+c.Name+c.Role+c.App, "an outbox call names nobody")
	}
	c := m.claims[3]
	assert.Equal(t, contract.ScopeNotify, c.Scope)
	assert.Equal(t, contract.ClientHub, c.Client)
	assert.Equal(t, "per_alice", c.Subject)
	assert.Equal(t, "acc_a", c.Account)
	assert.Empty(t, c.Name+c.Role+c.App)
}

func TestCallerOutboxRefusesBadAnswers(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newOutboxModule(t, h)
	ctx := context.Background()
	for name, answer := range map[string]string{
		"not JSON":  "<html>",
		"too large": `{"items":[{"title":"` + strings.Repeat("x", maxOutboxBytes) + `"}]}`,
	} {
		m.mu.Lock()
		m.answer = answer
		m.mu.Unlock()
		_, err := h.caller.Outbox(ctx, "photos", 0)
		var ue *UpstreamError
		assert.True(t, errors.As(err, &ue), "%s: %v", name, err)
	}
	_, err := h.caller.Outbox(ctx, "stopped", 0)
	assert.ErrorIs(t, err, ErrUpstream, "a module that does not run is not asked")
}
