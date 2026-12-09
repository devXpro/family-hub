package pushrelay

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/pushrelay/apns"
	"github.com/devXpro/family-hub/internal/pushrelay/apns/apnstest"
)

// testClock is a clock a test moves.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// syncBuf is a log destination that several goroutines may write at once.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) Sync() error { return nil }

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// testHub is a hub's identity: its key pair.
type testHub struct{ key ed25519.PrivateKey }

func newHub(t testing.TB) testHub {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	return testHub{key: key}
}

func (h testHub) pub() ed25519.PublicKey {
	pub, _ := h.key.Public().(ed25519.PublicKey)
	return pub
}

func (h testHub) sign(m []byte) []byte { return ed25519.Sign(h.key, m) }

const (
	alertTopic = "com.devxpro.familyhub"
	voipTopic  = "com.devxpro.familyhub.voip"
	sealed     = "U0VBTEVEUEFZTE9BRA==" // a marker of the payload that no log may hold: standard base64, as the hub seals
	deviceID   = "dev1-Abcdefgh_123"     // a hub's device id, r
)

// alertJSON is an alert payload exactly as the hub makes it.
func alertJSON(level, r, s string) json.RawMessage {
	return json.RawMessage(`{"aps":{"alert":{"title-loc-key":"PUSH_TITLE","loc-key":"PUSH_BODY"},"sound":"default",` +
		`"mutable-content":1,"interruption-level":"` + level + `"},"r":"` + r + `","s":"` + s + `"}`)
}

// voipJSON is a VoIP payload exactly as the hub makes it.
func voipJSON(r, s string) json.RawMessage { return json.RawMessage(`{"r":"` + r + `","s":"` + s + `"}`) }

// rig is a relay whose Apple is the fake and whose clock a test moves.
type rig struct {
	t     testing.TB
	s     *Server
	apns  *apnstest.Server
	clock *testClock
	logs  *syncBuf
	cfg   Config
	from  string // the connection's address ("": httptest's)
	hdr   http.Header
}

func newRig(t testing.TB) *rig {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	r := &rig{t: t, apns: apnstest.New(t), clock: &testClock{now: time.Unix(1_800_000_000, 0)}, logs: &syncBuf{}}
	c := apns.New(key, "ABCDE12345", "TEAM123456")
	c.Now = r.clock.Now
	r.apns.Use(t, c)
	core := zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), r.logs, zapcore.DebugLevel)
	r.cfg = Config{APNs: c, Version: "1.2.3", Log: zap.New(core), Now: r.clock.Now}
	r.restart()
	return r
}

// restart makes the relay again from r.cfg, with empty limits. Every address starts with its whole burst, so that the
// tests of other rules need not wait for one to grow; TestNewAddressesStartSmall tests the real start.
func (r *rig) restart() {
	r.t.Helper()
	s, err := NewServer(r.cfg)
	require.NoError(r.t, err)
	s.perAddr.start, s.per48.start = s.perAddr.burst, s.per48.burst
	r.s = s
}

// token is a device token of the tests'.
func token(n int) string { return fmt.Sprintf("%064x", n) }

// pushes numbers the fixtures' apns-ids: no two pushes of a test are the same request, as no two of a hub's are (it
// seals each one with a new nonce), so that the relay's replay rule does not refuse them.
var pushes atomic.Int64

func pushID() string { return fmt.Sprintf("0f8fad5b-d9cb-469f-a165-%012x", pushes.Add(1)) }

func voip(tok string) SendRequest {
	return SendRequest{Token: tok, Env: EnvProduction, PushType: PushVoIP, Topic: voipTopic, Priority: 10,
		Expiration: 1_800_000_045, ID: pushID(),
		Payload: voipJSON(deviceID, sealed)}
}

func alert(tok string) SendRequest {
	return SendRequest{Token: tok, Env: EnvProduction, PushType: PushAlert, Topic: alertTopic, Priority: 10,
		CollapseID: "notes", ID: pushID(), Payload: alertJSON("active", deviceID, sealed)}
}

