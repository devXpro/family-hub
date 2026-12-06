package deployclient

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
)

// seen is one request as the fake deployer saw it, its token checked independently of golang-jwt.
type seen struct {
	method, target, body string
	header               map[string]any
	claims               map[string]any
}

type fakeDeployer struct {
	t      *testing.T
	pub    ed25519.PublicKey
	mu     sync.Mutex
	got    []seen
	status int
	answer string
}

func (f *fakeDeployer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	tok := r.Header.Get(deployapi.AuthHeader)
	parts := strings.Split(tok, ".")
	require.Len(f.t, parts, 3)
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	require.NoError(f.t, err)
	require.True(f.t, ed25519.Verify(f.pub, []byte(parts[0]+"."+parts[1]), sig), "the signature verifies")
	var h, c map[string]any
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	cb, _ := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(f.t, json.Unmarshal(hb, &h))
	require.NoError(f.t, json.Unmarshal(cb, &c))
	f.mu.Lock()
	f.got = append(f.got, seen{method: r.Method, target: r.RequestURI, body: string(body), header: h, claims: c})
	status, answer := f.status, f.answer
	f.mu.Unlock()
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, answer)
}

func (f *fakeDeployer) last() seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got[len(f.got)-1]
}

// serve runs the fake deployer on a unix socket with a short path (macOS caps socket paths at 104 bytes).
func serve(t *testing.T) (*Client, *fakeDeployer) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "fh-dc-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	require.NoError(t, err)
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	f := &fakeDeployer{t: t, pub: pub}
	srv := &http.Server{Handler: f, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return New(sock, priv, "kid-1"), f
}

