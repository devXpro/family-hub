//go:build integration

package runtime

// The harness of the runtime's integration tests on a local Docker (on a Mac, Docker Desktop's Linux VM). The tests
// run the runtime in this process, outside any container, so containers stand in for the rest of the stack:
//   - a "deployer" container with the stack folder at /stack and an HTTP CONNECT relay published on 127.0.0.1:
//     the runtime locates it as its own container, joins it to networks, and dials through it;
//   - a "hub" container on a "core" network with a stand-in of the hub's Mongo;
//   - privileged host-network helpers that remove the firewall and set up stand-ins on the VM.
// Everything a test creates carries testLabel or the stack's id and is removed afterwards.
//
// On Linux the tests run as root, as the deployer does in the stack: the containers see the stack folder's real
// owners and modes there, and only root can give the files the runtime mounts to the images' users. A test binary
// started by another user (a CI runner) builds the probe and runs itself again through `sudo -n`.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	testLabel  = "family-hub.t42"
	testIssuer = "https://hub.t42.invalid"
	alpine     = "alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab"
	probeEnv   = "FH_T42_PROBE"  // the probe the user's run built, for the run as root
	tunnelEnv  = "FH_T42_TUNNEL" // the same for the tunnel daemon (cmd/fh-tunnel)
	// toolBaseEnv names a local image that has bash, iptables (and -legacy), iproute2 and wireguard-tools already (an
	// earlier run's home image): the tool and home images are then made on it without any package download, for a
	// machine on a metered line. The tool image gets the firewall script of this checkout all the same.
	toolBaseEnv = "FH_T42_TOOL_BASE"
)

var (
	dockerAPI *client.Client
	probeBin  string // the probe helper, built for the daemon's Linux
	tunnelBin string // the tunnel daemon, built for the daemon's Linux (tunnels_integration_test.go)
	fwImage   string // deploy/firewall's image
	toolImage string // fwImage plus iproute2, for the host-network helpers
	desktop   bool   // Docker Desktop: host.docker.internal is the Mac
	workDir   string
)

func TestMain(m *testing.M) {
	os.Exit(runMain(m))
}

