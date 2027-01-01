package tabs_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/mcp-gatekeeper/auth"
	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/slogzap"
	"github.com/devXpro/family-hub/internal/tabs"
	"github.com/devXpro/family-hub/pkg/contract"
)

const publicURL = "https://hub.test"

func init() { gin.SetMode(gin.TestMode) }

// fakeCaller is a tabs.Caller that records its calls and answers from its fields.
type fakeCaller struct {
	mu      sync.Mutex
	tabs    []tabCall
	actions []actionCall

	doc    contract.TabDocument
	tabErr error
	pages  []pageCall
	page   contract.TabPage
	pgErr  error
	// pageWithin is what the context of the last TabPage left it (0: no deadline).
	pageWithin time.Duration
	// pageFn, when set, answers TabPage per row instead of page and pgErr; it runs without mu held.
	pageFn func(section, row string) (contract.TabPage, error)
	result contract.TabActionResult
	actErr error

	forms     []formCall
	submits   []formCall
	state     contract.FormState
	formErr   error
	submitErr error

	exports       []exportCall
	exportList    contract.TabExportList
	exportBundles contract.TabExportBundles
	exportErr     error
}

type exportCall struct {
	module core.ModuleID
	viewer core.Viewer
	lang   string
	req    contract.TabExportRequest
}

func (f *fakeCaller) TabExport(_ context.Context, m core.ModuleID, v core.Viewer, lang string,
	req contract.TabExportRequest) (contract.TabExportList, contract.TabExportBundles, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.exports = append(f.exports, exportCall{m, v, lang, req})
	return f.exportList, f.exportBundles, f.exportErr
}

type formCall struct {
	module core.ModuleID
	viewer core.Viewer
	lang   string
	id     string
	form   contract.Form
	opener contract.TabActionRequest
	req    contract.FormRequest
}

type tabCall struct {
	module core.ModuleID
	viewer core.Viewer
	lang   string
}

type pageCall struct {
	module  core.ModuleID
	viewer  core.Viewer
	lang    string
	section string
	row     string
}

type actionCall struct {
	module core.ModuleID
	viewer core.Viewer
	lang   string
	req    contract.TabActionRequest
}

func (f *fakeCaller) Tab(_ context.Context, m core.ModuleID, v core.Viewer, lang string) (contract.TabDocument, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tabs = append(f.tabs, tabCall{m, v, lang})
	return f.doc, f.tabErr
}

func (f *fakeCaller) TabPage(ctx context.Context, m core.ModuleID, v core.Viewer, lang, section, row string) (
	contract.TabPage, error) {
	f.mu.Lock()
	f.pages = append(f.pages, pageCall{m, v, lang, section, row})
	f.pageWithin = 0
	if end, ok := ctx.Deadline(); ok {
		f.pageWithin = time.Until(end)
	}
	fn, page, err := f.pageFn, f.page, f.pgErr
	f.mu.Unlock()
	if fn != nil {
		return fn(section, row)
	}
	return page, err
}

func (f *fakeCaller) TabAction(_ context.Context, m core.ModuleID, v core.Viewer, lang string,
	req contract.TabActionRequest) (contract.TabActionResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, actionCall{m, v, lang, req})
	return f.result, f.actErr
}

func (f *fakeCaller) Form(_ context.Context, m core.ModuleID, v core.Viewer, lang, id string, form contract.Form,
	opener contract.TabActionRequest) (contract.FormState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forms = append(f.forms, formCall{module: m, viewer: v, lang: lang, id: id, form: form, opener: opener})
	return f.state, f.formErr
}

func (f *fakeCaller) FormSubmit(_ context.Context, m core.ModuleID, v core.Viewer, lang, id string, form contract.Form,
	req contract.FormRequest) (contract.TabActionResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.submits = append(f.submits, formCall{module: m, viewer: v, lang: lang, id: id, form: form, req: req})
	return f.result, f.submitErr
}

