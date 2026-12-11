package notify

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// vault is the fixture module of the confirmations: alerts and confirmations, on for account A.
const vault core.ModuleID = "vault"

func newConfirmEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.reg.put(core.Module{ID: vault, Name: "Vault", State: core.ModuleRunning},
		contract.Manifest{ID: string(vault), Name: "Vault", Notify: []string{contract.NotifyAlert, contract.NotifyConfirm}})
	e.reg.enable(accA, vault, true)
	return e
}

// phone is an iPhone's two registered Secure Enclave keys and its local bundle key, made in software.
type phone struct {
	id     string
	sign   *ecdsa.PrivateKey
	agree  *ecdh.PrivateKey
	bundle *ecdsa.PrivateKey
}

func newPhone(t *testing.T, id string) phone {
	t.Helper()
	sign, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	agree, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	bundle, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	return phone{id: id, sign: sign, agree: agree, bundle: bundle}
}

func (k phone) signPub() []byte  { return confirm.PublicKey(k.sign) }
func (k phone) agreePub() []byte { return k.agree.PublicKey().Bytes() }
func (k phone) kid() string      { return confirm.KID(k.signPub()) }

// wire is the "keys" of a PUT of the device, with a proof for hub and device.
func (k phone) wire(t *testing.T, hub, device string) map[string]string {
	t.Helper()
	proof, err := confirm.Sign(k.sign, confirm.KeysStatement(hub, device, k.signPub(), k.agreePub()))
	require.NoError(t, err)
	return map[string]string{"sign": confirm.Encode(k.signPub()), "agree": confirm.Encode(k.agreePub()),
		"proof": confirm.Encode(proof)}
}

// keyed stores an iPhone of person p with p's device keys k.
func (e *env) keyed(k phone, p core.PersonID) Device {
	e.t.Helper()
	d := e.device(k.id, p, false)
	d.Keys = &DeviceKeys{Sign: k.signPub(), Agree: k.agreePub(), SetAt: e.clk.now()}
	require.NoError(e.t, e.st.PutDevice(ctx, d))
	return d
}

// confirmItem is a valid confirmation of module vault for person p of account A, made now, open two minutes.
func (e *env) confirmItem(id string, p core.PersonID, requires string) contract.OutboxItem {
	now := e.clk.now()
	return contract.OutboxItem{ID: id, Account: string(accA), Person: string(p), Kind: contract.NotifyConfirm,
		Title: "Send the message?", Lines: []string{"To: Bella", "Zoë's agent asked"}, Code: "4821",
		Requires: requires, CreatedAt: now.Format(time.RFC3339), ExpiresAt: now.Add(2 * time.Minute).Format(time.RFC3339)}
}

// takeVault stores items of module vault as the outbox loop does and returns their notification ids.
func (e *env) takeVault(items ...contract.OutboxItem) []string {
	e.t.Helper()
	ids, err := e.svc.Take(ctx, vault, items)
	require.NoError(e.t, err)
	require.Len(e.t, ids, len(items))
	var out []string
	for _, oi := range items {
		out = append(out, e.st.byItemID(e.t, vault, oi.ID).ID)
	}
	return out
}

// bundleFor is a bundle of form "add" sealed to k's key agreement key and signed with its bundle key for Alice,
// binding site.
func bundleFor(t *testing.T, k phone, site string) string {
	t.Helper()
	v, err := confirm.SealBundle(k.bundle, k.agreePub(),
		confirm.Bundle{V: 1, Values: map[string]string{"password": "hunter2"},
			Bound: map[string]string{"site": site}}, hubURL, string(vault), string(accA), string(alice), "add")
	require.NoError(t, err)
	return v
}

// receiver is a receiver's identity key and its short-lived key.
type receiver struct {
	identity *ecdsa.PrivateKey
	key      *ecdh.PrivateKey
	wire     contract.ConfirmReceiver
}

func newReceiver(t *testing.T, now time.Time) receiver {
	t.Helper()
	id, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	require.NoError(t, err)
	exp := now.Add(5 * time.Minute).Unix()
	sig, err := confirm.Sign(id, confirm.ReceiverKeyStatement(hubURL, string(vault), "rcv_mac_1", key.PublicKey().Bytes(),
		exp, "lr_7"))
	require.NoError(t, err)
	return receiver{identity: id, key: key, wire: contract.ConfirmReceiver{ID: "rcv_mac_1", Name: "Mac (Paseo)",
		Identity: confirm.Encode(confirm.PublicKey(id)), Key: confirm.Encode(key.PublicKey().Bytes()), KeyExp: exp,
		KeyNonce: "lr_7", KeySig: confirm.Encode(sig)}}
}

// answerBody is the app's answer to confirmation it with capability: signed by k when sign is true.
func (k phone) answerBody(t *testing.T, capability string, it contract.OutboxItem, decision, reason string,
	decidedAt int64, envelope string, sign bool) map[string]any {
	t.Helper()
	body := map[string]any{"cap": capability, "device": k.id, "decision": decision, "reason": reason,
		"decided_at": decidedAt}
	if envelope != "" {
		body["envelope"] = envelope
	}
	if sign {
		d := confirm.Decision{Request: confirm.RequestHash(hubURL, string(vault), it), Decision: decision,
			Reason: reason, DeviceKey: k.kid(), DecidedAt: decidedAt, Envelope: envelope}
		sig, err := confirm.Sign(k.sign, d.Statement())
		require.NoError(t, err)
		body["device_key"], body["sig"] = k.kid(), confirm.Encode(sig)
	}
	return body
}

// fetch is the app's GET of a confirmation with capability: the document, and the item in it.
func (e *env) fetch(id, capability string) (map[string]any, contract.OutboxItem) {
	e.t.Helper()
	a := e.do(nobody, http.MethodGet, PublicPrefix+"/confirms/"+id+"?cap="+capability, nil)
	require.Equal(e.t, http.StatusOK, a.code, "%v", a.body)
	var it contract.OutboxItem
	if raw, ok := a.body["item"]; ok {
		b, err := json.Marshal(raw)
		require.NoError(e.t, err)
		require.NoError(e.t, json.Unmarshal(b, &it))
	}
	return a.body, it
}

func (e *env) answerConfirm(id string, body map[string]any) answer {
	e.t.Helper()
	return e.do(nobody, http.MethodPost, PublicPrefix+"/confirms/"+id+"/answer", body)
}

// sendResults sends module vault's due results.
func (e *env) sendResults() []sentResult {
	e.t.Helper()
	e.svc.sendResults(ctx, vault)
	var out []sentResult
	for _, r := range e.mods.gotResults() {
		if r.Module == vault {
			out = append(out, r)
		}
	}
	return out
}

func ms(t time.Time) int64 { return t.UnixMilli() }

