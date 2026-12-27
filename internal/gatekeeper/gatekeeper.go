// Package gatekeeper runs the hub on MCP Gatekeeper (github.com/devXpro/mcp-gatekeeper): Module builds the
// gatekeeper's packages with the hub's names and plugs the hub into them.
//
//   - Brand: the cookie, header and product names on the wire, the ones the hub has always used, so signed-in people
//     stay signed in and open tabs keep working;
//   - the admin socket (adminsock): one registry for auth's commands and the hub's own (cmd/hub/app), served on the
//     socket while the hub runs; CLI is `hub admin`;
//   - sign-in (auth);
//   - the OAuth server (oauth) over the module registry (modules.Catalog), with the switches of the FH_* environment
//     (oauth.go) and the native apps (core.NativeApps);
//   - accounts, people, connections and the audit (people), with the hub's extensions: the modules of an account
//     (internal/admin) and "delete everything" across the modules (internal/people); the connections are the OAuth
//     grants only;
//   - every package's routes on the hub's Gin engine with the hub's route table (httpx.Mount, routes.go).
//
// The MCP access check (mcpguard) is internal/gateway's, the SPA handler (webui) internal/web's, the Cloudflare
// Tunnel setup (tunnel/cloudflare) cmd/hub/app's.
package gatekeeper

import (
	"context"
	"slices"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/adminsock"
	"github.com/devXpro/mcp-gatekeeper/auth"
	gk "github.com/devXpro/mcp-gatekeeper/core"
	"github.com/devXpro/mcp-gatekeeper/oauth"
	gkpeople "github.com/devXpro/mcp-gatekeeper/people"
	gkstore "github.com/devXpro/mcp-gatekeeper/store"

	"github.com/devXpro/family-hub/internal/admin"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/people"
	"github.com/devXpro/family-hub/internal/slogzap"
)

// Brand is what the hub puts on the wire: never change a name of a running hub (core.Brand).
var Brand = gk.Brand{
	Product:       "Family Hub",
	SessionCookie: "__Host-fh_session",
	TxnCookie:     "__Host-fh_txn",
	CSRFHeader:    "X-Family-Hub",
}

// CLI is `hub admin <command>` on the admin socket at socket.
func CLI(socket string) adminsock.CLI {
	return adminsock.CLI{Socket: socket, Prog: adminCLI, App: "hub",
		Hint: "Is the hub running? Run this inside its container."}
}

// adminCLI is how the operator runs an admin command.
const adminCLI = "hub admin"

// Module provides the gatekeeper's services and routes to the hub: *adminsock.Registry, *auth.Auth and its part of the
// discovery document (*auth.Discovery), core.Sessions, *oauth.Server and core.TokenValidator, *gkpeople.Service, and
// their routes (group "routes"). It serves the admin socket while the app runs. It needs core.Site, config.AdminSock, core.Store,
// core.ModuleRegistry, *admin.Handler, *people.Eraser and a *zap.Logger; a core.Clock, config.AppConnect, core.AndroidApp
// and an AndroidStatusSource are optional.
var Module = fx.Module("gatekeeper",
	fx.Provide(
		adminsock.NewRegistry,
		newAuth,
		discovery,
		func(a *auth.Auth) core.Sessions { return a },
		newOAuth,
		func(s *oauth.Server) core.TokenValidator { return s },
		newPeople,
		fx.Annotate(authRoutes, fx.ResultTags(`group:"routes"`)),
		fx.Annotate(oauthRoutes, fx.ResultTags(`group:"routes"`)),
		fx.Annotate(peopleRoutes, fx.ResultTags(`group:"routes"`)),
	),
	fx.Invoke(serveAdminSocket),
)

// serveAdminSocket serves the registry's commands on the admin socket from start to stop.
func serveAdminSocket(lc fx.Lifecycle, cfg config.AdminSock, reg *adminsock.Registry, log *zap.Logger) error {
	s, err := adminsock.New(adminsock.Options{Path: cfg.Path, Logger: slogzap.New(log), Registry: reg})
	if err != nil {
		return err
	}
	lc.Append(fx.Hook{OnStart: s.Start, OnStop: s.Stop})
	return nil
}

