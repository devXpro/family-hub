package wellknown

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDiscoveryFCMServed: with FCMServed, a hub that serves an Android app says fcm only while it answers true (the
// Android app's relay lists the app, or has not answered yet), and the rest of the document stays as it is; a hub
// without an Android app, or with pushes off, never asks it and serves the document it always did.
func TestDiscoveryFCMServed(t *testing.T) {
	served := true
	asked := 0
	fcmServed := func() bool { asked++; return served }
	base := Options{Name: "Family Hub", Links: links, Gatekeeper: gkPart, Push: true, FCM: true}
	static := do(routes(t, base), http.MethodGet, DiscoveryPath).Body.String()
	o := base
	o.FCMServed = fcmServed
	h := routes(t, o)
	rec := do(h, http.MethodGet, DiscoveryPath)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, static, rec.Body.String())
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	served = false
	rec = do(h, http.MethodGet, DiscoveryPath)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, strings.Replace(static, `,"fcm":true`, "", 1), rec.Body.String())
	served = true
	assert.Equal(t, static, do(h, http.MethodGet, DiscoveryPath).Body.String())
	assert.Equal(t, 3, asked)
	notServed(t, do(h, http.MethodPost, DiscoveryPath))

	for _, o := range []Options{
		{Name: "Family Hub", Links: links, Gatekeeper: gkPart, Push: true},
		{Name: "Family Hub", Links: links, Gatekeeper: gkPart, FCM: true},
	} {
		want := do(routes(t, o), http.MethodGet, DiscoveryPath).Body.String()
		o.FCMServed = fcmServed
		assert.Equal(t, want, do(routes(t, o), http.MethodGet, DiscoveryPath).Body.String())
		assert.NotContains(t, want, `"fcm"`)
	}
	assert.Equal(t, 3, asked, "never asked without fcm")
}
