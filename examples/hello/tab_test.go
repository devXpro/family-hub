package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

// hubCall plays the hub: one signed call to a /hub/v1 endpoint for a person of an account, with Accept-Language lang.
// scope "" sends no identity.
func hubCall(t *testing.T, ts *httptest.Server, signer *contract.Signer, method, path, scope, account, lang string,
	body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, ts.URL+path, bytes.NewReader(body))
	require.NoError(t, err)
	if lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if scope != "" {
		now := time.Now().Unix()
		c := contract.IdentityClaims{Issuer: issuer, Audience: "hello", Client: contract.ClientHub, Scope: scope,
			IssuedAt: now, ExpiresAt: now + 60, ID: rand.Text(), Method: method, Target: req.URL.RequestURI(),
			BodyHash: contract.BodyHash(body)}
		if scope != contract.ScopeOutbox {
			c.Subject, c.Account, c.Name, c.Role = "per_"+account, account, "Alice", "owner"
		}
		tok, err := signer.Sign(c)
		require.NoError(t, err)
		req.Header.Set(contract.IdentityHeader, tok)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, answer
}

func getTab(t *testing.T, ts *httptest.Server, signer *contract.Signer, account, lang string) contract.TabDocument {
	t.Helper()
	status, body := hubCall(t, ts, signer, http.MethodGet, contract.PathTab, contract.ScopeTab, account, lang, nil)
	require.Equal(t, http.StatusOK, status, string(body))
	doc, err := contract.ParseTabDocument(body)
	require.NoError(t, err, "the module's document follows the contract")
	return doc
}

func TestTabShowsTheFamilysNotes(t *testing.T) {
	ts, signer := start(t)
	a := connect(t, ts, signer, "acc_a")

	doc := getTab(t, ts, signer, "acc_a", "en")
	assert.Equal(t, "Notes", doc.Title)
	assert.Empty(t, doc.Sections)
	require.NotNil(t, doc.Empty)
	assert.Equal(t, "No notes yet", doc.Empty.Title)

	callText(t, a, "note_add", map[string]any{"text": "buy milk"})
	callText(t, a, "note_add", map[string]any{"text": "call the school\nask about Friday's trip"})
	callText(t, a, "note_add", map[string]any{"text": strings.Repeat("é", 250)})

	doc = getTab(t, ts, signer, "acc_a", "en")
	require.Len(t, doc.Sections, 1)
	rows := doc.Sections[0].Rows
	require.Len(t, rows, 3)
	assert.Equal(t, "n3", rows[0].ID, "newest first")
	assert.Equal(t, strings.Repeat("é", 199)+"…", rows[0].Title, "a long note is cut to the title's limit")
	assert.Equal(t, "call the school", rows[1].Title)
	assert.Equal(t, "ask about Friday's trip", rows[1].Subtitle)
	assert.Equal(t, "buy milk", rows[2].Title)
	assert.Equal(t, []contract.TabAction{{ID: "edit", Title: "Edit", Form: "note"}, {ID: "delete", Title: "Delete",
		Style: contract.ActionDestructive, Confirm: "Delete this note?"}}, rows[2].Actions)
	assert.Equal(t, []contract.TabAction{{ID: "add", Title: "Add", Form: "note", Icon: "plus"}}, doc.Actions,
		"Add is an action of the whole document")

	other := getTab(t, ts, signer, "acc_b", "en")
	assert.Empty(t, other.Sections, "another family sees none of them")
}

func TestTabSpeaksTheLanguageOfTheViewer(t *testing.T) {
	ts, signer := start(t)
	callText(t, connect(t, ts, signer, "acc_a"), "note_add", map[string]any{"text": "milk"})
	for lang, want := range map[string]string{"ru": russian.title, "ru-RU": russian.title, "RU": russian.title, "en": "Notes", "de": "Notes",
		"": "Notes"} {
		doc := getTab(t, ts, signer, "acc_a", lang)
		assert.Equal(t, want, doc.Title, "language %q", lang)
	}
	doc := getTab(t, ts, signer, "acc_a", "ru")
	assert.Equal(t, russian.delete, doc.Sections[0].Rows[0].Actions[1].Title)
}

