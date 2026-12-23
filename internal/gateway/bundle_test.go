package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// wantBundleTools are Alice's bundle tools, as the SDK lists them (by name); photos' album_hidden (never listed) and
// album_extra (not declared) are left out.
var wantBundleTools = []string{
	"notes_all_types", "notes_fail", "notes_list", "notes_note_add", "notes_wait",
	"photos_album_ask", "photos_album_crash", "photos_album_error", "photos_album_list", "photos_album_show",
	"photos_album_slow", "photos_news",
}

func toolNames(tools []*mcp.Tool) []string {
	var out []string
	for _, t := range tools {
		out = append(out, t.Name)
	}
	return out
}

// TestBundleCurrentEra: the MCP Go SDK's client speaks 2026-07-28 (server/discover) to /mcp/all: the hub's server
// info, tools only without listChanged, the merged instructions, the bundle tools, and calls that reach each module
// under the tool's own name with a fresh identity of the person and the bundle token's assistant.
func TestBundleCurrentEra(t *testing.T) {
	b := newBundleHarness(t, Options{})
	cs := b.bundleClient(t, "tok-all-alice")
	init := cs.InitializeResult()
	require.NotNil(t, init)
	assert.Equal(t, "2026-07-28", init.ProtocolVersion)
	assert.Equal(t, &mcp.Implementation{Name: "family-hub", Title: "Family Hub", Version: "9.9.9"}, init.ServerInfo)
	require.NotNil(t, init.Capabilities.Tools)
	assert.False(t, init.Capabilities.Tools.ListChanged, "no listChanged: no subscriptions/listen stream")
	assert.Nil(t, init.Capabilities.Prompts)
	assert.Nil(t, init.Capabilities.Resources)
	assert.Contains(t, init.Instructions, "- Notes: The family notebook.\n- Photos: The family album.\n")
	assert.Contains(t, init.Instructions, "\n\n## Photos\n\n> Call photos_album_list first, then photos_album_show.")

	list, err := cs.ListTools(t.Context(), nil)
	require.NoError(t, err)
	assert.Equal(t, wantBundleTools, toolNames(list.Tools))

	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "notes_list",
		Arguments: map[string]any{"folder": "work"}})
	require.NoError(t, err)
	require.False(t, res.IsError, "%+v", res.Content)
	assert.Equal(t, "notes in work", res.Content[0].(*mcp.TextContent).Text)
	assert.Equal(t, map[string]any{"count": float64(2)}, res.StructuredContent)

	res, err = cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "photos_album_list",
		Arguments: map[string]any{"year": 2026}})
	require.NoError(t, err)
	require.False(t, res.IsError, "%+v", res.Content)
	assert.Equal(t, "albums of per_alice", res.Content[0].(*mcp.TextContent).Text)

	for m, tool := range map[*fakeModule]string{b.notes: "notes_list", b.photos: "album_list"} {
		calls := toolCalls(m)
		require.Len(t, calls, 1)
		got := calls[0]
		requireVerified(t, got)
		assert.Equal(t, "per_alice", got.claims.Subject)
		assert.Equal(t, "acc_a", got.claims.Account)
		assert.Equal(t, string(core.AssistantClaude), got.claims.Client, "clt is the bundle token's assistant")
		assert.Equal(t, contract.ScopeMCP, got.claims.Scope)
		assert.Equal(t, "2026-07-28", got.header.Get("Mcp-Protocol-Version"))
		assert.Equal(t, "tools/call", got.header.Get("Mcp-Method"))
		assert.Equal(t, tool, got.header.Get("Mcp-Name"), "the module's own name")
		var body struct {
			Params struct {
				Name string         `json:"name"`
				Meta map[string]any `json:"_meta"`
			} `json:"params"`
		}
		require.NoError(t, json.Unmarshal(got.body, &body))
		assert.Equal(t, tool, body.Params.Name)
		assert.Equal(t, "2026-07-28", body.Params.Meta["io.modelcontextprotocol/protocolVersion"])
	}
	assert.Equal(t, "2026", toolCalls(b.photos)[0].header.Get("Mcp-Param-Year"), "x-mcp-header passes")

	jtis := map[string]bool{}
	for _, m := range []*fakeModule{b.notes, b.photos} {
		for _, r := range m.requests() {
			requireVerified(t, r)
			assert.Equal(t, m.own.module, r.claims.Audience)
			assert.False(t, jtis[r.claims.ID], "every request has its own jti")
			jtis[r.claims.ID] = true
		}
	}

	lines := b.moduleCalls()
	var calls []map[string]any
	for _, l := range lines {
		if l.ContextMap()["rpc"] == "tools/call" {
			calls = append(calls, l.ContextMap())
		}
	}
	require.Len(t, calls, 2)
	assert.Equal(t, "bundle", calls[0]["door"])
	assert.Equal(t, "notes", calls[0]["module"])
	assert.Equal(t, "notes_list", calls[0]["tool"])
	assert.Equal(t, "notes_list", calls[0]["bundle_name"])
	assert.Equal(t, "photos", calls[1]["module"])
	assert.Equal(t, "album_list", calls[1]["tool"])
	assert.Equal(t, "photos_album_list", calls[1]["bundle_name"])
	assert.Equal(t, "per_alice", calls[1]["person"])
	assert.Equal(t, "acc_a", calls[1]["account"])
	assert.Equal(t, "claude", calls[1]["client"])
	assert.EqualValues(t, http.StatusOK, calls[1]["status"])
	b.requireNoSecrets(t, "tok-all-alice", "per_alice\"", "notes in work")
}

