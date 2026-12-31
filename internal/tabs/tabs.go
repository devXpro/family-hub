// Package tabs serves the module tabs of the hub's apps (docs/CONTRACT.md, "Tabs"): the document of a module's tab
// for the signed-in person, the actions of its rows and of the whole document, and the forms those actions open
// (docs/CONTRACT.md, "Forms"). The hub asks the module with a signed identity of scope tab, or form for a form;
// whatever the module answers is checked against the contract and passed on as data, never as markup. The routes are
// under /api/account/modules/{id}, so they run the same session, CSRF and write-limit checks as the module routes of
// package admin. The person's pins of the tabs (which module tabs are in their tab bar) are under /api/me/tabs.
package tabs

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	gkpeople "github.com/devXpro/mcp-gatekeeper/people"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Codes of the answers (docs/SECURITY.md, "Module tabs").
const (
	codeNotFound  = "not_found"
	codeModuleOff = "module_off"
	codeUpstream  = "upstream"
	codeInvalid   = "invalid"
	codeGone      = "gone"
	codeRefused   = "action_refused"
	codeInternal  = "internal"
	// codeRateLimited is the code httpx gives the write limit's 429 too (httpsec.CodeRateLimited).
	codeRateLimited = "rate_limited"
)

// defaultLang is what the module is asked for when the request names no language, or one that is no language tag.
const defaultLang = "en"

// maxLangLen is the longest language tag the hub passes on (RFC 5646's recommended maximum).
const maxLangLen = 35

// maxActionBody caps the body of a tab action: three ids.
const maxActionBody = 2 << 10