func TestTabShowsTheGreetingAboveTheNotes(t *testing.T) {
	ts, signer := start(t)
	callText(t, connect(t, ts, signer, "acc_a"), "note_add", map[string]any{"text": "x"})
	put, err := json.Marshal(contract.SetupRequest{Values: map[string]string{"greeting": "Our list"}})
	require.NoError(t, err)
	status, _ := hubCall(t, ts, signer, http.MethodPut, contract.PathSetup, contract.ScopeSetup, "acc_a", "", put)
	require.Equal(t, http.StatusOK, status)
	doc := getTab(t, ts, signer, "acc_a", "en")
	assert.Equal(t, "Our list", doc.Sections[0].Title)
}

func TestTabIsCappedAtTheRowLimit(t *testing.T) {
	s := newStore()
	for range contract.TabMaxRows + 50 {
		_, err := s.add("acc_a", "x")
		require.NoError(t, err)
	}
	doc := s.tabDocument("acc_a", english)
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	_, err = contract.ParseTabDocument(raw)
	require.NoError(t, err)
	assert.Len(t, doc.Sections[0].Rows, contract.TabMaxRows)
}

func TestTabActionDeletesANote(t *testing.T) {
	ts, signer := start(t)
	a := connect(t, ts, signer, "acc_a")
	callText(t, a, "note_add", map[string]any{"text": "one"})
	callText(t, a, "note_add", map[string]any{"text": "two"})
	do := func(account, lang, section, row, action string) (int, []byte) {
		body, err := json.Marshal(contract.TabActionRequest{Section: section, Row: row, Action: action})
		require.NoError(t, err)
		return hubCall(t, ts, signer, http.MethodPost, contract.PathTabAction, contract.ScopeTab, account, lang, body)
	}

	status, body := do("acc_a", "en", "notes", "n1", "delete")
	require.Equal(t, http.StatusOK, status, string(body))
	res, err := contract.ParseTabActionResult(body)
	require.NoError(t, err)
	assert.Equal(t, "Note deleted", res.Toast)
	require.NotNil(t, res.Document)
	require.Len(t, res.Document.Sections[0].Rows, 1)
	assert.Equal(t, "two", res.Document.Sections[0].Rows[0].Title)
	assert.Equal(t, "1. two\n", callText(t, a, "note_list", nil), "the tool sees the change too")

	status, body = do("acc_a", "ru", "notes", "n1", "delete")
	assert.Equal(t, http.StatusNotFound, status, "deleted twice")
	var refusal struct{ Error, Message string }
	require.NoError(t, json.Unmarshal(body, &refusal))
	assert.Equal(t, russian.gone, refusal.Message, "the refusal is in the viewer's language")

	status, _ = do("acc_b", "en", "notes", "n2", "delete")
	assert.Equal(t, http.StatusNotFound, status, "another family's note id names nothing")
	status, _ = do("acc_a", "en", "other", "n2", "delete")
	assert.Equal(t, http.StatusNotFound, status)
	status, _ = do("acc_a", "en", "notes", "n2", "archive")
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "1. two\n", callText(t, a, "note_list", nil), "nothing of that deleted anything")

	status, _ = hubCall(t, ts, signer, http.MethodPost, contract.PathTabAction, contract.ScopeTab, "acc_a", "en", []byte(`nope`))
	assert.Equal(t, http.StatusBadRequest, status)
}

func TestTabEndpointsCheckTheIdentity(t *testing.T) {
	ts, signer := start(t)
	for _, c := range []struct{ method, path, scope string }{
		{http.MethodGet, contract.PathTab, ""},
		{http.MethodGet, contract.PathTab, contract.ScopeStatus},
		{http.MethodGet, contract.PathTab, contract.ScopeMCP},
		{http.MethodPost, contract.PathTabAction, ""},
		{http.MethodPost, contract.PathTabAction, contract.ScopeStatus},
	} {
		body := []byte(`{"section":"notes","row":"n1","action":"delete"}`)
		status, _ := hubCall(t, ts, signer, c.method, c.path, c.scope, "acc_a", "en", body)
		assert.Equal(t, http.StatusUnauthorized, status, "%s %s as %q", c.method, c.path, c.scope)
	}
}
