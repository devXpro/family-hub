package httpx

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/mcp-gatekeeper/httpsec"

	"github.com/devXpro/family-hub/internal/core"
)

// Writes of the account, admin and me APIs are limited per person and per account: each of them leaves an
// audit entry that is kept for 400 days, and every family shares the hub's disk. The limits are far above what a
// person does by hand. Nothing else is counted here: MCP calls, a module's app API (/api/<id>), the OAuth endpoints,
// consent, and the sign-in and step-up ceremonies (/api/auth/*) have limits of their own or none.

// writeRule is a token bucket per person or per account: n tokens, refilled n per window, continuously. A new
// bucket starts full.
type writeRule struct {
	account bool // per account; per person otherwise
	n       float64
	window  time.Duration
}

// writeRules are the limits a write must pass, all of them.
var writeRules = []writeRule{
	{account: false, n: 60, window: time.Minute},
	{account: false, n: 1000, window: 24 * time.Hour},
	{account: true, n: 120, window: time.Minute},
	{account: true, n: 3000, window: 24 * time.Hour},
}

// remedyWrites are the writes that undo access: removing a member, revoking sessions, device links, recovery links and
// connections (grants), and removing a passkey (a family that spent its shared budget must still be able to take a lost
// device's key away), and the superadmin stopping or rolling back a module; acknowledging the recovery notice,
// which a person must be able to do after someone else restored their access; and deleting your own account, which a
// person must always be able to do. They take only from the person's own buckets, so that the rest of the family
// using up the account's budget can't hold them back.
var remedyWrites = map[string]bool{
	"DELETE /api/me":                           true,
	"DELETE /api/account/members/:id":          true,
	"DELETE /api/account/members/:id/recovery": true,
	"DELETE /api/account/connections/:id":      true,
	"DELETE /api/admin/owners/:id/recovery":    true,
	"POST /api/me/sessions/revoke":             true,
	"DELETE /api/me/sessions/:id":              true,
	"DELETE /api/me/device-links/:id":          true,
	"DELETE /api/me/passkeys/:id":              true,
	"DELETE /api/me/recovery-notice":           true,
	"POST /api/admin/modules/:id/stop":         true,
	"POST /api/admin/modules/:id/rollback":     true,
}

// maxWriteBuckets bounds the buckets kept. Only signed-in people and their accounts have buckets, so there are few;
// past this many, the ones that are full again are dropped.
const maxWriteBuckets = 4096

// limitedWrite reports whether a request with method on the Gin route counts against the write limits.
func limitedWrite(method, route string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return route == "/api/account" || strings.HasPrefix(route, "/api/account/") ||
		strings.HasPrefix(route, "/api/admin/") || route == "/api/me" || strings.HasPrefix(route, "/api/me/")
}

type writeKey struct {
	rule int
	id   string
}

type writeBucket struct {
	left float64
	last time.Time
}

// writeLimit holds the buckets of the write limits.
type writeLimit struct {
	sessions core.Sessions
	now      func() time.Time

	mu      sync.Mutex
	buckets map[writeKey]*writeBucket
}

func newWriteLimit(sessions core.Sessions) *writeLimit {
	return &writeLimit{sessions: sessions, now: time.Now, buckets: map[writeKey]*writeBucket{}}
}

// handle is the middleware. A write of the account, admin or me APIs runs the CSRF checks first, so a request the hub
// refuses anyway takes nothing. A signed-in person's write then takes a token of every rule (of the person's rules
// only for remedyWrites), or is answered 429 rate_limited with Retry-After; the Viewer is left in the request context,
// where RequireViewer finds it instead of looking the session up again. A write the route then refuses with 401 or 403
// (role or step-up) gets its tokens back. A request without a session goes on, and RequireViewer refuses it.
func (l *writeLimit) handle(c *gin.Context) {
	if !limitedWrite(c.Request.Method, c.FullPath()) {
		return
	}
	same := false
	l.sessions.SameOrigin(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { same = true })).
		ServeHTTP(c.Writer, c.Request)
	if !same {
		c.Abort()
		return
	}
	v, err := l.sessions.Viewer(c.Request)
	if err != nil {
		return
	}
	c.Request = c.Request.WithContext(core.WithViewer(c.Request.Context(), v))
	shared := !remedyWrites[c.Request.Method+" "+c.FullPath()]
	if ok, wait := l.take(v.Person.ID, v.Account.ID, shared, l.now()); !ok {
		c.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
		Error(c, http.StatusTooManyRequests, httpsec.CodeRateLimited, "too many changes; try again later")
		return
	}
	c.Next()
	if s := c.Writer.Status(); s == http.StatusUnauthorized || s == http.StatusForbidden {
		l.giveBack(v.Person.ID, v.Account.ID, shared)
	}
}

// bucketKey is the key of rule i's bucket for person p of account a.
func bucketKey(i int, p core.PersonID, a core.AccountID) writeKey {
	if writeRules[i].account {
		return writeKey{rule: i, id: string(a)}
	}
	return writeKey{rule: i, id: string(p)}
}

// take takes a token of every rule for person p of account a, of the person's rules only unless shared. When a rule
// has none, it takes nothing and says how long until every rule has one.
func (l *writeLimit) take(p core.PersonID, a core.AccountID, shared bool, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) >= maxWriteBuckets {
		l.prune(now)
	}
	var wait time.Duration
	var got []*writeBucket
	for i, r := range writeRules {
		if r.account && !shared {
			continue
		}
		k := bucketKey(i, p, a)
		b, ok := l.buckets[k]
		if !ok {
			b = &writeBucket{left: r.n, last: now}
			l.buckets[k] = b
		}
		if d := now.Sub(b.last); d > 0 {
			b.left = min(r.n, b.left+r.n*float64(d)/float64(r.window))
			b.last = now
		}
		if b.left < 1 {
			wait = max(wait, time.Duration((1-b.left)/r.n*float64(r.window)))
		}
		got = append(got, b)
	}
	if wait > 0 {
		return false, wait
	}
	for _, b := range got {
		b.left--
	}
	return true, 0
}

// giveBack returns the tokens take took for person p of account a. A bucket pruned meanwhile was full anyway.
func (l *writeLimit) giveBack(p core.PersonID, a core.AccountID, shared bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, r := range writeRules {
		if r.account && !shared {
			continue
		}
		if b, ok := l.buckets[bucketKey(i, p, a)]; ok {
			b.left = min(r.n, b.left+1)
		}
	}
}

// prune drops the buckets that are full again; l.mu is held.
func (l *writeLimit) prune(now time.Time) {
	for k, b := range l.buckets {
		if now.Sub(b.last) >= writeRules[k.rule].window {
			delete(l.buckets, k)
		}
	}
}
