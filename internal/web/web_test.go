package web

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
)

var bigJS = "console.log(" + strings.Repeat(`"family-hub",`, 400) + ")"

// The cache headers of the gatekeeper's SPA handler: pages and public files revalidate, hashed assets are immutable.
const (
	revalidate = "no-cache"
	immutable  = "public, max-age=31536000, immutable"
)

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":            {Data: []byte(`<!doctype html><html><head><script type="module" src="/assets/index-abc.js"></script></head><body><div id="root"></div></body></html>`)},
		"theme.js":              {Data: []byte(`document.documentElement.dataset.theme='dark'`)},
		"manifest.webmanifest":  {Data: []byte(`{"name":"Family Hub"}`)},
		"favicon.svg":           {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		"assets/index-abc.js":   {Data: []byte(bigJS)},
		"assets/index-abc.css":  {Data: []byte(`body{margin:0}`)},
		".gitkeep":              {Data: nil},
		"assets/.hidden-secret": {Data: []byte("nope")},
	}
}

// engine registers the SPA next to stand-ins for every route the other packages own, so a
// conflict between them would panic here, and a test can see the SPA never answers for them.
func engine(t *testing.T, rt core.RouteRegistrar) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	owned := func(c *gin.Context) { c.JSON(http.StatusTeapot, gin.H{"owner": "other"}) }
	r.GET("/healthz", owned)
	r.GET("/.well-known/oauth-authorization-server", owned)
	r.GET("/.well-known/openid-configuration", owned)
	r.GET("/.well-known/oauth-protected-resource/mcp/:id", owned)
	r.POST("/oauth/register", owned)
	r.GET("/oauth/authorize", owned)
	r.POST("/oauth/token", owned)
	r.GET("/api/oauth/txn/:txn", owned)
	r.POST("/api/oauth/txn/:txn/approve", owned)
	r.GET("/api/me", owned)
	r.GET("/api/account", owned)
	r.GET("/api/admin/modules", owned)
	r.POST("/mcp/:id", owned)
	r.GET("/mcp/:id/*rest", owned)
	rt.RegisterRoutes(r)
	return r
}

func do(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestRoutes(t *testing.T) {
	h := engine(t, NewFS(testFS()))
	const html, js, css, text = "text/html; charset=utf-8", "text/javascript; charset=utf-8", "text/css; charset=utf-8", "text/plain; charset=utf-8"
	tests := []struct {
		name, path  string
		status      int
		contentType string
		cache       string
		bodyHas     string
		coop        bool
	}{
		{"root", "/", 200, html, revalidate, `<div id="root">`, true},
		{"login", "/login", 200, html, revalidate, `<div id="root">`, true},
		{"setup, the token stays in the fragment", "/setup", 200, html, revalidate, `<div id="root">`, true},
		{"join", "/join", 200, html, revalidate, `<div id="root">`, true},
		{"connect-app, the fragment stays out of the request", "/connect-app", 200, html, revalidate, `<div id="root">`, true},
		{"consent keeps the assistant's opener", "/consent?txn=txn_abc", 200, html, revalidate, `<div id="root">`, false},
		{"connect", "/connect", 200, html, revalidate, `<div id="root">`, true},
		{"account", "/account", 200, html, revalidate, `<div id="root">`, true},
		{"account sub-page", "/account/passkeys", 200, html, revalidate, `<div id="root">`, true},
		{"farewell after delete", "/account/deleted", 200, html, revalidate, `<div id="root">`, true},
		{"notification settings", "/account/notifications", 200, html, revalidate, `<div id="root">`, true},
		{"a module's tab", "/tab/chores", 200, html, revalidate, `<div id="root">`, true},
		{"a module's screen without a tab", "/module/chores", 200, html, revalidate, `<div id="root">`, true},
		{"a live session's viewer", "/live/browser/l-0123456789abcdef", 200, html, revalidate, `<div id="root">`, true},
		{"admin", "/admin", 200, html, revalidate, `<div id="root">`, true},
		{"admin deep link", "/admin/modules/school", 200, html, revalidate, `<div id="root">`, true},
		{"hashed js", "/assets/index-abc.js", 200, js, immutable, "family-hub", true},
		{"hashed css", "/assets/index-abc.css", 200, css, immutable, "margin", true},
		{"missing asset is not html", "/assets/index-old.js", 404, text, "no-store", "not found", true},
		{"hidden asset", "/assets/.hidden-secret", 404, text, "no-store", "not found", true},
		{"public file", "/theme.js", 200, js, revalidate, "dataset.theme", true},
		{"manifest", "/manifest.webmanifest", 200, "application/manifest+json", revalidate, "Family Hub", true},
		{"icon", "/favicon.svg", 200, "image/svg+xml", revalidate, "<svg", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, h, http.MethodGet, tt.path)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			assert.Equal(t, tt.contentType, rec.Header().Get("Content-Type"))
			assert.Equal(t, tt.cache, rec.Header().Get("Cache-Control"))
			assert.Contains(t, rec.Body.String(), tt.bodyHas)
			assert.Equal(t, CSP(), rec.Header().Get("Content-Security-Policy"))
			assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
			assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
			assert.Equal(t, "max-age=31536000", rec.Header().Get("Strict-Transport-Security"))
			if tt.coop {
				assert.Equal(t, "same-origin", rec.Header().Get("Cross-Origin-Opener-Policy"))
			} else {
				assert.Empty(t, rec.Header().Get("Cross-Origin-Opener-Policy"))
			}
		})
	}
}

