package api_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/deployer/api"
	"github.com/devXpro/family-hub/internal/deployer/check"
)

// fakeService records calls and answers what it is told.
type fakeService struct {
	mu      sync.Mutex
	calls   []string
	err     error
	secrets map[string]string
}

func (f *fakeService) record(format string, args ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
	return f.err
}

func (f *fakeService) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return ""
	}
	return f.calls[len(f.calls)-1]
}

func job(id string) deployapi.Job {
	return deployapi.Job{ID: "job_" + id, Module: "hello", State: deployapi.JobRunning}
}

func (f *fakeService) Modules() []deployapi.ModuleInfo {
	_ = f.record("modules")
	return []deployapi.ModuleInfo{{ID: "hello"}}
}

func (f *fakeService) Module(id string) (deployapi.ModuleInfo, error) {
	return deployapi.ModuleInfo{ID: id}, f.record("module %s", id)
}

func (f *fakeService) Release(_ context.Context, id string, refresh bool) (deployapi.Release, error) {
	return deployapi.Release{Module: id, State: deployapi.ReleaseUpdate, Update: true,
		Installed: deployapi.ReleaseRef{Commit: "c1", Tag: "v1.0.0", Version: "1.0.0"},
		Latest:    &deployapi.ReleaseRef{Commit: "c2", Tag: "v1.1.0", Version: "1.1.0"}}, f.record("release %s %t", id, refresh)
}

func (f *fakeService) Plan(_ context.Context, req deployapi.PlanRequest) (deployapi.PlanResponse, error) {
	return deployapi.PlanResponse{Allowed: true, Commit: "c"}, f.record("plan %s %s %s", req.Repo, req.Ref, req.Path)
}

func (f *fakeService) Deploy(id string, req deployapi.DeployRequest) (deployapi.Job, error) {
	f.mu.Lock()
	f.secrets = req.Secrets
	f.mu.Unlock()
	return job("deploy"), f.record("deploy %s %s %s", id, req.Repo, req.Commit)
}

func (f *fakeService) Rollback(id string) (deployapi.Job, error) {
	return job("rollback"), f.record("rollback %s", id)
}

func (f *fakeService) Start(id string) (deployapi.Job, error) {
	return job("start"), f.record("start %s", id)
}

func (f *fakeService) Stop(id string) (deployapi.Job, error) {
	return job("stop"), f.record("stop %s", id)
}

func (f *fakeService) Remove(id string, wipe bool) (deployapi.Job, error) {
	return job("remove"), f.record("remove %s %t", id, wipe)
}

func (f *fakeService) SetSecrets(_ context.Context, id string, values map[string]string) error {
	f.mu.Lock()
	f.secrets = values
	f.mu.Unlock()
	return f.record("secrets %s %d", id, len(values))
}

func (f *fakeService) Job(id string) (deployapi.Job, error) {
	return deployapi.Job{ID: id}, f.record("job %s", id)
}

func (f *fakeService) Allowlist() ([]string, error) {
	return []string{"github.com/example/*"}, f.record("allowlist")
}

type env struct {
	svc  *fakeService
	srv  *api.Server
	priv ed25519.PrivateKey
	sock string
	logs *observer.ObservedLogs
}

// newEnv makes a server with a fresh deploy key, in a short directory (macOS caps socket paths at 104 bytes).
func newEnv(t *testing.T, opts ...api.Option) *env {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "fh-api-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)
	pubFile := filepath.Join(dir, "deploy.pub")
	require.NoError(t, os.WriteFile(pubFile, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o600))
	zc, logs := observer.New(zap.DebugLevel)
	e := &env{svc: &fakeService{}, priv: priv, sock: filepath.Join(dir, "run", "deployer.sock"), logs: logs}
	e.srv = api.New(api.Config{Socket: e.sock, SocketGID: -1, DeployPub: pubFile}, e.svc, zap.New(zc), opts...)
	return e
}

func (e *env) start(t *testing.T) *deployclient.Client {
	t.Helper()
	require.NoError(t, e.srv.Start(t.Context()))
	t.Cleanup(func() { _ = e.srv.Stop(context.Background()) })
	return deployclient.New(e.sock, e.priv, "kid")
}

