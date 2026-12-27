package fcm_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/pushrelay/fcm"
	"github.com/devXpro/family-hub/internal/pushrelay/fcm/fcmtest"
)

const token = "fGcmTokenAAAA:APA91bH-ExampleTokenOfAnAppInstall_0123456789" //nolint:gosec // G101: a made-up FCM token

func request() fcm.Request {
	return fcm.Request{Token: token, Package: "com.example.family_hub", Priority: 10, TTL: 45 * time.Second,
		Data: map[string]string{"r": "dAlice-Android-00001", "s": "c2VhbGVk"}}
}

// TestSend: one message, the data payload as given, high priority, the TTL in seconds, restricted to the app; the
// access token is fetched with a signed assertion for Google's scope and reused.
func TestSend(t *testing.T) {
	f := fcmtest.New(t)
	c := f.Client()
	res := c.Send(context.Background(), request())
	require.NoError(t, res.Err)
	assert.Equal(t, http.StatusOK, res.Status)
	assert.False(t, res.KeyRefused())
	res = c.Send(context.Background(), request())
	require.Equal(t, http.StatusOK, res.Status)
	assert.Equal(t, 1, f.Tokens(), "the access token is reused")
	assert.Equal(t, f.URL()+"/token", f.Audience())

	msgs := f.Messages()
	require.Len(t, msgs, 2)
	m := msgs[0]
	assert.Equal(t, "/v1/projects/"+fcmtest.Project+"/messages:send", m.Path)
	assert.Equal(t, "Bearer ya29.fake-1", m.Auth)
	assert.Equal(t, token, m.Token)
	assert.Equal(t, map[string]string{"r": "dAlice-Android-00001", "s": "c2VhbGVk"}, m.Data)
	assert.Equal(t, "high", m.Android.Priority)
	assert.Equal(t, "45s", m.Android.TTL)
	assert.Equal(t, "com.example.family_hub", m.Android.RestrictedPackageName)
	var raw map[string]map[string]any
	require.NoError(t, json.Unmarshal(m.Raw, &raw))
	assert.Len(t, raw["message"], 3, "token, data and android only: no notification, no collapse key")

	req := request()
	req.Priority, req.TTL = 5, -time.Second
	c.Send(context.Background(), req)
	m = f.Messages()[2]
	assert.Equal(t, "normal", m.Android.Priority)
	assert.Equal(t, "0s", m.Android.TTL, "at once or never")
	req.TTL = 60 * 24 * time.Hour
	c.Send(context.Background(), req)
	assert.Equal(t, "2419200s", f.Messages()[3].Android.TTL, "at most four weeks")
}

// TestAccessTokenRenewed: a token near its end is fetched again; a 401 forgets the token and sends once more with a
// new one; a 401 to a fresh token is the account's refusal.
func TestAccessTokenRenewed(t *testing.T) {
	f := fcmtest.New(t)
	c := f.Client()
	now := time.Now()
	c.Now = func() time.Time { return now }
	require.Equal(t, http.StatusOK, c.Send(context.Background(), request()).Status)
	now = now.Add(55 * time.Minute) // past expires_in less the margin
	require.Equal(t, http.StatusOK, c.Send(context.Background(), request()).Status)
	assert.Equal(t, 2, f.Tokens())

	f.Revoke()
	res := c.Send(context.Background(), request())
	assert.Equal(t, http.StatusOK, res.Status, "sent again with a new token")
	assert.Equal(t, 3, f.Tokens())

	f.Answer(fcmtest.Reply{Status: http.StatusUnauthorized, Status2: "UNAUTHENTICATED"},
		fcmtest.Reply{Status: http.StatusUnauthorized, Status2: "UNAUTHENTICATED"})
	res = c.Send(context.Background(), request())
	assert.Equal(t, http.StatusUnauthorized, res.Status)
	assert.True(t, res.KeyRefused())
}

// TestConcurrentSends: sends in parallel share one token exchange.
func TestConcurrentSends(t *testing.T) {
	f := fcmtest.New(t)
	c := f.Client()
	var wg sync.WaitGroup
	statuses := make([]int, 20)
	for i := range statuses {
		wg.Go(func() { statuses[i] = c.Send(context.Background(), request()).Status })
	}
	wg.Wait()
	for _, s := range statuses {
		assert.Equal(t, http.StatusOK, s)
	}
	assert.Equal(t, 1, f.Tokens())
}

// TestAnswers: FCM's error code comes back as the reason; only the account's own refusals are KeyRefused.
func TestAnswers(t *testing.T) {
	f := fcmtest.New(t)
	c := f.Client()
	for _, tc := range []struct {
		reply   fcmtest.Reply
		reason  string
		refused bool
	}{
		{fcmtest.Reply{Status: 404, ErrorCode: "UNREGISTERED", Status2: "NOT_FOUND"}, "UNREGISTERED", false},
		{fcmtest.Reply{Status: 403, ErrorCode: "SENDER_ID_MISMATCH", Status2: "PERMISSION_DENIED"}, "SENDER_ID_MISMATCH", false},
		{fcmtest.Reply{Status: 400, ErrorCode: "INVALID_ARGUMENT", Status2: "INVALID_ARGUMENT"}, "INVALID_ARGUMENT", false},
		{fcmtest.Reply{Status: 429, ErrorCode: "QUOTA_EXCEEDED", Status2: "RESOURCE_EXHAUSTED"}, "QUOTA_EXCEEDED", false},
		{fcmtest.Reply{Status: 503, ErrorCode: "UNAVAILABLE", Status2: "UNAVAILABLE"}, "UNAVAILABLE", false},
		{fcmtest.Reply{Status: 403, Status2: "PERMISSION_DENIED"}, "PERMISSION_DENIED", true},
		{fcmtest.Reply{Status: 500, Status2: "bad \n status"}, "", false},
	} {
		f.Answer(tc.reply)
		res := c.Send(context.Background(), request())
		require.NoError(t, res.Err)
		assert.Equal(t, tc.reply.Status, res.Status, tc.reason)
		assert.Equal(t, tc.reason, res.Reason)
		assert.Equal(t, tc.refused, res.KeyRefused(), tc.reason)
	}
}

