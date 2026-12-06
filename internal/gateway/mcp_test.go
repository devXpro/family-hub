package gateway

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

const gatewayCSP = "default-src 'none'; frame-ancestors 'none'; sandbox"

var requestIDPattern = regexp.MustCompile(`^req_[a-z2-7]{16}$`)

func headerNames(h http.Header) []string {
	var names []string
	for k := range h {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

// TestMCPForwardsModernRoutingHeaders: MCP 2026-07-28, which ChatGPT speaks, repeats the method, the tool name and
// arguments in Mcp-Method, Mcp-Name and Mcp-Param-* headers, and a module's SDK refuses a call whose headers are
// missing. They pass; lookalikes do not.
func TestMCPForwardsModernRoutingHeaders(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`)
	})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note_add","arguments":{"text":"x"}}}`
	req := h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(body))
	for k, v := range map[string]string{
		"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
		"Mcp-Protocol-Version": "2026-07-28", "Mcp-Method": "tools/call", "Mcp-Name": "note_add", "mcp-param-text": "x",
		"Mcp-Param-": "no name", "Mcp-Params": "lookalike", "X-Mcp-Param-Text": "lookalike", "Mcp-Other": "1",
	} {
		req.Header.Set(k, v)
	}
	a := h.do(t, req)
	require.Equal(t, http.StatusOK, a.status, "body %s", a.body)

	got := h.module.only(t)
	assert.Equal(t, []string{"Accept", "Content-Length", "Content-Type", "Mcp-Method", "Mcp-Name", "Mcp-Param-Text",
		"Mcp-Protocol-Version", "X-Hub-Identity", "X-Request-Id"}, headerNames(got.header))
	assert.Equal(t, "tools/call", got.header.Get("Mcp-Method"))
	assert.Equal(t, "note_add", got.header.Get("Mcp-Name"))
	assert.Equal(t, "x", got.header.Get("Mcp-Param-Text"))
	assert.Equal(t, "2026-07-28", got.header.Get("Mcp-Protocol-Version"))
}

func TestMCPForwardsTheCallWithAFreshIdentityAndFiltersHeaders(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
		for k, v := range map[string]string{
			"Content-Type": "application/json", "Mcp-Session-Id": "sess-42", "Cache-Control": "no-store",
			"Set-Cookie": "module=1; Path=/", "X-Powered-By": "module", "Access-Control-Allow-Origin": "*",
			"Location": "https://elsewhere.example/", "WWW-Authenticate": "Basic", "Content-Security-Policy": "default-src *",
			"Strict-Transport-Security": "max-age=1", "X-Frame-Options": "ALLOWALL",
		} {
			w.Header().Set(k, v)
		}
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`)
	})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note_add","arguments":{"text":"x"}}}`
	req := h.request(t, http.MethodPost, "/mcp/hello?trace=1", "Bearer tok-alice", strings.NewReader(body))
	session := wrappedSession("hello", "grt_per_alice", "sess-42") // the module's sess-42 as Alice's grant got it
	for k, v := range map[string]string{
		"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
		"Mcp-Session-Id": session, "Mcp-Protocol-Version": "2025-06-18", "Last-Event-ID": "7",
		"Cookie": "__Host-fh_session=s3cret", "X-Forwarded-For": "203.0.113.9", "CF-Connecting-IP": "203.0.113.9",
		"Origin": "https://chatgpt.com", "User-Agent": "openai-mcp/1.0", "X-Custom": "1", "X-Hub-Identity": "forged",
		"X-Request-Id": "req_forged",
	} {
		req.Header.Set(k, v)
	}
	a := h.do(t, req)

	require.Equal(t, http.StatusOK, a.status, "body %s", a.body)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`, string(a.body))
	assert.Equal(t, "application/json", a.header.Get("Content-Type"))
	assert.Equal(t, session, a.header.Get("Mcp-Session-Id"))
	assert.Equal(t, "no-store", a.header.Get("Cache-Control"))
	assert.Equal(t, gatewayCSP, a.header.Get("Content-Security-Policy"))
	assert.Equal(t, "nosniff", a.header.Get("X-Content-Type-Options"))
	for _, k := range []string{"Set-Cookie", "X-Powered-By", "Access-Control-Allow-Origin", "Location",
		"WWW-Authenticate", "Strict-Transport-Security", "X-Frame-Options"} {
		assert.Empty(t, a.header.Values(k), "%s must not come back", k)
	}

	got := h.module.only(t)
	assert.Equal(t, http.MethodPost, got.method)
	assert.Equal(t, "/mcp?trace=1", got.uri)
	assert.Equal(t, body, string(got.body))
	assert.Equal(t, []string{"Accept", "Content-Length", "Content-Type", "Last-Event-Id", "Mcp-Protocol-Version",
		"Mcp-Session-Id", "X-Hub-Identity", "X-Request-Id"}, headerNames(got.header))
	assert.Equal(t, "application/json, text/event-stream", got.header.Get("Accept"))
	assert.Equal(t, "sess-42", got.header.Get("Mcp-Session-Id"))
	assert.Equal(t, "2025-06-18", got.header.Get("Mcp-Protocol-Version"))
	assert.Equal(t, "7", got.header.Get("Last-Event-ID"))
	assert.Regexp(t, requestIDPattern, got.header.Get("X-Request-Id"))

	c := got.claims
	assert.Equal(t, hubURL, c.Issuer)
	assert.Equal(t, "hello", c.Audience)
	assert.Equal(t, "per_alice", c.Subject)
	assert.Equal(t, "acc_a", c.Account)
	assert.Equal(t, "Alice", c.Name)
	assert.Equal(t, "owner", c.Role)
	assert.Equal(t, contract.ClientChatGPT, c.Client)
	assert.Equal(t, contract.ScopeMCP, c.Scope)
	assert.Equal(t, http.MethodPost, c.Method)
	assert.Equal(t, "/mcp?trace=1", c.Target)
	assert.Equal(t, contract.BodyHash([]byte(body)), c.BodyHash)
	assert.Equal(t, int64(contract.IdentityTTLSeconds), c.ExpiresAt-c.IssuedAt)
	assert.InDelta(t, time.Now().Unix(), c.IssuedAt, 5)
}

func TestMCPPathsMethodsAndClients(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	tests := []struct {
		method, path, auth, wantURI, wantClient string
		body                                    string
	}{
		{http.MethodPost, "/mcp/hello", "Bearer tok-alice", "/mcp", contract.ClientChatGPT, `{"jsonrpc":"2.0"}`},
		{http.MethodPost, "/mcp/hello/messages/a-1_b.c~d", "bearer tok-alice", "/mcp/messages/a-1_b.c~d",
			contract.ClientChatGPT, `{}`},
		{http.MethodGet, "/mcp/hello/", "BEARER tok-bob", "/mcp/", contract.ClientClaude, ""},
		{http.MethodDelete, "/mcp/hello?x=1&y=%20z", "Bearer tok-bob", "/mcp?x=1&y=%20z", contract.ClientClaude, ""},
	}
	for i, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			a := h.do(t, h.request(t, tt.method, tt.path, tt.auth, strings.NewReader(tt.body)))
			require.Equal(t, http.StatusOK, a.status, "body %s", a.body)
			got := h.module.requests()
			require.Len(t, got, i+1)
			r := got[i]
			requireVerified(t, r)
			assert.Equal(t, tt.method, r.method)
			assert.Equal(t, tt.wantURI, r.uri)
			assert.Equal(t, tt.wantURI, r.claims.Target)
			assert.Equal(t, tt.wantClient, r.claims.Client)
			assert.Equal(t, tt.body, string(r.body))
		})
	}
	jtis := map[string]bool{}
	for _, r := range h.module.requests() {
		assert.False(t, jtis[r.claims.ID], "every request gets its own jti")
		jtis[r.claims.ID] = true
	}
}

func TestMCPRefusals(t *testing.T) {
	const prm = `resource_metadata="https://hub.example.com/.well-known/oauth-protected-resource/mcp/hello", scope="mcp"`
	tests := []struct {
		name, method, path, auth string
		status                   int
		code                     string // "" when the answer is not the gateway's JSON
		wwwAuth                  string
	}{
		{"no token", http.MethodPost, "/mcp/hello", "", 401, codeUnauthorized, "Bearer " + prm},
		{"another scheme", http.MethodPost, "/mcp/hello", "Basic dXNlcjpwYXNz", 401, codeUnauthorized, "Bearer " + prm},
		{"an empty bearer", http.MethodGet, "/mcp/hello", "Bearer ", 401, codeUnauthorized, "Bearer " + prm},
		{"a bearer with spaces", http.MethodGet, "/mcp/hello", "Bearer tok alice", 401, codeUnauthorized, "Bearer " + prm},
		{"an unknown token", http.MethodPost, "/mcp/hello", "Bearer tok-nope", 401, codeInvalidToken,
			`Bearer error="invalid_token", ` + prm},
		{"a token of another module", http.MethodPost, "/mcp/hello", "Bearer tok-other", 401, codeInvalidToken,
			`Bearer error="invalid_token", ` + prm},
		{"a disabled person", http.MethodPost, "/mcp/hello", "Bearer tok-off", 401, codeInvalidToken,
			`Bearer error="invalid_token", ` + prm},
		{"a person who is gone", http.MethodPost, "/mcp/hello", "Bearer tok-ghost", 401, codeInvalidToken,
			`Bearer error="invalid_token", ` + prm},
		{"a person of another account", http.MethodPost, "/mcp/hello", "Bearer tok-moved", 401, codeInvalidToken,
			`Bearer error="invalid_token", ` + prm},
		{"the module is off for the account", http.MethodPost, "/mcp/hello", "Bearer tok-carol", 403, codeForbidden, ""},
		{"an unknown module", http.MethodPost, "/mcp/nope", "Bearer tok-alice", 404, codeNotFound, ""},
		{"a stopped module", http.MethodPost, "/mcp/stopped", "Bearer tok-alice", 404, codeNotFound, ""},
		{"a bad module id", http.MethodPost, "/mcp/Hello", "Bearer tok-alice", 404, codeNotFound, ""},
		{"dot segments", http.MethodPost, "/mcp/hello/../hub/v1/account", "Bearer tok-alice", 404, codeNotFound, ""},
		{"encoded dot segments", http.MethodPost, "/mcp/hello/%2e%2e/hub/v1/account", "Bearer tok-alice", 404,
			codeNotFound, ""},
		{"a single dot", http.MethodPost, "/mcp/hello/./x", "Bearer tok-alice", 404, codeNotFound, ""},
		{"a double slash", http.MethodPost, "/mcp/hello//x", "Bearer tok-alice", 404, codeNotFound, ""},
		{"an encoded slash", http.MethodPost, "/mcp/hello/a%2F..%2Fb", "Bearer tok-alice", 404, codeNotFound, ""},
		{"a backslash", http.MethodPost, "/mcp/hello/a%5Cb", "Bearer tok-alice", 404, codeNotFound, ""},
		{"a method MCP does not use", http.MethodPut, "/mcp/hello", "Bearer tok-alice", 404, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			a := h.do(t, h.request(t, tt.method, tt.path, tt.auth, strings.NewReader(`{}`)))
			require.Equal(t, tt.status, a.status, "body %s", a.body)
			if tt.code != "" {
				assert.Equal(t, tt.code, a.errorCode(t))
				assert.Equal(t, gatewayCSP, a.header.Get("Content-Security-Policy"))
			}
			assert.Equal(t, tt.wwwAuth, a.header.Get("WWW-Authenticate"))
			assert.Empty(t, h.module.requests(), "nothing reaches the module")
			h.requireNoSecrets(t, "tok-alice", "tok-other", "dXNlcjpwYXNz")
		})
	}
}

func TestMCPChecksTheTokensModuleItself(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.tokens.set(func(f *fakeTokens) { f.lenient = true }) // a validator that forgets the module
	a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-other", strings.NewReader(`{}`)))
	require.Equal(t, http.StatusUnauthorized, a.status)
	assert.Equal(t, codeInvalidToken, a.errorCode(t))
	assert.Empty(t, h.module.requests())
}

// TestMCPRouteAndTokenNameTheSameModule: the hub takes the module from its route, mcpguard checks the token against
// the resource of the request path. With Gin's defaults both read the same id; an engine that cleans paths
// (RemoveExtraSlash) routes /mcp/hello/../other to other while the path still names hello. A token for hello must
// not reach other then.
func TestMCPRouteAndTokenNameTheSameModule(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	engine := gin.New()
	engine.RemoveExtraSlash = true
	h.gw.RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/mcp/hello/../other",
		strings.NewReader(`{}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer tok-alice")
	a := h.do(t, req)
	require.Equal(t, http.StatusInternalServerError, a.status, "body %s", a.body)
	assert.Equal(t, codeInternal, a.errorCode(t))
	assert.Empty(t, h.module.requests(), "nothing reaches a module")
}

func TestMCPFailuresOfTheHubsOwnServices(t *testing.T) {
	boom := errors.New("mongo is down")
	tests := []struct {
		name string
		fail func(h *harness)
		log  string // the prefix of the one log line: the gateway's own, or the access check's (mcpguard)
	}{
		{"the token check", func(h *harness) { h.tokens.set(func(f *fakeTokens) { f.err = boom }) }, "mcpguard: "},
		{"the module registry", func(h *harness) { h.registry.fail(boom, nil) }, "gateway: "},
		{"the module switch", func(h *harness) { h.registry.fail(nil, boom) }, "mcpguard: "},
		{"the people", func(h *harness) { h.people.fail(boom) }, "mcpguard: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			tt.fail(h)
			a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{}`)))
			require.Equal(t, http.StatusInternalServerError, a.status)
			assert.Equal(t, codeInternal, a.errorCode(t))
			assert.NotContains(t, string(a.body), "mongo", "no detail in the answer")
			assert.Empty(t, h.module.requests())
			assert.Equal(t, 1, h.logs.FilterMessageSnippet(tt.log).Len(), "the cause is logged")
			h.requireNoSecrets(t, "tok-alice")
		})
	}
}

// paddedCall is a JSON-RPC ping of exactly n bytes.
func paddedCall(n int) []byte {
	head, tail := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"`, `"}}`
	return []byte(head + strings.Repeat("a", n-len(head)-len(tail)) + tail)
}

func TestMCPBodyCap(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	exact := paddedCall(contract.MaxBodyBytes)
	a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", bytes.NewReader(exact)))
	require.Equal(t, http.StatusOK, a.status)
	got := h.module.only(t)
	assert.Len(t, got.body, contract.MaxBodyBytes)

	over := paddedCall(contract.MaxBodyBytes + 1)
	a = h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", bytes.NewReader(over)))
	require.Equal(t, http.StatusRequestEntityTooLarge, a.status, "with Content-Length")
	assert.Equal(t, codeInvalid, a.errorCode(t))

	// Without Content-Length the body is sent chunked, and the gateway counts it itself.
	chunked := h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", struct{ io.Reader }{bytes.NewReader(over)})
	a = h.do(t, chunked)
	require.Equal(t, http.StatusRequestEntityTooLarge, a.status, "chunked")
	assert.Len(t, h.module.requests(), 1, "no oversized body reaches the module")
}

func TestMCPPassesTheModulesStatus(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"an accepted notification", http.StatusAccepted, ""},
		{"an unknown session", http.StatusNotFound, `{"jsonrpc":"2.0","error":{"code":-32001,"message":"no session"}}`},
		{"a bad request", http.StatusBadRequest, `{"jsonrpc":"2.0","error":{"code":-32600,"message":"bad"}}`},
		{"no SSE stream here", http.StatusMethodNotAllowed, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
				if tt.body != "" {
					w.Header().Set("Content-Type", "application/json")
				}
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})
			a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{}`)))
			assert.Equal(t, tt.status, a.status)
			assert.Equal(t, tt.body, string(a.body))
		})
	}
}

func TestMCPWhenTheModuleFails(t *testing.T) {
	t.Run("it refuses the hub's identity", func(t *testing.T) {
		h := newHarness(t, Options{}, CallerOptions{})
		h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
		})
		a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{}`)))
		require.Equal(t, http.StatusBadGateway, a.status, "not a 401 that would send the assistant into OAuth")
		assert.Equal(t, codeUpstream, a.errorCode(t))
		assert.Empty(t, a.header.Get("WWW-Authenticate"))
	})

	t.Run("it does not answer in time", func(t *testing.T) {
		h := newHarness(t, Options{HeaderTimeout: 50 * time.Millisecond}, CallerOptions{})
		cancelled := make(chan struct{})
		h.module.handle(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
			close(cancelled)
		})
		a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{}`)))
		require.Equal(t, http.StatusGatewayTimeout, a.status)
		assert.Equal(t, codeUpstream, a.errorCode(t))
		wait(t, cancelled, "the module's request to be cancelled")
	})

	t.Run("it is down", func(t *testing.T) {
		h := newHarness(t, Options{}, CallerOptions{})
		down := httptest.NewServer(http.NotFoundHandler())
		down.Close()
		h.registry.put(core.Module{ID: "hello", State: core.ModuleRunning, Upstream: down.URL}, helloManifest())
		a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{}`)))
		require.Equal(t, http.StatusBadGateway, a.status)
		assert.Equal(t, codeUpstream, a.errorCode(t))
	})

	for _, up := range []string{"ftp://fh-mod-hello:8080", "http://fh-mod-hello:8080/base", "http://user@fh-mod-hello",
		"fh-mod-hello:8080", "http://fh-mod-hello?x=1"} {
		t.Run("its address is "+up, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			h.registry.put(core.Module{ID: "hello", State: core.ModuleRunning, Upstream: up}, helloManifest())
			a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{}`)))
			require.Equal(t, http.StatusBadGateway, a.status)
		})
	}
}

func TestMCPLogsEveryCallWithoutSecrets(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"sekret-result"}]}}`)
	})
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note_add","arguments":{"text":"sekret-arg"}}}`
	a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(call)))
	require.Equal(t, http.StatusOK, a.status)
	odd := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"sekret-tool-name","arguments":{}}}`
	a = h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-bob", strings.NewReader(odd)))
	require.Equal(t, http.StatusOK, a.status)
	a = h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "", strings.NewReader(call)))
	require.Equal(t, http.StatusUnauthorized, a.status)

	entries := h.callEntries()
	require.Len(t, entries, 3)
	first := entries[0].ContextMap()
	assert.Equal(t, "mcp", first["door"])
	assert.Equal(t, "hello", first["module"])
	assert.Equal(t, "acc_a", first["account"])
	assert.Equal(t, "per_alice", first["person"])
	assert.Equal(t, "chatgpt", first["client"])
	assert.Equal(t, "POST", first["method"])
	assert.Equal(t, "tools/call", first["rpc"])
	assert.Equal(t, "note_add", first["tool"])
	assert.EqualValues(t, 200, first["status"])
	assert.Contains(t, first, "duration")
	assert.Equal(t, h.module.requests()[0].header.Get("X-Request-Id"), first["request_id"])

	second := entries[1].ContextMap()
	assert.Equal(t, "claude", second["client"])
	assert.Equal(t, "unknown", second["tool"], "a tool the manifest does not declare is not named")

	third := entries[2].ContextMap()
	assert.EqualValues(t, 401, third["status"])
	assert.Empty(t, third["person"])

	h.requireNoSecrets(t, "tok-alice", "tok-bob", "sekret-arg", "sekret-result", "sekret-tool-name", "Alice",
		"Bob")
}

func TestRPCSummary(t *testing.T) {
	man := helloManifest()
	tests := []struct {
		body, method, tool string
	}{
		{``, "", ""},
		{`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`, "initialize", ""},
		{`{"jsonrpc":"2.0","method":"notifications/initialized"}`, "notifications/initialized", ""},
		{`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"note_list"}}`, "tools/call", "note_list"},
		{`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"rm -rf"}}`, "tools/call", "unknown"},
		{`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":[1,2]}`, "tools/call", "unknown"},
		{`{"jsonrpc":"2.0","id":3,"method":"tools/call"}`, "tools/call", "unknown"},
		{`{"jsonrpc":"2.0","id":3,"method":"Alice's diary"}`, "other", ""},
		{`{"jsonrpc":"2.0","id":3,"method":7}`, "invalid", ""},
		{`{"jsonrpc":"2.0","id":3,"result":{}}`, "response", ""},
		{` [{"jsonrpc":"2.0","id":1,"method":"ping"}]`, "batch", ""},
		{`not json`, "invalid", ""},
	}
	for _, tt := range tests {
		method, tool := rpcSummary([]byte(tt.body), man)
		assert.Equal(t, tt.method, method, tt.body)
		assert.Equal(t, tt.tool, tool, tt.body)
	}
}

func TestCleanRest(t *testing.T) {
	for _, ok := range []string{"", "/", "/a", "/a/", "/a/b.c", "/a-b_c~d/e", "/..a", "/a..", "/.well"} {
		assert.True(t, cleanRest(ok, segmentPattern), ok)
	}
	for _, bad := range []string{"a", "//", "/a//b", "/.", "/..", "/a/./b", "/a/../b", "/a/..", "/a b", "/a%2Fb",
		"/a\\b", "/a\x00", "/a?b", "/ü"} {
		assert.False(t, cleanRest(bad, segmentPattern), bad)
		assert.False(t, cleanRest(bad, apiSegmentPattern), bad)
	}
	assert.False(t, cleanRest("/calls/hub:rem_1:1", segmentPattern), "no colon at the MCP door")
	assert.True(t, cleanRest("/calls/hub:rem_1:1", apiSegmentPattern), "the app API's call ids")
}
