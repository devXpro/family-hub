package main

import (
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"

	"github.com/caarlos0/env/v11"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployer/api"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/runtime"
)

// runtimeModule provides the module runtime (internal/deployer/runtime) with its part of the FD_* environment, and
// the runtime as the API's tunnel service and its workers to the API.
var runtimeModule = fx.Options(
	fx.Provide(func(jc jobs.Config) (runtime.Config, error) { return runtimeConfig(jc, nil) }),
	runtime.Module,
	fx.Provide(func(rt jobs.Runtime) (api.TunnelService, error) {
		ts, ok := rt.(api.TunnelService)
		if !ok {
			return nil, errors.New("the runtime serves no tunnels")
		}
		return ts, nil
	}),
	fx.Provide(func(r *runtime.Runtime) api.Workers { return r }),
	// The resources: the sampler, its routes, the clean job's work, and the images the clean job keeps.
	fx.Provide(func(h *runtime.Host, bc build.Config, log *zap.Logger, lc fx.Lifecycle) *runtime.Sampler {
		s := runtime.NewSampler(h, runtime.SamplerConfig{Builder: bc.Builder, BuilderImage: bc.Image},
			log.Named("resources"))
		lc.Append(fx.Hook{OnStart: s.Start, OnStop: s.Stop})
		return s
	}),
	fx.Provide(func(s *runtime.Sampler) api.Resources { return s }),
	fx.Provide(func(s *runtime.Sampler) jobs.DiskCleaner { return s }),
	fx.Invoke(func(s *runtime.Sampler, r *jobs.Runner) { s.SetModules(r.KeptImages) }),
)

// runtimeEnv is the runtime's part of the deployer's environment, prefix FD_.
type runtimeEnv struct {
	SubnetPool    string   `env:"SUBNET_POOL" envDefault:"10.231.0.0/16"`
	HubIssuer     string   `env:"HUB_ISSUER"`     // the hub's public URL: the modules' $HUB_ISSUER
	HubContainer  string   `env:"HUB_CONTAINER"`  // fh-hub in the stack; without it the hub is not joined
	FirewallImage string   `env:"FIREWALL_IMAGE"` // the deployer's own image when empty
	DNS           []string `env:"DNS" envSeparator:","`
	Self          string   `env:"SELF"`          // the deployer's own container; found by itself when empty
	BuildNetwork  string   `env:"BUILD_NETWORK"` // the module builder's network; fh-build when empty, here and in build
	TunnelImage   string   `env:"TUNNEL_IMAGE"`  // the tunnel daemon's image; the firewall helper's when empty
}

// runtimeConfig reads the runtime's settings; environ replaces the process environment in tests. The stack folder
// is the one the jobs runner keeps state.json in: <stack>/data/deployer/state.json.
func runtimeConfig(jc jobs.Config, environ map[string]string) (runtime.Config, error) {
	opts := env.Options{Prefix: "FD_"}
	if environ != nil {
		opts.Environment = environ
	}
	e, err := env.ParseAsWithOptions[runtimeEnv](opts)
	if err != nil {
		return runtime.Config{}, fmt.Errorf("config: %w", err)
	}
	deployerDir := filepath.Dir(jc.StateFile)
	if filepath.Base(deployerDir) != "deployer" || filepath.Base(filepath.Dir(deployerDir)) != "data" {
		return runtime.Config{}, fmt.Errorf("config: %s is not <stack>/data/deployer/state.json", jc.StateFile)
	}
	pool, err := netip.ParsePrefix(e.SubnetPool)
	if err != nil {
		return runtime.Config{}, fmt.Errorf("config: FD_SUBNET_POOL: %w", err)
	}
	dns, err := runtime.ParseDNS(e.DNS)
	if err != nil {
		return runtime.Config{}, fmt.Errorf("config: FD_DNS: %w", err)
	}
	return runtime.Config{
		StackDir:      filepath.Dir(filepath.Dir(deployerDir)),
		Issuer:        e.HubIssuer,
		SubnetPool:    pool,
		Hub:           e.HubContainer,
		Self:          e.Self,
		FirewallImage: e.FirewallImage,
		DNS:           dns,
		BuildNetwork:  e.BuildNetwork,
		Tunnels:       runtime.TunnelOptions{Image: e.TunnelImage},
	}, nil
}