// TestDeviceKeys: an iPhone registers its device keys with its session; the hub checks the proof for itself and the
// device, shows fingerprints, audits the keys' ids, keeps them on an update without keys, replaces both with new ones,
// and refuses them on a watch, with a bad proof, or from the device's own secret.
func TestDeviceKeys(t *testing.T) {
	e := newConfirmEnv(t)
	const id = "dAlice-iPhone-000001"
	k := newPhone(t, id)
	key := make([]byte, 32)
	body := map[string]any{"platform": "ios", "bundle": iosApp, "env": "production", "voip_token": tokenHex(id, "v"),
		"alert_token": tokenHex(id, "a"), "seal_key": b64(key), "name": "iPhone", "keys": k.wire(t, hubURL, id)}
	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, body)
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	secret, _ := a.body["secret"].(string)
	dev, _ := a.body["device"].(map[string]any)
	assert.Equal(t, map[string]any{"sign": confirm.Fingerprint(k.signPub()), "agree": confirm.Fingerprint(k.agreePub()),
		"set_at": "2026-12-10T09:00:00.000Z"}, dev["keys"])
	d, err := e.st.GetDevice(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, d.Keys)
	assert.Equal(t, k.signPub(), d.Keys.Sign)
	assert.Equal(t, k.agreePub(), d.Keys.Agree)
	audit := e.hub.audited()
	require.Len(t, audit, 1)
	assert.Equal(t, actionDeviceKeys, audit[0].Action)
	assert.Equal(t, id, audit[0].Target)
	assert.Equal(t, accA, audit[0].AccountID)
	assert.Equal(t, alice, audit[0].Actor)
	assert.Equal(t, map[string]string{"sign": k.kid(), "agree": confirm.KID(k.agreePub()), "actor_name": "Alice"},
		audit[0].Detail)

	// The same keys again, or none: nothing changes, nothing is audited.
	e.clk.add(time.Minute)
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"keys": k.wire(t, hubURL, id)})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"ring": false})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	dev, _ = a.body["device"].(map[string]any)
	keys, _ := dev["keys"].(map[string]any)
	assert.Equal(t, "2026-12-10T09:00:00.000Z", keys["set_at"], "kept as they were")
	assert.Len(t, e.hub.audited(), 1)

	// The device's own update with its secret never touches them, whatever it sends.
	other := newPhone(t, id)
	a = e.do(nobody, http.MethodPost, PublicPrefix+"/devices/"+id+"/tokens",
		map[string]any{"voip_token": tokenHex(id, "w"), "keys": other.wire(t, hubURL, id)}, "Authorization", "Device "+secret)
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	d, _ = e.st.GetDevice(ctx, id)
	assert.Equal(t, k.signPub(), d.Keys.Sign)

	// New keys replace both.
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"keys": other.wire(t, hubURL, id)})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	d, _ = e.st.GetDevice(ctx, id)
	assert.Equal(t, other.signPub(), d.Keys.Sign)
	assert.Equal(t, other.agreePub(), d.Keys.Agree)
	assert.Equal(t, e.clk.now(), d.Keys.SetAt)
	audit = e.hub.audited()
	require.Len(t, audit, 2)
	assert.Equal(t, "true", audit[1].Detail["replaced"])
	a = e.do(aliceApp, http.MethodGet, "/api/me/devices", nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Contains(t, fmt.Sprint(a.body), confirm.Fingerprint(other.signPub()), "the web lists every device's keys")

	// Refusals.
	equal := k.wire(t, hubURL, id)
	equal["agree"] = equal["sign"]
	shortProof := k.wire(t, hubURL, id)
	shortProof["proof"] = confirm.Encode([]byte("short"))
	for name, keys := range map[string]map[string]string{
		"a proof for another device":        k.wire(t, hubURL, "dAlice-iPhone-000009"),
		"a proof for another hub":           k.wire(t, "https://other.example.com", id),
		"the same key twice":                equal,
		"a proof that is no signature":      shortProof,
		"no proof":                          {"sign": equal["sign"], "agree": confirm.Encode(k.agreePub())},
		"a key that is not a point":         {"sign": confirm.Encode(make([]byte, 65)), "agree": equal["sign"], "proof": equal["proof"]},
		"a key in standard base64 with pad": {"sign": b64(k.signPub()), "agree": b64(k.agreePub()), "proof": equal["proof"]},
	} {
		a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"keys": keys})
		assert.Equal(t, http.StatusBadRequest, a.code, name)
		assert.Equal(t, "invalid", a.body["error"], name)
	}
	const watchID = "dAlice-Watch-0000001"
	w := newPhone(t, watchID)
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+watchID, map[string]any{"platform": "watchos",
		"bundle": watchApp, "env": "production", "voip_token": tokenHex(watchID, "v"), "seal_key": b64(key),
		"name": "Apple Watch", "keys": w.wire(t, hubURL, watchID)})
	assert.Equal(t, http.StatusBadRequest, a.code, "a watch cannot confirm")
	d, _ = e.st.GetDevice(ctx, id)
	assert.Equal(t, other.signPub(), d.Keys.Sign, "nothing refused was stored")
	assert.Len(t, e.hub.audited(), 2)
}

// TestConfirmIntake: a confirmation is checked as written, never cleaned; one that breaks a rule is refused invalid,
// one of a kind the manifest does not declare refused kind.
func TestConfirmIntake(t *testing.T) {
	e := newConfirmEnv(t)
	ok := e.confirmItem("c1", alice, contract.RequiresAny)
	ok.Title = "Send the 👩‍👩‍👧 message?" // the zero-width joiner stays
	bidi := e.confirmItem("c2", alice, contract.RequiresAny)
	bidi.Lines = []string{"To: \u202eBella"}
	long := e.confirmItem("c3", alice, contract.RequiresAny)
	long.ExpiresAt = e.clk.now().Add(16 * time.Minute).Format(time.RFC3339)
	ids := e.takeVault(ok, bidi, long)
	it := e.st.item(t, ids[0])
	require.NotNil(t, it.Confirm)
	assert.Equal(t, ok, it.Confirm.Item, "kept exactly as the module wrote it")
	assert.Equal(t, StatePending, it.State)
	assert.Equal(t, "refused/invalid", result(t, e.st.item(t, ids[1])), "refused, not cleaned")
	assert.Equal(t, "refused/invalid", result(t, e.st.item(t, ids[2])))
	assert.Equal(t, contract.OutboxItem{}, e.st.item(t, ids[1]).Confirm.Item, "a refused item is forgotten")

	ids, err := e.svc.Take(ctx, "notes", []contract.OutboxItem{e.confirmItem("c4", alice, contract.RequiresAny)})
	require.NoError(t, err)
	require.Len(t, ids, 1)
	assert.Equal(t, "refused/kind", result(t, e.st.byItemID(t, "notes", "c4")))
}

