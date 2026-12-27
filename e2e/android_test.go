//go:build integration

package e2e

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// androidApp is the applicationId the hub of TestEndToEndAndroid names in FH_APP_BUNDLES.
const androidApp = "com.example.family_hub"

// TestEndToEndAndroid: an Android phone through the real hub, on a hub whose FH_APP_BUNDLES names the Android app.
// Alice's app registers it with device keys made in software and no push token; the device-sealed form names its key
// id and takes a bundle sealed to it; a requires device confirmation whose bundle is sealed to it is pushed to nobody,
// waits in her list, and the app takes its own capability from its own session, opens the bundle and answers with a
// signed approval, which reaches the module from "Android phone". No key, value, bundle or capability reaches a log
// line.
func TestEndToEndAndroid(t *testing.T) {
	relay := &fakeRelay{t: t}
	relaySrv := httptest.NewServer(relay)
	t.Cleanup(relaySrv.Close)

	dep := admintest.NewDeployer()
	var ring *ringFixture
	var cards *cardsFixture
	h := startHubWith(t, map[string]string{
		"FH_PUSH_RELAY":  relaySrv.URL,
		"FH_APP_BUNDLES": "ios:" + ringBundle + ",watchos:" + ringBundle + ".watchkitapp,android:" + androidApp,
	}, fx.Decorate(func(core.Deployer) core.Deployer { return dep }), func(h *hub, cfg config.Config) {
		jwks := filepath.Join(cfg.Identity().KeysDir(), "identity.jwks")
		var upstream string
		ring, upstream = runRingFixture(t, jwks, h.url)
		dep.SetInfo(deployapi.ModuleInfo{ID: ringModule, Repo: "github.com/example/ring", Path: "app",
			Commit: strings.Repeat("ef", 20), State: string(core.ModuleRunning), Upstream: upstream,
			Manifest: ringManifest(t), Since: time.Now().UTC()})
		cards, upstream = runCardsFixture(t, jwks, h.url)
		dep.SetInfo(deployapi.ModuleInfo{ID: cardsModule, Repo: "github.com/example/cards", Path: "app",
			Commit: strings.Repeat("cd", 20), State: string(core.ModuleRunning), Upstream: upstream,
			Manifest: cardsManifest(t), Since: time.Now().UTC()})
	})

	// Alice signs in with the app and switches both modules on.
	phone, acc, person := androidOwner(t, h, ringModule, cardsModule)
	var code int
	var raw []byte

	// The app registers the phone with its keys and no push token.
	const deviceID = "dAlice-Android-e2e-01"
	sealKey := make([]byte, 32)
	_, _ = rand.Read(sealKey)
	h.secret(base64.StdEncoding.EncodeToString(sealKey))
	sign, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	agree, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	signPub, agreePub := confirm.PublicKey(sign), agree.PublicKey().Bytes()
	proof, err := confirm.Sign(sign, confirm.KeysStatement(h.url, deviceID, signPub, agreePub))
	require.NoError(t, err)
	code, raw = phone.do(http.MethodPut, "/api/me/devices/"+deviceID, map[string]any{"platform": "android",
		"bundle": androidApp, "env": "production", "seal_key": base64.StdEncoding.EncodeToString(sealKey),
		"name": "Android phone", "keys": map[string]string{"sign": confirm.Encode(signPub),
			"agree": confirm.Encode(agreePub), "proof": confirm.Encode(proof)}})
	require.Equal(t, http.StatusCreated, code, "%s", raw)
	assert.Contains(t, string(raw), `"platform":"android","name":"Android phone"`)
	assert.Contains(t, string(raw), `"alerts":false`)
	var reg struct {
		Secret string `json:"secret"`
	}
	require.NoError(t, json.Unmarshal(raw, &reg))
	h.secret(reg.Secret)

	// The device-sealed form names its key, and takes a bundle sealed to it.
	bundleKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader) // the phone's local bundle key
	require.NoError(t, err)
	password := "Password-marker-" + randHex(6)
	h.secret(password)
	const formPath = "/api/account/modules/" + cardsModule + "/forms/add"
	code, raw = phone.do(http.MethodGet, formPath+"?lang=en&section=&row=&action=add", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var form struct {
		Device *struct {
			Agree []string `json:"agree"`
		} `json:"device"`
	}
	require.NoError(t, json.Unmarshal(raw, &form))
	require.NotNil(t, form.Device)
	assert.Equal(t, []string{confirm.KID(agreePub)}, form.Device.Agree)
	values := map[string]string{"site": "https://login.example.com"}
	formBundle, err := confirm.SealBundle(bundleKey, agreePub, confirm.Bundle{V: confirm.BundleVersion,
		Values: map[string]string{"password": password}, Bound: values}, h.url, cardsModule, acc, person, "add")
	require.NoError(t, err)
	h.secret(formBundle)
	code, raw = phone.do(http.MethodPost, formPath+"?lang=en", map[string]any{"section": "", "row": "",
		"action": "add", "values": values, "bundle": formBundle})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	submits, _ := cards.got()
	require.Len(t, submits, 1)
	assert.Equal(t, formBundle, submits[0].Bundle, "the bundle as the app sent it")

	// A confirmation that shows a bundle sealed to the phone: no push, it waits in the list.
	bundle, err := confirm.SealBundle(bundleKey, agreePub, confirm.Bundle{V: confirm.BundleVersion,
		Values: map[string]string{"password": password}, Bound: values}, h.url, ringModule, acc, person, "add")
	require.NoError(t, err)
	h.secret(bundle)
	title := "Title-marker-" + randHex(6)
	h.secret(title)
	now := time.Now().UTC()
	item := contract.OutboxItem{ID: "show:1", Account: acc, Person: person, Kind: contract.NotifyConfirm,
		Title: title, Lines: []string{"Site: https://login.example.com"}, Code: "5307",
		Requires: contract.RequiresDevice, CreatedAt: now.Format(time.RFC3339),
		ExpiresAt: now.Add(2 * time.Minute).Format(time.RFC3339),
		Bundle:    &contract.ConfirmBundle{Form: "add", Value: bundle, Expect: values, Show: 10}}
	require.NoError(t, ring.box.Add(item))
	var listed struct {
		Confirms []struct {
			ID  string `json:"id"`
			Web bool   `json:"web"`
		} `json:"confirms"`
	}
	require.Eventually(t, func() bool {
		code, raw := phone.do(http.MethodGet, "/api/me/confirms", nil)
		require.Equal(t, http.StatusOK, code, "%s", raw)
		require.NoError(t, json.Unmarshal(raw, &listed))
		return len(listed.Confirms) == 1
	}, 30*time.Second, 50*time.Millisecond, "the confirmation never reached the list")
	assert.False(t, listed.Confirms[0].Web)
	id := listed.Confirms[0].ID
	assert.Empty(t, relay.pushes(), "an Android phone takes no push")

	// The app's own session hands it its capability; the public route then serves the phone as from a push.
	code, raw = phone.do(http.MethodGet, "/api/me/confirms/"+id+"?device="+deviceID, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var mine struct {
		Cap string `json:"cap"`
	}
	require.NoError(t, json.Unmarshal(raw, &mine))
	require.Len(t, mine.Cap, 43)
	h.secret(mine.Cap)
	anon := h.appClient()
	path := notify.PublicPrefix + "/confirms/" + id
	code, raw = anon.do(http.MethodGet, path+"?cap="+mine.Cap, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var doc struct {
		Hub    string              `json:"hub"`
		Module string              `json:"module"`
		Item   contract.OutboxItem `json:"item"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	require.Equal(t, item, doc.Item, "the module's item exactly")

	// The biometric prompt; the bundle is the phone's own and opens; a signed approval.
	opened, err := confirm.OpenBundle(agree, confirm.PublicKey(bundleKey), doc.Item.Bundle.Value, doc.Hub, doc.Module,
		doc.Item.Account, doc.Item.Person, doc.Item.Bundle.Form)
	require.NoError(t, err)
	require.True(t, confirm.CheckExpect(opened, doc.Item.Bundle.Expect))
	assert.Equal(t, password, opened.Values["password"])
	decided := time.Now().UnixMilli()
	decision := confirm.Decision{Request: confirm.RequestHash(doc.Hub, doc.Module, doc.Item),
		Decision: contract.ResultApproved, DeviceKey: confirm.KID(signPub), DecidedAt: decided}
	sig, err := confirm.Sign(sign, decision.Statement())
	require.NoError(t, err)
	h.secret(confirm.Encode(sig))
	code, raw = anon.do(http.MethodPost, path+"/answer", map[string]any{"cap": mine.Cap, "device": deviceID,
		"decision": "approved", "decided_at": decided, "device_key": confirm.KID(signPub), "sig": confirm.Encode(sig)})
	require.Equal(t, http.StatusNoContent, code, "%s", raw)

	require.Eventually(t, func() bool { r, _ := ring.got(); return len(r) > 0 }, 30*time.Second,
		50*time.Millisecond, "the result never reached the module")
	results, _ := ring.got()
	require.Len(t, results, 1)
	res := results[0]
	assert.Equal(t, contract.ResultApproved, res.State)
	assert.Equal(t, notify.DeviceAndroid, res.Device)
	require.NoError(t, confirm.VerifyAnswer(h.url, ringModule, item, res), "the module's own check")
	assert.Empty(t, relay.pushes(), "still no push")

	logs := h.allLogs()
	for _, s := range h.secrets {
		assert.NotContains(t, logs, s, "a secret reached the logs")
	}
	for _, s := range []string{confirm.Encode(signPub), confirm.Encode(agreePub)} {
		assert.NotContains(t, logs, s, "a key reached the logs")
	}
}

// androidOwner signs Alice up with the app on hub h, as its own passkey authenticator, and switches modules on for
// the family: her app client, her account and her person.
func androidOwner(t *testing.T, h *hub, modules ...string) (*appClient, string, string) {
	t.Helper()
	phone := h.appClient()
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	code, raw := phone.do(http.MethodPost, "/api/auth/register/begin",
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
	for _, m := range modules {
		code, raw = phone.do(http.MethodPut, "/api/admin/modules/"+m+"/visibility",
			map[string]any{"all": true, "accounts": []string{}})
		require.Equal(t, http.StatusOK, code, "%s", raw)
		code, raw = phone.do(http.MethodPost, "/api/account/modules/"+m+"/enable", nil)
		require.Equal(t, http.StatusNoContent, code, "%s", raw)
	}
	return phone, string(signed.Account.ID), string(signed.Person.ID)
}

// TestEndToEndAndroidPush: on a hub whose Android pushes go through a relay of their own (FH_PUSH_RELAY_ANDROID), the
// discovery document says fcm; an Android phone registers its FCM token, and a module's call to its person reaches
// that relay as an FCM push, sealed for the app and the device, while FH_PUSH_RELAY's relay gets nothing.
func TestEndToEndAndroidPush(t *testing.T) {
	apple, android := &fakeRelay{t: t}, &fakeRelay{t: t, fcm: []string{androidApp}}
	appleSrv, androidSrv := httptest.NewServer(apple), httptest.NewServer(android)
	t.Cleanup(appleSrv.Close)
	t.Cleanup(androidSrv.Close)
	dep := admintest.NewDeployer()
	var ring *ringFixture
	h := startHubWith(t, map[string]string{
		"FH_PUSH_RELAY":         appleSrv.URL,
		"FH_PUSH_RELAY_ANDROID": androidSrv.URL,
		"FH_APP_BUNDLES":        "ios:" + ringBundle + ",android:" + androidApp,
	}, fx.Decorate(func(core.Deployer) core.Deployer { return dep }), func(h *hub, cfg config.Config) {
		var upstream string
		ring, upstream = runRingFixture(t, filepath.Join(cfg.Identity().KeysDir(), "identity.jwks"), h.url)
		dep.SetInfo(deployapi.ModuleInfo{ID: ringModule, Repo: "github.com/example/ring", Path: "app",
			Commit: strings.Repeat("ef", 20), State: string(core.ModuleRunning), Upstream: upstream,
			Manifest: ringManifest(t), Since: time.Now().UTC()})
	})
	phone, acc, person := androidOwner(t, h, ringModule)
	code, raw := phone.do(http.MethodGet, "/.well-known/family-hub", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"fcm":true`)

	const deviceID = "dAlice-Android-e2e-02"
	sealKey := make([]byte, 32)
	_, _ = rand.Read(sealKey)
	h.secret(base64.StdEncoding.EncodeToString(sealKey))
	token := "fMx" + randHex(8) + ":APA91bH-" + strings.Repeat("Qz", 40)
	h.secret(token)
	code, raw = phone.do(http.MethodPut, "/api/me/devices/"+deviceID, map[string]any{"platform": "android",
		"bundle": androidApp, "env": "production", "seal_key": base64.StdEncoding.EncodeToString(sealKey),
		"name": "Android phone", "fcm_token": token})
	require.Equal(t, http.StatusCreated, code, "%s", raw)
	assert.Contains(t, string(raw), `"alerts":true`)

	marker := "Pills-marker-" + randHex(6)
	h.secret(marker)
	require.NoError(t, ring.box.Add(contract.OutboxItem{ID: "pills:1", Account: acc, Person: person,
		Kind: contract.NotifyCall, Title: marker, Speech: "Time for the " + marker,
		CreatedAt: time.Now().UTC().Format(time.RFC3339)}))
	var push pushrelay.SendRequest
	require.Eventually(t, func() bool {
		p := android.pushes()
		if len(p) > 0 {
			push = p[0]
		}
		return len(p) > 0
	}, 30*time.Second, 50*time.Millisecond, "the call never reached the Android relay")
	assert.Equal(t, pushrelay.ServiceFCM, push.Service)
	assert.Equal(t, token, push.Token)
	assert.Equal(t, pushrelay.PushVoIP, push.PushType)
	assert.Equal(t, androidApp, push.Topic)
	assert.Empty(t, push.Env)
	assert.NotContains(t, string(push.Payload), marker)
	var outer struct {
		R string `json:"r"`
		S string `json:"s"`
	}
	require.NoError(t, json.Unmarshal(push.Payload, &outer))
	assert.LessOrEqual(t, pushrelay.FCMDataSize(outer.R, outer.S), pushrelay.MaxFCMData)
	padded, err := notify.Open(sealKey, notify.AAD(androidApp, deviceID), outer.S)
	require.NoError(t, err)
	var plain notify.Plain
	require.NoError(t, json.Unmarshal(bytes.TrimRight(padded, "\x00"), &plain))
	assert.Equal(t, contract.NotifyCall, plain.Kind)
	assert.Equal(t, marker, plain.Title)
	h.secret(plain.Cap)

	// The phone's test pushes, as an iPhone's: a call and an alert, through the Android relay.
	for i, kind := range []string{contract.NotifyCall, contract.NotifyAlert} {
		code, raw = phone.do(http.MethodPost, "/api/me/devices/"+deviceID+"/test", map[string]any{"kind": kind})
		require.Equal(t, http.StatusAccepted, code, "%s", raw)
		require.Eventually(t, func() bool { return len(android.pushes()) >= 2+i }, 30*time.Second,
			50*time.Millisecond, "the test %s never reached the Android relay", kind)
		push = android.pushes()[1+i]
		assert.Equal(t, pushrelay.ServiceFCM, push.Service, kind)
		assert.Equal(t, []string{pushrelay.PushVoIP, pushrelay.PushAlert}[i], push.PushType, kind)
		require.NoError(t, json.Unmarshal(push.Payload, &outer))
		padded, err = notify.Open(sealKey, notify.AAD(androidApp, deviceID), outer.S)
		require.NoError(t, err)
		var test notify.Plain
		require.NoError(t, json.Unmarshal(bytes.TrimRight(padded, "\x00"), &test))
		assert.Equal(t, notify.KindTest, test.Kind, kind)
		if test.Cap != "" {
			h.secret(test.Cap)
		}
	}
	assert.Empty(t, apple.pushes(), "nothing went to FH_PUSH_RELAY's relay")

	logs := h.allLogs()
	for _, s := range h.secrets {
		assert.NotContains(t, logs, s, "a secret reached the logs")
	}
}
