package confirm

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

// swiftVector is testdata/swift-vector.json: what the iPhone app's own code (HubKit, made by
// ios/HubKit/Tests/HubKitTests/Confirm/ConfirmSwiftVectorTests.swift) wrote with the throwaway keys of
// docs/snippets/confirm-vector.json: the device keys and their proof, a bundle sealed to the device and signed with
// its bundle key, the same values sealed to the device but signed with another key (a forgery the phone refuses),
// the login confirmation naming that bundle with the phone's signed approval and envelope, a signed mismatch, and the
// mint of docs/snippets/confirm-vector.json with the phone's approval: the bundle it made and the envelope.
type swiftVector struct {
	Hub          string                `json:"hub"`
	Module       string                `json:"module"`
	Device       string                `json:"device"`
	Account      string                `json:"acc"`
	Person       string                `json:"person"`
	Form         string                `json:"form"`
	Keys         DeviceKeys            `json:"keys"`
	Plain        Bundle                `json:"plain"`
	BundleKey    string                `json:"bundle_key"`
	Bundle       string                `json:"bundle"`
	Forged       string                `json:"forged"`
	Login        contract.OutboxItem   `json:"login"`
	Approval     contract.NotifyResult `json:"approval"`
	MismatchItem contract.OutboxItem   `json:"mismatch_item"`
	Mismatch     contract.NotifyResult `json:"mismatch"`
	MintItem     contract.OutboxItem   `json:"mint_item"`
	MintApproval contract.NotifyResult `json:"mint_approval"`
}

// TestSwiftVector opens and verifies, with this package, what the app sealed and signed: Go and the app agree on the
// keys' proof, the bundle's binding and padding, the request hash, the envelope and its signature, and the decision.
func TestSwiftVector(t *testing.T) {
	raw, err := os.ReadFile("testdata/swift-vector.json")
	require.NoError(t, err)
	var v swiftVector
	require.NoError(t, json.Unmarshal(raw, &v))
	k := keysOf(t)
	require.Equal(t, vHub, v.Hub)
	require.Equal(t, vModule, v.Module)

	// The device keys: the app's proof verifies for its hub and device only.
	sign, agree, err := v.Keys.Check(v.Hub, v.Device)
	require.NoError(t, err)
	assert.Equal(t, k.sign.pub(), sign)
	assert.Equal(t, k.agree.pub(), agree)
	_, _, err = v.Keys.Check(v.Hub, "dAlice-iPhone-000002")
	require.ErrorIs(t, err, ErrSignature)

	// The bundle: sealed to the device's key, signed by its bundle key, bound to its hub, module, account, person and
	// form.
	assert.Equal(t, KID(k.agree.pub()), BundleKID(v.Bundle))
	require.NoError(t, VerifyBundle(k.bundle.pub(), v.Bundle, v.Hub, v.Module, v.Account, v.Person, v.Form))
	got, err := OpenBundle(k.agree.ecdh, k.bundle.pub(), v.Bundle, v.Hub, v.Module, v.Account, v.Person, v.Form)
	require.NoError(t, err)
	assert.Equal(t, v.Plain, got)
	_, err = OpenBundle(k.agree.ecdh, k.sign.pub(), v.Bundle, v.Hub, v.Module, v.Account, v.Person, v.Form)
	require.ErrorIs(t, err, ErrSignature, "signed by the bundle key, not the signing key")
	_, err = OpenBundle(k.agree.ecdh, k.bundle.pub(), v.Bundle, v.Hub, v.Module, v.Account, "per_cccccccccccccccc",
		v.Form)
	require.ErrorIs(t, err, ErrSignature, "the signature binds the person")
	_, err = OpenBundle(k.agree.ecdh, k.bundle.pub(), v.Bundle, v.Hub, v.Module, v.Account, v.Person, "edit")
	require.ErrorIs(t, err, ErrSignature, "the signature binds the form")
	assert.Equal(t, Encode(k.bundle.pub()), v.BundleKey)

	// The app's forgery: sealed to the right key with the right binding, so it has the bundle's shape and its
	// ciphertext opens, but not signed by the bundle key. Go refuses it as the phone does.
	assert.True(t, ValidBundle(v.Forged))
	_, err = OpenBundle(k.agree.ecdh, k.bundle.pub(), v.Forged, v.Hub, v.Module, v.Account, v.Person, v.Form)
	require.ErrorIs(t, err, ErrSignature)
	_, fct, _, err := ParseBundle(v.Forged)
	require.NoError(t, err)
	_, err = openWith(k.agree.ecdh, DeviceInfo(v.Hub, v.Module, v.Account, v.Person, v.Form, KID(k.agree.pub())), fct)
	require.NoError(t, err)

	// The confirmation is a valid item naming that bundle, and the app's answers verify as a module checks them.
	require.NoError(t, CheckItem(v.Login))
	require.NotNil(t, v.Login.Bundle)
	assert.Equal(t, v.Bundle, v.Login.Bundle.Value)
	require.NoError(t, VerifyAnswer(v.Hub, v.Module, v.Login, v.Approval))
	require.NoError(t, VerifyAnswer(v.Hub, v.Module, v.MismatchItem, v.Mismatch))
	assert.Equal(t, contract.ResultApproved, v.Approval.State)
	assert.Equal(t, contract.ResultFailed, v.Mismatch.State)
	assert.Equal(t, contract.ReasonMismatch, v.Mismatch.Reason)
	assert.Error(t, VerifyAnswer(v.Hub, v.Module, v.MismatchItem, v.Approval), "an answer is bound to its request")
	tampered := v.Approval
	answer := *v.Approval.Confirm
	answer.DecidedAt++
	tampered.Confirm = &answer
	assert.Error(t, VerifyAnswer(v.Hub, v.Module, v.Login, tampered))

	// The envelope opens for the receiver only, carries the device's signature, the module's context and the values.
	env, err := OpenEnvelope(k.rkey.ecdh, v.Approval.Confirm.Envelope, v.Hub, v.Module, vReceive, v.Login.ID)
	require.NoError(t, err)
	assert.Equal(t, Encode(k.sign.pub()), env.DevicePub)
	assert.Equal(t, v.Plain.Values, env.Values)
	assert.Equal(t, v.Plain.Bound, env.Bound)
	assert.Equal(t, v.Login.Bundle.Context, env.Context)
	assert.False(t, env.Mint, "an envelope opened from a stored bundle is never marked")
	assert.Equal(t, Encode(RequestHash(v.Hub, v.Module, v.Login)), env.Request)
	assert.Equal(t, v.Approval.Confirm.DecidedAt, env.ApprovedAt)
	_, err = OpenEnvelope(k.rkey.ecdh, v.Approval.Confirm.Envelope, v.Hub, v.Module, "rcv_mac_2", v.Login.ID)
	require.ErrorIs(t, err, ErrOpen)

	// The receiver's key the app accepted was valid at the app's decision.
	_, _, err = CheckReceiverKey(v.Hub, v.Module, *v.Login.Bundle.Receiver, time.UnixMilli(v.Approval.Confirm.DecidedAt))
	require.NoError(t, err)

	checkSwiftMint(t, v, k)
}

