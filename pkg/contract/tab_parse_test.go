package contract

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const goodTab = `{
  "version": 1,
  "title": "Notes",
  "sections": [
    {"id": "mine", "title": "Mine", "footer": "Swipe to delete", "rows": [
      {"id": "n1", "title": "Milk", "subtitle": "two liters", "detail": "today", "emoji": "🥛",
       "badge": {"text": "new", "tone": "accent"}, "url": "https://example.com/n/1",
       "actions": [{"id": "delete", "title": "Delete", "style": "destructive", "confirm": "Delete it?"}]},
      {"id": "n2", "title": "Bread"}
    ]},
    {"id": "empty-one", "rows": []}
  ],
  "empty": {"title": "Nothing", "text": "Add a note"},
  "refresh_after": 60,
  "future_field": {"a": 1}
}`

func TestParseTabDocumentAccepts(t *testing.T) {
	doc, err := ParseTabDocument([]byte(goodTab))
	require.NoError(t, err)
	assert.Equal(t, "Notes", doc.Title)
	require.Len(t, doc.Sections, 2)
	assert.Equal(t, "🥛", doc.Sections[0].Rows[0].Emoji)
	assert.Equal(t, "destructive", doc.Sections[0].Rows[0].Actions[0].Style)
	assert.Equal(t, 60, doc.RefreshAfter)

	doc, err = ParseTabDocument([]byte(`{"version":1,"sections":[]}`))
	require.NoError(t, err, "a document with nothing in it is fine")
	assert.Empty(t, doc.Sections)
	_, err = ParseTabDocument([]byte(`{"version":1}`))
	require.NoError(t, err)
}

// mutate parses goodTab into a generic map, lets f change it and encodes it again.
func mutate(t *testing.T, f func(doc map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal([]byte(goodTab), &doc))
	f(doc)
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	return raw
}

func row0(doc map[string]any) map[string]any {
	return doc["sections"].([]any)[0].(map[string]any)["rows"].([]any)[0].(map[string]any)
}

