// Package core holds the identifiers, domain types, errors and cross-package interfaces of the hub.
//
// Accounts, people, passkeys, sessions, invites, OAuth clients, grants and tokens, the audit, the site and the
// errors are MCP Gatekeeper's (github.com/devXpro/mcp-gatekeeper/core): the hub runs on the gatekeeper, and the
// names below are aliases of its types, so every hub package keeps naming them in one place. A module is one of the
// gatekeeper's resources, so ModuleID is its ResourceID. Modules, their per-account switches, the module calls, the
// identity signer and the deployer are the hub's own.
package core

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	gk "github.com/devXpro/mcp-gatekeeper/core"
	gkoauth "github.com/devXpro/mcp-gatekeeper/oauth"
)

// Identifiers are opaque strings made by NewID.
type (
	// AccountID names an account: one family.
	AccountID = gk.AccountID
	// PersonID names a person.
	PersonID = gk.PersonID
	// ModuleID is a module's manifest id, e.g. "school": the gatekeeper's resource id of the module's MCP endpoint.
	ModuleID = gk.ResourceID
	// ClientID is an OAuth client_id: an id issued by DCR or, for CIMD, the URL of the metadata document.
	ClientID = gk.ClientID
	// GrantID names one consent: a person, an assistant's client and a module.
	GrantID = gk.GrantID
)

// Prefixes for NewID.
const (
	PrefixAccount = gk.PrefixAccount
	PrefixPerson  = gk.PrefixPerson
	PrefixPasskey = gk.PrefixPasskey
	PrefixInvite  = gk.PrefixInvite
	PrefixGrant   = gk.PrefixGrant
	PrefixClient  = gk.PrefixClient
	PrefixTxn     = gk.PrefixTxn
)

// NewID returns prefix + "_" + 16 random lower-case base32 characters (80 bits).
func NewID(prefix string) string { return gk.NewID(prefix) }

// Role is a person's role inside their account.
type Role = gk.Role

// Roles inside an account.
const (
	RoleOwner  = gk.RoleOwner
	RoleMember = gk.RoleMember
)

// The gatekeeper's records (package core of MCP Gatekeeper documents each).
type (
	// Account is one family. Module data is kept per account.
	Account = gk.Account
	// Person is someone who signs in with a passkey. Every person belongs to exactly one account.
	Person = gk.Person
	// Passkey is a stored WebAuthn credential.
	Passkey = gk.Passkey
	// Session is a browser or app session (Session.Kind). Only the sha256 of its token is stored.
	Session = gk.Session
	// Invite is a one-time link. Only the sha256 of the token is stored.
	Invite = gk.Invite
	// OAuthClient is a registered assistant client.
	OAuthClient = gk.OAuthClient
	// AuthCode is a one-time authorization code. Only its sha256 is stored.
	AuthCode = gk.AuthCode
	// Grant is a consent: one person let one assistant client use one module (Grant.ResourceID). Revoking it
	// revokes its tokens.
	Grant = gk.Grant
	// Token is an opaque OAuth token. Only its sha256 is stored.
	Token = gk.Token
	// AuditEntry is one line of the audit log. Detail never holds secrets or module data.
	AuditEntry = gk.AuditEntry
	// RecoveryNotice tells a person once who restored their access with a recovery link, and when.
	RecoveryNotice = gk.RecoveryNotice
)

// InviteKind says what redeeming an invite creates.
type InviteKind = gk.InviteKind

// Invite kinds.
const (
	InviteSetup    = gk.InviteSetup    // the first superadmin and their account (CLI only)
	InviteOwner    = gk.InviteOwner    // the owner of a new account, made by the superadmin
	InviteMember   = gk.InviteMember   // a member of an existing account, made by its owner
	InviteDevice   = gk.InviteDevice   // a passkey of another device for the person who made it
	InviteRecovery = gk.InviteRecovery // new passkeys for a person who lost theirs, made per core.MayRecover
)

// Assistant is the AI product behind an OAuth client.
type Assistant = gk.Assistant

// Assistants the hub accepts.
const (
	AssistantChatGPT = gk.AssistantChatGPT
	AssistantClaude  = gk.AssistantClaude
)

// NativeApp is a program of the hub's own on a person's computer that connects with OAuth through a loopback
// redirect (RFC 8252), as the gatekeeper's oauth.NativeApp: its client's Assistant is "app:<ID>", and it calls the
// app API of a module (docs/CONTRACT.md, "App API").
type NativeApp = gkoauth.NativeApp

