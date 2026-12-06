package gateway

// Regression tests of the gateway hardening: caching, limits and session binding, the failure limit and the /hub/
// tree.

import (
	"encoding/pem"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// TestModuleCacheControlNeverPasses: a module that marks a file or an MCP answer cacheable no longer reaches
// Cloudflare with it. Also nosniff and the sandbox CSP on a module's download hold at the app API, which passes Content-Type only.
func TestModuleCacheControlNeverPasses(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.notes.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("Content-Disposition", `attachment; filename="report.pdf"`)
		_, _ = io.WriteString(w, "%PDF-1.7 family data")
	})
	a := h.do(t, h.request(t, http.MethodGet, "/api/notes/files/report.pdf", "Bearer tok-memo", nil))
	require.Equal(t, http.StatusOK, a.status)
	assert.Equal(t, []string{"no-store"}, a.header.Values("Cache-Control"))
	assert.Equal(t, "nosniff", a.header.Get("X-Content-Type-Options"))
	assert.Equal(t, gatewayCSP, a.header.Get("Content-Security-Policy"))
	assert.Equal(t, "application/pdf", a.header.Get("Content-Type"))
	assert.Empty(t, a.header.Get("Content-Disposition"))

	h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, s-maxage=600")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	})
	a = h.do(t, h.request(t, http.MethodGet, "/mcp/hello", "Bearer tok-alice", nil))
	require.Equal(t, http.StatusOK, a.status)
	assert.Equal(t, []string{"no-store"}, a.header.Values("Cache-Control"))

	h.module.handle(sseHandler(func(w http.ResponseWriter, _ http.Flusher, _ *http.Request) {
		_, _ = io.WriteString(w, "data: one\n\n")
	}))
	a = h.do(t, h.request(t, http.MethodGet, "/mcp/hello", "Bearer tok-alice", nil))
	require.Equal(t, http.StatusOK, a.status)
	assert.Equal(t, []string{"no-cache, no-store"}, a.header.Values("Cache-Control"), "an event stream")

	for _, tt := range []struct{ path, auth string }{
		{"/mcp/hello", ""},
		{"/mcp/hello", "Bearer tok-nope"},
		{"/mcp/nope", "Bearer tok-alice"},
		{"/api/notes/x", "Bearer tok-nope"},
		{"/api/plain/x", "Bearer tok-memo"},
	} {
		a = h.do(t, h.request(t, http.MethodGet, tt.path, tt.auth, nil))
		assert.Equal(t, []string{"no-store"}, a.header.Values("Cache-Control"), "the gateway's own %d on %s",
			a.status, tt.path)
	}
}

