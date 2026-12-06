// Package sandbox checks a new version of a module before it replaces the running one. The
// module runs with the runtime profile on an internal network without egress, with an empty temporary /data, a
// throwaway KEK and, when it declares one, a throwaway managed database. A sandbox signer (contract.NewSigner)
// signs the identity tokens, and its JWKS is the module's identity.jwks. pkg/conformance runs against it. Only
// the conformance report goes to the job's log, never the module's own output.
//
// The module gets the stored values of its declared secrets, so it starts as it will after the swap. A secret
// that has no value is absent, here as in the runtime. A first deploy's secrets are written only at the swap,
// after the sandbox, so a module must start without its secrets.
package sandbox

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/conformance"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Issuer is the $HUB_ISSUER of a module in the sandbox, and the issuer of the sandbox signer's tokens.
const Issuer = "https://sandbox.family-hub.invalid"

// closeTimeout bounds removing a sandbox, even when the job was canceled.
const closeTimeout = 2 * time.Minute

// Files are what the module under test mounts besides its tmpfs /data.
type Files struct {
	JWKS    []byte            // its /run/hub/identity.jwks: the sandbox signer's key
	Secrets map[string][]byte // its /run/secrets, HUB_KEK included; the host adds HUB_DB_URL for its database
}

// Isolated is a module running in a sandbox.
type Isolated interface {
	// BaseURL is where the module's main process answers, e.g. http://fh-sbx-abc:8080.
	BaseURL() string
	// Client reaches BaseURL.
	Client() *http.Client
	// WaitHealthy waits up to 60 s for the health check; it fails early when the container stops.
	WaitHealthy(ctx context.Context) error
	// Redact lists the values the host made, such as the database's password, which no log may show.
	Redact() []string
	// Close removes the containers, the network and the files.
	Close(ctx context.Context) error
}

// Host runs a module in isolation; *runtime.Host is one.
type Host interface {
	// StoredSecrets returns the stored values of the module's declared secrets; unset ones are missing.
	StoredSecrets(m jobs.Spec) (map[string][]byte, error)
	// Isolate runs m's main container (and its database) with the runtime profile on a new internal network with
	// no egress, with f as its files and a fresh tmpfs /data, and joins the deployer to that network.
	Isolate(ctx context.Context, m jobs.Spec, f Files) (Isolated, error)
}

// Sandbox runs sandboxes.
type Sandbox struct {
	host Host
	log  *zap.Logger
}

// New returns a Sandbox over host.
func New(host Host, log *zap.Logger) *Sandbox {
	if log == nil {
		log = zap.NewNop()
	}
	return &Sandbox{host: host, log: log}
}

// Run checks m in a sandbox and removes the sandbox again. It writes the conformance report to log and returns an
// error when the module does not get healthy or a check fails.
func (s *Sandbox) Run(ctx context.Context, m jobs.Spec, log jobs.Log) error {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	signer := contract.NewSigner(key)
	stored, err := s.host.StoredSecrets(m)
	if err != nil {
		return fmt.Errorf("read the module's secrets: %w", err)
	}
	kek := make([]byte, 32)
	if _, err := rand.Read(kek); err != nil {
		return err
	}
	secrets := map[string][]byte{contract.SecretKEK: []byte(base64.StdEncoding.EncodeToString(kek))}
	for _, name := range slices.Sorted(maps.Keys(stored)) {
		if name != contract.SecretKEK && name != contract.SecretDBURL {
			secrets[name] = stored[name]
		}
	}
	values := make([]string, 0, len(secrets))
	for _, v := range secrets {
		values = append(values, string(v))
	}
	log.Redact(values...)

	iso, err := s.host.Isolate(ctx, m, Files{JWKS: signer.JWKS(), Secrets: secrets})
	if err != nil {
		return fmt.Errorf("start the sandbox: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		defer cancel()
		if err := iso.Close(cctx); err != nil {
			s.log.Warn("remove a sandbox", zap.String("module", m.ID), zap.Error(err))
		}
	}()
	log.Redact(iso.Redact()...)

	if err := iso.WaitHealthy(ctx); err != nil {
		_, _ = fmt.Fprintf(log, "sandbox: %v\n", err)
		return fmt.Errorf("sandbox: %w", err)
	}
	report := conformance.Run(ctx, conformance.Config{
		BaseURL: iso.BaseURL(), Manifest: m.Manifest, Signer: signer, Issuer: Issuer, Client: iso.Client(),
	})
	_, _ = io.WriteString(log, report.String())
	if !report.OK() {
		failed := 0
		for _, c := range report.Checks {
			if !c.OK {
				failed++
			}
		}
		return fmt.Errorf("conformance failed: %d of %d checks", failed, len(report.Checks))
	}
	return nil
}
