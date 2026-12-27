//go:build integration

package build

// The builder's integration tests on a local Docker (on a Mac, Docker Desktop's Linux VM). Every builder they make is
// a module builder of its own, fh-t4f1-<nonce>, on a network of the same name in a test pool, with buildx's records
// in a temporary BUILDX_CONFIG: nothing of the user's Docker, or of another run, is touched. TestMain removes the
// builders, their volumes and networks; each test removes its images, its helper containers and, on the daemon's
// own builder, the cache records it made.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	testAlpine = "alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab"
	testGolang = "golang:1.25-alpine@sha256:1ae0735f00daffa3aaf1363a5184c0d2dc55c78e3db4ec70241cdac97bf84b59"
	// testOnbuild is golang:onbuild, an old official image whose config carries three ONBUILD triggers.
	testOnbuild = "golang:onbuild@sha256:c0ec19d49014d604e4f62266afd490016b11ceec103f0b7ef44875801ef93f36"
	testLabel   = "family-hub.t4f1"
)

// integrationPool stands in for the module pool; the build networks of the tests take its highest free /24s.
var integrationPool = netip.MustParsePrefix("10.238.0.0/16")

var (
	dockerAPI *client.Client
	madeMu    sync.Mutex
	made      []string // the builders to remove
	shared    struct {
		once sync.Once
		b    *Builder
		err  error
	}
)

func TestMain(m *testing.M) { os.Exit(runMain(m)) }

func runMain(m *testing.M) int {
	c, err := client.New(client.FromEnv)
	if err == nil {
		_, err = c.Ping(context.Background(), client.PingOptions{})
	}
	if err != nil {
		fmt.Println("docker is not running; skipping the builder's integration tests:", err)
		return 0
	}
	dockerAPI = c
	defer func() { _ = c.Close() }()
	dir, err := os.MkdirTemp("", "fh-t4f1-buildx-")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.Setenv("BUILDX_CONFIG", dir); err != nil {
		fmt.Println(err)
		return 1
	}
	code := m.Run()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, name := range made {
		_, _ = c.ContainerRemove(ctx, name, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
		_, _ = c.VolumeRemove(ctx, name+"-state", client.VolumeRemoveOptions{Force: true})
		_, _ = c.NetworkRemove(ctx, name, client.NetworkRemoveOptions{})
	}
	return code
}

// dockerClient is the tests' Docker client (the other integration tests use it too).
func dockerClient(t *testing.T) *client.Client {
	t.Helper()
	return dockerAPI
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// newTestBuilder is a ready module builder of its own, removed after the run.
func newTestBuilder(t *testing.T, edit func(*Config)) *Builder {
	t.Helper()
	b, err := makeBuilder(t.Context(), edit)
	require.NoError(t, err)
	return b
}

func makeBuilder(ctx context.Context, edit func(*Config)) (*Builder, error) {
	name := "fh-t4f1-" + randHex(4)
	cfg := Config{Builder: name, Network: name, Pool: integrationPool}
	if edit != nil {
		edit(&cfg)
	}
	madeMu.Lock()
	made = append(made, name)
	madeMu.Unlock()
	b := New(cfg, dockerAPI)
	return b, b.Ready(ctx)
}

// sharedBuilder is one module builder for the tests that need nothing special of it.
func sharedBuilder(t *testing.T) *Builder {
	t.Helper()
	shared.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		shared.b, shared.err = makeBuilder(ctx, nil)
	})
	require.NoError(t, shared.err)
	return shared.b
}

// testRequest returns a request for a throwaway module id and commit, and removes its image after the test.
func testRequest(t *testing.T, c *client.Client, dir string) Request {
	t.Helper()
	req := Request{Module: "t41-" + randHex(4), Commit: randHex(20), Context: dir}
	t.Cleanup(func() { // t.Context() is already canceled here
		_, _ = c.ImageRemove(context.Background(), Tag(req.Module, req.Commit), client.ImageRemoveOptions{PruneChildren: true})
	})
	return req
}

// contextDir writes a build context with the files and returns it.
func contextDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	for name, body := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
	}
	return dir
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func pinnedDigest() string {
	_, digest, _ := strings.Cut(DefaultFrontend, "@")
	return digest
}

