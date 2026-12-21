package contract

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const newFieldsFormYAML = `
tab:
  title: {en: Reminders}
  icon: bell
forms:
  edit_note:
    title: {en: Edit}
    fields:
      - {key: emoji, label: {en: Emoji}, type: emoji}
      - {key: title, label: {en: Title}, type: text, required: true}
      - {key: body, label: {en: Text}, type: textarea}
      - key: alert
        label: {en: Alert}
        type: choice
        required: true
        options:
          - {id: call, label: {en: Call, ru: Звонок}, emoji: "📞"}
          - {id: none, label: {en: None}}
      - {key: people, label: {en: For}, type: people, required: true}
`

func newFieldsManifest(t *testing.T) Manifest {
	t.Helper()
	m, err := Parse([]byte(validYAML + newFieldsFormYAML))
	require.NoError(t, err)
	require.Empty(t, Validate(m))
	return m
}

func TestValidateNewFieldTypes(t *testing.T) {
	m := newFieldsManifest(t)
	assert.Equal(t, []FieldOption{
		{ID: "call", Label: map[string]string{"en": "Call", "ru": "Звонок"}, Emoji: "📞"},
		{ID: "none", Label: map[string]string{"en": "None"}},
	}, m.Forms["edit_note"].Fields[3].Options)

	cases := []struct {
		name, code, field string
		change            func(f *Form)
	}{
		{"autocomplete on emoji", "form.field.autocomplete", "forms.edit_note.fields[0].autocomplete",
			func(f *Form) { f.Fields[0].Autocomplete = AutocompleteName }},
		{"autocomplete on choice", "form.field.autocomplete", "forms.edit_note.fields[3].autocomplete",
			func(f *Form) { f.Fields[3].Autocomplete = AutocompleteName }},
		{"options on text", "form.field.options", "forms.edit_note.fields[1].options",
			func(f *Form) { f.Fields[1].Options = []FieldOption{{ID: "a", Label: map[string]string{"en": "A"}}} }},
		{"option id", "form.field.option", "forms.edit_note.fields[3].options[0].id",
			func(f *Form) { f.Fields[3].Options[0].ID = "no way" }},
		{"option duplicate", "form.field.option", "forms.edit_note.fields[3].options[1].id",
			func(f *Form) { f.Fields[3].Options[1].ID = "call" }},
		{"option label", "form.field.option", "forms.edit_note.fields[3].options[0].label",
			func(f *Form) { f.Fields[3].Options[0].Label = map[string]string{"ru": "Звонок"} }},
		{"option long label", "form.field.option", "forms.edit_note.fields[3].options[0].label.en",
			func(f *Form) {
				f.Fields[3].Options[0].Label = map[string]string{"en": strings.Repeat("a", FormMaxLabel+1)}
			}},
		{"option emoji", "form.field.option", "forms.edit_note.fields[3].options[0].emoji",
			func(f *Form) { f.Fields[3].Options[0].Emoji = "ab" }},
		{"too many options", "form.field.options", "forms.edit_note.fields[4].options", func(f *Form) {
			for i := range FormMaxOptions + 1 {
				f.Fields[4].Options = append(f.Fields[4].Options,
					FieldOption{ID: "o" + strings.Repeat("x", i), Label: map[string]string{"en": "O"}})
			}
		}},
		{"unknown type", "form.field.type", "forms.edit_note.fields[1].type", func(f *Form) { f.Fields[1].Type = "slider" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newFieldsManifest(t)
			setForm(&m, "edit_note", func(f *Form) {
				f.Fields[3].Options = append([]FieldOption(nil), f.Fields[3].Options...)
				for i := range f.Fields[3].Options {
					f.Fields[3].Options[i].Label = map[string]string{"en": f.Fields[3].Options[i].Label["en"]}
				}
				tc.change(f)
			})
			var found bool
			for _, p := range Validate(m) {
				found = found || p.Code == tc.code && p.Field == tc.field
			}
			assert.True(t, found, "want %s at %s in %v", tc.code, tc.field, Validate(m))
		})
	}
}

func TestSetupRefusesNewFieldTypes(t *testing.T) {
	for _, typ := range []string{FieldTextarea, FieldEmoji, FieldChoice, FieldPeople} {
		m := validManifest(t)
		m.Setup[0].Type = typ
		ps := Validate(m)
		require.Len(t, ps, 1, "%s: %v", typ, ps)
		assert.Equal(t, "setup.type", ps[0].Code)
		assert.Contains(t, ps[0].Message, "form fields only")
	}
	m := validManifest(t)
	m.Setup[0].Options = []FieldOption{{ID: "a", Label: map[string]string{"en": "A"}}}
	ps := Validate(m)
	require.Len(t, ps, 1, "%v", ps)
	assert.Equal(t, "setup.field", ps[0].Code)
}

