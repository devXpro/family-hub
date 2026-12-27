package gatekeeper

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/adminsock"
	"github.com/devXpro/mcp-gatekeeper/auth"
	gkstore "github.com/devXpro/mcp-gatekeeper/store"

	"github.com/devXpro/family-hub/internal/admin"
	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/bundle"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/people"
	"github.com/devXpro/family-hub/pkg/contract"
)

const publicURL = "https://hub.example.com"

// The names on the wire are the hub's since before the gatekeeper: changing one signs everybody out or breaks the
// open tabs.
func TestBrand(t *testing.T) {
	assert.Equal(t, "Family Hub", Brand.Product)
	assert.Equal(t, "__Host-fh_session", Brand.SessionCookie)
	assert.Equal(t, "__Host-fh_txn", Brand.TxnCookie)
	assert.Equal(t, "X-Family-Hub", Brand.CSRFHeader)

	cli := CLI("/data/admin.sock")
	assert.Equal(t, adminsock.CLI{Socket: "/data/admin.sock", Prog: "hub admin", App: "hub",
		Hint: "Is the hub running? Run this inside its container."}, cli)
}

func TestOAuthConfig(t *testing.T) {
	tests := []struct {
		name    string
		environ map[string]string
		want    settings
	}{
		{"the defaults", map[string]string{}, settings{stepUp: true, binding: true}},
		{"empty values are the defaults", map[string]string{
			"FH_CONSENT_STEPUP": "", "FH_OAUTH_TXN_BINDING": "", "FH_OAUTH_CONNECTOR_CALLBACK": "",
		}, settings{stepUp: true, binding: true}},
		{"everything switched", map[string]string{
			"FH_CONSENT_STEPUP": "off", "FH_OAUTH_TXN_BINDING": "off", "FH_OAUTH_CONNECTOR_CALLBACK": "refuse",
		}, settings{}},
		{"the safe values spelled out", map[string]string{
			"FH_CONSENT_STEPUP": "stepup", "FH_OAUTH_TXN_BINDING": "on", "FH_OAUTH_CONNECTOR_CALLBACK": "refuse",
		}, settings{stepUp: true, binding: true}},
		{"the per-connector callback allowed", map[string]string{"FH_OAUTH_CONNECTOR_CALLBACK": "allow"},
			settings{stepUp: true, binding: true, connector: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := parseOAuthConfig(tt.environ)
			require.NoError(t, err)
			got, err := c.settings()
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestOAuthConfigRefusesUnknownValues(t *testing.T) {
	for name, value := range map[string]string{
		"FH_CONSENT_STEPUP":           "of",
		"FH_OAUTH_TXN_BINDING":        "true",
		"FH_OAUTH_CONNECTOR_CALLBACK": "deny",
	} {
		t.Run(name, func(t *testing.T) {
			c, err := parseOAuthConfig(map[string]string{name: value})
			require.NoError(t, err)
			_, err = c.settings()
			require.Error(t, err)
			assert.Contains(t, err.Error(), name, "the message names the variable")

			t.Setenv(name, value)
			_, err = newOAuth(oauthParams{Site: core.Site{PublicURL: publicURL}, Store: admintest.NewStore(),
				Log: zap.NewNop()})
			require.Error(t, err, "the hub does not start")
			assert.Contains(t, err.Error(), name)
		})
	}
}

func TestLoadOAuthConfigReadsTheEnvironment(t *testing.T) {
	t.Setenv("FH_CONSENT_STEPUP", "off")
	t.Setenv("FH_OAUTH_TXN_BINDING", "") // empty is the default
	t.Setenv("FH_OAUTH_CONNECTOR_CALLBACK", "refuse")
	c, err := LoadOAuthConfig()
	require.NoError(t, err)
	assert.Equal(t, OAuthConfig{ConsentStepUp: "off", TxnBinding: "on", ConnectorCallback: "refuse"}, c)
}

// hub is the gatekeeper's packages as the hub builds them, with the hub's module services, over the in-memory store.
type hub struct {
	st     *admintest.Store
	engine *gin.Engine
	socket string
	// discovery is the gatekeeper's part of the discovery document, as the graph provides it.
	discovery *auth.Discovery
	// admin is the admin socket's registry.
	admin *adminsock.Registry
}

// newHub starts the hub with the deployer reporting the running modules. The module service syncs with the deployer
// in the background from the start and drops every stored module the deployer does not report, so a test that stores
// modules must name them here.
func newHub(t *testing.T, running ...core.ModuleID) *hub {
	t.Helper()
	return newHubWith(t, fx.Options(), running...)
}

// newHubWith is newHub with more options in the graph (a config.AppConnect, say).
func newHubWith(t *testing.T, extra fx.Option, running ...core.ModuleID) *hub {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	dir, err := os.MkdirTemp("/tmp", "fh-gk-") // the admin socket's path must fit in 103 bytes
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	h := &hub{st: admintest.NewStore(), socket: filepath.Join(dir, "admin.sock")}
	dep := admintest.NewDeployer()
	for _, id := range running {
		dep.SetInfo(deployapi.ModuleInfo{ID: string(id), State: string(core.ModuleRunning)})
	}
	var routes []core.RouteRegistrar
	app := fxtest.New(t,
		fx.NopLogger,
		fx.Supply(core.Site{PublicURL: publicURL, RPID: "hub.example.com", ClientIP: core.ClientIPRemote}, zap.NewNop(),
			config.AdminSock{Path: h.socket}, core.NativeApps{{ID: "memoapp", Name: "MemoApp", Ports: []int{8742}}}),
		fx.Provide(
			func() core.Store { return h.st },
			func() gkstore.Store { return h.st },
			func() core.Deployer { return dep },
			func() core.ModuleCaller { return admintest.NewCaller() },
		),
		Module, modules.Module, bundle.Module, people.Module, alerts.Module, admin.Module, extra,
		fx.Invoke(fx.Annotate(func(rs []core.RouteRegistrar) { routes = rs }, fx.ParamTags(`group:"routes"`))),
		fx.Populate(&h.discovery, &h.admin),
	)
	app.RequireStart()
	t.Cleanup(app.RequireStop)
	h.engine = gin.New()
	for _, r := range routes {
		r.RegisterRoutes(h.engine)
	}
	return h
}

func (h *hub) get(path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// TestModule builds every package: each route table reaches its package (httpx.Mount refuses a route that does
// not), and the routes answer on the engine.
func TestModule(t *testing.T) {
	h := newHub(t)
	rec := h.get("/.well-known/oauth-authorization-server")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"issuer":"`+publicURL+`"`)
	assert.Equal(t, http.StatusNotFound, h.get("/.well-known/oauth-protected-resource/mcp/school").Code,
		"no such running module")
	for _, p := range []string{"/api/me", "/api/account", "/api/admin/accounts", "/api/oauth/txn/txn_x"} {
		rec := h.get(p)
		assert.Equal(t, http.StatusUnauthorized, rec.Code, p)
		assert.JSONEq(t, `{"error":"no_session","message":"sign in first"}`, rec.Body.String(), p)
	}

	var out bytes.Buffer
	require.NoError(t, adminsock.NewClient(h.socket).Run(t.Context(), "setup-link", nil, nil, &out))
	assert.Contains(t, out.String(), publicURL+"/setup#t=", "auth's commands are on the hub's admin socket")
}

// TestResetAccessHasNoLegacyStep: reset-access is the gatekeeper's alone, with no step of the hub's.
func TestResetAccessHasNoLegacyStep(t *testing.T) {
	h := newHub(t, "photos")
	ctx := t.Context()
	now := time.Now().UTC()
	require.NoError(t, h.st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "A", CreatedAt: now}))
	require.NoError(t, h.st.People().Create(ctx, core.Person{ID: "per_root", AccountID: "acc_a", Name: "Root",
		Role: core.RoleOwner, Superadmin: true, CreatedAt: now}))

	var out bytes.Buffer
	require.NoError(t, adminsock.NewClient(h.socket).Run(ctx, "reset-access", nil, nil, &out))
	assert.NotContains(t, out.String(), "legacy")
	var detail map[string]string
	for _, e := range h.st.AuditEntries() {
		if e.Action == "admin.reset-access" {
			detail = e.Detail
		}
	}
	require.NotNil(t, detail)
	assert.NotContains(t, detail, "legacy_keys")
}

func TestInviter(t *testing.T) {
	st := admintest.NewStore()
	a, err := auth.New(auth.Options{Site: core.Site{PublicURL: publicURL, ClientIP: core.ClientIPRemote}, Brand: Brand,
		Store: st})
	require.NoError(t, err)
	require.NoError(t, st.Accounts().Create(t.Context(), core.Account{ID: "acc_a", Name: "A"}))
	inv, err := Inviter(a).IssueInvite(t.Context(), core.InviteMember, "acc_a", "Bob", "per_root")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(inv.URL, publicURL+"/join#t="), inv.URL)
	inv, err = Inviter(a).IssueInviteIn(t.Context(), st, core.InviteMember, "acc_a", "Babcia", "per_root")
	require.NoError(t, err)
	assert.NotEmpty(t, inv.ID)
}

// TestNativeAppRegisters: the hub declares MemoApp to its OAuth server (FH_NATIVE_APPS), so MemoApp registers
// by DCR with its loopback callback and its client is the assistant "app:memoapp"; an app the hub does not
// declare cannot.
func TestNativeAppRegisters(t *testing.T) {
	h := newHub(t)
	register := func(softwareID string) *httptest.ResponseRecorder {
		body := `{"redirect_uris":["http://127.0.0.1/oauth/callback"],"token_endpoint_auth_method":"none",` +
			`"grant_types":["authorization_code","refresh_token"],"response_types":["code"],` +
			`"client_name":"MemoApp on the Mac","software_id":"` + softwareID + `"}`
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		h.engine.ServeHTTP(rec, req)
		return rec
	}
	rec := register("memoapp")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var out struct {
		ClientID string `json:"client_id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	cl, err := h.st.OAuth().GetClient(t.Context(), core.ClientID(out.ClientID))
	require.NoError(t, err)
	assert.Equal(t, core.Assistant("app:memoapp"), cl.Assistant)
	id, ok := core.AppIDOf(cl.Assistant)
	assert.True(t, ok)
	assert.Equal(t, "memoapp", id)

	assert.Equal(t, http.StatusBadRequest, register("desk").Code, "an app the hub does not declare")
}

// TestHubAPINames: every first segment of the hub's own /api routes is a name contract.Validate keeps from the ids of
// modules with an app API, whose route is /api/<id>/... (the gateway's).
func TestHubAPINames(t *testing.T) {
	h := newHub(t)
	seen := map[string]bool{}
	for _, r := range h.engine.Routes() {
		rest, ok := strings.CutPrefix(r.Path, "/api/")
		if !ok {
			continue
		}
		if name, _, _ := strings.Cut(rest, "/"); !strings.HasPrefix(name, ":") {
			seen[name] = true // a wildcard is a module's
		}
	}
	require.NotEmpty(t, seen)
	for name := range seen {
		assert.True(t, contract.IsHubAPIName(name), "/api/%s/... is the hub's: add %q to contract's hubAPINames", name, name)
	}
}
