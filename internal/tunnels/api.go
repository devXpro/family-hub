package tunnels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"mime"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	gkpeople "github.com/devXpro/mcp-gatekeeper/people"
	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Audit actions of the tunnel routes: ids and the names of what changed, never a key or an address.
const (
	ActionProfile  = "tunnel.profile"
	ActionRemove   = "tunnel.remove"
	ActionSettings = "tunnel.settings"
	ActionModule   = "tunnel.module"
)

// Codes of the answers (the hub's {"error": …, "message": …}).
const (
	codeInvalid        = "invalid"
	codeInvalidProfile = "invalid_profile" // with "problems"
	codeNotFound       = "not_found"
	codeNoProfile      = "no_profile"
	codeNotApplied     = "not_applied"
	codeTooMany        = "too_many_tunnels"
	codeUnavailable    = "unavailable"
	codeUpstream       = "upstream"
	codeRateLimited    = "rate_limited"
	codeInternal       = "internal"
)

const (
	maxBody         = 16 << 10 // a profile is at most MaxProfileBytes, as a JSON string
	checksPerMinute = 6        // exit checks per tunnel
	syncTimeout     = 10 * time.Second
	maxText         = 200 // the deployer's free texts, cut to this many bytes
)

// timeFormat is RFC 3339 in UTC with milliseconds, as the hub answers times.
const timeFormat = "2006-01-02T15:04:05.000Z07:00"

func rfc3339(t time.Time) string { return t.UTC().Format(timeFormat) }

// optTime is t as an answer's time, or null.
func optTime(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := rfc3339(t)
	return &s
}

// scope is the tunnel a route serves: the hub's own (the superadmin's routes) or the viewer's family's.
type scope struct {
	key     string
	account core.AccountID // "" for the hub's own
}

func (sc scope) hub() bool { return sc.key == HubKey }

func hubScope(*gin.Context) scope { return scope{key: HubKey} }

// familyScope is the viewer's own family: no route takes an account id from the client.
func familyScope(c *gin.Context) scope {
	v := viewer(c)
	return scope{key: AccountKey(v.Account.ID), account: v.Account.ID}
}

// RegisterRoutes implements core.RouteRegistrar: the same routes for the superadmin's hub tunnel (/api/admin/tunnel)
// and for a family owner's own (/api/account/tunnel). Every route runs RequireViewer, which runs the CSRF checks on
// writes, then the role check, then step-up for an upload and a removal (and, inside the handler, for a write that opens
// the home network: stepUp), so a member is told "forbidden" rather than asked for a passkey. The superadmin has no
// route to a family's tunnel.
func (s *Service) RegisterRoutes(r *gin.Engine) {
	step := httpx.Middleware(s.Sessions.RequireStepUp)
	for _, g := range []struct {
		path  string
		guard func(http.Handler) http.Handler
		scope func(*gin.Context) scope
	}{
		{"/api/admin/tunnel", gkpeople.RequireSuperadmin, hubScope},
		{"/api/account/tunnel", gkpeople.RequireOwner, familyScope},
	} {
		grp := r.Group(g.path, httpx.Middleware(gkpeople.NoStore), httpx.Middleware(s.Sessions.RequireViewer),
			httpx.Middleware(g.guard))
		grp.GET("", s.handle(g.scope, s.get))
		grp.PUT("/profile", step, s.handle(g.scope, s.putProfile))
		grp.DELETE("", step, s.handle(g.scope, s.remove))
		grp.PUT("/settings", s.handle(g.scope, s.putSettings))
		grp.PUT("/modules/:id", s.handle(g.scope, s.putModule))
		grp.POST("/check", s.handle(g.scope, s.check))
	}
}

func (s *Service) handle(sc func(*gin.Context) scope, h func(*gin.Context, scope) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := h(c, sc(c)); err != nil && !errors.Is(err, errAnswered) {
			s.fail(c, err)
		}
	}
}

