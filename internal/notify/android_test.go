package notify

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// androidApp is the applicationId of the Android app the tests' hub serves once FH_APP_BUNDLES names it.
const androidApp = "com.example.family_hub"

// newAndroidEnv is newConfirmEnv on a hub whose FH_APP_BUNDLES also names the Android app.
func newAndroidEnv(t *testing.T) *env {
	t.Helper()
	e := newConfirmEnv(t)
	cfg, err := ParseConfig("https://push.example.com", "ios:"+iosApp+",watchos:"+watchApp+",android:"+androidApp)
	require.NoError(t, err)
	e.svc.Config = cfg
	return e
}

// androidBody is the PUT of a new Android device: no push token.
func androidBody(key []byte) map[string]any {
	return map[string]any{"platform": "android", "bundle": androidApp, "env": "production", "seal_key": b64(key),
		"name": "Android phone"}
}

// androidPhone stores an Android phone of person p with device keys k and no push token.
func (e *env) androidPhone(k phone, p core.PersonID) {
	e.t.Helper()
	d := e.keyed(k, p)
	d.Platform, d.Bundle, d.Name, d.VoIPToken, d.AlertToken = PlatformAndroid, androidApp, DeviceAndroid, "", ""
	require.NoError(e.t, e.st.PutDevice(ctx, d))
}

// TestAndroidDeviceRegisters: on a hub that names the Android app, an Android phone registers with its session and no
// push token, with or without device keys, under its own name; it refuses Apple's tokens and environments, and takes
// no test push (a test call ends no_devices, as an iPhone's without a VoIP token). Its own secret deletes it.
func TestAndroidDeviceRegisters(t *testing.T) {
	e := newAndroidEnv(t)
	e.cred = []byte("cred-alice")
	const id = "dAlice-Android-00001"
	k := newPhone(t, id)
	key := bytes.Repeat([]byte{7}, 32)
	body := androidBody(key)
	body["keys"] = k.wire(t, hubURL, id)
	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, body)
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	secret, _ := a.body["secret"].(string)
	require.Len(t, secret, 43)
	assert.Equal(t, map[string]any{"id": id, "platform": "android", "name": "Android phone", "ring": true,
		"alerts": false, "created_at": "2026-12-10T09:00:00.000Z", "last_used_at": "2026-12-10T09:00:00.000Z",
		"keys": map[string]any{"sign": confirm.Fingerprint(k.signPub()), "agree": confirm.Fingerprint(k.agreePub()),
			"set_at": "2026-12-10T09:00:00.000Z"}}, a.body["device"])
	d, err := e.st.GetDevice(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, PlatformAndroid, d.Platform)
	assert.Equal(t, androidApp, d.Bundle)
	assert.Equal(t, key, d.SealKey)
	assert.Empty(t, d.VoIPToken)
	assert.Empty(t, d.AlertToken)
	assert.Equal(t, []byte("cred-alice"), d.CredentialID)
	require.NotNil(t, d.Keys)
	assert.Equal(t, k.signPub(), d.Keys.Sign)
	audit := e.hub.audited()
	require.Len(t, audit, 1)
	assert.Equal(t, actionDeviceKeys, audit[0].Action)

	// Without keys too (an empty Apple token is none), and a later put of the same device keeps what it does not
	// name.
	second := androidBody(key)
	second["voip_token"], second["alert_token"] = "", ""
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-Android-00002", second)
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	assert.Nil(t, a.body["device"].(map[string]any)["keys"])
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"ring": false})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	assert.Equal(t, false, a.body["device"].(map[string]any)["ring"])
	assert.NotNil(t, a.body["device"].(map[string]any)["keys"])

	// Apple's tokens, a sandbox, another name or another app are refused.
	for name, change := range map[string]func(map[string]any){
		"a voip token":       func(b map[string]any) { b["voip_token"] = strings.Repeat("ab", 32) },
		"an alert token":     func(b map[string]any) { b["alert_token"] = strings.Repeat("cd", 32) },
		"sandbox":            func(b map[string]any) { b["env"] = "sandbox" },
		"no env":             func(b map[string]any) { delete(b, "env") },
		"an iPhone's name":   func(b map[string]any) { b["name"] = "iPhone" },
		"a person's name":    func(b map[string]any) { b["name"] = "Alice's Pixel" },
		"the iPhone's app":   func(b map[string]any) { b["bundle"] = iosApp },
		"another app":        func(b map[string]any) { b["bundle"] = "com.example.other" },
		"no seal key":        func(b map[string]any) { delete(b, "seal_key") },
		"keys for another":   func(b map[string]any) { b["keys"] = k.wire(t, hubURL, "dAlice-Android-00009") },
		"ios with no tokens": func(b map[string]any) { b["platform"], b["bundle"], b["name"] = "ios", iosApp, "iPhone" },
	} {
		body := androidBody(key)
		change(body)
		a := e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-Android-00003", body)
		assert.Equal(t, http.StatusBadRequest, a.code, name)
		assert.Equal(t, "invalid", a.body["error"], name)
	}
	_, err = e.st.GetDevice(ctx, "dAlice-Android-00003")
	require.ErrorIs(t, err, core.ErrNotFound, "nothing refused was stored")
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"alert_token": strings.Repeat("cd", 32)})
	assert.Equal(t, http.StatusBadRequest, a.code, "an update with an Apple token")
	a = e.do(aliceBrowser, http.MethodPut, "/api/me/devices/dAlice-Android-00004", androidBody(key))
	assert.Equal(t, http.StatusForbidden, a.code, "the app's session only, as on an iPhone")

	// The web lists it; a test push has nowhere to go: a test alert is 400, a test call is taken and ends
	// no_devices, as an iPhone's without a VoIP token (TestAndroidTestCallWithoutToken).
	a = e.do(aliceBrowser, http.MethodGet, "/api/me/devices", nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Len(t, a.body["devices"], 2)
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/devices/"+id+"/test", map[string]any{"kind": "alert"})
	assert.Equal(t, http.StatusBadRequest, a.code)
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/devices/"+id+"/test", map[string]any{"kind": "call"})
	assert.Equal(t, http.StatusAccepted, a.code)

	// Its own secret: Apple's tokens are refused, a delete works.
	path := PublicPrefix + "/devices/" + id
	a = e.do(nobody, http.MethodPost, path+"/tokens", map[string]any{"voip_token": strings.Repeat("ab", 32)},
		"Authorization", "Device "+secret)
	assert.Equal(t, http.StatusBadRequest, a.code)
	a = e.do(nobody, http.MethodDelete, path, nil, "Authorization", "Device "+secret)
	assert.Equal(t, http.StatusNoContent, a.code)
	_, err = e.st.GetDevice(ctx, id)
	assert.ErrorIs(t, err, core.ErrNotFound)
}

