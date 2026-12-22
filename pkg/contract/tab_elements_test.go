package contract

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The elements of the UI build: the attention card, the section search, the phone variants, the action kinds copy, url
// and live, the qr and steps blocks and mono facts (docs/CONTRACT.md, "Tabs").

const elementsTab = `{
  "version": 1,
  "actions": [{"id": "add", "title": "Add"}],
  "attention": {"title": "Solve the captcha on shop.example.net and tap “Done”", "subtitle": "Your assistant's request · since 12:18",
    "tone": "warning", "action": {"id": "screen", "title": "Open browser screen", "icon": "screen", "live": "l-0123456789abcdef"}},
  "sections": [
    {"id": "files", "title": "Files", "search": "Search files", "preview": 5, "rows": [
      {"id": "f1", "title": "tickets.pdf", "subtitle": "248 KB · 2 h ago", "lead": {"symbol": "file-pdf"},
       "actions": [
         {"id": "download", "title": "Download", "icon": "download", "url": "https://hub.example.net/api/browser/public/f/t/tickets.pdf"},
         {"id": "copy", "title": "Copy link", "icon": "copy", "copy": "https://hub.example.net/api/browser/public/f/t/tickets.pdf"},
         {"id": "open", "title": "Open screen", "icon": "screen", "live": "l-0123456789abcdef"},
         {"id": "delete", "title": "Delete", "icon": "trash", "style": "destructive", "confirm": "Delete it?"}]}]},
    {"id": "sites", "search": true, "rows": [{"id": "s1", "title": "shop.example.net", "lead": {"symbol": "globe"}}]},
    {"id": "plain", "search": false, "footer": "Scan the code on your iPhone.", "phone": {"footer": "Copy the code."},
     "rows": [{"id": "p1", "title": "Code"}]}
  ]
}`

func TestParseTabDocumentElements(t *testing.T) {
	doc, err := ParseTabDocument([]byte(elementsTab))
	require.NoError(t, err)
	require.NotNil(t, doc.Attention)
	assert.Equal(t, "l-0123456789abcdef", doc.Attention.Action.Live)
	assert.Equal(t, TabSearch{On: true, Placeholder: "Search files"}, doc.Sections[0].Search)
	assert.Equal(t, TabSearch{On: true}, doc.Sections[1].Search)
	assert.Equal(t, TabSearch{}, doc.Sections[2].Search)
	assert.Equal(t, &TabSectionPhone{Footer: "Copy the code."}, doc.Sections[2].Phone)
	acts := doc.Sections[0].Rows[0].Actions
	assert.NotEmpty(t, acts[0].URL)
	assert.NotEmpty(t, acts[1].Copy)
	assert.NotEmpty(t, acts[2].Live)

	// The hub answers what it parsed: the search as the module sent it, false left out.
	out, err := json.Marshal(doc)
	require.NoError(t, err)
	var back map[string]any
	require.NoError(t, json.Unmarshal(out, &back))
	sections := back["sections"].([]any)
	assert.Equal(t, "Search files", sections[0].(map[string]any)["search"])
	assert.Equal(t, true, sections[1].(map[string]any)["search"])
	assert.NotContains(t, sections[2].(map[string]any), "search")
	again, err := ParseTabDocument(out)
	require.NoError(t, err)
	assert.Equal(t, doc, again)
}

func TestTabSearchJSON(t *testing.T) {
	for raw, want := range map[string]TabSearch{
		`true`: {On: true}, `false`: {}, `null`: {}, `""`: {}, `"Find"`: {On: true, Placeholder: "Find"},
	} {
		var s TabSearch
		require.NoError(t, json.Unmarshal([]byte(raw), &s), raw)
		assert.Equal(t, want, s, raw)
	}
	for _, raw := range []string{`1`, `{}`, `[]`} {
		var s TabSearch
		require.Error(t, json.Unmarshal([]byte(raw), &s), raw)
	}
	// A blank placeholder is the hub's.
	doc, err := ParseTabDocument([]byte("{\"version\":1,\"sections\":[{\"id\":\"a\",\"search\":\" \u200b \",\"rows\":[]}]}"))
	require.NoError(t, err)
	assert.Equal(t, TabSearch{On: true}, doc.Sections[0].Search)
}