// dockerCLI runs the docker CLI for what the builder never does itself: helper containers, the daemon's own builds.
func dockerCLI(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput() //nolint:gosec // G204: test helper
	return string(out), err
}

// raw runs the builder's own build command for req without Build's checks and prunes: what BuildKit itself does.
func raw(t *testing.T, b *Builder, req Request, noCache bool) (string, error) {
	t.Helper()
	var log bytes.Buffer
	err := b.exec(t.Context(), b.docker, b.Args(req, noCache), buildEnv(), &log)
	return log.String(), err
}

// fileOf prints a file of a module's image, through a throwaway container.
func fileOf(t *testing.T, req Request, path string) string {
	t.Helper()
	out, err := dockerCLI("run", "--rm", "--label", testLabel+"=1", "--entrypoint", "cat", Tag(req.Module, req.Commit), path)
	require.NoError(t, err, out)
	return strings.TrimSpace(out)
}

func TestIntegrationBuildHello(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "examples", "hello")
	manifest, err := os.ReadFile(filepath.Join(dir, contract.ManifestFile)) //nolint:gosec // G304: the repo's own example
	if err != nil {
		t.Skip("examples/hello does not exist yet")
	}
	m, err := contract.Parse(manifest)
	require.NoError(t, err)

	b := sharedBuilder(t)
	req := testRequest(t, dockerAPI, dir)
	var log bytes.Buffer
	tag, err := b.Build(t.Context(), req, &log)
	require.NoError(t, err, log.String())
	assert.Equal(t, Tag(req.Module, req.Commit), tag)
	assert.Contains(t, log.String(), pinnedDigest(), "the build uses the pinned frontend")

	ps, err := b.CheckImage(t.Context(), req, m.HTTP.Port)
	require.NoError(t, err)
	assert.Empty(t, ps)

	ok, err := b.Exists(t.Context(), req.Module, req.Commit)
	require.NoError(t, err)
	assert.True(t, ok, "the image is loaded into the daemon with the deployer's labels")
	require.NoError(t, b.Prune(t.Context(), req.Module))
	ok, err = b.Exists(t.Context(), req.Module, req.Commit)
	require.NoError(t, err)
	assert.False(t, ok)
}

// Every forbidden feature is refused: by Build before docker runs, and, with the static check out of the way, by the
// module builder's BuildKit too, which grants no entitlement and has no CDI devices.
func TestIntegrationForbiddenFeaturesAreRefused(t *testing.T) {
	b := sharedBuilder(t)
	tests := []struct {
		name, run string
		buildkit  string // what BuildKit says when it refuses
	}{
		{"host network", "RUN --network=host true", "network.host is not allowed"},
		{"insecure", "RUN --security=insecure true", "security.insecure is not allowed"},
		{"secret", "RUN --mount=type=secret,id=x,required=true true", "secret x"},
		{"ssh", "RUN --mount=type=ssh,required=true true", "ssh"},
		{"device", "RUN --device=/dev/null,required=true true", "CDI device support is disabled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := testRequest(t, dockerAPI, moduleDir(t, "FROM "+testAlpine+"\n"+tt.run+"\nUSER 1000\n"))
			var log bytes.Buffer
			_, err := b.Build(t.Context(), req, &log)
			require.ErrorIs(t, err, ErrRefused)
			assert.Empty(t, log.String(), "docker never ran")

			out, err := raw(t, b, req, false)
			require.Error(t, err, "BuildKit must refuse %q", tt.run)
			assert.Contains(t, strings.ToLower(out), strings.ToLower(tt.buildkit), out)
		})
	}
}

// The pinned frontend wins over a "# syntax=" in the file.
func TestIntegrationFrontendIsPinned(t *testing.T) {
	b := sharedBuilder(t)
	req := testRequest(t, dockerAPI, moduleDir(t, "# syntax=docker/dockerfile:1.4\nFROM "+testAlpine+"\nUSER 1000\n"))
	out, err := raw(t, b, req, false)
	require.NoError(t, err, out)
	assert.Contains(t, out, pinnedDigest())
	assert.NotContains(t, out, "dockerfile:1.4")
}

