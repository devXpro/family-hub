package tabs_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// only lets the owner and the people named, and nobody else of the family, use module m (the owner's PUT
// .../access, through the module service).
func (e *env) only(m core.ModuleID, people ...core.Person) {
	e.t.Helper()
	acc := core.ModuleAccess{Selected: true, People: []core.PersonID{}}
	for _, p := range people {
		acc.People = append(acc.People, p.ID)
	}
	_, _, err := e.mods.SetAccess(e.t.Context(), e.acc.ID, m, acc, e.owner.ID, "")
	require.NoError(e.t, err)
}

// toAll opens module m to the whole family again.
func (e *env) toAll(m core.ModuleID) {
	e.t.Helper()
	_, _, err := e.mods.SetAccess(e.t.Context(), e.acc.ID, m, core.ModuleAccess{}, e.owner.ID, "")
	require.NoError(e.t, err)
}

// tabDoor is one route of a module's tab, with a body that would pass.
type tabDoor struct {
	name, method, path string
	body               any
}

func tabDoors(m string) []tabDoor {
	base := "/api/account/modules/" + m
	return []tabDoor{
		{"get the tab", http.MethodGet, base + "/tab", nil},
		{"get a row's page", http.MethodGet, base + "/tab/page?section=mine&row=n1", nil},
		{"run an action", http.MethodPost, base + "/tab/action", map[string]string{"section": "mine", "row": "n1",
			"action": "delete"}},
		{"open a form", http.MethodGet, base + "/forms/new_note?action=add", nil},
		{"send a form", http.MethodPost, base + "/forms/new_note", map[string]any{"values": map[string]string{"text": "x"},
			"action": "add"}},
	}
}

// calls is how many times any module was called.
func (e *env) calls() int {
	e.caller.mu.Lock()
	defer e.caller.mu.Unlock()
	return len(e.caller.tabs) + len(e.caller.pages) + len(e.caller.actions) + len(e.caller.forms) + len(e.caller.submits) +
		len(e.caller.exports)
}

// TestTabLeftOut: a person left out of a module gets, at every door of its tab (the tab, its actions, its forms read
// and sent), the 404 of a module that does not exist, before the switch is looked at, before a body is read and
// before the module is called; switched off and left out at once is that 404 too, not module_off. The owner and a
// person picked pass, and a module open to the whole family is open to everyone as before.
func TestTabLeftOut(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	bob, carol := e.member, e.person(e.acc, "Carol", core.RoleMember)
	e.only("notes", bob)
	e.caller.doc = sampleDoc()
	e.caller.page = samplePage()
	e.caller.result = contract.TabActionResult{Toast: "Done"}
	missing := map[string]string{}
	for _, d := range tabDoors("nothing") {
		w := e.do(d.method, d.path, d.body, e.session(carol))
		require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
		missing[d.name] = w.Body.String()
	}

	refused := func(why string) {
		t.Helper()
		for _, d := range tabDoors("notes") {
			w := e.do(d.method, d.path, d.body, e.session(carol))
			assert.Equal(t, http.StatusNotFound, w.Code, "%s, %s: %s", why, d.name, w.Body.String())
			assert.JSONEq(t, missing[d.name], w.Body.String(), "%s, %s", why, d.name)
		}
		// Not even a body the hub would refuse is read.
		for _, path := range []string{"/api/account/modules/notes/tab/action", "/api/account/modules/notes/forms/new_note"} {
			w := e.do(http.MethodPost, path, "{not json", e.session(carol))
			assert.Equal(t, http.StatusNotFound, w.Code, "%s, %s: %s", why, path, w.Body.String())
		}
		assert.Zero(t, e.calls(), "%s: the module receives nothing", why)
	}
	refused("on")
	passes := func(p core.Person) {
		t.Helper()
		for _, d := range tabDoors("notes") {
			w := e.do(d.method, d.path, d.body, e.session(p))
			assert.Equal(t, http.StatusOK, w.Code, "%s, %s: %s", p.Name, d.name, w.Body.String())
		}
	}
	passes(e.owner)
	passes(bob)
	assert.Equal(t, 10, e.calls())

	// Switched off and left out at once: still the 404, while Bob is told the module is off.
	require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{AccountID: e.acc.ID,
		ModuleID: "notes", Access: core.ModuleAccess{Selected: true, People: []core.PersonID{bob.ID}}}))
	e.caller.tabs, e.caller.pages, e.caller.actions, e.caller.forms, e.caller.submits = nil, nil, nil, nil, nil
	refused("off")
	for _, d := range tabDoors("notes") {
		w := e.do(d.method, d.path, d.body, e.session(bob))
		assert.Equal(t, http.StatusForbidden, w.Code, "%s: %s", d.name, w.Body.String())
		assert.Equal(t, "module_off", errOf(t, w).Error, d.name)
	}

	// Open to the whole family again: Carol passes.
	e.enable("notes")
	e.toAll("notes")
	passes(carol)

	// A store error is no answer.
	e.st.Fail("Modules.GetAccountModule", assert.AnError)
	w := e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, e.session(carol))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "internal", errOf(t, w).Error)
}

// TestPinsLeftOut: GET /api/me/tabs does not list a module the viewer is left out of and PUT /api/me/tabs/{module}
// answers it 404, as for one that does not exist; the owner and a person picked pin it. Leaving a person out drops
// their pin; picking them again lists the tab unpinned, to pin again.
func TestPinsLeftOut(t *testing.T) {
	e := newEnv(t)
	e.pinsEnv()
	bob, carol := e.member, e.person(e.acc, "Carol", core.RoleMember)
	pin := func(p core.Person, m string) int {
		return e.do(http.MethodPut, "/api/me/tabs/"+m, map[string]any{"pinned": true}, e.session(p)).Code
	}
	ids := func(p core.Person) map[string]bool {
		out := map[string]bool{}
		for _, m := range e.pins(e.session(p)).Modules {
			out[m.ID] = m.Pinned
		}
		return out
	}
	require.Equal(t, http.StatusNoContent, pin(carol, "notes"))
	assert.Equal(t, map[string]bool{"alpha": false, "notes": true}, ids(carol))

	e.only("notes", bob)
	assert.Equal(t, map[string]bool{"alpha": false}, ids(carol), "not listed")
	w := e.do(http.MethodPut, "/api/me/tabs/notes", map[string]any{"pinned": true}, e.session(carol))
	m := e.do(http.MethodPut, "/api/me/tabs/nothing", map[string]any{"pinned": true}, e.session(carol))
	assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	assert.JSONEq(t, m.Body.String(), w.Body.String(), "the answer of a module that does not exist")
	for _, p := range []core.Person{e.owner, bob} {
		require.Equal(t, http.StatusNoContent, pin(p, "notes"), p.Name)
		assert.Equal(t, map[string]bool{"alpha": false, "notes": true}, ids(p), p.Name)
	}

	e.toAll("notes")
	assert.Equal(t, map[string]bool{"alpha": false, "notes": false}, ids(carol), "her pin went when she was left out")
	assert.True(t, ids(bob)["notes"], "the pins of the people picked stay")

	e.st.Fail("Modules.GetAccountModule", assert.AnError)
	w = e.do(http.MethodGet, "/api/me/tabs", nil, e.session(carol))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}
