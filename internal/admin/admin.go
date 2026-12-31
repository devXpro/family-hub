// Package admin is the module part of the hub's account and superadmin JSON API (docs/SECURITY.md §4 "Account" and
// "Superadmin"). The rest of that API, accounts, members, invites, connections and the audit, is MCP
// Gatekeeper's people service; this package serves the module routes and plugs the modules into the gatekeeper's
// answers (Handler is its people.AccountFields and people.SummaryFields). The connections are the OAuth grants only.
//
// The account comes from the session, always: no account route takes an account id from the client, and no route
// returns another account's setup state or module status, to anyone, the superadmin included. The superadmin routes
// manage the modules and the admin alerts, whose one exception to that rule is an account id with a module id and
// times (internal/alerts).
package admin

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	gkpeople "github.com/devXpro/mcp-gatekeeper/people"

	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/bundle"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
)

// Deps are what the Handler needs.
type Deps struct {
	Site     core.Site
	Sessions core.Sessions
	Store    core.Store
	Modules  *modules.Service
	Caller   core.ModuleCaller
	Alerts   *alerts.Watcher
	Log      *zap.Logger
	Clock    core.Clock // nil: the system clock
	// AccessWatcher, when set, hears who lost a module after a change of its access has committed; nil: nobody.
	AccessWatcher core.AccessWatcher
	// Bundle holds the ticks of the Services card of the bundle (*bundle.Selection); nil: /api/account/bundle is not
	// served.
	Bundle BundleChoices
}

// Handler serves the module routes of /api/account/* and /api/admin/*.
type Handler struct {
	Deps
	log *zap.Logger
	now core.Clock
	lim limits

	iconChecks iconChecks
}

var (
	_ core.RouteRegistrar    = (*Handler)(nil)
	_ gkpeople.AccountFields = (*Handler)(nil)
	_ gkpeople.SummaryFields = (*Handler)(nil)
)

// New returns a Handler.
func New(d Deps) *Handler {
	log := d.Log
	if log == nil {
		log = zap.NewNop()
	}
	clock := d.Clock
	if clock == nil {
		clock = time.Now
	}
	return &Handler{Deps: d, log: log, now: func() time.Time { return clock().UTC() }, lim: newLimits()}
}

// Params is what the fx module needs.
type Params struct {
	fx.In

	Site     core.Site
	Sessions core.Sessions
	Store    core.Store
	Modules  *modules.Service
	Caller   core.ModuleCaller
	Alerts   *alerts.Watcher
	Log      *zap.Logger
	Clock    core.Clock `optional:"true"`
	// AccessWatcher is optional: without one, a change of access tells nobody after it commits.
	AccessWatcher core.AccessWatcher `optional:"true"`
	Bundle        *bundle.Selection
}

// Module provides *Handler and its routes (core.RouteRegistrar in the group "routes"). It needs core.Site,
// core.Sessions, core.Store, *modules.Service (modules.Module), core.ModuleCaller, *alerts.Watcher (alerts.Module)
// and a *zap.Logger; a core.AccessWatcher is optional.
var Module = fx.Module("admin",
	fx.Provide(
		func(p Params) *Handler {
			return New(Deps{Site: p.Site, Sessions: p.Sessions, Store: p.Store, Modules: p.Modules, Caller: p.Caller,
				Alerts: p.Alerts, Log: p.Log.Named("admin"), Clock: p.Clock, AccessWatcher: p.AccessWatcher, Bundle: p.Bundle})
		},
		fx.Annotate(func(h *Handler) core.RouteRegistrar { return h }, fx.ResultTags(`group:"routes"`)),
	),
)

// RegisterRoutes implements core.RouteRegistrar. Every route runs RequireViewer, which also applies the CSRF checks
// of §5.2 to writes; then the role check, then step-up where §5.9 or §5.11 asks for it, so a member is told
// "forbidden" rather than asked for a passkey. A family's module switches, access lists and setup writes need
// step-up too: a setup write can point a module's stored secret at a new address, and a change of access revokes
// connections, so a session alone does not do; a setup write with no values (a re-read) needs none. The bundle's ticks
// need it only when they add a service. A setup write is the owner's, except for a person-scoped module, where
// each person writes their own (setupWriter).
func (h *Handler) RegisterRoutes(r *gin.Engine) {
	viewer := []gin.HandlerFunc{httpx.Middleware(gkpeople.NoStore), httpx.Middleware(h.Sessions.RequireViewer)}
	owner, super := httpx.Middleware(gkpeople.RequireOwner), httpx.Middleware(gkpeople.RequireSuperadmin)
	step := httpx.Middleware(h.Sessions.RequireStepUp)

	acc := r.Group("/api/account", viewer...)
	acc.POST("/modules/:id/enable", owner, step, h.switchModule(true))
	acc.POST("/modules/:id/disable", owner, step, h.switchModule(false))
	acc.PUT("/modules/:id/access", owner, step, h.putAccess)
	acc.GET("/modules/:id/setup", h.getSetup)
	acc.PUT("/modules/:id/setup", h.setupWriter(owner), setupStepUp(step), h.putSetup)
	acc.GET("/modules/:id/status", h.moduleStatus)
	if h.Bundle != nil {
		acc.GET("/bundle", h.getBundle)
		// No step-up middleware: only a change that adds a service needs one, which putBundle decides.
		acc.PUT("/bundle", h.putBundle)
	}
	acc.GET("/icons", h.icons)
	acc.GET("/icons/:id", h.icon)

	adm := r.Group("/api/admin", append(viewer, super)...)
	adm.GET("/modules", h.listModules)
	adm.GET("/modules/kept", h.keptModules)
	adm.GET("/modules/:id/release", h.release)
	adm.POST("/modules/plan", h.plan)
	adm.POST("/modules/:id/deploy", step, h.deploy)
	adm.POST("/modules/:id/rollback", step, h.simpleJob(h.Modules.Rollback))
	adm.POST("/modules/:id/start", step, h.simpleJob(h.Modules.StartModule))
	adm.POST("/modules/:id/stop", step, h.simpleJob(h.Modules.StopModule))
	adm.DELETE("/modules/:id", step, h.removeModule)
	adm.PUT("/modules/:id/secrets", step, h.setSecrets)
	adm.PUT("/modules/:id/visibility", step, h.setVisibility)
	adm.GET("/jobs/:id", h.job)
	adm.GET("/allowlist", h.allowlist)
	adm.GET("/alerts", h.listAlerts)
	adm.GET("/alerts/telegram", h.getTelegram)
	adm.PUT("/alerts/telegram", step, h.putTelegram)
	adm.POST("/alerts/telegram/test", h.testTelegram)
}

// viewer is the signed-in person RequireViewer stored.
func viewer(c *gin.Context) core.Viewer {
	v, _ := core.ViewerFrom(c.Request.Context())
	return v
}

func (h *Handler) ip(c *gin.Context) string {
	return clip(core.ClientIP(c.Request, h.Site.ClientIP), 64)
}

func noContent(c *gin.Context) { c.Status(http.StatusNoContent) }
