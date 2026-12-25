package contract

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// exportsYAML adds a form with a login and a password sealed to the device and the export "login" of it.
const exportsYAML = `
  vault_add:
    title: {en: Add a login}
    fields:
      - {key: site, label: {en: Site}, type: text}
      - {key: login, label: {en: Login}, type: sealed, seal: device, autocomplete: username}
      - {key: password, label: {en: Password}, type: sealed, seal: device, autocomplete: new-password}
exports:
  login:
    kind: password
    forms: [vault_add]
    url: site
    username: login
    password: password
`

func exportsManifest(t *testing.T) Manifest {
	t.Helper()
	m, err := Parse([]byte(validYAML + formsYAML + exportsYAML))
	require.NoError(t, err)
	return m
}

func TestParseExports(t *testing.T) {
	m := exportsManifest(t)
	require.Empty(t, Validate(m))
	assert.Equal(t, map[string]Export{"login": {Kind: ExportPassword, Forms: []string{"vault_add"}, URL: "site",
		Username: "login", Password: "password"}}, m.Exports)

	_, err := Parse([]byte(validYAML + formsYAML + exportsYAML + "    note: n\n"))
	require.Error(t, err, "an unknown field of an export")

	// The username may be a text field, or left out.
	m.Exports["login"] = Export{Kind: ExportPassword, Forms: []string{"vault_add", "site_login"}, URL: "site",
		Username: "login", Password: "password"}
	setForm(&m, "site_login", func(f *Form) {
		f.Fields[2] = SetupField{Key: "password", Label: map[string]string{"en": "P"}, Type: FieldSealed, Seal: SealDevice}
	})
	assert.Empty(t, Validate(m), "site_login's login is a text field")
	e := m.Exports["login"]
	e.Username = ""
	m.Exports["login"] = e
	assert.Empty(t, Validate(m))
}

func TestValidateExportsRefuse(t *testing.T) {
	tests := []struct {
		name  string
		f     func(m *Manifest)
		code  string
		field string
	}{
		{"empty", func(m *Manifest) { m.Exports = map[string]Export{} }, "exports", "exports"},
		{"too many", func(m *Manifest) {
			for i := range MaxExports {
				m.Exports[fmt.Sprintf("e%d", i)] = m.Exports["login"]
			}
		}, "exports", "exports"},
		{"no tab", func(m *Manifest) { m.Tab = nil }, "exports", "exports"},
		{"a bad id", func(m *Manifest) { m.Exports["Login"] = m.Exports["login"] }, "export.id", "exports.Login"},
		{"a bad kind", func(m *Manifest) { exp(m, func(e *Export) { e.Kind = "card" }) }, "export.kind", "exports.login.kind"},
		{"no forms", func(m *Manifest) { exp(m, func(e *Export) { e.Forms = nil }) }, "export.forms", "exports.login.forms"},
		{"five forms", func(m *Manifest) {
			exp(m, func(e *Export) { e.Forms = []string{"vault_add", "a", "b", "c", "d"} })
		}, "export.forms", "exports.login.forms"},
		{"an unknown form", func(m *Manifest) {
			exp(m, func(e *Export) { e.Forms = []string{"vault_add", "edit"} })
		}, "export.forms", "exports.login.forms[1]"},
		{"a form twice", func(m *Manifest) {
			exp(m, func(e *Export) { e.Forms = []string{"vault_add", "vault_add"} })
		}, "export.forms", "exports.login.forms[1]"},
		{"a sealed url", func(m *Manifest) { exp(m, func(e *Export) { e.URL = "login" }) }, "export.field", "exports.login.url"},
		{"an unknown url", func(m *Manifest) { exp(m, func(e *Export) { e.URL = "host" }) }, "export.field", "exports.login.url"},
		{"no url", func(m *Manifest) { exp(m, func(e *Export) { e.URL = "" }) }, "export.field", "exports.login.url"},
		{"a module-sealed username", func(m *Manifest) {
			setForm(m, "vault_add", func(f *Form) { f.Fields[1].Seal = "" })
		}, "export.field", "exports.login.username"},
		{"a text password", func(m *Manifest) { exp(m, func(e *Export) { e.Password = "site" }) }, "export.field", "exports.login.password"},
		{"no password", func(m *Manifest) { exp(m, func(e *Export) { e.Password = "" }) }, "export.field", "exports.login.password"},
		{"a password sealed to the module", func(m *Manifest) {
			setForm(m, "vault_add", func(f *Form) { f.Fields[2].Seal = SealModule })
		}, "export.field", "exports.login.password"},
		{"the password as the username", func(m *Manifest) {
			exp(m, func(e *Export) { e.Username = "password" })
		}, "export.field", "exports.login.username"},
		{"the url as the username", func(m *Manifest) { exp(m, func(e *Export) { e.Username = "site" }) }, "export.field", "exports.login.username"},
		{"the login as the password and the username", func(m *Manifest) {
			exp(m, func(e *Export) { e.Password = "login" })
		}, "export.field", "exports.login.username"},
		{"the password as the url", func(m *Manifest) { exp(m, func(e *Export) { e.URL = "password" }) }, "export.field", "exports.login.url"},
		{"a second form without the fields", func(m *Manifest) {
			exp(m, func(e *Export) { e.Forms = []string{"vault_add", "new_note"} })
		}, "export.field", "exports.login.url"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := exportsManifest(t)
			tt.f(&m)
			ps := Validate(m)
			require.NotEmpty(t, ps)
			found := false
			for _, p := range ps {
				found = found || p.Code == tt.code && p.Field == tt.field
			}
			assert.True(t, found, "want %s at %s, got %v", tt.code, tt.field, ps)
		})
	}
}

