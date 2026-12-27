package runtime

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/netip"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	dockerspec "github.com/moby/docker-image-spec/specs-go/v1"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/jsonstream"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// fakeDocker is an in-memory Docker daemon for the unit tests: containers, networks, images, waits, logs, file
// copies and events, with the errors the runtime relies on (name conflicts, overlapping pools, active endpoints).
type fakeDocker struct {
	mu         sync.Mutex
	seq        int
	containers map[string]*fakeContainer // by id
	networks   map[string]*fakeNetwork   // by id
	images     map[string]image.InspectResponse
	files      map[string]map[string][]byte // container id -> path -> content
	calls      []string
	events     chan events.Message
	// onStart, when set, runs after a container started, e.g. to let it die at once.
	onStart func(f *fakeDocker, c *fakeContainer)
	// onRemove, when set, runs after a container was removed, with its name.
	onRemove func(name string)
	// output is what a container prints, by name prefix: the firewall helper's report.
	output   map[string]string
	exitCode map[string]int64 // by name prefix: how a one-shot container exits
	// resources is the resources' part (fake_docker_resources_test.go); made on first use.
	resources *fakeResources
}

type fakeContainer struct {
	id, name string
	cfg      container.Config
	host     container.HostConfig
	nets     map[string]*network.EndpointSettings // by network name
	running  bool
	paused   bool // running, but frozen: it answers nothing
	code     int64
	started  time.Time
	finished time.Time
	waiters  []chan container.WaitResponse
	mounts   []container.MountPoint // what inspect shows, for the deployer's own container
	imageID  string                 // what inspect shows as its image id, when not cfg.Image
}

type fakeNetwork struct {
	id, name   string
	opts       client.NetworkCreateOptions
	subnet     netip.Prefix
	subnet6    netip.Prefix    // an IPv6 subnet besides, as Docker Desktop's default bridge has
	containers map[string]bool // container ids
}

func newFakeDocker() *fakeDocker {
	return &fakeDocker{
		containers: map[string]*fakeContainer{}, networks: map[string]*fakeNetwork{},
		images: map[string]image.InspectResponse{}, files: map[string]map[string][]byte{},
		events: make(chan events.Message, 16), output: map[string]string{}, exitCode: map[string]int64{},
	}
}

var _ Docker = (*fakeDocker)(nil)

func (f *fakeDocker) call(format string, args ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

// Calls returns the calls so far.
func (f *fakeDocker) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeDocker) id() string {
	f.seq++
	return fmt.Sprintf("%064x", f.seq)
}

// addImage adds an image with a user and volumes.
func (f *fakeDocker) addImage(ref, user string, volumes ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cfg := &dockerspec.DockerOCIImageConfig{ImageConfig: ocispec.ImageConfig{User: user, Volumes: map[string]struct{}{}}}
	for _, v := range volumes {
		cfg.Volumes[v] = struct{}{}
	}
	f.images[ref] = image.InspectResponse{ID: "sha256:" + ref, Config: cfg}
}

// labelImage sets the labels of an image, as the deployer's build does.
func (f *fakeDocker) labelImage(ref string, labels map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.images[ref].Config.Labels = labels
}

// addSelf adds a running container that stands in for the deployer, with the stack folder bind-mounted at mount.
func (f *fakeDocker) addSelf(name, image, hostStack, mount, resolvConf string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := &fakeContainer{id: f.id(), name: name, running: true, nets: map[string]*network.EndpointSettings{},
		cfg: container.Config{Image: image}}
	c.mounts = []container.MountPoint{{Type: "bind", Source: hostStack, Destination: mount}}
	f.containers[c.id] = c
	f.files[c.id] = map[string][]byte{
		"/etc/resolv.conf":                           []byte(resolvConf),
		path.Join(mount, "data/deployer", StoreFile): []byte("{}"),
	}
	return c.id
}

