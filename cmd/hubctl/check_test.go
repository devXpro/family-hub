package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

const testManifest = `contract: 1
id: demo
name: Demo
http: {port: 8080, health: /healthz, mcp: /mcp}
tools:
  - {name: ping, title: Ping, access: read}
storage: {volume: true, database: mongo}
secrets: [API_KEY]
`

const testDockerfile = "FROM scratch\nEXPOSE 8080\nUSER 1000\n"

func moduleDir(t *testing.T, manifest, dockerfile string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, contract.ManifestFile), []byte(manifest), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, contract.DockerfileName), []byte(dockerfile), 0o600))
	return dir
}

// fakeDocker answers the docker CLI calls of a check. On `run` of the module it starts an in-process module
// that reads the JWKS hubctl wrote, as the container would.
type fakeDocker struct {
	t         *testing.T
	inspect   string
	noVerify  bool // the module checks no identity
	fail      map[string]bool
	mu        sync.Mutex
	calls     [][]string
	server    *httptest.Server
	filesSeen map[string]string
}

func (f *fakeDocker) run(_ context.Context, args ...string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, args)
	f.mu.Unlock()
	key := args[0]
	if key == "run" && slices.Contains(args, "family-hub.role=db") {
		key = "run-db"
	}
	if f.fail[key] {
		return "boom output", errors.New("docker " + args[0] + ": exit status 1")
	}
	switch args[0] {
	case "version":
		return "29.9.3\n", nil
	case "image":
		return f.inspect, nil
	case "run":
		if slices.Contains(args, "family-hub.role=db") {
			return "dbid\n", nil
		}
		f.startModule(args)
		return "cid\n", nil
	case "port":
		return strings.TrimPrefix(f.server.URL, "http://") + "\n[::1]:1\n", nil
	case "logs":
		return "module log line\n", nil
	}
	return "", nil
}

func (f *fakeDocker) startModule(args []string) {
	env := map[string]string{}
	var hubDir, secretsDir string
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "--env":
			k, v, _ := strings.Cut(args[i+1], "=")
			env[k] = v
		case "--volume":
			src, dst, _ := strings.Cut(args[i+1], ":")
			switch {
			case strings.HasPrefix(dst, "/run/hub"):
				hubDir = src
			case strings.HasPrefix(dst, "/run/secrets"):
				secretsDir = src
			}
		}
	}
	f.filesSeen = map[string]string{}
	entries, err := os.ReadDir(secretsDir)
	require.NoError(f.t, err)
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(secretsDir, e.Name())) //nolint:gosec // G304: the test's own temp dir
		require.NoError(f.t, err)
		f.filesSeen[e.Name()] = string(data)
	}
	v, err := contract.NewVerifier(contract.VerifierConfig{
		JWKSFile: filepath.Join(hubDir, "identity.jwks"), Issuer: env[contract.EnvIssuer], ModuleID: env[contract.EnvModuleID],
	})
	require.NoError(f.t, err)
	guard := v.Middleware
	if f.noVerify {
		guard = func(string) func(http.Handler) http.Handler { return func(h http.Handler) http.Handler { return h } }
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "demo", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "ping", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{}, nil, nil
		})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.Handle("/mcp", guard(contract.ScopeMCP)(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true})))
	mux.Handle("GET "+contract.PathStatus, guard(contract.ScopeStatus)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"configured":true,"healthy":true}`))
	})))
	mux.Handle("DELETE "+contract.PathAccount, guard(contract.ScopeDelete)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	f.server = httptest.NewServer(mux)
	f.t.Cleanup(f.server.Close)
}

func (f *fakeDocker) called(cmd string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.Join(c, " ") == cmd || (len(c) > 0 && c[0] == cmd) {
			return true
		}
	}
	return false
}

const goodInspect = `{"Size":16000000,"Config":{"User":"1000","ExposedPorts":{"8080/tcp":{}}}}`

func check(t *testing.T, f *fakeDocker, dir string) (bool, string, error) {
	t.Helper()
	var out bytes.Buffer
	c := &checker{out: &out, docker: f.run}
	ok, err := c.check(context.Background(), dir)
	return ok, out.String(), err
}

func TestCheckPasses(t *testing.T) {
	f := &fakeDocker{t: t, inspect: goodInspect}
	ok, out, err := check(t, f, moduleDir(t, testManifest, testDockerfile))
	require.NoError(t, err)
	assert.True(t, ok, out)
	assert.Contains(t, out, "PASS database mongo started")
	assert.Contains(t, out, "20 passed, 0 failed")
	assert.Contains(t, out, `NOTE in the hub's bundle (service word "demo"): ping -> demo_ping`+"\n")

	assert.Equal(t, "hubctl-placeholder", f.filesSeen["API_KEY"])
	assert.Len(t, f.filesSeen[contract.SecretKEK], 44, "32 bytes in base64")
	assert.Contains(t, f.filesSeen[contract.SecretDBURL], "mongodb://hub:")
	assert.True(t, f.called("rm"), "containers removed")
	assert.True(t, f.called("network"), "network removed")
	for _, c := range f.calls {
		if c[0] == "rm" {
			assert.Equal(t, []string{"rm", "-f", "-v"}, c[:3])
			assert.Len(t, c, 5, "the database and the module")
		}
	}
}

