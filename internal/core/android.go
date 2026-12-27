package core

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// AndroidApp is the hub's Android app: its applicationId (FH_APP_BUNDLES android:<applicationId>) and the SHA-256
// digests of the certificates it is signed with (FH_APP_ANDROID_CERT_DIGESTS). The zero value is none. Only with both
// does the hub serve the app as it serves the iPhone app: app connect with Android Key Attestation, checked against
// Google's revocation list, /.well-known/assetlinks.json and the web's "Open in the app" on Android
// (docs/INSTALL.md, "The Android app").
type AndroidApp struct {
	// Package is the applicationId, e.g. "org.example.familyapp".
	Package string
	// CertDigests are the signing certificates' SHA-256 digests as Digital Asset Links write them: 32 pairs of
	// upper-case hexadecimal digits separated by colons.
	CertDigests []string
}

// On reports whether the app is set: an applicationId and at least one digest.
func (a AndroidApp) On() bool { return a.Package != "" && len(a.CertDigests) > 0 }

// maxCertDigests bounds FH_APP_ANDROID_CERT_DIGESTS: an app is signed with one certificate, two while its signing key
// rotates, and an operator may add the upload key's; Android's attestation names at most 10.
const maxCertDigests = 10

// ParseCertDigests reads FH_APP_ANDROID_CERT_DIGESTS: SHA-256 digests separated by ",", each 64 hexadecimal digits or
// 32 pairs separated by colons, either case, as `apksigner verify --print-certs` and the Play Console ("App integrity")
// print them. It returns them as 32 upper-case pairs separated by colons. Blank is none.
func ParseCertDigests(s string) ([]string, error) {
	var out []string
	for _, raw := range splitList(s) {
		d, ok := certDigest(raw)
		switch {
		case !ok:
			return nil, fmt.Errorf("has %q, which is not a SHA-256 certificate digest (64 hexadecimal digits, "+
				"optionally in pairs separated by colons)", raw)
		case slices.Contains(out, d):
			return nil, fmt.Errorf("has %q twice", raw)
		case len(out) == maxCertDigests:
			return nil, fmt.Errorf("has more than %d digests", maxCertDigests)
		}
		out = append(out, d)
	}
	return out, nil
}

// certDigest is s as 32 upper-case pairs separated by colons, when s is a SHA-256 in one of the two forms.
func certDigest(s string) (string, bool) {
	if len(s) == 32*3-1 {
		for i := 2; i < len(s); i += 3 {
			if s[i] != ':' {
				return "", false
			}
		}
		s = strings.ReplaceAll(s, ":", "")
	}
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		return "", false
	}
	pairs := make([]string, len(b))
	for i, c := range b {
		pairs[i] = fmt.Sprintf("%02X", c)
	}
	return strings.Join(pairs, ":"), true
}
