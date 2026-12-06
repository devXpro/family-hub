package contract

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testIssuer = "https://hub.example.test"
	testModule = "hello"
)

type fixture struct {
	t      *testing.T
	key    ed25519.PrivateKey
	signer *Signer
	jwks   string
	now    time.Time
	v      *Verifier
	jti    atomic.Int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	f := &fixture{t: t, key: key, signer: NewSigner(key), now: time.Unix(1_800_000_000, 0)}
	f.jwks = filepath.Join(t.TempDir(), "identity.jwks")
	require.NoError(t, os.WriteFile(f.jwks, f.signer.JWKS(), 0o600))
	f.v, err = NewVerifier(VerifierConfig{JWKSFile: f.jwks, Issuer: testIssuer, ModuleID: testModule, Now: f.clock})
	require.NoError(t, err)
	return f
}

func (f *fixture) clock() time.Time { return f.now }

func (f *fixture) claims(method, target string, body []byte, scope string) IdentityClaims {
	return IdentityClaims{
		Issuer: testIssuer, Audience: testModule, Subject: "per_1", Account: "acc_1", Name: "Alice", Role: "owner",
		Client: ClientClaude, Scope: scope, IssuedAt: f.now.Unix(), ExpiresAt: f.now.Unix() + IdentityTTLSeconds,
		ID: "jti-" + strconv.FormatInt(f.jti.Add(1), 10), Method: method, Target: target, BodyHash: BodyHash(body),
	}
}

func (f *fixture) request(method, target string, body []byte, c IdentityClaims) *http.Request {
	f.t.Helper()
	r := httptest.NewRequest(method, target, bytes.NewReader(body))
	tok, err := f.signer.Sign(c)
	require.NoError(f.t, err)
	r.Header.Set(IdentityHeader, tok)
	return r
}

func TestVerifyAccepts(t *testing.T) {
	f := newFixture(t)
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	c := f.claims(http.MethodPost, "/mcp?x=1&y=%20", body, ScopeMCP)
	got, err := f.v.Verify(f.request(http.MethodPost, "/mcp?x=1&y=%20", body, c), body, ScopeMCP)
	require.NoError(t, err)
	assert.Equal(t, c, got)
}

