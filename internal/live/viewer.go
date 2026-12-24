package live

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	gkpeople "github.com/devXpro/mcp-gatekeeper/people"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// ViewerRoute is the viewer's WebSocket, under the account routes.
const ViewerRoute = "/api/account/modules/:id/live/:session"

// Codes of the answers before the upgrade.
const (
	codeForbidden   = "forbidden"
	codeUpgrade     = "upgrade_required"
	codeRateLimited = "rate_limited"
)

// The viewer's connects: per person a bucket of connectBurst, refilled connectPerMin a minute.
const (
	connectPerMin    = 30
	connectBurst     = 10
	maxConnectBucket = 4096
)

// recheckTimeout bounds one re-check of a viewer's access.
const recheckTimeout = 10 * time.Second

// RegisterRoutes implements core.RouteRegistrar: GET /api/account/modules/{id}/live/{session}, the viewer's
// WebSocket, behind the sign-in check of every account route (a browser's cookie or the app's session header).
func (s *Service) RegisterRoutes(r *gin.Engine) {
	r.GET(ViewerRoute, httpx.Middleware(gkpeople.NoStore), httpx.Middleware(s.deps.Sessions.RequireViewer), s.serveViewer)
}

// serveViewer is GET /api/account/modules/{id}/live/{session}. Before the upgrade: 401 no_session without a sign-in
// (RequireViewer), 403 forbidden from another origin, 426 upgrade_required without a WebSocket upgrade and 429
// rate_limited past the person's connects. After it, every refusal is a close code, so a viewer can tell them apart:
// contract.LiveCloseUnknown (no such session for this person: also another person's, or another module's),
// contract.LiveCloseExpired, contract.LiveCloseAccess (the module is off or hidden, or the person left out of it) and
// contract.LiveCloseUnavailable (the module does not run, or cannot be reached). The answer is over when the relay is.
func (s *Service) serveViewer(c *gin.Context) {
	v, _ := core.ViewerFrom(c.Request.Context())
	if !s.sameOrigin(c.Request) {
		fail(c, http.StatusForbidden, codeForbidden, "a live session opens from the hub's own pages only")
		return
	}
	if !upgradeRequest(c.Request) {
		c.Header("Connection", "Upgrade")
		c.Header("Upgrade", "websocket")
		fail(c, http.StatusUpgradeRequired, codeUpgrade, "a live session is a WebSocket")
		return
	}
	if ok, wait := s.connects.take(v.Person.ID, time.Now()); !ok {
		c.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
		fail(c, http.StatusTooManyRequests, codeRateLimited, "too many live connects; try again later")
		return
	}
	// The re-checks of the sign-in read the request's headers again, after the request itself is over.
	req := c.Request.Clone(context.Background())
	// The origin was checked above, exactly; the library's own check compares hosts only.
	conn, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		s.log.Info("live: a viewer's upgrade failed", zap.Error(err))
		return
	}
	conn.SetReadLimit(-1) // the pumps cap each message themselves, to close with the contract's code
	if !s.enter() {
		closeConn(conn, goingAway.viewer, goingAway.viewerReason)
		return
	}
	defer s.wg.Done()
	ctx, cancel := context.WithTimeout(s.ctx, recheckTimeout)
	sess, why := s.check(ctx, core.ModuleID(c.Param("id")), c.Param("session"), v)
	cancel()
	if why != nil {
		s.log.Info("live: a viewer was refused", zap.String("module", c.Param("id")),
			zap.String("person", string(v.Person.ID)), zap.String("ended", why.what))
		closeConn(conn, why.viewer, why.viewerReason)
		return
	}
	s.run(s.newRelay(sess, v, req, conn))
}

// enter counts a viewer in, unless the service is stopping.
func (s *Service) enter() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return false
	}
	s.wg.Add(1)
	return true
}

// The endings of a viewer refused at the start.
var (
	unknown = ending{what: "unknown session", viewer: contract.LiveCloseUnknown, viewerReason: "unknown session"}
	gone    = ending{what: "expired", viewer: contract.LiveCloseExpired, viewerReason: "expired"}
	noRight = ending{what: "access ended", viewer: contract.LiveCloseAccess, viewerReason: "access ended"}
	down    = ending{what: "the module is unavailable", viewer: contract.LiveCloseUnavailable,
		viewerReason: "module unavailable"}
	broken = ending{what: "the hub failed", viewer: websocket.StatusInternalError, viewerReason: "internal error"}

	// endedBefore is the person's own session that its module ended before this viewer came (a tap on a screen that
	// had just closed): over, as for the viewer it had then, never "no such session".
	endedBefore = ending{what: "ended before", viewer: contract.LiveCloseEnded, viewerReason: "ended"}
)