func TestSessionIDsAreBoundToTheGrant(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.module.handle(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Mcp-Session-Id") == "" {
			w.Header().Set("Mcp-Session-Id", "sess-alice")
		}
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
	})
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`
	a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(initialize)))
	require.Equal(t, http.StatusOK, a.status, "body %s", a.body)
	alice := a.header.Get("Mcp-Session-Id")
	assert.Equal(t, wrappedSession("hello", "grt_per_alice", "sess-alice"), alice)
	require.Len(t, h.module.requests(), 1)

	withSession := func(method, token, session string) answer {
		req := h.request(t, method, "/mcp/hello", token, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"ping"}`))
		req.Header.Set("Mcp-Session-Id", session)
		return h.do(t, req)
	}

	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		a = withSession(method, "Bearer tok-alice", alice)
		require.Equal(t, http.StatusOK, a.status, "%s: body %s", method, a.body)
		got := h.module.requests()
		last := got[len(got)-1]
		requireVerified(t, last)
		assert.Equal(t, []string{"sess-alice"}, last.header.Values("Mcp-Session-Id"), "the module sees its own id")
	}
	seen := len(h.module.requests())

	tag, _, _ := strings.Cut(alice, ".")
	refused := []struct {
		name, token, session string
		status               int
	}{
		{"another person's session, with her own valid token", "Bearer tok-bob", alice, http.StatusNotFound},
		{"the module's bare id", "Bearer tok-alice", "sess-alice", http.StatusNotFound},
		{"a tag for another id", "Bearer tok-alice", tag + ".sess-bob", http.StatusNotFound},
		{"a changed tag", "Bearer tok-alice", flipFirst(alice), http.StatusNotFound},
		{"a tag alone", "Bearer tok-alice", tag + ".", http.StatusNotFound},
		{"the same session at another module", "Bearer tok-other", alice, http.StatusNotFound},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			path := "/mcp/hello"
			if tt.token == "Bearer tok-other" {
				path = "/mcp/other"
			}
			req := h.request(t, http.MethodPost, path, tt.token, strings.NewReader(`{}`))
			req.Header.Set("Mcp-Session-Id", tt.session)
			a := h.do(t, req)
			require.Equal(t, tt.status, a.status, "body %s", a.body)
			assert.Equal(t, codeNotFound, a.errorCode(t))
			assert.Len(t, h.module.requests(), seen, "nothing reaches the module")
		})
	}

	t.Run("two session ids", func(t *testing.T) {
		req := h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{}`))
		req.Header.Add("Mcp-Session-Id", alice)
		req.Header.Add("Mcp-Session-Id", alice)
		a := h.do(t, req)
		require.Equal(t, http.StatusBadRequest, a.status)
		assert.Equal(t, codeInvalid, a.errorCode(t))
		assert.Len(t, h.module.requests(), seen)
	})

	t.Run("the same module session under another grant gets another id", func(t *testing.T) {
		a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-bob", strings.NewReader(initialize)))
		require.Equal(t, http.StatusOK, a.status)
		bob := a.header.Get("Mcp-Session-Id")
		assert.Equal(t, wrappedSession("hello", "grt_per_bob", "sess-alice"), bob)
		assert.NotEqual(t, alice, bob)
	})

	t.Run("a restart with another key ends the sessions", func(t *testing.T) {
		d := h.gw.deps
		d.SessionKey = newSessionKey()
		g := New(d, Options{})
		t.Cleanup(g.Close)
		_, ok := g.sessions.unwrap("hello", "grt_per_alice", alice)
		assert.False(t, ok)
	})
	h.requireNoSecrets(t, "tok-alice", "tok-bob")
}

func TestSessionBinder(t *testing.T) {
	s := sessionBinder{key: testSessionKey}
	for _, id := range []string{"1", "sess-42", "a.b.c", strings.Repeat("x", 200), "~!@#$%^&*()"} {
		w := s.wrap("hello", "grt_1", id)
		assert.Equal(t, wrappedSession("hello", "grt_1", id), w)
		assert.Equal(t, wrappedSession("other", "grt_1", id), s.wrap("other", "grt_1", id))
		got, ok := s.unwrap("hello", "grt_1", w)
		require.True(t, ok, id)
		assert.Equal(t, id, got)
		_, ok = s.unwrap("hello", "grt_2", w)
		assert.False(t, ok, "another grant")
		_, ok = s.unwrap("other", "grt_1", w)
		assert.False(t, ok, "another module")
	}
	for _, bad := range []string{"", ".", "x", strings.Repeat("A", 22), strings.Repeat("A", 22) + ".",
		strings.Repeat("A", 23) + ".x", strings.Repeat("A", 21) + ".x"} {
		_, ok := s.unwrap("hello", "grt_1", bad)
		assert.False(t, ok, "%q", bad)
	}

	longest := strings.Repeat("s", maxSessionIDBytes)
	got, ok := s.unwrap("hello", "grt_1", s.wrap("hello", "grt_1", longest))
	assert.True(t, ok, "an id of the cap")
	assert.Equal(t, longest, got)
	_, ok = s.unwrap("hello", "grt_1", s.wrap("hello", "grt_1", longest+"s"))
	assert.False(t, ok, "an id above the cap, even with its own tag")
}

func TestValidSessionID(t *testing.T) {
	for _, id := range []string{"1", "sess-42", "a.b.c", "~!@#$%^&*()", uuidLike, strings.Repeat("x", maxSessionIDBytes)} {
		assert.True(t, validSessionID(id), "%q", id)
	}
	for _, id := range []string{"", "a b", "a\tb", "caf\xc3\xa9", "\x7f", strings.Repeat("x", maxSessionIDBytes+1)} {
		assert.False(t, validSessionID(id), "%q", id)
	}
}

const uuidLike = "0b8f3a52-4c1e-4f7a-9d2b-6a1c5e8f9d00"

// TestModuleSessionIDsAreCapped: a session id of a module above maxSessionIDBytes, or not visible ASCII, never reaches
// the caller, and a wrapped id above the cap never reaches the module, even with a matching tag.
func TestModuleSessionIDsAreCapped(t *testing.T) {
	longest := strings.Repeat("s", maxSessionIDBytes)
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`
	for _, tt := range []struct {
		name      string
		ids, want []string
	}{
		{"an id of the cap passes", []string{longest}, []string{longest}},
		{"a longer one is dropped", []string{longest + "s"}, nil},
		{"one with a space is dropped", []string{"sess 1"}, nil},
		{"one with a byte above ASCII is dropped", []string{"sess-\xc3\xa9"}, nil},
		{"an empty one is dropped", []string{""}, nil},
		{"only the bad one of two is dropped", []string{"sess-1", longest + "s"}, []string{"sess-1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header()["Mcp-Session-Id"] = tt.ids
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
			})
			a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(initialize)))
			require.Equal(t, http.StatusOK, a.status)
			var want []string
			for _, id := range tt.want {
				want = append(want, wrappedSession("hello", "grt_per_alice", id))
			}
			assert.Equal(t, want, a.header.Values("Mcp-Session-Id"))
			dropped := h.logs.FilterMessageSnippet("session id is dropped").AllUntimed()
			require.Len(t, dropped, len(tt.ids)-len(tt.want))
			for _, d := range dropped {
				assert.Equal(t, "hello", d.ContextMap()["module"])
				assert.Contains(t, d.ContextMap(), "bytes")
			}
			h.requireNoSecrets(t, longest+"s", "sess 1", "sess-\xc3\xa9")
		})
	}

	t.Run("a wrapped id above the cap is refused", func(t *testing.T) {
		h := newHarness(t, Options{}, CallerOptions{})
		send := func(wrapped string) answer {
			req := h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{}`))
			req.Header.Set("Mcp-Session-Id", wrapped)
			return h.do(t, req)
		}
		a := send(wrappedSession("hello", "grt_per_alice", longest+"s"))
		require.Equal(t, http.StatusNotFound, a.status)
		assert.Equal(t, codeNotFound, a.errorCode(t))
		assert.Empty(t, h.module.requests())

		a = send(wrappedSession("hello", "grt_per_alice", longest))
		require.Equal(t, http.StatusOK, a.status)
		assert.Equal(t, longest, h.module.only(t).header.Get("Mcp-Session-Id"))
	})
}

// TestModuleAnswerHeadersAreCapped: a module's answer whose header is above maxModuleHeaderBytes is 502, and is never
// held in full.
func TestModuleAnswerHeadersAreCapped(t *testing.T) {
	for _, tt := range []struct {
		padding, status int
	}{
		{32 << 10, http.StatusOK},
		{maxModuleHeaderBytes, http.StatusBadGateway},
	} {
		h := newHarness(t, Options{}, CallerOptions{})
		h.module.handle(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Padding", strings.Repeat("p", tt.padding))
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
		})
		a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{}`)))
		require.Equal(t, tt.status, a.status, "a header of %d bytes", tt.padding)
		assert.Empty(t, a.header.Get("X-Padding"))
	}
}

