package core

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The digests of the tests: the SHA-256 of "a" and of "b", made up for the tests, no real app's.
const (
	digestA      = "CA:97:81:12:CA:1B:BD:CA:FA:C2:31:B3:9A:23:DC:4D:A7:86:EF:F8:14:7C:4E:72:B9:80:77:85:AF:EE:48:BB"
	digestAPlain = "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb"
	digestB      = "3E:23:E8:16:00:39:59:4A:33:89:4F:65:64:E1:B1:34:8B:BD:7A:00:88:D4:2C:4A:CB:73:EE:AE:D5:9C:00:9D"
)

func TestParseCertDigests(t *testing.T) {
	got, err := ParseCertDigests(" " + digestAPlain + " , ," + strings.ToLower(digestB) + " ")
	require.NoError(t, err)
	assert.Equal(t, []string{digestA, digestB}, got, "both forms, either case, as Digital Asset Links write them")

	for _, blank := range []string{"", " ", ",", " , "} {
		got, err := ParseCertDigests(blank)
		require.NoError(t, err, blank)
		assert.Empty(t, got, blank)
	}

	for _, bad := range []string{
		digestAPlain[:62],                        // 31 bytes
		digestAPlain + "00",                      // 33 bytes
		strings.ReplaceAll(digestA, ":", "-"),    // another separator
		strings.Replace(digestA, ":", "", 1),     // a pair missing its colon
		"G" + digestAPlain[1:],                   // not hexadecimal
		"sha256/" + digestAPlain,                 // a prefix
		digestA + ":",                            // a colon at the end
		strings.Replace(digestA, "CA", "C A", 1), // a space inside
	} {
		_, err := ParseCertDigests(digestB + "," + bad)
		require.ErrorContains(t, err, "not a SHA-256 certificate digest", bad)
	}

	_, err = ParseCertDigests(digestA + "," + digestAPlain)
	require.ErrorContains(t, err, "twice", "the same digest in both forms")

	var many []string
	for i := range 11 {
		many = append(many, strings.Repeat(string("0123456789a"[i]), 64))
	}
	_, err = ParseCertDigests(strings.Join(many[:10], ","))
	require.NoError(t, err)
	_, err = ParseCertDigests(strings.Join(many, ","))
	require.ErrorContains(t, err, "more than 10")
}

func TestAndroidAppOn(t *testing.T) {
	assert.False(t, AndroidApp{}.On())
	assert.False(t, AndroidApp{Package: "org.example.familyapp"}.On(), "no digest")
	assert.False(t, AndroidApp{CertDigests: []string{digestA}}.On(), "no applicationId")
	assert.True(t, AndroidApp{Package: "org.example.familyapp", CertDigests: []string{digestA}}.On())
}