type authParams struct {
	fx.In

	Lifecycle fx.Lifecycle
	Site      core.Site
	Store     core.Store
	Admin     *adminsock.Registry
	Log       *zap.Logger
	Clock     core.Clock `optional:"true"`
	// Connect is FH_APP_CONNECT; absent (a graph that does not supply it) is on.
	Connect config.AppConnect `optional:"true"`
	// Android is the Android app the hub serves; absent or zero is none.
	Android core.AndroidApp `optional:"true"`
	// StatusSource is where the Android app's revocation list comes from; absent is Google's.
	StatusSource AndroidStatusSource `optional:"true"`
}

// Apps are the hub's native apps of the account API (MCP Gatekeeper's docs/NATIVE.md): their passkeys are named by
// AAGUID and their sessions by the product of the app's User-Agent. The AAGUID is compiled into the iPhone app.
var Apps = []auth.App{
	{Name: "Family Hub AI", AAGUID: "ea9ba5e2-db21-4c93-aa9f-5bff64a5b17f", Product: "FamilyHub"},
}

// newAuth is sign-in with the hub's brand; it adds setup-link and reset-access (and issue-link with
// FH_OPERATOR_LINKS=on) to the admin socket and sweeps expired sessions while the app runs. reset-access has no part
// of the hub's. Native apps sign in with the session header and add devices with device links (docs/NATIVE.md). With
// FH_APP_CONNECT=off there is no app connect, and so no App Attest, which guards its exchange: discovery then says
// neither, and the iPhone app redeems a device link itself.
//
// A hub that serves an Android app (core.AndroidApp) with app connect on also takes the Android app's Android Key
// Attestation at the exchange, checked against Google's status list, which it then fetches and keeps fresh
// (androidStatus); discovery says "android_key_attestation": true. Without the app nothing of it exists and nothing
// is fetched.
func newAuth(p authParams) (*auth.Auth, error) {
	cfg, err := parseAuthConfig(nil)
	if err != nil {
		return nil, err
	}
	if p.Connect.Off {
		cfg.appAttest = nil
	}
	var android *auth.AndroidAttest
	if p.Android.On() && !p.Connect.Off {
		if cfg.appAttest == nil {
			return nil, errNoAppleWithAndroid
		}
		status := newAndroidStatus(p.StatusSource, p.Log.Named("android"), p.Clock)
		android = &auth.AndroidAttest{
			Apps:    []auth.AndroidApp{{Package: p.Android.Package, CertDigests: p.Android.CertDigests}},
			Revoked: status.Revoked,
		}
		p.Lifecycle.Append(fx.Hook{OnStart: status.start, OnStop: status.stop})
	}
	a, err := auth.New(auth.Options{
		Site: p.Site, Brand: Brand, Store: p.Store, Logger: slogzap.New(p.Log), Clock: p.Clock,
		Admin: p.Admin, AdminCLI: adminCLI,
		NativeSessions: true, DeviceLinks: true, Recovery: true, AppConnect: !p.Connect.Off, Apps: Apps, OperatorLinks: cfg.operatorLinks,
		AppAttest: cfg.appAttest, AndroidAttest: android,
	})
	if err != nil {
		return nil, err
	}
	p.Lifecycle.Append(fx.Hook{OnStart: a.Start, OnStop: a.Stop})
	return a, nil
}

type oauthParams struct {
	fx.In

	Site     core.Site
	Store    core.Store
	Sessions core.Sessions
	Modules  core.ModuleRegistry
	Apps     core.NativeApps        `optional:"true"` // FH_NATIVE_APPS; none when absent
	Bundle   modules.BundleSelector `optional:"true"` // the bundle, resource "all"; none leaves it out
	Log      *zap.Logger
	Clock    core.Clock `optional:"true"`
}

// newOAuth is the authorization server of the hub's modules, with the switches of the FH_* environment and the
// hub's native apps (core.NativeApps), which register by DCR with a loopback callback.
func newOAuth(p oauthParams) (*oauth.Server, error) {
	c, err := LoadOAuthConfig()
	if err != nil {
		return nil, err
	}
	sw, err := c.settings()
	if err != nil {
		return nil, err
	}
	return oauth.New(oauth.Options{
		Site: p.Site, Brand: Brand, Store: p.Store, Sessions: p.Sessions, Catalog: modules.Catalog(p.Modules, p.Bundle),
		Paths: core.MCPPaths, Logger: slogzap.New(p.Log), Clock: p.Clock,
		ConsentStepUpOff: !sw.stepUp, TxnBindingOff: !sw.binding, RefuseConnectorCallback: !sw.connector,
		NativeApps: p.Apps,
	})
}

