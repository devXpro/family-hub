package admin

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Limits on the calls an account makes into a module through the setup and status routes. A setup write
// can make a module try a portal login from the stack's one egress address; a loop of them gets that address
// blocked for every family. The module's own login gate stays its defence; these keep one account from leaning on
// it.
const (
	setupWrites      = 5 // setup writes per account and module per setupWriteWindow
	setupWriteWindow = 10 * time.Minute
	moduleReads      = 30 // setup and status reads per account and module per moduleReadWindow
	moduleReadWindow = time.Minute
	maxLimitBuckets  = 4096
)

// limiter is a token bucket per key that holds n tokens and refills n per window, continuously. A new bucket
// starts full.
type limiter struct {
	n      float64
	window time.Duration

	mu      sync.Mutex
	buckets map[string]*tokens
}

type tokens struct {
	left float64
	last time.Time
}

func newLimiter(n int, window time.Duration) *limiter {
	return &limiter{n: float64(n), window: window, buckets: map[string]*tokens{}}
}

// take takes a token of key; when there is none, it says how long until there is.
func (l *limiter) take(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= maxLimitBuckets {
			l.prune(now)
		}
		b = &tokens{left: l.n, last: now}
		l.buckets[key] = b
	}
	if d := now.Sub(b.last); d > 0 {
		b.left = min(l.n, b.left+l.n*float64(d)/float64(l.window))
		b.last = now
	}
	if b.left >= 1 {
		b.left--
		return true, 0
	}
	return false, time.Duration((1 - b.left) / l.n * float64(l.window))
}

// prune drops the buckets that are full again; l.mu is held. Keys are (account, module) pairs, or (account, module,
// person) for a person-scoped module, so the map stays small; this only bounds it.
func (l *limiter) prune(now time.Time) {
	for k, b := range l.buckets {
		if now.Sub(b.last) >= l.window {
			delete(l.buckets, k)
		}
	}
}

// limits are the Handler's buckets.
type limits struct {
	setupWrites *limiter
	moduleReads *limiter
}

func newLimits() limits {
	return limits{setupWrites: newLimiter(setupWrites, setupWriteWindow),
		moduleReads: newLimiter(moduleReads, moduleReadWindow)}
}

// admit takes a token of (account, module m) from l for the viewer, or answers 429 rate_limited with Retry-After and
// reports false. A person-scoped module's setup is each person's own, so there the bucket is the viewer's: the people
// of one family do not use up each other's tries.
func (h *Handler) admit(c *gin.Context, l *limiter, m core.ModuleID, man contract.Manifest) bool {
	v := viewer(c)
	key := string(v.Account.ID) + "|" + string(m)
	if personScope(man) {
		key += "|" + string(v.Person.ID)
	}
	ok, wait := l.take(key, h.now())
	if ok {
		return true
	}
	c.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	h.fail(c, newError(http.StatusTooManyRequests, codeRateLimited, "too many requests to this module; try again later"))
	return false
}
