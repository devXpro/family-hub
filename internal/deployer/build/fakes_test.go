package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/netip"
	"strings"
	"sync"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/jsonstream"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

var testPool = netip.MustParsePrefix("10.231.0.0/16")

// fakeDocker is the Docker API in memory: images, containers and networks.
type fakeDocker struct {
	mu        sync.Mutex
	inspect   map[string]image.InspectResponse
	err       error // of ImageInspect
	list      []image.Summary
	removed   []string
	removeErr map[string]error
	tagged    []string // "source>target" of every ImageTag
	tagErr    error

	containers map[string]*container.InspectResponse // by name
	networks   map[string]network.Inspect            // by name
	dropPids   bool                                  // a daemon that cannot apply a pids limit
	startErr   map[string]error                      // by container id: a start that fails, once
	calls      []string
}

func newFakeDocker() *fakeDocker {
	return &fakeDocker{
		inspect:    map[string]image.InspectResponse{},
		containers: map[string]*container.InspectResponse{},
		networks:   map[string]network.Inspect{},
	}
}

func (f *fakeDocker) call(format string, args ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

// took returns the calls made since the last took.
func (f *fakeDocker) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func (f *fakeDocker) ImageInspect(_ context.Context, ref string, _ ...client.ImageInspectOption) (client.ImageInspectResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return client.ImageInspectResult{}, f.err
	}
	img, ok := f.inspect[ref]
	if !ok {
		return client.ImageInspectResult{}, cerrdefs.ErrNotFound
	}
	return client.ImageInspectResult{InspectResponse: img}, nil
}

func (f *fakeDocker) ImageList(context.Context, client.ImageListOptions) (client.ImageListResult, error) {
	return client.ImageListResult{Items: f.list}, nil
}

func (f *fakeDocker) ImageRemove(_ context.Context, ref string, _ client.ImageRemoveOptions) (client.ImageRemoveResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.removeErr[ref]; err != nil {
		return client.ImageRemoveResult{}, err
	}
	f.removed = append(f.removed, ref)
	return client.ImageRemoveResult{}, nil
}

func (f *fakeDocker) ImageTag(_ context.Context, o client.ImageTagOptions) (client.ImageTagResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tagErr != nil {
		return client.ImageTagResult{}, f.tagErr
	}
	img, ok := f.inspect[o.Source]
	if !ok {
		return client.ImageTagResult{}, cerrdefs.ErrNotFound
	}
	f.inspect[o.Target] = img
	f.tagged = append(f.tagged, o.Source+">"+o.Target)
	return client.ImageTagResult{}, nil
}

type fakePull struct{ io.Reader }

func (fakePull) Close() error               { return nil }
func (fakePull) Wait(context.Context) error { return nil }
func (fakePull) JSONMessages(context.Context) iter.Seq2[jsonstream.Message, error] {
	return func(func(jsonstream.Message, error) bool) {}
}

func (f *fakeDocker) ImagePull(_ context.Context, ref string, _ client.ImagePullOptions) (client.ImagePullResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("pull %s", ref)
	f.inspect[ref] = image.InspectResponse{}
	return fakePull{Reader: strings.NewReader("")}, nil
}

func (f *fakeDocker) ContainerCreate(_ context.Context, o client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.containers[o.Name]; ok {
		return client.ContainerCreateResult{}, cerrdefs.ErrConflict
	}
	f.call("create %s", o.Name)
	cfg, hc := *o.Config, *o.HostConfig
	var warnings []string
	if f.dropPids {
		hc.PidsLimit = nil
		warnings = append(warnings, "Your kernel does not support pids limit capabilities. PIDs limit discarded.")
	}
	f.containers[o.Name] = &container.InspectResponse{ID: "id-" + o.Name, Name: "/" + o.Name, Config: &cfg,
		HostConfig: &hc, State: &container.State{Status: container.StateCreated}}
	return client.ContainerCreateResult{ID: "id-" + o.Name, Warnings: warnings}, nil
}

func (f *fakeDocker) find(ref string) *container.InspectResponse {
	if c, ok := f.containers[ref]; ok {
		return c
	}
	for _, c := range f.containers {
		if c.ID == ref {
			return c
		}
	}
	return nil
}

func (f *fakeDocker) ContainerInspect(_ context.Context, ref string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(ref)
	if c == nil {
		return client.ContainerInspectResult{}, cerrdefs.ErrNotFound
	}
	return client.ContainerInspectResult{Container: *c}, nil
}

func (f *fakeDocker) ContainerStart(_ context.Context, ref string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(ref)
	if c == nil {
		return client.ContainerStartResult{}, cerrdefs.ErrNotFound
	}
	if err := f.startErr[c.ID]; err != nil {
		delete(f.startErr, c.ID)
		return client.ContainerStartResult{}, err
	}
	f.call("start %s", strings.TrimPrefix(c.Name, "/"))
	c.State = &container.State{Status: container.StateRunning, Running: true}
	return client.ContainerStartResult{}, nil
}

