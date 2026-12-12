package confirm

// testdata/trust-vector.json is the vector of a trust confirmation (docs/CONTRACT.md, "Pairing a receiver") for the
// iPhone app's tests and any other client: the item, its request tuple and hash, the fingerprint the phone compares
// with the code it kept, and the phone's signed approval with no envelope. TestTrustVector checks that the file is
// exactly what this package computes and that the approval verifies. To write it again:
// go test ./pkg/contract/confirm -run TestTrustVector -update
//
// testdata/swift_trust_vector.json, when present, is what the iPhone app's own code computed for a trust confirmation:
// TestSwiftTrustVector checks that its request hash is Go's.

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/cryptotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	trustVectorPath      = "testdata/trust-vector.json"
	swiftTrustVectorPath = "testdata/swift_trust_vector.json"
)

// trustVector is testdata/trust-vector.json. Binary fields are hex.
type trustVector struct {
	Comment      string                `json:"comment"`
	Hub          string                `json:"hub"`
	Module       string                `json:"module"`
	Item         contract.OutboxItem   `json:"item"`
	Fingerprint  string                `json:"fingerprint"`
	Code         string                `json:"code"`
	RequestTuple string                `json:"request_tuple"`
	RequestHash  string                `json:"request_hash"`
	Approval     contract.NotifyResult `json:"approval"`
}

// trustItem is a valid trust confirmation: pair the receiver vReceive with the vector's receiver identity key.
func trustItem(t *testing.T) contract.OutboxItem {
	t.Helper()
	k := keysOf(t)
	return contract.OutboxItem{ID: "vault:pair:" + vReceive, Account: vAccount, Person: vPerson,
		Kind: contract.NotifyConfirm, Title: "Pair macbook-pro?",
		Lines: []string{"Code: " + Fingerprint(k.identity.pub()), "For: Paseo"}, Code: Fingerprint(k.identity.pub())[:4],
		Requires: contract.RequiresDevice, CreatedAt: "2027-01-15T08:00:00Z", ExpiresAt: "2027-01-15T08:05:00Z",
		Trust: &contract.ConfirmTrust{ID: vReceive, Name: "macbook-pro", Identity: Encode(k.identity.pub())}}
}

func makeTrustVector(t *testing.T) []byte {
	t.Helper()
	cryptotest.SetGlobalRandom(t, 20261212)
	k := keysOf(t)
	it := trustItem(t)
	require.NoError(t, CheckItem(it))
	h := RequestHash(vHub, vModule, it)
	at := vNow*1000 + 7000
	d := Decision{Request: h, Decision: contract.ResultApproved, DeviceKey: KID(k.sign.pub()), DecidedAt: at}
	sig, err := Sign(k.sign.ecdsa, d.Statement())
	require.NoError(t, err)
	v := trustVector{
		Comment: "A trust confirmation (docs/CONTRACT.md \"Pairing a receiver\"): the keys are those of " +
			"docs/snippets/confirm-vector.json (throwaway, not secrets). request_tuple and request_hash are hex. " +
			"pkg/contract/confirm's TestTrustVector makes this file and checks it.",
		Hub: vHub, Module: vModule, Item: it, Fingerprint: Fingerprint(k.identity.pub()),
		Code:         strings.ReplaceAll(Fingerprint(k.identity.pub()), " ", ""),
		RequestTuple: hex.EncodeToString(RequestTuple(vHub, vModule, it)), RequestHash: hex.EncodeToString(h),
		Approval: contract.NotifyResult{ID: it.ID, State: contract.ResultApproved, Device: "iPhone",
			At: time.UnixMilli(at).UTC().Format(time.RFC3339),
			Confirm: &contract.ConfirmAnswer{Via: contract.ViaDevice, DecidedAt: at, DeviceKey: KID(k.sign.pub()),
				DevicePub: Encode(k.sign.pub()), Request: Encode(h), Sig: Encode(sig)}},
	}
	out, err := json.MarshalIndent(v, "", "  ")
	require.NoError(t, err)
	return append(out, '\n')
}

