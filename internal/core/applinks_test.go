package core

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseAppleAppIDs(t *testing.T) {
	ids, err := ParseAppleAppIDs(" ABCDE12345.com.example.familyhub, ,Z9Y8X7W6V5.org.example.hub-beta ")
	require.NoError(t, err)
	assert.Equal(t, []string{"ABCDE12345.com.example.familyhub", "Z9Y8X7W6V5.org.example.hub-beta"}, ids)

	for _, blank := range []string{"", " ", ",", " , "} {
		ids, err := ParseAppleAppIDs(blank)
		require.NoError(t, err, blank)
		assert.Empty(t, ids, blank)
	}
	ids, err = ParseAppleAppIDs("ABCDE12345.app")
	require.NoError(t, err)
	assert.Equal(t, []string{"ABCDE12345.app"}, ids, "a bundle id of one part is Apple's to judge")

	for _, bad := range []string{
		"com.example.familyhub",                  // no Team ID
		"ABCDE12345",                             // no bundle id
		"ABCDE12345.",                            // an empty bundle id
		"abcde12345.com.example.familyhub",       // the Team ID is upper case
		"ABCDE1234.com.example.familyhub",        // 9 characters
		"ABCDE123456.com.example.familyhub",      // 11 characters
		"ABCDE12345.com..example",                // an empty part
		"ABCDE12345.com.example.family hub",      // a space
		"ABCDE12345.com.example.family_hub",      // "_" is not allowed in a bundle id
		"ABCDE12345.com.example/familyhub",       // a slash
		"ABCDE12345.com.example.familyhub\"",     // a quote
		"ABCDE12345." + strings.Repeat("a", 156), // longer than App Store Connect takes
	} {
		_, err := ParseAppleAppIDs("ABCDE12345.com.example.ok," + bad)
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), "<TEAMID>.<bundle id>", bad)
	}
	_, err = ParseAppleAppIDs("ABCDE12345.com.example.app,ABCDE12345.com.example.app")
	require.ErrorContains(t, err, `has "ABCDE12345.com.example.app" twice`)
}

func TestCheckAppScheme(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"", ""},
		{"\t", ""},
		{"familyhub", "familyhub"},
		{"\tfamilyhub\n", "familyhub"},
		{"com.example.hub", "com.example.hub"},
		{"x-hub+v2", "x-hub+v2"},
		{strings.Repeat("a", 64), strings.Repeat("a", 64)},
	} {
		got, err := CheckAppScheme(tt.in)
		require.NoError(t, err, tt.in)
		assert.Equal(t, tt.want, got, tt.in)
	}
	for _, bad := range []string{
		"FamilyHub", "familyhub://", "familyhub:", "1hub", "-hub", "family hub", "family_hub", "hub/x",
		strings.Repeat("a", 65),
	} {
		_, err := CheckAppScheme(bad)
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), "is not a URI scheme", bad)
	}
	for _, reserved := range []string{"http", "https", "javascript", "data", "file", "mailto", "tel", "sms", "blob",
		"about", "vbscript", "itms-apps"} {
		_, err := CheckAppScheme(reserved)
		require.Error(t, err, reserved)
		assert.Contains(t, err.Error(), "handles itself", reserved)
	}
}

func TestCheckAppName(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"AI Family Hub", "AI Family Hub"},
		{"  Family Hub  ", "Family Hub"},
		{"Семейный хаб", "Семейный хаб"},
		{strings.Repeat("я", 40), strings.Repeat("я", 40)},
		{"a", "a"},
		{"", ""},
		{" \t", ""},
	} {
		got, err := CheckAppName(tt.in)
		require.NoError(t, err, tt.in)
		assert.Equal(t, tt.want, got, tt.in)
	}
	for _, bad := range []string{
		strings.Repeat("я", 41), "Hub/App", "Hub: App", "me@hub", "<b>Hub</b>", "Hub>", "a\nb", "a\x00b",
	} {
		_, err := CheckAppName(bad)
		assert.Error(t, err, bad)
	}
}

func TestCheckAppStoreURL(t *testing.T) {
	for _, tt := range []struct{ in, id string }{
		{"https://apps.apple.com/app/id1234567890", "1234567890"},
		{"\thttps://apps.apple.com/app/id1234567890\n", "1234567890"},
		{"https://apps.apple.com/us/app/ai-family-hub/id1234567890", "1234567890"},
		{"https://apps.apple.com/pl/app/id42?l=pl", "42"},
		{"https://apps.apple.com/app/id1234567890/", "1234567890"},
	} {
		got, err := CheckAppStoreURL(tt.in)
		require.NoError(t, err, tt.in)
		assert.Equal(t, strings.TrimSpace(tt.in), got, tt.in)
		assert.Equal(t, tt.id, AppLinks{AppStoreURL: got}.AppStoreID(), tt.in)
	}
	got, err := CheckAppStoreURL("\t")
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Empty(t, AppLinks{}.AppStoreID())

	for _, bad := range []string{
		"http://apps.apple.com/app/id1234567890",          // not https
		"https://apps.example.com/app/id1234567890",       // another host
		"https://apps.apple.com.example.com/app/id1",      // a look-alike host
		"https://apps.apple.com:8443/app/id1234567890",    // a port
		"https://user@apps.apple.com/app/id1234567890",    // credentials
		"https://apps.apple.com/app/id1234567890#reviews", // a fragment
		"https://apps.apple.com/app/ai-family-hub",        // no id
		"https://apps.apple.com/app/idabc",                // not a number
		"https://apps.apple.com/",                         // nothing
		"apps.apple.com/app/id1234567890",                 // no scheme
		"https://apps.apple.com/app/id1?x=" + strings.Repeat("a", 512),
	} {
		_, err := CheckAppStoreURL(bad)
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), "is not an App Store URL", bad)
	}
}
