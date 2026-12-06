package build

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The module builder is a container of the pinned BuildKit image on the build network, privileged for buildkitd but
// bounded, with its state in a volume, no ports and no entitlements.
func TestReadyMakesTheModuleBuilder(t *testing.T) {
	b, d, rec, _ := testBuilder(t, func(c *Config) { c.Pids = 300 })
	d.addNetwork("fh-mod-school", "bridge", "10.231.0.0/24", false)
	d.addNetwork("someone", "bridge", "10.231.255.0/24", false)
	require.NoError(t, b.Ready(t.Context()))
	assert.Equal(t, []string{"network create fh-build 10.231.254.0/24", "pull " + DefaultBuildKitImage,
		"create fh-modules", "start fh-modules"}, d.took(), "the highest free /24 of the pool")
	assert.Equal(t, []string{"inspect", "create", "inspect"}, rec.subcommands())
	n := d.networks["fh-build"]
	assert.Equal(t, "bridge", n.Driver)
	assert.False(t, n.EnableIPv6)
	assert.Equal(t, "builder", n.Labels["family-hub.role"])

	c := d.containers["fh-modules"]
	assert.Equal(t, DefaultBuildKitImage, c.Config.Image)
	assert.Equal(t, "builder", c.Config.Labels["family-hub.role"])
	h := c.HostConfig
	assert.True(t, h.Privileged)
	assert.Equal(t, container.NetworkMode("fh-build"), h.NetworkMode)
	assert.Equal(t, int64(DefaultMemory), h.Memory)
	assert.Equal(t, int64(DefaultMemory), h.MemorySwap, "no swap beyond the memory")
	assert.Equal(t, int64(DefaultCPUs*1e9), h.NanoCPUs)
	require.NotNil(t, h.PidsLimit)
	assert.Equal(t, int64(300), *h.PidsLimit)
	assert.Equal(t, container.RestartPolicyDisabled, h.RestartPolicy.Name)
	assert.Empty(t, h.PortBindings)
	assert.Empty(t, h.Binds)
	assert.Equal(t, []mount.Mount{{Type: mount.TypeVolume, Source: "fh-modules-state", Target: "/var/lib/buildkit"}}, h.Mounts)
	flags := strings.Join(c.Config.Cmd, " ")
	assert.Contains(t, flags, "--cdi-disabled")
	assert.Contains(t, flags, "--oci-worker-net=host")
	assert.NotContains(t, flags, "entitlement", "buildkitd grants no insecure entitlement")
	assert.Contains(t, rec.known, "fh-modules")

	// Ready again: nothing to do.
	require.NoError(t, b.Ready(t.Context()))
	assert.Empty(t, d.took())
	assert.Equal(t, []string{"inspect"}, rec.subcommands())

	// A stopped builder is started; a lost buildx record (DOCKER_CONFIG is a tmpfs) is made again.
	c.State = &container.State{Status: container.StateExited}
	rec.known = map[string]bool{}
	require.NoError(t, b.Ready(t.Context()))
	assert.Equal(t, []string{"start fh-modules"}, d.took())
	assert.Equal(t, []string{"inspect", "create", "inspect"}, rec.subcommands())

	// A stopped builder that does not start (its network was made again) is made again.
	d.containers["fh-modules"].State = &container.State{Status: container.StateExited}
	d.startErr = map[string]error{d.containers["fh-modules"].ID: errors.New("network 1f2e not found")}
	var log strings.Builder
	require.NoError(t, b.ensure(t.Context(), &log))
	assert.Equal(t, []string{"remove fh-modules", "create fh-modules", "start fh-modules"}, d.took())
	assert.Contains(t, log.String(), "network 1f2e not found")
}

