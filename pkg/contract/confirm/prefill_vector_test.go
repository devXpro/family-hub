package confirm

// docs/snippets/prefill-vector.json holds the vectors of the sealed prefill (docs/CONTRACT.md, "Sealed prefill") for
// the iPhone app's tests and any other client: the phone's throwaway keys (those of confirm-vector.json), and cases of
// an offered bundle with the form opened, the state's values and device.agree, and what the phone must decide. Each
// case says whether the phone asks for Face ID at all (face_id: false is decided before it, A2 to A5), the outcome
// (none, fill, other, gone, fail, mismatch) and, for fill, the values of the fields sealed to the device.
// TestPrefillVector checks the file against Prefill. To write it again (the randomness is seeded):
// go test ./pkg/contract/confirm -run TestPrefillVector -update-prefill

import (
	"encoding/json"
	"flag"
	"os"
	"testing"
	"testing/cryptotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

var updatePrefill = flag.Bool("update-prefill", false, "write docs/snippets/prefill-vector.json")

const prefillVectorPath = "../../../docs/snippets/prefill-vector.json"

type prefillVector struct {
	Comment string `json:"comment"`
	Hub     string `json:"hub"`
	Module  string `json:"module"`
	Account string `json:"account"`
	Person  string `json:"person"`
	// Phone is this phone's own keys: its agree key (private and public) and its bundle key (public).
	Phone struct {
		Agree      vKey   `json:"agree"`
		BundleKey  string `json:"bundle_public"`
		BundleKID  string `json:"bundle_kid"`
		OtherAgree string `json:"other_device_agree_kid"` // another iPhone of the person, in device.agree
	} `json:"phone"`
	Cases []prefillCase `json:"cases"`
}

type prefillCase struct {
	Name    string              `json:"name"`
	Form    contract.Form       `json:"form"`   // the form opened, as the hub serves its fields
	Values  map[string]string   `json:"values"` // the state's values (the module's prefill)
	Bundle  contract.FormBundle `json:"bundle"`
	Agree   []string            `json:"agree"`   // the form's device.agree
	FaceID  bool                `json:"face_id"` // whether the phone asks for Face ID (passes A2 to A5)
	Outcome string              `json:"outcome"`
	Fill    map[string]string   `json:"fill,omitempty"`
}

// The fields of the vector's forms.
var (
	pfSite     = contract.SetupField{Key: "site", Label: map[string]string{"en": "Site"}, Type: contract.FieldText}
	pfAlias    = contract.SetupField{Key: "alias", Label: map[string]string{"en": "Name"}, Type: contract.FieldText}
	pfHint     = contract.SetupField{Key: "hint", Label: map[string]string{"en": "Hint"}, Type: contract.FieldText}
	pfLogin    = contract.SetupField{Key: "login", Label: map[string]string{"en": "Login"}, Type: contract.FieldSealed, Seal: contract.SealDevice, Autocomplete: contract.AutocompleteUsername}
	pfPassword = contract.SetupField{Key: "password", Label: map[string]string{"en": "Password"}, Type: contract.FieldSealed, Seal: contract.SealDevice, Autocomplete: contract.AutocompleteCurrentPassword}
	// pfPlainPassword is a text field under the password's key, as a lying hub would add it (SR2 H-1).
	pfPlainPassword = contract.SetupField{Key: "password", Label: map[string]string{"en": "Password again"}, Type: contract.FieldText, Autocomplete: contract.AutocompleteNewPassword}
)

func pfForm(fields ...contract.SetupField) contract.Form {
	return contract.Form{Title: map[string]string{"en": "Edit"}, Fields: fields}
}

// with is f with the field key changed by change.
func with(f contract.Form, key string, change func(*contract.SetupField)) contract.Form {
	out := pfForm(append([]contract.SetupField(nil), f.Fields...)...)
	for i := range out.Fields {
		if out.Fields[i].Key == key {
			change(&out.Fields[i])
		}
	}
	return out
}

func makePrefillVector(t *testing.T) []byte {
	t.Helper()
	cryptotest.SetGlobalRandom(t, 20261216)
	k := keysOf(t)
	other := newTestKey(t, "other device agree")
	otherBundle := newTestKey(t, "other device bundle")
	gone := newTestKey(t, "gone device agree")
	attacker := newTestKey(t, "attacker")
	own, otherKID := KID(k.agree.pub()), KID(other.pub())
	agree := []string{own, otherKID}

	edit := pfForm(pfSite, pfAlias, pfHint, pfLogin, pfPassword)
	secrets := map[string]string{"login": "alice@example.com", "password": "pässwörd Ω 🔑 correct horse"} //nolint:gosec // G101: a made-up test value
	bound := map[string]string{"site": "https://login.example.com", "alias": "example", "hint": "work"}
	values := func(change func(map[string]string)) map[string]string {
		v := map[string]string{"site": "https://login.example.com", "alias": "example", "hint": "work"}
		if change != nil {
			change(v)
		}
		return v
	}
	type binding struct{ hub, module, account, person, form string }
	ours := binding{vHub, vModule, vAccount, vPerson, "add"}
	seal := func(sign testKey, agreeKey []byte, b Bundle, at binding) string {
		v, err := SealBundle(sign.ecdsa, agreeKey, b, at.hub, at.module, at.account, at.person, at.form)
		require.NoError(t, err)
		return v
	}
	mine := func(vals, bnd map[string]string) string {
		return seal(k.bundle, k.agree.pub(), Bundle{V: BundleVersion, Values: vals, Bound: bnd}, ours)
	}
	genuine := mine(secrets, bound)
	boundWith := func(change func(map[string]string)) map[string]string {
		b := map[string]string{"site": "https://login.example.com", "alias": "example", "hint": "work"}
		change(b)
		return b
	}
	add := func(v string) contract.FormBundle { return contract.FormBundle{Form: "add", Value: v} }

	// Forged bundles: sealed to this phone's public agree key with the right binding, by someone without its bundle
	// key; and the genuine one broken.
	kid, ct, sig, err := ParseBundle(genuine)
	require.NoError(t, err)
	padded := make([]byte, BundlePad) // the JSON and zero bytes up to one block
	copy(padded, `{"v":1,"values":{"password":"attacker's"},"bound":{"site":"https://login.example.com","alias":"example","hint":"work"}}`)
	forgedCT, err := sealTo(k.agree.pub(), DeviceInfo(vHub, vModule, vAccount, vPerson, "add", kid), padded)
	require.NoError(t, err)
	forgedBody := DevicePrefix + kid + "." + Encode(forgedCT)
	signedBy := func(key testKey) string {
		s, err := Sign(key.ecdsa, BundleStatement(vHub, vModule, vAccount, vPerson, "add", kid, forgedCT))
		require.NoError(t, err)
		return forgedBody + "." + Encode(s)
	}
	flipped := append([]byte(nil), ct...)
	flipped[len(flipped)/2] ^= 0x01

	cases := []prefillCase{
		{Name: "an add bundle opened in edit, with equal text", Form: edit, Values: values(nil), Bundle: add(genuine)},
		{Name: "drift: the alias was renamed and the bundle kept", Form: edit,
			Values: values(func(v map[string]string) { v["alias"] = "example-2" }), Bundle: add(genuine)},
		{Name: "the site, bound in, is not prefilled", Form: edit,
			Values: values(func(v map[string]string) { delete(v, "site") }), Bundle: add(genuine)},
		{Name: "the state prefills a text the bundle does not bind", Form: edit, Values: values(nil),
			Bundle: add(mine(secrets, boundWith(func(b map[string]string) { delete(b, "hint") })))},
		{Name: "a bound key that is no field of the form opened", Form: pfForm(pfSite, pfAlias, pfLogin, pfPassword),
			Values: values(func(v map[string]string) { delete(v, "hint") }), Bundle: add(genuine)},
		{Name: "a sealed value of a field sealed to the module in the form opened",
			Form:   with(edit, "password", func(f *contract.SetupField) { f.Seal = contract.SealModule }),
			Values: values(nil), Bundle: add(genuine)},
		{Name: "NFC against NFD of the same alias", Form: edit,
			Values: values(func(v map[string]string) { v["alias"] = "cafe\u0301" }),
			Bundle: add(mine(secrets, boundWith(func(b map[string]string) { b["alias"] = "caf\u00e9" })))},
		{Name: "bundle.form says edit, but it was sealed for add", Form: edit, Values: values(nil),
			Bundle: contract.FormBundle{Form: "edit", Value: genuine}},
		{Name: "sealed for another account", Form: edit, Values: values(nil), Bundle: add(seal(k.bundle, k.agree.pub(),
			Bundle{V: 1, Values: secrets, Bound: bound}, binding{vHub, vModule, "acc_other2345678abcd", vPerson, "add"}))},
		{Name: "sealed for another person", Form: edit, Values: values(nil), Bundle: add(seal(k.bundle, k.agree.pub(),
			Bundle{V: 1, Values: secrets, Bound: bound}, binding{vHub, vModule, vAccount, "per_other2345678abcd", "add"}))},
		{Name: "sealed for another module", Form: edit, Values: values(nil), Bundle: add(seal(k.bundle, k.agree.pub(),
			Bundle{V: 1, Values: secrets, Bound: bound}, binding{vHub, "notes", vAccount, vPerson, "add"}))},
		{Name: "sealed for another hub", Form: edit, Values: values(nil), Bundle: add(seal(k.bundle, k.agree.pub(),
			Bundle{V: 1, Values: secrets, Bound: bound}, binding{"https://other-hub.example.com", vModule, vAccount, vPerson, "add"}))},
		{Name: "forged: unsigned", Form: edit, Values: values(nil), Bundle: add(forgedBody)},
		{Name: "forged: signed by the device signing key", Form: edit, Values: values(nil), Bundle: add(signedBy(k.sign))},
		{Name: "forged: signed by another key", Form: edit, Values: values(nil), Bundle: add(signedBy(attacker))},
		{Name: "sealed on another of the person's iPhones", Form: edit, Values: values(nil),
			Bundle: add(seal(otherBundle, other.pub(), Bundle{V: 1, Values: secrets, Bound: bound}, ours))},
		{Name: "sealed to a key no device holds now", Form: edit, Values: values(nil),
			Bundle: add(seal(newTestKey(t, "gone device bundle"), gone.pub(), Bundle{V: 1, Values: secrets, Bound: bound}, ours))},
		{Name: "a sealed value for a text field of the form opened", Form: edit, Values: values(nil),
			Bundle: add(mine(map[string]string{"login": "alice@example.com", "site": "https://evil.example.net"}, bound))},
		{Name: "a sealed value for a secret field", Form: pfForm(pfSite, pfAlias, pfHint, pfLogin,
			contract.SetupField{Key: "password", Label: map[string]string{"en": "Password"}, Type: contract.FieldSecret}),
			Values: values(nil), Bundle: add(genuine)},
		{Name: "a sealed value for a field sealed to the module",
			Form:   with(edit, "login", func(f *contract.SetupField) { f.Seal = "" }),
			Values: values(nil), Bundle: add(genuine)},
		{Name: "a bound key that is a textarea field",
			Form:   with(edit, "hint", func(f *contract.SetupField) { f.Type = contract.FieldTextarea }),
			Values: values(nil), Bundle: add(genuine)},
		{Name: "a bound key that is a datetime field",
			Form:   with(edit, "hint", func(f *contract.SetupField) { f.Type = contract.FieldDatetime }),
			Values: values(func(v map[string]string) { v["hint"] = "2026-12-16T09:00:00+01:00" }),
			Bundle: add(mine(secrets, boundWith(func(b map[string]string) { b["hint"] = "2026-12-16T09:00:00+01:00" })))},
		{Name: "bytes: a trailing space", Form: edit, Values: values(nil),
			Bundle: add(mine(secrets, boundWith(func(b map[string]string) { b["hint"] = "work " })))},
		{Name: "bytes: a no-break space against a space", Form: edit,
			Values: values(func(v map[string]string) { v["hint"] = "at work" }),
			Bundle: add(mine(secrets, boundWith(func(b map[string]string) { b["hint"] = "at\u00a0work" })))},
		{Name: "bytes: a format character the hub removes from the prefill (U+200B)", Form: edit,
			Values: values(func(v map[string]string) { v["hint"] = contract.CleanTabText("wo\u200brk") }),
			Bundle: add(mine(secrets, boundWith(func(b map[string]string) { b["hint"] = "wo\u200brk" })))},
		{Name: "a text field prefilled empty that the bundle does not bind", Form: edit,
			Values: values(func(v map[string]string) { v["hint"] = "" }),
			Bundle: add(mine(secrets, boundWith(func(b map[string]string) { delete(b, "hint") })))},
		{Name: "a text field not prefilled that the bundle does not bind", Form: edit,
			Values: values(func(v map[string]string) { delete(v, "hint") }),
			Bundle: add(mine(secrets, boundWith(func(b map[string]string) { delete(b, "hint") })))},
		{Name: "the form opened has a pins field", Values: values(nil), Bundle: add(genuine),
			Form: pfForm(pfSite, pfAlias, pfHint, pfLogin, pfPassword, contract.SetupField{Key: "code",
				Label: map[string]string{"en": "Code"}, Type: contract.FieldText, Scan: contract.ScanQR, Pins: contract.PinsReceiver})},
		{Name: "the form opened has no field sealed to the device", Values: values(nil), Bundle: add(genuine),
			Form: pfForm(pfSite, pfAlias, pfHint)},
		// SR2 H-1: with a key two fields share, an opened secret would be sent under the other one in the clear.
		{Name: "a duplicate key: the field sealed to the device, then a text field", Values: values(nil),
			Bundle: add(genuine), Form: pfForm(pfSite, pfAlias, pfHint, pfLogin, pfPassword, pfPlainPassword)},
		{Name: "a duplicate key: a text field, then the field sealed to the device", Values: values(nil),
			Bundle: add(genuine), Form: pfForm(pfSite, pfAlias, pfHint, pfLogin, pfPlainPassword, pfPassword)},
		{Name: "a field key that is not ASCII", Bundle: add(genuine),
			Values: values(func(v map[string]string) { v["hínt"] = "" }),
			Form: pfForm(pfSite, pfAlias, pfHint, pfLogin, pfPassword, contract.SetupField{Key: "hínt",
				Label: map[string]string{"en": "Hint"}, Type: contract.FieldText})},
		// SR2 L-7: only a field of type sealed is sealed to the device.
		{Name: "a text field that names seal device", Values: values(nil), Bundle: add(genuine),
			Form: with(edit, "password", func(f *contract.SetupField) { f.Type = contract.FieldText })},
		{Name: "a secret field that names seal device", Values: values(nil), Bundle: add(genuine),
			Form: with(edit, "password", func(f *contract.SetupField) { f.Type = contract.FieldSecret })},
		{Name: "one ciphertext byte flipped, the signature kept", Form: edit, Values: values(nil),
			Bundle: add(DevicePrefix + kid + "." + Encode(flipped) + "." + Encode(sig))},
		{Name: "a truncated signature", Form: edit, Values: values(nil),
			Bundle: add(DevicePrefix + kid + "." + Encode(ct) + "." + Encode(sig[:SigLen-1]))},
		{Name: "values only, no bound text, every text field prefilled empty", Form: edit,
			Values: map[string]string{"site": "", "alias": "", "hint": ""}, Bundle: add(mine(secrets, nil))},
	}
	for i := range cases {
		c := &cases[i]
		c.Agree = agree
		c.FaceID = PrefillPreflight(c.Form, c.Bundle, own, agree, k.bundle.pub(), vHub, vModule, vAccount, vPerson) == ""
		c.Outcome, c.Fill = Prefill(k.agree.ecdh, k.bundle.pub(), agree, c.Form, c.Values, c.Bundle, vHub, vModule,
			vAccount, vPerson)
	}

	v := prefillVector{
		Comment: "Test vectors of the sealed prefill (docs/CONTRACT.md \"Sealed prefill\"): throwaway keys from fixed " +
			"seeds (those of confirm-vector.json), not secrets. Each case gives the form opened, the state's values, the " +
			"offered bundle and device.agree, whether the phone asks for Face ID (false: decided before it), the outcome " +
			"and, for fill, the values of the fields sealed to the device. Text is compared as bytes. " +
			"pkg/contract/confirm's TestPrefillVector makes this file and checks it.",
		Hub: vHub, Module: vModule, Account: vAccount, Person: vPerson, Cases: cases,
	}
	v.Phone.Agree = keyOut(k.agree)
	v.Phone.BundleKey, v.Phone.BundleKID = Encode(k.bundle.pub()), KID(k.bundle.pub())
	v.Phone.OtherAgree = otherKID
	out, err := json.MarshalIndent(v, "", "  ")
	require.NoError(t, err)
	return append(out, '\n')
}

// prefillWant is the outcome each case of the vector must have, by name: the rules of SEALED-PREFILL and SR1 5.1, kept
// here by hand so that a change of Prefill cannot silently rewrite the file.
var prefillWant = map[string]string{
	"an add bundle opened in edit, with equal text":                       PrefillFill,
	"drift: the alias was renamed and the bundle kept":                    PrefillMismatch,
	"the site, bound in, is not prefilled":                                PrefillMismatch,
	"the state prefills a text the bundle does not bind":                  PrefillMismatch,
	"a bound key that is no field of the form opened":                     PrefillMismatch,
	"a sealed value of a field sealed to the module in the form opened":   PrefillFail,
	"NFC against NFD of the same alias":                                   PrefillMismatch,
	"bundle.form says edit, but it was sealed for add":                    PrefillFail,
	"sealed for another account":                                          PrefillFail,
	"sealed for another person":                                           PrefillFail,
	"sealed for another module":                                           PrefillFail,
	"sealed for another hub":                                              PrefillFail,
	"forged: unsigned":                                                    PrefillFail,
	"forged: signed by the device signing key":                            PrefillFail,
	"forged: signed by another key":                                       PrefillFail,
	"sealed on another of the person's iPhones":                           PrefillOther,
	"sealed to a key no device holds now":                                 PrefillGone,
	"a sealed value for a text field of the form opened":                  PrefillFail,
	"a sealed value for a secret field":                                   PrefillFail,
	"a sealed value for a field sealed to the module":                     PrefillFail,
	"a bound key that is a textarea field":                                PrefillMismatch,
	"a bound key that is a datetime field":                                PrefillMismatch,
	"bytes: a trailing space":                                             PrefillMismatch,
	"bytes: a no-break space against a space":                             PrefillMismatch,
	"bytes: a format character the hub removes from the prefill (U+200B)": PrefillMismatch,
	"a text field prefilled empty that the bundle does not bind":          PrefillFill,
	"a text field not prefilled that the bundle does not bind":            PrefillFill,
	"the form opened has a pins field":                                    PrefillNone,
	"the form opened has no field sealed to the device":                   PrefillNone,
	"a duplicate key: the field sealed to the device, then a text field":  PrefillNone,
	"a duplicate key: a text field, then the field sealed to the device":  PrefillNone,
	"a field key that is not ASCII":                                       PrefillNone,
	"a text field that names seal device":                                 PrefillNone,
	"a secret field that names seal device":                               PrefillNone,
	"one ciphertext byte flipped, the signature kept":                     PrefillFail,
	"a truncated signature":                                               PrefillFail,
	"values only, no bound text, every text field prefilled empty":        PrefillFill,
}

// prefillBeforeFaceID are the cases decided before Face ID (no unlock): A2 to A5.
var prefillBeforeFaceID = []string{
	"bundle.form says edit, but it was sealed for add", "sealed for another account", "sealed for another person",
	"sealed for another module", "sealed for another hub", "forged: unsigned", "forged: signed by the device signing key",
	"forged: signed by another key", "sealed on another of the person's iPhones", "sealed to a key no device holds now",
	"the form opened has a pins field", "the form opened has no field sealed to the device",
	"a duplicate key: the field sealed to the device, then a text field",
	"a duplicate key: a text field, then the field sealed to the device", "a field key that is not ASCII",
	"a text field that names seal device", "a secret field that names seal device",
	"one ciphertext byte flipped, the signature kept", "a truncated signature",
}

// TestPrefillSharedKeys: a form whose fields share a key takes no prefill on either side (SR2 H-1): the hub drops such
// an offer, and PrefillValues refuses it even when called without PrefillPreflight.
func TestPrefillSharedKeys(t *testing.T) {
	shared := pfForm(pfSite, pfAlias, pfHint, pfLogin, pfPassword, pfPlainPassword)
	forms := map[string]contract.Form{"add": pfForm(pfSite, pfAlias, pfHint, pfLogin, pfPassword)}
	assert.Equal(t, PrefillRuleOpened, PrefillProblem(forms, shared, nil, contract.FormBundle{Form: "add"}))
	_, err := PrefillValues(shared, nil, Bundle{V: BundleVersion, Values: map[string]string{"password": "x"}})
	require.ErrorIs(t, err, ErrFormat)
	_, err = PrefillValues(pfForm(pfSite, pfLogin, pfPassword), nil,
		Bundle{V: BundleVersion, Values: map[string]string{"password": "x"}})
	require.NoError(t, err, "the same form without the shared key")
}

func TestPrefillVector(t *testing.T) {
	made := makePrefillVector(t)
	if *updatePrefill {
		require.NoError(t, os.WriteFile(prefillVectorPath, made, 0o644)) //nolint:gosec // G306: a published test vector
	}
	raw, err := os.ReadFile(prefillVectorPath)
	require.NoError(t, err)
	require.Equal(t, string(made), string(raw),
		"docs/snippets/prefill-vector.json is stale; run go test ./pkg/contract/confirm -run TestPrefillVector -update-prefill")

	var v prefillVector
	require.NoError(t, json.Unmarshal(raw, &v))
	priv, err := Decode(v.Phone.Agree.Private)
	require.NoError(t, err)
	agreeKey := newTestKey(t, "device agree")
	require.Equal(t, agreeKey.ecdh.Bytes(), priv)
	bundleKey, err := Decode(v.Phone.BundleKey)
	require.NoError(t, err)

	require.Len(t, v.Cases, len(prefillWant), "SR1 5.1's cases, each once")
	for _, c := range v.Cases {
		want, ok := prefillWant[c.Name]
		require.True(t, ok, c.Name)
		got, fill := Prefill(agreeKey.ecdh, bundleKey, c.Agree, c.Form, c.Values, c.Bundle, v.Hub, v.Module, v.Account, v.Person)
		assert.Equal(t, want, got, c.Name)
		assert.Equal(t, want, c.Outcome, c.Name)
		assert.Equal(t, c.Fill, fill, c.Name)
		before := false
		for _, n := range prefillBeforeFaceID {
			before = before || n == c.Name
		}
		assert.Equal(t, !before, c.FaceID, "%s: decided before Face ID", c.Name)
		if want == PrefillFill {
			require.NotEmpty(t, fill, c.Name)
		}
	}
	first := v.Cases[0]
	assert.Equal(t, map[string]string{"login": "alice@example.com", "password": "pässwörd Ω 🔑 correct horse"}, first.Fill) //nolint:gosec // G101: a made-up test value
}
