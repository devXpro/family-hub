package notify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

// who is the session of a request: a person of an account, the app's or a browser's.
type who struct {
	person core.PersonID
	acc    core.AccountID
	app    bool
}

var (
	aliceApp     = who{alice, accA, true}
	aliceBrowser = who{alice, accA, false}
	bellaApp     = who{bella, accA, true}
	nobody       = who{}
)

type answer struct {
	code   int
	body   map[string]any
	header http.Header
}

func (e *env) do(w who, method, path string, body any, header ...string) answer {
	e.t.Helper()
	var r *http.Request
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(e.t, err)
		r = httptest.NewRequest(method, path, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	r.RemoteAddr = "192.0.2.10:4242"
	if w.person != "" {
		r.Header.Set("X-Test-Person", string(w.person))
		r.Header.Set("X-Test-Account", string(w.acc))
		kind := gk.SessionBrowser
		if w.app {
			kind = gk.SessionApp
		}
		r.Header.Set("X-Test-Kind", string(kind))
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, r)
	a := answer{code: rec.Code, header: rec.Header()}
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &a.body)
	}
	return a
}

func (e *env) register(w who, id string, watch bool) answer {
	e.t.Helper()
	key := bytes.Repeat([]byte{0x42}, 32)
	body := map[string]any{"platform": "ios", "bundle": iosApp, "env": "production",
		"voip_token": tokenHex(id, "v"), "alert_token": tokenHex(id, "a"), "seal_key": b64(key), "name": "iPhone"}
	if watch {
		body = map[string]any{"platform": "watchos", "bundle": watchApp, "env": "production",
			"voip_token": tokenHex(id, "v"), "seal_key": b64(key), "name": "Apple Watch"}
	}
	a := e.do(w, http.MethodPut, "/api/me/devices/"+id, body)
	if a.code == http.StatusCreated {
		e.devKeys[id] = key
	}
	return a
}

func TestRegisterDevice(t *testing.T) {
	e := newEnv(t)
	e.cred = []byte("cred-alice")
	a := e.register(aliceApp, "dAlice-iPhone-000001", false)
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	secret, _ := a.body["secret"].(string)
	assert.Len(t, secret, 43)
	assert.Equal(t, map[string]any{"id": "dAlice-iPhone-000001", "platform": "ios", "name": "iPhone", "ring": true,
		"alerts": true, "created_at": "2026-12-10T09:00:00.000Z", "last_used_at": "2026-12-10T09:00:00.000Z"},
		a.body["device"])
	d, err := e.st.GetDevice(ctx, "dAlice-iPhone-000001")
	require.NoError(t, err)
	assert.Equal(t, []byte("cred-alice"), d.CredentialID, "the passkey of the registering session")
	assert.NotContains(t, string(d.SecretHash), secret, "only the sha256 is kept")
	assert.Len(t, d.SecretHash, 32)
	assert.Equal(t, bytes.Repeat([]byte{0x42}, 32), d.SealKey)

	// The watch registers with the phone's session.
	require.Equal(t, http.StatusCreated, e.register(aliceApp, "dAlice-Watch-0000001", true).code)

	// The same person again: an update, no new secret.
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-iPhone-000001", map[string]any{"ring": false,
		"alert_token": ""})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	assert.Nil(t, a.body["secret"])
	dev := a.body["device"].(map[string]any)
	assert.Equal(t, false, dev["ring"])
	assert.Equal(t, false, dev["alerts"])

	// A browser session registers nothing; another person's id is taken; a hub without pushes says so.
	assert.Equal(t, http.StatusForbidden, e.register(aliceBrowser, "dAlice-iPhone-000002", false).code)
	a = e.register(bellaApp, "dAlice-iPhone-000001", false)
	assert.Equal(t, http.StatusConflict, a.code)
	assert.Equal(t, "device_taken", a.body["error"])
	assert.Equal(t, http.StatusUnauthorized, e.register(nobody, "dAlice-iPhone-000003", false).code)
	off := newEnvWith(t, RelayOff)
	a = off.register(aliceApp, "dAlice-iPhone-000001", false)
	assert.Equal(t, http.StatusConflict, a.code)
	assert.Equal(t, "push_off", a.body["error"])
}

