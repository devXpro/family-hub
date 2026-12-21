package runtime

import (
	"github.com/moby/moby/client"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
)

// Module provides the runtime as jobs.Runtime and as *Runtime (its workers and tunnels, for the API), and the Host as
// WorkerLookup, over the deployer's one Docker client (build.Module provides it). It needs Config and a *zap.Logger;
// a WorkerEgress is optional: without one, the workers' routes are the runtime's own tunnels'. The supervisor stops
// after the jobs runner has stopped the modules.
var Module = fx.Module("runtime",
	fx.Provide(func(c *client.Client) Docker { return c }),
	fx.Provide(func(cfg Config, d Docker, log *zap.Logger) (*Host, error) {
		return NewHost(cfg, d, log.Named("runtime"))
	}),
	fx.Provide(func(p runtimeParams) *Runtime {
		r := New(p.Host, p.Log.Named("runtime"))
		r.SetWorkerEgress(p.Egress)
		p.Lifecycle.Append(fx.StopHook(r.Close))
		return r
	}),
	fx.Provide(func(r *Runtime) jobs.Runtime { return r }),
	fx.Provide(func(h *Host) WorkerLookup { return h }),
)

type runtimeParams struct {
	fx.In
	Host      *Host
	Log       *zap.Logger
	Lifecycle fx.Lifecycle
	Egress    WorkerEgress `optional:"true"`
}