func TestInFlightCapPerAccountAndModule(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.registry.enable("acc_b", "hello")
	arrived := make(chan struct{}, inFlightPerModule)
	release := make(chan struct{})
	h.module.handle(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp/hold" {
			arrived <- struct{}{}
			select {
			case <-release:
			case <-time.After(failsafe):
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	})

	var wg sync.WaitGroup
	statuses := make(chan int, inFlightPerModule)
	for range inFlightPerModule {
		req := h.request(t, http.MethodPost, "/mcp/hello/hold", "Bearer tok-alice", strings.NewReader(`{}`))
		wg.Go(func() {
			resp, err := h.client.Do(req)
			if err != nil {
				statuses <- 0
				return
			}
			_ = resp.Body.Close()
			statuses <- resp.StatusCode
		})
	}
	for range inFlightPerModule {
		wait(t, arrived, "a held call to reach the module")
	}

	for _, tt := range []struct{ name, path, auth string }{
		{"the account's next MCP call", "/mcp/hello", "Bearer tok-bob"},
	} {
		a := h.do(t, h.request(t, http.MethodPost, tt.path, tt.auth, strings.NewReader(`{}`)))
		require.Equal(t, http.StatusTooManyRequests, a.status, tt.name)
		assert.Equal(t, codeRateLimited, a.errorCode(t))
		assert.Equal(t, "1", a.header.Get("Retry-After"))
	}
	for _, tt := range []struct{ name, path, auth string }{
		{"another account in the same module", "/mcp/hello", "Bearer tok-carol"},
		{"the same account in another module", "/mcp/other", "Bearer tok-other"},
	} {
		a := h.do(t, h.request(t, http.MethodPost, tt.path, tt.auth, strings.NewReader(`{}`)))
		assert.Equal(t, http.StatusOK, a.status, tt.name)
	}

	close(release)
	wg.Wait()
	close(statuses)
	for s := range statuses {
		assert.Equal(t, http.StatusOK, s)
	}
	a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-bob", strings.NewReader(`{}`)))
	assert.Equal(t, http.StatusOK, a.status, "the places come back")
}

