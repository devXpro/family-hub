//go:build integration

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// docker runs the docker CLI and returns its combined output.
func docker(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput() //nolint:gosec // G204: test tooling
	if err != nil {
		return string(out), fmt.Errorf("docker %s: %w: %s", strings.Join(args[:min(len(args), 3)], " "), err,
			strings.TrimSpace(tail(string(out), 2000)))
	}
	return string(out), nil
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

// compose runs docker compose on the stack, with the test override once it exists.
func (s *state) compose(ctx context.Context, stream bool, args ...string) (string, error) {
	all := []string{"compose", "--project-directory", s.path("stack"), "-f", s.path("stack", "compose.yml")}
	if _, err := os.Stat(s.path("stack", "i3.yml")); err == nil {
		all = append(all, "-f", s.path("stack", "i3.yml"))
	}
	all = append(all, args...)
	cmd := exec.CommandContext(ctx, "docker", all...) //nolint:gosec // G204: test tooling
	if stream {
		var buf bytes.Buffer
		cmd.Stdout = io.MultiWriter(os.Stdout, &buf)
		cmd.Stderr = io.MultiWriter(os.Stderr, &buf)
		err := cmd.Run()
		return buf.String(), err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("docker compose %s: %w: %s", strings.Join(args, " "), err, tail(string(out), 2000))
	}
	return string(out), nil
}

// adminCmd runs `hub admin <args>` inside the hub's container.
func (s *state) adminCmd(ctx context.Context, args ...string) (string, error) {
	return s.compose(ctx, false, append([]string{"exec", "-T", "hub", "hub", "admin"}, args...)...)
}

func dirFlag(fs *flag.FlagSet) *string {
	return fs.String("dir", defaultDir(), "the state directory")
}

func parse(fs *flag.FlagSet, args []string) error {
	fs.SetOutput(os.Stderr)
	return fs.Parse(args)
}

// overrideYAML is the test override of the stack (stack/i3.yml): the admin socket on the hub's tmpfs and the
// deployer's socket on a volume (Docker Desktop cannot chmod a unix socket on a host bind mount), the hub's fixed
// address on fh-edge for the front door, the test relay and bundle, the hub (the relay) and the deployer (the git
// server) trusting the test CA, and the aux container (front door, git server, relay).
const overrideYAML = `# localstack's test override (e2e only): see e2e/localstack.
services:
  hub:
    environment:
      FH_ADMIN_SOCKET: /tmp/admin.sock
      FH_PUSH_RELAY: https://%[1]s:%[2]d
      FH_APP_BUNDLES: ios:%[3]s
      SSL_CERT_FILE: /etc/fhi3/ca-bundle.crt # the system's roots and the test CA (the relay's certificate)
    volumes:
      - %[4]s:/run/family-hub
      - %[6]s:/etc/fhi3/ca-bundle.crt:ro
    networks:
      fh-edge:
        ipv4_address: %[5]s
      fh-core: {}
  deployer:
    volumes:
      - %[4]s:/run/family-hub
      - %[6]s:/etc/ssl/certs/ca-certificates.crt:ro
  aux:
    image: %[15]s # alpine with git and git-http-backend (vm tool)
    container_name: %[7]s
    restart: "no"
    read_only: true
    tmpfs:
      - /tmp:rw,nosuid,size=64m
    cap_drop: [ALL]
    cap_add: [NET_BIND_SERVICE, DAC_OVERRIDE] # the state directory's files are the Mac user's, 0600
    security_opt: ["no-new-privileges:true"]
    entrypoint: ["/aux/localstack", "aux"]
    environment:
      HOME: /tmp
    volumes:
      - %[8]s:/aux:ro
      - %[9]s:/ca:ro
      - %[10]s:/git:ro
      - %[11]s:/relay
    networks:
      fh-edge:
        ipv4_address: %[12]s
        aliases: [%[1]s]
      fh-deploy:
        aliases: [%[13]s]
    ports:
      - "127.0.0.1:%[14]d:%[14]d"
volumes:
  %[4]s:
    name: %[4]s
`

func cmdUp(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("up", flag.ContinueOnError)
	dir := dirFlag(fs)
	src := fs.String("src", "", "the hub checkout to install (its working tree, as deploy/install.sh --src)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *src == "" {
		return errors.New("up needs -src <hub checkout>")
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if err := makeCerts(s.path("ca")); err != nil {
		return err
	}
	for _, d := range []string{"git", "relay", "aux"} {
		if err := os.MkdirAll(s.path(d), 0o700); err != nil {
			return err
		}
	}
	if _, err := os.Stat(s.path("stack", "compose.yml")); errors.Is(err, os.ErrNotExist) {
		desktop, _, err := dockerDesktop(ctx)
		if err != nil {
			return err
		}
		fmt.Println("install.sh into", s.path("stack"))
		cmd := exec.CommandContext(ctx, filepath.Join(*src, "deploy", "install.sh"), //nolint:gosec // G204: test tooling
			installArgs(s.path("stack"), *src, desktop)...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("install.sh: %w", err)
		}
	}
	if err := buildTool(ctx); err != nil { // the aux container runs in it
		return err
	}
	if err := buildSelf(ctx, s, *src); err != nil {
		return err
	}
	fmt.Println("building the hub's and the deployer's images")
	_ = os.Remove(s.path("stack", "i3.yml")) // the build is the stack's own, without the override
	if _, err := s.compose(ctx, true, "build", "hub", "deployer"); err != nil {
		return fmt.Errorf("build: %w", err)
	}
	bundle, err := docker(ctx, "run", "--rm", "--network", "none", "--entrypoint", "cat", "family-hub/deployer:local",
		"/etc/ssl/certs/ca-certificates.crt")
	if err != nil {
		return err
	}
	ca, err := os.ReadFile(s.path("ca", "ca.pem"))
	if err != nil {
		return err
	}
	// A file bind mount keeps the inode it was made with (writeFile renames a new file in): the bundle is written
	// only when it changes, and then the containers that mount it are made again. It holds public certificates only
	// and is 0644, before the hub starts: on a Linux Docker host the hub reads it (SSL_CERT_FILE) as its own user, not
	// as the state directory's owner (Docker Desktop's file sharing ignores the mode).
	want := append([]byte(strings.TrimRight(bundle, "\n")+"\n"), ca...)
	bundleChanged := false
	bundlePath := s.path("ca", "deployer-bundle.crt")
	if have, err := os.ReadFile(bundlePath); err != nil || !bytes.Equal(have, want) { //nolint:gosec // G304: the tool's own state directory
		if err := writeFileMode(bundlePath, want, 0o644); err != nil {
			return err
		}
		bundleChanged = true
	} else if err := os.Chmod(bundlePath, 0o644); err != nil { //nolint:gosec // G302: public certificates; an older run wrote it 0600
		return err
	}
	override := fmt.Sprintf(overrideYAML, relayHost, relayPort, appBundle, runVolume, hubEdgeIP,
		s.path("ca", "deployer-bundle.crt"), auxName, s.path("aux"), s.path("ca"), s.path("git"), s.path("relay"),
		auxEdgeIP, gitHost, frontPort, toolImage)
	if err := writeFile(s.path("stack", "i3.yml"), []byte(override)); err != nil {
		return err
	}
	fmt.Println("starting the stack")
	if _, err := s.compose(ctx, true, "up", "-d", "--wait", "--wait-timeout", "300", "mongo"); err != nil {
		return fmt.Errorf("mongo: %w", err)
	}
	upArgs := []string{"up", "-d"}
	if bundleChanged {
		upArgs = append(upArgs, "--force-recreate")
	}
	if _, err := s.compose(ctx, true, append(upArgs, "hub", "deployer")...); err != nil {
		return fmt.Errorf("up: %w", err)
	}
	// The aux binary is a bind mount: a new one needs a new container.
	if _, err := s.compose(ctx, true, "up", "-d", "--force-recreate", "aux"); err != nil {
		return fmt.Errorf("up: %w", err)
	}
	s.Hub = publicURL()
	if err := s.save(); err != nil {
		return err
	}
	if err := waitHealthy(ctx, s); err != nil {
		return err
	}
	return frontDoorOnModules(ctx, s) // the aux container is a new one
}

// installArgs are install.sh's arguments for the stack: proxy mode on the hub's loopback port, no up, no next steps.
// On Docker Desktop's VM, whose file sharing ignores owners, the folders stay the user's (--no-chown); on a Linux
// Docker host the containers see owners as they are, so install.sh gives each folder to its container's user (the
// hub's, Mongo's) and has to run as root, as on a server.
func installArgs(dir, src string, desktop bool) []string {
	args := []string{"--dir", dir, "--src", src, "--public-url", publicURL(), "--proxy", "--port", fmt.Sprint(hubPort),
		"--no-up"}
	if desktop {
		args = append(args, "--no-chown")
	}
	return append(args, "--no-next")
}

// frontDoorOnModules puts the front door (the aux container) on every module network of the stack under the hub's
// public name, as a real server's public name leads back to the server, so a module that calls the hub's public URL
// (Vault's receiver API) reaches it. The module networks are the deployer's fh-mod-<id>, labelled with the stack and
// the role "module" (internal/deployer/runtime/names.go); a network the front door is on already stays as it is. up
// (a new aux container) and install (a new module) call it.
func frontDoorOnModules(ctx context.Context, s *state) error {
	stack := stackID(s)
	if stack == "" {
		return nil // the deployer has not written its runtime.json yet: no module network either
	}
	nets, err := docker(ctx, "network", "ls", "--format", "{{.Name}}", "--filter", "label=family-hub.stack="+stack,
		"--filter", "label=family-hub.role=module")
	if err != nil {
		return err
	}
	on, err := docker(ctx, "inspect", "-f", `{{range $name, $net := .NetworkSettings.Networks}}{{$name}} {{end}}`,
		auxName)
	if err != nil {
		return err
	}
	for _, n := range missing(strings.Fields(nets), strings.Fields(on)) {
		if _, err := docker(ctx, "network", "connect", "--alias", hubHost, n, auxName); err != nil {
			return err
		}
		fmt.Printf("the front door is %s on %s\n", hubHost, n)
	}
	return nil
}

// missing is what of want is not in have, in want's order.
func missing(want, have []string) []string {
	var out []string
	for _, w := range want {
		if !slices.Contains(have, w) {
			out = append(out, w)
		}
	}
	return out
}

// preflight refuses to run next to another stack on the same Docker (every command, hostGuard): the stack's names are
// fixed. This state directory's own stack (compose's working directory label) may run already: up is safe to run
// again.
func preflight(ctx context.Context, own string) error {
	out, err := docker(ctx, "ps", "-a", "--format", "{{.Names}}")
	if err != nil {
		return err
	}
	names := strings.Fields(out)
	for _, n := range []string{"fh-hub", "fh-deployer", "fh-mongo", auxName} {
		if !slices.Contains(names, n) {
			continue
		}
		dir, err := docker(ctx, "inspect", "-f", `{{index .Config.Labels "com.docker.compose.project.working_dir"}}`, n)
		if err != nil || strings.TrimSpace(dir) != own {
			return fmt.Errorf("a container %s exists already: another hub stack runs on this Docker; nothing done", n)
		}
	}
	return nil
}

// buildSelf builds this tool for the Docker host's Linux: the aux container runs it.
func buildSelf(ctx context.Context, s *state, src string) error {
	arch, err := docker(ctx, "version", "--format", "{{.Server.Arch}}")
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-tags", "integration", "-o", s.path("aux", "localstack"), "./e2e/localstack") //nolint:gosec // G204: test tooling
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+strings.TrimSpace(arch))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build the aux binary: %w: %s", err, out)
	}
	return nil
}

