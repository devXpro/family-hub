package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// noteForm is the form of formsManifest: a text, a datetime and a sealed field.
var noteForm = contract.Form{Title: map[string]string{"en": "New note"}, Fields: []contract.SetupField{
	{Key: "text", Label: map[string]string{"en": "Text"}, Type: contract.FieldText, Required: true},
	{Key: "when", Label: map[string]string{"en": "When"}, Type: contract.FieldDatetime},
	{Key: "secret", Label: map[string]string{"en": "Secret"}, Type: contract.FieldSealed,
		Autocomplete: contract.AutocompleteCurrentPassword},
}}

// formsManifest is hello's manifest with a tab and the form new_note.
func formsManifest() contract.Manifest {
	m := helloManifest()
	m.Tab = &contract.Tab{Title: map[string]string{"en": "Notes"}, Icon: "list"}
	m.Forms = map[string]contract.Form{"new_note": noteForm}
	return m
}

// newFormModule is newTabModule with formsManifest.
func newFormModule(t *testing.T, h *harness) *tabModule {
	t.Helper()
	m := newTabModule(t, h)
	h.registry.put(core.Module{ID: "tabmod", Name: "Tabs", State: core.ModuleRunning, Upstream: m.srv.URL}, formsManifest())
	return m
}

// testSealKey is the public half of pkg/contract/sealed's TEST-ONLY key.
func testSealKey(t *testing.T) contract.SealKey {
	t.Helper()
	raw, err := os.ReadFile("../../pkg/contract/sealed/testdata/test-key.json")
	require.NoError(t, err)
	var k struct {
		KID  string `json:"kid"`
		SPKI string `json:"spki"`
	}
	require.NoError(t, json.Unmarshal(raw, &k))
	return contract.SealKey{KID: k.KID, Alg: "RSA-OAEP-256", SPKI: k.SPKI}
}

func TestCallerForm(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newFormModule(t, h)
	key := testSealKey(t)
	keyJSON, err := json.Marshal(key)
	require.NoError(t, err)
	m.answer(http.StatusOK, `{"key":`+string(keyJSON)+`,"values":{"text":"Milk","when":"2026-12-12T09:00+01:00"},`+
		`"notice":"Seen by\u0000 you only"}`)

	st, err := h.caller.Form(context.Background(), "tabmod", h.alice(), "pt-BR", "new_note", noteForm,
		contract.TabActionRequest{Section: "mine", Row: "n:1", Action: "edit"})
	require.NoError(t, err)
	require.NotNil(t, st.Key)
	assert.Equal(t, key, *st.Key)
	assert.Equal(t, map[string]string{"text": "Milk", "when": "2026-12-12T09:00+01:00"}, st.Values)
	assert.Equal(t, "Seen by you only", st.Notice)

	require.Len(t, m.claims, 1, "the module's verifier let the call through with scope form")
	c := m.claims[0]
	assert.Equal(t, contract.ScopeForm, c.Scope)
	assert.Equal(t, contract.ClientHub, c.Client)
	assert.Equal(t, "per_alice", c.Subject)
	assert.Equal(t, "acc_a", c.Account)
	assert.Equal(t, "Alice", c.Name)
	assert.Equal(t, "owner", c.Role)
	assert.Equal(t, []string{"GET /hub/v1/forms/new_note?section=mine&row=n:1&action=edit"}, m.paths)
	assert.Equal(t, []string{"pt-BR"}, m.gotLang)
	h.requireNoSecrets(t, "Milk", "Seen by")

	// An action of the document: section and row empty, still in the query.
	m.answer(http.StatusOK, `{}`)
	st, err = h.caller.Form(context.Background(), "tabmod", h.alice(), "en", "new_note", noteForm,
		contract.TabActionRequest{Action: "add"})
	require.NoError(t, err)
	assert.Equal(t, contract.FormState{}, st)
	assert.Equal(t, "GET /hub/v1/forms/new_note?section=&row=&action=add", m.paths[1])

	// Ids of another shape never reach the module.
	_, err = h.caller.Form(context.Background(), "tabmod", h.alice(), "en", "new_note", noteForm,
		contract.TabActionRequest{Section: "a&b", Row: "r", Action: "x"})
	require.Error(t, err)
	_, err = h.caller.Form(context.Background(), "tabmod", h.alice(), "en", "new_note", noteForm,
		contract.TabActionRequest{Section: "s", Action: "x"})
	require.Error(t, err)
	assert.Len(t, m.paths, 2)
}