type env struct {
	t      *testing.T
	st     *admintest.Store
	dep    *admintest.Deployer
	mods   *modules.Service
	caller *fakeCaller
	keys   *fakeKeys
	finder *fakeFinder
	engine *gin.Engine
	logs   *observer.ObservedLogs
	acc    core.Account
	owner  core.Person
	member core.Person
	// frozen, when not zero, is the clock of the handler's read limit.
	frozen time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	obs, logs := observer.New(zapcore.DebugLevel)
	log := zap.New(obs)
	st := admintest.NewStore()
	site := core.Site{PublicURL: publicURL, ClientIP: core.ClientIPRemote}
	a, err := auth.New(auth.Options{Site: site, Brand: gatekeeper.Brand, Store: st, Logger: slogzap.New(log),
		NativeSessions: true, DeviceLinks: true, AppConnect: true, Apps: gatekeeper.Apps})
	require.NoError(t, err)
	dep := admintest.NewDeployer()
	mods := modules.New(st, dep, log, nil, modules.Options{})
	t.Cleanup(func() { _ = mods.OnStop(context.Background()) })
	caller := &fakeCaller{}
	e := &env{t: t, st: st, dep: dep, mods: mods, caller: caller, keys: &fakeKeys{}, finder: &fakeFinder{}, logs: logs}
	h := tabs.New(tabs.Deps{Sessions: a, Modules: mods, Caller: caller, Pins: st.TabPins(), Keys: e.keys,
		People: st.People(), Confirms: e.finder, Log: log,
		Now: func() time.Time {
			if !e.frozen.IsZero() {
				return e.frozen
			}
			return time.Now()
		}})
	e.engine = httpx.NewEngine([]core.RouteRegistrar{h}, site, httpx.Config{}, a, zap.NewNop())
	e.acc = core.Account{ID: core.AccountID(core.NewID(core.PrefixAccount)), Name: "Alice's family", CreatedAt: time.Now().UTC()}
	require.NoError(t, st.Accounts().Create(t.Context(), e.acc))
	e.owner = e.person(e.acc, "Alice", core.RoleOwner)
	e.member = e.person(e.acc, "Bella", core.RoleMember)
	return e
}

func (e *env) person(acc core.Account, name string, role core.Role) core.Person {
	e.t.Helper()
	p := core.Person{ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: acc.ID, Name: name, Role: role,
		CreatedAt: time.Now().UTC()}
	require.NoError(e.t, e.st.People().Create(e.t.Context(), p))
	return p
}

func (e *env) session(p core.Person) string {
	e.t.Helper()
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	now := time.Now().UTC()
	require.NoError(e.t, e.st.Sessions().Create(e.t.Context(), core.Session{IDHash: sum[:], PersonID: p.ID, CreatedAt: now,
		LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}))
	return token
}

// module deploys a running module with a tab (when tab is not nil) and sets its visibility.
func (e *env) module(id string, vis core.Visibility, tab *contract.Tab) {
	e.t.Helper()
	man := contract.Manifest{Contract: 1, ID: id, Name: id, Version: "1.0.0",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "read_x", Title: "Read", Access: "read"}}, Tab: tab}
	e.deploy(man, vis)
}

// deploy deploys man as a running module and sets its visibility.
func (e *env) deploy(man contract.Manifest, vis core.Visibility) {
	e.t.Helper()
	id := man.ID
	e.dep.SetInfo(deployapi.ModuleInfo{ID: id, Repo: "github.com/example/" + id, Path: "app",
		Commit: strings.Repeat("a", 40), State: string(core.ModuleRunning), Upstream: "http://fh-mod-" + id + ":8080",
		Manifest: man, Since: time.Now().UTC()})
	require.NoError(e.t, e.mods.Sync(e.t.Context()))
	m, err := e.st.Modules().Get(e.t.Context(), core.ModuleID(id))
	require.NoError(e.t, err)
	m.Visibility = vis
	require.NoError(e.t, e.st.Modules().Put(e.t.Context(), m))
}

func (e *env) enable(m core.ModuleID) {
	e.t.Helper()
	require.NoError(e.t, e.st.Modules().SetAccountModule(e.t.Context(), core.AccountModule{AccountID: e.acc.ID, ModuleID: m,
		Enabled: true, UpdatedAt: time.Now().UTC()}))
}

type reqOpt func(*http.Request)