type peopleParams struct {
	fx.In

	Site     core.Site
	Sessions core.Sessions
	Store    core.Store
	Auth     *auth.Auth
	OAuth    *oauth.Server
	Admin    *admin.Handler
	Eraser   *people.Eraser
	Log      *zap.Logger
	Clock    core.Clock `optional:"true"`
}

// newPeople is the account and superadmin API of accounts, members, invites, connections and the audit, with the
// hub's modules in it. People may delete their own account (DELETE /api/me): it goes through the store's
// People().Delete, so the hub's cascade and the erase from the modules follow as for a member an owner removes.
func newPeople(p peopleParams) (*gkpeople.Service, error) {
	return gkpeople.New(gkpeople.Options{
		Site: p.Site, Brand: Brand, Sessions: p.Sessions, Store: p.Store, Inviter: Inviter(p.Auth), Revoker: p.OAuth,
		Recovery: Recovery(p.Auth), NormalizeName: auth.NormalizeName, Eraser: p.Eraser, Fields: p.Admin,
		Summaries: p.Admin, SelfDelete: true, Log: slogzap.New(p.Log.Named("people")), Clock: p.Clock,
	})
}

// inviter is *auth.Auth as the people service's Inviter: the same invites, as gkpeople.IssuedInvite.
type inviter struct{ a *auth.Auth }

func (i inviter) IssueInvite(ctx context.Context, kind core.InviteKind, account core.AccountID, name string,
	by core.PersonID) (gkpeople.IssuedInvite, error) {
	inv, err := i.a.IssueInvite(ctx, kind, account, name, by)
	return gkpeople.IssuedInvite(inv), err
}

func (i inviter) IssueInviteIn(ctx context.Context, st gkstore.Store, kind core.InviteKind, account core.AccountID,
	name string, by core.PersonID) (gkpeople.IssuedInvite, error) {
	inv, err := i.a.IssueInviteIn(ctx, st, kind, account, name, by)
	return gkpeople.IssuedInvite(inv), err
}

type authRoutesParams struct {
	fx.In

	Auth    *auth.Auth
	Connect config.AppConnect `optional:"true"`
}

// authRoutes mounts AuthRoutes, less the app connect routes the auth does not have when FH_APP_CONNECT is off.
func authRoutes(p authRoutesParams) (core.RouteRegistrar, error) {
	routes := AuthRoutes
	if p.Connect.Off {
		routes = slices.DeleteFunc(slices.Clone(routes), func(r string) bool { return slices.Contains(appConnectRoutes, r) })
	}
	return httpx.Mount(p.Auth, routes...)
}

func oauthRoutes(s *oauth.Server) (core.RouteRegistrar, error) { return httpx.Mount(s, OAuthRoutes...) }

func peopleRoutes(s *gkpeople.Service) (core.RouteRegistrar, error) {
	return httpx.Mount(s, PeopleRoutes...)
}

// Inviter is a as the people service's Inviter (tests build the service from its parts).
func Inviter(a *auth.Auth) gkpeople.Inviter { return inviter{a} }

// recoveryIssuer is *auth.Auth as the people service's RecoveryIssuer: recovery links along core.MayRecover.
type recoveryIssuer struct{ a *auth.Auth }

func (r recoveryIssuer) IssueRecovery(ctx context.Context, target, by core.PersonID) (gkpeople.IssuedInvite, error) {
	inv, err := r.a.IssueRecovery(ctx, target, by)
	return gkpeople.IssuedInvite(inv), err
}

// Recovery is a as the people service's RecoveryIssuer: it turns recovery links on (tests build the service from its
// parts).
func Recovery(a *auth.Auth) gkpeople.RecoveryIssuer { return recoveryIssuer{a} }

// discovery is the gatekeeper's part of the hub's discovery document (/.well-known/family-hub, internal/wellknown). Its
// recovery flag comes from auth.Options.Recovery, which newAuth sets (and newPeople gives the people service a
// RecoveryIssuer).
func discovery(a *auth.Auth) *auth.Discovery {
	d := a.Discovery()
	return &d
}
