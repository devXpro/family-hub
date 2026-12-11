package gateway

// A module's answer that a browser would render or run from the hub's origin goes out as a download; everything the
// live modules serve passes as it is.

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// passiveTypes are common types, and the MCP ones: they pass unchanged.
var passiveTypes = []string{
	"application/json", "application/json; charset=utf-8", "text/event-stream", "text/plain; charset=utf-8",
	"text/csv", "text/csv; charset=utf-8", "application/pdf", "image/png", "image/jpeg", "image/webp", "image/gif",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"application/vnd.oasis.opendocument.text", "application/vnd.oasis.opendocument.spreadsheet",
	"application/vnd.oasis.opendocument.presentation", "application/octet-stream", `text/plain; name="a,b.txt"`,
}

// activeTypes are rendered or run by a browser; the value is the type the log names.
var activeTypes = map[string]string{
	"text/html":                             "text/html",
	"TEXT/HTML; charset=utf-8":              "text/html",
	"application/xhtml+xml":                 "application/xhtml+xml",
	"image/svg+xml":                         "image/svg+xml",
	"text/css":                              "text/css",
	"text/javascript":                       "text/javascript",
	"application/javascript":                "application/javascript",
	"application/x-javascript":              "application/x-javascript",
	"text/javascript1.5":                    "text/javascript1.5",
	"text/ecmascript":                       "text/ecmascript",
	"application/x-ecmascript":              "application/x-ecmascript",
	"text/jscript":                          "text/jscript",
	"text/livescript":                       "text/livescript",
	"text/xml":                              "text/xml",
	"application/xml":                       "application/xml",
	"application/rss+xml":                   "application/rss+xml",
	"application/atom+xml":                  "application/atom+xml",
	"text/xsl":                              "text/xsl",
	"multipart/x-mixed-replace; boundary=b": "multipart/x-mixed-replace",
	"unknown/unknown":                       "unknown/unknown",
	"application/unknown":                   "application/unknown",
}

func TestPassiveAnswer(t *testing.T) {
	check := func(t *testing.T, h http.Header, status int, length int64, wantType string, wantChanged bool) {
		t.Helper()
		before := h.Clone()
		got, changed := passiveAnswer(h, status, length)
		require.Equal(t, wantChanged, changed, "%v", before)
		assert.Equal(t, wantType, got)
		if !changed {
			assert.Equal(t, before, h, "nothing changes")
			return
		}
		assert.Equal(t, []string{downloadType}, h.Values("Content-Type"))
		assert.Equal(t, []string{"attachment"}, h.Values("Content-Disposition"))
	}
	for _, ct := range passiveTypes {
		check(t, http.Header{"Content-Type": {ct}}, http.StatusOK, -1, "", false)
	}
	for ct, logged := range activeTypes {
		check(t, http.Header{"Content-Type": {ct}}, http.StatusOK, 10, logged, true)
	}
	for _, ct := range []string{"", "text", "text/", "*/*", "text/plain, text/html", "text/plain;a=b, text/html",
		`text/plain; charset="utf-8`, "text/plain; charset=utf-8; charset=latin1", "text/plain{", "text/pl\u0430in"} {
		check(t, http.Header{"Content-Type": {ct}}, http.StatusOK, 10, typeUnparsable, true)
	}
	check(t, http.Header{"Content-Type": {"text/plain", "text/html"}}, http.StatusOK, 10, typeSeveral, true)
	check(t, http.Header{"Content-Type": {"application/json", "application/json"}}, http.StatusOK, 10, typeSeveral,
		true)

	t.Run("no type", func(t *testing.T) {
		check(t, http.Header{}, http.StatusOK, -1, typeMissing, true)
		check(t, http.Header{}, http.StatusOK, 12, typeMissing, true)
		check(t, http.Header{}, http.StatusNotFound, -1, typeMissing, true)
		check(t, http.Header{}, http.StatusOK, 0, "", false)
		check(t, http.Header{}, http.StatusAccepted, 0, "", false)
		check(t, http.Header{}, http.StatusNoContent, -1, "", false)
		check(t, http.Header{}, http.StatusNotModified, -1, "", false)
	})
}