// TestConfirmIsDelivered: a time-sensitive alert push to the person's iPhones with device keys only, never to a
// watch or a phone without keys, carrying the title, the code, the end and the device's capability but no line;
// pushed once; open until decided.
func TestConfirmIsDelivered(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	e.device("dAlice-iPhone-000002", alice, false) // an app too old to make keys
	e.alertWatch("dAlice-Watch-0000001", alice)
	off := false
	require.NoError(t, e.st.PutSwitch(ctx, Switch{Account: accA, Person: alice, Module: vault, Alert: &off}))
	oi := e.confirmItem("c1", alice, contract.RequiresDevice)
	ids := e.takeVault(oi)
	it := e.deliver(ids[0])
	assert.Equal(t, StatePending, it.State, "open until decided, whatever the alert switch")
	require.True(t, it.Confirm.Admitted)
	pushes := e.relay.pushes()
	require.Len(t, pushes, 1)
	req := pushes[0]
	assert.Equal(t, pushrelay.PushAlert, req.PushType)
	assert.Equal(t, iosApp, req.Topic)
	assert.Equal(t, ids[0], req.CollapseID)
	assert.Equal(t, it.ExpiresAt.Unix(), req.Expiration)
	p, outer := e.open(req)
	assert.Equal(t, k.id, outer["r"])
	aps, _ := outer["aps"].(map[string]any)
	assert.Equal(t, "time-sensitive", aps["interruption-level"])
	assert.Equal(t, Plain{V: 1, Hub: hubURL, Kind: contract.NotifyConfirm, ID: ids[0], Module: "vault",
		ModuleName: "Vault · vault", Title: oi.Title, Code: "4821", T0: ms(it.TakenAt), Exp: ms(it.ExpiresAt),
		Cap: p.Cap, Urgent: true, API: hubURL + PublicPrefix}, p)
	assert.Len(t, p.Cap, 43)
	assert.NotContains(t, string(req.Payload), "Bella")

	// Later rounds look at it again but never push it again.
	e.clk.add(confirmRecheck)
	it = e.deliver(ids[0])
	assert.Equal(t, StatePending, it.State)
	assert.Len(t, e.relay.pushes(), 1)
	// It took one of the module's urgent confirmations of the hour, not an urgent alert's.
	assert.Len(t, e.svc.urgent.m, 1)

	// The switches list the confirm kind next to alert (and not call, which the module does not declare).
	a := e.do(aliceApp, http.MethodGet, "/api/me/notify", nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Contains(t, fmt.Sprint(a.body["modules"]), "kinds:[alert confirm]")
	a = e.do(aliceApp, http.MethodPut, "/api/me/notify/vault", map[string]any{"call": false})
	assert.Equal(t, http.StatusBadRequest, a.code)

	// The end: expired, 15 s after expires_at.
	e.clk.add(it.ExpiresAt.Add(confirmGrace).Sub(e.clk.now()))
	it = e.deliver(ids[0])
	assert.Equal(t, contract.ResultExpired, result(t, it))
	assert.Equal(t, contract.OutboxItem{}, it.Confirm.Item, "the item is forgotten once it ends")
	got := e.sendResults()
	require.Len(t, got, 1)
	assert.Equal(t, contract.NotifyResult{ID: "c1", State: contract.ResultExpired, At: rfc3339(e.clk.now())},
		got[0].Result)
}

// TestConfirmOnlyModule: a module that declares only confirm has the confirm switch and no other.
func TestConfirmOnlyModule(t *testing.T) {
	e := newConfirmEnv(t)
	e.reg.put(core.Module{ID: vault, Name: "Vault", State: core.ModuleRunning},
		contract.Manifest{ID: string(vault), Name: "Vault", Notify: []string{contract.NotifyConfirm}})
	vaultSwitches := func() any {
		a := e.do(aliceApp, http.MethodGet, "/api/me/notify", nil)
		require.Equal(t, http.StatusOK, a.code)
		mods, _ := a.body["modules"].([]any)
		for _, m := range mods {
			if m, _ := m.(map[string]any); m["id"] == "vault" {
				return m
			}
		}
		return nil
	}
	assert.Equal(t, map[string]any{"id": "vault", "name": "Vault", "kinds": []any{"confirm"}, "confirm": true},
		vaultSwitches())
	assert.Equal(t, http.StatusBadRequest, e.do(aliceApp, http.MethodPut, "/api/me/notify/vault",
		map[string]any{"alert": false}).code, "the module sends no alerts")
	assert.Equal(t, http.StatusNoContent, e.do(aliceApp, http.MethodPut, "/api/me/notify/vault",
		map[string]any{"confirm": false}).code)
	assert.Equal(t, map[string]any{"id": "vault", "name": "Vault", "kinds": []any{"confirm"}, "confirm": false},
		vaultSwitches())
}

// TestConfirmMute (SR1 L5): with the module's confirm switch off, a confirmation still opens and waits in the app's
// list, but no push is sent and no urgent slot is spent; the switch is the person's own, per module; switched back on,
// the next one is pushed again.
func TestConfirmMute(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	e.keyed(newPhone(t, "dBella-iPhone-000001"), bella)
	require.Equal(t, http.StatusNoContent, e.do(aliceApp, http.MethodPut, "/api/me/notify/vault",
		map[string]any{"confirm": false}).code)

	ids := e.takeVault(e.confirmItem("c1", alice, contract.RequiresDevice), e.confirmItem("c2", bella, contract.RequiresDevice))
	muted := e.deliver(ids[0])
	assert.Equal(t, StatePending, muted.State, "open, not denied or refused")
	require.Len(t, muted.Targets, 1)
	assert.Equal(t, TargetQuiet, muted.Targets[0].Status)
	assert.False(t, muted.Urgent)
	assert.Empty(t, e.svc.urgent.m)
	// Bella did not mute it.
	assert.Equal(t, TargetSent, e.deliver(ids[1]).Targets[0].Status)
	require.Len(t, e.relay.pushes(), 1)
	_, outer := e.open(e.relay.pushes()[0])
	assert.Equal(t, "dBella-iPhone-000001", outer["r"])

	// Alice's phone still opens it from the list and can answer it.
	a := e.do(aliceApp, http.MethodGet, "/api/me/confirms", nil)
	list, _ := a.body["confirms"].([]any)
	require.Len(t, list, 1)
	a = e.do(aliceApp, http.MethodGet, "/api/me/confirms/"+ids[0]+"?device="+k.id, nil)
	capability, _ := a.body["cap"].(string)
	require.Len(t, capability, 43)

	require.Equal(t, http.StatusNoContent, e.do(aliceApp, http.MethodPut, "/api/me/notify/vault",
		map[string]any{"confirm": true}).code)
	next := e.takeVault(e.confirmItem("c3", alice, contract.RequiresDevice))
	assert.Equal(t, TargetSent, e.deliver(next[0]).Targets[0].Status)
	assert.Len(t, e.relay.pushes(), 2)
}

// TestConfirmUrgentBudget (SR1 L5): only the first contract.ConfirmUrgentPerHour confirmations of a person and module
// in an hour are time-sensitive; the rest are ordinary pushes, and the hour renews the budget.
func TestConfirmUrgentBudget(t *testing.T) {
	e := newConfirmEnv(t)
	e.keyed(newPhone(t, "dAlice-iPhone-000001"), alice)
	level := func(id string) string {
		e.t.Helper()
		ids := e.takeVault(e.confirmItem(id, alice, contract.RequiresDevice))
		e.deliver(ids[0])
		pushes := e.relay.pushes()
		require.NotEmpty(t, pushes)
		_, outer := e.open(pushes[len(pushes)-1])
		level, _ := outer["aps"].(map[string]any)["interruption-level"].(string)
		a := e.do(aliceApp, http.MethodPost, "/api/me/confirms/"+ids[0], map[string]any{"decision": "denied"})
		require.Equal(t, http.StatusNoContent, a.code)
		return level
	}
	for i := range contract.ConfirmUrgentPerHour {
		assert.Equal(t, "time-sensitive", level(fmt.Sprintf("u%d", i)), "confirmation %d", i)
	}
	assert.Equal(t, "active", level("u-over"))
	e.clk.add(urgentWindow)
	assert.Equal(t, "time-sensitive", level("u-later"))
}

// TestConfirmModuleLabel (SR1 L3): the name a confirmation carries is the module's cleaned name and, last, its id: a
// module called "Vault" is "Vault · evil" when its id is evil; control, format and line-break characters are gone.
func TestConfirmModuleLabel(t *testing.T) {
	assert.Equal(t, "Vault · evil", moduleLabel("Vault", "evil"))
	assert.Equal(t, "Vault · vault · evil", moduleLabel("Vault · vault", "evil"), "the id stays last")
	assert.Equal(t, "Va ult · evil", moduleLabel("Va\u202e\n ult\u200b", "evil"))
	assert.Equal(t, "evil", moduleLabel(" \u202e ", "evil"), "nothing left of the name")

	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	e.reg.put(core.Module{ID: "evil", Name: "Vault\u202e", State: core.ModuleRunning},
		contract.Manifest{ID: "evil", Name: "Vault", Notify: []string{contract.NotifyConfirm}})
	e.reg.enable(accA, "evil", true)
	ids, err := e.svc.Take(ctx, "evil", []contract.OutboxItem{e.confirmItem("c1", alice, contract.RequiresDevice)})
	require.NoError(t, err)
	require.Len(t, ids, 1)
	id := e.st.byItemID(t, "evil", "c1").ID
	e.deliver(id)
	p, _ := e.open(e.relay.pushes()[0])
	assert.Equal(t, "Vault · evil", p.ModuleName)
	a := e.do(aliceApp, http.MethodGet, "/api/me/confirms", nil)
	list, _ := a.body["confirms"].([]any)
	require.Len(t, list, 1)
	assert.Equal(t, "Vault · evil", list[0].(map[string]any)["module_name"])
	a = e.do(aliceApp, http.MethodGet, "/api/me/confirms/"+id+"?device="+k.id, nil)
	assert.Equal(t, "Vault · evil", a.body["module_name"])
}

// TestConfirmLivesWithinTheHubsClock (SR1 L1): a confirmation whose created_at is more than a minute ahead of the
// hub's clock, or whose expires_at is more than 15 minutes and a minute ahead, is refused invalid at intake; a minute
// of skew is fine; the strings are not changed.
func TestConfirmLivesWithinTheHubsClock(t *testing.T) {
	e := newConfirmEnv(t)
	e.keyed(newPhone(t, "dAlice-iPhone-000001"), alice)
	now := e.clk.now()
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	item := func(id string, created, expires time.Duration) contract.OutboxItem {
		oi := e.confirmItem(id, alice, contract.RequiresDevice)
		oi.CreatedAt, oi.ExpiresAt = at(created), at(expires)
		return oi
	}
	year := 365 * 24 * time.Hour
	ids := e.takeVault(
		item("future", year, year+15*time.Minute),
		item("late-start", 2*time.Minute, 12*time.Minute),
		item("skewed", 50*time.Second, 50*time.Second+15*time.Minute),
		item("fresh", 0, 15*time.Minute),
		item("past", -20*time.Minute, -10*time.Minute),
	)
	assert.Equal(t, "refused/invalid", result(t, e.deliver(ids[0])))
	assert.Equal(t, "refused/invalid", result(t, e.deliver(ids[1])))
	assert.Equal(t, StatePending, e.deliver(ids[2]).State, "within the minute of skew")
	assert.Equal(t, StatePending, e.deliver(ids[3]).State)
	assert.Equal(t, "expired", result(t, e.deliver(ids[4])), "already over: expired, as before")

	e.clk.add(31 * 24 * time.Hour)
	a := e.do(aliceApp, http.MethodGet, "/api/me/confirms", nil)
	list, _ := a.body["confirms"].([]any)
	assert.Empty(t, list, "nothing stays approvable for months")
}

// TestConfirmCapabilityIsTheDevicesOwn (SR1 L2): the capability of a phone goes to that phone's app session only: not
// to a browser session, and not to another app session of the person (another passkey), so neither can answer as the
// phone; and the unsigned answers they could make are the phone's alone.
func TestConfirmCapabilityIsTheDevicesOwn(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.cred = []byte("cred-iphone")
	e.hub.passkeys["cred-iphone"] = core.Passkey{PersonID: alice, CredentialID: e.cred}
	d := e.keyed(k, alice)
	d.CredentialID = []byte("cred-iphone")
	require.NoError(t, e.st.PutDevice(ctx, d))
	ids := e.takeVault(e.confirmItem("c1", alice, contract.RequiresDevice))
	e.deliver(ids[0])
	get := func(w who) answer {
		return e.do(w, http.MethodGet, "/api/me/confirms/"+ids[0]+"?device="+k.id, nil)
	}

	a := get(aliceApp)
	capability, _ := a.body["cap"].(string)
	assert.Len(t, capability, 43, "the phone's own session")

	a = get(aliceBrowser)
	require.Equal(t, http.StatusOK, a.code)
	assert.Nil(t, a.body["cap"], "a browser session never gets a phone's capability")
	assert.Equal(t, "open", a.body["state"], "but sees the confirmation")

	e.cred = []byte("cred-old-phone")
	a = get(aliceApp)
	require.Equal(t, http.StatusOK, a.code)
	assert.Nil(t, a.body["cap"], "nor does another app session of the person")

	// Without it, the unsigned failure a browser could have filed as "from the phone" has no door.
	forged := e.answerConfirm(ids[0], map[string]any{"cap": strings.Repeat("A", 43), "device": k.id,
		"decision": "failed", "reason": "receiver_changed", "decided_at": ms(e.clk.now())})
	assert.Equal(t, http.StatusNotFound, forged.code)
	assert.Equal(t, StatePending, e.deliver(ids[0]).State)

	// A device that remembers no passkey cannot tell its sessions apart: any app session of its person has it.
	e.cred = nil
	d.CredentialID = nil
	require.NoError(t, e.st.PutDevice(ctx, d))
	a = get(aliceApp)
	assert.Len(t, a.body["cap"], 43)
}

// TestDeviceKeysOnlyFromTheDevicesOwnSession (SR1 L2): another app session of the person (another passkey) cannot
// replace an entry's keys or take its passkey over, unless it has a fresh step-up; the entry's own session can.
func TestDeviceKeysOnlyFromTheDevicesOwnSession(t *testing.T) {
	e := newConfirmEnv(t)
	k, evil := newPhone(t, "dAlice-iPhone-000001"), newPhone(t, "dAlice-iPhone-000001")
	e.cred = []byte("cred-iphone")
	require.Equal(t, http.StatusCreated, e.register(aliceApp, k.id, false).code)
	put := func(p phone, header ...string) answer {
		return e.do(aliceApp, http.MethodPut, "/api/me/devices/"+k.id, map[string]any{"keys": p.wire(t, hubURL, k.id)},
			header...)
	}
	require.Equal(t, http.StatusOK, put(k).code, "the entry's own session sets its keys")
	stored := func() Device {
		d, err := e.st.GetDevice(ctx, k.id)
		require.NoError(t, err)
		return d
	}
	assert.Equal(t, k.signPub(), stored().Keys.Sign)

	e.cred = []byte("cred-old-phone")
	a := put(evil)
	assert.Equal(t, http.StatusForbidden, a.code, "%v", a.body)
	assert.Equal(t, "step_up_required", a.body["error"])
	assert.Equal(t, k.signPub(), stored().Keys.Sign, "the keys stay")
	// It may still refresh the tokens, but the entry stays its own passkey's.
	tokens := map[string]any{"alert_token": tokenHex(k.id, "z")}
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+k.id, tokens)
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	assert.Equal(t, []byte("cred-iphone"), stored().CredentialID)
	assert.Equal(t, http.StatusForbidden, put(evil).code, "so the passkey cannot be taken by a plain put either")

	// With a fresh passkey step-up, the person may take it over.
	fresh := e.clk.now().Add(time.Minute).Format(time.RFC3339)
	require.Equal(t, http.StatusOK, put(evil, "X-Test-Step-Up", fresh).code)
	assert.Equal(t, evil.signPub(), stored().Keys.Sign)
	assert.Equal(t, []byte("cred-old-phone"), stored().CredentialID)
}

