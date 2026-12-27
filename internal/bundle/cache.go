package bundle

import (
	"sync"
	"time"

	"github.com/devXpro/family-hub/internal/core"
)

// The status cache keeps what a module said about a person's setup, so that the Services card and the default of a
// person's first bundle call do not ask the module again at every read.
const (
	// statusTTL is how long a module's answer is kept.
	statusTTL = 30 * time.Second
	// failureTTL is how long a failed or timed-out probe is kept, as "not set up": long enough not to hammer a module
	// that is down, short enough that it is asked again soon.
	failureTTL = 5 * time.Second
	// maxStatusEntries bounds the cache: one entry per (account, person, module).
	maxStatusEntries = 4096
)

type statusKey struct {
	account core.AccountID
	person  core.PersonID
	module  core.ModuleID
}

type statusEntry struct {
	configured bool
	answered   bool
	until      time.Time
}

// statusCache is safe for concurrent use.
type statusCache struct {
	max int

	mu sync.Mutex
	m  map[statusKey]statusEntry
}

func newStatusCache(limit int) *statusCache {
	return &statusCache{max: limit, m: map[statusKey]statusEntry{}}
}

// get returns the kept answer for k, whether the module answered (false: a kept failure, never set up), and whether
// there is a live entry.
func (c *statusCache) get(k statusKey, now time.Time) (configured, answered, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, found := c.m[k]
	if !found || !now.Before(e.until) {
		delete(c.m, k)
		return false, false, false
	}
	return e.configured, e.answered, true
}

// put keeps an answer of a module (statusTTL), or, with answered false, a failed probe (as not set up, failureTTL).
func (c *statusCache) put(k statusKey, configured, answered bool, now time.Time) {
	ttl := statusTTL
	if !answered {
		configured, ttl = false, failureTTL
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, have := c.m[k]; !have && len(c.m) >= c.max {
		for key, e := range c.m {
			if !now.Before(e.until) {
				delete(c.m, key)
			}
		}
		if len(c.m) >= c.max { // all live: start over rather than grow
			clear(c.m)
		}
	}
	c.m[k] = statusEntry{configured: configured, answered: answered, until: now.Add(ttl)}
}

// forget drops everything kept for a person.
func (c *statusCache) forget(a core.AccountID, p core.PersonID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.m {
		if k.account == a && k.person == p {
			delete(c.m, k)
		}
	}
}
