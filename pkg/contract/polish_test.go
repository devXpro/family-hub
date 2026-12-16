package contract

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tab and form additions of the hub's UX polish (docs/CONTRACT.md, "Tabs" and "Forms"): leads, a section's
// preview, a row's tap, a field's help, an action's confirm and the hub's people colours.

func TestParseTabLeadPreviewTapAccepts(t *testing.T) {
	raw := mutate(t, func(doc map[string]any) {
		s0 := doc["sections"].([]any)[0].(map[string]any)
		s0["preview"] = 1
		r := row0(doc)
		r["lead"] = map[string]any{"symbol": "done", "tone": "success"}
		delete(r, "url")
		r["tap"] = "delete"
		rows := s0["rows"].([]any)
		rows[1].(map[string]any)["lead"] = map[string]any{"monogram": "ab", "key": "acc:42"}
	})
	doc, err := ParseTabDocument(raw)
	require.NoError(t, err)
	s := doc.Sections[0]
	assert.Equal(t, 1, s.Preview)
	assert.Equal(t, &TabLead{Symbol: "done", Tone: ToneSuccess}, s.Rows[0].Lead)
	assert.Equal(t, "delete", s.Rows[0].Tap)
	assert.Equal(t, &TabLead{Monogram: "ab", Key: "acc:42"}, s.Rows[1].Lead)

	for _, mono := range []string{"A", "Ж", "7", "Я1", "é", "e\u0301", "가", "日本", "ك"} {
		raw := mutate(t, func(doc map[string]any) { row0(doc)["lead"] = map[string]any{"monogram": mono} })
		_, err := ParseTabDocument(raw)
		assert.NoError(t, err, "%q", mono)
	}
	for name := range TabIcons {
		raw := mutate(t, func(doc map[string]any) { row0(doc)["lead"] = map[string]any{"symbol": name, "tone": "accent"} })
		_, err := ParseTabDocument(raw)
		assert.NoError(t, err, name)
	}
	raw = mutate(t, func(doc map[string]any) {
		doc["sections"].([]any)[0].(map[string]any)["preview"] = TabMaxRows
	})
	_, err = ParseTabDocument(raw)
	require.NoError(t, err, "the preview bound is inclusive")
}

func TestParseTabLeadPreviewTapRefuses(t *testing.T) {
	lead := func(l map[string]any) func(map[string]any) {
		return func(doc map[string]any) { row0(doc)["lead"] = l }
	}
	tests := []struct {
		name   string
		change func(doc map[string]any)
		rule   string
		path   string
	}{
		{"lead with neither", lead(map[string]any{"tone": "accent"}), TabRuleLead, "sections[0].rows[0].lead"},
		{"lead with both", lead(map[string]any{"symbol": "key", "monogram": "A"}), TabRuleLead,
			"sections[0].rows[0].lead"},
		{"unknown symbol", lead(map[string]any{"symbol": "rocket"}), TabRuleIcon, "sections[0].rows[0].lead.symbol"},
		{"symbol case", lead(map[string]any{"symbol": "Key"}), TabRuleIcon, "sections[0].rows[0].lead.symbol"},
		{"bad tone", lead(map[string]any{"symbol": "key", "tone": "red"}), TabRuleTone, "sections[0].rows[0].lead.tone"},
		{"bad tone on a monogram", lead(map[string]any{"monogram": "A", "tone": "red"}), TabRuleTone,
			"sections[0].rows[0].lead.tone"},
		{"three letters", lead(map[string]any{"monogram": "ABC"}), TabRuleLead, "sections[0].rows[0].lead.monogram"},
		{"a space", lead(map[string]any{"monogram": "A B"}), TabRuleLead, "sections[0].rows[0].lead.monogram"},
		{"a leading space", lead(map[string]any{"monogram": " A"}), TabRuleLead, "sections[0].rows[0].lead.monogram"},
		{"punctuation", lead(map[string]any{"monogram": "A."}), TabRuleLead, "sections[0].rows[0].lead.monogram"},
		{"an emoji", lead(map[string]any{"monogram": "🙂"}), TabRuleLead, "sections[0].rows[0].lead.monogram"},
		{"a leading mark", lead(map[string]any{"monogram": "\u0301A"}), TabRuleLead,
			"sections[0].rows[0].lead.monogram"},
		{"a bidi control", lead(map[string]any{"monogram": "A\u202e"}), TabRuleLead,
			"sections[0].rows[0].lead.monogram"},
		{"too many bytes", lead(map[string]any{"monogram": "A" + strings.Repeat("\u0301", 20)}), TabRuleLead,
			"sections[0].rows[0].lead.monogram"},
		{"key too long", lead(map[string]any{"monogram": "A", "key": strings.Repeat("k", TabMaxLeadKey+1)}),
			TabRuleLength, "sections[0].rows[0].lead.key"},
		{"preview negative", func(doc map[string]any) {
			doc["sections"].([]any)[0].(map[string]any)["preview"] = -1
		}, TabRulePreview, "sections[0].preview"},
		{"preview too big", func(doc map[string]any) {
			doc["sections"].([]any)[0].(map[string]any)["preview"] = TabMaxRows + 1
		}, TabRulePreview, "sections[0].preview"},
		{"tap names no action", func(doc map[string]any) {
			r := row0(doc)
			delete(r, "url")
			r["tap"] = "open"
		}, TabRuleTap, "sections[0].rows[0].tap"},
		{"tap with url", func(doc map[string]any) { row0(doc)["tap"] = "delete" }, TabRuleTap,
			"sections[0].rows[0].tap"},
		{"tap with page", func(doc map[string]any) {
			r := row0(doc)
			delete(r, "url")
			r["page"] = true
			r["tap"] = "delete"
		}, TabRuleTap, "sections[0].rows[0].tap"},
		{"tap on a row without actions", func(doc map[string]any) {
			doc["sections"].([]any)[0].(map[string]any)["rows"].([]any)[1].(map[string]any)["tap"] = "delete"
		}, TabRuleTap, "sections[0].rows[1].tap"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseTabDocument(mutate(t, tt.change))
			te, ok := err.(*TabError) //nolint:errorlint // ParseTabDocument returns a *TabError itself
			require.True(t, ok, "%v", err)
			assert.Equal(t, tt.rule, te.Rule)
			assert.Equal(t, tt.path, te.Path)
		})
	}
}

