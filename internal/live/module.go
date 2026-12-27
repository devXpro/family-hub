package live

import (
	"errors"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/modreq"
	"github.com/devXpro/family-hub/internal/people"
)

// The gateway's Caller opens the modules' live WebSockets.
var _ Dialer = (*gateway.Caller)(nil)

// Params is what the fx module needs. Options is optional (tests give their own).
type Params struct {
	fx.In

	Lifecycle fx.Lifecycle
	Store     Store
	Registry  core.ModuleRegistry
	Hub       core.Store // the people
	Sessions  core.Sessions
	Caller    core.ModuleCaller
	Site      core.Site
	Log       *zap.Logger
	Options   Options `optional:"true"`
}

// Results are the service, its route (group "routes"), its ops of the request channel (group modreq.GroupOps) and its
// part of a person's erase (group "person_erasers").
type Results struct {
	fx.Out

	Service *Service
	Routes  core.RouteRegistrar `group:"routes"`
	Ops     []modreq.Op         `group:"modreq_ops,flatten"`
	Eraser  people.HubEraser    `group:"person_erasers"`
}

// errNoDialer: the graph's module caller cannot open a live session's WebSocket.
var errNoDialer = errors.New("live: the module caller does not open live sessions")

// Module provides the live relay. It needs a Store (internal/store), core.ModuleRegistry, core.Store, core.Sessions,
// the gateway's core.ModuleCaller (which must be a Dialer), core.Site and a *zap.Logger. The admin API's access changes
// reach it through WithAccessWatcher, decorated at the graph's root.
var Module = fx.Module("live", fx.Provide(newFx))

func newFx(p Params) (Results, error) {
	d, ok := p.Caller.(Dialer)
	if !ok {
		return Results{}, errNoDialer
	}
	s := New(Deps{Store: p.Store, Registry: p.Registry, People: p.Hub.People(), Sessions: p.Sessions, Dialer: d,
		Site: p.Site, Log: p.Log.Named("live")}, p.Options)
	p.Lifecycle.Append(fx.StopHook(s.OnStop))
	return Results{Service: s, Routes: s, Ops: s.Ops(), Eraser: s}, nil
}
