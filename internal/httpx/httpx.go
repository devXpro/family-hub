// Package httpx is the hub's HTTP front: the Gin engine every package registers its routes on, GET /healthz and the
// http.Server. The plumbing is MCP Gatekeeper's (package httpsec): its request log,
// recovery, peer guard and body limit run as the engine's middlewares, and the gatekeeper's packages, which serve
// net/http, are mounted on the engine route by route (Mount).
//
// Rules the engine keeps:
//   - Gin runs in release mode; a panic answers 500 {"error":"internal"} and is logged with its stack.
//   - The request log has the method, the route pattern (e.g. /api/oauth/txn/:txn), the status, the size, the
//     duration and the client address. It never has the raw path or the query string (they carry OAuth codes, states
//     and transaction ids), a header, a cookie or a body.
//   - The TCP peer decides what a request may claim: a peer in Config.ModulePool is
//     refused with 403 (modules never call the hub), and CF-Connecting-IP and X-Forwarded-For from a peer outside
//     Config.TrustedProxies are deleted, so core.ClientIP falls back to the peer. In proxy mode the client address
//     is the right-most hop of the header's last line, the one the trusted proxy appended (forwardedFor).
//   - Writes of the account, admin and me APIs are limited per person and per account (writeLimit).
//   - Request bodies are capped at MaxBody (above contract.MaxBodyBytes, so the gateway's own 413 still answers).
//   - A route the engine does not have, or a method it does not have on a path, is the JSON 404; a path with a
//     trailing slash too many or too few redirects, as Gin does.
//   - Nothing compresses or buffers answers: /mcp/* streams SSE, so every write reaches the client as it is flushed.
//   - The server has a ReadHeaderTimeout but no WriteTimeout, which would cut SSE streams.
package httpx

import (
	"net/http"
	"net/netip"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/httpsec"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/slogzap"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	// MaxBody caps every request body. It is above contract.MaxBodyBytes, so the gateway can answer its own 413.
	MaxBody = httpsec.MaxBody
	// ReadHeaderTimeout bounds reading a request's headers.
	ReadHeaderTimeout = httpsec.ReadHeaderTimeout
)

// The global cap must leave the gateway room to refuse a body above contract.MaxBodyBytes with its own 413.
var _ = [MaxBody - contract.MaxBodyBytes - 1]struct{}{}

// refusedModule is the message of the 403 a module's peer gets.
const refusedModule = "modules do not call the hub"

// Config is the listener.
type Config struct {
	Listen string // e.g. ":8080"
	// TrustedProxies are the peers allowed to say who the client is (CF-Connecting-IP, X-Forwarded-For): the
	// fh-edge subnet, where cloudflared or the host's proxy reaches the hub. Nothing else is believed.
	TrustedProxies []netip.Prefix
	// ModulePool is the address pool of the module networks. A peer in it is a module, and modules never call the
	// hub: every request gets 403.
	ModulePool []netip.Prefix
}

// Module provides the *gin.Engine with every core.RouteRegistrar of the group "routes" registered. It needs
// core.Site, a Config, core.Sessions and a *zap.Logger. Serve listens on it.
var Module = fx.Module("httpx",
	fx.Provide(fx.Annotate(NewEngine, fx.ParamTags(`group:"routes"`))),
)

// Serve serves the engine on Config.Listen from start to stop. It needs a Config.
var Serve = fx.Invoke(func(lc fx.Lifecycle, cfg Config, e *gin.Engine, log *zap.Logger) error {
	s, err := httpsec.NewServer(httpsec.ServerOptions{Listen: cfg.Listen, Handler: e,
		Logger: slogzap.New(log.Named("http"))})
	if err != nil {
		return err
	}
	lc.Append(fx.Hook{OnStart: s.Start, OnStop: s.Stop})
	return nil
})

// NewEngine returns the hub's engine with the middlewares, /healthz and every registrar's routes. sessions limits the
// writes of signed-in people; nil (tests) leaves them unlimited.
func NewEngine(routes []core.RouteRegistrar, site core.Site, cfg Config, sessions core.Sessions,
	log *zap.Logger) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	if log == nil {
		log = zap.NewNop()
	}
	l := slogzap.New(log.Named("http"))
	r := gin.New()
	// The client address is core.ClientIP's business; Gin's own guess is never used.
	_ = r.SetTrustedProxies(nil)
	r.Use(noSniff, Middleware(httpsec.RequestLog(l, site.ClientIP)), routePattern, Middleware(httpsec.Recover(l)),
		Middleware(httpsec.PeerGuard(httpsec.PeerOptions{Trusted: cfg.TrustedProxies, Refused: cfg.ModulePool,
			RefusedMessage: refusedModule})),
		Middleware(httpsec.BodyLimit(MaxBody)))
	if site.ClientIP == core.ClientIPForwarded {
		r.Use(forwardedFor(cfg.TrustedProxies, log))
	}
	if sessions != nil {
		r.Use(newWriteLimit(sessions).handle)
	}
	r.GET(httpsec.HealthPath, gin.WrapF(httpsec.Healthz))
	r.HEAD(httpsec.HealthPath, gin.WrapF(httpsec.Healthz))
	for _, rr := range routes {
		rr.RegisterRoutes(r)
	}
	r.NoRoute(func(c *gin.Context) { Error(c, http.StatusNotFound, httpsec.CodeNotFound, "no such route") })
	return r
}

// noSniff marks every answer, JSON errors and refusals included, as not to be content-sniffed. Handlers that set
// their own value overwrite it; the header is set before the chain runs, so a refusal from any middleware has it too.
func noSniff(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	c.Next()
}

// Error ends the request with the JSON error body of §5.2: {"error":"<code>","message":"…"}.
func Error(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": code, "message": message})
}

// routePattern names the Gin route of the request in its Pattern, which httpsec's request log and recovery read
// (e.g. /api/oauth/txn/:txn; "" for no route). A gatekeeper package's ServeMux sets its own pattern on the way, so
// the Gin route is put back when the chain returns.
func routePattern(c *gin.Context) {
	r, p := c.Request, c.FullPath()
	if p == "/" {
		p = "/{$}" // the root page; httpsec reads a bare "/" as its own catch-all
	}
	r.Pattern = p
	defer func() { r.Pattern = p }()
	c.Next()
}
