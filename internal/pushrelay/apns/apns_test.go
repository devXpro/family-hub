package apns_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/pushrelay/apns"
	"github.com/devXpro/family-hub/internal/pushrelay/apns/apnstest"
)

// clock is a clock a test moves.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	return key
}

// writeFile writes content with this mode, whatever the umask says, and returns its path.
func writeFile(t *testing.T, dir, name, content string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	require.NoError(t, os.Chmod(p, mode))
	return p
}

func asPEM(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// TestLoadKey: a key is a .p8 file of the process's own user, mode 0400 or 0600, a PKCS#8 PEM with an ECDSA P-256 key;
// anything else is refused with a line about the file, never a line of it.
func TestLoadKey(t *testing.T) {
	key := newKey(t)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	good := asPEM(der)
	dir := t.TempDir()
	for _, mode := range []os.FileMode{0o400, 0o600} {
		got, err := apns.LoadKey(writeFile(t, dir, "good.p8", good, mode))
		require.NoError(t, err, "mode %04o", mode)
		require.True(t, got.Equal(key))
		require.NoError(t, os.Remove(filepath.Join(dir, "good.p8")))
	}

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	rsaDER, _ := x509.MarshalPKCS8PrivateKey(rsaKey)
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	p384DER, _ := x509.MarshalPKCS8PrivateKey(p384)

	for name, tc := range map[string]struct {
		path string
		want string
	}{
		"open to the group":  {writeFile(t, dir, "group.p8", good, 0o640), "chmod 400"},
		"open to everyone":   {writeFile(t, dir, "world.p8", good, 0o644), "has mode 0644"},
		"executable":         {writeFile(t, dir, "exec.p8", good, 0o700), "has mode 0700"},
		"missing":            {filepath.Join(dir, "missing.p8"), "no such file"},
		"a directory":        {dir, "not a regular file"},
		"not PEM":            {writeFile(t, dir, "text.p8", "SECRETMARKER this is not a key", 0o600), "not PEM"},
		"not PKCS#8":         {writeFile(t, dir, "junk.p8", asPEM([]byte("SECRETMARKER")), 0o600), "not a PKCS#8"},
		"an RSA key":         {writeFile(t, dir, "rsa.p8", asPEM(rsaDER), 0o600), "not an ECDSA P-256"},
		"an ECDSA P-384 key": {writeFile(t, dir, "p384.p8", asPEM(p384DER), 0o600), "not an ECDSA P-256"},
		"far too much":       {writeFile(t, dir, "big.p8", strings.Repeat("x", 8<<10+1), 0o600), "not a .p8"},
	} {
		_, err := apns.LoadKey(tc.path)
		require.ErrorContains(t, err, tc.want, name)
		require.NotContains(t, err.Error(), "SECRETMARKER", name)
		require.NotContains(t, err.Error(), "PRIVATE KEY", name)
	}
}

func TestValidID(t *testing.T) {
	require.True(t, apns.ValidID("ABCDE12345"))
	for _, id := range []string{"", "abcde12345", "ABCDE1234", "ABCDE123456", "ABCDE-1234"} {
		require.False(t, apns.ValidID(id), id)
	}
}

// rig is a client whose Apple is the fake and whose clock a test moves.
type rig struct {
	c     *apns.Client
	key   *ecdsa.PrivateKey
	fake  *apnstest.Server
	clock *clock
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{key: newKey(t), fake: apnstest.New(t), clock: &clock{now: time.Unix(1_800_000_000, 0)}}
	r.c = apns.New(r.key, "ABCDE12345", "TEAM123456")
	r.c.Now = r.clock.Now
	r.fake.Use(t, r.c)
	return r
}

const tok = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

func alert() apns.Request {
	return apns.Request{Token: tok, Env: "production", PushType: "alert", Topic: "com.example.app", Priority: 10,
		Expiration: 1_800_000_600, Body: []byte(`{"aps":{"alert":"x"}}`)}
}

// bearer is the provider token of a recorded request.
func bearer(t *testing.T, rec apnstest.Recorded) string {
	t.Helper()
	a := rec.Header.Get("authorization")
	require.True(t, strings.HasPrefix(a, "bearer "), a)
	return strings.TrimPrefix(a, "bearer ")
}

// TestAPushGoesAsAppleWantsIt: HTTP/2, the token's path, the headers, the body untouched, and a provider token that is
// ES256 by the key with the key id and the team.
func TestAPushGoesAsAppleWantsIt(t *testing.T) {
	r := newRig(t)
	req := alert()
	req.ID = "0f8fad5b-d9cb-469f-a165-70867728950e"
	req.CollapseID = "notes-1"
	res := r.c.Send(context.Background(), req)
	require.NoError(t, res.Err)
	require.Equal(t, http.StatusOK, res.Status)
	require.Equal(t, req.ID, res.APNsID)

	reqs := r.fake.Requests()
	require.Len(t, reqs, 1)
	got := reqs[0]
	require.Equal(t, "/3/device/"+tok, got.Path)
	require.Equal(t, 2, got.Major)
	require.Equal(t, string(req.Body), string(got.Body))
	for header, want := range map[string]string{"apns-push-type": "alert", "apns-topic": "com.example.app",
		"apns-priority": "10", "apns-expiration": "1800000600", "apns-id": req.ID, "apns-collapse-id": "notes-1"} {
		require.Equal(t, want, got.Header.Get(header), header)
	}

	parts := strings.Split(bearer(t, got), ".")
	require.Len(t, parts, 3)
	var header map[string]string
	var claims map[string]any
	raw, _ := base64.RawURLEncoding.DecodeString(parts[0])
	require.NoError(t, json.Unmarshal(raw, &header))
	raw, _ = base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, json.Unmarshal(raw, &claims))
	require.Equal(t, map[string]string{"alg": "ES256", "kid": "ABCDE12345"}, header)
	require.Equal(t, "TEAM123456", claims["iss"])
	require.InDelta(t, 1_800_000_000, claims["iat"], 0)
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	require.Len(t, sig, 64)
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	require.True(t, ecdsa.Verify(&r.key.PublicKey, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])))

	// No collapse id and no id: no such headers; expiration 0 is sent as 0.
	req = alert()
	req.Expiration = 0
	req.Priority = 5
	require.NoError(t, r.c.Send(context.Background(), req).Err)
	got = r.fake.Requests()[1]
	require.Empty(t, got.Header.Values("apns-collapse-id"))
	require.Empty(t, got.Header.Values("apns-id"))
	require.Equal(t, "0", got.Header.Get("apns-expiration"))
	require.Equal(t, "5", got.Header.Get("apns-priority"))
}

