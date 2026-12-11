package confirm

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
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

func TestDeviceValue(t *testing.T) {
	agree := newTestKey(t, "agree")
	field := FormField("add", "password")
	v, err := SealForDevice(agree.pub(), []byte("s3cret"), vHub, vModule, vAccount, vPerson, field)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(v, DevicePrefix+KID(agree.pub())+"."))
	assert.True(t, ValidDeviceValue(v))
	assert.True(t, ValidDeviceValue(""))
	plain, err := OpenDeviceValue(agree.ecdh, v, vHub, vModule, vAccount, vPerson, field)
	require.NoError(t, err)
	assert.Equal(t, "s3cret", string(plain))

	// Padding hides the length: a value of 1 and of 64 bytes seal to the same size.
	short, err := SealForDevice(agree.pub(), []byte("x"), vHub, vModule, vAccount, vPerson, field)
	require.NoError(t, err)
	long, err := SealForDevice(agree.pub(), []byte(strings.Repeat("y", DevicePad)), vHub, vModule, vAccount, vPerson, field)
	require.NoError(t, err)
	assert.Len(t, short, len(long))

	longest, err := SealForDevice(agree.pub(), []byte(strings.Repeat("é", DeviceMaxPlain/2)), vHub, vModule,
		vAccount, vPerson, field)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(longest), DeviceMaxValueLen)
	assert.True(t, ValidDeviceValue(longest))

	for name, plain := range map[string][]byte{
		"empty": nil, "too long": []byte(strings.Repeat("z", DeviceMaxPlain+1)), "a NUL": []byte("a\x00b"),
	} {
		_, err := SealForDevice(agree.pub(), plain, vHub, vModule, vAccount, vPerson, field)
		require.ErrorIs(t, err, ErrFormat, name)
	}
	_, err = SealForDevice(agree.pub(), []byte("x"), vHub, vModule, vAccount, vPerson, "password")
	require.ErrorIs(t, err, ErrFormat, "a field of no known form")

	// A plaintext, a module-sealed value and damaged values are no device-sealed values.
	mod, err := sealed.NewKeyPair()
	require.NoError(t, err)
	modValue, err := sealed.Seal(mod.Public(), []byte("s3cret"), vModule, vAccount, vPerson, "password")
	require.NoError(t, err)
	for name, s := range map[string]string{
		"plaintext":     "s3cret",
		"module-sealed": modValue,
		"short kid":     DevicePrefix + "abc." + strings.SplitN(v, ".", 4)[3],
		"no payload":    DevicePrefix + KID(agree.pub()) + ".",
		"cut":           v[:len(v)-4],
		"too long":      v + strings.Repeat("A", DeviceMaxValueLen),
	} {
		assert.False(t, ValidDeviceValue(s), name)
	}
	assert.False(t, sealed.Valid(v), "the module's sealed form refuses a device-sealed value")
}

func TestReceiverKey(t *testing.T) {
	identity, key := newTestKey(t, "id"), newTestKey(t, "key")
	now := time.Unix(vNow, 0)
	mk := func(exp int64) contract.ConfirmReceiver {
		sig, err := Sign(identity.ecdsa, ReceiverKeyStatement(vHub, vModule, vReceive, key.pub(), exp))
		require.NoError(t, err)
		return contract.ConfirmReceiver{ID: vReceive, Name: "Mac", Identity: Encode(identity.pub()),
			Key: Encode(key.pub()), KeyExp: exp, KeySig: Encode(sig)}
	}
	r := mk(vNow + 60)
	gotID, gotKey, err := CheckReceiverKey(vHub, vModule, r, now)
	require.NoError(t, err)
	assert.Equal(t, identity.pub(), gotID)
	assert.Equal(t, key.pub(), gotKey)

	_, _, err = CheckReceiverKey(vHub, vModule, mk(vNow), now)
	require.ErrorIs(t, err, ErrKey, "expired")
	_, _, err = CheckReceiverKey(vHub, vModule, mk(vNow+int64(MaxReceiverKeyLife/time.Second)+1), now)
	require.ErrorIs(t, err, ErrKey, "too long-lived")
	other := r
	other.ID = "rcv_other"
	_, _, err = CheckReceiverKey(vHub, vModule, other, now)
	require.ErrorIs(t, err, ErrSignature, "bound to the receiver id")
	later := r
	later.KeyExp++
	_, _, err = CheckReceiverKey(vHub, vModule, later, now)
	require.ErrorIs(t, err, ErrSignature, "bound to the expiry")
}

