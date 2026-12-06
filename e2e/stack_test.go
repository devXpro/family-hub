//go:build integration

package e2e

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStack installs the real stack with deploy/install.sh into a temporary folder, brings up the hub and its Mongo
// with docker compose, and asks the running hub for its status and a setup link over the admin socket. It proves the
// Mongo replica set, its users and keyfile, the hub image and the mounts. It is slow (image builds) and uses the
// stack's fixed container and network names, so it runs only with FH_E2E_STACK=1, and never next to a real stack on
// the same Docker host. It needs no root on Docker Desktop (--no-chown); on Linux run it as root without --no-chown.
func TestStack(t *testing.T) {
	if os.Getenv("FH_E2E_STACK") != "1" {
		t.Skip("set FH_E2E_STACK=1 to run the whole-stack test")
	}
	base, err := os.MkdirTemp("/tmp", "fh-e2e-stack-")
	require.NoError(t, err)
	dir := filepath.Join(base, "stack")
	compose := func(ctx context.Context, args ...string) (string, error) {
		all := []string{"compose", "--project-directory", dir, "-f", filepath.Join(dir, "compose.yml")}
		if dockerDesktop {
			all = append(all, "-f", filepath.Join(dir, "desktop.yml"))
		}
		all = append(all, args...)
		out, err := exec.CommandContext(ctx, "docker", all...).CombinedOutput() //nolint:gosec // test helper
		return string(out), err
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if t.Failed() {
			out, _ := compose(ctx, "logs", "--no-color", "--tail", "80", "hub", "mongo")
			t.Logf("stack logs:\n%s", out)
		}
		out, err := compose(ctx, "down", "--remove-orphans", "--timeout", "20")
		assert.NoError(t, err, out)
		_ = os.RemoveAll(base)
	})

	args := []string{"--dir", dir, "--src", repoRoot(), "--public-url", "https://hub.example.com", "--no-up"}
	if os.Geteuid() != 0 {
		args = append(args, "--no-chown")
	}
	out, err := exec.CommandContext(t.Context(), filepath.Join(repoRoot(), "deploy", "install.sh"), args...).CombinedOutput() //nolint:gosec // test helper
	require.NoError(t, err, "%s", out)
	if dockerDesktop {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "desktop.yml"), []byte(desktopOverride), 0o600))
	}
	assert.Contains(t, string(out), "hub admin setup-link")

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
	defer cancel()
	out2, err := compose(ctx, "up", "-d", "--wait", "--wait-timeout", "300", "mongo")
	require.NoError(t, err, out2)
	out2, err = compose(ctx, "up", "-d", "--build", "hub")
	require.NoError(t, err, out2)

	// The hub is ready once its admin socket answers and the database check passes.
	var status string
	ready, cancelReady := context.WithTimeout(ctx, 3*time.Minute)
	defer cancelReady()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		status, err = compose(ready, "exec", "-T", "hub", "hub", "admin", "status")
		if err == nil && strings.Contains(status, "database") && strings.Contains(status, " ok") {
			break
		}
		select {
		case <-ready.Done():
			t.Fatalf("the hub never reported a healthy database:\n%s", status)
		case <-tick.C:
		}
	}
	assert.Contains(t, status, "https://hub.example.com")
	assert.Contains(t, status, "none yet")
	assert.Contains(t, status, "unreachable", "no deployer in this test")

	link, err := compose(ctx, "exec", "-T", "hub", "hub", "admin", "setup-link")
	require.NoError(t, err, link)
	assert.Contains(t, link, "https://hub.example.com/setup#t=")

	// The keys are on disk where the deployer and the modules expect them.
	for _, f := range []string{"identity.key", "deploy.key", "deploy.pub", "identity.jwks"} {
		assert.FileExists(t, filepath.Join(dir, "data", "hub", "keys", f))
	}
	if !dockerDesktop {
		assert.FileExists(t, filepath.Join(dir, "data", "hub", "admin.sock"))
	}
}

