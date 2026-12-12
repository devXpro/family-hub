//go:build integration

package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

// actionOf finds the action id among actions.
func actionOf(t *testing.T, actions []contract.TabAction, id string) contract.TabAction {
	t.Helper()
	for _, a := range actions {
		if a.ID == id {
			return a
		}
	}
	require.Failf(t, "no such action", "%s in %v", id, actions)
	return contract.TabAction{}
}

// formJSON is GET /api/account/modules/{id}/forms/{form} as the apps read it.
type formJSON struct {
	ID          string            `json:"id"`
	Title       map[string]string `json:"title"`
	Description map[string]string `json:"description"`
	Submit      map[string]string `json:"submit"`
	Fields      []struct {
		Key          string            `json:"key"`
		Label        map[string]string `json:"label"`
		Type         string            `json:"type"`
		Required     bool              `json:"required"`
		Autocomplete string            `json:"autocomplete"`
		Scan         string            `json:"scan"`
		Pins         string            `json:"pins"`
		Value        string            `json:"value"`
	} `json:"fields"`
	Key    *contract.SealKey `json:"key"`
	Notice string            `json:"notice"`
}

// formRefused is the hub's 422 of a module's refusal of a form.
type formRefused struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Field   string `json:"field"`
	Code    string `json:"code"`
}