func TestRequestsAndTokens(t *testing.T) {
	c, f := serve(t)
	ctx := t.Context()
	tests := []struct {
		name           string
		answer         string
		call           func() error
		method, target string
		body           string
	}{
		{"modules", `[{"id":"hello"}]`, func() error {
			ms, err := c.Modules(ctx)
			require.Len(t, ms, 1)
			return err
		}, "GET", "/v1/modules", ""},
		{"module", `{"id":"hello","commit":"abc"}`, func() error {
			m, err := c.Module(ctx, "hello")
			assert.Equal(t, "abc", m.Commit)
			return err
		}, "GET", "/v1/modules/hello", ""},
		{"plan", `{"allowed":true,"commit":"abc"}`, func() error {
			p, err := c.Plan(ctx, deployapi.PlanRequest{Repo: "github.com/example/hello", Ref: "main"})
			assert.True(t, p.Allowed)
			return err
		}, "POST", "/v1/plan", `{"repo":"github.com/example/hello","ref":"main","path":""}`},
		{"deploy", `{"id":"job_x","state":"running"}`, func() error {
			j, err := c.Deploy(ctx, "hello", deployapi.DeployRequest{Repo: "r", Commit: "c", Secrets: map[string]string{"K": "v"}})
			assert.Equal(t, "job_x", j.ID)
			return err
		}, "POST", "/v1/modules/hello/deploy", `{"repo":"r","commit":"c","path":"","secrets":{"K":"v"}}`},
		{"deploy by tag", `{"id":"job_y","state":"running"}`, func() error {
			_, err := c.Deploy(ctx, "hello", deployapi.DeployRequest{Repo: "r", Commit: "c", Tag: "v1.1.0"})
			return err
		}, "POST", "/v1/modules/hello/deploy", `{"repo":"r","commit":"c","tag":"v1.1.0","path":""}`},
		{"release", `{"module":"hello","state":"update","update":true,"installed":{"commit":"a","tag":"v1.0.0"},` +
			`"latest":{"commit":"b","tag":"v1.1.0","version":"1.1.0"}}`, func() error {
			r, err := c.Release(ctx, "hello", false)
			assert.Equal(t, deployapi.ReleaseUpdate, r.State)
			assert.Equal(t, "v1.0.0", r.Installed.Tag)
			assert.Equal(t, "v1.1.0", r.Latest.Tag)
			return err
		}, "GET", "/v1/modules/hello/release", ""},
		{"release, read again", `{"module":"hello","state":"latest"}`, func() error {
			_, err := c.Release(ctx, "hello", true)
			return err
		}, "GET", "/v1/modules/hello/release?refresh=1", ""},
		{"rollback", `{"id":"job_x"}`, func() error { _, err := c.Rollback(ctx, "hello"); return err }, "POST", "/v1/modules/hello/rollback", ""},
		{"start", `{"id":"job_x"}`, func() error { _, err := c.Start(ctx, "hello"); return err }, "POST", "/v1/modules/hello/start", ""},
		{"stop", `{"id":"job_x"}`, func() error { _, err := c.Stop(ctx, "hello"); return err }, "POST", "/v1/modules/hello/stop", ""},
		{"remove keep", `{"id":"job_x"}`, func() error { _, err := c.Remove(ctx, "hello", false); return err }, "DELETE", "/v1/modules/hello?data=keep", ""},
		{"remove wipe", `{"id":"job_x"}`, func() error { _, err := c.Remove(ctx, "hello", true); return err }, "DELETE", "/v1/modules/hello?data=wipe", ""},
		{"secrets", ``, func() error { return c.SetSecrets(ctx, "hello", map[string]string{"K": "v"}) }, "PUT", "/v1/modules/hello/secrets", `{"values":{"K":"v"}}`},
		{"job", `{"id":"job_x","state":"succeeded"}`, func() error {
			j, err := c.Job(ctx, "job_x")
			assert.Equal(t, deployapi.JobSucceeded, j.State)
			return err
		}, "GET", "/v1/jobs/job_x", ""},
		{"allowlist", `{"patterns":["github.com/example/*"]}`, func() error {
			p, err := c.Allowlist(ctx)
			assert.Equal(t, []string{"github.com/example/*"}, p)
			return err
		}, "GET", "/v1/allowlist", ""},
		{"escaped id", `{"id":"x"}`, func() error { _, err := c.Module(ctx, "../allowlist"); return err }, "GET", "/v1/modules/..%2Fallowlist", ""},
	}
	jtis := map[string]bool{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f.mu.Lock()
			f.status, f.answer = http.StatusOK, tt.answer
			if tt.answer == "" {
				f.status = http.StatusNoContent
			}
			f.mu.Unlock()
			require.NoError(t, tt.call())
			got := f.last()
			assert.Equal(t, tt.method, got.method)
			assert.Equal(t, tt.target, got.target)
			assert.Equal(t, tt.body, got.body)

			assert.Equal(t, map[string]any{"alg": "EdDSA", "typ": "JWT", "kid": "kid-1"}, got.header)
			assert.Equal(t, []any{"deployer"}, got.claims["aud"])
			iat, exp := got.claims["iat"].(float64), got.claims["exp"].(float64)
			assert.InDelta(t, float64(time.Now().Unix()), iat, 5)
			assert.Equal(t, float64(60), exp-iat)
			assert.Equal(t, tt.method, got.claims["htm"])
			assert.Equal(t, tt.target, got.claims["htu"])
			sum := sha256.Sum256([]byte(tt.body))
			assert.Equal(t, base64.RawURLEncoding.EncodeToString(sum[:]), got.claims["bh"])
			jti, _ := got.claims["jti"].(string)
			raw, err := base64.RawURLEncoding.DecodeString(jti)
			require.NoError(t, err)
			assert.Len(t, raw, 16)
			assert.False(t, jtis[jti], "every token has its own jti")
			jtis[jti] = true
		})
	}
}

func TestErrors(t *testing.T) {
	c, f := serve(t)
	tests := []struct {
		status int
		want   error
	}{
		{http.StatusNotFound, core.ErrNotFound},
		{http.StatusConflict, core.ErrConflict},
		{http.StatusForbidden, core.ErrForbidden},
		{http.StatusBadRequest, nil},
		{http.StatusUnauthorized, nil},
		{http.StatusInternalServerError, nil},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			f.mu.Lock()
			f.status, f.answer = tt.status, `{"error":"code","message":"why"}`
			f.mu.Unlock()
			_, err := c.Module(t.Context(), "hello")
			var de *Error
			require.ErrorAs(t, err, &de)
			assert.Equal(t, tt.status, de.Status)
			assert.Equal(t, "code", de.Code)
			assert.Equal(t, "why", de.Message)
			if tt.want != nil {
				require.ErrorIs(t, err, tt.want)
			}
			for _, other := range []error{core.ErrNotFound, core.ErrConflict, core.ErrForbidden} {
				if !errors.Is(tt.want, other) {
					assert.NotErrorIs(t, err, other)
				}
			}
		})
	}
}

func TestNoDeployer(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	c := New("/tmp/fh-no-such-deployer.sock", priv, "k")
	_, err = c.Modules(t.Context())
	require.Error(t, err)
}
