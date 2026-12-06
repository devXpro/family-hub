package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"

	"github.com/devXpro/family-hub/pkg/contract"
)

// The harness's module "notes" declares http.api /app; tok-memo is Bob's token of the native app memoapp for it.

func TestAPIForwardsANativeAppsCall(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.notes.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "module=1")
		w.Header().Set("X-Module", "1")
		w.Header().Set("Cache-Control", "public, max-age=600")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":"rem_1"}`)
	})
	body := `{"title":"Pick up Bella"}`
	req := h.request(t, http.MethodPost, "/api/notes/v1/tasks?since=3", "Bearer tok-memo", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", "__Host-fh_session=s3cret")
	req.Header.Set("X-Hub-Public", "forged")
	req.Header.Set("X-Hub-Identity", "forged")
	req.Header.Set("Mcp-Session-Id", "sess-1")
	a := h.do(t, req)

	require.Equal(t, http.StatusCreated, a.status, "body %s", a.body)
	assert.JSONEq(t, `{"id":"rem_1"}`, string(a.body))
	assert.Equal(t, "application/json", a.header.Get("Content-Type"))
	assert.Equal(t, "no-store", a.header.Get("Cache-Control"), "the module's own never passes")
	assert.Equal(t, gatewayCSP, a.header.Get("Content-Security-Policy"))
	assert.Empty(t, a.header.Values("Set-Cookie"))
	assert.Empty(t, a.header.Values("X-Module"))

	got := h.notes.only(t)
	assert.Equal(t, http.MethodPost, got.method)
	assert.Equal(t, "/app/v1/tasks?since=3", got.uri)
	assert.Equal(t, body, string(got.body))
	assert.Equal(t, []string{"Accept", "Content-Length", "Content-Type", "X-Hub-Identity", "X-Request-Id"},
		headerNames(got.header))
	c := got.claims
	assert.Equal(t, contract.ScopeApp, c.Scope)
	assert.Equal(t, contract.ClientApp, c.Client)
	assert.Equal(t, "memoapp", c.App)
	assert.Equal(t, "per_bob", c.Subject)
	assert.Equal(t, "acc_a", c.Account)
	assert.Equal(t, "Bob", c.Name)
	assert.Equal(t, "member", c.Role)
	assert.Equal(t, "notes", c.Audience)

	entries := h.callEntries()
	require.Len(t, entries, 1)
	m := entries[0].ContextMap()
	assert.Equal(t, doorApp, m["door"])
	assert.Equal(t, "app:memoapp", m["client"])
	assert.Equal(t, "per_bob", m["person"])
	h.requireNoSecrets(t, "tok-memo", "s3cret", "Bob", "Bella")
}

func TestAPIMethods(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		a := h.do(t, h.request(t, m, "/api/notes/v1/tasks/rem_1", "Bearer tok-memo", nil))
		assert.Equal(t, http.StatusOK, a.status, m)
	}
	for _, r := range h.notes.requests() {
		requireVerified(t, r)
		assert.Equal(t, "/app/v1/tasks/rem_1", r.uri)
	}
	assert.Len(t, h.notes.requests(), 5)
	a := h.do(t, h.request(t, http.MethodOptions, "/api/notes/v1/tasks", "Bearer tok-memo", nil))
	assert.Equal(t, http.StatusNotFound, a.status, "no other method")
}

func TestAPIRefuses(t *testing.T) {
	prm := `resource_metadata="` + hubURL + `/.well-known/oauth-protected-resource/mcp/notes", scope="mcp"`
	tests := []struct {
		name, path, auth string
		status           int
		code, wwwAuth    string
	}{
		{"no token", "/api/notes/v1/x", "", 401, codeUnauthorized, "Bearer " + prm},
		{"an unknown token", "/api/notes/v1/x", "Bearer junk", 401, codeInvalidToken, `Bearer error="invalid_token", ` + prm},
		{"a token of another module", "/api/notes/v1/x", "Bearer tok-memo-hello", 401, codeInvalidToken,
			`Bearer error="invalid_token", ` + prm},
		{"an assistant's token", "/api/notes/v1/x", "Bearer tok-gpt-notes", 403, codeForbidden, ""},
		{"an app the hub does not declare", "/api/notes/v1/x", "Bearer tok-desk", 403, codeForbidden, ""},
		{"the module is off for the account", "/api/notes/v1/x", "Bearer tok-memo-carol", 403, codeForbidden, ""},
		{"a module without http.api", "/api/hello/v1/x", "Bearer tok-memo-hello", 404, codeNotFound, ""},
		{"an unknown module", "/api/nope/v1/x", "Bearer tok-memo", 404, codeNotFound, ""},
		{"a bad module id", "/api/Notes/v1/x", "Bearer tok-memo", 404, codeNotFound, ""},
		{"dot segments", "/api/notes/v1/../../hub/v1/account", "Bearer tok-memo", 404, codeNotFound, ""},
		{"encoded dot segments", "/api/notes/%2e%2e/hub/v1/account", "Bearer tok-memo", 404, codeNotFound, ""},
		{"a double slash", "/api/notes//x", "Bearer tok-memo", 404, codeNotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			a := h.do(t, h.request(t, http.MethodGet, tt.path, tt.auth, nil))
			require.Equal(t, tt.status, a.status, "body %s", a.body)
			assert.Equal(t, tt.code, a.errorCode(t))
			assert.Equal(t, tt.wwwAuth, a.header.Get("WWW-Authenticate"))
			assert.Equal(t, gatewayCSP, a.header.Get("Content-Security-Policy"))
			assert.Empty(t, h.notes.requests(), "nothing reaches the module")
			h.requireNoSecrets(t, "tok-memo", "tok-gpt-notes", "tok-desk")
		})
	}
}

