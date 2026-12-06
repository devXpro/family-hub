package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
)

// headers echoes the client address under its mode and every X-Forwarded-For line the route gets, joined by "|".
type headers struct{ mode core.ClientIPMode }

func (h headers) RegisterRoutes(r *gin.Engine) {
	r.GET("/whoami", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ip": core.ClientIP(c.Request, h.mode),
			"xff": strings.Join(c.Request.Header.Values("X-Forwarded-For"), "|"),
			"cf":  c.GetHeader("CF-Connecting-IP")})
	})
}

func proxySite() core.Site {
	s := site
	s.ClientIP = core.ClientIPForwarded
	return s
}

// lines makes a request header with each X-Forwarded-For line as its own header line.
func lines(xff ...string) http.Header { return http.Header{"X-Forwarded-For": xff} }

// TestProxyModeTakesTheProxysHop: in proxy mode the client address is the right-most hop of the last
// X-Forwarded-For line, the one the trusted proxy appended, whatever the client sent in front of it; a hop that is not
// an address counts as the proxy. The request log names the same address.
func TestProxyModeTakesTheProxysHop(t *testing.T) {
	const proxy = "192.0.2.1:40000"
	for _, tt := range []struct {
		name   string
		remote string
		h      http.Header
		ip     string
		xff    string
	}{
		{"one hop", proxy, lines("203.0.113.7"), "203.0.113.7", "203.0.113.7"},
		{"appended to the client's header", proxy, lines("198.51.100.66, 203.0.113.7"), "203.0.113.7", "203.0.113.7"},
		{"a line of the proxy's own", proxy, lines("198.51.100.66", "203.0.113.7"), "203.0.113.7", "203.0.113.7"},
		{"several hops in each line", proxy, lines("198.51.100.66, 198.51.100.67", "198.51.100.68,203.0.113.7"),
			"203.0.113.7", "203.0.113.7"},
		{"a port", proxy, lines("203.0.113.7:4000"), "203.0.113.7", "203.0.113.7"},
		{"ipv6", proxy, lines("2001:db8::7"), "2001:db8::7", "2001:db8::7"},
		{"ipv6 with a port", proxy, lines("[2001:db8::7]:4000"), "2001:db8::7", "2001:db8::7"},
		{"mapped ipv4", proxy, lines("::ffff:203.0.113.7"), "203.0.113.7", "203.0.113.7"},
		{"not an address", proxy, lines("203.0.113.7", "x17"), "192.0.2.1", ""},
		{"an empty last hop", proxy, lines("203.0.113.7,"), "192.0.2.1", ""},
		{"a stranger's header", "198.51.100.4:40000", lines("203.0.113.7"), "198.51.100.4", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			obs, logs := observer.New(zapcore.DebugLevel)
			e := NewEngine([]core.RouteRegistrar{headers{core.ClientIPForwarded}}, proxySite(),
				Config{TrustedProxies: edge}, nil, zap.New(obs))
			rec := fromPeer(e, tt.remote, tt.h)
			require.Equal(t, http.StatusOK, rec.Code)
			assert.JSONEq(t, `{"ip":"`+tt.ip+`","xff":"`+tt.xff+`","cf":""}`, rec.Body.String())
			requests := logs.FilterMessage("request").All()
			require.Len(t, requests, 1)
			assert.Equal(t, tt.ip, requests[0].ContextMap()["ip"])
		})
	}
}

// TestProxyModeWithoutTheHeader: a request from the proxy without X-Forwarded-For counts as the proxy, and the hub
// says so once; health checks are not counted as such.
func TestProxyModeWithoutTheHeader(t *testing.T) {
	obs, logs := observer.New(zapcore.WarnLevel)
	e := NewEngine([]core.RouteRegistrar{headers{core.ClientIPForwarded}}, proxySite(), Config{TrustedProxies: edge},
		nil, zap.New(obs))
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.RemoteAddr = "192.0.2.1:40000"
	e.ServeHTTP(httptest.NewRecorder(), req)
	assert.Zero(t, logs.Len(), "a health check without the header is expected")
	for range 3 {
		rec := fromPeer(e, "192.0.2.1:40000", nil)
		assert.JSONEq(t, `{"ip":"192.0.2.1","xff":"","cf":""}`, rec.Body.String())
	}
	fromPeer(e, "198.51.100.4:40000", nil)
	require.Equal(t, 1, logs.FilterMessageSnippet("without X-Forwarded-For").Len())
}

// TestTunnelModeKeepsTheHeaders: with cloudflared (and with no proxy) the hub leaves X-Forwarded-For as it came, as
// before the proxy mode: the client address is CF-Connecting-IP's.
func TestTunnelModeKeepsTheHeaders(t *testing.T) {
	for _, mode := range []core.ClientIPMode{core.ClientIPCloudflare, core.ClientIPRemote} {
		s := site
		s.ClientIP = mode
		e := NewEngine([]core.RouteRegistrar{headers{core.ClientIPCloudflare}}, s, Config{TrustedProxies: edge}, nil,
			zap.NewNop())
		h := lines("198.51.100.66", "x17")
		h.Set("Cf-Connecting-Ip", "203.0.113.7")
		rec := fromPeer(e, "192.0.2.1:40000", h)
		assert.JSONEq(t, `{"ip":"203.0.113.7","xff":"198.51.100.66|x17","cf":"203.0.113.7"}`, rec.Body.String(),
			string(mode))
	}
}
