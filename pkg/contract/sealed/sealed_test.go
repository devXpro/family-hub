package sealed

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

// One key for the whole package: an RSA 3072 key takes a while to make.
var testKey = func() *KeyPair {
	k, err := NewKeyPair()
	if err != nil {
		panic(err)
	}
	return k
}()

func TestPublic(t *testing.T) {
	pub := testKey.Public()
	assert.Equal(t, Alg, pub.Alg)
	assert.Equal(t, testKey.KID(), pub.KID)
	assert.Regexp(t, reKID, pub.KID)
	der, err := base64.StdEncoding.DecodeString(pub.SPKI)
	require.NoError(t, err)
	parsed, err := x509.ParsePKIXPublicKey(der)
	require.NoError(t, err)
	rsaPub, ok := parsed.(*rsa.PublicKey)
	require.True(t, ok)
	assert.Equal(t, Bits, rsaPub.N.BitLen())
	assert.Equal(t, 65537, rsaPub.E)
}

func TestSealOpen(t *testing.T) {
	value, err := Seal(testKey.Public(), []byte("correct horse"), "mod", "acc1", "per1", "password")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(value, Prefix+testKey.KID()+"."))
	assert.True(t, Valid(value))
	assert.LessOrEqual(t, len(value), MaxValueLen)

	plain, err := Open(testKey, value, "mod", "acc1", "per1", "password")
	require.NoError(t, err)
	assert.Equal(t, "correct horse", string(plain))
}

func TestOpenRefusesAnotherBinding(t *testing.T) {
	value, err := Seal(testKey.Public(), []byte("x"), "mod", "acc1", "per1", "password")
	require.NoError(t, err)
	for name, args := range map[string][4]string{
		"module":  {"other", "acc1", "per1", "password"},
		"account": {"mod", "acc2", "per1", "password"},
		"person":  {"mod", "acc1", "per2", "password"},
		"field":   {"mod", "acc1", "per1", "code"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Open(testKey, value, args[0], args[1], args[2], args[3])
			assert.ErrorIs(t, err, ErrOpen)
		})
	}
}

func TestOpenRefusesAnotherKey(t *testing.T) {
	other, err := NewKeyPair()
	require.NoError(t, err)
	value, err := Seal(other.Public(), []byte("x"), "mod", "acc1", "per1", "password")
	require.NoError(t, err)
	_, err = Open(testKey, value, "mod", "acc1", "per1", "password")
	assert.ErrorIs(t, err, ErrUnknownKey)
}

func TestValid(t *testing.T) {
	ciphertext := base64.RawURLEncoding.EncodeToString(make([]byte, Bits/8))
	assert.True(t, Valid(""), "an empty value clears the field")
	assert.True(t, Valid(Prefix+"kid."+ciphertext))
	for name, value := range map[string]string{
		"plaintext":        "hunter2",
		"no prefix":        "kid." + ciphertext,
		"old version":      "sealed.v0.kid." + ciphertext,
		"no kid":           Prefix + "." + ciphertext,
		"bad kid":          Prefix + "k|d." + ciphertext,
		"no ciphertext":    Prefix + "kid.",
		"padded base64":    Prefix + "kid." + base64.URLEncoding.EncodeToString(make([]byte, Bits/8+1)),
		"short ciphertext": Prefix + "kid." + base64.RawURLEncoding.EncodeToString(make([]byte, 256)),
		"too long":         Prefix + strings.Repeat("k", 64) + "." + ciphertext + strings.Repeat("A", MaxValueLen),
	} {
		assert.False(t, Valid(value), name)
	}
}

func TestSealRefusesBadKeys(t *testing.T) {
	good := testKey.Public()
	for name, mutate := range map[string]func(k *contract.SealKey){
		"alg":    func(k *contract.SealKey) { k.Alg = "RSA-OAEP" },
		"kid":    func(k *contract.SealKey) { k.KID = "a b" },
		"spki":   func(k *contract.SealKey) { k.SPKI = "not base64!" },
		"no key": func(k *contract.SealKey) { k.SPKI = base64.StdEncoding.EncodeToString([]byte("junk")) },
	} {
		t.Run(name, func(t *testing.T) {
			k := good
			mutate(&k)
			_, err := Seal(k, []byte("x"), "mod", "acc1", "per1", "password")
			assert.ErrorIs(t, err, ErrKey)
		})
	}
}
