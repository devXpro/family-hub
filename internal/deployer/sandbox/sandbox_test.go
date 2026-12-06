package sandbox

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

// memLog is a jobs.Log in memory.
type memLog struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	redacted []string
}

func (l *memLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *memLog) Redact(values ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.redacted = append(l.redacted, values...)
}

func (l *memLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// fakeHost runs the "module" in this process: handler gets the files the sandbox hands over.
type fakeHost struct {
	t        *testing.T
	stored   map[string][]byte
	isoErr   error
	health   error
	handler  func(t *testing.T, m jobs.Spec, f Files) http.Handler
	files    Files
	closed   bool
	isolated bool
}

func (h *fakeHost) StoredSecrets(jobs.Spec) (map[string][]byte, error) { return h.stored, nil }

func (h *fakeHost) Isolate(_ context.Context, m jobs.Spec, f Files) (Isolated, error) {
	h.files, h.isolated = f, true
	if h.isoErr != nil {
		return nil, h.isoErr
	}
	srv := httptest.NewServer(h.handler(h.t, m, f))
	h.t.Cleanup(srv.Close)
	return &fakeIso{h: h, srv: srv}, nil
}

type fakeIso struct {
	h   *fakeHost
	srv *httptest.Server
}

func (i *fakeIso) BaseURL() string                   { return i.srv.URL }
func (i *fakeIso) Client() *http.Client              { return i.srv.Client() }
func (i *fakeIso) WaitHealthy(context.Context) error { return i.h.health }
func (i *fakeIso) Redact() []string                  { return []string{"db-password-xyz"} }
func (i *fakeIso) Close(context.Context) error {
	i.h.closed = true
	return nil
}

func manifest() contract.Manifest {
	return contract.Manifest{
		Contract: 1, ID: "notes", Name: "Notes", Version: "1",
		HTTP:    contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools:   []contract.Tool{{Name: "note_list", Title: "List", Access: contract.AccessRead}},
		Secrets: []string{"API_KEY", "UNSET"},
	}
}

func spec() jobs.Spec {
	return jobs.Spec{ID: "notes", Commit: strings.Repeat("a", 40), Image: "fh-mod-notes:aaaaaaaaaaaa", Manifest: manifest()}
}

// conformant is a module that keeps the contract, checking the identity against the JWKS the sandbox handed it.
func conformant(t *testing.T, m jobs.Spec, f Files) http.Handler {
	t.Helper()
	jwks := filepath.Join(t.TempDir(), "identity.jwks")
	require.NoError(t, os.WriteFile(jwks, f.JWKS, 0o600))
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: Issuer, ModuleID: m.ID})
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		srv := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "1"}, nil)
		mcp.AddTool(srv, &mcp.Tool{Name: "note_list", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
			func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "none"}}}, nil, nil
			})
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true})
	mux.Handle("/mcp", v.Middleware(contract.ScopeMCP)(mcpHandler))
	mux.Handle("GET "+contract.PathStatus, v.Middleware(contract.ScopeStatus)(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(contract.Status{Configured: true, Healthy: true})
		})))
	mux.Handle("DELETE "+contract.PathAccount, v.Middleware(contract.ScopeDelete)(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })))
	return mux
}

// open answers everything with 200: it checks no identity.
func open(*testing.T, jobs.Spec, Files) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
}

func TestRunPasses(t *testing.T) {
	h := &fakeHost{t: t, handler: conformant, stored: map[string][]byte{"API_KEY": []byte("stored-api-key"),
		contract.SecretKEK: []byte("the-real-kek"), contract.SecretDBURL: []byte("the-real-url")}}
	log := &memLog{}
	require.NoError(t, New(h, nil).Run(t.Context(), spec(), log), log.String())
	assert.Contains(t, log.String(), "PASS refuse: replayed\n")
	assert.Contains(t, log.String(), " 0 failed\n")
	assert.True(t, h.closed, "the sandbox is removed")

	kek, err := base64.StdEncoding.DecodeString(string(h.files.Secrets[contract.SecretKEK]))
	require.NoError(t, err)
	assert.Len(t, kek, 32, "a throwaway KEK")
	assert.NotEqual(t, "the-real-kek", string(h.files.Secrets[contract.SecretKEK]), "never the module's real KEK")
	assert.NotContains(t, h.files.Secrets, contract.SecretDBURL, "nor its real database")
	assert.Equal(t, "stored-api-key", string(h.files.Secrets["API_KEY"]), "the stored secrets, as after the swap")
	assert.NotContains(t, h.files.Secrets, "UNSET", "an unset secret is absent")
	keys, err := contract.ParseJWKS(h.files.JWKS)
	require.NoError(t, err)
	assert.Len(t, keys, 1, "the sandbox signer's key")
	for _, v := range []string{"stored-api-key", string(h.files.Secrets[contract.SecretKEK]), "db-password-xyz"} {
		assert.Contains(t, log.redacted, v)
	}
}

func TestRunRefuses(t *testing.T) {
	h := &fakeHost{t: t, handler: open}
	log := &memLog{}
	err := New(h, nil).Run(t.Context(), spec(), log)
	require.Error(t, err)
	assert.Regexp(t, `^conformance failed: \d+ of \d+ checks$`, err.Error())
	assert.Contains(t, log.String(), "FAIL refuse: unsigned status")
	assert.True(t, h.closed)

	h = &fakeHost{t: t, handler: conformant, health: errors.New("fh-sbx-x exited with code 3 before it was healthy")}
	log = &memLog{}
	err = New(h, nil).Run(t.Context(), spec(), log)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exited with code 3")
	assert.Contains(t, log.String(), "sandbox: fh-sbx-x exited with code 3")
	assert.NotContains(t, log.String(), "PASS", "no suite runs against a module that is not healthy")
	assert.True(t, h.closed)

	h = &fakeHost{t: t, handler: conformant, isoErr: errors.New("no free /24")}
	err = New(h, nil).Run(t.Context(), spec(), &memLog{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "start the sandbox: no free /24")
	assert.True(t, h.isolated)
	assert.False(t, h.closed)
}
