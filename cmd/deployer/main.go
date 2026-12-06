// Command deployer builds, runs and supervises the hub's modules. It holds the Docker socket
// and listens only on a unix socket, where the hub signs every request.
//
//	deployer serve                     run the API and supervise the modules
//	deployer allow list                print the repo allowlist, with a warning for broad entries
//	deployer allow add <entry>         allow a repo at refs, e.g. github.com/example/notes@main,stable
//	deployer allow remove <entry>
//
// An entry is host/owner/name@ref,ref; without @refs only the repo's default branch may deploy. The allowlist
// changes only through `deployer allow`, run on the server, e.g.
// `docker compose exec deployer deployer allow add github.com/example/notes@main,stable`. Settings come from
// FD_* variables. Module images are built on the deployer's own BuildKit (internal/deployer/build), never on the
// daemon's.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/caarlos0/env/v11"
	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/deployer/allow"
	"github.com/devXpro/family-hub/internal/deployer/api"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/release"
	"github.com/devXpro/family-hub/internal/deployer/runtime"
	"github.com/devXpro/family-hub/internal/deployer/source"
)

const usage = `usage:
  deployer serve
  deployer allow list
  deployer allow add <host/owner/name@ref,ref>
  deployer allow remove <host/owner/name[@ref,ref]>`

// startTimeout bounds starting; stopTimeout leaves room to cancel jobs and stop every module (jobs.ShutdownGrace)
// inside compose's stop_grace_period of 120 s. warmTimeout bounds making the module builder at start, its image pull
// included.
const (
	startTimeout = 30 * time.Second
	stopTimeout  = jobs.ShutdownGrace + 25*time.Second
	warmTimeout  = 10 * time.Minute
)

// config is the deployer's environment, prefix FD_. internal/config may take it over.
type config struct {
	StackDir      string        `env:"STACK_DIR" envDefault:"/stack"`
	Socket        string        `env:"SOCKET" envDefault:"/run/family-hub/deployer.sock"`
	SocketGID     int           `env:"SOCKET_GID" envDefault:"-1"`
	DeployPub     string        `env:"HUB_DEPLOY_PUB"` // <stack>/data/hub/keys/deploy.pub when empty
	LogLevel      string        `env:"LOG_LEVEL" envDefault:"info"`
	Git           string        `env:"GIT" envDefault:"git"`
	Docker        string        `env:"DOCKER" envDefault:"docker"`
	Frontend      string        `env:"DOCKERFILE_FRONTEND"` // build.DefaultFrontend when empty
	FetchTimeout  time.Duration `env:"FETCH_TIMEOUT" envDefault:"5m"`
	BuildKitImage string        `env:"BUILDKIT_IMAGE"` // the module builder's image, build.DefaultBuildKitImage when empty
}

func loadConfig(environ map[string]string) (config, error) {
	opts := env.Options{Prefix: "FD_"}
	if environ != nil {
		opts.Environment = environ
	}
	cfg, err := env.ParseAsWithOptions[config](opts)
	if err != nil {
		return config{}, fmt.Errorf("config: %w", err)
	}
	if !filepath.IsAbs(cfg.StackDir) {
		return config{}, fmt.Errorf("config: FD_STACK_DIR must be absolute, got %q", cfg.StackDir)
	}
	if cfg.DeployPub == "" {
		cfg.DeployPub = filepath.Join(cfg.StackDir, "data", "hub", "keys", "deploy.pub")
	}
	return cfg, nil
}

func (c config) dir(parts ...string) string {
	return filepath.Join(append([]string{c.StackDir, "data", "deployer"}, parts...)...)
}

func (c config) allow() allow.Config { return allow.Config{Path: c.dir(allow.FileName)} }

func (c config) source() source.Config {
	return source.Config{Git: c.Git, TokenFile: c.dir(source.TokenFileName), Timeout: c.FetchTimeout}
}

// build is the builder's config. Its network (FD_BUILD_NETWORK) and the module pool it must lie in (FD_SUBNET_POOL)
// are the runtime's, which makes the network in Reconcile and filters the pool.
func (c config) build(rc runtime.Config) build.Config {
	return build.Config{Docker: c.Docker, Frontend: c.Frontend, Image: c.BuildKitImage,
		Network: rc.BuildNetwork, Pool: rc.SubnetPool}
}
func (c config) check() check.Config { return check.Config{WorkDir: c.dir("work")} }
func (c config) api() api.Config {
	return api.Config{Socket: c.Socket, SocketGID: c.SocketGID, DeployPub: c.DeployPub}
}
func (c config) jobs() jobs.Config {
	return jobs.Config{StateFile: c.dir("state.json"), JobsDir: c.dir("jobs"), WorkDir: c.dir("work")}
}