func TestVerifyRefuses(t *testing.T) {
	f := newFixture(t)
	_, otherKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	body := []byte(`{"a":1}`)

	tests := []struct {
		name   string
		mutate func(c *IdentityClaims)
		token  func(c IdentityClaims) string // nil: signed by the fixture's key
		scope  string
	}{
		{name: "wrong iss", mutate: func(c *IdentityClaims) { c.Issuer = "https://evil.test" }},
		{name: "wrong aud", mutate: func(c *IdentityClaims) { c.Audience = "school" }},
		{name: "expired", mutate: func(c *IdentityClaims) { c.IssuedAt -= 100; c.ExpiresAt -= 100 }},
		{name: "from the future", mutate: func(c *IdentityClaims) { c.IssuedAt += 10; c.ExpiresAt += 10 }},
		{name: "lives too long", mutate: func(c *IdentityClaims) { c.ExpiresAt = c.IssuedAt + 61 }},
		{name: "exp before iat", mutate: func(c *IdentityClaims) { c.ExpiresAt = c.IssuedAt - 1 }},
		{name: "no jti", mutate: func(c *IdentityClaims) { c.ID = "" }},
		{name: "no account", mutate: func(c *IdentityClaims) { c.Account = "" }},
		{name: "wrong htm", mutate: func(c *IdentityClaims) { c.Method = http.MethodGet }},
		{name: "wrong htu path", mutate: func(c *IdentityClaims) { c.Target = "/other" }},
		{name: "wrong htu query", mutate: func(c *IdentityClaims) { c.Target = "/mcp?x=2" }},
		{name: "wrong bh", mutate: func(c *IdentityClaims) { c.BodyHash = BodyHash([]byte("other")) }},
		{name: "wrong scope", mutate: func(c *IdentityClaims) { c.Scope = ScopeStatus }},
		{name: "no scope configured", scope: "-"},
		{name: "wrong key", token: func(c IdentityClaims) string {
			tok, err := SignWith(otherKey, f.signer.KeyID(), c)
			require.NoError(t, err)
			return tok
		}},
		{name: "unknown kid", token: func(c IdentityClaims) string {
			tok, err := SignWith(f.key, "nope", c)
			require.NoError(t, err)
			return tok
		}},
		{name: "alg none", token: func(c IdentityClaims) string {
			return segment(map[string]string{"alg": "none", "kid": f.signer.KeyID()}) + "." + segment(c) + "."
		}},
		{name: "alg HS256", token: func(c IdentityClaims) string {
			tok, _ := f.signer.Sign(c)
			parts := strings.Split(tok, ".")
			return segment(map[string]string{"alg": "HS256", "typ": "JWT", "kid": f.signer.KeyID()}) + "." + parts[1] + "." + parts[2]
		}},
		{name: "typ other", token: func(c IdentityClaims) string {
			tok, _ := f.signer.Sign(c)
			parts := strings.Split(tok, ".")
			return segment(map[string]string{"alg": "EdDSA", "typ": "at+jwt", "kid": f.signer.KeyID()}) + "." + parts[1] + "." + parts[2]
		}},
		{name: "tampered claims", token: func(c IdentityClaims) string {
			tok, _ := f.signer.Sign(c)
			parts := strings.Split(tok, ".")
			c.Account = "acc_2"
			return parts[0] + "." + segment(c) + "." + parts[2]
		}},
		{name: "padded base64", token: func(c IdentityClaims) string {
			tok, _ := f.signer.Sign(c)
			return tok + "=="
		}},
		{name: "two parts", token: func(IdentityClaims) string { return "a.b" }},
		{name: "empty", token: func(IdentityClaims) string { return "" }},
		{name: "huge", token: func(IdentityClaims) string { return strings.Repeat("a", maxTokenBytes+1) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := f.claims(http.MethodPost, "/mcp?x=1", body, ScopeMCP)
			if tt.mutate != nil {
				tt.mutate(&c)
			}
			r := httptest.NewRequest(http.MethodPost, "/mcp?x=1", bytes.NewReader(body))
			if tt.token != nil {
				if tok := tt.token(c); tok != "" {
					r.Header.Set(IdentityHeader, tok)
				}
			} else {
				tok, err := f.signer.Sign(c)
				require.NoError(t, err)
				r.Header.Set(IdentityHeader, tok)
			}
			scope := ScopeMCP
			if tt.scope == "-" {
				scope = ""
			}
			_, err := f.v.Verify(r, body, scope)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrUnauthorized)
		})
	}
}

func segment(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func TestVerifySkew(t *testing.T) {
	f := newFixture(t)
	c := f.claims(http.MethodGet, PathStatus, nil, ScopeStatus)
	f.now = f.now.Add((IdentityTTLSeconds + IdentitySkewSeconds) * time.Second)
	_, err := f.v.Verify(f.request(http.MethodGet, PathStatus, nil, c), nil, ScopeStatus)
	require.NoError(t, err, "exp + 5 s is still valid")

	c = f.claims(http.MethodGet, PathStatus, nil, ScopeStatus)
	c.IssuedAt += IdentitySkewSeconds
	c.ExpiresAt += IdentitySkewSeconds
	_, err = f.v.Verify(f.request(http.MethodGet, PathStatus, nil, c), nil, ScopeStatus)
	require.NoError(t, err, "iat - 5 s is still valid")
}

func TestVerifyReplay(t *testing.T) {
	f := newFixture(t)
	c := f.claims(http.MethodGet, PathStatus, nil, ScopeStatus)
	_, err := f.v.Verify(f.request(http.MethodGet, PathStatus, nil, c), nil, ScopeStatus)
	require.NoError(t, err)
	_, err = f.v.Verify(f.request(http.MethodGet, PathStatus, nil, c), nil, ScopeStatus)
	require.ErrorIs(t, err, ErrUnauthorized)

	// A failed check does not burn the jti.
	c2 := f.claims(http.MethodGet, PathStatus, nil, ScopeStatus)
	_, err = f.v.Verify(f.request(http.MethodGet, PathStatus, nil, c2), nil, ScopeSetup)
	require.Error(t, err)
	_, err = f.v.Verify(f.request(http.MethodGet, PathStatus, nil, c2), nil, ScopeStatus)
	require.NoError(t, err)

	// After the window the cache forgets; the token itself has long expired by then.
	f.now = f.now.Add((ReplayWindowSeconds + 1) * time.Second)
	assert.True(t, f.v.remember(c.ID, f.now))
	assert.NotContains(t, f.v.seen, c2.ID, "pruned")
}

func TestVerifyReplayConcurrent(t *testing.T) {
	f := newFixture(t)
	c := f.claims(http.MethodGet, PathStatus, nil, ScopeStatus)
	tok, err := f.signer.Sign(c)
	require.NoError(t, err)
	var ok atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			r := httptest.NewRequest(http.MethodGet, PathStatus, nil)
			r.Header.Set(IdentityHeader, tok)
			if _, err := f.v.Verify(r, nil, ScopeStatus); err == nil {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), ok.Load())
}