func (f *fakeDocker) ContainerRemove(_ context.Context, ref string, _ client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(ref)
	if c == nil {
		return client.ContainerRemoveResult{}, cerrdefs.ErrNotFound
	}
	name := strings.TrimPrefix(c.Name, "/")
	f.call("remove %s", name)
	delete(f.containers, name)
	return client.ContainerRemoveResult{}, nil
}

func (f *fakeDocker) NetworkCreate(_ context.Context, name string, o client.NetworkCreateOptions) (client.NetworkCreateResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.networks[name]; ok {
		return client.NetworkCreateResult{}, cerrdefs.ErrConflict
	}
	for _, n := range f.networks {
		for _, have := range n.IPAM.Config {
			for _, want := range o.IPAM.Config {
				if have.Subnet.Overlaps(want.Subnet) {
					return client.NetworkCreateResult{}, errors.New("invalid pool request: Pool overlaps with other one on this address space")
				}
			}
		}
	}
	f.call("network create %s %s", name, o.IPAM.Config[0].Subnet)
	f.networks[name] = network.Inspect{Network: network.Network{Name: name, Driver: o.Driver, EnableIPv4: *o.EnableIPv4,
		EnableIPv6: *o.EnableIPv6, IPAM: *o.IPAM, Labels: o.Labels}}
	return client.NetworkCreateResult{ID: "net-" + name}, nil
}

func (f *fakeDocker) NetworkInspect(_ context.Context, name string, _ client.NetworkInspectOptions) (client.NetworkInspectResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.networks[name]
	if !ok {
		return client.NetworkInspectResult{}, cerrdefs.ErrNotFound
	}
	return client.NetworkInspectResult{Network: n}, nil
}

func (f *fakeDocker) NetworkList(context.Context, client.NetworkListOptions) (client.NetworkListResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var res client.NetworkListResult
	for _, n := range f.networks {
		res.Items = append(res.Items, network.Summary{Network: n.Network})
	}
	return res, nil
}

// addNetwork puts a network with one IPv4 subnet in place, as someone else made it.
func (f *fakeDocker) addNetwork(name, driver, subnet string, ipv6 bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.networks[name] = network.Inspect{Network: network.Network{Name: name, Driver: driver, EnableIPv6: ipv6,
		IPAM: network.IPAM{Config: []network.IPAMConfig{{Subnet: netip.MustParsePrefix(subnet)}}}}}
}

// recorder stands in for the docker CLI: buildx's records of builders, prunes and builds.
type recorder struct {
	mu       sync.Mutex
	calls    [][]string
	env      []string
	known    map[string]bool  // the builders buildx knows
	fail     map[string]error // by buildx subcommand
	block    bool             // a build waits for its context to end
	building chan struct{}    // gets a value when a build starts, when set
	release  chan struct{}    // a build waits for it, when set
}

func newRecorder() *recorder { return &recorder{known: map[string]bool{}, fail: map[string]error{}} }

func (r *recorder) exec(ctx context.Context, name string, args, env []string, out io.Writer) error {
	r.mu.Lock()
	r.calls = append(r.calls, append([]string{name}, args...))
	r.env = env
	sub := ""
	if len(args) > 1 && args[0] == "buildx" {
		sub = args[1]
	}
	err := r.fail[sub]
	r.mu.Unlock()
	if err != nil {
		_, _ = io.WriteString(out, "ERROR: "+err.Error()+"\n")
		return err
	}
	switch sub {
	case "inspect":
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.known[args[len(args)-1]] {
			_, _ = fmt.Fprintf(out, "ERROR: no builder %q found\n", args[len(args)-1])
			return errors.New("exit status 1")
		}
	case "create":
		r.mu.Lock()
		defer r.mu.Unlock()
		r.known[args[3]] = true
	case "build":
		_, _ = io.WriteString(out, "#1 building\n")
		if r.building != nil {
			r.building <- struct{}{}
		}
		if r.release != nil {
			select {
			case <-r.release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if r.block {
			<-ctx.Done()
			return ctx.Err()
		}
	}
	return nil
}

// subcommands returns the buildx subcommands run since the last call.
func (r *recorder) subcommands() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.calls {
		if len(c) > 2 && c[1] == "buildx" {
			out = append(out, c[2])
		} else {
			out = append(out, strings.Join(c[1:], " "))
		}
	}
	r.calls = nil
	return out
}

// fakeBases answers the ONBUILD triggers of base images.
type fakeBases struct {
	mu       sync.Mutex
	triggers map[string][]string
	err      error
	asked    []string
}

func (f *fakeBases) OnBuild(_ context.Context, image string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, image)
	return f.triggers[image], f.err
}

// testBuilder is a Builder over the fakes, with the module pool set.
func testBuilder(t *testing.T, edit func(*Config)) (*Builder, *fakeDocker, *recorder, *fakeBases) {
	t.Helper()
	cfg := Config{Pool: testPool}
	if edit != nil {
		edit(&cfg)
	}
	d, rec, bases := newFakeDocker(), newRecorder(), &fakeBases{}
	b := New(cfg, d)
	b.exec, b.bases = rec.exec, bases
	return b, d, rec, bases
}
