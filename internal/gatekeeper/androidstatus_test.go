package gatekeeper

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeStatus is a stand-in for Google's status list: the hub's tests never call Google.
type fakeStatus struct {
	mu       sync.Mutex
	status   int    // the answer's status, 200 by default
	body     string // the list
	cache    string // its Cache-Control
	age      string // its Age
	etag     string // its ETag; with it, a request that names it gets 304
	modified string // its Last-Modified; with it, a request that names it gets 304
	retry    string // its Retry-After
	requests []http.Header
	srv      *httptest.Server
}

func newFakeStatus(t *testing.T, body string) *fakeStatus {
	t.Helper()
	f := &fakeStatus{status: http.StatusOK, body: body}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests = append(f.requests, r.Header.Clone())
		if f.cache != "" {
			w.Header().Set("Cache-Control", f.cache)
		}
		if f.age != "" {
			w.Header().Set("Age", f.age)
		}
		if f.etag != "" {
			w.Header().Set("ETag", f.etag)
			if r.Header.Get("If-None-Match") == f.etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		if f.modified != "" {
			w.Header().Set("Last-Modified", f.modified)
			if r.Header.Get("If-Modified-Since") == f.modified {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		if f.retry != "" {
			w.Header().Set("Retry-After", f.retry)
		}
		w.WriteHeader(f.status)
		_, _ = fmt.Fprint(w, f.body)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeStatus) set(fn func(*fakeStatus)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeStatus) seen() []http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]http.Header(nil), f.requests...)
}

// fakeClock is a clock the test moves.
type fakeClock struct{ t atomic.Int64 }

func newFakeClock() *fakeClock {
	c := &fakeClock{}
	c.t.Store(time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC).UnixNano())
	return c
}

func (c *fakeClock) now() time.Time           { return time.Unix(0, c.t.Load()).UTC() }
func (c *fakeClock) add(d time.Duration)      { c.t.Add(int64(d)) }
func (c *fakeClock) source() func() time.Time { return c.now }

const statusList = `{"entries": {"2c8cdddfd5e03bfc": {"status": "REVOKED", "reason": "KEY_COMPROMISE"},
	"C8966FCB2FBB0D7A": {"status": "SUSPENDED"}}}`

func observedStatus(f *fakeStatus, clock *fakeClock) (*androidStatus, *observer.ObservedLogs) {
	core, logs := observer.New(zapcore.DebugLevel)
	return newAndroidStatus(AndroidStatusSource{URL: f.srv.URL, Client: f.srv.Client()}, zap.New(core),
		clock.source()), logs
}

// TestAndroidStatusFailsClosed: until a list has loaded every certificate counts as revoked, and the refusal is
// logged with the reason, at most once a minute; once the list is in, only its serials count.
func TestAndroidStatusFailsClosed(t *testing.T) {
	f := newFakeStatus(t, "")
	f.set(func(f *fakeStatus) { f.status = http.StatusServiceUnavailable })
	clock := newFakeClock()
	s, logs := observedStatus(f, clock)

	assert.True(t, s.Revoked("123"), "nothing loaded yet: refused")
	refused := logs.FilterMessageSnippet("android app connect refused").All()
	require.Len(t, refused, 1)
	assert.Equal(t, "the first fetch has not finished", refused[0].ContextMap()["why"])

	assert.Equal(t, statusRetryFirst, s.refresh(t.Context()))
	require.Equal(t, 1, logs.FilterMessageSnippet("did not load").Len())
	assert.True(t, s.Revoked("123"), "a failed first fetch: still refused")
	assert.True(t, s.Revoked("456"))
	assert.Equal(t, 1, logs.FilterMessageSnippet("android app connect refused").Len(), "one line a minute")
	clock.add(refusedLogEvery)
	assert.True(t, s.Revoked("123"))
	refused = logs.FilterMessageSnippet("android app connect refused").All()
	require.Len(t, refused, 2)
	assert.Contains(t, refused[1].ContextMap()["why"], "503")

	f.set(func(f *fakeStatus) { f.status, f.body, f.cache = http.StatusOK, statusList, "public, max-age=7200" })
	assert.Equal(t, 2*time.Hour, s.refresh(t.Context()))
	assert.True(t, s.Revoked("2c8cdddfd5e03bfc"), "REVOKED")
	assert.True(t, s.Revoked("c8966fcb2fbb0d7a"), "SUSPENDED, normalised to lower case")
	assert.False(t, s.Revoked("123"), "not listed")
	loaded := logs.FilterMessageSnippet("list loaded").All()
	require.Len(t, loaded, 1)
	assert.EqualValues(t, 2, loaded[0].ContextMap()["entries"])
}