func TestVerifierReloadsJWKS(t *testing.T) {
	f := newFixture(t)
	_, newKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	next := NewSigner(newKey)
	oldPub, _ := f.key.Public().(ed25519.PublicKey)
	newPub, _ := newKey.Public().(ed25519.PublicKey)

	// A rotation: both keys for a while, then only the new one.
	writeJWKS(t, f.jwks, MarshalJWKS(newPub, oldPub), f.now.Add(time.Second))
	c := f.claims(http.MethodGet, PathStatus, nil, ScopeStatus)
	tok, err := next.Sign(c)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodGet, PathStatus, nil)
	r.Header.Set(IdentityHeader, tok)
	_, err = f.v.Verify(r, nil, ScopeStatus)
	require.NoError(t, err)

	writeJWKS(t, f.jwks, MarshalJWKS(newPub), f.now.Add(2*time.Second))
	c = f.claims(http.MethodGet, PathStatus, nil, ScopeStatus)
	_, err = f.v.Verify(f.request(http.MethodGet, PathStatus, nil, c), nil, ScopeStatus)
	require.ErrorIs(t, err, ErrUnauthorized, "the old key is gone")

	// A broken file keeps the last good keys.
	writeJWKS(t, f.jwks, []byte("{"), f.now.Add(3*time.Second))
	c = f.claims(http.MethodGet, PathStatus, nil, ScopeStatus)
	tok, err = next.Sign(c)
	require.NoError(t, err)
	r = httptest.NewRequest(http.MethodGet, PathStatus, nil)
	r.Header.Set(IdentityHeader, tok)
	_, err = f.v.Verify(r, nil, ScopeStatus)
	require.NoError(t, err)
}

func TestVerifierRereadsOnUnknownKid(t *testing.T) {
	f := newFixture(t)
	st, err := os.Stat(f.jwks)
	require.NoError(t, err)
	_, newKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	next := NewSigner(newKey)
	newPub, _ := newKey.Public().(ed25519.PublicKey)
	// Same size and mtime: only the unknown-kid retry finds the new key.
	writeJWKS(t, f.jwks, MarshalJWKS(newPub), st.ModTime())

	c := f.claims(http.MethodGet, PathStatus, nil, ScopeStatus)
	tok, err := next.Sign(c)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodGet, PathStatus, nil)
	r.Header.Set(IdentityHeader, tok)
	_, err = f.v.Verify(r, nil, ScopeStatus)
	require.Error(t, err, "within a second of the last read the file is not re-read")

	f.now = f.now.Add(jwksRetry)
	c = f.claims(http.MethodGet, PathStatus, nil, ScopeStatus)
	tok, err = next.Sign(c)
	require.NoError(t, err)
	r = httptest.NewRequest(http.MethodGet, PathStatus, nil)
	r.Header.Set(IdentityHeader, tok)
	_, err = f.v.Verify(r, nil, ScopeStatus)
	require.NoError(t, err)
}

func writeJWKS(t *testing.T, path string, data []byte, mtime time.Time) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, data, 0o600))
	require.NoError(t, os.Chtimes(path, mtime, mtime))
}