func TestParseTabDocumentRefuses(t *testing.T) {
	tests := []struct {
		name string
		raw  func(t *testing.T) []byte
		rule string
		path string
	}{
		{"not json", func(*testing.T) []byte { return []byte(`{"version":`) }, TabRuleJSON, ""},
		{"trailing data", func(*testing.T) []byte { return []byte(`{"version":1} {}`) }, TabRuleJSON, ""},
		{"an array", func(*testing.T) []byte { return []byte(`[]`) }, TabRuleJSON, ""},
		{"version as text", func(*testing.T) []byte { return []byte(`{"version":"1"}`) }, TabRuleJSON, ""},
		{"empty", func(*testing.T) []byte { return nil }, TabRuleJSON, ""},
		{"too big", func(*testing.T) []byte {
			return []byte(`{"version":1,"title":"` + strings.Repeat("a", TabMaxDocumentBytes) + `"}`)
		}, TabRuleSize, ""},
		{"no version", func(*testing.T) []byte { return []byte(`{"sections":[]}`) }, TabRuleVersion, "version"},
		{"version 2", func(*testing.T) []byte { return []byte(`{"version":2}`) }, TabRuleVersion, "version"},
		{"title too long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { d["title"] = strings.Repeat("é", TabMaxText+1) })
		}, TabRuleLength, "title"},
		{"too many sections", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				var s []any
				for i := range TabMaxSections + 1 {
					s = append(s, map[string]any{"id": fmt.Sprint("s", i)})
				}
				d["sections"] = s
			})
		}, TabRuleCount, "sections"},
		{"too many rows", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				mk := func(n int) []any {
					var rows []any
					for i := range n {
						rows = append(rows, map[string]any{"id": fmt.Sprint("r", i), "title": "x"})
					}
					return rows
				}
				d["sections"] = []any{
					map[string]any{"id": "a", "rows": mk(300)},
					map[string]any{"id": "b", "rows": mk(TabMaxRows - 299)},
				}
			})
		}, TabRuleCount, "sections[1].rows"},
		{"too many actions", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				var a []any
				for i := range TabMaxActions + 1 {
					a = append(a, map[string]any{"id": fmt.Sprint("a", i), "title": "x"})
				}
				row0(d)["actions"] = a
			})
		}, TabRuleCount, "sections[0].rows[0].actions"},
		{"section id empty", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { d["sections"].([]any)[0].(map[string]any)["id"] = "" })
		}, TabRuleID, "sections[0].id"},
		{"section id bad", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { d["sections"].([]any)[1].(map[string]any)["id"] = "has space" })
		}, TabRuleID, "sections[1].id"},
		{"section id long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				d["sections"].([]any)[1].(map[string]any)["id"] = strings.Repeat("a", TabMaxIDLen+1)
			})
		}, TabRuleID, "sections[1].id"},
		{"section id twice", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { d["sections"].([]any)[1].(map[string]any)["id"] = "mine" })
		}, TabRuleDuplicate, "sections[1].id"},
		{"row id twice", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				d["sections"].([]any)[0].(map[string]any)["rows"].([]any)[1].(map[string]any)["id"] = "n1"
			})
		}, TabRuleDuplicate, "sections[0].rows[1].id"},
		{"action id twice", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				row0(d)["actions"] = []any{
					map[string]any{"id": "a", "title": "x"}, map[string]any{"id": "a", "title": "y"},
				}
			})
		}, TabRuleDuplicate, "sections[0].rows[0].actions[1].id"},
		{"row title empty", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["title"] = "" })
		}, TabRuleLength, "sections[0].rows[0].title"},
		{"row title blank after control characters", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["title"] = " \u0007\u0000 " })
		}, TabRuleLength, "sections[0].rows[0].title"},
		{"row title long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["title"] = strings.Repeat("x", TabMaxText+1) })
		}, TabRuleLength, "sections[0].rows[0].title"},
		{"subtitle long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["subtitle"] = strings.Repeat("x", TabMaxSubtitle+1) })
		}, TabRuleLength, "sections[0].rows[0].subtitle"},
		{"detail long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["detail"] = strings.Repeat("x", TabMaxDetail+1) })
		}, TabRuleLength, "sections[0].rows[0].detail"},
		{"footer long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				d["sections"].([]any)[0].(map[string]any)["footer"] = strings.Repeat("x", TabMaxFooter+1)
			})
		}, TabRuleLength, "sections[0].footer"},
		{"section title long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				d["sections"].([]any)[0].(map[string]any)["title"] = strings.Repeat("x", TabMaxText+1)
			})
		}, TabRuleLength, "sections[0].title"},
		{"empty title missing", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { d["empty"] = map[string]any{"text": "x"} })
		}, TabRuleLength, "empty.title"},
		{"empty text long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				d["empty"] = map[string]any{"title": "x", "text": strings.Repeat("x", TabMaxSubtitle+1)}
			})
		}, TabRuleLength, "empty.text"},
		{"badge text empty", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["badge"] = map[string]any{"text": ""} })
		}, TabRuleLength, "sections[0].rows[0].badge.text"},
		{"badge text long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["badge"] = map[string]any{"text": strings.Repeat("x", TabMaxBadge+1)} })
		}, TabRuleLength, "sections[0].rows[0].badge.text"},
		{"badge tone", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["badge"] = map[string]any{"text": "x", "tone": "pink"} })
		}, TabRuleTone, "sections[0].rows[0].badge.tone"},
		{"action title empty", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["actions"] = []any{map[string]any{"id": "a", "title": ""}} })
		}, TabRuleLength, "sections[0].rows[0].actions[0].title"},
		{"action title long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				row0(d)["actions"] = []any{map[string]any{"id": "a", "title": strings.Repeat("x", TabMaxActionTitle+1)}}
			})
		}, TabRuleLength, "sections[0].rows[0].actions[0].title"},
		{"action confirm long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				row0(d)["actions"] = []any{map[string]any{"id": "a", "title": "x", "confirm": strings.Repeat("x", TabMaxConfirm+1)}}
			})
		}, TabRuleLength, "sections[0].rows[0].actions[0].confirm"},
		{"action style", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) {
				row0(d)["actions"] = []any{map[string]any{"id": "a", "title": "x", "style": "loud"}}
			})
		}, TabRuleStyle, "sections[0].rows[0].actions[0].style"},
		{"refresh too soon", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { d["refresh_after"] = TabRefreshMin - 1 })
		}, TabRuleRefreshAfter, "refresh_after"},
		{"refresh too late", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { d["refresh_after"] = TabRefreshMax + 1 })
		}, TabRuleRefreshAfter, "refresh_after"},
		{"refresh negative", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { d["refresh_after"] = -1 })
		}, TabRuleRefreshAfter, "refresh_after"},
		{"emoji too long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["emoji"] = "🥛🥛🥛🥛🥛" })
		}, TabRuleEmoji, "sections[0].rows[0].emoji"},
		{"emoji with ASCII", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["emoji"] = "a" })
		}, TabRuleEmoji, "sections[0].rows[0].emoji"},
		{"emoji with a space", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["emoji"] = "🥛 " })
		}, TabRuleEmoji, "sections[0].rows[0].emoji"},
		{"emoji with a C1 control", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["emoji"] = "🥛\u0085" })
		}, TabRuleEmoji, "sections[0].rows[0].emoji"},
		{"url http", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "http://example.com/" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url javascript", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "javascript:alert(1)" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url relative", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "/notes/1" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url without a host", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "https:///x" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url opaque", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "https:example.com" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url with credentials", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "https://example.com@evil.example/" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url with a space", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "https://example.com/a b" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url with a newline", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "https://example.com/\n" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url with a Unicode host", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "https://ex\u0430mple.com/" }) // a Cyrillic look-alike of "a"
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url with a percent-encoded Unicode host", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "https://%C3%A9xample.com/" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url with a zero-width space in the host", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "https://exa\u200bmple.com/" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"url with an ideographic full stop in the host", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "https://example.com\u3002evil/" })
		}, TabRuleURL, "sections[0].rows[0].url"},
		{"emoji with a bidi override", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["emoji"] = "🥛\u202e" })
		}, TabRuleEmoji, "sections[0].rows[0].emoji"},
		{"url too long", func(t *testing.T) []byte {
			return mutate(t, func(d map[string]any) { row0(d)["url"] = "https://example.com/" + strings.Repeat("a", TabMaxURLBytes) })
		}, TabRuleURL, "sections[0].rows[0].url"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseTabDocument(tt.raw(t))
			var te *TabError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tt.rule, te.Rule)
			assert.Equal(t, tt.path, te.Path)
			assert.NotEmpty(t, te.Msg)
			assert.Contains(t, err.Error(), tt.rule, "the error names the rule")
		})
	}
}

