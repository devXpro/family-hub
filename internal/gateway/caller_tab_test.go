package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/pkg/contract"
)

const tabDoc = `{"version":1,"title":"Notes","sections":[{"id":"mine","rows":[{"id":"n1","title":"Milk",
"actions":[{"id":"delete","title":"Delete","style":"destructive","confirm":"Delete?"}]}]}]}`

// tabModule is a module that serves the tab and form endpoints behind pkg/contract's verifier, and records what it got.
type tabModule struct {
	srv *httptest.Server

	mu      sync.Mutex
	handler http.HandlerFunc
	gotLang []string
	claims  []contract.IdentityClaims
	paths   []string
	bodies  []string
}

func newTabModule(t *testing.T, h *harness) *tabModule {
	t.Helper()
	const id core.ModuleID = "tabmod"
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: filepath.Join(h.keysDir, identity.JWKSFile),
		Issuer: hubURL, ModuleID: string(id)})
	require.NoError(t, err)
	m := &tabModule{}
	serve := func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		hd := m.handler
		m.gotLang = append(m.gotLang, r.Header.Get("Accept-Language"))
		if c, ok := contract.ClaimsFromContext(r.Context()); ok {
			m.claims = append(m.claims, c)
		}
		m.paths = append(m.paths, r.Method+" "+r.URL.RequestURI())
		body, _ := io.ReadAll(r.Body)
		m.bodies = append(m.bodies, string(body))
		m.mu.Unlock()
		hd(w, r)
	}
	mux := http.NewServeMux()
	mux.Handle("GET "+contract.PathTab, v.Middleware(contract.ScopeTab)(http.HandlerFunc(serve)))
	mux.Handle("GET "+contract.PathTabPage, v.Middleware(contract.ScopeTab)(http.HandlerFunc(serve)))
	mux.Handle("POST "+contract.PathTabAction, v.Middleware(contract.ScopeTab)(http.HandlerFunc(serve)))
	mux.Handle("POST "+contract.PathTabExport, v.Middleware(contract.ScopeTab)(http.HandlerFunc(serve)))
	mux.Handle("GET "+contract.PathForm, v.Middleware(contract.ScopeForm)(http.HandlerFunc(serve)))
	mux.Handle("POST "+contract.PathForm, v.Middleware(contract.ScopeForm)(http.HandlerFunc(serve)))
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	h.registry.put(core.Module{ID: id, Name: "Tabs", State: core.ModuleRunning, Upstream: m.srv.URL}, helloManifest())
	h.registry.enable("acc_a", id)
	return m
}

func (m *tabModule) answer(status int, body string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.handler = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestCallerTab(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newTabModule(t, h)
	m.answer(http.StatusOK, tabDoc)

	doc, err := h.caller.Tab(context.Background(), "tabmod", h.alice(), "pt-BR")
	require.NoError(t, err)
	assert.Equal(t, "Notes", doc.Title)
	assert.Equal(t, "Milk", doc.Sections[0].Rows[0].Title)

	require.Len(t, m.claims, 1, "the module's verifier let the call through")
	c := m.claims[0]
	assert.Equal(t, contract.ScopeTab, c.Scope)
	assert.Equal(t, contract.ClientHub, c.Client)
	assert.Equal(t, "per_alice", c.Subject)
	assert.Equal(t, "acc_a", c.Account)
	assert.Equal(t, "Alice", c.Name)
	assert.Equal(t, "owner", c.Role)
	assert.Equal(t, "tabmod", c.Audience)
	assert.Equal(t, []string{"pt-BR"}, m.gotLang)
	assert.Equal(t, []string{"GET /hub/v1/tab"}, m.paths)

	calls := h.logs.FilterMessage("hub call").All()
	require.Len(t, calls, 1)
	assert.Equal(t, "debug", calls[0].Level.String(), "opening a tab is frequent: it stays out of the Info log")
	h.requireNoSecrets(t, "Milk", "Alice")

	// A member's identity names the member.
	bob := viewerOf(h.people.people["per_bob"], "acc_a")
	_, err = h.caller.Tab(context.Background(), "tabmod", bob, "en")
	require.NoError(t, err)
	assert.Equal(t, "per_bob", m.claims[1].Subject)
	assert.Equal(t, "member", m.claims[1].Role)
}

func TestCallerTabFails(t *testing.T) {
	huge := `{"version":1,"title":"` + strings.Repeat("x", contract.TabMaxDocumentBytes) + `"}`
	tests := []struct {
		name    string
		status  int
		body    string
		rule    string // the contract.TabError's rule, when the document is what failed
		upstrNo int    // the UpstreamError's status
	}{
		{"a 500", 500, `{"error":"boom"}`, "", 500},
		{"a 404", 404, ``, "", 404},
		{"a 401, the hub's own identity refused", 401, ``, "", 401},
		{"a 204", 204, ``, "", 204},
		{"not JSON", 200, `<html>`, contract.TabRuleJSON, 200},
		{"a wrong version", 200, `{"version":2}`, contract.TabRuleVersion, 200},
		{"an http link", 200, `{"version":1,"sections":[{"id":"a","rows":[{"id":"r","title":"t","url":"http://example.com"}]}]}`,
			contract.TabRuleURL, 200},
		{"too big", 200, huge, contract.TabRuleSize, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			m := newTabModule(t, h)
			m.answer(tt.status, tt.body)
			_, err := h.caller.Tab(context.Background(), "tabmod", h.alice(), "en")
			require.ErrorIs(t, err, ErrUpstream)
			var ue *UpstreamError
			require.ErrorAs(t, err, &ue)
			assert.Equal(t, tt.upstrNo, ue.Status)
			if tt.rule != "" {
				var te *contract.TabError
				require.ErrorAs(t, err, &te)
				assert.Equal(t, tt.rule, te.Rule)
			}
			warn := h.logs.FilterMessage("hub call failed").All()
			require.NotEmpty(t, warn, "a failure is logged")
			h.requireNoSecrets(t, "<html>", "http://example.com")
		})
	}

	t.Run("a stopped module", func(t *testing.T) {
		h := newHarness(t, Options{}, CallerOptions{})
		_, err := h.caller.Tab(context.Background(), "stopped", h.alice(), "en")
		require.ErrorIs(t, err, ErrUpstream)
	})
	t.Run("an unknown module", func(t *testing.T) {
		h := newHarness(t, Options{}, CallerOptions{})
		_, err := h.caller.Tab(context.Background(), "nobody", h.alice(), "en")
		require.ErrorIs(t, err, core.ErrNotFound)
	})
	t.Run("a viewer without a person", func(t *testing.T) {
		h := newHarness(t, Options{}, CallerOptions{})
		_, err := h.caller.Tab(context.Background(), "hello", core.Viewer{}, "en")
		require.Error(t, err)
	})
}

