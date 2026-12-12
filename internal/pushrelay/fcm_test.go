package pushrelay

import (
	"encoding/json"
	"net/http"
	nethttptest "net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/pushrelay/fcm/fcmtest"
)

const (
	androidApp = "com.example.family_hub"
	fcmTok     = "fGcmTokenAAAA:APA91bH-ExampleTokenOfAnAppInstall_0123456789"
)

// withFCM gives the rig's relay an FCM client of a fake, for androidApp; apple false takes Apple away.
func (r *rig) withFCM(apple bool) *fcmtest.Server {
	r.t.Helper()
	f := fcmtest.New(r.t)
	c := f.Client()
	c.Now = r.clock.Now
	r.cfg.FCM, r.cfg.FCMApps = c, []string{androidApp}
	if !apple {
		r.cfg.APNs = nil
	}
	r.restart()
	return f
}

// fcmCall is an Android call as the hub sends it: no env, no collapse id, no id, a ring of 45 s. n makes the request
// one of its own, so that the replay rule does not refuse it.
func fcmCall(tok string, n int64) SendRequest {
	return SendRequest{Service: ServiceFCM, Token: tok, PushType: PushVoIP, Topic: androidApp, Priority: 10,
		Expiration: 1_800_000_045 + n, Payload: voipJSON(deviceID, sealed)}
}

// TestFCMPush: a signed FCM push goes to FCM as a data message with the hub's r and s only, high priority, a TTL to
// the end of its expiration and restricted to the app; FCM's answer comes back as it is, its error code the reason.
// GET /v1/info names the Android apps. The log holds neither the token nor the payload.
func TestFCMPush(t *testing.T) {
	r := newRig(t)
	f := r.withFCM(true)
	h := newHub(t)
	status, ans, ref := r.push(h, fcmCall(fcmTok, 0))
	require.Equal(t, http.StatusOK, status, "%+v", ref)
	assert.Equal(t, Answer{Status: http.StatusOK}, ans)
	msgs := f.Messages()
	require.Len(t, msgs, 1)
	m := msgs[0]
	assert.Equal(t, fcmTok, m.Token, "as the app got it, not lowercased")
	assert.Equal(t, map[string]string{"r": deviceID, "s": sealed}, m.Data)
	assert.Equal(t, "high", m.Android.Priority)
	assert.Equal(t, "45s", m.Android.TTL)
	assert.Equal(t, androidApp, m.Android.RestrictedPackageName)
	assert.Empty(t, r.apns.Requests(), "nothing to Apple")

	alertReq := fcmCall(fcmTok, 1)
	alertReq.PushType, alertReq.Expiration = PushAlert, 0
	f.Answer(fcmtest.Reply{Status: http.StatusNotFound, ErrorCode: "UNREGISTERED", Status2: "NOT_FOUND"})
	status, ans, _ = r.push(h, alertReq)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, Answer{Status: http.StatusNotFound, Reason: "UNREGISTERED"}, ans)
	assert.Equal(t, "0s", f.Messages()[1].Android.TTL, "no expiration: at once or never")
	far := fcmCall(fcmTok, 2)
	far.Expiration = 1_800_000_000 + 7*24*3600
	status, _, _ = r.push(h, far)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "86400s", f.Messages()[2].Android.TTL, "at most a day")

	var info Info
	require.NoError(t, json.Unmarshal([]byte(r.info()), &info))
	assert.Equal(t, []string{androidApp}, info.FCM)
	assert.NotEmpty(t, info.Topics, "Apple's too")

	logs := r.logs.String()
	assert.NotContains(t, logs, fcmTok)
	assert.NotContains(t, logs, sealed)
	assert.Contains(t, logs, `"service":"fcm"`)
}

// TestFCMRules: what an FCM push may be; each refusal is the relay's own and reaches no one.
func TestFCMRules(t *testing.T) {
	r := newRig(t)
	f := r.withFCM(true)
	h := newHub(t)
	// Standard base64 comes in steps of 4: with this r and the two keys, 4076 characters of s fit FCM's 4096, 4080 do
	// not.
	require.Equal(t, 4095, FCMDataSize(deviceID, strings.Repeat("A", 4076)))
	big := strings.Repeat("A", 4080)
	for name, tc := range map[string]struct {
		change func(*SendRequest)
		status int
		code   string
	}{
		"another app":    {func(q *SendRequest) { q.Topic = "com.example.other" }, 403, RefusedTopic},
		"an env":         {func(q *SendRequest) { q.Env = EnvProduction }, 400, RefusedBadRequest},
		"a collapse id":  {func(q *SendRequest) { q.CollapseID = "ntf_1" }, 400, RefusedBadRequest},
		"an id":          {func(q *SendRequest) { q.ID = pushID() }, 400, RefusedBadRequest},
		"a short token":  {func(q *SendRequest) { q.Token = "short" }, 400, RefusedBadRequest},
		"a token with /": {func(q *SendRequest) { q.Token = fcmTok + "/x" }, 400, RefusedBadRequest},
		"a long token":   {func(q *SendRequest) { q.Token = strings.Repeat("a", 1025) }, 400, RefusedBadRequest},
		"a push type":    {func(q *SendRequest) { q.PushType = "background" }, 400, RefusedBadRequest},
		"a priority":     {func(q *SendRequest) { q.Priority = 1 }, 400, RefusedBadRequest},
		"an aps":         {func(q *SendRequest) { q.Payload = alertJSON("active", deviceID, sealed) }, 400, RefusedBadRequest},
		"an extra key": {func(q *SendRequest) {
			q.Payload = json.RawMessage(`{"r":"` + deviceID + `","s":"` + sealed + `","x":"1"}`)
		}, 400, RefusedBadRequest},
		"over 4096":         {func(q *SendRequest) { q.Payload = voipJSON(deviceID, big) }, 413, RefusedTooLarge},
		"a service unknown": {func(q *SendRequest) { q.Service = "wns" }, 400, RefusedBadRequest},
	} {
		q := fcmCall(fcmTok, 100)
		tc.change(&q)
		status, _, ref := r.push(h, q)
		assert.Equal(t, tc.status, status, name)
		assert.Equal(t, tc.code, ref.Error, name)
	}
	assert.Empty(t, f.Messages())

	// At FCM's limit exactly, it goes.
	fits := strings.Repeat("A", 4076)
	q := fcmCall(fcmTok, 200)
	q.Payload = voipJSON(deviceID, fits)
	status, _, ref := r.push(h, q)
	assert.Equal(t, http.StatusOK, status, "%+v", ref)
}

