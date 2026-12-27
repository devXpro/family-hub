package tabs_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// editForm has one field of each new type: an emoji, a text, a textarea, a choice with static options and people
// whose options the module sends per opening.
var editForm = contract.Form{
	Title: map[string]string{"en": "Edit"},
	Fields: []contract.SetupField{
		{Key: "emoji", Label: map[string]string{"en": "Emoji"}, Type: contract.FieldEmoji},
		{Key: "title", Label: map[string]string{"en": "Title"}, Type: contract.FieldText, Required: true},
		{Key: "body", Label: map[string]string{"en": "Text"}, Type: contract.FieldTextarea},
		{Key: "alert", Label: map[string]string{"en": "Alert"}, Type: contract.FieldChoice, Required: true,
			Options: []contract.FieldOption{
				{ID: "call", Label: map[string]string{"en": "Call", "ru": "Zvonok", "pt": "Chamada"}, Emoji: "📞"},
				{ID: "none", Label: map[string]string{"en": "None"}}}},
		{Key: "people", Label: map[string]string{"en": "For"}, Type: contract.FieldPeople, Required: true},
		{Key: "fixed", Label: map[string]string{"en": "Fixed"}, Type: contract.FieldPeople,
			Options: []contract.FieldOption{{ID: "a", Label: map[string]string{"en": "A"}}, {ID: "b", Label: map[string]string{"en": "B"}}}},
	},
}

func (e *env) fieldsModule(id string) {
	e.t.Helper()
	e.deploy(contract.Manifest{Contract: 1, ID: id, Name: id, Version: "1.0.0",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "read_x", Title: "Read", Access: "read"}}, Tab: notesTab,
		Forms: map[string]contract.Form{"edit_note": editForm}}, core.Visibility{All: true})
}

func TestGetFormNewFields(t *testing.T) {
	e := newEnv(t)
	e.fieldsModule("notes")
	e.enable("notes")
	tok := e.session(e.member)
	const path = "/api/account/modules/notes/forms/edit_note?action=edit&section=mine&row=n1"
	e.caller.state = contract.FormState{
		Values: map[string]string{"emoji": "🥛", "title": "Milk", "body": "a\nb", "alert": "call", "people": "p2"},
		Options: map[string][]contract.FormOption{"people": {
			{ID: "p1", Label: "Alice", Initial: "A", Me: true}, {ID: "p2", Label: "Bella", Emoji: "🙂"}}}}

	w := e.do(http.MethodGet, path+"&lang=ru", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"id":"edit_note","title":{"en":"Edit"},"fields":[
	  {"key":"emoji","label":{"en":"Emoji"},"type":"emoji","required":false,"value":"🥛"},
	  {"key":"title","label":{"en":"Title"},"type":"text","required":true,"value":"Milk"},
	  {"key":"body","label":{"en":"Text"},"type":"textarea","required":false,"value":"a\nb"},
	  {"key":"alert","label":{"en":"Alert"},"type":"choice","required":true,
	   "options":[{"id":"call","label":"Zvonok","emoji":"📞"},{"id":"none","label":"None"}],"value":"call"},
	  {"key":"people","label":{"en":"For"},"type":"people","required":true,
	   "options":[{"id":"p1","label":"Alice","initial":"A","me":true},{"id":"p2","label":"Bella","emoji":"🙂"}],"value":"p2"},
	  {"key":"fixed","label":{"en":"Fixed"},"type":"people","required":false,
	   "options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}]}`, w.Body.String())

	// The module's options for a field replace the manifest's; the language falls back to its base, then English.
	e.caller.state = contract.FormState{Options: map[string][]contract.FormOption{
		"alert": {{ID: "only", Label: "Only"}}}}
	w = e.do(http.MethodGet, path+"&lang=pt-BR", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"options":[{"id":"only","label":"Only"}]`)
	assert.Contains(t, w.Body.String(), `"label":"A"`, "the static options of the other field stay")
	e.caller.state = contract.FormState{}
	w = e.do(http.MethodGet, path+"&lang=pt-BR", nil, tok)
	assert.Contains(t, w.Body.String(), `{"id":"call","label":"Chamada","emoji":"📞"}`)
	w = e.do(http.MethodGet, path+"&lang=de", nil, tok)
	assert.Contains(t, w.Body.String(), `{"id":"call","label":"Call","emoji":"📞"}`)
	assert.Contains(t, w.Body.String(), `"type":"people","required":true}`, "a people field with no options has none to show")
	assert.NotContains(t, w.Body.String(), `"options":null`)
}

func TestPostFormNewFields(t *testing.T) {
	e := newEnv(t)
	e.fieldsModule("notes")
	e.enable("notes")
	tok := e.session(e.owner)
	const path = "/api/account/modules/notes/forms/edit_note"
	form := func(values map[string]string) map[string]any {
		return map[string]any{"values": values, "section": "mine", "row": "n1", "action": "edit"}
	}
	tests := []struct {
		name   string
		values map[string]string
		ok     bool
	}{
		{"every field", map[string]string{"emoji": "🥛", "title": "Milk", "body": "a\nb", "alert": "none", "people": "p2,p1",
			"fixed": "a,b"}, true},
		{"empty values", map[string]string{"emoji": "", "body": "", "alert": "", "people": "", "fixed": ""}, true},
		{"a textarea of 4000 characters in 8000 bytes", map[string]string{"body": strings.Repeat("я", contract.FormMaxTextarea)}, true},
		{"people not among the module's per-opening options", map[string]string{"people": "anyone,at-all"}, true},
		{"a textarea of 4001 characters", map[string]string{"body": strings.Repeat("a", contract.FormMaxTextarea+1)}, false},
		{"a textarea above its byte cap", map[string]string{"body": strings.Repeat("😀", contract.FormMaxTextarea+1)}, false},
		{"an emoji of letters", map[string]string{"emoji": "ab"}, false},
		{"two long emoji", map[string]string{"emoji": "🥛🥛🥛🥛🥛"}, false},
		{"a choice that is no option", map[string]string{"alert": "sms"}, false},
		{"a choice that is no id", map[string]string{"alert": "no way"}, false},
		{"a choice of two", map[string]string{"alert": "call,none"}, false},
		{"people with a repeat", map[string]string{"people": "p1,p1"}, false},
		{"people with an empty id", map[string]string{"people": "p1,"}, false},
		{"people with a bad id", map[string]string{"people": "p 1"}, false},
		{"people above the cap", map[string]string{"people": strings.TrimSuffix(strings.Repeat("x,", contract.FormMaxOptions+1), ",")},
			false},
		{"people outside the static options", map[string]string{"fixed": "a,c"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(e.caller.submits)
			w := e.do(http.MethodPost, path, form(tt.values), tok)
			if tt.ok {
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Len(t, e.caller.submits, before+1)
				return
			}
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Equal(t, "invalid", errOf(t, w).Error)
			assert.Len(t, e.caller.submits, before, "the module was not asked")
			for _, v := range tt.values {
				if len(v) > 8 {
					continue
				}
				assert.NotContains(t, w.Body.String(), "\""+v+"\"", "the answer never repeats a value")
			}
		})
	}
}
