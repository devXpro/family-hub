package sealed

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testdataKey is the committed TEST-ONLY key pair (testdata/test-key.json) and its SPKI as committed.
func testdataKey(t *testing.T) (*KeyPair, string) {
	t.Helper()
	var key struct {
		KID   string `json:"kid"`
		SPKI  string `json:"spki"`
		PKCS8 string `json:"pkcs8"`
	}
	raw, err := os.ReadFile("testdata/test-key.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &key))
	der, err := base64.StdEncoding.DecodeString(key.PKCS8)
	require.NoError(t, err)
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	require.NoError(t, err)
	priv, ok := parsed.(*rsa.PrivateKey)
	require.True(t, ok)
	return &KeyPair{kid: key.KID, priv: priv}, key.SPKI
}

// vector is a value sealed to the test key by another implementation (testdata/*-vector.json).
type vector struct {
	Module, Account, Person, Field, KID, Plaintext, Value string
}

func parseVector(t *testing.T, raw []byte) vector {
	t.Helper()
	var vec vector
	require.NoError(t, json.Unmarshal(raw, &vec))
	return vec
}

// TestWebCryptoVector opens a value sealed by WebCrypto (testdata/webcrypto-seal.mjs, the calls the web app makes)
// with the committed TEST-ONLY key: Go and the browser agree on the key format, the padding, the label and the
// sealed form.
func TestWebCryptoVector(t *testing.T) {
	k, spki := testdataKey(t)
	raw, err := os.ReadFile("testdata/webcrypto-vector.json")
	require.NoError(t, err)
	vec := parseVector(t, raw)

	assert.Equal(t, spki, k.Public().SPKI, "Go publishes the SPKI WebCrypto imported")
	require.NoError(t, CheckKey(k.Public()))
	assert.True(t, Valid(vec.Value))
	assert.Equal(t, k.KID(), vec.KID)

	plain, err := Open(k, vec.Value, vec.Module, vec.Account, vec.Person, vec.Field)
	require.NoError(t, err)
	assert.Equal(t, vec.Plaintext, string(plain))

	_, err = Open(k, vec.Value, vec.Module, vec.Account, vec.Person, "code")
	require.ErrorIs(t, err, ErrOpen, "the label binds the field")
	_, err = Open(k, vec.Value, vec.Module, vec.Account, "per_other", vec.Field)
	require.ErrorIs(t, err, ErrOpen, "and the person")
}
