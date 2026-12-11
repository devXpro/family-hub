package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

const notePath = "/hub/v1/forms/note"

// getForm plays the hub opening the form with an action, and returns the parsed state.
func getForm(t *testing.T, ts *httptest.Server, signer *contract.Signer, account, query string) (int, contract.FormState,
	[]byte) {
	t.Helper()
	status, body := hubCall(t, ts, signer, http.MethodGet, notePath+query, contract.ScopeForm, account, "en", nil)
	var st contract.FormState
	if status == http.StatusOK {
		var err error
		st, err = contract.ParseFormState(body, mustManifest(t).Forms["note"])
		require.NoError(t, err, "the state follows the contract")
	}
	return status, st, body
}

// postForm plays the hub sending the form for a person of acc_a.
func postForm(t *testing.T, ts *httptest.Server, signer *contract.Signer, req contract.FormRequest) (int,
	[]byte) {
	t.Helper()
	body, err := json.Marshal(req)
	require.NoError(t, err)
	return hubCall(t, ts, signer, http.MethodPost, notePath, contract.ScopeForm, "acc_a", "en", body)
}

func mustManifest(t *testing.T) contract.Manifest {
	t.Helper()
	data, err := os.ReadFile(contract.ManifestFile)
	require.NoError(t, err)
	m, err := contract.Parse(data)
	require.NoError(t, err)
	return m
}

func refusalOf(t *testing.T, body []byte) contract.FormRefusal {
	t.Helper()
	var r contract.FormRefusal
	require.NoError(t, json.Unmarshal(body, &r), string(body))
	require.NotEmpty(t, r.Message, "a refusal always has a sentence for the person")
	return r
}

func TestFormAddsANote(t *testing.T) {
	ts, signer := start(t)
	status, st, body := getForm(t, ts, signer, "acc_a", "?section=&row=&action=add")
	require.Equal(t, http.StatusOK, status, string(body))
	require.NotNil(t, st.Key, "the form has a sealed field: the state carries the key")
	require.NoError(t, sealed.CheckKey(*st.Key))
	assert.Empty(t, st.Values, "a new note has nothing to prefill")
	assert.NotEmpty(t, st.Notice)

	secret, err := sealed.SealForm(*st.Key, []byte("open sesame"), "hello", "acc_a", "per_acc_a", "note", "secret")
	require.NoError(t, err)
	status, body = postForm(t, ts, signer, contract.FormRequest{Action: "add", Values: map[string]string{
		"text": "Dentist\nbring the card", "when": "2026-12-12T09:30+01:00", "secret": secret}})
	require.Equal(t, http.StatusOK, status, string(body))
	res, err := contract.ParseTabActionResult(body)
	require.NoError(t, err)
	assert.Equal(t, "Note added", res.Toast)
	require.NotNil(t, res.Document)
	require.NoError(t, contract.CheckTabForms(*res.Document, mustManifest(t).Forms))
	require.Len(t, res.Document.Sections, 1)
	row := res.Document.Sections[0].Rows[0]
	assert.Equal(t, "Dentist", row.Title)
	assert.Equal(t, "bring the card", row.Subtitle)
	assert.Equal(t, "12 Dec 09:30", row.Detail, "in the time zone it was picked in")
	require.NotNil(t, row.Badge, "the secret opened")
	assert.Equal(t, "secret", row.Badge.Text)
	assert.NotContains(t, string(body), "open sesame", "the secret is never echoed")

	// Without a date-time or a secret.
	status, body = postForm(t, ts, signer, contract.FormRequest{Action: "add",
		Values: map[string]string{"text": "milk", "when": "", "secret": ""}})
	require.Equal(t, http.StatusOK, status, string(body))
	res, err = contract.ParseTabActionResult(body)
	require.NoError(t, err)
	row = res.Document.Sections[0].Rows[0]
	assert.Equal(t, "milk", row.Title)
	assert.Empty(t, row.Detail)
	assert.Nil(t, row.Badge)

	doc := getTab(t, ts, signer, "acc_b", "en")
	assert.Empty(t, doc.Sections, "another family sees none of them")
}

func TestFormEditsANote(t *testing.T) {
	ts, signer := start(t)
	status, body := postForm(t, ts, signer, contract.FormRequest{Action: "add",
		Values: map[string]string{"text": "call the school", "when": "2026-12-14T08:00:00-05:00"}})
	require.Equal(t, http.StatusOK, status, string(body))

	status, st, body := getForm(t, ts, signer, "acc_a", "?section=notes&row=n1&action=edit")
	require.Equal(t, http.StatusOK, status, string(body))
	assert.Equal(t, map[string]string{"text": "call the school", "when": "2026-12-14T08:00:00-05:00"}, st.Values,
		"the note's own values, to edit")

	status, body = postForm(t, ts, signer, contract.FormRequest{Section: "notes", Row: "n1", Action: "edit",
		Values: map[string]string{"text": "call the school again", "when": ""}})
	require.Equal(t, http.StatusOK, status, string(body))
	res, err := contract.ParseTabActionResult(body)
	require.NoError(t, err)
	assert.Equal(t, "Note saved", res.Toast)
	assert.Equal(t, "call the school again", res.Document.Sections[0].Rows[0].Title)
	assert.Empty(t, res.Document.Sections[0].Rows[0].Detail)

	status, _, body = getForm(t, ts, signer, "acc_a", "?section=notes&row=n9&action=edit")
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "gone", refusalOf(t, body).Error)
	status, _, body = getForm(t, ts, signer, "acc_b", "?section=notes&row=n1&action=edit")
	assert.Equal(t, http.StatusNotFound, status, "another family's note id names nothing")
	assert.NotContains(t, string(body), "school")
}

