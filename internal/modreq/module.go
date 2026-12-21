package modreq

import (
	"errors"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
)

// GroupOps is the Fx value group of the ops (Op); a package provides its ops there, e.g. with
// fx.ResultTags(`group:"modreq_ops,flatten"`) on a func returning []Op.
const GroupOps = "modreq_ops"

// Params is what the fx module needs. Options is optional (tests give their own).
type Params struct {
	fx.In

	Lifecycle fx.Lifecycle
	Registry  core.ModuleRegistry
	Caller    core.ModuleCaller
	Log       *zap.Logger
	Ops       []Op    `group:"modreq_ops"`
	Options   Options `optional:"true"`
}

// errNoModuleClient: the graph's module caller cannot make the calls of the request channel.
var errNoModuleClient = errors.New("modreq: the module caller does not make the request channel's calls")

// Module provides the *Service and runs it while the app runs. The module caller (core.ModuleCaller) must make the
// calls of the request channel too (ModuleClient: internal/gateway's Caller does).
var Module = fx.Module("modreq",
	fx.Provide(newFx),
	fx.Invoke(func(*Service) {}), // nothing else needs the service: it runs for its polls
)

func newFx(p Params) (*Service, error) {
	mc, ok := p.Caller.(ModuleClient)
	if !ok {
		return nil, errNoModuleClient
	}
	s, err := New(Deps{Registry: p.Registry, Modules: mc, Log: p.Log.Named("modreq")}, p.Options, p.Ops...)
	if err != nil {
		return nil, err
	}
	p.Lifecycle.Append(fx.Hook{OnStart: s.OnStart, OnStop: s.OnStop})
	return s, nil
}
