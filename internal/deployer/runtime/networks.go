package runtime

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"go.uber.org/zap"
)

// netSpec is a network the runtime wants to exist.
type netSpec struct {
	name     string
	module   string
	role     string // roleNetModule, roleNetDB or roleNetSandbox
	internal bool   // no route out: the database network and the sandbox
	sandbox  string // the sandbox run of a sandbox network
}

// moduleNetworks are the networks of a module: its own one and, with a managed database, the database's.
func moduleNetworks(id string, database bool) []netSpec {
	nets := []netSpec{{name: NetworkName(id), module: id, role: roleNetModule}}
	if database {
		nets = append(nets, netSpec{name: DBNetworkName(id), module: id, role: roleNetDB, internal: true})
	}
	return nets
}

// buildNet is the network module builds run on: a /24 of the pool with egress, IPv4 only, recorded in runtime.json
// and kept. The hub never joins it.
func (h *Host) buildNet() netSpec {
	return netSpec{name: h.cfg.BuildNetwork, role: roleNetBuild}
}

// builderRole is the role label internal/deployer/build gives the build network when the module builder made it
// before the runtime did. Such a network, without a stack id, is accepted as the build network as long as
// it is a bridge without IPv6 inside the pool.
const builderRole = "builder"

// builderMade tells whether got is the build network as the module builder makes it.
func builderMade(got network.Network) bool {
	return got.Labels[LabelStack] == "" && got.Labels[LabelRole] == builderRole && !got.Internal && !got.EnableIPv6 &&
		(got.Driver == "" || got.Driver == "bridge")
}

// gwLast keeps a network from becoming a container's default route: the hub and the deployer join module
// networks only to reach the modules on them.
const gwLast = -1

// ensureNetwork makes n exist as this stack's network, with a /24 of the pool. A network of that name that is not
// this stack's network of that module and role is an error, never reused: names like fh-mod-x-db could belong
// to a module "x-db". Module networks keep their subnet in runtime.json, so a move recreates them as they were;
// sandbox networks only hold theirs while they exist.
func (h *Host) ensureNetwork(ctx context.Context, n netSpec) error {
	h.netMu.Lock()
	defer h.netMu.Unlock()
	for attempt := 0; ; attempt++ {
		res, err := h.docker.NetworkInspect(ctx, n.name, client.NetworkInspectOptions{})
		if err == nil {
			return h.adopt(res.Network.Network, n)
		}
		if !cerrdefs.IsNotFound(err) {
			return fmt.Errorf("inspect network %s: %w", n.name, err)
		}
		sub, err := h.freeSubnet(ctx, n.name)
		if err != nil {
			return err
		}
		labels := map[string]string{LabelStack: h.stackID(), LabelRole: n.role}
		if n.module != "" {
			labels[LabelModule] = n.module
		}
		if n.sandbox != "" {
			labels[LabelSandbox] = n.sandbox
		}
		_, err = h.docker.NetworkCreate(ctx, n.name, client.NetworkCreateOptions{
			Driver:     "bridge",
			EnableIPv4: ptr(true),
			EnableIPv6: ptr(false),
			Internal:   n.internal,
			IPAM:       &network.IPAM{Driver: "default", Config: []network.IPAMConfig{{Subnet: sub}}},
			Labels:     labels,
		})
		switch {
		case err == nil:
			return h.remember(n, sub)
		case attempt >= 8:
			return fmt.Errorf("create network %s: %w", n.name, err)
		case strings.Contains(strings.ToLower(err.Error()), "overlap"):
			h.taken[sub] = true // someone else took it meanwhile; try the next one
		case cerrdefs.IsConflict(err):
			// created meanwhile: inspect it again
		default:
			return fmt.Errorf("create network %s: %w", n.name, err)
		}
	}
}

