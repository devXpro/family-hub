package httpx

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/core"
)

// Middleware runs a net/http middleware (the gatekeeper's: httpsec's, a sign-in check) as Gin middleware: the rest
// of the Gin chain is its next handler, and runs with the request and the writer the middleware hands to next (a
// request with the Viewer in its context, a request log's recorder). A middleware that answers without calling
// next, or that recovered a panic of the chain, ends the chain.
func Middleware(mw func(http.Handler) http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		done := false
		mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c.Request = r
			if w != http.ResponseWriter(c.Writer) {
				c.Writer = &writer{ResponseWriter: c.Writer, w: w}
			}
			c.Next()
			done = true
		})).ServeHTTP(c.Writer, c.Request)
		if !done {
			c.Abort()
		}
	}
}

// writer is Gin's writer of a request after a net/http middleware handed the rest of the chain another writer: the
// status, the headers and the body go through that one, which writes to Gin's own underneath, so Gin's view of the
// answer (Status, Size, Written) stays right.
type writer struct {
	gin.ResponseWriter
	w http.ResponseWriter
}

func (w *writer) Header() http.Header               { return w.w.Header() }
func (w *writer) WriteHeader(code int)              { w.w.WriteHeader(code) }
func (w *writer) Write(b []byte) (int, error)       { return w.w.Write(b) }
func (w *writer) WriteString(s string) (int, error) { return io.WriteString(w.w, s) }
func (w *writer) Flush()                            { _ = http.NewResponseController(w.w).Flush() }
func (w *writer) Unwrap() http.ResponseWriter       { return w.w }

// Mount serves a gatekeeper package's net/http routes on the hub's engine. routes are the hub's route table for the
// package, "METHOD /path" in Gin's syntax: each becomes a Gin route that hands the request to a ServeMux holding the
// package's own patterns. So the engine keeps answering everything else as it always did (another method is the
// JSON 404, a trailing slash redirects), and the request log keeps naming the Gin route. Each route must reach one of
// the package's patterns; one that does not is an error, so a route table that drifts from the package fails the
// start instead of answering 404.
func Mount(rr gk.RouteRegistrar, routes ...string) (core.RouteRegistrar, error) {
	mux := http.NewServeMux()
	rr.RegisterRoutes(mux)
	for _, rt := range routes {
		method, path, ok := strings.Cut(rt, " ")
		if !ok || method == "" || !strings.HasPrefix(path, "/") {
			return nil, fmt.Errorf("httpx: route %q is not \"METHOD /path\"", rt)
		}
		req, err := http.NewRequest(method, sample(path), nil) //nolint:noctx // matched against the mux, never sent
		if err != nil {
			return nil, fmt.Errorf("httpx: route %q: %w", rt, err)
		}
		_, pattern := mux.Handler(req)
		if pattern == "" {
			return nil, fmt.Errorf("httpx: route %q reaches none of the package's routes", rt)
		}
	}
	return mounted{h: gin.WrapH(mux), routes: routes}, nil
}

// sample is a request path for the Gin route path: every parameter becomes "x".
func sample(path string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		if strings.HasPrefix(s, ":") || strings.HasPrefix(s, "*") {
			segs[i] = "x"
		}
	}
	return strings.Join(segs, "/")
}

type mounted struct {
	h      gin.HandlerFunc
	routes []string
}

// RegisterRoutes implements core.RouteRegistrar.
func (m mounted) RegisterRoutes(r *gin.Engine) {
	for _, rt := range m.routes {
		method, path, _ := strings.Cut(rt, " ")
		r.Handle(method, path, m.h)
	}
}
