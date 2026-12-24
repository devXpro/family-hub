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
	codeTooManyRoutes  = "too_many_routes"
	codeUnavailable    = "unavailable"
	codeUpstream       = "upstream"
	codeRateLimited    = "rate_limited"
	codeInternal       = "internal"
)

const (
	maxBody         = 16 << 10 // a profile is at most MaxProfileBytes, as a JSON string
	checksPerMinute = 6        // exit checks per tunnel
	syncTimeout     = 10 * time.Second
	// drainTimeout bounds the wait for the workers through a tunnel to go before its profile goes or changes: their
	// grace and the forced removal (30 s, and 10 s more).
	drainTimeout = 45 * time.Second
	maxText      = 200 // the deployer's free texts, cut to this many bytes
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

// familyScope is the viewer's own family: no route takes an account id from the client but the superadmin's removal
// of a broken one (removeBroken).
func familyScope(c *gin.Context) scope {
	v := viewer(c)
	return scope{key: AccountKey(v.Account.ID), account: v.Account.ID}
}

// RegisterRoutes implements core.RouteRegistrar: the same routes for the superadmin's hub tunnel (/api/admin/tunnel)
// and for a family owner's own (/api/account/tunnel). Every route runs RequireViewer, which runs the CSRF checks on
// writes, then the role check, then step-up for an upload and a removal (and, inside the handler, for a write that opens
// the home network: stepUp), so a member is told "forbidden" rather than asked for a passkey. The superadmin's one
// route to a family's tunnel removes one that cannot go to the deployer, without reading it (removeBroken).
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
		if g.path == "/api/admin/tunnel" {
			// The superadmin's one action on a family's tunnel: removing one that cannot go, never reading it.
			grp.DELETE("/families/:account", step, s.handle(g.scope, s.removeBroken))
		}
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
		if httpx.ClientGone(c, s.log, err) {
			return
		}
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
	// Profile is null without one. ProfileError says why the tunnel cannot go to the deployer and is left out of the
	// desired state (its kill-switch modules then stay held): "unreadable" (this hub cannot open the profile),
	// "invalid" (the stored profile breaks a rule), "refused" (the deployer refused it), "too_many" (past the cap).
	// Uploading the profile again or removing it clears it.
	Profile      *profileJSON      `json:"profile"`
	ProfileError string            `json:"profile_error,omitempty"`
	KillSwitch   bool              `json:"kill_switch"`
	Modules      []moduleJSON      `json:"modules"`
	Status       *tunnelStatusJSON `json:"status"`    // null without a profile, or before the deployer answered
	StatusAt     *string           `json:"status_at"` // when the hub last read the deployer
	Applied      bool              `json:"applied"`   // the deployer runs the hub's latest state
	Incident     *incidentJSON     `json:"incident"`
	Events       []eventJSON       `json:"events"` // the newest first
	// Check is the last exit check (POST …/check), null before any and after a new profile.
	Check *checkJSON `json:"check"`
	// RouteCounts are the routes this answer shows by their state: the module rows' that are on (the hub's tunnel),
	// the sessions' of the rows that are on (a family's); one without a status counts as pending.
	RouteCounts routeCountsJSON `json:"route_counts"`
	UpdatedAt   *string         `json:"updated_at"`
	UpdatedBy   core.PersonID   `json:"updated_by,omitempty"`
	// Broken lists, for the superadmin only, the families' tunnels that cannot go to the deployer.
	Broken []brokenJSON `json:"broken,omitzero"` // [] for the superadmin, left out for a family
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
	ID   core.ModuleID `json:"id"`
	Name string        `json:"name"`
	// Title is the manifest's tab title per language, as the superadmin's module list has it: the apps name the module
	// by it in the person's language, else by Name. Absent for a module without a tab.
	Title      map[string]string `json:"title,omitempty"`
	Eligible   bool              `json:"eligible"` // false: the row stays from before; it can only be turned off
	On         bool              `json:"on"`
	KillSwitch *bool             `json:"kill_switch"` // the override; null is the default
	LAN        bool              `json:"lan"`         // the module's own home-network switch; no default, false is closed
	Effective  effectiveJSON     `json:"effective"`
	// Defaults are the kill switch as it would be without the row's override: what "by default" stands for, and where
	// it comes from (SourceModule or SourceTunnel, never SourceOverride).
	Defaults effectiveJSON `json:"defaults"`
	Route    *routeJSON    `json:"route"` // the deployer's view of the module's route; null without one
	// Sessions are the workers of the module that the row's tick would move, so end, the oldest first ([] for none): of
	// a row that is on, the ones whose route goes through the tunnel; of one that is off, the ones the tunnel would take,
	// which go another way now (a family's: the family's workers not through its tunnel; the hub's: the direct ones).
	Sessions []sessionJSON `json:"sessions"`
}