// addContainer adds a running container, e.g. the hub, on the given networks (created when missing).
func (f *fakeDocker) addContainer(name string, labels map[string]string, nets ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := &fakeContainer{id: f.id(), name: name, running: true, nets: map[string]*network.EndpointSettings{},
		cfg: container.Config{Labels: labels}}
	f.containers[c.id] = c
	for _, n := range nets {
		nw := f.networkLocked(n)
		if nw == nil {
			nw = &fakeNetwork{id: f.id(), name: n, containers: map[string]bool{}}
			f.networks[nw.id] = nw
		}
		nw.containers[c.id] = true
		c.nets[n] = &network.EndpointSettings{}
	}
}

// addNetwork adds a network with a subnet and labels, as someone else (or an earlier run) made it.
func (f *fakeDocker) addNetwork(name, subnet string, labels map[string]string, internal bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := netip.MustParsePrefix(subnet)
	f.networks[name+"-id"] = &fakeNetwork{id: name + "-id", name: name, subnet: p, containers: map[string]bool{},
		opts: client.NetworkCreateOptions{Labels: labels, Internal: internal}}
}

// setBridge gives a network the Linux bridge name it was made with and, when subnet6 is set, an IPv6 subnet.
func (f *fakeDocker) setBridge(name, bridge, subnet6 string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.networkLocked(name)
	n.opts.Options = map[string]string{"com.docker.network.bridge.name": bridge}
	if subnet6 != "" {
		n.subnet6 = netip.MustParsePrefix(subnet6)
	}
}

func (f *fakeDocker) containerLocked(ref string) *fakeContainer {
	ref = strings.TrimPrefix(ref, "/")
	for _, c := range f.containers {
		if c.id == ref || c.name == ref || (len(ref) >= 12 && strings.HasPrefix(c.id, ref)) {
			return c
		}
	}
	return nil
}

func (f *fakeDocker) networkLocked(ref string) *fakeNetwork {
	for _, n := range f.networks {
		if n.id == ref || n.name == ref {
			return n
		}
	}
	return nil
}

// byName returns a container by name, or nil.
func (f *fakeDocker) byName(name string) *fakeContainer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.containerLocked(name)
}

// onNet tells whether a container is on a network.
func (f *fakeDocker) onNet(container, net string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(container)
	if c == nil {
		return false
	}
	_, ok := c.nets[net]
	return ok
}

// cut takes a container off a network behind the runtime's back.
func (f *fakeDocker) cut(container, net string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, n := f.containerLocked(container), f.networkLocked(net)
	delete(c.nets, net)
	delete(n.containers, c.id)
}

// drop removes a container behind the runtime's back.
func (f *fakeDocker) drop(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(name)
	for net := range c.nets {
		delete(f.networkLocked(net).containers, c.id)
	}
	delete(f.containers, c.id)
}

func (f *fakeDocker) netByName(name string) *fakeNetwork {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.networkLocked(name)
}

func notFound(what string) error { return cerrdefs.ErrNotFound.WithMessage(what + " not found") }

func (f *fakeDocker) ContainerCreate(_ context.Context, o client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("create %s", o.Name)
	if f.containerLocked(o.Name) != nil {
		return client.ContainerCreateResult{}, cerrdefs.ErrConflict.WithMessage("the name " + o.Name + " is in use")
	}
	if _, ok := f.images[o.Config.Image]; !ok {
		return client.ContainerCreateResult{}, notFound("image " + o.Config.Image)
	}
	c := &fakeContainer{id: f.id(), name: o.Name, cfg: *o.Config, host: *o.HostConfig, nets: map[string]*network.EndpointSettings{}}
	if o.NetworkingConfig != nil {
		for name, ep := range o.NetworkingConfig.EndpointsConfig {
			n := f.networkLocked(name)
			if n == nil {
				return client.ContainerCreateResult{}, notFound("network " + name)
			}
			n.containers[c.id] = true
			c.nets[name] = ep
		}
	}
	f.containers[c.id] = c
	return client.ContainerCreateResult{ID: c.id}, nil
}

