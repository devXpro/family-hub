//go:build integration

package e2e

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
)

// TestEndToEndAppLinks: a hub configured for the iPhone app, over TLS through the real graph, answers the
// apple-app-site-association at once (no redirect, JSON), puts the app links and the Smart App Banner into the SPA's
// page, and serves no discovery document before the gatekeeper's part exists.
func TestEndToEndAppLinks(t *testing.T) {
	dep := admintest.NewDeployer()
	h := startHubWith(t, map[string]string{
		"FH_APPLE_APP_IDS": "ABCDE12345.com.example.familyhub",
		"FH_APP_SCHEME":    "familyhub",
		"FH_APP_STORE_URL": "https://apps.apple.com/app/id1234567890",
	}, fx.Decorate(func(core.Deployer) core.Deployer { return dep }), func(*hub, config.Config) {})
	b := h.browser() // follows no redirect

	code, header, body := b.do(http.MethodGet, "/.well-known/apple-app-site-association", nil)
	require.Equal(t, http.StatusOK, code, "%s", body)
	assert.Equal(t, "application/json", header.Get("Content-Type"))
	assert.JSONEq(t, `{"applinks":{"details":[{"appIDs":["ABCDE12345.com.example.familyhub"],
		"components":[{"/":"/join","comment":"invites, device links and recovery links"}]}]},
		"webcredentials":{"apps":["ABCDE12345.com.example.familyhub"]}}`, string(body))

	code, _, body = b.do(http.MethodGet, "/join", nil)
	require.Equal(t, http.StatusOK, code, "the SPA is built (make web) before the e2e tests")
	assert.Contains(t, string(body), `<meta name="fh-app-scheme" content="familyhub" />`+
		`<meta name="fh-app-store-url" content="https://apps.apple.com/app/id1234567890" />`+
		`<meta name="apple-itunes-app" content="app-id=1234567890" /></head>`)

	code, _, _ = b.do(http.MethodGet, "/.well-known/family-hub", nil)
	assert.Equal(t, http.StatusNotFound, code, "no half discovery document")
}
