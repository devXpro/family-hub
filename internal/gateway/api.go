package gateway

import (
	"io"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"golang.org/x/time/rate"

	"github.com/devXpro/mcp-gatekeeper/mcpguard"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The app API of a module (docs/CONTRACT.md, "App API"): /api/<id>/<rest> goes to <http.api>/<rest> for a native
// app's OAuth token, /api/<id>/public/<rest> to <http.api>/public/<rest> for anyone, under the hub's rate limits and
// with X-Hub-Public in place of an identity.

// Doors of the app API, as the log names them.
const (
	doorApp    = "app"
	doorPublic = "public"
)

// apiMethods are the methods of the app API; publicMethods those of its public sub-path.
var (
	apiMethods = []string{
		http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
	}
	publicMethods = []string{http.MethodGet, http.MethodPost}
)

// The headers of the app API that pass between a caller and a module, besides the hub's own (setHubHeaders).
var (
	apiRequestHeaders  = []string{"Content-Type", "Accept"}
	apiResponseHeaders = []string{"Content-Type"}
)

// Limits of the public sub-path: per client address (IPv6 per /64) a GET bucket and a separate POST
// bucket, so a ringing device's polling never starves its answers (heard, snooze), and one bucket per module for
// every address together, so a flood at one module leaves the others alone. The GET budget fits four ringing
// devices behind one NAT polling every 3 s.
const (
	publicGetPerAddress   = 120 // a minute
	publicGetBurst        = 30
	publicPostPerAddress  = 30 // a minute
	publicPostBurst       = 10
	publicPerModule       = 6000 // a minute, every address together, per module
	publicModuleBurst     = 600
	publicAddressIdle     = time.Minute // an address unseen this long has full buckets again and is dropped
	maxPublicAddresses    = 4096
	publicAddressPrefix64 = 64
	publicWarnEvery       = time.Minute // at most one log line a minute about a refusal of the table or a module
)

// serveAPI is /api/<id>/<rest>: the public sub-path goes to servePublic, the rest is a native app's call with its
// OAuth access token, checked exactly as at /mcp/<id> (the token must be for that module's MCP resource).
func (g *Gateway) serveAPI(c *gin.Context) {
	if publicRest(c.Param("rest")) {
		g.servePublic(c)
		return
	}
	e := begin(c, doorApp)
	defer g.logCall(c, e)

	mod, man, ok := g.resolve(c, e)
	if !ok {
		return
	}
	if man.HTTP.API == "" {
		writeError(c, http.StatusNotFound, codeNotFound, "no such module")
		return
	}
	path, ok := upstreamPathOf(c, man.HTTP.API, apiSegmentPattern)
	if !ok {
		return
	}
	// mcpguard checks the token, the person, the switch and the person's access for the resource of a request path,
	// the module's /mcp/<id>, which is the resource a native app's token is issued for. It is told that path, and the
	// module the hub resolved: a request it lets through goes on as it came.
	orig := c.Request
	probe := orig.Clone(orig.Context())
	probe.URL.Path, probe.URL.RawPath = core.MCPPaths.Path(mod.ID), ""
	g.guard.MiddlewareFor(mod.ID)(http.HandlerFunc(func(_ http.ResponseWriter, checked *http.Request) {
		c.Request = orig.WithContext(checked.Context())
		info, _ := mcpguard.AccessFrom(checked.Context())
		person, _ := mcpguard.PersonFrom(checked.Context())
		e.account, e.person, e.client = info.AccountID, info.PersonID, string(info.Assistant)
		app, ok := g.deps.Apps.AppOf(info.Assistant)
		if !ok {
			writeError(c, http.StatusForbidden, codeForbidden, "only a native app of the hub may use this API")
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
		g.forward(c, e, target{
			module: mod, person: person, client: contract.ClientApp, scope: contract.ScopeApp, app: app,
			path: path, request: copyHeaders(apiRequestHeaders), response: copyHeaders(apiResponseHeaders),
			watch: accessOf(orig, info),
		}, body)
	})).ServeHTTP(c.Writer, probe)
}

// servePublic is /api/<id>/public/<rest>: anyone's call, which the module authorizes itself. It gets no identity
// and no Authorization, only the hub's X-Hub-Public token, after the method, rate and body checks.
func (g *Gateway) servePublic(c *gin.Context) {
	e := begin(c, doorPublic)
	defer g.logCall(c, e)
	e.client = doorPublic

	if !slices.Contains(publicMethods, c.Request.Method) {
		c.Header("Allow", strings.Join(publicMethods, ", "))
		writeError(c, http.StatusMethodNotAllowed, codeInvalid, "only GET and POST")
		return
	}
	now := g.deps.Now()
	addr := addressKey(core.ClientIP(c.Request, g.deps.Site.ClientIP))
	if ok, wait, full := g.public.allowAddress(addr, c.Request.Method == http.MethodPost, now); !ok {
		if full && g.public.warn(now) {
			g.deps.Log.Warn("public path: the table of client addresses is full; new addresses are refused",
				zap.Int("addresses", maxPublicAddresses))
		}
		tooMany(c, wait)
		return
	}
	mod, man, ok := g.resolve(c, e)
	if !ok {
		return
	}
	if ok, wait := g.public.allowModule(mod.ID, now); !ok {
		if g.public.warn(now) {
			g.deps.Log.Warn("public path: the module's bucket for every address is empty",
				zap.String("module", string(mod.ID)), zap.Int("per_minute", publicPerModule))
		}
		tooMany(c, wait)
		return
	}
	if man.HTTP.API == "" {
		writeError(c, http.StatusNotFound, codeNotFound, "no such module")
		return
	}
	path, ok := upstreamPathOf(c, man.HTTP.API, apiSegmentPattern)
	if !ok {
		return
	}
	body, ok := readPublicBody(c)
	if !ok {
		return
	}
	g.forward(c, e, target{
		module: mod, public: true, path: path,
		request: copyHeaders(apiRequestHeaders), response: copyHeaders(apiResponseHeaders),
	}, body)
}

// publicRest reports whether the path after /api/<id> is the public sub-path.
func publicRest(rest string) bool { return rest == "/public" || strings.HasPrefix(rest, "/public/") }

// readPublicBody reads a public call's body, at most contract.MaxPublicBodyBytes (413 above). ok is false once an
// answer is written.
func readPublicBody(c *gin.Context) ([]byte, bool) {
	r := c.Request
	if r.ContentLength > contract.MaxPublicBodyBytes {
		writeError(c, http.StatusRequestEntityTooLarge, codeInvalid, "the request body is too large")
		return nil, false
	}
	if r.Body == nil {
		return nil, true
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, contract.MaxPublicBodyBytes+1))
	switch {
	case err != nil:
		writeError(c, http.StatusBadRequest, codeInvalid, "the request body cannot be read")
		return nil, false
	case len(b) > contract.MaxPublicBodyBytes:
		writeError(c, http.StatusRequestEntityTooLarge, codeInvalid, "the request body is too large")
		return nil, false
	}
	return b, true
}

// tooMany answers 429 with the seconds until a request may pass again.
func tooMany(c *gin.Context, wait time.Duration) {
	c.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	writeError(c, http.StatusTooManyRequests, codeRateLimited, "too many requests; try again later")
}

// publicLimits are the rate limits of the public sub-path: a GET and a POST bucket per client address, and one
// bucket per module for every address together.
type publicLimits struct {
	mu      sync.Mutex
	address map[string]*addressBucket
	module  map[core.ModuleID]*rate.Limiter
	pruned  time.Time
	warned  time.Time
}

type addressBucket struct {
	get, post *rate.Limiter
	seen      time.Time
}

func newPublicLimits() *publicLimits {
	return &publicLimits{address: map[string]*addressBucket{}, module: map[core.ModuleID]*rate.Limiter{}}
}

// allowAddress takes one request of addr at now from its POST bucket (post) or its GET bucket. When the bucket is
// empty it answers false and how long until it holds a request again. With maxPublicAddresses addresses seen in the
// last minute a new one is refused (full): the table never grows without bound.
func (l *publicLimits) allowAddress(addr string, post bool, now time.Time) (ok bool, wait time.Duration, full bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.pruned) > publicAddressIdle/4 {
		for k, b := range l.address {
			if now.Sub(b.seen) > publicAddressIdle {
				delete(l.address, k)
			}
		}
		l.pruned = now
	}
	b, found := l.address[addr]
	if !found {
		if len(l.address) >= maxPublicAddresses {
			return false, publicAddressIdle, true
		}
		b = &addressBucket{
			get:  rate.NewLimiter(rate.Limit(publicGetPerAddress)/60, publicGetBurst),
			post: rate.NewLimiter(rate.Limit(publicPostPerAddress)/60, publicPostBurst),
		}
		l.address[addr] = b
	}
	b.seen = now
	lim := b.get
	if post {
		lim = b.post
	}
	ok, wait = take(lim, now)
	return ok, wait, false
}