func runMain(m *testing.M) (code int) {
	c, err := client.New(client.FromEnv)
	if err == nil {
		_, err = c.Ping(context.Background(), client.PingOptions{})
	}
	if err != nil {
		fmt.Println("docker is not running; skipping the runtime's integration tests:", err)
		return 0
	}
	dockerAPI = c
	info, err := c.Info(context.Background(), client.InfoOptions{})
	if err != nil {
		fmt.Println("docker info:", err)
		return 1
	}
	desktop = strings.Contains(info.Info.OperatingSystem, "Docker Desktop")
	arch := map[string]string{"aarch64": "arm64", "arm64": "arm64", "x86_64": "amd64", "amd64": "amd64"}[info.Info.Architecture]
	if arch == "" {
		fmt.Println("unknown daemon architecture", info.Info.Architecture)
		return 1
	}
	if goruntime.GOOS == "linux" && os.Geteuid() != 0 {
		return runAsRoot(arch)
	}
	if workDir, err = os.MkdirTemp("", "fh-t42-"); err != nil {
		fmt.Println(err)
		return 1
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	if os.Getenv(probeEnv) != "" {
		// The run as root keeps the docker CLI's files out of the user's home.
		_ = os.Setenv("HOME", workDir)
	}
	suffix := randHex(4)
	fwImage, toolImage = "fh-t42-firewall:"+suffix, "fh-t42-tool:"+suffix
	defer func() {
		if os.Getenv("FH_T42_KEEP") != "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _ = hostTool(ctx, "fh-firewall remove")
		// Nothing of the tests may stay in the VM: no rules, IPv4 or IPv6, no stand-in veth, and Docker's own jump
		// from FORWARD to DOCKER-USER, which a test takes away, is back.
		out, err := hostTool(ctx, leftoverScript)
		if err != nil || !strings.Contains(out, "rules 0 0\n") || strings.Contains(out, "VETH-LEFT") || strings.Contains(out, "RESTORED") {
			fmt.Printf("the VM keeps leftovers of the tests: %v %q\n", err, out)
			code = 1
		}
		removeLabeled(ctx, testLabel)
		// The tunnel tests' images (tunnelImages), when a test built them, go before the images they are built on.
		for _, img := range []string{tunImage, homeImage, toolImage, fwImage} {
			if img != "" {
				_, _ = dockerAPI.ImageRemove(ctx, img, client.ImageRemoveOptions{Force: true, PruneChildren: true})
			}
		}
	}()
	if err := setup(arch); err != nil {
		fmt.Println("setup:", err)
		return 1
	}
	return m.Run()
}

// leftoverScript counts the firewall's rules left in the host (the VM), IPv4 and IPv6, looks for the metadata
// stand-in's veth, and puts Docker's jump from FORWARD to DOCKER-USER back where a test left it out.
const leftoverScript = `n4=$(iptables-save -t filter 2>/dev/null | grep -c FAMILY-HUB || true)
n6=$(ip6tables-save -t filter 2>/dev/null | grep -c FAMILY-HUB || true)
echo "rules ${n4:-0} ${n6:-0}"
if ip link show fht42m0 >/dev/null 2>&1; then echo VETH-LEFT; fi
for t in iptables ip6tables; do
  if "$t" -S DOCKER-USER >/dev/null 2>&1 && ! "$t" -C FORWARD -j DOCKER-USER 2>/dev/null; then
    "$t" -I FORWARD 1 -j DOCKER-USER
    echo "RESTORED $t FORWARD -j DOCKER-USER"
  fi
done
true`

// runAsRoot runs this test binary again as root and returns its exit code. The probe is built first, as the user,
// so root never writes to the user's Go cache; the run as root gets a minimal environment and a home of its own.
func runAsRoot(arch string) int {
	dir, err := os.MkdirTemp("", "fh-t42-probe-")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	probe, tun := filepath.Join(dir, "probe"), filepath.Join(dir, "fh-tunnel")
	if err := buildProbe(probe, arch); err != nil {
		fmt.Println(err)
		return 1
	}
	if err := buildTunnel(tun, arch); err != nil {
		fmt.Println(err)
		return 1
	}
	if out, err := exec.Command("sudo", "-n", "true").CombinedOutput(); err != nil {
		fmt.Printf("on Linux the runtime's integration tests run as root, as the deployer does: run them with sudo (%v: %s)\n",
			err, bytes.TrimSpace(out))
		return 1
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Println(err)
		return 1
	}
	args := []string{"-n", "--", "env", "-i", "PATH=" + os.Getenv("PATH"), probeEnv + "=" + probe, tunnelEnv + "=" + tun}
	// GITHUB_ACTIONS: CI skips the tunnels' test (tunnels_integration_test.go).
	for _, k := range []string{"DOCKER_HOST", "FH_T42_KEEP", "GITHUB_ACTIONS", toolBaseEnv} {
		if v, ok := os.LookupEnv(k); ok {
			args = append(args, k+"="+v)
		}
	}
	cmd := exec.Command("sudo", append(append(args, self), os.Args[1:]...)...) //nolint:gosec // G204: this test binary, as root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return exit.ExitCode()
	case err != nil:
		fmt.Println("run the tests as root:", err)
		return 1
	}
	return 0
}

// buildProbe builds the probe helper for the daemon's Linux.
func buildProbe(out, arch string) error {
	build := exec.Command("go", "build", "-o", out, "./testdata/probe") //nolint:gosec // G204: a fixed test build
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	if msg, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("build the probe: %w\n%s", err, msg)
	}
	return nil
}

// buildTunnel builds the tunnel daemon (cmd/fh-tunnel) for the daemon's Linux.
func buildTunnel(out, arch string) error {
	build := exec.Command("go", "build", "-o", out, "../../../cmd/fh-tunnel") //nolint:gosec // G204: a fixed test build
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
	if msg, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("build the tunnel daemon: %w\n%s", err, msg)
	}
	return nil
}

