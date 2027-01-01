//go:build integration

package e2e

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/wellknown"
)

// TestEndToEndAppLinks: a hub configured for the iPhone app, over TLS through the real graph, answers the
// apple-app-site-association at once (no redirect, JSON), puts the app links and the Smart App Banner into the SPA's
// page, and serves the whole discovery document: the hub's part and the gatekeeper's, with every native feature on.
func TestEndToEndAppLinks(t *testing.T) {
	dep := admintest.NewDeployer()
	h := startHubWith(t, map[string]string{
		"FH_APPLE_APP_IDS": "ABCDE12345.com.example.familyhub",
		"FH_APP_SCHEME":    "familyhub",
		"FH_APP_STORE_URL": "https://apps.apple.com/app/id1234567890",
		"FH_APP_NAME":      "Family Hub AI",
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
		`<meta name="apple-itunes-app" content="app-id=1234567890" />`+
		`<meta name="fh-app-name" content="Family Hub AI" /></head>`)

	code, header, body = b.do(http.MethodGet, "/.well-known/family-hub", nil)
	require.Equal(t, http.StatusOK, code, "%s", body)
	assert.Equal(t, "application/json", header.Get("Content-Type"))
	assert.Equal(t, "no-store", header.Get("Cache-Control"))
	assert.JSONEq(t, `{
		"name": "Family Hub",
		"version": "`+wellknown.Version+`",
		"api_level": 1,
		"gatekeeper": {
			"native_level": 1,
			"public_url": "`+h.url+`",
			"rp_id": "`+hubHost+`",
			"csrf_header": "X-Family-Hub",
			"session_scheme": "Session",
			"native_sessions": true,
			"device_links": true,
			"recovery": true,
			"app_connect": true,
			"app_attest": true
		},
		"app": {"scheme": "familyhub", "app_store_url": "https://apps.apple.com/app/id1234567890"},
		"push": true,
		"watch_alerts": true,
		"tab_pins": true,
		"tab_pages": true,
		"tab_etag": true,
		"tab_pages_batch": true,
		"tab_action_page": true,
		"form_fields": ["textarea", "emoji", "choice", "people"],
		"confirm": true,
		"live": true
	}`, string(body))
}

// TestEndToEndAppLinksByDefault: a hub with no app settings at all serves the official app: its scheme and name in
// the page and the scheme in the discovery document, so the App Store app connects to it; no association file and no
// App Store banner. FH_APP_SCHEME=off and FH_APP_NAME=off turn it off.
func TestEndToEndAppLinksByDefault(t *testing.T) {
	for _, tt := range []struct {
		name string
		env  map[string]string
		meta string
		app  string
	}{
		{"unset", nil, `<meta name="fh-app-scheme" content="familyhub" />` +
			`<meta name="fh-app-name" content="Family Hub AI" /></head>`, `{"scheme":"familyhub","app_store_url":null}`},
		{"off", map[string]string{"FH_APP_SCHEME": "off", "FH_APP_NAME": "off"}, "", `null`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dep := admintest.NewDeployer()
			h := startHubWith(t, tt.env, fx.Decorate(func(core.Deployer) core.Deployer { return dep }),
				func(*hub, config.Config) {})
			b := h.browser()
			code, _, body := b.do(http.MethodGet, "/.well-known/apple-app-site-association", nil)
			assert.Equal(t, http.StatusNotFound, code, "%s", body)
			code, _, body = b.do(http.MethodGet, "/join", nil)
			require.Equal(t, http.StatusOK, code, "the SPA is built (make web) before the e2e tests")
			assert.NotContains(t, string(body), "apple-itunes-app")
			if tt.meta != "" {
				assert.Contains(t, string(body), tt.meta)
			} else {
				assert.NotContains(t, string(body), `<meta name="fh-app-`)
			}
			var doc map[string]json.RawMessage
			b.json(http.MethodGet, "/.well-known/family-hub", nil, http.StatusOK, &doc)
			assert.JSONEq(t, tt.app, string(doc["app"]))
		})
	}
}
