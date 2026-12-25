package identity

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The key of RFC 8032 §7.1 test 1, which RFC 8037 §A uses as its JWK example.
const (
	rfcSeed = "9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60"
	rfcX    = "11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo"
	rfcKID  = "If4x36FUomE" // base64url(sha256(pub)[:8]), computed with shasum, xxd and base64
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newClock() *fakeClock { return &fakeClock{t: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)} }

func openKeys(t *testing.T, dir string, now core.Clock) *Keys {
	t.Helper()
	k, err := Open(dir, zap.NewNop(), now)
	require.NoError(t, err)
	t.Cleanup(k.Close)
	return k
}

func rfcKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	seed, err := hex.DecodeString(rfcSeed)
	require.NoError(t, err)
	return ed25519.NewKeyFromSeed(seed)
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	require.NoError(t, err)
	return fi.Mode().Perm()
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: a file of the test's own temporary directory
	require.NoError(t, err)
	return b
}

func stat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(path)
	require.NoError(t, err)
	return fi
}

// jwkSet reads a JWKS document strictly: only the members §5.4 names, with the values it fixes.
func jwkSet(t *testing.T, doc []byte) []contract.JWK {
	t.Helper()
	var set contract.JWKS
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.DisallowUnknownFields()
	require.NoError(t, dec.Decode(&set))
	require.NotEmpty(t, set.Keys)
	require.LessOrEqual(t, len(set.Keys), 2, "a JWKS holds at most 2 keys")
	for _, k := range set.Keys {
		assert.Equal(t, "OKP", k.Kty)
		assert.Equal(t, "Ed25519", k.Crv)
		assert.Equal(t, "sig", k.Use)
		assert.Equal(t, "EdDSA", k.Alg)
		x, err := base64.RawURLEncoding.DecodeString(k.X)
		require.NoError(t, err)
		require.Len(t, x, ed25519.PublicKeySize)
		sum := sha256.Sum256(x)
		assert.Equal(t, base64.RawURLEncoding.EncodeToString(sum[:8]), k.Kid)
	}
	return set.Keys
}

func kids(t *testing.T, doc []byte) []string {
	t.Helper()
	var out []string
	for _, k := range jwkSet(t, doc) {
		out = append(out, k.Kid)
	}
	return out
}

// verify checks token against the JWKS document by hand, without golang-jwt, and returns its header and claims.
func verify(token string, doc []byte) (map[string]string, contract.IdentityClaims, error) {
	var none contract.IdentityClaims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, none, fmt.Errorf("%d parts", len(parts))
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, none, err
	}
	var header map[string]string
	if err := json.Unmarshal(hb, &header); err != nil {
		return nil, none, err
	}
	var set contract.JWKS
	if err := json.Unmarshal(doc, &set); err != nil {
		return nil, none, err
	}
	var pub ed25519.PublicKey
	for _, k := range set.Keys {
		if k.Kid == header["kid"] {
			pub, _ = base64.RawURLEncoding.DecodeString(k.X)
		}
	}
	if pub == nil {
		return header, none, fmt.Errorf("kid %q is not in the JWKS", header["kid"])
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, none, err
	}
	if !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), sig) {
		return header, none, fmt.Errorf("bad signature")
	}
	pb, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, none, err
	}
	var c contract.IdentityClaims
	dec := json.NewDecoder(bytes.NewReader(pb))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, none, err
	}
	return header, c, nil
}

func sampleClaims() contract.IdentityClaims {
	return contract.IdentityClaims{
		Issuer: "https://hub.example.com", Audience: "school", Subject: "per_a", Account: "acc_a", Name: "Alice",
		Role: "owner", Client: contract.ClientChatGPT, Scope: contract.ScopeMCP, IssuedAt: 1_800_000_000,
		ExpiresAt: 1_800_000_060, ID: "AAAAAAAAAAAAAAAAAAAAAA", Method: "POST", Target: "/mcp?x=1",
		BodyHash: "47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU",
	}
}

func TestKeySetOfTheRFCKey(t *testing.T) {
	set := newKeySet(rfcKey(t), nil, time.Time{})
	assert.Equal(t, rfcKID, set.kid)
	want := `{"keys":[{"kty":"OKP","crv":"Ed25519","kid":"` + rfcKID + `","x":"` + rfcX +
		`","use":"sig","alg":"EdDSA"}]}`
	assert.Equal(t, want, string(set.jwks))
}