// TestBundleLegacyEra: a client of the handshake era, by raw HTTP: initialize, tools/list and tools/call, each a POST
// of its own with no session.
func TestBundleLegacyEra(t *testing.T) {
	b := newBundleHarness(t, Options{})
	a := b.rpc(t, "tok-all-bob", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{`+
		`"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"old","version":"1"}}}`)
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	assert.Empty(t, a.header.Get("Mcp-Session-Id"), "stateless: no session")
	assert.Equal(t, "no-cache, no-store", a.header.Get("Cache-Control"))
	assert.Equal(t, "nosniff", a.header.Get("X-Content-Type-Options"))
	res := a.message(t)["result"].(map[string]any)
	assert.Equal(t, "2025-06-18", res["protocolVersion"])
	assert.Equal(t, map[string]any{"tools": map[string]any{}}, res["capabilities"])
	assert.Equal(t, map[string]any{"name": "family-hub", "title": "Family Hub", "version": "9.9.9"}, res["serverInfo"])
	assert.NotEmpty(t, res["instructions"])

	a = b.rpc(t, "tok-all-bob", "2025-06-18", `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	assert.Equal(t, http.StatusAccepted, a.status)

	a = b.rpc(t, "tok-all-bob", "2025-06-18", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	var listed []string
	for _, x := range a.message(t)["result"].(map[string]any)["tools"].([]any) {
		listed = append(listed, x.(map[string]any)["name"].(string))
	}
	assert.Equal(t, wantBundleTools, listed)

	a = b.rpc(t, "tok-all-bob", "2025-06-18", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{`+
		`"name":"notes_note_add","arguments":{"text":"milk"}}}`)
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	result := a.message(t)["result"].(map[string]any)
	assert.Equal(t, "added milk", result["content"].([]any)[0].(map[string]any)["text"])
	got := toolCalls(b.notes)
	require.Len(t, got, 1)
	assert.Equal(t, "per_bob", got[0].claims.Subject)
	assert.Equal(t, string(core.AssistantChatGPT), got[0].claims.Client)
	assert.Empty(t, got[0].header.Get("Mcp-Name"), "the client of this era sent none, and none is made up")
	assert.Equal(t, "2025-06-18", got[0].header.Get("Mcp-Protocol-Version"), "the client's own version")
	sent := got[0].body
	id := hubCallID(t, sent)
	assert.Equal(t, `{"jsonrpc":"2.0","id":"`+id+`","method":"tools/call","params":{"name":"note_add",`+
		`"arguments":{"text":"milk"}}}`, string(sent), "only the id and the name are rewritten")

	entries := b.callEntries()
	var outer []string
	for _, e := range entries {
		if m := e.ContextMap(); m["module"] == contract.BundleID {
			outer = append(outer, m["rpc"].(string)+":"+m["tool"].(string))
			assert.Equal(t, "bundle", m["door"])
		}
	}
	assert.Equal(t, []string{"initialize:", "notifications/initialized:", "tools/list:", "tools/call:notes_note_add"},
		outer)
}

// TestBundleCacheHints: server/discover and tools/list say their answers are the person's own, for a minute.
func TestBundleCacheHints(t *testing.T) {
	b := newBundleHarness(t, Options{})
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	for _, method := range []string{"server/discover", "tools/list"} {
		req := b.request(t, http.MethodPost, "/mcp/all", "Bearer tok-all-alice",
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":{`+meta+`}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", method)
		a := b.do(t, req)
		require.Equal(t, http.StatusOK, a.status, "%s", a.body)
		res := a.message(t)["result"].(map[string]any)
		assert.Equal(t, "private", res["cacheScope"], method)
		assert.EqualValues(t, 60000, res["ttlMs"], method)
	}
}

// TestBundleEveryContentTypePasses: text, image, audio, a resource link, an embedded blob, structuredContent and _meta
// come back as the module sent them, the module's own _meta included: the answer is the module's.
func TestBundleEveryContentTypePasses(t *testing.T) {
	b := newBundleHarness(t, Options{})
	cs := b.bundleClient(t, "tok-all-alice")
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "notes_all_types"})
	require.NoError(t, err)
	want, err := json.Marshal(allTypesResult())
	require.NoError(t, err)
	got, err := json.Marshal(res)
	require.NoError(t, err)
	var w, g map[string]any
	require.NoError(t, json.Unmarshal(want, &w))
	require.NoError(t, json.Unmarshal(got, &g))
	assert.Equal(t, "complete", g["resultType"], "the era's own member")
	delete(g, "resultType")
	meta, _ := g["_meta"].(map[string]any)
	assert.Equal(t, map[string]any{"name": "notes", "version": "1.0.0"}, meta["io.modelcontextprotocol/serverInfo"],
		"the module's, as its own door passes it")
	delete(meta, "io.modelcontextprotocol/serverInfo")
	if !assert.Equal(t, w, g, "and nothing else changed") {
		t.Logf("want %.300s\ngot  %.300s", want, got)
	}
}

