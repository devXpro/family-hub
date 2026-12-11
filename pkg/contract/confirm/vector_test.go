package confirm

// docs/snippets/confirm-vector.json holds the vectors of confirmations for the iPhone app's tests (and any other
// client): throwaway keys from fixed seeds, the tuples, key ids and fingerprints, values sealed to the device, a
// receiver's signed key, a confirmation item and its request hash, an envelope, a signed decision with its result,
// and refusals that must fail. TestVector checks that the file's deterministic parts are exactly what this package
// computes, that every ciphertext opens and every signature verifies, and that every refusal fails. To write it again
// (the randomness is seeded, so the same Go release writes the same bytes):
// go test ./pkg/contract/confirm -run TestVector -update

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"testing"
	"testing/cryptotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

var update = flag.Bool("update", false, "write docs/snippets/confirm-vector.json")

const vectorPath = "../../../docs/snippets/confirm-vector.json"

// The fixed names and times of the vector.
const (
	vHub     = "https://hub.example.com"
	vModule  = "vault"
	vAccount = "acc_abcdefgh234567ab"
	vPerson  = "per_bcdefgh234567abc"
	vDevice  = "dAlice-iPhone-000001"
	vNow     = int64(1800000000) // 2027-01-15T08:00:00Z, the "now" of every check
	vReceive = "rcv_mac_1"
)

// testKey is a throwaway P-256 key made from a fixed seed: the scalar is the SHA-256 of a sentence.
type testKey struct {
	ecdsa *ecdsa.PrivateKey
	ecdh  *ecdh.PrivateKey
}

func newTestKey(t *testing.T, name string) testKey {
	t.Helper()
	seed := sha256.Sum256([]byte("family-hub docs/snippets/confirm-vector.json " + name + ": a throwaway test key, not a secret"))
	s, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), seed[:])
	require.NoError(t, err)
	e, err := ecdh.P256().NewPrivateKey(seed[:])
	require.NoError(t, err)
	return testKey{ecdsa: s, ecdh: e}
}

func (k testKey) pub() []byte { return k.ecdh.PublicKey().Bytes() }

// vKey is a key of the vector file.
type vKey struct {
	Private     string `json:"private"` // the 32-byte scalar, base64url
	Public      string `json:"public"`  // the 65-byte point, base64url
	KID         string `json:"kid"`
	Fingerprint string `json:"fingerprint"`
}

func keyOut(k testKey) vKey {
	return vKey{Private: Encode(k.ecdh.Bytes()), Public: Encode(k.pub()), KID: KID(k.pub()), Fingerprint: Fingerprint(k.pub())}
}

type vTuple struct {
	Fields []string `json:"fields"`
	Hex    string   `json:"hex"`
}

type vDeviceKeys struct {
	Device    string     `json:"device"`
	Statement string     `json:"statement"` // base64url
	Keys      DeviceKeys `json:"keys"`
}

type vDeviceValue struct {
	Name    string `json:"name"`
	Account string `json:"acc"`
	Person  string `json:"person"`
	Field   string `json:"field"`
	Plain   string `json:"plain"`
	Info    string `json:"info"` // base64url
	Value   string `json:"value"`
}

type vReceiverKey struct {
	Receiver  contract.ConfirmReceiver `json:"receiver"`
	Statement string                   `json:"statement"` // base64url
}

type vEnvelope struct {
	Info  string   `json:"info"` // base64url
	Plain Envelope `json:"plain"`
	Value string   `json:"value"`
}

type vDecision struct {
	Statement string                `json:"statement"` // base64url
	Result    contract.NotifyResult `json:"result"`
}

// vBinding is a refusal: the binding to use instead of the right one, and what must fail.
type vBinding struct {
	Name    string `json:"name"`
	Hub     string `json:"hub,omitempty"`
	Module  string `json:"module,omitempty"`
	Account string `json:"acc,omitempty"`
	Person  string `json:"person,omitempty"`
	Field   string `json:"field,omitempty"`
	Recv    string `json:"receiver,omitempty"`
	Confirm string `json:"confirm,omitempty"`
}