func (e *env) do(method, path string, body any, token string, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		require.NoError(e.t, err)
		rd = bytes.NewReader(raw)
	}
	r := httptest.NewRequestWithContext(e.t.Context(), method, path, rd)
	r.RemoteAddr = "198.51.100.7:4242"
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		r.Header.Set(gatekeeper.Brand.CSRFHeader, "1")
		r.Header.Set("Origin", publicURL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if token != "" {
		r.AddCookie(&http.Cookie{Name: gatekeeper.Brand.SessionCookie, Value: token, Secure: true, HttpOnly: true,
			SameSite: http.SameSiteStrictMode})
	}
	for _, o := range opts {
		o(r)
	}
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, r)
	return w
}

type errBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Module  string `json:"module"`
}

func errOf(t *testing.T, w *httptest.ResponseRecorder) errBody {
	t.Helper()
	var b errBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &b), w.Body.String())
	return b
}

var notesTab = &contract.Tab{Title: map[string]string{"en": "Notes", "ru": "Notes (ru)"}, Icon: "list"}

func sampleDoc() contract.TabDocument {
	return contract.TabDocument{Version: 1, Title: "Notes", Sections: []contract.TabSection{{ID: "mine",
		Rows: []contract.TabRow{{ID: "n1", Title: "Milk"}}}}}
}

func TestGetTab(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.caller.doc = sampleDoc()
	tok := e.session(e.member)

	w := e.do(http.MethodGet, "/api/account/modules/notes/tab?lang=ru", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var doc contract.TabDocument
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &doc))
	assert.Equal(t, sampleDoc(), doc)
	assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	require.Len(t, e.caller.tabs, 1)
	call := e.caller.tabs[0]
	assert.Equal(t, core.ModuleID("notes"), call.module)
	assert.Equal(t, e.member.ID, call.viewer.Person.ID, "the module is asked for the person who looks")
	assert.Equal(t, e.acc.ID, call.viewer.Account.ID)
	assert.Equal(t, "ru", call.lang)
}

func TestGetTabLanguage(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.owner)
	tests := []struct{ query, want string }{
		{"", "en"}, {"?lang=de", "de"}, {"?lang=pt-BR", "pt-BR"}, {"?lang=zh-Hant-TW", "zh-Hant-TW"},
		{"?lang=fil", "fil"}, {"?lang=", "en"}, {"?lang=e", "en"}, {"?lang=english-US-x-y", "en"},
		{"?lang=en_US", "en"}, {"?lang=en%0d%0aX-Evil:1", "en"}, {"?lang=en,ru", "en"}, {"?lang=*", "en"},
		{"?lang=" + strings.Repeat("a", 36), "en"},
		{"?lang=en-aaaaaaaa-bbbbbbbb-cccccccc-ddddd", "en-aaaaaaaa-bbbbbbbb-cccccccc-ddddd"}, // 35 characters
		{"?lang=en-aaaaaaaa-bbbbbbbb-cccccccc-dddddd", "en"},                                 // 36
		{"?lang=en-" + strings.Repeat("a", 9), "en"},                                         // a subtag of 9
		{"?lang=%D1%80%D1%83", "en"},
	}
	for _, tt := range tests {
		e.caller.tabs = nil
		w := e.do(http.MethodGet, "/api/account/modules/notes/tab"+tt.query, nil, tok)
		require.Equal(t, http.StatusOK, w.Code, tt.query)
		require.Len(t, e.caller.tabs, 1)
		assert.Equal(t, tt.want, e.caller.tabs[0].lang, tt.query)
	}
}