// TestEnvironmentsGoToTheirHosts: production and sandbox each to its own host; Apple's by default.
func TestEnvironmentsGoToTheirHosts(t *testing.T) {
	c := apns.New(newKey(t), "ABCDE12345", "TEAM123456")
	require.Equal(t, map[string]string{"production": "https://api.push.apple.com",
		"sandbox": "https://api.sandbox.push.apple.com"}, c.Hosts)

	prod, sandbox := apnstest.New(t), apnstest.New(t)
	prod.Use(t, c) // httptest's servers share one certificate: the client trusts both
	c.Hosts = map[string]string{"production": prod.URL(), "sandbox": sandbox.URL()}
	req := alert()
	require.Equal(t, http.StatusOK, c.Send(context.Background(), req).Status)
	req.Env = "sandbox"
	require.Equal(t, http.StatusOK, c.Send(context.Background(), req).Status)
	require.Len(t, prod.Requests(), 1)
	require.Len(t, sandbox.Requests(), 1)
	req.Env = "staging"
	require.ErrorContains(t, c.Send(context.Background(), req).Err, "no host")
}

// TestTheProviderTokenLasts50Minutes: one token for 50 minutes, then a new one.
func TestTheProviderTokenLasts50Minutes(t *testing.T) {
	r := newRig(t)
	send := func() string {
		require.NoError(t, r.c.Send(context.Background(), alert()).Err)
		reqs := r.fake.Requests()
		return bearer(t, reqs[len(reqs)-1])
	}
	first := send()
	r.clock.Advance(49 * time.Minute)
	require.Equal(t, first, send())
	r.clock.Advance(time.Minute)
	require.NotEqual(t, first, send())
}