func TestEnvelope(t *testing.T) {
	key := newTestKey(t, "rk")
	e := Envelope{V: EnvelopeVersion, Confirm: "c1", Request: "r", Context: "ctx",
		Values: map[string]string{"password": "<&>\"é"}, ApprovedAt: 1}
	v, err := SealEnvelope(key.pub(), e, vHub, vModule, vReceive)
	require.NoError(t, err)
	got, err := OpenEnvelope(key.ecdh, v, vHub, vModule, vReceive, "c1")
	require.NoError(t, err)
	assert.Equal(t, e, got)
	_, err = OpenEnvelope(newTestKey(t, "other").ecdh, v, vHub, vModule, vReceive, "c1")
	require.ErrorIs(t, err, ErrUnknownKey)
	_, err = OpenEnvelope(key.ecdh, "fhenv.v1.x", vHub, vModule, vReceive, "c1")
	require.ErrorIs(t, err, ErrFormat)

	big := e
	big.Values = map[string]string{"a": strings.Repeat("a", EnvelopeMaxPlain)}
	_, err = SealEnvelope(key.pub(), big, vHub, vModule, vReceive)
	require.ErrorIs(t, err, ErrFormat)

	// The largest envelope a re-seal request can make fits EnvelopeMaxLen.
	full := e
	full.Context = strings.Repeat("c", contract.ConfirmMaxContext)
	full.Values = map[string]string{}
	for _, n := range []string{"a", "b", "c", "d"} {
		full.Values[n] = strings.Repeat("é", DeviceMaxPlain/2)
	}
	full.Request = Encode(make([]byte, HashLen))
	v, err = SealEnvelope(key.pub(), full, vHub, vModule, vReceive)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(v), EnvelopeMaxLen)
}

// item is a valid confirmation with a re-seal request, sealed to agree and for the receiver keys of r.
func item(t *testing.T, agree testKey, r contract.ConfirmReceiver) contract.OutboxItem {
	t.Helper()
	value, err := SealForDevice(agree.pub(), []byte("pw"), vHub, vModule, vAccount, vPerson, FormField("add", "password"))
	require.NoError(t, err)
	return contract.OutboxItem{ID: "c1", Account: vAccount, Person: vPerson, Kind: contract.NotifyConfirm,
		Title: "Log in", Lines: []string{"example.com"}, Code: "AB12", Requires: contract.RequiresDevice,
		CreatedAt: "2027-01-15T08:00:00Z", ExpiresAt: "2027-01-15T08:05:00Z",
		Reseal: &contract.ConfirmReseal{Values: []contract.ConfirmValue{
			{Name: "password", Field: FormField("add", "password"), Value: value}}, Context: "x", Receiver: r}}
}

func receiver(t *testing.T) contract.ConfirmReceiver {
	t.Helper()
	identity, key := newTestKey(t, "id"), newTestKey(t, "key")
	sig, err := Sign(identity.ecdsa, ReceiverKeyStatement(vHub, vModule, vReceive, key.pub(), vNow+60))
	require.NoError(t, err)
	return contract.ConfirmReceiver{ID: vReceive, Name: "Mac", Identity: Encode(identity.pub()),
		Key: Encode(key.pub()), KeyExp: vNow + 60, KeySig: Encode(sig)}
}

func TestCheckItem(t *testing.T) {
	agree := newTestKey(t, "agree")
	ok := item(t, agree, receiver(t))
	require.NoError(t, CheckItem(ok))
	assert.Equal(t, KID(agree.pub()), ResealKID(*ok.Reseal))
	plain := ok
	plain.Reseal, plain.Requires = nil, contract.RequiresAny
	require.NoError(t, CheckItem(plain))

	other := newTestKey(t, "other agree")
	otherValue, err := SealForDevice(other.pub(), []byte("x"), vHub, vModule, vAccount, vPerson, SetupField("pin"))
	require.NoError(t, err)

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
		"short code":           func(it *contract.OutboxItem) { it.Code = "AB1" },
		"no requires":          func(it *contract.OutboxItem) { it.Requires = "" },
		"no expiry":            func(it *contract.OutboxItem) { it.ExpiresAt = "" },
		"too short":            func(it *contract.OutboxItem) { it.ExpiresAt = "2027-01-15T08:00:29Z" },
		"too long":             func(it *contract.OutboxItem) { it.ExpiresAt = "2027-01-15T08:15:01Z" },
		"re-seal for any":      func(it *contract.OutboxItem) { it.Requires = contract.RequiresAny },
		"no values":            func(it *contract.OutboxItem) { it.Reseal.Values = nil },
		"bad value name":       func(it *contract.OutboxItem) { it.Reseal.Values[0].Name = "Pass" },
		"bad value field":      func(it *contract.OutboxItem) { it.Reseal.Values[0].Field = "password" },
		"plaintext value":      func(it *contract.OutboxItem) { it.Reseal.Values[0].Value = "pw" },
		"duplicate name": func(it *contract.OutboxItem) {
			it.Reseal.Values = append(it.Reseal.Values, it.Reseal.Values[0])
		},
		"two device keys": func(it *contract.OutboxItem) {
			it.Reseal.Values = append(it.Reseal.Values, contract.ConfirmValue{Name: "pin", Field: SetupField("pin"),
				Value: otherValue})
		},
		"long context":       func(it *contract.OutboxItem) { it.Reseal.Context = strings.Repeat("c", contract.ConfirmMaxContext+1) },
		"context not ASCII":  func(it *contract.OutboxItem) { it.Reseal.Context = "é" },
		"context newline":    func(it *contract.OutboxItem) { it.Reseal.Context = "a\nb" },
		"receiver id":        func(it *contract.OutboxItem) { it.Reseal.Receiver.ID = "a b" },
		"receiver name":      func(it *contract.OutboxItem) { it.Reseal.Receiver.Name = "" },
		"receiver identity":  func(it *contract.OutboxItem) { it.Reseal.Receiver.Identity = "x" },
		"receiver key":       func(it *contract.OutboxItem) { it.Reseal.Receiver.Key = it.Reseal.Receiver.Identity },
		"receiver key_exp":   func(it *contract.OutboxItem) { it.Reseal.Receiver.KeyExp = 0 },
		"receiver short sig": func(it *contract.OutboxItem) { it.Reseal.Receiver.KeySig = Encode(make([]byte, 63)) },
	} {
		it := item(t, agree, receiver(t))
		f(&it)
		assert.Error(t, CheckItem(it), name)
	}
	assert.Empty(t, ResealKID(contract.ConfirmReseal{}))
}