// TestBundleModuleFailures: what a module answers, an error included, reaches the assistant as the module sent it;
// only a module that does not answer at all (down, too slow to start its answer) is the bundle's tool error.
func TestBundleModuleFailures(t *testing.T) {
	b := newBundleHarness(t, Options{HeaderTimeout: 300 * time.Millisecond})
	cs := b.bundleClient(t, "tok-all-alice")
	call := func(name string) (*mcp.CallToolResult, error) {
		return cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name})
	}
	text := func(res *mcp.CallToolResult) string {
		require.True(t, res.IsError)
		return res.Content[0].(*mcp.TextContent).Text
	}

	_, err := call("photos_album_error")
	var werr *jsonrpc.Error
	require.ErrorAs(t, err, &werr, "a module's JSON-RPC error stays one")
	assert.Equal(t, int64(-32001), werr.Code)
	assert.Equal(t, "the album is locked", werr.Message)

	_, err = call("notes_fail")
	require.ErrorAs(t, err, &werr, "from an event stream too")
	assert.Equal(t, int64(-32042), werr.Code)

	a := b.rpc(t, "tok-all-alice", "2025-06-18",
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"photos_album_ask"}}`)
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	assert.Equal(t, map[string]any{"jsonrpc": "2.0", "id": float64(8), "result": map[string]any{
		"resultType": "input_required", "inputRequests": map[string]any{}}}, a.message(t),
		"a result that asks for more input passes, for the client to answer with a retry")

	a = b.rpc(t, "tok-all-alice", "2025-06-18",
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"photos_album_crash"}}`)
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	assert.Equal(t, map[string]any{"jsonrpc": "2.0", "id": float64(9), "result": map[string]any{"isError": true,
		"content": []any{map[string]any{"type": "text", "text": "Photos did not answer this call properly. It may " +
			"still have done it: check before you try again."}}}}, a.message(t),
		"the module's 500 without a JSON-RPC error is the hub's tool error: a 5xx would break a client's whole "+
			"connection")

	res, err := call("photos_album_slow")
	require.NoError(t, err)
	assert.Equal(t, "Photos did not answer this call properly. It may still have done it: check before you try "+
		"again.", text(res), "no answer within the door's time: the call reached the module, which may have done it")

	b.notes.srv.Close()
	res, err = call("notes_list")
	require.NoError(t, err)
	assert.Equal(t, "Notes cannot be reached right now; try again in a minute.", text(res), "a module that is down")

	statuses := map[string]any{}
	for _, l := range b.moduleCalls() {
		if m := l.ContextMap(); m["rpc"] == "tools/call" {
			statuses[m["tool"].(string)] = m["status"]
		}
	}
	assert.EqualValues(t, map[string]any{"album_error": int64(200), "notes_fail": int64(200), "album_ask": int64(200),
		"album_crash": int64(500), "album_slow": int64(http.StatusGatewayTimeout), "notes_list": int64(502)}, statuses)
}