func TestOpenCreatesTheKeys(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys")
	k := openKeys(t, dir, nil)

	assert.Equal(t, dirMode, mode(t, dir))
	assert.Equal(t, privateMode, mode(t, filepath.Join(dir, IdentityKeyFile)))
	assert.Equal(t, privateMode, mode(t, filepath.Join(dir, DeployKeyFile)))
	assert.Equal(t, publicMode, mode(t, filepath.Join(dir, DeployPubFile)))
	assert.Equal(t, publicMode, mode(t, filepath.Join(dir, JWKSFile)))

	// golang-jwt's own PEM readers, which the deployer may use, accept both files.
	idKey, err := jwt.ParseEdPrivateKeyFromPEM(readFile(t, filepath.Join(dir, IdentityKeyFile)))
	require.NoError(t, err)
	depKey, err := jwt.ParseEdPrivateKeyFromPEM(readFile(t, filepath.Join(dir, DeployKeyFile)))
	require.NoError(t, err)
	depPub, err := jwt.ParseEdPublicKeyFromPEM(readFile(t, filepath.Join(dir, DeployPubFile)))
	require.NoError(t, err)

	assert.Equal(t, depKey, k.Deploy().Private)
	assert.Equal(t, depKey.(ed25519.PrivateKey).Public(), depPub)
	assert.Equal(t, contract.KeyID(depPub.(ed25519.PublicKey)), k.Deploy().KID)
	assert.NotEqual(t, idKey, depKey, "the identity and deploy keys are different keys")

	doc := readFile(t, filepath.Join(dir, JWKSFile))
	assert.Equal(t, k.JWKS(), doc)
	set := jwkSet(t, doc)
	require.Len(t, set, 1)
	assert.Equal(t, base64.RawURLEncoding.EncodeToString(publicOf(idKey.(ed25519.PrivateKey))), set[0].X)
}

func TestOpenKeepsTheKeysAndLeavesEqualFilesAlone(t *testing.T) {
	dir := t.TempDir()
	first := openKeys(t, dir, nil)
	before := map[string]os.FileInfo{}
	for _, f := range []string{IdentityKeyFile, DeployKeyFile, DeployPubFile, JWKSFile} {
		before[f] = stat(t, filepath.Join(dir, f))
	}

	second := openKeys(t, dir, nil)
	assert.Equal(t, first.JWKS(), second.JWKS())
	assert.Equal(t, first.Deploy(), second.Deploy())
	for f, fi := range before {
		after := stat(t, filepath.Join(dir, f))
		assert.True(t, os.SameFile(fi, after), "%s keeps its inode", f)
		assert.Equal(t, fi.ModTime(), after.ModTime(), "%s is not rewritten", f)
	}
}

func TestOpenRefusesABrokenKeyAndLeavesItAlone(t *testing.T) {
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ecDER, err := x509.MarshalPKCS8PrivateKey(ec)
	require.NoError(t, err)
	edDER, err := x509.MarshalPKCS8PrivateKey(rfcKey(t))
	require.NoError(t, err)
	ed := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: edDER})

	tests := []struct {
		name    string
		content []byte
	}{
		{"empty", []byte{}},
		{"garbage", []byte("not a key")},
		{"an ECDSA key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER})},
		{"a wrong block type", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: edDER})},
		{"two blocks", append(slices.Clone(ed), ed...)},
		{"a broken body", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: edDER[:20]})},
	}
	for _, file := range []string{IdentityKeyFile, DeployKeyFile} {
		for _, tt := range tests {
			t.Run(file+" "+tt.name, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, file)
				require.NoError(t, os.WriteFile(path, tt.content, privateMode))
				_, err := Open(dir, zap.NewNop(), nil)
				require.Error(t, err)
				assert.Equal(t, tt.content, readFile(t, path), "the broken key is not replaced")
			})
		}
	}
}

