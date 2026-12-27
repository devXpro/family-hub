package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// exporting gives the tab module of the harness a manifest with the export "login" (a form "add").
func (m *tabModule) exporting(h *harness) {
	man := helloManifest()
	man.Forms = map[string]contract.Form{"add": {Title: map[string]string{"en": "Add"}}}
	man.Exports = map[string]contract.Export{"login": {Kind: contract.ExportPassword, Forms: []string{"add"}, URL: "site",
		Password: "password"}}
	h.registry.put(core.Module{ID: "tabmod", Name: "Tabs", State: core.ModuleRunning, Upstream: m.srv.URL}, man)
}

const exportItem = `{"id":"rec_1","title":"example.com","note":"From Vault","bundle":{"form":"add","value":"dsealed.v2.x"},` +
	`"expect":{"site":"https://example.com"}}`

func TestCallerTabExport(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newTabModule(t, h)
	m.exporting(h)

	m.answer(http.StatusOK, `{"items":[{"id":"rec_1","title":"example.com\u202e","subtitle":"example.com"},{"id":"rec_2","title":"work"}]}`)
	list, bundles, err := h.caller.TabExport(context.Background(), "tabmod", h.alice(), "ru",
		contract.TabExportRequest{Action: "export", Export: "login"})
	require.NoError(t, err)
	assert.Equal(t, []contract.TabExportEntry{{ID: "rec_1", Title: "example.com", Subtitle: "example.com"},
		{ID: "rec_2", Title: "work"}}, list.Items, "cleaned")
	assert.Empty(t, bundles.Items)
	require.Len(t, m.claims, 1)
	assert.Equal(t, contract.ScopeTab, m.claims[0].Scope)
	assert.Equal(t, []string{"POST /hub/v1/tab/export"}, m.paths)
	assert.Equal(t, []string{"ru"}, m.gotLang)
	assert.JSONEq(t, `{"section":"","row":"","action":"export","export":"login"}`, m.bodies[0], "no ids: the list")

	m.answer(http.StatusOK, `{"items":[`+exportItem+`]}`)
	list, bundles, err = h.caller.TabExport(context.Background(), "tabmod", h.alice(), "en",
		contract.TabExportRequest{Section: "logins", Row: "rec_1", Action: "export", Export: "login",
			IDs: []string{"rec_1"}})
	require.NoError(t, err)
	assert.Empty(t, list.Items)
	require.Len(t, bundles.Items, 1)
	assert.Equal(t, contract.TabExportBundle{ID: "rec_1", Title: "example.com", Note: "From Vault",
		Bundle: contract.FormBundle{Form: "add", Value: "dsealed.v2.x"}, Expect: map[string]string{"site": "https://example.com"}},
		bundles.Items[0], "the caller checks the bundle itself")
	assert.JSONEq(t, `{"section":"logins","row":"rec_1","action":"export","export":"login","ids":["rec_1"]}`, m.bodies[1])

	m.answer(http.StatusOK, `{"items":[]}`)
	_, bundles, err = h.caller.TabExport(context.Background(), "tabmod", h.alice(), "en",
		contract.TabExportRequest{Action: "export", Export: "login", IDs: []string{"rec_9"}})
	require.NoError(t, err, "a row that is gone is left out")
	assert.Empty(t, bundles.Items)

	m.answer(http.StatusBadRequest, `{"error":"update_app","message":"Update the app."}`)
	_, _, err = h.caller.TabExport(context.Background(), "tabmod", h.alice(), "en",
		contract.TabExportRequest{Action: "export", Export: "login"})
	var refusal *TabRefusal
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, "Update the app.", refusal.Message)

	n := len(m.paths)
	for _, bad := range []contract.TabExportRequest{
		{Action: "", Export: "login"},
		{Action: "export", Export: "Login"},
		{Action: "export", Export: "login", IDs: []string{}},
		{Action: "export", Export: "login", IDs: []string{"a", "a"}},
		{Section: "s", Action: "export", Export: "login"},
	} {
		_, _, err := h.caller.TabExport(context.Background(), "tabmod", h.alice(), "en", bad)
		require.Error(t, err, "%+v", bad)
	}
	assert.Len(t, m.paths, n, "refused before the module is asked")
	h.requireNoSecrets(t, "dsealed.v2.x")
}

