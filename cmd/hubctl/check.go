package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/devXpro/family-hub/pkg/conformance"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	checkIssuer   = "https://hubctl.invalid" // the $HUB_ISSUER of the module under test
	healthTimeout = 60 * time.Second         // as the deployer's swap
	maxImageBytes = 4 << 30
	label         = "family-hub.hubctl=1"
)

// docker runs the docker CLI and returns its combined output.
type docker func(ctx context.Context, args ...string) (string, error)

func execDocker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // G204: fixed binary, arguments built by hubctl, no shell
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("docker %s: %w\n%s", args[0], err, tail(out.String(), 30))
	}
	return out.String(), nil
}

type checker struct {
	out    io.Writer
	docker docker
	keep   bool
}

func (c *checker) printf(format string, args ...any) { _, _ = fmt.Fprintf(c.out, format, args...) }

// check runs every step. It returns false when the module breaks the contract and an error when the check
// itself cannot run.
func (c *checker) check(ctx context.Context, dir string) (bool, error) {
	c.printf("== static checks of %s\n", dir)
	m, ok, err := c.static(dir)
	if err != nil || !ok {
		return false, err
	}
	if _, err := c.docker(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
		return false, fmt.Errorf("docker is not usable: %w", err)
	}

	image := "fh-hubctl-" + m.ID + ":check"
	c.printf("== docker build -t %s %s\n", image, dir)
	if out, err := c.docker(ctx, "build", "--progress=plain", "-t", image, dir); err != nil {
		c.printf("FAIL build\n%s\n", tail(out, 40))
		return false, nil
	}
	c.printf("PASS build\n")
	if !c.image(ctx, image, m) {
		return false, nil
	}

	c.printf("== run with the runtime profile\n")
	sb, err := c.start(ctx, image, m)
	if sb != nil {
		defer c.cleanup(sb)
	}
	if err != nil {
		return false, err
	}
	if sb.failed != "" {
		c.printf("FAIL run: %s\n", sb.failed)
		c.logs(ctx, sb)
		return false, nil
	}
	hctx, cancel := context.WithTimeout(ctx, healthTimeout)
	err = conformance.WaitHealthy(hctx, nil, sb.baseURL, m)
	cancel()
	if err != nil {
		c.printf("FAIL health within %s: %v\n", healthTimeout, err)
		c.logs(ctx, sb)
		return false, nil
	}
	c.printf("PASS healthy at %s\n", sb.baseURL)

	c.printf("== conformance\n")
	report := conformance.Run(ctx, conformance.Config{BaseURL: sb.baseURL, Manifest: m, Signer: sb.signer, Issuer: checkIssuer})
	c.printf("%s", report.String())
	if !report.OK() {
		c.logs(ctx, sb)
	}
	return report.OK(), nil
}

// static parses and validates the manifest and the Dockerfile.
func (c *checker) static(dir string) (contract.Manifest, bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, contract.ManifestFile)) //nolint:gosec // G304: the author's own module directory
	if err != nil {
		return contract.Manifest{}, false, err
	}
	m, err := contract.Parse(data)
	if err != nil {
		c.printf("FAIL %s: %v\n", contract.ManifestFile, err)
		return m, false, nil
	}
	df, err := os.ReadFile(filepath.Join(dir, contract.DockerfileName)) //nolint:gosec // G304: as above
	if err != nil {
		return m, false, err
	}
	problems := append(contract.Validate(m), contract.ValidateDockerfile(df, m)...)
	for _, p := range problems {
		c.printf("FAIL %s\n", p)
	}
	iconOK := c.icon(dir)
	if len(problems) > 0 || !iconOK {
		return m, false, nil
	}
	c.printf("PASS %s and %s\n", contract.ManifestFile, contract.DockerfileName)
	c.bundleNames(m)
	if len(m.Processes) > 0 {
		c.printf("NOTE processes are not started by hubctl; only the main process is checked\n")
	}
	return m, true, nil
}

