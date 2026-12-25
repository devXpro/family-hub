// Package gateway is the hub's door to its modules:
//   - /mcp/<id>, the MCP proxy for the assistants' connectors, behind the OAuth access tokens of MCP Gatekeeper's
//     oauth: the gatekeeper's mcpguard checks the token, the person, the module switch and whether the person may use
//     the module, and keeps the limits, the header policy and the event streams; this package resolves the module,
//     binds MCP session ids to the grant and signs the module's identity;
//   - /api/<id>/…, the app API of a module with http.api, behind the OAuth access tokens of the hub's native apps,
//     checked by mcpguard as at /mcp/<id>, and its public sub-path /api/<id>/public/…, behind rate limits only, with
//     the hub's X-Hub-Public token in place of an identity (api.go);
//   - Caller, the hub's own status, setup and delete calls (core.ModuleCaller).
//
// A module never sees a caller's credentials. It gets a fresh identity JWT (X-Hub-Identity) signed for that one
// request, a request id and a short list of the caller's headers; a short list of its own headers comes back.
package gateway

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	pathpkg "path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/mcpguard"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/slogzap"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Deps are the services the gateway and the Caller work with.
type Deps struct {
	Site    core.Site
	Signer  core.Signer
	Tokens  core.TokenValidator
	Modules core.ModuleRegistry
	People  People
	Grants  Grants      // the OAuth records an open answer is re-checked against (core.OAuthStore)
	Log     *zap.Logger // nil discards
	Now     core.Clock  // nil is time.Now
	// SessionKey binds Mcp-Session-Id to the grant (LoadSessionKey). nil makes a random one, which lasts until the
	// process ends; Module always loads SessionKeyFile.
	SessionKey []byte
	// Apps are the native apps whose tokens open the app API (FH_NATIVE_APPS); with none, the app API refuses every
	// token.
	Apps core.NativeApps
	// Bundle says which modules are in each person's bundle (package bundle's Selection), which /mcp/all serves
	// (bundle.go); nil leaves the bundle out: /mcp/all is 404 and the catalog knows no resource "all".
	Bundle modules.BundleSelector
	// Audit hears what the bundle leaves out, for the admin (ActionBundleLeftOut); nil audits nothing.
	Audit Auditor
}

// Auditor appends audit entries; core.AuditStore implements it.
type Auditor interface {
	Append(ctx context.Context, e core.AuditEntry) error
}

// People finds the person behind a token; core.PersonStore implements it.
type People interface {
	Get(ctx context.Context, id core.PersonID) (core.Person, error)
}

// Options tune the proxy. The zero value is the production setting of §5.6.
type Options struct {
	// PingInterval is how long an SSE stream may stay silent before the gateway writes ": ping" into it; 0 means
	// 25 s, under Cloudflare's 100 s cut.
	PingInterval time.Duration
	// HeaderTimeout is how long a module may take to start its answer; 0 means 90 s.
	HeaderTimeout time.Duration
	// AccessRecheck is how often the access of an open answer is checked again; 0 means a minute.
	AccessRecheck time.Duration
	// Version is the hub's version, the bundle's serverInfo.version; empty is "dev".
	Version string
	// BundleCallTimeout caps a tool call of the bundle as a whole; 0 means 5 minutes. BundleIdleTimeout ends one
	// whose module sends no byte for that long; 0 means 2 minutes (bundle_relay.go).
	BundleCallTimeout, BundleIdleTimeout time.Duration
	// BundleStreamAfter is how long a tool call of the bundle waits for the module to start its answer before the
	// bundle opens its own event stream to a client that takes one, to keep the call alive; 0 means 10 s
	// (bundleRelay.await).
	BundleStreamAfter time.Duration
}

// defaultPingInterval is mcpguard's, which the bundle's own event streams keep too.
const defaultPingInterval = 25 * time.Second

const defaultHeaderTimeout = 90 * time.Second

