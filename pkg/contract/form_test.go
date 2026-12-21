package contract

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAutocompleteSnippet keeps docs/snippets/autocomplete.json, which the web app's and the iPhone app's tests read,
// equal to AutocompleteTokens.
func TestAutocompleteSnippet(t *testing.T) {
	raw, err := os.ReadFile("../../docs/snippets/autocomplete.json")
	require.NoError(t, err)
	var file struct {
		Tokens map[string]string `json:"tokens"`
	}
	require.NoError(t, json.Unmarshal(raw, &file))
	require.Equal(t, AutocompleteTokens, file.Tokens, "docs/snippets/autocomplete.json differs from contract.AutocompleteTokens")
}

const formsYAML = `
tab:
  title: {en: Notes}
  icon: list
forms:
  new_note:
    title: {en: New note, ru: New note (ru)}
    description: {en: A short note for the family.}
    submit: {en: Add}
    fields:
      - {key: text, label: {en: Text}, type: text, required: true}
  site_login:
    title: {en: Add a login}
    fields:
      - {key: site, label: {en: Site}, type: text, autocomplete: url}
      - {key: login, label: {en: Login}, type: text, autocomplete: username}
      - {key: password, label: {en: Password}, type: sealed, required: true, autocomplete: current-password}
`

func formsManifest(t *testing.T) Manifest {
	t.Helper()
	m, err := Parse([]byte(validYAML + formsYAML))
	require.NoError(t, err)
	return m
}

func TestParseForms(t *testing.T) {
	m := formsManifest(t)
	require.Len(t, m.Forms, 2)
	f := m.Forms["site_login"]
	assert.Equal(t, map[string]string{"en": "Add a login"}, f.Title)
	assert.Nil(t, f.Submit, "no submit: the hub's own Save")
	require.Len(t, f.Fields, 3)
	assert.Equal(t, SetupField{Key: "password", Label: map[string]string{"en": "Password"}, Type: FieldSealed,
		Required: true, Autocomplete: AutocompleteCurrentPassword}, f.Fields[2])
	assert.Empty(t, Validate(m))

	_, err := Parse([]byte(validYAML + formsYAML + "      - {key: x, label: {en: X}, type: text, hint: y}\n"))
	require.Error(t, err, "an unknown field of a form field is an error, as everywhere in the manifest")
}

func TestValidateAutocomplete(t *testing.T) {
	m := validManifest(t)
	m.Setup[0].Autocomplete = AutocompleteUsername
	m.Setup[1].Autocomplete = AutocompleteCurrentPassword
	assert.Empty(t, Validate(m))
	for token := range AutocompleteTokens {
		m.Setup[1].Autocomplete = token
		assert.Empty(t, Validate(m), "%s on a secret field", token)
	}
	m.Setup[1].Type = FieldSealed
	m.Setup[1].Autocomplete = AutocompleteNewPassword
	assert.Empty(t, Validate(m), "a new password on a sealed field")

	for name, tt := range map[string]struct{ typ, token string }{
		"unknown token":       {FieldText, "nickname"},
		"case":                {FieldText, "Username"},
		"two tokens":          {FieldText, "section-a username"},
		"password on text":    {FieldText, AutocompleteCurrentPassword},
		"new password, text":  {FieldText, AutocompleteNewPassword},
		"off is not a hint":   {FieldText, "off"},
		"on is not a hint":    {FieldSecret, "on"},
		"a token with spaces": {FieldText, " email"},
	} {
		t.Run(name, func(t *testing.T) {
			m := validManifest(t)
			m.Setup[0].Type, m.Setup[0].Autocomplete = tt.typ, tt.token
			ps := Validate(m)
			require.Len(t, ps, 1, "problems: %v", ps)
			assert.Equal(t, "setup.autocomplete", ps[0].Code)
			assert.Equal(t, "setup[0].autocomplete", ps[0].Field)
		})
	}
}