func (f *fakeDocker) inspectLocked(c *fakeContainer) container.InspectResponse {
	cfg, host := c.cfg, c.host
	nets := map[string]*network.EndpointSettings{}
	for k, v := range c.nets {
		nets[k] = v
	}
	state := &container.State{Running: c.running, Paused: c.paused, ExitCode: int(c.code)}
	if !c.started.IsZero() {
		state.StartedAt = c.started.Format(time.RFC3339Nano)
	}
	if !c.finished.IsZero() {
		state.FinishedAt = c.finished.Format(time.RFC3339Nano)
	}
	return container.InspectResponse{
		ID: c.id, Name: "/" + c.name, Image: cmp.Or(c.imageID, c.cfg.Image), State: state, Config: &cfg,
		HostConfig: &host, Mounts: c.mounts, NetworkSettings: &container.NetworkSettings{Networks: nets},
	}
}

func (f *fakeDocker) ContainerInspect(_ context.Context, ref string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(ref)
	if c == nil {
		return client.ContainerInspectResult{}, notFound("container " + ref)
	}
	return client.ContainerInspectResult{Container: f.inspectLocked(c)}, nil
}

// onNetworks tells whether c is on every network of the "network" filters (by name).
func onNetworks(c *fakeContainer, filters client.Filters) bool {
	for want := range filters["network"] {
		if _, ok := c.nets[want]; !ok {
			return false
		}
	}
	return true
}

// matches tells whether labels satisfy the "label" filters ("k" or "k=v").
func matches(labels map[string]string, filters client.Filters) bool {
	for want := range filters["label"] {
		k, v, hasValue := strings.Cut(want, "=")
		got, ok := labels[k]
		if !ok || (hasValue && got != v) {
			return false
		}
	}
	return true
}

func (f *fakeDocker) ContainerList(_ context.Context, o client.ContainerListOptions) (client.ContainerListResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []container.Summary
	for _, c := range f.containers {
		if (!o.All && !c.running) || !matches(c.cfg.Labels, o.Filters) || !onNetworks(c, o.Filters) {
			continue
		}
		st := container.StateExited
		switch {
		case c.paused:
			st = container.StatePaused
		case c.running:
			st = container.StateRunning
		case c.started.IsZero():
			st = container.StateCreated
		}
		var mounts []container.MountPoint
		for _, m := range c.host.Mounts {
			mounts = append(mounts, container.MountPoint{Type: m.Type, Source: m.Source, Destination: m.Target, RW: !m.ReadOnly})
		}
		out = append(out, container.Summary{ID: c.id, Names: []string{"/" + c.name}, Labels: c.cfg.Labels, State: st,
			Image: c.cfg.Image, ImageID: cmp.Or(c.imageID, f.images[c.cfg.Image].ID, c.cfg.Image),
			Status: fmt.Sprintf("Exited (%d)", c.code), Mounts: mounts})
	}
	slices.SortFunc(out, func(a, b container.Summary) int { return strings.Compare(a.Names[0], b.Names[0]) })
	return client.ContainerListResult{Items: out}, nil
}

func (f *fakeDocker) ContainerStart(_ context.Context, ref string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
	f.mu.Lock()
	c := f.containerLocked(ref)
	if c == nil {
		f.mu.Unlock()
		return client.ContainerStartResult{}, notFound("container " + ref)
	}
	f.call("start %s", c.name)
	c.running, c.started, c.code = true, time.Now(), 0
	for prefix, code := range f.exitCode {
		if strings.HasPrefix(c.name, prefix) {
			f.exitLocked(c, code)
		}
	}
	hook := f.onStart
	f.mu.Unlock()
	if hook != nil {
		hook(f, c)
	}
	return client.ContainerStartResult{}, nil
}

// exitLocked ends a container with code and tells its waiters.
func (f *fakeDocker) exitLocked(c *fakeContainer, code int64) {
	c.running, c.paused, c.code, c.finished = false, false, code, time.Now()
	for _, w := range c.waiters {
		w <- container.WaitResponse{StatusCode: code}
	}
	c.waiters = nil
}

// exit ends a running container with code, as if its process died.
func (f *fakeDocker) exit(name string, code int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.containerLocked(name); c != nil {
		f.exitLocked(c, code)
	}
}

