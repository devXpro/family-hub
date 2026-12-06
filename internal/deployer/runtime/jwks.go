package runtime

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/moby/moby/api/types/container"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/pkg/contract"
)

// The hub's public keys reach the modules through a copy the deployer keeps. data/hub belongs to the hub's
// uid, and Docker resolves a bind mount's source on the host at every container start, so no module mount points
// into it. The deployer reads keys/identity.jwks through an os.Root of data/hub and takes it only as a regular file
// of at most maxJWKS bytes that holds an Ed25519 key set. Its copy lives in data/deployer/jwks, root's: the
// directory is mounted read-only at /run/hub, so the file stays /run/hub/identity.jwks inside the containers, and a
// new copy renamed into the directory reaches running containers too.
const (
	dirHub      = "data/hub"           // the hub's folder; the deployer only reads in it
	hubJWKS     = "keys/identity.jwks" // under dirHub
	dirJWKS     = "data/deployer/jwks" // the deployer's copy, mounted at /run/hub
	nameJWKS    = "identity.jwks"
	maxJWKS     = 64 << 10
	jwksDirMode = 0o755 // module users read it: it holds public keys only
)

// copyJWKS brings the deployer's copy up to date with the hub's identity.jwks. An equal copy is left alone; a new
// one is written beside it and renamed into place, so a module never reads half of it.
func (h *Host) copyJWKS() error {
	data, err := readHubJWKS(h.local(dirHub))
	if err != nil {
		return err
	}
	h.jwksMu.Lock()
	defer h.jwksMu.Unlock()
	dir := h.local(dirJWKS)
	if err := makeDir(dir, rootUser, jwksDirMode); err != nil {
		return err
	}
	if cur, err := os.ReadFile(filepath.Join(dir, nameJWKS)); err == nil && bytes.Equal(cur, data) { //nolint:gosec // G304: the deployer's own copy
		return nil
	}
	return writeDBFile(dir, nameJWKS, data, rootUser, 0o444)
}

// readHubJWKS reads keys/identity.jwks under hubDir without leaving it: a regular file, never a link or anything
// else, at most maxJWKS bytes, that parses as a key set with an Ed25519 key.
func readHubJWKS(hubDir string) ([]byte, error) {
	root, err := os.OpenRoot(hubDir)
	if err != nil {
		return nil, jwksError(err)
	}
	defer func() { _ = root.Close() }()
	fi, err := root.Lstat(hubJWKS)
	if err != nil {
		return nil, jwksError(err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", fileJWKS)
	}
	f, err := root.OpenFile(hubJWKS, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, jwksError(err)
	}
	defer func() { _ = f.Close() }()
	if opened, err := f.Stat(); err != nil || !os.SameFile(fi, opened) {
		return nil, fmt.Errorf("%s was replaced while it was read", fileJWKS)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxJWKS+1))
	if err != nil {
		return nil, jwksError(err)
	}
	if len(data) > maxJWKS {
		return nil, fmt.Errorf("%s is larger than %d KiB", fileJWKS, maxJWKS>>10)
	}
	if _, err := contract.ParseJWKS(data); err != nil {
		return nil, fmt.Errorf("%s: %w", fileJWKS, err)
	}
	return data, nil
}

func jwksError(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s is missing: the hub has not published its keys yet", fileJWKS)
	}
	return fmt.Errorf("read %s: %w", fileJWKS, err)
}

// moduleJWKS makes sure a module about to start gets the hub's keys: a fresh copy, or the last good one when the
// hub's file cannot be taken right now (the hub may be writing it). Without any copy the module cannot start.
func (h *Host) moduleJWKS() error {
	err := h.copyJWKS()
	if err == nil {
		return nil
	}
	if _, serr := os.Lstat(h.local(rel(dirJWKS, nameJWKS))); serr != nil {
		return err
	}
	h.log.Warn("copy the hub's identity.jwks; the module gets the last copy", zap.Error(err))
	return nil
}

// refreshJWKS copies the hub's keys again; the supervisor calls it every round, so a rotation reaches the running
// modules without a restart. A failure keeps the last copy and is logged when it starts and when it ends.
func (h *Host) refreshJWKS() {
	err := h.copyJWKS()
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	h.jwksMu.Lock()
	defer h.jwksMu.Unlock()
	if msg == h.jwksErr {
		return
	}
	h.jwksErr = msg
	if err != nil {
		h.log.Error("copy the hub's identity.jwks for the modules; they keep the last copy", zap.Error(err))
		return
	}
	h.log.Info("the hub's identity.jwks is copied for the modules again")
}

// mountsHubDir tells whether c mounts a directory at /run/hub, as every module container made by a current deployer does;
// one made before mounts the hub's own file there and is made again.
func mountsHubDir(c container.Summary) bool {
	for _, mp := range c.Mounts {
		if mp.Destination == mountHub {
			return true
		}
	}
	return false
}
