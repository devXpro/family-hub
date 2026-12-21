package gateway

import (
	"mime"
	"net/http"
	"sync"
	"time"
)

// pingWriter is the bundle's answer as the MCP SDK writes it. The SDK answers a call with an event stream but writes
// nothing, not even the status, until the result: a long tool call (a module's long poll) would leave a proxy in front
// of the hub (Cloudflare cuts at 100 s) a silent connection. While a tool call runs (keepAlive), pingWriter writes
// ": ping", an SSE comment every client skips, once the answer has been silent for the interval, sending the status
// and the SDK's headers first if they have not gone out. It also gives an event stream the headers of the module door
// (Cache-Control "no-cache, no-store", X-Accel-Buffering "no").
//
// keepAlive is called from the SDK's tool handler, which runs after the SDK has set the answer's headers: a ping
// reads them only after that.
type pingWriter struct {
	w        http.ResponseWriter
	rc       *http.ResponseController
	interval time.Duration

	mu      sync.Mutex
	started bool      // the status went out
	last    time.Time // the last write
	open    bool      // the last write ended at an event boundary or nothing was written
}

func newPingWriter(w http.ResponseWriter, interval time.Duration) *pingWriter {
	return &pingWriter{w: w, rc: http.NewResponseController(w), interval: interval, last: time.Now(), open: true}
}

func (p *pingWriter) Header() http.Header { return p.w.Header() }

func (p *pingWriter) WriteHeader(status int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.writeHeaderLocked(status)
}

func (p *pingWriter) writeHeaderLocked(status int) {
	if p.started {
		return
	}
	p.started = true
	h := p.w.Header()
	if isEventStream(h.Get("Content-Type")) {
		h.Set("Cache-Control", "no-cache, no-store")
		h.Set("X-Accel-Buffering", "no")
	}
	p.w.WriteHeader(status)
}

func (p *pingWriter) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.writeHeaderLocked(http.StatusOK)
	n, err := p.w.Write(b)
	p.last = time.Now()
	if n > 0 {
		p.open = len(b[:n]) >= 2 && string(b[n-2:n]) == "\n\n"
	}
	return n, err
}

// FlushError is what http.ResponseController finds; the SDK flushes every event.
func (p *pingWriter) FlushError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.rc.Flush()
}

// deadline gives the rest of the answer d to be written: once the bundle has its result, an assistant that does not
// read the answer gets its connection cut after d, which frees what the answer holds (the hub's server has no write
// timeout of its own, for the streams). net/http clears it after the request.
func (p *pingWriter) deadline(d time.Duration) {
	_ = p.rc.SetWriteDeadline(time.Now().Add(d)) // a writer without deadlines (a test's recorder) has none
}

// keepAlive pings the answer while a tool call runs; the call stops it when it has its result. stop returns once the
// pings have ended, so whether one went out (pinged) is settled then, and nothing of the answer is touched by the
// pings after it. Whether the answer is an event stream is read here, once: the SDK set the headers before it called
// the tool.
func (p *pingWriter) keepAlive() (stop func()) {
	p.mu.Lock()
	stream := isEventStream(p.w.Header().Get("Content-Type"))
	p.mu.Unlock()
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		t := time.NewTimer(p.interval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
			}
			t.Reset(p.ping(stream))
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			<-ended
		})
	}
}

// pinged reports whether the answer went out already: a ping sent the status and the event stream's headers.
func (p *pingWriter) pinged() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.started
}

// ping writes ": ping" when the answer has been silent for the interval, and returns how long to wait for the next
// look. Only an event stream (stream) at an event boundary is pinged.
func (p *pingWriter) ping(stream bool) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if wait := p.interval - time.Since(p.last); wait > 0 {
		return wait
	}
	if !p.open || !stream {
		return p.interval
	}
	p.writeHeaderLocked(http.StatusOK)
	if _, err := p.w.Write([]byte(": ping\n\n")); err == nil {
		_ = p.rc.Flush()
	}
	p.last = time.Now()
	return p.interval
}

func isEventStream(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && mt == "text/event-stream"
}
