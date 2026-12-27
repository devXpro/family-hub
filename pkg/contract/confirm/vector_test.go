package confirm

// docs/snippets/confirm-vector.json holds the vectors of confirmations for the iPhone app's tests (and any other
// client): throwaway keys from fixed seeds, a tuple, key ids and fingerprints, the device keys' proof, a bundle sealed
// to the device and signed with its bundle key, forged bundles the phone must refuse, a receiver's signed key, two
// confirmation items (a bundle for a receiver, a bundle to show) with their request tuples and hashes, a signed
// envelope, signed decisions with their results, refusals that must fail, and a mint confirmation (its item and hash,
// the bundle and the envelope the phone made, marked "mint", the same envelope without the mark that a receiver must
// refuse, its v2 decisions and answers a module refuses). TestVector checks that the file's
// deterministic parts are exactly what this package computes, that every ciphertext opens and every signature
// verifies, and that every refusal fails. To write it again (the randomness is seeded, so the same Go release writes
// the same bytes):
// go test ./pkg/contract/confirm -run TestVector -update

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"maps"
	"os"
	"slices"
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
	vForm    = "add"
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

type vBundle struct {
	Account   string `json:"acc"`
	Person    string `json:"person"`
	Form      string `json:"form"`
	Plain     Bundle `json:"plain"`
	Info      string `json:"info"`      // base64url
	Statement string `json:"statement"` // base64url: what the bundle's signature signs
	Value     string `json:"value"`
}

// vForged is a bundle the phone must refuse before it opens anything, with the error OpenBundle gives.
type vForged struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Error string `json:"error"` // "format" (not a signed bundle) or "signature" (not signed by the bundle key)
}

type vReceiverKey struct {
	Receiver  contract.ConfirmReceiver `json:"receiver"`
	Statement string                   `json:"statement"` // base64url
}

type vItem struct {
	Item         contract.OutboxItem `json:"item"`
	RequestTuple string              `json:"request_tuple"` // base64url
	RequestHash  string              `json:"request_hash"`
}

type vEnvelope struct {
	Info      string   `json:"info"`      // base64url
	Statement string   `json:"statement"` // base64url: what plain.sig signs
	Plain     Envelope `json:"plain"`
	Value     string   `json:"value"`
}

type vDecision struct {
	Statement string                `json:"statement"` // base64url
	Result    contract.NotifyResult `json:"result"`
}

// vBinding is a refusal: the binding to use instead of the right one; opening must fail.
type vBinding struct {
	Name    string `json:"name"`
	Hub     string `json:"hub,omitempty"`
	Module  string `json:"module,omitempty"`
	Account string `json:"acc,omitempty"`
	Person  string `json:"person,omitempty"`
	Form    string `json:"form,omitempty"`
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
	Bundle           vBundle                 `json:"bundle"`
	ReceiverKey      vReceiverKey            `json:"receiver_key"`
	Login            vItem                   `json:"login"`
	Show             vItem                   `json:"show"`
	Envelope         vEnvelope               `json:"envelope"`
	Approval         vDecision               `json:"approval"`
	ShowApproval     vDecision               `json:"show_approval"`
	Mismatch         vDecision               `json:"mismatch"`
	ExpectRefusals   []map[string]string     `json:"expect_refusals"`
	BundleRefusals   []vBinding              `json:"bundle_refusals"`
	ForgedBundles    []vForged               `json:"forged_bundles"`
	EnvelopeRefusals []vBinding              `json:"envelope_refusals"`
	DecisionRefusals []contract.NotifyResult `json:"decision_refusals"`
	Mint             vMint                   `json:"mint"`
}

// vMint is a mint confirmation (docs/CONTRACT.md, "Minting a bundle"): the item (with a receiver) and its request
// hash, what the phone made and sealed (plain: the given and the generated values, the bound texts), the bundle it
// made with its binding, the envelope to the receiver (marked "mint"), the same envelope with the mark removed and the
// phone's signature kept (Unmarked: its signature does not verify), its signed v2 decisions, and answers a module
// refuses.
type vMint struct {
	vItem
	Plain     Bundle                  `json:"plain"`
	Info      string                  `json:"bundle_info"`      // base64url
	Statement string                  `json:"bundle_statement"` // base64url: what the bundle's signature signs
	Bundle    string                  `json:"bundle"`
	Envelope  vEnvelope               `json:"envelope"`
	Unmarked  string                  `json:"unmarked_envelope"` // OpenEnvelope refuses it: ErrSignature
	Approval  vDecision               `json:"approval"`          // v2, with the bundle and the envelope
	Denial    vDecision               `json:"denial"`            // v2, neither
	Rules     vDecision               `json:"rules"`             // v2, failed/rules
	Refusals  []contract.NotifyResult `json:"refusals"`          // VerifyAnswer refuses each for the item
}