// checkSwiftMint checks the app's approval of a mint: a v2 decision a module verifies, a bundle sealed to the device's
// agree key and signed with its bundle key for the mint's binding, holding the given values, the bound texts and a
// value of each rule's length, and the same values in the envelope.
func checkSwiftMint(t *testing.T, v swiftVector, k vectorKeys) {
	t.Helper()
	require.NoError(t, CheckItem(v.MintItem))
	m := v.MintItem.Mint
	require.NotNil(t, m)
	require.NoError(t, VerifyAnswer(v.Hub, v.Module, v.MintItem, v.MintApproval))
	assert.Equal(t, contract.ResultApproved, v.MintApproval.State)
	a := v.MintApproval.Confirm
	require.NotNil(t, a)
	require.NotEmpty(t, a.Bundle)
	require.NotEmpty(t, a.Envelope)
	assert.Equal(t, KID(k.agree.pub()), BundleKID(a.Bundle))

	got, err := OpenBundle(k.agree.ecdh, k.bundle.pub(), a.Bundle, v.Hub, v.Module, v.MintItem.Account,
		v.MintItem.Person, m.Form)
	require.NoError(t, err)
	assert.Equal(t, m.Bound, got.Bound)
	for key, value := range m.Values {
		assert.Equal(t, value, got.Values[key], key)
	}
	for key, rule := range m.Generate {
		n, err := GenerateLength(rule)
		require.NoError(t, err)
		assert.Len(t, got.Values[key], n, key)
	}
	assert.Len(t, got.Values, len(m.Values)+len(m.Generate))
	_, err = OpenBundle(k.agree.ecdh, k.bundle.pub(), a.Bundle, v.Hub, v.Module, v.MintItem.Account,
		v.MintItem.Person, "edit")
	require.ErrorIs(t, err, ErrSignature, "the signature binds the form")

	env, err := OpenEnvelope(k.rkey.ecdh, a.Envelope, v.Hub, v.Module, vReceive, v.MintItem.ID)
	require.NoError(t, err)
	assert.Equal(t, got.Values, env.Values)
	assert.Equal(t, got.Bound, env.Bound)
	assert.Equal(t, m.Context, env.Context)
	assert.Equal(t, Encode(RequestHash(v.Hub, v.Module, v.MintItem)), env.Request)
	assert.True(t, env.Mint, "the phone marks a mint's envelope")

	// The decision covers the bundle: another bundle (the login's) breaks it, and so does none.
	swapped := v.MintApproval
	answer := *a
	answer.Bundle = v.Bundle
	swapped.Confirm = &answer
	assert.Error(t, VerifyAnswer(v.Hub, v.Module, v.MintItem, swapped))
	answer.Bundle = ""
	assert.Error(t, VerifyAnswer(v.Hub, v.Module, v.MintItem, swapped))
}