const tabPage = `{"version":1,"title":"Milk","blocks":[{"type":"text","text":"Two liters"}],
"actions":[{"id":"done","title":"Done"}]}`

func TestCallerTabPage(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newTabModule(t, h)
	m.answer(http.StatusOK, tabPage)

	page, err := h.caller.TabPage(context.Background(), "tabmod", h.alice(), "ru", "mine", "n1")
	require.NoError(t, err)
	assert.Equal(t, "Milk", page.Title)
	assert.Equal(t, "Two liters", page.Blocks[0].Text)
	require.Len(t, m.claims, 1)
	assert.Equal(t, contract.ScopeTab, m.claims[0].Scope)
	assert.Equal(t, "per_alice", m.claims[0].Subject)
	assert.Equal(t, []string{"ru"}, m.gotLang)
	assert.Equal(t, []string{"GET /hub/v1/tab/page?section=mine&row=n1"}, m.paths)
	assert.Equal(t, "debug", h.logs.FilterMessage("hub call").All()[0].Level.String())

	_, err = h.caller.TabPage(context.Background(), "tabmod", h.alice(), "en", "mine", "a&b")
	require.Error(t, err, "ids that are no ids are refused before the module is asked")
	assert.Len(t, m.paths, 1)
	_, err = h.caller.TabPage(context.Background(), "tabmod", h.alice(), "en", "", "n1")
	require.Error(t, err)
	_, err = h.caller.TabPage(context.Background(), "tabmod", core.Viewer{}, "en", "mine", "n1")
	require.Error(t, err)
}

func TestCallerTabPageGone(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newTabModule(t, h)
	m.answer(http.StatusNotFound, `{"error":"gone","message":"The row is gone"}`)
	_, err := h.caller.TabPage(context.Background(), "tabmod", h.alice(), "en", "mine", "n1")
	require.ErrorIs(t, err, ErrPageGone)
	assert.NotErrorIs(t, err, ErrUpstream, "a row that is gone is no failure of the module")
	assert.Empty(t, h.logs.FilterMessage("hub call failed").All())
}

func TestCallerTabPageFails(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		rule   string
	}{
		{"a 500", 500, `{"error":"boom"}`, ""},
		{"a 404 that is no gone", 404, `{"error":"nope"}`, ""},
		{"a 404 without a body", 404, ``, ""},
		{"a 401", 401, ``, ""},
		{"not JSON", 200, `<html>`, contract.TabRuleJSON},
		{"a wrong version", 200, `{"version":2,"title":"x"}`, contract.TabRuleVersion},
		{"no title", 200, `{"version":1}`, contract.TabRuleLength},
		{"a form the manifest lacks", 200, `{"version":1,"title":"x","edit":{"id":"e","title":"Edit","form":"ghost"}}`,
			contract.TabRuleForm},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			m := newTabModule(t, h)
			m.answer(tt.status, tt.body)
			_, err := h.caller.TabPage(context.Background(), "tabmod", h.alice(), "en", "mine", "n1")
			require.ErrorIs(t, err, ErrUpstream)
			assert.NotErrorIs(t, err, ErrPageGone)
			if tt.rule != "" {
				var te *contract.TabError
				require.ErrorAs(t, err, &te)
				assert.Equal(t, tt.rule, te.Rule)
			}
			require.NotEmpty(t, h.logs.FilterMessage("hub call failed").All())
			h.requireNoSecrets(t, "<html>")
		})
	}
}