// TestInstallClone runs deploy/install.sh down the clone path a real install takes, from a local bare copy of this
// repo, and checks the modes it leaves. src/ must be readable by the containers that mount files from it (Mongo runs
// its init script as uid 999), while .env stays the owner's alone. The script sets umask 077 itself, so a root-only
// src/ fails this whatever the caller's umask. It starts no containers.
func TestInstallClone(t *testing.T) {
	base := t.TempDir()
	bare := filepath.Join(base, "family-hub.git")
	out, err := exec.CommandContext(t.Context(), "git", "clone", "--bare", "--quiet", repoRoot(), bare).CombinedOutput() //nolint:gosec // test helper
	require.NoError(t, err, "%s", out)
	// install.sh clones --ref main here (its default is the latest release tag, TestInstallCloneLatestRelease). A CI
	// run of another branch has no main to clone, so main is set to the commit under test.
	out, err = exec.CommandContext(t.Context(), "git", "--git-dir", bare, "update-ref", "refs/heads/main", "HEAD").CombinedOutput() //nolint:gosec // test helper
	require.NoError(t, err, "%s", out)

	dir := filepath.Join(base, "stack")
	args := []string{"--dir", dir, "--repo", "file://" + bare, "--ref", "main", "--public-url", "https://hub.example.com", "--no-up"}
	if os.Geteuid() != 0 {
		args = append(args, "--no-chown")
	}
	out, err = exec.CommandContext(t.Context(), filepath.Join(repoRoot(), "deploy", "install.sh"), args...).CombinedOutput() //nolint:gosec // test helper
	require.NoError(t, err, "%s", out)
	require.Contains(t, string(out), "cloning file://", "install.sh took the clone path")

	for _, f := range []string{"src", "src/deploy", "src/deploy/mongo", "src/deploy/mongo/init-hub-user.js",
		"src/deploy/mongo/rs-health.js"} {
		fi, err := os.Stat(filepath.Join(dir, f))
		require.NoError(t, err)
		want := os.FileMode(0o004)
		if fi.IsDir() {
			want = 0o005
		}
		assert.Equal(t, want, fi.Mode().Perm()&want, "%s is %v: others must be able to read it", f, fi.Mode().Perm())
	}
	fi, err := os.Stat(filepath.Join(dir, ".env"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm(), ".env stays the owner's")
}

// TestInstallCloneLatestRelease: without --ref install.sh clones the newest release tag vX.Y.Z, compared as numbers
// (v900.10.0 after v900.9.0), never a tag that is not one (v901.0.0-rc.1), and stops on a repo without one. The tags
// name commits made here on top of the one under test, above any real release of the repo.
func TestInstallCloneLatestRelease(t *testing.T) {
	base := t.TempDir()
	bare := filepath.Join(base, "family-hub.git")
	git := func(args ...string) string {
		out, err := exec.CommandContext(t.Context(), "git", append([]string{"--git-dir", bare}, args...)...).CombinedOutput() //nolint:gosec // test helper
		require.NoError(t, err, "git %v: %s", args, out)
		return strings.TrimSpace(string(out))
	}
	out, err := exec.CommandContext(t.Context(), "git", "clone", "--bare", "--quiet", repoRoot(), bare).CombinedOutput() //nolint:gosec // test helper
	require.NoError(t, err, "%s", out)
	commit := func(parent string) string {
		return git("-c", "user.name=Alice", "-c", "user.email=alice@example.com", "commit-tree", "HEAD^{tree}", "-p", parent,
			"-m", "release")
	}
	c1 := commit("HEAD")
	c2 := commit(c1)
	git("tag", "v900.9.0", c1)
	git("tag", "v900.10.0", c2)
	git("tag", "v901.0.0-rc.1", "HEAD")

	install := func(dir string) (string, error) {
		args := []string{"--dir", dir, "--repo", "file://" + bare, "--public-url", "https://hub.example.com", "--no-up"}
		if os.Geteuid() != 0 {
			args = append(args, "--no-chown")
		}
		out, err := exec.CommandContext(t.Context(), filepath.Join(repoRoot(), "deploy", "install.sh"), args...).CombinedOutput() //nolint:gosec // test helper
		return string(out), err
	}
	dir := filepath.Join(base, "stack")
	out2, err := install(dir)
	require.NoError(t, err, out2)
	assert.Contains(t, out2, "(v900.10.0) into src/")
	head, err := exec.CommandContext(t.Context(), "git", "-C", filepath.Join(dir, "src"), "rev-parse", "HEAD").Output() //nolint:gosec // test helper
	require.NoError(t, err)
	assert.Equal(t, c2, strings.TrimSpace(string(head)))

	for _, tag := range strings.Fields(git("tag", "-l")) {
		git("tag", "-d", tag)
	}
	out2, err = install(filepath.Join(base, "none"))
	require.Error(t, err, out2)
	assert.Contains(t, out2, "has no release tag vX.Y.Z: pass --ref")
}

// TestInstallRefusesLinks runs deploy/install.sh again over a stack where a symlink sits in place of a file it keeps
// in a container's folder: the hub's mongo.uri, Mongo's keyfile. The run must stop and leave the link's target as it
// was, whether that exists or not. It starts no containers.
func TestInstallRefusesLinks(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "stack")
	install := func() (string, error) {
		args := []string{"--dir", dir, "--src", repoRoot(), "--public-url", "https://hub.example.com", "--no-up"}
		if os.Geteuid() != 0 {
			args = append(args, "--no-chown")
		}
		out, err := exec.CommandContext(t.Context(), filepath.Join(repoRoot(), "deploy", "install.sh"), args...).CombinedOutput() //nolint:gosec // test helper
		return string(out), err
	}
	out, err := install()
	require.NoError(t, err, out)

	for _, f := range []string{"data/hub/mongo.uri", "data/mongo-key/keyfile"} {
		path := filepath.Join(dir, f)
		kept, err := os.ReadFile(path) //nolint:gosec // test helper
		require.NoError(t, err)

		target := filepath.Join(base, "target")
		require.NoError(t, os.WriteFile(target, []byte("not the stack's\n"), 0o400))
		require.NoError(t, os.Remove(path))
		require.NoError(t, os.Symlink(target, path))
		out, err := install()
		require.Error(t, err, "%s: a link to a file", f)
		assert.Contains(t, out, "is a symlink", f)
		fi, err := os.Stat(target)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o400), fi.Mode().Perm(), "%s: the target's mode", f)
		got, err := os.ReadFile(target) //nolint:gosec // test helper
		require.NoError(t, err)
		assert.Equal(t, "not the stack's\n", string(got), "%s: the target's content", f)
		require.NoError(t, os.Remove(target))

		out, err = install()
		require.Error(t, err, "%s: a dangling link", f)
		assert.Contains(t, out, "is a symlink", f)
		assert.NoFileExists(t, target, "%s: the dangling link's target", f)

		require.NoError(t, os.Remove(path))
		require.NoError(t, os.WriteFile(path, kept, 0o600)) //nolint:gosec // test helper
	}
	out, err = install()
	require.NoError(t, err, "the files back in place: %s", out)
}