// doorMCP is the MCP door, as the log names it.
const doorMCP = "mcp"

var (
	// moduleIDPattern is the manifest's id rule (§5.3).
	moduleIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	// segmentPattern is one plain path segment.
	segmentPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)
	// apiSegmentPattern is one plain path segment of the app API, which may hold a colon too (the hub's call ids,
	// hub:<reminder>:<run>).
	apiSegmentPattern = regexp.MustCompile(`^[A-Za-z0-9._~:-]+$`)
)

// The MCP door passes mcpguard's headers (RequestHeaders, ResponseHeaders), the app API its own (api.go), besides
// X-Hub-Identity and X-Request-Id, which the gateway sets; Mcp-Session-Id passes wrapped (sessionBinder). A module's
// Cache-Control never passes: the gateway sets its own on every answer (begin), so that no cache in front of the hub
// (Cloudflare) keeps one family's answer for the next caller of the same URL.

// Gateway serves /mcp/<id> and /api/<id>/…; it is this package's core.RouteRegistrar.
type Gateway struct {
	deps     Deps
	log      *zap.Logger
	mint     minter
	guard    *mcpguard.Guard
	proxied  *proxyClient
	sessions sessionBinder
	public   *publicLimits
	recheck  time.Duration

	// the bundle (bundle.go)
	defs               *defsCache
	views              *viewCache
	leftOutLogged      sync.Map // what warnLeftOut logged
	leftOutAudited     sync.Map // what auditLeftOut audited
	warnedMu           sync.Mutex
	warned             map[string]moduleWarning // warnModule
	bundleWriteTimeout time.Duration
	bundleCallTimeout  time.Duration
	bundleIdleTimeout  time.Duration
	bundleStreamAfter  time.Duration
	ping               time.Duration
	version            string
}

var _ core.RouteRegistrar = (*Gateway)(nil)

// New returns the gateway. Deps must name the site, the token validator, the people and the grants: the access check
// cannot run without them, and New panics, as for any other wiring mistake.
func New(d Deps, o Options) *Gateway {
	d = d.withDefaults()
	if d.Grants == nil {
		panic("gateway: Deps.Grants is not set")
	}
	if o.HeaderTimeout <= 0 {
		o.HeaderTimeout = defaultHeaderTimeout
	}
	if o.AccessRecheck <= 0 {
		o.AccessRecheck = defaultAccessRecheck
	}
	if d.SessionKey == nil {
		d.SessionKey = newSessionKey()
	}
	var people mcpguard.People // a nil People stays a nil interface, which mcpguard refuses
	if d.People != nil {
		people = d.People
	}
	catalog := modules.Catalog(d.Modules, d.Bundle) // mcpguard asks it about the switch and the person: pass it itself
	guard, err := mcpguard.New(mcpguard.Options{
		Site: d.Site, Paths: core.MCPPaths, Tokens: d.Tokens, People: people, Resources: catalog,
		PingInterval: o.PingInterval, Log: slogzap.New(d.Log), Clock: d.Now,
	})
	if err != nil {
		panic(fmt.Sprintf("gateway: %v", err))
	}
	g := &Gateway{
		deps:     d,
		log:      d.Log,
		mint:     newMinter(d),
		guard:    guard,
		proxied:  newProxyClient(o.HeaderTimeout),
		sessions: sessionBinder{key: d.SessionKey},
		public:   newPublicLimits(),
		recheck:  o.AccessRecheck,

		defs:               newDefsCache(time.Now, defsMaxEntries),
		views:              newViewCache(viewsMaxEntries),
		warned:             map[string]moduleWarning{},
		bundleWriteTimeout: defaultBundleWriteTimeout,
		bundleCallTimeout:  cmp.Or(o.BundleCallTimeout, defaultBundleCallTimeout),
		bundleIdleTimeout:  cmp.Or(o.BundleIdleTimeout, defaultBundleIdleTimeout),
		bundleStreamAfter:  cmp.Or(o.BundleStreamAfter, defaultBundleStreamAfter),
		ping:               cmp.Or(o.PingInterval, defaultPingInterval),
		version:            cmp.Or(o.Version, "dev"),
	}
	g.defs.warn = g.warnRefresh
	return g
}

