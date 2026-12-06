package api

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// Limits of a request token.
const (
	MaxTokenLifetime = 60 * time.Second
	ClockSkew        = 5 * time.Second
	maxKeyFileBytes  = 4 << 10
	maxJTI           = 128
	purgeEvery       = time.Minute
)

// errNoKey means deploy.pub is not there yet: the hub writes it on its first start.
var errNoKey = errors.New("deploy.pub is not readable yet")

// claims are the claims of X-Hub-Deploy.
type claims struct {
	jwt.RegisteredClaims
	Method   string `json:"htm"`
	Target   string `json:"htu"`
	BodyHash string `json:"bh"`
}

// verifier checks X-Hub-Deploy against deploy.pub, which it reads when it first needs it and again whenever the
// file changes, so the deployer needs no restart when the hub writes or rotates it.
type verifier struct {
	path string
	now  func() time.Time

	mu      sync.Mutex
	key     ed25519.PublicKey
	modTime time.Time
	size    int64
	seen    map[string]time.Time // jti -> when it may be forgotten
	purged  time.Time
}

func newVerifier(path string, now func() time.Time) *verifier {
	return &verifier{path: path, now: now, seen: map[string]time.Time{}}
}

func (v *verifier) publicKey() (ed25519.PublicKey, error) {
	fi, err := os.Stat(v.path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, errNoKey
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key != nil && fi.ModTime().Equal(v.modTime) && fi.Size() == v.size {
		return v.key, nil
	}
	f, err := os.Open(v.path)
	if err != nil {
		return nil, errNoKey
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxKeyFileBytes))
	if err != nil {
		return nil, errNoKey
	}
	pub, err := jwt.ParseEdPublicKeyFromPEM(data)
	if err != nil {
		return nil, fmt.Errorf("deploy.pub: %w", err)
	}
	key, ok := pub.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("deploy.pub: not an Ed25519 key")
	}
	v.key, v.modTime, v.size = key, fi.ModTime(), fi.Size()
	return key, nil
}

// verify checks the token of r against its method, target and body, and records its jti.
func (v *verifier) verify(r *http.Request, body []byte) error {
	raw := r.Header.Get(deployapi.AuthHeader)
	if raw == "" {
		return errors.New("no " + deployapi.AuthHeader)
	}
	key, err := v.publicKey()
	if err != nil {
		return err
	}
	var c claims
	parser := jwt.NewParser(jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}), jwt.WithoutClaimsValidation())
	if _, err := parser.ParseWithClaims(raw, &c, func(*jwt.Token) (any, error) { return key, nil }); err != nil {
		return fmt.Errorf("token: %w", err)
	}
	if len(c.Audience) != 1 || c.Audience[0] != deployapi.Audience {
		return errors.New("wrong aud")
	}
	if c.IssuedAt == nil || c.ExpiresAt == nil {
		return errors.New("no iat or exp")
	}
	iat, exp := c.IssuedAt.Time, c.ExpiresAt.Time
	if exp.Before(iat) || exp.Sub(iat) > MaxTokenLifetime {
		return errors.New("exp is not within 60 s of iat")
	}
	now := v.now()
	if now.Before(iat.Add(-ClockSkew)) || now.After(exp.Add(ClockSkew)) {
		return errors.New("expired or not yet valid")
	}
	if c.ID == "" || len(c.ID) > maxJTI {
		return errors.New("bad jti")
	}
	if c.Method != r.Method {
		return errors.New("htm does not match")
	}
	if c.Target != r.RequestURI {
		return errors.New("htu does not match")
	}
	sum := sha256.Sum256(body)
	if subtle.ConstantTimeCompare([]byte(c.BodyHash), []byte(base64.RawURLEncoding.EncodeToString(sum[:]))) != 1 {
		return errors.New("bh does not match")
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if now.Sub(v.purged) > purgeEvery {
		for jti, until := range v.seen {
			if now.After(until) {
				delete(v.seen, jti)
			}
		}
		v.purged = now
	}
	if until, ok := v.seen[c.ID]; ok && !now.After(until) {
		return errors.New("replayed jti")
	}
	v.seen[c.ID] = exp.Add(ClockSkew)
	return nil
}