// post sends body to the relay with this Authorization and returns the response.
func (r *rig) post(path string, body []byte, auth string) *httptest.ResponseRecorder {
	r.t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	for k, v := range r.hdr {
		req.Header[k] = v
	}
	if r.from != "" {
		req.RemoteAddr = r.from
	}
	w := httptest.NewRecorder()
	r.s.Handler().ServeHTTP(w, req)
	return w
}

// signed sends a push signed by h now.
func (r *rig) signed(h testHub, in SendRequest) *httptest.ResponseRecorder {
	r.t.Helper()
	body, err := json.Marshal(in)
	require.NoError(r.t, err)
	return r.post(SendPath, body, Authorization(h.pub(), h.sign, http.MethodPost, SendPath, body, r.clock.Now()))
}

// push sends a push signed by h now and returns the status and the answer or the refusal.
func (r *rig) push(h testHub, in SendRequest) (int, Answer, Refusal) {
	r.t.Helper()
	w := r.signed(h, in)
	var a Answer
	var f Refusal
	if w.Code == http.StatusOK {
		require.NoError(r.t, json.Unmarshal(w.Body.Bytes(), &a), w.Body.String())
	} else {
		require.NoError(r.t, json.Unmarshal(w.Body.Bytes(), &f), w.Body.String())
		require.NotEmpty(r.t, f.Error, w.Body.String())
	}
	return w.Code, a, f
}

// TestAPushGoesToAppleAndComesBackWithItsAnswer: a signed push goes to Apple as it came (the token's path, the
// headers, the payload untouched), and the relay answers 200 with Apple's answer, a 4xx or a 410 included.
func TestAPushGoesToAppleAndComesBackWithItsAnswer(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	in := voip(strings.ToUpper(token(1)))
	status, answer, _ := r.push(h, in)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, Answer{Status: http.StatusOK, APNsID: in.ID}, answer)
	reqs := r.apns.Requests()
	require.Len(t, reqs, 1)
	got := reqs[0]
	require.Equal(t, "/3/device/"+token(1), got.Path, "the token goes lowercase")
	require.Equal(t, string(in.Payload), string(got.Body))
	for header, want := range map[string]string{"apns-push-type": "voip", "apns-topic": voipTopic, "apns-priority": "10",
		"apns-expiration": "1800000045", "apns-id": in.ID} {
		require.Equal(t, want, got.Header.Get(header), header)
	}
	require.Empty(t, got.Header.Values("apns-collapse-id"))

	status, _, _ = r.push(h, alert(token(2)))
	require.Equal(t, http.StatusOK, status)
	got = r.apns.Requests()[1]
	require.Equal(t, "alert", got.Header.Get("apns-push-type"))
	require.Equal(t, alertTopic, got.Header.Get("apns-topic"))
	require.Equal(t, "notes", got.Header.Get("apns-collapse-id"))
	require.Equal(t, "0", got.Header.Get("apns-expiration"))

	for _, tc := range []apnstest.Reply{{Status: http.StatusGone, Reason: "Unregistered"},
		{Status: http.StatusBadRequest, Reason: "BadDeviceToken"}, {Status: http.StatusBadRequest, Reason: "DeviceTokenNotForTopic"},
		{Status: http.StatusForbidden, Reason: "Forbidden"}, {Status: http.StatusTooManyRequests, Reason: "TooManyRequests"},
		{Status: http.StatusServiceUnavailable, Reason: "ServiceUnavailable"}} {
		r.apns.Answer(tc.Status, tc.Reason)
		status, answer, _ := r.push(h, voip(token(3)))
		require.Equal(t, http.StatusOK, status, tc)
		require.Equal(t, tc.Status, answer.Status, tc)
		require.Equal(t, tc.Reason, answer.Reason, tc)
	}
}