// exp changes the export "login" of m.
func exp(m *Manifest, f func(*Export)) {
	e := m.Exports["login"]
	e.Forms = append([]string(nil), e.Forms...)
	f(&e)
	m.Exports["login"] = e
}

func TestParseTabDocumentExportActions(t *testing.T) {
	raw := mutate(t, func(d map[string]any) {
		d["actions"] = []any{map[string]any{"id": "export", "title": "Move to 1Password…", "icon": "share", "export": "login"}}
		d["attention"] = map[string]any{"title": "Waiting", "subtitle": "x",
			"action": map[string]any{"id": "move", "title": "Move", "export": "login"}}
		row0(d)["actions"] = []any{map[string]any{"id": "export", "title": "Move", "export": "login"}}
	})
	doc, err := ParseTabDocument(raw)
	require.NoError(t, err)
	assert.Equal(t, TabAction{ID: "export", Title: "Move to 1Password…", Icon: "share", Export: "login"}, doc.Actions[0])
	exports := exportsManifest(t).Exports
	require.NoError(t, CheckTabExports(doc, exports))

	var te *TabError
	err = CheckTabExports(doc, nil)
	require.ErrorAs(t, err, &te)
	assert.Equal(t, TabRuleExport, te.Rule)
	assert.Equal(t, "actions[0].export", te.Path)
	doc.Actions = nil
	err = CheckTabExports(doc, nil)
	require.ErrorAs(t, err, &te)
	assert.Equal(t, "attention.action.export", te.Path)
	doc.Attention = nil
	err = CheckTabExports(doc, nil)
	require.ErrorAs(t, err, &te)
	assert.Equal(t, "sections[0].rows[0].actions[0].export", te.Path)

	page, err := ParseTabPage([]byte(`{"version":1,"title":"example.com","actions":[{"id":"use","title":"Use"},` +
		`{"id":"export","title":"Move to 1Password","icon":"share","export":"login"}]}`))
	require.NoError(t, err)
	require.NoError(t, CheckTabPageExports(page, exports))
	err = CheckTabPageExports(page, map[string]Export{"cards": {}})
	require.ErrorAs(t, err, &te)
	assert.Equal(t, "actions[1].export", te.Path)

	tests := []struct {
		name   string
		action map[string]any
		rule   string
		path   string
	}{
		{"a bad export id", map[string]any{"id": "a", "title": "A", "export": "Login"}, TabRuleExport, "actions[0].export"},
		{"export and form", map[string]any{"id": "a", "title": "A", "export": "login", "form": "new_note"}, TabRuleKind, "actions[0]"},
		{"export and copy", map[string]any{"id": "a", "title": "A", "export": "login", "copy": "x"}, TabRuleKind, "actions[0]"},
		{"export and url", map[string]any{"id": "a", "title": "A", "export": "login", "url": "https://example.com"}, TabRuleKind, "actions[0]"},
		{"export and live", map[string]any{"id": "a", "title": "A", "export": "login", "live": "lv_aaaaaaaaaaaaaaaa"}, TabRuleKind, "actions[0]"},
		{"export and confirm", map[string]any{"id": "a", "title": "A", "export": "login", "confirm": "Sure?"}, TabRuleKind, "actions[0].confirm"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseTabDocument(mutate(t, func(d map[string]any) { d["actions"] = []any{tt.action} }))
			var te *TabError
			require.ErrorAs(t, err, &te)
			assert.Equal(t, tt.rule, te.Rule)
			assert.Equal(t, tt.path, te.Path)
		})
	}
}