// sessionJSON is one worker of a tunnel's row: its person, with their family's colour, and its route.
type sessionJSON struct {
	Person core.PersonID `json:"person"`
	Name   string        `json:"name"`  // "" for a person who is gone
	Color  *int          `json:"color"` // the person's contract.PeoplePalette index in the family order; null when gone
	Route  *routeJSON    `json:"route"` // through the tunnel; null before the deployer reported it, or going another way
}

// routeCountsJSON counts routes by the deployer's state.
type routeCountsJSON struct {
	Tunnel  int `json:"tunnel"`
	Pending int `json:"pending"`
	Blocked int `json:"blocked"`
	Direct  int `json:"direct"`
	Error   int `json:"error"`
}

// add counts r: one without a status, or of a state this hub does not know, is pending.
func (c *routeCountsJSON) add(r *routeJSON) {
	state := deployclient.RoutePending
	if r != nil {
		state = r.State
	}
	switch state {
	case deployclient.RouteTunnel:
		c.Tunnel++
	case deployclient.RouteBlocked:
		c.Blocked++
	case deployclient.RouteDirect:
		c.Direct++
	case deployclient.RouteError:
		c.Error++
	default:
		c.Pending++
	}
}

// effectiveJSON is the kill switch resolved; the home network has nothing to resolve (moduleJSON.LAN).
type effectiveJSON struct {
	KillSwitch valueJSON `json:"kill_switch"`
}

type valueJSON struct {
	Value  bool   `json:"value"`
	Source string `json:"source"` // SourceOverride, SourceModule or SourceTunnel
}

type routeJSON struct {
	State     string  `json:"state"`
	Since     *string `json:"since"`
	Error     string  `json:"error"`
	ErrorCode string  `json:"error_code"` // RouteError*, "" without an error
}