// TestBundleLeavesOutAModuleThatCannotList: a module whose tools/list fails is left out of the request, and asked
// again only after the failure's time in the cache.
func TestBundleLeavesOutAModuleThatCannotList(t *testing.T) {
	b := newBundleHarness(t, Options{})
	var mu sync.Mutex
	asked := 0
	b.onPhotos = func(w http.ResponseWriter, method, _ string, _ map[string]any) bool {
		if method != "tools/list" {
			return false
		}
		mu.Lock()
		asked++
		mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	}
	cs := b.bundleClient(t, "tok-all-alice")
	assert.NotContains(t, cs.InitializeResult().Instructions, "Photos")
	for range 2 {
		list, err := cs.ListTools(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, wantBundleTools[:5], toolNames(list.Tools))
		cs = b.bundleClient(t, "tok-all-alice") // a client of its own: the first one keeps the list for a minute
	}
	mu.Lock()
	assert.Equal(t, 1, asked, "the failure is kept")
	mu.Unlock()
	assert.NotEmpty(t, b.logs.FilterMessage("bundle: a module is left out: its tools cannot be listed").All())
}

// TestBundleUnknownTools: a tool of a module that left the person's bundle, was switched off, or that the person was
// left out of is an unknown tool, also for a client that still has it in its list.
func TestBundleUnknownTools(t *testing.T) {
	b := newBundleHarness(t, Options{})
	cs := b.bundleClient(t, "tok-all-alice")
	_, err := cs.ListTools(t.Context(), nil)
	require.NoError(t, err)
	unknown := func(name string) {
		t.Helper()
		_, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name})
		var werr *jsonrpc.Error
		require.ErrorAs(t, err, &werr)
		assert.Equal(t, int64(-32602), werr.Code)
		assert.Contains(t, werr.Message, "unknown tool")
	}
	b.sel.set("per_alice", "notes")
	unknown("photos_album_list")
	unknown("album_list") // the module's own name is no bundle name
	unknown("photos_album_extra")

	b.sel.set("per_alice", "notes", "photos")
	b.registry.selectPeople("photos", "per_bob") // Alice is the owner: she keeps it
	_, err = cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "photos_album_list"})
	require.NoError(t, err)
	b.registry.disable("acc_a", "photos")
	unknown("photos_album_list")

	bob := b.bundleClient(t, "tok-all-bob")
	b.registry.enable("acc_a", "photos")
	b.registry.selectPeople("photos")
	_, err = bob.CallTool(t.Context(), &mcp.CallToolParams{Name: "photos_album_list"})
	var werr *jsonrpc.Error
	require.ErrorAs(t, err, &werr, "Bob is left out of photos")
	assert.Empty(t, toolCalls(b.photos)[1:], "only Alice's call reached photos")

	carol := b.bundleClient(t, "tok-all-carol")
	b.registry.disable("acc_b", "photos")
	_, err = carol.CallTool(t.Context(), &mcp.CallToolParams{Name: "photos_album_list"})
	require.ErrorAs(t, err, &werr, "photos is off for Carol's family")
}

