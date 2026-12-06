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

// Module provides the gatekeeper's services and routes to the hub: *adminsock.Registry, *auth.Auth and
// core.Sessions, *oauth.Server and core.TokenValidator, *gkpeople.Service, and their routes (group "routes"). It
// serves the admin socket while the app runs. It needs core.Site, config.AdminSock, core.Store,
// core.ModuleRegistry, *admin.Handler, *people.Eraser and a *zap.Logger; a core.Clock is optional.
var Module = fx.Module("gatekeeper",
	fx.Provide(
		adminsock.NewRegistry,
		newAuth,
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
}

// newAuth is sign-in with the hub's brand; it adds setup-link and reset-access to the admin socket and sweeps expired
// sessions while the app runs. reset-access has no part of the hub's.
func newAuth(p authParams) (*auth.Auth, error) {
	a, err := auth.New(auth.Options{
		Site: p.Site, Brand: Brand, Store: p.Store, Logger: slogzap.New(p.Log), Clock: p.Clock,
		Admin: p.Admin, AdminCLI: adminCLI,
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
	Apps     core.NativeApps `optional:"true"` // FH_NATIVE_APPS; none when absent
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
		Site: p.Site, Brand: Brand, Store: p.Store, Sessions: p.Sessions, Catalog: modules.Catalog(p.Modules),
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
// hub's modules in it.
func newPeople(p peopleParams) (*gkpeople.Service, error) {
	return gkpeople.New(gkpeople.Options{
		Site: p.Site, Brand: Brand, Sessions: p.Sessions, Store: p.Store, Inviter: Inviter(p.Auth), Revoker: p.OAuth,
		NormalizeName: auth.NormalizeName, Eraser: p.Eraser, Fields: p.Admin, Summaries: p.Admin,
		Log: slogzap.New(p.Log.Named("people")), Clock: p.Clock,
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

func authRoutes(a *auth.Auth) (core.RouteRegistrar, error) { return httpx.Mount(a, AuthRoutes...) }

func oauthRoutes(s *oauth.Server) (core.RouteRegistrar, error) { return httpx.Mount(s, OAuthRoutes...) }

func peopleRoutes(s *gkpeople.Service) (core.RouteRegistrar, error) {
	return httpx.Mount(s, PeopleRoutes...)
}

// Inviter is a as the people service's Inviter (tests build the service from its parts).
func Inviter(a *auth.Auth) gkpeople.Inviter { return inviter{a} }