// TestOthersPaths checks the SPA answers nothing that belongs to another package, and nothing outside §5.2.
func TestOthersPaths(t *testing.T) {
	h := engine(t, NewFS(testFS()))
	for _, p := range []string{"/healthz", "/.well-known/openid-configuration", "/oauth/authorize", "/api/me", "/api/account", "/api/admin/modules", "/api/oauth/txn/txn_1", "/mcp/school/x"} {
		rec := do(t, h, http.MethodGet, p)
		assert.Equal(t, http.StatusTeapot, rec.Code, p)
		assert.Empty(t, rec.Header().Get("Content-Security-Policy"), p)
	}
	// /legacy/... is a path the hub does not serve: nobody answers it, the SPA neither.
	for _, p := range []string{"/nowhere", "/index.html", "/.gitkeep", "/api", "/assets", "/connect/extra", "/legacy/school/grades"} {
		rec := do(t, h, http.MethodGet, p)
		assert.NotEqual(t, http.StatusOK, rec.Code, p)
		assert.NotContains(t, rec.Body.String(), `<div id="root">`, p)
	}
}

func TestMethods(t *testing.T) {
	h := engine(t, NewFS(testFS()))
	rec := do(t, h, http.MethodPost, "/connect")
	assert.NotEqual(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `<div id="root">`)

	rec = do(t, h, http.MethodHead, "/assets/index-abc.js")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Zero(t, rec.Body.Len())
	assert.Equal(t, strconv.Itoa(len(bigJS)), rec.Header().Get("Content-Length"))

	rec = do(t, h, http.MethodHead, "/consent")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Zero(t, rec.Body.Len())
}

func TestCSPIsStrict(t *testing.T) {
	csp := CSP()
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "connect-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'self'"} {
		assert.Contains(t, csp, want)
	}
	// The production SPA registers no service worker; only the mock preview (web/vite.config.ts) allows one.
	assert.Contains(t, csp, "worker-src 'none'")
	for _, bad := range []string{"unsafe-inline", "unsafe-eval", "*", "http:", "https:"} {
		assert.NotContains(t, csp, bad)
	}
}

func TestNotBuilt(t *testing.T) {
	h := engine(t, NewFS(fstest.MapFS{".gitkeep": {Data: nil}}))
	rec := do(t, h, http.MethodGet, "/connect")
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), "make web")
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.NotEmpty(t, rec.Header().Get("Strict-Transport-Security"))
	assert.Equal(t, CSP(), rec.Header().Get("Content-Security-Policy"))
	// The assets of a build that is not there are plain 404s.
	assert.Equal(t, http.StatusNotFound, do(t, h, http.MethodGet, "/assets/index-abc.js").Code)
}

