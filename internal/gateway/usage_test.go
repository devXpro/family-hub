package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/pkg/contract"
)

// usageModule serves GET /hub/v1/usage behind pkg/contract's verifier, as a module does.
type usageModule struct {
	verifier *contract.Verifier
	answer   string

	mu     sync.Mutex
	claims []contract.IdentityClaims
	denied int
}

func (m *usageModule) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	claims, err := m.verifier.Verify(r, nil, contract.ScopeUsage)
	if err != nil || r.Method != http.MethodGet || r.URL.Path != contract.PathUsage {
		m.mu.Lock()
		m.denied++
		m.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	m.mu.Lock()
	m.claims = append(m.claims, claims)
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, m.answer)
}

func TestCallerUsage(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: filepath.Join(h.keysDir, identity.JWKSFile),
		Issuer: hubURL, ModuleID: "photos"})
	require.NoError(t, err)
	m := &usageModule{verifier: v, answer: `{"accounts":[{"account":"acc_a","bytes":1200000}],"shared":4096}`}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	man := helloManifest()
	man.ID, man.Usage = "photos", true
	h.registry.put(core.Module{ID: "photos", Name: "Photos", State: core.ModuleRunning, Upstream: srv.URL}, man)
	ctx := context.Background()

	out, err := h.caller.Usage(ctx, "photos")
	require.NoError(t, err)
	assert.Equal(t, contract.Usage{Accounts: []contract.AccountUsage{{Account: "acc_a", Bytes: 1200000}}, Shared: 4096},
		out)

	m.answer = `not json`
	_, err = h.caller.Usage(ctx, "photos")
	var ue *UpstreamError
	require.ErrorAs(t, err, &ue)

	m.mu.Lock()
	defer m.mu.Unlock()
	assert.Zero(t, m.denied, "the module's verifier takes the hub's usage token")
	require.Len(t, m.claims, 2)
	for _, c := range m.claims {
		assert.Equal(t, contract.ScopeUsage, c.Scope)
		assert.Equal(t, contract.ClientHub, c.Client)
		assert.Empty(t, c.Subject+c.Account+c.Name+c.Role+c.App, "the usage report names nobody")
	}
}