type vector struct {
	Comment          string                  `json:"comment"`
	Hub              string                  `json:"hub"`
	Module           string                  `json:"module"`
	Now              int64                   `json:"now"`
	Suite            map[string]int          `json:"suite"`
	Keys             map[string]vKey         `json:"keys"`
	Tuple            vTuple                  `json:"tuple"`
	DeviceKeys       vDeviceKeys             `json:"device_keys"`
	DeviceValues     []vDeviceValue          `json:"device_values"`
	ReceiverKey      vReceiverKey            `json:"receiver_key"`
	Item             contract.OutboxItem     `json:"item"`
	RequestTuple     string                  `json:"request_tuple"` // base64url of the Tuple RequestHash hashes
	RequestHash      string                  `json:"request_hash"`
	Envelope         vEnvelope               `json:"envelope"`
	Decision         vDecision               `json:"decision"`
	Denial           vDecision               `json:"denial"`
	ValueRefusals    []vBinding              `json:"device_value_refusals"`
	EnvRefusals      []vBinding              `json:"envelope_refusals"`
	DecisionRefusals []contract.NotifyResult `json:"decision_refusals"`
}

type vectorKeys struct{ sign, agree, identity, rkey testKey }

func keysOf(t *testing.T) vectorKeys {
	return vectorKeys{sign: newTestKey(t, "device sign"), agree: newTestKey(t, "device agree"),
		identity: newTestKey(t, "receiver identity"), rkey: newTestKey(t, "receiver short-lived key")}
}

// requestTuple is the Tuple RequestHash hashes (the same fields), for a client to compare byte by byte.
func requestTuple(it contract.OutboxItem) []byte {
	f := []string{LabelRequest, vHub, vModule, it.Account, it.Person, it.ID, it.Title, itoa(int64(len(it.Lines)))}
	f = append(f, it.Lines...)
	f = append(f, it.Code, it.Requires, it.CreatedAt, it.ExpiresAt, "1", itoa(int64(len(it.Reseal.Values))))
	for _, v := range it.Reseal.Values {
		f = append(f, v.Name, v.Field, v.Value)
	}
	r := it.Reseal.Receiver
	f = append(f, it.Reseal.Context, r.ID, r.Name, r.Identity, r.Key, itoa(r.KeyExp), r.KeySig)
	return strs(f...)
}

