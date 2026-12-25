package admin_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
)

const tgToken = "987654:AAF-admin_secret_token"

// telegramFake is a Bot API that records the texts it accepts, or refuses while fail is set.
type telegramFake struct {
	srv  *httptest.Server
	mu   sync.Mutex
	sent []string
	fail bool
}

func newTelegramFake(t *testing.T) *telegramFake {
	tg := &telegramFake{}
	tg.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		tg.mu.Lock()
		defer tg.mu.Unlock()
		if tg.fail {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"ok":false,"description":"Unauthorized"}`)
			return
		}
		tg.sent = append(tg.sent, r.URL.Path+" "+body.ChatID+" "+body.Text)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(tg.srv.Close)
	return tg
}

func (tg *telegramFake) messages() []string {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	return append([]string(nil), tg.sent...)
}

type telegramResp struct {
	ChatID   string          `json:"chat_id"`
	TokenSet bool            `json:"token_set"`
	Watched  []core.ModuleID `json:"watched"`
}

var watchesNothing = []core.ModuleID{}

// TestTelegramSettingsAPI: GET shows the chat id and whether a token is set, never the token; PUT needs step-up,
// changes the keys it carries and audits their names only; the test message reaches the chat; a refusal is 502 and
// never shows the token.
func TestTelegramSettingsAPI(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	tok, noStep := e.session(root, true), e.session(root, false)

	w := e.do(http.MethodGet, "/api/admin/alerts/telegram", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, telegramResp{Watched: watchesNothing}, decodeJSON[telegramResp](t, w))
	w = e.do(http.MethodPost, "/api/admin/alerts/telegram/test", nil, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "invalid", errCode(t, w))

	body := map[string]string{"chat_id": "-1001", "token": tgToken}
	w = e.do(http.MethodPut, "/api/admin/alerts/telegram", body, noStep)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "step_up_required", errCode(t, w))
	w = e.do(http.MethodPut, "/api/admin/alerts/telegram", body, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, telegramResp{ChatID: "-1001", TokenSet: true, Watched: watchesNothing}, decodeJSON[telegramResp](t, w))
	assert.NotContains(t, w.Body.String(), tgToken)

	w = e.do(http.MethodGet, "/api/admin/alerts/telegram", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, telegramResp{ChatID: "-1001", TokenSet: true, Watched: watchesNothing}, decodeJSON[telegramResp](t, w))
	assert.NotContains(t, w.Body.String(), tgToken)

	// Only the chat: the token stays.
	w = e.do(http.MethodPut, "/api/admin/alerts/telegram", map[string]string{"chat_id": "42"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, telegramResp{ChatID: "42", TokenSet: true, Watched: watchesNothing}, decodeJSON[telegramResp](t, w))

	w = e.do(http.MethodPut, "/api/admin/alerts/telegram", map[string]string{"token": "not/a/token"}, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "invalid", errCode(t, w))

	w = e.do(http.MethodPost, "/api/admin/alerts/telegram/test", nil, tok)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	msgs := e.tg.messages()
	require.Len(t, msgs, 1)
	assert.True(t, strings.HasPrefix(msgs[0], "/bot"+tgToken+"/sendMessage 42 Family Hub: test message"), msgs[0])

	e.tg.mu.Lock()
	e.tg.fail = true
	e.tg.mu.Unlock()
	w = e.do(http.MethodPost, "/api/admin/alerts/telegram/test", nil, tok)
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Equal(t, "upstream", errCode(t, w))
	assert.Contains(t, w.Body.String(), "Unauthorized")
	assert.NotContains(t, w.Body.String(), tgToken)

	var audits []core.AuditEntry
	for _, a := range e.st.AuditEntries() {
		if a.Action == "alerts.telegram" {
			audits = append(audits, a)
		}
	}
	require.Len(t, audits, 2)
	assert.Equal(t, "chat_id,token", audits[0].Detail["fields"])
	assert.Equal(t, "chat_id", audits[1].Detail["fields"])
	assert.Equal(t, root.ID, audits[0].Actor)
	assert.Empty(t, audits[0].AccountID, "a system entry")
	for _, a := range e.st.AuditEntries() {
		raw, _ := json.Marshal(a)
		assert.NotContains(t, string(raw), tgToken)
	}
	assert.NotContains(t, e.allLogs(), tgToken)
}

// TestAlertsAPI: GET /api/admin/alerts lists the active alerts with the module, the account id and the time only.
func TestAlertsAPI(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	tok := e.session(root, false)
	since := time.Now().UTC().Add(-20 * time.Minute).Truncate(time.Millisecond)
	young := time.Now().UTC().Add(-time.Minute)
	for _, a := range []core.ModuleAlert{
		{Module: "school", Account: "acc_one", DownSince: since, NotifiedDown: true},
		{Module: "school", DownSince: since},
		{Module: "school", Account: "acc_young", DownSince: young},
	} {
		require.NoError(t, e.st.ModuleAlerts().Put(t.Context(), a))
	}
	w := e.do(http.MethodGet, "/api/admin/alerts", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `[{"kind":"module","module":"school","since":"`+since.Format("2006-01-02T15:04:05.000Z07:00")+`"},`+
		`{"kind":"module","module":"school","account":"acc_one","since":"`+
		since.Format("2006-01-02T15:04:05.000Z07:00")+`"}]`,
		w.Body.String(), "not yet 15 minutes is no alert")

	require.NoError(t, e.st.ModuleAlerts().Delete(t.Context(), "school", "acc_one"))
	require.NoError(t, e.st.ModuleAlerts().Delete(t.Context(), "school", ""))
	w = e.do(http.MethodGet, "/api/admin/alerts", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `[]`, w.Body.String())
}

// TestWatchedModulesAPI: the alert settings carry the watched modules, none by default. A PUT with watched
// (step-up) replaces the list, sorted and without repeats, and audits the new list; one with a bad id is refused and
// saves nothing of its body; a PUT without watched keeps the list, and [] watches nothing.
func TestWatchedModulesAPI(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	tok, noStep := e.session(root, true), e.session(root, false)

	w := e.do(http.MethodGet, "/api/admin/alerts/telegram", nil, noStep)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"chat_id":"","token_set":false,"watched":[]}`, w.Body.String())

	pick := map[string]any{"watched": []string{"notes", "diary", "notes"}}
	w = e.do(http.MethodPut, "/api/admin/alerts/telegram", pick, noStep)
	assert.Equal(t, "step_up_required", errCode(t, w))
	w = e.do(http.MethodPut, "/api/admin/alerts/telegram", pick, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"chat_id":"","token_set":false,"watched":["diary","notes"]}`, w.Body.String())
	got, err := e.alerts.Watched(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"diary", "notes"}, got)

	w = e.do(http.MethodPut, "/api/admin/alerts/telegram", map[string]any{"chat_id": "42", "watched": []string{"Bad Id"}},
		tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "invalid", errCode(t, w))
	w = e.do(http.MethodPut, "/api/admin/alerts/telegram", map[string]any{"chat_id": "42"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"chat_id":"42","token_set":false,"watched":["diary","notes"]}`, w.Body.String(),
		"the refused PUT saved nothing; a PUT without watched keeps the list")

	w = e.do(http.MethodPut, "/api/admin/alerts/telegram", map[string]any{"watched": []string{"diary", "notes"}}, tok)
	require.Equal(t, http.StatusOK, w.Code)
	w = e.do(http.MethodPut, "/api/admin/alerts/telegram", map[string]any{"watched": []string{}}, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"chat_id":"42","token_set":false,"watched":[]}`, w.Body.String())

	var lists []string
	for _, a := range e.st.AuditEntries() {
		if a.Action == "alerts.watched" {
			assert.Equal(t, root.ID, a.Actor)
			assert.Empty(t, a.AccountID, "a system entry")
			lists = append(lists, a.Detail["modules"])
		}
	}
	assert.Equal(t, []string{"diary,notes", ""}, lists, "a list that did not change is not audited")
}

