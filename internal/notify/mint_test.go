package notify

import (
	"crypto/rand"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// vaultForms are the forms of the fixture module for mints: "add" with two text fields, a login and a password sealed
// to the device, a note (a textarea) and a token sealed to the module.
func vaultForms() map[string]contract.Form {
	label := func(s string) map[string]string { return map[string]string{"en": s} }
	return map[string]contract.Form{"add": {Title: label("Add a login"), Fields: []contract.SetupField{
		{Key: "site", Label: label("Site"), Type: contract.FieldText},
		{Key: "alias", Label: label("Name"), Type: contract.FieldText},
		{Key: "login", Label: label("Login"), Type: contract.FieldSealed, Seal: contract.SealDevice,
			Autocomplete: "username"},
		{Key: "password", Label: label("Password"), Type: contract.FieldSealed, Seal: contract.SealDevice,
			Autocomplete: "new-password"},
		{Key: "note", Label: label("Note"), Type: contract.FieldTextarea},
		{Key: "token", Label: label("Token"), Type: contract.FieldSealed},
	}}}
}

// newMintEnv is newConfirmEnv with vault's forms in its manifest.
func newMintEnv(t *testing.T) *env {
	t.Helper()
	e := newConfirmEnv(t)
	e.reg.put(core.Module{ID: vault, Name: "Vault", State: core.ModuleRunning},
		contract.Manifest{ID: string(vault), Name: "Vault", Notify: []string{contract.NotifyAlert, contract.NotifyConfirm},
			Forms: vaultForms()})
	return e
}

// minting stores an iPhone of Alice with device keys k whose registration lists the trust and mint features.
func (e *env) minting(k phone) {
	e.t.Helper()
	d := e.keyed(k, alice)
	d.ConfirmFeatures = []string{contract.ConfirmFeatureMint, contract.ConfirmFeatureTrust}
	require.NoError(e.t, e.st.PutDevice(ctx, d))
}

// mintItem is a valid mint confirmation of module vault for person p: create a login on example.com with a given
// login and a generated password, for receiver r when it is not nil.
func (e *env) mintItem(id string, p core.PersonID, r *receiver) contract.OutboxItem {
	e.t.Helper()
	oi := e.confirmItem(id, p, contract.RequiresDevice)
	oi.Title, oi.Lines = "Create a login on example.com?", []string{"Through: Mac (Paseo)", "Zoë's agent asked"}
	oi.Mint = &contract.ConfirmMint{Form: "add", Values: map[string]string{"login": "alice@example.com"},
		Generate: map[string]contract.GenerateRule{"password": {Length: 20, Symbols: contract.SymbolsBasic, Max: 32}},
		Bound:    map[string]string{"site": "https://example.com", "alias": "example.com"}}
	if r != nil {
		w := r.wire
		oi.Mint.Receiver = &w
		oi.Mint.Context = `{"v":1,"req":"lr_7","mode":"signup"}`
	}
	require.NoError(e.t, confirm.CheckItem(oi))
	return oi
}

// minted is what phone k makes for mint item it: the values (given and generated), the bundle sealed to its own key
// and, with a receiver, the envelope.
type minted struct {
	values   map[string]string
	bundle   string
	envelope string
}

func (k phone) mint(t *testing.T, it contract.OutboxItem, approvedAt int64) minted {
	t.Helper()
	m := it.Mint
	values := maps.Clone(m.Values)
	for key, rule := range m.Generate {
		v, err := confirm.Generate(rand.Reader, rule, nil)
		require.NoError(t, err)
		values[key] = v
	}
	bundle, err := confirm.SealBundle(k.bundle, k.agreePub(), confirm.Bundle{V: confirm.BundleVersion, Values: values,
		Bound: m.Bound}, hubURL, string(vault), it.Account, it.Person, m.Form)
	require.NoError(t, err)
	out := minted{values: values, bundle: bundle}
	if r := m.Receiver; r != nil {
		key, err := confirm.DecodeKey(r.Key)
		require.NoError(t, err)
		out.envelope, err = confirm.SealEnvelope(k.sign, key, confirm.Envelope{V: confirm.EnvelopeVersion,
			Confirm: it.ID, Request: confirm.Encode(confirm.RequestHash(hubURL, string(vault), it)), Context: m.Context,
			Values: values, Bound: m.Bound, ApprovedAt: approvedAt, Mint: true}, hubURL, string(vault), r.ID)
		require.NoError(t, err)
	}
	return out
}

// mintBody is the app's answer to mint item it with capability, signed by k with a v2 decision when v2, else v1.
func (k phone) mintBody(t *testing.T, capability string, it contract.OutboxItem, decision, reason string,
	decidedAt int64, envelope, bundle string, v2 bool) map[string]any {
	t.Helper()
	d := confirm.Decision{Request: confirm.RequestHash(hubURL, string(vault), it), Decision: decision, Reason: reason,
		DeviceKey: k.kid(), DecidedAt: decidedAt, Envelope: envelope, Mint: v2, Bundle: bundle}
	sig, err := confirm.Sign(k.sign, d.Statement())
	require.NoError(t, err)
	body := map[string]any{"cap": capability, "device": k.id, "decision": decision, "reason": reason,
		"decided_at": decidedAt, "device_key": k.kid(), "sig": confirm.Encode(sig)}
	if envelope != "" {
		body["envelope"] = envelope
	}
	if bundle != "" {
		body["bundle"] = bundle
	}
	return body
}

// TestConfirmMintIntake: a mint is checked as every confirmation (confirm.CheckItem), and against the module's
// forms when the hub takes it (confirm.CheckMintForms): a password among the given values, a generated field that is
// not sealed to the device, a bound field that is not text, an unknown form, a module without forms are each refused
// invalid.
func TestConfirmMintIntake(t *testing.T) {
	e := newMintEnv(t)
	ok := e.mintItem("m1", alice, nil)
	bad := func(id string, f func(*contract.ConfirmMint)) contract.OutboxItem {
		oi := e.mintItem(id, alice, nil)
		m := *oi.Mint
		m.Values, m.Generate, m.Bound = maps.Clone(m.Values), maps.Clone(m.Generate), maps.Clone(m.Bound)
		f(&m)
		oi.Mint = &m
		return oi
	}
	items := []contract.OutboxItem{ok,
		bad("m2", func(m *contract.ConfirmMint) {
			m.Values["password"] = "hunter2hunter2"
			m.Generate = map[string]contract.GenerateRule{"login": {Length: 12, Symbols: contract.SymbolsNone}}
			delete(m.Values, "login")
		}),
		bad("m3", func(m *contract.ConfirmMint) {
			m.Generate["token"] = contract.GenerateRule{Length: 12, Symbols: "none"}
		}),
		bad("m4", func(m *contract.ConfirmMint) { m.Bound["note"] = "a note" }),
		bad("m5", func(m *contract.ConfirmMint) { m.Form = "edit" }),
		bad("m6", func(m *contract.ConfirmMint) {
			m.Generate["password"] = contract.GenerateRule{Length: 7, Symbols: "basic"}
		}),
		func() contract.OutboxItem {
			oi := e.mintItem("m7", alice, nil)
			oi.Requires = contract.RequiresAny
			return oi
		}(),
	}
	ids := e.takeVault(items...)
	it := e.st.item(t, ids[0])
	assert.Equal(t, StatePending, it.State)
	assert.Equal(t, ok, it.Confirm.Item, "kept exactly as the module wrote it")
	for i, id := range ids[1:] {
		assert.Equal(t, "refused/invalid", result(t, e.st.item(t, id)), items[i+1].ID)
	}

	// A module without forms cannot mint.
	e.reg.put(core.Module{ID: vault, Name: "Vault", State: core.ModuleRunning},
		contract.Manifest{ID: string(vault), Name: "Vault", Notify: []string{contract.NotifyAlert, contract.NotifyConfirm}})
	ids = e.takeVault(e.mintItem("m8", alice, nil))
	assert.Equal(t, "refused/invalid", result(t, e.st.item(t, ids[0])))
}

// TestConfirmMintDelivery: a mint goes only to the person's iPhones whose registration lists mint; with none it ends
// no_devices/no_keys at once, even when other phones have keys; a phone without the feature cannot answer it.
func TestConfirmMintDelivery(t *testing.T) {
	e := newMintEnv(t)
	old, current := newPhone(t, "dAlice-iPhone-000001"), newPhone(t, "dAlice-iPhone-000002")
	e.trusting(old, alice)
	e.minting(current)
	m1 := e.mintItem("m1", alice, nil)
	ids := e.takeVault(m1, e.confirmItem("c1", alice, contract.RequiresDevice))
	it := e.deliver(ids[0])
	assert.Equal(t, StatePending, it.State)
	require.Len(t, it.Targets, 1)
	assert.Equal(t, current.id, it.Targets[0].Device)
	assert.Len(t, e.deliver(ids[1]).Targets, 2, "a confirmation without a mint goes to both")

	// The old phone cannot answer it, even with a well made answer.
	capability := e.capOfItem(current.id, ids[0])
	_, item := e.fetch(ids[0], capability)
	assert.Equal(t, m1, item, "the mint reaches the phone exactly as written")
	made := old.mint(t, item, ms(e.clk.now()))
	a := e.answerConfirm(ids[0], old.mintBody(t, capability, item, "approved", "", ms(e.clk.now()), "", made.bundle, true))
	assert.NotEqual(t, http.StatusNoContent, a.code)

	// Bella's phone has keys and trust but no mint: none can take it.
	e.trusting(newPhone(t, "dBella-iPhone-000001"), bella)
	ids = e.takeVault(e.mintItem("m2", bella, nil))
	assert.Equal(t, "no_devices/no_keys", result(t, e.deliver(ids[0])))
	got := e.sendResults()
	require.NotEmpty(t, got)
	assert.Equal(t, contract.NotifyResult{ID: "m2", State: contract.ResultNoDevices, Reason: contract.ReasonNoKeys,
		At: rfc3339(e.clk.now())}, got[len(got)-1].Result)
}

// TestConfirmMintApproved: the phone mints, seals the bundle to its own key and the envelope to the receiver, and
// signs a v2 decision over both; the module gets the bundle and the envelope once, its own check passes, and the hub
// forgets both once the module took the result. The list shows the mint's receiver; the web never approves a mint.
func TestConfirmMintApproved(t *testing.T) {
	e := newMintEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.minting(k)
	r := newReceiver(t, e.clk.now())
	oi := e.mintItem("m1", alice, &r)
	id := e.takeVault(oi)[0]
	e.deliver(id)

	a := e.do(aliceApp, http.MethodGet, "/api/me/confirms", nil)
	require.Equal(t, http.StatusOK, a.code)
	list, _ := a.body["confirms"].([]any)
	require.Len(t, list, 1)
	entry, _ := list[0].(map[string]any)
	assert.Equal(t, false, entry["web"])
	assert.Equal(t, map[string]any{"name": "Mac (Paseo)", "fingerprint": confirm.Fingerprint(confirm.PublicKey(r.identity))},
		entry["receiver"])
	a = e.do(aliceBrowser, http.MethodPost, "/api/me/confirms/"+id, map[string]any{"decision": "approved"})
	assert.Equal(t, http.StatusForbidden, a.code, "the web never approves a mint")

	capability := e.capOf(k.id)
	_, item := e.fetch(id, capability)
	require.Equal(t, oi, item)
	decided := ms(e.clk.now()) + 700
	made := k.mint(t, item, decided)
	a = e.answerConfirm(id, k.mintBody(t, capability, item, "approved", "", decided, made.envelope, made.bundle, true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	stored := e.st.item(t, id)
	require.NotNil(t, stored.Result)
	assert.Equal(t, made.bundle, stored.Result.Confirm.Bundle, "kept with the result until the module takes it")

	got := e.sendResults()
	require.Len(t, got, 1)
	res := got[0].Result
	assert.Equal(t, contract.ResultApproved, res.State)
	require.NotNil(t, res.Confirm)
	assert.Equal(t, made.bundle, res.Confirm.Bundle)
	assert.Equal(t, made.envelope, res.Confirm.Envelope)
	require.NoError(t, confirm.VerifyAnswer(hubURL, string(vault), oi, res), "the module's own check")
	assert.Equal(t, confirm.KID(k.agreePub()), confirm.BundleKID(res.Confirm.Bundle), "the record's device")
	b, err := confirm.OpenBundle(k.agree, confirm.PublicKey(k.bundle), res.Confirm.Bundle, hubURL, string(vault),
		string(accA), string(alice), "add")
	require.NoError(t, err)
	assert.Equal(t, made.values, b.Values)
	assert.Equal(t, oi.Mint.Bound, b.Bound)
	env, err := confirm.OpenEnvelope(r.key, res.Confirm.Envelope, hubURL, string(vault), "rcv_mac_1", "m1")
	require.NoError(t, err)
	assert.Equal(t, made.values, env.Values)

	after := e.st.item(t, id)
	require.NotNil(t, after.Result.Confirm)
	assert.Empty(t, after.Result.Confirm.Bundle, "forgotten once the module took it")
	assert.Empty(t, after.Result.Confirm.Envelope)
	assert.NotEmpty(t, after.Result.Confirm.Sig)
	for _, entry := range e.hub.audited() {
		for _, v := range entry.Detail {
			assert.NotContains(t, v, "dsealed", "never audited")
		}
	}
	for _, l := range e.logs.All() {
		for k, v := range l.ContextMap() {
			assert.NotContains(t, fmt.Sprint(v), confirm.DevicePrefix, "never logged: %s %s", l.Message, k)
		}
	}
}

// TestConfirmMintWithoutReceiver: a mint without a receiver is approved with the bundle alone; an envelope is refused.
func TestConfirmMintWithoutReceiver(t *testing.T) {
	e := newMintEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.minting(k)
	oi := e.mintItem("m1", alice, nil)
	id := e.takeVault(oi)[0]
	e.deliver(id)
	capability := e.capOf(k.id)
	_, item := e.fetch(id, capability)
	now := ms(e.clk.now())
	made := k.mint(t, item, now)
	r := newReceiver(t, e.clk.now())
	envelope, err := confirm.SealEnvelope(k.sign, r.key.PublicKey().Bytes(), confirm.Envelope{V: 1, Confirm: "m1",
		Values: made.values}, hubURL, string(vault), "rcv_mac_1")
	require.NoError(t, err)
	a := e.answerConfirm(id, k.mintBody(t, capability, item, "approved", "", now, envelope, made.bundle, true))
	assert.Equal(t, http.StatusBadRequest, a.code, "no envelope without a receiver")
	a = e.answerConfirm(id, k.mintBody(t, capability, item, "approved", "", now, "", made.bundle, true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	got := e.sendResults()
	require.Len(t, got, 1)
	require.NoError(t, confirm.VerifyAnswer(hubURL, string(vault), oi, got[0].Result))
	assert.Empty(t, got[0].Result.Confirm.Envelope)
}

// TestConfirmMintAnswerRefusals: an approval of a mint without its bundle, with one that is no bundle, one sealed to
// another phone of the person, one too small for the bound texts, a v1 signature, a bundle on a denial (signed or
// not) or on a confirmation without a mint: each is refused and leaves the confirmation open. A signed failure with
// the reason rules, and a v2 denial, are taken.
func TestConfirmMintAnswerRefusals(t *testing.T) {
	e := newMintEnv(t)
	k, other := newPhone(t, "dAlice-iPhone-000001"), newPhone(t, "dAlice-iPhone-000002")
	e.minting(k)
	e.minting(other)
	r := newReceiver(t, e.clk.now())
	oi := e.mintItem("m1", alice, &r)
	id := e.takeVault(oi)[0]
	e.deliver(id)
	capability := e.capOfItem(k.id, id)
	now := ms(e.clk.now())
	made := k.mint(t, oi, now)
	elsewhere := other.mint(t, oi, now)
	// A bundle sealed to k's key but too small for the bound texts of a mint with a long bound value.
	long := e.mintItem("m2", alice, &r)
	long.Mint.Bound = map[string]string{"site": "https://example.com", "alias": strings.Repeat("a", 300)}
	require.NoError(t, confirm.CheckItem(long))
	small := k.mint(t, oi, now).bundle
	longID := e.takeVault(long)[0]
	e.deliver(longID)
	longCap := e.capOfItem(k.id, longID)
	longMade := k.mint(t, long, now)

	approve := func(envelope, bundle string, v2 bool) map[string]any {
		return k.mintBody(t, capability, oi, "approved", "", now, envelope, bundle, v2)
	}
	unsignedDenial := map[string]any{"cap": capability, "device": k.id, "decision": "denied", "decided_at": now,
		"bundle": made.bundle}
	for name, tt := range map[string]struct {
		id   string
		body map[string]any
	}{
		"no bundle":                        {id, approve(made.envelope, "", true)},
		"not a bundle":                     {id, approve(made.envelope, "dsealed.v2.nothing", true)},
		"another phone's bundle":           {id, approve(made.envelope, elsewhere.bundle, true)},
		"a v1 signature":                   {id, approve(made.envelope, made.bundle, false)},
		"no envelope":                      {id, approve("", made.bundle, true)},
		"a bundle on a signed denial":      {id, k.mintBody(t, capability, oi, "denied", "", now, "", made.bundle, true)},
		"a bundle on an unsigned denial":   {id, unsignedDenial},
		"a bundle too small for the bound": {longID, k.mintBody(t, longCap, long, "approved", "", now, longMade.envelope, small, true)},
	} {
		a := e.answerConfirm(tt.id, tt.body)
		assert.Equal(t, http.StatusBadRequest, a.code, "%s: %v", name, a.body)
		assert.Equal(t, "invalid", a.body["error"], name)
	}
	assert.Equal(t, StatePending, e.st.item(t, id).State)
	assert.Equal(t, StatePending, e.st.item(t, longID).State)
	a := e.answerConfirm(longID, k.mintBody(t, longCap, long, "approved", "", now, longMade.envelope, longMade.bundle, true))
	require.Equal(t, http.StatusNoContent, a.code, "the bundle with the long text: %v", a.body)

	// A bundle on a confirmation without a mint.
	plain := e.takeVault(e.confirmItem("c1", alice, contract.RequiresDevice))[0]
	e.deliver(plain)
	plainCap := e.capOfItem(k.id, plain)
	_, plainItem := e.fetch(plain, plainCap)
	body := k.answerBody(t, plainCap, plainItem, "approved", "", now, "", true)
	body["bundle"] = made.bundle
	a = e.answerConfirm(plain, body)
	assert.Equal(t, http.StatusBadRequest, a.code, "%v", a.body)
	assert.Equal(t, StatePending, e.st.item(t, plain).State)

	// A signed failure with the reason rules is taken (v2), and verifies for the module.
	a = e.answerConfirm(id, k.mintBody(t, capability, oi, "failed", "rules", now, "", "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	assert.Equal(t, "failed/rules", result(t, e.st.item(t, id)))
	for _, s := range e.sendResults() {
		if s.Result.ID == "m1" {
			require.NoError(t, confirm.VerifyAnswer(hubURL, string(vault), oi, s.Result))
			assert.Empty(t, s.Result.Confirm.Bundle)
		}
	}

	// An unsigned failure rules (before Face ID) and a v2 denial are taken too.
	m3, m4 := e.mintItem("m3", alice, nil), e.mintItem("m4", alice, nil)
	ids := e.takeVault(m3, m4)
	e.deliver(ids[0])
	e.deliver(ids[1])
	a = e.answerConfirm(ids[0], map[string]any{"cap": e.capOfItem(k.id, ids[0]), "device": k.id, "decision": "failed",
		"reason": "rules", "decided_at": now})
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	a = e.answerConfirm(ids[1], k.mintBody(t, e.capOfItem(k.id, ids[1]), m4, "denied", "", now, "", "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
	a = e.answerConfirm(ids[1], k.mintBody(t, e.capOfItem(k.id, ids[1]), m4, "denied", "", now, "", "", false))
	assert.Equal(t, http.StatusConflict, a.code, "decided already")
}

// TestConfirmMintDenialV1Refused: a signed denial of a mint with a v1 statement does not verify.
func TestConfirmMintDenialV1Refused(t *testing.T) {
	e := newMintEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.minting(k)
	oi := e.mintItem("m1", alice, nil)
	id := e.takeVault(oi)[0]
	e.deliver(id)
	capability := e.capOf(k.id)
	a := e.answerConfirm(id, k.mintBody(t, capability, oi, "denied", "", ms(e.clk.now()), "", "", false))
	assert.Equal(t, http.StatusBadRequest, a.code, "%v", a.body)
	assert.Equal(t, StatePending, e.st.item(t, id).State)
}

// TestDeviceConfirmFeatureMint: the hub knows the mint feature; an app registers it next to trust.
func TestDeviceConfirmFeatureMint(t *testing.T) {
	e := newConfirmEnv(t)
	const id = "dAlice-iPhone-000001"
	k := newPhone(t, id)
	body := map[string]any{"platform": "ios", "bundle": iosApp, "env": "production", "voip_token": tokenHex(id, "v"),
		"alert_token": tokenHex(id, "a"), "seal_key": b64(make([]byte, 32)), "name": "iPhone",
		"keys": k.wire(t, hubURL, id), "confirm_features": []string{"mint", "trust", "teleport"}}
	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, body)
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	dev, _ := a.body["device"].(map[string]any)
	assert.Equal(t, []any{"mint", "trust"}, dev["confirm_features"])
	d, err := e.st.GetDevice(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, []string{contract.ConfirmFeatureMint, contract.ConfirmFeatureTrust}, d.ConfirmFeatures)
}