// signed builds a request the way the hub does, for what the real client cannot send.
func (e *env) signed(t *testing.T, method, target, body string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	sum := sha256.Sum256([]byte(body))
	jti := make([]byte, 16)
	_, _ = rand.Read(jti)
	now := time.Now()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{
		"aud": "deployer", "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
		"jti": base64.RawURLEncoding.EncodeToString(jti), "htm": method, "htu": target,
		"bh": base64.RawURLEncoding.EncodeToString(sum[:]),
	}).SignedString(e.priv)
	require.NoError(t, err)
	r.Header.Set(deployapi.AuthHeader, tok)
	return r
}

func (e *env) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	return w
}

// The hub's client and the deployer's API agree on every endpoint, over the real socket.
func TestClientAndServer(t *testing.T) {
	e := newEnv(t)
	c := e.start(t)
	ctx := t.Context()

	ms, err := c.Modules(ctx)
	require.NoError(t, err)
	assert.Equal(t, "hello", ms[0].ID)
	assert.Equal(t, "modules", e.svc.last())

	m, err := c.Module(ctx, "hello")
	require.NoError(t, err)
	assert.Equal(t, "hello", m.ID)

	rel, err := c.Release(ctx, "hello", false)
	require.NoError(t, err)
	assert.Equal(t, deployapi.ReleaseUpdate, rel.State)
	assert.Equal(t, "v1.1.0", rel.Latest.Tag)
	assert.Equal(t, "release hello false", e.svc.last())
	_, err = c.Release(ctx, "hello", true)
	require.NoError(t, err)
	assert.Equal(t, "release hello true", e.svc.last())

	p, err := c.Plan(ctx, deployapi.PlanRequest{Repo: "github.com/example/hello", Ref: "main", Path: "mod"})
	require.NoError(t, err)
	assert.True(t, p.Allowed)
	assert.Equal(t, "plan github.com/example/hello main mod", e.svc.last())

	j, err := c.Deploy(ctx, "hello", deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: "abc", Secrets: map[string]string{"API_KEY": "s3cr3t-value"}})
	require.NoError(t, err)
	assert.Equal(t, "job_deploy", j.ID)
	assert.Equal(t, "deploy hello github.com/example/hello abc", e.svc.last())

	for name, call := range map[string]func(context.Context, core.ModuleID) (deployapi.Job, error){
		"rollback": c.Rollback, "start": c.Start, "stop": c.Stop,
	} {
		j, err := call(ctx, "hello")
		require.NoError(t, err, name)
		assert.Equal(t, "job_"+name, j.ID)
		assert.Equal(t, name+" hello", e.svc.last())
	}
	_, err = c.Remove(ctx, "hello", true)
	require.NoError(t, err)
	assert.Equal(t, "remove hello true", e.svc.last())
	_, err = c.Remove(ctx, "hello", false)
	require.NoError(t, err)
	assert.Equal(t, "remove hello false", e.svc.last())

	require.NoError(t, c.SetSecrets(ctx, "hello", map[string]string{"API_KEY": "s3cr3t-value"}))
	assert.Equal(t, "secrets hello 1", e.svc.last())
	assert.Equal(t, "s3cr3t-value", e.svc.secrets["API_KEY"])

	got, err := c.Job(ctx, "job_abc")
	require.NoError(t, err)
	assert.Equal(t, "job_abc", got.ID)
	patterns, err := c.Allowlist(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"github.com/example/*"}, patterns)

	for _, entry := range e.logs.All() {
		assert.NotContains(t, fmt.Sprint(entry.Message, entry.ContextMap()), "s3cr3t-value", "secret values are never logged")
	}
}