func TestNewVerifier(t *testing.T) {
	_, err := NewVerifier(VerifierConfig{})
	require.Error(t, err)
	_, err = NewVerifier(VerifierConfig{JWKSFile: filepath.Join(t.TempDir(), "none"), Issuer: "i", ModuleID: "m"})
	require.Error(t, err)

	path := filepath.Join(t.TempDir(), "jwks")
	require.NoError(t, os.WriteFile(path, []byte(`{"keys":[{"kty":"RSA","kid":"x"}]}`), 0o600))
	_, err = NewVerifier(VerifierConfig{JWKSFile: path, Issuer: "i", ModuleID: "m"})
	require.ErrorContains(t, err, "no Ed25519 signing key")

	f := newFixture(t)
	t.Setenv(EnvJWKSFile, f.jwks)
	t.Setenv(EnvIssuer, testIssuer)
	t.Setenv(EnvModuleID, testModule)
	_, err = NewVerifierFromEnv()
	require.NoError(t, err)
}

func TestParseJWKS(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	pub, _ := key.Public().(ed25519.PublicKey)
	x := base64.RawURLEncoding.EncodeToString(pub)
	doc := `{"keys":[
		{"kty":"OKP","crv":"Ed25519","kid":"good","x":"` + x + `"},
		{"kty":"OKP","crv":"Ed25519","kid":"enc","x":"` + x + `","use":"enc"},
		{"kty":"OKP","crv":"X25519","kid":"x","x":"` + x + `"},
		{"kty":"OKP","crv":"Ed25519","kid":"short","x":"AAAA"},
		{"kty":"OKP","crv":"Ed25519","kid":"","x":"` + x + `"}]}`
	keys, err := ParseJWKS([]byte(doc))
	require.NoError(t, err)
	assert.Equal(t, map[string]ed25519.PublicKey{"good": pub}, keys)
}

func TestMarshalJWKSAndKeyID(t *testing.T) {
	pub := ed25519.PublicKey(bytes.Repeat([]byte{1}, ed25519.PublicKeySize))
	var set JWKS
	require.NoError(t, json.Unmarshal(MarshalJWKS(pub), &set))
	require.Len(t, set.Keys, 1)
	k := set.Keys[0]
	assert.Equal(t, JWK{Kty: "OKP", Crv: "Ed25519", Kid: KeyID(pub), X: "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE", Use: "sig", Alg: "EdDSA"}, k)
	assert.Len(t, KeyID(pub), 11, "8 bytes in base64url without padding")
	assert.Equal(t, "47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU", BodyHash(nil), "sha256 of the empty body")
}

func TestMiddleware(t *testing.T) {
	f := newFixture(t)
	var seen IdentityClaims
	var seenBody []byte
	h := f.v.Middleware(ScopeSetup)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = ClaimsFromContext(r.Context())
		seenBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))

	body := []byte(`{"values":{"login":"x"}}`)
	c := f.claims(http.MethodPut, PathSetup, body, ScopeSetup)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, f.request(http.MethodPut, PathSetup, body, c))
	assert.Equal(t, http.StatusNoContent, w.Code)
	assert.Equal(t, c, seen)
	assert.Equal(t, body, seenBody, "the body is restored")

	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPut, PathSetup, bytes.NewReader(body)))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Empty(t, w.Body.String(), "no detail in the body")

	big := bytes.Repeat([]byte("a"), MaxBodyBytes+1)
	c = f.claims(http.MethodPut, PathSetup, big, ScopeSetup)
	w = httptest.NewRecorder()
	r := f.request(http.MethodPut, PathSetup, big, c)
	r.ContentLength = -1 // a chunked body: only reading finds the size
	h.ServeHTTP(w, r)
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)

	w = httptest.NewRecorder()
	h.ServeHTTP(w, f.request(http.MethodPut, PathSetup, big, c))
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
}

func TestRefusalStatus(t *testing.T) {
	assert.Equal(t, http.StatusRequestEntityTooLarge, RefusalStatus(ErrBodyTooLarge))
	assert.Equal(t, http.StatusUnauthorized, RefusalStatus(ErrUnauthorized))
	assert.Equal(t, http.StatusUnauthorized, RefusalStatus(errors.New("x")))
}

func TestRequestTarget(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/a%2Fb?q=1+2", nil)
	assert.Equal(t, "/a%2Fb?q=1+2", RequestTarget(r))
	r.RequestURI = ""
	assert.Equal(t, "/a%2Fb?q=1+2", RequestTarget(r))
}
