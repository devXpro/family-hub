package admin_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/zap"

	gkstore "github.com/devXpro/mcp-gatekeeper/store"

	"github.com/devXpro/family-hub/internal/admin"
	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/bundle"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/people"
)

// TestModule wires the fx modules with the gatekeeper's real auth, OAuth server and people service, and revokes a
// connection through the real (*oauth.Server).RevokeGrant.
func TestModule(t *testing.T) {
	st := admintest.NewStore()
	dir, err := os.MkdirTemp("/tmp", "fh-admin-") // the admin socket's path must fit in 103 bytes
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	var routes []core.RouteRegistrar
	app := fxtest.New(t,
		fx.Supply(coreSite(), zap.NewNop(), config.AdminSock{Path: filepath.Join(dir, "admin.sock")}),
		fx.Provide(
			func() core.Store { return st },
			func() gkstore.Store { return st },
			func() core.Deployer { return admintest.NewDeployer() },
			func() core.ModuleCaller { return admintest.NewCaller() },
		),
		gatekeeper.Module, modules.Module, bundle.Module, people.Module, alerts.Module, admin.Module,
		fx.Invoke(fx.Annotate(func(rs []core.RouteRegistrar) { routes = rs }, fx.ParamTags(`group:"routes"`))),
	)
	app.RequireStart()
	defer app.RequireStop()

	engine := gin.New()
	for _, r := range routes {
		r.RegisterRoutes(engine)
	}
	e := &env{t: t, st: st, engine: engine}
	acc, owner := e.account("Kowalscy", "Alice", false)
	tok := e.session(owner, false)
	w := e.do(http.MethodGet, "/api/account", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	g := e.grant(owner, core.AssistantChatGPT)
	w = e.do(http.MethodDelete, "/api/account/connections/"+string(g.ID), nil, tok)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	got, err := st.OAuth().GetGrant(t.Context(), g.ID)
	require.NoError(t, err)
	assert.NotNil(t, got.RevokedAt)
	assert.Contains(t, e.auditActions(acc.ID), "oauth.grant.revoke")

	// The admin routes exist (a member of no superadmin gets forbidden, not a 404).
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/admin/modules", nil)
	r.AddCookie(&http.Cookie{Name: gatekeeper.Brand.SessionCookie, Value: tok, Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode})
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, r)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}
