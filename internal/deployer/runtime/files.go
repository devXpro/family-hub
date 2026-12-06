package runtime

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"

	"github.com/devXpro/family-hub/pkg/contract"
)

// Files of a module under the stack folder.
//
//nolint:gosec // G101: directory names, not credentials
const (
	dirModules   = "data/modules"          // <id>/data is the module's /data, <id>/db its database's files
	dirSecrets   = "data/deployer/secrets" // <id>/ is the module's /run/secrets
	dirDBSecrets = "data/deployer/dbauth"  // <id>/ holds the database's own passwords and init script
	dirSandbox   = "data/deployer/sandbox" // <run>/ holds the files of one sandbox run
	fileJWKS     = "data/hub/keys/identity.jwks"
)

// Paths inside module containers.
const (
	mountHub     = "/run/hub" // a directory: the copy of the hub's keys, or the sandbox signer's
	mountJWKS    = "/run/hub/identity.jwks"
	mountSecrets = "/run/secrets"
	mountData    = "/data"
	mountTmp     = "/tmp"
	tmpfsTmp     = "rw,noexec,nosuid,size=256m"
)

var (
	reID         = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	reProcess    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,20}$`)
	reSecretName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	reUser       = regexp.MustCompile(`^([0-9]+)(?::([0-9]+))?$`)
)

// user is an image's numeric user.
type user struct {
	UID, GID int
	Spec     string // as the image says it: "65532" or "65532:65532"
}

// parseUser accepts only a numeric, non-zero uid with an optional numeric gid. Without a gid the
// files are given the uid's number as their group; their mode lets only the owner in anyway.
func parseUser(s string) (user, error) {
	m := reUser.FindStringSubmatch(s)
	if m == nil {
		return user{}, fmt.Errorf("the image's user %q is not a numeric uid", s)
	}
	uid, err := strconv.Atoi(m[1])
	if err != nil || uid <= 0 || uid > 1<<31-2 {
		return user{}, fmt.Errorf("the image's user %q must be a numeric non-zero uid", s)
	}
	gid := uid
	if m[2] != "" {
		if gid, err = strconv.Atoi(m[2]); err != nil || gid < 0 || gid > 1<<31-2 {
			return user{}, fmt.Errorf("the image's group in %q is not valid", s)
		}
	}
	return user{UID: uid, GID: gid, Spec: s}, nil
}

// rel joins parts under a stack-relative directory.
func rel(dir string, parts ...string) string {
	return filepath.Join(append([]string{dir}, parts...)...)
}

// local is a stack path as this process sees it.
func (h *Host) local(relPath string) string { return filepath.Join(h.cfg.StackDir, relPath) }

// asRoot tells whether the deployer may give files away; tests pretend it may.
var asRoot = func() bool { return os.Geteuid() == 0 }

// chown gives path to u. Only root can, so a deployer that is not root leaves ownership alone: that happens only on
// a Mac (development), where Docker Desktop maps every bind-mounted file to the container's user anyway. On Linux
// Host.prepare refuses a deployer that is not root.
func chown(path string, u user) error {
	if !asRoot() {
		return nil
	}
	return os.Lchown(path, u.UID, u.GID)
}

// ownedBy tells whether path belongs to u.
func ownedBy(path string, u user) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == u.UID && int(st.Gid) == u.GID
}

// rootUser owns what no container may rename: data/modules/<id>.
var rootUser = user{UID: 0, GID: 0, Spec: "0:0"}

// ensureDir makes dir with mode 0700 for u. A symlink, or anything else that is not a directory, is refused, so a
// path the runtime hands to Docker never leads out of the stack folder.
func ensureDir(dir string, u user) error { return makeDir(dir, u, 0o700) }

// makeDir is ensureDir with another mode.
func makeDir(dir string, u user, mode os.FileMode) error {
	fi, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	case err != nil:
		return err
	case !fi.IsDir():
		return fmt.Errorf("%s is not a directory", dir)
	}
	if err := os.Chmod(dir, mode); err != nil {
		return err
	}
	return chown(dir, u)
}

// chownTree gives everything under dir to u. It runs only when a new version of a module runs as another user
// than the last one. The tree is the module's own, and the old version may still run during a swap, so every step
// goes through an os.Root: a directory swapped for a symlink halfway through can never lead outside dir.
func chownTree(dir string, u user) error {
	if !asRoot() || ownedBy(dir, u) {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return fs.WalkDir(root.FS(), ".", func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return root.Lchown(p, u.UID, u.GID)
	})
}

// isEmptyDir tells whether dir is missing or holds nothing.
func isEmptyDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err != nil || len(entries) == 0
}

// writeSecret replaces dir/name with value: mode 0400, owned by u, renamed into place so a running container
// never reads half of it.
func writeSecret(dir, name string, value []byte, u user) error {
	if !reSecretName.MatchString(name) {
		return fmt.Errorf("bad secret name %q", name)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(value); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o400); err != nil {
		return err
	}
	if err := chown(tmp.Name(), u); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

// readSecret reads dir/name; a missing file is (nil, nil).
func readSecret(dir, name string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a file of the deployer's own secrets directory, name checked by the caller
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// newKEK returns a fresh key-encryption key as the module reads it: 32 random bytes in base64.
func newKEK() []byte {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return []byte(base64.StdEncoding.EncodeToString(k))
}

// newPassword returns 32 random bytes in URL-safe base64: safe in a URL, a JavaScript string and an SQL literal.
func newPassword() string {
	p := make([]byte, 32)
	_, _ = rand.Read(p)
	return base64.RawURLEncoding.EncodeToString(p)
}

// moduleFiles lays out what a module's containers mount, for the user u of its image:
//   - data/modules/<id>, root's and 0755, so that no process of the image's uid on the host can swap the data or
//     database folder in it for a symlink before Docker mounts it;
//   - with storage.volume, data/modules/<id>/data, 0700 and u's (all of /data is given to u again when the image's
//     user changed);
//   - data/deployer/secrets/<id>, 0700 and u's, with every file 0400 and u's;
//   - HUB_KEK, made once. It is never replaced: a missing key next to existing data is an error, since a new
//     one would silently make the data unreadable;
//   - with storage.database, the database's credentials (databaseFiles).
//
// It also copies the hub's identity.jwks for the module's /run/hub (moduleJWKS).
func (h *Host) moduleFiles(m contract.Manifest, id string, u user) error {
	moduleDir := h.local(rel(dirModules, id))
	if err := makeDir(moduleDir, rootUser, 0o755); err != nil {
		return err
	}
	if m.Storage.Volume {
		data := filepath.Join(moduleDir, "data")
		if err := ensureDir(data, u); err != nil {
			return err
		}
		if err := chownTree(data, u); err != nil {
			return fmt.Errorf("give /data to the image's user: %w", err)
		}
	}
	secrets := h.local(rel(dirSecrets, id))
	if err := ensureDir(secrets, u); err != nil {
		return err
	}
	entries, err := os.ReadDir(secrets)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Type().IsRegular() {
			if err := chown(filepath.Join(secrets, e.Name()), u); err != nil {
				return err
			}
		}
	}
	kek, err := readSecret(secrets, contract.SecretKEK)
	if err != nil {
		return err
	}
	if kek == nil {
		if !isEmptyDir(filepath.Join(moduleDir, "data")) || !isEmptyDir(filepath.Join(moduleDir, "db")) {
			return fmt.Errorf("%s is missing while %s holds data: restore it, or remove the module with its data",
				rel(dirSecrets, id, contract.SecretKEK), rel(dirModules, id))
		}
		if err := writeSecret(secrets, contract.SecretKEK, newKEK(), u); err != nil {
			return err
		}
	}
	if m.Storage.Database != "" {
		if err := h.databaseFiles(m.Storage.Database, id, u); err != nil {
			return err
		}
	}
	return h.moduleJWKS()
}

// wipe deletes the module's data, secrets and database credentials.
func (h *Host) wipe(id string) error {
	var errs []error
	for _, dir := range []string{rel(dirModules, id), rel(dirSecrets, id), rel(dirDBSecrets, id)} {
		errs = append(errs, os.RemoveAll(h.local(dir)))
	}
	return errors.Join(errs...)
}