func TestOpenFixesFileModes(t *testing.T) {
	dir := t.TempDir()
	openKeys(t, dir, nil)
	require.NoError(t, os.Chmod(filepath.Join(dir, IdentityKeyFile), 0o644)) //nolint:gosec // G302: opened up on purpose
	require.NoError(t, os.Chmod(filepath.Join(dir, DeployKeyFile), 0o640))   //nolint:gosec // G302: opened up on purpose
	require.NoError(t, os.Chmod(filepath.Join(dir, JWKSFile), 0o600))
	require.NoError(t, os.Chmod(filepath.Join(dir, DeployPubFile), 0o600))

	observed, logs := observer.New(zapcore.InfoLevel)
	k, err := Open(dir, zap.New(observed), nil)
	require.NoError(t, err)
	t.Cleanup(k.Close)

	assert.Equal(t, privateMode, mode(t, filepath.Join(dir, IdentityKeyFile)))
	assert.Equal(t, privateMode, mode(t, filepath.Join(dir, DeployKeyFile)))
	assert.Equal(t, publicMode, mode(t, filepath.Join(dir, JWKSFile)))
	assert.Equal(t, publicMode, mode(t, filepath.Join(dir, DeployPubFile)))
	assert.Equal(t, 2, logs.FilterLevelExact(zapcore.WarnLevel).Len(), "one warning per opened-up key file")
}

func TestOpenNeedsADirectory(t *testing.T) {
	_, err := Open("", nil, nil)
	require.Error(t, err)
}

func TestSignMakesATokenTheJWKSVerifies(t *testing.T) {
	k := openKeys(t, t.TempDir(), nil)
	want := sampleClaims()
	token, err := k.Sign(want)
	require.NoError(t, err)

	header, got, err := verify(token, k.JWKS())
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"alg": "EdDSA", "typ": "JWT", "kid": kids(t, k.JWKS())[0]}, header)
	assert.Equal(t, want, got)

	// Every claim of §5.4 is on the wire under its own name.
	payload, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
	require.NoError(t, err)
	var names map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(payload, &names))
	for _, n := range []string{"iss", "aud", "sub", "acc", "name", "role", "clt", "scp", "iat", "exp", "jti", "htm",
		"htu", "bh"} {
		assert.Contains(t, names, n)
	}
	assert.Len(t, names, 14)
	assert.JSONEq(t, `"school"`, string(names["aud"]), "aud is a single string")

	// golang-jwt agrees.
	parsed, err := jwt.Parse(token, func(*jwt.Token) (any, error) { return publicOf(k.cur.Load().signer), nil },
		jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithTimeFunc(func() time.Time { return time.Unix(want.IssuedAt, 0) }),
		jwt.WithAudience("school"), jwt.WithIssuer("https://hub.example.com"))
	require.NoError(t, err)
	assert.True(t, parsed.Valid)

	// A changed payload no longer verifies.
	parts := strings.Split(token, ".")
	forged := want
	forged.Account = "acc_b"
	fb, err := json.Marshal(forged)
	require.NoError(t, err)
	_, _, err = verify(parts[0]+"."+base64.RawURLEncoding.EncodeToString(fb)+"."+parts[2], k.JWKS())
	require.Error(t, err)
}

