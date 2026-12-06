// Command hubctl is the tool for module authors. `hubctl module check <dir>` checks a module directory against
// the module contract (docs/CONTRACT.md): the static rules, a docker build, a run with an approximation of the
// deployer's runtime profile, and the conformance suite.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Exit codes.
const (
	exitOK    = 0
	exitFail  = 1 // the module breaks the contract
	exitUsage = 2 // bad arguments, or Docker is not usable
)

const usage = `usage: hubctl module check [--keep] [--timeout 20m] <dir>

Checks the module in <dir> (its Dockerfile and hub-module.yaml) against the Family Hub module contract:
static rules, docker build, a sandboxed run and the conformance suite. Exit code 0 means it passes.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) < 2 || args[0] != "module" || args[1] != "check" {
		_, _ = fmt.Fprint(stderr, usage)
		return exitUsage
	}
	fs := flag.NewFlagSet("hubctl module check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keep := fs.Bool("keep", false, "leave the containers, network and temporary files for a look afterwards")
	timeout := fs.Duration("timeout", 20*time.Minute, "the time limit of the whole check")
	if err := fs.Parse(args[2:]); err != nil {
		return exitUsage
	}
	if fs.NArg() != 1 {
		_, _ = fmt.Fprint(stderr, usage)
		return exitUsage
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	c := &checker{out: stdout, docker: execDocker, keep: *keep}
	ok, err := c.check(ctx, fs.Arg(0))
	switch {
	case err != nil:
		_, _ = fmt.Fprintf(stderr, "hubctl: %v\n", err)
		return exitUsage
	case !ok:
		_, _ = fmt.Fprintln(stdout, "RESULT: FAIL")
		return exitFail
	}
	_, _ = fmt.Fprintln(stdout, "RESULT: PASS")
	return exitOK
}
