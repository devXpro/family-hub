package admin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
)

// lostCall is one AccessLost the watcher heard.
type lostCall struct {
	account core.AccountID
	module  core.ModuleID
	people  []core.PersonID
}

// accessWatcher records AccessLost.
type accessWatcher struct {
	mu    sync.Mutex
	calls []lostCall
}

func (w *accessWatcher) AccessLost(_ context.Context, a core.AccountID, m core.ModuleID, people []core.PersonID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls = append(w.calls, lostCall{account: a, module: m, people: slices.Clone(people)})
}

func (w *accessWatcher) heard() []lostCall {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.calls)
}

func accessPath(m string) string { return "/api/account/modules/" + m + "/access" }

// TestPutAccess: the owner's route. The answer is the stored access (the owner's id and duplicates dropped, sorted);
// a person left out loses their grant of the module, the change is audited, and the watcher hears who lost it after
// the commit. A member is forbidden before step-up; the owner needs a fresh step-up; a bad body is 400 and a module
// the family cannot see 404, both with nothing written.
func TestPutAccess(t *testing.T) {
	e := newEnv(t)
	watcher := &accessWatcher{}
	e.admin.AccessWatcher = watcher
	acc, alice := e.account("Alice's family", "Alice", false)
	bob := e.person(acc, "Bob", core.RoleMember, false)
	carol := e.person(acc, "Carol", core.RoleMember, false)
	dana := e.person(acc, "Dana", core.RoleMember, false)
	_, eve := e.account("Eve's family", "Eve", false)
	e.module("school", core.Visibility{All: true})
	e.module("photos", core.Visibility{Accounts: []core.AccountID{eve.AccountID}})
	carolGrant, bobGrant := e.grant(carol, core.AssistantChatGPT), e.grant(bob, core.AssistantClaude)
	tok := e.session(alice, true)
	put := func(m string, body any, token string) (int, string) {
		w := e.do(http.MethodPut, accessPath(m), body, token)
		return w.Code, w.Body.String()
	}

	// Allowed while the module is off for the family (no row yet).
	code, body := put("school", map[string]any{"mode": "selected",
		"people": []core.PersonID{dana.ID, alice.ID, bob.ID, dana.ID}}, tok)
	require.Equal(t, http.StatusOK, code, body)
	want := []core.PersonID{bob.ID, dana.ID}
	slices.Sort(want)
	raw, err := json.Marshal(map[string]any{"mode": "selected", "people": want})
	require.NoError(t, err)
	assert.JSONEq(t, string(raw), body)
	am, err := e.st.Modules().GetAccountModule(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.False(t, am.Enabled)
	assert.Equal(t, core.ModuleAccess{Selected: true, People: want}, am.Access)
	g, err := e.st.OAuth().GetGrant(t.Context(), carolGrant.ID)
	require.NoError(t, err)
	assert.NotNil(t, g.RevokedAt, "Carol is left out: her connection goes")
	g, err = e.st.OAuth().GetGrant(t.Context(), bobGrant.ID)
	require.NoError(t, err)
	assert.Nil(t, g.RevokedAt, "Bob is in: his connection stays")
	assert.Equal(t, []lostCall{{account: acc.ID, module: "school", people: []core.PersonID{carol.ID}}}, watcher.heard())
	assert.Equal(t, 1, countOf(e.auditActions(acc.ID), modules.ActionAccess))

	// Selected with nobody: the owner alone, an empty array.
	code, body = put("school", map[string]any{"mode": "selected", "people": []string{}}, tok)
	require.Equal(t, http.StatusOK, code, body)
	assert.JSONEq(t, `{"mode":"selected","people":[]}`, body)
	code, body = put("school", map[string]any{"mode": "selected"}, tok)
	require.Equal(t, http.StatusOK, code, body)
	assert.JSONEq(t, `{"mode":"selected","people":[]}`, body)
	require.Len(t, watcher.heard(), 3)

	// Back to the whole family: no list in the answer, nobody lost anything, the watcher is not called.
	code, body = put("school", map[string]any{"mode": "all"}, tok)
	require.Equal(t, http.StatusOK, code, body)
	assert.JSONEq(t, `{"mode":"all"}`, body)
	assert.Len(t, watcher.heard(), 3)
	assert.Equal(t, 4, countOf(e.auditActions(acc.ID), modules.ActionAccess))

	// Refusals write nothing and tell nobody.
	member := e.session(bob, true)
	code, body = put("school", map[string]any{"mode": "all"}, member)
	assert.Equal(t, http.StatusForbidden, code, body)
	assert.Contains(t, body, `"forbidden"`)
	code, body = put("school", map[string]any{"mode": "all"}, e.session(alice, false))
	assert.Equal(t, http.StatusForbidden, code, body)
	assert.Contains(t, body, `"step_up_required"`)
	many := make([]string, modules.MaxAccessPeople+1)
	for i := range many {
		many[i] = string(bob.ID)
	}
	for name, b := range map[string]any{
		"unknown mode":             map[string]any{"mode": "some"},
		"no mode":                  map[string]any{"people": []core.PersonID{bob.ID}},
		"people with all":          map[string]any{"mode": "all", "people": []core.PersonID{bob.ID}},
		"an empty list with all":   map[string]any{"mode": "all", "people": []string{}},
		"a person of no one":       map[string]any{"mode": "selected", "people": []string{"per_nobody"}},
		"a person of another one":  map[string]any{"mode": "selected", "people": []core.PersonID{bob.ID, eve.ID}},
		"more than 100 ids":        map[string]any{"mode": "selected", "people": many},
		"people of the wrong type": map[string]any{"mode": "selected", "people": "per_x"},
	} {
		code, body = put("school", b, tok)
		assert.Equal(t, http.StatusBadRequest, code, "%s: %s", name, body)
		assert.Contains(t, body, `"invalid"`, name)
		assert.NotContains(t, body, "per_nobody", "%s: the answer does not echo ids", name)
	}
	for _, m := range []string{"nope", "photos", "Bad_ID"} {
		code, body = put(m, map[string]any{"mode": "all"}, tok)
		assert.Equal(t, http.StatusNotFound, code, "%s: %s", m, body)
		assert.Contains(t, body, `"not_found"`, m)
	}
	_, err = e.st.Modules().GetAccountModule(t.Context(), acc.ID, "photos")
	require.ErrorIs(t, err, core.ErrNotFound, "a hidden module gets no row")
	assert.Len(t, watcher.heard(), 3)
	assert.Equal(t, 4, countOf(e.auditActions(acc.ID), modules.ActionAccess))
	am, err = e.st.Modules().GetAccountModule(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleAccess{}, am.Access)
	assert.Empty(t, e.caller.Calls(), "a change of access asks no module")
}

// TestPutAccessWithoutWatcher: without an AccessWatcher (none today) the change works the same.
func TestPutAccessWithoutWatcher(t *testing.T) {
	e := newEnv(t)
	acc, alice := e.account("Alice's family", "Alice", false)
	carol := e.person(acc, "Carol", core.RoleMember, false)
	e.module("school", core.Visibility{All: true})
	g := e.grant(carol, core.AssistantChatGPT)
	w := e.do(http.MethodPut, accessPath("school"), map[string]any{"mode": "selected"}, e.session(alice, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got, err := e.st.OAuth().GetGrant(t.Context(), g.ID)
	require.NoError(t, err)
	assert.NotNil(t, got.RevokedAt)
}

// TestAccountAccess: GET /api/account names who may use each module for the owner only, from the rows already read:
// a module without a row is the whole family. A member's modules have no access key.
func TestAccountAccess(t *testing.T) {
	e := newEnv(t)
	acc, alice := e.account("Alice's family", "Alice", false)
	bob := e.person(acc, "Bob", core.RoleMember, false)
	e.module("school", core.Visibility{All: true})
	e.module("notes", core.Visibility{All: true})
	e.enable(acc.ID, "school", true)
	e.enable(acc.ID, "notes", false)
	w := e.do(http.MethodPut, accessPath("school"), map[string]any{"mode": "selected", "people": []core.PersonID{bob.ID}},
		e.session(alice, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	e.module("photos", core.Visibility{All: true}) // no row at all

	modulesOf := func(tok string) map[string]map[string]json.RawMessage {
		var raw struct {
			Modules []map[string]json.RawMessage `json:"modules"`
		}
		w := e.do(http.MethodGet, "/api/account", nil, tok)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &raw))
		out := map[string]map[string]json.RawMessage{}
		for _, m := range raw.Modules {
			out[strings.Trim(string(m["id"]), `"`)] = m
		}
		return out
	}
	owner := modulesOf(e.session(alice, false))
	require.Len(t, owner, 3)
	assert.JSONEq(t, `{"mode":"selected","people":["`+string(bob.ID)+`"]}`, string(owner["school"]["access"]))
	assert.JSONEq(t, `{"mode":"all"}`, string(owner["notes"]["access"]))
	assert.JSONEq(t, `{"mode":"all"}`, string(owner["photos"]["access"]))

	member := modulesOf(e.session(bob, false))
	require.Len(t, member, 2, "a member still sees the modules that are on")
	for id, m := range member {
		assert.NotContains(t, m, "access", id)
	}
}
