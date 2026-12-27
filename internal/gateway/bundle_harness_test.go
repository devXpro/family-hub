package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The bundle's test world: Alice (owner) and Bob of acc_a, Carol of acc_b, and two modules behind fakeModule's
// identity checks:
//   - notes, a module of the MCP Go SDK (stateless, answers in an event stream), deployed first;
//   - photos, a module that answers JSON as fastmcp does (stateless_http, json_response), whose tools/list comes in
//     two pages, names the person it lists for in a description, and whose instructions and texts name its tools by
//     their own names, two of which the bundle renames.

// fakeSelector is modules.BundleSelector over a map.
type fakeSelector struct {
	mu  sync.Mutex
	per map[core.PersonID][]core.ModuleID
	err error
}

func (f *fakeSelector) Effective(_ context.Context, p core.Person) ([]core.ModuleID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.per[p.ID]), f.err
}

func (f *fakeSelector) set(p core.PersonID, ids ...core.ModuleID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.per[p] = ids
}

func notesManifest() contract.Manifest {
	return contract.Manifest{
		Contract: contract.Version, ID: "notes", Name: "Notes", Description: "The family notebook.", Version: "1.0.0",
		HTTP: contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{
			{Name: "notes_list", Title: "List the notes", Access: contract.AccessRead},
			{Name: "note_add", Title: "Add a note", Description: "Adds a note.", Access: contract.AccessWrite},
			{Name: "notes_wait", Title: "Wait", Access: contract.AccessRead},
			{Name: "notes_all_types", Title: "Everything", Access: contract.AccessRead},
			{Name: "notes_fail", Title: "Fail", Access: contract.AccessRead},
		},
	}
}

func photosManifest() contract.Manifest {
	return contract.Manifest{
		Contract: contract.Version, ID: "photos", Name: "Photos", Description: "The family album.", Version: "2.0.0",
		HTTP: contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/rpc"},
		Tools: []contract.Tool{
			{Name: "album_list", Title: "Albums", Access: contract.AccessRead},
			{Name: "album_show", Title: "Show an album", Access: contract.AccessRead},
			{Name: "photos_news", Title: "News", Access: contract.AccessRead},
			{Name: "album_hidden", Title: "Declared, never listed", Access: contract.AccessRead},
			{Name: "album_error", Title: "Error", Access: contract.AccessRead},
			{Name: "album_ask", Title: "Ask", Access: contract.AccessWrite},
			{Name: "album_crash", Title: "Crash", Access: contract.AccessRead},
			{Name: "album_slow", Title: "Slow", Access: contract.AccessRead},
		},
	}
}

// photosInstructions name two tools the bundle renames, and one it keeps.
const photosInstructions = "Call album_list first, then album_show. photos_news is the news. Not: xalbum_list, album_list_x."

// bundleHarness is the gateway with the bundle on, over the harness of the module doors.
type bundleHarness struct {
	*harness
	sel      *fakeSelector
	notes    *fakeModule
	photos   *fakeModule
	sdk      *mcp.Server
	release  chan struct{} // notes_wait returns when it is closed
	photosMu sync.Mutex
	onPhotos func(w http.ResponseWriter, method, tool string, claims map[string]any) bool // true: answered
	// onPhotosCall answers photos' tool calls, with the id the call came with (the hub's own); true: answered
	onPhotosCall func(w http.ResponseWriter, tool string, id json.RawMessage) bool
}

// writeWithID writes answer, a module's answer whose first "id":<n> is a placeholder, with id in its place, without
// a copy of answer (the memory scenarios measure the hub's heap, which the modules of the tests share).
func writeWithID(w io.Writer, answer []byte, id json.RawMessage) {
	at, end := idPlaceholder(answer)
	_, _ = w.Write(answer[:at])
	_, _ = w.Write(id)
	_, _ = w.Write(answer[end:])
}

// lenWithID is the length of answer as writeWithID writes it.
func lenWithID(answer []byte, id json.RawMessage) int {
	at, end := idPlaceholder(answer)
	return len(answer) - (end - at) + len(id)
}

// idPlaceholder is where the number of answer's first "id": is.
func idPlaceholder(answer []byte) (at, end int) {
	at = bytes.Index(answer, []byte(`"id":`)) + len(`"id":`)
	end = at
	for end < len(answer) && answer[end] >= '0' && answer[end] <= '9' {
		end++
	}
	return at, end
}

