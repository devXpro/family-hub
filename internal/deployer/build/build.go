// Package build builds module images with docker buildx under the deployer's restrictions and checks the result.
//
// The build command is fixed; a module chooses only its Dockerfile and its context directory. The command never
// passes --secret, --ssh, --allow (entitlements), --network or extra build contexts, and it pins the Dockerfile
// frontend with the build argument BUILDKIT_SYNTAX, which BuildKit honours before any "# syntax=" in the file.
// Builds run on the deployer's own module builder (builder.go), never on the BuildKit inside dockerd, and base
// images with ONBUILD triggers are refused (baseimage.go). CheckImage then checks the image itself, which is the
// ground truth for the user, the port and the size.
package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/deployapi"
)

const (
	// DefaultFrontend is docker/dockerfile:1 pinned to the digest of its index on 2026-11-20. Update it on purpose.
	DefaultFrontend = "docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183"
	// DefaultTimeout bounds one build.
	DefaultTimeout = 15 * time.Minute
	// MaxImageBytes caps an image.
	MaxImageBytes = 4 << 30
	// LabelModule is the image label with the module id; the runtime sets it on containers too.
	LabelModule = "family-hub.module"
	// LabelCommit is the image label with the commit; the runtime sets it on containers too.
	LabelCommit = "family-hub.commit"
)

// ErrRefused means the deployer will not build the request at all.
var ErrRefused = errors.New("build refused")

var (
	reModule = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	reCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)
	reStage  = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
	reUser   = regexp.MustCompile(`^([0-9]+)(:[0-9]+)?$`)
)

// Tag is the image tag of a module at a commit: fh-mod-<id>:<commit12>.
func Tag(module, commit string) string {
	if len(commit) > 12 {
		commit = commit[:12]
	}
	return "fh-mod-" + module + ":" + commit
}

// Config of the builder.
type Config struct {
	Docker   string        // the docker CLI; "docker" when empty
	Frontend string        // the pinned Dockerfile frontend; DefaultFrontend when empty
	Timeout  time.Duration // of one build; DefaultTimeout when zero

	// The module builder (builder.go).
	Builder string       // its container's name and buildx's; DefaultBuilder when empty
	Network string       // the network it runs on; DefaultNetwork when empty
	Pool    netip.Prefix // the module pool, which the firewall filters: the network must lie in it
	Image   string       // the BuildKit image, pinned; DefaultBuildKitImage when empty
	Memory  int64        // bytes; DefaultMemory when zero
	CPUs    float64      // DefaultCPUs when zero
	Pids    int64        // DefaultPids when zero
}

// Docker is the part of the Docker API the builder uses; *client.Client has it.
type Docker interface {
	ImageInspect(ctx context.Context, image string, opts ...client.ImageInspectOption) (client.ImageInspectResult, error)
	ImageList(ctx context.Context, opts client.ImageListOptions) (client.ImageListResult, error)
	ImageRemove(ctx context.Context, image string, opts client.ImageRemoveOptions) (client.ImageRemoveResult, error)
	ImagePull(ctx context.Context, ref string, options client.ImagePullOptions) (client.ImagePullResponse, error)
	ImageTag(ctx context.Context, options client.ImageTagOptions) (client.ImageTagResult, error)

	ContainerCreate(ctx context.Context, options client.ContainerCreateOptions) (client.ContainerCreateResult, error)
	ContainerInspect(ctx context.Context, container string, options client.ContainerInspectOptions) (client.ContainerInspectResult, error)
	ContainerStart(ctx context.Context, container string, options client.ContainerStartOptions) (client.ContainerStartResult, error)
	ContainerRemove(ctx context.Context, container string, options client.ContainerRemoveOptions) (client.ContainerRemoveResult, error)

	NetworkCreate(ctx context.Context, name string, options client.NetworkCreateOptions) (client.NetworkCreateResult, error)
	NetworkInspect(ctx context.Context, network string, options client.NetworkInspectOptions) (client.NetworkInspectResult, error)
	NetworkList(ctx context.Context, options client.NetworkListOptions) (client.NetworkListResult, error)
}

