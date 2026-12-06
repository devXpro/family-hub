package gateway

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

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
)

func TestModuleProvidesTheRoutesAndTheCaller(t *testing.T) {
	keys, err := identity.Open(t.TempDir(), zap.NewNop(), nil)
	require.NoError(t, err)
	t.Cleanup(keys.Close)
	store := fakeStore{people: &fakePeople{}, grants: newFakeGrants()}

	var got struct {
		routes []core.RouteRegistrar
		caller core.ModuleCaller
	}
	type params struct {
		fx.In
		Routes []core.RouteRegistrar `group:"routes"`
		Caller core.ModuleCaller
	}
	dataDir := t.TempDir()
	app := fxtest.New(t,
		fx.Supply(core.Site{PublicURL: hubURL, ClientIP: core.ClientIPCloudflare}, zap.NewNop(),
			identity.Config{DataDir: dataDir}, testApps),
		fx.Provide(
			func() core.Signer { return keys },
			func() core.TokenValidator { return &fakeTokens{} },
			func() core.ModuleRegistry { return newFakeRegistry() },
			func() core.Store { return store },
		),
		Module,
		fx.Invoke(func(p params) { got.routes, got.caller = p.Routes, p.Caller }),
	)
	app.RequireStart()
	defer app.RequireStop()

	st, err := os.Stat(filepath.Join(dataDir, "keys", SessionKeyFile))
	require.NoError(t, err, "the session key is made with the graph")
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())

	require.Len(t, got.routes, 1)
	assert.IsType(t, &Gateway{}, got.routes[0])
	assert.IsType(t, &Caller{}, got.caller)

	engine := gin.New()
	got.routes[0].RegisterRoutes(engine)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp/hello", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code, "the registry knows no module")
}