// TestWatchAlertToken: a watch takes an alert token of its own, on registration, in an update and in its own token
// route, by the iPhone's rules; its Device says it takes alerts, and a test alert reaches it.
func TestWatchAlertToken(t *testing.T) {
	e := newEnv(t)
	watchBody := func(alert any) map[string]any {
		b := map[string]any{"platform": "watchos", "bundle": watchApp, "env": "production",
			"voip_token": tokenHex("dAlice-Watch-0000001", "v"), "seal_key": b64(bytes.Repeat([]byte{0x42}, 32)),
			"name": "Apple Watch"}
		if alert != nil {
			b["alert_token"] = alert
		}
		return b
	}
	path := "/api/me/devices/dAlice-Watch-0000001"
	alert := tokenHex("dAlice-Watch-0000001", "a")

	// Registration with an alert token; a bad one is still refused, and so is an upper-case one stored lower-case.
	a := e.do(aliceApp, http.MethodPut, path, watchBody(strings.Repeat("cd", 15)))
	assert.Equal(t, http.StatusBadRequest, a.code)
	assert.Equal(t, "invalid", a.body["error"])
	assert.NotContains(t, a.body["message"], "only an ios device")
	a = e.do(aliceApp, http.MethodPut, path, watchBody(strings.ToUpper(alert)))
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	secret := a.body["secret"].(string)
	e.devKeys["dAlice-Watch-0000001"] = bytes.Repeat([]byte{0x42}, 32)
	assert.Equal(t, true, a.body["device"].(map[string]any)["alerts"], "alerts follows the alert token")
	d, err := e.st.GetDevice(ctx, "dAlice-Watch-0000001")
	require.NoError(t, err)
	assert.Equal(t, alert, d.AlertToken)

	// The phone's own update can clear and set it again.
	a = e.do(aliceApp, http.MethodPut, path, map[string]any{"alert_token": ""})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	assert.Equal(t, false, a.body["device"].(map[string]any)["alerts"])
	a = e.do(aliceApp, http.MethodPut, path, map[string]any{"alert_token": alert})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	assert.Equal(t, true, a.body["device"].(map[string]any)["alerts"])

	// The watch's own token route.
	tokens := PublicPrefix + path[len("/api/me"):] + "/tokens"
	own := func(body map[string]any) answer {
		return e.do(nobody, http.MethodPost, tokens, body, "Authorization", "Device "+secret)
	}
	assert.Equal(t, http.StatusNoContent, own(map[string]any{"alert_token": ""}).code)
	d, _ = e.st.GetDevice(ctx, "dAlice-Watch-0000001")
	assert.Empty(t, d.AlertToken)
	b := own(map[string]any{"alert_token": "not-hex"})
	assert.Equal(t, http.StatusBadRequest, b.code)
	assert.NotContains(t, b.body["message"], "only an ios device")
	e.clk.add(time.Minute) // the address's POST bucket fills again
	newAlert := strings.Repeat("0e", 32)
	assert.Equal(t, http.StatusNoContent, own(map[string]any{"alert_token": strings.ToUpper(newAlert)}).code)
	d, _ = e.st.GetDevice(ctx, "dAlice-Watch-0000001")
	assert.Equal(t, newAlert, d.AlertToken)

	// A test alert to the watch: its own push, to its own topic.
	a = e.do(aliceBrowser, http.MethodPost, path+"/test", map[string]any{"kind": "alert"})
	require.Equal(t, http.StatusAccepted, a.code, "%v", a.body)
	e.deliver(a.body["id"].(string))
	pushes := e.relay.pushes()
	require.Len(t, pushes, 1)
	assert.Equal(t, newAlert, pushes[0].Token)
	assert.Equal(t, watchApp, pushes[0].Topic)
	assert.Equal(t, pushrelay.PushAlert, pushes[0].PushType)
	p, _ := e.open(pushes[0])
	assert.Equal(t, KindTest, p.Kind)

	// Without an alert token a test alert is refused, as before.
	assert.Equal(t, http.StatusNoContent, own(map[string]any{"alert_token": ""}).code)
	a = e.do(aliceBrowser, http.MethodPost, path+"/test", map[string]any{"kind": "alert"})
	assert.Equal(t, http.StatusBadRequest, a.code)
}