var _ Docker = (*client.Client)(nil)

// Request is one build.
type Request struct {
	Module  string // the module id
	Commit  string // the 40-character commit
	Context string // the module's directory in the checkout, absolute; it holds the Dockerfile
	// Stage, e.g. a job id, makes the build go under a tag of its own (Image), so the module's tag, which starts
	// and rollbacks trust, moves only when Promote is called after the image checks and the sandbox. Empty builds
	// under Tag(Module, Commit) itself.
	Stage string
}

// Image is the tag the build of r goes under: Tag(Module, Commit), followed by "-" and the stage when r has one.
func (r Request) Image() string {
	if r.Stage == "" {
		return Tag(r.Module, r.Commit)
	}
	return Tag(r.Module, r.Commit) + "-" + r.Stage
}

// Builder builds and checks images.
type Builder struct {
	docker   string
	frontend string
	timeout  time.Duration
	api      Docker
	exec     func(ctx context.Context, name string, args, env []string, out io.Writer) error
	bases    baseChecker

	name, network, image   string
	pool                   netip.Prefix
	memory, nanoCPUs, pids int64
	slot                   chan struct{} // one build at a time
}

// New returns a Builder.
func New(cfg Config, docker Docker) *Builder {
	b := &Builder{
		docker: cfg.Docker, frontend: cfg.Frontend, timeout: cfg.Timeout, api: docker, exec: run,
		bases: newRegistry(publicAddr, nil),
		name:  cfg.Builder, network: cfg.Network, image: cfg.Image, pool: cfg.Pool,
		memory: cfg.Memory, nanoCPUs: int64(cfg.CPUs * 1e9), pids: cfg.Pids,
		slot: make(chan struct{}, 1),
	}
	if b.docker == "" {
		b.docker = "docker"
	}
	if b.frontend == "" {
		b.frontend = DefaultFrontend
	}
	if b.timeout <= 0 {
		b.timeout = DefaultTimeout
	}
	if b.name == "" {
		b.name = DefaultBuilder
	}
	if b.network == "" {
		b.network = DefaultNetwork
	}
	if b.image == "" {
		b.image = DefaultBuildKitImage
	}
	if b.memory <= 0 {
		b.memory = DefaultMemory
	}
	if b.nanoCPUs <= 0 {
		b.nanoCPUs = DefaultCPUs * 1e9
	}
	if b.pids <= 0 {
		b.pids = DefaultPids
	}
	return b
}

// NewDocker connects to the Docker daemon named by DOCKER_HOST (by default /var/run/docker.sock). It is the
// deployer's one Docker client; the runtime uses it too.
func NewDocker(lc fx.Lifecycle) (*client.Client, error) {
	c, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("docker: %w", err)
	}
	lc.Append(fx.StopHook(c.Close))
	return c, nil
}

// Module provides the Docker client and *Builder.
var Module = fx.Module("build",
	fx.Provide(NewDocker),
	fx.Provide(func(c *client.Client) Docker { return c }),
	fx.Provide(New),
)

// Args returns the docker CLI arguments of req: everything is fixed but the module's paths, id and commit, and
// whether the build may use the layer cache at all.
func (b *Builder) Args(req Request, noCache bool) []string {
	args := []string{
		"buildx", "build",
		"--builder", b.name,
		"--progress=plain",
		"--file", filepath.Join(req.Context, "Dockerfile"),
		"--tag", req.Image(),
		"--label", LabelModule + "=" + req.Module,
		"--label", LabelCommit + "=" + req.Commit,
		"--build-arg", "BUILDKIT_SYNTAX=" + b.frontend,
		"--build-arg", "BUILDKIT_CACHE_MOUNT_NS=" + cacheNamespace(req.Module, req.Commit),
		"--provenance=false",
		"--sbom=false",
		"--load",
	}
	if noCache {
		args = append(args, "--no-cache")
	}
	return append(args, req.Context)
}

