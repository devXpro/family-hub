// Command fh-tunnel is the deployer's tunnel daemon (internal/deployer/tunneld). The deployer runs it in a container
// of its own when the hub has set up tunnels: the host's network namespace, NET_ADMIN and NET_RAW only, a read-only
// root, no Docker socket, and the tunnel directory (data/deployer/tunnel) mounted at /var/lib/fh-tunnel.
//
//	fh-tunnel run [--dir /var/lib/fh-tunnel] [--instance TOKEN]
//
// It stops on SIGTERM and leaves the host as it is: the interfaces, routes, rules and chains stay until a config
// without tunnels asks it to remove them.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployer/tunnel"
	"github.com/devXpro/family-hub/internal/deployer/tunneld"
)

const usage = "usage: fh-tunnel run [--dir DIR] [--instance TOKEN]"

func main() {
	if err := run(os.Args[1:]); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "fh-tunnel:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] != "run" {
		return errors.New(usage)
	}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	dir := fs.String("dir", tunnel.DaemonDir, "the tunnel directory")
	instance := fs.String("instance", "", "the token the deployer gave this container")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New(usage)
	}
	log, err := zap.NewProduction()
	if err != nil {
		return err
	}
	defer func() { _ = log.Sync() }()
	k, err := tunneld.NewKernel()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	log.Info("the tunnel daemon runs", zap.String("dir", *dir))
	err = tunneld.New(*dir, *instance, k, log.Named("tunnel")).Run(ctx)
	log.Info("the tunnel daemon stops; the host keeps its tunnels as they are")
	return err
}