func TestCallerFormFails(t *testing.T) {
	huge := `{"notice":"` + strings.Repeat("x", contract.FormMaxStateBytes) + `"}`
	tests := []struct {
		name   string
		status int
		body   string
		rule   string
	}{
		{"a 500", 500, `{"error":"boom","message":"it broke"}`, ""},
		{"a 401", 401, `{"error":"x","message":"unauthorized"}`, ""},
		{"a 204", 204, ``, ""},
		{"a 4xx without a message", 404, `{"error":"gone"}`, ""},
		{"a 4xx that is no JSON", 400, `<html>`, ""},
		{"not JSON", 200, `<html>`, contract.TabRuleJSON},
		{"too big", 200, huge, contract.TabRuleSize},
		{"a prefilled secret", 200, `{"values":{"secret":"sealed.v1.k.AAAA"}}`, contract.TabRuleValue},
		{"a prefilled unknown key", 200, `{"values":{"other":"x"}}`, contract.TabRuleValue},
		{"a prefilled datetime without an offset", 200, `{"values":{"when":"2026-12-12T09:00"}}`, contract.TabRuleValue},
		{"a long notice", 200, `{"notice":"` + strings.Repeat("x", contract.FormMaxNotice+1) + `"}`, contract.TabRuleLength},
		{"a key no client may seal to", 200, `{"key":{"kid":"k1","alg":"RSA-OAEP-256","spki":"AAAA"}}`, ""},
		{"a key of another algorithm", 200, `{"key":{"kid":"k1","alg":"RSA1_5","spki":"AAAA"}}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			m := newFormModule(t, h)
			m.answer(tt.status, tt.body)
			_, err := h.caller.Form(context.Background(), "tabmod", h.alice(), "en", "new_note", noteForm,
				contract.TabActionRequest{Action: "add"})
			require.ErrorIs(t, err, ErrUpstream)
			var refusal *FormRefusal
			assert.False(t, errors.As(err, &refusal))
			if tt.rule != "" {
				var te *contract.TabError
				require.ErrorAs(t, err, &te)
				assert.Equal(t, tt.rule, te.Rule)
			}
			require.NotEmpty(t, h.logs.FilterMessage("hub call failed").All(), "a failure is logged")
			h.requireNoSecrets(t, "<html>", "it broke", "sealed.v1")
		})
	}
}

func TestCallerFormSubmit(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newFormModule(t, h)
	const marker = "MARKER-a81c"
	req := contract.FormRequest{Values: map[string]string{"text": marker, "when": "2026-12-12T09:00Z"}, Action: "add"}

	m.answer(http.StatusOK, `{"toast":"Added","document":`+tabDoc+`}`)
	res, err := h.caller.FormSubmit(context.Background(), "tabmod", h.alice(), "ru", "new_note", noteForm, req)
	require.NoError(t, err)
	assert.Equal(t, "Added", res.Toast)
	require.NotNil(t, res.Document)
	require.Len(t, m.claims, 1)
	assert.Equal(t, contract.ScopeForm, m.claims[0].Scope)
	assert.Equal(t, "per_alice", m.claims[0].Subject)
	assert.Equal(t, []string{"POST /hub/v1/forms/new_note"}, m.paths)
	assert.Equal(t, []string{"ru"}, m.gotLang)
	assert.JSONEq(t, `{"values":{"text":"`+marker+`","when":"2026-12-12T09:00Z"},"section":"","row":"","action":"add"}`,
		m.bodies[0])
	assert.Equal(t, marker, req.Values["text"], "the caller's values are left as they were")
	h.requireNoSecrets(t, marker)

	// No values: {} on the wire, never null.
	m.answer(http.StatusOK, `{}`)
	_, err = h.caller.FormSubmit(context.Background(), "tabmod", h.alice(), "en", "new_note", noteForm,
		contract.FormRequest{Section: "mine", Row: "n1", Action: "edit"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"values":{},"section":"mine","row":"n1","action":"edit"}`, m.bodies[1])

	// A refusal: its message cleaned, a code kept, a field the form has kept.
	for _, status := range []int{400, 403, 404, 409, 422} {
		m.answer(status, `{"error":"key_expired","message":"The form\u0000 expired.","field":"secret"}`)
		_, err = h.caller.FormSubmit(context.Background(), "tabmod", h.alice(), "en", "new_note", noteForm, req)
		var refusal *FormRefusal
		require.ErrorAs(t, err, &refusal, "status %d", status)
		assert.Equal(t, status, refusal.Status)
		assert.Equal(t, contract.FormRefusal{Error: contract.FormErrorKeyExpired, Message: "The form expired.",
			Field: "secret"}, refusal.FormRefusal)
		assert.NotErrorIs(t, err, ErrUpstream)
		assert.NotContains(t, err.Error(), "expired", "the refusal's text goes to the person, not to logs")
	}
	m.answer(http.StatusBadRequest, `{"error":"Not A Code","message":"No.","field":"nope"}`)
	_, err = h.caller.FormSubmit(context.Background(), "tabmod", h.alice(), "en", "new_note", noteForm, req)
	var refusal *FormRefusal
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, contract.FormRefusal{Message: "No."}, refusal.FormRefusal, "no code, no field the form lacks")

	// Ids of another shape never reach the module.
	n := len(m.paths)
	_, err = h.caller.FormSubmit(context.Background(), "tabmod", h.alice(), "en", "new_note", noteForm,
		contract.FormRequest{Row: "r", Action: "add"})
	require.Error(t, err)
	assert.Len(t, m.paths, n)
}