// TestTrustVector: the trust item's request tuple is the bundle-less tuple, then "trust" and the trust's id, name and
// identity; an item without trust hashes as it did before trust existed; the phone's approval carries no envelope
// and verifies as a module checks it.
func TestTrustVector(t *testing.T) {
	made := makeTrustVector(t)
	if *update {
		require.NoError(t, os.WriteFile(trustVectorPath, made, 0o644)) //nolint:gosec // G306: a published test vector
	}
	raw, err := os.ReadFile(trustVectorPath)
	require.NoError(t, err)
	var v trustVector
	require.NoError(t, json.Unmarshal(raw, &v))
	require.Equal(t, trustItem(t), v.Item, "run go test ./pkg/contract/confirm -run TestTrustVector -update")
	k := keysOf(t)

	it := v.Item
	require.NoError(t, CheckItem(it))
	plain := it
	plain.Trust = nil
	want := strs(append(tupleFields(plain), "0", "trust", it.Trust.ID, it.Trust.Name, it.Trust.Identity)...)
	assert.Equal(t, hex.EncodeToString(want), v.RequestTuple)
	assert.Equal(t, hex.EncodeToString(RequestTuple(vHub, vModule, it)), v.RequestTuple)
	assert.Equal(t, hex.EncodeToString(RequestHash(vHub, vModule, it)), v.RequestHash)
	assert.Equal(t, strs(append(tupleFields(plain), "0")...), RequestTuple(vHub, vModule, plain),
		"without trust the tuple is what it always was")
	assert.Equal(t, Fingerprint(k.identity.pub()), v.Fingerprint)
	assert.Equal(t, strings.ReplaceAll(v.Fingerprint, " ", ""), v.Code)
	assert.Len(t, v.Code, 16)

	// Every part of the trust is in the hash.
	for name, f := range map[string]func(*contract.ConfirmTrust){
		"id":       func(tr *contract.ConfirmTrust) { tr.ID = "rcv_mac_2" },
		"name":     func(tr *contract.ConfirmTrust) { tr.Name = "macbook-air" },
		"identity": func(tr *contract.ConfirmTrust) { tr.Identity = Encode(k.rkey.pub()) },
	} {
		other := it
		tr := *it.Trust
		f(&tr)
		other.Trust = &tr
		assert.NotEqual(t, RequestHash(vHub, vModule, it), RequestHash(vHub, vModule, other), name)
	}

	// The approval: signed, no envelope; the module's check passes, and fails for the same item without its trust.
	require.NoError(t, VerifyAnswer(vHub, vModule, it, v.Approval))
	assert.Empty(t, v.Approval.Confirm.Envelope)
	assert.Error(t, VerifyAnswer(vHub, vModule, plain, v.Approval))
	withEnvelope := v.Approval
	a := *v.Approval.Confirm
	a.Envelope = "fhenv.v1.x.y"
	withEnvelope.Confirm = &a
	assert.Error(t, VerifyAnswer(vHub, vModule, it, withEnvelope), "a trust approval carries no envelope")
}

// tupleFields are the fields of RequestTuple of an item without a bundle, up to the bundle's flag.
func tupleFields(it contract.OutboxItem) []string {
	f := []string{LabelRequest, vHub, vModule, it.Account, it.Person, it.ID, it.Title, itoa(int64(len(it.Lines)))}
	f = append(f, it.Lines...)
	return append(f, it.Code, it.Requires, it.CreatedAt, it.ExpiresAt)
}

// swiftTrustVector is testdata/swift_trust_vector.json, written by the iPhone app's tests: a trust item and the
// request hash (hex) the app's own code computed for it.
type swiftTrustVector struct {
	Hub         string              `json:"hub"`
	Module      string              `json:"module"`
	Item        contract.OutboxItem `json:"item"`
	RequestHash string              `json:"request_hash"`
}

// TestSwiftTrustVector: the app hashes a trust confirmation exactly as Go does. Skipped until the app's tests have
// written the file.
func TestSwiftTrustVector(t *testing.T) {
	raw, err := os.ReadFile(swiftTrustVectorPath)
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip(swiftTrustVectorPath + " is not there yet (written by the iPhone app's tests)")
	}
	require.NoError(t, err)
	var v swiftTrustVector
	require.NoError(t, json.Unmarshal(raw, &v))
	require.NotNil(t, v.Item.Trust, "the Swift vector is a trust confirmation")
	require.NoError(t, CheckItem(v.Item))
	assert.Equal(t, hex.EncodeToString(RequestHash(v.Hub, v.Module, v.Item)), strings.ToLower(v.RequestHash))
}

// TestCheckTrust: a trust confirmation needs requires device and no bundle, and its id, name and identity follow a
// receiver's rules.
func TestCheckTrust(t *testing.T) {
	ok := trustItem(t)
	require.NoError(t, CheckItem(ok))
	k := keysOf(t)
	for name, f := range map[string]func(*contract.OutboxItem){
		"requires any":       func(it *contract.OutboxItem) { it.Requires = contract.RequiresAny },
		"with a bundle":      func(it *contract.OutboxItem) { it.Bundle = item(t, k.agree, signedReceiver(t, vNow+60, "n")).Bundle },
		"empty id":           func(it *contract.OutboxItem) { it.Trust.ID = "" },
		"id with a space":    func(it *contract.OutboxItem) { it.Trust.ID = "rcv mac" },
		"long id":            func(it *contract.OutboxItem) { it.Trust.ID = strings.Repeat("r", 65) },
		"empty name":         func(it *contract.OutboxItem) { it.Trust.Name = "" },
		"blank name":         func(it *contract.OutboxItem) { it.Trust.Name = "   " },
		"long name":          func(it *contract.OutboxItem) { it.Trust.Name = strings.Repeat("n", contract.ConfirmMaxReceiverName+1) },
		"name with newline":  func(it *contract.OutboxItem) { it.Trust.Name = "mac\nbook" },
		"name with bidi":     func(it *contract.OutboxItem) { it.Trust.Name = "mac\u202ebook" },
		"identity not a key": func(it *contract.OutboxItem) { it.Trust.Identity = "x" },
		"identity padded":    func(it *contract.OutboxItem) { it.Trust.Identity = Encode(k.identity.pub()) + "=" },
		"identity of zeros":  func(it *contract.OutboxItem) { it.Trust.Identity = Encode(make([]byte, 65)) },
		"no identity":        func(it *contract.OutboxItem) { it.Trust.Identity = "" },
	} {
		it := trustItem(t)
		f(&it)
		assert.Error(t, CheckItem(it), name)
	}
	long := trustItem(t)
	long.Trust.ID, long.Trust.Name = strings.Repeat("r", 64), strings.Repeat("n", contract.ConfirmMaxReceiverName)
	assert.NoError(t, CheckItem(long), "the longest id and name")
}
