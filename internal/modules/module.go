package modules

import (
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
)

// Params is what the fx module needs: core.Store, core.Deployer and a *zap.Logger; a core.Clock and Options are
// optional.
type Params struct {
	fx.In

	Store    core.Store
	Deployer core.Deployer
	Log      *zap.Logger
	Clock    core.Clock `optional:"true"`
	Options  Options    `optional:"true"`
}

// Module provides *Service and core.ModuleRegistry, and runs the sync while the app runs.
var Module = fx.Module("modules",
	fx.Provide(
		func(p Params) *Service { return New(p.Store, p.Deployer, p.Log.Named("modules"), p.Clock, p.Options) },
		func(s *Service) core.ModuleRegistry { return s },
	),
	fx.Invoke(func(lc fx.Lifecycle, s *Service) { lc.Append(fx.Hook{OnStart: s.OnStart, OnStop: s.OnStop}) }),
)