// viewer is the signed-in person RequireViewer stored.
func viewer(c *gin.Context) core.Viewer {
	v, _ := core.ViewerFrom(c.Request.Context())
	return v
}

// apiError is an answer of the hub's error form.
type apiError struct {
	status   int
	code     string
	message  string
	wait     time.Duration // Retry-After of a 429
	problems []Problem     // invalid_profile
}

func (e *apiError) Error() string { return e.message }

func invalid(message string) *apiError {
	return &apiError{status: http.StatusBadRequest, code: codeInvalid, message: message}
}

var errNoModule = &apiError{status: http.StatusNotFound, code: codeNotFound, message: "no such module"}

// fail answers err: an *apiError as it says, anything else 500 internal, logged without its request.
func (s *Service) fail(c *gin.Context, err error) {
	var ae *apiError
	if !errors.As(err, &ae) {
		s.log.Error("tunnels: request failed", zap.String("method", c.Request.Method), zap.String("route", c.FullPath()),
			zap.Error(err))
		httpx.Error(c, http.StatusInternalServerError, codeInternal, "internal error")
		return
	}
	if ae.wait > 0 {
		c.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(ae.wait.Seconds())))))
	}
	if ae.problems != nil {
		c.AbortWithStatusJSON(ae.status, gin.H{"error": ae.code, "message": ae.message, "problems": ae.problems})
		return
	}
	httpx.Error(c, ae.status, ae.code, ae.message)
}

// decode reads a JSON object of at most maxBody bytes into v; unknown fields are ignored.
func decode(c *gin.Context, v any) error {
	r := c.Request
	if r.Body == nil {
		return invalid("the body must be a JSON object")
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, r.Body, maxBody))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return &apiError{status: http.StatusRequestEntityTooLarge, code: codeInvalid,
				message: "the request body is too large"}
		}
		return invalid("the request body could not be read")
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return &apiError{status: http.StatusUnsupportedMediaType, code: codeInvalid, message: "send application/json"}
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' {
		return invalid("the body must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(v); err != nil {
		return invalid("the body is not the expected JSON")
	}
	if dec.More() {
		return invalid("the body holds more than one JSON value")
	}
	return nil
}

// --- the answers ---

// stateJSON is a tunnel as the apps get it (docs/DESIGN.md, "Tunnels"): never a key.
type stateJSON struct {
	Scope     string `json:"scope"` // "hub" or "family"
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
	// Profile is null without one; ProfileError is "unreadable" for a profile this hub cannot open (upload it again).
	Profile      *profileJSON      `json:"profile"`
	ProfileError string            `json:"profile_error,omitempty"`
	KillSwitch   bool              `json:"kill_switch"`
	LAN          bool              `json:"lan"`
	Modules      []moduleJSON      `json:"modules"`
	Status       *tunnelStatusJSON `json:"status"`    // null without a profile, or before the deployer answered
	StatusAt     *string           `json:"status_at"` // when the hub last read the deployer
	Applied      bool              `json:"applied"`   // the deployer runs the hub's latest state
	Incident     *incidentJSON     `json:"incident"`
	Events       []eventJSON       `json:"events"` // the newest first
	UpdatedAt    *string           `json:"updated_at"`
	UpdatedBy    core.PersonID     `json:"updated_by,omitempty"`
}

type profileJSON struct {
	Type            string    `json:"type"`
	Address         string    `json:"address"`
	EndpointHost    string    `json:"endpoint_host"`
	EndpointPort    int       `json:"endpoint_port"`
	PeerFingerprint string    `json:"peer_fingerprint"`
	PresharedKey    bool      `json:"preshared_key"`
	Keepalive       int       `json:"keepalive"`
	MTU             int       `json:"mtu"`
	Warnings        []Problem `json:"warnings"`
	UploadedAt      *string   `json:"uploaded_at"`
}