func TestCallerTabExportFails(t *testing.T) {
	ids := []string{"rec_1"}
	tests := []struct {
		name   string
		ids    []string
		status int
		body   string
	}{
		{"a 500", nil, 500, `{"error":"boom","message":"it broke"}`},
		{"a 401", nil, 401, `{"error":"x","message":"unauthorized"}`},
		{"a 4xx without a message", nil, 400, `{"error":"x"}`},
		{"no JSON", nil, 200, `ok`},
		{"an empty list", nil, 200, `{"items":[]}`},
		{"a list of 501", nil, 200, `{"items":[` + strings.Repeat(`{"id":"a","title":"t"},`, 500) + `{"id":"b","title":"t"}]}`},
		{"a repeated id", nil, 200, `{"items":[{"id":"a","title":"t"},{"id":"a","title":"t"}]}`},
		{"no title", nil, 200, `{"items":[{"id":"a","title":" "}]}`},
		{"a long subtitle", nil, 200, `{"items":[{"id":"a","title":"t","subtitle":"` + strings.Repeat("s", 301) + `"}]}`},
		{"bundles: an id not asked for", ids, 200, `{"items":[` + strings.Replace(exportItem, "rec_1", "rec_2", 1) + `]}`},
		{"bundles: no items", ids, 200, `{}`},
		{"bundles: a bad form id", ids, 200, `{"items":[` + strings.Replace(exportItem, `"form":"add"`, `"form":"Add"`, 1) + `]}`},
		{"bundles: no value", ids, 200, `{"items":[` + strings.Replace(exportItem, `"dsealed.v2.x"`, `""`, 1) + `]}`},
		{"bundles: a long note", ids, 200, `{"items":[` + strings.Replace(exportItem, "From Vault", strings.Repeat("n", 501), 1) + `]}`},
		{"bundles: an expect with a newline", ids, 200, `{"items":[` + strings.Replace(exportItem, "https://example.com", `a\nb`, 1) + `]}`},
		{"bundles: an expect with a bidi control", ids, 200, `{"items":[` + strings.Replace(exportItem, "https://example.com", `a\u202eb`, 1) + `]}`},
		{"bundles: a bad expect key", ids, 200, `{"items":[` + strings.Replace(exportItem, `"site":`, `"Site":`, 1) + `]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			m := newTabModule(t, h)
			m.exporting(h)
			m.answer(tt.status, tt.body)
			_, _, err := h.caller.TabExport(context.Background(), "tabmod", h.alice(), "en",
				contract.TabExportRequest{Action: "export", Export: "login", IDs: tt.ids})
			require.ErrorIs(t, err, ErrUpstream)
			var refusal *TabRefusal
			assert.False(t, errors.As(err, &refusal))
		})
	}
}

// TestCallerTabChecksExports: a document, a page or an action's document whose export action names an export the
// manifest does not declare is an upstream failure; one that names a declared export passes.
func TestCallerTabChecksExports(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newTabModule(t, h)
	m.exporting(h)
	doc := func(export string) string {
		return `{"version":1,"sections":[],"actions":[{"id":"export","title":"Move","icon":"share","export":"` + export + `"}]}`
	}
	m.answer(http.StatusOK, doc("login"))
	_, err := h.caller.Tab(context.Background(), "tabmod", h.alice(), "en")
	require.NoError(t, err)
	m.answer(http.StatusOK, doc("cards"))
	_, err = h.caller.Tab(context.Background(), "tabmod", h.alice(), "en")
	require.ErrorIs(t, err, ErrUpstream)
	m.answer(http.StatusOK, `{"document":`+doc("cards")+`}`)
	_, err = h.caller.TabAction(context.Background(), "tabmod", h.alice(), "en",
		contract.TabActionRequest{Action: "add"})
	require.ErrorIs(t, err, ErrUpstream)
	m.answer(http.StatusOK, `{"version":1,"title":"x","actions":[{"id":"export","title":"Move","export":"cards"}]}`)
	_, err = h.caller.TabPage(context.Background(), "tabmod", h.alice(), "en", "s", "r")
	require.ErrorIs(t, err, ErrUpstream)
	m.answer(http.StatusOK, `{"version":1,"title":"x","actions":[{"id":"export","title":"Move","export":"login"}]}`)
	_, err = h.caller.TabPage(context.Background(), "tabmod", h.alice(), "en", "s", "r")
	require.NoError(t, err)
}