func (f *fakeDocker) ContainerStop(_ context.Context, ref string, o client.ContainerStopOptions) (client.ContainerStopResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(ref)
	if c == nil {
		return client.ContainerStopResult{}, notFound("container " + ref)
	}
	code := int64(0)
	if o.Signal == "SIGKILL" && o.Timeout != nil && *o.Timeout == 0 {
		f.call("kill %s", c.name)
		code = 137
	} else {
		f.call("stop %s", c.name)
	}
	if c.running {
		f.exitLocked(c, code)
	}
	return client.ContainerStopResult{}, nil
}

func (f *fakeDocker) ContainerPause(_ context.Context, ref string, _ client.ContainerPauseOptions) (client.ContainerPauseResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(ref)
	switch {
	case c == nil:
		return client.ContainerPauseResult{}, notFound("container " + ref)
	case !c.running || c.paused:
		return client.ContainerPauseResult{}, cerrdefs.ErrConflict.WithMessage("container " + c.name + " is not running")
	}
	f.call("pause %s", c.name)
	c.paused = true
	return client.ContainerPauseResult{}, nil
}

func (f *fakeDocker) ContainerUnpause(_ context.Context, ref string, _ client.ContainerUnpauseOptions) (client.ContainerUnpauseResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(ref)
	switch {
	case c == nil:
		return client.ContainerUnpauseResult{}, notFound("container " + ref)
	case !c.paused:
		return client.ContainerUnpauseResult{}, cerrdefs.ErrConflict.WithMessage("container " + c.name + " is not paused")
	}
	f.call("unpause %s", c.name)
	c.paused = false
	return client.ContainerUnpauseResult{}, nil
}

func (f *fakeDocker) ContainerRemove(_ context.Context, ref string, _ client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
	f.mu.Lock()
	c := f.containerLocked(ref)
	if c == nil {
		f.mu.Unlock()
		return client.ContainerRemoveResult{}, notFound("container " + ref)
	}
	f.call("remove %s", c.name)
	if c.running {
		f.exitLocked(c, 137)
	}
	for name := range c.nets {
		if n := f.networkLocked(name); n != nil {
			delete(n.containers, c.id)
		}
	}
	delete(f.containers, c.id)
	hook := f.onRemove
	f.mu.Unlock()
	if hook != nil {
		hook(c.name)
	}
	return client.ContainerRemoveResult{}, nil
}

func (f *fakeDocker) ContainerWait(_ context.Context, ref string, o client.ContainerWaitOptions) client.ContainerWaitResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	res, errc := make(chan container.WaitResponse, 1), make(chan error, 1)
	c := f.containerLocked(ref)
	switch {
	case c == nil:
		errc <- notFound("container " + ref)
	case !c.running && o.Condition != container.WaitConditionNextExit:
		res <- container.WaitResponse{StatusCode: c.code}
	default:
		c.waiters = append(c.waiters, res)
	}
	return client.ContainerWaitResult{Result: res, Error: errc}
}

func (f *fakeDocker) ContainerLogs(_ context.Context, ref string, _ client.ContainerLogsOptions) (client.ContainerLogsResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(ref)
	if c == nil {
		return nil, notFound("container " + ref)
	}
	var text string
	for prefix, out := range f.output {
		if strings.HasPrefix(c.name, prefix) {
			text = out
		}
	}
	// The multiplexed stream of a container without a TTY: one stdout frame.
	var buf bytes.Buffer
	hdr := make([]byte, 8)
	hdr[0] = 1
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(text))) //nolint:gosec // G115: a short test string
	buf.Write(hdr)
	buf.WriteString(text)
	return io.NopCloser(&buf), nil
}

func (f *fakeDocker) ContainerStatPath(_ context.Context, ref string, o client.ContainerStatPathOptions) (client.ContainerStatPathResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(ref)
	if c == nil {
		return client.ContainerStatPathResult{}, notFound("container " + ref)
	}
	if _, ok := f.files[c.id][o.Path]; !ok {
		return client.ContainerStatPathResult{}, notFound(o.Path)
	}
	return client.ContainerStatPathResult{Stat: container.PathStat{Name: path.Base(o.Path)}}, nil
}

