package gatekeeper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/auth"
	"github.com/devXpro/mcp-gatekeeper/oauth"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The callbacks of the clients a hub has: ChatGPT's and Claude's connectors (CIMD, with their generic callbacks) and
// a native app's client (DCR, with its private-use scheme). The per-connector callback is the one refuse cuts.
const (
	chatGPTCallback      = "https://chatgpt.com/connector_platform_oauth_redirect"
	claudeCallback       = "https://claude.ai/api/mcp/auth_callback"
	perConnectorCallback = "https://chatgpt.com/connector/oauth/c_example1"
	appScheme            = "com.example.notes"
	appCallback          = appScheme + ":/oauth/callback"
	appLoopback          = "http://127.0.0.1:8742/oauth/callback"
)

// registry is a core.ModuleRegistry with one running module, notes, switched on for every account.
type registry struct{}

func (registry) Get(_ context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) {
	if id != "notes" {
		return core.Module{}, contract.Manifest{}, core.ErrNotFound
	}
	return core.Module{ID: id, Name: "Notes", State: core.ModuleRunning},
		contract.Manifest{ID: "notes", Name: "Notes", Tools: []contract.Tool{{Name: "note_list", Access: "read"}}}, nil
}

func (r registry) List(ctx context.Context) ([]core.Module, error) {
	m, _, _ := r.Get(ctx, "notes")
	return []core.Module{m}, nil
}

func (registry) Enabled(context.Context, core.AccountID, core.ModuleID) (bool, error) {
	return true, nil
}

func (registry) Allowed(context.Context, core.Person, core.ModuleID) (bool, error) { return true, nil }

func (registry) May(context.Context, core.Person, core.ModuleID) (bool, error) { return true, nil }

// oauthHub is the hub's OAuth server on an engine, over an in-memory store.
type oauthHub struct {
	st     *admintest.Store
	engine *gin.Engine
}

func newOAuthHub(t *testing.T, build func(oauthParams) (*oauth.Server, error)) *oauthHub {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	st := admintest.NewStore()
	site := core.Site{PublicURL: publicURL, ClientIP: core.ClientIPRemote}
	a, err := auth.New(auth.Options{Site: site, Brand: Brand, Store: st})
	require.NoError(t, err)
	srv, err := build(oauthParams{Site: site, Store: st, Sessions: a, Modules: registry{}, Log: zap.NewNop()})
	require.NoError(t, err)
	routes, err := httpx.Mount(srv, OAuthRoutes...)
	require.NoError(t, err)
	h := &oauthHub{st: st, engine: gin.New()}
	routes.RegisterRoutes(h.engine)
	return h
}

// cimd stores a client of an assistant as a fetched client metadata document leaves it, fresh, so authorize uses it
// without fetching the document again.
func (h *oauthHub) cimd(t *testing.T, id string, a core.Assistant, callback string) core.ClientID {
	t.Helper()
	now := time.Now().UTC()
	cl := core.OAuthClient{ID: core.ClientID(id), Kind: core.ClientCIMD, Assistant: a, Name: string(a),
		RedirectURIs: []string{callback}, AuthMethod: "none", FetchedAt: now, CreatedAt: now}
	require.NoError(t, h.st.OAuth().PutClient(t.Context(), cl))
	return cl.ID
}

// dcr stores a client registered by DCR, as a hub that allowed its callbacks then kept it.
func (h *oauthHub) dcr(t *testing.T, a core.Assistant, callbacks ...string) core.ClientID {
	t.Helper()
	cl := core.OAuthClient{ID: core.ClientID(core.NewID(core.PrefixClient)), Kind: core.ClientDCR, Assistant: a,
		Name: "Example", RedirectURIs: callbacks, AuthMethod: "none", CreatedAt: time.Now().UTC()}
	require.NoError(t, h.st.OAuth().PutClient(t.Context(), cl))
	return cl.ID
}

// register is a DCR request; softwareID names a native app ("" for an assistant's client).
func (h *oauthHub) register(softwareID string, callbacks ...string) *httptest.ResponseRecorder {
	uris := `"` + strings.Join(callbacks, `","`) + `"`
	body := `{"redirect_uris":[` + uris + `],"token_endpoint_auth_method":"none",` +
		`"grant_types":["authorization_code","refresh_token"],"response_types":["code"],"client_name":"Example"`
	if softwareID != "" {
		body += `,"software_id":"` + softwareID + `"`
	}
	body += "}"
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "203.0.113.10:40000"
	h.engine.ServeHTTP(rec, req)
	return rec
}