// release is the release checks' config: their clones live in the work directory, next to the plans'.
func (c config) release() release.Config {
	return release.Config{WorkDir: c.dir("work")}
}

func main() {
	if err := run(os.Args[1:], os.Stdout, nil); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "deployer:", err)
		os.Exit(1)
	}
}

// run runs one command; environ replaces the process environment in tests.
func run(args []string, out io.Writer, environ map[string]string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	cfg, err := loadConfig(environ)
	if err != nil {
		return err
	}
	switch args[0] {
	case "serve":
		if len(args) != 1 {
			return errors.New(usage)
		}
		return serve(cfg)
	case "allow":
		return allowCommand(allow.New(cfg.allow()), args[1:], out)
	default:
		return errors.New(usage)
	}
}

func allowCommand(f *allow.File, args []string, out io.Writer) error {
	switch {
	case len(args) == 1 && args[0] == "list":
		entries, err := f.List()
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			_, _ = fmt.Fprintln(out, "the allowlist is empty: no repo may be deployed")
		}
		for _, e := range entries {
			_, _ = fmt.Fprintln(out, e)
			for _, w := range allow.Warnings(e) {
				_, _ = fmt.Fprintln(out, "  warning: "+w)
			}
		}
		return nil
	case len(args) == 2 && args[0] == "add":
		added, err := f.Add(args[1])
		if err != nil {
			return err
		}
		if added {
			_, _ = fmt.Fprintf(out, "added %s\n", args[1])
		} else {
			_, _ = fmt.Fprintf(out, "%s is already allowed\n", args[1])
		}
		return nil
	case len(args) == 2 && args[0] == "remove":
		removed, err := f.Remove(args[1])
		if err != nil {
			return err
		}
		if removed {
			_, _ = fmt.Fprintf(out, "removed %s\n", args[1])
		} else {
			_, _ = fmt.Fprintf(out, "%s is not in the allowlist\n", args[1])
		}
		return nil
	default:
		return errors.New(usage)
	}
}

// options is the deployer's Fx graph.
func options(cfg config, log *zap.Logger) []fx.Option {
	return []fx.Option{
		fx.Supply(log, cfg.allow(), cfg.source(), cfg.check(), cfg.release(), cfg.jobs(), cfg.api()),
		fx.Provide(cfg.build),
		fx.WithLogger(func() fxevent.Logger { return &fxevent.ZapLogger{Logger: log.Named("fx")} }),
		allow.Module, source.Module, build.Module, check.Module, release.Module, jobs.Module, api.Module,
		runtimeModule,
	}
}

func serve(cfg config) error {
	log, err := newLogger(cfg.LogLevel)
	if err != nil {
		return err
	}
	defer func() { _ = log.Sync() }()
	var builder *build.Builder
	app := fx.New(append(options(cfg, log), fx.Populate(&builder))...)
	if err := app.Err(); err != nil {
		return err
	}
	startCtx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	if err := app.Start(startCtx); err != nil {
		return err
	}
	warmed := warm(builder, log)
	sig := <-app.Wait()
	log.Info("stopping", zap.String("signal", sig.Signal.String()))
	warmed()
	stopCtx, cancelStop := context.WithTimeout(context.Background(), stopTimeout)
	defer cancelStop()
	return app.Stop(stopCtx)
}

// warm makes the module builder ready in the background, so the first deploy does not wait for its image; every
// build makes it ready anyway. The returned func stops it and waits.
func warm(b interface{ Ready(context.Context) error }, log *zap.Logger) func() {
	ctx, cancel := context.WithTimeout(context.Background(), warmTimeout)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := b.Ready(ctx); err != nil {
			log.Warn("the module builder is not ready; the next build tries again", zap.Error(err))
			return
		}
		log.Info("the module builder is ready")
	}()
	return func() {
		cancel()
		<-done
	}
}

func newLogger(level string) (*zap.Logger, error) {
	lvl, err := zapcore.ParseLevel(level)
	if err != nil {
		return nil, fmt.Errorf("config: FD_LOG_LEVEL: %w", err)
	}
	zc := zap.NewProductionConfig()
	zc.Level = zap.NewAtomicLevelAt(lvl)
	return zc.Build()
}