func TestValidTabExportRequest(t *testing.T) {
	ids := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("rec_%d", i)
		}
		return out
	}
	for _, ok := range []TabExportRequest{
		{Action: "export", Export: "login"},
		{Section: "logins", Row: "rec_1", Action: "export", Export: "login", IDs: []string{"rec_1"}},
		{Action: "export", Export: "login", IDs: ids(TabMaxExportIDs)},
	} {
		assert.True(t, ValidTabExportRequest(ok), "%+v", ok)
	}
	for _, bad := range []TabExportRequest{
		{Action: "export"},
		{Action: "export", Export: "Login"},
		{Export: "login"},
		{Section: "s", Action: "export", Export: "login"},
		{Action: "export", Export: "login", IDs: []string{}},
		{Action: "export", Export: "login", IDs: ids(TabMaxExportIDs + 1)},
		{Action: "export", Export: "login", IDs: []string{"a", "a"}},
		{Action: "export", Export: "login", IDs: []string{""}},
		{Action: "export", Export: "login", IDs: []string{strings.Repeat("a", 129)}},
	} {
		assert.False(t, ValidTabExportRequest(bad), "%+v", bad)
	}
}

func TestParseTabExportList(t *testing.T) {
	list, err := ParseTabExportList([]byte(`{"items":[{"id":"rec_1","title":"example.com\u200f","subtitle":"x"},` +
		`{"id":"rec_2","title":"b"}],"future":1}`))
	require.NoError(t, err)
	assert.Equal(t, []TabExportEntry{{ID: "rec_1", Title: "example.com", Subtitle: "x"}, {ID: "rec_2", Title: "b"}},
		list.Items)
	most := `{"items":[` + strings.TrimSuffix(strings.Repeat(`{"id":"x","title":"t"},`, 1), ",")
	for i := 1; i < TabMaxExportItems; i++ {
		most += fmt.Sprintf(`,{"id":"x%d","title":"t"}`, i)
	}
	_, err = ParseTabExportList([]byte(most + `]}`))
	require.NoError(t, err, "500 items")
	for name, raw := range map[string]string{
		"501 items":     most + `,{"id":"y","title":"t"}]}`,
		"none":          `{"items":[]}`,
		"no list":       `{}`,
		"a bad id":      `{"items":[{"id":"a b","title":"t"}]}`,
		"a repeated id": `{"items":[{"id":"a","title":"t"},{"id":"a","title":"u"}]}`,
		"a blank title": `{"items":[{"id":"a","title":"\u202e "}]}`,
		"a long title":  `{"items":[{"id":"a","title":"` + strings.Repeat("t", TabMaxText+1) + `"}]}`,
		"a long subtitle": `{"items":[{"id":"a","title":"t","subtitle":"` + strings.Repeat("s", TabMaxSubtitle+1) +
			`"}]}`,
		"a wrong type": `{"items":[{"id":1,"title":"t"}]}`,
	} {
		_, err := ParseTabExportList([]byte(raw))
		var te *TabError
		assert.ErrorAs(t, err, &te, name)
	}
}