func TestParseTabPageLead(t *testing.T) {
	page, err := ParseTabPage(mutatePage(t, func(p map[string]any) {
		p["lead"] = map[string]any{"monogram": "Ю", "key": "row-1"}
	}))
	require.NoError(t, err)
	assert.Equal(t, &TabLead{Monogram: "Ю", Key: "row-1"}, page.Lead)

	_, err = ParseTabPage(mutatePage(t, func(p map[string]any) { p["lead"] = map[string]any{} }))
	te, ok := err.(*TabError) //nolint:errorlint // ParseTabPage returns a *TabError itself
	require.True(t, ok, "%v", err)
	assert.Equal(t, TabRuleLead, te.Rule)
	assert.Equal(t, "lead", te.Path)
}

func TestParseTabActionResultConfirm(t *testing.T) {
	res, err := ParseTabActionResult([]byte(`{"toast":"Sent","confirm":"vault:lr_7"}`))
	require.NoError(t, err)
	assert.Equal(t, "vault:lr_7", res.Confirm)

	for _, bad := range []string{`"a b"`, `"` + strings.Repeat("x", 129) + `"`, `"x/y"`} {
		_, err := ParseTabActionResult([]byte(`{"confirm":` + bad + `}`))
		te, ok := err.(*TabError) //nolint:errorlint // ParseTabActionResult returns a *TabError itself
		require.True(t, ok, "%s: %v", bad, err)
		assert.Equal(t, TabRuleID, te.Rule)
		assert.Equal(t, "confirm", te.Path)
	}
}

// TestParseDropsModuleColors: TabPerson.Color and FormOption.Color are the hub's; a module's value never passes.
func TestParseDropsModuleColors(t *testing.T) {
	raw := mutate(t, func(doc map[string]any) {
		row0(doc)["people"] = []any{map[string]any{"id": "p1", "name": "Alice", "color": 3}}
	})
	doc, err := ParseTabDocument(raw)
	require.NoError(t, err)
	assert.Nil(t, doc.Sections[0].Rows[0].People[0].Color)

	page, err := ParseTabPage(mutatePage(t, func(p map[string]any) {
		p["blocks"].([]any)[2].(map[string]any)["people"].([]any)[0].(map[string]any)["color"] = 2
	}))
	require.NoError(t, err)
	assert.Nil(t, page.Blocks[2].People[0].Color)

	form := Form{Title: map[string]string{"en": "F"}, Fields: []SetupField{
		{Key: "who", Label: map[string]string{"en": "Who"}, Type: FieldPeople}}}
	st, err := ParseFormState([]byte(`{"options":{"who":[{"id":"p1","label":"Alice","color":5}]}}`), form)
	require.NoError(t, err)
	assert.Nil(t, st.Options["who"][0].Color)
}

