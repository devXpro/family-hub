package admin

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The bucket starts full, refills continuously at n per window and never holds more than n.
func TestLimiter(t *testing.T) {
	l := newLimiter(5, 10*time.Minute)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	for i := range 5 {
		ok, _ := l.take("a", now)
		require.True(t, ok, "take %d", i+1)
	}
	ok, wait := l.take("a", now)
	require.False(t, ok)
	assert.Equal(t, 2*time.Minute, wait)
	ok, _ = l.take("b", now)
	assert.True(t, ok, "keys are independent")

	ok, wait = l.take("a", now.Add(time.Minute))
	assert.False(t, ok)
	assert.Equal(t, time.Minute, wait)
	ok, _ = l.take("a", now.Add(2*time.Minute))
	assert.True(t, ok, "one token every 2 minutes")

	// A long pause refills to n, not more.
	later := now.Add(24 * time.Hour)
	for range 5 {
		ok, _ := l.take("a", later)
		require.True(t, ok)
	}
	ok, _ = l.take("a", later)
	assert.False(t, ok)
}

// The map of buckets stays bounded: buckets that are full again are dropped when it fills.
func TestLimiterPrunes(t *testing.T) {
	l := newLimiter(1, time.Minute)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	for i := range maxLimitBuckets {
		l.take(string(rune(i)), now)
	}
	require.Len(t, l.buckets, maxLimitBuckets)
	l.take("new", now.Add(time.Minute))
	assert.Len(t, l.buckets, 1)
}
