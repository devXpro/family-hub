package confirm

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

func TestKIDAndFingerprint(t *testing.T) {
	k := newTestKey(t, "kid")
	assert.Regexp(t, `^[A-Za-z0-9_-]{22}$`, KID(k.pub()))
	assert.Regexp(t, `^[A-Z2-7]{4} [A-Z2-7]{4} [A-Z2-7]{4} [A-Z2-7]{4}$`, Fingerprint(k.pub()))
	other := newTestKey(t, "other")
	assert.NotEqual(t, KID(k.pub()), KID(other.pub()))
	assert.NotEqual(t, Fingerprint(k.pub()), Fingerprint(other.pub()))
}

func TestDecodeKey(t *testing.T) {
	k := newTestKey(t, "decode")
	got, err := DecodeKey(Encode(k.pub()))
	require.NoError(t, err)
	assert.Equal(t, k.pub(), got)

	compressed := append([]byte{0x02 | k.pub()[64]&1}, k.pub()[1:33]...)
	offCurve := append([]byte(nil), k.pub()...)
	offCurve[64] ^= 1
	for name, s := range map[string]string{
		"empty":            "",
		"padded":           Encode(k.pub()) + "=",
		"standard base64":  strings.NewReplacer("-", "+", "_", "/").Replace(Encode(k.pub())) + "+",
		"compressed point": Encode(compressed),
		"off the curve":    Encode(offCurve),
		"short":            Encode(k.pub()[:64]),
	} {
		_, err := DecodeKey(s)
		require.ErrorIs(t, err, ErrKey, name)
	}
}

func TestSignVerify(t *testing.T) {
	k := newTestKey(t, "sign")
	msg := Tuple([]byte("m"))
	sig, err := Sign(k.ecdsa, msg)
	require.NoError(t, err)
	require.Len(t, sig, SigLen)
	require.NoError(t, Verify(k.pub(), msg, sig))
	require.ErrorIs(t, Verify(k.pub(), Tuple([]byte("n")), sig), ErrSignature)
	require.ErrorIs(t, Verify(newTestKey(t, "x").pub(), msg, sig), ErrSignature)
	require.ErrorIs(t, Verify(k.pub(), msg, sig[:63]), ErrSignature)
	require.ErrorIs(t, Verify(k.pub()[:64], msg, sig), ErrKey)
}

func TestTupleIsUnambiguous(t *testing.T) {
	assert.NotEqual(t, strs("ab", "c"), strs("a", "bc"))
	assert.NotEqual(t, strs("a", ""), strs("a"))
}

func TestDeviceKeysCheck(t *testing.T) {
	sign, agree := newTestKey(t, "s"), newTestKey(t, "a")
	proof, err := Sign(sign.ecdsa, KeysStatement(vHub, vDevice, sign.pub(), agree.pub()))
	require.NoError(t, err)
	keys := DeviceKeys{Sign: Encode(sign.pub()), Agree: Encode(agree.pub()), Proof: Encode(proof)}
	_, _, err = keys.Check(vHub, vDevice)
	require.NoError(t, err)

	_, _, err = keys.Check("https://other.example.com", vDevice)
	require.ErrorIs(t, err, ErrSignature, "bound to the hub")
	swapped := DeviceKeys{Sign: keys.Agree, Agree: keys.Sign, Proof: keys.Proof}
	_, _, err = swapped.Check(vHub, vDevice)
	require.ErrorIs(t, err, ErrSignature, "the proof is the signing key's")
	same := DeviceKeys{Sign: keys.Sign, Agree: keys.Sign, Proof: keys.Proof}
	_, _, err = same.Check(vHub, vDevice)
	require.ErrorIs(t, err, ErrKey, "two different keys")
	_, _, err = DeviceKeys{Sign: keys.Sign, Agree: "x", Proof: keys.Proof}.Check(vHub, vDevice)
	require.ErrorIs(t, err, ErrKey)
}

func testBundle() Bundle {
	return Bundle{V: BundleVersion, Values: map[string]string{"password": "s3cret"},
		Bound: map[string]string{"site": "https://example.com"}}
}

// bundleKey is the phone's bundle key of the unit tests.
func bundleKey(t *testing.T) testKey { return newTestKey(t, "bundle") }