func TestValidFormValue(t *testing.T) {
	f := func(typ string) SetupField { return SetupField{Key: "k", Type: typ} }
	ok := []struct {
		typ, v  string
		offered []string
	}{
		{FieldTextarea, "a\nb", nil},
		{FieldTextarea, strings.Repeat("я", FormMaxTextarea), nil}, // 8000 bytes: over FormMaxValueBytes, fine here
		{FieldTextarea, "", nil},
		{FieldEmoji, "🙂", nil},
		{FieldEmoji, "👩‍💻", nil},
		{FieldChoice, "call", nil},
		{FieldChoice, "call", []string{"none", "call"}},
		{FieldPeople, "", []string{}},
		{FieldPeople, "a,b", []string{"b", "a", "c"}},
		{FieldPeople, "a", nil},
	}
	for _, c := range ok {
		assert.True(t, ValidFormValue(f(c.typ), c.v, c.offered), "%s %q", c.typ, c.v)
	}
	bad := []struct {
		typ, v  string
		offered []string
	}{
		{FieldTextarea, strings.Repeat("a", FormMaxTextarea+1), nil},
		{FieldTextarea, "\xff", nil},
		{FieldEmoji, "a", nil},
		{FieldEmoji, "🙂🙂🙂🙂🙂", nil}, // 20 bytes
		{FieldChoice, "no way", nil},
		{FieldChoice, "a,b", nil},
		{FieldChoice, "x", []string{"call"}},
		{FieldPeople, "a,a", nil},
		{FieldPeople, "a,", nil},
		{FieldPeople, ",a", nil},
		{FieldPeople, "a,x", []string{"a"}},
		{FieldPeople, "a", []string{}},
		{FieldPeople, strings.TrimSuffix(strings.Repeat("a1,", FormMaxOptions+1), ","), nil},
	}
	for _, c := range bad {
		assert.False(t, ValidFormValue(f(c.typ), c.v, c.offered), "%s %q", c.typ, c.v)
	}
	assert.True(t, ValidFormValue(f(FieldText), "anything", nil), "other types are not judged here")
}

func TestParseFormStateNewFields(t *testing.T) {
	form := newFieldsManifest(t).Forms["edit_note"]
	parse := func(raw string) (FormState, error) { return ParseFormState([]byte(raw), form) }
	ruleOf := func(err error) (string, string) {
		var te *TabError
		require.ErrorAs(t, err, &te)
		return te.Rule, te.Path
	}

	st, err := parse(`{"values":{"emoji":"📞","title":"Call","body":"` + strings.Repeat("я", 3000) + `","alert":"call","people":"p2,p1"},
	  "options":{"people":[{"id":"p1","label":"Alice","initial":"A","me":true},{"id":"p2","label":"Bella","emoji":"🙂"}]}}`)
	require.NoError(t, err)
	assert.Equal(t, "p2,p1", st.Values["people"])
	assert.Equal(t, []FormOption{{ID: "p1", Label: "Alice", Initial: "A", Me: true}, {ID: "p2", Label: "Bella", Emoji: "🙂"}},
		st.Options["people"])

	// Options per opening replace the manifest's: "none" is no longer offered for the choice.
	_, err = parse(`{"values":{"alert":"none"},"options":{"alert":[{"id":"call","label":"Call"}]}}`)
	rule, path := ruleOf(err)
	assert.Equal(t, TabRuleValue, rule)
	assert.Equal(t, "values.alert", path)
	_, err = parse(`{"values":{"alert":"none"}}`)
	require.NoError(t, err, "the manifest's options are offered when the module sends none")

	for name, tc := range map[string]struct{ raw, rule, path string }{
		"emoji":          {`{"values":{"emoji":"a"}}`, TabRuleValue, "values.emoji"},
		"long textarea":  {`{"values":{"body":"` + strings.Repeat("a", FormMaxTextarea+1) + `"}}`, TabRuleValue, "values.body"},
		"unoffered":      {`{"values":{"alert":"x"}}`, TabRuleValue, "values.alert"},
		"people none":    {`{"values":{"people":"p1"}}`, TabRuleValue, "values.people"},
		"options key":    {`{"options":{"title":[{"id":"a","label":"A"}]}}`, TabRuleOption, "options.title"},
		"options ghost":  {`{"options":{"ghost":[{"id":"a","label":"A"}]}}`, TabRuleOption, "options.ghost"},
		"option id":      {`{"options":{"people":[{"id":"a b","label":"A"}]}}`, TabRuleOption, "options.people[0].id"},
		"option dup":     {`{"options":{"people":[{"id":"a","label":"A"},{"id":"a","label":"B"}]}}`, TabRuleOption, "options.people[1].id"},
		"option label":   {`{"options":{"people":[{"id":"a","label":" "}]}}`, TabRuleLength, "options.people[0].label"},
		"option emoji":   {`{"options":{"people":[{"id":"a","label":"A","emoji":"x"}]}}`, TabRuleEmoji, "options.people[0].emoji"},
		"option initial": {`{"options":{"people":[{"id":"a","label":"A","initial":"A B"}]}}`, TabRulePerson, "options.people[0].initial"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parse(tc.raw)
			rule, path := ruleOf(err)
			assert.Equal(t, tc.rule, rule)
			assert.Equal(t, tc.path, path)
		})
	}

	var many []string
	for i := range FormMaxOptions + 1 {
		many = append(many, `{"id":"o`+strings.Repeat("x", i)+`","label":"O"}`)
	}
	_, err = parse(`{"options":{"people":[` + strings.Join(many, ",") + `]}}`)
	rule, _ = ruleOf(err)
	assert.Equal(t, TabRuleOption, rule)

	// A choice with no options at all (none in the manifest, none sent) cannot be shown.
	bare := form
	bare.Fields = append([]SetupField(nil), form.Fields...)
	bare.Fields[3].Options = nil
	_, err = ParseFormState([]byte(`{}`), bare)
	rule, path = ruleOf(err)
	assert.Equal(t, TabRuleOption, rule)
	assert.Equal(t, "options.alert", path)
	_, err = ParseFormState([]byte(`{"options":{"alert":[{"id":"a","label":"A"}]}}`), bare)
	require.NoError(t, err)
}