// TestAppleRefusingTheKeyOrOutOfReachIsTheRelaysOwnAnswer: a 403 about the key itself is 502 refused, a 403 about the
// key's environment 403 env, Apple out of reach 502 apns_unreachable; an expired provider token is remade and the push
// goes.
func TestAppleRefusingTheKeyOrOutOfReachIsTheRelaysOwnAnswer(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	for i, reason := range []string{"InvalidProviderToken", "MissingProviderToken", "BadCertificate"} {
		r.apns.Answer(http.StatusForbidden, reason)
		status, _, refusal := r.push(h, voip(token(10+i)))
		require.Equal(t, http.StatusBadGateway, status, reason)
		require.Equal(t, RefusedKey, refusal.Error, reason)
	}
	for i, reason := range []string{"BadEnvironmentKeyIdInToken", "BadCertificateEnvironment"} {
		r.apns.Answer(http.StatusForbidden, reason)
		status, _, refusal := r.push(h, voip(token(20+i)))
		require.Equal(t, http.StatusForbidden, status, reason)
		require.Equal(t, RefusedEnv, refusal.Error, reason, "the key's environment, never refused: the key is fine")
	}

	r.apns.Answer(http.StatusOK, "")
	r.apns.Then(apnstest.Reply{Status: http.StatusForbidden, Reason: "ExpiredProviderToken"})
	status, answer, _ := r.push(h, voip(token(2)))
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, http.StatusOK, answer.Status)

	// Expired again with a fresh token: the relay's clock is wrong, which no hub can wait out push by push.
	r.apns.Answer(http.StatusForbidden, "ExpiredProviderToken")
	status, _, refusal := r.push(h, voip(token(4)))
	require.Equal(t, http.StatusBadGateway, status)
	require.Equal(t, RefusedKey, refusal.Error)
	r.apns.Answer(http.StatusOK, "")

	r.cfg.APNs.Hosts = map[string]string{EnvProduction: "https://127.0.0.1:1", EnvSandbox: "https://127.0.0.1:1"}
	status, _, refusal = r.push(h, voip(token(3)))
	require.Equal(t, http.StatusBadGateway, status)
	require.Equal(t, RefusedUnreachable, refusal.Error)
}

// TestOnlyTheHubsOwnSignatureIsTaken: no signature, another scheme, another key's signature, a body or a path that is
// not the one signed, a time more than 60 s off: 401, and nothing goes to Apple.
func TestOnlyTheHubsOwnSignatureIsTaken(t *testing.T) {
	r := newRig(t)
	h, other := newHub(t), newHub(t)
	body, _ := json.Marshal(voip(token(1)))
	now := r.clock.Now()
	sign := func(signer testHub, method, path string, signed []byte, at time.Time) string {
		return Authorization(h.pub(), signer.sign, method, path, signed, at)
	}
	for name, auth := range map[string]string{
		"none":                 "",
		"another scheme":       strings.Replace(sign(h, http.MethodPost, SendPath, body, now), Scheme+" ", "Bearer ", 1),
		"not three parts":      Scheme + " abc.def",
		"a key too short":      Scheme + " YWJj.1800000000.YWJj",
		"another key's":        sign(other, http.MethodPost, SendPath, body, now),
		"another body":         sign(h, http.MethodPost, SendPath, append(bytes.Clone(body), ' '), now),
		"another path":         sign(h, http.MethodPost, InfoPath, body, now),
		"another method":       sign(h, http.MethodPut, SendPath, body, now),
		"61 s old":             sign(h, http.MethodPost, SendPath, body, now.Add(-61*time.Second)),
		"61 s ahead":           sign(h, http.MethodPost, SendPath, body, now.Add(61*time.Second)),
		"another hub's header": Authorization(other.pub(), other.sign, http.MethodPost, SendPath, []byte("{}"), now),
	} {
		w := r.post(SendPath, body, auth)
		require.Equal(t, http.StatusUnauthorized, w.Code, name)
		require.Contains(t, w.Body.String(), `"unauthorized"`, name)
	}
	for _, at := range []time.Time{now.Add(-59 * time.Second), now.Add(59 * time.Second)} {
		w := r.post(SendPath, body, sign(h, http.MethodPost, SendPath, body, at))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	}
	require.Len(t, r.apns.Requests(), 2, "only the pushes signed in time reach Apple")

	// The relay serves its three paths only.
	w := r.post("/v1/other", body, sign(h, http.MethodPost, "/v1/other", body, now))
	require.Equal(t, http.StatusNotFound, w.Code)
}