// TestBundleTokens: the bundle's token opens /mcp/all only, a module's token opens its module only (both a 401 of a
// token for another resource, as between two modules), and a native app's token is 403.
func TestBundleTokens(t *testing.T) {
	b := newBundleHarness(t, Options{})
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	a := b.rpc(t, "tok-alice", "2025-06-18", body)
	assert.Equal(t, http.StatusUnauthorized, a.status, "a module token on /mcp/all")
	assert.Contains(t, a.header.Get("WWW-Authenticate"), `resource_metadata="`+hubURL+
		`/.well-known/oauth-protected-resource/mcp/all"`)

	req := b.request(t, http.MethodPost, "/mcp/notes", "Bearer tok-all-alice", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	a = b.do(t, req)
	assert.Equal(t, http.StatusUnauthorized, a.status, "the bundle's token on a module door")
	assert.Empty(t, b.notes.requests())

	a = b.rpc(t, "tok-all-app", "2025-06-18", body)
	assert.Equal(t, http.StatusForbidden, a.status)
	assert.Equal(t, codeForbidden, a.errorCode(t))

	b.people.set(func(m map[core.PersonID]core.Person) {
		p := m["per_bob"]
		disabled := time.Now().Add(-time.Hour)
		p.DisabledAt = &disabled
		m["per_bob"] = p
	})
	assert.Equal(t, http.StatusUnauthorized, b.rpc(t, "tok-all-bob", "2025-06-18", body).status, "a person who left")

	for _, path := range []string{"/mcp/all/x", "/mcp/all/"} {
		req := b.request(t, http.MethodPost, path, "Bearer tok-all-alice", strings.NewReader(body))
		assert.Equal(t, http.StatusNotFound, b.do(t, req).status, path)
	}
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		req := b.request(t, m, "/mcp/all", "Bearer tok-all-alice", nil)
		assert.Equal(t, http.StatusMethodNotAllowed, b.do(t, req).status, "stateless: %s has nothing to serve", m)
	}
	assert.Empty(t, toolCalls(b.notes))
}

func TestBundleOffWithoutASelector(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	h.tokens.set(func(f *fakeTokens) { f.lenient = true })
	req := h.request(t, http.MethodPost, "/mcp/all", "Bearer tok-alice", strings.NewReader(`{}`))
	a := h.do(t, req)
	assert.Equal(t, http.StatusNotFound, a.status)
	assert.Equal(t, codeNotFound, a.errorCode(t))
}

