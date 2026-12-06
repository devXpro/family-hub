package identity

import (
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
)

// Module provides *Keys, core.Signer and DeployKey. It needs a Config and a *zap.Logger in the graph (LoadConfig makes
// a Config from the environment); a core.Clock is optional. The keys are loaded, or made, when the graph is built, so
// a broken key file stops the start.
var Module = fx.Module("identity",
	fx.Provide(
		newFx,
		func(k *Keys) core.Signer { return k },
		func(k *Keys) DeployKey { return k.Deploy() },
	),
)

type fxParams struct {
	fx.In
	Lifecycle fx.Lifecycle
	Config    Config
	Log       *zap.Logger
	Clock     core.Clock `optional:"true"`
}

func newFx(p fxParams) (*Keys, error) {
	k, err := Open(p.Config.KeysDir(), p.Log.Named("identity"), p.Clock)
	if err != nil {
		return nil, err
	}
	p.Lifecycle.Append(fx.StopHook(k.Close))
	return k, nil
}