// TestEveryRuleOfARequest: each rule of SendRequest is the relay's own refusal, and nothing goes to Apple; the limits
// themselves are taken.
func TestEveryRuleOfARequest(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	payload := func(n int) json.RawMessage { // a JSON object of exactly n bytes
		return json.RawMessage(`{"s":"` + strings.Repeat("A", n-8) + `"}`)
	}
	for name, tc := range map[string]struct {
		in     func() SendRequest
		status int
		code   string
	}{
		"a token not hex":          {func() SendRequest { in := voip("zz" + token(1)[2:]); return in }, 400, RefusedBadRequest},
		"a token of odd length":    {func() SendRequest { return voip(token(1) + "a") }, 400, RefusedBadRequest},
		"a token of 15 bytes":      {func() SendRequest { return voip(strings.Repeat("ab", 15)) }, 400, RefusedBadRequest},
		"a token of 101 bytes":     {func() SendRequest { return voip(strings.Repeat("ab", 101)) }, 400, RefusedBadRequest},
		"no token":                 {func() SendRequest { return voip("") }, 400, RefusedBadRequest},
		"another env":              {func() SendRequest { in := voip(token(1)); in.Env = "staging"; return in }, 400, RefusedBadRequest},
		"another push type":        {func() SendRequest { in := voip(token(1)); in.PushType = "background"; return in }, 400, RefusedBadRequest},
		"another app's topic":      {func() SendRequest { in := voip(token(1)); in.Topic = "com.example.other.voip"; return in }, 403, RefusedTopic},
		"voip to an alert topic":   {func() SendRequest { in := voip(token(1)); in.Topic = alertTopic; return in }, 400, RefusedBadRequest},
		"alert to a voip topic":    {func() SendRequest { in := alert(token(1)); in.Topic = voipTopic; return in }, 400, RefusedBadRequest},
		"a priority of 0":          {func() SendRequest { in := voip(token(1)); in.Priority = 0; return in }, 400, RefusedBadRequest},
		"a priority of 1":          {func() SendRequest { in := voip(token(1)); in.Priority = 1; return in }, 400, RefusedBadRequest},
		"a negative expiration":    {func() SendRequest { in := voip(token(1)); in.Expiration = -1; return in }, 400, RefusedBadRequest},
		"a collapse id of 65":      {func() SendRequest { in := alert(token(1)); in.CollapseID = strings.Repeat("c", 65); return in }, 400, RefusedBadRequest},
		"an id not a UUID":         {func() SendRequest { in := voip(token(1)); in.ID = "push-1"; return in }, 400, RefusedBadRequest},
		"a voip payload of 5121":   {func() SendRequest { in := voip(token(1)); in.Payload = payload(5121); return in }, 413, RefusedTooLarge},
		"an alert payload of 4097": {func() SendRequest { in := alert(token(1)); in.Payload = payload(4097); return in }, 413, RefusedTooLarge},
		"a payload string":         {func() SendRequest { in := voip(token(1)); in.Payload = json.RawMessage(`"text"`); return in }, 400, RefusedBadRequest},
		"a payload array":          {func() SendRequest { in := voip(token(1)); in.Payload = json.RawMessage(`[1]`); return in }, 400, RefusedBadRequest},
		"a payload null":           {func() SendRequest { in := voip(token(1)); in.Payload = json.RawMessage(`null`); return in }, 400, RefusedBadRequest},
		"no payload":               {func() SendRequest { in := voip(token(1)); in.Payload = nil; return in }, 400, RefusedBadRequest},
	} {
		status, _, refusal := r.push(h, tc.in())
		require.Equal(t, tc.status, status, name)
		require.Equal(t, tc.code, refusal.Error, name)
	}

	notJSON := []byte(`{"token":`)
	w := r.post(SendPath, notJSON, Authorization(h.pub(), h.sign, http.MethodPost, SendPath, notJSON, r.clock.Now()))
	require.Equal(t, http.StatusBadRequest, w.Code)
	huge := bytes.Repeat([]byte(" "), MaxRequest+1)
	w = r.post(SendPath, huge, Authorization(h.pub(), h.sign, http.MethodPost, SendPath, huge, r.clock.Now()))
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	require.Contains(t, w.Body.String(), RefusedTooLarge)
	require.Empty(t, r.apns.Requests())

	// At the limits: all taken. The largest VoIP payload: the longest device id and the longest sealed payload; the
	// largest alert: 4096 bytes, its sealed part as long as fits.
	maxAlert := func() json.RawMessage {
		room := 4096 - len(alertJSON("time-sensitive", "", ""))
		sLen := (room - 16) / 4 * 4
		return alertJSON("time-sensitive", strings.Repeat("r", room-sLen), strings.Repeat("A", sLen))
	}()
	require.Len(t, maxAlert, 4096)
	for _, in := range []SendRequest{
		func() SendRequest {
			in := voip(token(1))
			in.Payload = voipJSON(strings.Repeat("r", 64), strings.Repeat("A", MaxSealed))
			return in
		}(),
		func() SendRequest { in := alert(token(1)); in.Payload = maxAlert; return in }(),
		func() SendRequest { in := alert(token(1)); in.CollapseID = strings.Repeat("c", 64); return in }(),
		func() SendRequest { in := alert(token(1)); in.Priority = 5; in.Expiration = 0; in.ID = ""; return in }(),
		voip(strings.Repeat("ab", 16)), voip(strings.Repeat("ab", 100)),
		func() SendRequest {
			in := voip(token(1))
			in.Topic = "com.devxpro.familyhub.watchkitapp.voip"
			return in
		}(),
		func() SendRequest { in := alert(token(1)); in.Topic = "com.devxpro.familyhub.watchkitapp"; return in }(),
	} {
		status, _, refusal := r.push(h, in)
		require.Equal(t, http.StatusOK, status, "%+v", refusal)
	}

	// Topics come from the configuration.
	r.cfg.Topics = []string{"com.example.app", "com.example.app.voip"}
	r.restart()
	status, _, _ := r.push(h, voip(token(1)))
	require.Equal(t, http.StatusForbidden, status)
	in := voip(token(1))
	in.Topic = "com.example.app.voip"
	status, _, _ = r.push(h, in)
	require.Equal(t, http.StatusOK, status)
}

