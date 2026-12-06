package gateway

import (
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
)

// Module provides the gateway's routes (core.RouteRegistrar in the group "routes") and core.ModuleCaller. It needs
// core.Site, core.Signer, core.TokenValidator, core.ModuleRegistry, core.Store, core.NativeApps (FH_NATIVE_APPS, which
// may be none), identity.Config (for the keys directory, where SessionKeyFile lives) and a *zap.Logger in the graph;
// a core.Clock is optional. The session key is loaded, or made, when the graph is built, so a broken key file stops
// the start. From the start it checks in the background for connections of native apps the hub does not declare
// (apps.go).
var Module = fx.Module("gateway", fx.Provide(newFx))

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
	Clock     core.Clock `optional:"true"`
}

type fxResults struct {
	fx.Out
	Routes core.RouteRegistrar `group:"routes"`
	Caller core.ModuleCaller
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
	}
	g := New(d, Options{})
	c := NewCaller(d, CallerOptions{})
	p.Lifecycle.Append(fx.StopHook(func() {
		g.Close()
		c.Close()
	}))
	p.Lifecycle.Append(appCheckHook(p.Store, p.Apps, log))
	return fxResults{Routes: g, Caller: c}, nil
}