func TestFailureLimitPerAddress(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	from := func(addr, method, path, auth string) answer {
		req := h.request(t, method, path, auth, strings.NewReader(`{}`))
		req.Header.Set("CF-Connecting-IP", addr)
		return h.do(t, req)
	}
	const attacker = "2001:db8:1:2::1"
	// The failures of the MCP door and the app API, of every kind, count together. A valid token of a disabled
	// person is no guess (mcpguard since gatekeeper v0.2): see the subtest below.
	junk := []struct{ method, path, auth string }{
		{http.MethodPost, "/mcp/hello", "Bearer tok-nope"},
		{http.MethodPost, "/mcp/hello", "Bearer tok-other"}, // a token of another module
		{http.MethodGet, "/api/notes/x", "Bearer tok-nope"},
		{http.MethodGet, "/api/notes/x", "Bearer tok-memo-hello"}, // an app's token of another module
	}
	for i := range failuresPerAddress {
		j := junk[i%len(junk)]
		a := from(attacker, j.method, j.path, j.auth)
		require.Equal(t, http.StatusUnauthorized, a.status, "failure %d", i+1)
	}
	for _, j := range junk {
		a := from("2001:db8:1:2:ffff::9", j.method, j.path, j.auth) // the same /64
		require.Equal(t, http.StatusTooManyRequests, a.status, "%s %s", j.path, j.auth)
		assert.Equal(t, codeRateLimited, a.errorCode(t))
		assert.Equal(t, "2", a.header.Get("Retry-After"), "one failure refills in 2 s")
		assert.Empty(t, a.header.Get("WWW-Authenticate"))
	}

	t.Run("no credential is no failure", func(t *testing.T) {
		a := from(attacker, http.MethodPost, "/mcp/hello", "")
		assert.Equal(t, http.StatusUnauthorized, a.status)
	})
	t.Run("a valid credential from a spent address passes", func(t *testing.T) {
		before := len(h.module.requests())
		notes := len(h.notes.requests())
		assert.Equal(t, http.StatusOK, from(attacker, http.MethodPost, "/mcp/hello", "Bearer tok-alice").status)
		assert.Equal(t, http.StatusOK, from(attacker, http.MethodGet, "/api/notes/x", "Bearer tok-memo").status)
		assert.Len(t, h.module.requests(), before+1)
		assert.Len(t, h.notes.requests(), notes+1)
	})
	t.Run("other addresses are not touched", func(t *testing.T) {
		for _, addr := range []string{"2001:db8:1:3::1", "203.0.113.7"} {
			a := from(addr, http.MethodPost, "/mcp/hello", "Bearer tok-nope")
			assert.Equal(t, http.StatusUnauthorized, a.status, addr)
		}
	})
	t.Run("a disabled person's valid token is refused but not counted", func(t *testing.T) {
		const addr = "198.51.100.7"
		for i := range failuresPerAddress + 1 {
			a := from(addr, http.MethodPost, "/mcp/hello", "Bearer tok-off")
			require.Equal(t, http.StatusUnauthorized, a.status, "request %d", i+1)
			assert.Equal(t, codeInvalidToken, a.errorCode(t))
		}
		assert.Equal(t, http.StatusUnauthorized, from(addr, http.MethodPost, "/mcp/hello", "Bearer tok-nope").status)
	})
}