// TestAndroidStatusKeepsTheLastList: a refresh that fails, or answers something that is no list, keeps the last
// list; the retry doubles up to its cap, and a list past statusStale is logged as an error.
func TestAndroidStatusKeepsTheLastList(t *testing.T) {
	f := newFakeStatus(t, statusList)
	clock := newFakeClock()
	s, logs := observedStatus(f, clock)
	assert.Equal(t, statusDefault, s.refresh(t.Context()), "no Cache-Control")

	f.set(func(f *fakeStatus) { f.status = http.StatusInternalServerError })
	var waits []time.Duration
	for range 7 {
		waits = append(waits, s.refresh(t.Context()))
	}
	assert.Equal(t, []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		15 * time.Minute, 15 * time.Minute}, waits)
	assert.True(t, s.Revoked("2c8cdddfd5e03bfc"), "the last list stays")
	assert.False(t, s.Revoked("123"))
	assert.Equal(t, 7, logs.FilterMessageSnippet("the last one stays").FilterLevelExact(zapcore.WarnLevel).Len())

	for _, bad := range []string{`{"no": "entries"}`, `{"entries": {"xyz": {}}}`, `not json`} {
		f.set(func(f *fakeStatus) { f.status, f.body = http.StatusOK, bad })
		s.refresh(t.Context())
		assert.True(t, s.Revoked("2c8cdddfd5e03bfc"), bad)
	}

	clock.add(statusStale + time.Minute)
	f.set(func(f *fakeStatus) { f.status = http.StatusBadGateway })
	s.refresh(t.Context())
	stale := logs.FilterMessageSnippet("stale").FilterLevelExact(zapcore.ErrorLevel).All()
	require.Len(t, stale, 1)
	assert.True(t, s.Revoked("2c8cdddfd5e03bfc"), "even a stale list stays: it still names every key revoked before")

	// An empty list never replaces one with entries: a glitch would drop every revocation.
	f.set(func(f *fakeStatus) { f.status, f.body = http.StatusOK, `{"entries": {}}` })
	s.refresh(t.Context())
	assert.True(t, s.Revoked("2c8cdddfd5e03bfc"), "the last list stays")
	empty := logs.FilterMessageSnippet("came back empty").FilterLevelExact(zapcore.ErrorLevel).All()
	require.Len(t, empty, 1)
	assert.EqualValues(t, 2, empty[0].ContextMap()["entries"])

	f.set(func(f *fakeStatus) { f.body = `{"entries": {"abc": {"status": "REVOKED"}}}` })
	s.refresh(t.Context())
	assert.False(t, s.Revoked("2c8cdddfd5e03bfc"), "a new list with entries replaces the old one")
	assert.True(t, s.Revoked("abc"))
	assert.Equal(t, statusRetryFirst, func() time.Duration {
		f.set(func(f *fakeStatus) { f.status = http.StatusInternalServerError })
		return s.refresh(t.Context())
	}(), "a success resets the retry")
}

// TestAndroidStatusConditional: once a list is in, the hub asks with its ETag and Last-Modified; 304 keeps the list
// and makes it fresh again.
func TestAndroidStatusConditional(t *testing.T) {
	f := newFakeStatus(t, statusList)
	f.set(func(f *fakeStatus) { f.etag, f.cache = `"v1"`, "max-age=3600" })
	clock := newFakeClock()
	s, _ := observedStatus(f, clock)
	s.refresh(t.Context())
	first := s.cur.Load()
	require.NotNil(t, first)

	clock.add(time.Hour)
	assert.Equal(t, time.Hour, s.refresh(t.Context()))
	seen := f.seen()
	require.Len(t, seen, 2)
	assert.Empty(t, seen[0].Get("If-None-Match"), "nothing to compare with yet")
	assert.Equal(t, `"v1"`, seen[1].Get("If-None-Match"))
	assert.Equal(t, "application/json", seen[1].Get("Accept"))
	now := s.cur.Load()
	assert.Same(t, first.list, now.list, "304: the same list")
	assert.Equal(t, clock.now(), now.at, "and fresh again")

	// Last-Modified alone works the same way.
	g := newFakeStatus(t, statusList)
	g.set(func(f *fakeStatus) { f.modified = "Sun, 27 Dec 2026 10:00:00 GMT" })
	s, _ = observedStatus(g, clock)
	s.refresh(t.Context())
	first = s.cur.Load()
	s.refresh(t.Context())
	seen = g.seen()
	require.Len(t, seen, 2)
	assert.Empty(t, seen[0].Get("If-Modified-Since"))
	assert.Equal(t, "Sun, 27 Dec 2026 10:00:00 GMT", seen[1].Get("If-Modified-Since"))
	assert.Empty(t, seen[1].Get("If-None-Match"), "no ETag to send")
	assert.Same(t, first.list, s.cur.Load().list)
}

