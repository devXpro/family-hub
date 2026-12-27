package notify

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// trusting stores an iPhone of person p with device keys k whose registration lists the trust feature.
func (e *env) trusting(k phone, p core.PersonID) {
	e.t.Helper()
	d := e.keyed(k, p)
	d.ConfirmFeatures = []string{contract.ConfirmFeatureTrust}
	require.NoError(e.t, e.st.PutDevice(ctx, d))
}

// trustItem is a valid trust confirmation of module vault for person p: pair the receiver "rcv_mac_1" with a fresh
// identity key. It returns the identity key's public part too.
func (e *env) trustItem(id string, p core.PersonID) (contract.OutboxItem, []byte) {
	e.t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(e.t, err)
	pub := confirm.PublicKey(key)
	oi := e.confirmItem(id, p, contract.RequiresDevice)
	oi.Title, oi.Lines = "Pair macbook-pro?", []string{"Code: ABCD EFGH IJKL MNOP", "For: Paseo"}
	oi.Trust = &contract.ConfirmTrust{ID: "rcv_mac_1", Name: "macbook-pro", Identity: confirm.Encode(pub)}
	require.NoError(e.t, confirm.CheckItem(oi))
	return oi, pub
}

// TestDeviceConfirmFeatures: the app registers the confirmation features it can approve; the hub keeps the ones it
// knows (sorted, once), ignores the rest, keeps them on an update that leaves the field out, clears them on an empty
// list, and the device's own secret never sets them.
func TestDeviceConfirmFeatures(t *testing.T) {
	e := newConfirmEnv(t)
	const id = "dAlice-iPhone-000001"
	k := newPhone(t, id)
	body := map[string]any{"platform": "ios", "bundle": iosApp, "env": "production", "voip_token": tokenHex(id, "v"),
		"alert_token": tokenHex(id, "a"), "seal_key": b64(make([]byte, 32)), "name": "iPhone",
		"keys": k.wire(t, hubURL, id), "confirm_features": []string{"trust", "teleport", "trust"}}
	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, body)
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	secret, _ := a.body["secret"].(string)
	dev, _ := a.body["device"].(map[string]any)
	assert.Equal(t, []any{"trust"}, dev["confirm_features"])
	d, err := e.st.GetDevice(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, []string{contract.ConfirmFeatureTrust}, d.ConfirmFeatures, "only the features the hub knows")

	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"ring": false})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	d, _ = e.st.GetDevice(ctx, id)
	assert.Equal(t, []string{contract.ConfirmFeatureTrust}, d.ConfirmFeatures, "left out: kept")

	a = e.do(nobody, http.MethodPost, PublicPrefix+"/devices/"+id+"/tokens",
		map[string]any{"voip_token": tokenHex(id, "w"), "confirm_features": []string{}}, "Authorization", "Device "+secret)
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	d, _ = e.st.GetDevice(ctx, id)
	assert.Equal(t, []string{contract.ConfirmFeatureTrust}, d.ConfirmFeatures, "the device's secret sets no features")

	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"confirm_features": []string{"teleport"}})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	dev, _ = a.body["device"].(map[string]any)
	assert.NotContains(t, dev, "confirm_features")
	d, _ = e.st.GetDevice(ctx, id)
	assert.Nil(t, d.ConfirmFeatures, "a list of unknown features is none")

	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"confirm_features": "trust"})
	assert.Equal(t, http.StatusBadRequest, a.code, "a list of strings")
}

// TestConfirmTrustDelivery: a trust confirmation goes only to the person's iPhones whose registration lists trust;
// with none it ends no_devices/no_keys at once, even when other phones have keys. Other confirmations go to every
// phone with keys, as before.
func TestConfirmTrustDelivery(t *testing.T) {
	e := newConfirmEnv(t)
	old, current := newPhone(t, "dAlice-iPhone-000001"), newPhone(t, "dAlice-iPhone-000002")
	e.keyed(old, alice)
	e.trusting(current, alice)
	pair, _ := e.trustItem("pair1", alice)
	ids := e.takeVault(pair, e.confirmItem("c1", alice, contract.RequiresDevice))

	it := e.deliver(ids[0])
	assert.Equal(t, StatePending, it.State)
	require.Len(t, it.Targets, 1)
	assert.Equal(t, current.id, it.Targets[0].Device)
	it = e.deliver(ids[1])
	assert.Len(t, it.Targets, 2, "a confirmation without trust goes to both")
	pushed := map[any]int{}
	for _, req := range e.relay.pushes() {
		_, outer := e.open(req)
		pushed[outer["r"]]++
	}
	assert.Equal(t, map[any]int{old.id: 1, current.id: 2}, pushed)

	// The old phone cannot answer it either.
	capability := e.capOfItem(current.id, ids[0])
	_, item := e.fetch(ids[0], capability)
	assert.Equal(t, pair, item, "the trust reaches the phone exactly as written")
	a := e.answerConfirm(ids[0], old.answerBody(t, capability, item, "approved", "", ms(e.clk.now()), "", true))
	assert.NotEqual(t, http.StatusNoContent, a.code)

	// Bella's phones cannot pair: hers has keys but no trust feature.
	e.keyed(newPhone(t, "dBella-iPhone-000001"), bella)
	lone, _ := e.trustItem("pair2", bella)
	ids = e.takeVault(lone)
	assert.Equal(t, "no_devices/no_keys", result(t, e.deliver(ids[0])))
	got := e.sendResults()
	require.NotEmpty(t, got)
	assert.Equal(t, contract.NotifyResult{ID: "pair2", State: contract.ResultNoDevices, Reason: contract.ReasonNoKeys,
		At: rfc3339(e.clk.now())}, got[len(got)-1].Result)
}