// TestFCMRefusals: Google refusing the service account is the relay's refused (the hub pauses); FCM out of reach is
// fcm_unreachable; neither holds the token.
func TestFCMRefusals(t *testing.T) {
	r := newRig(t)
	f := r.withFCM(true)
	h := newHub(t)
	f.RefuseTokens(http.StatusBadRequest, 1)
	status, _, ref := r.push(h, fcmCall(fcmTok, 0))
	assert.Equal(t, http.StatusBadGateway, status)
	assert.Equal(t, RefusedKey, ref.Error)
	assert.Contains(t, ref.Words, "invalid_grant")

	f.Answer(fcmtest.Reply{Status: http.StatusForbidden, Status2: "PERMISSION_DENIED"})
	status, _, ref = r.push(h, fcmCall(fcmTok, 1))
	assert.Equal(t, http.StatusBadGateway, status)
	assert.Equal(t, RefusedKey, ref.Error)

	f.Answer(fcmtest.Reply{Status: http.StatusForbidden, ErrorCode: "SENDER_ID_MISMATCH", Status2: "PERMISSION_DENIED"})
	status, ans, _ := r.push(h, fcmCall(fcmTok, 2))
	assert.Equal(t, http.StatusOK, status, "one token's answer")
	assert.Equal(t, "SENDER_ID_MISMATCH", ans.Reason)

	r.cfg.FCM.BaseURL = "http://127.0.0.1:1"
	status, _, ref = r.push(h, fcmCall(fcmTok, 3))
	assert.Equal(t, http.StatusBadGateway, status)
	assert.Equal(t, RefusedFCMUnreachable, ref.Error)
	assert.NotContains(t, r.logs.String(), fcmTok)
}

// TestFCMOnlyAndAPNsOnly: a relay may hold one service alone; a push to the other is refused before anyone is asked,
// and GET /v1/info lists only what it serves.
func TestFCMOnlyAndAPNsOnly(t *testing.T) {
	r := newRig(t)
	f := r.withFCM(false)
	h := newHub(t)
	status, _, ref := r.push(h, voip(token(1)))
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, RefusedEnv, ref.Error)
	status, _, _ = r.push(h, fcmCall(fcmTok, 0))
	assert.Equal(t, http.StatusOK, status)
	require.Len(t, f.Messages(), 1)
	var info Info
	require.NoError(t, json.Unmarshal([]byte(r.info()), &info))
	assert.Empty(t, info.Topics)
	assert.Empty(t, info.Envs)
	assert.Equal(t, []string{androidApp}, info.FCM)

	a := newRig(t)
	status, _, ref = a.push(h, fcmCall(fcmTok, 1))
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, RefusedTopic, ref.Error)

	_, err := NewServer(Config{})
	assert.Error(t, err, "neither")
	_, err = NewServer(Config{FCM: f.Client()})
	assert.Error(t, err, "FCM without its apps")
	_, err = NewServer(Config{FCM: f.Client(), FCMApps: []string{"com.example-app.x"}})
	assert.Error(t, err, "not an applicationId")
}

// TestFCMLimits: an FCM push counts against the same buckets as Apple's of its push type, per hub and token: a hub's
// share of one install's calls is 10 at once.
func TestFCMLimits(t *testing.T) {
	r := newRig(t)
	r.withFCM(true)
	h := newHub(t)
	for i := range 10 {
		status, _, ref := r.push(h, fcmCall(fcmTok, int64(i)))
		require.Equal(t, http.StatusOK, status, "%d: %+v", i, ref)
	}
	status, _, ref := r.push(h, fcmCall(fcmTok, 10))
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, RefusedRateLimited, ref.Error)
	status, _, _ = r.push(h, fcmCall(strings.Replace(fcmTok, "AAAA", "BBBB", 1), 11))
	assert.Equal(t, http.StatusOK, status, "another install has its own")
}

// info is the body of GET /v1/info on the rig's relay.
func (r *rig) info() string {
	r.t.Helper()
	w := nethttptest.NewRecorder()
	r.s.Handler().ServeHTTP(w, nethttptest.NewRequest(http.MethodGet, InfoPath, nil))
	require.Equal(r.t, http.StatusOK, w.Code)
	return w.Body.String()
}