type moduleJSON struct {
	ID         core.ModuleID `json:"id"`
	Name       string        `json:"name"`
	Eligible   bool          `json:"eligible"` // false: the row stays from before; it can only be turned off
	On         bool          `json:"on"`
	KillSwitch *bool         `json:"kill_switch"` // the overrides; null is the default
	LAN        *bool         `json:"lan"`
	Effective  effectiveJSON `json:"effective"`
	Route      *routeJSON    `json:"route"` // the deployer's view of the module's route; null without one
}

type effectiveJSON struct {
	KillSwitch valueJSON `json:"kill_switch"`
	LAN        valueJSON `json:"lan"`
}

type valueJSON struct {
	Value  bool   `json:"value"`
	Source string `json:"source"` // SourceOverride, SourceModule or SourceTunnel
}

type routeJSON struct {
	State string  `json:"state"`
	Since *string `json:"since"`
	Error string  `json:"error"`
}

type tunnelStatusJSON struct {
	State           string  `json:"state"`
	LatestHandshake *string `json:"latest_handshake"`
	DownSince       *string `json:"down_since"`
	RxBytes         int64   `json:"rx_bytes"`
	TxBytes         int64   `json:"tx_bytes"`
	Error           string  `json:"error"`
}

type incidentJSON struct {
	Since   string `json:"since"`
	Blocked bool   `json:"blocked"`
}

type eventJSON struct {
	Kind string `json:"kind"`
	At   string `json:"at"`
}

