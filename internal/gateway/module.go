package gateway

import (
	"context"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/internal/modules"
)

// Module provides the gateway's routes (core.RouteRegistrar in the group "routes") and core.ModuleCaller. It needs
// core.Site, core.Signer, core.TokenValidator, core.ModuleRegistry, core.Store, core.NativeApps (FH_NATIVE_APPS, which
// may be none), identity.Config (for the keys directory, where SessionKeyFile lives) and a *zap.Logger in the graph;
// a core.Clock, a modules.BundleSelector (the bundle at /mcp/all; none leaves it out) and a HubVersion are
// optional. The session key is loaded, or made, when the graph is built, so a broken key file stops the start. From
// the start it checks in the background for connections of native apps the hub does not declare (apps.go).
//
// The Caller has a constructor of its own: the bundle's selection asks modules through it, and the gateway needs
// the selection.
var Module = fx.Module("gateway", fx.Provide(newFx, newCallerFx))

// HubVersion is the hub's version as the bundle's serverInfo names it.
type HubVersion string

type fxParams struct {
	fx.In
	Lifecycle fx.Lifecycle
	Site      core.Site
	Signer    core.Signer
	Tokens    core.TokenValidator
	Modules   core.ModuleRegistry
	Store     core.Store
	Apps      core.NativeApps
	Keys      identity.Config
	Log       *zap.Logger
	Clock     core.Clock             `optional:"true"`
	Bundle    modules.BundleSelector `optional:"true"`
	Version   HubVersion             `optional:"true"`
}

type fxResults struct {
	fx.Out
	Routes core.RouteRegistrar `group:"routes"`
}

func newFx(p fxParams) (fxResults, error) {
	log := p.Log.Named("gateway")
	key, err := LoadSessionKey(p.Keys.KeysDir(), log)
	if err != nil {
		return fxResults{}, err
	}
	d := Deps{
		Site: p.Site, Signer: p.Signer, Tokens: p.Tokens, Modules: p.Modules,
		People: p.Store.People(), Grants: p.Store.OAuth(), Log: log, Now: p.Clock, SessionKey: key, Apps: p.Apps,
		Bundle: p.Bundle, Audit: storeAudit{p.Store},
	}
	g := New(d, Options{Version: string(p.Version)})
	p.Lifecycle.Append(fx.StopHook(g.Close))
	return fxResults{Routes: g}, nil
}

// storeAudit is the store's audit as an Auditor, asked for at each entry.
type storeAudit struct{ st core.Store }

func (a storeAudit) Append(ctx context.Context, e core.AuditEntry) error {
	return a.st.Audit().Append(ctx, e)
}

type callerParams struct {
	fx.In
	Lifecycle fx.Lifecycle
	Site      core.Site
	Signer    core.Signer
	Modules   core.ModuleRegistry
	Store     core.Store
	Apps      core.NativeApps
	Log       *zap.Logger
	Clock     core.Clock `optional:"true"`
}

// newCallerFx is the Caller, and the check of the native apps' connections at the start.
func newCallerFx(p callerParams) core.ModuleCaller {
	log := p.Log.Named("gateway")
	c := NewCaller(Deps{Site: p.Site, Signer: p.Signer, Modules: p.Modules, Log: log, Now: p.Clock}, CallerOptions{})
	p.Lifecycle.Append(fx.StopHook(c.Close))
	p.Lifecycle.Append(appCheckHook(p.Store, p.Apps, log))
	return c
}
