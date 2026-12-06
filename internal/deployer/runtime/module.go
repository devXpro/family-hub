package runtime

import (
	"github.com/moby/moby/client"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
)

// Module provides the runtime as jobs.Runtime, over the deployer's one Docker client (build.Module provides it).
// It needs Config and a *zap.Logger. The supervisor stops after the jobs runner has stopped the modules.
var Module = fx.Module("runtime",
	fx.Provide(func(c *client.Client) Docker { return c }),
	fx.Provide(func(cfg Config, d Docker, log *zap.Logger) (*Host, error) {
		return NewHost(cfg, d, log.Named("runtime"))
	}),
	fx.Provide(func(h *Host, log *zap.Logger, lc fx.Lifecycle) jobs.Runtime {
		r := New(h, log.Named("runtime"))
		lc.Append(fx.StopHook(r.Close))
		return r
	}),
)
