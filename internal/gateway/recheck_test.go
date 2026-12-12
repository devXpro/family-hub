package gateway

// An open answer, an event stream or any other, is checked again every Options.AccessRecheck and cut only when its
// access ended: the token or the grant revoked, the person gone or inactive, the module switched off or the person
// left out of it. A healthy stream, and one whose token merely reached its end of life, stays open.

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
)

const testRecheck = 20 * time.Millisecond

// streamModule is a module's event stream: "data: open" first, then one event per value sent on send, until the hub
// cancels the request, which closes cancelled.
type streamModule struct {
	send      chan string
	cancelled chan struct{}
}

func serveStream(m *fakeModule) *streamModule {
	s := &streamModule{send: make(chan string), cancelled: make(chan struct{})}
	m.handle(sseHandler(func(w http.ResponseWriter, f http.Flusher, r *http.Request) {
		_, _ = io.WriteString(w, "data: open\n\n")
		f.Flush()
		for {
			select {
			case ev := <-s.send:
				_, _ = io.WriteString(w, "data: "+ev+"\n\n")
				f.Flush()
			case <-r.Context().Done():
				close(s.cancelled)
				return
			case <-time.After(failsafe):
				return
			}
		}
	}))
	return s
}

// openStream opens an event stream at path and reads its first event.
func openStream(t *testing.T, h *harness, path, auth string) *bufio.Reader {
	t.Helper()
	req := h.request(t, http.MethodGet, path, auth, nil)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := h.client.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	require.Equal(t, http.StatusOK, resp.StatusCode)
	r := bufio.NewReader(resp.Body)
	require.Equal(t, "data: open\n", readEvent(t, r))
	return r
}

// nextEvent sends ev through the module and reads it on the caller's side, skipping pings.
func nextEvent(t *testing.T, s *streamModule, r *bufio.Reader, ev string) {
	t.Helper()
	select {
	case s.send <- ev:
	case <-time.After(failsafe):
		require.FailNow(t, "the module's stream is gone")
	}
	for {
		got := readEvent(t, r)
		if got == ": ping\n" {
			continue
		}
		require.Equal(t, "data: "+ev+"\n", got)
		return
	}
}

// requireEnds reads the caller's stream to its end, which must come cleanly and within failsafe.
func requireEnds(t *testing.T, r *bufio.Reader) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, r)
		done <- err
	}()
	require.NoError(t, wait(t, done, "the stream to end"))
}

// waitRechecks waits until the access was looked up n more times than before.
func waitRechecks(t *testing.T, h *harness, before, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return h.grants.lookups() >= before+n }, failsafe, testRecheck/4,
		"%d re-checks", n)
}

func revoked() *time.Time {
	now := time.Now()
	return &now
}

func TestAnOpenStreamIsCutWhenItsAccessEnds(t *testing.T) {
	tests := []struct {
		name, path, auth, ended string
		end                     func(h *harness)
	}{
		{"its grant is revoked", "/mcp/hello", "Bearer tok-alice", endedGrant, func(h *harness) {
			h.grants.grant("grt_per_alice", func(g *core.Grant) bool { g.RevokedAt = revoked(); return true })
		}},
		{"its grant is gone", "/mcp/hello", "Bearer tok-alice", endedGrant, func(h *harness) {
			h.grants.grant("grt_per_alice", func(*core.Grant) bool { return false })
		}},
		{"its token is revoked", "/mcp/hello", "Bearer tok-alice", endedToken, func(h *harness) {
			h.grants.token("tok-alice", func(tk *core.Token) bool { tk.RevokedAt = revoked(); return true })
		}},
		{"its person is disabled", "/mcp/hello", "Bearer tok-alice", endedPerson, func(h *harness) {
			h.people.set(func(p map[core.PersonID]core.Person) {
				r := p["per_alice"]
				r.DisabledAt = revoked()
				p["per_alice"] = r
			})
		}},
		{"its person's term is over", "/mcp/hello", "Bearer tok-alice", endedPerson, func(h *harness) {
			h.people.set(func(p map[core.PersonID]core.Person) {
				r := p["per_alice"]
				r.AccessUntil = revoked()
				p["per_alice"] = r
			})
		}},
		{"its person moved to another account", "/mcp/hello", "Bearer tok-alice", endedPerson, func(h *harness) {
			h.people.set(func(p map[core.PersonID]core.Person) {
				r := p["per_alice"]
				r.AccountID = "acc_b"
				p["per_alice"] = r
			})
		}},
		{"its person is removed", "/mcp/hello", "Bearer tok-alice", endedPerson, func(h *harness) {
			h.people.set(func(p map[core.PersonID]core.Person) { delete(p, "per_alice") })
		}},
		{"the module is switched off", "/mcp/hello", "Bearer tok-alice", endedModule, func(h *harness) {
			h.registry.disable("acc_a", "hello")
		}},
		{"its person is left out of the module", "/mcp/hello", "Bearer tok-bob", endedModule, func(h *harness) {
			h.registry.selectPeople("hello")
		}},
		{"a native app's person is left out of the module", "/api/notes/events", "Bearer tok-memo", endedModule,
			func(h *harness) { h.registry.selectPeople("notes") }},
		{"a native app's grant is revoked", "/api/notes/events", "Bearer tok-memo", endedGrant, func(h *harness) {
			h.grants.grant("grt_per_bob", func(g *core.Grant) bool { g.RevokedAt = revoked(); return true })
		}},
		{"the module of a native app is switched off", "/api/notes/events", "Bearer tok-memo", endedModule,
			func(h *harness) { h.registry.disable("acc_a", "notes") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{AccessRecheck: testRecheck}, CallerOptions{})
			m := h.module
			if strings.HasPrefix(tt.path, "/api/") {
				m = h.notes
			}
			s := serveStream(m)
			r := openStream(t, h, tt.path, tt.auth)
			waitRechecks(t, h, 0, 2)
			nextEvent(t, s, r, "still-here")

			tt.end(h)
			requireEnds(t, r)
			wait(t, s.cancelled, "the module's request to be cancelled")

			require.Eventually(t, func() bool { return len(h.callEntries()) == 1 }, failsafe, testRecheck)
			call := h.callEntries()[0].ContextMap()
			assert.Equal(t, tt.ended, call["stream_cut"])
			assert.NotContains(t, call, "client_gone")
			assert.EqualValues(t, http.StatusOK, call["status"])
			cut := h.logs.FilterMessage("an open stream is cut: its access ended").AllUntimed()
			require.Len(t, cut, 1)
			assert.Equal(t, tt.ended, cut[0].ContextMap()["ended"])
			h.requireNoSecrets(t, "tok-alice", "tok-memo")
		})
	}
}