// TestEndToEndForms opens and sends hello's form through the real stack: the browser's session → the hub's form
// routes → signed calls with scope form to the container → the state and the answer checked by the hub. A value
// sealed in the "browser" opens in the module and nowhere else; a document action reaches the module; a switched-off,
// a hidden module and a form the module does not declare are refused before the module is asked.
func TestEndToEndForms(t *testing.T) {
	h := startHub(t)
	alice := h.browser()
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	token := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(token)
	me := alice.register(h.device(), token, "Alice", "Family")
	alice.json(http.MethodPut, "/api/admin/modules/hello/visibility", map[string]any{"all": true, "accounts": []string{}},
		http.StatusOK, nil)
	const base = "/api/account/modules/hello/forms/note"
	const addQuery = "?lang=en&section=&row=&action=add"

	// Switched off: no form.
	status, _, body := alice.do(http.MethodGet, base+addQuery, nil)
	require.Equal(t, http.StatusForbidden, status, string(body))
	assert.Contains(t, string(body), "module_off")
	alice.json(http.MethodPost, "/api/account/modules/hello/enable", nil, http.StatusNoContent, nil)

	// The tab's own "Add" opens the form.
	var doc contract.TabDocument
	alice.json(http.MethodGet, "/api/account/modules/hello/tab?lang=en", nil, http.StatusOK, &doc)
	add := actionOf(t, doc.Actions, "add")
	assert.Equal(t, "note", add.Form, "a document action that opens a form")

	var form formJSON
	alice.json(http.MethodGet, base+addQuery, nil, http.StatusOK, &form)
	assert.Equal(t, "note", form.ID)
	assert.Equal(t, "Note", form.Title["en"])
	assert.NotEmpty(t, form.Description["en"])
	assert.Equal(t, "Save", form.Submit["en"])
	require.Len(t, form.Fields, 3)
	assert.Equal(t, []string{"text", "datetime", "sealed"},
		[]string{form.Fields[0].Type, form.Fields[1].Type, form.Fields[2].Type})
	assert.True(t, form.Fields[0].Required)
	assert.Equal(t, "qr", form.Fields[0].Scan, "the app offers its camera for the note's text")
	assert.Empty(t, form.Fields[0].Pins)
	assert.Equal(t, "current-password", form.Fields[2].Autocomplete)
	for _, f := range form.Fields {
		assert.Empty(t, f.Value, "nothing to prefill for a new note")
	}
	require.NotNil(t, form.Key, "the form has a sealed field: the module's key comes with it")
	require.NoError(t, sealed.CheckKey(*form.Key))
	assert.NotEmpty(t, form.Notice)

	// The browser seals the secret to the module's key with the form label, and sends the form.
	marker := "fh-form-marker-" + randHex(12)
	textMarker := "fh-form-text-" + randHex(8)
	value, err := sealed.SealForm(*form.Key, []byte(marker), "hello", string(me.Account.ID), string(me.Person.ID),
		"note", "secret")
	require.NoError(t, err)
	status, _, body = alice.do(http.MethodPost, base+"?lang=en", map[string]any{"section": "", "row": "",
		"action": "add", "values": map[string]string{"text": textMarker, "when": "2026-12-12T09:30+01:00",
			"secret": value}})
	require.Equal(t, http.StatusOK, status, string(body))
	res, err := contract.ParseTabActionResult(body)
	require.NoError(t, err)
	assert.Equal(t, "Note added", res.Toast)
	require.NotNil(t, res.Document)
	require.Len(t, res.Document.Sections, 1)
	row := res.Document.Sections[0].Rows[0]
	assert.Equal(t, textMarker, row.Title)
	assert.Equal(t, "12 Dec 09:30", row.Detail)
	require.NotNil(t, row.Badge, "the module opened the sealed secret")
	assert.Equal(t, "secret", row.Badge.Text)

	// "Edit" on the row opens the same form with the note's values.
	edit := actionOf(t, row.Actions, "edit")
	assert.Equal(t, "note", edit.Form)
	editQuery := "?lang=en&section=" + res.Document.Sections[0].ID + "&row=" + row.ID + "&action=" + edit.ID
	alice.json(http.MethodGet, base+editQuery, nil, http.StatusOK, &form)
	assert.Equal(t, textMarker, form.Fields[0].Value, "prefilled")
	assert.Equal(t, "2026-12-12T09:30+01:00", form.Fields[1].Value, "a datetime is prefilled too")
	assert.Empty(t, form.Fields[2].Value, "a sealed field never is")

	// The module refuses: its sentence at its field, with its code.
	status, _, body = alice.do(http.MethodPost, base, map[string]any{"section": res.Document.Sections[0].ID,
		"row": row.ID, "action": edit.ID, "values": map[string]string{"text": "   "}})
	require.Equal(t, http.StatusUnprocessableEntity, status, string(body))
	var refused formRefused
	require.NoError(t, json.Unmarshal(body, &refused))
	assert.Equal(t, formRefused{Error: "form_refused", Message: "Write something first.", Field: "text",
		Code: "invalid_text"}, refused)

	// A value sealed to a key the module does not hold: key_expired, and the app reads the form again.
	old, err := sealed.NewKeyPair()
	require.NoError(t, err)
	stale, err := sealed.SealForm(old.Public(), []byte(marker), "hello", string(me.Account.ID), string(me.Person.ID),
		"note", "secret")
	require.NoError(t, err)
	status, _, body = alice.do(http.MethodPost, base, map[string]any{"action": "add",
		"values": map[string]string{"text": "again", "secret": stale}})
	require.Equal(t, http.StatusUnprocessableEntity, status, string(body))
	refused = formRefused{}
	require.NoError(t, json.Unmarshal(body, &refused))
	assert.Equal(t, "form_refused", refused.Error)
	assert.Equal(t, contract.FormErrorKeyExpired, refused.Code)
	assert.Equal(t, "secret", refused.Field)

	// What the hub refuses before the module is asked: a plaintext for the sealed field, a datetime without its
	// offset, a key the form does not have, ids of no action.
	for name, b := range map[string]map[string]any{
		"plaintext":        {"action": "add", "values": map[string]string{"text": "x", "secret": marker}},
		"no offset":        {"action": "add", "values": map[string]string{"text": "x", "when": "2026-12-12T09:30"}},
		"an unknown key":   {"action": "add", "values": map[string]string{"text": "x", "colour": "red"}},
		"half of a row":    {"section": "notes", "action": "edit", "values": map[string]string{"text": "x"}},
		"no action at all": {"values": map[string]string{"text": "x"}},
	} {
		status, _, body = alice.do(http.MethodPost, base, b)
		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", name, body)
		assert.Contains(t, string(body), `"error":"invalid"`, name)
	}
	status, _, _ = alice.do(http.MethodGet, "/api/account/modules/hello/forms/nope"+addQuery, nil)
	assert.Equal(t, http.StatusNotFound, status, "a form the module does not declare")
	var notes string
	s := h.mcpSession("hello", alice.connect("hello", chatgptReturn, "ChatGPT"))
	notes = callText(t, s, "note_list", nil)
	assert.Equal(t, 1, strings.Count(notes, "\n"), "only the one note was added: %s", notes)

	// A document action posted as a plain action reaches the module (section and row empty); hello asks an app
	// that predates forms to update.
	status, _, body = alice.do(http.MethodPost, "/api/account/modules/hello/tab/action?lang=en",
		map[string]string{"section": "", "row": "", "action": "add"})
	require.Equal(t, http.StatusUnprocessableEntity, status, string(body))
	assert.Contains(t, string(body), `"error":"action_refused"`)
	assert.Contains(t, string(body), "Update the app")

	// Switched off for the family, then hidden from it: refused before the module is asked.
	alice.json(http.MethodPost, "/api/account/modules/hello/disable", nil, http.StatusNoContent, nil)
	status, _, body = alice.do(http.MethodGet, base+addQuery, nil)
	assert.Equal(t, http.StatusForbidden, status, string(body))
	status, _, body = alice.do(http.MethodPost, base, map[string]any{"action": "add", "values": map[string]string{"text": "x"}})
	assert.Equal(t, http.StatusForbidden, status, string(body))
	alice.json(http.MethodPost, "/api/account/modules/hello/enable", nil, http.StatusNoContent, nil)
	alice.json(http.MethodPut, "/api/admin/modules/hello/visibility", map[string]any{"all": false, "accounts": []string{}},
		http.StatusOK, nil)
	status, _, _ = alice.do(http.MethodGet, base+addQuery, nil)
	assert.Equal(t, http.StatusNotFound, status, "a hidden module has no forms")
	status, _, _ = alice.do(http.MethodPost, base, map[string]any{"action": "add", "values": map[string]string{"text": "x"}})
	assert.Equal(t, http.StatusNotFound, status)
	anon := h.browser()
	status, _, _ = anon.do(http.MethodGet, base+addQuery, nil)
	assert.Equal(t, http.StatusUnauthorized, status)

	// The secret and the sealed values appear in no log line, no document of the hub's database and no answer; the
	// note's text is the module's to keep, never the hub's.
	logs, db, answers := h.allLogs(), h.dumpDatabase(), strings.Join(h.answers, "\n")
	for _, n := range []string{marker, value, stale} {
		assert.NotContains(t, logs, n, "a log line")
		assert.NotContains(t, db, n, "the database")
		assert.NotContains(t, answers, n, "an answer")
	}
	assert.NotContains(t, logs, textMarker, "a log line")
	assert.NotContains(t, db, textMarker, "the database")
	assert.NotEmpty(t, db, "the dump reads the hub's database")
}