func TestRegisterDeviceRules(t *testing.T) {
	e := newEnv(t)
	good := func() map[string]any {
		return map[string]any{"platform": "ios", "bundle": iosApp, "env": "production",
			"voip_token": strings.Repeat("ab", 32), "alert_token": strings.Repeat("cd", 32),
			"seal_key": b64(bytes.Repeat([]byte{1}, 32)), "name": "iPhone"}
	}
	for name, change := range map[string]func(map[string]any){
		"no voip token":   func(b map[string]any) { delete(b, "voip_token") },
		"android":         func(b map[string]any) { b["platform"] = "android" }, // no android: in FH_APP_BUNDLES
		"another bundle":  func(b map[string]any) { b["bundle"] = "com.example.other" },
		"watch's bundle":  func(b map[string]any) { b["bundle"] = watchApp },
		"env":             func(b map[string]any) { b["env"] = "staging" },
		"short token":     func(b map[string]any) { b["voip_token"] = strings.Repeat("ab", 15) },
		"long token":      func(b map[string]any) { b["voip_token"] = strings.Repeat("ab", 101) },
		"not hex":         func(b map[string]any) { b["voip_token"] = strings.Repeat("zz", 32) },
		"short key":       func(b map[string]any) { b["seal_key"] = b64(make([]byte, 16)) },
		"key not base64":  func(b map[string]any) { b["seal_key"] = "!!" },
		"a person's name": func(b map[string]any) { b["name"] = "Alice's phone" },
		"watch with a bad alert token": func(b map[string]any) {
			b["platform"], b["bundle"], b["alert_token"] = "watchos", watchApp, strings.Repeat("cd", 15)
		},
		"short alert token":   func(b map[string]any) { b["alert_token"] = strings.Repeat("cd", 15) },
		"alert token not hex": func(b map[string]any) { b["alert_token"] = strings.Repeat("zz", 32) },
	} {
		body := good()
		change(body)
		a := e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-iPhone-000001", body)
		assert.Equal(t, http.StatusBadRequest, a.code, name)
		assert.Equal(t, "invalid", a.body["error"], name)
	}
	assert.Equal(t, http.StatusBadRequest, e.do(aliceApp, http.MethodPut, "/api/me/devices/short", good()).code)
	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-iPhone-000001", nil)
	assert.Equal(t, http.StatusUnsupportedMediaType, a.code, "no JSON")

	// At most 8 devices per person.
	for i := range 8 {
		require.Equal(t, http.StatusCreated, e.register(aliceApp, fmt.Sprintf("dAlice-device-%07d", i), false).code)
	}
	a = e.register(aliceApp, "dAlice-device-0000009", false)
	assert.Equal(t, http.StatusConflict, a.code)
	assert.Equal(t, "too_many_devices", a.body["error"])
}

