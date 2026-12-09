// Package apnstest is a fake of Apple's push service for tests: an HTTP/2 server over TLS that records every request
// and answers what a test tells it to. Only tests import it.
package apnstest

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/devXpro/family-hub/internal/pushrelay/apns"
)

// Recorded is one request the fake got.
type Recorded struct {
	Path   string
	Major  int // the HTTP version
	Header http.Header
	Body   []byte
}

// Reply is one answer of the fake.
type Reply struct {
	Status int
	Reason string // Apple's reason, "" for none
}

// Server is the fake. It answers 200 unless a test says otherwise.
type Server struct {
	srv *httptest.Server

	mu      sync.Mutex
	reqs    []Recorded
	queue   []Reply // answered first, one per request
	reply   Reply   // answered when the queue is empty
	dropped int     // connections still to drop as soon as they are accepted
}

// New starts a fake that stops with the test.
func New(t testing.TB) *Server {
	t.Helper()
	f := &Server{reply: Reply{Status: http.StatusOK}}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(f.serve))
	f.srv.Listener = &dropListener{Listener: f.srv.Listener, f: f}
	f.srv.EnableHTTP2 = true
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	return f
}

func (f *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.reqs = append(f.reqs, Recorded{Path: r.URL.Path, Major: r.ProtoMajor, Header: r.Header.Clone(), Body: body})
	reply := f.reply
	if len(f.queue) > 0 {
		reply, f.queue = f.queue[0], f.queue[1:]
	}
	f.mu.Unlock()
	if id := r.Header.Get("apns-id"); id != "" {
		w.Header().Set("apns-id", id)
	} else {
		w.Header().Set("apns-id", "00000000-0000-4000-8000-000000000001")
	}
	w.WriteHeader(reply.Status)
	if reply.Reason != "" {
		_, _ = fmt.Fprintf(w, `{"reason":%q}`, reply.Reason)
	}
}

// URL is the fake's base URL.
func (f *Server) URL() string { return f.srv.URL }

// Requests are the requests so far.
func (f *Server) Requests() []Recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reqs)
}

// Answer makes every request from now on answered with this status and reason.
func (f *Server) Answer(status int, reason string) {
	f.mu.Lock()
	f.reply, f.queue = Reply{Status: status, Reason: reason}, nil
	f.mu.Unlock()
}

// Then queues answers for the next requests, one each, before the standing one.
func (f *Server) Then(replies ...Reply) {
	f.mu.Lock()
	f.queue = append(f.queue, replies...)
	f.mu.Unlock()
}

// DropConnections closes the next n connections as soon as they are accepted, before TLS: the client's request
// fails in the connection itself.
func (f *Server) DropConnections(n int) {
	f.mu.Lock()
	f.dropped = n
	f.mu.Unlock()
}

// HTTPClient is an HTTP/2 client that trusts the fake's certificate.
func (f *Server) HTTPClient() *http.Client {
	pool := x509.NewCertPool()
	pool.AddCert(f.srv.Certificate())
	return &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true,
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
}

// Use points c at the fake, for both environments.
func (f *Server) Use(t testing.TB, c *apns.Client) {
	t.Helper()
	c.HTTP = f.HTTPClient()
	t.Cleanup(c.HTTP.CloseIdleConnections)
	c.Hosts = map[string]string{"production": f.URL(), "sandbox": f.URL()}
}

// dropListener closes the connections the fake was told to drop.
type dropListener struct {
	net.Listener
	f *Server
}

func (l *dropListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		l.f.mu.Lock()
		drop := l.f.dropped > 0
		if drop {
			l.f.dropped--
		}
		l.f.mu.Unlock()
		if !drop {
			return c, nil
		}
		_ = c.Close()
	}
}