func TestFormRefusals(t *testing.T) {
	ts, signer := start(t)
	_, st, _ := getForm(t, ts, signer, "acc_a", "?section=&row=&action=add")
	require.NotNil(t, st.Key)
	other, err := sealed.NewKeyPair()
	require.NoError(t, err)
	seal := func(key contract.SealKey, person, field string) string {
		v, err := sealed.SealForm(key, []byte("x"), "hello", "acc_a", person, "note", field)
		require.NoError(t, err)
		return v
	}
	add := func(values map[string]string) contract.FormRequest {
		return contract.FormRequest{Action: "add", Values: values}
	}
	tests := []struct {
		name   string
		req    contract.FormRequest
		status int
		code   string
		field  string
	}{
		{"no text", add(map[string]string{"when": "2026-12-12T09:00Z"}), 400, "invalid_text", "text"},
		{"blank text", add(map[string]string{"text": "  "}), 400, "invalid_text", "text"},
		{"a date-time without an offset", add(map[string]string{"text": "x", "when": "2026-12-12T09:00"}), 400,
			"invalid_when", "when"},
		{"a secret sealed to an old key", add(map[string]string{"text": "x",
			"secret": seal(other.Public(), "per_acc_a", "secret")}), 400, contract.FormErrorKeyExpired, "secret"},
		{"a secret sealed for another person", add(map[string]string{"text": "x",
			"secret": seal(*st.Key, "per_acc_b", "secret")}), 400, "invalid_secret", "secret"},
		{"a secret sealed for another field", add(map[string]string{"text": "x",
			"secret": seal(*st.Key, "per_acc_a", "text")}), 400, "invalid_secret", "secret"},
		{"an action the tab does not have", contract.FormRequest{Action: "archive",
			Values: map[string]string{"text": "x"}}, 404, "gone", ""},
		{"an edit of a note that is not there", contract.FormRequest{Section: "notes", Row: "n1", Action: "edit",
			Values: map[string]string{"text": "x"}}, 404, "gone", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body := postForm(t, ts, signer, tt.req)
			require.Equal(t, tt.status, status, string(body))
			r := refusalOf(t, body)
			assert.Equal(t, tt.code, r.Error)
			assert.Equal(t, tt.field, r.Field)
		})
	}
	assert.Empty(t, getTab(t, ts, signer, "acc_a", "en").Sections, "nothing was added")

	status, _, body := getForm(t, ts, signer, "acc_a", "?section=&row=&action=archive")
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "gone", refusalOf(t, body).Error)
	status, body = hubCall(t, ts, signer, http.MethodGet, "/hub/v1/forms/other?section=&row=&action=add",
		contract.ScopeForm, "acc_a", "en", nil)
	assert.Equal(t, http.StatusNotFound, status)
	refusalOf(t, body)
}

// TestFormActionPostedByAnOldApp: an app or a hub that predates forms posts "Add" or "Edit" as a plain action; the
// module asks the person to update the app.
func TestFormActionPostedByAnOldApp(t *testing.T) {
	ts, signer := start(t)
	for _, req := range []contract.TabActionRequest{{Action: "add"}, {Section: "notes", Row: "n1", Action: "edit"}} {
		body, err := json.Marshal(req)
		require.NoError(t, err)
		status, answer := hubCall(t, ts, signer, http.MethodPost, contract.PathTabAction, contract.ScopeTab, "acc_a", "en", body)
		assert.Equal(t, http.StatusBadRequest, status)
		assert.Contains(t, refusalOf(t, answer).Message, "Update the app")
	}
}

func TestFormEndpointsCheckTheIdentity(t *testing.T) {
	ts, signer := start(t)
	body := []byte(`{"values":{"text":"x"},"section":"","row":"","action":"add"}`)
	for _, c := range []struct{ method, scope string }{
		{http.MethodGet, ""}, {http.MethodGet, contract.ScopeTab}, {http.MethodGet, contract.ScopeSetup},
		{http.MethodPost, ""}, {http.MethodPost, contract.ScopeTab}, {http.MethodPost, contract.ScopeMCP},
	} {
		var b []byte
		path := notePath + "?section=&row=&action=add"
		if c.method == http.MethodPost {
			b, path = body, notePath
		}
		status, _ := hubCall(t, ts, signer, c.method, path, c.scope, "acc_a", "en", b)
		assert.Equal(t, http.StatusUnauthorized, status, "%s as %q", c.method, c.scope)
	}
	status, _ := hubCall(t, ts, signer, http.MethodGet, contract.PathTab, contract.ScopeForm, "acc_a", "en", nil)
	assert.Equal(t, http.StatusUnauthorized, status, "the tab never takes the form scope")
}