func (d Deps) withDefaults() Deps {
	if d.Log == nil {
		d.Log = zap.NewNop()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return d
}

// RegisterRoutes implements core.RouteRegistrar.
func (g *Gateway) RegisterRoutes(r *gin.Engine) {
	for _, m := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		r.Handle(m, "/mcp/:id", g.serveMCP)
		r.Handle(m, "/mcp/:id/*rest", g.serveMCP)
	}
	r.Match(apiMethods, "/api/:id/*rest", g.serveAPI)
}

// Close drops the idle connections to the modules.
func (g *Gateway) Close() { g.proxied.close() }

// serveMCP is /mcp/<id>[/rest]: an assistant's MCP request with an access token for that module. The module and the
// path are the hub's to resolve (404); then mcpguard checks the token, the person, the switch and the person's access
// (401, 403), and the call goes on with the caller in the request context. A native app's token is 403 here: apps
// use /api/<id>.
func (g *Gateway) serveMCP(c *gin.Context) {
	if c.Param("id") == contract.BundleID {
		g.serveBundle(c)
		return
	}
	e := begin(c, doorMCP)
	defer g.logCall(c, e)

	mod, man, ok := g.resolve(c, e)
	if !ok {
		return
	}
	path, ok := upstreamPath(c, man.HTTP.MCP)
	if !ok {
		return
	}
	g.guard.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		c.Request = r
		info, _ := mcpguard.AccessFrom(r.Context())
		person, _ := mcpguard.PersonFrom(r.Context())
		e.account, e.person, e.client = info.AccountID, info.PersonID, string(info.Assistant)
		if info.ResourceID != mod.ID {
			// mcpguard reads the resource from the request path, the hub the module from its route: should the two
			// ever disagree (an engine that cleans paths), a grant for one module must not reach another.
			g.internal(c, e, "the access check and the route name different modules",
				fmt.Errorf("token for %q, route to %q", info.ResourceID, mod.ID))
			return
		}
		if core.IsAppClient(info.Assistant) {
			// A native app's token is for the app API only: at the MCP door it would reach every tool
			// with a client (app:<ID>) the contract does not know.
			writeError(c, http.StatusForbidden, codeForbidden, "a native app's token is for /api/"+string(mod.ID)+
				" only")
			return
		}
		if !g.unwrapSession(c, mod.ID, info.GrantID) {
			return
		}
		release, ok := g.guard.Admit(c.Writer, info.AccountID, mod.ID)
		if !ok {
			return
		}
		defer release()
		body, ok := mcpguard.ReadBody(c.Writer, c.Request)
		if !ok {
			return
		}
		e.rpc, e.tool = rpcSummary(body, man)
		if r := checkToolCalls(body, man); r != nil {
			g.refuseCall(c, e, r)
			return
		}
		g.forward(c, e, target{
			module: mod, person: person, client: string(info.Assistant), scope: contract.ScopeMCP,
			grant: info.GrantID, path: path, request: mcpguard.RequestHeaders, response: mcpguard.ResponseHeaders,
			watch: accessOf(c.Request, info),
		}, body)
	})).ServeHTTP(c.Writer, c.Request)
}

