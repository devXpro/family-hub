package confirm

import (
	"bytes"
	"crypto/ecdh"
	"encoding/json"
)

// The re-seal envelope: after the person approved a confirmation with a re-seal request, the phone opens its values
// and seals an Envelope to the receiver's short-lived key (ConfirmReceiver.Key) with the HPKE info EnvelopeInfo, and
// sends EnvelopePrefix + KID(receiver key) + "." + base64url(enc || ciphertext). The hub passes it to the module in
// the result (ConfirmAnswer.Envelope); the module hands it to its receiver, the only one that can open it.
const (
	EnvelopePrefix   = "fhenv.v1."
	EnvelopeVersion  = 1
	EnvelopePad      = 256      // the JSON is padded with zero bytes to a multiple of it, hiding the values' lengths
	EnvelopeMaxPlain = 8 << 10  // bytes of the JSON before padding
	EnvelopeMaxLen   = 12 << 10 // the longest envelope string
)

// Envelope is the plaintext of a re-seal envelope: UTF-8 JSON, then zero bytes up to the next multiple of
// EnvelopePad. A receiver strips the trailing zero bytes and parses it; unknown fields are ignored.
type Envelope struct {
	V int `json:"v"` // EnvelopeVersion
	// Confirm is the module's item id of the confirmation (OutboxItem.ID).
	Confirm string `json:"confirm"`
	// Request is the request hash the phone signed (RequestHash), base64url without padding.
	Request string `json:"request"`
	// Context is the module's ConfirmReseal.Context, unchanged.
	Context string `json:"context"`
	// Values are the opened values, name -> plaintext (ConfirmValue.Name).
	Values map[string]string `json:"values"`
	// ApprovedAt is when the person approved, Unix milliseconds of the phone's clock.
	ApprovedAt int64 `json:"approved_at"`
}

// EnvelopeInfo is the HPKE info of an envelope for receiver of module on hub, sealed to the short-lived key keyKID,
// for the confirmation with the module's item id confirmID.
func EnvelopeInfo(hub, module, receiver, keyKID, confirmID string) []byte {
	return strs(LabelEnvelope, hub, module, receiver, keyKID, confirmID)
}

// SealEnvelope does what the phone does: it seals e to the receiver's short-lived key (65 bytes) for receiver of
// module on hub; e.Confirm is the confirmation's item id. For tests and for clients written in Go.
func SealEnvelope(key []byte, e Envelope, hub, module, receiver string) (string, error) {
	plain, err := json.Marshal(e)
	if err != nil || len(plain) > EnvelopeMaxPlain {
		return "", ErrFormat
	}
	kid := KID(key)
	ct, err := sealTo(key, EnvelopeInfo(hub, module, receiver, kid, e.Confirm), pad(plain, EnvelopePad))
	if err != nil {
		return "", err
	}
	return EnvelopePrefix + kid + "." + Encode(ct), nil
}

// ParseEnvelope splits an envelope into the receiver key's id and the ciphertext. It checks the form only.
func ParseEnvelope(value string) (kid string, ciphertext []byte, err error) {
	kid, ciphertext, err = cut(value, EnvelopePrefix, EnvelopeMaxLen)
	if err != nil {
		return "", nil, err
	}
	body := len(ciphertext) - encLen - tagLen
	if body < EnvelopePad || body%EnvelopePad != 0 {
		return "", nil, ErrFormat
	}
	return kid, ciphertext, nil
}

// OpenEnvelope does what a receiver does: it opens value with its short-lived private key priv, as receiver of
// module on hub, for the confirmation confirmID, and checks that the envelope names that confirmation. A value sealed
// to another key gives ErrUnknownKey, one bound to anything else ErrOpen. The receiver still checks Context against
// what it asked for, and overwrites the values after use.
func OpenEnvelope(priv *ecdh.PrivateKey, value, hub, module, receiver, confirmID string) (Envelope, error) {
	kid, ct, err := ParseEnvelope(value)
	if err != nil {
		return Envelope{}, err
	}
	if kid != KID(priv.PublicKey().Bytes()) {
		return Envelope{}, ErrUnknownKey
	}
	plain, err := openWith(priv, EnvelopeInfo(hub, module, receiver, kid, confirmID), ct)
	if err != nil {
		return Envelope{}, err
	}
	var e Envelope
	if err := json.NewDecoder(bytes.NewReader(unpad(plain))).Decode(&e); err != nil ||
		e.V != EnvelopeVersion || e.Confirm != confirmID {
		return Envelope{}, ErrOpen
	}
	return e, nil
}
