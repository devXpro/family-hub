package sealed

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSwiftVector opens a value sealed by the iPhone app's own code (HubKit's Sealed.seal, which writes out the
// EME-OAEP encoding itself and takes raw RSA from Security.framework; made by
// ios/HubKit/Tests/HubKitTests/Sealed/SealedVectorTests.swift) with the committed TEST-ONLY key: Go and the app
// agree on the key format, the padding, the label and the sealed form.
func TestSwiftVector(t *testing.T) {
	k, _ := testdataKey(t)
	raw, err := os.ReadFile("testdata/swift-vector.json")
	require.NoError(t, err)
	vec := parseVector(t, raw)

	assert.True(t, Valid(vec.Value))
	assert.Equal(t, k.KID(), vec.KID)

	plain, err := Open(k, vec.Value, vec.Module, vec.Account, vec.Person, vec.Field)
	require.NoError(t, err)
	assert.Equal(t, vec.Plaintext, string(plain))

	for name, binding := range map[string][4]string{
		"module":  {"notes", vec.Account, vec.Person, vec.Field},
		"account": {vec.Module, "acc_other", vec.Person, vec.Field},
		"person":  {vec.Module, vec.Account, "per_other", vec.Field},
		"field":   {vec.Module, vec.Account, vec.Person, "code"},
	} {
		_, err := Open(k, vec.Value, binding[0], binding[1], binding[2], binding[3])
		require.ErrorIs(t, err, ErrOpen, "the label binds the %s", name)
	}
}