func TestTabRefusals(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.module("plain", core.Visibility{All: true}, nil)
	e.module("other-only", core.Visibility{Accounts: []core.AccountID{"acc_other"}}, notesTab)
	e.module("off", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.enable("plain")
	e.enable("other-only")
	tok := e.session(e.member)
	body := map[string]string{"section": "s", "row": "r", "action": "a"}

	tests := []struct {
		name   string
		path   string
		status int
		code   string
	}{
		{"a module that does not exist", "/api/account/modules/nobody/tab", 404, "not_found"},
		{"a bad id", "/api/account/modules/NOT_VALID/tab", 404, "not_found"},
		{"a module without a tab", "/api/account/modules/plain/tab", 404, "not_found"},
		{"a module hidden from the account", "/api/account/modules/other-only/tab", 404, "not_found"},
		{"a module switched off", "/api/account/modules/off/tab", 403, "module_off"},
	}
	for _, tt := range tests {
		t.Run("get "+tt.name, func(t *testing.T) {
			w := e.do(http.MethodGet, tt.path, nil, tok)
			require.Equal(t, tt.status, w.Code, w.Body.String())
			assert.Equal(t, tt.code, errOf(t, w).Error)
		})
		t.Run("post "+tt.name, func(t *testing.T) {
			w := e.do(http.MethodPost, tt.path+"/action", body, tok)
			require.Equal(t, tt.status, w.Code, w.Body.String())
			assert.Equal(t, tt.code, errOf(t, w).Error)
		})
	}
	assert.Empty(t, e.caller.tabs, "none of them reached the module")
	assert.Empty(t, e.caller.actions)

	t.Run("a hidden module looks like one that does not exist", func(t *testing.T) {
		a := e.do(http.MethodGet, "/api/account/modules/other-only/tab", nil, tok)
		b := e.do(http.MethodGet, "/api/account/modules/nobody/tab", nil, tok)
		assert.Equal(t, b.Code, a.Code)
		assert.Equal(t, b.Body.String(), a.Body.String())
	})
	t.Run("no session", func(t *testing.T) {
		assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, "").Code)
		assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodPost, "/api/account/modules/notes/tab/action", body, "").Code)
	})
	t.Run("a session that ended", func(t *testing.T) {
		assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, "nope").Code)
	})
}

func TestTabUpstreamFailures(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.owner)
	body := map[string]string{"section": "s", "row": "r", "action": "a"}

	e.caller.tabErr = &gateway.UpstreamError{Module: "notes", Status: 500, Err: errors.New("secret detail of the module")}
	e.caller.actErr = e.caller.tabErr
	w := e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok)
	require.Equal(t, http.StatusBadGateway, w.Code)
	assert.Equal(t, errBody{Error: "upstream", Message: "the module notes did not answer", Module: "notes"}, errOf(t, w))
	assert.NotContains(t, w.Body.String(), "secret detail")
	w = e.do(http.MethodPost, "/api/account/modules/notes/tab/action", body, tok)
	require.Equal(t, http.StatusBadGateway, w.Code)
	assert.Equal(t, "upstream", errOf(t, w).Error)

	// A document that breaks a rule is an UpstreamError from the caller, with the rule in the cause.
	_, perr := contract.ParseTabDocument([]byte(`{"version":9}`))
	e.caller.tabErr = &gateway.UpstreamError{Module: "notes", Status: 200, Err: perr}
	w = e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok)
	require.Equal(t, http.StatusBadGateway, w.Code)

	e.caller.tabErr = fmt.Errorf("module notes: %w", core.ErrNotFound)
	assert.Equal(t, http.StatusNotFound, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok).Code)

	e.caller.tabErr = errors.New("something else, with a detail")
	w = e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok)
	require.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "internal", errOf(t, w).Error)
	assert.NotContains(t, w.Body.String(), "detail")
}