// TestConfirmBundleGoesToItsPhone: a confirmation of a bundle goes only to the phone whose key agreement key the
// bundle is sealed to; with no such phone it ends no_devices/key_gone at once.
func TestConfirmBundleGoesToItsPhone(t *testing.T) {
	e := newConfirmEnv(t)
	k1, k2 := newPhone(t, "dAlice-iPhone-000001"), newPhone(t, "dAlice-iPhone-000002")
	e.keyed(k1, alice)
	e.keyed(k2, alice)
	oi := e.confirmItem("c1", alice, contract.RequiresDevice)
	oi.Bundle = &contract.ConfirmBundle{Form: "add", Value: bundleFor(t, k2, "https://login.example.com"),
		Expect: map[string]string{"site": "https://login.example.com"}, Show: 30}
	gone := e.confirmItem("c2", alice, contract.RequiresDevice)
	gone.Bundle = &contract.ConfirmBundle{Form: "add", Value: bundleFor(t, newPhone(t, "x"), "https://a.example.com"),
		Show: 5}
	ids := e.takeVault(oi, gone)
	it := e.deliver(ids[0])
	require.Len(t, it.Targets, 1)
	assert.Equal(t, k2.id, it.Targets[0].Device)
	require.Len(t, e.relay.pushes(), 1)
	_, outer := e.open(e.relay.pushes()[0])
	assert.Equal(t, k2.id, outer["r"])
	assert.Equal(t, "no_devices/key_gone", result(t, e.deliver(ids[1])))
}

