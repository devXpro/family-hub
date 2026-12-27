//go:build integration

package e2e

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/outbox"
)

// The fixture module of the notifications: hello's manifest with alerts, calls and confirmations.
const (
	ringModule = "ring"
	ringBundle = "com.example.familyhub"
)

func ringManifest(t *testing.T) contract.Manifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(), "examples", "hello", "hub-module.yaml"))
	require.NoError(t, err)
	m, err := contract.Parse(raw)
	require.NoError(t, err)
	m.ID, m.Name, m.Description = ringModule, "Ring", "A module that rings"
	m.Notify = []string{contract.NotifyAlert, contract.NotifyCall, contract.NotifyConfirm}
	m.Tab, m.Forms = nil, nil // forms need a tab
	require.Empty(t, contract.Validate(m))
	return m
}

// ringFixture is the module: an outbox in memory, and the results it got, each checked with pkg/contract's verifier.
type ringFixture struct {
	box     *outbox.Memory
	mu      sync.Mutex
	results []contract.NotifyResult
	claims  []contract.IdentityClaims
	erased  []string // the people the hub asked the module to forget
}

func runRingFixture(t *testing.T, jwks, issuer string) (*ringFixture, string) {
	t.Helper()
	f := &ringFixture{box: outbox.NewMemory()}
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: issuer, ModuleID: ringModule})
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	(&outbox.Handler{Store: f.box, Poll: 100 * time.Millisecond}).Register(mux, v)
	mux.Handle("POST "+contract.PathNotifyResult, v.Middleware(contract.ScopeNotify)(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			var res contract.NotifyResult
			if err := json.NewDecoder(r.Body).Decode(&res); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			c, _ := contract.ClaimsFromContext(r.Context())
			f.mu.Lock()
			f.results = append(f.results, res)
			f.claims = append(f.claims, c)
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		})))
	mux.Handle("DELETE "+contract.PathPerson, v.Middleware(contract.ScopeDelete)(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			f.erased = append(f.erased, r.PathValue("person"))
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		})))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

// forgotten lists the people the hub told the module to erase.
func (f *ringFixture) forgotten() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.erased...)
}

func (f *ringFixture) got() ([]contract.NotifyResult, []contract.IdentityClaims) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]contract.NotifyResult(nil), f.results...), append([]contract.IdentityClaims(nil), f.claims...)
}

// fakeRelay is a push relay that checks the hub's signature and answers 200 for Apple.
type fakeRelay struct {
	t    *testing.T
	mu   sync.Mutex
	sent []pushrelay.SendRequest
	// infoReads counts the hub's GET /v1/info.
	infoReads int
	// fcm is the Info's fcm: the Android apps a relay with FCM sends to.
	fcm []string
}

func (r *fakeRelay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method == http.MethodGet && req.URL.Path == pushrelay.InfoPath {
		r.mu.Lock()
		r.infoReads++
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(pushrelay.Info{Version: "test", Topics: []string{ringBundle, ringBundle + ".voip"},
			Envs: []string{pushrelay.EnvProduction}, FCM: r.fcm})
		return
	}
	body, _ := io.ReadAll(req.Body)
	_, err := pushrelay.Verify(req.Header.Get("Authorization"), req.Method, req.URL.Path, body, time.Now())
	if !assert.NoError(r.t, err) || req.URL.Path != pushrelay.SendPath {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var s pushrelay.SendRequest
	require.NoError(r.t, json.Unmarshal(body, &s))
	r.mu.Lock()
	r.sent = append(r.sent, s)
	r.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(pushrelay.Answer{Status: 200, APNsID: "00000000-0000-0000-0000-000000000001"})
}

func (r *fakeRelay) pushes() []pushrelay.SendRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]pushrelay.SendRequest(nil), r.sent...)
}

