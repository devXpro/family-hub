package gateway

// The MCP door passes on a tools/call only for a tool the module's manifest declares, and judges a body only when it
// can read it the way every JSON parser will.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckToolCalls(t *testing.T) {
	man := helloManifest() // note_add, note_list
	passes := []string{
		``, " \n\t", `{}`, `[]`, `{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":1,"result":{}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note_add","arguments":{"text":"hi"}}}`,
		`{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"note_list","_meta":{"progressToken":1}}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note_add"}}`,
		`[{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note_add"}},{"jsonrpc":"2.0","id":2,"method":"ping"}]`,
		`{"jsonrpc":"2.0","id":1,"method":"Tools/Call","params":{"name":"anything"}}`, // no such method: the module's
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note_add","arguments":{"Name":"x","name":"y"}}}`,
		`["x", 1]`,
	}
	for _, body := range passes {
		assert.Nil(t, checkToolCalls([]byte(body), man), "%s", body)
	}

	refused := []struct {
		body   string
		status int
		id     string // "" is null
		code   int
		msg    string
	}{
		{`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"wipe_all"}}`, 200, "7", rpcInvalidParams,
			"Unknown tool: wipe_all"},
		{`{"jsonrpc":"2.0","id":"x-1","method":"tools/call","params":{"name":"wipe_all"}}`, 200, `"x-1"`,
			rpcInvalidParams, "Unknown tool: wipe_all"},
		{`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"NOTE_ADD"}}`, 200, "7", rpcInvalidParams,
			"Unknown tool: NOTE_ADD"},
		{`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + strings.Repeat("x", 65) + `"}}`, 200, "7",
			rpcInvalidParams, "Unknown tool"},
		{`{"jsonrpc":"2.0","id":7,"method":"tools/call"}`, 200, "7", rpcInvalidParams, "Unknown tool"},
		{`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":["note_add"]}`, 200, "7", rpcInvalidParams,
			"Unknown tool"},
		{`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":1}}`, 200, "7", rpcInvalidParams,
			"Unknown tool"},
		{`{"jsonrpc":"2.0","id":null,"method":"tools/call","params":{"name":"wipe_all"}}`, 400, "", rpcInvalidParams,
			"Unknown tool: wipe_all"},
		{`{"jsonrpc":"2.0","id":{"a":1},"method":"tools/call","params":{"name":"wipe_all"}}`, 400, "",
			rpcInvalidParams, "Unknown tool: wipe_all"},
		{`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"wipe_all"}}`, 400, "", rpcInvalidParams,
			"Unknown tool: wipe_all"},
		{`[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"wipe_all"}}]`,
			400, "", rpcInvalidParams, "Unknown tool: wipe_all"},
		// read the same way by every parser, or not at all
		{`{"jsonrpc":"2.0","id":1,"method":"tools/list","METHOD":"tools/call","params":{"name":"wipe_all"}}`, 400, "",
			rpcInvalidRequest, "Invalid Request"},
		{`{"jsonrpc":"2.0","id":1,"Method":"tools/call","params":{"name":"wipe_all"}}`, 400, "", rpcInvalidRequest,
			"Invalid Request"},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","Params":{"name":"wipe_all"},"params":{"name":"note_add"}}`, 400,
			"", rpcInvalidRequest, "Invalid Request"},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","paramſ":{"name":"wipe_all"},"params":{"name":"note_add"}}`, 400,
			"", rpcInvalidRequest, "Invalid Request"},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wipe_all"},"params":{"name":"note_add"}}`, 400,
			"", rpcInvalidRequest, "Invalid Request"},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","method":"ping","params":{"name":"wipe_all"}}`, 400, "",
			rpcInvalidRequest, "Invalid Request"},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wipe_all","name":"note_add"}}`, 400, "",
			rpcInvalidRequest, "Invalid Request"},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"Name":"wipe_all","name":"note_add"}}`, 400, "",
			rpcInvalidRequest, "Invalid Request"},
		{"not json", 400, "", rpcParseError, "Parse error"},
		{"\xef\xbb\xbf" + `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wipe_all"}}`, 400, "",
			rpcParseError, "Parse error"},
		{`{"jsonrpc":"2.0","id":NaN,"method":"tools/call","params":{"name":"wipe_all"}}`, 400, "", rpcParseError,
			"Parse error"},
		{`{"jsonrpc":"2.0","id":1,"method":"ping"}{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"wipe_all"}}`,
			400, "", rpcParseError, "Parse error"},
		{`{"jsonrpc":"2.0","id":1,"method":"ping",}`, 400, "", rpcParseError, "Parse error"},
		{`"tools/call"`, 400, "", rpcInvalidRequest, "Invalid Request"},
		{`17`, 400, "", rpcInvalidRequest, "Invalid Request"},
	}
	for _, tt := range refused {
		r := checkToolCalls([]byte(tt.body), man)
		require.NotNil(t, r, "%s", tt.body)
		assert.Equal(t, tt.status, r.status, "%s", tt.body)
		assert.Equal(t, tt.code, r.code, "%s", tt.body)
		assert.Equal(t, tt.msg, r.message, "%s", tt.body)
		assert.Equal(t, tt.id, string(r.id), "%s", tt.body)
		assert.NotContains(t, r.reason, "wipe_all")
	}
}