// TestAndroidStatusRedirects: a redirect is followed only to https on the same host; one to http, to another host or
// past the limit fails the fetch, and the last list stays.
func TestAndroidStatusRedirects(t *testing.T) {
	var hops atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"entries": {}}`)
	}))
	t.Cleanup(other.Close)
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"entries": {}}`)
	}))
	t.Cleanup(plain.Close)
	var target atomic.Pointer[string]
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			http.Redirect(w, r, *target.Load(), http.StatusFound)
		case "/moved":
			_, _ = fmt.Fprint(w, statusList)
		case "/loop":
			hops.Add(1)
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	}))
	t.Cleanup(srv.Close)
	clock := newFakeClock()
	s := newAndroidStatus(AndroidStatusSource{URL: srv.URL + "/status", Client: srv.Client()}, zap.NewNop(),
		clock.source())

	same := srv.URL + "/moved"
	target.Store(&same)
	_, err := s.fetch(t.Context())
	require.NoError(t, err, "https on the same host is followed")
	assert.True(t, s.Revoked("2c8cdddfd5e03bfc"))
	assert.Nil(t, srv.Client().CheckRedirect, "the source's own client keeps its rule")

	for name, to := range map[string]string{
		"http":         plain.URL + "/",
		"another host": other.URL + "/",
		"a loop":       srv.URL + "/loop",
	} {
		target.Store(&to)
		_, err := s.fetch(t.Context())
		require.Error(t, err, name)
		assert.True(t, s.Revoked("2c8cdddfd5e03bfc"), "%s: the last list stays", name)
	}
	assert.EqualValues(t, maxRedirects-1, hops.Load(), "the loop is cut at the limit")
}

// TestAndroidStatusLimits: a list past the size cap is refused, an empty first list is taken (there is nothing to
// keep), and an answer's Retry-After lengthens the wait up to a regular refresh.
func TestAndroidStatusLimits(t *testing.T) {
	f := newFakeStatus(t, statusList)
	s, _ := observedStatus(f, newFakeClock())
	s.maxBytes = len(statusList) - 1
	_, err := s.fetch(t.Context())
	require.ErrorContains(t, err, "larger than")
	assert.Nil(t, s.cur.Load())
	s.maxBytes = len(statusList)
	_, err = s.fetch(t.Context())
	require.NoError(t, err, "exactly the cap")

	g := newFakeStatus(t, `{"entries": {}}`)
	s, _ = observedStatus(g, newFakeClock())
	_, err = s.fetch(t.Context())
	require.NoError(t, err)
	assert.False(t, s.Revoked("2c8cdddfd5e03bfc"), "an empty first list is a list")

	for retry, want := range map[string]time.Duration{
		"":                              statusRetryFirst,
		"5":                             statusRetryFirst,
		"600":                           10 * time.Minute,
		"999999":                        statusFloor,
		"soon":                          statusRetryFirst,
		"-3":                            statusRetryFirst,
		"Wed, 21 Oct 2015 07:28:00 GMT": statusRetryFirst,
	} {
		h := newFakeStatus(t, "")
		h.set(func(f *fakeStatus) { f.status, f.retry = http.StatusTooManyRequests, retry })
		s, _ := observedStatus(h, newFakeClock())
		assert.Equal(t, want, s.refresh(t.Context()), "Retry-After %q", retry)
	}
}

func TestFreshness(t *testing.T) {
	for _, tt := range []struct {
		cache, age string
		want       time.Duration
	}{
		{"", "", statusDefault},
		{"public", "", statusDefault},
		{"max-age=bad", "", statusDefault},
		{"max-age=-5", "", statusDefault},
		{"max-age=0", "", statusFloor},
		{"no-cache", "", statusFloor},
		{"no-store, max-age=86400", "", statusFloor},
		{"max-age=60", "", statusFloor},
		{"public, max-age=7200", "", 2 * time.Hour},
		{`max-age="10800", must-revalidate`, "", 3 * time.Hour},
		{"Max-Age=10800", "", 3 * time.Hour},
		{"max-age=10800", "3600", 2 * time.Hour},
		{"max-age=10800", "999999", statusFloor},
		{"max-age=10800", "junk", 3 * time.Hour},
		{"max-age=604800", "", statusCeiling},
		{"max-age=99999999999999", "", statusCeiling},
	} {
		h := http.Header{}
		if tt.cache != "" {
			h.Set("Cache-Control", tt.cache)
		}
		if tt.age != "" {
			h.Set("Age", tt.age)
		}
		assert.Equal(t, tt.want, freshness(h), "%q age %q", tt.cache, tt.age)
	}
}

// TestAndroidStatusLoop: start fetches at once without waiting for it, Revoked is safe while the loop swaps lists,
// and stop ends the loop.
func TestAndroidStatusLoop(t *testing.T) {
	f := newFakeStatus(t, statusList)
	s, _ := observedStatus(f, newFakeClock())
	require.NoError(t, s.start(t.Context()))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				s.Revoked("2c8cdddfd5e03bfc")
			}
		})
	}
	require.Eventually(t, func() bool { return s.cur.Load() != nil }, 5*time.Second, 10*time.Millisecond)
	wg.Wait()
	assert.True(t, s.Revoked("2c8cdddfd5e03bfc"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, s.stop(ctx))
}