// TestBundleInFlight: a bundle request holds a place in "all" for the account, and each tool call one in its
// module, among the places of the module's own door.
func TestBundleInFlight(t *testing.T) {
	b := newBundleHarness(t, Options{})
	var releases []func()
	defer func() {
		for _, r := range releases {
			r()
		}
	}()
	for range 16 {
		r, ok := b.gw.guard.TryAdmit(core.AccessInfo{AccountID: "acc_a"}, "notes")
		require.True(t, ok)
		releases = append(releases, r)
	}
	cs := b.bundleClient(t, "tok-all-alice")
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "notes_list"})
	require.NoError(t, err)
	require.True(t, res.IsError)
	assert.Equal(t, "Too many calls to Notes at once; try again shortly.", res.Content[0].(*mcp.TextContent).Text)
	assert.Empty(t, toolCalls(b.notes))
	res, err = cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "photos_news"})
	require.NoError(t, err)
	assert.False(t, res.IsError, "another module has its own places")

	for range 16 {
		r, ok := b.gw.guard.TryAdmit(core.AccessInfo{AccountID: "acc_a"}, contract.BundleID)
		require.True(t, ok)
		releases = append(releases, r)
	}
	a := b.rpc(t, "tok-all-alice", "2025-06-18", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	assert.Equal(t, http.StatusTooManyRequests, a.status, "the bundle's own places")
	assert.Equal(t, http.StatusOK, b.rpc(t, "tok-all-carol", "2025-06-18",
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`).status, "another account has its own")
}

// TestBundleLongCallStaysAlive: a call that takes long (a module's long poll) streams as at the module's own door:
// the module's event stream goes out at once and is pinged at the interval while it is silent, until the result.
func TestBundleLongCallStaysAlive(t *testing.T) {
	b := newBundleHarness(t, Options{PingInterval: 20 * time.Millisecond})
	b.notes.handle(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"notes_wait"`) {
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			b.notesSDK(t)(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-b.release:
		case <-r.Context().Done():
			return
		}
		writeWithID(w, []byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":7,\"result\":{\"content\":"+
			"[{\"type\":\"text\",\"text\":\"waited\"}]}}\n\n"), json.RawMessage(strconv.Quote(hubCallID(t, body))))
	})
	req := b.request(t, http.MethodPost, "/mcp/all", "Bearer tok-all-alice",
		strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"notes_wait"}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
	resp, err := b.client.Do(req)
	require.NoError(t, err, "the status comes at once, long before the result")
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
	assert.Equal(t, "no-cache, no-store", resp.Header.Get("Cache-Control"))
	assert.Equal(t, "no", resp.Header.Get("X-Accel-Buffering"))
	r := bufio.NewReader(resp.Body)
	for range 3 {
		assert.Equal(t, ": ping\n", readEvent(t, r))
	}
	close(b.release)
	var last string
	for {
		ev := readEvent(t, r)
		if ev != ": ping\n" {
			last = ev
			break
		}
	}
	assert.Contains(t, last, `"text":"waited"`)
	_, err = io.ReadAll(r)
	require.NoError(t, err)
}

// TestBundleClientGoneCancelsTheModule: a client that goes away ends the module's request, before any answer and
// while the hub's own event stream to it is open and the module has not answered yet.
func TestBundleClientGoneCancelsTheModule(t *testing.T) {
	for _, streamAfter := range []time.Duration{0, 20 * time.Millisecond} {
		b := newBundleHarness(t, Options{BundleStreamAfter: streamAfter})
		ended := make(chan struct{})
		started := make(chan struct{})
		b.photos.handle(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), `"album_slow"`) {
				close(started)
				<-r.Context().Done()
				close(ended)
				return
			}
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			b.photosJSON(w, r)
		})
		ctx, cancel := context.WithCancel(t.Context())
		req := b.request(t, http.MethodPost, "/mcp/all", "Bearer tok-all-alice",
			strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"photos_album_slow"}}`))
		req = req.WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
		opened := make(chan struct{})
		go func() {
			wait(t, started, "the module call")
			if streamAfter > 0 {
				wait(t, opened, "the hub's event stream")
			}
			cancel()
		}()
		resp, err := b.client.Do(req)
		if err == nil { // the hub's own event stream is open; the client leaves while it reads it
			assert.Positive(t, streamAfter, "no stream before BundleStreamAfter")
			close(opened)
			_, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
		require.Error(t, err)
		wait(t, ended, "the module's request to end")
	}
}

// TestBundleRecheckCutsACall: a call that runs while the person loses the module is cut at the next re-check.
func TestBundleRecheckCutsACall(t *testing.T) {
	b := newBundleHarness(t, Options{AccessRecheck: 20 * time.Millisecond, PingInterval: time.Hour})
	started := make(chan struct{})
	b.notes.handle(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"notes_wait"`) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.(http.Flusher).Flush() // an answer has begun: the door's re-check watches it
			close(started)
			<-r.Context().Done()
			return
		}
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		b.notesSDK(t)(w, r)
	})
	done := make(chan answer, 1)
	go func() {
		done <- b.rpc(t, "tok-all-bob", "2025-06-18",
			`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"notes_wait"}}`)
	}()
	wait(t, started, "the module call")
	b.registry.selectPeople("notes") // Bob is left out
	a := wait(t, done, "the cut answer")
	assert.NotContains(t, string(a.body), "waited")
	require.Eventually(t, func() bool {
		for _, e := range b.callEntries() {
			if m := e.ContextMap(); m["module"] == contract.BundleID && m["stream_cut"] == endedModule {
				return true
			}
		}
		return false
	}, failsafe, 10*time.Millisecond)
}