func TestAHealthyStreamStaysOpen(t *testing.T) {
	t.Run("through many re-checks", func(t *testing.T) {
		h := newHarness(t, Options{AccessRecheck: testRecheck}, CallerOptions{})
		s := serveStream(h.module)
		r := openStream(t, h, "/mcp/hello", "Bearer tok-alice")
		for _, ev := range []string{"one", "two", "three"} {
			waitRechecks(t, h, h.grants.lookups(), 5)
			nextEvent(t, s, r, ev)
		}
		assert.Zero(t, h.logs.FilterMessageSnippet("is cut").Len())
	})

	t.Run("of the owner and of a person picked, while others are left out", func(t *testing.T) {
		for _, tok := range []string{"tok-alice", "tok-bob"} {
			t.Run(tok, func(t *testing.T) {
				h := newHarness(t, Options{AccessRecheck: testRecheck}, CallerOptions{})
				s := serveStream(h.module)
				r := openStream(t, h, "/mcp/hello", "Bearer "+tok)
				h.registry.selectPeople("hello", "per_bob")
				waitRechecks(t, h, h.grants.lookups(), 3)
				nextEvent(t, s, r, "still-picked")
				assert.Zero(t, h.logs.FilterMessageSnippet("is cut").Len())
			})
		}
	})

	t.Run("when its token reached its end of life and was swept", func(t *testing.T) {
		h := newHarness(t, Options{AccessRecheck: testRecheck}, CallerOptions{})
		s := serveStream(h.module)
		r := openStream(t, h, "/mcp/hello", "Bearer tok-alice")
		h.grants.token("tok-alice", func(tk *core.Token) bool { tk.ExpiresAt = time.Now().Add(-time.Second); return true })
		waitRechecks(t, h, h.grants.lookups(), 3)
		nextEvent(t, s, r, "expired-token")
		h.grants.token("tok-alice", func(*core.Token) bool { return false })
		waitRechecks(t, h, h.grants.lookups(), 3)
		nextEvent(t, s, r, "swept-token")
		assert.Zero(t, h.logs.FilterMessageSnippet("is cut").Len())
	})

	t.Run("when the hub's store fails for a while", func(t *testing.T) {
		h := newHarness(t, Options{AccessRecheck: testRecheck}, CallerOptions{})
		s := serveStream(h.module)
		r := openStream(t, h, "/mcp/hello", "Bearer tok-alice")
		h.grants.fail(errors.New("the database is down"))
		waitRechecks(t, h, h.grants.lookups(), 3)
		nextEvent(t, s, r, "during-the-failure")
		assert.Positive(t, h.logs.FilterMessageSnippet("could not be checked; it stays open").Len())

		h.grants.fail(nil)
		h.grants.grant("grt_per_alice", func(g *core.Grant) bool { g.RevokedAt = revoked(); return true })
		requireEnds(t, r)
		wait(t, s.cancelled, "the module's request to be cancelled")
	})
}