func TestCallerTabTimesOut(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{StatusTimeout: 100 * time.Millisecond})
	m := newTabModule(t, h)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	m.mu.Lock()
	m.handler = func(http.ResponseWriter, *http.Request) { <-release }
	m.mu.Unlock()
	start := time.Now()
	_, err := h.caller.Tab(context.Background(), "tabmod", h.alice(), "en")
	require.ErrorIs(t, err, ErrUpstream)
	assert.Less(t, time.Since(start), 5*time.Second)
}

func TestCallerTabAction(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newTabModule(t, h)
	req := contract.TabActionRequest{Section: "mine", Row: "n1", Action: "delete"}

	m.answer(http.StatusOK, `{"toast":"Deleted","document":`+tabDoc+`}`)
	res, err := h.caller.TabAction(context.Background(), "tabmod", h.alice(), "ru", req)
	require.NoError(t, err)
	assert.Equal(t, "Deleted", res.Toast)
	require.NotNil(t, res.Document)
	assert.Equal(t, "Notes", res.Document.Title)
	require.Len(t, m.claims, 1)
	assert.Equal(t, contract.ScopeTab, m.claims[0].Scope)
	assert.Equal(t, "per_alice", m.claims[0].Subject)
	assert.Equal(t, []string{"POST /hub/v1/tab/action"}, m.paths)
	assert.Equal(t, []string{"ru"}, m.gotLang, "the module answers in the viewer's language")
	assert.JSONEq(t, `{"section":"mine","row":"n1","action":"delete"}`, m.bodies[0])
	assert.Equal(t, "info", h.logs.FilterMessage("hub call").All()[0].Level.String())

	m.answer(http.StatusOK, `{}`)
	res, err = h.caller.TabAction(context.Background(), "tabmod", h.alice(), "ru", req)
	require.NoError(t, err)
	assert.Nil(t, res.Document, "nothing: the hub loads the tab again")

	for _, status := range []int{400, 403, 404, 409, 422} {
		m.answer(status, `{"error":"gone","message":"That note\u0000 was already\u0007 deleted.\nSorry."}`)
		_, err = h.caller.TabAction(context.Background(), "tabmod", h.alice(), "ru", req)
		var refusal *TabRefusal
		require.ErrorAs(t, err, &refusal, "status %d", status)
		assert.Equal(t, status, refusal.Status)
		assert.Equal(t, "That note was already deleted.\nSorry.", refusal.Message)
		assert.NotErrorIs(t, err, ErrUpstream)
	}

	long := strings.Repeat("é", 500)
	m.answer(http.StatusUnprocessableEntity, `{"error":"x","message":"`+long+`"}`)
	_, err = h.caller.TabAction(context.Background(), "tabmod", h.alice(), "ru", req)
	var refusal *TabRefusal
	require.ErrorAs(t, err, &refusal)
	assert.Equal(t, strings.Repeat("é", 199)+"…", refusal.Message, "at most 200 characters")
}

func TestCallerTabActionFails(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"a 500", 500, `{"error":"boom","message":"it broke"}`},
		{"a 401", 401, `{"error":"x","message":"unauthorized"}`},
		{"a 204", 204, ``},
		{"a 202", 202, `{}`},
		{"a 4xx without a body", 400, ``},
		{"a 4xx with an empty message", 400, `{"error":"x","message":"   "}`},
		{"a 4xx with a message of control characters", 400, `{"error":"x","message":"\u0000\u0001"}`},
		{"a 4xx that is no JSON", 404, `<html>nope</html>`},
		{"a 200 that is no JSON", 200, `ok`},
		{"a 200 with a broken document", 200, `{"document":{"version":3}}`},
		{"a 200 with a long toast", 200, `{"toast":"` + strings.Repeat("x", 201) + `"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			m := newTabModule(t, h)
			m.answer(tt.status, tt.body)
			_, err := h.caller.TabAction(context.Background(), "tabmod", h.alice(), "en",
				contract.TabActionRequest{Section: "s", Row: "r", Action: "a"})
			require.ErrorIs(t, err, ErrUpstream)
			var refusal *TabRefusal
			assert.False(t, errors.As(err, &refusal))
		})
	}
}

func TestTabRefusalIsOpaqueInLogs(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	m := newTabModule(t, h)
	m.answer(http.StatusConflict, `{"error":"x","message":"secret-sentence"}`)
	_, err := h.caller.TabAction(context.Background(), "tabmod", h.alice(), "en",
		contract.TabActionRequest{Section: "s", Row: "r", Action: "a"})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-sentence", "the refusal's text goes to the person, not to logs")
	h.requireNoSecrets(t, "secret-sentence")
}
