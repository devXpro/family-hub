package tabs_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The exports of a tab on the hub (docs/CONTRACT.md, "Exports"): the app's session only, the request's shape checked
// before the module is asked, the mapping from the hub's own manifest, and every bundle checked (its form, its shape,
// the person's key) and dropped otherwise, never logged.

// loginExport is the export of module "keys" (prefillModule's forms add and edit).
var loginExport = contract.Export{Kind: contract.ExportPassword, Forms: []string{"add", "edit"}, URL: "site",
	Username: "login", Password: "password"}

// exportModule deploys module "keys" with prefillModule's forms and the export "login".
func (e *env) exportModule() {
	e.t.Helper()
	e.prefillModule()
	_, man, err := e.mods.Get(e.t.Context(), "keys")
	require.NoError(e.t, err)
	man.Exports = map[string]contract.Export{"login": loginExport}
	e.deploy(man, core.Visibility{All: true})
}

const exportPath = "/api/account/modules/keys/tab/export?lang=de"

func TestTabExportAppOnly(t *testing.T) {
	e := newEnv(t)
	e.exportModule()
	body := map[string]any{"section": "", "row": "", "action": "export", "export": "login"}
	w := e.do(http.MethodPost, exportPath, body, e.session(e.owner))
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.Equal(t, "device_required", errOf(t, w).Error)
	assert.Empty(t, e.caller.exports, "the module is not asked")

	// Without CSRF headers a browser is refused earlier still; the app's session needs none.
	w = e.do(http.MethodPost, exportPath, body, "", asApp(e.appSession(e.owner)))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

func TestTabExportList(t *testing.T) {
	e := newEnv(t)
	e.exportModule()
	e.caller.exportList = contract.TabExportList{Items: []contract.TabExportEntry{
		{ID: "rec_1", Title: "example.com", Subtitle: "example.com"}, {ID: "rec_2", Title: "work"}}}
	app := e.appSession(e.member)
	w := e.do(http.MethodPost, exportPath, map[string]any{"section": "", "row": "", "action": "export",
		"export": "login"}, "", asApp(app))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got struct {
		Export contract.Export           `json:"export"`
		Items  []contract.TabExportEntry `json:"items"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, loginExport, got.Export, "the mapping is the hub's copy of the manifest")
	assert.Equal(t, e.caller.exportList.Items, got.Items)
	assert.NotContains(t, w.Body.String(), "dropped")
	require.Len(t, e.caller.exports, 1)
	call := e.caller.exports[0]
	assert.Equal(t, core.ModuleID("keys"), call.module)
	assert.Equal(t, e.member.ID, call.viewer.Person.ID)
	assert.Equal(t, "de", call.lang)
	assert.Equal(t, contract.TabExportRequest{Action: "export", Export: "login"}, call.req)
	assert.Nil(t, call.req.IDs, "no ids: the list")
}

func TestTabExportBundles(t *testing.T) {
	e := newEnv(t)
	e.exportModule()
	app := e.appSession(e.owner)
	agree, other := e.hold(e.owner.ID), e.hold(e.member.ID)
	acc, person := string(e.acc.ID), string(e.owner.ID)
	good := prefillBundle(t, agree, map[string]string{"site": "https://example.com"}, acc, person)
	elsewhere := prefillBundle(t, other, map[string]string{"site": "https://example.com"}, acc, person)
	item := func(id, form, value string) contract.TabExportBundle {
		return contract.TabExportBundle{ID: id, Title: id, Note: "From Vault",
			Bundle: contract.FormBundle{Form: form, Value: value}, Expect: map[string]string{"site": "https://example.com"}}
	}
	e.caller.exportBundles = contract.TabExportBundles{Items: []contract.TabExportBundle{
		item("rec_1", "add", good),
		item("rec_2", "note", good),                                // a form the export does not take
		item("rec_3", "edit", good[:strings.LastIndex(good, ".")]), // no bundle: unsigned
		item("rec_4", "add", elsewhere),                            // sealed to another person's phone
		item("rec_5", "edit", good),
	}}
	w := e.do(http.MethodPost, exportPath, map[string]any{"section": "logins", "row": "rec_1", "action": "export",
		"export": "login", "ids": []string{"rec_1", "rec_2", "rec_3", "rec_4", "rec_5"}}, "", asApp(app))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got struct {
		Export  contract.Export            `json:"export"`
		Items   []contract.TabExportBundle `json:"items"`
		Dropped int                        `json:"dropped"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, loginExport, got.Export)
	require.Len(t, got.Items, 2)
	assert.Equal(t, item("rec_1", "add", good), got.Items[0], "byte for byte")
	assert.Equal(t, "rec_5", got.Items[1].ID)
	assert.Equal(t, 3, got.Dropped)
	require.Len(t, e.caller.exports, 1)
	assert.Equal(t, []string{"rec_1", "rec_2", "rec_3", "rec_4", "rec_5"}, e.caller.exports[0].req.IDs)

	// Each rule is logged once per module, with no bundle.
	w = e.do(http.MethodPost, exportPath, map[string]any{"section": "", "row": "", "action": "export", "export": "login",
		"ids": []string{"rec_2"}}, "", asApp(app))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	rules := map[string]int{}
	for _, en := range e.logs.All() {
		if strings.Contains(en.Message, "dropped a bundle of a module's export") {
			rules[fmt.Sprint(en.ContextMap()["rule"])]++
		}
		assert.NotContains(t, en.Message, good)
		for _, v := range en.ContextMap() {
			assert.NotContains(t, fmt.Sprint(v), good)
			assert.NotContains(t, fmt.Sprint(v), elsewhere)
		}
	}
	assert.Equal(t, map[string]int{"form": 1, "shape": 1, "key": 1}, rules)

	// Without device keys every bundle is dropped.
	e.keys.mu.Lock()
	e.keys.kids = nil
	e.keys.mu.Unlock()
	e.caller.exportBundles = contract.TabExportBundles{Items: []contract.TabExportBundle{item("rec_1", "add", good)}}
	w = e.do(http.MethodPost, exportPath, map[string]any{"section": "", "row": "", "action": "export", "export": "login",
		"ids": []string{"rec_1"}}, "", asApp(app))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"export":{"kind":"password","forms":["add","edit"],"url":"site","username":"login",`+
		`"password":"password"},"items":[],"dropped":1}`, w.Body.String())
}

func TestTabExportRequestChecks(t *testing.T) {
	e := newEnv(t)
	e.exportModule()
	app := e.appSession(e.owner)
	many := make([]string, contract.TabMaxExportIDs+1)
	for i := range many {
		many[i] = fmt.Sprintf("rec_%d", i)
	}
	for name, body := range map[string]any{
		"an unknown export":     map[string]any{"section": "", "row": "", "action": "export", "export": "cards"},
		"no export":             map[string]any{"section": "", "row": "", "action": "export"},
		"no action":             map[string]any{"section": "", "row": "", "action": "", "export": "login"},
		"a section without row": map[string]any{"section": "s", "row": "", "action": "export", "export": "login"},
		"empty ids":             map[string]any{"section": "", "row": "", "action": "export", "export": "login", "ids": []string{}},
		"too many ids":          map[string]any{"section": "", "row": "", "action": "export", "export": "login", "ids": many},
		"a repeated id":         map[string]any{"section": "", "row": "", "action": "export", "export": "login", "ids": []string{"a", "a"}},
		"an id with a space":    map[string]any{"section": "", "row": "", "action": "export", "export": "login", "ids": []string{"a b"}},
		"ids not a list":        map[string]any{"section": "", "row": "", "action": "export", "export": "login", "ids": "a"},
		"not JSON":              "nope",
	} {
		w := e.do(http.MethodPost, exportPath, body, "", asApp(app))
		assert.Equal(t, http.StatusBadRequest, w.Code, "%s: %s", name, w.Body.String())
		assert.Equal(t, "invalid", errOf(t, w).Error, name)
	}
	ok := e.do(http.MethodPost, exportPath, map[string]any{"section": "", "row": "", "action": "export",
		"export": "login", "ids": many[:contract.TabMaxExportIDs]}, "", asApp(app))
	assert.Equal(t, http.StatusOK, ok.Code, "50 ids: %s", ok.Body.String())
	require.Len(t, e.caller.exports, 1, "the module is asked only for the good one")

	// A module without exports, or without a tab, has no export.
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	w := e.do(http.MethodPost, "/api/account/modules/notes/tab/export", map[string]any{"section": "", "row": "",
		"action": "export", "export": "login"}, "", asApp(app))
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	e.module("plain", core.Visibility{All: true}, nil)
	e.enable("plain")
	w = e.do(http.MethodPost, "/api/account/modules/plain/tab/export", map[string]any{"section": "", "row": "",
		"action": "export", "export": "login"}, "", asApp(app))
	assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	require.Len(t, e.caller.exports, 1)
}

func TestTabExportModuleAnswers(t *testing.T) {
	e := newEnv(t)
	e.exportModule()
	app := e.appSession(e.owner)
	body := map[string]any{"section": "", "row": "", "action": "export", "export": "login"}

	e.caller.exportErr = &gateway.TabRefusal{Module: "keys", Status: http.StatusBadRequest,
		Message: "Moving logins works in the Family Hub app."}
	w := e.do(http.MethodPost, exportPath, body, "", asApp(app))
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	assert.Equal(t, errBody{Error: "action_refused", Message: "Moving logins works in the Family Hub app."}, errOf(t, w))

	e.caller.exportErr = &gateway.UpstreamError{Module: "keys", Status: http.StatusOK}
	w = e.do(http.MethodPost, exportPath, body, "", asApp(app))
	assert.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Equal(t, "upstream", errOf(t, w).Error)

	// Switched off: 403 module_off, the module is not asked.
	require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{AccountID: e.acc.ID,
		ModuleID: "keys", Enabled: false}))
	n := len(e.caller.exports)
	w = e.do(http.MethodPost, exportPath, body, "", asApp(app))
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.Len(t, e.caller.exports, n)
}
