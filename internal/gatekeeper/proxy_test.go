package gatekeeper

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/auth"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
)

// TestProxyModeLimitsHold: in proxy mode, behind a proxy that adds an X-Forwarded-For line of its own (as
// HAProxy's option forwardfor does), a client that sends lines of its own is still the address the proxy appended. So
// the per-address limit on sign-in begins (30 a minute) holds whatever the client writes.
func TestProxyModeLimitsHold(t *testing.T) {
	st := admintest.NewStore()
	site := core.Site{PublicURL: publicURL, ClientIP: core.ClientIPForwarded}
	a, err := auth.New(auth.Options{Site: site, Brand: Brand, Store: st, NativeSessions: true, DeviceLinks: true, AppConnect: true})
	require.NoError(t, err)
	routes, err := httpx.Mount(a, AuthRoutes...)
	require.NoError(t, err)
	engine := httpx.NewEngine([]core.RouteRegistrar{routes}, site,
		httpx.Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.230.0.0/24")}}, a, zap.NewNop())
	begin := func(client ...string) int {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/auth/login/begin",
			strings.NewReader("{}"))
		req.RemoteAddr = "10.230.0.1:40000" // the proxy, through the Docker gateway of fh-edge
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(Brand.CSRFHeader, "1")
		req.Header.Set("Origin", publicURL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		for _, l := range client {
			req.Header.Add("X-Forwarded-For", l)
		}
		req.Header.Add("X-Forwarded-For", "198.51.100.7") // the line the proxy adds
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec.Code
	}
	codes := map[int]int{}
	for i := range 100 {
		switch i % 3 {
		case 0:
			codes[begin()]++
		case 1:
			codes[begin(fmt.Sprintf("192.0.2.%d", i))]++
		default:
			codes[begin(fmt.Sprintf("x%d", i), fmt.Sprintf("192.0.2.%d, 203.0.113.%d", i, i))]++
		}
	}
	assert.InDelta(t, 30, codes[http.StatusOK], 1, "%v", codes)
	assert.Equal(t, 100, codes[http.StatusOK]+codes[http.StatusTooManyRequests], "%v", codes)
}