// cacheNamespace prefixes the ids of a build's cache mounts (BuildKit's BUILDKIT_CACHE_MOUNT_NS, which a Dockerfile
// cannot change): a build never opens another module's or commit's cache mount, even should a prune have missed one.
// It does not reach the layer cache: a step's cache key holds neither its cache mount's content nor its id (measured
// with BuildKit v0.35.1), which is why a build with a cache mount runs without the layer cache (Build).
func cacheNamespace(module, commit string) string { return "fh-mod-" + module + "/" + commit }

// Build builds req and returns the image tag, req.Image(). It refuses, without building, a request whose paths are
// not plain files and directories, whose Dockerfile asks for a feature the deployer never grants (CheckDockerfile)
// or whose base images carry ONBUILD triggers. The build runs on the module builder, alone, between two prunes of
// its cache mounts. Its output goes to log.
//
// A Dockerfile with a cache mount is built without the layer cache (--no-cache). The cache key of a step leaves out
// its cache mount, so another module's build, or another commit's, could have run this module's exact step over a
// mount it had filled, and the cached result would be that one.
func (b *Builder) Build(ctx context.Context, req Request, log io.Writer) (string, error) {
	if err := req.validate(); err != nil {
		return "", fmt.Errorf("%w: %w", ErrRefused, err)
	}
	data, err := readCapped(filepath.Join(req.Context, "Dockerfile"), maxDockerfileBytes)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrRefused, err)
	}
	problems := CheckDockerfile(data)
	if err := refusal(problems); err != nil {
		return "", err
	}
	noCache := slices.ContainsFunc(problems, func(p deployapi.Problem) bool { return p.Code == "build.cache" })

	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	ps, err := b.checkBaseImages(ctx, data)
	if err != nil {
		return "", b.failed(ctx, err)
	}
	if err := refusal(ps); err != nil {
		return "", err
	}
	if err := b.acquire(ctx); err != nil {
		return "", b.failed(ctx, err)
	}
	defer b.release()
	if err := b.ensure(ctx, log); err != nil {
		return "", b.failed(ctx, fmt.Errorf("the module builder: %w", err))
	}
	if err := b.pruneCacheMounts(ctx); err != nil {
		return "", b.failed(ctx, err)
	}
	err = b.exec(ctx, b.docker, b.Args(req, noCache), buildEnv(), log)
	pctx, pcancel := context.WithTimeout(context.WithoutCancel(ctx), pruneGrace)
	defer pcancel()
	if perr := b.pruneCacheMounts(pctx); perr != nil {
		_, _ = fmt.Fprintf(log, "warning: %v; the next build prunes them first\n", perr)
	}
	if err != nil {
		return "", b.failed(ctx, err)
	}
	return req.Image(), nil
}

// refusal is ErrRefused with the fatal problems' messages; nil when there are none.
func refusal(ps []deployapi.Problem) error {
	var refused []string
	for _, p := range ps {
		if p.Fatal {
			refused = append(refused, p.Message)
		}
	}
	if len(refused) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrRefused, strings.Join(refused, "; "))
}

// failed words a build error, saying so when the build ran out of time.
func (b *Builder) failed(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("build: timed out after %s", b.timeout)
	}
	return fmt.Errorf("build: %w", err)
}