func (f *fakeDocker) CopyFromContainer(_ context.Context, ref string, o client.CopyFromContainerOptions) (client.CopyFromContainerResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(ref)
	if c == nil {
		return client.CopyFromContainerResult{}, notFound("container " + ref)
	}
	data, ok := f.files[c.id][o.SourcePath]
	if !ok {
		return client.CopyFromContainerResult{}, notFound(o.SourcePath)
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: path.Base(o.SourcePath), Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(data)
	_ = tw.Close()
	return client.CopyFromContainerResult{Content: io.NopCloser(&buf)}, nil
}

func (f *fakeDocker) NetworkCreate(_ context.Context, name string, o client.NetworkCreateOptions) (client.NetworkCreateResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("network create %s", name)
	if f.networkLocked(name) != nil {
		return client.NetworkCreateResult{}, cerrdefs.ErrConflict.WithMessage("network with name " + name + " already exists")
	}
	n := &fakeNetwork{id: f.id(), name: name, opts: o, containers: map[string]bool{}}
	if o.IPAM != nil && len(o.IPAM.Config) > 0 {
		n.subnet = o.IPAM.Config[0].Subnet
	}
	for _, other := range f.networks {
		if other.subnet.IsValid() && n.subnet.IsValid() && other.subnet.Overlaps(n.subnet) {
			return client.NetworkCreateResult{}, cerrdefs.ErrPermissionDenied.WithMessage(
				"invalid pool request: Pool overlaps with other one on this address space")
		}
	}
	f.networks[n.id] = n
	return client.NetworkCreateResult{ID: n.id}, nil
}

func (f *fakeDocker) netLocked(n *fakeNetwork) network.Network {
	cfg := []network.IPAMConfig{}
	if n.subnet.IsValid() {
		cfg = append(cfg, network.IPAMConfig{Subnet: n.subnet, Gateway: n.subnet.Addr().Next()})
	}
	if n.subnet6.IsValid() {
		cfg = append(cfg, network.IPAMConfig{Subnet: n.subnet6, Gateway: n.subnet6.Addr().Next()})
	}
	return network.Network{Name: n.name, ID: n.id, Labels: n.opts.Labels, Internal: n.opts.Internal,
		Options: n.opts.Options, EnableIPv6: n.subnet6.IsValid(), IPAM: network.IPAM{Config: cfg}}
}

func (f *fakeDocker) NetworkInspect(_ context.Context, ref string, _ client.NetworkInspectOptions) (client.NetworkInspectResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.networkLocked(ref)
	if n == nil {
		return client.NetworkInspectResult{}, notFound("network " + ref)
	}
	eps := map[string]network.EndpointResource{}
	for id := range n.containers {
		ep := network.EndpointResource{Name: f.containers[id].name}
		if es := f.containers[id].nets[n.name]; es != nil && es.IPAMConfig != nil && es.IPAMConfig.IPv4Address.IsValid() {
			ep.IPv4Address = netip.PrefixFrom(es.IPAMConfig.IPv4Address, n.subnet.Bits()) // a fixed address
		}
		eps[id] = ep
	}
	return client.NetworkInspectResult{Network: network.Inspect{Network: f.netLocked(n), Containers: eps}}, nil
}

func (f *fakeDocker) NetworkList(_ context.Context, o client.NetworkListOptions) (client.NetworkListResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []network.Summary
	for _, n := range f.networks {
		if matches(n.opts.Labels, o.Filters) {
			out = append(out, network.Summary{Network: f.netLocked(n)})
		}
	}
	slices.SortFunc(out, func(a, b network.Summary) int { return strings.Compare(a.Name, b.Name) })
	return client.NetworkListResult{Items: out}, nil
}

func (f *fakeDocker) NetworkRemove(_ context.Context, ref string, _ client.NetworkRemoveOptions) (client.NetworkRemoveResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.networkLocked(ref)
	if n == nil {
		return client.NetworkRemoveResult{}, notFound("network " + ref)
	}
	if len(n.containers) > 0 {
		return client.NetworkRemoveResult{}, cerrdefs.ErrPermissionDenied.WithMessage("error while removing network: network " +
			n.name + " has active endpoints")
	}
	f.call("network remove %s", n.name)
	delete(f.networks, n.id)
	return client.NetworkRemoveResult{}, nil
}

func (f *fakeDocker) NetworkConnect(_ context.Context, ref string, o client.NetworkConnectOptions) (client.NetworkConnectResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, c := f.networkLocked(ref), f.containerLocked(o.Container)
	switch {
	case n == nil:
		return client.NetworkConnectResult{}, notFound("network " + ref)
	case c == nil:
		return client.NetworkConnectResult{}, notFound("container " + o.Container)
	case n.containers[c.id]:
		return client.NetworkConnectResult{}, cerrdefs.ErrPermissionDenied.WithMessage(
			"endpoint with name " + c.name + " already exists in network " + n.name)
	}
	f.call("connect %s %s", c.name, n.name)
	n.containers[c.id] = true
	ep := o.EndpointConfig
	if ep == nil {
		ep = &network.EndpointSettings{}
	}
	c.nets[n.name] = ep
	return client.NetworkConnectResult{}, nil
}

func (f *fakeDocker) NetworkDisconnect(_ context.Context, ref string, o client.NetworkDisconnectOptions) (client.NetworkDisconnectResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, c := f.networkLocked(ref), f.containerLocked(o.Container)
	switch {
	case n == nil:
		return client.NetworkDisconnectResult{}, notFound("network " + ref)
	case c == nil:
		return client.NetworkDisconnectResult{}, notFound("container " + o.Container)
	case !n.containers[c.id]:
		return client.NetworkDisconnectResult{}, cerrdefs.ErrPermissionDenied.WithMessage(
			"container " + c.id + " is not connected to network " + n.name)
	}
	f.call("disconnect %s %s", c.name, n.name)
	delete(n.containers, c.id)
	delete(c.nets, n.name)
	return client.NetworkDisconnectResult{}, nil
}

func (f *fakeDocker) ImageInspect(_ context.Context, ref string, _ ...client.ImageInspectOption) (client.ImageInspectResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	img, ok := f.images[ref]
	if !ok {
		return client.ImageInspectResult{}, notFound("image " + ref)
	}
	return client.ImageInspectResult{InspectResponse: img}, nil
}

type fakePull struct{ io.Reader }

func (fakePull) Close() error               { return nil }
func (fakePull) Wait(context.Context) error { return nil }
func (fakePull) JSONMessages(context.Context) iter.Seq2[jsonstream.Message, error] {
	return func(func(jsonstream.Message, error) bool) {}
}

func (f *fakeDocker) ImagePull(_ context.Context, ref string, _ client.ImagePullOptions) (client.ImagePullResponse, error) {
	f.mu.Lock()
	f.call("pull %s", ref)
	f.mu.Unlock()
	user := "999:999"
	if strings.HasPrefix(ref, "postgres") {
		user = "70:70"
	}
	f.addImage(ref, user)
	return fakePull{Reader: strings.NewReader("")}, nil
}

func (f *fakeDocker) Events(ctx context.Context, _ client.EventsListOptions) client.EventsResult {
	errc := make(chan error, 1)
	msgs := make(chan events.Message)
	go func() {
		for {
			select {
			case <-ctx.Done():
				errc <- ctx.Err()
				return
			case m := <-f.events:
				select {
				case msgs <- m:
				case <-ctx.Done():
					errc <- ctx.Err()
					return
				}
			}
		}
	}()
	return client.EventsResult{Messages: msgs, Err: errc}
}

var errFake = errors.New("fake failure")

// isRunning tells whether the container runs: only a running container that is not paused answers its health
// check.
func (f *fakeDocker) isRunning(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(name)
	return c != nil && c.running && !c.paused
}
