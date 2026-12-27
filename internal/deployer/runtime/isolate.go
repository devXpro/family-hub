package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/sandbox"
	"github.com/devXpro/family-hub/pkg/contract"
)

var _ sandbox.Host = (*Host)(nil)

// StoredSecrets returns the stored values of m's declared secrets; unset ones are missing.
func (h *Host) StoredSecrets(m jobs.Spec) (map[string][]byte, error) {
	dir := h.local(rel(dirSecrets, m.ID))
	out := map[string][]byte{}
	for _, name := range m.Manifest.Secrets {
		if !reSecretName.MatchString(name) || name == contract.SecretKEK || name == contract.SecretDBURL {
			continue
		}
		v, err := readSecret(dir, name)
		if err != nil {
			return nil, err
		}
		if v != nil {
			out[name] = v
		}
	}
	return out, nil
}

// isolated is one sandbox run: fh-sbx-<run> is both its internal network and the module's main container.
type isolated struct {
	h      *Host
	m      jobs.Spec
	run    string
	dir    string // data/deployer/sandbox/<run>, as this process sees it
	redact []string
	leave  func()
}

// Isolate runs m's main container under the module profile on a new internal network of the pool, without egress:
// the given JWKS and secrets, a fresh tmpfs /data, and its managed database with throwaway credentials and its
// files on a tmpfs, started first and waited for until it accepts connections. Processes do not run: the suite checks
// the main process. The deployer joins the network.
func (h *Host) Isolate(ctx context.Context, m jobs.Spec, f sandbox.Files) (sandbox.Isolated, error) {
	if err := validSpec(m); err != nil {
		return nil, err
	}
	if err := h.prepare(ctx); err != nil {
		return nil, err
	}
	u, volumes, err := h.moduleImage(ctx, m)
	if err != nil {
		return nil, err
	}
	run := strings.ToLower(rand.Text()[:10])
	iso := &isolated{h: h, m: m, run: run, dir: h.local(rel(dirSandbox, run))}
	ok := false
	defer func() {
		if !ok {
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer cancel()
			_ = iso.Close(cctx)
		}
	}()
	if err := iso.files(f, u); err != nil {
		return nil, err
	}
	name := sandboxName(run)
	if err := h.ensureNetwork(ctx, netSpec{name: name, module: m.ID, role: roleNetSandbox, internal: true, sandbox: run}); err != nil {
		return nil, err
	}
	if kindName := m.Manifest.Storage.Database; kindName != "" {
		kind := dbKinds[kindName]
		if err := h.pull(ctx, kind.image); err != nil {
			return nil, err
		}
		box := dbBox{kind: kind, spec: m, stack: h.stackID(), sandbox: run, name: sandboxDBName(run), network: name,
			auth: h.hostPath(rel(dirSandbox, run, "db"))}
		if err := h.run(ctx, box.create()); err != nil {
			return nil, err
		}
		if err := h.waitDatabase(ctx, name, sandboxDBName(run), kind); err != nil {
			return nil, err
		}
	}
	box := moduleBox{
		spec: m, user: u, volumes: volumes, issuer: sandbox.Issuer, stack: h.stackID(), sandbox: run, name: name,
		networks: []string{name}, dataTmpfs: true,
		hub:     h.hostPath(rel(dirSandbox, run, "hub")),
		secrets: h.hostPath(rel(dirSandbox, run, "secrets")),
	}
	opts, err := box.create()
	if err != nil {
		return nil, err
	}
	if err := h.run(ctx, opts); err != nil {
		return nil, err
	}
	if iso.leave, err = h.join(ctx, name); err != nil {
		return nil, err
	}
	ok = true
	return iso, nil
}

// files writes the sandbox's files: the JWKS, the secrets for the image's user u and, with a database, its
// throwaway credentials.
func (iso *isolated) files(f sandbox.Files, u user) error {
	root := user{UID: 0, GID: 0}
	if err := ensureDir(iso.dir, root); err != nil {
		return err
	}
	hub := filepath.Join(iso.dir, "hub")
	if err := os.MkdirAll(hub, 0o755); err != nil { //nolint:gosec // G301: holds only the sandbox signer's public key
		return err
	}
	if err := writeDBFile(hub, nameJWKS, f.JWKS, root, 0o444); err != nil {
		return err
	}
	secrets := filepath.Join(iso.dir, "secrets")
	if err := ensureDir(secrets, u); err != nil {
		return err
	}
	for name, v := range f.Secrets {
		if err := writeSecret(secrets, name, v, u); err != nil {
			return err
		}
	}
	if kindName := iso.m.Manifest.Storage.Database; kindName != "" {
		kind, ok := dbKinds[kindName]
		if !ok {
			return fmt.Errorf("unknown database %q", kindName)
		}
		password := newPassword()
		url := kind.url(password)
		iso.redact = append(iso.redact, password, url)
		if err := writeSecret(secrets, contract.SecretDBURL, []byte(url), u); err != nil {
			return err
		}
		if err := writeDBAuth(filepath.Join(iso.dir, "db"), kind, password); err != nil {
			return err
		}
	}
	return nil
}

func (iso *isolated) BaseURL() string {
	return "http://" + sandboxName(iso.run) + ":" + strconv.Itoa(iso.m.Manifest.HTTP.Port)
}

func (iso *isolated) Client() *http.Client { return iso.h.http }

func (iso *isolated) Redact() []string { return iso.redact }

func (iso *isolated) WaitHealthy(ctx context.Context) error {
	name := sandboxName(iso.run)
	return iso.h.waitHealthy(ctx, name, name, iso.m.Manifest)
}

// Close removes the sandbox's containers, network and files.
func (iso *isolated) Close(ctx context.Context) error {
	if iso.leave != nil {
		iso.leave()
		iso.leave = nil
	}
	name := sandboxName(iso.run)
	errs := []error{
		iso.h.removeContainer(ctx, name),
		iso.h.removeContainer(ctx, sandboxDBName(iso.run)),
		iso.h.removeNetwork(ctx, name),
		os.RemoveAll(iso.dir),
	}
	return errors.Join(errs...)
}

// cleanSandboxFiles removes the files of sandbox runs a crash left behind.
func (h *Host) cleanSandboxFiles() error {
	dir := h.local(dirSandbox)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // no sandbox ran yet
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, os.RemoveAll(filepath.Join(dir, e.Name())))
	}
	return errors.Join(errs...)
}