type tunnelStatusJSON struct {
	State           string  `json:"state"`
	LatestHandshake *string `json:"latest_handshake"`
	DownSince       *string `json:"down_since"`
	RxBytes         int64   `json:"rx_bytes"`
	TxBytes         int64   `json:"tx_bytes"`
	Error           string  `json:"error"`
	ErrorCode       string  `json:"error_code"` // TunnelError*, "" without an error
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

// Fixed texts a family sees instead of the deployer's own words, which may name the server's internals (its resolvers,
// interfaces, addresses). The superadmin sees the deployer's words, cut short.
const (
	familyUnavailable = "this server cannot run tunnels"
	familyTunnelError = "the server could not set up this tunnel"
	familyRouteError  = "the server could not set up this route"
	familyCheckError  = "the check through the tunnel failed"
)

// Codes of a tunnel's error on the server (status.error_code), in both scopes. The deployer checks what only it sees
// (the host's networks, Docker's, its resolvers, what a family's peer resolves to) and puts that one tunnel in error
// with words of its own; a family gets the code and its fixed text, never those words.
// They are the deployer's own codes (deployclient.TunnelCode*, its status's code).
const (
	TunnelErrorAddress    = deployclient.TunnelCodeAddressRefused     // the server may not take the tunnel's address
	TunnelErrorEndpoint   = deployclient.TunnelCodeEndpointRefused    // a family's peer is no public address
	TunnelErrorUnresolved = deployclient.TunnelCodeEndpointUnresolved // the peer's host name does not resolve
	TunnelErrorOther      = deployclient.TunnelCodeError
)

// Codes of a route's error on the server (route.error_code), in both scopes: the deployer's own (its status's code).
const (
	RouteErrorRefused = deployclient.RouteCodeRefused // the server cannot use the route (its source, or its tunnel)
	RouteErrorOther   = deployclient.RouteCodeError
)

// routeErrorCode is the code of a route's error in the deployer's status: the deployer's own code, RouteErrorOther for
// one this hub does not know or a deployer that says none; "" without an error.
func routeErrorCode(r deployclient.RouteStatus) string {
	switch {
	case r.Code == RouteErrorRefused || r.Code == RouteErrorOther:
		return r.Code
	case r.Code == "" && r.Error == "":
		return ""
	}
	return RouteErrorOther
}

// familyTunnelErrors are a family's texts of the codes.
var familyTunnelErrors = map[string]string{
	TunnelErrorAddress: "the server cannot use this tunnel's address: give the tunnel another private address on " +
		"the router and upload the profile again",
	TunnelErrorEndpoint: "the router's address is not a public one: Endpoint must be an address or a name on " +
		"the internet",
	TunnelErrorUnresolved: "the router's host name does not resolve: check Endpoint, or the router's dynamic DNS",
	TunnelErrorOther:      familyTunnelError,
}

// The words of the deployer's refusals of one tunnel (internal/deployer/tunnel's AddressProblem and EndpointProblem,
// and its resolver): "the address 10.0.0.1 is not a private one …", "its address 10.0.0.1 lies in …", "… gives no
// address this tunnel may use: …", "cannot resolve …". Several may come joined with "; ".
var (
	addressRefusal = regexp.MustCompile(
		`\b(?:the|its) address [0-9]{1,3}(?:\.[0-9]{1,3}){3}(?:/[0-9]{1,2})? (?:is|lies) `)
	endpointRefusal   = regexp.MustCompile(`gives no address this tunnel may use|\bthe peer's address \S+ is not public`)
	endpointUnresolve = regexp.MustCompile(`(?:^|; )cannot resolve `)
)

// tunnelErrorCode is the code of a tunnel's error in the deployer's status: the deployer's own code, TunnelErrorOther
// for one this hub does not know, and from a deployer that says none (one before the codes) its words sorted
// (tunnelErrorCodeOf); "" without an error.
func tunnelErrorCode(t deployclient.TunnelStatus) string {
	switch t.Code {
	case "":
		return tunnelErrorCodeOf(t.Error)
	case TunnelErrorAddress, TunnelErrorEndpoint, TunnelErrorUnresolved, TunnelErrorOther:
		return t.Code
	}
	return TunnelErrorOther
}

// tunnelErrorCodeOf sorts the deployer's error text of a tunnel into a code; "" for none, TunnelErrorOther for words
// it does not know.
func tunnelErrorCodeOf(text string) string {
	switch {
	case text == "":
		return ""
	case addressRefusal.MatchString(text):
		return TunnelErrorAddress
	case endpointRefusal.MatchString(text):
		return TunnelErrorEndpoint
	case endpointUnresolve.MatchString(text):
		return TunnelErrorUnresolved
	}
	return TunnelErrorOther
}

// said is a free text of the deployer as the answer of sc carries it: the deployer's words for the superadmin, the
// fixed text fixed for a family, nothing for nothing.
func said(sc scope, text, fixed string) string {
	switch {
	case text == "":
		return ""
	case sc.hub():
		return cut(text)
	}
	return fixed
}

// view is the answer of rec.
func (s *Service) view(ctx context.Context, sc scope, rec Record) (stateJSON, error) {
	st := s.snapshot()
	out := stateJSON{Scope: "family", KillSwitch: rec.KillSwitch, Modules: []moduleJSON{},
		Events: []eventJSON{}, UpdatedAt: optTime(rec.UpdatedAt), UpdatedBy: rec.UpdatedBy, StatusAt: optTime(st.at),
		Applied: s.Deployer != nil && s.applied(), ProfileError: s.brokenReason(rec)}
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
		out.Available, out.Reason = st.status.Available, said(sc, st.status.Reason, familyUnavailable)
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
	id := WireID(rec.Key)
	if rec.hasProfile() && !st.at.IsZero() {
		for _, t := range st.status.Tunnels {
			if t.ID == id {
				code := tunnelErrorCode(t)
				out.Status = &tunnelStatusJSON{State: t.State, LatestHandshake: optTime(t.LatestHandshake.Time),
					DownSince: optTime(t.DownSince.Time), RxBytes: t.RxBytes, TxBytes: t.TxBytes,
					Error: said(sc, t.Error, familyTunnelErrors[code]), ErrorCode: code}
			}
		}
	}
	if inc := rec.Incident; inc != nil && inc.RecoveredAt == nil {
		out.Incident = &incidentJSON{Since: rfc3339(inc.Since), Blocked: inc.Blocked}
	}
	for i := len(rec.Events) - 1; i >= 0; i-- {
		out.Events = append(out.Events, eventJSON{Kind: rec.Events[i].Kind, At: rfc3339(rec.Events[i].At)})
	}
	if c := rec.Check; c != nil {
		out.Check = &checkJSON{OK: c.OK, ExitIP: c.ExitIP, Country: c.Country, Colo: c.Colo, Error: c.Error,
			At: rfc3339(c.At)}
	}
	mods, err := s.moduleList(ctx, sc, rec, st)
	if err != nil {
		return stateJSON{}, err
	}
	out.Modules = mods
	for _, m := range mods {
		switch {
		case sc.hub() && m.On:
			out.RouteCounts.add(m.Route)
		case !sc.hub() && m.On:
			for _, ses := range m.Sessions {
				out.RouteCounts.add(ses.Route)
			}
		}
	}
	if sc.hub() {
		if out.Broken, err = s.brokenFamilies(ctx); err != nil {
			return stateJSON{}, err
		}
	}
	return out, nil
}

// brokenJSON is a family's tunnel that cannot go to the deployer, as the superadmin sees it: the account id and why,
// nothing of its content. DELETE /api/admin/tunnel/families/{account} removes it.
type brokenJSON struct {
	Account core.AccountID `json:"account"`
	Error   string         `json:"error"` // Broken*
}

// brokenFamilies lists the families' tunnels that cannot go, by account.
func (s *Service) brokenFamilies(ctx context.Context) ([]brokenJSON, error) {
	recs, err := s.Store.Tunnels(ctx)
	if err != nil {
		return nil, err
	}
	out := []brokenJSON{}
	for _, rec := range recs {
		if why := s.brokenReason(rec); why != "" && rec.Key != HubKey {
			out = append(out, brokenJSON{Account: rec.Account, Error: why})
		}
	}
	return out, nil
}

// candidate is a module a tunnel lists.
type candidate struct {
	name     string
	title    map[string]string  // the manifest's tab title per language; nil without a tab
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
			c := candidate{name: m.Name, man: man, eligible: eligible}
			if man != nil && man.Tab != nil {
				c.title = man.Tab.Title
			}
			out[m.ID] = c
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
	sessions, err := s.sessions(ctx, sc, rec, st)
	if err != nil {
		return nil, err
	}
	out := make([]moduleJSON, 0, len(cands))
	for _, m := range slices.Sorted(maps.Keys(cands)) {
		cand, row := cands[m], rec.Modules[m]
		mj := moduleJSON{ID: m, Name: cand.name, Title: cand.title, Eligible: cand.eligible, On: row.On,
			KillSwitch: row.KillSwitch, LAN: row.LAN, Sessions: append([]sessionJSON{}, sessions[m]...)}
		ks := KillSwitch(row, cand.man, rec.KillSwitch)
		mj.Effective = effectiveJSON{KillSwitch: valueJSON{Value: ks.On, Source: ks.Source}}
		dks := KillSwitch(ModuleRow{ID: m, On: row.On}, cand.man, rec.KillSwitch)
		mj.Defaults = effectiveJSON{KillSwitch: valueJSON{Value: dks.On, Source: dks.Source}}
		if row.On {
			mj.Route = routeOf(sc, st, id, deployclient.RouteSource{Module: string(m)})
		}
		if !sc.hub() {
			mj.Sessions = append([]sessionJSON{}, sessions[m]...)
		}
		out = append(out, mj)
	}
	return out, nil
}

// routeOf is the deployer's view of the route of src through the tunnel id, in the words of sc; nil without one.
func routeOf(sc scope, st statusView, id string, src deployclient.RouteSource) *routeJSON {
	if st.at.IsZero() {
		return nil
	}
	var out *routeJSON
	for _, r := range st.status.Routes {
		if r.Tunnel == id && r.Source.Key() == src.Key() {
			out = &routeJSON{State: r.State, Since: optTime(r.Since.Time), Error: said(sc, r.Error, familyRouteError),
				ErrorCode: routeErrorCode(r)}
		}
	}
	return out
}

// sessions are the workers of each row of the tunnel of rec that its tick would move (moduleJSON.Sessions), by
// module, each with its person's name and family colour and its route through the tunnel; none without the workers.
func (s *Service) sessions(ctx context.Context, sc scope, rec Record, st statusView) (map[core.ModuleID][]sessionJSON,
	error) {
	if s.Workers == nil {
		return nil, nil
	}
	list, err := s.Workers.RouteWorkers(ctx)
	if err != nil {
		return nil, err
	}
	id := WireID(rec.Key)
	type family struct {
		names  map[core.PersonID]string
		colors map[core.PersonID]int
	}
	families := map[core.AccountID]family{} // each family's people, read once
	out := map[core.ModuleID][]sessionJSON{}
	for _, w := range list {
		if !tickMoves(sc, id, rec.Modules[w.Module].On, w) {
			continue
		}
		fam, ok := families[w.Account]
		if !ok {
			people, err := s.Hub.People().ListByAccount(ctx, w.Account)
			if err != nil {
				return nil, err
			}
			fam = family{names: make(map[core.PersonID]string, len(people)), colors: core.FamilyColors(people)}
			for _, p := range people {
				fam.names[p.ID] = p.Name
			}
			families[w.Account] = fam
		}
		ses := sessionJSON{Person: w.Person, Name: fam.names[w.Person],
			Route: routeOf(sc, st, id, deployclient.RouteSource{Worker: w.ID})}
		if c, ok := fam.colors[w.Person]; ok {
			ses.Color = &c
		}
		out[w.Module] = append(out[w.Module], ses)
	}
	return out, nil
}

// tickMoves reports whether ticking its module's row of the tunnel id (on now, or not) would move worker w: a row
// that is on moves the ones through the tunnel; one that is off, the ones the tunnel would take, which go another way
// now (a family's tunnel takes the family's, the hub's the direct ones: one through a family's tunnel is the family's).
func tickMoves(sc scope, id string, on bool, w RouteWorker) bool {
	switch {
	case on:
		return w.Tunnel == id
	case sc.hub():
		return w.Tunnel == ""
	}
	return w.Account == sc.account && w.Tunnel != id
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
// its problems), sealed and stored, replacing the one before; the private key is never answered again. Every tunnel's
// address is a private one, outside the server's own networks, and its own on the server.
func (s *Service) putProfile(c *gin.Context, sc scope) error {
	var body profileBody
	if err := decode(c, &body); err != nil {
		return err
	}
	if body.Conf == nil {
		return invalid("conf is required: the profile's text")
	}
	ctx, v := c.Request.Context(), viewer(c)
	done := s.drainBeforeReplace(ctx, sc, *body.Conf)
	defer done()
	p, err := s.storeProfile(ctx, sc, *body.Conf, Change{By: v.Person.ID, At: s.now()})
	if err != nil {
		return err
	}
	s.audit(c, sc, ActionProfile, map[string]string{"peer": fingerprint(p.PeerKey)})
	s.syncAfterChange(ctx)
	done()
	s.rerouteAfterChange(ctx)
	return s.answer(c, sc)
}

// drainBeforeReplace releases the workers through the tunnel of sc, and waits until they are gone, when conf is a
// valid profile other than the one the tunnel has: their traffic must not move to the new one (WorkerRoutes). No
// worker starts through the tunnel until done is called. storeProfile checks conf again under writeMu.
func (s *Service) drainBeforeReplace(ctx context.Context, sc scope, conf string) (done func()) {
	if s.Workers == nil {
		return func() {}
	}
	rec, err := s.record(ctx, sc.key)
	if err != nil || !rec.hasProfile() {
		return func() {}
	}
	recs, err := s.Store.Tunnels(ctx)
	if err != nil {
		return func() {}
	}
	p, _, ok := ParseProfile(conf, ParseOptions{PublicEndpoint: !sc.hub(), PrivateAddress: true,
		Reserved: s.opts.Reserved, Taken: addressesBut(recs, sc.key)})
	id := WireID(sc.key)
	if !ok || rec.Profile != nil && specHash(spec(id, p)) == specHash(spec(id, *rec.Profile)) {
		return func() {} // refused, or the same profile again: nothing moves
	}
	return s.drainTunnel(ctx, sc.key)
}

// drainTunnel releases the workers through the tunnel of key and waits until they are gone (WorkerRoutes), also when
// the client goes away meanwhile. No worker starts through the tunnel until done is called: the caller calls it once
// the change is stored and sent.
func (s *Service) drainTunnel(ctx context.Context, key string) (done func()) {
	if s.Workers == nil {
		return func() {}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout)
	defer cancel()
	return s.Workers.DrainTunnel(ctx, WireID(key))
}

// rerouteAfterChange releases the workers whose route a change made another (WorkerRoutes).
func (s *Service) rerouteAfterChange(ctx context.Context) {
	if s.Workers == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), syncTimeout)
	defer cancel()
	s.Workers.Reroute(ctx)
}