func TestCheckPrintsTheBundleNames(t *testing.T) {
	manifest := strings.Replace(testManifest, "  - {name: ping, title: Ping, access: read}\n",
		"  - {name: ping, title: Ping, access: read}\n  - {name: demo_list, title: List, access: read}\n", 1)
	// the fake module lists only ping, so conformance fails later: the static checks print the names first
	_, out, err := check(t, &fakeDocker{t: t, inspect: goodInspect}, moduleDir(t, manifest, testDockerfile))
	require.NoError(t, err)
	assert.Contains(t, out, `NOTE in the hub's bundle (service word "demo"): ping -> demo_ping, demo_list`+"\n")
}

func TestCheckFails(t *testing.T) {
	tests := []struct {
		name       string
		manifest   string
		dockerfile string
		f          *fakeDocker
		want       string
		noDocker   bool
	}{
		{name: "bad manifest", manifest: "contract: 1\nbogus: X\n", want: "FAIL hub-module.yaml: manifest:", noDocker: true},
		{name: "retired namespace", manifest: testManifest + "namespace: shop\n", want: "FAIL hub-module.yaml: manifest: " +
			"a retired field: namespace is no longer a field of the contract; remove it", noDocker: true},
		{name: "invalid manifest", manifest: strings.Replace(testManifest, "id: demo", "id: D", 1), want: "FAIL id: id:", noDocker: true},
		{name: "bad dockerfile", dockerfile: "FROM scratch\nUSER 0\nEXPOSE 8080\n", want: "FAIL dockerfile.user", noDocker: true},
		{name: "build fails", f: &fakeDocker{fail: map[string]bool{"build": true}}, want: "FAIL build\nboom output"},
		{name: "root image", f: &fakeDocker{inspect: `{"Size":1,"Config":{"User":"0","ExposedPorts":{"8080/tcp":{}}}}`}, want: "FAIL image: the image user \"0\""},
		{name: "named user", f: &fakeDocker{inspect: `{"Size":1,"Config":{"User":"nonroot","ExposedPorts":{"8080/tcp":{}}}}`}, want: "FAIL image: the image user"},
		{name: "huge image", f: &fakeDocker{inspect: `{"Size":5000000000,"Config":{"User":"1","ExposedPorts":{"8080/tcp":{}}}}`}, want: "more than 4 GB"},
		{name: "port not exposed", f: &fakeDocker{inspect: `{"Size":1,"Config":{"User":"1"}}`}, want: "does not expose 8080/tcp"},
		{name: "run fails", f: &fakeDocker{inspect: goodInspect, fail: map[string]bool{"run": true}}, want: "FAIL run: docker run"},
		{name: "no identity checks", f: &fakeDocker{inspect: goodInspect, noVerify: true}, want: "FAIL refuse: unsigned status"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.f
			if f == nil {
				f = &fakeDocker{}
			}
			f.t = t
			manifest, dockerfile := tt.manifest, tt.dockerfile
			if manifest == "" {
				manifest = testManifest
			}
			if dockerfile == "" {
				dockerfile = testDockerfile
			}
			ok, out, err := check(t, f, moduleDir(t, manifest, dockerfile))
			require.NoError(t, err)
			assert.False(t, ok)
			assert.Contains(t, out, tt.want)
			if tt.noDocker {
				assert.Empty(t, f.calls)
			}
		})
	}
}

// iconPNG is a flat side×side PNG.
func iconPNG(t *testing.T, side int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.SetNRGBA(x, y, color.NRGBA{R: 0xaf, G: 0x52, B: 0xde, A: 0xff})
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	return b.Bytes()
}

// The optional icon.png next to the manifest: none is a note, a valid one passes, a bad one fails the check before
// anything is built (the deployer only drops it with a warning; a module's CI should still hear of it).
func TestCheckIcon(t *testing.T) {
	dir := moduleDir(t, testManifest, testDockerfile)
	ok, out, err := check(t, &fakeDocker{t: t, inspect: goodInspect}, dir)
	require.NoError(t, err)
	assert.True(t, ok, out)
	assert.Contains(t, out, "NOTE no icon.png")

	require.NoError(t, os.WriteFile(filepath.Join(dir, contract.IconFile), iconPNG(t, 256), 0o600))
	ok, out, err = check(t, &fakeDocker{t: t, inspect: goodInspect}, dir)
	require.NoError(t, err)
	assert.True(t, ok, out)
	assert.Contains(t, out, "PASS icon.png\n")

	for name, tc := range map[string]struct {
		write func(path string)
		want  string
	}{
		"not a PNG":   {func(p string) { require.NoError(t, os.WriteFile(p, []byte("nope"), 0o600)) }, "FAIL icon.png: icon: not a PNG"},
		"too small":   {func(p string) { require.NoError(t, os.WriteFile(p, iconPNG(t, 32), 0o600)) }, "outside 64 to 512"},
		"too large":   {func(p string) { require.NoError(t, os.WriteFile(p, make([]byte, contract.MaxIconBytes+1), 0o600)) }, "larger than 128 KiB"},
		"a symlink":   {func(p string) { require.NoError(t, os.Symlink("/etc/hosts", p)) }, "FAIL icon.png: not a regular file"},
		"a directory": {func(p string) { require.NoError(t, os.Mkdir(p, 0o750)) }, "FAIL icon.png: not a regular file"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := moduleDir(t, testManifest, testDockerfile)
			tc.write(filepath.Join(dir, contract.IconFile))
			f := &fakeDocker{t: t, inspect: goodInspect}
			ok, out, err := check(t, f, dir)
			require.NoError(t, err)
			assert.False(t, ok)
			assert.Contains(t, out, tc.want)
			assert.NotContains(t, out, "PASS hub-module.yaml")
			assert.Empty(t, f.calls, "nothing is built")
		})
	}
}