// TestModuleAnswersAreServedPassive goes through every door: an active type, or none at all, becomes a download with
// the same bytes; the live modules' types pass unchanged; the security headers stay.
func TestModuleAnswersAreServedPassive(t *testing.T) {
	const script = "alert(document.cookie)"
	doors := []struct {
		name, method, path, auth, door, route string
		module                                func(h *harness) *fakeModule
	}{
		{"the public sub-path", http.MethodGet, "/api/notes/public/v1/files/x", "", doorPublic, "/api/:id/*rest",
			func(h *harness) *fakeModule { return h.notes }},
		{"the app API", http.MethodGet, "/api/notes/files/x", "Bearer tok-memo", doorApp, "/api/:id/*rest",
			func(h *harness) *fakeModule { return h.notes }},
		{"the MCP door", http.MethodGet, "/mcp/hello", "Bearer tok-alice", doorMCP, "/mcp/:id",
			func(h *harness) *fakeModule { return h.module }},
	}
	serve := func(m *fakeModule, types []string, body string) {
		m.handle(func(w http.ResponseWriter, _ *http.Request) {
			w.Header()["Content-Type"] = types // nil keeps the module's own server from sniffing one
			_, _ = io.WriteString(w, body)
		})
	}
	for _, d := range doors {
		t.Run(d.name, func(t *testing.T) {
			for _, tt := range []struct {
				name   string
				types  []string // nil: the module sends no Content-Type
				body   string
				logged string
			}{
				{"javascript", []string{"text/javascript"}, script, "text/javascript"},
				{"html", []string{"text/html; charset=utf-8"}, "<!doctype html><title>x</title>", "text/html"},
				{"svg", []string{"image/svg+xml"}, `<svg xmlns="http://www.w3.org/2000/svg"></svg>`, "image/svg+xml"},
				{"css", []string{"text/css"}, "body{}", "text/css"},
				{"no type, which Go would sniff as html", nil, "<html><script>" + script + "</script>", typeMissing},
				{"two types", []string{"text/plain", "text/html"}, "<html>", typeSeveral},
			} {
				t.Run(tt.name, func(t *testing.T) {
					h := newHarness(t, Options{}, CallerOptions{})
					serve(d.module(h), tt.types, tt.body)
					a := h.do(t, h.request(t, d.method, d.path, d.auth, nil))
					require.Equal(t, http.StatusOK, a.status)
					assert.Equal(t, []string{downloadType}, a.header.Values("Content-Type"))
					assert.Equal(t, []string{"attachment"}, a.header.Values("Content-Disposition"))
					assert.Equal(t, "nosniff", a.header.Get("X-Content-Type-Options"))
					assert.Equal(t, gatewayCSP, a.header.Get("Content-Security-Policy"))
					assert.Equal(t, tt.body, string(a.body), "the bytes are the module's")

					warned := h.logs.FilterMessageSnippet("goes out as a download").AllUntimed()
					require.Len(t, warned, 1)
					f := warned[0].ContextMap()
					assert.Equal(t, tt.logged, f["type"])
					assert.Equal(t, d.door, f["door"])
					assert.Equal(t, d.route, f["route"])
					assert.EqualValues(t, http.StatusOK, f["status"])
				})
			}

			t.Run("the live modules' types pass", func(t *testing.T) {
				h := newHarness(t, Options{}, CallerOptions{})
				for _, ct := range passiveTypes {
					if ct == "text/event-stream" {
						continue // TestMCPStreamsEventsAsTheyCome
					}
					serve(d.module(h), []string{ct}, "data")
					a := h.do(t, h.request(t, d.method, d.path, d.auth, nil))
					require.Equal(t, http.StatusOK, a.status)
					assert.Equal(t, []string{ct}, a.header.Values("Content-Type"))
					assert.Empty(t, a.header.Values("Content-Disposition"))
					assert.Equal(t, "nosniff", a.header.Get("X-Content-Type-Options"))
					assert.Equal(t, gatewayCSP, a.header.Get("Content-Security-Policy"))
					assert.Equal(t, "data", string(a.body))
				}
				assert.Zero(t, h.logs.FilterMessageSnippet("goes out as a download").Len())
			})
		})
	}

	t.Run("an answer without a body keeps having no type", func(t *testing.T) {
		h := newHarness(t, Options{}, CallerOptions{})
		h.module.handle(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
		a := h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer tok-alice", strings.NewReader(
			`{"jsonrpc":"2.0","method":"notifications/initialized"}`)))
		require.Equal(t, http.StatusAccepted, a.status)
		assert.Empty(t, a.header.Values("Content-Type"))
		assert.Empty(t, a.header.Values("Content-Disposition"))
	})
}
