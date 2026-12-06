package build

// The module builder. Module images are never built by the BuildKit inside
// dockerd: `docker compose build` of the hub and the deployer shares its cache mounts, and its fetches (ADD, git
// sources, image pulls) leave from the host's own network namespace, where the firewall never looks. The deployer
// runs a BuildKit of its own instead:
//   - a container of the pinned BuildKit image on the build network, a /24 of the module pool, so the firewall
//     filters all of its traffic like a module's, and its loopback is its own, not the host's;
//   - with memory, CPU and pids limits, which bound every build step;
//   - with no insecure entitlement and without CDI, whatever a Dockerfile or a base image's ONBUILD trigger asks;
//   - with its cache in a volume of its own; cache mount ids are namespaced per module and commit, cache mounts are
//     pruned before and after every build, and builds run one at a time.
//
// buildx reaches it through its remote driver (docker-container://<name>). buildx's docker-container driver has no
// pids limit, starts buildkitd with the network.host entitlement and keeps an existing container whatever its
// settings, so the deployer makes the container itself and makes it again when its settings differ.

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

const (
	// DefaultBuilder names the module builder: its container and buildx's record of it.
	DefaultBuilder = "fh-modules"
	// DefaultNetwork is the network the module builder runs on.
	DefaultNetwork = "fh-build"
	// DefaultBuildKitImage is moby/buildkit v0.35.1, pinned to the digest of its index on 2026-11-20. Update it on
	// purpose.
	DefaultBuildKitImage = "moby/buildkit:v0.35.1@sha256:baf6138eb8c37644800c7c913fba051e840ebb9ba13eaf92d92ef9a1712d0b4c"
	// DefaultMemory bounds the module builder, and so every build step, in bytes: as much as the largest module may
	// have at runtime, as do DefaultCPUs and DefaultPids.
	DefaultMemory = 2 << 30
	// DefaultCPUs is the module builder's CPU quota.
	DefaultCPUs = 2
	// DefaultPids caps the processes and threads of the module builder and all its build steps together.
	DefaultPids = 1024
)

const (
	labelRole   = "family-hub.role"
	roleBuilder = "builder"
	stateDir    = "/var/lib/buildkit"
	pruneGrace  = 30 * time.Second
	maxCLIOut   = 64 << 10
)

// builderFlags are buildkitd's: build steps in the container's own network namespace, no CDI devices, the cache
// kept between 2 and 10 GB. There is no --allow-insecure-entitlement, so network.host, security.insecure and
// device entitlements are never granted.
var builderFlags = []string{"--oci-worker-net=host", "--cdi-disabled", "--oci-worker-gc-keepstorage=2000,0,10000"}

var reName = regexp.MustCompile(`^[a-z][a-z0-9-]{1,62}$`)

// Ready makes the module builder ready to build: its network, its container and buildx's record of it. Every build
// does it first; the deployer also does it when it starts, so the first deploy does not wait for the image.
func (b *Builder) Ready(ctx context.Context) error {
	if err := b.acquire(ctx); err != nil {
		return err
	}
	defer b.release()
	return b.ensure(ctx, io.Discard)
}

// acquire takes the builder's one build slot: builds run one at a time, so a build never meets another's cache
// mounts, and the prune after it runs before the next one starts.
func (b *Builder) acquire(ctx context.Context) error {
	select {
	case b.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for the module builder: %w", ctx.Err())
	}
}

func (b *Builder) release() { <-b.slot }

func (b *Builder) ensure(ctx context.Context, log io.Writer) error {
	if !reName.MatchString(b.name) || !reName.MatchString(b.network) {
		return fmt.Errorf("bad builder or network name %q, %q", b.name, b.network)
	}
	if err := b.ensureNetwork(ctx); err != nil {
		return err
	}
	if err := b.ensureContainer(ctx, log); err != nil {
		return err
	}
	return b.ensureInstance(ctx)
}