// requireLimited checks a 429 with this Retry-After.
func requireLimited(t *testing.T, w *httptest.ResponseRecorder, retryAfter string) {
	t.Helper()
	require.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
	require.Equal(t, retryAfter, w.Header().Get("Retry-After"))
	require.Contains(t, w.Body.String(), `"rate_limited"`)
}

// TestTheLimits: per address 300 at once then one a second, signed or not; per hub key 200 at once then one every
// 2 s; per device token 20 VoIP pushes at once then one a minute, and 30 alerts at once then one every 30 s; per hub
// key and device token half of that: 10 VoIP pushes then one every 2 minutes, 20 alerts then one a minute.
func TestTheLimits(t *testing.T) {
	t.Run("per address", func(t *testing.T) {
		r := newRig(t)
		for i := range addrBurst { // unsigned: the address pays before the signature is read
			require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, i)
		}
		h := newHub(t)
		requireLimited(t, r.signed(h, voip(token(1))), "1")
		r.from = "198.51.100.7:4000"
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(1))).Code, "another address")
		r.from = ""
		r.clock.Advance(time.Second)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(2))).Code, "a second later")
		requireLimited(t, r.signed(h, voip(token(3))), "1")
	})
	t.Run("per address: IPv6 by /64", func(t *testing.T) {
		r := newRig(t)
		r.from = "[2001:db8:1:2::1]:4000"
		for range addrBurst {
			require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code)
		}
		r.from = "[2001:db8:1:2:ffff::9]:4000"
		requireLimited(t, r.post(SendPath, []byte("{}"), ""), "1")
		r.from = "[2001:db8:1:3::1]:4000"
		require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, "another /64")
	})
	t.Run("per address: behind trusted proxies", func(t *testing.T) {
		r := newRig(t)
		r.cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.229.0.0/24")}
		r.restart()
		r.from = "10.229.0.5:4000"
		r.hdr = http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}
		for range addrBurst {
			require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code)
		}
		requireLimited(t, r.post(SendPath, []byte("{}"), ""), "1")
		r.hdr = http.Header{"Cf-Connecting-Ip": {"203.0.113.6"}}
		require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, "another client")
		r.hdr = http.Header{"X-Forwarded-For": {"203.0.113.5"}}
		requireLimited(t, r.post(SendPath, []byte("{}"), ""), "1")
		// An untrusted peer names nobody but itself.
		r.from = "198.51.100.7:4000"
		r.hdr = http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}}
		require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code)
	})
	t.Run("per hub key", func(t *testing.T) {
		r := newRig(t)
		h := newHub(t)
		for i := range keyBurst {
			require.Equal(t, http.StatusOK, r.signed(h, voip(token(1000+i))).Code, i)
			r.from = fmt.Sprintf("198.51.100.%d:4000", i%200) // keep the per-address limit out of the way
		}
		requireLimited(t, r.signed(h, voip(token(1))), "2")
		require.Equal(t, http.StatusOK, r.signed(newHub(t), voip(token(1))).Code, "another hub")
		r.clock.Advance(2 * time.Second)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(2))).Code, "2 s later")
		requireLimited(t, r.signed(h, voip(token(3))), "2")
	})
	t.Run("per device token", func(t *testing.T) {
		r := newRig(t)
		h1, h2 := newHub(t), newHub(t)
		for i := range voipTokenBurst { // two hubs, each within its own share of the device
			require.Equal(t, http.StatusOK, r.signed([]testHub{h1, h2}[i%2], voip(token(1))).Code, i)
		}
		requireLimited(t, r.signed(newHub(t), voip(token(1))), "60")
		for i := range alertTokenBurst {
			require.Equal(t, http.StatusOK, r.signed([]testHub{h1, h2}[i%2], alert(token(1))).Code, i)
		}
		requireLimited(t, r.signed(newHub(t), alert(token(1))), "30")
		require.Equal(t, http.StatusOK, r.signed(h1, voip(token(2))).Code, "another device")
		r.clock.Advance(time.Minute)
		h3 := newHub(t)
		require.Equal(t, http.StatusOK, r.signed(h3, voip(token(1))).Code, "a minute later")
		requireLimited(t, r.signed(h3, voip(token(1))), "60")
		require.Equal(t, http.StatusOK, r.signed(h3, alert(token(1))).Code)
		require.Equal(t, http.StatusOK, r.signed(h3, alert(token(1))).Code)
		requireLimited(t, r.signed(h3, alert(token(1))), "30")
	})
	t.Run("per hub key and device token", func(t *testing.T) {
		r := newRig(t)
		h := newHub(t)
		for i := range voipPairBurst {
			require.Equal(t, http.StatusOK, r.signed(h, voip(token(1))).Code, i)
		}
		requireLimited(t, r.signed(h, voip(token(1))), "120")
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(2))).Code, "another device")
		require.Equal(t, http.StatusOK, r.signed(newHub(t), voip(token(1))).Code, "another hub")
		for i := range alertPairBurst {
			require.Equal(t, http.StatusOK, r.signed(h, alert(token(1))).Code, i)
		}
		requireLimited(t, r.signed(h, alert(token(1))), "60")
		r.clock.Advance(2 * time.Minute)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(1))).Code, "2 minutes later")
		requireLimited(t, r.signed(h, voip(token(1))), "120")
	})
}

