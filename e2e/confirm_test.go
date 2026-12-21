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

// TestEndToEndConfirm: a module's confirmations through the real hub. The app registers its iPhone with device keys
// made in software; the module asks to hand a bundle sealed to that phone to its receiver; the hub pushes a
// time-sensitive alert whose sealed payload carries the code and the device's capability; the phone fetches the
// confirmation, opens the bundle, seals the values to the receiver's short-lived key and answers with a signed
// approval; the module gets it with the envelope, its own check passes and the receiver opens the envelope; the hub then
// keeps neither the envelope nor the bundle. A second confirmation, requires any, is approved by a session with a fresh
// step-up and reaches the module as via passkey. A trust confirmation (pairing a receiver) ends no_devices while the
// phone's registration does not list the trust feature, and once it does reaches the phone, which approves it with a
// signed decision and no envelope. No text, key, signature, capability, value or envelope reaches a log line.
func TestEndToEndConfirm(t *testing.T) {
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

	phone := h.appClient()
	code, raw := phone.do(http.MethodGet, "/.well-known/family-hub", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"confirm":true`)

	// Alice signs in with the app (the sign-in counts as a fresh step-up) and switches the module on.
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
	acc, person := string(signed.Account.ID), string(signed.Person.ID)
	code, raw = phone.do(http.MethodPut, "/api/admin/modules/"+ringModule+"/visibility",
		map[string]any{"all": true, "accounts": []string{}})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	code, raw = phone.do(http.MethodPost, "/api/account/modules/"+ringModule+"/enable", nil)
	require.Equal(t, http.StatusNoContent, code, "%s", raw)

	// The app registers its iPhone with its two keys and their proof for this hub and device.
	const deviceID = "dAlice-iPhone-e2e-0002"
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
	alertToken := strings.Repeat("b3", 32)
	h.secret(alertToken)
	code, raw = phone.do(http.MethodPut, "/api/me/devices/"+deviceID, map[string]any{"platform": "ios",
		"bundle": ringBundle, "env": "production", "voip_token": strings.Repeat("a3", 32), "alert_token": alertToken,
		"seal_key": base64.StdEncoding.EncodeToString(sealKey), "name": "iPhone",
		"keys": map[string]string{"sign": confirm.Encode(signPub), "agree": confirm.Encode(agreePub),
			"proof": confirm.Encode(proof)}})
	require.Equal(t, http.StatusCreated, code, "%s", raw)
	assert.Contains(t, string(raw), `"sign":"`+confirm.Fingerprint(signPub)+`"`)
	var reg struct {
		Secret string `json:"secret"`
	}
	require.NoError(t, json.Unmarshal(raw, &reg))
	h.secret(reg.Secret)
	code, raw = phone.do(http.MethodGet, "/api/me/notify", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"kinds":["alert","call","confirm"]`, "a switch for confirmations, that only mutes their push")

	// The module's receiver and the bundle the app sealed to its own key with a form submission.
	idKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	rcvKey, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	keyExp := time.Now().Add(5 * time.Minute).Unix()
	keySig, err := confirm.Sign(idKey, confirm.ReceiverKeyStatement(h.url, ringModule, "rcv_mac_1",
		rcvKey.PublicKey().Bytes(), keyExp, "lr_7"))
	require.NoError(t, err)
	password := "Password-marker-" + randHex(6)
	h.secret(password)
	bundleKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader) // the phone's local bundle key
	require.NoError(t, err)
	bundle, err := confirm.SealBundle(bundleKey, agreePub,
		confirm.Bundle{V: 1, Values: map[string]string{"password": password},
			Bound: map[string]string{"site": "https://login.example.com"}}, h.url, ringModule, acc, person, "add")
	require.NoError(t, err)
	h.secret(bundle)
	title := "Title-marker-" + randHex(6)
	h.secret(title)
	now := time.Now().UTC()
	item := contract.OutboxItem{ID: "vault:lr_7", Account: acc, Person: person, Kind: contract.NotifyConfirm,
		Title: title, Lines: []string{"Site: https://login.example.com", "Receiver: Mac (Paseo)"}, Code: "4821",
		Requires: contract.RequiresDevice, CreatedAt: now.Format(time.RFC3339),
		ExpiresAt: now.Add(2 * time.Minute).Format(time.RFC3339),
		Bundle: &contract.ConfirmBundle{Form: "add", Value: bundle,
			Expect: map[string]string{"site": "https://login.example.com"}, Context: `{"v":1,"req":"lr_7"}`,
			Receiver: &contract.ConfirmReceiver{ID: "rcv_mac_1", Name: "Mac (Paseo)",
				Identity: confirm.Encode(confirm.PublicKey(idKey)), Key: confirm.Encode(rcvKey.PublicKey().Bytes()),
				KeyExp: keyExp, KeyNonce: "lr_7", KeySig: confirm.Encode(keySig)}}}
	require.NoError(t, fixture.box.Add(item))

	// The relay gets a time-sensitive alert for the phone; the payload opens with the device's key.
	var push pushrelay.SendRequest
	require.Eventually(t, func() bool {
		for _, p := range relay.pushes() {
			if p.PushType == pushrelay.PushAlert {
				push = p
				return true
			}
		}
		return false
	}, 30*time.Second, 50*time.Millisecond, "the confirmation never reached the relay")
	assert.Equal(t, alertToken, push.Token)
	assert.Contains(t, string(push.Payload), `"interruption-level":"time-sensitive"`)
	assert.NotContains(t, string(push.Payload), title)
	var outer struct {
		R string `json:"r"`
		S string `json:"s"`
	}
	require.NoError(t, json.Unmarshal(push.Payload, &outer))
	padded, err := notify.Open(sealKey, notify.AAD(ringBundle, deviceID), outer.S)
	require.NoError(t, err)
	var plain notify.Plain
	require.NoError(t, json.Unmarshal(bytes.TrimRight(padded, "\x00"), &plain))
	assert.Equal(t, contract.NotifyConfirm, plain.Kind)
	assert.Equal(t, title, plain.Title)
	assert.Equal(t, "4821", plain.Code)
	assert.Equal(t, h.url+notify.PublicPrefix, plain.API)
	require.Len(t, plain.Cap, 43)
	h.secret(plain.Cap)

	// The phone fetches it with its capability, with no session, and hashes the item it is handed.
	anon := h.appClient()
	path := notify.PublicPrefix + "/confirms/" + plain.ID
	code, raw = anon.do(http.MethodGet, path+"?cap="+plain.Cap, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var doc struct {
		State  string              `json:"state"`
		Hub    string              `json:"hub"`
		Module string              `json:"module"`
		Item   contract.OutboxItem `json:"item"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	assert.Equal(t, "open", doc.State)
	assert.Equal(t, h.url, doc.Hub)
	assert.Equal(t, ringModule, doc.Module)
	require.Equal(t, item, doc.Item, "the module's item exactly")

	// Face ID; the bundle's signature is the phone's own, and it opens for this module, account, person and form; the
	// envelope goes to the receiver's key.
	opened, err := confirm.OpenBundle(agree, confirm.PublicKey(bundleKey), doc.Item.Bundle.Value, doc.Hub, doc.Module,
		doc.Item.Account, doc.Item.Person, doc.Item.Bundle.Form)
	require.NoError(t, err)
	require.True(t, confirm.CheckExpect(opened, doc.Item.Bundle.Expect))
	request := confirm.RequestHash(doc.Hub, doc.Module, doc.Item)
	decided := time.Now().UnixMilli()
	envelope, err := confirm.SealEnvelope(sign, rcvKey.PublicKey().Bytes(), confirm.Envelope{V: 1,
		Confirm: doc.Item.ID, Request: confirm.Encode(request), Context: doc.Item.Bundle.Context,
		Values: opened.Values, Bound: opened.Bound, ApprovedAt: decided}, doc.Hub, doc.Module, "rcv_mac_1")
	require.NoError(t, err)
	h.secret(envelope)
	decision := confirm.Decision{Request: request, Decision: contract.ResultApproved, DeviceKey: confirm.KID(signPub),
		DecidedAt: decided, Envelope: envelope}
	sig, err := confirm.Sign(sign, decision.Statement())
	require.NoError(t, err)
	h.secret(confirm.Encode(sig))
	code, raw = anon.do(http.MethodPost, path+"/answer", map[string]any{"cap": plain.Cap, "device": deviceID,
		"decision": "approved", "decided_at": decided, "device_key": confirm.KID(signPub), "envelope": envelope,
		"sig": confirm.Encode(sig)})
	require.Equal(t, http.StatusNoContent, code, "%s", raw)
	code, raw = anon.do(http.MethodGet, path+"?cap="+plain.Cap, nil)
	require.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"state":"approved"}`, string(raw))

	// The module gets the approval once, checks it itself, and its receiver opens the envelope.
	require.Eventually(t, func() bool { r, _ := fixture.got(); return len(r) > 0 }, 30*time.Second,
		50*time.Millisecond, "the result never reached the module")
	results, claims := fixture.got()
	require.Len(t, results, 1)
	res := results[0]
	assert.Equal(t, "vault:lr_7", res.ID)
	assert.Equal(t, contract.ResultApproved, res.State)
	assert.Equal(t, person, claims[0].Subject)
	require.NoError(t, confirm.VerifyAnswer(h.url, ringModule, item, res), "the module's own check")
	got, err := confirm.OpenEnvelope(rcvKey, res.Confirm.Envelope, h.url, ringModule, "rcv_mac_1", "vault:lr_7")
	require.NoError(t, err)
	assert.Equal(t, password, got.Values["password"])
	assert.Equal(t, confirm.Encode(signPub), got.DevicePub)
	// The hub keeps neither the envelope nor the bundle once the module took the result.
	require.Eventually(t, func() bool {
		db := h.dumpDatabase()
		return !strings.Contains(db, envelope) && !strings.Contains(db, bundle)
	}, 30*time.Second, 100*time.Millisecond, "the hub keeps the envelope or the bundle")

	// A confirmation any session of Alice may approve with a fresh step-up: listed, approved, reported via passkey.
	now = time.Now().UTC()
	require.NoError(t, fixture.box.Add(contract.OutboxItem{ID: "send:1", Account: acc, Person: person,
		Kind: contract.NotifyConfirm, Title: "Send the message?", Code: "77AB", Requires: contract.RequiresAny,
		CreatedAt: now.Format(time.RFC3339), ExpiresAt: now.Add(2 * time.Minute).Format(time.RFC3339)}))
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
	assert.True(t, listed.Confirms[0].Web)
	code, raw = phone.do(http.MethodPost, "/api/me/confirms/"+listed.Confirms[0].ID,
		map[string]string{"decision": "approved"})
	require.Equal(t, http.StatusNoContent, code, "%s", raw)
	require.Eventually(t, func() bool { r, _ := fixture.got(); return len(r) > 1 }, 30*time.Second,
		50*time.Millisecond, "the second result never reached the module")
	results, _ = fixture.got()
	assert.Equal(t, "send:1", results[1].ID)
	assert.Equal(t, contract.ResultApproved, results[1].State)
	require.NotNil(t, results[1].Confirm)
	assert.Equal(t, contract.ViaPasskey, results[1].Confirm.Via)

	// A trust confirmation (pair a receiver) while the phone has not said it can approve one: no_devices at once.
	pairKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	pairItem := func(id, title string) contract.OutboxItem {
		now := time.Now().UTC()
		return contract.OutboxItem{ID: id, Account: acc, Person: person, Kind: contract.NotifyConfirm, Title: title,
			Lines: []string{"Code: " + confirm.Fingerprint(confirm.PublicKey(pairKey))}, Code: "ABCD",
			Requires: contract.RequiresDevice, CreatedAt: now.Format(time.RFC3339),
			ExpiresAt: now.Add(2 * time.Minute).Format(time.RFC3339),
			Trust: &contract.ConfirmTrust{ID: "rcv_mac_2", Name: "macbook-pro",
				Identity: confirm.Encode(confirm.PublicKey(pairKey))}}
	}
	require.NoError(t, fixture.box.Add(pairItem("vault:pair:old", "Pair macbook-pro?")))
	require.Eventually(t, func() bool { r, _ := fixture.got(); return len(r) > 2 }, 30*time.Second,
		50*time.Millisecond, "the trust confirmation's result never reached the module")
	results, _ = fixture.got()
	assert.Equal(t, contract.NotifyResult{ID: "vault:pair:old", State: contract.ResultNoDevices,
		Reason: contract.ReasonNoKeys}, contract.NotifyResult{ID: results[2].ID, State: results[2].State,
		Reason: results[2].Reason}, "no phone of hers can pair a receiver yet")

	// The app says it can when it registers; the next one reaches the phone.
	code, raw = phone.do(http.MethodPut, "/api/me/devices/"+deviceID, map[string]any{"confirm_features": []string{"trust"}})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"confirm_features":["trust"]`)
	pairTitle := "Pair-marker-" + randHex(6)
	h.secret(pairTitle)
	pair := pairItem("vault:pair:rcv_mac_2", pairTitle)
	require.NoError(t, fixture.box.Add(pair))
	var pairPlain notify.Plain
	require.Eventually(t, func() bool {
		for _, p := range relay.pushes() {
			var o struct {
				S string `json:"s"`
			}
			if p.PushType != pushrelay.PushAlert || json.Unmarshal(p.Payload, &o) != nil {
				continue
			}
			padded, err := notify.Open(sealKey, notify.AAD(ringBundle, deviceID), o.S)
			if err == nil && json.Unmarshal(bytes.TrimRight(padded, "\x00"), &pairPlain) == nil &&
				pairPlain.Title == pairTitle {
				return true
			}
		}
		return false
	}, 30*time.Second, 50*time.Millisecond, "the trust confirmation never reached the relay")
	h.secret(pairPlain.Cap)
	path = notify.PublicPrefix + "/confirms/" + pairPlain.ID
	code, raw = anon.do(http.MethodGet, path+"?cap="+pairPlain.Cap, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var pairDoc struct {
		Hub    string              `json:"hub"`
		Module string              `json:"module"`
		Item   contract.OutboxItem `json:"item"`
	}
	require.NoError(t, json.Unmarshal(raw, &pairDoc))
	require.Equal(t, pair, pairDoc.Item, "the trust reaches the phone exactly as written")

	// The phone pins the receiver and approves with a signed decision and no envelope.
	request = confirm.RequestHash(pairDoc.Hub, pairDoc.Module, pairDoc.Item)
	decided = time.Now().UnixMilli()
	decision = confirm.Decision{Request: request, Decision: contract.ResultApproved, DeviceKey: confirm.KID(signPub),
		DecidedAt: decided}
	sig, err = confirm.Sign(sign, decision.Statement())
	require.NoError(t, err)
	code, raw = anon.do(http.MethodPost, path+"/answer", map[string]any{"cap": pairPlain.Cap, "device": deviceID,
		"decision": "approved", "decided_at": decided, "device_key": confirm.KID(signPub), "sig": confirm.Encode(sig)})
	require.Equal(t, http.StatusNoContent, code, "%s", raw)
	require.Eventually(t, func() bool { r, _ := fixture.got(); return len(r) > 3 }, 30*time.Second,
		50*time.Millisecond, "the pairing's approval never reached the module")
	results, _ = fixture.got()
	assert.Equal(t, "vault:pair:rcv_mac_2", results[3].ID)
	assert.Equal(t, contract.ResultApproved, results[3].State)
	require.NotNil(t, results[3].Confirm)
	assert.Empty(t, results[3].Confirm.Envelope)
	require.NoError(t, confirm.VerifyAnswer(h.url, ringModule, pair, results[3]), "the module's own check")

	logs := h.allLogs()
	for _, s := range h.secrets {
		assert.NotContains(t, logs, s, "a secret reached the logs")
	}
	for _, s := range []string{confirm.Encode(signPub), confirm.Encode(agreePub)} {
		assert.NotContains(t, logs, s, "a key reached the logs")
	}
	assert.Contains(t, logs, plain.ID, "the logs name the confirmation by id")
}
