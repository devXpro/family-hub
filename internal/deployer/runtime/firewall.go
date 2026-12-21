package runtime

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"go.uber.org/zap"
)

const firewallTimeout = 60 * time.Second

// fwIface is a bridge whose packets must come from its subnet: one that comes in on it with another source is
// forged, as a build step with NET_RAW can do.
type fwIface struct {
	name   string
	subnet netip.Prefix
}

// firewallArgs are the helper's arguments: every source with the drop rules, the bridges with their subnets, the
// resolvers DNS goes to from every source, and the ones DNS goes to from one source only (the default bridge's).
func firewallArgs(sources []netip.Prefix, ifaces []fwIface, dns []netip.Addr, from []dnsFrom) []string {
	args := []string{"apply"}
	for _, s := range sources {
		args = append(args, "--source", s.String())
	}
	for _, i := range ifaces {
		args = append(args, "--iface", i.name+"="+i.subnet.String())
	}
	for _, d := range dns {
		args = append(args, "--dns", d.String())
	}
	for _, f := range from {
		args = append(args, "--dns-from", f.source.String()+"="+f.resolver.String())
	}
	return args
}

// firewallInputs collects what the firewall covers:
//   - sources: the module pool, the subnets of this stack's networks that lie outside it (a network made before
//     FD_SUBNET_POOL changed: adopt refuses it, but its containers may still run), and Docker's default
//     bridge, IPv4 and IPv6, where the build steps of Docker's own builder run;
//   - interfaces: the bridges of the default bridge and of this stack's networks, with their subnets. Sandbox
//     networks come and go with a job; their containers have no capabilities and their subnets are the pool's.
//
// The order is fixed, so the same networks give the same arguments.
func (h *Host) firewallInputs(ctx context.Context) ([]netip.Prefix, []fwIface, error) {
	var extra []netip.Prefix
	var ifaces []fwIface
	add := func(n network.Network) {
		name := bridgeName(n)
		for _, c := range n.IPAM.Config {
			sub := c.Subnet.Masked()
			if !sub.IsValid() {
				continue
			}
			if !h.inPool(sub) && !slices.Contains(extra, sub) {
				extra = append(extra, sub)
			}
			if name != "" {
				ifaces = append(ifaces, fwIface{name: name, subnet: sub})
			}
		}
	}
	res, err := h.docker.NetworkInspect(ctx, "bridge", client.NetworkInspectOptions{})
	switch {
	case cerrdefs.IsNotFound(err): // a daemon without a default bridge
	case err != nil:
		return nil, nil, fmt.Errorf("inspect the default bridge: %w", err)
	default:
		add(res.Network.Network)
	}
	nets, err := h.docker.NetworkList(ctx, client.NetworkListOptions{
		Filters: make(client.Filters).Add("label", LabelStack+"="+h.stackID()),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list networks: %w", err)
	}
	for _, n := range nets.Items {
		if n.Labels[LabelSandbox] == "" {
			add(n.Network)
		}
	}
	// The build network carries no stack id when the module builder made it first.
	build, err := h.docker.NetworkInspect(ctx, h.cfg.BuildNetwork, client.NetworkInspectOptions{})
	switch {
	case cerrdefs.IsNotFound(err):
	case err != nil:
		return nil, nil, fmt.Errorf("inspect the build network: %w", err)
	case builderMade(build.Network.Network):
		add(build.Network.Network)
	}
	slices.SortFunc(extra, comparePrefix)
	slices.SortFunc(ifaces, func(a, b fwIface) int {
		return cmp.Or(strings.Compare(a.name, b.name), comparePrefix(a.subnet, b.subnet))
	})
	return append([]netip.Prefix{h.cfg.SubnetPool}, extra...), slices.Compact(ifaces), nil
}

// bridgeName is the Linux bridge of a Docker bridge network: the name it was made with (docker0 for the default
// bridge), or else br- and the first 12 characters of its id.
func bridgeName(n network.Network) string {
	if name := n.Options["com.docker.network.bridge.name"]; name != "" {
		return name
	}
	if (n.Driver != "" && n.Driver != "bridge") || len(n.ID) < 12 {
		return ""
	}
	return "br-" + n.ID[:12]
}

func comparePrefix(a, b netip.Prefix) int {
	return cmp.Or(a.Addr().Compare(b.Addr()), cmp.Compare(a.Bits(), b.Bits()))
}

// applyFirewall runs deploy/firewall/fh-firewall.sh in a one-shot helper container with the host's network and
// NET_ADMIN. The helper writes only what is not in place and says what it found missing or
// changed. At the deployer's start a missing firewall is expected, since a reboot drops the rules. On a recheck
// (the supervisor's, every minute) a part that went missing, or one that changed while the inputs stayed the same,
// means that something on the host flushed or rewrote it: that is a warning, and it is applied again.
func (h *Host) applyFirewall(ctx context.Context, recheck bool) error {
	h.fwMu.Lock()
	defer h.fwMu.Unlock()
	sources, ifaces, err := h.firewallInputs(ctx)
	if err != nil {
		return err
	}
	dns := h.selfInfo().DNS
	workers := h.workerArgs(ctx)
	args := append(firewallArgs(sources, ifaces, dns, h.bridgeDNS(ctx, dns)), workers...)
	if h.tunnelsActive() {
		args = append(args, "--tun") // FAMILY-HUB jumps to FAMILY-HUB-TUN (tunnels.go)
	}
	out, err := h.runFirewall(ctx, args)
	if err != nil {
		return err
	}
	r := parseFirewall(out)
	same := slices.Equal(args, h.fwArgs)
	h.fwArgs, h.fwWorkers = args, workers
	h.bridged.Store(r.bridged == "on")
	fields := []zap.Field{zap.Strings("missing", r.missing), zap.Strings("changed", r.changed), zap.Strings("notes", r.notes)}
	switch {
	case recheck && (len(r.missing) > 0 || same && len(r.changed) > 0):
		h.log.Warn("the firewall had been removed or changed on the host, and is applied again: "+r.summary, fields...)
	case len(r.missing)+len(r.changed)+len(r.notes) > 0:
		h.log.Info(r.summary, fields...)
	default:
		h.log.Debug(r.summary)
	}
	return nil
}

// fwReport is what one run of the helper said.
type fwReport struct {
	missing, changed, notes []string
	bridged                 string // "on" when bridged traffic passes iptables (the workers' rules need it), else "off"
	summary                 string // its last line: "fh-firewall: in place …" or "fh-firewall: applied …"
}

// parseFirewall reads the helper's report: "fh-firewall: missing: …", "changed: …", "note: …" and "bridged: …"
// lines, then the summary.
func parseFirewall(out string) fwReport {
	var r fwReport
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, "fh-firewall: ")
		if !ok {
			continue
		}
		if what, ok := strings.CutPrefix(rest, "missing: "); ok {
			r.missing = append(r.missing, what)
		} else if what, ok := strings.CutPrefix(rest, "changed: "); ok {
			r.changed = append(r.changed, what)
		} else if what, ok := strings.CutPrefix(rest, "note: "); ok {
			r.notes = append(r.notes, what)
		} else if what, ok := strings.CutPrefix(rest, "bridged: "); ok {
			r.bridged = what
		} else {
			r.summary = line
		}
	}
	return r
}