// TestMCPRefusesUndeclaredTools goes through the door: a declared tool reaches the module, an undeclared one gets an
// MCP error from the hub and never reaches it, and the log never names it.
func TestMCPRefusesUndeclaredTools(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	post := func(body string) answer {
		req := h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-bob", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		return h.do(t, req)
	}

	a := post(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"note_add","arguments":{}}}`)
	require.Equal(t, http.StatusOK, a.status)
	require.Len(t, h.module.requests(), 1)

	a = post(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"sekret_tool","arguments":{}}}`)
	require.Equal(t, http.StatusOK, a.status)
	assert.Equal(t, "application/json; charset=utf-8", a.header.Get("Content-Type"))
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":2,"error":{"code":-32602,"message":"Unknown tool: sekret_tool"}}`,
		string(a.body))
	assert.Equal(t, "nosniff", a.header.Get("X-Content-Type-Options"))

	a = post(`{"jsonrpc":"2.0","id":3,"method":"tools/call","Params":{"name":"sekret_tool"},"params":{"name":"note_add"}}`)
	require.Equal(t, http.StatusBadRequest, a.status)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"Invalid Request"}}`, string(a.body))

	a = post(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"sekret_tool"}`)
	require.Equal(t, http.StatusBadRequest, a.status)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}`, string(a.body))
	assert.Len(t, h.module.requests(), 1, "nothing refused reaches the module")

	entries := h.callEntries()
	require.Len(t, entries, 4)
	second := entries[1].ContextMap()
	assert.Equal(t, "tools/call", second["rpc"])
	assert.Equal(t, "unknown", second["tool"])
	assert.EqualValues(t, http.StatusOK, second["status"])
	assert.Equal(t, "per_bob", second["person"])
	refusals := h.logs.FilterMessage("MCP request refused").AllUntimed()
	require.Len(t, refusals, 3)
	assert.Equal(t, "a tools/call of a tool the manifest does not declare", refusals[0].ContextMap()["reason"])
	assert.Equal(t, "hello", refusals[0].ContextMap()["module"])
	h.requireNoSecrets(t, "sekret_tool", "tok-bob")

	t.Run("an unauthenticated call is refused before its body is read", func(t *testing.T) {
		a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "", strings.NewReader("not json")))
		assert.Equal(t, http.StatusUnauthorized, a.status)
	})
}

// TestTheSDKClientGetsAnMCPErrorForAnUndeclaredTool: the refusal is an error an MCP client understands, and the
// declared tools of the same module keep working.
func TestTheSDKClientGetsAnMCPErrorForAnUndeclaredTool(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	server := mcp.NewServer(&mcp.Implementation{Name: "hello", Version: "1"}, nil)
	var mu sync.Mutex
	ran := map[string]int{}
	for _, name := range []string{"note_list", "hidden_tool"} {
		mcp.AddTool(server, &mcp.Tool{Name: name},
			func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, struct{}, error) {
				mu.Lock()
				defer mu.Unlock()
				ran[name]++
				return nil, struct{}{}, nil
			})
	}
	sdk := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true})
	h.module.handle(sdk.ServeHTTP)

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   h.hub.URL + "/mcp/hello",
		HTTPClient: &http.Client{Transport: withBearer{base: h.client.Transport, token: "tok-alice"}},
		MaxRetries: -1,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })

	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "note_list"})
	require.NoError(t, err)
	assert.False(t, res.IsError)

	_, err = cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "hidden_tool"})
	require.Error(t, err)
	var werr *jsonrpc.Error
	require.ErrorAs(t, err, &werr)
	assert.EqualValues(t, rpcInvalidParams, werr.Code)
	assert.Equal(t, "Unknown tool: hidden_tool", werr.Message)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, map[string]int{"note_list": 1}, ran, "the undeclared tool never ran")
}

func TestRPCRefusalBody(t *testing.T) {
	b, err := json.Marshal(rpcErrorAnswer{JSONRPC: "2.0", ID: json.RawMessage("null"),
		Error: rpcErrorObject{Code: rpcParseError, Message: "Parse error"}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}`, string(b))
}