func TestValidateFormsRefuse(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(m *Manifest)
		code   string
		field  string
	}{
		{"empty", func(m *Manifest) { m.Forms = map[string]Form{} }, "forms", "forms"},
		{"no tab", func(m *Manifest) { m.Tab = nil }, "forms", "forms"},
		{"too many", func(m *Manifest) {
			for i := range FormMaxForms {
				m.Forms["f"+strings.Repeat("x", i)] = m.Forms["new_note"]
			}
		}, "forms", "forms"},
		{"bad id", func(m *Manifest) { m.Forms["New-Note"] = m.Forms["new_note"] }, "form.id", "forms.New-Note"},
		{"no title", func(m *Manifest) { setForm(m, "new_note", func(f *Form) { f.Title = nil }) }, "form.title",
			"forms.new_note.title"},
		{"title without en", func(m *Manifest) {
			setForm(m, "new_note", func(f *Form) { f.Title = map[string]string{"ru": "x"} })
		}, "form.title", "forms.new_note.title"},
		{"title too long", func(m *Manifest) {
			setForm(m, "new_note", func(f *Form) { f.Title = map[string]string{"en": strings.Repeat("é", FormMaxTitle+1)} })
		}, "form.title", "forms.new_note.title.en"},
		{"title language key", func(m *Manifest) {
			setForm(m, "new_note", func(f *Form) { f.Title["EN"] = "x" })
		}, "form.title", "forms.new_note.title.EN"},
		{"blank ru title", func(m *Manifest) { setForm(m, "new_note", func(f *Form) { f.Title["ru"] = " " }) },
			"form.title", "forms.new_note.title.ru"},
		{"description too long", func(m *Manifest) {
			setForm(m, "new_note", func(f *Form) { f.Description["en"] = strings.Repeat("x", FormMaxDescription+1) })
		}, "form.description", "forms.new_note.description.en"},
		{"description without en", func(m *Manifest) {
			setForm(m, "new_note", func(f *Form) { f.Description = map[string]string{} })
		}, "form.description", "forms.new_note.description"},
		{"submit too long", func(m *Manifest) {
			setForm(m, "new_note", func(f *Form) { f.Submit["en"] = strings.Repeat("x", FormMaxSubmit+1) })
		}, "form.submit", "forms.new_note.submit.en"},
		{"no fields", func(m *Manifest) { setForm(m, "new_note", func(f *Form) { f.Fields = nil }) }, "form.fields",
			"forms.new_note.fields"},
		{"too many fields", func(m *Manifest) {
			setForm(m, "new_note", func(f *Form) {
				f.Fields = nil
				for i := range FormMaxFields + 1 {
					f.Fields = append(f.Fields, SetupField{Key: "f" + strings.Repeat("x", i), Label: map[string]string{"en": "F"},
						Type: FieldText})
				}
			})
		}, "form.fields", "forms.new_note.fields"},
		{"field key", func(m *Manifest) { setForm(m, "new_note", func(f *Form) { f.Fields[0].Key = "Text" }) },
			"form.field.key", "forms.new_note.fields[0].key"},
		{"field duplicate", func(m *Manifest) {
			setForm(m, "new_note", func(f *Form) { f.Fields = append(f.Fields, f.Fields[0]) })
		}, "form.field.duplicate", "forms.new_note.fields[1].key"},
		{"field type", func(m *Manifest) { setForm(m, "new_note", func(f *Form) { f.Fields[0].Type = "number" }) },
			"form.field.type", "forms.new_note.fields[0].type"},
		{"field label without en", func(m *Manifest) {
			setForm(m, "new_note", func(f *Form) { f.Fields[0].Label = map[string]string{"ru": "x"} })
		}, "form.field.label", "forms.new_note.fields[0].label"},
		{"field label too long", func(m *Manifest) {
			setForm(m, "new_note", func(f *Form) { f.Fields[0].Label = map[string]string{"en": strings.Repeat("x", FormMaxLabel+1)} })
		}, "form.field.label", "forms.new_note.fields[0].label.en"},
		{"field step", func(m *Manifest) { setForm(m, "new_note", func(f *Form) { f.Fields[0].Step = "login" }) },
			"form.field.step", "forms.new_note.fields[0].step"},
		{"field autocomplete", func(m *Manifest) {
			setForm(m, "site_login", func(f *Form) { f.Fields[1].Autocomplete = AutocompleteCurrentPassword })
		}, "form.field.autocomplete", "forms.site_login.fields[1].autocomplete"},
		{"field seal unknown", func(m *Manifest) { setForm(m, "site_login", func(f *Form) { f.Fields[2].Seal = "phone" }) },
			"form.field.seal", "forms.site_login.fields[2].seal"},
		{"field seal on text", func(m *Manifest) {
			setForm(m, "site_login", func(f *Form) { f.Fields[1].Seal = SealDevice })
		}, "form.field.seal", "forms.site_login.fields[1].seal"},
		{"scan unknown", func(m *Manifest) { setForm(m, "new_note", func(f *Form) { f.Fields[0].Scan = "barcode" }) },
			"form.field.scan", "forms.new_note.fields[0].scan"},
		{"scan on a sealed field", func(m *Manifest) {
			setForm(m, "site_login", func(f *Form) { f.Fields[2].Scan = ScanQR })
		}, "form.field.scan", "forms.site_login.fields[2].scan"},
		{"pins unknown", func(m *Manifest) { setForm(m, "new_note", func(f *Form) { f.Fields[0].Pins = "device" }) },
			"form.field.pins", "forms.new_note.fields[0].pins"},
		{"pins on a sealed field", func(m *Manifest) {
			setForm(m, "site_login", func(f *Form) { f.Fields[2].Pins = PinsReceiver })
		}, "form.field.pins", "forms.site_login.fields[2].pins"},
		{"two pins fields", func(m *Manifest) {
			setForm(m, "site_login", func(f *Form) { f.Fields[0].Pins, f.Fields[1].Pins = PinsReceiver, PinsReceiver })
		}, "form.field.pins", "forms.site_login.fields[1].pins"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := formsManifest(t)
			tt.mutate(&m)
			ps := Validate(m)
			require.Len(t, ps, 1, "problems: %v", ps)
			assert.Equal(t, tt.code, ps[0].Code)
			assert.Equal(t, tt.field, ps[0].Field)
			assert.NotEmpty(t, ps[0].Message)
		})
	}
}

