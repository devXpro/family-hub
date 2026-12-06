package httpx

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/mcp-gatekeeper/httpsec"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

var site = core.Site{PublicURL: "https://hub.example.com", RPID: "hub.example.com", ClientIP: core.ClientIPCloudflare}

// probe is a registrar with the routes the tests need.
type probe struct {
	stream chan string // the SSE handler writes each value as an event and flushes
}

func (p probe) RegisterRoutes(r *gin.Engine) {
	r.GET("/oauth/authorize", func(c *gin.Context) { c.Status(http.StatusFound) })
	r.GET("/api/oauth/txn/:txn", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/panic", func(*gin.Context) { panic("boom") })
	r.GET("/abort", func(*gin.Context) { panic(http.ErrAbortHandler) })
	r.POST("/echo", func(c *gin.Context) {
		b, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.Status(http.StatusRequestEntityTooLarge)
			return
		}
		c.String(http.StatusOK, "%d", len(b))
	})
	r.GET("/mcp/sse", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Status(http.StatusOK)
		c.Writer.Flush() // the headers go out at once, as the gateway's do
		for v := range p.stream {
			_, _ = io.WriteString(c.Writer, "data: "+v+"\n\n")
			c.Writer.Flush()
		}
	})
}

// edge is the trusted-proxy range of the tests: httptest requests come from 192.0.2.1.
var edge = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}

func newEngine(t *testing.T) (*gin.Engine, *observer.ObservedLogs, probe) {
	t.Helper()
	return newEngineWith(t, Config{TrustedProxies: edge})
}

func newEngineWith(t *testing.T, cfg Config) (*gin.Engine, *observer.ObservedLogs, probe) {
	t.Helper()
	obs, logs := observer.New(zapcore.DebugLevel)
	p := probe{stream: make(chan string)}
	return NewEngine([]core.RouteRegistrar{p}, site, cfg, nil, zap.New(obs)), logs, p
}