func setup(arch string) error {
	if probeBin = os.Getenv(probeEnv); probeBin == "" {
		probeBin = filepath.Join(workDir, "probe")
		if err := buildProbe(probeBin, arch); err != nil {
			return err
		}
	}
	if tunnelBin = os.Getenv(tunnelEnv); tunnelBin == "" {
		tunnelBin = filepath.Join(workDir, "fh-tunnel")
		if err := buildTunnel(tunnelBin, arch); err != nil {
			return err
		}
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		return err
	}
	if out, err := dockerCLI("build", "-q", "-t", fwImage, filepath.Join(root, "deploy", "firewall")); err != nil {
		return fmt.Errorf("build the firewall image: %w\n%s", err, out)
	}
	toolCtx := filepath.Join(workDir, "tool")
	if err := os.MkdirAll(toolCtx, 0o750); err != nil {
		return err
	}
	df := "FROM " + fwImage + "\nRUN apk add --no-cache iproute2\n"
	if base := os.Getenv(toolBaseEnv); base != "" {
		script, err := os.ReadFile(filepath.Join(root, "deploy", "firewall", "fh-firewall.sh")) //nolint:gosec // G304: this checkout's
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(toolCtx, "fh-firewall.sh"), script, 0o755); err != nil { //nolint:gosec // G306: an executable
			return err
		}
		df = "FROM " + base + "\nCOPY fh-firewall.sh /usr/local/bin/fh-firewall\n"
	}
	if err := os.WriteFile(filepath.Join(toolCtx, "Dockerfile"), []byte(df), 0o600); err != nil { //nolint:gosec // G703: a fixed path in the run's own directory
		return err
	}
	if out, err := dockerCLI("build", "-q", "-t", toolImage, toolCtx); err != nil {
		return fmt.Errorf("build the tool image: %w\n%s", err, out)
	}
	return nil
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// dockerCLI runs the docker CLI; the tests use it for what the runtime never does itself (exec, builds of helpers).
func dockerCLI(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput() //nolint:gosec // G204: test helper
	return string(out), err
}

// hostTool runs a shell script in a one-shot privileged helper in the host's (the VM's) network namespace.
func hostTool(ctx context.Context, script string) (string, error) {
	name := "fh-t42-tool-" + randHex(4)
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "--name", name, "--label", testLabel+"=1", //nolint:gosec // G204: test helper
		"--network", "host", "--privileged", "--entrypoint", "bash", toolImage, "-c", script)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// removeLabeled removes every container that carries one of the labels (key or key=value), and only then their
// networks: a network still holding a container cannot be removed.
func removeLabeled(ctx context.Context, labels ...string) {
	for _, l := range labels {
		f := make(client.Filters).Add("label", l)
		if cs, err := dockerAPI.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f}); err == nil {
			for _, c := range cs.Items {
				_, _ = dockerAPI.ContainerRemove(ctx, c.ID, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
			}
		}
	}
	for _, l := range labels {
		f := make(client.Filters).Add("label", l)
		if ns, err := dockerAPI.NetworkList(ctx, client.NetworkListOptions{Filters: f}); err == nil {
			for _, n := range ns.Items {
				_, _ = dockerAPI.NetworkRemove(ctx, n.ID, client.NetworkRemoveOptions{})
			}
		}
	}
}

// leftovers fails the test when a container or network with one of the labels is still there.
func leftovers(t *testing.T, labels ...string) {
	t.Helper()
	ctx := context.Background()
	for _, l := range labels {
		f := make(client.Filters).Add("label", l)
		cs, err := dockerAPI.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f})
		if err == nil && len(cs.Items) > 0 {
			t.Errorf("%d container(s) with %s are left", len(cs.Items), l)
		}
		ns, err := dockerAPI.NetworkList(ctx, client.NetworkListOptions{Filters: f})
		if err == nil && len(ns.Items) > 0 {
			t.Errorf("%d network(s) with %s are left", len(ns.Items), l)
		}
	}
}

// env is one test's stack: a stack folder, the stand-ins and a Runtime over them.
type env struct {
	t     *testing.T
	stack string
	h     *Host
	rt    *Runtime
	logs  *observer.ObservedLogs // what the Host and the Runtime logged, info and above
	hub   string                 // the stand-in hub container
	dep   string                 // the stand-in deployer container
	core  string                 // the stand-in fh-core network
	mongo string                 // the stand-in of the hub's Mongo, on core
	tag   string                 // test resources are labeled testLabel=tag
}