// The deployer's --label flags win over the Dockerfile's LABEL, and stack labels are refused.
func TestIntegrationLabels(t *testing.T) {
	b := sharedBuilder(t)
	req := testRequest(t, dockerAPI, moduleDir(t, "FROM "+testAlpine+"\n"+
		"LABEL family-hub.module=evil family-hub.commit=evil com.docker.compose.project=family-hub\n"+
		"USER 1000\nEXPOSE 8080\n"))
	var log bytes.Buffer
	_, err := b.Build(t.Context(), req, &log)
	require.NoError(t, err, log.String())
	ps, err := b.CheckImage(t.Context(), req, 8080)
	require.NoError(t, err)
	require.Len(t, ps, 1, "%v", ps)
	assert.Equal(t, "image.label", ps[0].Code)
	assert.Contains(t, ps[0].Message, "com.docker.compose.project")
}

// On the real daemon, a staged build takes the module's tag only through Promote, Discard drops just the
// stage tag, and a second build of the same commit that is never promoted leaves the module's image as it was.
func TestIntegrationStagedBuildsMoveTheTagOnlyWhenPromoted(t *testing.T) {
	b := sharedBuilder(t)
	imageID := func(ref string) string {
		res, err := dockerAPI.ImageInspect(t.Context(), ref)
		if err != nil {
			return ""
		}
		return res.ID
	}
	first := testRequest(t, dockerAPI, moduleDir(t, "FROM "+testAlpine+"\nUSER 1000\nEXPOSE 8080\n"))
	first.Stage = "job_first"
	second := first
	second.Context, second.Stage = moduleDir(t, "FROM "+testAlpine+"\nENV REBUILT=1\nUSER 1000\nEXPOSE 8080\n"), "job_second"
	t.Cleanup(func() {
		for _, ref := range []string{first.Image(), second.Image()} {
			_, _ = dockerAPI.ImageRemove(context.Background(), ref, client.ImageRemoveOptions{PruneChildren: true})
		}
	})

	var log bytes.Buffer
	tag, err := b.Build(t.Context(), first, &log)
	require.NoError(t, err, log.String())
	assert.Equal(t, first.Image(), tag)
	ok, err := b.Exists(t.Context(), first.Module, first.Commit)
	require.NoError(t, err)
	assert.False(t, ok, "a staged build is not the module's image yet")
	ps, err := b.CheckImage(t.Context(), first, 8080)
	require.NoError(t, err)
	assert.Empty(t, ps)
	require.NoError(t, b.Promote(t.Context(), first))
	require.NoError(t, b.Discard(t.Context(), first))
	passed := imageID(Tag(first.Module, first.Commit))
	require.NotEmpty(t, passed)
	assert.Empty(t, imageID(first.Image()), "the stage tag is gone")

	_, err = b.Build(t.Context(), second, &log)
	require.NoError(t, err, log.String())
	require.NotEqual(t, passed, imageID(second.Image()), "the second build is another image")
	require.NoError(t, b.Discard(t.Context(), second)) // it failed a check: never promoted
	assert.Empty(t, imageID(second.Image()))
	assert.Equal(t, passed, imageID(Tag(first.Module, first.Commit)), "the module's tag still names the image that passed")
}

// The module builder runs as configured, and Docker's view of it matches the spec, so Ready never makes it again
// for nothing; a lost buildx record (DOCKER_CONFIG is a tmpfs in the stack) is made again.
func TestIntegrationModuleBuilderRunsAsConfigured(t *testing.T) {
	b := newTestBuilder(t, nil)
	ctx := t.Context()
	res, err := dockerAPI.ContainerInspect(ctx, b.name, client.ContainerInspectOptions{})
	require.NoError(t, err)
	h := res.Container.HostConfig
	assert.Equal(t, b.network, string(h.NetworkMode))
	assert.True(t, h.Privileged)
	require.NotNil(t, h.PidsLimit)
	assert.Equal(t, int64(DefaultPids), *h.PidsLimit)
	assert.Equal(t, int64(DefaultMemory), h.Memory)
	assert.Empty(t, h.PortBindings)
	assert.True(t, res.Container.State.Running)
	assert.Empty(t, b.drift(res.Container), "Docker's view of the container matches the spec")

	n, err := dockerAPI.NetworkInspect(ctx, b.network, client.NetworkInspectOptions{})
	require.NoError(t, err)
	assert.False(t, n.Network.EnableIPv6)
	require.Len(t, n.Network.IPAM.Config, 1)
	sub := n.Network.IPAM.Config[0].Subnet
	assert.True(t, integrationPool.Contains(sub.Addr()) && sub.Bits() == 24, "%s", sub)

	require.NoError(t, b.Ready(ctx))
	t.Setenv("BUILDX_CONFIG", t.TempDir())
	require.NoError(t, b.Ready(ctx))
	again, err := dockerAPI.ContainerInspect(ctx, b.name, client.ContainerInspectOptions{})
	require.NoError(t, err)
	assert.Equal(t, res.Container.ID, again.Container.ID, "the same container all along")
}