// bridgeFiltered reports whether the last apply found bridged traffic passing iptables: without it the workers'
// rules see nothing of a worker's traffic inside its module's network.
func (h *Host) bridgeFiltered() bool { return h.bridged.Load() }

// lastWorkerArgs are the --worker arguments of the last apply that succeeded.
func (h *Host) lastWorkerArgs() []string {
	h.fwMu.Lock()
	defer h.fwMu.Unlock()
	return h.fwWorkers
}

// ownImage is the image the firewall helper runs from when FD_FIREWALL_IMAGE is empty: the deployer's own, by the id
// its container was created from. On the containerd image store every build of the deployer's image makes a new
// image index around the same platform manifest, so `docker compose up -d --build` of an unchanged deployer keeps its
// container while that id is gone. Then the image is taken by the name the container was created from, or every
// re-apply would fail and pause the modules (fwdown.go).
func (h *Host) ownImage(ctx context.Context) string {
	s := h.selfInfo()
	if s.ImageRef == "" || s.ImageRef == s.Image {
		return s.Image
	}
	if _, err := h.docker.ImageInspect(ctx, s.Image); !cerrdefs.IsNotFound(err) {
		return s.Image
	}
	h.warnOwnImage.Do(func() {
		h.log.Warn("the deployer's own image id is gone (its image was built again); the firewall helper runs from "+
			"the image's name until the deployer's container is created again", zap.String("image", s.ImageRef))
	})
	return s.ImageRef
}

// helperImage is the image the runtime's own helpers (the firewall's, the DNS probe) run from.
func (h *Host) helperImage(ctx context.Context) string {
	if h.cfg.FirewallImage != "" {
		return h.cfg.FirewallImage
	}
	return h.ownImage(ctx)
}

// runFirewall runs the helper with args and returns its output. The output is the script's own, never a secret.
func (h *Host) runFirewall(ctx context.Context, args []string) (string, error) {
	image := h.helperImage(ctx)
	if image == "" {
		return "", fmt.Errorf("no image for the firewall helper")
	}
	name := "fh-firewall-" + h.stackID() + "-" + strings.ToLower(rand.Text()[:8])
	return h.runHelper(ctx, "the firewall helper", firewallBox(name, image, h.stackID(), args), firewallTimeout)
}

// runHelper runs a one-shot container of the runtime's own (what names it in errors), waits for it at most timeout,
// removes it and returns its output; an exit code other than 0 is an error that quotes the output's end.
func (h *Host) runHelper(ctx context.Context, what string, box client.ContainerCreateOptions,
	timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	created, err := h.docker.ContainerCreate(ctx, box)
	if err != nil {
		return "", fmt.Errorf("create %s: %w", what, err)
	}
	defer func() {
		rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer rcancel()
		_, _ = h.docker.ContainerRemove(rctx, created.ID, client.ContainerRemoveOptions{Force: true})
	}()
	wait := h.docker.ContainerWait(ctx, created.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := h.docker.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		return "", fmt.Errorf("start %s: %w", what, err)
	}
	var code int64
	select {
	case res := <-wait.Result:
		code = res.StatusCode
	case err := <-wait.Error:
		return "", fmt.Errorf("wait for %s: %w", what, err)
	case <-ctx.Done():
		return "", fmt.Errorf("%s did not finish: %w", what, ctx.Err())
	}
	out := h.containerOutput(ctx, created.ID)
	if code != 0 {
		return out, fmt.Errorf("%s failed with code %d: %s", what, code, lastLines(out, 5))
	}
	return out, nil
}

// containerOutput returns the output of a helper container the runtime itself runs; never a module's.
func (h *Host) containerOutput(ctx context.Context, id string) string {
	logs, err := h.docker.ContainerLogs(ctx, id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Tail: "50"})
	if err != nil {
		return ""
	}
	defer func() { _ = logs.Close() }()
	var out bytes.Buffer
	_, _ = stdcopy.StdCopy(&out, &out, logs)
	return out.String()
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "; ")
}