// storeProfile parses conf against the tunnels as they are and stores it, all under writeMu, so two uploads cannot
// take one address.
func (s *Service) storeProfile(ctx context.Context, sc scope, conf string, ch Change) (Profile, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	recs, err := s.Store.Tunnels(ctx)
	if err != nil {
		return Profile{}, err
	}
	if err := roomFor(recs, sc); err != nil {
		return Profile{}, err
	}
	p, problems, ok := ParseProfile(conf, ParseOptions{PublicEndpoint: !sc.hub(), PrivateAddress: true,
		Reserved: s.opts.Reserved, Taken: addressesBut(recs, sc.key)})
	if !ok {
		return Profile{}, &apiError{status: http.StatusBadRequest, code: codeInvalidProfile,
			message: "the profile was refused", problems: problems}
	}
	return p, s.Store.SetProfile(ctx, sc.key, sc.account, p, FactsOf(p, problems), ch)
}

// addressesBut are the addresses of every tunnel but the one of key, readable or not (its facts say it).
func addressesBut(recs []Record, key string) []netip.Addr {
	var out []netip.Addr
	for _, r := range recs {
		switch {
		case r.Key == key:
		case r.Profile != nil:
			out = append(out, r.Profile.Address.Addr())
		case r.Facts != nil:
			if pf, err := netip.ParsePrefix(r.Facts.Address); err == nil {
				out = append(out, pf.Addr())
			}
		}
	}
	return out
}

