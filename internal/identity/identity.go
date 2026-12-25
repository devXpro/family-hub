// Package identity keeps the hub's Ed25519 keys and signs the identity JWTs that modules verify (docs/CONTRACT.md,
// §5.6).
//
// The keys directory (data/hub/keys of the stack) holds:
//   - identity.key, which signs X-Hub-Identity; its public half goes to the modules in identity.jwks (RFC 7517);
//   - deploy.key, which signs X-Hub-Deploy (internal/deployclient); its public half goes to the deployer in
//     deploy.pub (PKIX PEM).
//
// Both keys are generated on the first start: Ed25519, PKCS#8 PEM, mode 0600. A key file that exists but cannot be
// read as such stops the start; the hub never replaces a key on its own. The public files are rewritten in place,
// keeping their inode, because the deployer mounts each into containers as a single file, and a file replaced by a
// rename would leave a container reading the old inode.
package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// File names inside the keys directory.
const (
	IdentityKeyFile = "identity.key"
	DeployKeyFile   = "deploy.key"
	DeployPubFile   = "deploy.pub"
	JWKSFile        = "identity.jwks"
)

// Overlap is how long a rotated-out identity key stays in identity.jwks, so that tokens signed just before a rotation
// still verify.
const Overlap = 10 * time.Minute

// Config says where the keys live. The env name is shown without the hub's FH_ prefix.
type Config struct {
	// DataDir is the hub's data directory (data/hub of the stack). The keys live in its keys subdirectory.
	DataDir string `env:"DATA_DIR" envDefault:"/data"`
}

// LoadConfig reads Config from the FH_* environment. cmd/hub may build a Config from its own settings instead.
func LoadConfig() (Config, error) {
	var c Config
	if err := env.ParseWithOptions(&c, env.Options{Prefix: "FH_"}); err != nil {
		return Config{}, fmt.Errorf("identity: config: %w", err)
	}
	return c, nil
}

// KeysDir is the directory of the key files.
func (c Config) KeysDir() string { return filepath.Join(c.DataDir, "keys") }

// DeployKey is the key the hub signs its deployer requests with; internal/deployclient takes it.
type DeployKey struct {
	Private ed25519.PrivateKey
	KID     string // contract.KeyID of the public half, the key in deploy.pub
}

// Keys holds the identity and deploy keys. It implements core.Signer and is safe for concurrent use.
type Keys struct {
	dir    string
	log    *zap.Logger
	now    core.Clock
	deploy DeployKey

	cur atomic.Pointer[keySet] // read without a lock by Sign and JWKS

	mu     sync.Mutex // serializes Rotate, prune and Close
	timer  *time.Timer
	closed bool
}

var _ core.Signer = (*Keys)(nil)

// keySet is one immutable state of the identity keys.
type keySet struct {
	signer   ed25519.PrivateKey
	kid      string
	old      ed25519.PublicKey // the rotated-out key while it is still published; nil otherwise
	oldUntil time.Time
	jwks     []byte // the content of identity.jwks
}

// Open loads the keys from dir, generating the missing ones, and publishes identity.jwks and deploy.pub. now may be
// nil (time.Now).
//
// The JWKS lists the current identity key alone after a start, even right after a rotation: every identity token is
// sent by the process that signed it, so no token of the old key outlives a restart.
func Open(dir string, log *zap.Logger, now core.Clock) (*Keys, error) {
	if dir == "" {
		return nil, errors.New("identity: the keys directory is not set")
	}
	if log == nil {
		log = zap.NewNop()
	}
	if now == nil {
		now = time.Now
	}
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, fmt.Errorf("identity: %w", err)
	}
	idKey, idCreated, err := loadOrCreate(filepath.Join(dir, IdentityKeyFile), log)
	if err != nil {
		return nil, err
	}
	depKey, depCreated, err := loadOrCreate(filepath.Join(dir, DeployKeyFile), log)
	if err != nil {
		return nil, err
	}
	depPEM, err := publicPEM(publicOf(depKey))
	if err != nil {
		return nil, err
	}
	if err := writeInPlace(filepath.Join(dir, DeployPubFile), depPEM); err != nil {
		return nil, err
	}
	set := newKeySet(idKey, nil, time.Time{})
	if err := writeInPlace(filepath.Join(dir, JWKSFile), set.jwks); err != nil {
		return nil, err
	}
	k := &Keys{dir: dir, log: log, now: now, deploy: DeployKey{Private: depKey, KID: contract.KeyID(publicOf(depKey))}}
	k.cur.Store(set)
	log.Info("keys ready",
		zap.String("identity_kid", set.kid), zap.Bool("identity_created", idCreated),
		zap.String("deploy_kid", k.deploy.KID), zap.Bool("deploy_created", depCreated))
	return k, nil
}

