package bundle

import (
	"time"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
)

// Module provides the Selection, as itself and as the modules.BundleSelector of the bundle's door and catalog. It
// needs core.ModuleRegistry, core.Store, core.ModuleCaller and a *zap.Logger in the graph; a core.Clock is optional.
var Module = fx.Module("bundle", fx.Provide(newFx))

type fxParams struct {
	fx.In
	Modules core.ModuleRegistry
	Store   core.Store
	Caller  core.ModuleCaller
	Log     *zap.Logger
	Clock   core.Clock `optional:"true"`
}

type fxResults struct {
	fx.Out
	Selection *Selection
	Selector  modules.BundleSelector
}

// cardProbeTimeout bounds each module's status call on the Services card: shorter than the caller's own timeout, so
// that a module that hangs does not hold GET /api/account.
const cardProbeTimeout = 5 * time.Second

func newFx(p fxParams) fxResults {
	s := New(Deps{Registry: p.Modules, Store: p.Store, Caller: p.Caller, CardProbeTimeout: cardProbeTimeout, Now: p.Clock,
		Log: p.Log.Named("bundle")})
	return fxResults{Selection: s, Selector: s}
}
