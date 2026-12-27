package fcm_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/pushrelay/fcm"
	"github.com/devXpro/family-hub/internal/pushrelay/fcm/fcmtest"
)

// TestRefusalRemembered: while Google's token endpoint refuses the service account, a push does not ask it again
// each time. A first refusal is not held; from the second in a row on, every message gets the refusal at once for
// 30 s, then 1, 2, 4 and at most 5 minutes; a token Google hands out clears it, and a later refusal starts over.
func TestRefusalRemembered(t *testing.T) {
	f := fcmtest.New(t)
	c := f.Client()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	c.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	send := func() fcm.Result { return c.Send(context.Background(), request()) }
	refused := func(res fcm.Result, msg string) {
		t.Helper()
		assert.True(t, res.KeyRefused(), msg)
		assert.Equal(t, http.StatusBadRequest, res.Status, msg)
		assert.Equal(t, "invalid_grant", res.Reason, msg)
	}

	f.RefuseTokens(http.StatusBadRequest, 1000)
	refused(send(), "the first refusal")
	require.Equal(t, 1, f.TokenRequests())
	refused(send(), "a first refusal is not held: asked again")
	require.Equal(t, 2, f.TokenRequests())

	// Held: many pushes, at once and in parallel, ask Google nothing.
	for range 20 {
		refused(send(), "held")
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { assert.True(t, send().KeyRefused()) })
	}
	wg.Wait()
	assert.Equal(t, 2, f.TokenRequests(), "no token request while the refusal is held")
	assert.Empty(t, f.Messages())

	// The backoff: 30 s, then twice as long each time, at most 5 minutes.
	asked := 2
	for _, hold := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute,
		5 * time.Minute, 5 * time.Minute} {
		advance(hold - time.Second)
		refused(send(), "still held")
		require.Equal(t, asked, f.TokenRequests(), "held for %v", hold)
		advance(time.Second)
		refused(send(), "asked again")
		asked++
		require.Equal(t, asked, f.TokenRequests(), "asked again after %v", hold)
	}

	// Google takes the key again: the next request after the hold gets a token, and the refusal is forgotten.
	f.RefuseTokens(0, 0)
	advance(5 * time.Minute)
	require.Equal(t, http.StatusOK, send().Status)
	assert.Equal(t, asked+1, f.TokenRequests())
	assert.Equal(t, 1, f.Tokens())

	// A later refusal (the token due again) starts over: a first one is not held.
	advance(55 * time.Minute)
	f.RefuseTokens(http.StatusUnauthorized, 1)
	res := send()
	assert.True(t, res.KeyRefused())
	assert.Equal(t, http.StatusUnauthorized, res.Status)
	assert.Equal(t, http.StatusOK, send().Status, "asked again at once, and Google hands out a token")
	assert.Equal(t, asked+3, f.TokenRequests())
	assert.Equal(t, 2, f.Tokens())
}

// TestRefusalNotHeldForErrors: a token endpoint that cannot be reached, or answers 5xx, is no refusal of the key: it
// is never held, and the next push asks again.
func TestRefusalNotHeldForErrors(t *testing.T) {
	f := fcmtest.New(t)
	c := f.Client()
	f.RefuseTokens(http.StatusServiceUnavailable, 3)
	for i := range 3 {
		res := c.Send(context.Background(), request())
		require.Error(t, res.Err)
		assert.False(t, res.KeyRefused())
		assert.Equal(t, i+1, f.TokenRequests())
	}
	assert.Equal(t, http.StatusOK, c.Send(context.Background(), request()).Status)
}

// TestAssertionBackdated: the assertion says it was issued a minute before the relay's clock, so a clock a little
// ahead of Google's is not a refused key, and it expires within Google's hour of its iat.
func TestAssertionBackdated(t *testing.T) {
	f := fcmtest.New(t)
	c := f.Client()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	c.Now = func() time.Time { return now }
	require.Equal(t, http.StatusOK, c.Send(context.Background(), request()).Status)
	iat, exp := f.IssuedAt()
	assert.Equal(t, now.Add(-time.Minute).Unix(), iat)
	assert.Equal(t, iat+3600, exp, "an hour after iat: Google's longest")
	assert.Greater(t, exp, now.Unix())
}