// roomFor refuses a new tunnel past MaxTunnels; replacing a profile is always fine.
func roomFor(recs []Record, sc scope) error {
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
	done := func() {}
	if rec, err := s.record(ctx, sc.key); err == nil && rec.hasProfile() {
		done = s.drainTunnel(ctx, sc.key) // the workers through it go first: their traffic never takes another way
	}
	defer done()
	if err := s.deleteTunnel(ctx, sc.key); err != nil {
		return err
	}
	s.audit(c, sc, ActionRemove, nil)
	s.syncAfterChange(ctx)
	done()
	s.rerouteAfterChange(ctx)
	c.Status(http.StatusNoContent)
	return nil
}

func (s *Service) deleteTunnel(ctx context.Context, key string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.Store.DeleteTunnel(ctx, key)
}

// accountPattern is an account id as the hub makes one (core.NewID).
var accountPattern = regexp.MustCompile(`^` + core.PrefixAccount + `_[a-z2-7]{16}$`)

// errNoBroken answers the superadmin's removal of a family's tunnel that is not broken, or does not exist: the same
// 404 for both.
var errNoBroken = &apiError{status: http.StatusNotFound, code: codeNotFound, message: "no broken tunnel of that family"}

// removeBroken is DELETE /api/admin/tunnel/families/{account} (superadmin, step-up): the removal of a family's tunnel
// that cannot go to the deployer (brokenReason: its profile does not open or is invalid, the deployer refuses it, or it
// is past the cap), without reading anything of it. A tunnel that works, or none, is 404. The family's own audit and
// the system audit say so, with ids and the reason only.
func (s *Service) removeBroken(c *gin.Context, _ scope) error {
	acc := core.AccountID(c.Param("account"))
	if !accountPattern.MatchString(string(acc)) {
		return errNoBroken
	}
	ctx := c.Request.Context()
	fam := scope{key: AccountKey(acc), account: acc}
	done := func() {}
	if rec, err := s.record(ctx, fam.key); err == nil && s.brokenReason(rec) != "" {
		done = s.drainTunnel(ctx, fam.key)
	}
	defer done()
	why, err := s.deleteBroken(ctx, fam.key)
	if err != nil {
		return err
	}
	s.audit(c, fam, ActionRemove, map[string]string{"by": "superadmin", "why": why})
	s.appendAudit(c, core.AuditEntry{Action: ActionRemove, Target: string(acc), Detail: map[string]string{"why": why}})
	s.syncAfterChange(ctx)
	done()
	s.rerouteAfterChange(ctx)
	c.Status(http.StatusNoContent)
	return nil
}

