//go:build integration

package runtime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/sandbox"
	"github.com/devXpro/family-hub/pkg/contract"
)

// helloDir copies examples/hello to a fresh directory with the manifest's id replaced by id, so concurrent runs
// never share container names.
func helloDir(t *testing.T, id string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "examples", "hello"))
	require.NoError(t, err)
	dst := t.TempDir()
	require.NoError(t, copyTree(root, dst))
	manifest := filepath.Join(dst, contract.ManifestFile)
	data, err := os.ReadFile(manifest) //nolint:gosec // G304: the copy made above
	require.NoError(t, err)
	data = []byte(strings.Replace(string(data), "\nid: hello\n", "\nid: "+id+"\n", 1))
	require.NoError(t, os.WriteFile(manifest, data, 0o600)) //nolint:gosec // G703: a file of the test's own temporary copy
	return dst
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		in, err := os.Open(p) //nolint:gosec // G304: the repo's own example
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // G304: inside the copy
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		return errors.Join(err, out.Close())
	})
}

func (e *env) helloSpec(id string, edit func(*contract.Manifest)) (dir string, spec jobs.Spec) {
	e.t.Helper()
	dir = helloDir(e.t, id)
	data, err := os.ReadFile(filepath.Join(dir, contract.ManifestFile)) //nolint:gosec // G304: the copy
	require.NoError(e.t, err)
	m, err := contract.Parse(data)
	require.NoError(e.t, err)
	if edit != nil {
		edit(&m)
	}
	return dir, e.buildSpec(id, dir, m)
}

// noLeftovers checks that no sandbox of this stack is left: no container, no network, no files.
func (e *env) noLeftovers() {
	e.t.Helper()
	f := make(client.Filters).Add("label", LabelStack+"="+e.h.stackID()).Add("label", LabelSandbox)
	cs, err := dockerAPI.ContainerList(context.Background(), client.ContainerListOptions{All: true, Filters: f})
	require.NoError(e.t, err)
	assert.Empty(e.t, cs.Items, "no sandbox container is left")
	ns, err := dockerAPI.NetworkList(context.Background(), client.NetworkListOptions{Filters: f})
	require.NoError(e.t, err)
	assert.Empty(e.t, ns.Items, "no sandbox network is left")
	assert.True(e.t, isEmptyDir(filepath.Join(e.stack, "data", "deployer", "sandbox")), "no sandbox files are left")
	e.t.Logf("joined: %v", e.h.joined)
	assert.Empty(e.t, e.h.joined, "the deployer left every network")
}

// The sandbox passes a module that keeps the contract, with only the conformance report in the log.
func TestIntegrationSandboxPasses(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	_, spec := e.helloSpec(moduleID("t42h"), func(m *contract.Manifest) {
		m.Storage.Volume = true
		m.Secrets = []string{"GREETING_SECRET"}
	})
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.SetSecrets(ctx, spec, map[string]string{"GREETING_SECRET": "stored-secret-value"}))
	log := &testLog{}
	require.NoError(t, e.rt.Sandbox(ctx, spec, log), log.String())
	assert.Contains(t, log.String(), "PASS health\n")
	assert.Contains(t, log.String(), "PASS refuse: replayed\n")
	assert.Contains(t, log.String(), " 0 failed\n")
	assert.Contains(t, log.redacted, "stored-secret-value", "the stored secrets are handed to the log's redaction")
	assert.NotContains(t, log.String(), `"level"`, "never the module's own output")
	e.noLeftovers()
}

// The sandbox refuses a module that breaks the contract, and one that dies; it leaves nothing behind.
func TestIntegrationSandboxRefuses(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	require.NoError(t, e.rt.Reconcile(ctx, nil))

	open := e.probeSpec(moduleID("t42o"), []string{"serve", ":8080"}, nil) // answers everyone: no identity check
	log := &testLog{}
	err := e.rt.Sandbox(ctx, open, log)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conformance failed")
	assert.Contains(t, log.String(), "FAIL refuse: unsigned status")
	e.noLeftovers()

	dies := e.probeSpec(moduleID("t42d"), []string{"serve", ":8080", "--exit-after", "1s", "--health", "503"}, nil)
	log = &testLog{}
	started := time.Now()
	err = e.rt.Sandbox(ctx, dies, log)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exited with code 3")
	assert.Less(t, time.Since(started), 30*time.Second, "noticed at once, not after 60 s")
	e.noLeftovers()

	// A module with a managed database gets one in the sandbox, on the internal network, as "db".
	withDB := e.probeSpec(moduleID("t42q"), []string{"serve", ":8080"}, func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true, Database: contract.DatabaseMongo}
	})
	iso, err := e.h.Isolate(ctx, withDB, sandboxFiles())
	require.NoError(t, err)
	inner := iso.(*isolated)
	db := e.inspect(sandboxDBName(inner.run)).Container
	assert.Contains(t, db.NetworkSettings.Networks[sandboxName(inner.run)].Aliases, "db")
	assert.Contains(t, db.HostConfig.Tmpfs, "/data/db", "its files live on a tmpfs")
	net, err := dockerAPI.NetworkInspect(ctx, sandboxName(inner.run), client.NetworkInspectOptions{})
	require.NoError(t, err)
	assert.True(t, net.Network.Internal, "the sandbox has no egress")
	main := e.inspect(sandboxName(inner.run)).Container
	assert.Contains(t, main.HostConfig.Tmpfs, "/data", "an empty temporary /data")
	assert.Contains(t, main.Config.Env, "HUB_ISSUER=https://sandbox.family-hub.invalid")
	assert.False(t, e.reach(sandboxName(inner.run), "1.1.1.1:443"), "no egress from the sandbox")
	require.NoError(t, iso.WaitHealthy(ctx))
	assert.Eventually(t, func() bool { // the database takes a few seconds to initialize
		got, _ := e.exec(sandboxName(inner.run), "wget", "-q", "-T", "20", "-O-", "http://127.0.0.1:8080/db")
		return got == "db ok"
	}, 60*time.Second, time.Second, "the sandbox's database works with its throwaway credentials")
	require.NoError(t, iso.Close(context.Background()))
	e.noLeftovers()
}

// sandboxFiles are what the sandbox hands a module: a throwaway signer's JWKS and KEK.
func sandboxFiles() sandbox.Files {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	return sandbox.Files{
		JWKS:    contract.NewSigner(key).JWKS(),
		Secrets: map[string][]byte{contract.SecretKEK: newKEK()},
	}
}