func TestErrorsMapToStatuses(t *testing.T) {
	e := newEnv(t)
	c := e.start(t)
	tests := []struct {
		err    error
		status int
		code   string
		core   error
	}{
		{fmt.Errorf("%w: bad id", check.ErrInvalid), http.StatusBadRequest, "invalid", nil},
		{fmt.Errorf("module x: %w", core.ErrNotFound), http.StatusNotFound, "not_found", core.ErrNotFound},
		{fmt.Errorf("%w: busy", core.ErrConflict), http.StatusConflict, "conflict", core.ErrConflict},
		{fmt.Errorf("%w: not allowed", core.ErrForbidden), http.StatusForbidden, "forbidden", core.ErrForbidden},
		{errors.New("disk full at /stack/data"), http.StatusInternalServerError, "internal", nil},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			e.svc.mu.Lock()
			e.svc.err = tt.err
			e.svc.mu.Unlock()
			_, err := c.Start(t.Context(), "hello")
			var de *deployclient.Error
			require.ErrorAs(t, err, &de)
			assert.Equal(t, tt.status, de.Status)
			assert.Equal(t, tt.code, de.Code)
			if tt.core != nil {
				require.ErrorIs(t, err, tt.core)
			}
			if tt.status == http.StatusInternalServerError {
				assert.Equal(t, "internal error", de.Message, "internal details stay in the deployer's log")
			}
		})
	}
}

func TestRefusals(t *testing.T) {
	e := newEnv(t)
	tests := []struct {
		name   string
		req    func(t *testing.T) *http.Request
		status int
	}{
		{"no token", func(*testing.T) *http.Request { return httptest.NewRequest(http.MethodGet, "/v1/modules", nil) }, http.StatusUnauthorized},
		{"no token on an unknown path", func(*testing.T) *http.Request {
			return httptest.NewRequest(http.MethodGet, "/v1/secrets/everything", nil)
		}, http.StatusUnauthorized},
		{"a token on an unknown path", func(t *testing.T) *http.Request {
			return e.signed(t, http.MethodGet, "/v1/nope", "")
		}, http.StatusNotFound},
		{"a token for another request", func(t *testing.T) *http.Request {
			r := e.signed(t, http.MethodGet, "/v1/modules", "")
			r2 := httptest.NewRequest(http.MethodGet, "/v1/allowlist", nil)
			r2.Header.Set(deployapi.AuthHeader, r.Header.Get(deployapi.AuthHeader))
			return r2
		}, http.StatusUnauthorized},
		{"unknown field", func(t *testing.T) *http.Request {
			return e.signed(t, http.MethodPost, "/v1/plan", `{"repo":"r","ref":"main","path":"","evil":1}`)
		}, http.StatusBadRequest},
		{"trailing data", func(t *testing.T) *http.Request {
			return e.signed(t, http.MethodPost, "/v1/plan", `{"repo":"r","ref":"main"} {}`)
		}, http.StatusBadRequest},
		{"not json", func(t *testing.T) *http.Request {
			return e.signed(t, http.MethodPost, "/v1/modules/hello/deploy", `repo=r`)
		}, http.StatusBadRequest},
		{"empty deploy body", func(t *testing.T) *http.Request {
			return e.signed(t, http.MethodPost, "/v1/modules/hello/deploy", "")
		}, http.StatusBadRequest},
		{"remove without data", func(t *testing.T) *http.Request {
			return e.signed(t, http.MethodDelete, "/v1/modules/hello", "")
		}, http.StatusBadRequest},
		{"a release check with another refresh", func(t *testing.T) *http.Request {
			return e.signed(t, http.MethodGet, "/v1/modules/hello/release?refresh=yes", "")
		}, http.StatusBadRequest},
		{"a release check without a token", func(*testing.T) *http.Request {
			return httptest.NewRequest(http.MethodGet, "/v1/modules/hello/release", nil)
		}, http.StatusUnauthorized},
		{"remove with another data", func(t *testing.T) *http.Request {
			return e.signed(t, http.MethodDelete, "/v1/modules/hello?data=all", "")
		}, http.StatusBadRequest},
		{"wrong method", func(t *testing.T) *http.Request {
			return e.signed(t, http.MethodPost, "/v1/allowlist", "")
		}, http.StatusNotFound},
		{"too large", func(t *testing.T) *http.Request {
			return e.signed(t, http.MethodPut, "/v1/modules/hello/secrets", `{"values":{"A":"`+strings.Repeat("x", api.MaxBodyBytes)+`"}}`)
		}, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(e.svc.calls)
			w := e.serve(tt.req(t))
			assert.Equal(t, tt.status, w.Code, w.Body.String())
			assert.Contains(t, w.Header().Get("Content-Type"), "application/json")
			assert.Len(t, e.svc.calls, before, "a refused request reaches no handler")
		})
	}
}