// TestEmbedded works whether or not `make web` ran before `go test`: the real build or the 503 hint, and the log
// says which.
func TestEmbedded(t *testing.T) {
	obs, logs := observer.New(zap.InfoLevel)
	rt := New(zap.New(obs))
	rec := do(t, engine(t, rt), http.MethodGet, "/")
	require.Equal(t, 1, logs.Len())
	switch rec.Code {
	case http.StatusOK:
		assert.Contains(t, rec.Body.String(), `<div id="root">`)
		assert.Equal(t, "webui: serving the SPA", logs.All()[0].Message)
		// Every public file of the real build gets its own route.
		for _, name := range rt.public {
			assert.Equal(t, http.StatusOK, do(t, engine(t, rt), http.MethodGet, "/"+name).Code, name)
		}
	case http.StatusServiceUnavailable:
		assert.Equal(t, zap.WarnLevel, logs.All()[0].Level)
	default:
		t.Fatalf("status %d", rec.Code)
	}
}

// TestModule wires the package the way cmd/hub does: fx collects the group "routes".
func TestModule(t *testing.T) {
	var routes []core.RouteRegistrar
	app := fxtest.New(t,
		fx.Supply(zap.NewNop()),
		Module,
		fx.Invoke(fx.Annotate(func(rs []core.RouteRegistrar) { routes = rs }, fx.ParamTags(`group:"routes"`))),
	)
	app.RequireStart()
	defer app.RequireStop()
	require.Len(t, routes, 1)
	rec := do(t, engine(t, routes[0]), http.MethodGet, "/consent")
	assert.Contains(t, []int{http.StatusOK, http.StatusServiceUnavailable}, rec.Code)
}

var appLinks = core.AppLinks{AppleAppIDs: []string{"ABCDE12345.com.example.familyhub"}, Scheme: "familyhub",
	AppStoreURL: "https://apps.apple.com/us/app/family-hub-ai/id1234567890?l=en&mt=8", Name: "Family Hub AI"}

// withLinks serves testFS with links, as Module does.
func withLinks(t *testing.T, fsys fstest.MapFS, links core.AppLinks) *gin.Engine {
	t.Helper()
	patched, err := withAppLinks(fsys, links)
	require.NoError(t, err)
	rt, err := newRoutes(patched, nil)
	require.NoError(t, err)
	return engine(t, rt)
}

// TestAppLinksMeta: the settings reach the SPA as meta tags at the end of the head, with the Smart App Banner, on
// every client route; the rest of the build is untouched.
func TestAppLinksMeta(t *testing.T) {
	h := withLinks(t, testFS(), appLinks)
	want := `<meta name="fh-app-scheme" content="familyhub" />` +
		`<meta name="fh-app-store-url" content="https://apps.apple.com/us/app/family-hub-ai/id1234567890?l=en&amp;mt=8" />` +
		`<meta name="apple-itunes-app" content="app-id=1234567890" />` +
		`<meta name="fh-app-name" content="Family Hub AI" />`
	for _, p := range []string{"/", "/join", "/consent", "/account/passkeys"} {
		rec := do(t, h, http.MethodGet, p)
		require.Equal(t, http.StatusOK, rec.Code, p)
		body := rec.Body.String()
		assert.Contains(t, body, `</script>`+want+`</head>`, p)
		assert.Equal(t, strconv.Itoa(len(body)), rec.Header().Get("Content-Length"), p)
	}
	// The ETag is the patched page's: a page cached before the settings changed is fetched again.
	plain := do(t, engine(t, NewFS(testFS())), http.MethodGet, "/join")
	patched := do(t, h, http.MethodGet, "/join")
	assert.NotEqual(t, plain.Header().Get("ETag"), patched.Header().Get("ETag"))
	// Assets and public files are the build's.
	assert.Equal(t, bigJS, do(t, h, http.MethodGet, "/assets/index-abc.js").Body.String())
	assert.Equal(t, `document.documentElement.dataset.theme='dark'`, do(t, h, http.MethodGet, "/theme.js").Body.String())
}