func TestParseTabDocumentLimitsAreInclusive(t *testing.T) {
	raw := mutate(t, func(d map[string]any) { row0(d)["emoji"] = "👨‍👩‍👧‍👦" })
	_, err := ParseTabDocument(raw)
	var te *TabError
	require.ErrorAs(t, err, &te)
	assert.Equal(t, TabRuleEmoji, te.Rule, "a ZWJ family is 25 bytes: above the 16 of the contract")

	raw = mutate(t, func(d map[string]any) {
		d["title"] = strings.Repeat("é", TabMaxText)
		row := row0(d)
		row["title"] = strings.Repeat("😀", TabMaxText)
		row["subtitle"] = strings.Repeat("x", TabMaxSubtitle)
		row["detail"] = strings.Repeat("x", TabMaxDetail)
		row["url"] = "https://example.com/" + strings.Repeat("a", TabMaxURLBytes-len("https://example.com/"))
		row["emoji"] = "👩‍🚀" // 11 bytes
		row["badge"] = map[string]any{"text": strings.Repeat("x", TabMaxBadge)}
		d["refresh_after"] = TabRefreshMax
	})
	doc, err := ParseTabDocument(raw)
	require.NoError(t, err)
	assert.Equal(t, "👩‍🚀", doc.Sections[0].Rows[0].Emoji)
	assert.Equal(t, TabMaxText, utf8.RuneCountInString(doc.Sections[0].Rows[0].Title), "lengths count code points, not bytes")
}

