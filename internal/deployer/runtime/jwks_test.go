package runtime

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/pkg/contract"
)

// A module gets a copy of the hub's identity.jwks in a directory of the deployer's, which it mounts at
// /run/hub; a changed key set replaces the copy whole, an equal one leaves it alone.
func TestJWKSCopy(t *testing.T) {
	h, stack := filesHost(t)
	require.NoError(t, h.moduleFiles(contract.Manifest{}, "notes", nonroot))
	dir := filepath.Join(stack, dirJWKS)
	copyPath := filepath.Join(dir, nameJWKS)
	assert.Equal(t, os.FileMode(0o755), mode(t, dir))
	assert.Equal(t, os.FileMode(0o444), mode(t, copyPath))
	got, err := os.ReadFile(copyPath) //nolint:gosec // G304: the test's own stack
	require.NoError(t, err)
	assert.Equal(t, testJWKS(1), got)

	before, err := os.Stat(copyPath)
	require.NoError(t, err)
	require.NoError(t, h.copyJWKS())
	again, err := os.Stat(copyPath)
	require.NoError(t, err)
	assert.True(t, os.SameFile(before, again), "an equal key set leaves the copy alone")

	hubFile := filepath.Join(stack, fileJWKS)
	require.NoError(t, os.WriteFile(hubFile, testJWKS(2), 0o644)) //nolint:gosec // G306: public keys
	require.NoError(t, h.copyJWKS())
	got, err = os.ReadFile(copyPath) //nolint:gosec // G304: as above
	require.NoError(t, err)
	assert.Equal(t, testJWKS(2), got, "a rotation reaches the copy")
	after, err := os.Stat(copyPath)
	require.NoError(t, err)
	assert.False(t, os.SameFile(before, after), "renamed into place: a reader sees one set or the other")
}