func TestTabAction(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.member)
	e.caller.result = contract.TabActionResult{Toast: "Deleted", Document: func() *contract.TabDocument {
		d := sampleDoc()
		return &d
	}()}
	body := map[string]string{"section": "mine", "row": "n1", "action": "delete"}

	w := e.do(http.MethodPost, "/api/account/modules/notes/tab/action", body, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var res contract.TabActionResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
	assert.Equal(t, e.caller.result, res)
	require.Len(t, e.caller.actions, 1)
	assert.Equal(t, contract.TabActionRequest{Section: "mine", Row: "n1", Action: "delete"}, e.caller.actions[0].req)
	assert.Equal(t, e.member.ID, e.caller.actions[0].viewer.Person.ID)
	assert.Equal(t, "en", e.caller.actions[0].lang, "no lang: English")

	w = e.do(http.MethodPost, "/api/account/modules/notes/tab/action?lang=ru", body, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "ru", e.caller.actions[1].lang)

	e.caller.result = contract.TabActionResult{}
	w = e.do(http.MethodPost, "/api/account/modules/notes/tab/action", body, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{}`, w.Body.String())

	e.caller.actErr = &gateway.TabRefusal{Module: "notes", Status: 409, Message: "That note is gone."}
	w = e.do(http.MethodPost, "/api/account/modules/notes/tab/action", body, tok)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	assert.Equal(t, errBody{Error: "action_refused", Message: "That note is gone."}, errOf(t, w))
}

// TestTabElementsReachTheApps: the elements of the UI build (the attention card, a section's search and phone variant,
// the kinds the apps run, an answer's live session) reach the apps as the module sent them.
func TestTabElementsReachTheApps(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.member)
	doc := sampleDoc()
	doc.Attention = &contract.TabAttention{Title: "Solve the captcha", Subtitle: "Your assistant's request",
		Tone: contract.ToneWarning, Action: contract.TabAction{ID: "screen", Title: "Open", Live: "l-0123456789abcdef"}}
	doc.Sections[0].Search = contract.TabSearch{On: true, Placeholder: "Find"}
	doc.Sections[0].Phone = &contract.TabSectionPhone{Footer: "On a phone"}
	doc.Sections[0].Rows[0].Actions = []contract.TabAction{{ID: "copy", Title: "Copy", Copy: "K7QX"}}
	e.caller.doc = doc

	w := e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var raw map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &raw))
	assert.Equal(t, map[string]any{"title": "Solve the captcha", "subtitle": "Your assistant's request", "tone": "warning",
		"action": map[string]any{"id": "screen", "title": "Open", "live": "l-0123456789abcdef"}}, raw["attention"])
	section := raw["sections"].([]any)[0].(map[string]any)
	assert.Equal(t, "Find", section["search"])
	assert.Equal(t, map[string]any{"footer": "On a phone"}, section["phone"])

	e.caller.result = contract.TabActionResult{Toast: "Update the app", Live: "l-0123456789abcdef"}
	w = e.do(http.MethodPost, "/api/account/modules/notes/tab/action",
		map[string]string{"section": "mine", "row": "n1", "action": "open"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"toast":"Update the app","live":"l-0123456789abcdef"}`, w.Body.String())
}

func TestTabActionBody(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.owner)
	const path = "/api/account/modules/notes/tab/action"
	long := strings.Repeat("a", 129)
	tests := []struct {
		name   string
		body   any
		status int
	}{
		{"missing action", map[string]string{"section": "s", "row": "r"}, 400},
		{"empty section", map[string]string{"section": "", "row": "r", "action": "a"}, 400},
		{"empty row", map[string]string{"section": "s", "row": "", "action": "a"}, 400},
		{"a document action without its action", map[string]string{"section": "", "row": "", "action": ""}, 400},
		{"a document action", map[string]string{"section": "", "row": "", "action": "add"}, 200},
		{"a document action, section and row left out", map[string]string{"action": "add"}, 200},
		{"a space in the row", map[string]string{"section": "s", "row": "r r", "action": "a"}, 400},
		{"a slash in the action", map[string]string{"section": "s", "row": "r", "action": "a/b"}, 400},
		{"an id of 129", map[string]string{"section": long, "row": "r", "action": "a"}, 400},
		{"a newline", map[string]string{"section": "s\n", "row": "r", "action": "a"}, 400},
		{"not an object", `[]`, 400},
		{"not JSON", `{"section":`, 400},
		{"empty", ``, 415},
		{"too big", `{"section":"` + strings.Repeat("a", 3000) + `"}`, 413},
		{"ids of 128", map[string]string{"section": long[:128], "row": "r.1:x-y_z", "action": "A"}, 200},
		{"extra fields", map[string]any{"section": "s", "row": "r", "action": "a", "x": 1}, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := tt.body
			if s, ok := tt.body.(string); ok && s == "" {
				body = nil
			}
			w := e.do(http.MethodPost, path, body, tok)
			assert.Equal(t, tt.status, w.Code, w.Body.String())
			if tt.status != 200 {
				assert.Equal(t, "invalid", errOf(t, w).Error)
			}
		})
	}
	t.Run("not application/json", func(t *testing.T) {
		w := e.do(http.MethodPost, path, `{"section":"s","row":"r","action":"a"}`, tok, func(r *http.Request) {
			r.Header.Set("Content-Type", "text/plain")
		})
		assert.Equal(t, http.StatusUnsupportedMediaType, w.Code)
	})
	t.Run("a form", func(t *testing.T) {
		w := e.do(http.MethodPost, path, `section=s&row=r&action=a`, tok, func(r *http.Request) {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		})
		assert.Equal(t, http.StatusUnsupportedMediaType, w.Code)
	})
}