// authorize starts a connection of client to notes with callback; a request the hub keeps for consent is a 302 to
// /consent.
func (h *oauthHub) authorize(client core.ClientID, callback string) *httptest.ResponseRecorder {
	q := url.Values{
		"response_type": {"code"}, "client_id": {string(client)}, "redirect_uri": {callback},
		"code_challenge": {strings.Repeat("A", 43)}, "code_challenge_method": {"S256"},
		"resource": {publicURL + "/mcp/notes"}, "state": {"st_example"},
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	req.RemoteAddr = "203.0.113.10:40000"
	h.engine.ServeHTTP(rec, req)
	return rec
}

func requireConsent(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	require.Equal(t, http.StatusFound, rec.Code, "%s: %s", what, rec.Body.String())
	assert.True(t, strings.HasPrefix(rec.Header().Get("Location"), "/consent?txn="), what)
}

// TestRefuseIsTheDefault: without FH_OAUTH_CONNECTOR_CALLBACK the hub refuses ChatGPT's per-connector
// callback everywhere, and the clients a hub has keep connecting: ChatGPT's and Claude's connectors with their generic
// callbacks, and an assistant's client registered by DCR with them. A client a hub kept from before, with a
// per-connector callback, is refused at authorize; allow (the opt-in) lets it through again.
func TestRefuseIsTheDefault(t *testing.T) {
	c, err := parseOAuthConfig(map[string]string{})
	require.NoError(t, err)
	assert.Equal(t, "refuse", c.ConnectorCallback)

	h := newOAuthHub(t, newOAuth)
	requireConsent(t, h.authorize(h.cimd(t, "https://chatgpt.com/example-client.json", core.AssistantChatGPT,
		chatGPTCallback), chatGPTCallback), "ChatGPT's connector")
	requireConsent(t, h.authorize(h.cimd(t, "https://claude.ai/example-client.json", core.AssistantClaude,
		claudeCallback), claudeCallback), "Claude's connector")

	rec := h.register("", chatGPTCallback)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Equal(t, http.StatusBadRequest, h.register("", perConnectorCallback).Code,
		"a new client with a per-connector callback")

	kept := h.dcr(t, core.AssistantChatGPT, perConnectorCallback)
	assert.Equal(t, http.StatusBadRequest, h.authorize(kept, perConnectorCallback).Code,
		"a client kept from before with a per-connector callback")

	t.Setenv("FH_OAUTH_CONNECTOR_CALLBACK", "allow")
	h = newOAuthHub(t, newOAuth)
	kept = h.dcr(t, core.AssistantChatGPT, perConnectorCallback)
	requireConsent(t, h.authorize(kept, perConnectorCallback), "allow lets the per-connector callback through")
}

// TestRefuseKeepsNativeApps: a native app's client (DCR, its private-use scheme and its loopback port) registers and
// connects under the default refuse exactly as before.
func TestRefuseKeepsNativeApps(t *testing.T) {
	c, err := parseOAuthConfig(map[string]string{})
	require.NoError(t, err)
	sw, err := c.settings()
	require.NoError(t, err)
	require.False(t, sw.connector)
	h := newOAuthHub(t, func(p oauthParams) (*oauth.Server, error) {
		return oauth.New(oauth.Options{
			Site: p.Site, Brand: Brand, Store: p.Store, Sessions: p.Sessions, Catalog: modules.Catalog(p.Modules, p.Bundle),
			Paths: core.MCPPaths, ConsentStepUpOff: !sw.stepUp, TxnBindingOff: !sw.binding,
			RefuseConnectorCallback: !sw.connector,
			NativeApps: []oauth.NativeApp{{ID: "notes-app", Name: "Notes", Ports: []int{8742},
				Schemes: []string{appScheme}}},
		})
	})
	rec := h.register("notes-app", appCallback, "http://127.0.0.1/oauth/callback")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var out struct {
		ClientID core.ClientID `json:"client_id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	cl, err := h.st.OAuth().GetClient(t.Context(), out.ClientID)
	require.NoError(t, err)
	assert.Equal(t, core.Assistant("app:notes-app"), cl.Assistant)
	requireConsent(t, h.authorize(cl.ID, appCallback), "the app's scheme")
	requireConsent(t, h.authorize(cl.ID, appLoopback), "the app's loopback port")
}