// serveSlow makes m answer with type ct: head at once, then rest only once release is closed. When the hub cancels the
// request first, the module closes cancelled.
func serveSlow(m *fakeModule, ct, head, rest string) (release, cancelled chan struct{}) {
	release, cancelled = make(chan struct{}), make(chan struct{})
	m.handle(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", ct)
		_, _ = io.WriteString(w, head)
		w.(http.Flusher).Flush()
		select {
		case <-release:
			_, _ = io.WriteString(w, rest)
		case <-r.Context().Done():
			close(cancelled)
		case <-time.After(failsafe):
		}
	})
	return release, cancelled
}

// callInBackground sends a call and reads its whole answer, however it ends, onto the channel.
func callInBackground(t *testing.T, h *harness, method, path, auth, body string) <-chan answer {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := h.request(t, method, path, auth, rd)
	done := make(chan answer, 1)
	go func() {
		resp, err := h.client.Do(req)
		if err != nil {
			done <- answer{}
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		done <- answer{status: resp.StatusCode, body: b}
	}()
	return done
}

func TestASlowAnswerIsCutWhenItsAccessEnds(t *testing.T) {
	const ping = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	tests := []struct {
		name, method, path, auth, body, ct, ended string
		end                                       func(h *harness)
	}{
		{"a JSON answer of the MCP door, its grant revoked", http.MethodPost, "/mcp/hello", "Bearer tok-alice", ping,
			"application/json", endedGrant, func(h *harness) {
				h.grants.grant("grt_per_alice", func(g *core.Grant) bool { g.RevokedAt = revoked(); return true })
			}},
		{"chunked lines of the app API, its module switched off", http.MethodGet, "/api/notes/export", "Bearer tok-memo",
			"", "application/x-ndjson", endedModule, func(h *harness) { h.registry.disable("acc_a", "notes") }},
		{"a download of the app API, its token revoked", http.MethodGet, "/api/notes/export", "Bearer tok-memo", "",
			"application/octet-stream", endedToken, func(h *harness) {
				h.grants.token("tok-memo", func(tk *core.Token) bool { tk.RevokedAt = revoked(); return true })
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, Options{AccessRecheck: testRecheck}, CallerOptions{})
			m := h.module
			if strings.HasPrefix(tt.path, "/api/") {
				m = h.notes
			}
			_, cancelled := serveSlow(m, tt.ct, "first part\n", "second part\n")
			done := callInBackground(t, h, tt.method, tt.path, tt.auth, tt.body)
			waitRechecks(t, h, 0, 2)

			tt.end(h)
			wait(t, cancelled, "the module's request to be cancelled")
			a := wait(t, done, "the answer")
			assert.Equal(t, http.StatusOK, a.status)
			assert.Equal(t, "first part\n", string(a.body), "nothing the module sends after the cut goes out")

			require.Eventually(t, func() bool { return len(h.callEntries()) == 1 }, failsafe, testRecheck)
			call := h.callEntries()[0].ContextMap()
			assert.Equal(t, tt.ended, call["stream_cut"])
			assert.NotContains(t, call, "client_gone")
			cut := h.logs.FilterMessage("an open stream is cut: its access ended").AllUntimed()
			require.Len(t, cut, 1)
			assert.Equal(t, tt.ended, cut[0].ContextMap()["ended"])
			h.requireNoSecrets(t, "tok-alice", "tok-memo")
		})
	}
}

func TestEveryAnswerOfANamedCallerIsWatched(t *testing.T) {
	t.Run("a slow JSON answer whose access holds stays whole", func(t *testing.T) {
		h := newHarness(t, Options{AccessRecheck: testRecheck}, CallerOptions{})
		release, _ := serveSlow(h.module, "application/json", `{"jsonrpc":"2.0","id":1,`, `"result":{}}`)
		done := callInBackground(t, h, http.MethodPost, "/mcp/hello", "Bearer tok-alice",
			`{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		waitRechecks(t, h, 0, 5)
		close(release)
		a := wait(t, done, "the answer")
		assert.Equal(t, http.StatusOK, a.status)
		assert.Equal(t, `{"jsonrpc":"2.0","id":1,"result":{}}`, string(a.body))
		assert.Zero(t, h.logs.FilterMessageSnippet("is cut").Len())
	})

	t.Run("an event stream of the public sub-path", func(t *testing.T) {
		h := newHarness(t, Options{AccessRecheck: testRecheck}, CallerOptions{})
		s := serveStream(h.notes)
		r := openStream(t, h, "/api/notes/public/v1/events", "")
		time.Sleep(5 * testRecheck)
		nextEvent(t, s, r, "public")
		assert.Zero(t, h.grants.lookups(), "nobody is named there, so nothing is re-checked")
	})
}

func TestAccessRecheckDefaultsToAMinute(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	assert.Equal(t, time.Minute, h.gw.recheck)
	assert.Panics(t, func() {
		d := h.gw.deps
		d.Grants = nil
		New(d, Options{})
	}, "the gateway is never built without the grants")
}