func TestTabActionNeedsCSRFChecks(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.owner)
	body := map[string]string{"section": "s", "row": "r", "action": "a"}
	const path = "/api/account/modules/notes/tab/action"

	tests := []struct {
		name string
		opt  reqOpt
	}{
		{"no CSRF header", func(r *http.Request) { r.Header.Del(gatekeeper.Brand.CSRFHeader) }},
		{"another origin", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }},
		{"a cross-site fetch", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := e.do(http.MethodPost, path, body, tok, tt.opt)
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		})
	}
	assert.Empty(t, e.caller.actions, "no module was asked")
	assert.Equal(t, http.StatusOK, e.do(http.MethodPost, path, body, tok).Code)
}

// TestTabActionIsWriteLimited: tab actions count against the per-person write limit of the account API; reads have
// their own limit (TestTabReadIsLimited).
func TestTabActionIsWriteLimited(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.owner)
	body := map[string]string{"section": "s", "row": "r", "action": "a"}
	codes := map[int]int{}
	for range 100 {
		codes[e.do(http.MethodPost, "/api/account/modules/notes/tab/action", body, tok).Code]++
	}
	assert.InDelta(t, 60, codes[http.StatusOK], 2, "%v", codes)
	assert.Equal(t, 100, codes[http.StatusOK]+codes[http.StatusTooManyRequests], "%v", codes)
}

// TestTabReadIsLimited (SR1-22): a person's tab reads are limited to 60 a minute with a burst of 20; past that it is
// 429 rate_limited with Retry-After, the module is not asked, and the bucket refills with time. Other people and the
// write limit are not affected.
func TestTabReadIsLimited(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.caller.doc = sampleDoc()
	tok, other := e.session(e.owner), e.session(e.member)
	e.frozen = time.Unix(1_800_000_000, 0)
	const path = "/api/account/modules/notes/tab"

	for i := range 20 {
		require.Equal(t, http.StatusOK, e.do(http.MethodGet, path, nil, tok).Code, "read %d", i)
	}
	w := e.do(http.MethodGet, path, nil, tok)
	require.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
	assert.Equal(t, "rate_limited", errOf(t, w).Error)
	assert.Equal(t, "1", w.Header().Get("Retry-After"))
	assert.Len(t, e.caller.tabs, 20, "the refused read did not reach the module")

	// Another person has a bucket of their own, and actions keep the write limit.
	assert.Equal(t, http.StatusOK, e.do(http.MethodGet, path, nil, other).Code)
	body := map[string]string{"section": "s", "row": "r", "action": "a"}
	assert.Equal(t, http.StatusOK, e.do(http.MethodPost, path+"/action", body, tok).Code)

	// 60 a minute is one a second.
	e.frozen = e.frozen.Add(time.Second)
	assert.Equal(t, http.StatusOK, e.do(http.MethodGet, path, nil, tok).Code)
	assert.Equal(t, http.StatusTooManyRequests, e.do(http.MethodGet, path, nil, tok).Code)
	e.frozen = e.frozen.Add(time.Minute)
	for range 20 {
		require.Equal(t, http.StatusOK, e.do(http.MethodGet, path, nil, tok).Code)
	}
	assert.Equal(t, http.StatusTooManyRequests, e.do(http.MethodGet, path, nil, tok).Code)
}

// TestTabDoesNotLogContent: the hub's log of a tab call names the module and the rule broken, never the document.
func TestTabDoesNotLogContent(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.owner)
	e.caller.doc = sampleDoc()
	e.caller.tabErr = errors.New("unclassified TOPSECRET")
	e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok)
	for _, en := range e.logs.All() {
		assert.NotContains(t, en.Message, "Milk")
	}
}

// appSession is session for a native app client: its token travels in Authorization: Session <token>.
func (e *env) appSession(p core.Person) string {
	e.t.Helper()
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte("app\x00" + token)) // the gatekeeper hashes an app token with a label
	now := time.Now().UTC()
	require.NoError(e.t, e.st.Sessions().Create(e.t.Context(), core.Session{IDHash: sum[:], PersonID: p.ID, CreatedAt: now,
		LastSeenAt: now, ExpiresAt: now.Add(time.Hour), Kind: gk.SessionApp}))
	return token
}