func TestTheHubTreeIsNeverJoined(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	root := helloManifest()
	root.HTTP.MCP = "/" // valid in the contract today
	h.registry.put(core.Module{ID: "hello", Name: "Hello", State: core.ModuleRunning, Upstream: h.module.srv.URL}, root)

	for _, p := range []string{"/mcp/hello/hub/v1/account", "/mcp/hello/hub/v1/setup", "/mcp/hello/hub",
		"/mcp/hello/hub/", "/mcp/hello/HUB/v1/account", "/mcp/hello/Hub/v1/status"} {
		a := h.do(t, h.request(t, http.MethodPost, p, "Bearer tok-alice", strings.NewReader(`{}`)))
		require.Equal(t, http.StatusNotFound, a.status, p)
		assert.Equal(t, codeNotFound, a.errorCode(t), p)
	}
	assert.Empty(t, h.module.requests(), "nothing reaches the module")

	a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello/hubs", "Bearer tok-alice", strings.NewReader(`{}`)))
	require.Equal(t, http.StatusOK, a.status, "a path that only starts like it")
	got := h.module.only(t)
	assert.Equal(t, "//hubs", got.uri)
	assert.Equal(t, contract.ScopeMCP, got.claims.Scope)
}

func TestInHubTree(t *testing.T) {
	for p, want := range map[string]bool{
		"/hub": true, "/hub/": true, "/hub/v1/account": true, "//hub/v1": true, "/HUB/v1": true, "///hub": true,
		"/mcp": false, "/mcp/hub": false, "/hubs": false, "/api/v1/hub": false, "/": false, "": false,
	} {
		assert.Equal(t, want, inHubTree(p), p)
	}
}

func TestLoadSessionKey(t *testing.T) {
	t.Run("made once, then kept", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "keys")
		k1, err := LoadSessionKey(dir, nil)
		require.NoError(t, err)
		require.Len(t, k1, 32)
		path := filepath.Join(dir, SessionKeyFile)
		st, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())
		b, err := os.ReadFile(path) //nolint:gosec // G304: a file of the test's own temporary directory
		require.NoError(t, err)
		block, rest := pem.Decode(b)
		require.NotNil(t, block)
		assert.Equal(t, "MCP SESSION KEY", block.Type)
		assert.Equal(t, k1, block.Bytes)
		assert.Empty(t, rest)

		k2, err := LoadSessionKey(dir, nil)
		require.NoError(t, err)
		assert.Equal(t, k1, k2)
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Len(t, entries, 1, "no temporary file is left")
	})

	t.Run("an opened-up file is set back to 0600", func(t *testing.T) {
		dir := t.TempDir()
		k1, err := LoadSessionKey(dir, nil)
		require.NoError(t, err)
		path := filepath.Join(dir, SessionKeyFile)
		require.NoError(t, os.Chmod(path, 0o644)) //nolint:gosec // G302: opened up on purpose
		obs, logs := observer.New(zapcore.WarnLevel)
		k2, err := LoadSessionKey(dir, zap.New(obs))
		require.NoError(t, err)
		assert.Equal(t, k1, k2)
		st, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())
		assert.Equal(t, 1, logs.Len())
	})

	block := func(typ string, n int) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: make([]byte, n)}))
	}
	for name, content := range map[string]string{
		"empty":        "",
		"garbage":      "not a key",
		"another type": block("PRIVATE KEY", 32),
		"too short":    block(sessionKeyPEM, 16),
		"too long":     block(sessionKeyPEM, 64),
		"two blocks":   block(sessionKeyPEM, 32) + block(sessionKeyPEM, 32),
		"with headers": string(pem.EncodeToMemory(&pem.Block{Type: sessionKeyPEM, Headers: map[string]string{"a": "b"},
			Bytes: make([]byte, 32)})),
	} {
		t.Run("a broken file stops the start: "+name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, SessionKeyFile)
			require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			_, err := LoadSessionKey(dir, nil)
			require.Error(t, err)
			b, rerr := os.ReadFile(path) //nolint:gosec // G304: a file of the test's own temporary directory
			require.NoError(t, rerr)
			assert.Equal(t, content, string(b), "the hub never replaces a key on its own")
		})
	}

	t.Run("no directory", func(t *testing.T) {
		_, err := LoadSessionKey("", nil)
		require.Error(t, err)
	})
}

// flipFirst changes the first character of s.
func flipFirst(s string) string {
	if s[0] == 'A' {
		return "B" + s[1:]
	}
	return "A" + s[1:]
}