func TestCheckItemErrorsNameNoValues(t *testing.T) {
	it := item(t, newTestKey(t, "agree"), receiver(t))
	it.Title = "secret-marker\u202e"
	err := CheckItem(it)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-marker")
}

func TestVerifyAnswer(t *testing.T) {
	sign, agree, rkey := newTestKey(t, "sign"), newTestKey(t, "agree"), newTestKey(t, "key")
	it := item(t, agree, receiver(t))
	hash := RequestHash(vHub, vModule, it)
	env, err := SealEnvelope(rkey.pub(), Envelope{V: 1, Confirm: it.ID, Request: Encode(hash)}, vHub, vModule, vReceive)
	require.NoError(t, err)
	answer := func(state, envelope string) contract.NotifyResult {
		d := Decision{Request: hash, Decision: state, DeviceKey: KID(sign.pub()), DecidedAt: 7, Envelope: envelope}
		sig, err := Sign(sign.ecdsa, d.Statement())
		require.NoError(t, err)
		return contract.NotifyResult{ID: it.ID, State: state, Confirm: &contract.ConfirmAnswer{Via: contract.ViaDevice,
			DecidedAt: 7, DeviceKey: KID(sign.pub()), DevicePub: Encode(sign.pub()), Request: Encode(hash),
			Sig: Encode(sig), Envelope: envelope}}
	}
	require.NoError(t, VerifyAnswer(vHub, vModule, it, answer(contract.ResultApproved, env)))
	require.NoError(t, VerifyAnswer(vHub, vModule, it, answer(contract.ResultDenied, "")))

	assert.Error(t, VerifyAnswer(vHub, "notes", it, answer(contract.ResultApproved, env)), "another module")
	assert.Error(t, VerifyAnswer(vHub, vModule, it, answer(contract.ResultApproved, "")), "no envelope")
	assert.Error(t, VerifyAnswer(vHub, vModule, it, answer(contract.ResultDenied, env)), "an envelope on a denial")
	assert.Error(t, VerifyAnswer(vHub, vModule, it, answer(contract.ResultExpired, "")), "no decision")
	wrongKey, err := SealEnvelope(newTestKey(t, "x").pub(), Envelope{V: 1, Confirm: it.ID}, vHub, vModule, vReceive)
	require.NoError(t, err)
	assert.Error(t, VerifyAnswer(vHub, vModule, it, answer(contract.ResultApproved, wrongKey)), "another receiver key")

	changed := it
	changed.Lines = []string{"another site"}
	assert.Error(t, VerifyAnswer(vHub, vModule, changed, answer(contract.ResultApproved, env)), "another text")

	r := answer(contract.ResultApproved, env)
	r.Confirm.DevicePub = Encode(newTestKey(t, "y").pub())
	assert.Error(t, VerifyAnswer(vHub, vModule, it, r), "device_key is not device_pub's")
	r = answer(contract.ResultApproved, env)
	r.Confirm.Via = contract.ViaPasskey
	assert.Error(t, VerifyAnswer(vHub, vModule, it, r), "not a device's")
	r = answer(contract.ResultApproved, env)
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