// ensureNetwork makes the build network unless it exists, and accepts it only where the firewall covers it.
func (b *Builder) ensureNetwork(ctx context.Context) error {
	for attempt := 0; ; attempt++ {
		res, err := b.api.NetworkInspect(ctx, b.network, client.NetworkInspectOptions{})
		if err == nil {
			return b.checkNetwork(res.Network.Network)
		}
		if !cerrdefs.IsNotFound(err) {
			return fmt.Errorf("inspect network %s: %w", b.network, err)
		}
		if attempt >= 4 {
			return fmt.Errorf("create network %s: it keeps disappearing", b.network)
		}
		sub, err := b.freeSubnet(ctx)
		if err != nil {
			return err
		}
		_, err = b.api.NetworkCreate(ctx, b.network, client.NetworkCreateOptions{
			Driver:     "bridge",
			EnableIPv4: ptr(true),
			EnableIPv6: ptr(false),
			IPAM:       &network.IPAM{Driver: "default", Config: []network.IPAMConfig{{Subnet: sub}}},
			Labels:     map[string]string{labelRole: roleBuilder},
		})
		switch {
		case err == nil, cerrdefs.IsConflict(err): // made now, or by someone else meanwhile: check it
		case strings.Contains(strings.ToLower(err.Error()), "overlap"): // the subnet was taken meanwhile
		default:
			return fmt.Errorf("create network %s: %w", b.network, err)
		}
	}
}

// checkNetwork accepts the build network when the firewall filters it: a bridge without IPv6 whose subnets all lie
// in the module pool. The runtime may have made it; the builder makes it only when it is missing.
func (b *Builder) checkNetwork(n network.Network) error {
	if !b.pool.IsValid() {
		return fmt.Errorf("no module pool is configured, so the build network %s cannot be checked", b.network)
	}
	if n.Driver != "bridge" {
		return fmt.Errorf("the build network %s is a %q network, not a bridge", b.network, n.Driver)
	}
	if n.EnableIPv6 {
		return fmt.Errorf("the build network %s has IPv6, which the firewall does not filter; remove it "+
			"(docker network rm %s) and the deployer makes it again", b.network, b.network)
	}
	if len(n.IPAM.Config) == 0 {
		return fmt.Errorf("the build network %s has no subnet", b.network)
	}
	for _, c := range n.IPAM.Config {
		if !c.Subnet.IsValid() || !b.pool.Contains(c.Subnet.Addr()) || c.Subnet.Bits() < b.pool.Bits() {
			return fmt.Errorf("the build network %s (%s) is outside the module pool %s, which the firewall filters; "+
				"remove it (docker network rm %s) and the deployer makes it again", b.network, c.Subnet, b.pool, b.network)
		}
	}
	return nil
}

// freeSubnet picks the highest /24 of the pool that no Docker network uses; the runtime gives modules the lowest
// ones, so the two rarely meet.
func (b *Builder) freeSubnet(ctx context.Context) (netip.Prefix, error) {
	if !b.pool.IsValid() || !b.pool.Addr().Is4() || b.pool.Bits() > 24 {
		return netip.Prefix{}, fmt.Errorf("the build network %s needs an IPv4 module pool of /24 or larger, got %q",
			b.network, b.pool)
	}
	res, err := b.api.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("list networks: %w", err)
	}
	var used []netip.Prefix
	for _, n := range res.Items {
		for _, c := range n.IPAM.Config {
			if c.Subnet.IsValid() && c.Subnet.Addr().Is4() {
				used = append(used, c.Subnet)
			}
		}
	}
	pool := b.pool.Masked()
	base := binary.BigEndian.Uint32(pool.Addr().AsSlice())
	for i := (1 << (24 - pool.Bits())) - 1; i >= 0; i-- {
		var a [4]byte
		binary.BigEndian.PutUint32(a[:], base+uint32(i)<<8) //nolint:gosec // G115: i < 2^24
		p := netip.PrefixFrom(netip.AddrFrom4(a), 24)
		if !slices.ContainsFunc(used, p.Overlaps) {
			return p, nil
		}
	}
	return netip.Prefix{}, fmt.Errorf("the module pool %s has no free /24 for the build network", pool)
}