// TestAndroidRefusedWithoutItsApp: a hub whose FH_APP_BUNDLES does not name an Android app (the default) refuses an
// Android device as before, keys or not, and stores nothing.
func TestAndroidRefusedWithoutItsApp(t *testing.T) {
	e := newConfirmEnv(t)
	const id = "dAlice-Android-00001"
	k := newPhone(t, id)
	for _, keys := range []map[string]string{nil, k.wire(t, hubURL, id)} {
		body := androidBody(make([]byte, 32))
		if keys != nil {
			body["keys"] = keys
		}
		a := e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, body)
		assert.Equal(t, http.StatusBadRequest, a.code)
		assert.Equal(t, "invalid", a.body["error"])
	}
	_, err := e.st.GetDevice(ctx, id)
	require.ErrorIs(t, err, core.ErrNotFound)
	assert.Empty(t, e.hub.audited())
}

// TestAndroidConfirmEndToEnd: a confirmation that requires a device, with a bundle sealed to the Android phone's
// agree key, from the module's item to its result. The phone takes no push: the hub picks it, quiet; the app finds the
// confirmation in the person's list, gets its own capability from its own session, fetches the item, and answers with
// a signed approval; the module gets it from "Android phone", via the device, and its own check passes. A browser
// session, or another app session of the person, gets no capability.
func TestAndroidConfirmEndToEnd(t *testing.T) {
	e := newAndroidEnv(t)
	e.cred = []byte("cred-alice")
	e.hub.passkeys["cred-alice"] = core.Passkey{PersonID: alice, CredentialID: e.cred}
	const id = "dAlice-Android-00001"
	k := newPhone(t, id)
	body := androidBody(make([]byte, 32))
	body["keys"] = k.wire(t, hubURL, id)
	require.Equal(t, http.StatusCreated, e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, body).code)

	oi := e.confirmItem("c1", alice, contract.RequiresDevice)
	oi.Bundle = &contract.ConfirmBundle{Form: "add", Value: bundleFor(t, k, "https://a.example.com"), Show: 10}
	nid := e.takeVault(oi)[0]
	it := e.deliver(nid)
	assert.Equal(t, StatePending, it.State, "open")
	require.Len(t, it.Targets, 1)
	assert.Equal(t, Target{Device: id, Name: DeviceAndroid, Status: TargetQuiet, CapHash: it.Targets[0].CapHash},
		it.Targets[0])
	assert.Empty(t, e.relay.pushes(), "no push")

	a := e.do(aliceApp, http.MethodGet, "/api/me/confirms", nil)
	require.Equal(t, http.StatusOK, a.code)
	list, _ := a.body["confirms"].([]any)
	require.Len(t, list, 1)
	assert.Equal(t, nid, list[0].(map[string]any)["id"])
	assert.Equal(t, false, list[0].(map[string]any)["web"])

	a = e.do(aliceBrowser, http.MethodGet, "/api/me/confirms/"+nid+"?device="+id, nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Nil(t, a.body["cap"], "never to a browser")
	e.cred = []byte("cred-another")
	a = e.do(aliceApp, http.MethodGet, "/api/me/confirms/"+nid+"?device="+id, nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Nil(t, a.body["cap"], "never to an app session of another passkey")
	e.cred = []byte("cred-alice")
	a = e.do(aliceApp, http.MethodGet, "/api/me/confirms/"+nid+"?device="+id, nil)
	require.Equal(t, http.StatusOK, a.code)
	capability, _ := a.body["cap"].(string)
	require.Len(t, capability, 43)

	doc, item := e.fetch(nid, capability)
	assert.Equal(t, "open", doc["state"])
	require.Equal(t, oi, item, "the module's item exactly")
	opened, err := confirm.OpenBundle(k.agree, confirm.PublicKey(k.bundle), item.Bundle.Value, hubURL, string(vault),
		item.Account, item.Person, item.Bundle.Form)
	require.NoError(t, err)
	assert.Equal(t, "hunter2", opened.Values["password"])
	decided := ms(e.clk.now())
	a = e.answerConfirm(nid, k.answerBody(t, capability, item, "approved", "", decided, "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)

	got := e.sendResults()
	require.Len(t, got, 1)
	res := got[0].Result
	assert.Equal(t, contract.ResultApproved, res.State)
	assert.Equal(t, DeviceAndroid, res.Device)
	require.NotNil(t, res.Confirm)
	assert.Equal(t, contract.ViaDevice, res.Confirm.Via)
	assert.Equal(t, confirm.Encode(k.signPub()), res.Confirm.DevicePub)
	require.NoError(t, confirm.VerifyAnswer(hubURL, string(vault), oi, res), "the module's own check")
}

// TestAndroidConfirmTrust: a trust confirmation goes to an Android phone only when its registration lists trust in
// confirm_features, as for an iPhone; the phone's signed approval then passes the module's own check.
func TestAndroidConfirmTrust(t *testing.T) {
	e := newAndroidEnv(t)
	e.cred = []byte("cred-alice")
	e.hub.passkeys["cred-alice"] = core.Passkey{PersonID: alice, CredentialID: e.cred}
	const id = "dAlice-Android-00001"
	k := newPhone(t, id)
	body := androidBody(make([]byte, 32))
	body["keys"] = k.wire(t, hubURL, id)
	require.Equal(t, http.StatusCreated, e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, body).code)
	first, _ := e.trustItem("pair1", alice)
	assert.Equal(t, "no_devices/no_keys", result(t, e.deliver(e.takeVault(first)[0])), "keys, but no trust")
	require.Len(t, e.sendResults(), 1)

	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"confirm_features": []string{"trust"}})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	pair, _ := e.trustItem("pair2", alice)
	nid := e.takeVault(pair)[0]
	it := e.deliver(nid)
	require.Len(t, it.Targets, 1)
	assert.Equal(t, id, it.Targets[0].Device)
	assert.Equal(t, TargetQuiet, it.Targets[0].Status)
	assert.Empty(t, e.relay.pushes(), "no push")

	a = e.do(aliceApp, http.MethodGet, "/api/me/confirms/"+nid+"?device="+id, nil)
	require.Equal(t, http.StatusOK, a.code)
	capability, _ := a.body["cap"].(string)
	_, item := e.fetch(nid, capability)
	a = e.answerConfirm(nid, k.answerBody(t, capability, item, "approved", "", ms(e.clk.now()), "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	got := e.sendResults()
	require.NotEmpty(t, got)
	res := got[len(got)-1].Result
	assert.Equal(t, contract.ResultApproved, res.State)
	assert.Equal(t, DeviceAndroid, res.Device)
	require.NoError(t, confirm.VerifyAnswer(hubURL, string(vault), pair, res), "the module's own check")
}

// TestAndroidHoldsAgreeKey: an Android phone's agree key is one a form's bundle may be sealed to, next to an iPhone's;
// a watch's or a phone's without keys is not.
func TestAndroidHoldsAgreeKey(t *testing.T) {
	e := newAndroidEnv(t)
	ios, android := newPhone(t, "dAlice-iPhone-000001"), newPhone(t, "dAlice-Android-00001")
	e.keyed(ios, alice)
	e.androidPhone(android, alice)
	e.device("dAlice-Watch-0000001", alice, true)
	want := []string{confirm.KID(ios.agreePub()), confirm.KID(android.agreePub())}
	slices.Sort(want)
	kids, err := e.svc.AgreeKIDs(ctx, accA, alice)
	require.NoError(t, err)
	assert.Equal(t, want, kids)
	held, err := e.svc.HoldsAgreeKey(ctx, accA, alice, confirm.BundleKID(bundleFor(t, android, "https://a.example.com")))
	require.NoError(t, err)
	assert.True(t, held)
	held, err = e.svc.HoldsAgreeKey(ctx, accA, bella, confirm.KID(android.agreePub()))
	require.NoError(t, err)
	assert.False(t, held, "not another person's")
}

// TestAndroidPhoneTakesNoPush: an Android phone without a push token is never a target of a call or an alert, and its
// person's item ends no_devices as for a person without a device.
func TestAndroidPhoneTakesNoPush(t *testing.T) {
	e := newAndroidEnv(t)
	e.androidPhone(newPhone(t, "dAlice-Android-00001"), alice)
	for _, kind := range []string{contract.NotifyCall, contract.NotifyAlert} {
		id := e.take(e.item("n-"+kind, kind, alice))[0]
		it := e.deliver(id)
		require.NotNil(t, it.Result, kind)
		assert.Equal(t, contract.ResultNoDevices, it.Result.State, kind)
	}
	assert.Empty(t, e.relay.pushes())
}

// TestAndroidReviewRules: an iPhone whose VoIP token another person's device cleared still takes a test call, as
// before; an Android phone registers while the relay serves only Apple's sandbox (it never uses Apple); an entry never
// changes between Apple and Android; an empty Apple token on its own route is none.
func TestAndroidReviewRules(t *testing.T) {
	e := newAndroidEnv(t)
	d := e.device("dAlice-iPhone-000001", alice, false)
	d.VoIPToken = ""
	require.NoError(t, e.st.PutDevice(ctx, d))
	a := e.do(aliceBrowser, http.MethodPost, "/api/me/devices/"+d.ID+"/test", map[string]any{"kind": "call"})
	assert.Equal(t, http.StatusAccepted, a.code, "an iPhone's test call is taken as before")

	e.relay.info = pushrelay.Info{Envs: []string{pushrelay.EnvSandbox}}
	e.svc.refreshRelayInfo(ctx)
	require.False(t, e.svc.serves(pushrelay.EnvProduction))
	key := bytes.Repeat([]byte{7}, 32)
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-Android-00001", androidBody(key))
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	secret, _ := a.body["secret"].(string)
	a = e.register(aliceApp, "dAlice-iPhone-000002", false)
	assert.Equal(t, http.StatusConflict, a.code, "an iPhone's production build is still refused")

	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-Android-00001", map[string]any{"platform": "ios",
		"bundle": iosApp, "voip_token": strings.Repeat("ab", 32), "name": "iPhone"})
	assert.Equal(t, http.StatusBadRequest, a.code, "android to ios")
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+d.ID, map[string]any{"platform": "android",
		"bundle": androidApp, "voip_token": "", "alert_token": "", "name": "Android phone"})
	assert.Equal(t, http.StatusBadRequest, a.code, "ios to android")
	got, err := e.st.GetDevice(ctx, d.ID)
	require.NoError(t, err)
	assert.Equal(t, PlatformIOS, got.Platform)

	a = e.do(nobody, http.MethodPost, PublicPrefix+"/devices/dAlice-Android-00001/tokens",
		map[string]any{"voip_token": "", "alert_token": ""}, "Authorization", "Device "+secret)
	assert.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
}