func TestAppLinksMetaEach(t *testing.T) {
	for name, tt := range map[string]struct {
		links      core.AppLinks
		has, hasNo []string
	}{
		"the scheme alone": {core.AppLinks{Scheme: "familyhub"},
			[]string{`<meta name="fh-app-scheme" content="familyhub" />`},
			[]string{"fh-app-store-url", "apple-itunes-app"}},
		"the App Store alone": {core.AppLinks{AppStoreURL: "https://apps.apple.com/app/id42"},
			[]string{`<meta name="fh-app-store-url" content="https://apps.apple.com/app/id42" />`,
				`<meta name="apple-itunes-app" content="app-id=42" />`},
			[]string{"fh-app-scheme"}},
		"the name alone": {core.AppLinks{Name: "Family Hub AI"},
			[]string{`<meta name="fh-app-name" content="Family Hub AI" />`},
			[]string{"fh-app-scheme", "fh-app-store-url", "apple-itunes-app"}},
		"app ids are not the page's business": {core.AppLinks{AppleAppIDs: []string{"ABCDE12345.com.example.app"}},
			nil, []string{"<meta", "ABCDE12345"}},
		"the scheme for Android too": {core.AppLinks{Scheme: "familyhub", Android: true},
			[]string{`<meta name="fh-app-scheme" content="familyhub" /><meta name="fh-app-android" content="on" />`},
			[]string{"fh-app-store-url", "apple-itunes-app"}},
		"Android without a scheme offers nothing": {core.AppLinks{AppStoreURL: "https://apps.apple.com/app/id42",
			Android: true}, []string{"apple-itunes-app"}, []string{"fh-app-android", "fh-app-scheme"}},
		"no Android tag for the iPhone app alone": {appLinks, []string{"fh-app-scheme"}, []string{"fh-app-android"}},
	} {
		t.Run(name, func(t *testing.T) {
			body := do(t, withLinks(t, testFS(), tt.links), http.MethodGet, "/").Body.String()
			for _, s := range tt.has {
				assert.Contains(t, body, s)
			}
			for _, s := range tt.hasNo {
				assert.NotContains(t, body, s)
			}
		})
	}
}

// TestAppLinksNone: without a setting index.html is the build's, byte for byte.
func TestAppLinksNone(t *testing.T) {
	fsys := testFS()
	got, err := withAppLinks(fsys, core.AppLinks{})
	require.NoError(t, err)
	assert.Equal(t, fs.FS(fsys), got)
	rec := do(t, withLinks(t, fsys, core.AppLinks{AppleAppIDs: []string{"ABCDE12345.com.example.app"}}),
		http.MethodGet, "/")
	assert.Equal(t, string(fsys["index.html"].Data), rec.Body.String())
}

func TestAppLinksMetaEscapes(t *testing.T) {
	// The settings are checked at start and hold nothing to escape but the URL's "&"; escaping is kept anyway, so a
	// value can never end the attribute.
	assert.Equal(t, `<meta name="fh-app-scheme" content="a&#34;&gt;&lt;script&gt;" />`,
		appMeta(core.AppLinks{Scheme: `a"><script>`}))
}

func TestAppLinksBuilds(t *testing.T) {
	// A hub that is not built keeps its 503.
	h := withLinks(t, fstest.MapFS{".gitkeep": {Data: nil}}, appLinks)
	assert.Equal(t, http.StatusServiceUnavailable, do(t, h, http.MethodGet, "/join").Code)

	// A build without a head is a programming error, found at start.
	_, err := withAppLinks(fstest.MapFS{"index.html": {Data: []byte(`<html><body></body></html>`)}}, appLinks)
	require.ErrorContains(t, err, "no </head>")

	// The patched file reads the same through Open and Stat as through ReadFile.
	patched, err := withAppLinks(testFS(), appLinks)
	require.NoError(t, err)
	viaRead, err := fs.ReadFile(patched, "index.html")
	require.NoError(t, err)
	f, err := patched.Open("index.html")
	require.NoError(t, err)
	viaOpen, err := io.ReadAll(f)
	require.NoError(t, err)
	info, err := f.Stat()
	require.NoError(t, err)
	require.NoError(t, f.Close())
	assert.Equal(t, viaRead, viaOpen)
	assert.Equal(t, int64(len(viaRead)), info.Size())
	assert.Contains(t, string(viaRead), "apple-itunes-app")
}