func (r Request) validate() error {
	if !reModule.MatchString(r.Module) {
		return fmt.Errorf("bad module id %q", r.Module)
	}
	if !reCommit.MatchString(r.Commit) {
		return fmt.Errorf("bad commit %q", r.Commit)
	}
	if r.Stage != "" && !reStage.MatchString(r.Stage) {
		return fmt.Errorf("bad stage %q", r.Stage)
	}
	if !filepath.IsAbs(r.Context) || filepath.Clean(r.Context) != r.Context {
		return fmt.Errorf("the context %q is not a clean absolute path", r.Context)
	}
	if fi, err := os.Lstat(r.Context); err != nil || !fi.IsDir() {
		return errors.New("the module path is not a directory")
	}
	if fi, err := os.Lstat(filepath.Join(r.Context, "Dockerfile")); err != nil || !fi.Mode().IsRegular() {
		return errors.New("the Dockerfile is missing or not a regular file")
	}
	for _, name := range []string{".dockerignore", "Dockerfile.dockerignore"} {
		fi, err := os.Lstat(filepath.Join(r.Context, name))
		if err == nil && !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", name)
		}
	}
	return nil
}

func readCapped(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a path inside the deployer's own checkout
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d KiB", filepath.Base(path), limit>>10)
	}
	return data, nil
}

// buildEnv passes the Docker CLI only what it needs to find the daemon and its own config. BUILDX_CONFIG, buildx's
// own records, is passed when set; otherwise they live under DOCKER_CONFIG, a tmpfs in the stack.
//
// The build context is a checkout of the module's repo without its .git, so every file in it is the repo's. buildx
// would run git there to collect the commit for provenance and labels: BUILDX_GIT_INFO and BUILDX_GIT_LABELS turn
// that off (provenance is off anyway, and nothing reads those labels), and safe.bareRepository=explicit, in the
// environment's protected scope, keeps any git the CLI still starts from taking that directory for a repository and
// reading a configuration from it.
func buildEnv() []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"BUILDX_NO_DEFAULT_ATTESTATIONS=1",
		"BUILDX_GIT_INFO=0",
		"BUILDX_GIT_LABELS=0",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=safe.bareRepository",
		"GIT_CONFIG_VALUE_0=explicit",
	}
	for _, k := range []string{"HOME", "TMPDIR", "DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_CONTEXT", "DOCKER_CERT_PATH",
		"DOCKER_TLS_VERIFY", "BUILDX_CONFIG"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func run(ctx context.Context, name string, args, env []string, out io.Writer) error {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: the configured docker CLI with arguments built by Args
	cmd.Env = env
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.WaitDelay = 10 * time.Second
	return cmd.Run()
}

// CheckImage checks the built image of req: a numeric non-zero user, at most 4 GB, http.port
// exposed. It also refuses labels that would make the container pass for a part of the stack, and VOLUMEs other
// than /data and /tmp, which would be writable places outside the read-only root and the stack folder.
func (b *Builder) CheckImage(ctx context.Context, req Request, port int) ([]deployapi.Problem, error) {
	res, err := b.api.ImageInspect(ctx, req.Image())
	if err != nil {
		return nil, fmt.Errorf("inspect %s: %w", req.Image(), err)
	}
	return imageProblems(res.InspectResponse, req, port), nil
}

// Promote gives the image built under req's stage tag the module's tag, Tag(Module, Commit). The runner calls it
// only once that image has passed its checks and the sandbox, so a build that fails them never takes the tag a
// start or a rollback uses. Without a stage there is nothing to move.
func (b *Builder) Promote(ctx context.Context, req Request) error {
	if req.Stage == "" {
		return nil
	}
	target := Tag(req.Module, req.Commit)
	if _, err := b.api.ImageTag(ctx, client.ImageTagOptions{Source: req.Image(), Target: target}); err != nil {
		return fmt.Errorf("tag %s as %s: %w", req.Image(), target, err)
	}
	return nil
}

// Discard removes req's stage tag, and the image with it unless another tag or a container holds it: after a
// promotion, or after a build that failed its checks or the sandbox. A missing tag is fine; without a stage it does
// nothing.
func (b *Builder) Discard(ctx context.Context, req Request) error {
	if req.Stage == "" {
		return nil
	}
	_, err := b.api.ImageRemove(ctx, req.Image(), client.ImageRemoveOptions{PruneChildren: true})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("remove %s: %w", req.Image(), err)
	}
	return nil
}