// A container of the builder's name with other settings (an older deployer, a hand-made one) is made again; the
// volume stays.
func TestReadyRemakesADriftedBuilder(t *testing.T) {
	tests := map[string]func(c *container.InspectResponse){
		"another image": func(c *container.InspectResponse) { c.Config.Image = "moby/buildkit:v0.20.0" },
		"other flags": func(c *container.InspectResponse) {
			c.Config.Cmd = []string{"--allow-insecure-entitlement=network.host"}
		},
		"no label":       func(c *container.InspectResponse) { c.Config.Labels = nil },
		"not privileged": func(c *container.InspectResponse) { c.HostConfig.Privileged = false },
		"host network":   func(c *container.InspectResponse) { c.HostConfig.NetworkMode = "host" },
		"default bridge": func(c *container.InspectResponse) { c.HostConfig.NetworkMode = "bridge" },
		"no pids limit":  func(c *container.InspectResponse) { c.HostConfig.PidsLimit = nil },
		"more memory":    func(c *container.InspectResponse) { c.HostConfig.Memory *= 2 },
		"swap":           func(c *container.InspectResponse) { c.HostConfig.MemorySwap = -1 },
		"more CPUs":      func(c *container.InspectResponse) { c.HostConfig.NanoCPUs *= 2 },
		"a port": func(c *container.InspectResponse) {
			c.HostConfig.PortBindings = network.PortMap{network.MustParsePort("1234/tcp"): nil}
		},
		"a bind":          func(c *container.InspectResponse) { c.HostConfig.Binds = []string{"/:/host"} },
		"the host's pids": func(c *container.InspectResponse) { c.HostConfig.PidMode = "host" },
		"another volume": func(c *container.InspectResponse) {
			c.HostConfig.Mounts = []mount.Mount{{Type: mount.TypeBind, Source: "/", Target: "/var/lib/buildkit"}}
		},
	}
	for name, edit := range tests {
		t.Run(name, func(t *testing.T) {
			b, d, _, _ := testBuilder(t, nil)
			require.NoError(t, b.Ready(t.Context()))
			d.took()
			c := d.containers["fh-modules"]
			cfg, hc := *c.Config, *c.HostConfig
			c.Config, c.HostConfig = &cfg, &hc
			edit(c)
			assert.NotEmpty(t, b.drift(*c))
			require.NoError(t, b.Ready(t.Context()))
			assert.Equal(t, []string{"remove fh-modules", "create fh-modules", "start fh-modules"}, d.took())
			assert.Empty(t, b.drift(*d.containers["fh-modules"]))
		})
	}
}

// Docker drops a pids limit it cannot apply with a warning only: the builder is not started without it.
func TestReadyRefusesABuilderWithoutItsLimits(t *testing.T) {
	b, d, rec, _ := testBuilder(t, nil)
	d.dropPids = true
	err := b.Ready(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "other limits")
	assert.Contains(t, err.Error(), "PIDs limit discarded")
	assert.NotContains(t, d.took(), "start fh-modules")
	assert.Empty(t, d.containers, "the container without limits is removed")
	assert.Empty(t, rec.subcommands())
}

// The build network is accepted only where the firewall filters it: inside the module pool, a bridge, no IPv6.
func TestBuildNetworkChecks(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(d *fakeDocker)
		noPool  bool
		problem string // "" when the network is fine
	}{
		{"made by the runtime, in the pool", func(d *fakeDocker) { d.addNetwork("fh-build", "bridge", "10.231.7.0/24", false) }, false, ""},
		{"outside the pool", func(d *fakeDocker) { d.addNetwork("fh-build", "bridge", "172.18.0.0/16", false) }, false, "outside the module pool"},
		{"larger than the pool", func(d *fakeDocker) { d.addNetwork("fh-build", "bridge", "10.0.0.0/8", false) }, false, "outside the module pool"},
		{"with IPv6", func(d *fakeDocker) { d.addNetwork("fh-build", "bridge", "10.231.7.0/24", true) }, false, "IPv6"},
		{"not a bridge", func(d *fakeDocker) { d.addNetwork("fh-build", "macvlan", "10.231.7.0/24", false) }, false, "not a bridge"},
		{"no subnet", func(d *fakeDocker) {
			d.networks["fh-build"] = network.Inspect{Network: network.Network{Name: "fh-build", Driver: "bridge"}}
		}, false, "no subnet"},
		{"no pool to check against", func(d *fakeDocker) { d.addNetwork("fh-build", "bridge", "10.231.7.0/24", false) }, true, "no module pool"},
		{"no pool to make it in", func(*fakeDocker) {}, true, "needs an IPv4 module pool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, d, _, _ := testBuilder(t, func(c *Config) {
				if tt.noPool {
					c.Pool = netip.Prefix{}
				}
			})
			tt.setup(d)
			err := b.Ready(t.Context())
			if tt.problem == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.problem)
			assert.Empty(t, d.containers, "no builder starts on a network the firewall does not cover")
		})
	}
}