// containerSpec is the module builder's container.
func (b *Builder) containerSpec() client.ContainerCreateOptions {
	pids := b.pids
	initProcess := true
	return client.ContainerCreateOptions{
		Name: b.name,
		Config: &container.Config{
			Image:  b.image,
			Cmd:    slices.Clone(builderFlags),
			Labels: map[string]string{labelRole: roleBuilder},
		},
		HostConfig: &container.HostConfig{
			Privileged:    true, // buildkitd makes the mounts, namespaces and cgroups of every step
			NetworkMode:   container.NetworkMode(b.network),
			Init:          &initProcess, // reaps what the steps leave behind
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyDisabled},
			LogConfig:     container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "10m", "max-file": "3"}},
			Mounts:        []mount.Mount{{Type: mount.TypeVolume, Source: b.volume(), Target: stateDir}},
			Resources: container.Resources{
				Memory: b.memory, MemorySwap: b.memory, NanoCPUs: b.nanoCPUs, PidsLimit: &pids,
			},
		},
	}
}

// volume holds the builder's state: its cache and its image store.
func (b *Builder) volume() string { return b.name + "-state" }

// drift says how a container differs from the module builder; "" when it does not.
func (b *Builder) drift(got container.InspectResponse) string {
	want := b.containerSpec()
	c, h := got.Config, got.HostConfig
	switch {
	case c == nil || h == nil:
		return "it has no configuration"
	case c.Image != want.Config.Image:
		return "another image, " + c.Image
	case !slices.Equal(c.Cmd, want.Config.Cmd):
		return "other buildkitd flags"
	case c.Labels[labelRole] != roleBuilder:
		return "not labeled as the builder"
	case !h.Privileged:
		return "not privileged, which buildkitd needs"
	case string(h.NetworkMode) != b.network:
		return "network " + string(h.NetworkMode)
	case h.Memory != b.memory || h.MemorySwap != b.memory || h.NanoCPUs != b.nanoCPUs ||
		h.PidsLimit == nil || *h.PidsLimit != b.pids:
		return "other limits"
	case len(h.PortBindings) > 0 || len(h.Binds) > 0 || len(h.VolumesFrom) > 0 || len(h.Devices) > 0 ||
		h.PidMode.IsHost() || h.IpcMode.IsHost() || h.UTSMode.IsHost():
		return "ports, binds, devices or host namespaces"
	case len(h.Mounts) != 1 || !sameMount(h.Mounts[0], want.HostConfig.Mounts[0]):
		return "other mounts"
	}
	return ""
}

// sameMount compares what a mount is, not the options Docker fills in.
func sameMount(a, b mount.Mount) bool {
	return a.Type == b.Type && a.Source == b.Source && a.Target == b.Target && a.ReadOnly == b.ReadOnly
}

// ensureContainer makes the builder's container run as containerSpec says, making it again when it differs or does
// not start (its network may have been made again since). The volume, and so the cache, stays.
func (b *Builder) ensureContainer(ctx context.Context, log io.Writer) error {
	res, err := b.api.ContainerInspect(ctx, b.name, client.ContainerInspectOptions{})
	switch {
	case err == nil:
		why := b.drift(res.Container)
		if why == "" {
			if res.Container.State != nil && res.Container.State.Running {
				return nil
			}
			serr := b.start(ctx)
			if serr == nil {
				return nil
			}
			why = serr.Error()
		}
		_, _ = fmt.Fprintf(log, "the module builder %s is made again: %s\n", b.name, why)
		if err := b.removeContainer(ctx); err != nil {
			return err
		}
	case cerrdefs.IsNotFound(err):
		_, _ = fmt.Fprintf(log, "the module builder %s is made\n", b.name)
	default:
		return fmt.Errorf("inspect %s: %w", b.name, err)
	}
	if err := b.pull(ctx); err != nil {
		return err
	}
	created, err := b.api.ContainerCreate(ctx, b.containerSpec())
	if err != nil {
		return fmt.Errorf("create %s: %w", b.name, err)
	}
	// Docker drops a limit it cannot apply, e.g. pids on a kernel without that controller, with a warning only.
	res, err = b.api.ContainerInspect(ctx, created.ID, client.ContainerInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspect %s: %w", b.name, err)
	}
	if why := b.drift(res.Container); why != "" {
		_ = b.removeContainer(ctx)
		return fmt.Errorf("Docker did not make the module builder %s as asked (%s): %s", b.name, why,
			strings.Join(created.Warnings, "; "))
	}
	return b.start(ctx)
}

