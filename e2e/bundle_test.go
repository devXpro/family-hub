//go:build integration

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The fixture module of the bundle walk: photos, a module of the MCP Go SDK that answers JSON (as fastmcp does with
// json_response), where examples/hello answers in event streams. It records what it was told on every tools/call.
const photosModule = "photos"

// photosCall is one tools/call that reached the fixture, with the identity the hub signed for it.
type photosCall struct {
	claims  contract.IdentityClaims
	tool    string // the name in the JSON-RPC body
	mcpName string // the Mcp-Name header
	version string // the Mcp-Protocol-Version header
}

type photosFixture struct {
	mu    sync.Mutex
	calls []photosCall
	v2    atomic.Bool // the next version: it adds a write tool
}

// photosManifest is the module's manifest as the first version, or as the one that adds a write tool.
func photosManifest(t *testing.T, v2 bool) contract.Manifest {
	t.Helper()
	m := contract.Manifest{
		Contract: contract.Version, ID: photosModule, Name: "Photos", Description: "The family photo albums.",
		Version: "1.0.0", HTTP: contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{
			{Name: "album_list", Title: "List albums", Description: "Lists the albums.", Access: contract.AccessRead},
			{Name: "album_show", Title: "Show an album", Description: "Shows one album.", Access: contract.AccessRead},
		},
	}
	if v2 {
		m.Version = "1.1.0"
		m.Tools = append(m.Tools, contract.Tool{Name: "album_create", Title: "Create an album",
			Description: "Creates an album.", Access: contract.AccessWrite})
	}
	require.Empty(t, contract.Validate(m))
	return m
}

func (f *photosFixture) got() []photosCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// server is the module's MCP server for one request; the tool list follows the version that runs now.
func (f *photosFixture) server() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: photosModule, Version: "1.0.0"},
		&mcp.ServerOptions{Instructions: "Call album_list first, then album_show."})
	type noArgs struct{}
	answer := func(what string) func(context.Context, *mcp.CallToolRequest, noArgs) (*mcp.CallToolResult, any, error) {
		return func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, any, error) {
			c, ok := contract.ClaimsFromContext(ctx)
			if !ok {
				return nil, nil, fmt.Errorf("no identity")
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: what + " of " + c.Name}}}, nil, nil
		}
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "album_list", Title: "List albums", Description: "Lists the albums. See album_show.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, answer("albums"))
	show := answer("album")
	mcp.AddTool(srv, &mcp.Tool{Name: "album_show", Title: "Show an album", Description: "Shows one album.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, req *mcp.CallToolRequest, in noArgs) (*mcp.CallToolResult, any, error) {
			res, out, err := show(ctx, req, in)
			if err == nil { // the module names another of its tools by its own name
				res.Content[0].(*mcp.TextContent).Text += "; album_list lists the others"
			}
			return res, out, err
		})
	if f.v2.Load() {
		mcp.AddTool(srv, &mcp.Tool{Name: "album_create", Title: "Create an album", Description: "Creates an album.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, answer("created"))
	}
	return srv
}

// record notes every tools/call with the verified identity of the request.
func (f *photosFixture) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var msg struct {
			Method string `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		if json.Unmarshal(body, &msg) == nil && msg.Method == "tools/call" {
			c, _ := contract.ClaimsFromContext(r.Context())
			f.mu.Lock()
			f.calls = append(f.calls, photosCall{claims: c, tool: msg.Params.Name,
				mcpName: r.Header.Get("Mcp-Name"), version: r.Header.Get("Mcp-Protocol-Version")})
			f.mu.Unlock()
		}
		next.ServeHTTP(w, r)
	})
}

// runPhotosFixture serves the fixture in the test process on the hub's identity keys.
func runPhotosFixture(t *testing.T, jwks, issuer string) (*photosFixture, string) {
	t.Helper()
	f := &photosFixture{}
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: issuer, ModuleID: photosModule})
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return f.server() },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	mux.Handle("/mcp", v.Middleware(contract.ScopeMCP)(f.record(handler)))
	mux.Handle("GET "+contract.PathStatus, v.Middleware(contract.ScopeStatus)(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			writeFixtureJSON(w, contract.Status{Configured: true, Healthy: true})
		})))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

// bundleCard is GET /api/account/bundle.
type bundleCard struct {
	Name    string `json:"name"`
	MCPURL  string `json:"mcp_url"`
	Saved   bool   `json:"saved"`
	Modules []struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Selected   bool   `json:"selected"`
		New        bool   `json:"new"`
		NeedsSetup bool   `json:"needs_setup"`
	} `json:"modules"`
}

func (c bundleCard) ticked() []string {
	out := []string{}
	for _, m := range c.Modules {
		if m.Selected {
			out = append(out, m.ID)
		}
	}
	return out
}

func (c bundleCard) shown() []string {
	out := []string{}
	for _, m := range c.Modules {
		out = append(out, m.ID)
	}
	return out
}

func (m *accMember) bundle() bundleCard {
	var c bundleCard
	m.b.json(http.MethodGet, "/api/account/bundle", nil, http.StatusOK, &c)
	return c
}

// putBundle sends the person's ticks and returns the status and the body.
func (m *accMember) putBundle(ids ...string) (int, []byte) {
	if ids == nil {
		ids = []string{}
	}
	status, _, raw := m.b.do(http.MethodPut, "/api/account/bundle", map[string]any{"modules": ids})
	return status, raw
}

// bundleConnect is one assistant connecting to /mcp/all, stopped where a test wants to look: the consent screen and
// the approval are the caller's, as are the token and the PKCE verifier.
type bundleConnect struct {
	b        *browser
	redirect string
	clientID string
	verifier string
	state    string
	txn      string
	resource string
}

// startBundleConnect runs what an assistant's backend does before the browser opens: the 401 with the metadata
// pointer, the protected-resource metadata, dynamic client registration and the authorize request.
func (b *browser) startBundleConnect(redirect, clientName string) *bundleConnect {
	t := b.h.t
	t.Helper()
	backend := &browser{h: b.h, hc: &http.Client{Transport: b.h.transport(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	status, hdr, _ := backend.do(http.MethodPost, "/mcp/"+contract.BundleID, map[string]any{})
	require.Equal(t, http.StatusUnauthorized, status)
	assert.Contains(t, hdr.Get("WWW-Authenticate"),
		`resource_metadata="`+b.h.url+"/.well-known/oauth-protected-resource/mcp/"+contract.BundleID+`"`)
	var prm struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	backend.json(http.MethodGet, "/.well-known/oauth-protected-resource/mcp/"+contract.BundleID, nil, http.StatusOK, &prm)
	require.Equal(t, b.h.url+"/mcp/"+contract.BundleID, prm.Resource)
	require.Equal(t, []string{b.h.url}, prm.AuthorizationServers)

	var reg struct {
		ClientID string `json:"client_id"`
	}
	backend.json(http.MethodPost, "/oauth/register", map[string]any{
		"redirect_uris": []string{redirect}, "token_endpoint_auth_method": "none", "client_name": clientName,
	}, http.StatusCreated, &reg)

	verifier, challenge := pkce()
	b.h.secret(verifier)
	c := &bundleConnect{b: b, redirect: redirect, clientID: reg.ClientID, verifier: verifier,
		state: "st-" + randHex(4), resource: prm.Resource}
	q := url.Values{"response_type": {"code"}, "client_id": {reg.ClientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "state": {c.state},
		"resource": {prm.Resource}, "scope": {"mcp"}}
	status, hdr, raw := b.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	require.Equal(t, http.StatusFound, status, "%s", raw)
	txn, ok := strings.CutPrefix(hdr.Get("Location"), "/consent?txn=")
	require.True(t, ok, hdr.Get("Location"))
	b.h.secret(txn)
	c.txn = txn
	return c
}

// consentView is GET /api/oauth/txn/{txn}: the resource with its tools.
type consentView struct {
	Resource struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Tools       []struct {
			Name   string `json:"name"`
			Title  string `json:"title"`
			Access string `json:"access"`
			Group  string `json:"group"`
		} `json:"tools"`
	} `json:"resource"`
}

func (c *bundleConnect) view() consentView {
	var v consentView
	c.b.json(http.MethodGet, "/api/oauth/txn/"+c.txn, nil, http.StatusOK, &v)
	return v
}

// approve posts the approval and returns the status and the body.
func (c *bundleConnect) approve() (int, []byte) {
	status, _, raw := c.b.do(http.MethodPost, "/api/oauth/txn/"+c.txn+"/approve", nil)
	return status, raw
}

// finish takes the code of an approved answer to the token endpoint with the PKCE verifier, as the backend does.
func (c *bundleConnect) finish(approved []byte) connector {
	t := c.b.h.t
	t.Helper()
	var out struct {
		RedirectURL string `json:"redirect_url"`
	}
	require.NoError(t, json.Unmarshal(approved, &out), "%s", approved)
	require.True(t, strings.HasPrefix(out.RedirectURL, c.redirect+"?"), out.RedirectURL)
	back, err := url.Parse(out.RedirectURL)
	require.NoError(t, err)
	require.Equal(t, c.state, back.Query().Get("state"))
	require.Equal(t, c.b.h.url, back.Query().Get("iss"))
	code := back.Query().Get("code")
	c.b.h.secret(code)
	backend := &browser{h: c.b.h, hc: &http.Client{Transport: c.b.h.transport(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	backend.json(http.MethodPost, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {c.redirect}, "client_id": {c.clientID}, "code_verifier": {c.verifier},
		"resource": {c.resource}}, http.StatusOK, &tok)
	require.NotEmpty(t, tok.AccessToken)
	c.b.h.secret(tok.AccessToken)
	c.b.h.secret(tok.RefreshToken)
	return connector{clientID: c.clientID, access: tok.AccessToken, refresh: tok.RefreshToken}
}

// connectBundle is the whole walk for a person whose step-up is fresh.
func (b *browser) connectBundle(redirect, clientName string) connector {
	b.h.t.Helper()
	c := b.startBundleConnect(redirect, clientName)
	status, raw := c.approve()
	require.Equal(b.h.t, http.StatusOK, status, "%s", raw)
	return c.finish(raw)
}

// rpcAnswer is what a raw POST to /mcp/all got.
type rpcAnswer struct {
	status int
	header http.Header
	body   []byte
}

// message is the one JSON-RPC message of the answer, plain JSON or the data line of an event stream.
func (a rpcAnswer) message(t *testing.T) map[string]any {
	t.Helper()
	raw := a.body
	if strings.HasPrefix(a.header.Get("Content-Type"), "text/event-stream") {
		sc := bufio.NewScanner(bytes.NewReader(a.body))
		sc.Buffer(make([]byte, 0, 1<<20), 8<<20)
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data:"); ok {
				raw = []byte(strings.TrimSpace(data))
				break
			}
		}
	}
	var msg map[string]any
	require.NoError(t, json.Unmarshal(raw, &msg), "%s", a.body)
	return msg
}

// rawRPC is a client of the handshake era: one POST of its own per message, no session. An empty version sends no
// Mcp-Protocol-Version header.
func (h *hub) rawRPC(token, version, body string) rpcAnswer {
	h.t.Helper()
	req, err := http.NewRequestWithContext(h.t.Context(), http.MethodPost, h.url+"/mcp/"+contract.BundleID,
		strings.NewReader(body))
	require.NoError(h.t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if version != "" {
		req.Header.Set("Mcp-Protocol-Version", version)
	}
	resp, err := (&http.Client{Transport: h.transport()}).Do(req)
	require.NoError(h.t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(h.t, err)
	return rpcAnswer{status: resp.StatusCode, header: resp.Header, body: raw}
}

func toolNames(list *mcp.ListToolsResult) []string {
	out := make([]string, 0, len(list.Tools))
	for _, tl := range list.Tools {
		out = append(out, tl.Name)
	}
	slices.Sort(out)
	return out
}

func listNames(t *testing.T, s *mcp.ClientSession) []string {
	t.Helper()
	list, err := s.ListTools(t.Context(), nil)
	require.NoError(t, err)
	return toolNames(list)
}

// requireUnknownTool requires the bundle to refuse the call as a tool it does not have.
func requireUnknownTool(t *testing.T, s *mcp.ClientSession, tool string) {
	t.Helper()
	_, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: tool})
	var werr *jsonrpc.Error
	require.ErrorAs(t, err, &werr, tool)
	assert.Equal(t, int64(-32602), werr.Code, tool)
	assert.Contains(t, werr.Message, "unknown tool", tool)
}

// poll runs cond on the test's goroutine (it may use require) every 200 ms until it holds, for 30 s.
func poll(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// bundleChoice reads the person's document of bundle_choices straight from the database.
func (h *hub) bundleChoice(person core.PersonID) (modules, seen []string, found bool) {
	h.t.Helper()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(h.t, err)
	defer func() { _ = client.Disconnect(h.t.Context()) }()
	var doc struct {
		Modules []string `bson:"modules"`
		Seen    []string `bson:"seen"`
	}
	err = client.Database(h.db).Collection("bundle_choices").FindOne(h.t.Context(),
		bson.D{{Key: "person_id", Value: string(person)}}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil, false
	}
	require.NoError(h.t, err)
	return doc.Modules, doc.Seen, true
}

// bundleSubCalls are the "module call" log lines of the bundle's sub-calls to module, as fields.
func (h *hub) bundleSubCalls(module string) []map[string]any {
	var out []map[string]any
	for _, e := range h.logs.FilterMessage("module call").All() {
		m := e.ContextMap()
		if m["door"] == "bundle" && m["module"] == module && m["rpc"] == "tools/call" {
			out = append(out, m)
		}
	}
	return out
}

// connectionResources is the resource of every connection of the person, as GET /api/account/connections lists them.
func (m *accMember) connectionResources() []string {
	var list []struct {
		Resource string `json:"resource"`
	}
	m.b.json(http.MethodGet, "/api/account/connections", nil, http.StatusOK, &list)
	out := []string{}
	for _, c := range list {
		out = append(out, c.Resource)
	}
	slices.Sort(out)
	return out
}

// TestEndToEndBundle walks the bundle, the one connector at /mcp/all that carries the tools of the modules a person
// ticked, through the real stack: examples/hello (a container; it answers in event streams) and photos (a fixture
// of the test process that answers JSON), Alice (the owner) and Bob (a member) in one family, Carol in another.
//
// Bob connects an assistant to /mcp/all (401 with the metadata pointer, metadata, registration, authorize, the
// consent grouped by service whose approval needs the step-up, the token with PKCE). A client of the 2026-07-28 era
// (the SDK's: server/discover, tools/list) and one of the handshake era (raw HTTP) both see the merged tools, and a
// call reaches each module with Bob's identity, the assistant and the module's own tool name. Then the ticks (an
// untick needs no step-up and drops the tools; ticking again does need one), Alice's access list (the tools go and
// come back at once, the tick stays), a module update that adds a write tool (no grant is revoked, the tool shows),
// Carol's isolation, and the deletes: a removed module leaves every choice, a removed person takes theirs along.
func TestEndToEndBundle(t *testing.T) {
	dep := admintest.NewDeployer()
	var svc *modules.Service
	var photos *photosFixture
	var jwks string
	h := startHubWith(t, nil, fx.Options(fx.Decorate(func(core.Deployer) core.Deployer { return dep }), fx.Populate(&svc)),
		func(h *hub, cfg config.Config) {
			jwks = filepath.Join(cfg.Identity().KeysDir(), "identity.jwks")
			man, problems := check.Inspect(filepath.Join(repoRoot(), "examples", "hello"), "")
			require.Empty(t, problems)
			now := time.Now().UTC()
			dep.SetInfo(deployapi.ModuleInfo{ID: "hello", Repo: "github.com/example/hello", Path: "examples/hello",
				Commit: strings.Repeat("ab", 20), State: string(core.ModuleRunning), Upstream: runHello(t, jwks, h.url),
				Manifest: man, Since: now})
			var upstream string
			photos, upstream = runPhotosFixture(t, jwks, h.url)
			dep.SetInfo(deployapi.ModuleInfo{ID: photosModule, Repo: "github.com/example/photos", Path: "app",
				Commit: strings.Repeat("cd", 20), State: string(core.ModuleRunning), Upstream: upstream,
				Manifest: photosManifest(t, false), Since: now.Add(time.Second)})
		})
	photosInfo := func(v2 bool, commit string) deployapi.ModuleInfo {
		info, err := dep.Module(t.Context(), photosModule)
		require.NoError(t, err)
		info.Commit, info.Manifest = strings.Repeat(commit, 20), photosManifest(t, v2)
		return info
	}

	// 1. The people. Alice signs up with the setup link and shows both modules to every family; she and the owner of
	// the second family, Carol, switch them on. Bob joins Alice's family.
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	alice := &accMember{name: "Alice", b: h.browser(), d: h.device()}
	me := alice.b.register(alice.d, setup, "Alice", "Example Family")
	alice.id, alice.acc = me.Person.ID, string(me.Account.ID)
	for _, m := range []string{"hello", photosModule} {
		alice.b.json(http.MethodPut, "/api/admin/modules/"+m+"/visibility",
			map[string]any{"all": true, "accounts": []string{}}, http.StatusOK, nil)
		alice.b.json(http.MethodPost, "/api/account/modules/"+m+"/enable", nil, http.StatusNoContent, nil)
	}
	bob := h.accJoin(alice, "Bob")

	var created struct {
		Invite struct {
			URL string `json:"url"`
		} `json:"invite"`
	}
	alice.b.json(http.MethodPost, "/api/admin/accounts", map[string]string{"name": "Friends", "owner_name": "Carol"},
		http.StatusOK, &created)
	inviteToken, ok := strings.CutPrefix(created.Invite.URL, h.url+"/join#t=")
	require.True(t, ok, created.Invite.URL)
	h.secret(inviteToken)
	carol := &accMember{name: "Carol", b: h.browser(), d: h.device()}
	carolMe := carol.b.register(carol.d, inviteToken, "Carol", "")
	carol.id, carol.acc = carolMe.Person.ID, string(carolMe.Account.ID)
	require.NotEqual(t, alice.acc, carol.acc, "Carol is in another account")
	for _, m := range []string{"hello", photosModule} {
		carol.b.json(http.MethodPost, "/api/account/modules/"+m+"/enable", nil, http.StatusNoContent, nil)
	}

	// 2. Bob opens the account API: the bundle card shows both modules, ticked, and nothing is saved yet.
	card := bob.bundle()
	assert.Equal(t, "Family Hub", card.Name)
	assert.Equal(t, h.url+"/mcp/all", card.MCPURL)
	assert.False(t, card.Saved)
	require.Equal(t, []string{"hello", photosModule}, card.shown())
	assert.Equal(t, []string{"hello", photosModule}, card.ticked())
	for _, m := range card.Modules {
		assert.False(t, m.New, m.ID)
		assert.False(t, m.NeedsSetup, m.ID)
	}
	assert.Equal(t, "Photos", card.Modules[1].Name)
	_, _, raw := bob.b.do(http.MethodGet, "/api/account", nil)
	assert.NotContains(t, string(raw), `"bundle"`, "the card is its own route, not part of the account payload")

	// The consent of the bundle: the tools grouped by service, and the approval needs a fresh passkey.
	h.expireStepUp(bob.id)
	claude := bob.b.startBundleConnect(claudeReturn, "Claude")
	view := claude.view()
	assert.Equal(t, contract.BundleID, view.Resource.ID)
	assert.Equal(t, "Family Hub", view.Resource.Name)
	type tool struct{ name, title, access, group string }
	var shown []tool
	for _, tl := range view.Resource.Tools {
		shown = append(shown, tool{tl.Name, tl.Title, tl.Access, tl.Group})
	}
	assert.Equal(t, []tool{
		{"hello_note_add", "Add a note", "write", "Hello notes"},
		{"hello_note_list", "List notes", "read", "Hello notes"},
		{"hello_note_send", "Send a note to my phone", "write", "Hello notes"},
		{"photos_album_list", "List albums", "read", "Photos"},
		{"photos_album_show", "Show an album", "read", "Photos"},
	}, shown)
	status, raw := claude.approve()
	require.Equal(t, http.StatusForbidden, status, "%s", raw)
	assert.Equal(t, "step_up_required", errorCode(t, raw))
	bob.stepUp()
	status, raw = claude.approve()
	require.Equal(t, http.StatusOK, status, "%s", raw)
	bobClaude := claude.finish(raw)
	assert.True(t, bob.bundle().Saved, "the first bundle consent fixed Bob's default")
	chatgpt := bob.b.connectBundle(chatgptReturn, "ChatGPT") // the step-up is fresh: the sign-in of a minute ago
	assert.Equal(t, []string{"all", "all"}, bob.connectionResources())

	// 3. The client of the 2026-07-28 era: server/discover, tools/list, then a call to each module.
	cs := h.mcpSession(contract.BundleID, bobClaude)
	ir := cs.InitializeResult()
	require.NotNil(t, ir)
	assert.Equal(t, "2026-07-28", ir.ProtocolVersion)
	assert.Equal(t, "Family Hub", ir.ServerInfo.Title)
	require.NotNil(t, ir.Capabilities.Tools)
	assert.False(t, ir.Capabilities.Tools.ListChanged, "no listChanged: no stream for the assistant to hold open")
	assert.Contains(t, ir.Instructions, "Family Hub")
	assert.Contains(t, ir.Instructions, "- Hello notes: A sample module that keeps short notes per family, in memory.")
	assert.Contains(t, ir.Instructions, "- Photos: The family photo albums.")
	assert.Contains(t, ir.Instructions, "\n\n## Photos\n\n> Call photos_album_list first, then photos_album_show.",
		"the module's own section, with its tool names as the bundle has them")
	assert.NotContains(t, ir.Instructions, "## Hello notes", "hello has no instructions of its own")

	// A client of this era keeps a tools/list for the ttlMs the hub names (60 s), so an assistant sees a change after its
	// own refresh: a new session here is that refresh. The call below is the other half: a call to a tool the person no
	// longer has is refused whatever list the client kept.
	fresh := func(c connector) []string { return listNames(t, h.mcpSession(contract.BundleID, c)) }
	wantAll := []string{"hello_note_add", "hello_note_list", "hello_note_send", "photos_album_list", "photos_album_show"}
	list, err := cs.ListTools(t.Context(), nil)
	require.NoError(t, err)
	assert.Equal(t, wantAll, toolNames(list))
	byName := map[string]*mcp.Tool{}
	for _, tl := range list.Tools {
		byName[tl.Name] = tl
	}
	assert.Equal(t, "Hello notes · Add a note", byName["hello_note_add"].Title)
	assert.Equal(t, "[Hello notes] Saves a short note for your family.", byName["hello_note_add"].Description)
	assert.Equal(t, "Photos · List albums", byName["photos_album_list"].Title)
	assert.Equal(t, "[Photos] Lists the albums. See photos_album_show.", byName["photos_album_list"].Description,
		"a mention of a renamed tool is rewritten")
	assert.True(t, byName["photos_album_list"].Annotations.ReadOnlyHint)
	assert.False(t, byName["hello_note_add"].Annotations.ReadOnlyHint)

	assert.Contains(t, callText(t, cs, "hello_note_add", map[string]any{"text": "Bob's note"}), "1 notes")
	assert.Contains(t, callText(t, cs, "hello_note_list", nil), "Bob's note")
	assert.Equal(t, "albums of Bob", callText(t, cs, "photos_album_list", nil))
	calls := photos.got()
	require.Len(t, calls, 1)
	assert.Equal(t, photosCall{claims: calls[0].claims, tool: "album_list", mcpName: "album_list", version: "2026-07-28"},
		calls[0], "the module's own tool name, in the body and in Mcp-Name")
	assert.Equal(t, string(bob.id), calls[0].claims.Subject)
	assert.Equal(t, bob.acc, calls[0].claims.Account)
	assert.Equal(t, "Bob", calls[0].claims.Name)
	assert.Equal(t, "member", calls[0].claims.Role)
	assert.Equal(t, contract.ClientClaude, calls[0].claims.Client, "the real assistant, not the hub")
	assert.Equal(t, photosModule, calls[0].claims.Audience)
	assert.Equal(t, contract.ScopeMCP, calls[0].claims.Scope)
	// hello runs in a container, so its side is the hub's log: the module and the tool by their own names, Bob and the
	// assistant by identity (hello answered, so it verified the identity minted for it).
	helloCalls := h.bundleSubCalls("hello")
	require.Len(t, helloCalls, 2)
	assert.Equal(t, "note_add", helloCalls[0]["tool"])
	assert.Equal(t, "hello_note_add", helloCalls[0]["bundle_name"])
	assert.Equal(t, string(bob.id), helloCalls[0]["person"])
	assert.Equal(t, "claude", helloCalls[0]["client"])
	assert.Equal(t, bob.acc, helloCalls[0]["account"])

	// 4. The client of the handshake era: raw HTTP, a POST for every message, no session.
	a := h.rawRPC(chatgpt.access, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{`+
		`"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"old","version":"1"}}}`)
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	assert.Empty(t, a.header.Get("Mcp-Session-Id"), "stateless")
	res := a.message(t)["result"].(map[string]any)
	assert.Equal(t, "2025-06-18", res["protocolVersion"])
	assert.Equal(t, "Family Hub", res["serverInfo"].(map[string]any)["title"])
	assert.Contains(t, res["instructions"], "## Photos")
	a = h.rawRPC(chatgpt.access, "2025-06-18", `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	assert.Equal(t, http.StatusAccepted, a.status)
	a = h.rawRPC(chatgpt.access, "2025-06-18", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	var legacy []string
	for _, x := range a.message(t)["result"].(map[string]any)["tools"].([]any) {
		legacy = append(legacy, x.(map[string]any)["name"].(string))
	}
	slices.Sort(legacy)
	assert.Equal(t, wantAll, legacy)
	a = h.rawRPC(chatgpt.access, "2025-06-18", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{`+
		`"name":"photos_album_show","arguments":{}}}`)
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	assert.Equal(t, "album of Bob; photos_album_list lists the others",
		a.message(t)["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"],
		"the module names its tool by its own name; the bundle's client gets the bundle's")
	var renamed any
	for _, c := range h.bundleSubCalls(photosModule) {
		if c["tool"] == "album_show" {
			renamed = c["renamed"]
		}
	}
	assert.EqualValues(t, 1, renamed, "the sub-call's log line counts the mention it rewrote")
	a = h.rawRPC(chatgpt.access, "2025-06-18", `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{`+
		`"name":"hello_note_list","arguments":{}}}`)
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	assert.Contains(t, string(a.body), "Bob's note", "the same family's notes through the other era")
	calls = photos.got()
	require.Len(t, calls, 2)
	assert.Equal(t, "album_show", calls[1].tool)
	assert.Empty(t, calls[1].mcpName, "the client of that era sent no Mcp-Name, and none is made up")
	assert.Equal(t, "2025-06-18", calls[1].version, "the client's own version")
	assert.Equal(t, contract.ClientChatGPT, calls[1].claims.Client)
	assert.Equal(t, string(bob.id), calls[1].claims.Subject)

	// 5. The ticks. Unticking needs no step-up (Bob's has run out) and the tools go from the next list.
	h.expireStepUp(bob.id)
	status, raw = bob.putBundle("hello")
	require.Equal(t, http.StatusOK, status, "%s", raw)
	card = bob.bundle()
	assert.Equal(t, []string{"hello"}, card.ticked())
	assert.Equal(t, []string{"hello", photosModule}, card.shown(), "an unticked service stays on the card")
	wantHello := []string{"hello_note_add", "hello_note_list", "hello_note_send"}
	assert.Equal(t, wantHello, fresh(bobClaude))
	requireUnknownTool(t, cs, "photos_album_list")
	requireUnknownTool(t, cs, "album_list") // the module's own name is no bundle name
	a = h.rawRPC(chatgpt.access, "2025-06-18", `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{`+
		`"name":"photos_album_show","arguments":{}}}`)
	assert.Contains(t, a.message(t), "error", "the other era refuses it too: %s", a.body)
	assert.Len(t, photos.got(), 2, "photos was never asked")

	// Ticking it again needs a fresh passkey; without one nothing changes.
	status, raw = bob.putBundle("hello", photosModule)
	require.Equal(t, http.StatusForbidden, status, "%s", raw)
	assert.Equal(t, "step_up_required", errorCode(t, raw))
	assert.Equal(t, []string{"hello"}, bob.bundle().ticked())
	assert.Equal(t, wantHello, fresh(bobClaude))
	bob.stepUp()
	status, raw = bob.putBundle("hello", photosModule)
	require.Equal(t, http.StatusOK, status, "%s", raw)
	assert.Equal(t, wantAll, fresh(bobClaude))
	assert.Equal(t, "albums of Bob", callText(t, cs, "photos_album_list", nil))
	assert.Len(t, photos.got(), 3)

	// 6. Access: Alice leaves Bob out of photos. Its tools go from his bundle at once and a call is refused; his
	// grants and his tick stay. Restoring the access brings the tools back with no new tick.
	alice.stepUp()
	assert.Equal(t, accAccess{Mode: "selected", People: []string{}}, alice.setAccess(photosModule,
		map[string]any{"mode": "selected", "people": []string{}}))
	assert.Equal(t, wantHello, fresh(bobClaude), "gone at once")
	requireUnknownTool(t, cs, "photos_album_list")
	a = h.rawRPC(chatgpt.access, "2025-06-18", `{"jsonrpc":"2.0","id":6,"method":"tools/list"}`)
	assert.NotContains(t, string(a.body), "photos_album", "also for the other era")
	assert.Len(t, photos.got(), 3, "photos was never asked")
	card = bob.bundle()
	assert.Equal(t, []string{"hello"}, card.shown(), "a service he may not use is not shown at all")
	moduleTicks, _, found := h.bundleChoice(bob.id)
	require.True(t, found)
	assert.Equal(t, []string{"hello", photosModule}, moduleTicks, "but his tick is kept")
	assert.Equal(t, http.StatusOK, h.rawRPC(chatgpt.access, "2025-06-18", `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`).status,
		"his bundle grant lives on")
	alice.stepUp()
	alice.setAccess(photosModule, map[string]any{"mode": "all"})
	assert.Equal(t, wantAll, fresh(bobClaude), "back at once")
	card = bob.bundle()
	assert.Equal(t, []string{"hello", photosModule}, card.ticked(), "it stayed ticked")
	assert.Equal(t, "albums of Bob", callText(t, cs, "photos_album_list", nil))
	assert.Len(t, photos.got(), 4)

	// Bob also has a connector of photos itself, the way he had before the bundle.
	bob.stepUp()
	bobPhotos := bob.b.connect(photosModule, chatgptReturn, "ChatGPT")
	ps := h.mcpSession(photosModule, bobPhotos)
	assert.Equal(t, []string{"album_list", "album_show"}, listNames(t, ps), "the module's own names on its own door")
	assert.Equal(t, "album of Bob; album_list lists the others", callText(t, ps, "album_show", nil),
		"and its answer as it wrote it")
	assert.Equal(t, []string{"all", "all", photosModule}, bob.connectionResources())

	// 7. A module update that adds a write tool: nobody is disconnected, and the tool shows on the next list.
	svcNow := func() { require.NoError(t, svc.Sync(t.Context())) }
	photos.v2.Store(true)
	dep.SetInfo(photosInfo(true, "ef"))
	svcNow()
	assert.Equal(t, []string{"all", "all", photosModule}, bob.connectionResources(), "no grant was revoked")
	wantV2 := []string{"hello_note_add", "hello_note_list", "hello_note_send", "photos_album_create", "photos_album_list", "photos_album_show"}
	assert.Equal(t, wantV2, fresh(bobClaude),
		"the new tool is in the bundle after the version changed")
	a = h.rawRPC(chatgpt.access, "2025-06-18", `{"jsonrpc":"2.0","id":8,"method":"tools/list"}`)
	assert.Contains(t, string(a.body), "photos_album_create", "also for the other era")
	assert.Equal(t, "albums of Bob", callText(t, cs, "photos_album_list", nil), "the old tools work as before")
	assert.Equal(t, "created of Bob", callText(t, cs, "photos_album_create", nil))
	assert.Equal(t, []string{"album_create", "album_list", "album_show"}, listNames(t, ps),
		"Bob's own connector of photos still works too, and lists the tool")
	assert.Equal(t, "albums of Bob", callText(t, ps, "album_list", nil))
	_, errCode := h.refresh(bobClaude)
	assert.Empty(t, errCode, "the refresh token of the bundle's grant still works")
	_, errCode = h.refresh(bobPhotos)
	assert.Empty(t, errCode, "so does the module's")
	var audit []struct {
		Action string `json:"action"`
	}
	alice.b.json(http.MethodGet, "/api/account/audit", nil, http.StatusOK, &audit)
	for _, e := range audit {
		assert.NotEqual(t, "module.consent.reset", e.Action)
	}
	// And the consent of a new connector lists it.
	again := bob.b.startBundleConnect(claudeReturn, "Claude")
	var names []string
	for _, tl := range again.view().Resource.Tools {
		names = append(names, tl.Name)
	}
	assert.Contains(t, names, "photos_album_create")

	// 8. Isolation. Carol's family has the same modules, and her bundle token reaches hers alone.
	carol.stepUp()
	carolConn := carol.b.connectBundle(claudeReturn, "Claude")
	carolSession := h.mcpSession(contract.BundleID, carolConn)
	assert.Equal(t, wantV2, fresh(carolConn))
	assert.Contains(t, callText(t, carolSession, "hello_note_list", nil), "No notes yet.",
		"Carol's family has none of Bob's notes")
	assert.Equal(t, "albums of Carol", callText(t, carolSession, "photos_album_list", nil))
	calls = photos.got()
	last := calls[len(calls)-1]
	assert.Equal(t, string(carol.id), last.claims.Subject)
	assert.Equal(t, carol.acc, last.claims.Account)
	assert.NotEqual(t, bob.acc, last.claims.Account, "never Bob's family")
	for _, c := range calls {
		if c.claims.Subject == string(carol.id) {
			assert.Equal(t, carol.acc, c.claims.Account)
		} else {
			assert.Equal(t, bob.acc, c.claims.Account)
		}
	}
	assert.Equal(t, "Bob's note", strings.TrimPrefix(strings.TrimSpace(callText(t, cs, "hello_note_list", nil)), "1. "),
		"and Bob's notes are still his family's alone")
	// A module's token does not open the bundle, nor the bundle's a module. Both are the 401 of a token for another
	// resource (the same as a token of one module on another's door), never a way in.
	status, _, _ = (&browser{h: h, hc: &http.Client{Transport: bearer{base: h.transport(), token: bobPhotos.access},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}).
		do(http.MethodPost, "/mcp/all", map[string]any{})
	assert.Equal(t, http.StatusUnauthorized, status, "a module's token on /mcp/all")
	assert.Equal(t, http.StatusUnauthorized, h.bearerStatus(bobClaude.access, photosModule), "the bundle's token on a module")
	assert.Equal(t, http.StatusUnauthorized, h.bearerStatus(carolConn.access, "hello"), "the bundle's token on hello")

	// 9. The deletes. A removed module leaves every person's choice; a removed person takes theirs along.
	for _, p := range []*accMember{bob, carol} {
		ticks, seen, found := h.bundleChoice(p.id)
		require.True(t, found, p.name)
		assert.Contains(t, ticks, photosModule, p.name)
		assert.Contains(t, seen, photosModule, p.name)
	}
	alice.stepUp()
	var job struct {
		ID string `json:"id"`
	}
	alice.b.json(http.MethodDelete, "/api/admin/modules/"+photosModule+"?data=wipe", nil, http.StatusOK, &job)
	require.NotEmpty(t, job.ID)
	dep.DropInfo(photosModule)
	dep.Finish(job.ID, deployapi.JobSucceeded)
	poll(t, "the removed module is still in a person's choice", func() bool {
		for _, p := range []*accMember{bob, carol} {
			ticks, seen, found := h.bundleChoice(p.id)
			if !found || slices.Contains(ticks, photosModule) || slices.Contains(seen, photosModule) {
				return false
			}
		}
		return true
	})
	for _, p := range []*accMember{bob, carol} {
		ticks, _, _ := h.bundleChoice(p.id)
		assert.Equal(t, []string{"hello"}, ticks, p.name)
	}
	poll(t, "the removed module is still in Bob's bundle", func() bool {
		return !slices.Contains(fresh(bobClaude), "photos_album_list")
	})
	assert.Equal(t, wantHello, fresh(bobClaude))
	// The ticks go at the removal itself; the card stops showing the module once the wipe ended (its switch rows go).
	poll(t, "the removed module is still on Bob's card", func() bool {
		return slices.Equal([]string{"hello"}, bob.bundle().shown())
	})

	alice.stepUp()
	alice.b.json(http.MethodDelete, "/api/account/members/"+string(bob.id), nil, http.StatusNoContent, nil)
	_, _, found = h.bundleChoice(bob.id)
	assert.False(t, found, "Bob's choice went with him")
	_, _, found = h.bundleChoice(carol.id)
	assert.True(t, found, "Carol's did not")
	assert.Equal(t, http.StatusUnauthorized, h.rawRPC(bobClaude.access, "2025-06-18",
		`{"jsonrpc":"2.0","id":9,"method":"tools/list"}`).status, "his bundle token is dead")
	assert.Equal(t, wantHello, fresh(carolConn), "Carol's bundle is untouched")

	// 10. No secret, token, code or verifier reached a log line.
	logs := h.allLogs()
	for _, s := range h.secrets {
		assert.NotContains(t, logs, s, "a secret reached the logs")
	}
	assert.NotContains(t, logs, "Bob's note", "no tool result reached the logs")
	assert.NotEmpty(t, h.logs.FilterMessage("request").All(), "the request log runs")
}