// deleteBroken removes the tunnel of key if it is broken, under writeMu, and says why it was.
func (s *Service) deleteBroken(ctx context.Context, key string) (string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	rec, err := s.Store.Tunnel(ctx, key)
	if errors.Is(err, core.ErrNotFound) {
		return "", errNoBroken
	}
	if err != nil {
		return "", err
	}
	why := s.brokenReason(rec)
	if why == "" {
		return "", errNoBroken
	}
	return why, s.Store.DeleteTunnel(ctx, key)
}

// brokenReason is why the tunnel of rec cannot go to the deployer (Broken*), or "" for one that can, or has no profile.
func (s *Service) brokenReason(rec Record) string {
	switch {
	case rec.Unreadable:
		return BrokenUnreadable
	case rec.Profile == nil:
		return ""
	case rec.Profile.Check() != nil:
		return BrokenInvalid
	}
	// The last compile's word (refused, too many), if it was about this very profile: one uploaded since waits for the
	// next compile, so the superadmin's removal never takes a profile nobody judged yet.
	if m, ok := s.published().broken[rec.Key]; ok && m.hash == profileHash(rec) {
		return m.why
	}
	return ""
}

type settingsBody struct {
	KillSwitch *bool `json:"kill_switch"`
}

// putSettings is PUT …/tunnel/settings {"kill_switch": bool}: the general switch.
func (s *Service) putSettings(c *gin.Context, sc scope) error {
	var body settingsBody
	if err := decode(c, &body); err != nil {
		return err
	}
	if body.KillSwitch == nil {
		return invalid("kill_switch is required")
	}
	ctx, v := c.Request.Context(), viewer(c)
	err := s.Store.SetSwitches(ctx, sc.key, sc.account, *body.KillSwitch, Change{By: v.Person.ID, At: s.now()})
	if err != nil {
		return err
	}
	s.audit(c, sc, ActionSettings, map[string]string{"kill_switch": onOff(*body.KillSwitch)})
	s.syncAfterChange(ctx)
	s.rerouteAfterChange(ctx)
	return s.answer(c, sc)
}