// TestClientIP: CF-Connecting-IP, then the right-most untrusted X-Forwarded-For hop, from a trusted peer only.
func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for name, tc := range map[string]struct {
		peer string
		hdr  http.Header
		want string
	}{
		"untrusted peer":          {"198.51.100.1:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.1"}}, "198.51.100.1"},
		"trusted, CF header":      {"10.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.1"}, "X-Forwarded-For": {"203.0.113.2"}}, "203.0.113.1"},
		"trusted, XFF":            {"10.0.0.1:1", http.Header{"X-Forwarded-For": {"203.0.113.9, 203.0.113.2, 10.0.0.7"}}, "203.0.113.2"},
		"trusted, bad CF, XFF":    {"10.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"nonsense"}, "X-Forwarded-For": {"203.0.113.2"}}, "203.0.113.2"},
		"trusted, bad XFF":        {"10.0.0.1:1", http.Header{"X-Forwarded-For": {"nonsense"}}, "10.0.0.1"},
		"trusted, nothing":        {"10.0.0.1:1", nil, "10.0.0.1"},
		"trusted, IPv4-mapped CF": {"10.0.0.1:1", http.Header{"Cf-Connecting-Ip": {"::ffff:203.0.113.1"}}, "203.0.113.1"},
		"untrusted IPv6 peer":     {"[2001:db8::1]:1", nil, "2001:db8::1"},
	} {
		r := httptest.NewRequest(http.MethodPost, SendPath, nil)
		r.RemoteAddr = tc.peer
		for k, v := range tc.hdr {
			r.Header[k] = v
		}
		require.Equal(t, tc.want, clientIP(r, trusted).String(), name)
	}
	r := httptest.NewRequest(http.MethodPost, SendPath, nil)
	r.RemoteAddr = "[2001:db8:0:1:2:3:4:5]:1"
	require.Equal(t, "2001:db8:0:1::/64", clientKey(r, trusted))
}