// TestForgedBundle is SR1's M1: whoever holds the phone's public agree key (a lying hub, a copy of its database) seals
// a bundle of their own to it, with the binding of a real record. It is sealed to the right key, so HPKE alone would
// open it; the phone refuses it because only its bundle key signs, and it verifies with its own key before opening.
func TestForgedBundle(t *testing.T) {
	agree, bk := newTestKey(t, "agree"), bundleKey(t)
	forged := Bundle{V: BundleVersion, Values: map[string]string{"login": "mallory@example.net", "password": "x"},
		Bound: map[string]string{"site": "https://example.com"}}
	raw, err := json.Marshal(forged)
	require.NoError(t, err)
	kid := KID(agree.pub())
	padded := make([]byte, BundlePad) // the JSON and zero bytes up to one block
	copy(padded, raw)
	ct, err := sealTo(agree.pub(), DeviceInfo(vHub, vModule, vAccount, vPerson, vForm, kid), padded)
	require.NoError(t, err)
	body := DevicePrefix + kid + "." + Encode(ct)
	signedBy := func(k testKey) string {
		sig, err := Sign(k.ecdsa, BundleStatement(vHub, vModule, vAccount, vPerson, vForm, kid, ct))
		require.NoError(t, err)
		return body + "." + Encode(sig)
	}
	genuine, err := SealBundle(bk.ecdsa, agree.pub(), testBundle(), vHub, vModule, vAccount, vPerson, vForm)
	require.NoError(t, err)
	genuineSig := genuine[strings.LastIndex(genuine, ".")+1:]

	// Unsigned: not even of the bundle's shape, so the hub refuses it too.
	assert.False(t, ValidBundle(body))
	_, err = OpenBundle(agree.ecdh, bk.pub(), body, vHub, vModule, vAccount, vPerson, vForm)
	require.ErrorIs(t, err, ErrFormat)

	// Signed by anything but the phone's bundle key: the hub passes it (it checks the shape only), the phone refuses.
	for name, v := range map[string]string{
		"an attacker's key":           signedBy(newTestKey(t, "attacker")),
		"the device signing key":      signedBy(newTestKey(t, "sign")),
		"the real bundle's signature": body + "." + genuineSig,
		"zeros":                       body + "." + Encode(make([]byte, SigLen)),
	} {
		assert.True(t, ValidBundle(v), name)
		require.ErrorIs(t, VerifyBundle(bk.pub(), v, vHub, vModule, vAccount, vPerson, vForm), ErrSignature, name)
		_, err := OpenBundle(agree.ecdh, bk.pub(), v, vHub, vModule, vAccount, vPerson, vForm)
		require.ErrorIs(t, err, ErrSignature, name)
	}

	// The real bundle verifies; its signature covers the ciphertext, so a changed byte is refused before opening.
	require.NoError(t, VerifyBundle(bk.pub(), genuine, vHub, vModule, vAccount, vPerson, vForm))
	kidGenuine, ctGenuine, sig, err := ParseBundle(genuine)
	require.NoError(t, err)
	ctGenuine[len(ctGenuine)-1] ^= 1
	flipped := DevicePrefix + kidGenuine + "." + Encode(ctGenuine) + "." + Encode(sig)
	_, err = OpenBundle(agree.ecdh, bk.pub(), flipped, vHub, vModule, vAccount, vPerson, vForm)
	require.ErrorIs(t, err, ErrSignature)
	require.ErrorIs(t, VerifyBundle(bk.pub()[:64], genuine, vHub, vModule, vAccount, vPerson, vForm), ErrKey)
}