type moduleBody struct {
	On         *bool `json:"on"`
	KillSwitch *bool `json:"kill_switch"` // null or absent: the default
	LAN        bool  `json:"lan"`         // true opens the home network for the module
}

// putModule is PUT …/tunnel/modules/{id} {"on": bool, "kill_switch": null|bool, "lan": bool}: the module's row,
// replaced whole; only "lan": true opens the home network for it. A module the tunnel may not route answers 404, as
// one that does not exist; a row kept from before (eligible false) can still be changed, but not turned on.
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
	row := ModuleRow{ID: id, On: *body.On, KillSwitch: body.KillSwitch, LAN: body.LAN}
	if err := s.setModule(c, sc, row, Change{By: v.Person.ID, At: s.now()}); err != nil {
		return err
	}
	s.audit(c, sc, ActionModule, map[string]string{"module": string(id), "on": onOff(row.On),
		"kill_switch": choice(row.KillSwitch), "lan": onOff(row.LAN)})
	s.syncAfterChange(ctx)
	s.rerouteAfterChange(ctx)
	return s.answer(c, sc)
}

// setModule checks, under writeMu, that the tunnel may hold row and stores it; a row that lets the module's route reach
// the home network where it could not before needs a fresh step-up.
func (s *Service) setModule(c *gin.Context, sc scope, row ModuleRow, ch Change) error {
	ctx := c.Request.Context()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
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
	if row.On && !rec.Modules[row.ID].On && sc.hub() {
		if err := s.roomForRoute(ctx); err != nil {
			return err
		}
	}
	if lanAllowed(row) && !lanAllowed(rec.Modules[row.ID]) {
		if err := s.stepUp(c); err != nil {
			return err
		}
	}
	return s.Store.SetModule(ctx, sc.key, sc.account, row, ch)
}

