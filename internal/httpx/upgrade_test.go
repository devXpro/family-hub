package httpx

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	gkpeople "github.com/devXpro/mcp-gatekeeper/people"

	"github.com/devXpro/mcp-gatekeeper/httpsec"

	"github.com/devXpro/family-hub/internal/core"
)

// upgradeProbe serves a WebSocket that echoes, behind the middlewares an account route has (internal/live's viewer
// route): the gatekeeper's NoStore and a sign-in check, both run through Middleware, and an event stream next to it.
type upgradeProbe struct {
	stream chan string
}

func (p upgradeProbe) RegisterRoutes(r *gin.Engine) {
	r.GET("/api/account/modules/:id/live/:session", Middleware(gkpeople.NoStore), Middleware(fakeSessions{}.RequireViewer),
		func(c *gin.Context) {
			conn, err := websocket.Accept(c.Writer, c.Request, nil)
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			conn.SetReadLimit(4 << 20)
			ctx := context.Background()
			for {
				typ, msg, err := conn.Read(ctx)
				if err != nil {
					return
				}
				if err := conn.Write(ctx, typ, msg); err != nil {
					return
				}
			}
		})
	r.GET("/mcp/sse", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Status(http.StatusOK)
		c.Writer.Flush()
		for v := range p.stream {
			_, _ = io.WriteString(c.Writer, "data: "+v+"\n\n")
			c.Writer.Flush()
		}
	})
}

// TestServerUpgrades: a WebSocket upgrade passes every middleware of the engine (the request log's and the
// recovery's recorders, the peer guard, the body limit, proxy mode's client address, the write limit) and the
// gatekeeper's middlewares run through Middleware: each writer on the way hands the connection over (http.Hijacker,
// reached directly or through Unwrap). The request log records the 101, and the event stream next to it still flushes
// every event at once: nothing of the HTTP and SSE paths changed.
func TestServerUpgrades(t *testing.T) {
	obs, logs := observer.New(zapcore.DebugLevel)
	p := upgradeProbe{stream: make(chan string)}
	forwarded := core.Site{PublicURL: site.PublicURL, RPID: site.RPID, ClientIP: core.ClientIPForwarded}
	e := NewEngine([]core.RouteRegistrar{p}, forwarded, Config{TrustedProxies: edge}, fakeSessions{}, zap.New(obs))
	s, err := httpsec.NewServer(httpsec.ServerOptions{Listen: "127.0.0.1:0", Handler: e})
	require.NoError(t, err)
	require.NoError(t, s.Start(t.Context()))
	base := "http://" + s.Addr().String()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, base+"/api/account/modules/notes/live/l-0123456789abcdef",
		&websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {"fh=per_alice@acc_a"}}})
	require.NoError(t, err)
	if resp.Body != nil {
		_ = resp.Body.Close() // coder/websocket keeps none; closed for the linter's sake
	}
	assert.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"), "the account route's headers come with the 101")
	assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
	for _, msg := range []string{"one", "two"} {
		require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(msg)))
		typ, got, err := conn.Read(ctx)
		require.NoError(t, err)
		assert.Equal(t, websocket.MessageText, typ)
		assert.Equal(t, msg, string(got))
	}
	big := make([]byte, MaxBody+1<<20)
	require.NoError(t, conn.Write(ctx, websocket.MessageBinary, big))
	conn.SetReadLimit(4 << 20)
	_, got, err := conn.Read(ctx)
	require.NoError(t, err)
	assert.Len(t, got, len(big), "past the body limit of a request: the connection is no request any more")

	// The event stream next to it flushes as before.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/mcp/sse", nil)
	require.NoError(t, err)
	sse, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = sse.Body.Close() }()
	rd := bufio.NewReader(sse.Body)
	p.stream <- "ping"
	line, err := rd.ReadString('\n')
	require.NoError(t, err)
	assert.Equal(t, "data: ping\n", line)
	close(p.stream)

	require.NoError(t, conn.Close(websocket.StatusNormalClosure, ""))
	require.Eventually(t, func() bool {
		for _, l := range logs.FilterMessage("request").All() {
			m := l.ContextMap()
			if m["route"] == "/api/account/modules/:id/live/:session" && m["status"] == int64(http.StatusSwitchingProtocols) {
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond, "the request log records the upgrade")

	stop, cancelStop := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelStop()
	require.NoError(t, s.Stop(stop))
}