// TestConfirmNoDevices: requires device without any phone with keys ends no_devices/no_keys at once; requires any
// stays open for the web app.
func TestConfirmNoDevices(t *testing.T) {
	e := newConfirmEnv(t)
	e.device("dAlice-iPhone-000001", alice, false)
	ids := e.takeVault(e.confirmItem("c1", alice, contract.RequiresDevice), e.confirmItem("c2", alice, contract.RequiresAny))
	assert.Equal(t, "no_devices/no_keys", result(t, e.deliver(ids[0])))
	it := e.deliver(ids[1])
	assert.Equal(t, StatePending, it.State)
	assert.Empty(t, it.Targets)
	assert.Empty(t, e.relay.pushes())
	a := e.do(aliceApp, http.MethodGet, "/api/me/confirms", nil)
	require.Equal(t, http.StatusOK, a.code)
	list, _ := a.body["confirms"].([]any)
	require.Len(t, list, 1)
	assert.Equal(t, ids[1], list[0].(map[string]any)["id"])
	assert.Equal(t, true, list[0].(map[string]any)["web"])
}

// TestConfirmLimits: 5 open per person and module, then 6 in ten minutes, then refused rate_limited; another person
// and another module have their own.
func TestConfirmLimits(t *testing.T) {
	e := newConfirmEnv(t)
	e.keyed(newPhone(t, "dAlice-iPhone-000001"), alice)
	var items []contract.OutboxItem
	for i := range 6 {
		items = append(items, e.confirmItem(fmt.Sprintf("c%d", i), alice, contract.RequiresDevice))
	}
	ids := e.takeVault(items...)
	for _, id := range ids[:5] {
		assert.Equal(t, StatePending, e.deliver(id).State)
	}
	assert.Equal(t, "refused/rate_limited", result(t, e.deliver(ids[5])), "a sixth while five are open")

	// Decided ones make room, up to ConfirmMaxPer10Min in ten minutes.
	for _, id := range ids[:5] {
		a := e.do(aliceApp, http.MethodPost, "/api/me/confirms/"+id, map[string]any{"decision": "denied"})
		require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	}
	require.Equal(t, 6, contract.ConfirmMaxPer10Min)
	ids = e.takeVault(e.confirmItem("r1", alice, contract.RequiresDevice))
	assert.Equal(t, StatePending, e.deliver(ids[0]).State, "the sixth in ten minutes")
	e.do(aliceApp, http.MethodPost, "/api/me/confirms/"+ids[0], map[string]any{"decision": "denied"})
	ids = e.takeVault(e.confirmItem("x1", alice, contract.RequiresDevice))
	assert.Equal(t, "refused/rate_limited", result(t, e.deliver(ids[0])), "a seventh in ten minutes")
	e.keyed(newPhone(t, "dBella-iPhone-000001"), bella)
	ids = e.takeVault(e.confirmItem("x2", bella, contract.RequiresDevice))
	assert.Equal(t, StatePending, e.deliver(ids[0]).State, "Bella has her own")
	e.clk.add(limitWindow)
	ids = e.takeVault(e.confirmItem("x3", alice, contract.RequiresDevice))
	assert.Equal(t, StatePending, e.deliver(ids[0]).State, "ten minutes later")
}