// resolve finds the module a request is for: the module named by the {id} of its path, today. Every door resolves
// here, so routing by host (school.<hub>) can slot in later. A module that does not exist or does not
// run is 404. ok is false once an answer is written.
func (g *Gateway) resolve(c *gin.Context, e *logEntry) (core.Module, contract.Manifest, bool) {
	id := c.Param("id")
	if !moduleIDPattern.MatchString(id) {
		writeError(c, http.StatusNotFound, codeNotFound, "no such module")
		return core.Module{}, contract.Manifest{}, false
	}
	e.module = core.ModuleID(id)
	m, man, err := g.deps.Modules.Get(c.Request.Context(), core.ModuleID(id))
	switch {
	case errors.Is(err, core.ErrNotFound):
		writeError(c, http.StatusNotFound, codeNotFound, "no such module")
		return core.Module{}, contract.Manifest{}, false
	case err != nil:
		g.internal(c, e, "look up the module", err)
		return core.Module{}, contract.Manifest{}, false
	case m.State != core.ModuleRunning:
		writeError(c, http.StatusNotFound, codeNotFound, "no such module")
		return core.Module{}, contract.Manifest{}, false
	}
	return m, man, true
}

// unwrapSession checks the caller's Mcp-Session-Id, if any, against the caller's grant, and puts the module's own id
// in its place. A session id the caller did not get under its own grant is 404, which tells an MCP client to start a
// new session; more than one is 400. ok is false once an answer is written.
func (g *Gateway) unwrapSession(c *gin.Context, m core.ModuleID, grant core.GrantID) bool {
	vals := c.Request.Header.Values(mcpguard.SessionHeader)
	switch len(vals) {
	case 0:
		return true
	case 1:
	default:
		writeError(c, http.StatusBadRequest, codeInvalid, "more than one session id")
		return false
	}
	id, ok := g.sessions.unwrap(m, grant, vals[0])
	if !ok {
		writeError(c, http.StatusNotFound, codeNotFound, "no such session")
		return false
	}
	c.Request.Header.Set(mcpguard.SessionHeader, id)
	return true
}

// copyHeaders returns a header policy that copies the named headers, and only them, from src to dst.
func copyHeaders(names []string) func(dst, src http.Header) {
	return func(dst, src http.Header) {
		for _, n := range names {
			if vs := src.Values(n); len(vs) > 0 {
				dst[http.CanonicalHeaderKey(n)] = slices.Clone(vs)
			}
		}
	}
}

// upstreamPath is the module path of the call: prefix and the request's clean rest (cleanRest). A joined path in the
// module's /hub/ tree, which only the hub's own calls may reach, is refused too: a manifest whose http.mcp is "/"
// would otherwise send /mcp/<id>/hub/v1/... there. ok is false once a 404 is written.
func upstreamPath(c *gin.Context, prefix string) (string, bool) {
	return upstreamPathOf(c, prefix, segmentPattern)
}

// upstreamPathOf is upstreamPath with the segments of the rest matching seg.
func upstreamPathOf(c *gin.Context, prefix string, seg *regexp.Regexp) (string, bool) {
	rest := c.Param("rest")
	joined := prefix + rest
	if !cleanRest(rest, seg) || inHubTree(joined) {
		writeError(c, http.StatusNotFound, codeNotFound, "no such path")
		return "", false
	}
	return joined, true
}

// inHubTree reports whether p, with its runs of slashes collapsed, is /hub or below it, in any letter case.
func inHubTree(p string) bool {
	p = strings.ToLower(pathpkg.Clean("/" + p))
	return p == "/hub" || strings.HasPrefix(p, "/hub/")
}

// cleanRest reports whether the path after /mcp/<id> or /api/<id> is plain: segments of letters, digits and "-._~"
// (and ":" at the app API), none of them "." or "..", and no empty one but a trailing slash. Anything else could
// climb out of the module's MCP or API prefix, e.g. into /hub/v1, whose scopes the module alone would have to guard.
func cleanRest(rest string, seg *regexp.Regexp) bool {
	if rest == "" {
		return true
	}
	if rest[0] != '/' {
		return false
	}
	segs := strings.Split(rest[1:], "/")
	for i, s := range segs {
		switch {
		case s == "" && i == len(segs)-1:
		case s == "", s == ".", s == "..", !seg.MatchString(s):
			return false
		}
	}
	return true
}