// TestMCPRefusesAppTokens: a native app's token, for the module's MCP resource, is 403 at /mcp/<id>,
// declared app or not; an assistant's token for the same module still passes.
func TestMCPRefusesAppTokens(t *testing.T) {
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for _, tok := range []string{"tok-memo", "tok-desk"} {
		t.Run(tok, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			a := h.do(t, h.request(t, http.MethodPost, "/mcp/notes", "Bearer "+tok, strings.NewReader(ping)))
			require.Equal(t, http.StatusForbidden, a.status, "body %s", a.body)
			assert.Equal(t, codeForbidden, a.errorCode(t))
			assert.Empty(t, h.notes.requests(), "nothing reaches the module")
		})
	}
	h := newHarness(t, Options{}, CallerOptions{})
	a := h.do(t, h.request(t, http.MethodPost, "/mcp/notes", "Bearer tok-gpt-notes", strings.NewReader(ping)))
	assert.Equal(t, http.StatusOK, a.status, "body %s", a.body)
}

func TestAPIModuleRefusingTheIdentityIsAnUpstreamError(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.notes.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
	})
	a := h.do(t, h.request(t, http.MethodGet, "/api/notes/v1/x", "Bearer tok-memo", nil))
	assert.Equal(t, http.StatusBadGateway, a.status, "a 401 would send the app into a useless OAuth round")
	assert.Empty(t, a.header.Get("WWW-Authenticate"))
}