// TestFormFieldSeal: a form field may be sealed to the module or to the device (only the setup refuses the device).
func TestFormFieldSeal(t *testing.T) {
	m, err := Parse([]byte(strings.Replace(validYAML+formsYAML, "type: sealed, required: true,",
		"type: sealed, seal: device, required: true,", 1)))
	require.NoError(t, err)
	assert.Equal(t, SealDevice, m.Forms["site_login"].Fields[2].Seal)
	assert.Empty(t, Validate(m))

	setForm(&m, "site_login", func(f *Form) { f.Fields[2].Seal = SealModule })
	assert.Empty(t, Validate(m))
}

// TestFormFieldScanPins: a text field of a module form may say scan: qr and pins: receiver (one pins field per form,
// in every form); a setup field may say neither.
func TestFormFieldScanPins(t *testing.T) {
	m, err := Parse([]byte(validYAML + formsYAML +
		"  pair:\n    title: {en: Pair}\n    fields:\n" +
		"      - {key: code, label: {en: Code}, type: text, required: true, scan: qr, pins: receiver}\n"))
	require.NoError(t, err)
	assert.Equal(t, SetupField{Key: "code", Label: map[string]string{"en": "Code"}, Type: FieldText, Required: true,
		Scan: ScanQR, Pins: PinsReceiver}, m.Forms["pair"].Fields[0])
	assert.Empty(t, Validate(m))
	setForm(&m, "new_note", func(f *Form) { f.Fields[0].Pins = PinsReceiver })
	assert.Empty(t, Validate(m), "one pins field in each of two forms")
	setForm(&m, "site_login", func(f *Form) { f.Fields[0].Scan = ScanQR })
	assert.Empty(t, Validate(m), "scan alone, without pins")

	for name, f := range map[string]func(*SetupField){
		"scan": func(f *SetupField) { f.Scan = ScanQR },
		"pins": func(f *SetupField) { f.Pins = PinsReceiver },
		"both": func(f *SetupField) { f.Scan, f.Pins = ScanQR, PinsReceiver },
	} {
		m := validManifest(t)
		f(&m.Setup[0])
		ps := Validate(m)
		require.Len(t, ps, 1, "%s: %v", name, ps)
		assert.Equal(t, "setup.field", ps[0].Code, name)
		assert.Equal(t, "setup[0]", ps[0].Field, name)
	}
}