// TestConfirmTrustApproved: the phone that can pair approves a trust confirmation with a signed decision and no
// envelope; the module's own check passes; one with an envelope is refused. The person's list shows it as a phone's
// with the receiver's name and fingerprint.
func TestConfirmTrustApproved(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.trusting(k, alice)
	pair, pub := e.trustItem("pair1", alice)
	ids := e.takeVault(pair)
	e.deliver(ids[0])

	a := e.do(aliceApp, http.MethodGet, "/api/me/confirms", nil)
	require.Equal(t, http.StatusOK, a.code)
	list, _ := a.body["confirms"].([]any)
	require.Len(t, list, 1)
	entry, _ := list[0].(map[string]any)
	assert.Equal(t, false, entry["web"])
	assert.Equal(t, "device", entry["requires"])
	assert.Equal(t, map[string]any{"name": "macbook-pro", "fingerprint": confirm.Fingerprint(pub)}, entry["receiver"])
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/confirms/"+ids[0], map[string]any{"decision": "approved"})
	assert.Equal(t, http.StatusForbidden, a.code, "the web never approves one")

	capability := e.capOf(k.id)
	_, item := e.fetch(ids[0], capability)
	decided := ms(e.clk.now()) + 500
	a = e.answerConfirm(ids[0], k.answerBody(t, capability, item, "approved", "", decided, "fhenv.v1.x.y", true))
	assert.Equal(t, http.StatusBadRequest, a.code, "no envelope on a trust approval")
	a = e.answerConfirm(ids[0], k.answerBody(t, capability, item, "approved", "", decided, "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)

	got := e.sendResults()
	require.Len(t, got, 1)
	r := got[0].Result
	assert.Equal(t, contract.ResultApproved, r.State)
	require.NotNil(t, r.Confirm)
	assert.Empty(t, r.Confirm.Envelope)
	assert.Equal(t, confirm.Encode(k.signPub()), r.Confirm.DevicePub)
	require.NoError(t, confirm.VerifyAnswer(hubURL, string(vault), pair, r), "the module's own check")
	plain := pair
	plain.Trust = nil
	assert.Error(t, confirm.VerifyAnswer(hubURL, string(vault), plain, r), "the signature covers the trust")
}

// TestDeviceLang: the app registers the language it shows the hub in; the hub keeps it, shows it, keeps it on an update
// that leaves it out, clears it on "", refuses a tag that is no language, and the device's own secret never sets it.
func TestDeviceLang(t *testing.T) {
	e := newConfirmEnv(t)
	const id = "dAlice-iPhone-000001"
	body := map[string]any{"platform": "ios", "bundle": iosApp, "env": "production", "voip_token": tokenHex(id, "v"),
		"alert_token": tokenHex(id, "a"), "seal_key": b64(make([]byte, 32)), "name": "iPhone", "lang": "pt-BR"}
	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, body)
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	secret, _ := a.body["secret"].(string)
	dev, _ := a.body["device"].(map[string]any)
	assert.Equal(t, "pt-BR", dev["lang"])
	d, _ := e.st.GetDevice(ctx, id)
	assert.Equal(t, "pt-BR", d.Lang)

	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"ring": false})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	d, _ = e.st.GetDevice(ctx, id)
	assert.Equal(t, "pt-BR", d.Lang, "left out: kept")

	a = e.do(nobody, http.MethodPost, PublicPrefix+"/devices/"+id+"/tokens",
		map[string]any{"voip_token": tokenHex(id, "w"), "lang": "de"}, "Authorization", "Device "+secret)
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	d, _ = e.st.GetDevice(ctx, id)
	assert.Equal(t, "pt-BR", d.Lang, "the device's secret sets no language")

	for _, bad := range []any{"português", "en_US", "e", "en-" + strings.Repeat("a", 9), "zh-Hant-TW-x-y",
		"en-aaaaaaaa-bbbbbbbb-cccccccc-ddddddd", 7} {
		a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"lang": bad})
		assert.Equal(t, http.StatusBadRequest, a.code, "%v", bad)
	}
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"lang": "zh-Hant-TW"})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"lang": ""})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	dev, _ = a.body["device"].(map[string]any)
	assert.NotContains(t, dev, "lang")
	d, _ = e.st.GetDevice(ctx, id)
	assert.Empty(t, d.Lang, "cleared")
}