// TestBundleSubscriptionsListen: with nothing to subscribe to, a subscriptions/listen is acknowledged with nothing
// and closed at once, so it holds no in-flight place.
func TestBundleSubscriptionsListen(t *testing.T) {
	b := newBundleHarness(t, Options{})
	req := b.request(t, http.MethodPost, "/mcp/all", "Bearer tok-all-alice", strings.NewReader(
		`{"jsonrpc":"2.0","id":5,"method":"subscriptions/listen","params":{"notifications":{"toolsListChanged":true},`+
			`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "subscriptions/listen")
	a := b.do(t, req) // returns: the stream is closed
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	body := string(a.body)
	assert.Contains(t, body, `"method":"notifications/subscriptions/acknowledged"`)
	assert.Contains(t, body, `"notifications":{}`, "nothing was agreed")
	assert.Contains(t, body, `"id":5,"result"`)
	r, ok := b.gw.guard.TryAdmit(core.AccessInfo{AccountID: "acc_a"}, contract.BundleID)
	require.True(t, ok)
	r()
}

// TestBundlePromptsAndResources: none (-32601).
func TestBundlePromptsAndResources(t *testing.T) {
	b := newBundleHarness(t, Options{})
	for _, m := range []string{"prompts/list", "resources/list"} {
		a := b.rpc(t, "tok-all-alice", "2025-06-18", `{"jsonrpc":"2.0","id":1,"method":"`+m+`"}`)
		require.Equal(t, http.StatusOK, a.status, "%s", a.body)
		e, ok := a.message(t)["error"].(map[string]any)
		require.True(t, ok, "%s: %s", m, a.body)
		assert.EqualValues(t, -32601, e["code"], m)
	}
}

// TestBundleDefinitionsArePerPerson: each person's definitions are fetched with their own identity and kept for
// them alone, so what a module tailored to one person never reaches another, in another family or the same one.
func TestBundleDefinitionsArePerPerson(t *testing.T) {
	b := newBundleHarness(t, Options{})
	describe := func(token string) string {
		t.Helper()
		list, err := b.bundleClient(t, token).ListTools(t.Context(), nil)
		require.NoError(t, err)
		for _, tool := range list.Tools {
			if tool.Name == "photos_album_list" {
				return tool.Description
			}
		}
		require.FailNow(t, "no photos_album_list")
		return ""
	}
	assert.Equal(t, "[Photos] Lists the albums for per_alice; then photos_album_show.", describe("tok-all-alice"))
	assert.Equal(t, "[Photos] Lists the albums for per_carol; then photos_album_show.", describe("tok-all-carol"))
	assert.Equal(t, "[Photos] Lists the albums for per_bob; then photos_album_show.", describe("tok-all-bob"))
	assert.Equal(t, "[Photos] Lists the albums for per_alice; then photos_album_show.", describe("tok-all-alice"))

	var lists []string
	for _, r := range b.photos.requests() {
		if strings.Contains(string(r.body), `"tools/list"`) && !strings.Contains(string(r.body), "page2") {
			lists = append(lists, r.claims.Subject)
		}
	}
	assert.Equal(t, []string{"per_alice", "per_carol", "per_bob"}, lists, "one fetch per person, with their identity")
}

// TestBundleNewVersionReplacesTheDefinitions: a new version of a module is fetched again.
func TestBundleNewVersionReplacesTheDefinitions(t *testing.T) {
	b := newBundleHarness(t, Options{})
	cs := b.bundleClient(t, "tok-all-alice")
	_, err := cs.ListTools(t.Context(), nil)
	require.NoError(t, err)
	n := b.gw.defs.len()
	m, man, err := b.registry.Get(t.Context(), "photos")
	require.NoError(t, err)
	m.Version, m.Commit = "2.1.0", "c3"
	b.registry.put(m, man)
	a := b.rpc(t, "tok-all-alice", "2025-06-18", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	require.Equal(t, http.StatusOK, a.status)
	assert.Equal(t, n, b.gw.defs.len(), "the new version replaced the old")
	discovers := 0
	for _, r := range b.photos.requests() {
		if strings.Contains(string(r.body), `"server/discover"`) {
			discovers++
		}
	}
	assert.Equal(t, 2, discovers)
}

// TestBundleSpeaksTheLegacyEraToALegacyModule: a module that does not answer server/discover is asked for its
// definitions with a legacy initialize, in that era (no Mcp-Method, no _meta); a call to it is the client's own, in the
// client's era, as at the module's own door.
func TestBundleSpeaksTheLegacyEraToALegacyModule(t *testing.T) {
	b := newBundleHarness(t, Options{})
	b.onPhotos = func(w http.ResponseWriter, method, _ string, _ map[string]any) bool {
		if method == "server/discover" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`)
			return true
		}
		return false
	}
	cs := b.bundleClient(t, "tok-all-alice")
	assert.Contains(t, cs.InitializeResult().Instructions, "## Photos")
	for _, r := range b.photos.requests() {
		if strings.Contains(string(r.body), `"tools/list"`) {
			assert.Equal(t, "2025-06-18", r.header.Get("Mcp-Protocol-Version"))
			assert.Empty(t, r.header.Get("Mcp-Method"))
			assert.NotContains(t, string(r.body), "_meta")
		}
	}
	_, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "photos_news"})
	require.NoError(t, err)
	got := toolCalls(b.photos)
	require.Len(t, got, 1)
	assert.Equal(t, "2026-07-28", got[0].header.Get("Mcp-Protocol-Version"), "the client's version")
}

