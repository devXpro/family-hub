package confirm

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"

	"github.com/devXpro/family-hub/pkg/contract"
)

// RequestHash is the hash of a confirmation as the module wrote it: SHA-256 of a Tuple of LabelRequest and, in this
// order, the hub's public URL, the module id, the item's acc, person, id, title, the number of lines (decimal) and
// each line, code, requires, created_at and expires_at; then "0" without a re-seal request, or "1", the number of
// values (decimal) and each value's name, field and value, the context, and the receiver's id, name, identity, key,
// key_exp (decimal) and key_sig. Every string is hashed exactly as the item carries it (keys and signatures in their
// base64url text). The phone computes it from the confirmation the hub hands it, the module from its own item and
// $HUB_ISSUER, and both must agree.
func RequestHash(hub, module string, it contract.OutboxItem) []byte {
	f := []string{LabelRequest, hub, module, it.Account, it.Person, it.ID, it.Title, itoa(int64(len(it.Lines)))}
	f = append(f, it.Lines...)
	f = append(f, it.Code, it.Requires, it.CreatedAt, it.ExpiresAt)
	if r := it.Reseal; r == nil {
		f = append(f, "0")
	} else {
		f = append(f, "1", itoa(int64(len(r.Values))))
		for _, v := range r.Values {
			f = append(f, v.Name, v.Field, v.Value)
		}
		f = append(f, r.Context, r.Receiver.ID, r.Receiver.Name, r.Receiver.Identity, r.Receiver.Key,
			itoa(r.Receiver.KeyExp), r.Receiver.KeySig)
	}
	sum := sha256.Sum256(strs(f...))
	return sum[:]
}

// Decision is what the phone signs with its device signing key after Face ID: the request hash, the decision
// (contract.ResultApproved, contract.ResultDenied or contract.ResultFailed), its reason ("" or one of the
// confirmation's reasons), the signing key's id, when (Unix milliseconds) and the envelope ("" without one).
type Decision struct {
	Request   []byte
	Decision  string
	Reason    string
	DeviceKey string
	DecidedAt int64
	Envelope  string
}

// Statement is the message the phone signs: a Tuple of LabelDecision, the request hash (32 bytes), the decision, the
// reason, the device key id, decided_at (decimal) and the SHA-256 of the envelope string (32 bytes; an empty field
// without an envelope).
func (d Decision) Statement() []byte {
	var env []byte
	if d.Envelope != "" {
		sum := sha256.Sum256([]byte(d.Envelope))
		env = sum[:]
	}
	return Tuple([]byte(LabelDecision), d.Request, []byte(d.Decision), []byte(d.Reason), []byte(d.DeviceKey),
		[]byte(itoa(d.DecidedAt)), env)
}

// VerifyAnswer checks the decision of a confirmation as a module (or the hub) can: the result of item it, sent by
// module on hub, carries a device's answer whose key id is its key's, whose request hash is it's, and whose
// signature verifies over the statement of the result's state and reason; an approval of a re-seal request carries
// an envelope to the receiver's key, and nothing else carries one. It does not tell whether the device key is the
// person's: the hub checked that against the device it registered, and a module that wants to know for itself pins
// ConfirmAnswer.DevicePub per person on first sight.
func VerifyAnswer(hub, module string, it contract.OutboxItem, res contract.NotifyResult) error {
	a := res.Confirm
	if a == nil || a.Via != contract.ViaDevice {
		return fmt.Errorf("confirm: not a device's answer")
	}
	switch res.State {
	case contract.ResultApproved, contract.ResultDenied, contract.ResultFailed:
	default:
		return fmt.Errorf("confirm: %q is no decision", res.State)
	}
	pub, err := DecodeKey(a.DevicePub)
	if err != nil {
		return err
	}
	if KID(pub) != a.DeviceKey {
		return fmt.Errorf("confirm: device_key is not the key id of device_pub")
	}
	want := RequestHash(hub, module, it)
	got, err := Decode(a.Request)
	if err != nil || subtle.ConstantTimeCompare(got, want) != 1 {
		return fmt.Errorf("confirm: the answer is for another request")
	}
	reseal := res.State == contract.ResultApproved && it.Reseal != nil
	switch {
	case reseal && a.Envelope == "":
		return fmt.Errorf("confirm: an approved re-seal request without an envelope")
	case !reseal && a.Envelope != "":
		return fmt.Errorf("confirm: an envelope where none belongs")
	case reseal:
		kid, _, err := ParseEnvelope(a.Envelope)
		if err != nil {
			return err
		}
		key, err := DecodeKey(it.Reseal.Receiver.Key)
		if err != nil || kid != KID(key) {
			return fmt.Errorf("confirm: the envelope is not sealed to the receiver's key")
		}
	}
	sig, err := Decode(a.Sig)
	if err != nil {
		return ErrSignature
	}
	d := Decision{Request: want, Decision: res.State, Reason: res.Reason, DeviceKey: a.DeviceKey,
		DecidedAt: a.DecidedAt, Envelope: a.Envelope}
	return Verify(pub, d.Statement(), sig)
}