// allowModule takes one request at now from the bucket of module m, which every address shares. Only a module the
// hub resolved has a bucket, so the map holds at most the running modules.
func (l *publicLimits) allowModule(m core.ModuleID, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lim, ok := l.module[m]
	if !ok {
		lim = rate.NewLimiter(rate.Limit(publicPerModule)/60, publicModuleBurst)
		l.module[m] = lim
	}
	return take(lim, now)
}

// warn reports whether a refusal of the table or of a module may be logged at now: once every publicWarnEvery.
func (l *publicLimits) warn(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.warned) < publicWarnEvery {
		return false
	}
	l.warned = now
	return true
}

// take takes one token of lim at now, or reports how long until there is one.
func take(lim *rate.Limiter, now time.Time) (bool, time.Duration) {
	r := lim.ReserveN(now, 1)
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now)
		return false, d
	}
	return true, 0
}

// addressKey is the bucket of a client address: an IPv4 address, or the /64 of an IPv6 one, as mcpguard counts
// failures; anything else is cut to 64 bytes.
func addressKey(addr string) string {
	ip := net.ParseIP(addr)
	switch {
	case ip == nil:
		return addr[:min(len(addr), 64)]
	case ip.To4() != nil:
		return ip.To4().String()
	}
	return ip.Mask(net.CIDRMask(publicAddressPrefix64, 128)).String() + "/64"
}