// resourceSource is the deployer's resources API with one container at 95 % of its limit and the disk 8 % free.
type resourceSource struct{}

func (resourceSource) Resources(context.Context, bool, bool) (deployapi.Resources, error) {
	return deployapi.Resources{Containers: []deployapi.ContainerResources{{Name: "fh-mod-browser.w-7f3a",
		Group: deployapi.GroupModule, Module: "browser", Role: deployapi.RoleWorker, Worker: "w-7f3a", Mem: 950,
		MemLimit: 1000, History: &deployapi.History{StepS: 10, Mem: []uint64{950, 950, 950, 950, 950, 950, 950, 950,
			950, 950, 950, 950, 950, 950, 950, 950, 950, 950}}}}}, nil
}

func (resourceSource) Disk(context.Context) (deployapi.Disk, error) {
	return deployapi.Disk{Disk: deployapi.DiskTotals{Total: 100, Used: 92, Free: 8}}, nil
}

// TestResourceAlertsAPI: with kinds=all the resource alerts follow the module alerts, each with its kind, and carry the
// container's module, role, name and share, or the disk's free share; never a person's name. The plain call, which
// the released apps make, never holds a resource alert.
func TestResourceAlertsAPI(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	tok := e.session(root, false)
	since := time.Now().UTC().Add(-20 * time.Minute).Truncate(time.Millisecond)
	require.NoError(t, e.st.ModuleAlerts().Put(t.Context(), core.ModuleAlert{Module: "school", DownSince: since}))
	w := alerts.New(e.st, e.caller, e.mods, alerts.NewTelegram(e.tg.srv.URL), nil, nil,
		alerts.Options{Resources: resourceSource{}})
	require.NoError(t, w.CheckMemory(t.Context()))
	require.NoError(t, w.CheckDisk(t.Context()))
	e.admin.Alerts = w

	r := e.do(http.MethodGet, "/api/admin/alerts", nil, tok)
	require.Equal(t, http.StatusOK, r.Code, r.Body.String())
	assert.JSONEq(t, `[{"kind":"module","module":"school","since":"`+since.Format("2006-01-02T15:04:05.000Z07:00")+
		`"}]`, r.Body.String(), "the plain call: module alerts only")
	r = e.do(http.MethodGet, "/api/admin/alerts?kinds=nope", nil, tok)
	assert.Equal(t, http.StatusBadRequest, r.Code)

	r = e.do(http.MethodGet, "/api/admin/alerts?kinds=all", nil, tok)
	require.Equal(t, http.StatusOK, r.Code, r.Body.String())
	var got []map[string]any
	require.NoError(t, json.Unmarshal(r.Body.Bytes(), &got))
	require.Len(t, got, 3)
	assert.Equal(t, "module", got[0]["kind"])
	assert.Equal(t, "disk", got[1]["kind"])
	assert.InDelta(t, 8, got[1]["free_percent"], 0)
	assert.NotContains(t, got[1], "module")
	assert.Equal(t, "memory", got[2]["kind"])
	assert.Equal(t, "browser", got[2]["module"])
	assert.Equal(t, "worker", got[2]["role"])
	assert.Equal(t, "fh-mod-browser.w-7f3a", got[2]["container"])
	assert.InDelta(t, 95, got[2]["percent"], 0)
	assert.NotEmpty(t, got[2]["since"])
	assert.NotContains(t, r.Body.String(), "Root")
}
