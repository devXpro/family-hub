package gateway

import (
	"mime"
	"net/http"
	"time"
)

// answerWriter is the answer of the bundle's SDK server as the SDK writes it: it gives an event stream the headers of
// the module door (Cache-Control "no-cache, no-store", X-Accel-Buffering "no"), and the answer a write deadline
// (deadline).
type answerWriter struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	started bool // the status went out
}

func newAnswerWriter(w http.ResponseWriter) *answerWriter {
	return &answerWriter{w: w, rc: http.NewResponseController(w)}
}

func (a *answerWriter) Header() http.Header { return a.w.Header() }

func (a *answerWriter) WriteHeader(status int) {
	if a.started {
		return
	}
	a.started = true
	h := a.w.Header()
	if isEventStream(h.Get("Content-Type")) {
		h.Set("Cache-Control", "no-cache, no-store")
		h.Set("X-Accel-Buffering", "no")
	}
	a.w.WriteHeader(status)
}

func (a *answerWriter) Write(b []byte) (int, error) {
	a.WriteHeader(http.StatusOK)
	return a.w.Write(b)
}

// FlushError is what http.ResponseController finds; the SDK flushes every event.
func (a *answerWriter) FlushError() error { return a.rc.Flush() }

// deadline gives the answer d to be written: an assistant that does not read it gets its connection cut after d,
// which frees what the answer holds (the hub's server has no write timeout of its own, for the streams). net/http
// clears it after the request.
func (a *answerWriter) deadline(d time.Duration) {
	_ = a.rc.SetWriteDeadline(time.Now().Add(d)) // a writer without deadlines (a test's recorder) has none
}

func isEventStream(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && mt == "text/event-stream"
}