type vectorKeys struct{ sign, agree, bundle, identity, rkey testKey }

func keysOf(t *testing.T) vectorKeys {
	return vectorKeys{sign: newTestKey(t, "device sign"), agree: newTestKey(t, "device agree"),
		bundle: newTestKey(t, "device bundle"), identity: newTestKey(t, "receiver identity"),
		rkey: newTestKey(t, "receiver short-lived key")}
}

func itemOut(it contract.OutboxItem) vItem {
	return vItem{Item: it, RequestTuple: Encode(RequestTuple(vHub, vModule, it)),
		RequestHash: Encode(RequestHash(vHub, vModule, it))}
}

// forgedBundles are bundles made by someone who holds the phone's public agree key but not its bundle key (a lying hub,
// or whoever has a copy of the hub's database): sealed to the right key with the right binding, holding values of
// their own, and unsigned, signed by another key, or carrying the real bundle's signature. The phone refuses each
// before it opens anything.
func forgedBundles(t *testing.T, k vectorKeys, plain Bundle, genuine string) []vForged {
	t.Helper()
	forged := Bundle{V: BundleVersion, Values: map[string]string{"login": "mallory@example.net", "password": "attacker's"},
		Bound: plain.Bound}
	raw, err := json.Marshal(forged)
	require.NoError(t, err)
	kid := KID(k.agree.pub())
	padded := make([]byte, BundlePad) // the JSON and zero bytes up to one block
	copy(padded, raw)
	ct, err := sealTo(k.agree.pub(), DeviceInfo(vHub, vModule, vAccount, vPerson, vForm, kid), padded)
	require.NoError(t, err)
	body := DevicePrefix + kid + "." + Encode(ct)
	signed := func(key testKey) string {
		sig, err := Sign(key.ecdsa, BundleStatement(vHub, vModule, vAccount, vPerson, vForm, kid, ct))
		require.NoError(t, err)
		return body + "." + Encode(sig)
	}
	_, _, realSig, err := ParseBundle(genuine)
	require.NoError(t, err)
	return []vForged{
		{Name: "unsigned", Value: body, Error: "format"},
		{Name: "unsigned, the old format", Value: "dsealed.v1." + kid + "." + Encode(ct), Error: "format"},
		{Name: "signed by a key of the attacker's", Value: signed(newTestKey(t, "attacker")), Error: "signature"},
		{Name: "signed by the device signing key, not the bundle key", Value: signed(k.sign), Error: "signature"},
		{Name: "the real bundle's signature", Value: body + "." + Encode(realSig), Error: "signature"},
		{Name: "a signature of zeros", Value: body + "." + Encode(make([]byte, SigLen)), Error: "signature"},
	}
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
			"device_bundle": keyOut(k.bundle), "receiver_identity": keyOut(k.identity), "receiver_key": keyOut(k.rkey)},
	}
	fields := []string{"fh", "", "Zoë 🔑"}
	v.Tuple = vTuple{Fields: fields, Hex: hex.EncodeToString(strs(fields...))}

	st := KeysStatement(vHub, vDevice, k.sign.pub(), k.agree.pub())
	proof, err := Sign(k.sign.ecdsa, st)
	require.NoError(t, err)
	v.DeviceKeys = vDeviceKeys{Device: vDevice, Statement: Encode(st),
		Keys: DeviceKeys{Sign: Encode(k.sign.pub()), Agree: Encode(k.agree.pub()), Proof: Encode(proof)}}

	plain := Bundle{V: BundleVersion,
		Values: map[string]string{"login": "alice@example.com", "password": "pässwörd Ω 🔑 correct horse battery staple"}, //nolint:gosec // G101: a made-up test value
		Bound:  map[string]string{"site": "https://login.example.com", "alias": "example.com"}}
	value, err := SealBundle(k.bundle.ecdsa, k.agree.pub(), plain, vHub, vModule, vAccount, vPerson, vForm)
	require.NoError(t, err)
	_, ct, _, err := ParseBundle(value)
	require.NoError(t, err)
	v.Bundle = vBundle{Account: vAccount, Person: vPerson, Form: vForm, Plain: plain, Value: value,
		Info:      Encode(DeviceInfo(vHub, vModule, vAccount, vPerson, vForm, KID(k.agree.pub()))),
		Statement: Encode(BundleStatement(vHub, vModule, vAccount, vPerson, vForm, KID(k.agree.pub()), ct))}
	v.ForgedBundles = forgedBundles(t, k, plain, value)

	exp, nonce := vNow+300, "lr_7"
	rst := ReceiverKeyStatement(vHub, vModule, vReceive, k.rkey.pub(), exp, nonce)
	rsig, err := Sign(k.identity.ecdsa, rst)
	require.NoError(t, err)
	recv := contract.ConfirmReceiver{ID: vReceive, Name: "Mac (Paseo)", Identity: Encode(k.identity.pub()),
		Key: Encode(k.rkey.pub()), KeyExp: exp, KeyNonce: nonce, KeySig: Encode(rsig)}
	v.ReceiverKey = vReceiverKey{Receiver: recv, Statement: Encode(rst)}

	login := contract.OutboxItem{ID: "vault:lr_7", Account: vAccount, Person: vPerson,
		Kind: contract.NotifyConfirm, Title: "Log in to example.com?",
		Lines: []string{"Site: https://login.example.com", "Receiver: Mac (Paseo)", "Zoë's agent asked"}, Code: "4821",
		Requires: contract.RequiresDevice, CreatedAt: "2027-01-15T08:00:00Z", ExpiresAt: "2027-01-15T08:02:00Z",
		Bundle: &contract.ConfirmBundle{Form: vForm, Value: value,
			Expect:   map[string]string{"site": "https://login.example.com"},
			Receiver: &recv, Context: `{"v":1,"req":"lr_7","rcv":"rcv_mac_1","exp":1800000180}`}}
	require.NoError(t, CheckItem(login))
	v.Login = itemOut(login)
	show := contract.OutboxItem{ID: "vault:show:lr_8", Account: vAccount, Person: vPerson,
		Kind: contract.NotifyConfirm, Title: "Show the login for example.com?", Code: "1357",
		Requires: contract.RequiresDevice, CreatedAt: "2027-01-15T08:00:00Z", ExpiresAt: "2027-01-15T08:02:00Z",
		Bundle: &contract.ConfirmBundle{Form: vForm, Value: value, Show: 30}}
	require.NoError(t, CheckItem(show))
	v.Show = itemOut(show)

	hash := RequestHash(vHub, vModule, login)
	decided := vNow*1000 + 42123
	env := Envelope{V: EnvelopeVersion, Confirm: login.ID, Request: Encode(hash), Context: login.Bundle.Context,
		Values: plain.Values, Bound: plain.Bound, ApprovedAt: decided}
	envValue, err := SealEnvelope(k.sign.ecdsa, k.rkey.pub(), env, vHub, vModule, vReceive)
	require.NoError(t, err)
	opened, err := OpenEnvelope(k.rkey.ecdh, envValue, vHub, vModule, vReceive, login.ID)
	require.NoError(t, err)
	v.Envelope = vEnvelope{Info: Encode(EnvelopeInfo(vHub, vModule, vReceive, KID(k.rkey.pub()), login.ID)),
		Statement: Encode(env.Statement(vHub, vModule, vReceive, KID(k.rkey.pub()))), Plain: opened, Value: envValue}

	decision := func(it contract.OutboxItem, state, reason, envelope string, at int64) vDecision {
		h := RequestHash(vHub, vModule, it)
		d := Decision{Request: h, Decision: state, Reason: reason, DeviceKey: KID(k.sign.pub()), DecidedAt: at,
			Envelope: envelope}
		sig, err := Sign(k.sign.ecdsa, d.Statement())
		require.NoError(t, err)
		return vDecision{Statement: Encode(d.Statement()), Result: contract.NotifyResult{ID: it.ID,
			State: state, Reason: reason, Device: "iPhone", At: time.UnixMilli(at).UTC().Format(time.RFC3339),
			Confirm: &contract.ConfirmAnswer{Via: contract.ViaDevice, DecidedAt: at, DeviceKey: KID(k.sign.pub()),
				DevicePub: Encode(k.sign.pub()), Request: Encode(h), Sig: Encode(sig), Envelope: envelope}}}
	}
	v.Approval = decision(login, contract.ResultApproved, "", envValue, decided)
	v.ShowApproval = decision(show, contract.ResultApproved, "", "", decided+5000)
	v.Mismatch = decision(login, contract.ResultFailed, contract.ReasonMismatch, "", decided+1000)

	v.ExpectRefusals = []map[string]string{
		{"site": "https://login.example.com.evil.example"},
		{"site": "https://login.example.com", "hint": "work"},
		{"site": ""},
	}
	v.BundleRefusals = []vBinding{
		{Name: "another hub", Hub: "https://other.example.com"},
		{Name: "another module", Module: "notes"},
		{Name: "another account", Account: "acc_bbbbbbbbbbbbbbbb"},
		{Name: "another person", Person: "per_cccccccccccccccc"},
		{Name: "another form", Form: "edit"},
	}
	v.EnvelopeRefusals = []vBinding{
		{Name: "another hub", Hub: "https://other.example.com"},
		{Name: "another module", Module: "notes"},
		{Name: "another receiver", Recv: "rcv_mac_2"},
		{Name: "another confirmation", Confirm: "vault:lr_8"},
	}
	tamper := func(f func(*contract.NotifyResult)) contract.NotifyResult {
		r := v.Approval.Result
		a := *r.Confirm
		r.Confirm = &a
		f(&r)
		return r
	}
	v.DecisionRefusals = []contract.NotifyResult{
		tamper(func(r *contract.NotifyResult) { r.State = contract.ResultDenied }),
		tamper(func(r *contract.NotifyResult) { r.Confirm.DecidedAt++ }),
		tamper(func(r *contract.NotifyResult) { r.Reason = contract.ReasonOpen }),
		tamper(func(r *contract.NotifyResult) { r.Confirm.Envelope = "" }),
		tamper(func(r *contract.NotifyResult) { r.Confirm.Sig = v.Mismatch.Result.Confirm.Sig }),
	}
	v.Mint = makeMintVector(t, k, value, decided)

	out, err := json.MarshalIndent(v, "", "  ")
	require.NoError(t, err)
	return append(out, '\n')
}

