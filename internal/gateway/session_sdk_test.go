package gateway

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withBearer adds an Authorization header to every request of an MCP client.
type withBearer struct {
	base  http.RoundTripper
	token string
}

func (b withBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}

// TestAStatefulSDKModuleKeepsItsSessionsThroughTheGateway runs the MCP Go SDK on both sides: a stateful module (the
// kind that keys state on Mcp-Session-Id) and a client with its standalone event stream. The wrapping is invisible
// to both, and another person's valid token cannot use the session.
func TestAStatefulSDKModuleKeepsItsSessionsThroughTheGateway(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	server := mcp.NewServer(&mcp.Implementation{Name: "hello", Version: "1"}, nil)
	type out struct {
		Session string `json:"session"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "note_list"},
		func(_ context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, out, error) {
			return nil, out{Session: req.Session.ID()}, nil
		})
	sdk := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	h.module.handle(sdk.ServeHTTP)

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   h.hub.URL + "/mcp/hello",
		HTTPClient: &http.Client{Transport: withBearer{base: h.client.Transport, token: "tok-alice"}},
		MaxRetries: -1,
	}, nil)
	require.NoError(t, err)

	var moduleSession string
	for range 2 {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "note_list"})
		require.NoError(t, err)
		require.False(t, res.IsError, "%+v", res.Content)
		got, ok := res.StructuredContent.(map[string]any)
		require.True(t, ok, "%T", res.StructuredContent)
		moduleSession, _ = got["session"].(string)
		require.NotEmpty(t, moduleSession)
	}
	assert.Equal(t, wrappedSession("hello", "grt_per_alice", moduleSession), cs.ID(),
		"the client holds the wrapped id, the module its own")

	req := h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-bob",
		strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"note_list"}}`))
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Mcp-Session-Id", cs.ID())
	a := h.do(t, req)
	assert.Equal(t, http.StatusNotFound, a.status, "Bob's valid token does not open Alice's session")

	require.NoError(t, cs.Close())
	for _, r := range h.module.requests() {
		requireVerified(t, r)
		if v := r.header.Get("Mcp-Session-Id"); v != "" {
			assert.Equal(t, moduleSession, v, "%s %s", r.method, r.uri)
		}
	}
	methods := map[string]bool{}
	for _, r := range h.module.requests() {
		methods[r.method] = true
	}
	assert.True(t, methods[http.MethodDelete], "the client's DELETE of the session reached the module")
}