func newEnv(t *testing.T) *env {
	t.Helper()
	tag := randHex(4)
	e := &env{t: t, tag: tag, stack: t.TempDir(),
		hub: "fh-t42-hub-" + tag, dep: "fh-t42-dep-" + tag, core: "fh-t42-core-" + tag, mongo: "fh-t42-mongo-" + tag}
	t.Cleanup(e.cleanup)
	keys := filepath.Join(e.stack, "data", "hub", "keys")
	require.NoError(t, os.MkdirAll(keys, 0o700))
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(keys, "identity.jwks"), contract.NewSigner(key).JWKS(), 0o644)) //nolint:gosec // G306: public keys, as the hub writes them

	label := testLabel + "=" + tag
	e.cli("network", "create", "--label", label, e.dep)
	e.cli("network", "create", "--label", label, e.core)
	e.cli("run", "-d", "--name", e.dep, "--label", label, "--network", e.dep, "-p", "127.0.0.1::1080",
		"-v", probeBin+":/probe:ro", "-v", e.stack+":/stack", alpine, "/probe", "proxy", ":1080")
	e.startHub()
	e.cli("run", "-d", "--name", e.mongo, "--label", label, "--network", e.core, "-v", probeBin+":/probe:ro",
		alpine, "/probe", "serve", ":27017")
	port := strings.TrimSpace(e.cli("port", e.dep, "1080/tcp"))
	_, port, ok := strings.Cut(strings.Split(port, "\n")[0], ":")
	require.True(t, ok, "the relay's port")
	relay := "127.0.0.1:" + port
	require.Eventually(t, func() bool {
		c, err := net.DialTimeout("tcp", relay, time.Second)
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	}, 20*time.Second, 100*time.Millisecond)

	core, logs := observer.New(zapcore.InfoLevel)
	log := zap.New(zapcore.NewTee(zaptest.NewLogger(t).Core(), core))
	h, err := NewHost(Config{
		StackDir: e.stack, StackMount: "/stack", Issuer: testIssuer, Hub: e.hub, Self: e.dep,
		// The supervisor's rounds and rechecks never come within a test, which calls supervise and
		// recheckFirewall itself; its hub watcher runs. Each test has a build network of its own.
		FirewallImage: fwImage, Dial: relayDial(relay), SuperviseEvery: time.Hour, FirewallEvery: time.Hour,
		BuildNetwork: "fh-t42b-" + tag,
	}, dockerAPI, log)
	require.NoError(t, err)
	e.h, e.rt, e.logs = h, New(h, log), logs
	return e
}

// startHub runs the stand-in hub on the core network, as compose would (again).
func (e *env) startHub() {
	e.t.Helper()
	e.cli("run", "-d", "--name", e.hub, "--label", testLabel+"="+e.tag, "--network", e.core, "-v", probeBin+":/probe:ro",
		alpine, "/probe", "serve", ":8080", "--version", "hub")
}

func (e *env) cli(args ...string) string {
	e.t.Helper()
	out, err := dockerCLI(args...)
	require.NoError(e.t, err, "docker %v: %s", args, out)
	return out
}

// exec runs a command in a container and returns its output and whether it exited 0.
func (e *env) exec(container string, args ...string) (string, bool) {
	e.t.Helper()
	out, err := dockerCLI(append([]string{"exec", container}, args...)...)
	return out, err == nil
}

func (e *env) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if e.rt != nil {
		e.rt.Close()
	}
	if os.Getenv("FH_T42_KEEP") != "" && e.t.Failed() {
		e.t.Logf("kept for a look: label %s=%s, stack %s", testLabel, e.tag, e.stack)
		return
	}
	labels := []string{testLabel + "=" + e.tag}
	if e.h != nil {
		if stack, err := e.h.store.Stack(false); err == nil && stack != "" {
			labels = append(labels, LabelStack+"="+stack)
		}
	}
	removeLabeled(ctx, labels...)
	leftovers(e.t, labels...)
	if out, err := hostTool(ctx, "fh-firewall remove"); err != nil {
		e.t.Logf("remove the firewall: %v: %s", err, out)
	}
}

// relayDial dials through the stand-in deployer's CONNECT relay.
func relayDial(relay string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, "tcp", relay)
		if err != nil {
			return nil, err
		}
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr); err != nil {
			_ = c.Close()
			return nil, err
		}
		br := bufio.NewReader(c)
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if err != nil {
			_ = c.Close()
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			_ = resp.Body.Close()
			_ = c.Close()
			return nil, fmt.Errorf("relay: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
		}
		// A 200 has no length: its "body" is the tunnel itself, so it is never read here.
		_ = resp.Body.Close()
		_ = c.SetDeadline(time.Time{})
		return &bufConn{Conn: c, r: br}, nil
	}
}

type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// probeSpec builds an image of the probe helper as module id at a fresh commit and returns its spec.
func (e *env) probeSpec(id string, cmd []string, edit func(*contract.Manifest)) jobs.Spec {
	e.t.Helper()
	dir := e.t.TempDir()
	bin, err := os.ReadFile(probeBin) //nolint:gosec // G304: the test's own build
	require.NoError(e.t, err)
	require.NoError(e.t, os.WriteFile(filepath.Join(dir, "probe"), bin, 0o755)) //nolint:gosec // G306: an executable
	quoted := make([]string, len(cmd))
	for i, c := range cmd {
		quoted[i] = strconv.Quote(c)
	}
	df := "FROM " + alpine + "\nCOPY probe /probe\nUSER 65532:65532\nEXPOSE 8080\nENTRYPOINT [\"/probe\"]\n" +
		"CMD [" + strings.Join(quoted, ", ") + "]\n"
	require.NoError(e.t, os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(df), 0o600))
	m := contract.Manifest{
		Contract: 1, ID: id, Name: "Probe", Version: "1",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "probe", Title: "Probe", Access: contract.AccessRead}},
	}
	if edit != nil {
		edit(&m)
	}
	return e.buildSpec(id, dir, m)
}