// NativeApps are the native apps a hub accepts, from its configuration (FH_NATIVE_APPS, ParseNativeApps):
// internal/gatekeeper declares them to the OAuth server, and the gateway lets only their tokens through the app API
// (/api/<module>/...). None is the default: then no app registers, and no app token opens the app API.
type NativeApps []NativeApp

// AppOf returns the id of the native app behind assistant a: a is "app:<ID>" and ID is one of apps. Every other
// assistant, and an app the hub does not declare (any more), is false. This is the one place the hub maps a client's
// assistant to the "app" claim of a module call.
func (apps NativeApps) AppOf(a Assistant) (string, bool) {
	id, ok := AppIDOf(a)
	if !ok {
		return "", false
	}
	for _, app := range apps {
		if app.ID == id {
			return id, true
		}
	}
	return "", false
}

// AppIDOf returns the id of a native app's client from its assistant ("app:<ID>"), whether the hub declares that app
// or not.
func AppIDOf(a Assistant) (string, bool) {
	if id, ok := gkoauth.NativeAppID(a); ok {
		return id, true
	}
	return "", false
}

// The rules of ParseNativeApps, as the OAuth server checks a NativeApp.
var (
	nativeAppIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	appSchemePattern   = regexp.MustCompile(`^[a-z]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
)

const (
	maxAppNameRunes = 64
	maxAppScheme    = 128
)

// nativeAppsFormat is the format of FH_NATIVE_APPS, for messages.
const nativeAppsFormat = "<id>:<name>[:<ports>[:<schemes>]], apps separated by ';'"

// ParseNativeApps reads the native apps of FH_NATIVE_APPS: apps separated by ";", each
// "<id>:<name>[:<ports>[:<schemes>]]", several ports or schemes separated by ",". The id matches
// ^[a-z][a-z0-9-]{1,30}$ and is the app's software_id; the name is what the consent screen shows, at most 64
// visible characters without ":" or ";". Ports are the only loopback ports the app's redirect may use (none: any, as
// RFC 8252 §7.3 allows); schemes are the app's private-use URI schemes, lowercase reverse-DNS names with a dot (RFC
// 8252 §7.1; none: the loopback callbacks only). Blank declares no app. Example: "desk:Desk:8700:com.example.desk".
// The rules are the OAuth server's for a native app, so apps parsed here never stop its start.
func ParseNativeApps(s string) (NativeApps, error) {
	var apps NativeApps
	ids, schemes := map[string]bool{}, map[string]string{}
	for _, raw := range strings.Split(s, ";") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		f := strings.Split(raw, ":")
		if len(f) < 2 || len(f) > 4 {
			return nil, fmt.Errorf("has %q, which is not %s", raw, nativeAppsFormat)
		}
		for len(f) < 4 {
			f = append(f, "")
		}
		app := NativeApp{ID: strings.TrimSpace(f[0]), Name: strings.TrimSpace(f[1])}
		switch {
		case !nativeAppIDPattern.MatchString(app.ID):
			return nil, fmt.Errorf("has the app id %q, which does not match %s", app.ID, nativeAppIDPattern)
		case ids[app.ID]:
			return nil, fmt.Errorf("has the app %q twice", app.ID)
		case app.Name == "" || utf8.RuneCountInString(app.Name) > maxAppNameRunes ||
			strings.IndexFunc(app.Name, invisible) >= 0:
			return nil, fmt.Errorf("has the name %q for the app %q: 1 to %d characters, none of them invisible",
				app.Name, app.ID, maxAppNameRunes)
		}
		ids[app.ID] = true
		for _, p := range splitList(f[2]) {
			n, err := strconv.Atoi(p)
			if err != nil || n < 1 || n > 65535 || slices.Contains(app.Ports, n) {
				return nil, fmt.Errorf("has the port %q for the app %q, which is not 1 to 65535 or comes twice", p,
					app.ID)
			}
			app.Ports = append(app.Ports, n)
		}
		for _, sc := range splitList(f[3]) {
			if len(sc) > maxAppScheme || !appSchemePattern.MatchString(sc) {
				return nil, fmt.Errorf("has the scheme %q for the app %q, which is not a lowercase reverse-DNS name "+
					"with a dot of at most %d characters", sc, app.ID, maxAppScheme)
			}
			if other, dup := schemes[sc]; dup {
				return nil, fmt.Errorf("has the scheme %q for the app %q, which the app %q has too", sc, app.ID, other)
			}
			schemes[sc] = app.ID
			app.Schemes = append(app.Schemes, sc)
		}
		apps = append(apps, app)
	}
	return apps, nil
}

// invisible is a character the consent screen drops from a name, so the OAuth server refuses a name with one.
func invisible(r rune) bool {
	return r == utf8.RuneError || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
}

// splitList splits a comma-separated list, dropping blanks.
func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// IsAppClient reports whether assistant a is a native app's client ("app:<anything>"), declared or not. Such a
// token opens the app API only, never the MCP door.
func IsAppClient(a Assistant) bool { return strings.HasPrefix(string(a), gkoauth.AppAssistantPrefix) }

// ClientKind says how an OAuth client registered.
type ClientKind = gk.ClientKind

// Client kinds.
const (
	ClientDCR  = gk.ClientDCR
	ClientCIMD = gk.ClientCIMD
)

// TokenKind is access or refresh.
type TokenKind = gk.TokenKind

// Token kinds.
const (
	TokenAccess  = gk.TokenAccess
	TokenRefresh = gk.TokenRefresh
)

// ModuleState is the deployer's view of a module.
type ModuleState string

// Module states.
const (
	ModuleDeploying ModuleState = "deploying"
	ModuleRunning   ModuleState = "running"
	ModuleStopped   ModuleState = "stopped"
	ModuleFailed    ModuleState = "failed"
)

// Visibility says which accounts may switch a module on.
type Visibility struct {
	All      bool
	Accounts []AccountID
}

// Module is a deployed module as the hub knows it.
type Module struct {
	ID         ModuleID
	Name       string
	Repo       string
	Path       string
	Commit     string
	Tag        string // the release tag vX.Y.Z the running version was deployed by; empty without one
	Version    string
	Manifest   []byte // JSON of contract.Manifest
	State      ModuleState
	Upstream   string // base URL on the module network, e.g. "http://fh-mod-school:8080"
	Visibility Visibility
	DeployedAt time.Time
	UpdatedAt  time.Time
}

// AccountModule is one account's switch, setup flag and access for one module.
type AccountModule struct {
	AccountID  AccountID
	ModuleID   ModuleID
	Enabled    bool
	Configured bool
	Access     ModuleAccess
	UpdatedAt  time.Time
}

// ModuleAccess says who in an account may use a module the account has on: the whole family (the zero value, the
// default) or, with Selected, the account's owner and People.
type ModuleAccess struct {
	Selected bool
	People   []PersonID // sorted; never the owner; only people of the account
}

// Errors shared by the packages and the gatekeeper's; wrap them with %w.
var (
	ErrNotFound       = gk.ErrNotFound
	ErrConflict       = gk.ErrConflict
	ErrExpired        = gk.ErrExpired
	ErrUsed           = gk.ErrUsed
	ErrNoSession      = gk.ErrNoSession
	ErrStepUpRequired = gk.ErrStepUpRequired
	ErrForbidden      = gk.ErrForbidden
	ErrInvalidToken   = gk.ErrInvalidToken
)

// Clock returns the current time; tests pass a fake one.
type Clock = gk.Clock

// ClientIPMode says where the client address of a request comes from.
type ClientIPMode = gk.ClientIPMode

// Client address sources.
const (
	ClientIPCloudflare = gk.ClientIPCloudflare // behind cloudflared: the CF-Connecting-IP header
	ClientIPForwarded  = gk.ClientIPForwarded  // behind one reverse proxy: the last X-Forwarded-For hop
	ClientIPRemote     = gk.ClientIPRemote     // no proxy: the TCP peer
)

// Site says where the hub is served. Every package that builds URLs or checks origins takes one.
type Site = gk.Site

// ClientIP returns the client address of r under mode, falling back to the TCP peer.
func ClientIP(r *http.Request, mode ClientIPMode) string { return gk.ClientIP(r, mode) }

// Viewer is the signed-in person behind a request.
type Viewer = gk.Viewer

// WithViewer returns ctx carrying v.
func WithViewer(ctx context.Context, v Viewer) context.Context { return gk.WithViewer(ctx, v) }

// ViewerFrom returns the Viewer that WithViewer (or the gatekeeper's sign-in check) stored in ctx.
func ViewerFrom(ctx context.Context) (Viewer, bool) { return gk.ViewerFrom(ctx) }