// cut is a free text of the deployer as an answer may carry it: valid UTF-8, at most maxText bytes.
func cut(s string) string {
	if !utf8.ValidString(s) {
		return ""
	}
	for len(s) > maxText {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

// view is the answer of rec.
func (s *Service) view(ctx context.Context, sc scope, rec Record) (stateJSON, error) {
	st := s.snapshot()
	out := stateJSON{Scope: "family", KillSwitch: rec.KillSwitch, LAN: rec.LAN, Modules: []moduleJSON{},
		Events: []eventJSON{}, UpdatedAt: optTime(rec.UpdatedAt), UpdatedBy: rec.UpdatedBy, StatusAt: optTime(st.at),
		Applied: s.Deployer != nil && s.applied()}
	if sc.hub() {
		out.Scope = "hub"
	}
	switch {
	case s.Deployer == nil:
		out.Reason = "this hub's deployer does not manage tunnels"
	case st.at.IsZero() && st.failed:
		out.Reason = "the deployer did not answer"
	case st.at.IsZero():
		out.Reason = "the deployer was not asked yet"
	default:
		out.Available, out.Reason = st.status.Available, cut(st.status.Reason)
	}
	if f := rec.Facts; f != nil && rec.hasProfile() {
		warnings := f.Warnings
		if warnings == nil {
			warnings = []Problem{}
		}
		out.Profile = &profileJSON{Type: deployclient.TunnelTypeWireGuard, Address: f.Address,
			EndpointHost: f.EndpointHost, EndpointPort: f.EndpointPort, PeerFingerprint: f.PeerFingerprint,
			PresharedKey: f.PresharedKey, Keepalive: f.Keepalive, MTU: f.MTU, Warnings: warnings,
			UploadedAt: optTime(rec.ProfileAt)}
	}
	if rec.Unreadable {
		out.ProfileError = "unreadable"
	}
	id := WireID(rec.Key)
	if rec.hasProfile() && !st.at.IsZero() {
		for _, t := range st.status.Tunnels {
			if t.ID == id {
				out.Status = &tunnelStatusJSON{State: t.State, LatestHandshake: optTime(t.LatestHandshake.Time),
					DownSince: optTime(t.DownSince.Time), RxBytes: t.RxBytes, TxBytes: t.TxBytes, Error: cut(t.Error)}
			}
		}
	}
	if inc := rec.Incident; inc != nil && inc.RecoveredAt == nil {
		out.Incident = &incidentJSON{Since: rfc3339(inc.Since), Blocked: inc.Blocked}
	}
	for i := len(rec.Events) - 1; i >= 0; i-- {
		out.Events = append(out.Events, eventJSON{Kind: rec.Events[i].Kind, At: rfc3339(rec.Events[i].At)})
	}
	mods, err := s.moduleList(ctx, sc, rec, st)
	if err != nil {
		return stateJSON{}, err
	}
	out.Modules = mods
	return out, nil
}

// candidate is a module a tunnel lists.
type candidate struct {
	name     string
	man      *contract.Manifest // nil: unknown
	eligible bool
}

// candidates are the modules a tunnel may route (eligible) and the ones it has a row of. The hub's tunnel may route
// every deployed module; a family's, the modules the family has on that EligibleForFamily lets through. Nothing else
// of the registry is listed to a family.
func (s *Service) candidates(ctx context.Context, sc scope, rec Record) (map[core.ModuleID]candidate, error) {
	mods, err := s.Registry.List(ctx)
	if err != nil {
		return nil, err
	}
	var switches map[core.ModuleID]core.AccountModule
	if !sc.hub() {
		list, err := s.Hub.Modules().ListAccountModules(ctx, sc.account)
		if err != nil {
			return nil, err
		}
		switches = make(map[core.ModuleID]core.AccountModule, len(list))
		for _, am := range list {
			switches[am.ModuleID] = am
		}
	}
	out := map[core.ModuleID]candidate{}
	for _, m := range mods {
		var man *contract.Manifest
		if parsed, err := modules.ManifestOf(m); err == nil {
			man = &parsed
		}
		eligible := sc.hub() || man != nil && modules.Visible(m, sc.account) && switches[m.ID].Enabled &&
			EligibleForFamily(*man)
		if _, has := rec.Modules[m.ID]; eligible || has {
			out[m.ID] = candidate{name: m.Name, man: man, eligible: eligible}
		}
	}
	for id := range rec.Modules {
		if _, ok := out[id]; !ok {
			out[id] = candidate{name: string(id)} // not deployed now
		}
	}
	return out, nil
}

func (s *Service) moduleList(ctx context.Context, sc scope, rec Record, st statusView) ([]moduleJSON, error) {
	cands, err := s.candidates(ctx, sc, rec)
	if err != nil {
		return nil, err
	}
	id := WireID(rec.Key)
	out := make([]moduleJSON, 0, len(cands))
	for _, m := range slices.Sorted(maps.Keys(cands)) {
		cand, row := cands[m], rec.Modules[m]
		mj := moduleJSON{ID: m, Name: cand.name, Eligible: cand.eligible, On: row.On, KillSwitch: row.KillSwitch,
			LAN: row.LAN}
		ks, lan := KillSwitch(row, cand.man, rec.KillSwitch), LAN(row, rec.LAN)
		mj.Effective = effectiveJSON{KillSwitch: valueJSON{Value: ks.On, Source: ks.Source},
			LAN: valueJSON{Value: lan.On, Source: lan.Source}}
		if row.On && !st.at.IsZero() {
			for _, r := range st.status.Routes {
				if r.Tunnel == id && r.Source.Module == string(m) {
					mj.Route = &routeJSON{State: r.State, Since: optTime(r.Since.Time), Error: cut(r.Error)}
				}
			}
		}
		out = append(out, mj)
	}
	return out, nil
}

// answer writes the state of the tunnel of sc as it is now.
func (s *Service) answer(c *gin.Context, sc scope) error {
	rec, err := s.record(c.Request.Context(), sc.key)
	if err != nil {
		return err
	}
	out, err := s.view(c.Request.Context(), sc, rec)
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// --- the routes ---

// get is GET …/tunnel: the tunnel, its effective values and where each comes from, and the deployer's view.
func (s *Service) get(c *gin.Context, sc scope) error { return s.answer(c, sc) }

type profileBody struct {
	Conf *string `json:"conf"` // the .conf as text, uploaded or scanned from a QR code
}

// putProfile is PUT …/tunnel/profile (step-up) {"conf": "<text>"}: the profile is checked (400 invalid_profile with
// every problem), sealed and stored, replacing the one before; the private key is never answered again.
func (s *Service) putProfile(c *gin.Context, sc scope) error {
	var body profileBody
	if err := decode(c, &body); err != nil {
		return err
	}
	if body.Conf == nil {
		return invalid("conf is required: the profile's text")
	}
	p, problems := ParseProfile(*body.Conf, ParseOptions{PublicEndpoint: !sc.hub(), Reserved: s.opts.Reserved})
	if Refused(problems) {
		return &apiError{status: http.StatusBadRequest, code: codeInvalidProfile, message: "the profile was refused",
			problems: problems}
	}
	ctx, v := c.Request.Context(), viewer(c)
	s.writeMu.Lock()
	err := s.roomFor(ctx, sc)
	if err == nil {
		err = s.Store.SetProfile(ctx, sc.key, sc.account, p, FactsOf(p, problems), Change{By: v.Person.ID, At: s.now()})
	}
	s.writeMu.Unlock()
	if err != nil {
		return err
	}
	s.audit(c, sc, ActionProfile, map[string]string{"peer": p.PeerKey[:fingerprintLen]})
	s.syncAfterChange(ctx)
	return s.answer(c, sc)
}

// roomFor refuses a new tunnel past MaxTunnels; replacing a profile is always fine. writeMu is held.
func (s *Service) roomFor(ctx context.Context, sc scope) error {
	recs, err := s.Store.Tunnels(ctx)
	if err != nil {
		return err
	}
	n := 0
	for _, r := range recs {
		if r.Key == sc.key && r.hasProfile() {
			return nil
		}
		if r.hasProfile() {
			n++
		}
	}
	if n >= MaxTunnels {
		return &apiError{status: http.StatusConflict, code: codeTooMany, message: "this server runs as many tunnels as it can"}
	}
	return nil
}

// remove is DELETE …/tunnel (step-up): the profile, the switches, the rows and the events go; the traffic that went
// through the tunnel takes the server's own line.
func (s *Service) remove(c *gin.Context, sc scope) error {
	ctx := c.Request.Context()
	s.writeMu.Lock()
	err := s.Store.DeleteTunnel(ctx, sc.key)
	s.writeMu.Unlock()
	if err != nil {
		return err
	}
	s.audit(c, sc, ActionRemove, nil)
	s.syncAfterChange(ctx)
	c.Status(http.StatusNoContent)
	return nil
}

type settingsBody struct {
	KillSwitch *bool `json:"kill_switch"`
	LAN        *bool `json:"lan"`
}

// putSettings is PUT …/tunnel/settings {"kill_switch": bool, "lan": bool}: the general switches; an absent one stays.
func (s *Service) putSettings(c *gin.Context, sc scope) error {
	var body settingsBody
	if err := decode(c, &body); err != nil {
		return err
	}
	if body.KillSwitch == nil && body.LAN == nil {
		return invalid("set kill_switch, lan or both")
	}
	ctx, v := c.Request.Context(), viewer(c)
	detail := map[string]string{}
	s.writeMu.Lock()
	rec, err := s.record(ctx, sc.key)
	if err == nil {
		ks, lan := rec.KillSwitch, rec.LAN
		if body.KillSwitch != nil {
			ks, detail["kill_switch"] = *body.KillSwitch, onOff(*body.KillSwitch)
		}
		if body.LAN != nil {
			lan, detail["lan"] = *body.LAN, onOff(*body.LAN)
		}
		if lan && !rec.LAN {
			err = s.stepUp(c) // the home network opens: a fresh passkey first
		}
		if err == nil {
			err = s.Store.SetSwitches(ctx, sc.key, sc.account, ks, lan, Change{By: v.Person.ID, At: s.now()})
		}
	}
	s.writeMu.Unlock()
	if err != nil {
		return err
	}
	s.audit(c, sc, ActionSettings, detail)
	s.syncAfterChange(ctx)
	return s.answer(c, sc)
}

type moduleBody struct {
	On         *bool `json:"on"`
	KillSwitch *bool `json:"kill_switch"` // null or absent: the default
	LAN        *bool `json:"lan"`
}

// putModule is PUT …/tunnel/modules/{id} {"on": bool, "kill_switch": null|bool, "lan": null|bool}: the module's row,
// replaced whole. A module the tunnel may not route answers 404, as one that does not exist; a row kept from before
// (eligible false) can still be changed, but not turned on.
func (s *Service) putModule(c *gin.Context, sc scope) error {
	id := core.ModuleID(c.Param("id"))
	if !modules.ValidID(id) {
		return errNoModule
	}
	var body moduleBody
	if err := decode(c, &body); err != nil {
		return err
	}
	if body.On == nil {
		return invalid("on is required")
	}
	ctx, v := c.Request.Context(), viewer(c)
	s.writeMu.Lock()
	err := s.setModule(c, sc, ModuleRow{ID: id, On: *body.On, KillSwitch: body.KillSwitch, LAN: body.LAN},
		Change{By: v.Person.ID, At: s.now()})
	s.writeMu.Unlock()
	if err != nil {
		return err
	}
	s.audit(c, sc, ActionModule, map[string]string{"module": string(id), "on": onOff(*body.On),
		"kill_switch": choice(body.KillSwitch), "lan": choice(body.LAN)})
	s.syncAfterChange(ctx)
	return s.answer(c, sc)
}

// setModule checks that the tunnel may hold row and stores it; a row that lets the module's route reach the home
// network where it could not before needs a fresh step-up. writeMu is held.
func (s *Service) setModule(c *gin.Context, sc scope, row ModuleRow, ch Change) error {
	ctx := c.Request.Context()
	rec, err := s.record(ctx, sc.key)
	if err != nil {
		return err
	}
	cands, err := s.candidates(ctx, sc, rec)
	if err != nil {
		return err
	}
	cand, listed := cands[row.ID]
	if !listed || row.On && !cand.eligible {
		return errNoModule
	}
	if lanAllowed(row, rec.LAN) && !lanAllowed(rec.Modules[row.ID], rec.LAN) {
		if err := s.stepUp(c); err != nil {
			return err
		}
	}
	return s.Store.SetModule(ctx, sc.key, sc.account, row, ch)
}

// lanAllowed reports whether row's route reaches the home network: the module goes through the tunnel and its LAN
// switch, resolved, is on.
func lanAllowed(row ModuleRow, general bool) bool { return row.On && LAN(row, general).On }

// errAnswered is a request already answered by the step-up check.
var errAnswered = errors.New("tunnels: answered by the step-up check")

// stepUp runs the gatekeeper's step-up check from inside a handler, for a write that needs it only for what it does
// (one that turns LAN access on): nil with a fresh step-up; errAnswered once the check answered 403
// step_up_required, as the routes with step-up answer.
func (s *Service) stepUp(c *gin.Context) error {
	passed := false
	s.Sessions.RequireStepUp(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { passed = true })).
		ServeHTTP(c.Writer, c.Request)
	if !passed {
		c.Abort()
		return errAnswered
	}
	return nil
}

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

// choice is an override as the audit writes it.
func choice(v *bool) string {
	if v == nil {
		return "default"
	}
	return onOff(*v)
}

// checkJSON is the answer of an exit check.
type checkJSON struct {
	OK      bool   `json:"ok"`
	ExitIP  string `json:"exit_ip"`
	Country string `json:"country"`
	Colo    string `json:"colo"`
	Error   string `json:"error"`
}

var (
	countryPattern = regexp.MustCompile(`^[A-Z]{2}$`)
	coloPattern    = regexp.MustCompile(`^[A-Za-z0-9]{1,8}$`)
)

// check is POST …/tunnel/check: one request through the tunnel to Cloudflare's trace, to see where its traffic comes
// out. At most checksPerMinute a minute per tunnel.
func (s *Service) check(c *gin.Context, sc scope) error {
	if s.Deployer == nil {
		return &apiError{status: http.StatusServiceUnavailable, code: codeUnavailable,
			message: "this hub's deployer does not manage tunnels"}
	}
	ctx := c.Request.Context()
	rec, err := s.record(ctx, sc.key)
	if err != nil {
		return err
	}
	if !rec.hasProfile() {
		return &apiError{status: http.StatusConflict, code: codeNoProfile, message: "upload a profile first"}
	}
	if ok, wait := s.checks.take(sc.key, s.now()); !ok {
		return &apiError{status: http.StatusTooManyRequests, code: codeRateLimited,
			message: "too many checks of this tunnel; try again later", wait: wait}
	}
	res, err := s.Deployer.CheckTunnel(ctx, WireID(sc.key))
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return &apiError{status: http.StatusConflict, code: codeNotApplied,
				message: "the deployer has not brought this tunnel up yet"}
		}
		s.log.Warn("tunnels: an exit check failed", zap.String("tunnel", sc.key), zap.Error(err))
		return &apiError{status: http.StatusBadGateway, code: codeUpstream, message: "the deployer did not answer"}
	}
	out := checkJSON{OK: res.OK, Error: cut(res.Error)}
	if a, err := netip.ParseAddr(res.ExitIP); err == nil {
		out.ExitIP = a.String()
	}
	if countryPattern.MatchString(res.Country) {
		out.Country = res.Country
	}
	if coloPattern.MatchString(res.Colo) {
		out.Colo = res.Colo
	}
	c.JSON(http.StatusOK, out)
	return nil
}