// Routing follows the path as signed: an escaped slash stays inside its segment and never selects another route.
func TestEscapedSlashStaysInItsSegment(t *testing.T) {
	e := newEnv(t)
	w := e.serve(e.signed(t, http.MethodPost, "/v1/modules/hello%2Fdeploy/stop", ""))
	assert.Equal(t, http.StatusAccepted, w.Code)
	assert.Equal(t, "stop hello/deploy", e.svc.last(), "the service gets one id, which it then refuses")
}

func TestSecretsAnswerNoContent(t *testing.T) {
	e := newEnv(t)
	w := e.serve(e.signed(t, http.MethodPut, "/v1/modules/hello/secrets", `{"values":{"API_KEY":"s3cr3t-value"}}`))
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Empty(t, w.Body.String(), "values are never echoed")
}

func TestSocket(t *testing.T) {
	e := newEnv(t)
	e.start(t)
	info, err := os.Stat(e.sock)
	require.NoError(t, err)
	assert.Equal(t, os.ModeSocket, info.Mode().Type())
	assert.Equal(t, os.FileMode(0o660), info.Mode().Perm())

	twin := api.New(api.Config{Socket: e.sock, SocketGID: -1}, &fakeService{}, zap.NewNop())
	err = twin.Start(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "another deployer")

	require.NoError(t, e.srv.Stop(t.Context()))
	_, err = os.Stat(e.sock)
	assert.True(t, os.IsNotExist(err), "Stop removes the socket")
}

func TestSocketReplacesAStaleOne(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(e.sock), 0o750))
	ln, err := net.Listen("unix", e.sock)
	require.NoError(t, err)
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false) // leave the file behind, as a killed process would
	}
	require.NoError(t, ln.Close())
	c := e.start(t)
	_, err = c.Modules(t.Context())
	require.NoError(t, err)
}

// The socket gets its mode and group before it appears at its path, and nothing is changed through a link someone
// put there.
func TestSocketModeAndGroupNeverFollowALink(t *testing.T) {
	e := newEnv(t)
	gid := os.Getgid()
	e.srv = api.New(api.Config{Socket: e.sock, SocketGID: gid, DeployPub: filepath.Join(filepath.Dir(filepath.Dir(e.sock)), "deploy.pub")},
		e.svc, zap.NewNop())
	c := e.start(t)
	_, err := c.Modules(t.Context())
	require.NoError(t, err)
	info, err := os.Lstat(e.sock)
	require.NoError(t, err)
	assert.Equal(t, os.ModeSocket, info.Mode().Type())
	assert.Equal(t, os.FileMode(0o660), info.Mode().Perm())
	st, ok := info.Sys().(*syscall.Stat_t)
	require.True(t, ok)
	assert.Equal(t, uint32(gid), st.Gid) //nolint:gosec // G115: a gid
	entries, err := os.ReadDir(filepath.Dir(e.sock))
	require.NoError(t, err)
	require.Len(t, entries, 1, "only the socket is left in its directory")

	// A link planted at the path is refused, and its target is never touched.
	e2 := newEnv(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(e2.sock), 0o750))
	target := filepath.Join(t.TempDir(), "victim")
	require.NoError(t, os.WriteFile(target, []byte("x"), 0o600))
	require.NoError(t, os.Symlink(target, e2.sock))
	require.Error(t, e2.srv.Start(t.Context()))
	info, err = os.Stat(target)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestSocketRefusesAFile(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(e.sock), 0o750))
	require.NoError(t, os.WriteFile(e.sock, []byte("not a socket"), 0o600))
	require.Error(t, e.srv.Start(t.Context()))
	data, err := os.ReadFile(e.sock)
	require.NoError(t, err)
	assert.True(t, bytes.Equal([]byte("not a socket"), data), "a file in the way is never deleted")
}
