//go:build integration

// Command localstack runs the real hub stack on a local Docker (Docker Desktop on a Mac, or a Linux box) for end-to-end
// runs of modules that need what only the real stack does: the deployer's builds from source, its firewall, worker
// boxes, tunnels and the live relay. It is test tooling: it never ships, and it runs nothing next to a real stack.
//
// The stack is deploy/install.sh's own, in proxy mode, with a test front door in front of the hub, all in one state
// directory (-dir, default /tmp/fhi3):
//   - the front door: TLS for https://hub.example.test:18443 with a test CA made here, published on 127.0.0.1;
//   - a git server for the deployer (https://git.example.test/<owner>/<name>.git) serving bare repos the state
//     directory holds, so a module is installed from a local checkout without any remote repo;
//   - a push relay that keeps what the hub sends, so a simulated phone opens its pushes.
//
// Commands (see usage): up, down, repo, allow, install, person, api, connect, phone, vm. Every secret (passkeys,
// session and OAuth tokens, device keys, WireGuard keys) stays in files of the state directory, readable by their
// owner only; nothing prints one.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const usage = `usage: localstack <command> [flags]

  certs                              make the test CA and the front door's certificate (up does it too)
  up -src <hub checkout>             install and start the stack (proxy mode, test front door, git server, relay)
  down                               remove everything the stack and these commands made
  repo -name <owner/name> -from <checkout> -ref <branch>[,<branch>]
                                     push branches of a local checkout into the git server
  allow <host/owner/name@ref,ref>    deployer allow add
  install [-timeout 40m] <repo@ref>  hub admin module install
  person -name <Name> [-family <name>] [-by <owner>]
                                     the first person (the superadmin, with a setup link) or a family member
  api -as <Name> [-stepup] <METHOD> <path> [<json>|@file]
                                     one call of the hub's API in the person's session; prints status and body
  connect -as <Name> -module <id> [-client <name>]
                                     an assistant's OAuth connection (DCR, PKCE, consent); the tokens go to a file
  token -as <Name> -module <id>      refresh the connection's tokens
  phone register|pushes|confirm|add-login -as <Name> ...
                                     a simulated iPhone: its device keys, its pushes, its confirmations
  vm tool|fixture|home|wipe ...      fixtures in the Docker VM: a server behind a veth, a home WireGuard router

Every command takes -dir <state directory> (default /tmp/fhi3, or $FHI3_DIR). Every command that touches Docker first
checks that the Docker host is Docker Desktop's VM (set FHI3_FORCE=1 on a box made for tests) and that no other hub
stack runs there.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "localstack:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return errors.New("no command")
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "certs", "aux", "help", "-h", "--help": // no Docker of the host: the aux command runs in the aux container
	default:
		if err := hostGuard(ctx, dirOf(rest)); err != nil {
			return err
		}
	}
	switch cmd {
	case "certs":
		fs := flag.NewFlagSet("certs", flag.ContinueOnError)
		dir := dirFlag(fs)
		if err := parse(fs, rest); err != nil {
			return err
		}
		return makeCerts(filepath.Join(*dir, "ca"))
	case "up":
		return cmdUp(ctx, rest)
	case "down":
		return cmdDown(ctx, rest)
	case "repo":
		return cmdRepo(ctx, rest)
	case "allow":
		return cmdAllow(ctx, rest)
	case "install":
		return cmdInstall(ctx, rest)
	case "person":
		return cmdPerson(ctx, rest)
	case "api":
		return cmdAPI(ctx, rest)
	case "connect":
		return cmdConnect(ctx, rest)
	case "token":
		return cmdToken(ctx, rest)
	case "phone":
		return cmdPhone(ctx, rest)
	case "vm":
		return cmdVM(ctx, rest)
	case "aux":
		return cmdAux(ctx, rest)
	case "help", "-h", "--help":
		fmt.Println(usage)
		return nil
	}
	fmt.Fprintln(os.Stderr, usage)
	return fmt.Errorf("unknown command %q", cmd)
}

// Fixed names of the test stack. The hub's own (fh-hub, fh-mongo, fh-deployer, fh-edge, fh-core, fh-deploy) are the
// stack's as compose.yml has them; everything this tool adds is fhi3-*.
const (
	hubHost   = "hub.example.test"
	gitHost   = "git.example.test"
	relayHost = "relay.example.test"
	frontPort = 18443 // the public URL's port, on the Mac's loopback and inside the Docker networks
	hubPort   = 18480 // proxy mode's loopback port of the hub (plain HTTP), FH_PORT
	relayPort = 8090
	hubEdgeIP = "10.230.0.10" // the hub's fixed address on fh-edge, which the front door dials
	auxEdgeIP = "10.230.0.11"
	auxName   = "fhi3-aux"
	appBundle = "com.example.familyhub"
	runVolume = "fhi3-run"
	// builderName and builderNet are the deployer's module builder (internal/deployer/build: DefaultBuilder,
	// DefaultNetwork); its cache volume is builderName-state.
	builderName = "fh-modules"
	builderNet  = "fh-build"
)