// TestTabDocumentWithoutNewFieldsKeepsItsBytes: a document that uses none of the additions encodes exactly as before
// (every addition is omitempty).
func TestTabDocumentWithoutNewFieldsKeepsItsBytes(t *testing.T) {
	const old = `{"version":1,"title":"Notes","sections":[{"id":"mine","title":"Mine","footer":"f","rows":[` +
		`{"id":"n1","title":"Milk","subtitle":"s","detail":"d","emoji":"🥛","badge":{"text":"new","tone":"accent"},` +
		`"people":[{"id":"p1","name":"Alice","initial":"A","me":true}],"page":true,` +
		`"actions":[{"id":"done","title":"Done","icon":"plus"}]}]}],"refresh_after":60}`
	doc, err := ParseTabDocument([]byte(old))
	require.NoError(t, err)
	got, err := json.Marshal(doc)
	require.NoError(t, err)
	assert.JSONEq(t, old, string(got))
	assert.Equal(t, old, string(got), "the same bytes, in the same order")

	const oldPage = `{"version":1,"emoji":"📞","title":"T","blocks":[{"type":"people","people":[{"id":"p1","name":"A"}]}]}`
	page, err := ParseTabPage([]byte(oldPage))
	require.NoError(t, err)
	got, err = json.Marshal(page)
	require.NoError(t, err)
	assert.Equal(t, oldPage, string(got))

	got, err = json.Marshal(TabActionResult{Toast: "Saved"})
	require.NoError(t, err)
	assert.Equal(t, `{"toast":"Saved"}`, string(got))
	got, err = json.Marshal(FormOption{ID: "p1", Label: "Alice"})
	require.NoError(t, err)
	assert.Equal(t, `{"id":"p1","label":"Alice"}`, string(got))
}

func TestValidateFieldHelp(t *testing.T) {
	m := formsManifest(t)
	setForm(&m, "site_login", func(f *Form) {
		f.Fields[0].Help = map[string]string{"en": strings.Repeat("é", FormMaxHelp), "ru": "Адрес сайта"}
	})
	m.Setup[0].Help = map[string]string{"en": "Where it lives"}
	assert.Empty(t, Validate(m))

	tests := []struct {
		name  string
		help  map[string]string
		field string
	}{
		{"empty map", map[string]string{}, ".help"},
		{"no en", map[string]string{"ru": "x"}, ".help"},
		{"blank en", map[string]string{"en": " "}, ".help"},
		{"blank ru", map[string]string{"en": "x", "ru": ""}, ".help.ru"},
		{"too long", map[string]string{"en": strings.Repeat("é", FormMaxHelp+1)}, ".help.en"},
		{"two lines", map[string]string{"en": "one\ntwo"}, ".help.en"},
		{"a control", map[string]string{"en": "one\ttwo"}, ".help.en"},
		{"a bidi control", map[string]string{"en": "one\u202etwo"}, ".help.en"},
		{"bad language", map[string]string{"en": "x", "EN": "y"}, ".help.EN"},
	}
	for _, tt := range tests {
		t.Run("form "+tt.name, func(t *testing.T) {
			m := formsManifest(t)
			setForm(&m, "site_login", func(f *Form) { f.Fields[0].Help = tt.help })
			ps := Validate(m)
			require.Len(t, ps, 1, "%v", ps)
			assert.Equal(t, "form.field.help", ps[0].Code)
			assert.Equal(t, "forms.site_login.fields[0]"+tt.field, ps[0].Field)
		})
		t.Run("setup "+tt.name, func(t *testing.T) {
			m := validManifest(t)
			m.Setup[0].Help = tt.help
			ps := Validate(m)
			require.Len(t, ps, 1, "%v", ps)
			assert.Equal(t, "setup.help", ps[0].Code)
			assert.Equal(t, "setup[0]"+tt.field, ps[0].Field)
		})
	}

	parsed, err := Parse([]byte(validYAML + formsYAML + `      - {key: note, label: {en: Note}, type: text, help: {en: "Shown to you only", ru: "Видно только вам"}}
`))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"en": "Shown to you only", "ru": "Видно только вам"},
		parsed.Forms["site_login"].Fields[3].Help)
	assert.Empty(t, Validate(parsed))
}