// adopt accepts an existing network when it is this stack's network n with a subnet of the pool, and records its
// subnet. A subnet outside the pool means FD_SUBNET_POOL was changed after the network was made: the hub refuses
// requests from the pool only, so such a network is refused rather than used.
func (h *Host) adopt(got network.Network, n netSpec) error {
	l := got.Labels
	ours := l[LabelStack] == h.stackID() && l[LabelModule] == n.module && l[LabelRole] == n.role && got.Internal == n.internal
	if n.role == roleNetBuild && builderMade(got) {
		ours = true // the module builder made it first
	}
	if !ours {
		if n.role == roleNetBuild {
			return fmt.Errorf("network %s exists but is not this stack's build network; remove it or set FD_BUILD_NETWORK", n.name)
		}
		return fmt.Errorf("network %s exists but is not this stack's %s network of module %s; remove it or rename the module",
			n.name, n.role, n.module)
	}
	for _, c := range got.IPAM.Config {
		if !c.Subnet.Addr().Is4() {
			continue
		}
		if !h.inPool(c.Subnet) {
			return fmt.Errorf("network %s has the subnet %s, outside FD_SUBNET_POOL %s: the pool was changed after the "+
				"network was made. Set the pool back, or remove the network (take the hub off it first) so it is made "+
				"again in the pool", n.name, c.Subnet, h.cfg.SubnetPool)
		}
		return h.remember(n, c.Subnet)
	}
	return nil
}

// inPool tells whether p lies inside the subnet pool.
func (h *Host) inPool(p netip.Prefix) bool {
	pool := h.cfg.SubnetPool
	return p.Addr().Is4() && p.Bits() >= pool.Bits() && pool.Contains(p.Addr())
}

func (h *Host) remember(n netSpec, sub netip.Prefix) error {
	if n.role == roleNetSandbox {
		h.transient[n.name] = sub
		return nil
	}
	return h.store.SetSubnet(n.name, sub)
}

// freeSubnet picks a /24 of the pool for the network name: the one recorded for it when it is still free, else
// the lowest one that no Docker network, no other record and no sandbox uses.
func (h *Host) freeSubnet(ctx context.Context, name string) (netip.Prefix, error) {
	res, err := h.docker.NetworkList(ctx, client.NetworkListOptions{})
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
	recorded, err := h.store.Subnets()
	if err != nil {
		return netip.Prefix{}, err
	}
	free := func(p netip.Prefix, owner string) bool {
		if h.taken[p] {
			return false
		}
		for _, u := range used {
			if u.Overlaps(p) {
				return false
			}
		}
		for other, r := range recorded {
			if other != owner && r.Overlaps(p) {
				return false
			}
		}
		for other, t := range h.transient {
			if other != owner && t.Overlaps(p) {
				return false
			}
		}
		return true
	}
	pool := h.cfg.SubnetPool
	if p, ok := recorded[name]; ok && pool.Contains(p.Addr()) && p.Bits() == 24 && free(p, name) {
		return p, nil
	}
	n := 1 << (24 - pool.Bits())
	base := pool.Addr().As4()
	for i := range n {
		a := base
		a[1] += byte((i >> 8) & 0xff)
		a[2] += byte(i & 0xff)
		p := netip.PrefixFrom(netip.AddrFrom4(a), 24)
		if pool.Contains(p.Addr()) && free(p, name) {
			return p, nil
		}
	}
	return netip.Prefix{}, fmt.Errorf("the subnet pool %s has no free /24 left", pool)
}

// removeNetwork disconnects everything from the network, removes it and forgets its subnet.
func (h *Host) removeNetwork(ctx context.Context, name string) error {
	h.netMu.Lock()
	defer h.netMu.Unlock()
	res, err := h.docker.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	switch {
	case cerrdefs.IsNotFound(err):
	case err != nil:
		return fmt.Errorf("inspect network %s: %w", name, err)
	default:
		if res.Network.Labels[LabelStack] != h.stackID() {
			return fmt.Errorf("network %s is not this stack's", name)
		}
		for id := range res.Network.Containers {
			if _, err := h.docker.NetworkDisconnect(ctx, name, client.NetworkDisconnectOptions{Container: id, Force: true}); err != nil &&
				!cerrdefs.IsNotFound(err) {
				return fmt.Errorf("disconnect %s from %s: %w", shortID(id), name, err)
			}
		}
		if _, err := h.docker.NetworkRemove(ctx, name, client.NetworkRemoveOptions{}); err != nil && !cerrdefs.IsNotFound(err) {
			return fmt.Errorf("remove network %s: %w", name, err)
		}
	}
	delete(h.transient, name)
	return h.store.SetSubnet(name, netip.Prefix{})
}

