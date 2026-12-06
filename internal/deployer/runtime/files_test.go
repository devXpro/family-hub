package runtime

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/pkg/contract"
)

// testJWKS is a key set as the hub publishes it, of a key made from seed.
func testJWKS(seed byte) []byte {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
	return contract.NewSigner(key).JWKS()
}

// filesHost is a Host over a temporary stack folder with the hub's identity.jwks in place.
func filesHost(t *testing.T) (*Host, string) {
	t.Helper()
	stack := t.TempDir()
	keys := filepath.Join(stack, "data", "hub", "keys")
	require.NoError(t, os.MkdirAll(keys, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(keys, "identity.jwks"), testJWKS(1), 0o644)) //nolint:gosec // G306: public keys
	h, err := NewHost(Config{StackDir: stack}, newFakeDocker(), zap.NewNop())
	require.NoError(t, err)
	return h, stack
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	require.NoError(t, err)
	return fi.Mode().Perm()
}

var nonroot = user{UID: 65532, GID: 65532, Spec: "65532:65532"}

func TestModuleFiles(t *testing.T) {
	h, stack := filesHost(t)
	m := contract.Manifest{Storage: contract.Storage{Volume: true}}
	require.NoError(t, h.moduleFiles(m, "notes", nonroot))
	for _, dir := range []string{"data/modules/notes/data", "data/deployer/secrets/notes"} {
		assert.Equal(t, os.FileMode(0o700), mode(t, filepath.Join(stack, dir)), dir)
	}
	assert.Equal(t, os.FileMode(0o755), mode(t, filepath.Join(stack, "data/modules/notes")),
		"root's, so that no process of the image's uid may swap data/ for a symlink")
	require.NoError(t, os.Chmod(filepath.Join(stack, "data/modules/notes"), 0o700)) //nolint:gosec // G302: the old mode of an earlier runtime
	require.NoError(t, h.moduleFiles(m, "notes", nonroot))
	assert.Equal(t, os.FileMode(0o755), mode(t, filepath.Join(stack, "data/modules/notes")), "an older folder is fixed")
	kekPath := filepath.Join(stack, "data/deployer/secrets/notes", contract.SecretKEK)
	assert.Equal(t, os.FileMode(0o400), mode(t, kekPath))
	kek, err := os.ReadFile(kekPath) //nolint:gosec // G304: the test's own stack
	require.NoError(t, err)
	assert.Len(t, kek, 44, "32 random bytes in base64")

	require.NoError(t, os.WriteFile(filepath.Join(stack, "data/modules/notes/data/notes.db"), []byte("encrypted"), 0o600))
	require.NoError(t, h.moduleFiles(m, "notes", nonroot))
	again, err := os.ReadFile(kekPath) //nolint:gosec // G304: as above
	require.NoError(t, err)
	assert.Equal(t, kek, again, "the KEK is made once")

	require.NoError(t, os.Remove(kekPath))
	err = h.moduleFiles(m, "notes", nonroot)
	require.Error(t, err, "a lost KEK next to data is never replaced silently")
	assert.Contains(t, err.Error(), "HUB_KEK is missing")
	_, err = os.Stat(kekPath)
	assert.True(t, os.IsNotExist(err))
}

func TestModuleFilesRefuseSymlinksAndMissingKeys(t *testing.T) {
	h, stack := filesHost(t)
	outside := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(stack, "data/modules"), 0o700))
	require.NoError(t, os.Symlink(outside, filepath.Join(stack, "data/modules/evil")))
	err := h.moduleFiles(contract.Manifest{}, "evil", nonroot)
	require.Error(t, err, "a symlinked module folder never leads out of the stack")

	require.NoError(t, os.Remove(filepath.Join(stack, "data/hub/keys/identity.jwks")))
	err = h.moduleFiles(contract.Manifest{}, "fine", nonroot)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "identity.jwks is missing")
}