func TestParseTabExportBundles(t *testing.T) {
	item := `{"id":"rec_1","title":"example.com","note":"From Vault","bundle":{"form":"add","value":"dsealed.v2.x"},` +
		`"expect":{"site":"https://example.com","alias":"Zoë 👩‍👩‍👧"}}`
	b, err := ParseTabExportBundles([]byte(`{"items":[` + item + `]}`))
	require.NoError(t, err)
	require.Len(t, b.Items, 1)
	assert.Equal(t, TabExportBundle{ID: "rec_1", Title: "example.com", Note: "From Vault",
		Bundle: FormBundle{Form: "add", Value: "dsealed.v2.x"},
		Expect: map[string]string{"site": "https://example.com", "alias": "Zoë 👩‍👩‍👧"}}, b.Items[0])
	b, err = ParseTabExportBundles([]byte(`{"items":[]}`))
	require.NoError(t, err, "every row asked for is gone")
	assert.Empty(t, b.Items)

	many := make([]string, TabMaxExportIDs+1)
	for i := range many {
		many[i] = strings.Replace(item, "rec_1", fmt.Sprintf("rec_%d", i), 1)
	}
	eight := `{"a":"","b":"","c":"","d":"","e":"","f":"","g":"","h":""}`
	_, err = ParseTabExportBundles([]byte(`{"items":[` + strings.Replace(item, `{"site":"https://example.com","alias":"Zoë 👩‍👩‍👧"}`, eight, 1) + `]}`))
	require.NoError(t, err, "eight expect entries")
	for name, raw := range map[string]string{
		"no list":         `{}`,
		"51 items":        `{"items":[` + strings.Join(many, ",") + `]}`,
		"a repeated id":   `{"items":[` + item + `,` + item + `]}`,
		"no title":        `{"items":[` + strings.Replace(item, `"title":"example.com"`, `"title":""`, 1) + `]}`,
		"a long note":     `{"items":[` + strings.Replace(item, "From Vault", strings.Repeat("n", TabMaxExportNote+1), 1) + `]}`,
		"a bad form":      `{"items":[` + strings.Replace(item, `"form":"add"`, `"form":"1add"`, 1) + `]}`,
		"no value":        `{"items":[` + strings.Replace(item, `"value":"dsealed.v2.x"`, `"value":""`, 1) + `]}`,
		"no bundle":       `{"items":[{"id":"rec_1","title":"t"}]}`,
		"nine expects":    `{"items":[` + strings.Replace(item, `{"site":"https://example.com","alias":"Zoë 👩‍👩‍👧"}`, strings.TrimSuffix(eight, "}")+`,"i":""}`, 1) + `]}`,
		"a long expect":   `{"items":[` + strings.Replace(item, "https://example.com", strings.Repeat("é", 257), 1) + `]}`,
		"an expect tab":   `{"items":[` + strings.Replace(item, "https://example.com", `a\tb`, 1) + `]}`,
		"an expect LSEP":  `{"items":[` + strings.Replace(item, "https://example.com", `a\u2028b`, 1) + `]}`,
		"an expect key":   `{"items":[` + strings.Replace(item, `"site":`, `"si-te":`, 1) + `]}`,
		"a wrong type":    `{"items":[` + strings.Replace(item, `"value":"dsealed.v2.x"`, `"value":7`, 1) + `]}`,
		"too large":       `{"items":[],"x":"` + strings.Repeat("x", TabMaxDocumentBytes) + `"}`,
		"not JSON at all": `nope`,
	} {
		_, err := ParseTabExportBundles([]byte(raw))
		var te *TabError
		assert.ErrorAs(t, err, &te, name)
	}
}