// attachHub joins the hub's container to the networks of the given modules, fh-mod-<id>; never to a database
// network. Without a hub configured, or before the hub's container exists, it only logs: the supervisor tries
// again.
func (h *Host) attachHub(ctx context.Context, modules ...string) error {
	if h.cfg.Hub == "" {
		h.warnNoHub.Do(func() {
			h.log.Warn("FD_HUB_CONTAINER is not set: the hub is not joined to the module networks")
		})
		return nil
	}
	res, err := h.docker.ContainerInspect(ctx, h.cfg.Hub, client.ContainerInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		h.log.Warn("the hub's container does not exist yet; it is joined to the module networks once it does",
			zap.String("hub", h.cfg.Hub))
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect the hub's container %s: %w", h.cfg.Hub, err)
	}
	have := map[string]bool{}
	if ns := res.Container.NetworkSettings; ns != nil {
		for name := range ns.Networks {
			have[name] = true
		}
	}
	for _, id := range modules {
		n := NetworkName(id)
		if have[n] {
			continue
		}
		_, err := h.docker.NetworkConnect(ctx, n, client.NetworkConnectOptions{
			Container: res.Container.ID, EndpointConfig: &network.EndpointSettings{GwPriority: gwLast},
		})
		if err != nil && !alreadyConnected(err) {
			return fmt.Errorf("join the hub to %s: %w", n, err)
		}
		h.log.Info("joined the hub to a module network", zap.String("network", n))
	}
	return nil
}

// detachHub takes the hub's container off a module network.
func (h *Host) detachHub(ctx context.Context, name string) error {
	if h.cfg.Hub == "" {
		return nil
	}
	_, err := h.docker.NetworkDisconnect(ctx, name, client.NetworkDisconnectOptions{Container: h.cfg.Hub, Force: true})
	if err != nil && !cerrdefs.IsNotFound(err) && !notConnected(err) {
		return fmt.Errorf("take the hub off %s: %w", name, err)
	}
	return nil
}

// join connects the deployer's own container to a network so it can reach the containers on it, and returns how
// to leave again. Joins are counted, so two waits on one network share the connection.
func (h *Host) join(ctx context.Context, name string) (func(), error) {
	h.joinMu.Lock()
	defer h.joinMu.Unlock()
	if h.joined[name] == 0 {
		_, err := h.docker.NetworkConnect(ctx, name, client.NetworkConnectOptions{
			Container: h.selfInfo().ID, EndpointConfig: &network.EndpointSettings{GwPriority: gwLast},
		})
		if err != nil && !alreadyConnected(err) {
			return nil, fmt.Errorf("join the deployer to %s: %w", name, err)
		}
	}
	h.joined[name]++
	leave := func() {
		h.joinMu.Lock()
		defer h.joinMu.Unlock()
		h.joined[name]--
		if h.joined[name] > 0 {
			return
		}
		delete(h.joined, name)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := h.docker.NetworkDisconnect(ctx, name, client.NetworkDisconnectOptions{Container: h.selfInfo().ID, Force: true}); err != nil &&
			!cerrdefs.IsNotFound(err) && !notConnected(err) {
			h.log.Warn("leave a network", zap.String("network", name), zap.Error(err))
		}
	}
	return leave, nil
}

func alreadyConnected(err error) bool {
	return err != nil && strings.Contains(err.Error(), "already exists")
}

func notConnected(err error) bool {
	return err != nil && strings.Contains(err.Error(), "is not connected")
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