// Sign implements core.Signer: c as a compact JWS signed with the current identity key, with the header
// {"alg":"EdDSA","typ":"JWT","kid":…}. It refuses claims whose shape a module would reject, so a bug shows up in
// the hub rather than as a 401 from a module.
func (k *Keys) Sign(c contract.IdentityClaims) (string, error) {
	if err := checkClaims(c); err != nil {
		return "", err
	}
	set := k.cur.Load()
	t := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims{c})
	t.Header["kid"] = set.kid
	s, err := t.SignedString(set.signer)
	if err != nil {
		return "", fmt.Errorf("identity: sign: %w", err)
	}
	return s, nil
}

// JWKS implements core.Signer: the published key set, the same bytes as identity.jwks. It lists the current key
// first and, for Overlap after a rotation, the previous one.
func (k *Keys) JWKS() []byte { return slices.Clone(k.cur.Load().jwks) }

// Deploy returns the deploy key.
func (k *Keys) Deploy() DeployKey {
	return DeployKey{Private: slices.Clone(k.deploy.Private), KID: k.deploy.KID}
}

// Rotate replaces the identity key and returns the new key id. identity.jwks lists the new key before the hub signs
// with it, and keeps the previous one for Overlap. A second rotation inside that window drops the oldest key at
// once: the set holds at most two.
func (k *Keys) Rotate() (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return "", errors.New("identity: the keys are closed")
	}
	_, next, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", fmt.Errorf("identity: generate a key: %w", err)
	}
	cur := k.cur.Load()
	set := newKeySet(next, publicOf(cur.signer), k.now().Add(Overlap))
	jwksPath := filepath.Join(k.dir, JWKSFile)
	// Publish first, so a module may know the new key before the first token signed with it arrives.
	if err := writeInPlace(jwksPath, set.jwks); err != nil {
		return "", err
	}
	if err := writeKeyFile(filepath.Join(k.dir, IdentityKeyFile), next); err != nil {
		if rerr := writeInPlace(jwksPath, cur.jwks); rerr != nil {
			k.log.Error("restoring identity.jwks after a failed rotation", zap.Error(rerr))
		}
		return "", err
	}
	k.cur.Store(set)
	k.schedulePrune(Overlap)
	k.log.Info("identity key rotated", zap.String("kid", set.kid), zap.String("old_kid", cur.kid))
	return set.kid, nil
}

// Close stops the pending removal of a rotated-out key; the keys still sign afterwards.
func (k *Keys) Close() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.closed = true
	if k.timer != nil {
		k.timer.Stop()
	}
}

// schedulePrune runs prune after d, replacing an earlier schedule. k.mu is held.
func (k *Keys) schedulePrune(d time.Duration) {
	if k.timer != nil {
		k.timer.Stop()
	}
	k.timer = time.AfterFunc(d, k.prune)
}

