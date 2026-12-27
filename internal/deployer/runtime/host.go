package runtime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/conformance"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Host is the runtime's hold on Docker: the deployer's own container, the stack's id, the module networks and
// the files the containers mount. Runtime and the sandbox use it.
type Host struct {
	cfg    Config
	docker Docker
	log    *zap.Logger
	store  *store
	http   *http.Client

	mu       sync.Mutex // guards stack, self and located
	stack    string
	self     self
	located  bool
	prepared sync.Mutex // serializes prepare

	netMu     sync.Mutex // guards network creation and the two maps below
	taken     map[netip.Prefix]bool
	transient map[string]netip.Prefix

	joinMu sync.Mutex
	joined map[string]int

	fwMu      sync.Mutex  // one firewall helper at a time: their iptables calls do not share the host's lock
	fwArgs    []string    // the arguments of the last helper that succeeded
	fwWorkers []string    // their --worker part (workers.go)
	bridged   atomic.Bool // the last helper found bridged traffic passing iptables (workers.go)
	// Under fwMu: what the last DNS probe of Docker's default bridge read (bridgedns.go), and when.
	bridgeSubs      []netip.Prefix
	bridgeResolvers []netip.Addr
	bridgeAt        time.Time
	bridgeFailing   bool // the last probe failed: its warning is logged once per streak

	warnNoHub    sync.Once
	warnOwnImage sync.Once // firewall.go, ownImage

	jwksMu  sync.Mutex // one copy of the hub's keys at a time (jwks.go)
	jwksErr string     // the last error of the supervisor's copy, logged once

	workers workerSet // the workers this deployer started (workers.go)

	// needRoot: on Linux the containers see the stack folder's real owners and modes, so only a deployer that is
	// root can give them their files. Docker Desktop on a Mac maps every bind-mounted file to
	// the container's user, so a deployer that is not root may leave ownership alone there (development).
	needRoot bool
}

// NewHost returns a Host; nothing touches Docker before the first call that needs it.
func NewHost(cfg Config, docker Docker, log *zap.Logger) (*Host, error) {
	cfg, err := cfg.withDefaults()
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = zap.NewNop()
	}
	h := &Host{
		cfg: cfg, docker: docker, log: log,
		store:     newStore(filepath.Join(cfg.StackDir, "data", "deployer", StoreFile)),
		taken:     map[netip.Prefix]bool{},
		transient: map[string]netip.Prefix{},
		joined:    map[string]int{},
		needRoot:  goruntime.GOOS == "linux",
	}
	h.http = &http.Client{
		Transport: &http.Transport{
			DialContext:           cfg.Dial,
			DisableKeepAlives:     true,
			ResponseHeaderTimeout: 95 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return h, nil
}

// prepare makes the stack's id and finds the deployer's own container, once. Everything that creates containers
// or networks runs after it.
func (h *Host) prepare(ctx context.Context) error {
	h.prepared.Lock()
	defer h.prepared.Unlock()
	h.mu.Lock()
	done := h.located
	h.mu.Unlock()
	if done {
		return nil
	}
	if h.needRoot && !asRoot() {
		// Without it every file would stay the deployer's, and a module could not read its own secrets.
		return fmt.Errorf("the deployer runs as uid %d: on Linux it must run as root, to give the files it mounts "+
			"to the images' users", os.Geteuid())
	}
	stack, err := h.store.Stack(true)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.stack = stack
	h.mu.Unlock()
	s, err := h.locate(ctx)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.self, h.located = s, true
	h.mu.Unlock()
	h.log.Info("located the deployer's container", zap.String("container", shortID(s.ID)),
		zap.String("stack", s.HostStack), zap.Int("dns", len(s.DNS)))
	return nil
}

// known returns the stack's id without making one: "" means this stack never created anything.
func (h *Host) known() (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stack == "" {
		s, err := h.store.Stack(false)
		if err != nil {
			return "", err
		}
		h.stack = s
	}
	return h.stack, nil
}

func (h *Host) stackID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stack
}

func (h *Host) selfInfo() self {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.self
}

// hostPath is a stack path as Docker's host sees it: the source of a bind mount.
func (h *Host) hostPath(relPath string) string {
	return filepath.Join(h.selfInfo().HostStack, relPath)
}

// imageUser returns the numeric user of an image and its VOLUMEs.
func (h *Host) imageUser(ctx context.Context, image string) (user, map[string]struct{}, error) {
	u, volumes, _, err := h.inspectImage(ctx, image)
	return u, volumes, err
}

// moduleImage is imageUser for m's image, which must be m's at its commit. The tag holds only 12 characters of the
// commit, and anyone with the Docker socket may put it on another image, so the labels the build gave it are
// checked before a container is made from it.
func (h *Host) moduleImage(ctx context.Context, m jobs.Spec) (user, map[string]struct{}, error) {
	u, volumes, labels, err := h.inspectImage(ctx, m.Image)
	if err != nil {
		return user{}, nil, err
	}
	if labels[LabelModule] != m.ID || labels[LabelCommit] != m.Commit {
		return user{}, nil, fmt.Errorf("the image %s is not module %s at commit %s: its %s and %s labels say otherwise",
			m.Image, m.ID, m.Commit, LabelModule, LabelCommit)
	}
	return u, volumes, nil
}