// bundleNames prints the names m's tools have in the hub's bundle (one connector for several modules, /mcp/all),
// marking those that get the service word in front.
func (c *checker) bundleNames(m contract.Manifest) {
	names := make([]string, 0, len(m.Tools))
	for _, t := range m.Tools {
		if n := m.BundleName(t.Name); n != t.Name {
			names = append(names, t.Name+" -> "+n)
		} else {
			names = append(names, n)
		}
	}
	c.printf("NOTE in the hub's bundle (service word %q): %s\n", m.ServiceWord(), strings.Join(names, ", "))
}

// icon checks the optional icon.png next to the manifest as the deployer does (a regular file, contract.ValidateIcon).
// The deployer only warns and drops a bad icon; here it fails, so that a module's CI catches it.
func (c *checker) icon(dir string) bool {
	path := filepath.Join(dir, contract.IconFile)
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		c.printf("NOTE no %s: the hub shows its own tile for the module\n", contract.IconFile)
		return true
	case err != nil:
		c.printf("FAIL %s: %v\n", contract.IconFile, err)
		return false
	case !fi.Mode().IsRegular():
		c.printf("FAIL %s: not a regular file\n", contract.IconFile)
		return false
	case fi.Size() > contract.MaxIconBytes:
		c.printf("FAIL %s: larger than %d KiB\n", contract.IconFile, contract.MaxIconBytes>>10)
		return false
	}
	data, err := os.ReadFile(path) //nolint:gosec // G304: the author's own module directory
	if err == nil {
		err = contract.ValidateIcon(data)
	}
	if err != nil {
		c.printf("FAIL %s: %v\n", contract.IconFile, err)
		return false
	}
	c.printf("PASS %s\n", contract.IconFile)
	return true
}

// imageInfo is the part of `docker image inspect` the checks read.
type imageInfo struct {
	Size   int64 `json:"Size"`
	Config struct {
		User         string              `json:"User"`
		ExposedPorts map[string]struct{} `json:"ExposedPorts"`
	} `json:"Config"`
}

// image runs the deployer's image checks: a numeric non-zero user, at most 4 GB, http.port exposed.
func (c *checker) image(ctx context.Context, image string, m contract.Manifest) bool {
	out, err := c.docker(ctx, "image", "inspect", "--format", "{{json .}}", image)
	if err != nil {
		c.printf("FAIL image inspect: %v\n", err)
		return false
	}
	var info imageInfo
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &info); err != nil {
		c.printf("FAIL image inspect: %v\n", err)
		return false
	}
	var problems []string
	uid, _, _ := strings.Cut(info.Config.User, ":")
	if n, err := strconv.ParseUint(uid, 10, 32); err != nil || n == 0 {
		problems = append(problems, fmt.Sprintf("the image user %q is not a numeric non-zero uid", info.Config.User))
	}
	if info.Size > maxImageBytes {
		problems = append(problems, fmt.Sprintf("the image has %d bytes, more than 4 GB", info.Size))
	}
	if _, ok := info.Config.ExposedPorts[fmt.Sprintf("%d/tcp", m.HTTP.Port)]; !ok {
		problems = append(problems, fmt.Sprintf("the image does not expose %d/tcp", m.HTTP.Port))
	}
	for _, p := range problems {
		c.printf("FAIL image: %s\n", p)
	}
	if len(problems) == 0 {
		c.printf("PASS image: user %s, %d MB\n", info.Config.User, info.Size>>20)
	}
	return len(problems) == 0
}

// sandbox is what one check run created.
type sandbox struct {
	dir        string // temporary files: hub/identity.jwks, secrets/, data/
	network    string
	containers []string // the module last
	signer     *contract.Signer
	baseURL    string
	failed     string // why the module did not start, when it did not
}