// TestAndroidOutOfTheConfig: once FH_APP_BUNDLES no longer names the Android app, its phones' keys count no more: they
// are no confirmation's devices, and no form's bundle may be sealed to them. The entries stay.
func TestAndroidOutOfTheConfig(t *testing.T) {
	e := newAndroidEnv(t)
	k := newPhone(t, "dAlice-Android-00001")
	e.androidPhone(k, alice)
	kids, err := e.svc.AgreeKIDs(ctx, accA, alice)
	require.NoError(t, err)
	require.Equal(t, []string{confirm.KID(k.agreePub())}, kids)

	cfg, err := ParseConfig("https://push.example.com", "ios:"+iosApp+",watchos:"+watchApp)
	require.NoError(t, err)
	e.svc.Config = cfg
	kids, err = e.svc.AgreeKIDs(ctx, accA, alice)
	require.NoError(t, err)
	assert.Empty(t, kids)
	it := e.deliver(e.takeVault(e.confirmItem("c1", alice, contract.RequiresDevice))[0])
	require.NotNil(t, it.Result)
	assert.Equal(t, contract.ResultNoDevices, it.Result.State)
	assert.Equal(t, contract.ReasonNoKeys, it.Result.Reason)
	_, err = e.st.GetDevice(ctx, k.id)
	assert.NoError(t, err, "the entry stays")
}
