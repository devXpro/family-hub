package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/deployer/allow"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
)

func TestLoadConfig(t *testing.T) {
	cfg, err := loadConfig(map[string]string{})
	require.NoError(t, err)
	assert.Equal(t, "/stack", cfg.StackDir)
	assert.Equal(t, deployapi.DefaultSocket, cfg.Socket)
	assert.Equal(t, -1, cfg.SocketGID)
	assert.Equal(t, "/stack/data/hub/keys/deploy.pub", cfg.DeployPub)
	assert.Equal(t, 5*time.Minute, cfg.FetchTimeout)
	assert.Equal(t, "/stack/data/deployer/allowlist.yaml", cfg.allow().Path)
	assert.Equal(t, "/stack/data/deployer/github-token", cfg.source().TokenFile)
	assert.Equal(t, jobs.Config{
		StateFile: "/stack/data/deployer/state.json", JobsDir: "/stack/data/deployer/jobs", WorkDir: "/stack/data/deployer/work",
	}, cfg.jobs())
	rc, err := runtimeConfig(cfg.jobs(), map[string]string{})
	require.NoError(t, err)
	assert.Equal(t, build.Config{Docker: "docker", Pool: netip.MustParsePrefix("10.231.0.0/16")}, cfg.build(rc),
		"the module builder in the runtime's pool, on the default network fh-build, with the pinned BuildKit image")

	environ := map[string]string{"FD_STACK_DIR": "/opt/family-hub", "FD_SOCKET_GID": "991", "FD_HUB_DEPLOY_PUB": "/keys/deploy.pub",
		"FD_BUILD_NETWORK": "fh-build2", "FD_SUBNET_POOL": "10.77.0.0/16", "FD_BUILDKIT_IMAGE": "moby/buildkit:v9@sha256:" + strings.Repeat("a", 64)}
	cfg, err = loadConfig(environ)
	require.NoError(t, err)
	assert.Equal(t, "/opt/family-hub/data/deployer/state.json", cfg.jobs().StateFile)
	assert.Equal(t, 991, cfg.api().SocketGID)
	assert.Equal(t, "/keys/deploy.pub", cfg.api().DeployPub)
	rc, err = runtimeConfig(cfg.jobs(), environ)
	require.NoError(t, err)
	assert.Equal(t, build.Config{Docker: "docker", Network: "fh-build2", Pool: netip.MustParsePrefix("10.77.0.0/16"),
		Image: "moby/buildkit:v9@sha256:" + strings.Repeat("a", 64)}, cfg.build(rc), "one FD_BUILD_NETWORK, the runtime's")

	for _, bad := range []map[string]string{
		{"FD_STACK_DIR": "stack"},
		{"FD_FETCH_TIMEOUT": "soon"},
		{"FD_SOCKET_GID": "wheel"},
	} {
		_, err := loadConfig(bad)
		require.Error(t, err, "%v", bad)
	}
}

func TestRunUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}, {"serve", "now"}, {"allow"}, {"allow", "add"}, {"allow", "drop", "x"}} {
		err := run(args, &strings.Builder{}, map[string]string{"FD_STACK_DIR": t.TempDir()})
		require.Error(t, err, "%v", args)
		assert.Contains(t, err.Error(), "usage")
	}
}

func TestAllowCommand(t *testing.T) {
	environ := map[string]string{"FD_STACK_DIR": t.TempDir()}
	say := func(args ...string) (string, error) {
		var out strings.Builder
		err := run(append([]string{"allow"}, args...), &out, environ)
		return out.String(), err
	}
	out, err := say("list")
	require.NoError(t, err)
	assert.Contains(t, out, "empty")

	const notes = "github.com/example/notes@main,stable"
	out, err = say("add", notes)
	require.NoError(t, err)
	assert.Equal(t, "added "+notes+"\n", out)
	out, err = say("add", notes)
	require.NoError(t, err)
	assert.Contains(t, out, "already")
	_, err = say("add", "github.com/example/*")
	require.Error(t, err, "a name wildcard needs refs")
	_, err = say("add", "github.com/*/*")
	require.Error(t, err)

	// Broad entries are listed with what they allow.
	_, err = say("add", "github.com/example/school-module")
	require.NoError(t, err)
	_, err = say("add", "github.com/example/*@main")
	require.NoError(t, err)
	out, err = say("list")
	require.NoError(t, err)
	assert.Equal(t, notes+"\n"+
		"github.com/example/school-module\n  warning: "+allow.Warnings("github.com/example/school-module")[0]+"\n"+
		"github.com/example/*@main\n  warning: "+allow.Warnings("github.com/example/*@main")[0]+"\n", out)
	assert.Contains(t, out, "only the default branch")
	assert.Contains(t, out, "a name wildcard")

	out, err = say("remove", notes)
	require.NoError(t, err)
	assert.Equal(t, "removed "+notes+"\n", out)
	out, err = say("remove", notes)
	require.NoError(t, err)
	assert.Contains(t, out, "not in the allowlist")
}