// TestInstallNeedsDocker28: install.sh stops before it writes anything when the Docker engine is older than 28.0.2 or
// does not answer. A stand-in docker first on PATH prints the engine version under test.
func TestInstallNeedsDocker28(t *testing.T) {
	for _, tc := range []struct {
		version string // empty: the engine does not answer
		says    string // empty: the install goes on
	}{
		{"27.5.1", "Docker 27.5.1 is too old: Family Hub needs Docker 28.0.2 or later"},
		{"28.0.1", "Docker 28.0.1 is too old"},
		{"", "cannot reach the Docker daemon"},
		{"28.0.2", ""},
		{"29.1.0", ""},
	} {
		t.Run(cmp.Or(tc.version, "no engine"), func(t *testing.T) {
			base := t.TempDir()
			bin := filepath.Join(base, "bin")
			require.NoError(t, os.Mkdir(bin, 0o700))
			answer := "echo " + tc.version
			if tc.version == "" {
				answer = "exit 1"
			}
			shim := "#!/bin/sh\nif [ \"$1\" = version ]; then " + answer + "; fi\nexit 0\n"
			require.NoError(t, os.WriteFile(filepath.Join(bin, "docker"), []byte(shim), 0o700)) //nolint:gosec // test helper

			dir := filepath.Join(base, "stack")
			args := []string{"--dir", dir, "--src", repoRoot(), "--public-url", "https://hub.example.com", "--no-up"}
			if os.Geteuid() != 0 {
				args = append(args, "--no-chown")
			}
			cmd := exec.CommandContext(t.Context(), filepath.Join(repoRoot(), "deploy", "install.sh"), args...) //nolint:gosec // test helper
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if tc.says == "" {
				require.NoError(t, err, "%s", out)
				return
			}
			require.Error(t, err, "%s", out)
			assert.Contains(t, string(out), tc.says)
			assert.NoDirExists(t, dir, "it stops before it writes anything")
		})
	}
}