// TestExpiredProviderTokenIsRemade: Apple's 403 ExpiredProviderToken makes a new token at once and sends the push once
// more with it; the new one stays in use.
func TestExpiredProviderTokenIsRemade(t *testing.T) {
	r := newRig(t)
	require.NoError(t, r.c.Send(context.Background(), alert()).Err)
	r.clock.Advance(time.Second) // a new token differs by its iat
	r.fake.Then(apnstest.Reply{Status: http.StatusForbidden, Reason: "ExpiredProviderToken"})
	res := r.c.Send(context.Background(), alert())
	require.Equal(t, http.StatusOK, res.Status)
	reqs := r.fake.Requests()
	require.Len(t, reqs, 3)
	require.Equal(t, bearer(t, reqs[0]), bearer(t, reqs[1]))
	require.NotEqual(t, bearer(t, reqs[1]), bearer(t, reqs[2]))
	require.NoError(t, r.c.Send(context.Background(), alert()).Err)
	require.Equal(t, bearer(t, reqs[2]), bearer(t, r.fake.Requests()[3]))

	// Twice expired: Apple's answer comes back as it is, after one more try only.
	r.clock.Advance(time.Second)
	r.fake.Answer(http.StatusForbidden, "ExpiredProviderToken")
	res = r.c.Send(context.Background(), alert())
	require.Equal(t, http.StatusForbidden, res.Status)
	require.Equal(t, "ExpiredProviderToken", res.Reason)
	require.Len(t, r.fake.Requests(), 6)
}

// TestADeadConnectionIsTriedOnceMore: a request that fails in the connection itself within RetryWithin goes once more
// on a new connection; once only, and not when it took longer to fail.
func TestADeadConnectionIsTriedOnceMore(t *testing.T) {
	r := newRig(t)
	r.fake.DropConnections(1)
	res := r.c.Send(context.Background(), alert())
	require.NoError(t, res.Err)
	require.Equal(t, http.StatusOK, res.Status)
	require.Len(t, r.fake.Requests(), 1)

	r = newRig(t)
	r.fake.DropConnections(2)
	res = r.c.Send(context.Background(), alert())
	require.Error(t, res.Err)
	require.Zero(t, res.Status)
	require.NotContains(t, res.Err.Error(), tok)
	require.Empty(t, r.fake.Requests())

	r = newRig(t)
	r.c.RetryWithin = 0 // every failure took "too long"
	r.fake.DropConnections(1)
	require.Error(t, r.c.Send(context.Background(), alert()).Err)
	require.Empty(t, r.fake.Requests())
	require.NoError(t, r.c.Send(context.Background(), alert()).Err, "the next push goes on a new connection")
}

// TestUnreachableIsAnErrorWithoutTheToken: no connection at all; the error never holds the token.
func TestUnreachableIsAnErrorWithoutTheToken(t *testing.T) {
	c := apns.New(newKey(t), "ABCDE12345", "TEAM123456")
	c.Hosts = map[string]string{"production": "https://127.0.0.1:1"}
	res := c.Send(context.Background(), alert())
	require.Error(t, res.Err)
	require.Zero(t, res.Status)
	require.NotContains(t, res.Err.Error(), tok)
}

// TestKeyRefused: only a 403 whose reason is about the key itself; a 403 about the key's environment is EnvRefused.
func TestKeyRefused(t *testing.T) {
	// ExpiredProviderToken reaches a caller only after a fresh token was refused too: the relay's clock is wrong.
	for _, reason := range []string{"InvalidProviderToken", "MissingProviderToken", "BadCertificate",
		"ExpiredProviderToken"} {
		res := apns.Result{Status: http.StatusForbidden, Reason: reason}
		require.True(t, res.KeyRefused(), reason)
		require.False(t, res.EnvRefused(), reason)
	}
	for _, reason := range []string{"BadEnvironmentKeyIdInToken", "BadCertificateEnvironment"} {
		res := apns.Result{Status: http.StatusForbidden, Reason: reason}
		require.True(t, res.EnvRefused(), reason)
		require.False(t, res.KeyRefused(), reason, "an environment the key does not serve is not a broken key")
	}
	for _, res := range []apns.Result{
		{Status: http.StatusForbidden, Reason: "Forbidden"}, {Status: http.StatusGone, Reason: "Unregistered"},
		{Status: http.StatusBadRequest, Reason: "BadCertificate"}, {Status: http.StatusOK},
		{Status: http.StatusBadRequest, Reason: "BadEnvironmentKeyIdInToken"}} {
		require.False(t, res.KeyRefused(), "%+v", res)
		require.False(t, res.EnvRefused(), "%+v", res)
	}
}