func TestFormRequestBundle(t *testing.T) {
	raw, err := json.Marshal(FormRequest{Values: map[string]string{"site": "https://example.com"}, Action: "add"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"values":{"site":"https://example.com"},"section":"","row":"","action":"add"}`, string(raw),
		"no bundle: the body is as before")

	var req FormRequest
	require.NoError(t, json.Unmarshal([]byte(`{"values":{},"section":"","row":"","action":"add","bundle":"dsealed.v2.k.c.s"}`),
		&req))
	assert.Equal(t, "dsealed.v2.k.c.s", req.Bundle)
}

func TestValidateFormsLimitsAreInclusive(t *testing.T) {
	m := formsManifest(t)
	setForm(&m, "new_note", func(f *Form) {
		f.Title = map[string]string{"en": strings.Repeat("é", FormMaxTitle)}
		f.Description = map[string]string{"en": strings.Repeat("x", FormMaxDescription)}
		f.Submit = map[string]string{"en": strings.Repeat("x", FormMaxSubmit), "pt-BR": "Adicionar"}
		f.Fields = nil
		for i := range FormMaxFields {
			f.Fields = append(f.Fields, SetupField{Key: "f" + strings.Repeat("x", i),
				Label: map[string]string{"en": strings.Repeat("x", FormMaxLabel)}, Type: FieldSecret})
		}
	})
	for i := len(m.Forms); i < FormMaxForms; i++ {
		m.Forms["more"+strings.Repeat("x", i)] = m.Forms["new_note"]
	}
	assert.Empty(t, Validate(m))
}

// setForm changes the form id of m in place (a Form is a value in the map, its maps and slices are fresh copies).
func setForm(m *Manifest, id string, f func(*Form)) {
	form := m.Forms[id]
	form.Title = maps.Clone(form.Title)
	form.Description = maps.Clone(form.Description)
	form.Submit = maps.Clone(form.Submit)
	form.Fields = slices.Clone(form.Fields)
	f(&form)
	m.Forms[id] = form
}

func TestFormPath(t *testing.T) {
	assert.Equal(t, "/hub/v1/forms/new_note", FormPath("new_note"))
	assert.True(t, strings.HasPrefix(PathForm, "/hub/v1/forms/"))
}

func TestParseFormState(t *testing.T) {
	m := formsManifest(t)
	login, note := m.Forms["site_login"], m.Forms["new_note"]
	key := `{"kid":"k1","alg":"RSA-OAEP-256","spki":"AAAA"}`

	st, err := ParseFormState([]byte(`{}`), login)
	require.NoError(t, err)
	assert.Equal(t, FormState{}, st)

	st, err = ParseFormState([]byte(`{"key":`+key+`,"values":{"site":"https://example.com","login":"al\u200bice"},`+
		`"notice":"Saved \u202eon this phone","future":1}`), login)
	require.NoError(t, err)
	require.NotNil(t, st.Key)
	assert.Equal(t, "k1", st.Key.KID)
	assert.Equal(t, map[string]string{"site": "https://example.com", "login": "alice"}, st.Values, "texts are cleaned")
	assert.Equal(t, "Saved on this phone", st.Notice)

	st, err = ParseFormState([]byte(`{"key":`+key+`}`), note)
	require.NoError(t, err)
	assert.Nil(t, st.Key, "a form without a sealed field gets no key")

	device := login
	device.Fields = slices.Clone(login.Fields)
	device.Fields[2].Seal = SealDevice
	st, err = ParseFormState([]byte(`{"key":`+key+`}`), device)
	require.NoError(t, err)
	assert.Nil(t, st.Key, "a form whose sealed fields go to the device gets no key")
	device.Fields[2].Seal = SealModule
	st, err = ParseFormState([]byte(`{"key":`+key+`}`), device)
	require.NoError(t, err)
	assert.NotNil(t, st.Key, "seal: module is the default, named")

	st, err = ParseFormState([]byte(`{"values":{"text":"`+strings.Repeat("x", FormMaxValueBytes)+`"}}`), note)
	require.NoError(t, err, "FormMaxValueBytes is allowed")
	assert.Len(t, st.Values["text"], FormMaxValueBytes)

	tests := []struct {
		name, raw, rule, path string
	}{
		{"not json", `nope`, TabRuleJSON, ""},
		{"values as a list", `{"values":["x"]}`, TabRuleJSON, ""},
		{"too big", `{"notice":"` + strings.Repeat("x", FormMaxStateBytes) + `"}`, TabRuleSize, ""},
		{"notice too long", `{"notice":"` + strings.Repeat("x", FormMaxNotice+1) + `"}`, TabRuleLength, "notice"},
		{"a sealed value", `{"values":{"password":"sealed.v1.k1.AAAA"}}`, TabRuleValue, "values.password"},
		{"an unknown key", `{"values":{"secret_hint":"x"}}`, TabRuleValue, "values"},
		{"too long", `{"values":{"login":"` + strings.Repeat("x", FormMaxValueBytes+1) + `"}}`, TabRuleValue, "values.login"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseFormState([]byte(tt.raw), login)
			var te *TabError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tt.rule, te.Rule)
			assert.Equal(t, tt.path, te.Path)
			assert.NotContains(t, te.Error(), "secret_hint", "the error never repeats the content")
		})
	}

	secret := Form{Title: map[string]string{"en": "S"}, Fields: []SetupField{{Key: "pin", Label: map[string]string{"en": "PIN"},
		Type: FieldSecret}}}
	_, err = ParseFormState([]byte(`{"values":{"pin":"1234"}}`), secret)
	var te *TabError
	require.ErrorAs(t, err, &te, "a secret field is never prefilled")
	assert.Equal(t, TabRuleValue, te.Rule)
}

func TestParseFormRefusal(t *testing.T) {
	login := formsManifest(t).Forms["site_login"]

	r, ok := ParseFormRefusal([]byte(`{"error":"key_expired","message":"The form expired.\u0000","field":"password"}`), login)
	require.True(t, ok)
	assert.Equal(t, FormRefusal{Error: FormErrorKeyExpired, Message: "The form expired.", Field: "password"}, r)

	r, ok = ParseFormRefusal([]byte(`{"error":"Not A Code","message":"No.","field":"nope"}`), login)
	require.True(t, ok)
	assert.Equal(t, FormRefusal{Message: "No."}, r, "a bad code and an unknown field are dropped")

	r, ok = ParseFormRefusal([]byte(`{"message":"`+strings.Repeat("é", FormMaxMessage+5)+`"}`), login)
	require.True(t, ok)
	assert.Equal(t, FormMaxMessage, len([]rune(r.Message)))
	assert.True(t, strings.HasSuffix(r.Message, "…"))

	for name, raw := range map[string]string{
		"not json":      `<html>`,
		"no message":    `{"error":"invalid"}`,
		"blank message": `{"error":"invalid","message":" \u200b "}`,
		"a list":        `[]`,
	} {
		_, ok := ParseFormRefusal([]byte(raw), login)
		assert.False(t, ok, name)
	}
}

func TestParseTabDocumentActions(t *testing.T) {
	raw := mutate(t, func(d map[string]any) {
		d["actions"] = []any{
			map[string]any{"id": "add", "title": "Add", "form": "new_note"},
			map[string]any{"id": "clear", "title": "Clear all", "style": "destructive", "confirm": "Clear every note?"},
		}
		row0(d)["actions"] = []any{map[string]any{"id": "edit", "title": "Edit", "form": "new_note"}}
	})
	doc, err := ParseTabDocument(raw)
	require.NoError(t, err)
	require.Len(t, doc.Actions, 2)
	assert.Equal(t, TabAction{ID: "add", Title: "Add", Form: "new_note"}, doc.Actions[0])
	assert.Equal(t, "new_note", doc.Sections[0].Rows[0].Actions[0].Form)

	forms := formsManifest(t).Forms
	require.NoError(t, CheckTabForms(doc, forms))
	err = CheckTabForms(doc, map[string]Form{"other": {}})
	var te *TabError
	require.ErrorAs(t, err, &te)
	assert.Equal(t, TabRuleForm, te.Rule)
	assert.Equal(t, "actions[0].form", te.Path)

	doc.Actions = nil
	err = CheckTabForms(doc, nil)
	require.ErrorAs(t, err, &te)
	assert.Equal(t, "sections[0].rows[0].actions[0].form", te.Path)

	res, err := ParseTabActionResult([]byte(`{"document":{"version":1,"actions":[{"id":"add","title":"Add","form":"new_note"}]}}`))
	require.NoError(t, err)
	require.NotNil(t, res.Document)
	require.NoError(t, CheckTabForms(*res.Document, forms))

	tests := []struct {
		name string
		f    func(d map[string]any)
		rule string
		path string
	}{
		{"too many", func(d map[string]any) {
			d["actions"] = []any{map[string]any{"id": "a", "title": "A"}, map[string]any{"id": "b", "title": "B"},
				map[string]any{"id": "c", "title": "C"}}
		}, TabRuleCount, "actions"},
		{"duplicate", func(d map[string]any) {
			d["actions"] = []any{map[string]any{"id": "a", "title": "A"}, map[string]any{"id": "a", "title": "B"}}
		}, TabRuleDuplicate, "actions[1].id"},
		{"no title", func(d map[string]any) { d["actions"] = []any{map[string]any{"id": "a"}} }, TabRuleLength, "actions[0].title"},
		{"bad style", func(d map[string]any) {
			d["actions"] = []any{map[string]any{"id": "a", "title": "A", "style": "primary"}}
		}, TabRuleStyle, "actions[0].style"},
		{"bad form id", func(d map[string]any) {
			d["actions"] = []any{map[string]any{"id": "a", "title": "A", "form": "New Note"}}
		}, TabRuleForm, "actions[0].form"},
		{"form and confirm", func(d map[string]any) {
			row0(d)["actions"] = []any{map[string]any{"id": "a", "title": "A", "form": "new_note", "confirm": "Sure?"}}
		}, TabRuleForm, "sections[0].rows[0].actions[0].confirm"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseTabDocument(mutate(t, tt.f))
			var te *TabError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tt.rule, te.Rule)
			assert.Equal(t, tt.path, te.Path)
		})
	}
}

func TestValidTabActionRequest(t *testing.T) {
	for _, ok := range []TabActionRequest{
		{Section: "s", Row: "r", Action: "a"},
		{Action: "add"},
	} {
		assert.True(t, ValidTabActionRequest(ok), "%+v", ok)
	}
	for _, bad := range []TabActionRequest{
		{},
		{Section: "s", Row: "r"},
		{Section: "s", Action: "a"},
		{Row: "r", Action: "a"},
		{Section: "s r", Row: "r", Action: "a"},
		{Action: "a b"},
	} {
		assert.False(t, ValidTabActionRequest(bad), "%+v", bad)
	}
}