// mintItem is the vector's mint confirmation: create a login on example.com with a given login, a generated password
// and a generated recovery code, for the receiver vReceive with a key made for it.
func mintItem(t *testing.T, k vectorKeys) contract.OutboxItem {
	t.Helper()
	exp, nonce := vNow+300, "lr_9"
	rsig, err := Sign(k.identity.ecdsa, ReceiverKeyStatement(vHub, vModule, vReceive, k.rkey.pub(), exp, nonce))
	require.NoError(t, err)
	return contract.OutboxItem{ID: "vault:lr_9", Account: vAccount, Person: vPerson,
		Kind: contract.NotifyConfirm, Title: "Create a login on example.com?",
		Lines: []string{"Through: Mac (Paseo)", "Zoë's agent asked"}, Code: "5927",
		Requires: contract.RequiresDevice, CreatedAt: "2027-01-15T08:00:00Z", ExpiresAt: "2027-01-15T08:02:00Z",
		Mint: &contract.ConfirmMint{Form: vForm,
			Values: map[string]string{"login": "alice@example.com"},
			Generate: map[string]contract.GenerateRule{
				"password": {Length: 20, Symbols: contract.SymbolsBasic, Max: 32, MaxConsecutive: 3,
					Pattern: `[A-Za-z0-9\-]{12,32}`},
				"recovery": {Length: 8, Symbols: contract.SymbolsNone},
			},
			Bound: map[string]string{"site": "https://example.com", "alias": "example.com"},
			Receiver: &contract.ConfirmReceiver{ID: vReceive, Name: "Mac (Paseo)", Identity: Encode(k.identity.pub()),
				Key: Encode(k.rkey.pub()), KeyExp: exp, KeyNonce: nonce, KeySig: Encode(rsig)},
			Context: `{"v":1,"req":"lr_9","rcv":"rcv_mac_1","alias":"example.com","target":"paseo:ag_1/tab_2",` +
				`"exp":1800000180,"mode":"signup"}`}}
}