func publicURL() string { return "https://" + hubHost + ":" + strconv.Itoa(frontPort) }

// state is what the commands share, in <dir>/state.json. It holds no secret.
type state struct {
	dir    string
	Hub    string                `json:"hub"`
	People map[string]personInfo `json:"people"`
}

type personInfo struct {
	ID      string `json:"id"`
	Account string `json:"account"`
	Owner   bool   `json:"owner"`
}

// dirOf is the -dir flag's value among a command's arguments, before the command parses them; defaultDir without one.
func dirOf(args []string) string {
	for i, a := range args {
		name, value, eq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || name != "dir" {
			continue
		}
		if eq {
			return value
		}
		if i+1 < len(args) {
			return args[i+1]
		}
	}
	return defaultDir()
}

// hostGuard refuses to run against a Docker host that is not a test VM, unless FHI3_FORCE=1: down removes host-level
// names a real stack shares (the module builder, its network and cache, the family-hub/*:local images), and vm runs
// privileged containers in the host's network; on Linux the Docker host is the machine itself. Then preflight.
func hostGuard(ctx context.Context, dir string) error {
	desktop, osName, err := dockerDesktop(ctx)
	if err != nil {
		return err
	}
	if !desktop && os.Getenv("FHI3_FORCE") != "1" {
		return fmt.Errorf("the Docker host is not Docker Desktop's VM (%s): this tool changes the Docker host itself; "+
			"set FHI3_FORCE=1 on a machine made for tests; nothing done", osName)
	}
	return preflight(ctx, filepath.Join(dir, "stack"))
}

// dockerDesktop tells whether the Docker host is Docker Desktop's VM, whose file sharing ignores owners and modes of
// the files it mounts, or a Linux machine whose containers see them as they are; and the host's name for its system.
func dockerDesktop(ctx context.Context) (bool, string, error) {
	osName, err := docker(ctx, "info", "--format", "{{.OperatingSystem}}")
	if err != nil {
		return false, "", err
	}
	osName = strings.TrimSpace(osName)
	return strings.Contains(osName, "Docker Desktop"), osName, nil
}

func defaultDir() string {
	if d := os.Getenv("FHI3_DIR"); d != "" {
		return d
	}
	return "/tmp/fhi3"
}

func loadState(dir string) (*state, error) {
	s := &state{dir: dir, People: map[string]personInfo{}}
	b, err := os.ReadFile(filepath.Join(dir, "state.json")) //nolint:gosec // G304: the tool's own state directory
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, fmt.Errorf("state.json: %w", err)
	}
	if s.People == nil {
		s.People = map[string]personInfo{}
	}
	return s, nil
}

func (s *state) save() error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(s.dir, "state.json"), b)
}

func (s *state) path(parts ...string) string {
	return filepath.Join(append([]string{s.dir}, parts...)...)
}

// writeFile writes a file only its owner reads, through a temporary file and a rename.
func writeFile(path string, b []byte) error {
	return writeFileMode(path, b, 0o600)
}

// writeFileMode writes a file with mode, whatever the umask, through a temporary file and a rename.
func writeFileMode(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { //nolint:gosec // G703: the tool's own state directory
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil { //nolint:gosec // G703: the tool's own state directory
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil { //nolint:gosec // G703: the tool's own state directory
		return err
	}
	return os.Rename(tmp, path) //nolint:gosec // G703: the tool's own state directory
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, b)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path) //nolint:gosec // G304: the tool's own state directory
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// client reaches the hub's front door on the Mac's loopback for every test host name, trusting the test CA only.
func (s *state) client(timeout time.Duration) (*http.Client, error) {
	pem, err := os.ReadFile(s.path("ca", "ca.pem")) //nolint:gosec // G703: the tool's own state directory
	if err != nil {
		return nil, fmt.Errorf("the test CA: %w (run up first)", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("the test CA does not parse")
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, "127.0.0.1:"+strconv.Itoa(frontPort))
		},
		ForceAttemptHTTP2: true,
	}
	return &http.Client{Transport: tr, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}