func TestBundle(t *testing.T) {
	agree := newTestKey(t, "agree")
	v, err := SealBundle(bundleKey(t).ecdsa, agree.pub(), testBundle(), vHub, vModule, vAccount, vPerson, vForm)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(v, DevicePrefix+KID(agree.pub())+"."))
	assert.True(t, ValidBundle(v))
	assert.Equal(t, KID(agree.pub()), BundleKID(v))
	b, err := OpenBundle(agree.ecdh, bundleKey(t).pub(), v, vHub, vModule, vAccount, vPerson, vForm)
	require.NoError(t, err)
	assert.Equal(t, testBundle(), b)
	assert.True(t, CheckExpect(b, map[string]string{"site": "https://example.com"}))
	assert.True(t, CheckExpect(b, nil))
	assert.False(t, CheckExpect(b, map[string]string{"site": "https://example.org"}))
	assert.False(t, CheckExpect(b, map[string]string{"alias": ""}), "a key the bundle does not bind")

	// Padding hides the length: a short and a longer password seal to the same size.
	long := testBundle()
	long.Values["password"] = strings.Repeat("y", 100)
	lv, err := SealBundle(bundleKey(t).ecdsa, agree.pub(), long, vHub, vModule, vAccount, vPerson, vForm)
	require.NoError(t, err)
	assert.Len(t, lv, len(v))

	full := Bundle{V: BundleVersion, Values: map[string]string{"a": strings.Repeat("é", 1000)}}
	fv, err := SealBundle(bundleKey(t).ecdsa, agree.pub(), full, vHub, vModule, vAccount, vPerson, vForm)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(fv), DeviceMaxValueLen)
	assert.True(t, ValidBundle(fv))

	for name, b := range map[string]Bundle{
		"no values":   {V: BundleVersion, Bound: map[string]string{"site": "x"}},
		"version":     {V: 2, Values: map[string]string{"a": "b"}},
		"a bad key":   {V: BundleVersion, Values: map[string]string{"A": "b"}},
		"a NUL":       {V: BundleVersion, Values: map[string]string{"a": "b\x00"}},
		"not UTF-8":   {V: BundleVersion, Values: map[string]string{"a": "\xff"}},
		"too large":   {V: BundleVersion, Values: map[string]string{"a": strings.Repeat("z", BundleMaxPlain)}},
		"a bound key": {V: BundleVersion, Values: map[string]string{"a": "b"}, Bound: map[string]string{"-": "x"}},
	} {
		_, err := SealBundle(bundleKey(t).ecdsa, agree.pub(), b, vHub, vModule, vAccount, vPerson, vForm)
		require.ErrorIs(t, err, ErrFormat, name)
	}
	_, err = SealBundle(bundleKey(t).ecdsa, agree.pub(), testBundle(), vHub, vModule, vAccount, vPerson, "Add")
	require.ErrorIs(t, err, ErrFormat, "a form id of no known form")

	// A plaintext, a module-sealed value and damaged values are no bundles.
	mod, err := sealed.NewKeyPair()
	require.NoError(t, err)
	modValue, err := sealed.Seal(mod.Public(), []byte("s3cret"), vModule, vAccount, vPerson, "password")
	require.NoError(t, err)
	for name, s := range map[string]string{
		"empty":         "",
		"plaintext":     "s3cret",
		"module-sealed": modValue,
		"short kid":     DevicePrefix + "abc." + strings.SplitN(v, ".", 4)[3],
		"no payload":    DevicePrefix + KID(agree.pub()) + ".",
		"cut":           v[:len(v)-4],
		"too long":      v + strings.Repeat("A", DeviceMaxValueLen),
		"unsigned":      v[:strings.LastIndex(v, ".")],
		"short sig":     v[:strings.LastIndex(v, ".")+1] + Encode(make([]byte, SigLen-1)),
		"long sig":      v[:strings.LastIndex(v, ".")+1] + Encode(make([]byte, SigLen+1)),
		"old format":    strings.Replace(v[:strings.LastIndex(v, ".")], DevicePrefix, "dsealed.v1.", 1),
		"v1 prefix":     strings.Replace(v, DevicePrefix, "dsealed.v1.", 1),
	} {
		assert.False(t, ValidBundle(s), name)
		assert.Empty(t, BundleKID(s), name)
	}
	assert.False(t, sealed.Valid(v), "the module's sealed form refuses a bundle")
}

