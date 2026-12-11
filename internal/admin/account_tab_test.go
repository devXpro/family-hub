package admin_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// TestGetAccountCarriesTheTab: a module that declares a tab shows its label and icon in GET /api/account, and one
// that does not has no "tab" key at all.
func TestGetAccountCarriesTheTab(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	man := manifest("notes")
	man.Tab = &contract.Tab{Title: map[string]string{"en": "Notes", "ru": "Notes (ru)"}, Icon: "list"}
	e.moduleWith("notes", core.Visibility{All: true}, man)
	e.module("school", core.Visibility{All: true})
	e.enable(acc.ID, "notes", true)
	e.enable(acc.ID, "school", true)

	w := e.do(http.MethodGet, "/api/account", nil, e.session(owner, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got struct {
		Modules []map[string]json.RawMessage `json:"modules"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.Len(t, got.Modules, 2)
	for _, m := range got.Modules {
		var id string
		require.NoError(t, json.Unmarshal(m["id"], &id))
		switch id {
		case "notes":
			assert.JSONEq(t, `{"title":{"en":"Notes","ru":"Notes (ru)"},"icon":"list","pinned":false}`, string(m["tab"]))
		case "school":
			assert.NotContains(t, m, "tab")
		}
	}
}

// TestGetAccountCarriesThePin: "pinned" on a tab is the viewer's own pin, off when never set; a failing store fails
// the page, as the module switches do.
func TestGetAccountCarriesThePin(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bella", core.RoleMember, false)
	man := manifest("notes")
	man.Tab = &contract.Tab{Title: map[string]string{"en": "Notes"}, Icon: "list"}
	e.moduleWith("notes", core.Visibility{All: true}, man)
	e.enable(acc.ID, "notes", true)
	require.NoError(t, e.st.TabPins().Set(t.Context(), acc.ID, owner.ID, "notes", true))

	pinnedFor := func(p core.Person) string {
		t.Helper()
		w := e.do(http.MethodGet, "/api/account", nil, e.session(p, false))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got struct {
			Modules []struct {
				Tab json.RawMessage `json:"tab"`
			} `json:"modules"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.Len(t, got.Modules, 1)
		return string(got.Modules[0].Tab)
	}
	assert.JSONEq(t, `{"title":{"en":"Notes"},"icon":"list","pinned":true}`, pinnedFor(owner))
	assert.JSONEq(t, `{"title":{"en":"Notes"},"icon":"list","pinned":false}`, pinnedFor(member), "another person's pin")

	e.st.Fail("TabPins.Pinned", assert.AnError)
	w := e.do(http.MethodGet, "/api/account", nil, e.session(owner, false))
	assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
}
