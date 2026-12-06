package gateway

// A module call that fails is logged with the route's template, the door, the module and the status, never with the
// caller's path or query: a GET of the public sub-path carries its capability there.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
)

func TestAFailedModuleCallLogsNoPathOrQuery(t *testing.T) {
	const capability, sig, query = "cap_SECRETCAPABILITY", "SECRETSIG", "SECRETQUERY"
	tests := []struct {
		name, method, path, auth string
		door, route, module, op  string
		slow                     bool // the module takes the call and never answers, else it is down
		status                   int
	}{
		{name: "the public sub-path, a module that is down", method: http.MethodGet,
			path: "/api/notes/public/v1/calls/" + capability + "/heard?sig=" + sig,
			door: doorPublic, route: "/api/:id/*rest", module: "notes", op: "Get", status: http.StatusBadGateway},
		{name: "the public sub-path, a module that does not answer in time", method: http.MethodPost,
			path: "/api/notes/public/v1/calls/" + capability + "/heard?sig=" + sig, slow: true,
			door: doorPublic, route: "/api/:id/*rest", module: "notes", op: "Post", status: http.StatusGatewayTimeout},
		{name: "the app API", method: http.MethodGet, path: "/api/notes/files/" + capability + "?q=" + query,
			auth: "Bearer tok-memo", door: doorApp, route: "/api/:id/*rest", module: "notes", op: "Get",
			status: http.StatusBadGateway},
		{name: "the MCP door", method: http.MethodPost, path: "/mcp/hello?q=" + query, auth: "Bearer tok-alice",
			door: doorMCP, route: "/mcp/:id", module: "hello", op: "Post", status: http.StatusBadGateway},
		{name: "the MCP door below its path", method: http.MethodGet, path: "/mcp/hello/" + capability + "?q=" + query,
			auth: "Bearer tok-alice", door: doorMCP, route: "/mcp/:id/*rest", module: "hello", op: "Get",
			status: http.StatusBadGateway},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{HeaderTimeout: 50 * time.Millisecond}, CallerOptions{})
			if tt.slow {
				h.notes.handle(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
			} else {
				down := httptest.NewServer(http.NotFoundHandler())
				down.Close()
				for _, id := range []core.ModuleID{"hello", "notes"} {
					m, man, err := h.registry.Get(t.Context(), id)
					require.NoError(t, err)
					m.Upstream = down.URL
					h.registry.put(m, man)
				}
			}
			var body io.Reader
			if tt.method == http.MethodPost {
				body = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)
			}
			a := h.do(t, h.request(t, tt.method, tt.path, tt.auth, body))
			require.Equal(t, tt.status, a.status)
			assert.Equal(t, codeUpstream, a.errorCode(t))

			failed := h.logs.FilterMessage("module call failed").AllUntimed()
			require.Len(t, failed, 1)
			f := failed[0].ContextMap()
			assert.Equal(t, tt.door, f["door"])
			assert.Equal(t, tt.route, f["route"])
			assert.Equal(t, tt.module, f["module"])
			assert.EqualValues(t, tt.status, f["status"])
			assert.NotEmpty(t, f["request_id"])
			require.IsType(t, "", f["error"])
			assert.True(t, strings.HasPrefix(f["error"].(string), tt.op+": "), "the cause, %q", f["error"])
			h.requireNoSecrets(t, capability, sig, query, "tok-memo", "tok-alice")
		})
	}
}

func TestUpstreamURLErrorsHoldNoPath(t *testing.T) {
	_, err := upstreamURL(core.Module{ID: "notes", Upstream: "http://fh-mod-notes:8080"}, "cap_SECRET/x", "q=1")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "cap_SECRET")
}
