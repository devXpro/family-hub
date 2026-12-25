package confirm

import (
	"crypto/rand"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

// testMint is a valid mint confirmation: given login, generated password, bound site and alias, for receiver r when
// not nil.
func testMint(r *contract.ConfirmReceiver) contract.OutboxItem {
	it := contract.OutboxItem{ID: "m1", Account: vAccount, Person: vPerson, Kind: contract.NotifyConfirm,
		Title: "Create a login on example.com?", Lines: []string{"Through: Mac (Paseo)"}, Code: "5927",
		Requires: contract.RequiresDevice, CreatedAt: "2027-01-15T08:00:00Z", ExpiresAt: "2027-01-15T08:02:00Z",
		Mint: &contract.ConfirmMint{Form: vForm, Values: map[string]string{"login": "alice@example.com"},
			Generate: map[string]contract.GenerateRule{"password": {Length: 20, Symbols: contract.SymbolsBasic, Max: 32}},
			Bound:    map[string]string{"site": "https://example.com", "alias": "example.com"}}}
	if r != nil {
		it.Mint.Receiver, it.Mint.Context = r, `{"mode":"signup"}`
	}
	return it
}

// mintForms are the module forms of the tests: "add" with text fields site and alias, device-sealed login and
// password, a textarea note and a module-sealed token; "plain" without a field sealed to the device.
func mintForms() map[string]contract.Form {
	l := map[string]string{"en": "x"}
	return map[string]contract.Form{
		"add": {Title: l, Fields: []contract.SetupField{
			{Key: "site", Label: l, Type: contract.FieldText},
			{Key: "alias", Label: l, Type: contract.FieldText},
			{Key: "login", Label: l, Type: contract.FieldSealed, Seal: contract.SealDevice, Autocomplete: "username"},
			{Key: "password", Label: l, Type: contract.FieldSealed, Seal: contract.SealDevice, Autocomplete: "new-password"},
			{Key: "old", Label: l, Type: contract.FieldSealed, Seal: contract.SealDevice, Autocomplete: "current-password"},
			{Key: "note", Label: l, Type: contract.FieldTextarea},
			{Key: "token", Label: l, Type: contract.FieldSealed},
		}},
		"plain": {Title: l, Fields: []contract.SetupField{{Key: "site", Label: l, Type: contract.FieldText}}},
	}
}

func TestCheckItemMint(t *testing.T) {
	r := signedReceiver(t, vNow+60, "n")
	require.NoError(t, CheckItem(testMint(nil)))
	require.NoError(t, CheckItem(testMint(&r)))
	full := testMint(&r)
	full.Mint.Generate["pin"] = contract.GenerateRule{Length: 64, Symbols: contract.SymbolsExtended, Min: 64, Max: 64,
		MaxConsecutive: 9, Pattern: strings.Repeat("x", contract.GenerateMaxPattern)}
	full.Mint.Values = map[string]string{}
	full.Mint.Bound = map[string]string{}
	for i := range contract.ConfirmMaxMintValues {
		full.Mint.Values["v"+string(rune('a'+i))] = strings.Repeat("é", contract.ConfirmMaxMintValue/2)
		full.Mint.Bound["b"+string(rune('a'+i))] = "x"
	}
	full.Mint.Context = strings.Repeat("c", contract.ConfirmMaxContext)
	require.NoError(t, CheckItem(full), "every limit at its most")

	for name, f := range map[string]func(*contract.ConfirmMint){
		"bad form":    func(m *contract.ConfirmMint) { m.Form = "Add" },
		"no generate": func(m *contract.ConfirmMint) { m.Generate = nil },
		"three generate": func(m *contract.ConfirmMint) {
			m.Generate["a"], m.Generate["b"] = m.Generate["password"], m.Generate["password"]
		},
		"bad generate key":     func(m *contract.ConfirmMint) { m.Generate["Pass"] = m.Generate["password"] },
		"bad value key":        func(m *contract.ConfirmMint) { m.Values["Login"] = "x" },
		"bad bound key":        func(m *contract.ConfirmMint) { m.Bound["a-b"] = "x" },
		"empty value":          func(m *contract.ConfirmMint) { m.Values["login"] = "" },
		"blank value":          func(m *contract.ConfirmMint) { m.Values["login"] = "  " },
		"value with a newline": func(m *contract.ConfirmMint) { m.Values["login"] = "a\nb" },
		"value with bidi":      func(m *contract.ConfirmMint) { m.Values["login"] = "a\u202eb" },
		"long value": func(m *contract.ConfirmMint) {
			m.Values["login"] = strings.Repeat("é", contract.ConfirmMaxMintValue/2+1)
		},
		"empty bound":            func(m *contract.ConfirmMint) { m.Bound["site"] = "" },
		"long bound":             func(m *contract.ConfirmMint) { m.Bound["site"] = strings.Repeat("s", contract.ConfirmMaxMintValue+1) },
		"bound with a control":   func(m *contract.ConfirmMint) { m.Bound["site"] = "a\x00b" },
		"too many values":        func(m *contract.ConfirmMint) { addN(m.Values, contract.ConfirmMaxMintValues) },
		"too many bound":         func(m *contract.ConfirmMint) { addN(m.Bound, contract.ConfirmMaxMintBound) },
		"value and generate":     func(m *contract.ConfirmMint) { m.Values["password"] = "x" },
		"bound and generate":     func(m *contract.ConfirmMint) { m.Bound["password"] = "x" },
		"value and bound":        func(m *contract.ConfirmMint) { m.Bound["login"] = "x" },
		"context, no receiver":   func(m *contract.ConfirmMint) { m.Context = "x" },
		"length 7":               rule(func(g *contract.GenerateRule) { g.Length = 7 }),
		"length 65":              rule(func(g *contract.GenerateRule) { g.Length = 65 }),
		"unknown symbols":        rule(func(g *contract.GenerateRule) { g.Symbols = "emoji" }),
		"no symbols":             rule(func(g *contract.GenerateRule) { g.Symbols = "" }),
		"negative min":           rule(func(g *contract.GenerateRule) { g.Min = -1 }),
		"min 65":                 rule(func(g *contract.GenerateRule) { g.Min, g.Max = 65, 0 }),
		"max 7":                  rule(func(g *contract.GenerateRule) { g.Max = 7 }),
		"max 65":                 rule(func(g *contract.GenerateRule) { g.Max = 65 }),
		"negative max":           rule(func(g *contract.GenerateRule) { g.Max = -1 }),
		"min above max":          rule(func(g *contract.GenerateRule) { g.Min, g.Max = 20, 16 }),
		"max_consecutive 10":     rule(func(g *contract.GenerateRule) { g.MaxConsecutive = 10 }),
		"negative consecutive":   rule(func(g *contract.GenerateRule) { g.MaxConsecutive = -1 }),
		"long pattern":           rule(func(g *contract.GenerateRule) { g.Pattern = strings.Repeat("x", contract.GenerateMaxPattern+1) }),
		"pattern not ASCII":      rule(func(g *contract.GenerateRule) { g.Pattern = "é" }),
		"pattern with a newline": rule(func(g *contract.GenerateRule) { g.Pattern = "a\nb" }),
	} {
		it := testMint(nil)
		m := *it.Mint
		m.Values, m.Generate, m.Bound = maps.Clone(m.Values), maps.Clone(m.Generate), maps.Clone(m.Bound)
		f(&m)
		it.Mint = &m
		assert.Error(t, CheckItem(it), name)
	}

	for name, f := range map[string]func(*contract.OutboxItem){
		"requires any":  func(it *contract.OutboxItem) { it.Requires = contract.RequiresAny },
		"with a bundle": func(it *contract.OutboxItem) { it.Bundle = item(t, newTestKey(t, "agree"), r).Bundle },
		"with a trust": func(it *contract.OutboxItem) {
			it.Trust = &contract.ConfirmTrust{ID: "r", Name: "r", Identity: r.Identity}
		},
		"long context":       func(it *contract.OutboxItem) { it.Mint.Context = strings.Repeat("c", contract.ConfirmMaxContext+1) },
		"context not ASCII":  func(it *contract.OutboxItem) { it.Mint.Context = "é" },
		"receiver id":        func(it *contract.OutboxItem) { it.Mint.Receiver.ID = "a b" },
		"receiver name":      func(it *contract.OutboxItem) { it.Mint.Receiver.Name = "" },
		"receiver key":       func(it *contract.OutboxItem) { it.Mint.Receiver.Key = it.Mint.Receiver.Identity },
		"receiver key_exp":   func(it *contract.OutboxItem) { it.Mint.Receiver.KeyExp = 0 },
		"receiver short sig": func(it *contract.OutboxItem) { it.Mint.Receiver.KeySig = Encode(make([]byte, 63)) },
	} {
		rc := r
		it := testMint(&rc)
		f(&it)
		assert.Error(t, CheckItem(it), name)
	}

	// The errors name fields, never values.
	it := testMint(nil)
	it.Mint.Values["login"] = "secret-marker\u202e"
	err := CheckItem(it)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-marker")
	assert.Contains(t, err.Error(), "mint.values.login")
}

// addN adds n entries with fresh keys to m.
func addN(m map[string]string, n int) {
	for i := range n {
		m["k"+string(rune('a'+i))] = "x"
	}
}

func TestCheckMintForms(t *testing.T) {
	forms := mintForms()
	require.NoError(t, CheckMintForms(*testMint(nil).Mint, forms))
	none := *testMint(nil).Mint
	none.Values, none.Bound = nil, nil
	require.NoError(t, CheckMintForms(none, forms), "values and bound are optional")

	for name, f := range map[string]func(*contract.ConfirmMint){
		"an unknown form":               func(m *contract.ConfirmMint) { m.Form = "edit" },
		"a form without a device field": func(m *contract.ConfirmMint) { m.Form = "plain" },
		"a new password given": func(m *contract.ConfirmMint) {
			m.Values = map[string]string{"password": "x"}
			m.Generate = map[string]contract.GenerateRule{"login": {Length: 12, Symbols: "none"}}
		},
		"a current password given":     func(m *contract.ConfirmMint) { m.Values["old"] = "x" },
		"a value not in the form":      func(m *contract.ConfirmMint) { m.Values["pin"] = "1234" },
		"a value of a text field":      func(m *contract.ConfirmMint) { m.Values["note"] = "x" },
		"a value sealed to the module": func(m *contract.ConfirmMint) { m.Values["token"] = "x" },
		"a generated module field":     func(m *contract.ConfirmMint) { m.Generate["token"] = m.Generate["password"] },
		"a generated text field":       func(m *contract.ConfirmMint) { m.Generate["site"] = m.Generate["password"]; delete(m.Bound, "site") },
		"a generated unknown field":    func(m *contract.ConfirmMint) { m.Generate["pin"] = m.Generate["password"] },
		"a bound textarea":             func(m *contract.ConfirmMint) { m.Bound["note"] = "x" },
		"a bound sealed field":         func(m *contract.ConfirmMint) { m.Bound["token"] = "x" },
		"a bound unknown field":        func(m *contract.ConfirmMint) { m.Bound["host"] = "x" },
	} {
		m := *testMint(nil).Mint
		m.Values, m.Generate, m.Bound = maps.Clone(m.Values), maps.Clone(m.Generate), maps.Clone(m.Bound)
		f(&m)
		assert.Error(t, CheckMintForms(m, forms), name)
	}
	assert.Error(t, CheckMintForms(*testMint(nil).Mint, nil), "a module without forms")
}

// TestRequestTupleMint: the mint part follows the bundle's "0" in the documented order; every part of the mint is in
// the hash; an item without a mint hashes as before (the vectors' old items hold too, TestVector).
func TestRequestTupleMint(t *testing.T) {
	r := signedReceiver(t, vNow+60, "n")
	it := testMint(&r)
	it.Mint.Generate["recovery"] = contract.GenerateRule{Length: 8, Symbols: contract.SymbolsNone, MaxConsecutive: 2,
		Pattern: "[a-z]+"}
	m := it.Mint
	plain := it
	plain.Mint = nil
	want := append(tupleFields(plain), "0", "mint", m.Form, "1", "login", "alice@example.com",
		"2", "password", "20", "basic", "0", "32", "0", "",
		"recovery", "8", "none", "0", "0", "2", "[a-z]+",
		"2", "alias", "example.com", "site", "https://example.com",
		m.Context, "1", r.ID, r.Name, r.Identity, r.Key, itoa(r.KeyExp), r.KeyNonce, r.KeySig)
	assert.Equal(t, strs(want...), RequestTuple(vHub, vModule, it))
	assert.Equal(t, strs(append(tupleFields(plain), "0")...), RequestTuple(vHub, vModule, plain),
		"without a mint the tuple is what it always was")
	noRecv := testMint(nil)
	assert.Equal(t, "0", lastField(RequestTuple(vHub, vModule, noRecv)), "no receiver")

	base := RequestHash(vHub, vModule, it)
	for name, f := range map[string]func(*contract.ConfirmMint){
		"form":            func(m *contract.ConfirmMint) { m.Form = "edit" },
		"a value":         func(m *contract.ConfirmMint) { m.Values["login"] = "bella@example.com" },
		"no values":       func(m *contract.ConfirmMint) { m.Values = nil },
		"length":          rule(func(g *contract.GenerateRule) { g.Length = 21 }),
		"symbols":         rule(func(g *contract.GenerateRule) { g.Symbols = contract.SymbolsNone }),
		"min":             rule(func(g *contract.GenerateRule) { g.Min = 1 }),
		"max":             rule(func(g *contract.GenerateRule) { g.Max = 31 }),
		"max_consecutive": rule(func(g *contract.GenerateRule) { g.MaxConsecutive = 1 }),
		"pattern":         rule(func(g *contract.GenerateRule) { g.Pattern = "x" }),
		"a bound text":    func(m *contract.ConfirmMint) { m.Bound["site"] = "https://example.org" },
		"context":         func(m *contract.ConfirmMint) { m.Context = "{}" },
		"receiver":        func(m *contract.ConfirmMint) { m.Receiver = nil; m.Context = "" },
		"receiver nonce":  func(m *contract.ConfirmMint) { rc := *m.Receiver; rc.KeyNonce = "m"; m.Receiver = &rc },
		"a key moved":     func(m *contract.ConfirmMint) { delete(m.Values, "login"); m.Bound["login"] = "alice@example.com" },
	} {
		other := it
		om := *it.Mint
		om.Values, om.Generate, om.Bound = maps.Clone(om.Values), maps.Clone(om.Generate), maps.Clone(om.Bound)
		f(&om)
		other.Mint = &om
		assert.NotEqual(t, base, RequestHash(vHub, vModule, other), name)
	}
}

// rule changes the password's rule of a mint.
func rule(f func(*contract.GenerateRule)) func(*contract.ConfirmMint) {
	return func(m *contract.ConfirmMint) {
		g := m.Generate["password"]
		f(&g)
		m.Generate["password"] = g
	}
}

// lastField is the last field of a Tuple.
func lastField(tuple []byte) string {
	var last []byte
	for len(tuple) >= 4 {
		n := int(tuple[0])<<24 | int(tuple[1])<<16 | int(tuple[2])<<8 | int(tuple[3])
		last, tuple = tuple[4:4+n], tuple[4+n:]
	}
	return string(last)
}

// TestDecisionV2: a mint's statement is the v1 fields under the v2 label, then the bundle's SHA-256; any other keeps
// v1, with or without a bundle given.
func TestDecisionV2(t *testing.T) {
	h := make([]byte, HashLen)
	d := Decision{Request: h, Decision: contract.ResultApproved, DeviceKey: "k", DecidedAt: 7, Envelope: "e"}
	v1 := d.Statement()
	assert.Equal(t, Tuple([]byte(LabelDecision), h, []byte("approved"), nil, []byte("k"), []byte("7"), digest("e")), v1)
	d.Bundle = "b"
	assert.Equal(t, v1, d.Statement(), "a bundle without Mint changes nothing")
	d.Mint = true
	assert.Equal(t, Tuple([]byte(LabelDecisionV2), h, []byte("approved"), nil, []byte("k"), []byte("7"), digest("e"),
		digest("b")), d.Statement())
	d.Bundle, d.Envelope = "", ""
	assert.Equal(t, Tuple([]byte(LabelDecisionV2), h, []byte("approved"), nil, []byte("k"), []byte("7"), nil, nil),
		d.Statement())
}

func TestVerifyAnswerMint(t *testing.T) {
	sign, agree, bkey, rkey := newTestKey(t, "sign"), newTestKey(t, "agree"), bundleKey(t), newTestKey(t, "key")
	exp := vNow + 60
	rsig, err := Sign(newTestKey(t, "identity").ecdsa, ReceiverKeyStatement(vHub, vModule, vReceive, rkey.pub(), exp, ""))
	require.NoError(t, err)
	r := contract.ConfirmReceiver{ID: vReceive, Name: "Mac", Identity: Encode(newTestKey(t, "identity").pub()),
		Key: Encode(rkey.pub()), KeyExp: exp, KeySig: Encode(rsig)}
	it := testMint(&r)
	hash := RequestHash(vHub, vModule, it)
	pw, err := Generate(rand.Reader, it.Mint.Generate["password"], nil)
	require.NoError(t, err)
	values := map[string]string{"login": "alice@example.com", "password": pw}
	bundle, err := SealBundle(bkey.ecdsa, agree.pub(), Bundle{V: 1, Values: values, Bound: it.Mint.Bound}, vHub, vModule,
		vAccount, vPerson, vForm)
	require.NoError(t, err)
	env, err := SealEnvelope(sign.ecdsa, rkey.pub(), Envelope{V: 1, Confirm: it.ID, Request: Encode(hash),
		Context: it.Mint.Context, Values: values, Bound: it.Mint.Bound, Mint: true}, vHub, vModule, vReceive)
	require.NoError(t, err)
	answer := func(item contract.OutboxItem, state, reason, envelope, bundle string, v2 bool) contract.NotifyResult {
		h := RequestHash(vHub, vModule, item)
		d := Decision{Request: h, Decision: state, Reason: reason, DeviceKey: KID(sign.pub()), DecidedAt: 7,
			Envelope: envelope, Mint: v2, Bundle: bundle}
		sig, err := Sign(sign.ecdsa, d.Statement())
		require.NoError(t, err)
		return contract.NotifyResult{ID: item.ID, State: state, Reason: reason, Confirm: &contract.ConfirmAnswer{
			Via: contract.ViaDevice, DecidedAt: 7, DeviceKey: KID(sign.pub()), DevicePub: Encode(sign.pub()),
			Request: Encode(h), Sig: Encode(sig), Envelope: envelope, Bundle: bundle}}
	}
	require.NoError(t, VerifyAnswer(vHub, vModule, it, answer(it, contract.ResultApproved, "", env, bundle, true)))
	require.NoError(t, VerifyAnswer(vHub, vModule, it, answer(it, contract.ResultDenied, "", "", "", true)))
	require.NoError(t, VerifyAnswer(vHub, vModule, it, answer(it, contract.ResultDenied, contract.ReasonUntrusted, "", "", true)))
	require.NoError(t, VerifyAnswer(vHub, vModule, it, answer(it, contract.ResultFailed, contract.ReasonRules, "", "", true)))
	noRecv := testMint(nil)
	require.NoError(t, VerifyAnswer(vHub, vModule, noRecv, answer(noRecv, contract.ResultApproved, "", "", bundle, true)),
		"a mint without a receiver: the bundle alone")

	plainItem := item(t, agree, r)
	noMint := it
	noMint.Mint, noMint.Requires = nil, contract.RequiresAny
	for name, tt := range map[string]struct {
		module string
		it     contract.OutboxItem
		res    contract.NotifyResult
	}{
		"no bundle":                 {vModule, it, answer(it, contract.ResultApproved, "", env, "", true)},
		"no envelope":               {vModule, it, answer(it, contract.ResultApproved, "", "", bundle, true)},
		"not a bundle":              {vModule, it, answer(it, contract.ResultApproved, "", env, "dsealed.v2.x", true)},
		"a v1 signature":            {vModule, it, answer(it, contract.ResultApproved, "", env, bundle, false)},
		"a v1 denial":               {vModule, it, answer(it, contract.ResultDenied, "", "", "", false)},
		"a v1 failure":              {vModule, it, answer(it, contract.ResultFailed, contract.ReasonRules, "", "", false)},
		"a bundle on a denial":      {vModule, it, answer(it, contract.ResultDenied, "", "", bundle, true)},
		"a bundle on a failure":     {vModule, it, answer(it, contract.ResultFailed, contract.ReasonRules, "", bundle, true)},
		"an envelope, no receiver":  {vModule, noRecv, answer(noRecv, contract.ResultApproved, "", env, bundle, true)},
		"another module":            {"notes", it, answer(it, contract.ResultApproved, "", env, bundle, true)},
		"the item without its mint": {vModule, it, answer(noMint, contract.ResultApproved, "", "", "", false)},
		"a bundle on a plain item":  {vModule, plainItem, answer(plainItem, contract.ResultApproved, "", env, bundle, false)},
		"a v2 for a plain approval": {vModule, plainItem, answer(plainItem, contract.ResultApproved, "", env, "", true)},
	} {
		assert.Error(t, VerifyAnswer(vHub, tt.module, tt.it, tt.res), name)
	}
	require.NoError(t, VerifyAnswer(vHub, vModule, plainItem, answer(plainItem, contract.ResultApproved, "", env, "", false)),
		"a plain approval keeps v1")

	// A swapped bundle breaks the signature.
	other, err := SealBundle(bkey.ecdsa, agree.pub(), Bundle{V: 1, Values: map[string]string{"password": "x"},
		Bound: it.Mint.Bound}, vHub, vModule, vAccount, vPerson, vForm)
	require.NoError(t, err)
	res := answer(it, contract.ResultApproved, "", env, bundle, true)
	res.Confirm.Bundle = other
	assert.ErrorIs(t, VerifyAnswer(vHub, vModule, it, res), ErrSignature)
	assert.Equal(t, KID(agree.pub()), BundleKID(bundle), "the module keeps the bundle's key id as the record's device")
}