// errTooManyRoutes refuses a new module route at MaxRoutes: it would take the place of a worker's that runs.
var errTooManyRoutes = &apiError{status: http.StatusConflict, code: codeTooManyRoutes,
	message: "this server routes as much as it can: a new module goes through the tunnel once workers have gone"}

// roomForRoute refuses a new route of the hub's tunnel when the desired state holds MaxRoutes already (the hub
// tunnel's modules and the workers through any tunnel): past the cap the state leaves out the newest workers'
// routes, and a new module row must never take a running worker's.
func (s *Service) roomForRoute(ctx context.Context) error {
	recs, err := s.Store.Tunnels(ctx)
	if err != nil {
		return err
	}
	n := 0
	for _, r := range recs {
		if r.Key != HubKey {
			continue
		}
		for _, row := range r.Modules {
			if row.On {
				n++
			}
		}
	}
	if s.Extra != nil {
		more, err := s.Extra.TunnelRoutes(ctx)
		if err != nil {
			return err
		}
		n += len(more)
	}
	if n >= MaxRoutes {
		return errTooManyRoutes
	}
	return nil
}

// lanAllowed reports whether row's route reaches the home network: the module goes through the tunnel and its own LAN
// switch is on.
func lanAllowed(row ModuleRow) bool { return row.On && row.LAN }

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

// checkJSON is the answer of an exit check, and the state's last one.
type checkJSON struct {
	OK      bool   `json:"ok"`
	ExitIP  string `json:"exit_ip"`
	Country string `json:"country"`
	Colo    string `json:"colo"`
	Error   string `json:"error"`
	At      string `json:"at"` // when it ran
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
	at := s.now().Truncate(time.Millisecond)
	out := checkJSON{OK: res.OK, Error: said(sc, res.Error, familyCheckError), At: rfc3339(at)}
	if a, err := netip.ParseAddr(res.ExitIP); err == nil {
		out.ExitIP = a.String()
	}
	if countryPattern.MatchString(res.Country) {
		out.Country = res.Country
	}
	if coloPattern.MatchString(res.Colo) {
		out.Colo = res.Colo
	}
	s.keepCheck(ctx, sc.key, rec.ProfileAt, Check{OK: out.OK, ExitIP: out.ExitIP, Country: out.Country,
		Colo: out.Colo, Error: out.Error, At: at})
	c.JSON(http.StatusOK, out)
	return nil
}

// keepCheck stores c as the last check of the tunnel of key, under writeMu, if its profile is still the one of
// profileAt: a check that ran across an upload or a removal is not kept for the new profile. A failure is logged.
func (s *Service) keepCheck(ctx context.Context, key string, profileAt time.Time, c Check) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	rec, err := s.Store.Tunnel(ctx, key)
	if err != nil || !rec.ProfileAt.Equal(profileAt) || !rec.hasProfile() {
		return
	}
	if err := s.Store.SetCheck(ctx, key, c); err != nil && !errors.Is(err, core.ErrNotFound) {
		s.log.Warn("tunnels: cannot keep an exit check", zap.String("tunnel", key), zap.Error(err))
	}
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
	target := "family"
	if sc.hub() {
		target = HubKey
	}
	s.appendAudit(c, core.AuditEntry{AccountID: sc.account, Action: action, Target: target, Detail: detail})
}

// appendAudit writes e as the viewer's, now, from the client's address.
func (s *Service) appendAudit(c *gin.Context, e core.AuditEntry) {
	e.At, e.Actor, e.IP = s.now(), viewer(c).Person.ID, core.ClientIP(c.Request, s.Site.ClientIP)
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