// makeVector makes the content of docs/snippets/confirm-vector.json.
func makeVector(t *testing.T) []byte {
	t.Helper()
	cryptotest.SetGlobalRandom(t, 20261211)
	k := keysOf(t)
	v := vector{
		Comment: "Test vectors of confirmations (docs/CONTRACT.md \"Confirmations\", docs/PUSH.md \"Device keys\"): " +
			"throwaway keys from fixed seeds, not secrets. Binary fields are base64url without padding. " +
			"pkg/contract/confirm's TestVector makes this file and checks it.",
		Hub: vHub, Module: vModule, Now: vNow,
		Suite: map[string]int{"kem": KEMID, "kdf": KDFID, "aead": AEADID},
		Keys: map[string]vKey{"device_sign": keyOut(k.sign), "device_agree": keyOut(k.agree),
			"receiver_identity": keyOut(k.identity), "receiver_key": keyOut(k.rkey)},
	}
	fields := []string{"fh", "", "Zoë 🔑"}
	v.Tuple = vTuple{Fields: fields, Hex: hex.EncodeToString(strs(fields...))}

	st := KeysStatement(vHub, vDevice, k.sign.pub(), k.agree.pub())
	proof, err := Sign(k.sign.ecdsa, st)
	require.NoError(t, err)
	v.DeviceKeys = vDeviceKeys{Device: vDevice, Statement: Encode(st),
		Keys: DeviceKeys{Sign: Encode(k.sign.pub()), Agree: Encode(k.agree.pub()), Proof: Encode(proof)}}

	for _, dv := range []struct{ name, field, plain string }{
		{"login", FormField("add", "login"), "alice@example.com"},
		{"password", FormField("add", "password"), "pässwörd Ω 🔑 correct horse battery staple"},
		{"pin", SetupField("door_pin"), "2468"},
	} {
		value, err := SealForDevice(k.agree.pub(), []byte(dv.plain), vHub, vModule, vAccount, vPerson, dv.field)
		require.NoError(t, err)
		v.DeviceValues = append(v.DeviceValues, vDeviceValue{Name: dv.name, Account: vAccount, Person: vPerson,
			Field: dv.field, Plain: dv.plain, Value: value,
			Info: Encode(DeviceInfo(vHub, vModule, vAccount, vPerson, dv.field, KID(k.agree.pub())))})
	}

	exp := vNow + 600
	rst := ReceiverKeyStatement(vHub, vModule, vReceive, k.rkey.pub(), exp)
	rsig, err := Sign(k.identity.ecdsa, rst)
	require.NoError(t, err)
	recv := contract.ConfirmReceiver{ID: vReceive, Name: "Mac (Paseo)", Identity: Encode(k.identity.pub()),
		Key: Encode(k.rkey.pub()), KeyExp: exp, KeySig: Encode(rsig)}
	v.ReceiverKey = vReceiverKey{Receiver: recv, Statement: Encode(rst)}

	v.Item = contract.OutboxItem{ID: "vault:login:req_7", Account: vAccount, Person: vPerson,
		Kind: contract.NotifyConfirm, Title: "Log in to login.example.com",
		Lines: []string{"Record: example.com", "For: Mac (Paseo)", "Zoë's agent asked at 09:00"}, Code: "K7Q2",
		Requires: contract.RequiresDevice, CreatedAt: "2027-01-15T08:00:00Z", ExpiresAt: "2027-01-15T08:05:00Z",
		Reseal: &contract.ConfirmReseal{
			Values: []contract.ConfirmValue{
				{Name: "login", Field: v.DeviceValues[0].Field, Value: v.DeviceValues[0].Value},
				{Name: "password", Field: v.DeviceValues[1].Field, Value: v.DeviceValues[1].Value},
			},
			Context:  "req=req_7;site=https://login.example.com;exp=1800000300",
			Receiver: recv,
		}}
	require.NoError(t, CheckItem(v.Item))
	hash := RequestHash(vHub, vModule, v.Item)
	v.RequestTuple, v.RequestHash = Encode(requestTuple(v.Item)), Encode(hash)

	decided := vNow*1000 + 42123
	env := Envelope{V: EnvelopeVersion, Confirm: v.Item.ID, Request: Encode(hash), Context: v.Item.Reseal.Context,
		Values:     map[string]string{"login": v.DeviceValues[0].Plain, "password": v.DeviceValues[1].Plain},
		ApprovedAt: decided}
	envValue, err := SealEnvelope(k.rkey.pub(), env, vHub, vModule, vReceive)
	require.NoError(t, err)
	v.Envelope = vEnvelope{Info: Encode(EnvelopeInfo(vHub, vModule, vReceive, KID(k.rkey.pub()), v.Item.ID)),
		Plain: env, Value: envValue}

	decision := func(state, reason, envelope string, at int64) vDecision {
		d := Decision{Request: hash, Decision: state, Reason: reason, DeviceKey: KID(k.sign.pub()), DecidedAt: at,
			Envelope: envelope}
		sig, err := Sign(k.sign.ecdsa, d.Statement())
		require.NoError(t, err)
		return vDecision{Statement: Encode(d.Statement()), Result: contract.NotifyResult{ID: v.Item.ID,
			State: state, Reason: reason, Device: "iPhone", At: time.UnixMilli(at).UTC().Format(time.RFC3339),
			Confirm: &contract.ConfirmAnswer{Via: contract.ViaDevice, DecidedAt: at, DeviceKey: KID(k.sign.pub()),
				DevicePub: Encode(k.sign.pub()), Request: Encode(hash), Sig: Encode(sig), Envelope: envelope}}}
	}
	v.Decision = decision(contract.ResultApproved, "", envValue, decided)
	v.Denial = decision(contract.ResultDenied, contract.ReasonUntrusted, "", decided+1000)

	v.ValueRefusals = []vBinding{
		{Name: "another hub", Hub: "https://other.example.com"},
		{Name: "another module", Module: "notes"},
		{Name: "another account", Account: "acc_bbbbbbbbbbbbbbbb"},
		{Name: "another person", Person: "per_cccccccccccccccc"},
		{Name: "another field of the form", Field: FormField("add", "login")},
		{Name: "another form", Field: FormField("edit", "password")},
		{Name: "a setup field of the same key", Field: SetupField("password")},
	}
	v.EnvRefusals = []vBinding{
		{Name: "another hub", Hub: "https://other.example.com"},
		{Name: "another module", Module: "notes"},
		{Name: "another receiver", Recv: "rcv_mac_2"},
		{Name: "another confirmation", Confirm: "vault:login:req_8"},
	}
	tamper := func(f func(*contract.NotifyResult)) contract.NotifyResult {
		r := v.Decision.Result
		a := *r.Confirm
		r.Confirm = &a
		f(&r)
		return r
	}
	v.DecisionRefusals = []contract.NotifyResult{
		tamper(func(r *contract.NotifyResult) { r.State = contract.ResultDenied }),
		tamper(func(r *contract.NotifyResult) { r.Confirm.DecidedAt++ }),
		tamper(func(r *contract.NotifyResult) { r.Reason = contract.ReasonOpen }),
		tamper(func(r *contract.NotifyResult) { r.Confirm.Envelope = v.Denial.Result.Confirm.Envelope }),
		tamper(func(r *contract.NotifyResult) { r.Confirm.Sig = v.Denial.Result.Confirm.Sig }),
	}

	out, err := json.MarshalIndent(v, "", "  ")
	require.NoError(t, err)
	return append(out, '\n')
}

