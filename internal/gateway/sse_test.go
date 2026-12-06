package gateway

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readEvent reads one event (up to a blank line) of an SSE stream.
func readEvent(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	var b strings.Builder
	for {
		line, err := r.ReadString('\n')
		require.NoError(t, err, "read so far %q", b.String())
		if line == "\n" {
			return b.String()
		}
		b.WriteString(line)
	}
}

// sseHandler starts an event stream; the test goes on in body.
func sseHandler(body func(w http.ResponseWriter, f http.Flusher, r *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		f, _ := w.(http.Flusher)
		f.Flush()
		body(w, f, r)
	}
}

func TestMCPStreamsEventsAsTheyCome(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	gotFirst := make(chan struct{})
	h.module.handle(sseHandler(func(w http.ResponseWriter, f http.Flusher, _ *http.Request) {
		_, _ = io.WriteString(w, "id: 1\ndata: one\n\n")
		f.Flush()
		select {
		case <-gotFirst:
		case <-time.After(failsafe):
			return
		}
		_, _ = io.WriteString(w, "id: 2\ndata: two\n\n")
	}))
	req := h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{"jsonrpc":"2.0"}`))
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := h.client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
	assert.Equal(t, "no-cache, no-store", resp.Header.Get("Cache-Control"))
	assert.Equal(t, "no", resp.Header.Get("X-Accel-Buffering"))

	r := bufio.NewReader(resp.Body)
	assert.Equal(t, "id: 1\ndata: one\n", readEvent(t, r), "the first event arrives while the module still streams")
	close(gotFirst)
	assert.Equal(t, "id: 2\ndata: two\n", readEvent(t, r))
	_, err = r.ReadByte()
	require.ErrorIs(t, err, io.EOF)
	requireVerified(t, h.module.requests()[0])
}

func TestMCPPingsAnIdleStream(t *testing.T) {
	h := newHarness(t, Options{PingInterval: 10 * time.Millisecond}, CallerOptions{})
	release := make(chan struct{})
	h.module.handle(sseHandler(func(w http.ResponseWriter, _ http.Flusher, _ *http.Request) {
		select {
		case <-release:
		case <-time.After(failsafe):
			return
		}
		_, _ = io.WriteString(w, "data: done\n\n")
	}))
	req := h.request(t, http.MethodGet, "/mcp/hello", "Bearer tok-alice", nil)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := h.client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	r := bufio.NewReader(resp.Body)
	assert.Equal(t, ": ping\n", readEvent(t, r), "the silent stream gets a ping")
	close(release)
	for {
		ev := readEvent(t, r)
		if ev == ": ping\n" {
			continue // more pings may come before the event
		}
		assert.Equal(t, "data: done\n", ev)
		break
	}
}

func TestMCPClientGoneCancelsTheModule(t *testing.T) {
	t.Run("while it streams", func(t *testing.T) {
		h := newHarness(t, Options{}, CallerOptions{})
		cancelled := make(chan struct{})
		h.module.handle(sseHandler(func(w http.ResponseWriter, f http.Flusher, r *http.Request) {
			_, _ = io.WriteString(w, "data: one\n\n")
			f.Flush()
			<-r.Context().Done()
			close(cancelled)
		}))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		req := h.request(t, http.MethodGet, "/mcp/hello", "Bearer tok-alice", nil).WithContext(ctx)
		resp, err := h.client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, "data: one\n", readEvent(t, bufio.NewReader(resp.Body)))
		cancel()
		wait(t, cancelled, "the module's request to be cancelled")
	})

	t.Run("before it answers", func(t *testing.T) {
		h := newHarness(t, Options{}, CallerOptions{})
		arrived, cancelled := make(chan struct{}), make(chan struct{})
		h.module.handle(func(_ http.ResponseWriter, r *http.Request) {
			close(arrived)
			<-r.Context().Done()
			close(cancelled)
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		req := h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(`{}`)).WithContext(ctx)
		errc := make(chan error, 1)
		go func() {
			resp, err := h.client.Do(req)
			if err == nil {
				_ = resp.Body.Close()
			}
			errc <- err
		}()
		wait(t, arrived, "the call to reach the module")
		cancel()
		wait(t, cancelled, "the module's request to be cancelled")
		require.ErrorIs(t, wait(t, errc, "the client to give up"), context.Canceled)
	})
}