func serve(e http.Handler, method, target string, body io.Reader, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestHealthz(t *testing.T) {
	e, logs, _ := newEngine(t)
	rec := serve(e, http.MethodGet, "/healthz", nil, nil)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"status":"ok"}`, rec.Body.String())
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, http.StatusOK, serve(e, http.MethodHead, "/healthz", nil, nil).Code)
	require.Equal(t, 2, logs.Len())
	assert.Equal(t, zapcore.DebugLevel, logs.All()[0].Level, "health checks log at debug")
	assert.Equal(t, gin.ReleaseMode, gin.Mode())
}

func TestNotFoundIsJSON(t *testing.T) {
	e, _, _ := newEngine(t)
	rec := serve(e, http.MethodGet, "/nope", nil, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.JSONEq(t, `{"error":"not_found","message":"no such route"}`, rec.Body.String())
}

// Every answer of the hub, its own JSON errors and the refusals of the middlewares included, says nosniff.
func TestNoSniffOnEveryAnswer(t *testing.T) {
	cfg := Config{
		TrustedProxies: edge,
		ModulePool:     []netip.Prefix{netip.MustParsePrefix("10.231.0.0/16")},
	}
	e, _, _ := newEngineWith(t, cfg)
	for _, tt := range []struct{ name, path string }{
		{"healthz", "/healthz"},
		{"json 404", "/nope"},
		{"recovered panic", "/panic"},
		{"a handler's own answer", "/api/oauth/txn/abc"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(e, http.MethodGet, tt.path, nil, nil)
			assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		})
	}
	t.Run("module refusal", func(t *testing.T) {
		rec := fromPeer(e, "10.231.4.2:4000", nil)
		require.Equal(t, http.StatusForbidden, rec.Code)
		assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	})
}

func TestRequestLogKeepsNoSecrets(t *testing.T) {
	e, logs, _ := newEngine(t)
	h := http.Header{
		"Authorization":    {"Bearer tok-secret"},
		"Cookie":           {"__Host-fh_session=cookie-secret"},
		"Cf-Connecting-Ip": {"198.51.100.7"},
	}
	serve(e, http.MethodGet, "/oauth/authorize?code=code-secret&state=state-secret", nil, h)
	serve(e, http.MethodGet, "/consent?txn=txn-secret", nil, h)
	serve(e, http.MethodGet, "/api/oauth/txn/path-secret", nil, h)
	require.Equal(t, 3, logs.Len())
	first := logs.All()[0].ContextMap()
	assert.Equal(t, "/oauth/authorize", first["route"])
	assert.EqualValues(t, http.StatusFound, first["status"])
	assert.Equal(t, "198.51.100.7", first["ip"])
	for _, l := range logs.All() {
		var b strings.Builder
		b.WriteString(l.Message)
		for k, v := range l.ContextMap() {
			fmt.Fprintf(&b, " %s=%v", k, v)
		}
		for _, s := range []string{"tok-secret", "cookie-secret", "code-secret", "state-secret", "txn-secret", "path-secret", "?"} {
			assert.NotContains(t, b.String(), s)
		}
	}
}

func TestRecovery(t *testing.T) {
	e, logs, _ := newEngine(t)
	rec := serve(e, http.MethodGet, "/panic", nil, nil)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.JSONEq(t, `{"error":"internal","message":"internal error"}`, rec.Body.String())
	panics := logs.FilterMessage("panic").All()
	require.Len(t, panics, 1)
	assert.Equal(t, "boom", panics[0].ContextMap()["panic"])
	assert.Len(t, logs.FilterMessage("request").FilterField(zap.Int("status", 500)).All(), 1)

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() { serve(e, http.MethodGet, "/abort", nil, nil) },
		"an intended abort is not swallowed")
}

func TestBodyLimit(t *testing.T) {
	e, _, _ := newEngine(t)
	ok := serve(e, http.MethodPost, "/echo", strings.NewReader(strings.Repeat("a", contract.MaxBodyBytes+1)), nil)
	assert.Equal(t, http.StatusOK, ok.Code, "the gateway must see a body just above its own cap")
	assert.Equal(t, "1048577", ok.Body.String())

	big := serve(e, http.MethodPost, "/echo", strings.NewReader(strings.Repeat("a", MaxBody+1)), nil)
	assert.Equal(t, http.StatusRequestEntityTooLarge, big.Code)
	assert.JSONEq(t, `{"error":"invalid","message":"request body too large"}`, big.Body.String())

	// A body without a length is cut while it is read.
	req := httptest.NewRequest(http.MethodPost, "/echo", io.NopCloser(strings.NewReader(strings.Repeat("a", MaxBody+1))))
	req.ContentLength = -1
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
}

// TestServerStreams runs the real server and reads an SSE event before the handler has finished: nothing buffers,
// the gatekeeper's middlewares included.
func TestServerStreams(t *testing.T) {
	e, _, p := newEngine(t)
	s, err := httpsec.NewServer(httpsec.ServerOptions{Listen: "127.0.0.1:0", Handler: e})
	require.NoError(t, err)
	require.NoError(t, s.Start(t.Context()))

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+s.Addr().String()+"/mcp/sse", nil)
	require.NoError(t, err)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Empty(t, resp.Header.Get("Content-Encoding"), "no compression")
	rd := bufio.NewReader(resp.Body)
	for _, v := range []string{"one", "two"} {
		p.stream <- v
		line, err := rd.ReadString('\n')
		require.NoError(t, err)
		assert.Equal(t, "data: "+v+"\n", line)
		_, _ = rd.ReadString('\n')
	}
	close(p.stream)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, s.Stop(ctx))
}

func TestModule(t *testing.T) {
	var e *gin.Engine
	app := fxtest.New(t,
		fx.Supply(site, zap.NewNop(), Config{Listen: "127.0.0.1:0"}),
		fx.Provide(func() core.Sessions { return fakeSessions{} }),
		fx.Provide(fx.Annotate(func() core.RouteRegistrar { return probe{} }, fx.ResultTags(`group:"routes"`))),
		Module, Serve,
		fx.Populate(&e),
	)
	app.RequireStart()
	assert.Equal(t, http.StatusFound, serve(e, http.MethodGet, "/oauth/authorize", nil, nil).Code)
	app.RequireStop()
}

// whoAmI makes a route that echoes the client address core.ClientIP finds and the raw proxy headers.
type whoAmI struct{ mode core.ClientIPMode }

func (w whoAmI) RegisterRoutes(r *gin.Engine) {
	r.GET("/whoami", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"ip": core.ClientIP(c.Request, w.mode),
			"cf": c.GetHeader("CF-Connecting-IP"), "xff": c.GetHeader("X-Forwarded-For"),
		})
	})
}

func fromPeer(e http.Handler, remote string, h http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/whoami", nil)
	req.RemoteAddr = remote
	for k, v := range h {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestPeerGuard(t *testing.T) {
	cfg := Config{
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.230.0.0/24"), netip.MustParsePrefix("fd00:1::/64")},
		ModulePool:     []netip.Prefix{netip.MustParsePrefix("10.231.0.0/16")},
	}
	forged := http.Header{"Cf-Connecting-Ip": {"203.0.113.9"}, "X-Forwarded-For": {"203.0.113.8"}}
	tests := []struct {
		name   string
		mode   core.ClientIPMode
		remote string
		status int
		ip     string // the client address the handler sees
		cf     string
		xff    string
	}{
		{"cloudflared is believed", core.ClientIPCloudflare, "10.230.0.5:4000", 200, "203.0.113.9", "203.0.113.9", "203.0.113.8"},
		{"proxy is believed", core.ClientIPForwarded, "10.230.0.1:4000", 200, "203.0.113.8", "203.0.113.9", "203.0.113.8"},
		{"ipv6 edge is believed", core.ClientIPCloudflare, "[fd00:1::7]:4000", 200, "203.0.113.9", "203.0.113.9", "203.0.113.8"},
		{"mapped edge is believed", core.ClientIPCloudflare, "[::ffff:10.230.0.5]:4000", 200, "203.0.113.9", "203.0.113.9", "203.0.113.8"},
		{"stranger loses cf header", core.ClientIPCloudflare, "198.51.100.4:4000", 200, "198.51.100.4", "", ""},
		{"stranger loses xff", core.ClientIPForwarded, "198.51.100.4:4000", 200, "198.51.100.4", "", ""},
		{"the next /24 is a stranger", core.ClientIPCloudflare, "10.230.1.5:4000", 200, "10.230.1.5", "", ""},
		{"loopback is a stranger", core.ClientIPCloudflare, "127.0.0.1:4000", 200, "127.0.0.1", "", ""},
		{"module is refused", core.ClientIPCloudflare, "10.231.4.2:4000", 403, "", "", ""},
		{"module far in the pool", core.ClientIPCloudflare, "10.231.255.254:4000", 403, "", "", ""},
		{"mapped module is refused", core.ClientIPCloudflare, "[::ffff:10.231.4.2]:4000", 403, "", "", ""},
		{"no tcp peer", core.ClientIPCloudflare, "@", 200, "@", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := NewEngine([]core.RouteRegistrar{whoAmI{tt.mode}}, site, cfg, nil, zap.NewNop())
			rec := fromPeer(e, tt.remote, forged)
			require.Equal(t, tt.status, rec.Code)
			if tt.status != http.StatusOK {
				assert.JSONEq(t, `{"error":"forbidden","message":"modules do not call the hub"}`, rec.Body.String())
				return
			}
			assert.JSONEq(t, fmt.Sprintf(`{"ip":%q,"cf":%q,"xff":%q}`, tt.ip, tt.cf, tt.xff), rec.Body.String())
		})
	}
}

// With no trusted proxies nothing is believed, and no module pool refuses nobody.
func TestPeerGuardEmptyConfig(t *testing.T) {
	e := NewEngine([]core.RouteRegistrar{whoAmI{core.ClientIPCloudflare}}, site, Config{}, nil, zap.NewNop())
	rec := fromPeer(e, "10.231.4.2:4000", http.Header{"Cf-Connecting-Ip": {"203.0.113.9"}})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"ip":"10.231.4.2","cf":"","xff":""}`, rec.Body.String())
}

// The request log shows the peer for a stranger's forged header, and the refusal of a module is logged too.
func TestPeerGuardLog(t *testing.T) {
	e, logs, _ := newEngineWith(t, Config{ModulePool: []netip.Prefix{netip.MustParsePrefix("10.231.0.0/16")}})
	fromPeer(e, "198.51.100.4:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.9"}})
	fromPeer(e, "10.231.4.2:1", http.Header{"Cf-Connecting-Ip": {"203.0.113.9"}})
	require.Equal(t, 2, logs.Len())
	first, second := logs.All()[0].ContextMap(), logs.All()[1].ContextMap()
	assert.Equal(t, "198.51.100.4", first["ip"])
	assert.EqualValues(t, http.StatusForbidden, second["status"])
	assert.Equal(t, "10.231.4.2", second["ip"])
}