func TestSignRefusesClaimsAModuleWouldReject(t *testing.T) {
	k := openKeys(t, t.TempDir(), nil)
	tests := []struct {
		name   string
		change func(*contract.IdentityClaims)
	}{
		{"no iss", func(c *contract.IdentityClaims) { c.Issuer = "" }},
		{"no aud", func(c *contract.IdentityClaims) { c.Audience = "" }},
		{"no sub", func(c *contract.IdentityClaims) { c.Subject = "" }},
		{"no acc", func(c *contract.IdentityClaims) { c.Account = "" }},
		{"no clt", func(c *contract.IdentityClaims) { c.Client = "" }},
		{"no scp", func(c *contract.IdentityClaims) { c.Scope = "" }},
		{"no jti", func(c *contract.IdentityClaims) { c.ID = "" }},
		{"no htm", func(c *contract.IdentityClaims) { c.Method = "" }},
		{"no htu", func(c *contract.IdentityClaims) { c.Target = "" }},
		{"a relative htu", func(c *contract.IdentityClaims) { c.Target = "mcp" }},
		{"no bh", func(c *contract.IdentityClaims) { c.BodyHash = "" }},
		{"exp equals iat", func(c *contract.IdentityClaims) { c.ExpiresAt = c.IssuedAt }},
		{"exp before iat", func(c *contract.IdentityClaims) { c.ExpiresAt = c.IssuedAt - 1 }},
		{"a 61 s token", func(c *contract.IdentityClaims) { c.ExpiresAt = c.IssuedAt + 61 }},
		{"scope app without clt app", func(c *contract.IdentityClaims) { c.Scope = contract.ScopeApp }},
		{"clt app without its app", func(c *contract.IdentityClaims) { c.Scope, c.Client = contract.ScopeApp, contract.ClientApp }},
		{"an app on another scope", func(c *contract.IdentityClaims) { c.App = "memoapp" }},
		{"a public token naming a person", func(c *contract.IdentityClaims) {
			c.Scope, c.Client, c.Account = contract.ScopePublic, contract.ClientHub, ""
		}},
		{"a public token not the hub's", func(c *contract.IdentityClaims) {
			c.Scope, c.Subject, c.Account = contract.ScopePublic, "", ""
		}},
		{"an outbox token naming a person", func(c *contract.IdentityClaims) {
			c.Scope, c.Client, c.Account, c.Name, c.Role = contract.ScopeOutbox, contract.ClientHub, "", "", ""
		}},
		{"an outbox token not the hub's", func(c *contract.IdentityClaims) {
			c.Scope, c.Subject, c.Account, c.Name, c.Role = contract.ScopeOutbox, "", "", "", ""
		}},
		{"a requests token naming a person", func(c *contract.IdentityClaims) {
			c.Scope, c.Client, c.Account, c.Name, c.Role = contract.ScopeRequests, contract.ClientHub, "", "", ""
		}},
		{"a requests token not the hub's", func(c *contract.IdentityClaims) {
			c.Scope, c.Subject, c.Account, c.Name, c.Role = contract.ScopeRequests, "", "", "", ""
		}},
		{"a usage token naming a person", func(c *contract.IdentityClaims) {
			c.Scope, c.Client, c.Account, c.Name, c.Role = contract.ScopeUsage, contract.ClientHub, "", "", ""
		}},
		{"a usage token not the hub's", func(c *contract.IdentityClaims) {
			c.Scope, c.Subject, c.Account, c.Name, c.Role = contract.ScopeUsage, "", "", "", ""
		}},
		{"a live token without a person", func(c *contract.IdentityClaims) {
			c.Scope, c.Client, c.Subject = contract.ScopeLive, contract.ClientHub, ""
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := sampleClaims()
			tt.change(&c)
			_, err := k.Sign(c)
			require.Error(t, err)
		})
	}
}

func TestSignAppAndPublicTokens(t *testing.T) {
	k := openKeys(t, t.TempDir(), nil)
	c := sampleClaims()
	c.Scope, c.Client, c.App = contract.ScopeApp, contract.ClientApp, "memoapp"
	_, err := k.Sign(c)
	require.NoError(t, err)
	c = sampleClaims()
	c.Scope, c.Client, c.Subject, c.Account, c.Name, c.Role = contract.ScopePublic, contract.ClientHub, "", "", "", ""
	_, err = k.Sign(c)
	require.NoError(t, err)
	c = sampleClaims()
	c.Scope, c.Client, c.Subject, c.Account, c.Name, c.Role = contract.ScopeOutbox, contract.ClientHub, "", "", "", ""
	_, err = k.Sign(c)
	require.NoError(t, err, "an outbox call names nobody")
	c = sampleClaims()
	c.Scope, c.Client, c.Subject, c.Account, c.Name, c.Role = contract.ScopeRequests, contract.ClientHub, "", "", "", ""
	_, err = k.Sign(c)
	require.NoError(t, err, "a call of the request channel names nobody")
	c = sampleClaims()
	c.Scope, c.Client, c.Subject, c.Account, c.Name, c.Role = contract.ScopeUsage, contract.ClientHub, "", "", "", ""
	_, err = k.Sign(c)
	require.NoError(t, err, "the usage report names nobody")
	c = sampleClaims()
	c.Scope, c.Client = contract.ScopeLive, contract.ClientHub
	_, err = k.Sign(c)
	require.NoError(t, err, "a live session's WebSocket names its viewer")
}

