package tunnels

import (
	"slices"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/notify"
)

// Params is what the fx module needs. The deployer client must make the tunnel calls too (Deployer:
// internal/deployclient's Client does); a deployer that does not (a test's fake) leaves tunnels unavailable. Extra
// (the workers' routes), Workers (their releases) and a Clock are optional.
type Params struct {
	fx.In

	Lifecycle fx.Lifecycle
	Store     Store
	Hub       core.Store
	Registry  core.ModuleRegistry
	Deployer  core.Deployer
	Notify    *notify.Service
	Alerts    *alerts.Watcher
	Sessions  core.Sessions
	Site      core.Site
	HTTP      httpx.Config // its ModulePool and TrustedProxies (fh-edge): no profile's address may be in them
	Log       *zap.Logger
	Clock     core.Clock   `optional:"true"`
	Extra     ExtraRoutes  `optional:"true"`
	Workers   WorkerRoutes `optional:"true"`
}

// Results are the service (for the workers too: RouteForWorker, EligibleForFamily, Sync) and its routes (group
// "routes").
type Results struct {
	fx.Out

	Service *Service
	Routes  core.RouteRegistrar `group:"routes"`
}

// Module provides the tunnels' service and runs its loop while the app runs.
var Module = fx.Module("tunnels", fx.Provide(newFx))

func newFx(p Params) Results {
	dep, _ := p.Deployer.(Deployer)
	s := New(Deps{Store: p.Store, Hub: p.Hub, Registry: p.Registry, Deployer: dep, Notifier: p.Notify,
		Admin: p.Alerts, Extra: p.Extra, Workers: p.Workers, Sessions: p.Sessions, Site: p.Site, Log: p.Log.Named("tunnels"),
		Clock: p.Clock}, Options{Reserved: slices.Concat(p.HTTP.ModulePool, p.HTTP.TrustedProxies)})
	p.Lifecycle.Append(fx.Hook{OnStart: s.OnStart, OnStop: s.OnStop})
	return Results{Service: s, Routes: s}
}
