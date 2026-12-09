package notify

// Regression tests of the SR1 security review: each fails before its fix and passes after.

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

// TestSR1HTMLEscapingKeepsTheSizeBudget (SR1-10): an alert within every limit of the contract fits Apple's 4 KiB,
// although its texts are full of '<', '>' and '&', which json.Marshal would write in six bytes each.
func TestSR1HTMLEscapingKeepsTheSizeBudget(t *testing.T) {
	url := "https://shop.example/?" + strings.Repeat("&", contract.ItemMaxURLBytes-len("https://shop.example/?"))
	require.True(t, httpsURL(url), "the hub takes the URL")
	p := Plain{V: 1, Hub: "https://hub.example.com", Kind: contract.NotifyAlert, ID: "ntf_aaaaaaaaaaaaaaaa",
		Module: "shop", ModuleName: "Shop", Title: strings.Repeat("<", 100), Subtitle: strings.Repeat(">", 100),
		Body: "short", URL: url}
	key := make([]byte, 32)
	b, err := buildPayload(p, pushrelay.PushAlert, sealTarget{key: key, bundle: iosApp, device: "dAlice-iPhone-000001"})
	require.NoError(t, err)
	assert.LessOrEqual(t, len(b), 4096)
	got, _ := openPayload(t, key, iosApp, "dAlice-iPhone-000001", b)
	assert.Equal(t, p, got, "nothing had to be shortened")
}

// TestPayloadWorstCaseFits (SR1-10): every field at the longest the contract and the hub allow, in the characters that
// cost the most bytes once in JSON, still fits both pushes: only body and speech are shortened.
func TestPayloadWorstCaseFits(t *testing.T) {
	const (
		four = "🙂"      // four bytes of UTF-8, never escaped
		sep  = "\u2028" // escaped as \u2028 (six bytes); only in the module's name, which the hub does not clean
	)
	hub := "https://" + strings.Repeat("h", 100) + ".example.com"
	device := strings.Repeat("d", 64)
	key := make([]byte, 32)
	url := "https://example.com/?" + strings.Repeat("&<>'", (contract.ItemMaxURLBytes-21)/4)
	require.True(t, httpsURL(url))
	for _, worst := range []struct {
		name, pushType string
		p              Plain
	}{
		{"alert", pushrelay.PushAlert, Plain{V: 1, Hub: hub, Kind: contract.NotifyAlert, ID: "ntf_aaaaaaaaaaaaaaaa",
			Module: strings.Repeat("m", 31), ModuleName: strings.Repeat(sep, 40), Title: strings.Repeat(four, 100),
			Subtitle: strings.Repeat(four, 100), Body: strings.Repeat(four, 500), URL: url, Urgent: true,
			T0: 1765357200000}},
		{"call", pushrelay.PushVoIP, Plain{V: 1, Hub: hub, Kind: contract.NotifyCall, ID: "ntf_aaaaaaaaaaaaaaaa",
			Module: strings.Repeat("m", 31), ModuleName: strings.Repeat(sep, 40), Title: strings.Repeat(four, 100),
			Subtitle: strings.Repeat(four, 100), Body: strings.Repeat("\"\n", 250),
			Speech: strings.Repeat(four, 500), T0: 1765357200000, Exp: 1765357260000,
			Cap: strings.Repeat("c", 43), API: hub + PublicPrefix}},
	} {
		b, err := buildPayload(worst.p, worst.pushType, sealTarget{key: key, bundle: iosApp, device: device})
		require.NoError(t, err, worst.name)
		assert.LessOrEqual(t, len(b), pushrelay.MaxPayload[worst.pushType], worst.name)
		got, _ := openPayload(t, key, iosApp, device, b)
		assert.Equal(t, worst.p.Title, got.Title, worst.name)
		assert.Equal(t, worst.p.Subtitle, got.Subtitle, worst.name)
		assert.Equal(t, worst.p.URL, got.URL, worst.name)
		assert.Equal(t, worst.p.ModuleName, got.ModuleName, worst.name)
	}
}

// TestSR1IntakeCleansTexts (SR1-11): control and format characters (bidi overrides, invisible marks) are stripped
// from an item's texts when the hub takes it; the joiners of emoji stay, and "\n" stays in body and speech only. A URL
// that holds such a character is refused.
func TestSR1IntakeCleansTexts(t *testing.T) {
	e := newEnv(t)
	it := e.item("a1", contract.NotifyAlert, alice)
	it.Title = "Sch\u202eool\u200b \u2066notes\u2069\x07\n👨\u200d👩\u200d👧"
	it.Subtitle = "a\tb\u00ad\ufeff"
	it.Body = "line 1\r\nline 2\u2028line 3\U000E0041"
	ids := e.take(it)
	got := e.st.item(t, ids[0])
	assert.Equal(t, "School notes 👨\u200d👩\u200d👧", got.Title)
	assert.Equal(t, "a b", got.Subtitle)
	assert.Equal(t, "line 1\nline 2\nline 3", got.Body)
	assert.Nil(t, got.Result, "taken, not refused")

	call := e.item("c1", contract.NotifyCall, alice)
	call.Speech = "say\u200fit\nnow"
	got = e.st.item(t, e.take(call)[0])
	assert.Equal(t, "sayit\nnow", got.Speech)

	for i, bad := range []string{"https://example.com/\u202eexe.txt", "https://example.com/a\"b",
		"https://example.com/a\\b", "https://example.com/\u2028"} {
		u := e.item("u"+string(rune('0'+i)), contract.NotifyAlert, alice)
		u.URL = bad
		got := e.st.item(t, e.take(u)[0])
		require.NotNil(t, got.Result, bad)
		assert.Equal(t, contract.RefusedInvalid, got.Result.Reason, bad)
	}

	empty := e.item("e1", contract.NotifyAlert, alice)
	empty.Title = "\u202e\u200b"
	got = e.st.item(t, e.take(empty)[0])
	require.NotNil(t, got.Result)
	assert.Equal(t, contract.RefusedInvalid, got.Result.Reason, "nothing left of the title")
}