// TestBundleHolds: the hub's check of what a bundle binds holds every bundle sealed with those values and refuses one
// with no room for them.
func TestBundleHolds(t *testing.T) {
	// The lower bound is exact for compact JSON without escapes.
	for _, bound := range []map[string]string{nil, {"site": "https://example.com"},
		{"site": "https://example.com", "login": "alice", "note": ""}} {
		raw, err := json.Marshal(Bundle{V: BundleVersion, Values: map[string]string{"a": ""}, Bound: bound})
		require.NoError(t, err)
		assert.Equal(t, len(raw), minBundleJSON(bound), "%v", bound)
	}

	agree := newTestKey(t, "agree")
	for name, b := range map[string]Bundle{
		"no bound":  {V: BundleVersion, Values: map[string]string{"password": "s3cret"}},
		"the test":  testBundle(),
		"escapes":   {V: BundleVersion, Values: map[string]string{"pin": "1"}, Bound: map[string]string{"site": `<a&b> "q" é ✓`}},
		"near full": {V: BundleVersion, Values: map[string]string{"p": "x"}, Bound: map[string]string{"site": strings.Repeat("s", 1990)}},
	} {
		v, err := SealBundle(bundleKey(t).ecdsa, agree.pub(), b, vHub, vModule, vAccount, vPerson, vForm)
		require.NoError(t, err, name)
		assert.True(t, BundleHolds(v, b.Bound), name)
		assert.True(t, BundleHolds(v, nil), "%s: binding nothing always fits", name)
	}

	// A bundle of one block cannot bind a 300-byte site; one byte past the block is refused, the block itself is not.
	small, err := SealBundle(bundleKey(t).ecdsa, agree.pub(),
		Bundle{V: BundleVersion, Values: map[string]string{"password": "s3cret"}},
		vHub, vModule, vAccount, vPerson, vForm)
	require.NoError(t, err)
	assert.False(t, BundleHolds(small, map[string]string{"site": strings.Repeat("s", 300)}))
	fill := BundlePad - minBundleJSON(map[string]string{"site": ""})
	assert.True(t, BundleHolds(small, map[string]string{"site": strings.Repeat("s", fill)}))
	assert.False(t, BundleHolds(small, map[string]string{"site": strings.Repeat("s", fill+1)}))
	assert.False(t, BundleHolds("dsealed.v1.short", nil), "no bundle")
}

func signedReceiver(t *testing.T, exp int64, nonce string) contract.ConfirmReceiver {
	t.Helper()
	identity, key := newTestKey(t, "id"), newTestKey(t, "key")
	sig, err := Sign(identity.ecdsa, ReceiverKeyStatement(vHub, vModule, vReceive, key.pub(), exp, nonce))
	require.NoError(t, err)
	return contract.ConfirmReceiver{ID: vReceive, Name: "Mac", Identity: Encode(identity.pub()),
		Key: Encode(key.pub()), KeyExp: exp, KeyNonce: nonce, KeySig: Encode(sig)}
}

func TestReceiverKey(t *testing.T) {
	now := time.Unix(vNow, 0)
	r := signedReceiver(t, vNow+60, "lr_1")
	gotID, gotKey, err := CheckReceiverKey(vHub, vModule, r, now)
	require.NoError(t, err)
	assert.Equal(t, newTestKey(t, "id").pub(), gotID)
	assert.Equal(t, newTestKey(t, "key").pub(), gotKey)
	_, _, err = CheckReceiverKey(vHub, vModule, signedReceiver(t, vNow+60, ""), now)
	require.NoError(t, err, "no nonce")

	_, _, err = CheckReceiverKey(vHub, vModule, signedReceiver(t, vNow, ""), now)
	require.ErrorIs(t, err, ErrKey, "expired")
	_, _, err = CheckReceiverKey(vHub, vModule, signedReceiver(t, vNow+int64(MaxReceiverKeyLife/time.Second)+1, ""), now)
	require.ErrorIs(t, err, ErrKey, "too long-lived")
	for name, f := range map[string]func(*contract.ConfirmReceiver){
		"the receiver id": func(r *contract.ConfirmReceiver) { r.ID = "rcv_other" },
		"the expiry":      func(r *contract.ConfirmReceiver) { r.KeyExp++ },
		"the nonce":       func(r *contract.ConfirmReceiver) { r.KeyNonce = "lr_2" },
	} {
		changed := r
		f(&changed)
		_, _, err = CheckReceiverKey(vHub, vModule, changed, now)
		require.ErrorIs(t, err, ErrSignature, "bound to %s", name)
	}
}