func newBundleHarness(t *testing.T, o Options) *bundleHarness {
	t.Helper()
	h := newHarness(t, Options{}, CallerOptions{})
	b := &bundleHarness{harness: h, sel: &fakeSelector{per: map[core.PersonID][]core.ModuleID{}},
		release: make(chan struct{})}
	jwks := filepath.Join(h.keysDir, identity.JWKSFile)
	b.notes = newFakeModule(t, jwks, "notes")
	b.photos = newFakeModule(t, jwks, "photos")
	b.notes.handle(b.notesSDK(t))
	b.photos.handle(b.photosJSON)

	early := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h.registry.put(core.Module{ID: "notes", Name: "Notes", State: core.ModuleRunning, Upstream: b.notes.srv.URL,
		Version: "1.0.0", Commit: "c1", DeployedAt: early}, notesManifest())
	h.registry.put(core.Module{ID: "photos", Name: "Photos", State: core.ModuleRunning, Upstream: b.photos.srv.URL,
		Version: "2.0.0", Commit: "c2", DeployedAt: early.Add(time.Hour)}, photosManifest())
	h.registry.enable("acc_a", "notes", "photos")
	h.registry.enable("acc_b", "notes", "photos")
	b.sel.set("per_alice", "notes", "photos")
	b.sel.set("per_bob", "notes", "photos")
	b.sel.set("per_carol", "photos")

	bundleToken := func(p core.PersonID, a core.AccountID, as core.Assistant) core.AccessInfo {
		return core.AccessInfo{GrantID: "grt_all_" + core.GrantID(p), PersonID: p, AccountID: a,
			ResourceID: contract.BundleID, ClientID: "cli_" + core.ClientID(as), Assistant: as, Scope: contract.ScopeMCP}
	}
	h.tokens.set(func(f *fakeTokens) {
		f.tokens["tok-all-alice"] = bundleToken("per_alice", "acc_a", core.AssistantClaude)
		f.tokens["tok-all-bob"] = bundleToken("per_bob", "acc_a", core.AssistantChatGPT)
		f.tokens["tok-all-carol"] = bundleToken("per_carol", "acc_b", core.AssistantClaude)
		f.tokens["tok-all-app"] = bundleToken("per_bob", "acc_a", "app:memoapp")
	})
	for _, tok := range []string{"tok-all-alice", "tok-all-bob", "tok-all-carol", "tok-all-app"} {
		h.grants.add(tok, h.tokens.tokens[tok].GrantID)
	}

	observed, logs := observer.New(zapcore.DebugLevel)
	h.logs = logs
	d := Deps{
		Site: core.Site{PublicURL: hubURL, ClientIP: core.ClientIPCloudflare}, Signer: h.keys, Tokens: h.tokens,
		Modules: h.registry, People: h.people, Grants: h.grants, Log: zap.New(observed), SessionKey: testSessionKey,
		Apps: testApps, Bundle: b.sel,
	}
	if o.Version == "" {
		o.Version = "9.9.9"
	}
	h.gw = New(d, o)
	t.Cleanup(h.gw.Close)
	engine := gin.New()
	h.gw.RegisterRoutes(engine)
	h.hub.Close()
	h.hub = httptest.NewServer(engine)
	t.Cleanup(h.hub.Close)
	t.Cleanup(func() {
		select {
		case <-b.release:
		default:
			close(b.release)
		}
	})
	return b
}

type noArgs struct{}

// notesSDK is the notes module: the MCP Go SDK, stateless, answering in event streams.
func (b *bundleHarness) notesSDK(t *testing.T) http.HandlerFunc {
	s := mcp.NewServer(&mcp.Implementation{Name: "notes", Version: "1.0.0"},
		&mcp.ServerOptions{Instructions: "Notes: call notes_list before note_add."})
	mcp.AddTool(s, &mcp.Tool{Name: "notes_list", Title: "Notes list", Description: "Lists the notes; see note_add.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}, Meta: mcp.Meta{"secret": "dropped"}},
		func(_ context.Context, _ *mcp.CallToolRequest, in struct {
			Folder string `json:"folder" jsonschema:"the folder; note_add puts notes in inbox"`
		}) (*mcp.CallToolResult, struct {
			Count int `json:"count"`
		}, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "notes in " + in.Folder}}},
				struct {
					Count int `json:"count"`
				}{Count: 2}, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "note_add", Description: "Adds a note; notes_list shows it."},
		func(_ context.Context, _ *mcp.CallToolRequest, in struct {
			Text string `json:"text" jsonschema:"the text"`
			Tag  string `json:"tag,omitempty"`
		}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "added " + in.Text}}}, nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "notes_wait", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, any, error) {
			select {
			case <-b.release:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(failsafe):
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "waited"}}}, nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "notes_all_types", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, noArgs) (*mcp.CallToolResult, any, error) {
			return allTypesResult(), nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "notes_fail", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, noArgs) (*mcp.CallToolResult, any, error) {
			return nil, nil, &jsonrpc.Error{Code: -32042, Message: "the notebook is locked"}
		})
	b.sdk = s
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true})
	_ = t
	return h.ServeHTTP
}