// mutateElements parses elementsTab into a generic map, lets f change it and encodes it again.
func mutateElements(t *testing.T, f func(doc map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal([]byte(elementsTab), &doc))
	f(doc)
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	return raw
}

func TestParseTabDocumentRefusesElements(t *testing.T) {
	attention := func(d map[string]any) map[string]any { return d["attention"].(map[string]any) }
	action := func(d map[string]any) map[string]any { return attention(d)["action"].(map[string]any) }
	section := func(d map[string]any, i int) map[string]any { return d["sections"].([]any)[i].(map[string]any) }
	rowAction := func(d map[string]any, i int) map[string]any {
		return section(d, 0)["rows"].([]any)[0].(map[string]any)["actions"].([]any)[i].(map[string]any)
	}
	tests := []struct {
		name string
		f    func(d map[string]any)
		rule string
		path string
	}{
		{"attention without a title", func(d map[string]any) { attention(d)["title"] = " " }, TabRuleLength, "attention.title"},
		{"attention title too long", func(d map[string]any) { attention(d)["title"] = strings.Repeat("a", TabMaxText+1) },
			TabRuleLength, "attention.title"},
		{"attention subtitle too long", func(d map[string]any) { attention(d)["subtitle"] = strings.Repeat("a", TabMaxSubtitle+1) },
			TabRuleLength, "attention.subtitle"},
		{"attention tone accent", func(d map[string]any) { attention(d)["tone"] = ToneAccent }, TabRuleTone, "attention.tone"},
		{"attention without an action", func(d map[string]any) { delete(attention(d), "action") }, TabRuleID, "attention.action.id"},
		{"attention label too long", func(d map[string]any) { action(d)["title"] = strings.Repeat("a", TabMaxActionTitle+1) },
			TabRuleLength, "attention.action.title"},
		{"attention action destructive", func(d map[string]any) { action(d)["style"] = ActionDestructive },
			TabRuleStyle, "attention.action.style"},
		{"attention action repeats a document action", func(d map[string]any) { action(d)["id"] = "add" },
			TabRuleDuplicate, "attention.action.id"},
		{"attention action with a bad live", func(d map[string]any) { action(d)["live"] = "l-XYZ" }, TabRuleKind, "attention.action.live"},
		{"form and copy", func(d map[string]any) { rowAction(d, 1)["form"] = "edit" }, TabRuleKind, "sections[0].rows[0].actions[1]"},
		{"url and live", func(d map[string]any) { rowAction(d, 0)["live"] = "l-0123456789abcdef" }, TabRuleKind,
			"sections[0].rows[0].actions[0]"},
		{"copy with a confirm", func(d map[string]any) { rowAction(d, 1)["confirm"] = "Sure?" }, TabRuleKind,
			"sections[0].rows[0].actions[1].confirm"},
		{"live with a confirm", func(d map[string]any) { rowAction(d, 2)["confirm"] = "Sure?" }, TabRuleKind,
			"sections[0].rows[0].actions[2].confirm"},
		{"copy too long", func(d map[string]any) { rowAction(d, 1)["copy"] = strings.Repeat("a", TabMaxCopy+1) }, TabRuleLength,
			"sections[0].rows[0].actions[1].copy"},
		{"copy of control characters only", func(d map[string]any) { rowAction(d, 1)["copy"] = "\u0007\u202e" }, TabRuleLength,
			"sections[0].rows[0].actions[1].copy"},
		{"url over http", func(d map[string]any) { rowAction(d, 0)["url"] = "http://hub.example.net/x" }, TabRuleURL,
			"sections[0].rows[0].actions[0].url"},
		{"url with a user", func(d map[string]any) { rowAction(d, 0)["url"] = "https://a@hub.example.net/x" }, TabRuleURL,
			"sections[0].rows[0].actions[0].url"},
		{"live of another form", func(d map[string]any) { rowAction(d, 2)["live"] = "w-0123456789abcdef" }, TabRuleKind,
			"sections[0].rows[0].actions[2].live"},
		{"search as a number", func(d map[string]any) { section(d, 1)["search"] = 1 }, TabRuleJSON, ""},
		{"search placeholder too long", func(d map[string]any) { section(d, 0)["search"] = strings.Repeat("a", TabMaxSearch+1) },
			TabRuleLength, "sections[0].search"},
		{"phone footer too long", func(d map[string]any) {
			section(d, 2)["phone"] = map[string]any{"footer": strings.Repeat("a", TabMaxFooter+1)}
		}, TabRuleLength, "sections[2].phone.footer"},
		{"a file symbol that does not exist", func(d map[string]any) {
			section(d, 0)["rows"].([]any)[0].(map[string]any)["lead"] = map[string]any{"symbol": "file-cad"}
		}, TabRuleIcon, "sections[0].rows[0].lead.symbol"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseTabDocument(mutateElements(t, tt.f))
			var te *TabError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tt.rule, te.Rule, te.Error())
			assert.Equal(t, tt.path, te.Path, te.Error())
		})
	}
}