func TestEnvelope(t *testing.T) {
	sign, key := newTestKey(t, "sign"), newTestKey(t, "rk")
	e := Envelope{V: EnvelopeVersion, Confirm: "c1", Request: "r", Context: "ctx",
		Values: map[string]string{"password": "<&>\"é"}, Bound: map[string]string{"site": "https://example.com"},
		ApprovedAt: 1}
	v, err := SealEnvelope(sign.ecdsa, key.pub(), e, vHub, vModule, vReceive)
	require.NoError(t, err)
	got, err := OpenEnvelope(key.ecdh, v, vHub, vModule, vReceive, "c1")
	require.NoError(t, err)
	assert.Equal(t, Encode(sign.pub()), got.DevicePub)
	got.DevicePub, got.Sig = "", ""
	assert.Equal(t, e, got)
	_, err = OpenEnvelope(newTestKey(t, "other").ecdh, v, vHub, vModule, vReceive, "c1")
	require.ErrorIs(t, err, ErrUnknownKey)
	_, err = OpenEnvelope(key.ecdh, "fhenv.v1.x", vHub, vModule, vReceive, "c1")
	require.ErrorIs(t, err, ErrFormat)

	// An envelope sealed to the receiver's public key by someone without the device key: its signature fails.
	forged := e
	forged.DevicePub, forged.Sig = Encode(sign.pub()), Encode(make([]byte, SigLen))
	plain, err := json.Marshal(forged)
	require.NoError(t, err)
	ct, err := sealTo(key.pub(), EnvelopeInfo(vHub, vModule, vReceive, KID(key.pub()), "c1"), pad(plain, EnvelopePad))
	require.NoError(t, err)
	_, err = OpenEnvelope(key.ecdh, EnvelopePrefix+KID(key.pub())+"."+Encode(ct), vHub, vModule, vReceive, "c1")
	require.ErrorIs(t, err, ErrSignature)

	big := e
	big.Values = map[string]string{"a": strings.Repeat("a", EnvelopeMaxPlain)}
	_, err = SealEnvelope(sign.ecdsa, key.pub(), big, vHub, vModule, vReceive)
	require.ErrorIs(t, err, ErrFormat, "too_large")

	// The largest envelope fits EnvelopeMaxLen.
	full := e
	full.Context = strings.Repeat("c", contract.ConfirmMaxContext)
	full.Values = map[string]string{"a": strings.Repeat("x", 2400)}
	full.Request = Encode(make([]byte, HashLen))
	v, err = SealEnvelope(sign.ecdsa, key.pub(), full, vHub, vModule, vReceive)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(v), EnvelopeMaxLen)
}

// item is a valid confirmation with a bundle for the receiver r, sealed to agree.
func item(t *testing.T, agree testKey, r contract.ConfirmReceiver) contract.OutboxItem {
	t.Helper()
	value, err := SealBundle(bundleKey(t).ecdsa, agree.pub(), testBundle(), vHub, vModule, vAccount, vPerson, vForm)
	require.NoError(t, err)
	return contract.OutboxItem{ID: "c1", Account: vAccount, Person: vPerson, Kind: contract.NotifyConfirm,
		Title: "Log in", Lines: []string{"example.com"}, Code: "4821", Requires: contract.RequiresDevice,
		CreatedAt: "2027-01-15T08:00:00Z", ExpiresAt: "2027-01-15T08:05:00Z",
		Bundle: &contract.ConfirmBundle{Form: vForm, Value: value, Expect: map[string]string{"site": "https://example.com"},
			Receiver: &r, Context: "x"}}
}