func imageProblems(img image.InspectResponse, req Request, port int) []deployapi.Problem {
	var ps []deployapi.Problem
	add := func(code, format string, args ...any) {
		ps = append(ps, deployapi.Problem{Code: code, Message: fmt.Sprintf(format, args...), Fatal: true})
	}
	cfg := img.Config
	if cfg == nil {
		add("image.config", "the image has no config")
		return ps
	}
	if !numericNonRoot(cfg.User) {
		add("image.user", "the image's user must be a numeric non-zero uid, got %q", cfg.User)
	}
	if img.Size > MaxImageBytes {
		add("image.size", "the image takes %d MB, at most %d MB", img.Size>>20, int64(MaxImageBytes)>>20)
	}
	_, tcp := cfg.ExposedPorts[strconv.Itoa(port)+"/tcp"]
	_, bare := cfg.ExposedPorts[strconv.Itoa(port)]
	if !tcp && !bare {
		add("image.port", "the image does not expose http.port %d/tcp", port)
	}
	if cfg.Labels[LabelModule] != req.Module || cfg.Labels[LabelCommit] != req.Commit {
		add("image.label", "the image's %s and %s labels are not the deployer's", LabelModule, LabelCommit)
	}
	for k := range cfg.Labels {
		if k == LabelModule || k == LabelCommit {
			continue
		}
		if strings.HasPrefix(k, "family-hub.") || strings.HasPrefix(k, "com.docker.compose.") ||
			strings.HasPrefix(k, "com.docker.stack.") {
			add("image.label", "the image may not carry the label %q", k)
		}
	}
	for v := range cfg.Volumes {
		if v != "/data" && v != "/tmp" {
			add("image.volume", "the image declares VOLUME %s; only /data and /tmp are allowed", v)
		}
	}
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].Code != ps[j].Code {
			return ps[i].Code < ps[j].Code
		}
		return ps[i].Message < ps[j].Message
	})
	return ps
}

func numericNonRoot(user string) bool {
	m := reUser.FindStringSubmatch(user)
	if m == nil {
		return false
	}
	uid, err := strconv.ParseUint(m[1], 10, 32)
	return err == nil && uid != 0
}

// Exists reports whether the image of module at commit is in the local image store. The tag holds only 12 hex
// digits of the commit, so an image under it counts only when the labels the build set name the module and the
// whole commit; another one is built over.
func (b *Builder) Exists(ctx context.Context, module, commit string) (bool, error) {
	res, err := b.api.ImageInspect(ctx, Tag(module, commit))
	switch {
	case err == nil:
		cfg := res.Config
		return cfg != nil && cfg.Labels[LabelModule] == module && cfg.Labels[LabelCommit] == commit, nil
	case cerrdefs.IsNotFound(err):
		return false, nil
	default:
		return false, fmt.Errorf("inspect %s: %w", Tag(module, commit), err)
	}
}

// Prune removes the module's images except the tags in keep. Images still used by a container stay.
func (b *Builder) Prune(ctx context.Context, module string, keep ...string) error {
	res, err := b.api.ImageList(ctx, client.ImageListOptions{
		Filters: make(client.Filters).Add("label", LabelModule+"="+module).Add("reference", "fh-mod-"+module),
	})
	if err != nil {
		return fmt.Errorf("list images: %w", err)
	}
	var errs []error
	for _, img := range res.Items {
		for _, tag := range img.RepoTags {
			if !strings.HasPrefix(tag, "fh-mod-"+module+":") || slices.Contains(keep, tag) {
				continue
			}
			if _, err := b.api.ImageRemove(ctx, tag, client.ImageRemoveOptions{PruneChildren: true}); err != nil &&
				!cerrdefs.IsNotFound(err) && !cerrdefs.IsConflict(err) {
				errs = append(errs, fmt.Errorf("remove %s: %w", tag, err))
			}
		}
	}
	return errors.Join(errs...)
}