// TestReinstallReplacesTheOldDevice: a device of the same person whose token another device registers is that
// device's reinstall, and is replaced.
func TestReinstallReplacesTheOldDevice(t *testing.T) {
	e := newEnv(t)
	require.Equal(t, http.StatusCreated, e.register(aliceApp, "dAlice-iPhone-000001", false).code)
	body := map[string]any{"platform": "ios", "bundle": iosApp, "env": "production",
		"voip_token": tokenHex("dAlice-iPhone-000001", "v"), "seal_key": b64(make([]byte, 32)), "name": "iPhone"}
	require.Equal(t, http.StatusCreated,
		e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-iPhone-000009", body).code)
	_, err := e.st.GetDevice(ctx, "dAlice-iPhone-000001")
	assert.ErrorIs(t, err, core.ErrNotFound)
}
func TestDeviceListPatchDeleteAndTest(t *testing.T) {
	e := newEnv(t)
	require.Equal(t, http.StatusCreated, e.register(aliceApp, "dAlice-iPhone-000001", false).code)
	require.Equal(t, http.StatusCreated, e.register(bellaApp, "dBella-iPhone-000002", false).code)

	a := e.do(aliceBrowser, http.MethodGet, "/api/me/devices", nil)
	require.Equal(t, http.StatusOK, a.code)
	list := a.body["devices"].([]any)
	require.Len(t, list, 1, "the viewer's own devices only")
	assert.Equal(t, "dAlice-iPhone-000001", list[0].(map[string]any)["id"])

	a = e.do(aliceBrowser, http.MethodPatch, "/api/me/devices/dAlice-iPhone-000001", map[string]any{"ring": false})
	require.Equal(t, http.StatusOK, a.code)
	assert.Equal(t, false, a.body["device"].(map[string]any)["ring"])
	assert.Equal(t, http.StatusBadRequest,
		e.do(aliceBrowser, http.MethodPatch, "/api/me/devices/dAlice-iPhone-000001", map[string]any{}).code)
	assert.Equal(t, http.StatusNotFound,
		e.do(aliceBrowser, http.MethodPatch, "/api/me/devices/dBella-iPhone-000002", map[string]any{"ring": true}).code,
		"another person's device is not found")

	// Test pushes: the hub's own, to that device, 5 per person in 10 minutes.
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/devices/dAlice-iPhone-000001/test", map[string]any{"kind": "call"})
	require.Equal(t, http.StatusAccepted, a.code, "%v", a.body)
	id := a.body["id"].(string)
	it := e.deliver(id)
	assert.Equal(t, StateRinging, it.State, "a test call rings even with ring off")
	p, _ := e.open(e.relay.pushes()[0])
	assert.Equal(t, Plain{V: 1, Hub: hubURL, Kind: KindTest, ID: id, T0: p.T0, Exp: p.Exp, Cap: p.Cap,
		API: hubURL + PublicPrefix}, p)
	assert.Equal(t, int64(45_000), p.Exp-p.T0)
	for range 4 {
		require.Equal(t, http.StatusAccepted, e.do(aliceBrowser, http.MethodPost,
			"/api/me/devices/dAlice-iPhone-000001/test", map[string]any{"kind": "alert"}).code)
	}
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/devices/dAlice-iPhone-000001/test", map[string]any{"kind": "alert"})
	assert.Equal(t, http.StatusTooManyRequests, a.code)
	assert.NotEmpty(t, a.header.Get("Retry-After"))
	assert.Equal(t, http.StatusBadRequest, e.do(bellaApp, http.MethodPost,
		"/api/me/devices/dBella-iPhone-000002/test", map[string]any{"kind": "sms"}).code)
	e.svc.sendResults(ctx, "notes")
	assert.Empty(t, e.mods.gotResults(), "a test has no module to tell")

	assert.Equal(t, http.StatusNotFound,
		e.do(aliceBrowser, http.MethodDelete, "/api/me/devices/dBella-iPhone-000002", nil).code)
	assert.Equal(t, http.StatusNoContent,
		e.do(aliceBrowser, http.MethodDelete, "/api/me/devices/dAlice-iPhone-000001", nil).code)
	assert.Equal(t, http.StatusNotFound,
		e.do(aliceBrowser, http.MethodDelete, "/api/me/devices/dAlice-iPhone-000001", nil).code)
}

// TestDeviceOwnUpdates: the device's secret changes its tokens and deletes it; anything else is the same 404.
func TestDeviceOwnUpdates(t *testing.T) {
	e := newEnv(t)
	a := e.register(aliceApp, "dAlice-iPhone-000001", false)
	require.Equal(t, http.StatusCreated, a.code)
	secret := a.body["secret"].(string)
	path := PublicPrefix + "/devices/dAlice-iPhone-000001"

	newVoIP := strings.Repeat("0f", 32)
	a = e.do(nobody, http.MethodPost, path+"/tokens", map[string]any{"voip_token": newVoIP, "alert_token": ""},
		"Authorization", "Device "+secret)
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	d, err := e.st.GetDevice(ctx, "dAlice-iPhone-000001")
	require.NoError(t, err)
	assert.Equal(t, newVoIP, d.VoIPToken)
	assert.Empty(t, d.AlertToken)

	for name, h := range map[string][]string{
		"wrong secret":  {"Authorization", "Device " + strings.Repeat("A", 43)},
		"no secret":     nil,
		"other scheme":  {"Authorization", "Bearer " + secret},
		"empty secret":  {"Authorization", "Device "},
		"session token": {"Authorization", "Session " + secret},
	} {
		a = e.do(nobody, http.MethodPost, path+"/tokens", map[string]any{"voip_token": newVoIP}, h...)
		assert.Equal(t, http.StatusNotFound, a.code, name)
		assert.Equal(t, "not_found", a.body["error"], name)
	}
	a = e.do(nobody, http.MethodPost, PublicPrefix+"/devices/dNobody-device-00001/tokens",
		map[string]any{"voip_token": newVoIP}, "Authorization", "Device "+secret)
	assert.Equal(t, http.StatusNotFound, a.code)
	a = e.do(nobody, http.MethodPost, path+"/tokens", map[string]any{"voip_token": "zz"}, "Authorization",
		"Device "+secret)
	assert.Equal(t, http.StatusBadRequest, a.code)

	e.clk.add(time.Minute) // the address's POST bucket fills again
	assert.Equal(t, http.StatusNotFound, e.do(nobody, http.MethodDelete, path, nil).code)
	assert.Equal(t, http.StatusNoContent, e.do(nobody, http.MethodDelete, path, nil, "Authorization",
		"Device "+secret).code)
	assert.Equal(t, http.StatusNotFound, e.do(nobody, http.MethodDelete, path, nil, "Authorization",
		"Device "+secret).code)
}

func TestSwitches(t *testing.T) {
	e := newEnv(t)
	e.reg.put(core.Module{ID: "hello", Name: "Hello", State: core.ModuleRunning},
		contract.Manifest{ID: "hello", Notify: []string{contract.NotifyAlert}})
	e.reg.enable(accA, "hello", true)
	e.reg.put(core.Module{ID: "photos", Name: "Photos", State: core.ModuleRunning}, contract.Manifest{ID: "photos"})
	e.reg.enable(accA, "photos", true)
	e.reg.put(core.Module{ID: "school", Name: "School", State: core.ModuleRunning},
		contract.Manifest{ID: "school", Notify: []string{contract.NotifyCall}})
	require.Equal(t, http.StatusCreated, e.register(aliceApp, "dAlice-iPhone-000001", false).code)

	a := e.do(aliceBrowser, http.MethodGet, "/api/me/notify", nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Equal(t, true, a.body["push"])
	assert.Equal(t, []any{
		map[string]any{"id": "hello", "name": "Hello", "kinds": []any{"alert"}, "alert": true},
		map[string]any{"id": "notes", "name": "Hello notes", "kinds": []any{"alert", "call"}, "alert": true,
			"call": true},
	}, a.body["modules"], "only modules the account has on and that declare notify")
	assert.Len(t, a.body["devices"], 1)

	assert.Equal(t, http.StatusNoContent, e.do(aliceBrowser, http.MethodPut, "/api/me/notify/notes",
		map[string]any{"call": false}).code)
	assert.Equal(t, http.StatusNoContent, e.do(aliceApp, http.MethodPut, "/api/me/notify/hello",
		map[string]any{"alert": false}).code)
	a = e.do(aliceBrowser, http.MethodPut, "/api/me/notify/hello", map[string]any{"call": false})
	assert.Equal(t, http.StatusBadRequest, a.code, "a kind the module does not declare")
	assert.Equal(t, "invalid", a.body["error"])
	assert.Equal(t, http.StatusBadRequest, e.do(aliceBrowser, http.MethodPut, "/api/me/notify/notes",
		map[string]any{}).code)
	assert.Equal(t, http.StatusNotFound, e.do(aliceBrowser, http.MethodPut, "/api/me/notify/school",
		map[string]any{"call": false}).code, "not on for the account")
	assert.Equal(t, http.StatusNotFound, e.do(aliceBrowser, http.MethodPut, "/api/me/notify/photos",
		map[string]any{"alert": false}).code, "no notify")

	a = e.do(aliceBrowser, http.MethodGet, "/api/me/notify", nil)
	mods := a.body["modules"].([]any)
	assert.Equal(t, false, mods[0].(map[string]any)["alert"])
	assert.Equal(t, true, mods[1].(map[string]any)["alert"])
	assert.Equal(t, false, mods[1].(map[string]any)["call"])
	a = e.do(bellaApp, http.MethodGet, "/api/me/notify", nil)
	assert.Equal(t, true, a.body["modules"].([]any)[1].(map[string]any)["call"], "Bella's own switches")

	ids := e.take(e.item("r1", contract.NotifyCall, alice), e.item("r2", contract.NotifyAlert, alice))
	assert.Equal(t, contract.ResultOff, result(t, e.deliver(ids[0])))
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[1])))
}