// TestParseTabDocumentAcceptsPunycodeHosts: the host of a URL is ASCII; an internationalized name comes as punycode,
// and a path or query may hold anything a URL may.
func TestParseTabDocumentAcceptsPunycodeHosts(t *testing.T) {
	for _, u := range []string{"https://xn--xample-9ua.com/", "https://xn--e1afmkfd.xn--p1ai/path", "https://[2001:db8::1]/x",
		"https://example.com/caf%C3%A9?q=é", "https://192.0.2.1:8443/"} {
		raw := mutate(t, func(d map[string]any) { row0(d)["url"] = u })
		doc, err := ParseTabDocument(raw)
		require.NoError(t, err, u)
		assert.Equal(t, u, doc.Sections[0].Rows[0].URL)
	}
}

// TestParseTabDocumentCleansFormatCharacters (SR1-15): the Unicode format characters (Cf) are removed from every text
// as the control characters are: bidirectional controls would reorder what a person reads, and zero-width ones make
// one text look like another. The emoji field keeps the ZWJ of its sequences.
func TestParseTabDocumentCleansFormatCharacters(t *testing.T) {
	raw := mutate(t, func(d map[string]any) {
		d["title"] = "No\u200btes\u202e"
		row := row0(d)
		row["title"] = "pay \u202eelpmaxe\u202c now\u2066\u2069\u200f\u061c"
		row["subtitle"] = "a\u00adb\u2060c\ufeffd\U000e0067"
		row["detail"] = "keep\nthe line"
		row["emoji"] = "👩‍🚀"
		row["badge"] = map[string]any{"text": "ne\u200ew"}
		row["actions"] = []any{map[string]any{"id": "a", "title": "Do\u202e it", "confirm": "Sure\u2060?"}}
	})
	doc, err := ParseTabDocument(raw)
	require.NoError(t, err)
	r := doc.Sections[0].Rows[0]
	assert.Equal(t, "Notes", doc.Title)
	assert.Equal(t, "pay elpmaxe now", r.Title)
	assert.Equal(t, "abcd", r.Subtitle)
	assert.Equal(t, "keep\nthe line", r.Detail)
	assert.Equal(t, "👩‍🚀", r.Emoji)
	assert.Equal(t, "new", r.Badge.Text)
	assert.Equal(t, "Do it", r.Actions[0].Title)
	assert.Equal(t, "Sure?", r.Actions[0].Confirm)

	assert.Equal(t, "a\nb", CleanTabText("a\u200b\n\u202eb"))
	// The joiners stay: they join emoji and Persian and Indic letters, and reorder or hide nothing.
	assert.Equal(t, "👨\u200d👩\u200d👧 é می\u200cخواهم", CleanTabText("👨\u200d👩\u200d👧 é می\u200cخواهم"))
	res, err := ParseTabActionResult([]byte(`{"toast":"Do\u202ene\u200b"}`))
	require.NoError(t, err)
	assert.Equal(t, "Done", res.Toast)
}

