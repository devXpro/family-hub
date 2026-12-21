// Command hub is the Family Hub server.
//
//	hub serve              run the hub: settings from the FH_* environment (docs/INSTALL.md)
//	hub admin <command>    run an admin command inside the running hub, over data/hub/admin.sock
//	hub admin help         list the admin commands
//	hub admin --qr <cmd>   the same, then a QR code of the link it printed (setup-link, reset-access)
//
// On a server: `docker compose exec hub hub admin setup-link`.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/fx"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/mcp-gatekeeper/adminsock"

	"github.com/devXpro/family-hub/cmd/hub/app"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/store"
)

const usage = `usage:
  hub serve
  hub admin <command> [args]   (hub admin help lists them)
  hub admin --qr <command>     the same, then a QR code of the link it printed
`

// startTimeout covers the store's wait for Mongo (store.StartWait, after a reboot) and the rest of the start;
// stopTimeout stays inside compose's stop_grace_period of the hub (30 s).
const (
	startTimeout = store.StartWait + time.Minute
	stopTimeout  = 25 * time.Second
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return adminsock.ExitUsage
	}
	switch args[0] {
	case "serve":
		if len(args) != 1 {
			_, _ = fmt.Fprint(stderr, usage)
			return adminsock.ExitUsage
		}
		return serve(stderr)
	case "admin":
		path, err := config.AdminSocketFromEnv(nil)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "hub admin:", err)
			return adminsock.ExitFailed
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		cli, rest := gatekeeper.CLI(path), args[1:]
		if len(rest) > 1 && rest[0] == qrFlag {
			return runAdminQR(stdout, func(w io.Writer) int { return cli.Run(ctx, rest[1:], stdin, w, stderr) })
		}
		return cli.Run(ctx, rest, stdin, stdout, stderr)
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		return adminsock.ExitOK
	default:
		_, _ = fmt.Fprint(stderr, usage)
		return adminsock.ExitUsage
	}
}

func serve(stderr io.Writer) int {
	cfg, err := config.Load(nil)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "hub:", err)
		return 1
	}
	log, err := newLogger(cfg.Level())
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "hub: logger:", err)
		return 1
	}
	defer func() { _ = log.Sync() }()

	a := fx.New(app.Options(cfg, log), httpx.Serve)
	if err := a.Err(); err != nil {
		log.Error("cannot build the hub", zap.Error(err))
		return 1
	}
	startCtx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	if err := a.Start(startCtx); err != nil {
		log.Error("cannot start the hub", zap.Error(err))
		return 1
	}
	log.Info("hub started", zap.String("public_url", cfg.PublicURL))
	sig := <-a.Wait()
	log.Info("hub stopping", zap.String("signal", sig.Signal.String()))
	stopCtx, cancelStop := context.WithTimeout(context.Background(), stopTimeout)
	defer cancelStop()
	if err := a.Stop(stopCtx); err != nil {
		log.Error("stopped with errors", zap.Error(err))
		return 1
	}
	return sig.ExitCode
}

// newLogger is JSON on stdout at level, without sampling.
func newLogger(level zapcore.Level) (*zap.Logger, error) {
	c := zap.NewProductionConfig()
	c.Level = zap.NewAtomicLevelAt(level)
	c.Sampling = nil
	c.EncoderConfig.TimeKey = "ts"
	c.EncoderConfig.EncodeTime = zapcore.ISO8601TimeEncoder
	c.OutputPaths = []string{"stdout"}
	return c.Build()
}