// syncAfterChange sends the new state at once, also when the client goes away meanwhile; a failure is the loop's to
// retry (Sync logged it).
func (s *Service) syncAfterChange(ctx context.Context) {
	if s.Deployer == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), syncTimeout)
	defer cancel()
	_ = s.Sync(ctx)
}

// audit writes an entry of a change of the tunnel of sc: a system entry for the hub's own, the family's for theirs.
func (s *Service) audit(c *gin.Context, sc scope, action string, detail map[string]string) {
	v := viewer(c)
	target := "family"
	if sc.hub() {
		target = HubKey
	}
	e := core.AuditEntry{At: s.now(), AccountID: sc.account, Actor: v.Person.ID, Action: action, Target: target,
		IP: core.ClientIP(c.Request, s.Site.ClientIP), Detail: detail}
	e = actorname.Stamp(c.Request.Context(), s.Hub.People(), e)
	if err := s.Hub.Audit().Append(c.Request.Context(), e); err != nil {
		s.log.Error("tunnels: cannot audit", zap.Error(err))
	}
}

// limiter is a token bucket per key that holds n tokens and refills n per window, continuously.
type limiter struct {
	n      float64
	window time.Duration

	mu      sync.Mutex
	buckets map[string]*bucket
}

type bucket struct {
	left float64
	last time.Time
}

func newLimiter(n int, window time.Duration) *limiter {
	return &limiter{n: float64(n), window: window, buckets: map[string]*bucket{}}
}

// take takes a token of key; when there is none, it says how long until there is.
func (l *limiter) take(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= 2*MaxTunnels {
			for k, o := range l.buckets {
				if now.Sub(o.last) >= l.window {
					delete(l.buckets, k)
				}
			}
		}
		b = &bucket{left: l.n, last: now}
		l.buckets[key] = b
	}
	if d := now.Sub(b.last); d > 0 {
		b.left = min(l.n, b.left+l.n*float64(d)/float64(l.window))
		b.last = now
	}
	if b.left >= 1 {
		b.left--
		return true, 0
	}
	return false, time.Duration((1 - b.left) / l.n * float64(l.window))
}