func TestCheckLogsOnConformanceFailure(t *testing.T) {
	f := &fakeDocker{t: t, inspect: goodInspect, noVerify: true}
	ok, out, err := check(t, f, moduleDir(t, testManifest, testDockerfile))
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Contains(t, out, "module log line")
}

func TestCheckErrors(t *testing.T) {
	f := &fakeDocker{t: t, fail: map[string]bool{"version": true}}
	_, _, err := check(t, f, moduleDir(t, testManifest, testDockerfile))
	require.ErrorContains(t, err, "docker is not usable")

	_, _, err = check(t, &fakeDocker{t: t}, t.TempDir())
	require.Error(t, err, "no manifest")
}

func TestKeep(t *testing.T) {
	f := &fakeDocker{t: t, inspect: goodInspect}
	var out bytes.Buffer
	c := &checker{out: &out, docker: f.run, keep: true}
	ok, err := c.check(context.Background(), moduleDir(t, testManifest, testDockerfile))
	require.NoError(t, err)
	assert.True(t, ok, out.String())
	assert.False(t, f.called("rm"))
	assert.Contains(t, out.String(), "NOTE kept containers")
	_, rest, found := strings.Cut(out.String(), "files in ")
	require.True(t, found)
	dir, _, _ := strings.Cut(rest, "\n")
	require.NoError(t, os.RemoveAll(dir))
}

func TestRunArgs(t *testing.T) {
	m := contract.Manifest{ID: "demo", HTTP: contract.HTTP{Port: 9000}}
	args := runArgs("n", "img", "/tmp/x", m)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--read-only", "--tmpfs /tmp:rw,noexec,nosuid,size=256m", "--cap-drop ALL", "--security-opt no-new-privileges",
		"--pids-limit 256", "--memory 536870912", "--cpus 1", "--publish 127.0.0.1::9000",
		"--volume /tmp/x/hub:/run/hub:ro", "--volume /tmp/x/secrets:/run/secrets:ro",
		"--env HUB_MODULE_ID=demo", "--env HUB_ISSUER=" + checkIssuer, "--env HUB_JWKS_FILE=/run/hub/identity.jwks",
		"--env HUB_KEK_FILE=/run/secrets/HUB_KEK", "--log-opt max-size=10m",
	} {
		assert.Contains(t, joined, want)
	}
	assert.NotContains(t, joined, "/data")
	assert.NotContains(t, joined, contract.EnvDBURLFile)
	assert.Equal(t, "img", args[len(args)-1])

	m.Limits = contract.Limits{Memory: "1g", CPUs: 1.5, PIDs: 100}
	m.Storage = contract.Storage{Volume: true, Database: contract.DatabasePostgres}
	joined = strings.Join(runArgs("n", "img", "/tmp/x", m), " ")
	for _, want := range []string{"--memory 1g", "--cpus 1.5", "--pids-limit 100", "--volume /tmp/x/data:/data",
		"--env HUB_DATA_DIR=/data", "--env HUB_DB_URL_FILE=/run/secrets/HUB_DB_URL"} {
		assert.Contains(t, joined, want)
	}
}

func TestParsePort(t *testing.T) {
	addr, err := parsePort("0.0.0.0:1\n")
	require.NoError(t, err)
	assert.Equal(t, "0.0.0.0:1", addr)
	addr, err = parsePort("[::1]:5\n127.0.0.1:6\n")
	require.NoError(t, err)
	assert.Equal(t, "[::1]:5", addr)
	_, err = parsePort("")
	require.Error(t, err)
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"module"}, {"module", "build", "x"}, {"module", "check"}, {"module", "check", "a", "b"}, {"module", "check", "--nope", "x"}} {
		var out, errOut bytes.Buffer
		assert.Equal(t, exitUsage, run(context.Background(), args, &out, &errOut), "%v", args)
	}
}

func TestTail(t *testing.T) {
	assert.Equal(t, "c\nd", tail("a\nb\nc\nd\n", 2))
	assert.Equal(t, "a", tail("a", 5))
}