// makeMintVector makes the mint part of the vector as a phone does (Generate, SealBundle, SealEnvelope, a v2
// decision); other is a bundle of the same person the phone did not make for this item.
func makeMintVector(t *testing.T, k vectorKeys, other string, decided int64) vMint {
	t.Helper()
	it := mintItem(t, k)
	require.NoError(t, CheckItem(it))
	m := it.Mint
	plain := Bundle{V: BundleVersion, Values: map[string]string{}, Bound: m.Bound}
	maps.Copy(plain.Values, m.Values)
	for i, key := range slices.Sorted(maps.Keys(m.Generate)) {
		value, _, err := generateOn(generateStream("confirm-vector mint "+key, nil, 16), m.Generate[key])
		require.NoError(t, err, "%d", i)
		plain.Values[key] = value
	}
	bundle, err := SealBundle(k.bundle.ecdsa, k.agree.pub(), plain, vHub, vModule, vAccount, vPerson, m.Form)
	require.NoError(t, err)
	_, ct, _, err := ParseBundle(bundle)
	require.NoError(t, err)
	hash := RequestHash(vHub, vModule, it)
	at := decided + 60000
	env := Envelope{V: EnvelopeVersion, Confirm: it.ID, Request: Encode(hash), Context: m.Context,
		Values: plain.Values, Bound: plain.Bound, ApprovedAt: at, Mint: true}
	envValue, err := SealEnvelope(k.sign.ecdsa, k.rkey.pub(), env, vHub, vModule, vReceive)
	require.NoError(t, err)
	opened, err := OpenEnvelope(k.rkey.ecdh, envValue, vHub, vModule, vReceive, it.ID)
	require.NoError(t, err)

	decision := func(state, reason, envelope, bundle string, at int64, mint bool) vDecision {
		d := Decision{Request: hash, Decision: state, Reason: reason, DeviceKey: KID(k.sign.pub()), DecidedAt: at,
			Envelope: envelope, Mint: mint, Bundle: bundle}
		sig, err := Sign(k.sign.ecdsa, d.Statement())
		require.NoError(t, err)
		return vDecision{Statement: Encode(d.Statement()), Result: contract.NotifyResult{ID: it.ID,
			State: state, Reason: reason, Device: "iPhone", At: time.UnixMilli(at).UTC().Format(time.RFC3339),
			Confirm: &contract.ConfirmAnswer{Via: contract.ViaDevice, DecidedAt: at, DeviceKey: KID(k.sign.pub()),
				DevicePub: Encode(k.sign.pub()), Request: Encode(hash), Sig: Encode(sig), Envelope: envelope,
				Bundle: bundle}}}
	}
	v := vMint{vItem: itemOut(it), Plain: plain, Bundle: bundle,
		Info:      Encode(DeviceInfo(vHub, vModule, vAccount, vPerson, m.Form, KID(k.agree.pub()))),
		Statement: Encode(BundleStatement(vHub, vModule, vAccount, vPerson, m.Form, KID(k.agree.pub()), ct)),
		Envelope: vEnvelope{Info: Encode(EnvelopeInfo(vHub, vModule, vReceive, KID(k.rkey.pub()), it.ID)),
			Statement: Encode(env.Statement(vHub, vModule, vReceive, KID(k.rkey.pub()))), Plain: opened,
			Value: envValue},
		Approval: decision(contract.ResultApproved, "", envValue, bundle, at, true),
		Denial:   decision(contract.ResultDenied, "", "", "", at+1000, true),
		Rules:    decision(contract.ResultFailed, contract.ReasonRules, "", "", at+2000, true),
	}
	tamper := func(f func(*contract.NotifyResult)) contract.NotifyResult {
		r := v.Approval.Result
		a := *r.Confirm
		r.Confirm = &a
		f(&r)
		return r
	}
	v1 := decision(contract.ResultApproved, "", envValue, bundle, at, false).Result
	v.Refusals = []contract.NotifyResult{
		tamper(func(r *contract.NotifyResult) { r.Confirm.Bundle = "" }),
		tamper(func(r *contract.NotifyResult) { r.Confirm.Bundle = other }),
		tamper(func(r *contract.NotifyResult) { r.Confirm.Envelope = "" }),
		tamper(func(r *contract.NotifyResult) { r.Confirm.Sig = v1.Confirm.Sig }),
		tamper(func(r *contract.NotifyResult) { r.State = contract.ResultDenied }),
		func() contract.NotifyResult {
			r := v.Denial.Result
			a := *r.Confirm
			a.Bundle = bundle
			r.Confirm = &a
			return r
		}(),
	}
	v.Unmarked = sealUnmarked(t, k, opened) // last: the seeded randomness of everything before stays as it was
	return v
}