func (b *Builder) start(ctx context.Context) error {
	if _, err := b.api.ContainerStart(ctx, b.name, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start %s: %w", b.name, err)
	}
	return nil
}

func (b *Builder) removeContainer(ctx context.Context) error {
	if _, err := b.api.ContainerRemove(ctx, b.name, client.ContainerRemoveOptions{Force: true}); err != nil &&
		!cerrdefs.IsNotFound(err) {
		return fmt.Errorf("remove %s: %w", b.name, err)
	}
	return nil
}

// pull fetches the pinned BuildKit image unless it is there.
func (b *Builder) pull(ctx context.Context) error {
	if _, err := b.api.ImageInspect(ctx, b.image); err == nil {
		return nil
	} else if !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("inspect %s: %w", b.image, err)
	}
	res, err := b.api.ImagePull(ctx, b.image, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pull %s: %w", b.image, err)
	}
	defer func() { _ = res.Close() }()
	if err := res.Wait(ctx); err != nil {
		return fmt.Errorf("pull %s: %w", b.image, err)
	}
	return nil
}

// ensureInstance makes buildx know the builder and waits until buildkitd answers (buildx's remote driver waits up to
// 20 s). buildx keeps its records under DOCKER_CONFIG, a tmpfs in the stack, so they are made again after a restart.
func (b *Builder) ensureInstance(ctx context.Context) error {
	out, err := b.cli(ctx, "buildx", "inspect", "--bootstrap", b.name)
	if err == nil {
		return nil
	}
	if cout, cerr := b.cli(ctx, "buildx", "create", "--name", b.name, "--driver", "remote",
		"docker-container://"+b.name); cerr != nil {
		return fmt.Errorf("buildx cannot use the module builder %s: %s; %s", b.name, lastLine(out), lastLine(cout))
	}
	if out, err := b.cli(ctx, "buildx", "inspect", "--bootstrap", b.name); err != nil {
		return fmt.Errorf("buildx cannot reach the module builder %s: %s", b.name, lastLine(out))
	}
	return nil
}

// pruneCacheMounts empties the module builder's cache mounts, so nothing a build left in one is there for the next.
func (b *Builder) pruneCacheMounts(ctx context.Context) error {
	if out, err := b.cli(ctx, "buildx", "prune", "--builder", b.name, "--filter", "type=exec.cachemount", "--force"); err != nil {
		return fmt.Errorf("prune the cache mounts of the module builder %s: %s", b.name, lastLine(out))
	}
	return nil
}

// cli runs the docker CLI with args and returns what it printed, capped.
func (b *Builder) cli(ctx context.Context, args ...string) (string, error) {
	var out capped
	err := b.exec(ctx, b.docker, args, buildEnv(), &out)
	return out.String(), err
}

// capped keeps the first maxCLIOut bytes written to it.
type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxCLIOut - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// lastLine is the last line of the CLI's output that says something, which is where it puts its error.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if len(line) > 300 {
		line = line[:300] + "…"
	}
	if line == "" {
		return "no output"
	}
	return line
}

func ptr[T any](v T) *T { return &v }
