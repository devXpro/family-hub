package contract

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateNotifyAndTabAccept(t *testing.T) {
	m := validManifest(t)
	m.Notify = []string{NotifyAlert, NotifyCall}
	m.Tab = &Tab{Title: map[string]string{"en": "Notes", "ru": "Notes (ru)", "pt-BR": "Notas", "zh-Hans": "笔记"}, Icon: "list"}
	assert.Empty(t, Validate(m))
	m.Notify = []string{NotifyConfirm}
	assert.Empty(t, Validate(m), "confirmations alone")
	m.Notify = []string{NotifyAlert, NotifyCall, NotifyConfirm}
	assert.Empty(t, Validate(m), "every kind")

	m.Notify = []string{NotifyCall}
	m.Tab.Title = map[string]string{"en": strings.Repeat("é", TabMaxTitle)}
	assert.Empty(t, Validate(m), "TabMaxTitle characters, counted in code points")

	m = validManifest(t)
	for name := range TabIcons {
		m.Tab = &Tab{Title: map[string]string{"en": "Tab"}, Icon: name}
		assert.Empty(t, Validate(m), name)
	}
}

func TestValidateNotifyAndTabRefuse(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(m *Manifest)
		code   string
		field  string
	}{
		{"empty notify", func(m *Manifest) { m.Notify = []string{} }, "notify", "notify"},
		{"unknown kind", func(m *Manifest) { m.Notify = []string{"alert", "sms"} }, "notify", "notify[1]"},
		{"kind case", func(m *Manifest) { m.Notify = []string{"Alert"} }, "notify", "notify[0]"},
		{"duplicate kind", func(m *Manifest) { m.Notify = []string{"call", "alert", "call"} }, "notify", "notify[2]"},
		{"duplicate confirm", func(m *Manifest) { m.Notify = []string{"confirm", "confirm"} }, "notify", "notify[1]"},
		{"no en", func(m *Manifest) { m.Tab.Title = map[string]string{"ru": "Notes (ru)"} }, "tab.title", "tab.title"},
		{"no titles", func(m *Manifest) { m.Tab.Title = nil }, "tab.title", "tab.title"},
		{"blank en", func(m *Manifest) { m.Tab.Title["en"] = "  " }, "tab.title", "tab.title"},
		{"en too long", func(m *Manifest) { m.Tab.Title["en"] = strings.Repeat("x", TabMaxTitle+1) }, "tab.title", "tab.title.en"},
		{"ru too long", func(m *Manifest) { m.Tab.Title["ru"] = strings.Repeat("é", TabMaxTitle+1) }, "tab.title", "tab.title.ru"},
		{"ru empty", func(m *Manifest) { m.Tab.Title["ru"] = "" }, "tab.title", "tab.title.ru"},
		{"language key upper case", func(m *Manifest) { m.Tab.Title["EN"] = "x" }, "tab.title", "tab.title.EN"},
		{"language key long", func(m *Manifest) { m.Tab.Title["english"] = "x" }, "tab.title", "tab.title.english"},
		{"language key underscore", func(m *Manifest) { m.Tab.Title["pt_BR"] = "x" }, "tab.title", "tab.title.pt_BR"},
		{"language key empty", func(m *Manifest) { m.Tab.Title[""] = "x" }, "tab.title", "tab.title."},
		{"no icon", func(m *Manifest) { m.Tab.Icon = "" }, "tab.icon", "tab.icon"},
		{"unknown icon", func(m *Manifest) { m.Tab.Icon = "rocket" }, "tab.icon", "tab.icon"},
		{"icon case", func(m *Manifest) { m.Tab.Icon = "List" }, "tab.icon", "tab.icon"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := validManifest(t)
			m.Notify = []string{NotifyAlert}
			m.Tab = &Tab{Title: map[string]string{"en": "Notes", "ru": "Notes (ru)"}, Icon: "list"}
			tt.mutate(&m)
			ps := Validate(m)
			require.Len(t, ps, 1, "problems: %v", ps)
			assert.Equal(t, tt.code, ps[0].Code)
			assert.Equal(t, tt.field, ps[0].Field)
			assert.NotEmpty(t, ps[0].Message)
		})
	}
}

func TestParseNotifyAndTab(t *testing.T) {
	m, err := Parse([]byte(validYAML + "\nnotify: [alert, call]\ntab:\n  title: {en: Notes, ru: Notes (ru)}\n  icon: list\n"))
	require.NoError(t, err)
	assert.Equal(t, []string{"alert", "call"}, m.Notify)
	assert.Equal(t, &Tab{Title: map[string]string{"en": "Notes", "ru": "Notes (ru)"}, Icon: "list"}, m.Tab)
	assert.Empty(t, Validate(m))

	m, err = Parse([]byte(validYAML + "\nnotify: []\n"))
	require.NoError(t, err)
	ps := Validate(m)
	require.Len(t, ps, 1)
	assert.Equal(t, "notify", ps[0].Code, "an empty list in the YAML is refused, an absent one is fine")

	m, err = Parse([]byte(validYAML + "\ntab: {}\n"))
	require.NoError(t, err)
	assert.Len(t, Validate(m), 2, "no en title and no icon")
}
