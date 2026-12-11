package tabs_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
)

type pinsBody struct {
	Modules []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Pinned bool   `json:"pinned"`
	} `json:"modules"`
}

func (e *env) pins(tok string) pinsBody {
	e.t.Helper()
	w := e.do(http.MethodGet, "/api/me/tabs", nil, tok)
	require.Equal(e.t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(e.t, w.Header().Get("Cache-Control"), "no-store")
	var b pinsBody
	require.NoError(e.t, json.Unmarshal(w.Body.Bytes(), &b))
	return b
}

func (e *env) pinsEnv() {
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.module("alpha", core.Visibility{All: true}, notesTab)
	e.module("plain", core.Visibility{All: true}, nil)
	e.module("other-only", core.Visibility{Accounts: []core.AccountID{"acc_other"}}, notesTab)
	e.module("off", core.Visibility{All: true}, notesTab)
	for _, m := range []core.ModuleID{"notes", "alpha", "plain", "other-only"} {
		e.enable(m)
	}
}

// TestGetPins: the modules the viewer sees that declare a tab, sorted by id, none pinned until set.
func TestGetPins(t *testing.T) {
	e := newEnv(t)
	e.pinsEnv()
	tok := e.session(e.member)
	got := e.pins(tok)
	require.Len(t, got.Modules, 2, "no plain, hidden or switched-off module")
	assert.Equal(t, "alpha", got.Modules[0].ID)
	assert.Equal(t, "alpha", got.Modules[0].Name)
	assert.Equal(t, "notes", got.Modules[1].ID)
	assert.False(t, got.Modules[0].Pinned)
	assert.False(t, got.Modules[1].Pinned)

	w := e.do(http.MethodGet, "/api/me/tabs", nil, tok)
	assert.JSONEq(t, `{"modules":[{"id":"alpha","name":"alpha","pinned":false},{"id":"notes","name":"notes","pinned":false}]}`,
		w.Body.String())
}

func TestGetPinsNoModules(t *testing.T) {
	e := newEnv(t)
	w := e.do(http.MethodGet, "/api/me/tabs", nil, e.session(e.member))
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"modules":[]}`, w.Body.String(), "an empty list, never null")
}

// TestPutPin: a pin is the viewer's own, and unpinning it turns it off again.
func TestPutPin(t *testing.T) {
	e := newEnv(t)
	e.pinsEnv()
	member, owner := e.session(e.member), e.session(e.owner)

	w := e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": true}, member)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.Empty(t, w.Body.String())
	got := e.pins(member)
	assert.False(t, got.Modules[0].Pinned)
	assert.True(t, got.Modules[1].Pinned, "notes")
	pinned, err := e.st.TabPins().Pinned(t.Context(), e.acc.ID, e.member.ID)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"notes"}, pinned)

	got = e.pins(owner)
	assert.False(t, got.Modules[1].Pinned, "another person's pin is not mine")

	// Pinning twice is the same; unpinning turns it off, and unpinning what is off is fine.
	require.Equal(t, http.StatusNoContent,
		e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": true}, member).Code)
	require.Equal(t, http.StatusNoContent,
		e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": false}, member).Code)
	require.Equal(t, http.StatusNoContent,
		e.do(http.MethodPut, "/api/me/tabs/alpha", map[string]any{"pinned": false}, member).Code)
	got = e.pins(member)
	assert.False(t, got.Modules[0].Pinned)
	assert.False(t, got.Modules[1].Pinned)
}

func TestPutPinRefusals(t *testing.T) {
	e := newEnv(t)
	e.pinsEnv()
	tok := e.session(e.member)
	yes := map[string]any{"pinned": true}

	for name, path := range map[string]string{
		"a module that does not exist":     "/api/me/tabs/nobody",
		"a bad id":                         "/api/me/tabs/NOT_VALID",
		"a module without a tab":           "/api/me/tabs/plain",
		"a module hidden from the account": "/api/me/tabs/other-only",
		"a module switched off":            "/api/me/tabs/off",
	} {
		t.Run(name, func(t *testing.T) {
			w := e.do(http.MethodPut, path, yes, tok)
			require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
			assert.Equal(t, "not_found", errOf(t, w).Error)
		})
	}
	a := e.do(http.MethodPut, "/api/me/tabs/other-only", yes, tok)
	b := e.do(http.MethodPut, "/api/me/tabs/nobody", yes, tok)
	assert.Equal(t, b.Body.String(), a.Body.String(), "a hidden module looks like one that does not exist")

	for name, body := range map[string]any{
		"not an object":    "[true]",
		"not json":         "{nope",
		"no pinned":        map[string]any{},
		"pinned null":      "{\"pinned\":null}",
		"pinned a string":  map[string]any{"pinned": "yes"},
		"pinned a number":  map[string]any{"pinned": 1},
		"a different key":  map[string]any{"pin": true},
		"an array of bool": "{\"pinned\":[true]}",
	} {
		t.Run(name, func(t *testing.T) {
			w := e.do(http.MethodPut, "/api/me/tabs/notes", body, tok)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Equal(t, "invalid", errOf(t, w).Error)
		})
	}
	pinned, err := e.st.TabPins().Pinned(t.Context(), e.acc.ID, e.member.ID)
	require.NoError(t, err)
	assert.Empty(t, pinned, "none of them stored a pin")

	t.Run("unknown fields are ignored", func(t *testing.T) {
		w := e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": true, "later": 1}, tok)
		assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	})
}

// TestPinsAuth: any session of the person, the app's header session too; none without; a write needs the CSRF checks.
func TestPinsAuth(t *testing.T) {
	e := newEnv(t)
	e.pinsEnv()
	assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, "/api/me/tabs", nil, "").Code)
	assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": true}, "").Code)
	assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, "/api/me/tabs", nil, "nope").Code)

	app := e.appSession(e.member)
	header := func(r *http.Request) { // a native client sends no browser headers
		r.Header.Set("Authorization", "Session "+app)
		r.Header.Del("Origin")
		r.Header.Del("Sec-Fetch-Site")
	}
	w := e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": true}, "", header)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	w = e.do(http.MethodGet, "/api/me/tabs", nil, "", header)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `{"id":"notes","name":"notes","pinned":true}`)

	// A write from a browser without the CSRF header is refused.
	noCSRF := func(r *http.Request) { r.Header.Del("X-Family-Hub") }
	tok := e.session(e.member)
	w = e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": false}, tok, noCSRF)
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.Contains(t, e.do(http.MethodGet, "/api/me/tabs", nil, tok).Body.String(), `"id":"notes","name":"notes","pinned":true`)
}

// TestPinsFollowTheSwitch: a module the family switches off leaves the list, and its pin is back when it is on again.
func TestPinsFollowTheSwitch(t *testing.T) {
	e := newEnv(t)
	e.pinsEnv()
	tok := e.session(e.member)
	require.Equal(t, http.StatusNoContent, e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": true}, tok).Code)
	require.NoError(t, e.st.Modules().DeleteAccountModule(t.Context(), e.acc.ID, "notes"))
	got := e.pins(tok)
	require.Len(t, got.Modules, 1)
	assert.Equal(t, "alpha", got.Modules[0].ID)
	assert.Equal(t, http.StatusNotFound, e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": false}, tok).Code)
	e.enable("notes")
	got = e.pins(tok)
	require.Len(t, got.Modules, 2)
	assert.True(t, got.Modules[1].Pinned)
}

func TestPinsStoreFailures(t *testing.T) {
	e := newEnv(t)
	e.pinsEnv()
	tok := e.session(e.member)
	e.st.Fail("TabPins.Pinned", assert.AnError)
	w := e.do(http.MethodGet, "/api/me/tabs", nil, tok)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "internal", errOf(t, w).Error)
	assert.NotContains(t, w.Body.String(), "assert.AnError")
	e.st.Fail("TabPins.Set", assert.AnError)
	w = e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": true}, tok)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}