// start writes the files the module gets, creates a network, starts the database when declared and the module.
func (c *checker) start(ctx context.Context, image string, m contract.Manifest) (*sandbox, error) {
	dir, err := os.MkdirTemp("", "hubctl-")
	if err != nil {
		return nil, err
	}
	name := "hubctl-" + m.ID + "-" + strings.ToLower(rand.Text()[:8])
	sb := &sandbox{dir: dir}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return sb, err
	}
	sb.signer = contract.NewSigner(key)
	if err := writeFiles(dir, sb.signer, m); err != nil {
		return sb, err
	}

	// A plain bridge network: the deployer's sandbox has no egress, but a published port on this Mac needs one.
	if _, err := c.docker(ctx, "network", "create", "--label", label, name); err != nil {
		return sb, err
	}
	sb.network = name

	if m.Storage.Database != "" {
		db, url, err := c.startDatabase(ctx, name, m.Storage.Database)
		if db != "" {
			sb.containers = append(sb.containers, db)
		}
		if err != nil {
			return sb, err
		}
		if err := os.WriteFile(filepath.Join(dir, "secrets", contract.SecretDBURL), []byte(url), 0o644); err != nil { //nolint:gosec // G306: read by the container's user; a throwaway value
			return sb, err
		}
	}

	if _, err := c.docker(ctx, runArgs(name, image, dir, m)...); err != nil {
		sb.failed = err.Error()
		return sb, nil
	}
	sb.containers = append(sb.containers, name)
	out, err := c.docker(ctx, "port", name, fmt.Sprintf("%d/tcp", m.HTTP.Port))
	if err != nil {
		sb.failed = err.Error()
		return sb, nil
	}
	addr, err := parsePort(out)
	if err != nil {
		return sb, err
	}
	sb.baseURL = "http://" + addr
	return sb, nil
}

// writeFiles lays out the module's mounts: the JWKS, the secrets (the KEK and a placeholder for each manifest
// secret) and an empty data directory. The files are world-readable because the container runs as the image's
// user; they hold nothing but throwaway values.
func writeFiles(dir string, signer *contract.Signer, m contract.Manifest) error {
	for _, d := range []string{"hub", "secrets", "data"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil { //nolint:gosec // G301: see above
			return err
		}
	}
	// The data directory belongs to the image's user under the deployer; here anyone may write it.
	if err := os.Chmod(filepath.Join(dir, "data"), 0o777); err != nil { //nolint:gosec // G302: see above
		return err
	}
	kek := make([]byte, 32)
	if _, err := rand.Read(kek); err != nil {
		return err
	}
	files := map[string][]byte{
		filepath.Join("hub", "identity.jwks"):        signer.JWKS(),
		filepath.Join("secrets", contract.SecretKEK): []byte(base64.StdEncoding.EncodeToString(kek)),
	}
	for _, s := range m.Secrets {
		files[filepath.Join("secrets", s)] = []byte("hubctl-placeholder")
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil { //nolint:gosec // G306: see above
			return err
		}
	}
	return nil
}

// runArgs returns the `docker run` arguments of the module: an approximation of the deployer's runtime profile
// with a port published on 127.0.0.1 for the suite.
func runArgs(name, image, dir string, m contract.Manifest) []string {
	memory, cpus, pids := m.Limits.Memory, m.Limits.CPUs, m.Limits.PIDs
	if memory == "" {
		memory = strconv.Itoa(contract.DefaultMemoryBytes)
	}
	if cpus == 0 {
		cpus = contract.DefaultCPUs
	}
	if pids == 0 {
		pids = contract.DefaultPIDs
	}
	args := []string{
		"run", "-d", "--name", name, "--network", name, "--label", label,
		"--label", "family-hub.module=" + m.ID, "--label", "family-hub.role=main",
		"--read-only", "--tmpfs", "/tmp:rw,noexec,nosuid,size=256m",
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--pids-limit", strconv.Itoa(pids), "--memory", memory, "--cpus", strconv.FormatFloat(cpus, 'f', -1, 64),
		"--log-driver", "json-file", "--log-opt", "max-size=10m", "--log-opt", "max-file=3",
		"--publish", fmt.Sprintf("127.0.0.1::%d", m.HTTP.Port),
		"--volume", filepath.Join(dir, "hub") + ":/run/hub:ro",
		"--volume", filepath.Join(dir, "secrets") + ":/run/secrets:ro",
		"--env", contract.EnvModuleID + "=" + m.ID,
		"--env", contract.EnvIssuer + "=" + checkIssuer,
		"--env", contract.EnvJWKSFile + "=/run/hub/identity.jwks",
		"--env", contract.EnvSecretsDir + "=/run/secrets",
		"--env", contract.EnvKEKFile + "=/run/secrets/" + contract.SecretKEK,
	}
	if m.Storage.Volume {
		args = append(args, "--volume", filepath.Join(dir, "data")+":/data", "--env", contract.EnvDataDir+"=/data")
	}
	if m.Storage.Database != "" {
		args = append(args, "--env", contract.EnvDBURLFile+"=/run/secrets/"+contract.SecretDBURL)
	}
	return append(args, image)
}