// TestMongoHealthCheckArgs: the Mongo health check signs in from rs-health.js with the root password from the
// container's environment, so no password is on a command line. It reads compose's own view of the file.
func TestMongoHealthCheckArgs(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "docker", "compose", "-f", filepath.Join(repoRoot(), "deploy", "compose.yml"), //nolint:gosec // test helper
		"config", "--format", "json")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "FH_PUBLIC_URL=https://hub.example.com", "FH_MONGO_ROOT_PASSWORD=root-example",
		"FH_MONGO_HUB_PASSWORD=hub-example")
	out, err := cmd.Output()
	require.NoError(t, err)
	var cfg struct {
		Services map[string]struct {
			Healthcheck struct {
				Test []string `json:"test"`
			} `json:"healthcheck"`
		} `json:"services"`
	}
	require.NoError(t, json.Unmarshal(out, &cfg))
	test := cfg.Services["mongo"].Healthcheck.Test
	require.NotEmpty(t, test)
	for _, arg := range test {
		assert.NotContains(t, arg, "root-example")
		assert.NotContains(t, arg, "PASSWORD", "no password, not even a variable that a shell expands")
		assert.NotRegexp(t, `(^|\s)(-p|--password)(\s|=|$)`, arg)
	}
	js, err := os.ReadFile(filepath.Join(repoRoot(), "deploy", "mongo", "rs-health.js"))
	require.NoError(t, err)
	assert.Contains(t, string(js), "process.env.MONGO_INITDB_ROOT_PASSWORD")
}

// TestEnvExampleStartsNothing: a .env copied from deploy/.env.example does not start. compose refuses the
// example's empty Mongo passwords, each of them on its own (an older compose names only the first it misses), and
// only those: with real ones the example's other settings validate.
func TestEnvExampleStartsNothing(t *testing.T) {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "FH_") {
			env = append(env, kv)
		}
	}
	compose := func(extra ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "docker", "compose", "-f", filepath.Join(repoRoot(), "deploy", "compose.yml"), //nolint:gosec // test helper
			"--env-file", filepath.Join(repoRoot(), "deploy", ".env.example"), "config", "--quiet")
		cmd.Dir = t.TempDir()
		cmd.Env = append(slices.Clone(env), extra...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := compose()
	require.Error(t, err, "the example's passwords: %s", out)
	assert.Regexp(t, `FH_MONGO_(ROOT|HUB)_PASSWORD`, out)
	out, err = compose("FH_MONGO_ROOT_PASSWORD=root-example")
	require.Error(t, err, "the example's hub password: %s", out)
	assert.Contains(t, out, "FH_MONGO_HUB_PASSWORD")
	out, err = compose("FH_MONGO_HUB_PASSWORD=hub-example")
	require.Error(t, err, "the example's root password: %s", out)
	assert.Contains(t, out, "FH_MONGO_ROOT_PASSWORD")
	out, err = compose("FH_MONGO_ROOT_PASSWORD=root-example", "FH_MONGO_HUB_PASSWORD=hub-example")
	require.NoError(t, err, "with real passwords: %s", out)
}

// dockerDesktop: Docker on macOS cannot chmod a unix socket on a host bind mount (virtiofs), so the test stack keeps
// the admin socket on the hub's tmpfs there. On a Linux server it lives in data/hub as the plan says.
var dockerDesktop = runtime.GOOS == "darwin"

const desktopOverride = `services:
  hub:
    environment:
      FH_ADMIN_SOCKET: /tmp/admin.sock
`