// prune drops the rotated-out key from identity.jwks once its overlap is over.
func (k *Keys) prune() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return
	}
	cur := k.cur.Load()
	if cur.old == nil {
		return
	}
	if left := cur.oldUntil.Sub(k.now()); left > 0 {
		k.schedulePrune(left)
		return
	}
	set := newKeySet(cur.signer, nil, time.Time{})
	if err := writeInPlace(filepath.Join(k.dir, JWKSFile), set.jwks); err != nil {
		k.log.Error("dropping the old identity key from identity.jwks; retrying in a minute", zap.Error(err))
		k.schedulePrune(time.Minute)
		return
	}
	k.cur.Store(set)
	k.log.Info("old identity key dropped", zap.String("old_kid", contract.KeyID(cur.old)))
}

// newKeySet makes the state of signer and, while published, the rotated-out key old. The JWKS document and the key
// ids come from pkg/contract, the code the modules' verifier reads them with.
func newKeySet(signer ed25519.PrivateKey, old ed25519.PublicKey, oldUntil time.Time) *keySet {
	pubs := []ed25519.PublicKey{publicOf(signer)}
	if old != nil {
		pubs = append(pubs, old)
	}
	return &keySet{
		signer: signer, kid: contract.KeyID(pubs[0]), old: old, oldUntil: oldUntil, jwks: contract.MarshalJWKS(pubs...),
	}
}

func publicOf(k ed25519.PrivateKey) ed25519.PublicKey {
	return k.Public().(ed25519.PublicKey)
}

// checkClaims refuses claims whose shape a module would reject (§5.4). An X-Hub-Public token, an outbox call (scope
// outbox, docs/CONTRACT.md "Notifications"), a call of the request channel (scope requests, "Module requests") and the
// usage report (scope usage, "Usage") are the hub's own and name nobody.
func checkClaims(c contract.IdentityClaims) error {
	public := c.Scope == contract.ScopePublic || c.Scope == contract.ScopeOutbox || c.Scope == contract.ScopeRequests ||
		c.Scope == contract.ScopeUsage
	switch {
	case c.Issuer == "" || c.Audience == "":
		return errors.New("identity: iss and aud are required")
	case !public && (c.Subject == "" || c.Account == ""):
		return errors.New("identity: sub and acc are required")
	case public && (c.Subject != "" || c.Account != "" || c.Name != "" || c.Role != "" || c.App != "" ||
		c.Client != contract.ClientHub):
		return errors.New("identity: an X-Hub-Public, outbox, requests or usage token is the hub's and names no sub, acc, " +
			"name, role or app")
	case (c.Scope == contract.ScopeApp) != (c.Client == contract.ClientApp) ||
		(c.Client == contract.ClientApp) != (c.App != ""):
		return errors.New("identity: scp app, clt app and the app claim come together")
	case c.Client == "" || c.Scope == "" || c.ID == "":
		return errors.New("identity: clt, scp and jti are required")
	case c.Method == "" || !strings.HasPrefix(c.Target, "/") || c.BodyHash == "":
		return errors.New("identity: htm, an absolute htu and bh are required")
	case c.ExpiresAt <= c.IssuedAt || c.ExpiresAt-c.IssuedAt > contract.IdentityTTLSeconds:
		return fmt.Errorf("identity: exp must come after iat, by at most %d s", contract.IdentityTTLSeconds)
	}
	return nil
}

// claims lets golang-jwt encode contract.IdentityClaims field for field.
type claims struct{ contract.IdentityClaims }

func (c claims) GetExpirationTime() (*jwt.NumericDate, error) {
	return jwt.NewNumericDate(time.Unix(c.ExpiresAt, 0)), nil
}

func (c claims) GetIssuedAt() (*jwt.NumericDate, error) {
	return jwt.NewNumericDate(time.Unix(c.IssuedAt, 0)), nil
}

func (claims) GetNotBefore() (*jwt.NumericDate, error) { return nil, nil }

func (c claims) GetIssuer() (string, error) { return c.Issuer, nil }

func (c claims) GetSubject() (string, error) { return c.Subject, nil }

func (c claims) GetAudience() (jwt.ClaimStrings, error) { return jwt.ClaimStrings{c.Audience}, nil }