// TestConfirmApproved: the phone fetches the confirmation with its capability, hashes the item the hub hands it,
// signs its approval; the module gets it once with the device's public key, and its own check passes.
func TestConfirmApproved(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	oi := e.confirmItem("c1", alice, contract.RequiresDevice)
	ids := e.takeVault(oi)
	id := ids[0]
	e.deliver(id)
	capability := e.capOf(k.id)

	doc, item := e.fetch(id, capability)
	assert.Equal(t, "open", doc["state"])
	assert.Equal(t, hubURL, doc["hub"])
	assert.Equal(t, id, doc["id"])
	assert.Equal(t, "vault", doc["module"])
	assert.Equal(t, "Vault · vault", doc["module_name"])
	assert.Nil(t, doc["cap"])
	assert.Equal(t, oi, item, "the module's item exactly")
	assert.Equal(t, confirm.RequestHash(hubURL, "vault", oi), confirm.RequestHash(hubURL, "vault", item))
	for name, path := range map[string]string{
		"no cap":    PublicPrefix + "/confirms/" + id,
		"wrong cap": PublicPrefix + "/confirms/" + id + "?cap=" + strings.Repeat("A", 43),
		"unknown":   PublicPrefix + "/confirms/ntf_zzzzzzzzzzzzzzzz?cap=" + capability,
		"not an id": PublicPrefix + "/confirms/hello?cap=" + capability,
	} {
		a := e.do(nobody, http.MethodGet, path, nil)
		assert.Equal(t, http.StatusNotFound, a.code, name)
	}

	decided := ms(e.clk.now()) + 1234
	a := e.answerConfirm(id, k.answerBody(t, capability, item, "approved", "", decided, "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	a = e.answerConfirm(id, k.answerBody(t, capability, item, "denied", "", decided, "", false))
	assert.Equal(t, http.StatusConflict, a.code)
	assert.Equal(t, "decided", a.body["error"])
	assert.Equal(t, "approved", a.body["state"])
	doc, _ = e.fetch(id, capability)
	assert.Equal(t, map[string]any{"state": "approved"}, doc)

	got := e.sendResults()
	require.Len(t, got, 1)
	r := got[0].Result
	assert.Equal(t, "c1", r.ID)
	assert.Equal(t, contract.ResultApproved, r.State)
	assert.Equal(t, "iPhone", r.Device)
	assert.Equal(t, alice, got[0].Person)
	require.NotNil(t, r.Confirm)
	assert.Equal(t, contract.ViaDevice, r.Confirm.Via)
	assert.Equal(t, decided, r.Confirm.DecidedAt)
	assert.Equal(t, k.kid(), r.Confirm.DeviceKey)
	assert.Equal(t, confirm.Encode(k.signPub()), r.Confirm.DevicePub)
	require.NoError(t, confirm.VerifyAnswer(hubURL, "vault", oi, r), "the module's own check")
	assert.Len(t, e.sendResults(), 1, "once")
}

// TestConfirmAnswerRefusals: every answer that is not the device's own valid decision is refused, and leaves the
// confirmation open.
func TestConfirmAnswerRefusals(t *testing.T) {
	e := newConfirmEnv(t)
	k, other := newPhone(t, "dAlice-iPhone-000001"), newPhone(t, "dAlice-iPhone-000002")
	e.keyed(k, alice)
	e.keyed(other, alice)
	oi := e.confirmItem("c1", alice, contract.RequiresDevice)
	id := e.takeVault(oi)[0]
	e.deliver(id)
	capability, otherCap := e.capOf(k.id), e.capOf(other.id)
	now := ms(e.clk.now())
	tampered := oi
	tampered.Code = "9999"
	forged := k.answerBody(t, capability, oi, "approved", "", now, "", true)
	forged["sig"] = other.answerBody(t, capability, oi, "approved", "", now, "", true)["sig"]
	notMine := other.answerBody(t, capability, oi, "approved", "", now, "", true)
	notMine["device"] = k.id
	for name, tt := range map[string]struct {
		body  map[string]any
		code  int
		error string
	}{
		"an unsigned approval":           {k.answerBody(t, capability, oi, "approved", "", now, "", false), 400, "invalid"},
		"a signature over another item":  {k.answerBody(t, capability, tampered, "approved", "", now, "", true), 400, "invalid"},
		"another key's signature":        {forged, 400, "invalid"},
		"another device's key":           {notMine, 400, "invalid"},
		"an envelope where none belongs": {k.answerBody(t, capability, oi, "approved", "", now, "fhenv.v1.x.y", true), 400, "invalid"},
		"a reason on an approval":        {k.answerBody(t, capability, oi, "approved", "open", now, "", true), 400, "invalid"},
		"an unknown reason":              {k.answerBody(t, capability, oi, "failed", "bored", now, "", true), 400, "invalid"},
		"an unknown decision":            {k.answerBody(t, capability, oi, "maybe", "", now, "", true), 400, "invalid"},
		"no time":                        {k.answerBody(t, capability, oi, "denied", "", 0, "", false), 400, "invalid"},
		"decided after expires_at":       {k.answerBody(t, capability, oi, "denied", "", ms(e.st.item(t, id).ExpiresAt)+1, "", false), 410, "expired"},
		"another device's capability":    {k.answerBody(t, otherCap, oi, "denied", "", now, "", false), 404, "not_found"},
		"no device":                      {map[string]any{"cap": capability, "decision": "denied", "decided_at": now}, 400, "invalid"},
		"a wrong capability":             {k.answerBody(t, strings.Repeat("A", 43), oi, "denied", "", now, "", false), 404, "not_found"},
	} {
		a := e.answerConfirm(id, tt.body)
		assert.Equal(t, tt.code, a.code, "%s: %v", name, a.body)
		assert.Equal(t, tt.error, a.body["error"], name)
	}
	assert.Equal(t, StatePending, e.st.item(t, id).State)

	// A plain denial, without Face ID: no signature, no key.
	a := e.answerConfirm(id, k.answerBody(t, capability, oi, "denied", "", now, "", false))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	got := e.sendResults()
	require.Len(t, got, 1)
	assert.Equal(t, contract.ResultDenied, got[0].Result.State)
	assert.Equal(t, &contract.ConfirmAnswer{Via: contract.ViaDevice, DecidedAt: now}, got[0].Result.Confirm)

	// A signed failure with its reason.
	id = e.takeVault(e.confirmItem("c2", alice, contract.RequiresDevice))[0]
	e.deliver(id)
	_, item := e.fetch(id, e.capOfItem(k.id, id))
	a = e.answerConfirm(id, k.answerBody(t, e.capOfItem(k.id, id), item, "failed", "mismatch", now, "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	assert.Equal(t, "failed/mismatch", result(t, e.st.item(t, id)))
}

// capOfItem is the capability of device in the push of notification id.
func (e *env) capOfItem(device, id string) string {
	e.t.Helper()
	for _, req := range e.relay.pushes() {
		if p, outer := e.open(req); outer["r"] == device && p.ID == id {
			return p.Cap
		}
	}
	e.t.Fatalf("no push of %s to %s", id, device)
	return ""
}

// TestConfirmEnvelope: an approval of a bundle for a receiver carries an envelope sealed to the receiver's key, which
// the module gets once and the hub then forgets; an approval without it is refused.
func TestConfirmEnvelope(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	rc := newReceiver(t, e.clk.now())
	oi := e.confirmItem("lr_7", alice, contract.RequiresDevice)
	oi.Bundle = &contract.ConfirmBundle{Form: "add", Value: bundleFor(t, k, "https://login.example.com"),
		Expect: map[string]string{"site": "https://login.example.com"}, Receiver: &rc.wire,
		Context: `{"v":1,"req":"lr_7"}`}
	id := e.takeVault(oi)[0]
	e.deliver(id)
	capability := e.capOf(k.id)
	_, item := e.fetch(id, capability)
	require.Equal(t, oi, item)

	// What the phone does: open the bundle, check expect, seal the envelope.
	b, err := confirm.OpenBundle(k.agree, confirm.PublicKey(k.bundle), item.Bundle.Value, hubURL, "vault", item.Account,
		item.Person, item.Bundle.Form)
	require.NoError(t, err)
	require.True(t, confirm.CheckExpect(b, item.Bundle.Expect))
	now := ms(e.clk.now())
	env, err := confirm.SealEnvelope(k.sign, rc.key.PublicKey().Bytes(), confirm.Envelope{V: 1, Confirm: item.ID,
		Request: confirm.Encode(confirm.RequestHash(hubURL, "vault", item)), Context: item.Bundle.Context,
		Values: b.Values, Bound: b.Bound, ApprovedAt: now}, hubURL, "vault", rc.wire.ID)
	require.NoError(t, err)

	a := e.answerConfirm(id, k.answerBody(t, capability, item, "approved", "", now, "", true))
	assert.Equal(t, http.StatusBadRequest, a.code, "an approval for a receiver needs its envelope")
	a = e.answerConfirm(id, k.answerBody(t, capability, item, "approved", "", now, env, true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)

	got := e.sendResults()
	require.Len(t, got, 1)
	r := got[0].Result
	require.NoError(t, confirm.VerifyAnswer(hubURL, "vault", oi, r))
	assert.Equal(t, env, r.Confirm.Envelope)
	opened, err := confirm.OpenEnvelope(rc.key, r.Confirm.Envelope, hubURL, "vault", rc.wire.ID, "lr_7")
	require.NoError(t, err)
	assert.Equal(t, "hunter2", opened.Values["password"])
	stored := e.st.item(t, id)
	require.NotNil(t, stored.Result.Confirm)
	assert.Empty(t, stored.Result.Confirm.Envelope, "forgotten once the module took it")
	assert.Equal(t, r.Confirm.Sig, stored.Result.Confirm.Sig)
	assert.Equal(t, contract.OutboxItem{}, stored.Confirm.Item)
}

// TestConfirmEnvelopeForgottenWhenDropped: a result the module never takes is dropped after a day, its envelope with
// it.
func TestConfirmEnvelopeForgottenWhenDropped(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	rc := newReceiver(t, e.clk.now())
	oi := e.confirmItem("lr_8", alice, contract.RequiresDevice)
	oi.Bundle = &contract.ConfirmBundle{Form: "add", Value: bundleFor(t, k, "https://login.example.com"),
		Receiver: &rc.wire}
	id := e.takeVault(oi)[0]
	e.deliver(id)
	now := ms(e.clk.now())
	env, err := confirm.SealEnvelope(k.sign, rc.key.PublicKey().Bytes(), confirm.Envelope{V: 1, Confirm: oi.ID,
		Request: confirm.Encode(confirm.RequestHash(hubURL, "vault", oi)), Values: map[string]string{"password": "x"},
		ApprovedAt: now}, hubURL, "vault", rc.wire.ID)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent,
		e.answerConfirm(id, k.answerBody(t, e.capOf(k.id), oi, "approved", "", now, env, true)).code)
	e.mods.resultErr = errBoom
	it := e.st.item(t, id)
	require.NoError(t, e.svc.SendResult(ctx, it))
	assert.Equal(t, env, e.st.item(t, id).Result.Confirm.Envelope, "kept while it may still go")
	e.clk.add(resultLife)
	require.NoError(t, e.svc.SendResult(ctx, e.st.item(t, id)))
	it = e.st.item(t, id)
	assert.False(t, it.ResultPending)
	assert.Empty(t, it.Result.Confirm.Envelope)
}

// TestConfirmGrace: an answer decided before expires_at is taken up to 15 s after it, and none later.
func TestConfirmGrace(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	oi, oi2 := e.confirmItem("c1", alice, contract.RequiresDevice), e.confirmItem("c2", alice, contract.RequiresDevice)
	ids := e.takeVault(oi, oi2)
	e.deliver(ids[0])
	e.deliver(ids[1])
	expires := e.st.item(t, ids[0]).ExpiresAt
	e.clk.add(expires.Sub(e.clk.now()) + 10*time.Second)
	a := e.answerConfirm(ids[0], k.answerBody(t, e.capOfItem(k.id, ids[0]), oi, "approved", "", ms(expires)-1, "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	e.clk.add(5 * time.Second)
	a = e.answerConfirm(ids[1], k.answerBody(t, e.capOfItem(k.id, ids[1]), oi2, "approved", "", ms(expires)-1, "", true))
	assert.Equal(t, http.StatusGone, a.code)
	assert.Equal(t, "expired", a.body["error"])
	doc, _ := e.fetch(ids[1], e.capOfItem(k.id, ids[1]))
	assert.Equal(t, map[string]any{"state": "expired"}, doc, "expired before the next round records it")
}

// TestConfirmKeysReplaced: new keys end the open confirmations of bundles sealed to the old key (key_gone); one
// without a bundle stays, and takes only the new key's signature.
func TestConfirmKeysReplaced(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	plain := e.confirmItem("c1", alice, contract.RequiresDevice)
	sealed := e.confirmItem("c2", alice, contract.RequiresDevice)
	sealed.Bundle = &contract.ConfirmBundle{Form: "add", Value: bundleFor(t, k, "https://a.example.com"), Show: 10}
	ids := e.takeVault(plain, sealed)
	e.deliver(ids[0])
	e.deliver(ids[1])
	capability := e.capOfItem(k.id, ids[0])

	k2 := newPhone(t, k.id)
	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/"+k.id, map[string]any{"keys": k2.wire(t, hubURL, k.id)})
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	assert.False(t, e.st.item(t, ids[1]).NextAt.After(e.clk.now()), "looked at again at once")
	e.deliver(ids[0])
	assert.Equal(t, "no_devices/key_gone", result(t, e.deliver(ids[1])))
	it := e.st.item(t, ids[0])
	assert.Equal(t, StatePending, it.State)

	now := ms(e.clk.now())
	a = e.answerConfirm(ids[0], k.answerBody(t, capability, plain, "approved", "", now, "", true))
	assert.Equal(t, http.StatusBadRequest, a.code, "the old key no longer counts")
	a = e.answerConfirm(ids[0], k2.answerBody(t, capability, plain, "approved", "", now, "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	assert.Len(t, e.relay.pushes(), 2, "nothing was pushed again")
}

// TestConfirmDeviceRemoved: a confirmation that needs a device ends no_devices once its only phone is deleted.
func TestConfirmDeviceRemoved(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	ids := e.takeVault(e.confirmItem("c1", alice, contract.RequiresDevice), e.confirmItem("c2", alice, contract.RequiresAny))
	e.deliver(ids[0])
	e.deliver(ids[1])
	require.Equal(t, http.StatusNoContent, e.do(aliceApp, http.MethodDelete, "/api/me/devices/"+k.id, nil).code)
	assert.Equal(t, "no_devices/no_keys", result(t, e.deliver(ids[0])))
	assert.Equal(t, StatePending, e.deliver(ids[1]).State, "requires any stays open for the web app")
}

// TestConfirmQuietPhone: a phone with keys but no alert token gets no push, yet confirms from the app's list.
func TestConfirmQuietPhone(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	d := e.keyed(k, alice)
	d.AlertToken = ""
	require.NoError(t, e.st.PutDevice(ctx, d))
	oi := e.confirmItem("c1", alice, contract.RequiresDevice)
	id := e.takeVault(oi)[0]
	it := e.deliver(id)
	assert.Equal(t, StatePending, it.State)
	require.Len(t, it.Targets, 1)
	assert.Equal(t, TargetQuiet, it.Targets[0].Status)
	assert.Empty(t, e.relay.pushes())

	a := e.do(aliceApp, http.MethodGet, "/api/me/confirms/"+id+"?device="+k.id, nil)
	require.Equal(t, http.StatusOK, a.code)
	capability, _ := a.body["cap"].(string)
	require.Len(t, capability, 43)
	a = e.answerConfirm(id, k.answerBody(t, capability, oi, "approved", "", ms(e.clk.now()), "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
}

// TestConfirmSessionRoutes: the person's list, a confirmation opened from it with the device's capability, a denial
// from any session, an approval only of requires any without a bundle and only after a fresh step-up.
func TestConfirmSessionRoutes(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	e.keyed(newPhone(t, "dBella-iPhone-000001"), bella)
	rc := newReceiver(t, e.clk.now())
	device := e.confirmItem("c1", alice, contract.RequiresDevice)
	device.Bundle = &contract.ConfirmBundle{Form: "add", Value: bundleFor(t, k, "https://a.example.com"),
		Receiver: &rc.wire}
	ids := e.takeVault(device)
	e.clk.add(time.Second)
	anyItem := e.confirmItem("c2", alice, contract.RequiresAny)
	ids = append(ids, e.takeVault(anyItem)...)
	ids = append(ids, e.takeVault(e.confirmItem("c3", bella, contract.RequiresAny))...)
	for _, id := range ids {
		e.deliver(id)
	}

	a := e.do(aliceBrowser, http.MethodGet, "/api/me/confirms", nil)
	require.Equal(t, http.StatusOK, a.code)
	b, err := json.Marshal(a.body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"confirms":[
		{"id":"`+ids[1]+`","module":"vault","module_name":"Vault · vault","title":"Send the message?",
		 "lines":["To: Bella","Zoë's agent asked"],"code":"4821","requires":"any",
		 "created_at":"2026-12-10T09:00:01.000Z","expires_at":"2026-12-10T09:02:01.000Z","web":true},
		{"id":"`+ids[0]+`","module":"vault","module_name":"Vault · vault","title":"Send the message?",
		 "lines":["To: Bella","Zoë's agent asked"],"code":"4821","requires":"device",
		 "created_at":"2026-12-10T09:00:00.000Z","expires_at":"2026-12-10T09:02:00.000Z","web":false,
		 "receiver":{"name":"Mac (Paseo)","fingerprint":"`+confirm.Fingerprint(confirm.PublicKey(rc.identity))+`"}}]}`,
		string(b), "newest first; Bella's is hers")

	// One confirmation, with the capability of the viewer's own device it went to only.
	a = e.do(aliceApp, http.MethodGet, "/api/me/confirms/"+ids[0]+"?device="+k.id, nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Equal(t, e.capOfItem(k.id, ids[0]), a.body["cap"])
	assert.Equal(t, "open", a.body["state"])
	assert.NotNil(t, a.body["item"])
	a = e.do(aliceApp, http.MethodGet, "/api/me/confirms/"+ids[0]+"?device=dBella-iPhone-000001", nil)
	require.Equal(t, http.StatusOK, a.code)
	assert.Nil(t, a.body["cap"], "not a device of the viewer's")
	assert.Equal(t, http.StatusNotFound, e.do(bellaApp, http.MethodGet, "/api/me/confirms/"+ids[0], nil).code)
	assert.Equal(t, http.StatusNotFound, e.do(aliceApp, http.MethodGet, "/api/me/confirms/ntf_zzzzzzzzzzzzzzzz", nil).code)

	// Approving: a device's confirmation never on the web; requires any after a fresh step-up only.
	fresh := e.clk.now().Add(time.Minute).Format(time.RFC3339)
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/confirms/"+ids[0], map[string]any{"decision": "approved"},
		"X-Test-Step-Up", fresh)
	assert.Equal(t, http.StatusForbidden, a.code)
	assert.Equal(t, "device_required", a.body["error"])
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/confirms/"+ids[1], map[string]any{"decision": "approved"})
	assert.Equal(t, http.StatusForbidden, a.code)
	assert.Equal(t, "step_up_required", a.body["error"])
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/confirms/"+ids[1], map[string]any{"decision": "approved"},
		"X-Test-Step-Up", e.clk.now().Format(time.RFC3339))
	assert.Equal(t, "step_up_required", a.body["error"], "a step-up that ends now is not fresh")
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/confirms/"+ids[1], map[string]any{"decision": "maybe"})
	assert.Equal(t, http.StatusBadRequest, a.code)
	a = e.do(bellaApp, http.MethodPost, "/api/me/confirms/"+ids[1], map[string]any{"decision": "denied"})
	assert.Equal(t, http.StatusNotFound, a.code, "not hers")
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/confirms/"+ids[1], map[string]any{"decision": "approved"},
		"X-Test-Step-Up", fresh)
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/confirms/"+ids[1], map[string]any{"decision": "denied"})
	assert.Equal(t, http.StatusConflict, a.code)
	assert.Equal(t, "approved", a.body["state"])

	// Any session denies a device's confirmation.
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/confirms/"+ids[0], map[string]any{"decision": "denied"})
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	a = e.answerConfirm(ids[0], k.answerBody(t, e.capOfItem(k.id, ids[0]), device, "denied", "", ms(e.clk.now()), "", false))
	assert.Equal(t, http.StatusConflict, a.code)
	assert.Equal(t, "denied", a.body["state"])

	got := e.sendResults()
	require.Len(t, got, 2)
	byID := map[string]contract.NotifyResult{got[0].Result.ID: got[0].Result, got[1].Result.ID: got[1].Result}
	at := ms(e.clk.now())
	assert.Equal(t, contract.ResultApproved, byID["c2"].State)
	assert.Equal(t, &contract.ConfirmAnswer{Via: contract.ViaPasskey, DecidedAt: at}, byID["c2"].Confirm)
	assert.Equal(t, contract.ResultDenied, byID["c1"].State)
	assert.Equal(t, &contract.ConfirmAnswer{Via: contract.ViaSession, DecidedAt: at}, byID["c1"].Confirm)
	a = e.do(aliceApp, http.MethodGet, "/api/me/confirms", nil)
	assert.Equal(t, map[string]any{"confirms": []any{}}, a.body)

	// Past expires_at the web takes nothing.
	ids = e.takeVault(e.confirmItem("c4", alice, contract.RequiresAny))
	e.deliver(ids[0])
	e.clk.add(2*time.Minute + time.Second)
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/confirms/"+ids[0], map[string]any{"decision": "denied"})
	assert.Equal(t, http.StatusGone, a.code)
}

// TestHoldsAgreeKey: the check of a form's bundle: the key agreement key of a device of that person and account.
func TestHoldsAgreeKey(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	kid := confirm.KID(k.agreePub())
	for name, tt := range map[string]struct {
		acc  core.AccountID
		p    core.PersonID
		kid  string
		want bool
	}{
		"hers":                  {accA, alice, kid, true},
		"the signing key's id":  {accA, alice, k.kid(), false},
		"another person":        {accA, bella, kid, false},
		"another account":       {accB, alice, kid, false},
		"no key id":             {accA, alice, "", false},
		"a key nobody holds":    {accA, alice, confirm.KID(newPhone(t, "x").agreePub()), false},
		"of a bundle she holds": {accA, alice, confirm.BundleKID(bundleFor(t, k, "https://a.example.com")), true},
	} {
		got, err := e.svc.HoldsAgreeKey(ctx, tt.acc, tt.p, tt.kid)
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, name)
	}

	// The ids a form's bundle may be sealed to: her iPhones' agree keys, sorted; not a phone without keys.
	k2 := newPhone(t, "dAlice-iPhone-000002")
	e.keyed(k2, alice)
	e.device("dAlice-iPhone-000003", alice, false)
	want := []string{kid, confirm.KID(k2.agreePub())}
	slices.Sort(want)
	kids, err := e.svc.AgreeKIDs(ctx, accA, alice)
	require.NoError(t, err)
	assert.Equal(t, want, kids)
	kids, err = e.svc.AgreeKIDs(ctx, accA, bella)
	require.NoError(t, err)
	assert.Equal(t, []string{}, kids, "none, as an empty list")
	kids, err = e.svc.AgreeKIDs(ctx, accB, alice)
	require.NoError(t, err)
	assert.Empty(t, kids, "not another account's")
}

// TestConfirmErasePerson: a person who leaves ends their open confirmations refused, and their capabilities at once.
func TestConfirmErasePerson(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	id := e.takeVault(e.confirmItem("c1", alice, contract.RequiresDevice))[0]
	e.deliver(id)
	capability := e.capOf(k.id)
	require.NoError(t, e.svc.ErasePerson(ctx, accA, alice))
	assert.Equal(t, "refused/person", result(t, e.st.item(t, id)))
	assert.Equal(t, http.StatusNotFound, e.do(nobody, http.MethodGet, PublicPrefix+"/confirms/"+id+"?cap="+capability, nil).code)
}

// TestConfirmLogsHoldNoContent: titles, lines, codes, bundles, keys, signatures, capabilities and envelopes never
// reach a log line.
func TestConfirmLogsHoldNoContent(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	const id = "dAlice-iPhone-000001"
	body := map[string]any{"platform": "ios", "bundle": iosApp, "env": "production", "voip_token": tokenHex(id, "v"),
		"alert_token": tokenHex(id, "a"), "seal_key": b64(make([]byte, 32)), "name": "iPhone", "keys": k.wire(t, hubURL, id)}
	require.Equal(t, http.StatusCreated, e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, body).code)
	e.devKeys[id] = make([]byte, 32)
	rc := newReceiver(t, e.clk.now())
	oi := e.confirmItem("lr_9", alice, contract.RequiresDevice)
	oi.Title, oi.Lines, oi.Code = "Title-marker?", []string{"Line-marker"}, "MARK42"
	oi.Bundle = &contract.ConfirmBundle{Form: "add", Value: bundleFor(t, k, "https://a.example.com"),
		Receiver: &rc.wire, Context: "Context-marker"}
	nid := e.takeVault(oi)[0]
	e.deliver(nid)
	capability := e.capOf(k.id)
	now := ms(e.clk.now())
	env, err := confirm.SealEnvelope(k.sign, rc.key.PublicKey().Bytes(), confirm.Envelope{V: 1, Confirm: oi.ID,
		Request: confirm.Encode(confirm.RequestHash(hubURL, "vault", oi)), Context: oi.Bundle.Context,
		Values: map[string]string{"password": "x"}, ApprovedAt: now}, hubURL, "vault", rc.wire.ID)
	require.NoError(t, err)
	answer := k.answerBody(t, capability, oi, "approved", "", now, env, true)
	require.Equal(t, http.StatusNoContent, e.answerConfirm(nid, answer).code)
	e.sendResults()
	secrets := []string{"Title-marker", "Line-marker", "MARK42", "Context-marker", oi.Bundle.Value, rc.wire.Identity,
		rc.wire.Key, rc.wire.KeySig, capability, env, answer["sig"].(string), confirm.Encode(k.signPub()),
		confirm.Encode(k.agreePub())}
	for _, entry := range e.logs.All() {
		line := entry.Message
		for k, v := range entry.ContextMap() {
			line += " " + k + "=" + toString(v)
		}
		for _, s := range secrets {
			assert.NotContains(t, line, s)
		}
	}
	for _, entry := range e.hub.audited() {
		for _, v := range entry.Detail {
			for _, s := range secrets {
				assert.NotContains(t, v, s)
			}
		}
	}
	assert.NotEmpty(t, e.logs.All())
}