func TestDatabaseFiles(t *testing.T) {
	h, stack := filesHost(t)
	m := contract.Manifest{Storage: contract.Storage{Database: contract.DatabaseMongo}}
	require.NoError(t, h.moduleFiles(m, "school", nonroot))
	urlPath := filepath.Join(stack, "data/deployer/secrets/school", contract.SecretDBURL)
	assert.Equal(t, os.FileMode(0o400), mode(t, urlPath))
	raw, err := os.ReadFile(urlPath) //nolint:gosec // G304: the test's own stack
	require.NoError(t, err)
	password, err := urlPassword(string(raw), dbKinds[contract.DatabaseMongo])
	require.NoError(t, err)
	auth := filepath.Join(stack, "data/deployer/dbauth/school")
	got, err := os.ReadFile(filepath.Join(auth, dbModuleFile)) //nolint:gosec // G304: as above
	require.NoError(t, err)
	assert.Equal(t, password, string(got), "the database's copy of the module's password")
	root, err := os.ReadFile(filepath.Join(auth, dbRootFile)) //nolint:gosec // G304: as above
	require.NoError(t, err)
	assert.NotEqual(t, password, string(root), "the administrator's password is another one")
	assert.NotContains(t, string(raw), string(root), "and never reaches the module")
	script, err := os.ReadFile(filepath.Join(auth, "initdb", "10-family-hub.sh")) //nolint:gosec // G304: as above
	require.NoError(t, err)
	assert.Contains(t, string(script), "readWriteAnyDatabase")
	assert.Contains(t, string(script), "dbAdminAnyDatabase")
	assert.NotContains(t, string(script), password, "the script reads the password, it does not hold it")
	assert.Equal(t, os.FileMode(0o700), mode(t, filepath.Join(stack, "data/modules/school/db")))

	require.NoError(t, h.moduleFiles(m, "school", nonroot))
	again, err := os.ReadFile(urlPath) //nolint:gosec // G304: as above
	require.NoError(t, err)
	assert.Equal(t, raw, again, "the credentials are made once")
	root2, err := os.ReadFile(filepath.Join(auth, dbRootFile)) //nolint:gosec // G304: as above
	require.NoError(t, err)
	assert.Equal(t, root, root2)

	// The database has files: a lost HUB_DB_URL is an error, never a new password.
	require.NoError(t, os.WriteFile(filepath.Join(stack, "data/modules/school/db/WiredTiger"), []byte("x"), 0o600))
	require.NoError(t, os.Remove(urlPath))
	require.Error(t, h.moduleFiles(m, "school", nonroot))

	// Another kind with an empty database folder starts over, and the old kind's init file goes.
	require.NoError(t, os.Remove(filepath.Join(stack, "data/modules/school/db/WiredTiger")))
	pg := contract.Manifest{Storage: contract.Storage{Database: contract.DatabasePostgres}}
	require.NoError(t, h.moduleFiles(pg, "school", nonroot))
	raw, err = os.ReadFile(urlPath) //nolint:gosec // G304: as above
	require.NoError(t, err)
	_, err = urlPassword(string(raw), dbKinds[contract.DatabasePostgres])
	require.NoError(t, err)
	entries, err := os.ReadDir(filepath.Join(auth, "initdb"))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "10-family-hub.sql", entries[0].Name())
}

// chownTree gives the module's whole tree to the new user, and never anything outside it: a symlink is changed
// itself, never what it points at. A user who is not root may still give files to one of their own groups, which
// is what the test does.
func TestChownTree(t *testing.T) {
	groups, err := os.Getgroups()
	require.NoError(t, err)
	other := -1
	for _, g := range groups {
		if g != os.Getgid() {
			other = g
		}
	}
	if other < 0 {
		t.Skip("the user has no second group to hand files to")
	}
	old := asRoot
	asRoot = func() bool { return true }
	t.Cleanup(func() { asRoot = old })

	dir, outside := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "host-file")
	require.NoError(t, os.WriteFile(secret, []byte("x"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "a", "b"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a", "b", "f"), []byte("x"), 0o600))
	require.NoError(t, os.Symlink(secret, filepath.Join(dir, "a", "link")))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "escape")))

	u := user{UID: os.Getuid(), GID: other}
	require.NoError(t, chownTree(dir, u))
	for _, p := range []string{".", "a", "a/b", "a/b/f", "a/link", "escape"} {
		assert.True(t, ownedBy(filepath.Join(dir, p), u), "%s belongs to the new user", p)
	}
	assert.False(t, ownedBy(secret, u), "the target of a symlink stays untouched")
	assert.False(t, ownedBy(outside, u), "a symlinked directory is never walked into")

	require.NoError(t, chownTree(dir, u), "a tree that already belongs to the user is left alone")
}

func TestWriteSecretAndWipe(t *testing.T) {
	h, stack := filesHost(t)
	dir := filepath.Join(stack, "data/deployer/secrets/x")
	require.NoError(t, ensureDir(dir, nonroot))
	require.NoError(t, writeSecret(dir, "API_KEY", []byte("one"), nonroot))
	require.NoError(t, writeSecret(dir, "API_KEY", []byte("two"), nonroot))
	got, err := readSecret(dir, "API_KEY")
	require.NoError(t, err)
	assert.Equal(t, "two", string(got))
	assert.Equal(t, os.FileMode(0o400), mode(t, filepath.Join(dir, "API_KEY")))
	missing, err := readSecret(dir, "UNSET")
	require.NoError(t, err)
	assert.Nil(t, missing, "an unset secret is absent")
	for _, bad := range []string{"../x", "lower", "A/B", ""} {
		assert.Error(t, writeSecret(dir, bad, []byte("v"), nonroot), bad)
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temporary files are left")

	require.NoError(t, os.MkdirAll(filepath.Join(stack, "data/modules/x/data"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(stack, "data/deployer/dbauth/x"), 0o700))
	require.NoError(t, h.wipe("x"))
	for _, d := range []string{"data/modules/x", "data/deployer/secrets/x", "data/deployer/dbauth/x"} {
		_, err := os.Stat(filepath.Join(stack, d))
		assert.True(t, os.IsNotExist(err), d)
	}
}