// sealUnmarked seals env, a mint's signed envelope, again to the receiver's key with Mint removed and the phone's
// signature kept: what a module or a hub that knows the receiver's public key could make of a mint's envelope to pass
// it off as a stored login. Its signature does not verify.
func sealUnmarked(t *testing.T, k vectorKeys, env Envelope) string {
	t.Helper()
	require.True(t, env.Mint)
	env.Mint = false
	plain, err := json.Marshal(env)
	require.NoError(t, err)
	plain = append(plain, make([]byte, EnvelopePad-len(plain)%EnvelopePad)...) // zero bytes, as SealEnvelope pads
	kid := KID(k.rkey.pub())
	ct, err := sealTo(k.rkey.pub(), EnvelopeInfo(vHub, vModule, vReceive, kid, env.Confirm), plain)
	require.NoError(t, err)
	return EnvelopePrefix + kid + "." + Encode(ct)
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
	assert.Equal(t, keyOut(k.bundle), v.Keys["device_bundle"])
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

	// The bundle verifies and opens, and only with its binding; its expect checks.
	b := v.Bundle
	assert.Equal(t, Encode(DeviceInfo(vHub, vModule, b.Account, b.Person, b.Form, KID(k.agree.pub()))), b.Info)
	assert.Equal(t, KID(k.agree.pub()), BundleKID(b.Value))
	kid, ct, sig, err := ParseBundle(b.Value)
	require.NoError(t, err)
	assert.Equal(t, Encode(BundleStatement(vHub, vModule, b.Account, b.Person, b.Form, kid, ct)), b.Statement)
	require.NoError(t, Verify(k.bundle.pub(), BundleStatement(vHub, vModule, b.Account, b.Person, b.Form, kid, ct), sig))
	require.NoError(t, VerifyBundle(k.bundle.pub(), b.Value, vHub, vModule, b.Account, b.Person, b.Form))
	got, err := OpenBundle(k.agree.ecdh, k.bundle.pub(), b.Value, vHub, vModule, b.Account, b.Person, b.Form)
	require.NoError(t, err)
	assert.Equal(t, b.Plain, got)
	assert.True(t, CheckExpect(got, v.Login.Item.Bundle.Expect))
	require.Len(t, v.ExpectRefusals, 3)
	for _, e := range v.ExpectRefusals {
		assert.False(t, CheckExpect(got, e), "%v", e)
	}
	// Another binding fails twice: the signature covers it, and so does the HPKE info.
	require.Len(t, v.BundleRefusals, 5)
	for _, r := range v.BundleRefusals {
		hub, module, acc, person, form := or(r.Hub, vHub), or(r.Module, vModule), or(r.Account, b.Account),
			or(r.Person, b.Person), or(r.Form, b.Form)
		_, err := OpenBundle(k.agree.ecdh, k.bundle.pub(), b.Value, hub, module, acc, person, form)
		require.ErrorIs(t, err, ErrSignature, r.Name)
		_, err = openWith(k.agree.ecdh, DeviceInfo(hub, module, acc, person, form, kid), ct)
		require.ErrorIs(t, err, ErrOpen, r.Name)
	}
	_, err = OpenBundle(k.rkey.ecdh, k.bundle.pub(), b.Value, vHub, vModule, b.Account, b.Person, b.Form)
	require.ErrorIs(t, err, ErrUnknownKey)
	_, err = OpenBundle(k.agree.ecdh, k.sign.pub(), b.Value, vHub, vModule, b.Account, b.Person, b.Form)
	require.ErrorIs(t, err, ErrSignature, "verified with another key than the phone's bundle key")

	// Forged bundles: sealed to the right agree key with the right binding (their ciphertext opens), but not signed by
	// the bundle key. The hub takes those of the right shape; the phone refuses every one before it opens anything.
	require.Len(t, v.ForgedBundles, 6)
	for _, f := range v.ForgedBundles {
		_, err := OpenBundle(k.agree.ecdh, k.bundle.pub(), f.Value, vHub, vModule, b.Account, b.Person, b.Form)
		switch f.Error {
		case "format":
			require.ErrorIs(t, err, ErrFormat, f.Name)
			assert.False(t, ValidBundle(f.Value), f.Name)
		case "signature":
			require.ErrorIs(t, err, ErrSignature, f.Name)
			assert.True(t, ValidBundle(f.Value), "%s: the hub checks the shape only", f.Name)
			_, fct, _, err := ParseBundle(f.Value)
			require.NoError(t, err)
			_, err = openWith(k.agree.ecdh, DeviceInfo(vHub, vModule, b.Account, b.Person, b.Form, kid), fct)
			require.NoError(t, err, "%s: sealed to the right key, so only the signature tells it apart", f.Name)
		default:
			t.Fatalf("%s: unknown error %q", f.Name, f.Error)
		}
	}

	// The receiver's key.
	r := v.ReceiverKey.Receiver
	assert.Equal(t, Encode(ReceiverKeyStatement(vHub, vModule, vReceive, k.rkey.pub(), r.KeyExp, r.KeyNonce)),
		v.ReceiverKey.Statement)
	_, _, err = CheckReceiverKey(vHub, vModule, r, now)
	require.NoError(t, err)
	_, _, err = CheckReceiverKey(vHub, "notes", r, now)
	require.ErrorIs(t, err, ErrSignature)

	// The items and their request hashes.
	for _, it := range []vItem{v.Login, v.Show} {
		require.NoError(t, CheckItem(it.Item), it.Item.ID)
		assert.Equal(t, Encode(RequestTuple(vHub, vModule, it.Item)), it.RequestTuple)
		tuple, err := Decode(it.RequestTuple)
		require.NoError(t, err)
		sum := sha256.Sum256(tuple)
		assert.Equal(t, Encode(sum[:]), it.RequestHash)
	}

	// The envelope opens for its receiver and confirmation only, and its signature is the device's.
	login := v.Login.Item
	assert.Equal(t, Encode(EnvelopeInfo(vHub, vModule, vReceive, KID(k.rkey.pub()), login.ID)), v.Envelope.Info)
	env, err := OpenEnvelope(k.rkey.ecdh, v.Envelope.Value, vHub, vModule, vReceive, login.ID)
	require.NoError(t, err)
	assert.Equal(t, v.Envelope.Plain, env)
	assert.Equal(t, Encode(k.sign.pub()), env.DevicePub)
	assert.Equal(t, Encode(env.Statement(vHub, vModule, vReceive, KID(k.rkey.pub()))), v.Envelope.Statement)
	assert.Equal(t, login.Bundle.Context, env.Context)
	assert.Equal(t, v.Login.RequestHash, env.Request)
	require.Len(t, v.EnvelopeRefusals, 4)
	for _, b := range v.EnvelopeRefusals {
		_, err := OpenEnvelope(k.rkey.ecdh, v.Envelope.Value, or(b.Hub, vHub), or(b.Module, vModule),
			or(b.Recv, vReceive), or(b.Confirm, login.ID))
		require.ErrorIs(t, err, ErrOpen, b.Name)
	}

	// The decisions verify; the tampered ones do not.
	for _, d := range []struct {
		it vItem
		d  vDecision
	}{{v.Login, v.Approval}, {v.Show, v.ShowApproval}, {v.Login, v.Mismatch}} {
		require.NoError(t, VerifyAnswer(vHub, vModule, d.it.Item, d.d.Result), d.d.Result.ID)
		a := d.d.Result.Confirm
		h, err := Decode(d.it.RequestHash)
		require.NoError(t, err)
		st := Decision{Request: h, Decision: d.d.Result.State, Reason: d.d.Result.Reason, DeviceKey: a.DeviceKey,
			DecidedAt: a.DecidedAt, Envelope: a.Envelope}.Statement()
		assert.Equal(t, Encode(st), d.d.Statement)
	}
	require.Len(t, v.DecisionRefusals, 5)
	for i, r := range v.DecisionRefusals {
		assert.Error(t, VerifyAnswer(vHub, vModule, login, r), "refusal %d", i)
	}

	checkMintVector(t, k, v.Mint, now)
}