// A subnet taken by someone else between the list and the create is skipped.
func TestBuildNetworkSkipsASubnetTakenMeanwhile(t *testing.T) {
	b, d, _, _ := testBuilder(t, nil)
	d.addNetwork("other", "bridge", "10.231.255.0/24", false)
	sub, err := b.freeSubnet(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "10.231.254.0/24", sub.String())

	full, _, _, _ := testBuilder(t, nil)
	full.api = d
	d.addNetwork("all", "bridge", "10.231.0.0/16", false)
	_, err = full.freeSubnet(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no free /24")
}

// Builds run one at a time: the second waits until the first has built and pruned.
func TestBuildsRunOneAtATime(t *testing.T) {
	b, _, rec, _ := testBuilder(t, nil)
	rec.building, rec.release = make(chan struct{}, 2), make(chan struct{})
	dir := moduleDir(t, "FROM alpine\nUSER 1\n")
	errs := make(chan error, 2)
	for _, id := range []string{"one", "two"} {
		go func() {
			_, err := b.Build(t.Context(), Request{Module: id, Commit: commit, Context: dir}, io.Discard)
			errs <- err
		}()
	}
	<-rec.building
	select {
	case <-rec.building:
		t.Fatal("two builds ran at once")
	case <-time.After(200 * time.Millisecond):
	}
	rec.release <- struct{}{}
	<-rec.building
	rec.release <- struct{}{}
	require.NoError(t, <-errs)
	require.NoError(t, <-errs)
	subs := rec.subcommands()
	first := slices.Index(subs, "build")
	require.GreaterOrEqual(t, first, 0)
	assert.Equal(t, "prune", subs[first+1], "the first build's prune comes before anything of the second")
}

// A prune that fails before the build stops it; one that fails after only warns, since the next build prunes first.
func TestPruneFailures(t *testing.T) {
	dir := moduleDir(t, "FROM alpine\nUSER 1\n")
	b, _, rec, _ := testBuilder(t, nil)
	rec.fail["prune"] = errors.New("buildkitd is gone")
	_, err := b.Build(t.Context(), Request{Module: "hello", Commit: commit, Context: dir}, io.Discard)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "prune the cache mounts")
	assert.NotContains(t, rec.subcommands(), "build")

	b, _, rec, _ = testBuilder(t, nil)
	pruned := 0
	exec := rec.exec
	b.exec = func(ctx context.Context, name string, args, env []string, out io.Writer) error {
		if slices.Contains(args, "prune") {
			pruned++
			if pruned == 2 {
				return errors.New("exit status 1")
			}
		}
		return exec(ctx, name, args, env, out)
	}
	var log strings.Builder
	_, err = b.Build(t.Context(), Request{Module: "hello", Commit: commit, Context: dir}, &log)
	require.NoError(t, err)
	assert.Contains(t, log.String(), "warning: prune the cache mounts of the module builder fh-modules")
}

func TestBadNames(t *testing.T) {
	b, d, _, _ := testBuilder(t, func(c *Config) { c.Builder = "bad name" })
	require.Error(t, b.Ready(t.Context()))
	assert.Empty(t, d.took())
}

func TestLastLine(t *testing.T) {
	assert.Equal(t, `ERROR: no builder "x" found`, lastLine("#1 a\n\nERROR: no builder \"x\" found\n\n"))
	assert.Equal(t, "no output", lastLine(""))
	assert.Len(t, []rune(lastLine(strings.Repeat("x", 1000))), 301)
	var c capped
	_, _ = c.Write([]byte(strings.Repeat("y", maxCLIOut+10)))
	assert.Equal(t, maxCLIOut, c.Len())
}