// allTypesResult is a result with every content type, a structured result and _meta.
func allTypesResult() *mcp.CallToolResult {
	blob := []byte(strings.Repeat("\x00\x01binary", 50))
	return &mcp.CallToolResult{
		Meta: mcp.Meta{"note": "kept"},
		Content: []mcp.Content{
			&mcp.TextContent{Text: "text"},
			&mcp.ImageContent{Data: []byte("png"), MIMEType: "image/png"},
			&mcp.AudioContent{Data: []byte("wav"), MIMEType: "audio/wav"},
			&mcp.ResourceLink{URI: "https://example.com/a", Name: "a"},
			&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "file:///a.pdf", MIMEType: "application/pdf",
				Blob: blob}},
		},
		StructuredContent: map[string]any{"ok": true},
	}
}

// photosJSON is the photos module: JSON answers, as fastmcp with json_response.
func (b *bundleHarness) photosJSON(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name   string `json:"name"`
			Cursor string `json:"cursor"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &msg)
	claims := identityClaims(r)
	b.photosMu.Lock()
	hook, call := b.onPhotos, b.onPhotosCall
	b.photosMu.Unlock()
	if hook != nil && hook(w, msg.Method, msg.Params.Name, claims) {
		return
	}
	if call != nil && msg.Method == "tools/call" && call(w, msg.Params.Name, msg.ID) {
		return
	}
	answer := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
	}
	ro := map[string]any{"readOnlyHint": true}
	switch msg.Method {
	case "server/discover", "initialize":
		answer(map[string]any{"supportedVersions": []string{"2026-07-28"}, "capabilities": map[string]any{
			"tools": map[string]any{"listChanged": true}}, "instructions": photosInstructions,
			"serverInfo": map[string]any{"name": "photos", "version": "2"}})
	case "tools/list":
		if msg.Params.Cursor == "" {
			answer(map[string]any{"nextCursor": "page2", "tools": []any{
				map[string]any{"name": "album_list", "title": "Album list", "annotations": ro,
					"description": "Lists the albums for " + claims["sub"].(string) + "; then album_show.",
					"inputSchema": json.RawMessage(`{"type":"object","properties":{"year":{"type":"integer",` +
						`"description":"of album_list's albums","x-mcp-header":"Year"},"description":{"type":"string",` +
						`"description":"a property named description; see album_show"}},"examples":[{"description":"album_list"}]}`),
					"_meta": map[string]any{"fastmcp": map[string]any{"tags": []string{}}}},
				map[string]any{"name": "album_show", "annotations": ro, "inputSchema": map[string]any{"type": "object"},
					"outputSchema": json.RawMessage(`{"type":"object","description":"what album_list listed"}`)},
				map[string]any{"name": "photos_news", "annotations": ro, "inputSchema": map[string]any{"type": "object"}},
			}})
			return
		}
		tools := []any{map[string]any{"name": "album_extra", "inputSchema": map[string]any{"type": "object"}}}
		for _, n := range []string{"album_error", "album_ask", "album_crash", "album_slow"} {
			tools = append(tools, map[string]any{"name": n, "inputSchema": map[string]any{"type": "object"}})
		}
		answer(map[string]any{"tools": tools})
	case "tools/call":
		switch msg.Params.Name {
		case "album_error":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID,
				"error": map[string]any{"code": -32001, "message": "the album is locked"}})
		case "album_ask":
			answer(map[string]any{"resultType": "input_required", "inputRequests": map[string]any{}})
		case "album_crash":
			w.WriteHeader(http.StatusInternalServerError)
		case "album_slow":
			select {
			case <-r.Context().Done():
			case <-time.After(failsafe):
			}
		default:
			answer(map[string]any{"content": []any{map[string]any{"type": "text", "text": "albums of " +
				claims["sub"].(string)}}, "structuredContent": map[string]any{"albums": 3}})
		}
	default:
		answer(map[string]any{})
	}
}

// identityClaims reads the claims of a request's identity token, without checking it (fakeModule checks it).
func identityClaims(r *http.Request) map[string]any {
	parts := strings.Split(r.Header.Get(contract.IdentityHeader), ".")
	out := map[string]any{"sub": ""}
	if len(parts) != 3 {
		return out
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

// bundleClient is the MCP Go SDK's client (the current era, server/discover) on /mcp/all with token.
func (b *bundleHarness) bundleClient(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   b.hub.URL + "/mcp/all",
		HTTPClient: &http.Client{Transport: withBearer{base: b.client.Transport, token: token}},
		MaxRetries: -1,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// rpc posts one JSON-RPC body to /mcp/all with token at protocol version (empty: no header) and returns the answer.
func (b *bundleHarness) rpc(t *testing.T, token, version, body string) answer {
	t.Helper()
	return b.rpcAccepting(t, token, version, "application/json, text/event-stream", body)
}

// rpcAccepting is rpc from a client whose Accept is accept: "application/json" for one that takes no event stream.
func (b *bundleHarness) rpcAccepting(t *testing.T, token, version, accept, body string) answer {
	t.Helper()
	req := b.request(t, http.MethodPost, "/mcp/all", "Bearer "+token, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", accept)
	if version != "" {
		req.Header.Set("Mcp-Protocol-Version", version)
	}
	return b.do(t, req)
}

// message is the one JSON-RPC message of an answer, JSON or an event stream.
func (a answer) message(t *testing.T) map[string]any {
	t.Helper()
	data := string(a.body)
	if strings.HasPrefix(a.header.Get("Content-Type"), "text/event-stream") {
		var got []string
		for _, line := range strings.Split(data, "\n") {
			if s, ok := strings.CutPrefix(line, "data: "); ok {
				got = append(got, s)
			}
		}
		require.Len(t, got, 1, "events %q", data)
		data = got[0]
	}
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(data), &m), "body %q", data)
	return m
}

// moduleCalls are the bundle's "module call" lines of its calls to modules.
func (b *bundleHarness) moduleCalls() []observer.LoggedEntry {
	var out []observer.LoggedEntry
	for _, e := range b.callEntries() {
		if e.ContextMap()["module"] != contract.BundleID {
			out = append(out, e)
		}
	}
	return out
}

// moduleCallLine is the fields of the last "module call" line of a call to module, waited for: the bundle writes it
// once the call is over, which can be after the client read the response of an event stream.
func (b *bundleHarness) moduleCallLine(t *testing.T, module core.ModuleID) map[string]any {
	t.Helper()
	var line map[string]any
	require.Eventually(t, func() bool {
		for _, l := range b.moduleCalls() {
			if m := l.ContextMap(); m["module"] == string(module) {
				line = m
			}
		}
		return line != nil
	}, failsafe, 10*time.Millisecond, "the module call line of %s", module)
	return line
}

// down stops module m as a module that is down is: nothing listens at its address, and the hub keeps no connection
// to it. A kept-alive one the hub has not yet seen closed would take the next call, written before the hub learns
// the module is gone, and such a call may have reached it.
func (b *bundleHarness) down(m *fakeModule) {
	m.srv.Close()
	b.gw.proxied.close()
}

// toolCalls are the tools/call requests module m got.
func toolCalls(m *fakeModule) []received {
	var out []received
	for _, r := range m.requests() {
		if strings.Contains(string(r.body), `"tools/call"`) {
			out = append(out, r)
		}
	}
	return out
}

// hubCallID is the id of a call the bundle sent a module, body: a fresh string of 128 random bits in hex, never the
// client's.
func hubCallID(t *testing.T, body []byte) string {
	t.Helper()
	var msg struct {
		ID any `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &msg))
	id, ok := msg.ID.(string)
	require.True(t, ok, "the module got the id %v", msg.ID)
	require.Regexp(t, `^[0-9a-f]{32}$`, id)
	return id
}
