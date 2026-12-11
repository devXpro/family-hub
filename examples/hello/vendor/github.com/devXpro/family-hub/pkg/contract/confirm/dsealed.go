package confirm

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hpke"
	"fmt"
	"regexp"
)

// Values sealed to a device (contract.SealDevice): the iPhone app seals what the person typed into a field with
// `seal: device` to its own key agreement key, never to a key it got from the network, and sends
// DevicePrefix + KID(agree key) + "." + base64url(enc || ciphertext). The HPKE info (DeviceInfo) binds the value to
// the hub, the module, the account, the person, the field and the key. The hub passes nothing else for such a field
// (ValidDeviceValue, and the key id must be the agree key of a device of that person), the module stores it and
// cannot open it; the phone opens it again only for a re-seal request of the same module (CONTRACT.md,
// "Confirmations").
const (
	DevicePrefix      = "dsealed.v1."
	DeviceMaxPlain    = 1024 // bytes of a value, UTF-8 without NUL
	DevicePad         = 64   // the plaintext is padded with zero bytes to a multiple of it
	DeviceMaxValueLen = 2048 // the longest sealed value: prefix, key id, and a padded DeviceMaxPlain
)

// The ids of the HPKE suite, as RFC 9180 numbers them.
const (
	KEMID  = 0x0010 // DHKEM(P-256, HKDF-SHA256)
	KDFID  = 0x0001 // HKDF-SHA256
	AEADID = 0x0002 // AES-256-GCM
)

// encLen is the size of the encapsulated key of DHKEM(P-256), tagLen of the AES-GCM tag.
const (
	encLen = 65
	tagLen = 16
)

var (
	reField = regexp.MustCompile(`^(setup/[a-z][a-z0-9_]{0,31}|form/[a-z][a-z0-9_]{0,31}/[a-z][a-z0-9_]{0,31})$`)
)

// SetupField names a setup field as a sealed value's field: "setup/<key>".
func SetupField(key string) string { return "setup/" + key }

// FormField names a field of a module form (the manifest's forms) as a sealed value's field: "form/<form>/<key>".
func FormField(form, key string) string { return "form/" + form + "/" + key }

// ValidField reports whether field is of the form of SetupField or FormField.
func ValidField(field string) bool { return reField.MatchString(field) }

// DeviceInfo is the HPKE info of a value sealed to the device key kid for field of person in account, at module on
// hub (the hub's public URL, as the identity's iss).
func DeviceInfo(hub, module, account, person, field, kid string) []byte {
	return strs(LabelDeviceSeal, hub, module, account, person, field, kid)
}

// ParseDeviceValue splits a device-sealed value into the key id and the ciphertext (enc || AEAD output). It checks
// the form and the sizes only.
func ParseDeviceValue(value string) (kid string, ciphertext []byte, err error) {
	kid, ciphertext, err = cut(value, DevicePrefix, DeviceMaxValueLen)
	if err != nil {
		return "", nil, err
	}
	body := len(ciphertext) - encLen - tagLen
	if body < DevicePad || body%DevicePad != 0 || body > DeviceMaxPlain {
		return "", nil, ErrFormat
	}
	return kid, ciphertext, nil
}

// ValidDeviceValue reports whether value may be sent for a field sealed to the device: "" (clears the field, as for
// every field) or a value of the device-sealed form.
func ValidDeviceValue(value string) bool {
	if value == "" {
		return true
	}
	_, _, err := ParseDeviceValue(value)
	return err == nil
}

// suite is the HPKE suite of the package.
func suite() (hpke.KDF, hpke.AEAD) { return hpke.HKDFSHA256(), hpke.AES256GCM() }

// sealTo seals plain to the P-256 key agreement key key with info.
func sealTo(key, info, plain []byte) ([]byte, error) {
	pub, err := hpke.DHKEM(ecdh.P256()).NewPublicKey(key)
	if err != nil {
		return nil, ErrKey
	}
	kdf, aead := suite()
	ct, err := hpke.Seal(pub, kdf, aead, info, plain)
	if err != nil {
		return nil, fmt.Errorf("confirm: seal: %w", err)
	}
	return ct, nil
}

// openWith opens ciphertext with priv and info.
func openWith(priv *ecdh.PrivateKey, info, ciphertext []byte) ([]byte, error) {
	k, err := hpke.NewDHKEMPrivateKey(priv)
	if err != nil {
		return nil, ErrKey
	}
	kdf, aead := suite()
	plain, err := hpke.Open(k, kdf, aead, info, ciphertext)
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}

// SealForDevice does what the iPhone app does for a field with `seal: device`: it seals plain (UTF-8, no NUL, at
// most DeviceMaxPlain bytes) to the device's key agreement key agree (65 bytes) for field of person in account, at
// module on hub. For tests and for clients written in Go.
func SealForDevice(agree, plain []byte, hub, module, account, person, field string) (string, error) {
	if len(plain) == 0 || len(plain) > DeviceMaxPlain || bytes.IndexByte(plain, 0) >= 0 || !ValidField(field) {
		return "", ErrFormat
	}
	kid := KID(agree)
	ct, err := sealTo(agree, DeviceInfo(hub, module, account, person, field, kid), pad(plain, DevicePad))
	if err != nil {
		return "", err
	}
	return DevicePrefix + kid + "." + Encode(ct), nil
}

// OpenDeviceValue does what the phone does with a value of a re-seal request: it opens value with the device's key
// agreement key priv for field of person in account, at module on hub. A value sealed to another key gives
// ErrUnknownKey, one bound to anything else ErrOpen. The caller owns the plaintext and overwrites it after use.
func OpenDeviceValue(priv *ecdh.PrivateKey, value, hub, module, account, person, field string) ([]byte, error) {
	kid, ct, err := ParseDeviceValue(value)
	if err != nil {
		return nil, err
	}
	if kid != KID(priv.PublicKey().Bytes()) {
		return nil, ErrUnknownKey
	}
	plain, err := openWith(priv, DeviceInfo(hub, module, account, person, field, kid), ct)
	if err != nil {
		return nil, err
	}
	return unpad(plain), nil
}