// TestEmbeddedWithLinks: the real build, when there is one, has a head for the meta tags.
func TestEmbeddedWithLinks(t *testing.T) {
	rt, err := embedded(nil, appLinks)
	require.NoError(t, err)
	rec := do(t, engine(t, rt), http.MethodGet, "/join")
	if rec.Code == http.StatusServiceUnavailable {
		t.Skip("the SPA is not built (make web)")
	}
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `<meta name="fh-app-name" content="Family Hub AI" /></head>`)
	assert.Contains(t, rec.Body.String(), `<meta name="apple-itunes-app" content="app-id=1234567890" />`)
}

// TestModuleWithLinks: Module reads core.AppLinks from the graph.
func TestModuleWithLinks(t *testing.T) {
	var routes []core.RouteRegistrar
	app := fxtest.New(t,
		fx.Supply(zap.NewNop(), core.AppLinks{Scheme: "familyhub"}),
		Module,
		fx.Invoke(fx.Annotate(func(rs []core.RouteRegistrar) { routes = rs }, fx.ParamTags(`group:"routes"`))),
	)
	app.RequireStart()
	defer app.RequireStop()
	require.Len(t, routes, 1)
	rec := do(t, engine(t, routes[0]), http.MethodGet, "/join")
	if rec.Code == http.StatusServiceUnavailable {
		t.Skip("the SPA is not built (make web)")
	}
	assert.Contains(t, rec.Body.String(), `<meta name="fh-app-scheme" content="familyhub" />`)
}