func TestPublicForwardsWithoutIdentity(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.notes.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"state":"ringing"}`)
	})
	req := h.request(t, http.MethodGet, "/api/notes/public/v1/calls/hub:rem_1:1?cap=abc", "Bearer tok-memo", nil)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Hub-Identity", "forged")
	req.Header.Set("X-Hub-Public", "forged")
	req.Header.Set("Cookie", "__Host-fh_session=s3cret")
	a := h.do(t, req)
	require.Equal(t, http.StatusOK, a.status, "body %s", a.body)
	assert.JSONEq(t, `{"state":"ringing"}`, string(a.body))
	assert.Equal(t, gatewayCSP, a.header.Get("Content-Security-Policy"))

	got := h.notes.only(t)
	assert.Equal(t, "/app/public/v1/calls/hub:rem_1:1?cap=abc", got.uri)
	assert.Equal(t, []string{"Accept", "X-Hub-Public", "X-Request-Id"}, headerNames(got.header),
		"no identity and no Authorization, even when the caller sends a token")
	c := got.claims
	assert.Equal(t, contract.ScopePublic, c.Scope)
	assert.Equal(t, contract.ClientHub, c.Client)
	assert.Equal(t, "notes", c.Audience)
	assert.Empty(t, c.Subject)
	assert.Empty(t, c.Account)
	assert.Empty(t, c.App)

	body := `{"cap":"abc","device":"watch"}`
	req = h.request(t, http.MethodPost, "/api/notes/public/v1/calls/c1/heard", "", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	a = h.do(t, req)
	require.Equal(t, http.StatusOK, a.status, "body %s", a.body)
	got = h.notes.requests()[1]
	requireVerified(t, got)
	assert.Equal(t, body, string(got.body))
	assert.Equal(t, "/app/public/v1/calls/c1/heard", got.uri)

	entries := h.callEntries()
	require.Len(t, entries, 2)
	m := entries[0].ContextMap()
	assert.Equal(t, doorPublic, m["door"])
	assert.Empty(t, m["account"])
	assert.Empty(t, m["person"])
	h.requireNoSecrets(t, "tok-memo", "s3cret", "abc")
}

func TestPublicRefuses(t *testing.T) {
	big := strings.Repeat("a", contract.MaxPublicBodyBytes+1)
	tests := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"PUT", http.MethodPut, "/api/notes/public/v1/calls/c1", "", 405, codeInvalid},
		{"DELETE", http.MethodDelete, "/api/notes/public/v1/calls/c1", "", 405, codeInvalid},
		{"a body over 8 KiB", http.MethodPost, "/api/notes/public/v1/calls/c1/heard", big, 413, codeInvalid},
		{"a module without http.api", http.MethodGet, "/api/hello/public/v1/calls/c1", "", 404, codeNotFound},
		{"a stopped module", http.MethodGet, "/api/stopped/public/v1/calls/c1", "", 404, codeNotFound},
		{"dot segments", http.MethodGet, "/api/notes/public/../v1/tasks", "", 404, codeNotFound},
		{"climbing to hub", http.MethodGet, "/api/notes/public/%2e%2e/%2e%2e/hub/v1/status", "", 404, codeNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			var body io.Reader
			if tt.body != "" {
				body = strings.NewReader(tt.body)
			}
			a := h.do(t, h.request(t, tt.method, tt.path, "", body))
			require.Equal(t, tt.status, a.status, "body %s", a.body)
			assert.Equal(t, tt.code, a.errorCode(t))
			assert.Empty(t, h.notes.requests(), "nothing reaches the module")
		})
	}
}

func TestPublicRateLimitPerAddress(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	call := func(method, ip string) answer {
		path := "/api/notes/public/v1/calls/c1"
		if method == http.MethodPost {
			path += "/heard"
		}
		req := h.request(t, method, path, "", nil)
		req.Header.Set("CF-Connecting-IP", ip)
		return h.do(t, req)
	}
	for i := range publicGetBurst {
		require.Equal(t, http.StatusOK, call(http.MethodGet, "203.0.113.7").status, "request %d", i+1)
	}
	a := call(http.MethodGet, "203.0.113.7")
	require.Equal(t, http.StatusTooManyRequests, a.status)
	assert.Equal(t, codeRateLimited, a.errorCode(t))
	wait, err := strconv.Atoi(a.header.Get("Retry-After"))
	require.NoError(t, err)
	assert.Equal(t, 1, wait, "one GET in 0.5 s at 120 a minute, rounded up")

	// Polling has emptied the GET bucket; the answers of the same address still pass.
	for i := range publicPostBurst {
		require.Equal(t, http.StatusOK, call(http.MethodPost, "203.0.113.7").status, "POST %d", i+1)
	}
	a = call(http.MethodPost, "203.0.113.7")
	require.Equal(t, http.StatusTooManyRequests, a.status)
	wait, err = strconv.Atoi(a.header.Get("Retry-After"))
	require.NoError(t, err)
	assert.Equal(t, 2, wait, "one POST in 2 s at 30 a minute")

	assert.Equal(t, http.StatusOK, call(http.MethodGet, "203.0.113.8").status, "another address has its own buckets")
	for i := range publicGetBurst {
		require.Equal(t, http.StatusOK, call(http.MethodGet, "2001:db8::"+strconv.Itoa(i+1)).status, "request %d", i+1)
	}
	assert.Equal(t, http.StatusTooManyRequests, call(http.MethodGet, "2001:db8::ff").status,
		"IPv6 addresses count per /64")
	assert.Len(t, h.notes.requests(), publicGetBurst+publicPostBurst+1+publicGetBurst)
}

// TestPublicRateLimitPerModule: the bucket every address shares is the module's: a flood at one module leaves
// another's public path open.
func TestPublicRateLimitPerModule(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.gw.public.module["notes"] = rate.NewLimiter(0, 0) // empty, never refills
	req := h.request(t, http.MethodGet, "/api/notes/public/v1/calls/c1", "", nil)
	a := h.do(t, req)
	require.Equal(t, http.StatusTooManyRequests, a.status)
	assert.Equal(t, codeRateLimited, a.errorCode(t))
	assert.NotEmpty(t, a.header.Get("Retry-After"))
	assert.Empty(t, h.notes.requests())
	assert.Equal(t, 1, h.logs.FilterMessageSnippet("the module's bucket for every address is empty").Len(),
		"the refusal is logged, without the address")
	// The same address on another module's public path is not refused by notes' bucket.
	ok, _ := h.gw.public.allowModule("other", time.Now())
	assert.True(t, ok)
}

func TestPublicLimits(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	l := newPublicLimits()
	for i := range publicGetBurst {
		ok, _, _ := l.allowAddress("a", false, now)
		require.True(t, ok, "GET %d", i+1)
	}
	ok, wait, full := l.allowAddress("a", false, now)
	require.False(t, ok)
	assert.False(t, full)
	assert.Equal(t, 500*time.Millisecond, wait, "120 a minute")
	ok, _, _ = l.allowAddress("a", false, now.Add(500*time.Millisecond))
	assert.True(t, ok, "one more GET after 0.5 s")

	for i := range publicPostBurst {
		ok, _, _ := l.allowAddress("a", true, now)
		require.True(t, ok, "POST %d: its own bucket", i+1)
	}
	ok, wait, _ = l.allowAddress("a", true, now)
	require.False(t, ok)
	assert.Equal(t, 2*time.Second, wait, "30 a minute")

	t.Run("every address together, per module", func(t *testing.T) {
		l := newPublicLimits()
		for i := range publicModuleBurst {
			ok, _ := l.allowModule("notes", now)
			require.True(t, ok, "request %d", i+1)
		}
		ok, wait := l.allowModule("notes", now)
		require.False(t, ok)
		assert.Equal(t, 10*time.Millisecond, wait, "6000 a minute")
		ok, _ = l.allowModule("hello", now)
		assert.True(t, ok, "another module has its own bucket")
		ok, _ = l.allowModule("notes", now.Add(10*time.Millisecond))
		assert.True(t, ok)
	})
	t.Run("the table of addresses is capped and pruned", func(t *testing.T) {
		l := newPublicLimits()
		for i := range maxPublicAddresses {
			l.address["addr-"+strconv.Itoa(i)] = &addressBucket{seen: now}
		}
		l.pruned = now
		ok, _, full := l.allowAddress("new", false, now.Add(time.Second))
		assert.False(t, ok, "a full table refuses a new address")
		assert.True(t, full)
		ok, _, _ = l.allowAddress("new", false, now.Add(publicAddressIdle+time.Second))
		assert.True(t, ok, "idle addresses are dropped")
		assert.Len(t, l.address, 1)
	})
	t.Run("warnings once a minute", func(t *testing.T) {
		l := newPublicLimits()
		assert.True(t, l.warn(now))
		assert.False(t, l.warn(now.Add(30*time.Second)))
		assert.True(t, l.warn(now.Add(publicWarnEvery)))
	})
}

func TestAddressKey(t *testing.T) {
	assert.Equal(t, "203.0.113.7", addressKey("203.0.113.7"))
	assert.Equal(t, "203.0.113.7", addressKey("::ffff:203.0.113.7"))
	assert.Equal(t, "2001:db8:1:2::/64", addressKey("2001:db8:1:2:3:4:5:6"))
	assert.Equal(t, strings.Repeat("x", 64), addressKey(strings.Repeat("x", 100)))
}

// TestAPIBesideTheHubsRoutes: /api/<id>/... lives in the same tree as the hub's own /api routes (auth, account,
// admin...). Those keep their handlers; a path of theirs that has none for the method falls through to the gateway,
// which finds no such module (contract.Validate keeps a module with http.api from taking their names).
func TestAPIBesideTheHubsRoutes(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	e := gin.New()
	hub := func(c *gin.Context) { c.String(http.StatusTeapot, "hub") }
	e.GET("/api/me", hub)
	e.GET("/api/account/connections", hub)
	e.DELETE("/api/account/connections/:id", hub)
	e.GET("/api/oauth/txn/:txn", hub)
	h.gw.RegisterRoutes(e)

	serve := func(method, path, auth string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		e.ServeHTTP(rec, req)
		return rec
	}
	for _, p := range []string{"/api/me", "/api/account/connections", "/api/oauth/txn/txn_1"} {
		assert.Equal(t, http.StatusTeapot, serve(http.MethodGet, p, "").Code, p)
	}
	assert.Equal(t, http.StatusTeapot, serve(http.MethodDelete, "/api/account/connections/grt_1", "").Code)
	assert.Equal(t, http.StatusNotFound, serve(http.MethodPost, "/api/account/connections", "Bearer tok-memo").Code)
	assert.Equal(t, http.StatusOK, serve(http.MethodGet, "/api/notes/v1/x", "Bearer tok-memo").Code)
	assert.Equal(t, http.StatusOK, serve(http.MethodGet, "/api/notes/public/v1/x", "").Code)
}