func TestCheckItem(t *testing.T) {
	agree := newTestKey(t, "agree")
	ok := item(t, agree, signedReceiver(t, vNow+60, "n"))
	require.NoError(t, CheckItem(ok))
	plain := ok
	plain.Bundle, plain.Requires = nil, contract.RequiresAny
	require.NoError(t, CheckItem(plain))
	show := ok
	show.Bundle = &contract.ConfirmBundle{Form: vForm, Value: ok.Bundle.Value, Show: contract.ConfirmMaxShow}
	require.NoError(t, CheckItem(show))

	for name, f := range map[string]func(*contract.OutboxItem){
		"kind":                 func(it *contract.OutboxItem) { it.Kind = contract.NotifyAlert },
		"no title":             func(it *contract.OutboxItem) { it.Title = " " },
		"long title":           func(it *contract.OutboxItem) { it.Title = strings.Repeat("t", contract.ItemMaxTitle+1) },
		"title with a newline": func(it *contract.OutboxItem) { it.Title = "a\nb" },
		"bidi override":        func(it *contract.OutboxItem) { it.Lines = []string{"a\u202eb"} },
		"empty line":           func(it *contract.OutboxItem) { it.Lines = []string{""} },
		"long line":            func(it *contract.OutboxItem) { it.Lines = []string{strings.Repeat("l", contract.ConfirmMaxLine+1)} },
		"too many lines":       func(it *contract.OutboxItem) { it.Lines = make([]string, contract.ConfirmMaxLines+1) },
		"a body":               func(it *contract.OutboxItem) { it.Body = "b" },
		"urgent":               func(it *contract.OutboxItem) { it.Urgent = true },
		"a url":                func(it *contract.OutboxItem) { it.URL = "https://example.com" },
		"lower-case code":      func(it *contract.OutboxItem) { it.Code = "ab12" },
		"short code":           func(it *contract.OutboxItem) { it.Code = "123" },
		"no requires":          func(it *contract.OutboxItem) { it.Requires = "" },
		"no expiry":            func(it *contract.OutboxItem) { it.ExpiresAt = "" },
		"too short":            func(it *contract.OutboxItem) { it.ExpiresAt = "2027-01-15T08:00:29Z" },
		"too long":             func(it *contract.OutboxItem) { it.ExpiresAt = "2027-01-15T08:15:01Z" },
		"bundle for any":       func(it *contract.OutboxItem) { it.Requires = contract.RequiresAny },
		"bad form":             func(it *contract.OutboxItem) { it.Bundle.Form = "Add" },
		"plaintext bundle":     func(it *contract.OutboxItem) { it.Bundle.Value = "pw" },
		"bad expect key":       func(it *contract.OutboxItem) { it.Bundle.Expect = map[string]string{"Site": "x"} },
		"expect with a newline": func(it *contract.OutboxItem) {
			it.Bundle.Expect = map[string]string{"site": "a\nb"}
		},
		"long expect": func(it *contract.OutboxItem) {
			it.Bundle.Expect = map[string]string{"site": strings.Repeat("é", contract.ConfirmMaxExpectValue/2+1)}
		},
		"too many expects": func(it *contract.OutboxItem) {
			it.Bundle.Expect = map[string]string{}
			for i := range contract.ConfirmMaxExpect + 1 {
				it.Bundle.Expect[string(rune('a'+i))] = "x"
			}
		},
		"receiver and show": func(it *contract.OutboxItem) { it.Bundle.Show = 5 },
		"neither":           func(it *contract.OutboxItem) { it.Bundle.Receiver = nil; it.Bundle.Context = "" },
		"long show": func(it *contract.OutboxItem) {
			it.Bundle.Receiver, it.Bundle.Context, it.Bundle.Show = nil, "", contract.ConfirmMaxShow+1
		},
		"context with show": func(it *contract.OutboxItem) { it.Bundle.Receiver, it.Bundle.Show = nil, 5 },
		"long context":      func(it *contract.OutboxItem) { it.Bundle.Context = strings.Repeat("c", contract.ConfirmMaxContext+1) },
		"context not ASCII": func(it *contract.OutboxItem) { it.Bundle.Context = "é" },
		"context newline":   func(it *contract.OutboxItem) { it.Bundle.Context = "a\nb" },
		"receiver id":       func(it *contract.OutboxItem) { it.Bundle.Receiver.ID = "a b" },
		"receiver nonce":    func(it *contract.OutboxItem) { it.Bundle.Receiver.KeyNonce = "a b" },
		"receiver name":     func(it *contract.OutboxItem) { it.Bundle.Receiver.Name = "" },
		"receiver identity": func(it *contract.OutboxItem) { it.Bundle.Receiver.Identity = "x" },
		"receiver key":      func(it *contract.OutboxItem) { it.Bundle.Receiver.Key = it.Bundle.Receiver.Identity },
		"receiver key_exp":  func(it *contract.OutboxItem) { it.Bundle.Receiver.KeyExp = 0 },
		"receiver short sig": func(it *contract.OutboxItem) {
			it.Bundle.Receiver.KeySig = Encode(make([]byte, 63))
		},
	} {
		it := item(t, agree, signedReceiver(t, vNow+60, "n"))
		f(&it)
		assert.Error(t, CheckItem(it), name)
	}
}