// startDatabase starts the managed database on the network under the alias "db" and returns its container and
// its URL.
func (c *checker) startDatabase(ctx context.Context, network, kind string) (string, string, error) {
	name := network + "-db"
	password := rand.Text()
	var args []string
	var url string
	switch kind {
	case contract.DatabaseMongo:
		args = []string{"--env", "MONGO_INITDB_ROOT_USERNAME=hub", "--env", "MONGO_INITDB_ROOT_PASSWORD=" + password, "mongo:8.0"}
		url = "mongodb://hub:" + password + "@db:27017/?authSource=admin"
	case contract.DatabasePostgres:
		args = []string{"--env", "POSTGRES_USER=hub", "--env", "POSTGRES_PASSWORD=" + password, "--env", "POSTGRES_DB=hub",
			"postgres:17-alpine"}
		url = "postgres://hub:" + password + "@db:5432/hub?sslmode=disable"
	default:
		return "", "", fmt.Errorf("unknown database %q", kind)
	}
	base := []string{"run", "-d", "--name", name, "--network", network, "--network-alias", "db", "--label", label,
		"--label", "family-hub.role=db"}
	if _, err := c.docker(ctx, append(base, args...)...); err != nil {
		return "", "", err
	}
	c.printf("PASS database %s started as %s\n", kind, name)
	return name, url, nil
}

// parsePort returns the first address of `docker port` output, e.g. "127.0.0.1:55001".
func parsePort(out string) (string, error) {
	for line := range strings.Lines(out) {
		addr := strings.TrimSpace(line)
		if host, port, err := net.SplitHostPort(addr); err == nil && host != "" && port != "" {
			return addr, nil
		}
	}
	return "", fmt.Errorf("docker port printed no address: %q", out)
}

// logs prints the end of the module's log; a failed check is the author's own module, so it may show.
func (c *checker) logs(ctx context.Context, sb *sandbox) {
	if len(sb.containers) == 0 {
		return
	}
	out, _ := c.docker(ctx, "logs", "--tail", "50", sb.containers[len(sb.containers)-1])
	c.printf("-- the last lines of the module's log\n%s\n", strings.TrimRight(out, "\n"))
}

// cleanup removes what start created, unless --keep was given.
func (c *checker) cleanup(sb *sandbox) {
	if c.keep {
		c.printf("NOTE kept containers %v, network %s and files in %s\n", sb.containers, sb.network, sb.dir)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var errs []error
	if len(sb.containers) > 0 {
		_, err := c.docker(ctx, append([]string{"rm", "-f", "-v"}, sb.containers...)...)
		errs = append(errs, err)
	}
	if sb.network != "" {
		_, err := c.docker(ctx, "network", "rm", sb.network)
		errs = append(errs, err)
	}
	errs = append(errs, os.RemoveAll(sb.dir))
	if err := errors.Join(errs...); err != nil {
		c.printf("NOTE cleanup: %v\n", err)
	}
}

// tail returns the last n lines of s.
func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
