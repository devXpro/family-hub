package bundle

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/devXpro/family-hub/internal/core"
)

func TestStatusCacheBounded(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	c := newStatusCache(3)
	k := func(m string) statusKey { return statusKey{account: "acc", person: "p", module: core.ModuleID(m)} }

	c.put(k("a"), true, true, now)
	c.put(k("b"), false, true, now)
	c.put(k("c"), true, true, now)
	assert.Len(t, c.m, 3)

	c.put(k("c"), false, true, now) // an existing key is a replace, not growth
	assert.Len(t, c.m, 3)

	c.put(k("d"), true, true, now.Add(time.Minute)) // everything else has expired
	assert.Len(t, c.m, 1)

	c.put(k("e"), true, true, now.Add(time.Minute))
	c.put(k("f"), true, true, now.Add(time.Minute))
	c.put(k("g"), true, true, now.Add(time.Minute)) // full and all live: starts over
	assert.LessOrEqual(t, len(c.m), 3)
	_, _, ok := c.get(k("g"), now.Add(time.Minute))
	assert.True(t, ok, "the newest entry is there")
}

func TestStatusCacheTTLs(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	c := newStatusCache(10)
	ok1, ok2 := statusKey{"acc", "p", "a"}, statusKey{"acc", "p", "b"}
	c.put(ok1, true, true, now)
	c.put(ok2, true, false, now) // a failed probe is never kept as set up

	got, _, hit := c.get(ok1, now.Add(29*time.Second))
	assert.True(t, hit)
	assert.True(t, got)
	_, _, hit = c.get(ok1, now.Add(30*time.Second))
	assert.False(t, hit, "an answer lasts 30 s")

	got, answered, hit := c.get(ok2, now.Add(4*time.Second))
	assert.True(t, hit)
	assert.False(t, got)
	assert.False(t, answered, "a kept failure is not an answer")
	_, _, hit = c.get(ok2, now.Add(5*time.Second))
	assert.False(t, hit, "a failure lasts 5 s")
}

func TestStatusCacheForget(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	c := newStatusCache(10)
	c.put(statusKey{"acc", "p1", "a"}, true, true, now)
	c.put(statusKey{"acc", "p1", "b"}, true, true, now)
	c.put(statusKey{"acc", "p2", "a"}, true, true, now)
	c.put(statusKey{"other", "p1", "a"}, true, true, now)
	c.forget("acc", "p1")
	assert.Len(t, c.m, 2)
	_, _, hit := c.get(statusKey{"acc", "p2", "a"}, now)
	assert.True(t, hit)
	_, _, hit = c.get(statusKey{"other", "p1", "a"}, now)
	assert.True(t, hit, "another account's person of the same id is not touched")
}