// TestTheLogsHoldNoPayloadAndNoWholeToken: one line per push with the tags, the topic, the type and Apple's answer;
// never the payload, the whole token or the hub's whole key.
func TestTheLogsHoldNoPayloadAndNoWholeToken(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	r.apns.Answer(http.StatusGone, "Unregistered")
	_, _, _ = r.push(h, voip(token(7)))
	r.apns.Answer(http.StatusForbidden, "InvalidProviderToken")
	_, _, _ = r.push(h, alert(token(8)))
	in := voip(token(9))
	in.Topic = "com.example.other.voip"
	_, _, _ = r.push(h, in)
	r.cfg.APNs.Hosts = map[string]string{EnvProduction: "https://127.0.0.1:1"}
	_, _, _ = r.push(h, voip(token(10)))

	logs := r.logs.String()
	lines := strings.Split(strings.TrimSpace(logs), "\n")
	require.Len(t, lines, 4, logs)
	var first map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &first))
	tok7, err := hex.DecodeString(token(7))
	require.NoError(t, err)
	for k, want := range map[string]any{"msg": "push", "hub": tag(h.pub()), "token": tag(tok7),
		"topic": voipTopic, "type": "voip", "status": float64(410), "reason": "Unregistered"} {
		require.Equal(t, want, first[k], k)
	}
	require.Contains(t, first, "ts")
	require.Len(t, first["token"], 16)
	for _, secret := range []string{sealed, token(7), token(8), token(9), token(10),
		base64.RawURLEncoding.EncodeToString(h.pub()), base64.StdEncoding.EncodeToString(h.pub())} {
		require.NotContains(t, logs, secret)
	}
}

// TestInfoAndHealth: GET /v1/info says the version, the topics and the environments; GET /healthz answers 200.
func TestInfoAndHealth(t *testing.T) {
	r := newRig(t)
	for path, want := range map[string]string{InfoPath: `{"version":"1.2.3","topics":["com.devxpro.familyhub",` +
		`"com.devxpro.familyhub.voip","com.devxpro.familyhub.watchkitapp","com.devxpro.familyhub.watchkitapp.voip"],` +
		`"envs":["production"]}`,
		HealthPath: "ok\n"} {
		w := httptest.NewRecorder()
		r.s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, w.Code, path)
		require.Equal(t, want, w.Body.String(), path)
	}
	_, err := NewServer(Config{})
	require.Error(t, err)
	_, err = NewServer(Config{APNs: r.cfg.APNs, Topics: []string{}})
	require.Error(t, err)
	_, err = NewServer(Config{APNs: r.cfg.APNs, Envs: []string{}})
	require.Error(t, err)
	_, err = NewServer(Config{APNs: r.cfg.APNs, Envs: []string{EnvProduction, "staging"}})
	require.Error(t, err)
}