func (h *Host) inspectImage(ctx context.Context, image string) (user, map[string]struct{}, map[string]string, error) {
	res, err := h.docker.ImageInspect(ctx, image)
	if err != nil {
		return user{}, nil, nil, fmt.Errorf("inspect %s: %w", image, err)
	}
	cfg := res.Config
	if cfg == nil {
		return user{}, nil, nil, fmt.Errorf("%s has no config", image)
	}
	u, err := parseUser(cfg.User)
	if err != nil {
		return user{}, nil, nil, fmt.Errorf("%s: %w", image, err)
	}
	return u, cfg.Volumes, cfg.Labels, nil
}

// pull fetches a pinned image unless it is already there.
func (h *Host) pull(ctx context.Context, ref string) error {
	if _, err := h.docker.ImageInspect(ctx, ref); err == nil {
		return nil
	} else if !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("inspect %s: %w", ref, err)
	}
	h.log.Info("pulling a database image", zap.String("image", ref))
	res, err := h.docker.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	defer func() { _ = res.Close() }()
	if err := res.Wait(ctx); err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	return nil
}

// run creates and starts a container.
func (h *Host) run(ctx context.Context, opts client.ContainerCreateOptions) error {
	created, err := h.docker.ContainerCreate(ctx, opts)
	if err != nil {
		return fmt.Errorf("create %s: %w", opts.Name, err)
	}
	if _, err := h.docker.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start %s: %w", opts.Name, err)
	}
	return nil
}

// stopContainer stops a container with StopGrace; a missing or stopped one is fine.
func (h *Host) stopContainer(ctx context.Context, name string) error {
	_, err := h.docker.ContainerStop(ctx, name, client.ContainerStopOptions{Timeout: ptr(int(StopGrace.Seconds()))})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("stop %s: %w", name, err)
	}
	return nil
}

// killContainer stops a container at once with SIGKILL, without the grace in which Docker would unpause a paused
// one; a missing or stopped one is fine.
func (h *Host) killContainer(ctx context.Context, name string) error {
	_, err := h.docker.ContainerStop(ctx, name, client.ContainerStopOptions{Signal: "SIGKILL", Timeout: ptr(0)})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("kill %s: %w", name, err)
	}
	return nil
}

// removeContainer removes a container, running or not; a missing one is fine.
func (h *Host) removeContainer(ctx context.Context, name string) error {
	_, err := h.docker.ContainerRemove(ctx, name, client.ContainerRemoveOptions{Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("remove %s: %w", name, err)
	}
	return nil
}

// retire stops the containers together, each with StopGrace, and then removes them.
func (h *Host) retire(ctx context.Context, ids []string) error {
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() {
			if err := h.stopContainer(ctx, id); err != nil {
				errs[i] = err
				return
			}
			errs[i] = h.removeContainer(ctx, id)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// owned lists this stack's containers that carry every given label (a "" value only needs the key).
func (h *Host) owned(ctx context.Context, labels map[string]string) ([]container.Summary, error) {
	f := make(client.Filters).Add("label", LabelStack+"="+h.stackID())
	for k, v := range labels {
		if v == "" {
			f.Add("label", k)
		} else {
			f.Add("label", k+"="+v)
		}
	}
	res, err := h.docker.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: f})
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	return res.Items, nil
}

// waitHealthy waits up to Config.HealthTimeout (60 s) for the module in container name, on network, to answer its
// health check with 200. The deployer joins the network meanwhile. It gives up as soon as the container stops, and
// says how it stopped; it never shows the container's output.
func (h *Host) waitHealthy(ctx context.Context, network, name string, m contract.Manifest) error {
	leave, err := h.join(ctx, network)
	if err != nil {
		return err
	}
	defer leave()
	ctx, cancel := context.WithTimeout(ctx, h.cfg.HealthTimeout)
	defer cancel()
	stopped := make(chan string, 1)
	wait := h.docker.ContainerWait(ctx, name, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	go func() {
		select {
		case res := <-wait.Result:
			stopped <- h.howStopped(context.WithoutCancel(ctx), name, res.StatusCode)
			cancel()
		case <-wait.Error: //nolint:errcheck // the wait ends with the context (healthy, or the timeout): nothing to report
		}
	}()
	base := "http://" + name + ":" + strconv.Itoa(m.HTTP.Port)
	err = conformance.WaitHealthy(ctx, h.http, base, m)
	if err == nil {
		return nil
	}
	select {
	case why := <-stopped:
		return fmt.Errorf("%s %s before it was healthy", name, why)
	default:
	}
	if errors.Is(context.Cause(ctx), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s did not answer GET %s with 200 within %s: %w", name, m.HTTP.Health, h.cfg.HealthTimeout, err)
	}
	return fmt.Errorf("%s is not healthy: %w", name, err)
}

// howStopped describes a stopped container by its state, never by its output.
func (h *Host) howStopped(ctx context.Context, name string, code int64) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := h.docker.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if err == nil && res.Container.State != nil && res.Container.State.OOMKilled {
		return "was killed for using more than its memory limit"
	}
	return "exited with code " + strconv.FormatInt(code, 10)
}
