package api

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var t0 = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func writePub(t *testing.T, path string, pub ed25519.PublicKey, mod time.Time) {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o600))
	require.NoError(t, os.Chtimes(path, mod, mod))
}

func bodyHash(body string) string {
	sum := sha256.Sum256([]byte(body))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func baseClaims() jwt.MapClaims {
	return jwt.MapClaims{
		"aud": []string{"deployer"}, "iat": t0.Unix(), "exp": t0.Add(60 * time.Second).Unix(), "jti": "jti-1",
		"htm": "POST", "htu": "/v1/modules/hello/deploy?x=1", "bh": bodyHash(`{"a":1}`),
	}
}

func sign(t *testing.T, key ed25519.PrivateKey, c jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, c)
	tok.Header["kid"] = "k"
	s, err := tok.SignedString(key)
	require.NoError(t, err)
	return s
}

func request(token string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/v1/modules/hello/deploy?x=1", strings.NewReader(`{"a":1}`))
	if token != "" {
		r.Header.Set("X-Hub-Deploy", token)
	}
	return r
}

func TestVerify(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	_, other, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	with := func(edit func(c jwt.MapClaims)) func(t *testing.T) string {
		return func(t *testing.T) string {
			c := baseClaims()
			edit(c)
			return sign(t, priv, c)
		}
	}
	tests := []struct {
		name  string
		token func(t *testing.T) string
		now   time.Time
		ok    bool
	}{
		{"valid", with(func(jwt.MapClaims) {}), t0, true},
		{"aud as a string", with(func(c jwt.MapClaims) { c["aud"] = "deployer" }), t0, true},
		{"skew before iat", with(func(jwt.MapClaims) {}), t0.Add(-4 * time.Second), true},
		{"skew after exp", with(func(jwt.MapClaims) {}), t0.Add(64 * time.Second), true},
		{"no token", func(*testing.T) string { return "" }, t0, false},
		{"garbage", func(*testing.T) string { return "not.a.jwt" }, t0, false},
		{"another key", func(t *testing.T) string { return sign(t, other, baseClaims()) }, t0, false},
		{"alg none", func(t *testing.T) string {
			s, err := jwt.NewWithClaims(jwt.SigningMethodNone, baseClaims()).SignedString(jwt.UnsafeAllowNoneSignatureType)
			require.NoError(t, err)
			return s
		}, t0, false},
		{"HS256 with the public key", func(t *testing.T) string {
			s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, baseClaims()).SignedString([]byte(pub))
			require.NoError(t, err)
			return s
		}, t0, false},
		{"another aud", with(func(c jwt.MapClaims) { c["aud"] = []string{"hub"} }), t0, false},
		{"two auds", with(func(c jwt.MapClaims) { c["aud"] = []string{"deployer", "hub"} }), t0, false},
		{"no aud", with(func(c jwt.MapClaims) { delete(c, "aud") }), t0, false},
		{"no iat", with(func(c jwt.MapClaims) { delete(c, "iat") }), t0, false},
		{"no exp", with(func(c jwt.MapClaims) { delete(c, "exp") }), t0, false},
		{"lives 61 s", with(func(c jwt.MapClaims) { c["exp"] = t0.Add(61 * time.Second).Unix() }), t0, false},
		{"exp before iat", with(func(c jwt.MapClaims) { c["exp"] = t0.Add(-time.Second).Unix() }), t0, false},
		{"expired", with(func(jwt.MapClaims) {}), t0.Add(66 * time.Second), false},
		{"from the future", with(func(jwt.MapClaims) {}), t0.Add(-6 * time.Second), false},
		{"no jti", with(func(c jwt.MapClaims) { delete(c, "jti") }), t0, false},
		{"long jti", with(func(c jwt.MapClaims) { c["jti"] = strings.Repeat("j", maxJTI+1) }), t0, false},
		{"another method", with(func(c jwt.MapClaims) { c["htm"] = "GET" }), t0, false},
		{"another path", with(func(c jwt.MapClaims) { c["htu"] = "/v1/modules/school/deploy?x=1" }), t0, false},
		{"another query", with(func(c jwt.MapClaims) { c["htu"] = "/v1/modules/hello/deploy" }), t0, false},
		{"another body", with(func(c jwt.MapClaims) { c["bh"] = bodyHash(`{"a":2}`) }), t0, false},
		{"no body hash", with(func(c jwt.MapClaims) { delete(c, "bh") }), t0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "deploy.pub")
			writePub(t, path, pub, t0)
			v := newVerifier(path, func() time.Time { return tt.now })
			err := v.verify(request(tt.token(t)), []byte(`{"a":1}`))
			if tt.ok {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestVerifyRefusesReplays(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "deploy.pub")
	writePub(t, path, pub, t0)
	now := t0
	v := newVerifier(path, func() time.Time { return now })
	tok := sign(t, priv, baseClaims())
	require.NoError(t, v.verify(request(tok), []byte(`{"a":1}`)))
	err = v.verify(request(tok), []byte(`{"a":1}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "replayed")

	// A refused token does not burn its jti.
	c := baseClaims()
	c["jti"] = "jti-2"
	good := sign(t, priv, c)
	require.Error(t, v.verify(request(good), []byte(`{"a":2}`)))
	require.NoError(t, v.verify(request(good), []byte(`{"a":1}`)))

	// Forgotten jtis are purged once their tokens can no longer pass.
	now = t0.Add(2 * time.Minute)
	c = baseClaims()
	c["jti"], c["iat"], c["exp"] = "jti-3", now.Unix(), now.Add(time.Minute).Unix()
	require.NoError(t, v.verify(request(sign(t, priv, c)), []byte(`{"a":1}`)))
	assert.Len(t, v.seen, 1)
}

func TestVerifyWaitsForDeployPub(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "deploy.pub")
	v := newVerifier(path, func() time.Time { return t0 })

	err = v.verify(request(sign(t, priv, baseClaims())), []byte(`{"a":1}`))
	require.ErrorIs(t, err, errNoKey, "the hub has not written deploy.pub yet")

	writePub(t, path, pub, t0)
	require.NoError(t, v.verify(request(sign(t, priv, baseClaims())), []byte(`{"a":1}`)))

	// The hub rotates its deploy key: the new deploy.pub is read without a restart.
	pub2, priv2, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	writePub(t, path, pub2, t0.Add(time.Hour))
	c := baseClaims()
	c["jti"] = "jti-2"
	require.Error(t, v.verify(request(sign(t, priv, c)), []byte(`{"a":1}`)))
	c["jti"] = "jti-3"
	require.NoError(t, v.verify(request(sign(t, priv2, c)), []byte(`{"a":1}`)))

	require.NoError(t, os.WriteFile(path, []byte("not a key"), 0o600))
	require.NoError(t, os.Chtimes(path, t0.Add(2*time.Hour), t0.Add(2*time.Hour)))
	c["jti"] = "jti-4"
	require.Error(t, v.verify(request(sign(t, priv2, c)), []byte(`{"a":1}`)))
}
