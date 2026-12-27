// Package web serves the SPA (web/, built by `make web` into dist/) from the hub binary, through MCP Gatekeeper's SPA
// handler (webui).
//
// It answers only the SPA's own paths: its client routes get index.html, so a reload of
// /account/passkeys or /consent?txn=… works; hashed assets under /assets/ are cached for a year; the static files of
// web/public (theme.js, the icons, the manifest) revalidate by ETag. Every other path is left to the packages that
// own it (/api, /oauth, /mcp, /.well-known, /healthz).
//
// The iPhone app's links (core.AppLinks) reach the SPA as meta tags in the head of index.html, added when the hub
// starts: fh-app-scheme (FH_APP_SCHEME), fh-app-store-url (FH_APP_STORE_URL) and fh-app-name (FH_APP_NAME), and with
// the App Store URL the Smart App Banner, apple-itunes-app. Without the settings index.html is the build's, byte for byte.
// A hub that also serves the Android app (core.AndroidApp) adds fh-app-android, "on", next to the scheme.
//
// Every answer carries a strict CSP (csp.txt: no inline scripts or styles, no eval), HSTS, frame-ancestors 'none' and
// Referrer-Policy: no-referrer (§5.11). Cross-Origin-Opener-Policy is same-origin everywhere except /consent: that
// page runs inside an assistant's connector window, and COOP would cut the window's tie to the assistant's page.
package web

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/webui"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/slogzap"
)

//go:embed all:dist
var dist embed.FS

// cspFile is shared with web/vite.config.ts, which sends the same policy from the mock preview.
//
//go:embed csp.txt
var cspFile string

// CSP returns the Content-Security-Policy every answer carries.
func CSP() string { return strings.TrimSpace(cspFile) }

// SPARoutes are the client routes of docs/DESIGN.md, in Gin's syntax; each answers index.html. /account/deleted,
// the farewell page after "Delete everything", and /account/notifications are among /account/*; a module's tab is /tab/<id>
// and its screen without a tab (a module the person does not pin) is /module/<id>; a live session's viewer, drawn
// outside the tab shell, is /live/<module>/<session> (contract.LiveViewerPath).
var SPARoutes = []string{
	"/", "/login", "/setup", "/join", "/connect-app", "/consent", "/connect",
	"/account", "/account/*rest", "/admin", "/admin/*rest", "/tab/*rest", "/module/*rest", "/live/*rest",
}

const notBuilt = "The web UI is not built into this hub: run `make web`, then rebuild the hub."

// noOpener are the routes shown inside an assistant's login window: no Cross-Origin-Opener-Policy there.
var noOpener = []string{"/consent"}

// publicName is a top-level file of the build that gets a route of its own: webui's rule, so the hub's route table
// and the handler agree on every file.
var publicName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.[A-Za-z0-9]+$`)

type params struct {
	fx.In

	Log     *zap.Logger
	Links   core.AppLinks   `optional:"true"`
	Android core.AndroidApp `optional:"true"`
}

// Module provides the SPA's routes to the hub (group "routes"). It needs a *zap.Logger; core.AppLinks and
// core.AndroidApp are optional.
var Module = fx.Module("web",
	fx.Provide(fx.Annotate(
		func(p params) (core.RouteRegistrar, error) {
			rt, err := embedded(slogzap.New(p.Log), p.Links)
			if err != nil {
				return nil, err
			}
			return rt.WithAndroidApp(p.Android), nil
		},
		fx.ResultTags(`group:"routes"`),
	)),
)

// Routes serves one SPA build on the hub's engine.
type Routes struct {
	core.RouteRegistrar
	public  []string // the top-level files besides index.html, e.g. "theme.js"
	android string   // the applicationId of the Android app the hub serves (core.AndroidApp.On), or ""
}

// WithAndroidApp lets the Android app's Custom Tab through the gate of /connect-app (connectAppGate) when the hub
// serves that app (core.AndroidApp.On); without it the gate is the iPhone's alone.
func (rt *Routes) WithAndroidApp(app core.AndroidApp) *Routes {
	if app.On() {
		rt.android = app.Package
	}
	return rt
}

// New serves the build embedded in the binary. Before `make web` it answers 503 with a short hint, and says so in the
// log once.
func New(log *zap.Logger) *Routes {
	rt, err := embedded(slogzap.New(log), core.AppLinks{})
	if err != nil {
		panic(err) // the routes are the hub's own: only a programming error gets here
	}
	return rt
}

// NewFS serves the SPA build in fsys (index.html at its root); tests pass an fstest.MapFS.
func NewFS(fsys fs.FS) *Routes {
	rt, err := newRoutes(fsys, nil)
	if err != nil {
		panic(err) // the routes are the hub's own: only a programming error gets here
	}
	return rt
}

func embedded(log *slog.Logger, links core.AppLinks) (*Routes, error) {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, fmt.Errorf("web: %w", err) // the embed pattern guarantees the directory
	}
	if sub, err = withAppLinks(sub, links); err != nil {
		return nil, err
	}
	return newRoutes(sub, log)
}

// newRoutes serves fsys with webui, mounted on the engine with the hub's route table: GET and HEAD for the client
// routes, the hashed assets and the public files.
func newRoutes(fsys fs.FS, log *slog.Logger) (*Routes, error) {
	muxRoutes := make([]string, len(SPARoutes))
	for i, p := range SPARoutes {
		muxRoutes[i] = strings.Replace(p, "*rest", "{rest...}", 1)
	}
	ui, err := webui.New(webui.Options{FS: fsys, Routes: muxRoutes, NoOpener: noOpener, CSP: CSP(),
		NotBuiltHint: notBuilt, Logger: log})
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	public, err := publicFiles(fsys)
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	var table []string
	for _, p := range append(append(slices.Clone(SPARoutes), "/assets/*file"), public...) {
		table = append(table, "GET "+p, "HEAD "+p)
	}
	mounted, err := httpx.Mount(ui, table...)
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	names := make([]string, len(public))
	for i, p := range public {
		names[i] = strings.TrimPrefix(p, "/")
	}
	return &Routes{RouteRegistrar: mounted, public: names}, nil
}

// publicFiles are the routes of the top-level files besides index.html, e.g. "/theme.js", sorted. Such a route can
// never shadow /api, /oauth, /mcp or /healthz.
func publicFiles(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && e.Name() != "index.html" && publicName.MatchString(e.Name()) {
			out = append(out, "/"+e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// connectAppPath is the page the iPhone app opens in a system sheet (app connect).
const connectAppPath = "/connect-app"

// startAgainCSS is the one style of the startAgain page. The page's own CSP forbids inline styles, so it is a <style>
// element allowed by its hash (startAgainCSP), never a style attribute.
const startAgainCSS = `body{font:17px system-ui,sans-serif;text-align:center;padding:20vh 24px 0}h1{font-size:22px}`

// startAgain is what a cross-site navigation to /connect-app gets: no app, no script, no link.
const startAgain = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">` +
	`<meta name="color-scheme" content="light dark"><title>Family Hub</title><style>` + startAgainCSS + `</style></head><body>` +
	`<h1>Start again in the app</h1><p lang="ru">Начните заново в приложении.</p></body></html>`

