package notify

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"golang.org/x/crypto/chacha20poly1305"
)

// The sealed payload (docs/PUSH.md, "The sealed payload"): ChaCha20-Poly1305 with the device's seal key, a random
// 12-byte nonce and the associated data "fhpush1|<bundle>|<device>"; the plaintext is the JSON padded with zero bytes
// to the next multiple of PadBlock (at least one); s is standard base64 of nonce ‖ ciphertext ‖ tag.
const (
	// PadBlock is the padding granularity of a sealed plaintext.
	PadBlock = 256
	// SealKeySize is the size of a device's seal key.
	SealKeySize = chacha20poly1305.KeySize
	aadLabel    = "fhpush1"
)

// ErrSealed is the error of Open for anything that does not open.
var ErrSealed = errors.New("notify: the sealed payload does not open")

// AAD is the associated data of a payload sealed for device of the app bundle.
func AAD(bundle, device string) []byte { return []byte(aadLabel + "|" + bundle + "|" + device) }

// Pad appends zero bytes to plain up to the next multiple of PadBlock, at least one.
func Pad(plain []byte) []byte {
	out := make([]byte, (len(plain)/PadBlock+1)*PadBlock)
	copy(out, plain)
	return out
}

// Unpad strips the trailing zero bytes of a padded plaintext.
func Unpad(padded []byte) []byte { return bytes.TrimRight(padded, "\x00") }

// sealedSize is the length of s for a JSON plaintext of n bytes: base64 of nonce, padded plaintext and tag.
func sealedSize(n int) int {
	return base64.StdEncoding.EncodedLen(chacha20poly1305.NonceSize + (n/PadBlock+1)*PadBlock + chacha20poly1305.Overhead)
}

// Seal pads plain and seals it for device of bundle with key and a random nonce.
func Seal(key []byte, bundle, device string, plain []byte) (string, error) {
	nonce := make([]byte, chacha20poly1305.NonceSize)
	_, _ = rand.Read(nonce) // crypto/rand.Read never returns an error since Go 1.24
	return SealWith(key, nonce, AAD(bundle, device), Pad(plain))
}

// SealWith seals padded with key, nonce and aad, as Seal does; tests give their own nonce.
func SealWith(key, nonce, aad, padded []byte) (string, error) {
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return "", fmt.Errorf("notify: seal: %w", err)
	}
	if len(nonce) != aead.NonceSize() {
		return "", errors.New("notify: seal: the nonce has the wrong size")
	}
	out := aead.Seal(append([]byte(nil), nonce...), nonce, padded, aad)
	return base64.StdEncoding.EncodeToString(out), nil
}

// Open opens s with key and aad and returns the padded plaintext; anything that does not open is ErrSealed. The hub
// never opens a payload: the app does, and the tests.
func Open(key, aad []byte, s string) ([]byte, error) {
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, ErrSealed
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) < aead.NonceSize()+aead.Overhead() {
		return nil, ErrSealed
	}
	n := aead.NonceSize()
	plain, err := aead.Open(nil, b[:n], b[n:], aad)
	if err != nil {
		return nil, ErrSealed
	}
	return plain, nil
}