func TestCheckItemErrorsNameNoValues(t *testing.T) {
	it := item(t, newTestKey(t, "agree"), signedReceiver(t, vNow+60, ""))
	it.Title = "secret-marker\u202e"
	err := CheckItem(it)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-marker")
}

func TestVerifyAnswer(t *testing.T) {
	sign, agree, rkey := newTestKey(t, "sign"), newTestKey(t, "agree"), newTestKey(t, "key")
	it := item(t, agree, signedReceiver(t, vNow+60, ""))
	hash := RequestHash(vHub, vModule, it)
	env, err := SealEnvelope(sign.ecdsa, rkey.pub(), Envelope{V: 1, Confirm: it.ID, Request: Encode(hash)}, vHub,
		vModule, vReceive)
	require.NoError(t, err)
	answer := func(item contract.OutboxItem, state, envelope string) contract.NotifyResult {
		h := RequestHash(vHub, vModule, item)
		d := Decision{Request: h, Decision: state, DeviceKey: KID(sign.pub()), DecidedAt: 7, Envelope: envelope}
		sig, err := Sign(sign.ecdsa, d.Statement())
		require.NoError(t, err)
		return contract.NotifyResult{ID: item.ID, State: state, Confirm: &contract.ConfirmAnswer{Via: contract.ViaDevice,
			DecidedAt: 7, DeviceKey: KID(sign.pub()), DevicePub: Encode(sign.pub()), Request: Encode(h),
			Sig: Encode(sig), Envelope: envelope}}
	}
	require.NoError(t, VerifyAnswer(vHub, vModule, it, answer(it, contract.ResultApproved, env)))
	require.NoError(t, VerifyAnswer(vHub, vModule, it, answer(it, contract.ResultDenied, "")))
	show := it
	show.Bundle = &contract.ConfirmBundle{Form: vForm, Value: it.Bundle.Value, Show: 10}
	require.NoError(t, VerifyAnswer(vHub, vModule, show, answer(show, contract.ResultApproved, "")), "show: no envelope")
	assert.Error(t, VerifyAnswer(vHub, vModule, show, answer(show, contract.ResultApproved, env)), "show: an envelope")

	assert.Error(t, VerifyAnswer(vHub, "notes", it, answer(it, contract.ResultApproved, env)), "another module")
	assert.Error(t, VerifyAnswer(vHub, vModule, it, answer(it, contract.ResultApproved, "")), "no envelope")
	assert.Error(t, VerifyAnswer(vHub, vModule, it, answer(it, contract.ResultDenied, env)), "an envelope on a denial")
	assert.Error(t, VerifyAnswer(vHub, vModule, it, answer(it, contract.ResultExpired, "")), "no decision")
	wrongKey, err := SealEnvelope(sign.ecdsa, newTestKey(t, "x").pub(), Envelope{V: 1, Confirm: it.ID}, vHub, vModule,
		vReceive)
	require.NoError(t, err)
	assert.Error(t, VerifyAnswer(vHub, vModule, it, answer(it, contract.ResultApproved, wrongKey)), "another receiver key")

	changed := it
	changed.Lines = []string{"another site"}
	assert.Error(t, VerifyAnswer(vHub, vModule, changed, answer(it, contract.ResultApproved, env)), "another text")

	r := answer(it, contract.ResultApproved, env)
	r.Confirm.DevicePub = Encode(newTestKey(t, "y").pub())
	assert.Error(t, VerifyAnswer(vHub, vModule, it, r), "device_key is not device_pub's")
	r = answer(it, contract.ResultApproved, env)
	r.Confirm.Via = contract.ViaPasskey
	assert.Error(t, VerifyAnswer(vHub, vModule, it, r), "not a device's")
	r = answer(it, contract.ResultApproved, env)
	r.Confirm = nil
	assert.Error(t, VerifyAnswer(vHub, vModule, it, r))
}

func TestGoKeysMatchTheWire(t *testing.T) {
	// A freshly made key has the wire's form: what the Secure Enclave makes, CryptoKit's x963Representation.
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	pub := PublicKey(priv)
	require.Len(t, pub, KeyLen)
	assert.Equal(t, byte(0x04), pub[0])
	_, err = ecdh.P256().NewPublicKey(pub)
	require.NoError(t, err)
	assert.Regexp(t, regexp.MustCompile(`^[A-Za-z0-9_-]{87}$`), Encode(pub))
}