// reLang is the shape of a BCP 47 tag: a language and subtags of 1-8 letters or digits ("en", "pt-BR", "zh-Hant-TW").
var reLang = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8})*$`)

// Caller is what the handler needs of the hub's calls to a module; *gateway.Caller implements it.
type Caller interface {
	Tab(ctx context.Context, m core.ModuleID, v core.Viewer, lang string) (contract.TabDocument, error)
	TabPage(ctx context.Context, m core.ModuleID, v core.Viewer, lang, section, row string) (contract.TabPage, error)
	TabAction(ctx context.Context, m core.ModuleID, v core.Viewer, lang string, req contract.TabActionRequest) (
		contract.TabActionResult, error)
	Form(ctx context.Context, m core.ModuleID, v core.Viewer, lang, id string, form contract.Form,
		opener contract.TabActionRequest) (contract.FormState, error)
	FormSubmit(ctx context.Context, m core.ModuleID, v core.Viewer, lang, id string, form contract.Form,
		req contract.FormRequest) (contract.TabActionResult, error)
	TabExport(ctx context.Context, m core.ModuleID, v core.Viewer, lang string, req contract.TabExportRequest) (
		contract.TabExportList, contract.TabExportBundles, error)
}

var _ Caller = (*gateway.Caller)(nil)

// Deps are what the Handler needs.
type Deps struct {
	Sessions core.Sessions
	Modules  *modules.Service
	Caller   Caller
	// Pins keeps the pinned tabs (GET and PUT /api/me/tabs).
	Pins core.TabPinStore
	// Keys are the people's device keys, which a form's bundle is checked against; nil: nobody holds one.
	Keys DeviceKeys
	// People lists the family for the people colours; nil: no colours.
	People PeopleLister
	// Confirms finds the confirmation an answer names (contract.TabActionResult.Confirm); nil: always dropped.
	Confirms ConfirmFinder
	Log      *zap.Logger
	// Now is the clock of the read limit; time.Now when nil.
	Now func() time.Time
}

// Handler serves GET /api/account/modules/{id}/tab, GET .../tab/page, POST /api/account/modules/{id}/tab/action and
// .../tab/export, GET and POST
// /api/account/modules/{id}/forms/{form}, and the pins under /api/me/tabs.
type Handler struct {
	Deps
	log   *zap.Logger
	now   func() time.Time
	reads *readLimit
	// fan is the batch pages' fan-out limit (newFanLimit).
	fan *readLimit
	// revKey is the key of the revs (rev.go), drawn at start and kept in memory only.
	revKey []byte
	// pinsWarned holds the module/form/field keys whose prefill of a pins field was logged already, and the
	// module/form/"bundle:"rule keys of the offered bundles it dropped (prefillBundle).
	pinsWarned sync.Map
	// exportWarned holds the module/rule keys of the dropped export items already logged (warnExportDrop).
	exportWarned sync.Map
}

var _ core.RouteRegistrar = (*Handler)(nil)

// New returns a Handler.
func New(d Deps) *Handler {
	log := d.Log
	if log == nil {
		log = zap.NewNop()
	}
	now := d.Now
	if now == nil {
		now = time.Now
	}
	return &Handler{Deps: d, log: log, now: now, reads: newReadLimit(), fan: newFanLimit(), revKey: newRevKey()}
}

// Params is what the fx module needs. Caller is the gateway's core.ModuleCaller, which must also be a Caller.
type Params struct {
	fx.In

	Sessions core.Sessions
	Modules  *modules.Service
	Caller   core.ModuleCaller
	Store    core.Store
	Notify   *notify.Service
	Log      *zap.Logger
}

// Module provides the routes (core.RouteRegistrar in the group "routes"). It needs core.Sessions, *modules.Service
// (modules.Module), the gateway's core.ModuleCaller (gateway.Module), *notify.Service (notify.Module, the device keys
// of the forms) and a *zap.Logger.
var Module = fx.Module("tabs",
	fx.Provide(
		fx.Annotate(func(p Params) (core.RouteRegistrar, error) {
			c, ok := p.Caller.(Caller)
			if !ok {
				return nil, errors.New("tabs: the module caller cannot ask for tabs")
			}
			return New(Deps{Sessions: p.Sessions, Modules: p.Modules, Caller: c, Pins: p.Store.TabPins(),
				Keys: p.Notify, People: p.Store.People(), Confirms: p.Notify, Log: p.Log.Named("tabs")}), nil
		}, fx.ResultTags(`group:"routes"`)),
	),
)

// RegisterRoutes implements core.RouteRegistrar. Any session may read a tab; the POST runs the CSRF checks of
// RequireViewer and the engine's per-person write limit, like every write under /api/account.
func (h *Handler) RegisterRoutes(r *gin.Engine) {
	g := r.Group("/api/account/modules/:id", httpx.Middleware(gkpeople.NoStore), httpx.Middleware(h.Sessions.RequireViewer))
	g.GET("/tab", h.get)
	g.GET("/tab/page", h.getPage)
	g.GET("/tab/pages", h.getPages)
	g.POST("/tab/action", h.action)
	g.POST("/tab/export", h.export)
	g.GET("/forms/:form", h.getForm)
	g.POST("/forms/:form", h.postForm)

	// The viewer's own pins of the tabs, under /api/me like the notification switches: any session of the person (the
	// app's too), the CSRF checks on the write and the write limit.
	me := r.Group("/api/me/tabs", httpx.Middleware(gkpeople.NoStore), httpx.Middleware(h.Sessions.RequireViewer))
	me.GET("", h.getPins)
	me.PUT("/:module", h.putPin)
}

type errorJSON struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Module  string `json:"module,omitempty"`
}

func fail(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, errorJSON{Error: code, Message: message})
}

func (h *Handler) failUpstream(c *gin.Context, m core.ModuleID) {
	c.AbortWithStatusJSON(http.StatusBadGateway, errorJSON{Error: codeUpstream, Module: string(m),
		Message: "the module " + string(m) + " did not answer"})
}

// get is GET /api/account/modules/{id}/tab?lang=<tag>: the module's tab document for the viewer, in lang, with its
// ETag (304 for an If-None-Match that names it, rev.go). A person reads a module's tab 60 times a minute at most
// (burst 20); past that it is 429 with Retry-After.
func (h *Handler) get(c *gin.Context) {
	m, _, ok := h.tabModule(c)
	if !ok {
		return
	}
	if !h.admitRead(c) {
		return
	}
	v, lang := viewer(c), langOf(c.Query("lang"))
	doc, err := h.Caller.Tab(c.Request.Context(), m, v, lang)
	if err != nil {
		h.failCall(c, m, err)
		return
	}
	h.colorsOf(c.Request.Context(), v.Account.ID).document(&doc)
	h.serveDoc(c, m, revTab, nil, lang, doc)
}

// pageIDsMessage is the 400 of a row's page asked with ids of the wrong shape.
const pageIDsMessage = "section and row must both be ids of the form [A-Za-z0-9._:-], 1 to 128 characters"

// getPage is GET /api/account/modules/{id}/tab/page?section=<id>&row=<id>&lang=<tag>: the page of a row of the viewer's
// tab (contract.TabPage), checked like the document. The same checks as get (session, per-person access, a tab, the
// switch) and the same read limit, and an ETag as the document's. 404 gone when the module says the row is gone for the
// person.
func (h *Handler) getPage(c *gin.Context) {
	m, _, ok := h.tabModule(c)
	if !ok {
		return
	}
	section, row := c.Query("section"), c.Query("row")
	if !contract.ValidTabID(section) || !contract.ValidTabID(row) {
		fail(c, http.StatusBadRequest, codeInvalid, pageIDsMessage)
		return
	}
	if !h.admitRead(c) {
		return
	}
	v, lang := viewer(c), langOf(c.Query("lang"))
	page, err := h.Caller.TabPage(c.Request.Context(), m, v, lang, section, row)
	if errors.Is(err, gateway.ErrPageGone) {
		fail(c, http.StatusNotFound, codeGone, "the row is gone")
		return
	}
	if err != nil {
		h.failCall(c, m, err)
		return
	}
	h.colorsOf(c.Request.Context(), v.Account.ID).page(&page)
	h.serveDoc(c, m, revPage, []string{section, row}, lang, page)
}

// actionBody is the body of POST .../tab/action.
type actionBody struct {
	Section string `json:"section"`
	Row     string `json:"row"`
	Action  string `json:"action"`
}

// idsMessage is the 400 of a tab action, or a form's opener, whose ids have the wrong shape.
const idsMessage = "action must be an id of the form [A-Za-z0-9._:-], 1 to 128 characters, and section and row " +
	"both such ids (an action of a row) or both empty (an action of the document)"

// action is POST /api/account/modules/{id}/tab/action?lang=<tag>: runs an action of a row of the viewer's tab, or of
// the whole document (section and row both ""). 200 {document?, document_rev?, toast?, confirm?, live?} when the module
// did it (confirm: the hub's id of the confirmation the module named, passConfirm; with page=1 and a row, the row's page
// too, withPage), 422 action_refused with the module's own sentence when it refused.
func (h *Handler) action(c *gin.Context) {
	started := time.Now() // an answer may name only a confirmation taken from now on (passConfirm)
	m, _, ok := h.tabModule(c)
	if !ok {
		return
	}
	var body actionBody
	if !decodeBody(c, &body) {
		return
	}
	if !contract.ValidTabActionRequest(contract.TabActionRequest(body)) {
		fail(c, http.StatusBadRequest, codeInvalid, idsMessage)
		return
	}
	v, lang := viewer(c), langOf(c.Query("lang"))
	res, err := h.Caller.TabAction(c.Request.Context(), m, v, lang, contract.TabActionRequest(body))
	if refusal, ok := errors.AsType[*gateway.TabRefusal](err); ok {
		fail(c, http.StatusUnprocessableEntity, codeRefused, refusal.Message)
		return
	}
	if err != nil {
		h.failCall(c, m, err)
		return
	}
	h.answer(c, m, started, lang, body.Section, body.Row, res)
}

// failCall answers a failed call to a module: a module the registry lost is not found, anything else is upstream.
// What went wrong (the status, or the rule of the document broken) is in the gateway's log, never in the answer.
func (h *Handler) failCall(c *gin.Context, m core.ModuleID, err error) {
	switch {
	case errors.Is(err, core.ErrNotFound):
		fail(c, http.StatusNotFound, codeNotFound, "no such module")
	case errors.Is(err, gateway.ErrUpstream):
		h.failUpstream(c, m)
	case httpx.ClientGone(c, h.log, err):
	default:
		h.log.Error("tabs: request failed", zap.String("route", c.FullPath()), zap.String("module", string(m)), zap.Error(err))
		fail(c, http.StatusInternalServerError, codeInternal, "internal error")
	}
}

// tabModule finds module {id} for the viewer: it must exist, be visible to the viewer's account, declare a tab and
// be one the owner did not leave the viewer out of (404 otherwise, the same answer for all four, so a family learns
// nothing of the modules of others and a person left out nothing of a module of their family), and be switched on
// for the account (403 module_off). Every handler calls it first, before it reads a body or calls the module.
func (h *Handler) tabModule(c *gin.Context) (core.ModuleID, contract.Manifest, bool) {
	ctx, id := c.Request.Context(), core.ModuleID(c.Param("id"))
	if !modules.ValidID(id) {
		fail(c, http.StatusNotFound, codeNotFound, "no such module")
		return "", contract.Manifest{}, false
	}
	v := viewer(c)
	a := v.Account.ID
	m, man, err := h.Modules.Get(ctx, id)
	switch {
	case errors.Is(err, core.ErrNotFound):
		fail(c, http.StatusNotFound, codeNotFound, "no such module")
		return "", contract.Manifest{}, false
	case err != nil && httpx.ClientGone(c, h.log, err):
		return "", contract.Manifest{}, false
	case err != nil:
		h.log.Error("tabs: cannot read the module", zap.String("module", string(id)), zap.Error(err))
		fail(c, http.StatusInternalServerError, codeInternal, "internal error")
		return "", contract.Manifest{}, false
	case !modules.Visible(m, a) || man.Tab == nil:
		fail(c, http.StatusNotFound, codeNotFound, "no such module")
		return "", contract.Manifest{}, false
	}
	allowed, err := h.Modules.Allowed(ctx, v.Person, id)
	if err != nil {
		if httpx.ClientGone(c, h.log, err) {
			return "", contract.Manifest{}, false
		}
		h.log.Error("tabs: cannot read the access", zap.String("module", string(id)), zap.Error(err))
		fail(c, http.StatusInternalServerError, codeInternal, "internal error")
		return "", contract.Manifest{}, false
	}
	if !allowed {
		fail(c, http.StatusNotFound, codeNotFound, "no such module")
		return "", contract.Manifest{}, false
	}
	on, err := h.Modules.Enabled(ctx, a, id)
	if err != nil {
		if httpx.ClientGone(c, h.log, err) {
			return "", contract.Manifest{}, false
		}
		h.log.Error("tabs: cannot read the switch", zap.String("module", string(id)), zap.Error(err))
		fail(c, http.StatusInternalServerError, codeInternal, "internal error")
		return "", contract.Manifest{}, false
	}
	if !on {
		fail(c, http.StatusForbidden, codeModuleOff, "the module is switched off for the account")
		return "", contract.Manifest{}, false
	}
	return id, man, true
}

func viewer(c *gin.Context) core.Viewer {
	v, _ := core.ViewerFrom(c.Request.Context())
	return v
}

// langOf is the language tag to ask the module in: s when it is a BCP 47 tag of at most maxLangLen characters,
// otherwise English.
func langOf(s string) string {
	if len(s) > maxLangLen || !reLang.MatchString(s) {
		return defaultLang
	}
	return s
}