// startAgainCSP is the hub's CSP with its style source replaced by the hash of startAgainCSS: the page renders as
// designed and nothing else may style it.
func startAgainCSP() string {
	sum := sha256.Sum256([]byte(startAgainCSS))
	return strings.Replace(CSP(), "style-src 'self'", "style-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'", 1)
}

// connectAppGate serves /connect-app only to a request that no other site started: `Sec-Fetch-Site` is none (the
// sheet's own first load, a link from Messages or Mail), same-origin, or absent (an old client). A page of another site
// that navigates or redirects there sends cross-site (or same-site) and gets a small static page instead of the
// document, so it cannot bounce a person's sheet to their real hub (docs/SECURITY.md, "App connect"). /join has no
// such check: its fragment never reaches the server and invites are opened from anywhere. The answer varies by the
// header, so no cache hands one answer to the other kind of request.
//
// android is the applicationId of the Android app the hub serves, or "". Chrome marks the first load of an app's
// Custom Tab cross-site (it navigates from an opaque origin, since an intent's sender is not trusted) and gives it the
// app as the referrer, android-app://<applicationId>/. With android set, a cross-site request also passes when it is
// that app's Custom Tab (androidCustomTab), and the answer varies by Referer, Sec-Fetch-Mode and Sec-Fetch-Dest too.
// No web page can make Chrome send an android-app:// Referer (a page's referrer is its own URL); an app on the phone
// can, and an HTTP redirect of the Custom Tab's first load keeps it (docs/SECURITY.md, "App connect", says what that
// leaves). Without android the gate is the iPhone's alone, byte for byte.
func connectAppGate(android string) gin.HandlerFunc {
	vary := "Sec-Fetch-Site"
	if android != "" {
		vary = "Sec-Fetch-Site, Sec-Fetch-Mode, Sec-Fetch-Dest, Referer"
	}
	return func(c *gin.Context) {
		if c.Request.URL.Path != connectAppPath {
			return
		}
		c.Header("Vary", vary)
		switch c.GetHeader("Sec-Fetch-Site") {
		case "", "none", "same-origin":
			return
		case "cross-site":
			if android != "" && androidCustomTab(c.Request.Header, android) {
				return
			}
		}
		c.Header("Cache-Control", "no-store")
		c.Header("Content-Security-Policy", startAgainCSP())
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("X-Frame-Options", "DENY")
		c.Data(http.StatusForbidden, "text/html; charset=utf-8", []byte(startAgain))
		c.Abort()
	}
}

// androidAppReferrer is the scheme of the referrer Chrome gives a page that an Android app opened.
const androidAppReferrer = "android-app://"

// androidCustomTab reports whether h is the top-level document navigation of the Android app pkg's Custom Tab: one
// Referer, android-app://<pkg>/ (Chrome's form) or android-app://<pkg>, and Sec-Fetch-Mode navigate, Sec-Fetch-Dest
// document. Chrome writes the applicationId in lower case (android-app is a standard scheme there, so its host is
// canonicalised), so the id compares without case; anything else around it, a port, a path or a longer id, fails.
func androidCustomTab(h http.Header, pkg string) bool {
	refs := h.Values("Referer")
	if len(refs) != 1 {
		return false
	}
	id, ok := strings.CutPrefix(refs[0], androidAppReferrer)
	if !ok || !strings.EqualFold(strings.TrimSuffix(id, "/"), pkg) {
		return false
	}
	return h.Get("Sec-Fetch-Mode") == "navigate" && h.Get("Sec-Fetch-Dest") == "document"
}

// RegisterRoutes puts connectAppGate in front of the routes of the SPA (the engine runs it for the routes added after
// it; it looks at one path only) and then mounts them.
func (rt *Routes) RegisterRoutes(r *gin.Engine) {
	r.Use(connectAppGate(rt.android))
	rt.RouteRegistrar.RegisterRoutes(r)
}