func TestRotateKeepsTheOldKeyForTheOverlap(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	k := openKeys(t, dir, clock.now)
	jwksPath := filepath.Join(dir, JWKSFile)
	before := stat(t, jwksPath)
	deploy := k.Deploy()
	oldKID := kids(t, k.JWKS())[0]
	oldToken, err := k.Sign(sampleClaims())
	require.NoError(t, err)

	newKID, err := k.Rotate()
	require.NoError(t, err)
	require.NotEqual(t, oldKID, newKID)
	assert.Equal(t, []string{newKID, oldKID}, kids(t, k.JWKS()), "the new key first, then the old one")
	assert.Equal(t, k.JWKS(), readFile(t, jwksPath))
	assert.True(t, os.SameFile(before, stat(t, jwksPath)), "identity.jwks keeps its inode")
	assert.Equal(t, publicMode, mode(t, jwksPath))
	assert.Equal(t, privateMode, mode(t, filepath.Join(dir, IdentityKeyFile)))
	assert.Equal(t, deploy, k.Deploy(), "the deploy key does not rotate")

	newToken, err := k.Sign(sampleClaims())
	require.NoError(t, err)
	header, _, err := verify(newToken, k.JWKS())
	require.NoError(t, err)
	assert.Equal(t, newKID, header["kid"])
	_, _, err = verify(oldToken, k.JWKS())
	require.NoError(t, err, "a token of the old key verifies during the overlap")

	// The new key is the one on disk: another process starts with it.
	again, err := Open(dir, zap.NewNop(), nil)
	require.NoError(t, err)
	again.Close()
	assert.Equal(t, []string{newKID}, kids(t, again.JWKS()), "a restart publishes the current key alone")
	// That restart rewrote identity.jwks; put the overlap state back for the rest of this test.
	require.NoError(t, writeInPlace(jwksPath, k.JWKS()))

	clock.add(Overlap - time.Second)
	k.prune()
	assert.Equal(t, []string{newKID, oldKID}, kids(t, k.JWKS()), "too early to drop the old key")

	clock.add(time.Second)
	k.prune()
	assert.Equal(t, []string{newKID}, kids(t, k.JWKS()))
	assert.Equal(t, k.JWKS(), readFile(t, jwksPath))
	assert.True(t, os.SameFile(before, stat(t, jwksPath)), "identity.jwks keeps its inode")
	_, _, err = verify(oldToken, k.JWKS())
	require.Error(t, err, "the old key is gone after the overlap")
	_, _, err = verify(newToken, k.JWKS())
	require.NoError(t, err)
}

// TestTheModulesVerifierFollowsTheJWKSFile signs with Keys and verifies with pkg/contract's Verifier, which reads
// identity.jwks from disk the way a module does, across a rotation and the end of its overlap.
func TestTheModulesVerifierFollowsTheJWKSFile(t *testing.T) {
	dir := t.TempDir()
	clock := newClock()
	k := openKeys(t, dir, clock.now)
	v, err := contract.NewVerifier(contract.VerifierConfig{
		JWKSFile: filepath.Join(dir, JWKSFile), Issuer: "https://hub.example.com", ModuleID: "school", Now: clock.now,
	})
	require.NoError(t, err)

	fresh := func() contract.IdentityClaims {
		c := sampleClaims()
		now := clock.now().Unix()
		c.IssuedAt, c.ExpiresAt, c.ID = now, now+contract.IdentityTTLSeconds, core.NewID("jti")
		return c
	}
	check := func(token string, c contract.IdentityClaims) error {
		r := httptest.NewRequest(c.Method, c.Target, nil)
		r.Header.Set(contract.IdentityHeader, token)
		_, err := v.Verify(r, nil, c.Scope)
		return err
	}
	sign := func(c contract.IdentityClaims) string {
		token, err := k.Sign(c)
		require.NoError(t, err)
		return token
	}
	oldKey, err := jwt.ParseEdPrivateKeyFromPEM(readFile(t, filepath.Join(dir, IdentityKeyFile)))
	require.NoError(t, err)
	oldKID := kids(t, k.JWKS())[0]
	signOld := func(c contract.IdentityClaims) string {
		token, err := contract.SignWith(oldKey.(ed25519.PrivateKey), oldKID, c)
		require.NoError(t, err)
		return token
	}

	c := fresh()
	require.NoError(t, check(sign(c), c))

	_, err = k.Rotate()
	require.NoError(t, err)
	c = fresh()
	require.NoError(t, check(sign(c), c), "the verifier finds the new key in the rewritten file")
	c = fresh()
	require.NoError(t, check(signOld(c), c), "the old key still verifies during the overlap")

	clock.add(Overlap)
	k.prune()
	c = fresh()
	require.Error(t, check(signOld(c), c), "the old key is refused once it left the file")
	c = fresh()
	require.NoError(t, check(sign(c), c))
}

