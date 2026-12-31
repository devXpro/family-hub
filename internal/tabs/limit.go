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

// The fan-out limit of the batch pages (GET .../tab/pages): a batch takes one tab read, and one token here per row,
// so that a loop of batches cannot turn the person's 60 reads a minute into 20 times as many module calls. Far above
// what the apps do: a list of 20 rows refreshed every 15 s is 80 a minute.
const (
	pageFanBurst  = 100
	pageFanPerMin = 300
)

type readBucket struct {
	left float64
	last time.Time
}

// readLimit is a token bucket per person: burst tokens, refilled perMin a minute. A new bucket starts full.
type readLimit struct {
	burst, perMin float64

	mu      sync.Mutex
	buckets map[core.PersonID]*readBucket
}

// newReadLimit is the tab read limit: tabReadBurst, tabReadPerMin.
func newReadLimit() *readLimit { return newLimit(tabReadBurst, tabReadPerMin) }

// newFanLimit is the batch pages' fan-out limit: pageFanBurst, pageFanPerMin.
func newFanLimit() *readLimit { return newLimit(pageFanBurst, pageFanPerMin) }

func newLimit(burst, perMin float64) *readLimit {
	return &readLimit{burst: burst, perMin: perMin, buckets: map[core.PersonID]*readBucket{}}
}

// take takes a token of key; when there is none, it says how long until there is.
func (l *readLimit) take(key core.PersonID, now time.Time) (bool, time.Duration) {
	return l.takeN(key, now, 1)
}

// takeN takes n tokens of key at once, or none; when there are fewer, it says how long until there are n. n is at
// most the burst.
func (l *readLimit) takeN(key core.PersonID, now time.Time, n float64) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= maxReadBuckets {
			l.prune(now)
		}
		b = &readBucket{left: l.burst, last: now}
		l.buckets[key] = b
	}
	if d := now.Sub(b.last); d > 0 {
		b.left = min(l.burst, b.left+l.perMin*d.Seconds()/60)
		b.last = now
	}
	if b.left >= n {
		b.left -= n
		return true, 0
	}
	return false, time.Duration((n - b.left) / l.perMin * float64(time.Minute))
}

// giveBack returns a token taken of key (a request refused by a later limit asked nothing of the module).
func (l *readLimit) giveBack(key core.PersonID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b, ok := l.buckets[key]; ok {
		b.left = min(l.burst, b.left+1)
	}
}

// prune drops the buckets that are full again; l.mu is held. Only signed-in people have buckets, so the map stays
// small; this only bounds it.
func (l *readLimit) prune(now time.Time) {
	for k, b := range l.buckets {
		if b.left+l.perMin*now.Sub(b.last).Seconds()/60 >= l.burst {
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
	failLimited(c, wait)
	return false
}

// failLimited answers 429 rate_limited with Retry-After for wait.
func failLimited(c *gin.Context, wait time.Duration) {
	c.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	fail(c, http.StatusTooManyRequests, codeRateLimited, "too many tab reads; try again later")
}
