package tabs

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/core"
)

// The read limit of a tab: every GET makes the hub call the module, so a loop of them (a script with a stolen session,
// a buggy client) would lean on the module and the egress for everybody. A person reads a tab by hand a few times a
// minute; the apps refresh on a timer of at least TabRefreshMin seconds. The limit is per person, so one
// busy person does not use up the others' reads.
const (
	tabReadBurst   = 20 // tokens in a full bucket
	tabReadPerMin  = 60 // refill per minute, continuously
	maxReadBuckets = 4096
)

type readBucket struct {
	left float64
	last time.Time
}

// readLimit is a token bucket per person: tabReadBurst tokens, refilled tabReadPerMin a minute. A new bucket
// starts full.
type readLimit struct {
	mu      sync.Mutex
	buckets map[core.PersonID]*readBucket
}

func newReadLimit() *readLimit { return &readLimit{buckets: map[core.PersonID]*readBucket{}} }

// take takes a token of key; when there is none, it says how long until there is.
func (l *readLimit) take(key core.PersonID, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= maxReadBuckets {
			l.prune(now)
		}
		b = &readBucket{left: tabReadBurst, last: now}
		l.buckets[key] = b
	}
	if d := now.Sub(b.last); d > 0 {
		b.left = min(tabReadBurst, b.left+tabReadPerMin*d.Seconds()/60)
		b.last = now
	}
	if b.left >= 1 {
		b.left--
		return true, 0
	}
	return false, time.Duration((1 - b.left) / tabReadPerMin * float64(time.Minute))
}

// prune drops the buckets that are full again; l.mu is held. Only signed-in people have buckets, so the map stays
// small; this only bounds it.
func (l *readLimit) prune(now time.Time) {
	for k, b := range l.buckets {
		if b.left+tabReadPerMin*now.Sub(b.last).Seconds()/60 >= tabReadBurst {
			delete(l.buckets, k)
		}
	}
}

// admitRead takes a token of the viewer's tab reads, or answers 429 rate_limited with Retry-After and reports
// false.
func (h *Handler) admitRead(c *gin.Context) bool {
	ok, wait := h.reads.take(viewer(c).Person.ID, h.now())
	if ok {
		return true
	}
	c.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	fail(c, http.StatusTooManyRequests, codeRateLimited, "too many tab reads; try again later")
	return false
}