// TestConnectAppIsServedOnlyToItsOwnNavigations: /connect-app answers the document to a request that no other site
// started (Sec-Fetch-Site none, same-origin or absent) and a small static page to the rest; /join and the other client
// routes are not gated.
func TestConnectAppIsServedOnlyToItsOwnNavigations(t *testing.T) {
	h := engine(t, NewFS(testFS()))
	get := func(path, site string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, site := range []string{"", "none", "same-origin"} {
		rec := get("/connect-app", site)
		assert.Equal(t, http.StatusOK, rec.Code, "site %q", site)
		assert.Contains(t, rec.Body.String(), `<div id="root">`, "site %q", site)
		assert.Contains(t, rec.Header().Get("Vary"), "Sec-Fetch-Site", "site %q", site)
	}
	for _, site := range []string{"cross-site", "same-site", "weird"} {
		rec := get("/connect-app", site)
		assert.Equal(t, http.StatusForbidden, rec.Code, "site %q", site)
		assert.NotContains(t, rec.Body.String(), `<div id="root">`, "site %q", site)
		assert.Contains(t, rec.Body.String(), "Start again in the app", "site %q", site)
		assert.NotContains(t, rec.Body.String(), "<script", "site %q", site)
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"), "site %q", site)
		assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"), "site %q", site)
		// The page's one <style> is allowed by hash; there is no style attribute, which the CSP would block.
		sum := sha256.Sum256([]byte(startAgainCSS))
		assert.Equal(t, strings.Replace(CSP(), "style-src 'self'", "style-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'", 1),
			rec.Header().Get("Content-Security-Policy"), "site %q", site)
		assert.Contains(t, rec.Body.String(), "<style>"+startAgainCSS+"</style>", "site %q", site)
		assert.NotContains(t, rec.Body.String(), "style=", "site %q", site)
		assert.NotContains(t, rec.Header().Get("Content-Security-Policy"), "unsafe-inline", "site %q", site)
		assert.Contains(t, rec.Header().Get("Vary"), "Sec-Fetch-Site", "site %q", site)
		// A HEAD of it is refused alike, and the fragment-bearing link needs nothing from the server.
		head := httptest.NewRequest(http.MethodHead, "/connect-app", nil)
		head.Header.Set("Sec-Fetch-Site", site)
		hr := httptest.NewRecorder()
		h.ServeHTTP(hr, head)
		assert.Equal(t, http.StatusForbidden, hr.Code, "HEAD, site %q", site)
	}
	for _, p := range []string{"/join", "/connect", "/login", "/"} {
		assert.Equal(t, http.StatusOK, get(p, "cross-site").Code, "%s is open to a cross-site navigation", p)
	}
}

// testAndroid is an Android app the hub serves: an example applicationId and the SHA-256 of "a", no real app's.
var testAndroid = core.AndroidApp{Package: "org.example.familyapp",
	CertDigests: []string{"CA:97:81:12:CA:1B:BD:CA:FA:C2:31:B3:9A:23:DC:4D:A7:86:EF:F8:14:7C:4E:72:B9:80:77:85:AF:EE:48:BB"}}

// customTab is the first load of an Android app's Chrome Custom Tab as Chrome sends it: cross-site, the app as the
// referrer, a top-level document navigation (docs/SECURITY.md, "App connect"). Each change names a header to set
// ("" deletes it).
func customTab(path string, change map[string]string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "document")
	req.Header.Set("Referer", "android-app://org.example.familyapp/")
	for k, v := range change {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	return req
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestConnectAppLetsTheAndroidAppsCustomTabThrough: a hub that serves an Android app also serves /connect-app to that
// app's Custom Tab, which Chrome marks cross-site with the app as the referrer; every other cross-site or same-site
// request still gets the static page, and the iPhone's requests are as before.
func TestConnectAppLetsTheAndroidAppsCustomTabThrough(t *testing.T) {
	h := engine(t, NewFS(testFS()).WithAndroidApp(testAndroid))
	const vary = "Sec-Fetch-Site, Sec-Fetch-Mode, Sec-Fetch-Dest, Referer"

	for name, change := range map[string]map[string]string{
		"the origin form":                 nil,
		"without the slash":               {"Referer": "android-app://org.example.familyapp"},
		"a user activation":               {"Sec-Fetch-User": "?1"},
		"the id in another case":          {"Referer": "android-app://Org.Example.FamilyApp/"},
		"the iPhone's sheet":              {"Sec-Fetch-Site": "none", "Referer": "", "Sec-Fetch-Mode": "", "Sec-Fetch-Dest": ""},
		"same-origin":                     {"Sec-Fetch-Site": "same-origin", "Referer": ""},
		"no fetch metadata (old clients)": {"Sec-Fetch-Site": "", "Sec-Fetch-Mode": "", "Sec-Fetch-Dest": "", "Referer": ""},
	} {
		rec := serve(h, customTab("/connect-app", change))
		assert.Equal(t, http.StatusOK, rec.Code, name)
		assert.Contains(t, rec.Body.String(), `<div id="root">`, name)
		assert.Equal(t, vary, rec.Header().Get("Vary"), name)
	}

	for name, change := range map[string]map[string]string{
		"another app":                 {"Referer": "android-app://org.example.other/"},
		"the app's id extended":       {"Referer": "android-app://org.example.familyapp.evil/"},
		"the app's id with a suffix":  {"Referer": "android-app://org.example.familyappx"},
		"a prefix of the app's id":    {"Referer": "android-app://org.example.family/"},
		"a path after the app":        {"Referer": "android-app://org.example.familyapp/path"},
		"two slashes":                 {"Referer": "android-app://org.example.familyapp//"},
		"a query":                     {"Referer": "android-app://org.example.familyapp/?x"},
		"no id":                       {"Referer": "android-app://"},
		"a space before it":           {"Referer": " android-app://org.example.familyapp/"},
		"a port":                      {"Referer": "android-app://org.example.familyapp:443/"},
		"user info":                   {"Referer": "android-app://evil@org.example.familyapp/"},
		"another case":                {"Referer": "ANDROID-APP://org.example.familyapp/"},
		"a web page named like it":    {"Referer": "https://org.example.familyapp/"},
		"plain http":                  {"Referer": "http://org.example.familyapp/"},
		"no Referer":                  {"Referer": ""},
		"an empty Referer":            {"Referer": " "},
		"same-site":                   {"Sec-Fetch-Site": "same-site"},
		"an unknown site":             {"Sec-Fetch-Site": "weird"},
		"a fetch":                     {"Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"},
		"no-cors":                     {"Sec-Fetch-Mode": "no-cors"},
		"a frame":                     {"Sec-Fetch-Dest": "iframe"},
		"no Sec-Fetch-Mode":           {"Sec-Fetch-Mode": ""},
		"no Sec-Fetch-Dest":           {"Sec-Fetch-Dest": ""},
		"a nested navigation's mode":  {"Sec-Fetch-Mode": "nested-navigate"},
		"the referrer only in Origin": {"Referer": "", "Origin": "android-app://org.example.familyapp"},
	} {
		rec := serve(h, customTab("/connect-app", change))
		assert.Equal(t, http.StatusForbidden, rec.Code, name)
		assert.Contains(t, rec.Body.String(), "Start again in the app", name)
		assert.NotContains(t, rec.Body.String(), `<div id="root">`, name)
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"), name)
		assert.Equal(t, vary, rec.Header().Get("Vary"), name)
	}

	// Chrome writes an applicationId with capitals in lower case.
	upper := core.AndroidApp{Package: "org.example.FamilyApp", CertDigests: testAndroid.CertDigests}
	assert.Equal(t, http.StatusOK, serve(engine(t, NewFS(testFS()).WithAndroidApp(upper)), customTab("/connect-app", nil)).Code)

	// Two Referer headers are no single answer.
	req := customTab("/connect-app", nil)
	req.Header.Add("Referer", "android-app://org.example.familyapp/")
	assert.Equal(t, http.StatusForbidden, serve(h, req).Code, "two Referers")

	// A HEAD of the Custom Tab's request passes alike; the other routes are not gated and vary by nothing of it.
	assert.Equal(t, http.StatusOK, serve(h, func() *http.Request {
		r := customTab("/connect-app", nil)
		r.Method = http.MethodHead
		return r
	}()).Code, "HEAD")
	for _, p := range []string{"/join", "/connect", "/"} {
		rec := serve(h, customTab(p, map[string]string{"Referer": "https://evil.example/"}))
		assert.Equal(t, http.StatusOK, rec.Code, p)
		assert.NotContains(t, rec.Header().Values("Vary"), vary, p)
	}
}

// TestConnectAppWithoutTheAndroidApp: a hub that serves no Android app, or one that only takes its pushes (an
// applicationId without signing digests, so no Android app connect), refuses the Custom Tab's request like any
// cross-site one, with the iPhone's gate unchanged.
func TestConnectAppWithoutTheAndroidApp(t *testing.T) {
	for name, rt := range map[string]*Routes{
		"no Android app":      NewFS(testFS()),
		"the zero app":        NewFS(testFS()).WithAndroidApp(core.AndroidApp{}),
		"no signing digests":  NewFS(testFS()).WithAndroidApp(core.AndroidApp{Package: testAndroid.Package}),
		"digests, no package": NewFS(testFS()).WithAndroidApp(core.AndroidApp{CertDigests: testAndroid.CertDigests}),
	} {
		h := engine(t, rt)
		for _, ref := range []string{"android-app://org.example.familyapp/", "android-app://org.example.familyapp"} {
			rec := serve(h, customTab("/connect-app", map[string]string{"Referer": ref}))
			assert.Equal(t, http.StatusForbidden, rec.Code, "%s, %s", name, ref)
			assert.Contains(t, rec.Body.String(), "Start again in the app", name)
			assert.Equal(t, []string{"Sec-Fetch-Site"}, rec.Header().Values("Vary"), name)
		}
		for _, site := range []string{"", "none", "same-origin"} {
			rec := serve(h, customTab("/connect-app", map[string]string{"Sec-Fetch-Site": site, "Referer": ""}))
			assert.Equal(t, http.StatusOK, rec.Code, "%s, site %q", name, site)
			assert.Equal(t, "Sec-Fetch-Site", rec.Header().Get("Vary"), "%s, site %q", name, site)
		}
	}
}

// TestModuleWithAndroidApp: Module reads core.AndroidApp from the graph, so the Custom Tab passes the gate (the
// document, or 503 before `make web`; never the static page).
func TestModuleWithAndroidApp(t *testing.T) {
	var routes []core.RouteRegistrar
	app := fxtest.New(t,
		fx.Supply(zap.NewNop(), testAndroid),
		Module,
		fx.Invoke(fx.Annotate(func(rs []core.RouteRegistrar) { routes = rs }, fx.ParamTags(`group:"routes"`))),
	)
	app.RequireStart()
	defer app.RequireStop()
	require.Len(t, routes, 1)
	h := engine(t, routes[0])
	assert.Contains(t, []int{http.StatusOK, http.StatusServiceUnavailable}, serve(h, customTab("/connect-app", nil)).Code)
	assert.Equal(t, http.StatusForbidden,
		serve(h, customTab("/connect-app", map[string]string{"Referer": "android-app://org.example.other/"})).Code)
}
