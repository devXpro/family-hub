//go:build integration

package e2e

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
)

// TestEndToEndAndroidFCMFromRelay: on a hub that names an Android app, the discovery document's fcm follows the
// relay of Android pushes: FH_PUSH_RELAY's, an APNs-only relay that lists no FCM app (as push.devxpro.net), takes it
// out once the hub has read its GET /v1/info, and the rest of the document stays as it was.
func TestEndToEndAndroidFCMFromRelay(t *testing.T) {
	relay := &fakeRelay{t: t}
	relaySrv := httptest.NewServer(relay)
	t.Cleanup(relaySrv.Close)
	dep := admintest.NewDeployer()
	h := startHubWith(t, map[string]string{
		"FH_PUSH_RELAY":  relaySrv.URL,
		"FH_APP_BUNDLES": "ios:" + ringBundle + ",android:" + androidApp,
	}, fx.Decorate(func(core.Deployer) core.Deployer { return dep }), func(*hub, config.Config) {})
	require.Eventually(t, func() bool {
		relay.mu.Lock()
		defer relay.mu.Unlock()
		return relay.infoReads > 0
	}, 30*time.Second, 50*time.Millisecond, "the hub reads the relay's info at its start")
	phone := h.appClient()
	var doc string
	require.Eventually(t, func() bool {
		code, raw := phone.do(http.MethodGet, "/.well-known/family-hub", nil)
		doc = string(raw)
		return code == http.StatusOK && !strings.Contains(doc, `"fcm"`)
	}, 10*time.Second, 50*time.Millisecond, "fcm left out: %s", doc)
	assert.Contains(t, doc, `"push":true`)
	assert.Contains(t, doc, `"confirm":true,"live":true}`)
	assert.Empty(t, relay.pushes())
}