func TestParseTabDocumentCleansControlCharacters(t *testing.T) {
	raw := mutate(t, func(d map[string]any) {
		d["title"] = "Not\u0000es\u0007"
		row := row0(d)
		row["title"] = "Line one\nline two\r\ttab\u007f\u0085\u009f end"
		row["subtitle"] = "\u001b[31mred\u001b[0m"
	})
	doc, err := ParseTabDocument(raw)
	require.NoError(t, err)
	assert.Equal(t, "Notes", doc.Title)
	assert.Equal(t, "Line one\nline twotab end", doc.Sections[0].Rows[0].Title)
	assert.Equal(t, "[31mred[0m", doc.Sections[0].Rows[0].Subtitle)

	// Lengths count what is left after the cleaning.
	raw = mutate(t, func(d map[string]any) {
		row0(d)["detail"] = strings.Repeat("x\u0000", TabMaxDetail)
	})
	doc, err = ParseTabDocument(raw)
	require.NoError(t, err)
	assert.Len(t, doc.Sections[0].Rows[0].Detail, TabMaxDetail)
}

func TestParseTabDocumentIgnoresUnknownFields(t *testing.T) {
	doc, err := ParseTabDocument([]byte(`{"version":1,"x":{"deep":[1,2]},"sections":[{"id":"a","y":1,"rows":[{"id":"r","title":"t","z":true,
		"badge":{"text":"b","w":1},"actions":[{"id":"a","title":"t","v":1}]}]}],"empty":{"title":"e","u":1}}`))
	require.NoError(t, err)
	assert.Equal(t, "t", doc.Sections[0].Rows[0].Title)
}

func TestTabErrorNeverEchoesContent(t *testing.T) {
	const secret = "TOPSECRET-4711"
	raws := []string{
		`{"version":1,"title":"` + secret + strings.Repeat("x", TabMaxText) + `"}`,
		`{"version":1,"sections":[{"id":"` + secret + ` bad","rows":[]}]}`,
		`{"version":1,"sections":[{"id":"a","rows":[{"id":"r","title":"t","url":"http://` + secret + `/"}]}]}`,
		`{"version":1,"sections":[{"id":"a","rows":[{"id":"r","title":"t","badge":{"text":"x","tone":"` + secret + `"}}]}]}`,
		`{"version":1,"sections":[{"id":"a","rows":[{"id":"r","title":"t","emoji":"` + secret + `"}]}]}`,
		`{"version":"` + secret + `"}`,
		`{"version":1,"x":"` + secret + `"`,
		`{"version":1,"sections":[{"id":"a","rows":[{"id":"r","title":"t","actions":[{"id":"a","title":"x","style":"` + secret + `"}]}]}]}`,
	}
	for _, raw := range raws {
		_, err := ParseTabDocument([]byte(raw))
		require.Error(t, err)
		assert.NotContains(t, err.Error(), secret)
	}
}

func TestParseTabActionResult(t *testing.T) {
	res, err := ParseTabActionResult([]byte(`{}`))
	require.NoError(t, err, "nothing at all: the hub loads the tab again")
	assert.Nil(t, res.Document)

	res, err = ParseTabActionResult([]byte(`{"toast":"Del\u0000eted","document":` + goodTab + `,"other":1}`))
	require.NoError(t, err)
	assert.Equal(t, "Deleted", res.Toast)
	require.NotNil(t, res.Document)
	assert.Equal(t, "Notes", res.Document.Title)

	res, err = ParseTabActionResult([]byte(`{"toast":"x","document":null}`))
	require.NoError(t, err)
	assert.Nil(t, res.Document)

	tests := []struct {
		name, raw, rule, path string
	}{
		{"not json", `nope`, TabRuleJSON, ""},
		{"toast long", `{"toast":"` + strings.Repeat("x", TabMaxToast+1) + `"}`, TabRuleLength, "toast"},
		{"bad document", `{"document":{"version":2}}`, TabRuleVersion, "document.version"},
		{"bad row", `{"document":{"version":1,"sections":[{"id":"a","rows":[{"id":"r","title":""}]}]}}`, TabRuleLength,
			"document.sections[0].rows[0].title"},
		{"too big", `{"toast":"` + strings.Repeat("x", TabMaxDocumentBytes) + `"}`, TabRuleSize, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseTabActionResult([]byte(tt.raw))
			var te *TabError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tt.rule, te.Rule)
			assert.Equal(t, tt.path, te.Path)
		})
	}
}

