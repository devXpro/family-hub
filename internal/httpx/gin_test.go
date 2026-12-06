package httpx

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pkg is a gatekeeper-style package: net/http routes on a ServeMux, behind a middleware of its own.
type pkg struct{}

func (pkg) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/things/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "thing "+r.PathValue("id")+" of "+r.Pattern) //nolint:gosec // G705: a test echo, text/plain
	})
	mux.HandleFunc("DELETE /api/things/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /files/{rest...}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "file "+r.PathValue("rest")) //nolint:gosec // G705: a test echo
	})
}

func TestMount(t *testing.T) {
	mounted, err := Mount(pkg{}, "GET /api/things/:id", "DELETE /api/things/:id", "GET /files/*rest", "HEAD /files/*rest")
	require.NoError(t, err)
	e, logs, _ := newEngine(t)
	mounted.RegisterRoutes(e)

	rec := serve(e, http.MethodGet, "/api/things/t1", nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "thing t1 of GET /api/things/{id}", rec.Body.String(), "the package's own mux and pattern")
	assert.Equal(t, http.StatusNoContent, serve(e, http.MethodDelete, "/api/things/t1", nil, nil).Code)
	assert.Equal(t, "file a/b", serve(e, http.MethodGet, "/files/a/b", nil, nil).Body.String())
	assert.Equal(t, http.StatusOK, serve(e, http.MethodHead, "/files/a", nil, nil).Code)

	// The engine answers what the table does not have, as Gin always did: the JSON 404 for another method (never the
	// mux's 405), a redirect for a trailing slash.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodHead} {
		rec := serve(e, method, "/api/things/t1", nil, nil)
		assert.Equal(t, http.StatusNotFound, rec.Code, method)
		if method != http.MethodHead {
			assert.JSONEq(t, `{"error":"not_found","message":"no such route"}`, rec.Body.String(), method)
		}
		assert.Empty(t, rec.Header().Get("Allow"), method)
	}
	rec = serve(e, http.MethodGet, "/api/things/t1/", nil, nil)
	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/api/things/t1", rec.Header().Get("Location"))

	// The request log names the Gin route, not the mux's pattern, with the status and size the package wrote.
	first := logs.FilterMessage("request").All()[0].ContextMap()
	assert.Equal(t, "/api/things/:id", first["route"])
	assert.EqualValues(t, http.StatusOK, first["status"])
	assert.EqualValues(t, len("thing t1 of GET /api/things/{id}"), first["bytes"])
}

func TestMountRefusesARouteThePackageDoesNotServe(t *testing.T) {
	for _, routes := range [][]string{
		{"POST /api/things/:id"}, // the mux would answer 405
		{"GET /api/others/:id"},  // or 404
		{"GET"}, {"/api/things/:id"}, {"GET api/things"},
	} {
		_, err := Mount(pkg{}, routes...)
		assert.Error(t, err, "%v", routes)
	}
}

type ctxKey struct{}

// TestMiddleware runs net/http middlewares in a Gin chain: the request and the writer they hand on reach the Gin
// handlers, one that answers ends the chain, and a recovered panic ends it too.
func TestMiddleware(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	var seen []string
	tag := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Tagged", "yes")
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, "tagged")))
		})
	}
	count := 0
	counter := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(countingWriter{ResponseWriter: w, n: &count}, r)
		})
	}
	refuse := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	}
	recoverer := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if recover() != nil {
					w.WriteHeader(http.StatusInternalServerError)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
	e := gin.New()
	e.GET("/ok", Middleware(counter), Middleware(tag), func(c *gin.Context) {
		seen = append(seen, c.Request.Context().Value(ctxKey{}).(string))
		c.String(http.StatusOK, "hello")
	})
	e.GET("/refused", Middleware(refuse), func(*gin.Context) { seen = append(seen, "after a refusal") })
	e.GET("/panic", Middleware(recoverer), func(*gin.Context) { panic("boom") },
		func(*gin.Context) { seen = append(seen, "after a panic") })

	rec := serve(e, http.MethodGet, "/ok", nil, nil)
	assert.Equal(t, "hello", rec.Body.String())
	assert.Equal(t, "yes", rec.Header().Get("X-Tagged"))
	assert.Equal(t, 5, count, "the body went through the middleware's writer")
	assert.Equal(t, http.StatusTeapot, serve(e, http.MethodGet, "/refused", nil, nil).Code)
	assert.Equal(t, http.StatusInternalServerError, serve(e, http.MethodGet, "/panic", nil, nil).Code)
	assert.Equal(t, []string{"tagged"}, seen, "nothing runs after a refusal or a recovered panic")
}

type countingWriter struct {
	http.ResponseWriter
	n *int
}

func (w countingWriter) Write(b []byte) (int, error) {
	*w.n += len(b)
	return w.ResponseWriter.Write(b)
}

func TestRequestLogNamesTheRoot(t *testing.T) {
	root := registrar(func(r *gin.Engine) { r.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) }) })
	obsEngine, logs, _ := newEngine(t)
	root.RegisterRoutes(obsEngine)
	serve(obsEngine, http.MethodGet, "/", nil, nil)
	assert.Equal(t, "/{$}", logs.All()[0].ContextMap()["route"])
}

type registrar func(r *gin.Engine)

func (f registrar) RegisterRoutes(r *gin.Engine) { f(r) }