func TestParseTabActionResultElements(t *testing.T) {
	res, err := ParseTabActionResult([]byte(`{"toast":"Open it in the app","live":"l-0123456789abcdef"}`))
	require.NoError(t, err)
	assert.Equal(t, "l-0123456789abcdef", res.Live)

	_, err = ParseTabActionResult([]byte(`{"live":"l-0123"}`))
	var te *TabError
	require.ErrorAs(t, err, &te)
	assert.Equal(t, TabRuleKind, te.Rule)
	assert.Equal(t, "live", te.Path)

	// The document of an answer follows the rules of a document, its attention too.
	doc := mutateElements(t, func(d map[string]any) { d["attention"].(map[string]any)["tone"] = "accent" })
	_, err = ParseTabActionResult([]byte(`{"document":` + string(doc) + `}`))
	require.ErrorAs(t, err, &te)
	assert.Equal(t, "document.attention.tone", te.Path)
	doc = mutateElements(t, func(d map[string]any) {
		d["attention"].(map[string]any)["action"].(map[string]any)["title"] = ""
	})
	_, err = ParseTabActionResult([]byte(`{"document":` + string(doc) + `}`))
	require.ErrorAs(t, err, &te)
	assert.Equal(t, "document.attention.action.title", te.Path)
}

func TestCheckTabFormsAttention(t *testing.T) {
	doc, err := ParseTabDocument(mutateElements(t, func(d map[string]any) {
		a := d["attention"].(map[string]any)["action"].(map[string]any)
		delete(a, "live")
		a["form"] = "pair"
	}))
	require.NoError(t, err)
	require.NoError(t, CheckTabForms(doc, map[string]Form{"pair": {}}))
	err = CheckTabForms(doc, map[string]Form{})
	var te *TabError
	require.ErrorAs(t, err, &te)
	assert.Equal(t, TabRuleForm, te.Rule)
	assert.Equal(t, "attention.action.form", te.Path)
}

const elementsPage = `{
  "version": 1, "title": "Connect to Vault",
  "blocks": [
    {"type": "qr", "title": "Type or scan in Vault", "text": "K7QXM2PAR9TDW4HE", "caption": "K7QX M2PA R9TD W4HE", "steps": ["dropped"]},
    {"type": "steps", "title": "How to connect", "steps": ["Open Vault on your iPhone.", "Scan the code."],
     "phone": {"steps": ["Copy the code.", "Paste it in Vault."]}, "text": "dropped"},
    {"type": "facts", "facts": [{"label": "Browser key", "value": "YWKM KTLR HZN7 PWC2", "mono": true}], "caption": "dropped"},
    {"type": "text", "text": "Plain.", "phone": {"steps": ["dropped"]}},
    {"type": "chart", "title": "A newer block", "text": "x", "caption": "y", "steps": ["z"]}
  ]
}`

