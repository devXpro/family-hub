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
			assert.JSONEq(t, `{"title":{"en":"Notes","ru":"Notes (ru)"},"icon":"list"}`, string(m["tab"]))
		case "school":
			assert.NotContains(t, m, "tab")
		}
	}
}