func TestVector(t *testing.T) {
	made := makeVector(t)
	if *update {
		require.NoError(t, os.WriteFile(vectorPath, made, 0o644)) //nolint:gosec // G306: a published test vector
	}
	raw, err := os.ReadFile(vectorPath)
	require.NoError(t, err)
	var v vector
	require.NoError(t, json.Unmarshal(raw, &v))
	k := keysOf(t)
	now := time.Unix(vNow, 0)

	// The deterministic parts are exactly this package's.
	require.Equal(t, keyOut(k.sign), v.Keys["device_sign"], "run go test ./pkg/contract/confirm -run TestVector -update")
	assert.Equal(t, keyOut(k.agree), v.Keys["device_agree"])
	assert.Equal(t, keyOut(k.identity), v.Keys["receiver_identity"])
	assert.Equal(t, keyOut(k.rkey), v.Keys["receiver_key"])
	assert.Equal(t, map[string]int{"kem": 0x0010, "kdf": 0x0001, "aead": 0x0002}, v.Suite)
	assert.Equal(t, hex.EncodeToString(strs(v.Tuple.Fields...)), v.Tuple.Hex)
	assert.Equal(t, "00000002666800000000000000095a6fc3ab20f09f9491", v.Tuple.Hex)

	// The device keys: the statement and its proof.
	assert.Equal(t, Encode(KeysStatement(vHub, vDevice, k.sign.pub(), k.agree.pub())), v.DeviceKeys.Statement)
	sign, agree, err := v.DeviceKeys.Keys.Check(vHub, vDevice)
	require.NoError(t, err)
	assert.Equal(t, k.sign.pub(), sign)
	assert.Equal(t, k.agree.pub(), agree)
	_, _, err = v.DeviceKeys.Keys.Check(vHub, "dAlice-iPhone-000002")
	require.ErrorIs(t, err, ErrSignature, "the proof binds the device id")

	// The values sealed to the device open, and only with their binding.
	require.Len(t, v.DeviceValues, 3)
	for _, dv := range v.DeviceValues {
		assert.Equal(t, Encode(DeviceInfo(vHub, vModule, dv.Account, dv.Person, dv.Field, KID(k.agree.pub()))), dv.Info)
		plain, err := OpenDeviceValue(k.agree.ecdh, dv.Value, vHub, vModule, dv.Account, dv.Person, dv.Field)
		require.NoError(t, err, dv.Name)
		assert.Equal(t, dv.Plain, string(plain))
	}
	pw := v.DeviceValues[1]
	require.Len(t, v.ValueRefusals, 7)
	for _, b := range v.ValueRefusals {
		_, err := OpenDeviceValue(k.agree.ecdh, pw.Value, or(b.Hub, vHub), or(b.Module, vModule),
			or(b.Account, pw.Account), or(b.Person, pw.Person), or(b.Field, pw.Field))
		require.ErrorIs(t, err, ErrOpen, b.Name)
	}
	_, err = OpenDeviceValue(k.rkey.ecdh, pw.Value, vHub, vModule, pw.Account, pw.Person, pw.Field)
	require.ErrorIs(t, err, ErrUnknownKey)

	// The receiver's key.
	assert.Equal(t, Encode(ReceiverKeyStatement(vHub, vModule, vReceive, k.rkey.pub(), v.ReceiverKey.Receiver.KeyExp)),
		v.ReceiverKey.Statement)
	_, _, err = CheckReceiverKey(vHub, vModule, v.ReceiverKey.Receiver, now)
	require.NoError(t, err)
	_, _, err = CheckReceiverKey(vHub, "notes", v.ReceiverKey.Receiver, now)
	require.ErrorIs(t, err, ErrSignature)

	// The item and its request hash.
	require.NoError(t, CheckItem(v.Item))
	assert.Equal(t, Encode(requestTuple(v.Item)), v.RequestTuple)
	hash := RequestHash(vHub, vModule, v.Item)
	assert.Equal(t, Encode(hash), v.RequestHash)
	tuple, err := Decode(v.RequestTuple)
	require.NoError(t, err)
	sum := sha256.Sum256(tuple)
	assert.Equal(t, hash, sum[:])

	// The envelope opens for its receiver and confirmation only.
	assert.Equal(t, Encode(EnvelopeInfo(vHub, vModule, vReceive, KID(k.rkey.pub()), v.Item.ID)), v.Envelope.Info)
	env, err := OpenEnvelope(k.rkey.ecdh, v.Envelope.Value, vHub, vModule, vReceive, v.Item.ID)
	require.NoError(t, err)
	assert.Equal(t, v.Envelope.Plain, env)
	assert.Equal(t, v.Item.Reseal.Context, env.Context)
	require.Len(t, v.EnvRefusals, 4)
	for _, b := range v.EnvRefusals {
		_, err := OpenEnvelope(k.rkey.ecdh, v.Envelope.Value, or(b.Hub, vHub), or(b.Module, vModule),
			or(b.Recv, vReceive), or(b.Confirm, v.Item.ID))
		require.ErrorIs(t, err, ErrOpen, b.Name)
	}

	// The decisions verify; the tampered ones do not.
	for _, d := range []vDecision{v.Decision, v.Denial} {
		require.NoError(t, VerifyAnswer(vHub, vModule, v.Item, d.Result), d.Result.State)
		a := d.Result.Confirm
		st := Decision{Request: hash, Decision: d.Result.State, Reason: d.Result.Reason, DeviceKey: a.DeviceKey,
			DecidedAt: a.DecidedAt, Envelope: a.Envelope}.Statement()
		assert.Equal(t, Encode(st), d.Statement)
	}
	require.Len(t, v.DecisionRefusals, 5)
	for i, r := range v.DecisionRefusals {
		assert.Error(t, VerifyAnswer(vHub, vModule, v.Item, r), "refusal %d", i)
	}
}

func or(s, def string) string {
	if s != "" {
		return s
	}
	return def
}