// TestTokenEndpointRefuses: an assertion Google refuses is the account's refusal, never sent twice; a token endpoint
// that cannot be reached is an error that holds no token.
func TestTokenEndpointRefuses(t *testing.T) {
	f := fcmtest.New(t)
	c := f.Client()
	f.RefuseTokens(http.StatusBadRequest, 1)
	res := c.Send(context.Background(), request())
	assert.True(t, res.KeyRefused())
	assert.Equal(t, "invalid_grant", res.Reason)
	assert.Empty(t, f.Messages())
	assert.Equal(t, http.StatusOK, c.Send(context.Background(), request()).Status, "a new assertion next time")

	c = f.Client()
	c.TokenURL = "http://127.0.0.1:1/token"
	res = c.Send(context.Background(), request())
	require.Error(t, res.Err)
	assert.False(t, res.KeyRefused())
	assert.NotContains(t, res.Err.Error(), token)
}

// TestLoadCredentials: a service account key is a JSON file of the process's own user, mode 0400 or 0600, with a
// project id, an e-mail and an RSA key of 2048 bits or more; anything else is refused with a line about the file,
// never a line of it.
func TestLoadCredentials(t *testing.T) {
	f := fcmtest.New(t)
	dir := t.TempDir()
	path := f.KeyFile(t, dir)
	got, err := fcm.LoadCredentials(path)
	require.NoError(t, err)
	want := f.Credentials()
	assert.Equal(t, want.ProjectID, got.ProjectID)
	assert.Equal(t, want.ClientEmail, got.ClientEmail)
	assert.Equal(t, want.KeyID, got.KeyID)
	assert.True(t, got.Key.Equal(want.Key))
	require.NoError(t, os.Chmod(path, 0o400))
	_, err = fcm.LoadCredentials(path)
	require.NoError(t, err, "mode 0400")

	raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temp dir
	require.NoError(t, err)
	var good map[string]string
	require.NoError(t, json.Unmarshal(raw, &good))
	variant := func(name string, change func(map[string]string)) string {
		m := map[string]string{}
		for k, v := range good {
			m[k] = v
		}
		change(m)
		b, err := json.Marshal(m)
		require.NoError(t, err)
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, b, 0o600))
		return p
	}
	small, err := rsa.GenerateKey(rand.Reader, 1024) //nolint:gosec // G403: the test of a key too small
	require.NoError(t, err)
	smallDER, _ := x509.MarshalPKCS8PrivateKey(small)
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecDER, _ := x509.MarshalPKCS8PrivateKey(ec)
	pemOf := func(der []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	}
	write := func(name, body string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(body), mode)) //nolint:gosec // G703: the test's own temp dir
		require.NoError(t, os.Chmod(p, mode))
		return p
	}
	for name, tc := range map[string]struct {
		path string
		want string
	}{
		"open to the group": {write("group.json", string(raw), 0o640), "chmod 400"},
		"executable":        {write("exec.json", string(raw), 0o700), "has mode 0700"},
		"missing":           {filepath.Join(dir, "missing.json"), "no such file"},
		"a directory":       {dir, "not a regular file"},
		"not JSON":          {write("text.json", "SECRETMARKER", 0o600), "not JSON"},
		"far too much":      {write("big.json", strings.Repeat("x", 16<<10+1), 0o600), "not a service account key"},
		"another type":      {variant("user.json", func(m map[string]string) { m["type"] = "authorized_user" }), "not a service account"},
		"no project":        {variant("noproj.json", func(m map[string]string) { m["project_id"] = "" }), "no project id"},
		"no e-mail":         {variant("nomail.json", func(m map[string]string) { m["client_email"] = "x" }), "e-mail"},
		"a bad key id":      {variant("kid.json", func(m map[string]string) { m["private_key_id"] = "a b" }), "key id"},
		"not PEM":           {variant("nopem.json", func(m map[string]string) { m["private_key"] = "SECRETMARKER" }), "not PEM"},
		"an EC key":         {variant("ec.json", func(m map[string]string) { m["private_key"] = pemOf(ecDER) }), "not an RSA key"},
		"a small RSA key":   {variant("small.json", func(m map[string]string) { m["private_key"] = pemOf(smallDER) }), "2048 bits"},
	} {
		_, err := fcm.LoadCredentials(tc.path)
		require.ErrorContains(t, err, tc.want, name)
		require.NotContains(t, err.Error(), "SECRETMARKER", name)
		require.NotContains(t, err.Error(), "PRIVATE KEY", name)
	}
}
