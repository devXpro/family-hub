package workers

import (
	"context"
	"errors"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/modules"
)

// Params is what the fx module needs. Router and Tunnels are optional: without them every worker goes direct. The
// tunnels' Service takes this one as its ExtraRoutes, so it is wired with Service.SetRouting from an fx.Invoke rather
// than through these fields, which would make a cycle.
type Params struct {
	fx.In

	Lifecycle fx.Lifecycle
	Site      core.Site
	Sessions  core.Sessions
	Hub       core.Store
	Store     Store
	Registry  core.ModuleRegistry
	Caller    core.ModuleCaller
	Deployer  core.Deployer
	Log       *zap.Logger
	Clock     core.Clock `optional:"true"`
	Router    Router     `optional:"true"`
	Tunnels   TunnelSync `optional:"true"`
}

// Results are the service and its superadmin routes (group "routes").
type Results struct {
	fx.Out

	Service *Service
	Routes  core.RouteRegistrar `group:"routes"`
}

// Module provides the workers service and runs its loops while the app runs; the module service's jobs drain the
// module's workers through it (modules.Drainer). The module caller must make the release calls (ReleaseCaller:
// internal/gateway's Caller does) and the deployer the worker calls (Deployer: internal/deployclient's Client does).
var Module = fx.Module("workers",
	fx.Provide(newFx),
	fx.Invoke(func(m *modules.Service, s *Service) { m.SetDrainer(s) }),
)

// errNoWorkers answers every worker call of a graph whose deployer client or module caller cannot make them (a test's
// fakes): the hub runs, and its modules get no worker.
var errNoWorkers = errors.New("workers: this hub's deployer client or module caller cannot make the worker calls")

func newFx(p Params) Results {
	log := p.Log.Named("workers")
	rel, ok := p.Caller.(ReleaseCaller)
	if !ok {
		log.Warn("the module caller makes no release calls: workers are off")
		rel = noWorkers{}
	}
	dep, ok := p.Deployer.(Deployer)
	if !ok {
		log.Warn("the deployer client makes no worker calls: workers are off")
		dep = noWorkers{}
	}
	s := New(Deps{Store: p.Store, People: p.Hub.People(), Accounts: p.Hub.Accounts(), Audit: p.Hub.Audit(),
		Modules: p.Registry, Deployer: dep, Releaser: rel, Router: p.Router, Tunnels: p.Tunnels, Site: p.Site,
		Sessions: p.Sessions, Log: log, Now: p.Clock}, Options{})
	p.Lifecycle.Append(fx.Hook{OnStart: s.OnStart, OnStop: s.OnStop})
	return Results{Service: s, Routes: s}
}

// noWorkers is the Deployer and ReleaseCaller of a graph without them: every start fails (503), the list is empty.
type noWorkers struct{}

func (noWorkers) CreateWorker(context.Context, deployapi.WorkerRequest) (deployapi.WorkerStarted, error) {
	return deployapi.WorkerStarted{}, errNoWorkers
}

func (noWorkers) DeleteWorker(context.Context, string) error { return nil }

func (noWorkers) Workers(context.Context) ([]deployapi.WorkerInfo, error) { return nil, nil }

func (noWorkers) ReleaseWorker(context.Context, core.ModuleID, core.AccountID, core.PersonID, string, string) error {
	return errNoWorkers
}