func TestParseTabPageElements(t *testing.T) {
	page, err := ParseTabPage([]byte(elementsPage))
	require.NoError(t, err)
	b := page.Blocks
	assert.Equal(t, TabBlock{Type: BlockQR, Title: "Type or scan in Vault", Text: "K7QXM2PAR9TDW4HE", Caption: "K7QX M2PA R9TD W4HE"}, b[0])
	assert.Equal(t, TabBlock{Type: BlockSteps, Title: "How to connect", Steps: []string{"Open Vault on your iPhone.", "Scan the code."},
		Phone: &TabBlockPhone{Steps: []string{"Copy the code.", "Paste it in Vault."}}}, b[1])
	assert.Equal(t, TabBlock{Type: BlockFacts, Facts: []TabFact{{Label: "Browser key", Value: "YWKM KTLR HZN7 PWC2", Mono: true}}}, b[2])
	assert.Equal(t, TabBlock{Type: BlockText, Text: "Plain."}, b[3], "only the content of its own type stays")
	assert.Equal(t, TabBlock{Type: "chart", Title: "A newer block"}, b[4], "an unknown type keeps its type and title")

	// A steps block without a phone variant keeps none.
	page, err = ParseTabPage([]byte(`{"version":1,"title":"x","blocks":[{"type":"steps","steps":["a"],"phone":{}}]}`))
	require.NoError(t, err)
	assert.Nil(t, page.Blocks[0].Phone)
}

func TestParseTabPageRefusesElements(t *testing.T) {
	steps := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = "step"
		}
		return out
	}
	tests := []struct {
		name  string
		block map[string]any
		rule  string
		path  string
	}{
		{"qr without text", map[string]any{"type": "qr", "caption": "ABC"}, TabRuleLength, "blocks[0].text"},
		{"qr text too long", map[string]any{"type": "qr", "text": strings.Repeat("é", TabMaxQRText/2+1)}, TabRuleLength, "blocks[0].text"},
		{"qr caption too long", map[string]any{"type": "qr", "text": "a", "caption": strings.Repeat("a", TabMaxCaption+1)},
			TabRuleLength, "blocks[0].caption"},
		{"steps without steps", map[string]any{"type": "steps"}, TabRuleCount, "blocks[0].steps"},
		{"too many steps", map[string]any{"type": "steps", "steps": steps(TabMaxSteps + 1)}, TabRuleCount, "blocks[0].steps"},
		{"an empty step", map[string]any{"type": "steps", "steps": []any{"a", " "}}, TabRuleLength, "blocks[0].steps[1]"},
		{"a step too long", map[string]any{"type": "steps", "steps": []any{strings.Repeat("a", TabMaxStep+1)}}, TabRuleLength,
			"blocks[0].steps[0]"},
		{"phone steps empty", map[string]any{"type": "steps", "steps": steps(1), "phone": map[string]any{"steps": []any{}}},
			TabRuleCount, "blocks[0].phone.steps"},
		{"phone step too long", map[string]any{"type": "steps", "steps": steps(1),
			"phone": map[string]any{"steps": []any{strings.Repeat("a", TabMaxStep+1)}}}, TabRuleLength, "blocks[0].phone.steps[0]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{"version": 1, "title": "x", "blocks": []any{tt.block}})
			require.NoError(t, err)
			_, err = ParseTabPage(raw)
			var te *TabError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tt.rule, te.Rule, te.Error())
			assert.Equal(t, tt.path, te.Path, te.Error())
		})
	}
}

func TestTabIconsTints(t *testing.T) {
	for name, icon := range TabIcons {
		isFile := name == "file" || strings.HasPrefix(name, "file-")
		assert.Equal(t, isFile, icon.Tint != nil, "%s: file types and only they have a tint", name)
		if icon.Tint != nil {
			assert.Regexp(t, `^#[0-9A-F]{6}$`, icon.Tint.Light, name)
			assert.Regexp(t, `^#[0-9A-F]{6}$`, icon.Tint.Dark, name)
			assert.False(t, icon.Status, name)
		}
	}
	for _, name := range []string{"globe", "screen", "power", "moon", "download", "share", "copy", "clock"} {
		assert.Contains(t, TabIcons, name)
	}
}