func TestBundleSelectorFailure(t *testing.T) {
	b := newBundleHarness(t, Options{})
	b.sel.mu.Lock()
	b.sel.err = errors.New("store down")
	b.sel.mu.Unlock()
	a := b.rpc(t, "tok-all-alice", "2025-06-18", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	assert.Equal(t, http.StatusInternalServerError, a.status)
	assert.Equal(t, 1, b.logs.FilterMessage("gateway: list the bundle").Len())
}

// TestBundleWarnsOncePerModule (SR2 I-d, SR3 I9): a module that cannot be listed is met by every request of every
// person whose bundle has it; the hub logs that once for the module, not once per request, person or refresh.
func TestBundleWarnsOncePerModule(t *testing.T) {
	b := newBundleHarness(t, Options{})
	b.onPhotos = func(w http.ResponseWriter, method, _ string, _ map[string]any) bool {
		if method != "tools/list" {
			return false
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	}
	for range 3 {
		for _, token := range []string{"tok-all-alice", "tok-all-bob", "tok-all-carol"} {
			a := b.rpc(t, token, "2025-06-18", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
			require.Equal(t, http.StatusOK, a.status, "%s", a.body)
		}
	}
	lines := b.logs.FilterMessage("bundle: a module is left out: its tools cannot be listed").All()
	require.Len(t, lines, 1)
	assert.Equal(t, "photos", lines[0].ContextMap()["module"])
}