// Only a regular file inside data/hub that holds a key set is copied. Anything else is refused, and the last copy
// stays as it was; a module that is about to start then gets that copy, or nothing at all without one.
func TestJWKSCopyRefusesWhatIsNoKeySet(t *testing.T) {
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "identity.jwks"), testJWKS(3), 0o600))
	tests := []struct {
		name  string
		setup func(t *testing.T, keys string)
		want  string
	}{
		{"a link out of the stack", func(t *testing.T, keys string) {
			require.NoError(t, os.Symlink(filepath.Join(outside, "identity.jwks"), filepath.Join(keys, "identity.jwks")))
		}, "not a regular file"},
		{"a link to a key set inside data/hub", func(t *testing.T, keys string) {
			require.NoError(t, os.WriteFile(filepath.Join(keys, "other.jwks"), testJWKS(3), 0o600))
			require.NoError(t, os.Symlink("other.jwks", filepath.Join(keys, "identity.jwks")))
		}, "not a regular file"},
		{"a keys folder that links out", func(t *testing.T, keys string) {
			require.NoError(t, os.Remove(keys))
			require.NoError(t, os.Symlink(outside, keys))
		}, "read data/hub/keys/identity.jwks"},
		{"a named pipe", func(t *testing.T, keys string) {
			require.NoError(t, syscall.Mkfifo(filepath.Join(keys, "identity.jwks"), 0o600))
		}, "not a regular file"},
		{"a directory", func(t *testing.T, keys string) {
			require.NoError(t, os.Mkdir(filepath.Join(keys, "identity.jwks"), 0o700))
		}, "not a regular file"},
		{"too large", func(t *testing.T, keys string) {
			big := append(testJWKS(3), bytes.Repeat([]byte(" "), maxJWKS)...)
			require.NoError(t, os.WriteFile(filepath.Join(keys, "identity.jwks"), big, 0o600))
		}, "larger than 64 KiB"},
		{"not JSON", func(t *testing.T, keys string) {
			require.NoError(t, os.WriteFile(filepath.Join(keys, "identity.jwks"), []byte("root:x:0:0::/root:/bin/sh\n"), 0o600))
		}, "jwks:"},
		{"no key", func(t *testing.T, keys string) {
			require.NoError(t, os.WriteFile(filepath.Join(keys, "identity.jwks"), []byte(`{"keys":[]}`), 0o600))
		}, "no Ed25519 signing key"},
		{"missing", func(*testing.T, string) {}, "identity.jwks is missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, stack := filesHost(t)
			require.NoError(t, h.copyJWKS())
			keys := filepath.Join(stack, "data", "hub", "keys")
			require.NoError(t, os.Remove(filepath.Join(keys, "identity.jwks")))
			tt.setup(t, keys)

			err := h.copyJWKS()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			got, rerr := os.ReadFile(filepath.Join(stack, dirJWKS, nameJWKS)) //nolint:gosec // G304: the test's own stack
			require.NoError(t, rerr)
			assert.Equal(t, testJWKS(1), got, "the last copy stays")
			require.NoError(t, h.moduleFiles(contract.Manifest{}, "notes", nonroot), "a module starts with the last copy")

			require.NoError(t, os.Remove(filepath.Join(stack, dirJWKS, nameJWKS)))
			err = h.moduleFiles(contract.Manifest{}, "notes", nonroot)
			require.Error(t, err, "without any copy a module does not start")
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

// A module container made by an older deployer mounts the hub's own file; a start makes it again with the directory,
// while one that mounts the directory already is left alone.
func TestStartRemakesContainersOfTheOldMountLayout(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	s := u.module("notes", "a", nil)
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	require.NoError(t, u.rt.Start(ctx, s))
	main := u.d.byName(MainName("notes"))
	assert.Contains(t, main.host.Mounts, bind("/srv/stack/data/deployer/jwks", "/run/hub", true))
	require.NoError(t, u.rt.Start(ctx, s))
	assert.Equal(t, main.id, u.d.byName(MainName("notes")).id, "the new layout is kept")

	u.d.mu.Lock()
	main.host.Mounts[0] = bind("/srv/stack/data/hub/keys/identity.jwks", "/run/hub/identity.jwks", true)
	u.d.mu.Unlock()
	require.NoError(t, u.rt.Start(ctx, s))
	remade := u.d.byName(MainName("notes"))
	assert.NotEqual(t, main.id, remade.id, "the old layout is made again")
	assert.Contains(t, remade.host.Mounts, bind("/srv/stack/data/deployer/jwks", "/run/hub", true))
	assert.True(t, remade.running)
}

// The supervisor copies the hub's keys again every round, so a rotation needs no restart; a broken hub file is
// logged once, and so is its repair.
func TestSupervisorRefreshesTheJWKSCopy(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	s := u.module("notes", "a", nil)
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	require.NoError(t, u.rt.Start(ctx, s))
	main := u.d.byName(MainName("notes")).id
	hubFile := filepath.Join(u.stack, fileJWKS)
	copyPath := filepath.Join(u.stack, dirJWKS, nameJWKS)

	require.NoError(t, os.WriteFile(hubFile, testJWKS(2), 0o644)) //nolint:gosec // G306: public keys
	u.rt.supervise(ctx)
	got, err := os.ReadFile(copyPath) //nolint:gosec // G304: the test's own stack
	require.NoError(t, err)
	assert.Equal(t, testJWKS(2), got)
	assert.Equal(t, main, u.d.byName(MainName("notes")).id, "no restart")

	require.NoError(t, os.WriteFile(hubFile, []byte(`{"keys":`), 0o644)) //nolint:gosec // G306: half written
	u.rt.supervise(ctx)
	u.rt.supervise(ctx)
	got, err = os.ReadFile(copyPath) //nolint:gosec // G304: as above
	require.NoError(t, err)
	assert.Equal(t, testJWKS(2), got, "the modules keep the last copy")
	require.NoError(t, os.WriteFile(hubFile, testJWKS(3), 0o644)) //nolint:gosec // G306: public keys
	u.rt.supervise(ctx)
	got, err = os.ReadFile(copyPath) //nolint:gosec // G304: as above
	require.NoError(t, err)
	assert.Equal(t, testJWKS(3), got)

	var copies []string
	for _, msg := range append(u.logged(zapcore.ErrorLevel), u.logged(zapcore.InfoLevel)...) {
		if strings.Contains(msg, "identity.jwks") {
			copies = append(copies, msg)
		}
	}
	assert.Equal(t, []string{"copy the hub's identity.jwks for the modules; they keep the last copy",
		"the hub's identity.jwks is copied for the modules again"}, copies)
}

// No mount of a module container has its source in the hub's folder, which the hub's uid owns.
func TestModuleMountsNothingOfTheHub(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	s := u.module("notes", "a", func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true}
		m.Processes = map[string]contract.Process{"worker": {Command: []string{"worker"}}}
	})
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	require.NoError(t, u.rt.Start(ctx, s))
	for _, name := range []string{MainName("notes"), ProcessName("notes", "worker")} {
		c := u.d.byName(name)
		require.NotNil(t, c, name)
		require.NotEmpty(t, c.host.Mounts)
		for _, m := range c.host.Mounts {
			assert.NotContains(t, m.Source, "/data/hub/", "%s mounts %s", name, m.Target)
		}
		assert.Contains(t, c.cfg.Env, "HUB_JWKS_FILE=/run/hub/identity.jwks", "the path inside stays")
	}
}