// checkMintVector checks the mint part of the vector.
func checkMintVector(t *testing.T, k vectorKeys, v vMint, now time.Time) {
	t.Helper()
	it := v.Item
	require.NotNil(t, it.Mint)
	m := it.Mint
	require.NoError(t, CheckItem(it))
	assert.Equal(t, Encode(RequestTuple(vHub, vModule, it)), v.RequestTuple)
	tuple, err := Decode(v.RequestTuple)
	require.NoError(t, err)
	sum := sha256.Sum256(tuple)
	assert.Equal(t, Encode(sum[:]), v.RequestHash)
	_, _, err = CheckReceiverKey(vHub, vModule, *m.Receiver, now)
	require.NoError(t, err)

	// What the phone sealed: the given values, a value of each generate rule, the bound texts.
	for key, value := range m.Values {
		assert.Equal(t, value, v.Plain.Values[key], key)
	}
	for key, rule := range m.Generate {
		n, err := GenerateLength(rule)
		require.NoError(t, err)
		assert.Len(t, v.Plain.Values[key], n, key)
		assert.True(t, acceptCandidate([]byte(v.Plain.Values[key]), rule, nil), key)
	}
	assert.Len(t, v.Plain.Values, len(m.Values)+len(m.Generate))
	assert.Equal(t, m.Bound, v.Plain.Bound)

	// The bundle is a bundle of the mint's form, sealed to the phone's agree key and signed with its bundle key; it holds
	// the bound texts, as the hub checks.
	assert.Equal(t, KID(k.agree.pub()), BundleKID(v.Bundle))
	assert.True(t, BundleHolds(v.Bundle, m.Bound))
	assert.Equal(t, Encode(DeviceInfo(vHub, vModule, it.Account, it.Person, m.Form, KID(k.agree.pub()))), v.Info)
	kid, ct, _, err := ParseBundle(v.Bundle)
	require.NoError(t, err)
	assert.Equal(t, Encode(BundleStatement(vHub, vModule, it.Account, it.Person, m.Form, kid, ct)), v.Statement)
	got, err := OpenBundle(k.agree.ecdh, k.bundle.pub(), v.Bundle, vHub, vModule, it.Account, it.Person, m.Form)
	require.NoError(t, err)
	assert.Equal(t, v.Plain, got)
	assert.True(t, CheckExpect(got, m.Bound))

	// The envelope carries the same values and the mint's context.
	env, err := OpenEnvelope(k.rkey.ecdh, v.Envelope.Value, vHub, vModule, vReceive, it.ID)
	require.NoError(t, err)
	assert.Equal(t, v.Envelope.Plain, env)
	assert.Equal(t, v.Plain.Values, env.Values)
	assert.Equal(t, v.Plain.Bound, env.Bound)
	assert.Equal(t, m.Context, env.Context)
	assert.Equal(t, v.RequestHash, env.Request)
	assert.Equal(t, Encode(EnvelopeInfo(vHub, vModule, vReceive, KID(k.rkey.pub()), it.ID)), v.Envelope.Info)
	assert.Equal(t, Encode(env.Statement(vHub, vModule, vReceive, KID(k.rkey.pub()))), v.Envelope.Statement)
	// It is marked: "mint" is in the JSON and the statement's last field; without the mark it does not verify.
	assert.True(t, env.Mint)
	st := env.Statement(vHub, vModule, vReceive, KID(k.rkey.pub()))
	assert.Equal(t, "\x00\x00\x00\x04mint", string(st[len(st)-8:]))
	_, err = OpenEnvelope(k.rkey.ecdh, v.Unmarked, vHub, vModule, vReceive, it.ID)
	require.ErrorIs(t, err, ErrSignature)

	// The decisions are v2 and verify; the refusals do not.
	h, err := Decode(v.RequestHash)
	require.NoError(t, err)
	for _, d := range []vDecision{v.Approval, v.Denial, v.Rules} {
		require.NoError(t, VerifyAnswer(vHub, vModule, it, d.Result), d.Result.State)
		a := d.Result.Confirm
		st := Decision{Request: h, Decision: d.Result.State, Reason: d.Result.Reason, DeviceKey: a.DeviceKey,
			DecidedAt: a.DecidedAt, Envelope: a.Envelope, Mint: true, Bundle: a.Bundle}.Statement()
		assert.Equal(t, Encode(st), d.Statement)
		assert.Equal(t, LabelDecisionV2, string(st[4:4+len(LabelDecisionV2)]))
	}
	assert.Equal(t, v.Bundle, v.Approval.Result.Confirm.Bundle)
	assert.Equal(t, v.Envelope.Value, v.Approval.Result.Confirm.Envelope)
	assert.Equal(t, contract.ReasonRules, v.Rules.Result.Reason)
	require.Len(t, v.Refusals, 6)
	for i, r := range v.Refusals {
		assert.Error(t, VerifyAnswer(vHub, vModule, it, r), "mint refusal %d", i)
	}
}

func or(s, def string) string {
	if s != "" {
		return s
	}
	return def
}