// check finds session id of module m for viewer v, or the ending of a viewer refused.
func (s *Service) check(ctx context.Context, m core.ModuleID, id string, v core.Viewer) (Session, *ending) {
	if !modules.ValidID(m) || !contract.LiveSessionPattern.MatchString(id) {
		return Session{}, &unknown
	}
	sess, err := s.deps.Store.GetSession(ctx, id)
	switch {
	case errors.Is(err, core.ErrNotFound) && s.endedFor(id, m, v):
		return Session{}, &endedBefore
	case errors.Is(err, core.ErrNotFound):
		return Session{}, &unknown
	case err != nil:
		s.log.Warn("live: cannot read a session", zap.Error(err))
		return Session{}, &broken
	case sess.Module != m || sess.Account != v.Account.ID || sess.Person != v.Person.ID:
		return Session{}, &unknown
	case !s.now().Before(sess.ExpiresAt):
		return Session{}, &gone
	}
	mod, _, err := s.deps.Registry.Get(ctx, m)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return Session{}, &unknown
	case err != nil:
		s.log.Warn("live: cannot read the module", zap.Error(err))
		return Session{}, &broken
	case !modules.Visible(mod, v.Account.ID):
		return Session{}, &noRight
	}
	may, err := s.deps.Registry.May(ctx, v.Person, m)
	switch {
	case err != nil:
		s.log.Warn("live: cannot read the access", zap.Error(err))
		return Session{}, &broken
	case !may:
		return Session{}, &noRight
	case mod.State != core.ModuleRunning:
		return Session{}, &down
	}
	return sess, nil
}

// stillAllowed checks the viewer of r again: their sign-in (signed out, a session past its end, a person disabled or
// gone, a deleted passkey) and their access to the module. An error is the hub's own failure: the viewer stays.
func (s *Service) stillAllowed(r *relay) (bool, error) {
	ctx, cancel := context.WithTimeout(s.ctx, recheckTimeout)
	defer cancel()
	v, err := s.deps.Sessions.Viewer(r.req.WithContext(ctx))
	switch {
	case errors.Is(err, core.ErrNoSession):
		return false, nil
	case err != nil:
		return false, err
	case v.Person.ID != r.sess.Person || v.Account.ID != r.sess.Account:
		return false, nil
	}
	mod, _, err := s.deps.Registry.Get(ctx, r.sess.Module)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return false, nil
	case err != nil:
		return false, err
	case !modules.Visible(mod, v.Account.ID):
		return false, nil
	}
	return s.deps.Registry.May(ctx, v.Person, r.sess.Module)
}

// sameOrigin reports whether r comes from the hub's own pages, as the sign-in's CSRF check does: an Origin, if any,
// is the hub's public URL exactly, and Sec-Fetch-Site, if any, is same-origin. A native app sends neither.
func (s *Service) sameOrigin(r *http.Request) bool {
	if o := r.Header.Values("Origin"); len(o) > 1 || len(o) == 1 && o[0] != s.deps.Site.PublicURL {
		return false
	}
	if sf := r.Header.Values("Sec-Fetch-Site"); len(sf) > 1 || len(sf) == 1 && sf[0] != "same-origin" {
		return false
	}
	return true
}

// upgradeRequest reports whether r asks for a WebSocket: a GET with "Upgrade: websocket" and "Connection: upgrade",
// and no body.
func upgradeRequest(r *http.Request) bool {
	return r.Method == http.MethodGet && headerHas(r.Header, "Connection", "upgrade") &&
		headerHas(r.Header, "Upgrade", "websocket") && r.ContentLength <= 0 && len(r.TransferEncoding) == 0
}

// headerHas reports whether a comma-separated header of h names token, in any letter case.
func headerHas(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

type errorJSON struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func fail(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, errorJSON{Error: code, Message: message})
}

// connectLimit is the viewers' connects per person: a bucket of burst, refilled perMin a minute.
type connectLimit struct {
	perMin, burst float64
	mu            sync.Mutex
	buckets       map[core.PersonID]*bucket
}

type bucket struct {
	left float64
	last time.Time
}

func newConnectLimit() *connectLimit {
	return &connectLimit{perMin: connectPerMin, burst: connectBurst, buckets: map[core.PersonID]*bucket{}}
}

// take takes a connect of p; when there is none, it says how long until there is.
func (l *connectLimit) take(p core.PersonID, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[p]
	if !ok {
		if len(l.buckets) >= maxConnectBucket {
			for k, old := range l.buckets {
				if old.left+l.perMin*now.Sub(old.last).Minutes() >= l.burst {
					delete(l.buckets, k)
				}
			}
		}
		b = &bucket{left: l.burst, last: now}
		l.buckets[p] = b
	}
	if d := now.Sub(b.last); d > 0 {
		b.left = min(l.burst, b.left+l.perMin*d.Minutes())
		b.last = now
	}
	if b.left >= 1 {
		b.left--
		return true, 0
	}
	return false, time.Duration((1 - b.left) / l.perMin * float64(time.Minute))
}