func TestRotateTwiceKeepsTheNewestTwo(t *testing.T) {
	k := openKeys(t, t.TempDir(), newClock().now)
	_, err := k.Rotate()
	require.NoError(t, err)
	second, err := k.Rotate()
	require.NoError(t, err)
	third, err := k.Rotate()
	require.NoError(t, err)
	assert.Equal(t, []string{third, second}, kids(t, k.JWKS()))
}

func TestCloseStopsThePruneAndTheRotation(t *testing.T) {
	clock := newClock()
	k := openKeys(t, t.TempDir(), clock.now)
	_, err := k.Rotate()
	require.NoError(t, err)
	k.Close()
	clock.add(Overlap)
	k.prune()
	assert.Len(t, kids(t, k.JWKS()), 2, "a closed Keys leaves identity.jwks alone")
	_, err = k.Rotate()
	require.Error(t, err)
	_, err = k.Sign(sampleClaims())
	require.NoError(t, err, "a closed Keys still signs")
}

func TestSignWhileRotating(t *testing.T) {
	k := openKeys(t, t.TempDir(), newClock().now)
	var mu sync.Mutex
	published := map[string]bool{kids(t, k.JWKS())[0]: true}
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	tokens := make(chan string, 4*200)
	for range 4 {
		wg.Go(func() {
			for range 200 {
				tok, err := k.Sign(sampleClaims())
				if err != nil {
					errs <- err
					return
				}
				tokens <- tok
				_ = k.JWKS()
			}
		})
	}
	wg.Go(func() {
		for range 5 {
			kid, err := k.Rotate()
			if err != nil {
				errs <- err
				return
			}
			mu.Lock()
			published[kid] = true
			mu.Unlock()
		}
	})
	wg.Wait()
	close(errs)
	close(tokens)
	for err := range errs {
		require.NoError(t, err)
	}
	for tok := range tokens {
		hb, err := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[0])
		require.NoError(t, err)
		var h map[string]string
		require.NoError(t, json.Unmarshal(hb, &h))
		assert.True(t, published[h["kid"]], "every token names a published key")
	}
}

func TestLoadConfig(t *testing.T) {
	t.Setenv("FH_DATA_DIR", "/srv/hub")
	c, err := LoadConfig()
	require.NoError(t, err)
	assert.Equal(t, Config{DataDir: "/srv/hub"}, c)
	assert.Equal(t, "/srv/hub/keys", c.KeysDir())

	require.NoError(t, os.Unsetenv("FH_DATA_DIR"))
	c, err = LoadConfig()
	require.NoError(t, err)
	assert.Equal(t, "/data/keys", c.KeysDir())
}

func TestModuleProvidesTheSignerAndTheDeployKey(t *testing.T) {
	dataDir := t.TempDir()
	var (
		signer core.Signer
		deploy DeployKey
		keys   *Keys
	)
	app := fxtest.New(t,
		fx.Supply(Config{DataDir: dataDir}, zap.NewNop()),
		Module,
		fx.Populate(&signer, &deploy, &keys),
	)
	app.RequireStart()
	assert.Same(t, keys, signer)
	assert.Equal(t, keys.Deploy(), deploy)
	assert.FileExists(t, filepath.Join(dataDir, "keys", JWKSFile))
	app.RequireStop()
	_, err := keys.Rotate()
	require.Error(t, err, "the stop hook closed the keys")
}