type readyFunc func(context.Context) error

func (f readyFunc) Ready(ctx context.Context) error { return f(ctx) }

// At start the module builder is made in the background; stopping cancels a warm-up that is still running.
func TestWarm(t *testing.T) {
	zc, logs := observer.New(zap.InfoLevel)
	warm(readyFunc(func(context.Context) error { return nil }), zap.New(zc))()
	assert.Equal(t, 1, logs.FilterMessage("the module builder is ready").Len())

	started := make(chan struct{})
	stop := warm(readyFunc(func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}), zap.New(zc))
	<-started
	stop()
	assert.Equal(t, 1, logs.FilterMessage("the module builder is not ready; the next build tries again").Len())
}

func TestGraphIsComplete(t *testing.T) {
	cfg, err := loadConfig(map[string]string{"FD_STACK_DIR": t.TempDir()})
	require.NoError(t, err)
	require.NoError(t, fx.ValidateApp(options(cfg, zap.NewNop())...))
}

// The whole deployer starts, answers the hub's signed calls on its socket, and stops.
func TestServeAnswersTheHub(t *testing.T) {
	stack := t.TempDir()
	runDir, err := os.MkdirTemp("/tmp", "fh-dep-") // macOS caps socket paths at 104 bytes
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(runDir) })
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)
	keys := filepath.Join(stack, "data", "hub", "keys")
	require.NoError(t, os.MkdirAll(keys, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(keys, "deploy.pub"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o600))

	sock := filepath.Join(runDir, "deployer.sock")
	cfg, err := loadConfig(map[string]string{"FD_STACK_DIR": stack, "FD_SOCKET": sock})
	require.NoError(t, err)
	var out strings.Builder
	require.NoError(t, allowCommand(allow.New(cfg.allow()), []string{"add", "github.com/example/notes@main,stable"}, &out))

	app := fx.New(append(options(cfg, zap.NewNop()), fx.NopLogger)...)
	require.NoError(t, app.Start(t.Context()))
	t.Cleanup(func() { _ = app.Stop(context.Background()) })

	c := deployclient.New(sock, priv, "kid")
	ms, err := c.Modules(t.Context())
	require.NoError(t, err)
	assert.Empty(t, ms)
	patterns, err := c.Allowlist(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"github.com/example/notes@main,stable"}, patterns)
	plan, err := c.Plan(t.Context(), deployapi.PlanRequest{Repo: "github.com/someone-else/x", Ref: "main"})
	require.NoError(t, err)
	assert.False(t, plan.Allowed, "a repo outside the allowlist is refused without a fetch")

	// The runtime serves the tunnels' endpoints: the graph wires it to the API.
	status, body := signedGet(t, sock, priv, "/v1/tunnels")
	assert.Equal(t, 200, status, body)
	assert.Contains(t, body, `"tunnels":[]`)
	// The sampler serves the resources' endpoints (their answers need Docker and /proc, which a test host may lack).
	for _, path := range []string{"/v1/resources", "/v1/resources/disk"} {
		status, body := signedGet(t, sock, priv, path)
		assert.NotEqual(t, 404, status, "%s: %s", path, body)
	}

	_, otherKey, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	_, err = deployclient.New(sock, otherKey, "kid").Modules(t.Context())
	var de *deployclient.Error
	require.ErrorAs(t, err, &de)
	assert.Equal(t, 401, de.Status)

	require.NoError(t, app.Stop(t.Context()))
	_, err = os.Stat(sock)
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(stack, "data", "deployer", "state.json"))
	assert.NoError(t, err, "the state is saved on stop")
}

// signedGet sends a GET over the deployer's socket, signed as the hub signs (deployclient has no call for every
// endpoint), and returns the status and the body.
func signedGet(t *testing.T, sock string, key ed25519.PrivateKey, target string) (int, string) {
	t.Helper()
	jti := make([]byte, 16)
	_, _ = rand.Read(jti)
	sum := sha256.Sum256(nil)
	now := time.Now()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{
		"aud": deployapi.Audience, "iat": now.Unix(), "exp": now.Add(time.Minute).Unix(),
		"jti": base64.RawURLEncoding.EncodeToString(jti), "htm": http.MethodGet, "htu": target,
		"bh": base64.RawURLEncoding.EncodeToString(sum[:]),
	}).SignedString(key)
	require.NoError(t, err)
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://deployer"+target, nil)
	require.NoError(t, err)
	req.Header.Set(deployapi.AuthHeader, tok)
	resp, err := hc.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(raw)
}