// TestEndToEndNotify: a module's call reaches the person's phone and is answered, through the real hub: the app
// registers its device with its session; the module writes an outbox item; the hub takes it, seals it for the device
// and sends it through the push relay, which gets a signed request whose payload opens with the device's key only;
// the phone answers with the capability inside; the module gets "answered". Nothing of the call's text, the device's
// key, tokens, secret or capability reaches a log line.
func TestEndToEndNotify(t *testing.T) {
	relay := &fakeRelay{t: t}
	relaySrv := httptest.NewServer(relay)
	t.Cleanup(relaySrv.Close)

	dep := admintest.NewDeployer()
	var fixture *ringFixture
	h := startHubWith(t, map[string]string{
		"FH_PUSH_RELAY":  relaySrv.URL,
		"FH_APP_BUNDLES": "ios:" + ringBundle + ",watchos:" + ringBundle + ".watchkitapp",
	}, fx.Decorate(func(core.Deployer) core.Deployer { return dep }), func(h *hub, cfg config.Config) {
		var upstream string
		fixture, upstream = runRingFixture(t, filepath.Join(cfg.Identity().KeysDir(), "identity.jwks"), h.url)
		dep.SetInfo(deployapi.ModuleInfo{ID: ringModule, Repo: "github.com/example/ring", Path: "app",
			Commit: strings.Repeat("ef", 20), State: string(core.ModuleRunning), Upstream: upstream,
			Manifest: ringManifest(t), Since: time.Now().UTC()})
	})

	// The discovery document offers pushes.
	phone := h.appClient()
	code, raw := phone.do(http.MethodGet, "/.well-known/family-hub", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"push":true`)
	assert.Contains(t, string(raw), `"watch_alerts":true`, "the hub says it sends a watch's alerts too")

	// Alice signs in with the app (the session in the header) and switches the module on.
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	code, raw = phone.do(http.MethodPost, "/api/auth/register/begin",
		map[string]string{"token": setup, "name": "Alice", "account_name": "Example Family"})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	require.NoError(t, json.Unmarshal(raw, &begun))
	d := h.device()
	opts, err := virtualwebauthn.ParseAttestationOptions(string(begun.Options))
	require.NoError(t, err)
	d.auth.Options.UserHandle = []byte(opts.UserID)
	cred := virtualwebauthn.CreateAttestationResponse(d.rp, d.auth, d.cred, *opts)
	code, raw = phone.do(http.MethodPost, "/api/auth/register/finish",
		map[string]any{"credential": json.RawMessage(cred), "session_transport": "header"})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var signed struct {
		Session struct {
			Token string `json:"token"`
		} `json:"session"`
		signedIn
	}
	require.NoError(t, json.Unmarshal(raw, &signed))
	phone.token = signed.Session.Token
	h.secret(phone.token)
	acc, person := signed.Account.ID, signed.Person.ID
	require.NotEmpty(t, acc)
	code, raw = phone.do(http.MethodPut, "/api/admin/modules/"+ringModule+"/visibility",
		map[string]any{"all": true, "accounts": []string{}})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	code, raw = phone.do(http.MethodPost, "/api/account/modules/"+ringModule+"/enable", nil)
	require.Equal(t, http.StatusNoContent, code, "%s", raw)

	// The app registers its iPhone with a seal key it made.
	sealKey := make([]byte, 32)
	_, _ = rand.Read(sealKey)
	h.secret(base64.StdEncoding.EncodeToString(sealKey))
	const deviceID = "dAlice-iPhone-e2e-0001"
	voip, alert := strings.Repeat("a1", 32), strings.Repeat("b2", 32)
	h.secret(voip)
	h.secret(alert)
	// A development build (sandbox) is refused: the relay serves production only.
	code, raw = phone.do(http.MethodPut, "/api/me/devices/"+deviceID, map[string]any{"platform": "ios",
		"bundle": ringBundle, "env": "sandbox", "voip_token": voip, "alert_token": alert,
		"seal_key": base64.StdEncoding.EncodeToString(sealKey), "name": "iPhone"})
	require.Equal(t, http.StatusConflict, code, "%s", raw)
	assert.Contains(t, string(raw), `"error":"env_unsupported"`)
	code, raw = phone.do(http.MethodPut, "/api/me/devices/"+deviceID, map[string]any{"platform": "ios",
		"bundle": ringBundle, "env": "production", "voip_token": voip, "alert_token": alert,
		"seal_key": base64.StdEncoding.EncodeToString(sealKey), "name": "iPhone"})
	require.Equal(t, http.StatusCreated, code, "%s", raw)
	var reg struct {
		Secret string `json:"secret"`
	}
	require.NoError(t, json.Unmarshal(raw, &reg))
	h.secret(reg.Secret)
	code, raw = phone.do(http.MethodGet, "/api/me/notify", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"id":"ring","name":"Ring","kinds":["alert","call","confirm"],"alert":true,"call":true,"confirm":true`)
	// The app's own session reads and writes the tab pins too; the ring module has no tab, so there is nothing to pin.
	code, raw = phone.do(http.MethodGet, "/api/me/tabs", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.JSONEq(t, `{"modules":[]}`, string(raw))
	code, _ = phone.do(http.MethodPut, "/api/me/tabs/"+ringModule, map[string]any{"pinned": true})
	assert.Equal(t, http.StatusNotFound, code)
	// A browser-style write without the CSRF header is refused, as every write.
	code, _ = phone.do(http.MethodPatch, "/api/me/devices/"+deviceID, map[string]any{"ring": true},
		"X-Family-Hub", "")
	assert.Equal(t, http.StatusForbidden, code)

	// The module asks for a call.
	marker := "Pills-marker-" + randHex(6)
	h.secret(marker)
	require.NoError(t, fixture.box.Add(contract.OutboxItem{ID: "pills:1", Account: string(acc), Person: string(person),
		Kind: contract.NotifyCall, Title: marker, Speech: "Time for the " + marker,
		CreatedAt: time.Now().UTC().Format(time.RFC3339)}))

	// The relay gets a signed VoIP push for the phone; the payload opens with the device's key.
	var push pushrelay.SendRequest
	require.Eventually(t, func() bool {
		p := relay.pushes()
		if len(p) == 0 {
			return false
		}
		push = p[0]
		return true
	}, 30*time.Second, 50*time.Millisecond, "the push never reached the relay")
	assert.Equal(t, voip, push.Token)
	assert.Equal(t, pushrelay.PushVoIP, push.PushType)
	assert.Equal(t, ringBundle+".voip", push.Topic)
	assert.Equal(t, pushrelay.EnvProduction, push.Env)
	assert.Regexp(t, `^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, push.ID, "an apns-id per push")
	assert.Empty(t, push.CollapseID, "a call has no collapse id")
	relay.mu.Lock()
	assert.Positive(t, relay.infoReads, "the hub read the relay's environments")
	relay.mu.Unlock()
	assert.NotContains(t, string(push.Payload), marker, "the relay never sees the text")
	var outer struct {
		R string `json:"r"`
		S string `json:"s"`
	}
	require.NoError(t, json.Unmarshal(push.Payload, &outer))
	assert.Equal(t, deviceID, outer.R)
	padded, err := notify.Open(sealKey, notify.AAD(ringBundle, deviceID), outer.S)
	require.NoError(t, err)
	var plain notify.Plain
	require.NoError(t, json.Unmarshal(bytes.TrimRight(padded, "\x00"), &plain))
	assert.Equal(t, "call", plain.Kind)
	assert.Equal(t, ringModule, plain.Module)
	assert.Equal(t, "Ring", plain.ModuleName)
	assert.Equal(t, marker, plain.Title)
	assert.Equal(t, h.url, plain.Hub)
	assert.Equal(t, h.url+"/api/notify/public/v1", plain.API)
	require.Len(t, plain.Cap, 43)
	h.secret(plain.Cap)
	_, err = notify.Open(sealKey, notify.AAD(ringBundle+".watchkitapp", deviceID), outer.S)
	assert.Error(t, err, "it opens for its own app and device only")

	// The phone polls and answers through the public call API, with no session.
	anon := h.appClient()
	call := "/api/notify/public/v1/calls/" + plain.ID
	code, raw = anon.do(http.MethodGet, call+"?cap="+plain.Cap, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.JSONEq(t, `{"state":"ringing"}`, string(raw))
	code, _ = anon.do(http.MethodGet, call+"?cap="+strings.Repeat("A", 43), nil)
	assert.Equal(t, http.StatusNotFound, code)
	code, raw = anon.do(http.MethodPost, call+"/answer", map[string]string{"cap": plain.Cap, "device": deviceID})
	require.Equal(t, http.StatusNoContent, code, "%s", raw)
	code, _ = anon.do(http.MethodPost, call+"/decline", map[string]string{"cap": plain.Cap, "device": deviceID})
	assert.Equal(t, http.StatusNoContent, code, "a later decline changes nothing")
	code, raw = anon.do(http.MethodGet, call+"?cap="+plain.Cap, nil)
	require.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"state":"answered","device":"iPhone"}`, string(raw))

	// The module gets one result, with the item's account and person.
	require.Eventually(t, func() bool { r, _ := fixture.got(); return len(r) > 0 }, 30*time.Second,
		50*time.Millisecond, "the result never reached the module")
	results, claims := fixture.got()
	require.Len(t, results, 1)
	assert.Equal(t, "pills:1", results[0].ID)
	assert.Equal(t, contract.ResultAnswered, results[0].State)
	assert.Equal(t, "iPhone", results[0].Device)
	assert.Equal(t, string(acc), claims[0].Account)
	assert.Equal(t, string(person), claims[0].Subject)
	assert.Equal(t, contract.ClientHub, claims[0].Client)

	// The watch registers with the phone's session, with an alert token of its own; an alert of the module then goes to
	// the phone and to the watch: two pushes with one collapse id, each opening for its own device only.
	watchKey := make([]byte, 32)
	_, _ = rand.Read(watchKey)
	h.secret(base64.StdEncoding.EncodeToString(watchKey))
	const watchID = "dAlice-Watch-e2e-0001"
	watchVoIP, watchAlert := strings.Repeat("d4", 32), strings.Repeat("e5", 32)
	h.secret(watchVoIP)
	h.secret(watchAlert)
	code, raw = phone.do(http.MethodPut, "/api/me/devices/"+watchID, map[string]any{"platform": "watchos",
		"bundle": ringBundle + ".watchkitapp", "env": "production", "voip_token": watchVoIP, "alert_token": watchAlert,
		"seal_key": base64.StdEncoding.EncodeToString(watchKey), "name": "Apple Watch"})
	require.Equal(t, http.StatusCreated, code, "%s", raw)
	var watchReg struct {
		Secret string `json:"secret"`
	}
	require.NoError(t, json.Unmarshal(raw, &watchReg))
	h.secret(watchReg.Secret)
	alertMarker := "Walk-marker-" + randHex(6)
	h.secret(alertMarker)
	require.NoError(t, fixture.box.Add(contract.OutboxItem{ID: "walk:1", Account: string(acc), Person: string(person),
		Kind: contract.NotifyAlert, Title: alertMarker, CreatedAt: time.Now().UTC().Format(time.RFC3339)}))
	var alerts []pushrelay.SendRequest
	require.Eventually(t, func() bool {
		alerts = nil
		for _, p := range relay.pushes() {
			if p.PushType == pushrelay.PushAlert {
				alerts = append(alerts, p)
			}
		}
		return len(alerts) >= 2
	}, 30*time.Second, 50*time.Millisecond, "the alert never reached both devices")
	require.Len(t, alerts, 2)
	byTopic := map[string]pushrelay.SendRequest{alerts[0].Topic: alerts[0], alerts[1].Topic: alerts[1]}
	for topic, c := range map[string]struct {
		key         []byte
		device, tok string
	}{ringBundle: {sealKey, deviceID, alert}, ringBundle + ".watchkitapp": {watchKey, watchID, watchAlert}} {
		req, ok := byTopic[topic]
		require.True(t, ok, topic)
		assert.Equal(t, c.tok, req.Token)
		assert.NotEmpty(t, req.CollapseID)
		assert.Equal(t, alerts[0].CollapseID, req.CollapseID, "the same collapse id on both devices")
		assert.NotContains(t, string(req.Payload), alertMarker)
		var o struct {
			R string `json:"r"`
			S string `json:"s"`
		}
		require.NoError(t, json.Unmarshal(req.Payload, &o))
		assert.Equal(t, c.device, o.R)
		padded, err := notify.Open(c.key, notify.AAD(topic, c.device), o.S)
		require.NoError(t, err, topic)
		var ap notify.Plain
		require.NoError(t, json.Unmarshal(bytes.TrimRight(padded, "\x00"), &ap))
		assert.Equal(t, "alert", ap.Kind)
		assert.Equal(t, alertMarker, ap.Title)
	}
	assert.NotEqual(t, alerts[0].ID, alerts[1].ID, "an apns-id for each device")
	code, _ = phone.do(http.MethodDelete, "/api/me/devices/"+watchID, nil)
	assert.Equal(t, http.StatusNoContent, code)

	// The device updates its own token with its secret, then deletes itself.
	devPath := "/api/notify/public/v1/devices/" + deviceID
	code, raw = anon.do(http.MethodPost, devPath+"/tokens", map[string]string{"voip_token": strings.Repeat("c3", 32)},
		"Authorization", "Device "+reg.Secret)
	assert.Equal(t, http.StatusNoContent, code, "%s", raw)
	code, _ = anon.do(http.MethodDelete, devPath, nil, "Authorization", "Device "+strings.Repeat("x", 43))
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = anon.do(http.MethodDelete, devPath, nil, "Authorization", "Device "+reg.Secret)
	assert.Equal(t, http.StatusNoContent, code)
	code, raw = phone.do(http.MethodGet, "/api/me/devices", nil)
	require.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"devices":[]}`, string(raw))

	logs := h.allLogs()
	for _, s := range h.secrets {
		assert.NotContains(t, logs, s, "a secret reached the logs")
	}
	assert.Contains(t, logs, plain.ID, "the logs name the notification by id")
}