// FuzzParseTabDocument checks that no input panics, and that what is accepted obeys the rules of the contract and
// survives a second round through the parser unchanged (as JSON: nil and empty lists are the same).
func FuzzParseTabDocument(f *testing.F) {
	f.Add([]byte(goodTab))
	f.Add([]byte(`{"version":1}`))
	f.Add([]byte(`{"version":1,"sections":[{"id":"a","rows":[{"id":"r","title":"t\u0000","emoji":"🥛","url":"https://e.example/"}]}]}`))
	f.Add([]byte(`{"toast":"x","document":{"version":1}}`))
	f.Add([]byte(`[`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		doc, err := ParseTabDocument(raw)
		if err != nil {
			var te *TabError
			require.ErrorAs(t, err, &te)
			require.NotEmpty(t, te.Rule)
			return
		}
		checkInvariants(t, doc)
		again, err := json.Marshal(doc)
		require.NoError(t, err)
		doc2, err := ParseTabDocument(again)
		require.NoError(t, err)
		again2, err := json.Marshal(doc2)
		require.NoError(t, err)
		require.JSONEq(t, string(again), string(again2))
	})
}

// FuzzParseTabActionResult is FuzzParseTabDocument for the answer of an action.
func FuzzParseTabActionResult(f *testing.F) {
	f.Add([]byte(`{"toast":"done","document":` + goodTab + `}`))
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		res, err := ParseTabActionResult(raw)
		if err != nil {
			return
		}
		require.LessOrEqual(t, utf8.RuneCountInString(res.Toast), TabMaxToast)
		for _, r := range res.Toast {
			require.False(t, r != '\n' && r != zwj && r != zwnj && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)))
		}
		if res.Document != nil {
			checkInvariants(t, *res.Document)
		}
	})
}

func checkInvariants(t *testing.T, doc TabDocument) {
	t.Helper()
	require.Equal(t, TabDocumentVersion, doc.Version)
	require.LessOrEqual(t, len(doc.Sections), TabMaxSections)
	clean := func(s string, limit int) {
		require.LessOrEqual(t, utf8.RuneCountInString(s), limit)
		for _, r := range s {
			require.False(t, r != '\n' && r != zwj && r != zwnj && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)),
				"a control or format character other than a joiner survived")
		}
	}
	clean(doc.Title, TabMaxText)
	require.True(t, doc.RefreshAfter == 0 || doc.RefreshAfter >= TabRefreshMin && doc.RefreshAfter <= TabRefreshMax)
	rows := 0
	for _, s := range doc.Sections {
		require.Regexp(t, reTabID, s.ID)
		clean(s.Title, TabMaxText)
		clean(s.Footer, TabMaxFooter)
		rows += len(s.Rows)
		for _, r := range s.Rows {
			require.Regexp(t, reTabID, r.ID)
			clean(r.Title, TabMaxText)
			require.NotEmpty(t, strings.TrimSpace(r.Title))
			clean(r.Subtitle, TabMaxSubtitle)
			clean(r.Detail, TabMaxDetail)
			require.LessOrEqual(t, len(r.Emoji), maxEmojiBytes)
			require.Less(t, strings.IndexFunc(r.Emoji, func(c rune) bool { return c < utf8.RuneSelf }), 0)
			require.LessOrEqual(t, len(r.URL), TabMaxURLBytes)
			require.True(t, r.URL == "" || strings.HasPrefix(strings.ToLower(r.URL), "https:"))
			require.LessOrEqual(t, len(r.Actions), TabMaxActions)
			for _, a := range r.Actions {
				require.Regexp(t, reTabID, a.ID)
				clean(a.Title, TabMaxActionTitle)
				clean(a.Confirm, TabMaxConfirm)
			}
		}
	}
	require.LessOrEqual(t, rows, TabMaxRows)
}