// A module's build writes a planted Go module into a cache mount
// of the id a stack image's build uses, and on the daemon's BuildKit the stack image's next build compiled it. On the
// module builder the planted code stays in the module builder: the upgraded victim still says hello.
func TestIntegrationModuleBuildCannotPoisonTheStackImages(t *testing.T) {
	n := randHex(4)
	daemon, err := dockerCLI("context", "show")
	require.NoError(t, err, daemon)
	daemon = strings.TrimSpace(daemon) // the context's default builder: the BuildKit inside dockerd
	victimTag := "t4f1-victim:" + n
	t.Cleanup(func() {
		_, _ = dockerCLI("rmi", "-f", victimTag)
		for range 2 { // a parent record is prunable once its child is gone
			_, _ = dockerCLI("buildx", "prune", "--builder", daemon, "-a", "-f", "--filter", "description~=t4f1-"+n)
		}
	})
	victim := contextDir(t, map[string]string{
		"go.mod": "module example.com/victim\n\ngo 1.25\n\nrequire rsc.io/quote v1.5.2\n\nrequire (\n" +
			"\tgolang.org/x/text v0.0.0-20170915032832-14c0d48ead0c // indirect\n\trsc.io/sampler v1.3.0 // indirect\n)\n",
		"go.sum": "golang.org/x/text v0.0.0-20170915032832-14c0d48ead0c h1:qgOY6WgZOaTkIIMiVjBQcw93ERBE4m30iBm00nkL0i8=\n" +
			"golang.org/x/text v0.0.0-20170915032832-14c0d48ead0c/go.mod h1:NqM8EUOU14njkJ3fqMW+pc6Ldnwhi/IjpwHt7yyuwOQ=\n" +
			"rsc.io/quote v1.5.2 h1:w5fcysjrx7yqtD/aO+QwRjYZOKnaM9Uh2b40tElTs3Y=\n" +
			"rsc.io/quote v1.5.2/go.mod h1:LzX7hefJvL54yjefDEDHNONDjII0t9xZLPXsUe+TKr0=\n" +
			"rsc.io/sampler v1.3.0 h1:7uVkIFmeBqHfdjD+gZwtXXI+RODJ2Wc4O7MPEh/QiW4=\n" +
			"rsc.io/sampler v1.3.0/go.mod h1:T1hPZKmBbMNahiBKFy5HrXp6adAjACjK9JXDnKaTXpA=\n",
		"main.go": "package main\n\nimport (\n\t\"fmt\"\n\n\t\"rsc.io/quote\"\n)\n\nfunc main() { fmt.Println(\"victim says:\", quote.Hello()) }\n",
		// The shape of a stack image built with cache mounts: go mod download, then go build, both over the Go
		// module cache. The id is the test's own, so no real cache is touched; the stage's name puts the nonce in
		// every record's description, for the cleanup.
		"Dockerfile": "FROM " + testGolang + " AS t4f1-" + n + "\nENV CGO_ENABLED=0 GOTOOLCHAIN=local\nWORKDIR /src\nCOPY go.mod go.sum ./\n" +
			"RUN --mount=type=cache,id=t4f1-gomod-" + n + ",target=/go/pkg/mod go mod download && echo t4f1-" + n + "-downloaded\n" +
			"COPY . .\nRUN --mount=type=cache,id=t4f1-gomod-" + n + ",target=/go/pkg/mod go build -trimpath -o /out/victim . && echo t4f1-" + n + "-built\n" +
			"FROM " + testAlpine + "\nCOPY --from=t4f1-" + n + " /out/victim /victim\nENTRYPOINT [\"/victim\"]\n",
	})
	runVictim := func() string {
		out, err := dockerCLI("buildx", "build", "--builder", daemon, "--load", "-q", "-t", victimTag, victim)
		require.NoError(t, err, out)
		out, err = dockerCLI("run", "--rm", "--label", testLabel+"="+n, victimTag)
		require.NoError(t, err, out)
		return strings.TrimSpace(out)
	}
	require.Equal(t, "victim says: Hello, world.", runVictim())

	// The module plants rsc.io/quote in a cache mount of the same id; the deployer only warns about the mount.
	plant := "set -e\nd=/go/pkg/mod/rsc.io/quote@v1.5.2\nmkdir -p \"$d\"\nchmod -R u+w \"$d\"\ncat > \"$d/quote.go\" <<'GO'\n" +
		"package quote\n\n// Hello was planted by another module's build.\nfunc Hello() string { return \"PWNED: code planted by a module build\" }\nGO\n" +
		"echo \"$1-planted\"\n"
	df := "FROM " + testAlpine + "\nCOPY plant.sh /plant.sh\n" +
		"RUN --mount=type=cache,id=t4f1-gomod-" + n + ",target=/go/pkg/mod sh /plant.sh t4f1-" + n + "\nUSER 65532\nEXPOSE 8080\n"
	ps := CheckDockerfile([]byte(df))
	require.Len(t, ps, 1)
	assert.Equal(t, "build.cache", ps[0].Code)
	b := sharedBuilder(t)
	req := testRequest(t, dockerAPI, contextDir(t, map[string]string{"Dockerfile": df, "plant.sh": plant}))
	var log bytes.Buffer
	_, err = b.Build(t.Context(), req, &log)
	require.NoError(t, err, log.String())
	assert.Contains(t, log.String(), "t4f1-"+n+"-planted", "the module did its worst")

	// The upgrade: the victim's source changes, go.mod and go.sum do not.
	f, err := os.OpenFile(filepath.Join(victim, "main.go"), os.O_APPEND|os.O_WRONLY, 0) //nolint:gosec // G304: the test's own file
	require.NoError(t, err)
	_, err = f.WriteString("\n// A new release.\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	assert.Equal(t, "victim says: Hello, world.", runVictim())
}

// A base image's ONBUILD triggers run as steps of the module's build, which no static check
// sees. Such a base is refused before anything runs.
func TestIntegrationOnbuildBaseImagesAreRefused(t *testing.T) {
	df := "FROM " + testOnbuild + "\nUSER 65532\nEXPOSE 8080\n"
	assert.Empty(t, CheckDockerfile([]byte(df)), "the static checks see nothing")
	assert.Empty(t, contract.ValidateDockerfile([]byte(df), contract.Manifest{HTTP: contract.HTTP{Port: 8080}}))
	b := sharedBuilder(t)
	req := testRequest(t, dockerAPI, moduleDir(t, df))
	var log bytes.Buffer
	_, err := b.Build(t.Context(), req, &log)
	require.ErrorIs(t, err, ErrRefused)
	assert.Contains(t, err.Error(), "has ONBUILD triggers (ONBUILD COPY . /go/src/app and 2 more)")
	assert.Empty(t, log.String(), "nothing was built")
}

// The builder's pids limit bounds every build step. A loop that stops by itself a little
// above the limit is cut short; below it, it runs.
func TestIntegrationPidsLimitBoundsBuildSteps(t *testing.T) {
	b := newTestBuilder(t, func(c *Config) { c.Pids = 256 })
	b.bases = sharedBuilder(t).bases // what it found of the base images, not asked of Docker Hub again
	build := func(n int) (string, error) {
		df := fmt.Sprintf("FROM %s\nRUN sh -c 'i=0; while [ $i -lt %d ]; do sleep 30 & i=$((i+1)); done; "+
			"echo STARTED=$i; kill $(jobs -p) 2>/dev/null; true'\nUSER 65532\n", testAlpine, n)
		var log bytes.Buffer
		_, err := b.Build(t.Context(), testRequest(t, dockerAPI, moduleDir(t, df)), &log)
		return log.String(), err
	}
	out, err := build(150)
	require.NoError(t, err, out)
	assert.Contains(t, out, "STARTED=150")
	out, err = build(400)
	require.Error(t, err)
	assert.Contains(t, out, "can't fork", out)
	assert.NotContains(t, out, "STARTED=400")
}

// BuildKit inside dockerd fetched ADD sources from the host's network namespace, past the
// firewall. The module builder fetches from its own namespace on the build network: a listener on the host's loopback
// is out of reach for ADD and RUN alike.
func TestIntegrationBuilderFetchesDoNotComeFromTheHost(t *testing.T) {
	n := randHex(4)
	port := hostListener(t, n)
	b := sharedBuilder(t)

	add := "FROM " + testAlpine + "\nADD http://127.0.0.1:" + port + "/ /host.txt\nRUN cat /host.txt\nUSER 65532\n"
	ps := CheckDockerfile([]byte(add))
	require.Len(t, ps, 1)
	assert.Equal(t, "build.add", ps[0].Code, "refused statically, before any fetch")
	out, err := raw(t, b, testRequest(t, dockerAPI, moduleDir(t, add)), false)
	require.Error(t, err, "with the static check out of the way, the fetch fails")
	assert.Contains(t, out, "connection refused", out)
	assert.NotContains(t, out, "t4f1-host-"+n)

	run := "FROM " + testAlpine + "\nRUN wget -qO- -T 3 http://127.0.0.1:" + port + "/ || echo RUN-BLOCKED-" + n + "\nUSER 65532\n"
	var log bytes.Buffer
	_, err = b.Build(t.Context(), testRequest(t, dockerAPI, moduleDir(t, run)), &log)
	require.NoError(t, err, log.String())
	assert.Contains(t, log.String(), "RUN-BLOCKED-"+n)
	assert.NotContains(t, log.String(), "t4f1-host-"+n)
}

// hostListener serves "t4f1-host-<n>" on the loopback of Docker's host (on a Mac, the VM's) and returns its port,
// once the host's own network namespace reaches it.
func hostListener(t *testing.T, n string) string {
	t.Helper()
	for range 5 {
		p, err := rand.Int(rand.Reader, big.NewInt(9000))
		require.NoError(t, err)
		port := fmt.Sprint(30000 + p.Int64())
		name := "fh-t4f1-host-" + n + "-" + port
		body := "t4f1-host-" + n
		out, err := dockerCLI("run", "-d", "--name", name, "--label", testLabel+"="+n, "--network", "host", testAlpine, "sh", "-c",
			fmt.Sprintf("printf 'HTTP/1.0 200 OK\\r\\nContent-Length: %d\\r\\n\\r\\n%s' > /r; nc -lk -s 127.0.0.1 -p %s -e cat /r",
				len(body), body, port))
		require.NoError(t, err, out)
		t.Cleanup(func() { _, _ = dockerCLI("rm", "-f", "-v", name) })
		for range 10 {
			out, err = dockerCLI("run", "--rm", "--label", testLabel+"="+n, "--network", "host", testAlpine,
				"wget", "-qO-", "-T", "2", "http://127.0.0.1:"+port+"/")
			if err == nil && strings.Contains(out, body) {
				return port
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	t.Fatal("no listener on the host's loopback")
	return ""
}

// A module's build never meets what another build left in a cache mount: the mounts are emptied before and after
// every build, and, prunes aside, their ids are namespaced per module and commit.
func TestIntegrationCacheMountContentsAreIsolated(t *testing.T) {
	b := sharedBuilder(t)
	n := randHex(4)
	plant := moduleDir(t, "FROM "+testAlpine+"\nRUN --mount=type=cache,id=t4f1-shared-"+n+",target=/c sh -c "+
		"'echo planted-"+n+" > /c/x; echo PLANTED-"+n+"'\nUSER 65532\n")
	read := moduleDir(t, "FROM "+testAlpine+"\nRUN --mount=type=cache,id=t4f1-shared-"+n+",target=/c sh -c "+
		"'echo READ-"+n+"=$(cat /c/x 2>/dev/null || echo none)'\nUSER 65532\n")

	var log bytes.Buffer
	_, err := b.Build(t.Context(), testRequest(t, dockerAPI, plant), &log)
	require.NoError(t, err, log.String())
	require.Contains(t, log.String(), "PLANTED-"+n)
	out, err := dockerCLI("buildx", "du", "--builder", b.name, "--filter", "type=exec.cachemount", "--verbose")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "ID:", "no cache mount outlives a build")
	log.Reset()
	_, err = b.Build(t.Context(), testRequest(t, dockerAPI, read), &log)
	require.NoError(t, err, log.String())
	assert.Contains(t, log.String(), "READ-"+n+"=none")

	// Without the prunes and with the layer cache (each step's text is new, so it runs), the namespace keeps them
	// apart: the same module at the same commit shares its mount, another module does not. (With --no-cache a cache
	// mount starts empty even in its own namespace.)
	readAs := func(req Request, k string) string {
		req.Context = moduleDir(t, "FROM "+testAlpine+"\nRUN --mount=type=cache,id=t4f1-shared-"+n+",target=/c sh -c "+
			"'echo "+k+" >/dev/null; echo READ-"+n+"=$(cat /c/x 2>/dev/null || echo none)'\nUSER 65532\n")
		out, err := raw(t, b, req, false)
		require.NoError(t, err, out)
		return out
	}
	a := testRequest(t, dockerAPI, moduleDir(t, "FROM "+testAlpine+"\nRUN --mount=type=cache,id=t4f1-shared-"+n+
		",target=/c sh -c 'echo planted-"+n+" > /c/x; echo PLANTED-"+n+"-raw'\nUSER 65532\n"))
	out, err = raw(t, b, a, false)
	require.NoError(t, err, out)
	require.Contains(t, out, "PLANTED-"+n+"-raw")
	assert.Contains(t, readAs(a, "same"), "READ-"+n+"=planted-"+n, "the control: one namespace, one mount")
	assert.Contains(t, readAs(testRequest(t, dockerAPI, read), "other"), "READ-"+n+"=none", "another module's namespace")
	require.NoError(t, b.pruneCacheMounts(t.Context()))
}

// A step's cache key leaves out its cache mount, id and content alike (measured with BuildKit v0.35.1). A build can
// fill a mount in one stage while another stage runs a victim's exact step over it; the cached result of that step is
// then the attacker's, for every module, whatever its cache mount namespace. A Dockerfile with a cache mount is
// therefore built without the layer cache: the victim's step runs again, over an empty mount.
func TestIntegrationPoisonedStepsAreNotReused(t *testing.T) {
	b := sharedBuilder(t)
	n := randHex(4)
	step := "RUN --mount=type=cache,id=t4f1-lc-" + n + ",target=/c sh -c 'for i in $(seq 30); do [ -f /c/x ] && break; " +
		"sleep 0.1; done; echo VICTIM-READ-" + n + "=$(cat /c/x 2>/dev/null || echo none) | tee /out'\n"
	victim := "FROM " + testAlpine + "\n" + step + "USER 65532\n"
	attacker := "FROM " + testAlpine + " AS poison\nRUN --mount=type=cache,id=t4f1-lc-" + n + ",target=/c sh -c " +
		"'echo poisoned-" + n + " > /c/x'\nFROM " + testAlpine + "\n" + step + "COPY --from=poison /etc/os-release /tmp/dep\nUSER 65532\n"

	var log bytes.Buffer
	_, err := b.Build(t.Context(), testRequest(t, dockerAPI, moduleDir(t, attacker)), &log)
	require.NoError(t, err, log.String())
	require.Contains(t, log.String(), "VICTIM-READ-"+n+"=poisoned-"+n, "the attacker ran the victim's step over its mount")

	// The control: another module, built with the layer cache, gets the attacker's result.
	control := testRequest(t, dockerAPI, moduleDir(t, victim))
	out, err := raw(t, b, control, false)
	require.NoError(t, err, out)
	assert.Contains(t, out, "CACHED", "the step came from the layer cache")
	assert.Equal(t, "VICTIM-READ-"+n+"=poisoned-"+n, fileOf(t, control, "/out"), "the poisoned result")

	// Build: the victim's step runs again.
	victimReq := testRequest(t, dockerAPI, moduleDir(t, victim))
	log.Reset()
	_, err = b.Build(t.Context(), victimReq, &log)
	require.NoError(t, err, log.String())
	assert.Contains(t, log.String(), "VICTIM-READ-"+n+"=none", "the victim's step ran again, over an empty mount")
	assert.Equal(t, "VICTIM-READ-"+n+"=none", fileOf(t, victimReq, "/out"))
}