// waitHealthy waits until the hub answers through the front door and its admin status sees the deployer.
func waitHealthy(ctx context.Context, s *state) error {
	hc, err := s.client(10 * time.Second)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(4 * time.Minute)
	var last string
	for time.Now().Before(deadline) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.Hub+"/healthz", nil)
		resp, err := hc.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				status, err := s.adminCmd(ctx, "status")
				last = status
				if err == nil && regexp.MustCompile(`(?m)^\s*deployer\s+ok`).MatchString(status) {
					fmt.Print(status)
					return nil
				}
			} else {
				last = resp.Status
			}
		} else {
			last = err.Error()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("the hub never became healthy behind the front door: %s", last)
}

func cmdDown(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("down", flag.ContinueOnError)
	dir := dirFlag(fs)
	keep := fs.Bool("keep-dir", false, "keep the state directory (people, keys, data)")
	keepImages := fs.Bool("keep-images", false, "keep the stack's and the modules' images")
	if err := parse(fs, args); err != nil {
		return err
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	var errs []error
	stack := stackID(s)
	if _, err := os.Stat(s.path("stack", "compose.yml")); err == nil {
		if _, err := s.compose(ctx, true, "down", "--remove-orphans", "--volumes", "--timeout", "90"); err != nil {
			errs = append(errs, err)
		}
	}
	if stack != "" {
		errs = append(errs, removeLabeled(ctx, "family-hub.stack="+stack)...)
	}
	errs = append(errs, removeLabeled(ctx, vmLabel)...)
	_, _ = docker(ctx, "volume", "rm", "-f", runVolume)
	// The deployer's module builder is the host's, not the stack's (no stack label): its container, network and
	// cache volume carry the default names, and its BuildKit image is pinned by digest.
	builderImage, _ := docker(ctx, "inspect", "-f", "{{.Image}}", builderName)
	_, _ = docker(ctx, "rm", "-f", builderName)
	_, _ = docker(ctx, "network", "rm", builderNet)
	_, _ = docker(ctx, "volume", "rm", "-f", builderName+"-state")
	if err := wipeVM(ctx); err != nil {
		errs = append(errs, err)
	}
	if !*keepImages {
		if id := strings.TrimSpace(builderImage); strings.HasPrefix(id, "sha256:") {
			_, _ = docker(ctx, "image", "rm", id)
		}
		for _, img := range stackImages(ctx) {
			if _, err := docker(ctx, "image", "rm", "-f", img); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if !*keep {
		if err := os.RemoveAll(s.dir); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// stackID is the deployer's stack id, from its runtime.json: the label of everything it made.
func stackID(s *state) string {
	var rt struct {
		Stack string `json:"stack"`
	}
	if readJSON(s.path("stack", "data", "deployer", "runtime.json"), &rt) != nil {
		return ""
	}
	return rt.Stack
}

// removeLabeled removes the containers, then the networks and volumes, that carry the label.
func removeLabeled(ctx context.Context, label string) []error {
	var errs []error
	for _, kind := range [][]string{{"ps", "-aq"}, {"network", "ls", "-q"}, {"volume", "ls", "-q"}} {
		out, err := docker(ctx, append(kind, "--filter", "label="+label)...)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		ids := strings.Fields(out)
		if len(ids) == 0 {
			continue
		}
		var rm []string
		switch kind[0] {
		case "ps":
			rm = append([]string{"rm", "-f", "-v"}, ids...)
		case "network":
			rm = append([]string{"network", "rm"}, ids...)
		default:
			rm = append([]string{"volume", "rm", "-f"}, ids...)
		}
		if _, err := docker(ctx, rm...); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// stackImages are the images this stack built: its own, the modules' (fh-mod-*) and the VM tool's.
func stackImages(ctx context.Context) []string {
	out, err := docker(ctx, "images", "--format", "{{.Repository}}:{{.Tag}}")
	if err != nil {
		return nil
	}
	var imgs []string
	for _, img := range strings.Fields(out) {
		if strings.HasPrefix(img, "fh-mod-") || img == "family-hub/hub:local" || img == "family-hub/deployer:local" ||
			strings.HasPrefix(img, toolImage) {
			imgs = append(imgs, img)
		}
	}
	return imgs
}

func cmdRepo(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("repo", flag.ContinueOnError)
	dir := dirFlag(fs)
	name := fs.String("name", "", "owner/name in the git server")
	from := fs.String("from", "", "the local checkout")
	refs := fs.String("ref", "", "branches to push, comma-separated; branch=<commit-ish> pushes that commit as the branch")
	if err := parse(fs, args); err != nil {
		return err
	}
	if !regexp.MustCompile(`^[a-z0-9-]+/[a-z0-9.-]+$`).MatchString(*name) || *from == "" || *refs == "" {
		return errors.New("repo needs -name owner/name, -from <checkout> and -ref <branch>[,<branch>]")
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	bare := s.path("git", *name+".git")
	if _, err := os.Stat(bare); errors.Is(err, os.ErrNotExist) {
		if out, err := exec.CommandContext(ctx, "git", "init", "--quiet", "--bare", bare).CombinedOutput(); err != nil { //nolint:gosec // G204: test tooling
			return fmt.Errorf("git init: %w: %s", err, out)
		}
	}
	for _, entry := range strings.Split(*refs, ",") {
		ref, src, ok := strings.Cut(entry, "=")
		if !ok {
			src = ref
		}
		out, err := exec.CommandContext(ctx, "git", "-C", *from, "push", "--quiet", "--force", bare, //nolint:gosec // G204: test tooling
			src+":refs/heads/"+ref).CombinedOutput()
		if err != nil {
			return fmt.Errorf("git push %s: %w: %s", ref, err, out)
		}
		head, err := exec.CommandContext(ctx, "git", "--git-dir", bare, "rev-parse", "refs/heads/"+ref).Output() //nolint:gosec // G204: test tooling
		if err != nil {
			return err
		}
		fmt.Printf("%s/%s@%s %s", gitHost, *name, ref, head)
	}
	return nil
}

func cmdAllow(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("allow", flag.ContinueOnError)
	dir := dirFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("allow needs one entry host/owner/name@ref,ref")
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	out, err := s.compose(ctx, false, "exec", "-T", "deployer", "deployer", "allow", "add", fs.Arg(0))
	fmt.Print(out)
	return err
}

func cmdInstall(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	dir := dirFlag(fs)
	timeout := fs.Duration("timeout", 40*time.Minute, "how long to wait for the job")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("install needs one module as <repo>@<ref>")
	}
	s, err := loadState(*dir)
	if err != nil {
		return err
	}
	began := time.Now()
	_, err = s.compose(ctx, true, "exec", "-T", "hub", "hub", "admin", "module", "install", "--timeout",
		timeout.String(), fs.Arg(0))
	fmt.Printf("install took %s\n", time.Since(began).Round(time.Second))
	if err != nil {
		return err
	}
	return frontDoorOnModules(ctx, s)
}