// buildSpec builds the module in dir with the tag and labels the deployer's build gives it. It uses Docker's own
// builder: these tests are about running modules, and the deployer's module builder, a BuildKit container on the
// build network (internal/deployer/build), has tests of its own; the deploy test below goes through it.
func (e *env) buildSpec(id, dir string, m contract.Manifest) jobs.Spec {
	e.t.Helper()
	commit := randHex(20)
	tag := build.Tag(id, commit)
	out, err := dockerCLI("build", "-q", "-t", tag, "--label", build.LabelModule+"="+id, "--label", build.LabelCommit+"="+commit,
		"--build-arg", "BUILDKIT_SYNTAX="+build.DefaultFrontend, dir)
	require.NoError(e.t, err, out)
	e.t.Cleanup(func() {
		_, _ = dockerAPI.ImageRemove(context.Background(), tag, client.ImageRemoveOptions{Force: true, PruneChildren: true})
	})
	return jobs.Spec{ID: id, Repo: "github.com/example/t42", Commit: commit, Image: tag, Manifest: m}
}

// moduleBuilder is the deployer's module builder (internal/deployer/build) with a container of this test's
// own on the test's build network. Its container, its state volume and buildx's record of it are removed when the
// test ends, before the build network.
func (e *env) moduleBuilder() *build.Builder {
	e.t.Helper()
	name := e.builderName()
	e.t.Cleanup(func() {
		_, _ = dockerCLI("buildx", "rm", "--force", name)
		_, _ = dockerAPI.ContainerRemove(context.Background(), name, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
		_, _ = dockerCLI("volume", "rm", "-f", name+"-state")
	})
	return build.New(build.Config{Builder: name, Network: e.h.cfg.BuildNetwork, Pool: e.h.cfg.SubnetPool}, dockerAPI)
}

// builderName is the test's module builder: its container's and buildx's name.
func (e *env) builderName() string { return "fh-t42-mod-" + e.tag }

// moduleID is a fresh module id, so concurrent runs never share container names.
func moduleID(prefix string) string { return prefix + "-" + randHex(3) }

// testLog is a jobs.Log that keeps what is written and what is redacted.
type testLog struct {
	bytes.Buffer
	redacted []string
}

func (l *testLog) Redact(values ...string) { l.redacted = append(l.redacted, values...) }

var _ jobs.Log = (*testLog)(nil)

// inspect returns a container's configuration.
func (e *env) inspect(name string) client.ContainerInspectResult {
	e.t.Helper()
	res, err := dockerAPI.ContainerInspect(e.t.Context(), name, client.ContainerInspectOptions{})
	require.NoError(e.t, err)
	return res
}

func (e *env) hubGet(url string) (string, bool) {
	e.t.Helper()
	return e.exec(e.hub, "wget", "-q", "-T", "5", "-O-", url)
}

// private asserts that rel, under the test's stack, and everything below it belong to u and let nobody else in:
// directories 0700, files 0400. Owners are checked where the runtime gives files away (as root); on a Mac its
// files stay the user's and Docker Desktop maps them.
func (e *env) private(rel string, u user) {
	e.t.Helper()
	require.NoError(e.t, filepath.WalkDir(filepath.Join(e.stack, rel), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		e.owned(p, u, map[bool]os.FileMode{true: 0o700, false: 0o400}[d.IsDir()])
		return nil
	}))
}

// owned asserts the mode of path and, as root, its owner u.
func (e *env) owned(path string, u user, mode os.FileMode) {
	e.t.Helper()
	fi, err := os.Lstat(path)
	require.NoError(e.t, err)
	name, _ := filepath.Rel(e.stack, path)
	assert.Equal(e.t, mode, fi.Mode()&(os.ModeType|os.ModePerm)&^os.ModeDir, "the mode of %s", name)
	if asRoot() {
		st := fi.Sys().(*syscall.Stat_t)
		assert.Equal(e.t, [2]int{u.UID, u.GID}, [2]int{int(st.Uid), int(st.Gid)}, "the owner of %s", name)
	}
}