func TestPublicCallAPI(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	watch := e.device("dAlice-Watch-0000001", alice, true)
	ids := e.take(e.item("r1", contract.NotifyCall, alice))
	id := ids[0]
	e.deliver(id)
	phoneCap, watchCap := e.capOf(phone.ID), e.capOf(watch.ID)
	call := PublicPrefix + "/calls/" + id

	a := e.do(nobody, http.MethodGet, call+"?cap="+watchCap, nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Equal(t, map[string]any{"state": "ringing"}, a.body)
	for name, path := range map[string]string{
		"no cap":       call,
		"wrong cap":    call + "?cap=" + strings.Repeat("A", 43),
		"unknown call": PublicPrefix + "/calls/ntf_zzzzzzzzzzzzzzzz?cap=" + phoneCap,
		"not an id":    PublicPrefix + "/calls/hello?cap=" + phoneCap,
	} {
		a = e.do(nobody, http.MethodGet, path, nil)
		assert.Equal(t, http.StatusNotFound, a.code, name)
		assert.Equal(t, "not_found", a.body["error"], name)
	}
	a = e.do(nobody, http.MethodPost, call+"/answer", map[string]any{"cap": phoneCap, "device": watch.ID})
	assert.Equal(t, http.StatusNotFound, a.code, "only the capability of the device named")

	a = e.do(nobody, http.MethodPost, call+"/decline", map[string]any{"cap": phoneCap, "device": phone.ID})
	require.Equal(t, http.StatusNoContent, a.code)
	a = e.do(nobody, http.MethodPost, call+"/answer", map[string]any{"cap": watchCap, "device": watch.ID})
	assert.Equal(t, http.StatusNoContent, a.code, "a later answer is a 204 no-op")
	a = e.do(nobody, http.MethodGet, call+"?cap="+watchCap, nil)
	assert.Equal(t, map[string]any{"state": "declined", "device": "iPhone"}, a.body)

	// Missed once the ring and 15 s are over, even before the item's next round.
	ids = e.take(e.item("r2", contract.NotifyCall, alice))
	e.deliver(ids[0])
	var c2 string
	for _, req := range e.relay.pushes() {
		if p, _ := e.open(req); p.ID == ids[0] {
			c2 = p.Cap
		}
	}
	e.clk.add(60 * time.Second)
	a = e.do(nobody, http.MethodGet, PublicPrefix+"/calls/"+ids[0]+"?cap="+c2, nil)
	assert.Equal(t, map[string]any{"state": "missed"}, a.body)
}

func TestPublicLimits(t *testing.T) {
	e := newEnv(t)
	path := PublicPrefix + "/calls/ntf_zzzzzzzzzzzzzzzz?cap=x"
	for range 30 {
		require.Equal(t, http.StatusNotFound, e.do(nobody, http.MethodGet, path, nil).code)
	}
	a := e.do(nobody, http.MethodGet, path, nil)
	assert.Equal(t, http.StatusTooManyRequests, a.code)
	assert.NotEmpty(t, a.header.Get("Retry-After"))
	// The POST bucket is apart: a polling device can still answer.
	for range 10 {
		require.Equal(t, http.StatusNotFound, e.do(nobody, http.MethodPost, PublicPrefix+"/calls/ntf_zzzzzzzzzzzzzzzz/answer",
			map[string]any{"cap": "x", "device": "dAlice-iPhone-000001"}).code)
	}
	assert.Equal(t, http.StatusTooManyRequests, e.do(nobody, http.MethodPost,
		PublicPrefix+"/calls/ntf_zzzzzzzzzzzzzzzz/answer", map[string]any{"cap": "x"}).code)
	e.clk.add(time.Minute)
	assert.Equal(t, http.StatusNotFound, e.do(nobody, http.MethodGet, path, nil).code, "refilled")

	assert.Equal(t, "2001:db8:1:2::/64", addressKey("2001:db8:1:2:3:4:5:6"))
	assert.Equal(t, "192.0.2.1", addressKey("192.0.2.1"))
}