func TestCallerFormSubmitFails(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"a 500", 500, `{"error":"boom","message":"it broke"}`},
		{"a 401", 401, `{"error":"x","message":"unauthorized"}`},
		{"a 204", 204, ``},
		{"a 4xx without a message", 400, `{"error":"x","message":"  "}`},
		{"a 200 that is no JSON", 200, `ok`},
		{"a 200 with a broken document", 200, `{"document":{"version":3}}`},
		{"a 200 whose document names an undeclared form", 200,
			`{"document":{"version":1,"actions":[{"id":"add","title":"Add","form":"nope"}]}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			m := newFormModule(t, h)
			m.answer(tt.status, tt.body)
			_, err := h.caller.FormSubmit(context.Background(), "tabmod", h.alice(), "en", "new_note", noteForm,
				contract.FormRequest{Action: "add"})
			require.ErrorIs(t, err, ErrUpstream)
			var refusal *FormRefusal
			assert.False(t, errors.As(err, &refusal))
		})
	}
}

// TestCallerTabChecksForms: a document (or an action's answer) whose actions name a form is checked against the
// manifest's forms.
func TestCallerTabChecksForms(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newFormModule(t, h)
	withForm := func(form string) string {
		return `{"version":1,"actions":[{"id":"add","title":"Add","form":"` + form + `"}],` +
			`"sections":[{"id":"mine","rows":[{"id":"n1","title":"Milk","actions":[{"id":"edit","title":"Edit","form":"` +
			form + `"}]}]}]}`
	}

	m.answer(http.StatusOK, withForm("new_note"))
	doc, err := h.caller.Tab(context.Background(), "tabmod", h.alice(), "en")
	require.NoError(t, err)
	require.Len(t, doc.Actions, 1)
	assert.Equal(t, "new_note", doc.Actions[0].Form)

	m.answer(http.StatusOK, withForm("nope"))
	_, err = h.caller.Tab(context.Background(), "tabmod", h.alice(), "en")
	require.ErrorIs(t, err, ErrUpstream)
	var te *contract.TabError
	require.ErrorAs(t, err, &te)
	assert.Equal(t, contract.TabRuleForm, te.Rule)

	m.answer(http.StatusOK, `{"toast":"Done","document":`+withForm("nope")+`}`)
	_, err = h.caller.TabAction(context.Background(), "tabmod", h.alice(), "en",
		contract.TabActionRequest{Section: "mine", Row: "n1", Action: "edit"})
	require.ErrorIs(t, err, ErrUpstream)
	require.ErrorAs(t, err, &te)
	assert.Equal(t, contract.TabRuleForm, te.Rule)

	// A document action is posted with section and row empty.
	m.answer(http.StatusOK, `{"toast":"Cleared"}`)
	res, err := h.caller.TabAction(context.Background(), "tabmod", h.alice(), "en", contract.TabActionRequest{Action: "clear"})
	require.NoError(t, err)
	assert.Equal(t, "Cleared", res.Toast)
	assert.JSONEq(t, `{"section":"","row":"","action":"clear"}`, m.bodies[len(m.bodies)-1])

	_, err = h.caller.TabAction(context.Background(), "tabmod", h.alice(), "en", contract.TabActionRequest{Section: "s",
		Action: "clear"})
	require.Error(t, err, "half a row's ids never reach the module")
}
