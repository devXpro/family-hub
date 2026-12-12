package notify

import (
	"errors"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/people"
	"github.com/devXpro/family-hub/internal/pushrelay"
)

// Params is what the fx module needs. Relay and Credential are optional: the relay is pushrelay.Client at
// FH_PUSH_RELAY signed with the relay key (and the Android relay one at FH_PUSH_RELAY_ANDROID when it is set), the
// credential the session's (tests give their own).
type Params struct {
	fx.In

	Lifecycle  fx.Lifecycle
	Config     Config
	Site       core.Site
	Store      Store
	Hub        core.Store
	Registry   core.ModuleRegistry
	Caller     core.ModuleCaller
	Key        RelayKey
	Sessions   core.Sessions
	Log        *zap.Logger
	Relay      Relay        `optional:"true"`
	Credential CredentialOf `optional:"true"`
}

// Results are the service, its routes (group "routes"), its part of a person's erase (group "person_erasers") and the
// watcher of changes of module access (core.AccessWatcher, which the admin API calls after a change).
type Results struct {
	fx.Out

	Service *Service
	Routes  core.RouteRegistrar `group:"routes"`
	Eraser  people.HubEraser    `group:"person_erasers"`
	Watcher core.AccessWatcher
}

// Module provides the notification service and runs it while the app runs. The module caller (core.ModuleCaller)
// must make the notification calls too (ModuleClient: internal/gateway's Caller does).
var Module = fx.Module("notify", fx.Provide(newFx))

// errNoModuleClient: the graph's module caller cannot make the notification calls.
var errNoModuleClient = errors.New("notify: the module caller does not make the outbox and result calls")

// errNoCapKey: the graph's RelayKey was not loaded with LoadRelayKey, so it has no key of call capabilities.
var errNoCapKey = errors.New("notify: no key of call capabilities (" + CapKeyFile + ")")

func newFx(p Params) (Results, error) {
	mc, ok := p.Caller.(ModuleClient)
	if !ok {
		return Results{}, errNoModuleClient
	}
	if len(p.Key.Cap) != capKeyBytes {
		return Results{}, errNoCapKey
	}
	relay := p.Relay
	if relay == nil && p.Config.On() {
		relay = pushrelay.NewClient(p.Config.Relay, p.Key.Private, nil)
	}
	var android Relay
	if p.Config.AndroidRelay != "" {
		android = pushrelay.NewClient(p.Config.AndroidRelay, p.Key.Private, nil)
	}
	s := New(Deps{Config: p.Config, Site: p.Site, Store: p.Store, Hub: p.Hub, Registry: p.Registry, Modules: mc,
		Relay: relay, AndroidRelay: android, Key: p.Key, Sessions: p.Sessions, Credential: p.Credential,
		Log: p.Log.Named("notify")}, Options{})
	p.Lifecycle.Append(fx.Hook{OnStart: s.OnStart, OnStop: s.OnStop})
	return Results{Service: s, Routes: s, Eraser: s, Watcher: s}, nil
}
