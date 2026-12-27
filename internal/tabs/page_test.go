package tabs_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/pkg/contract"
)

func samplePage() contract.TabPage {
	return contract.TabPage{Version: 1, Emoji: "🥛", Title: "Milk", Subtitle: "today",
		Blocks: []contract.TabBlock{{Type: contract.BlockText, Title: "Note", Text: "Two liters"},
			{Type: contract.BlockPeople, People: []contract.TabPerson{{ID: "p1", Name: "Alice", Me: true}}}},
		Actions: []contract.TabAction{{ID: "done", Title: "Done"}}}
}

const pagePath = "/api/account/modules/notes/tab/page"

func TestGetTabPage(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.caller.page = samplePage()
	tok := e.session(e.member)

	w := e.do(http.MethodGet, pagePath+"?section=mine&row=n1&lang=ru", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	var page contract.TabPage
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
	assert.Equal(t, samplePage(), page)
	require.Len(t, e.caller.pages, 1)
	call := e.caller.pages[0]
	assert.Equal(t, core.ModuleID("notes"), call.module)
	assert.Equal(t, e.member.ID, call.viewer.Person.ID, "the module is asked for the person who looks")
	assert.Equal(t, e.acc.ID, call.viewer.Account.ID)
	assert.Equal(t, "ru", call.lang)
	assert.Equal(t, "mine", call.section)
	assert.Equal(t, "n1", call.row)

	w = e.do(http.MethodGet, pagePath+"?section=mine&row=n1", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "en", e.caller.pages[1].lang)
}

func TestTabPageRefusals(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.module("plain", core.Visibility{All: true}, nil)
	e.module("other-only", core.Visibility{Accounts: []core.AccountID{"acc_other"}}, notesTab)
	e.module("off", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.enable("plain")
	e.enable("other-only")
	tok := e.session(e.member)
	const q = "?section=mine&row=n1"

	for _, tt := range []struct {
		name, path string
		status     int
		code       string
	}{
		{"a module that does not exist", "/api/account/modules/nobody/tab/page" + q, 404, "not_found"},
		{"a bad module id", "/api/account/modules/NOT_VALID/tab/page" + q, 404, "not_found"},
		{"a module without a tab", "/api/account/modules/plain/tab/page" + q, 404, "not_found"},
		{"a module hidden from the account", "/api/account/modules/other-only/tab/page" + q, 404, "not_found"},
		{"a module switched off", "/api/account/modules/off/tab/page" + q, 403, "module_off"},
		{"no section", pagePath + "?row=n1", 400, "invalid"},
		{"no row", pagePath + "?section=mine", 400, "invalid"},
		{"a section that is no id", pagePath + "?section=a%20b&row=n1", 400, "invalid"},
		{"a row that is no id", pagePath + "?section=mine&row=" + strings.Repeat("a", 129), 400, "invalid"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := e.do(http.MethodGet, tt.path, nil, tok)
			require.Equal(t, tt.status, w.Code, w.Body.String())
			assert.Equal(t, tt.code, errOf(t, w).Error)
		})
	}
	assert.Empty(t, e.caller.pages, "none of them reached the module")

	t.Run("a hidden module looks like one that does not exist", func(t *testing.T) {
		a := e.do(http.MethodGet, "/api/account/modules/other-only/tab/page"+q, nil, tok)
		b := e.do(http.MethodGet, "/api/account/modules/nobody/tab/page"+q, nil, tok)
		assert.Equal(t, b.Code, a.Code)
		assert.Equal(t, b.Body.String(), a.Body.String())
	})
	t.Run("no session", func(t *testing.T) {
		assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, pagePath+q, nil, "").Code)
		assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, pagePath+q, nil, "nope").Code)
	})
}

func TestTabPageFailures(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.owner)
	const path = pagePath + "?section=mine&row=n1"

	e.caller.pgErr = gateway.ErrPageGone
	w := e.do(http.MethodGet, path, nil, tok)
	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "gone", errOf(t, w).Error, "the app pops back on a row that is gone")

	e.caller.pgErr = &gateway.UpstreamError{Module: "notes", Status: 500, Err: errors.New("secret detail of the module")}
	w = e.do(http.MethodGet, path, nil, tok)
	require.Equal(t, http.StatusBadGateway, w.Code)
	assert.Equal(t, errBody{Error: "upstream", Message: "the module notes did not answer", Module: "notes"}, errOf(t, w))
	assert.NotContains(t, w.Body.String(), "secret detail")

	e.caller.pgErr = errors.New("something else, with a detail")
	w = e.do(http.MethodGet, path, nil, tok)
	require.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "internal", errOf(t, w).Error)
	assert.NotContains(t, w.Body.String(), "detail")
}

// TestTabPageReadIsLimited: a page read takes from the same bucket as a tab read.
func TestTabPageReadIsLimited(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.caller.page = samplePage()
	tok := e.session(e.owner)
	e.frozen = time.Unix(1_800_000_000, 0)
	const path = pagePath + "?section=mine&row=n1"

	for i := range 10 {
		require.Equal(t, http.StatusOK, e.do(http.MethodGet, path, nil, tok).Code, "read %d", i)
	}
	for i := range 10 {
		require.Equal(t, http.StatusOK, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok).Code, "tab %d", i)
	}
	w := e.do(http.MethodGet, path, nil, tok)
	require.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
	assert.Equal(t, "rate_limited", errOf(t, w).Error)
	assert.Len(t, e.caller.pages, 10, "the refused read did not reach the module")
}
