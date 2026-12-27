package runtime

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"go.uber.org/zap"
)

// The DNS probe of Docker's default bridge.
const (
	bridgeDNSEvery   = 30 * time.Minute // how often the resolvers are read again, for a host whose DNS changed
	bridgeDNSTimeout = 20 * time.Second
)

// dnsFrom opens DNS (port 53) from one source to one resolver only.
type dnsFrom struct {
	source   netip.Prefix
	resolver netip.Addr
}

// bridgeDNS returns what DNS the default bridge needs besides dns, the resolvers every source may ask: each IPv4
// subnet of Docker's default bridge with each resolver its containers ask that dns does not hold.
//
// The build steps of the stack's own images (`docker compose up --build`, an upgrade) run on the default bridge, where
// Docker gives each container the host's resolvers, but where the host's /etc/resolv.conf names only systemd-resolved's
// stub (127.0.0.53), the stub's upstream servers (/run/systemd/resolve/resolv.conf). Those are not in the deployer's
// own resolv.conf: on a user-defined network its DNS goes through Docker's embedded resolver to the stub, which
// parseResolvConf leaves out. Where they are private (a cloud's VPC resolver, a home router, a VM's gateway) the
// firewall dropped the build's DNS, and the build hung. A one-shot probe on the default bridge reads them from the
// resolv.conf Docker gives it, at most every bridgeDNSEvery. Only the default bridge gets them: modules keep the rules
// they had. A probe that fails is logged once and tried again at the next apply, with what the last one read.
// The caller holds fwMu.
func (h *Host) bridgeDNS(ctx context.Context, dns []netip.Addr) []dnsFrom {
	if h.bridgeAt.IsZero() || time.Since(h.bridgeAt) >= bridgeDNSEvery {
		subs, resolvers, err := h.probeBridgeDNS(ctx)
		switch {
		case err != nil && !h.bridgeFailing:
			h.bridgeFailing = true
			h.log.Warn("cannot read the resolvers of Docker's default bridge; its DNS stays as it was (the next "+
				"firewall check tries again)", zap.Error(err))
		case err == nil:
			if h.bridgeFailing || !slices.Equal(resolvers, h.bridgeResolvers) {
				h.log.Info("read the resolvers of Docker's default bridge", zap.Stringers("resolvers", resolvers))
			}
			h.bridgeSubs, h.bridgeResolvers, h.bridgeAt, h.bridgeFailing = subs, resolvers, time.Now(), false
		}
	}
	var out []dnsFrom
	for _, s := range h.bridgeSubs {
		for _, r := range h.bridgeResolvers {
			if !slices.Contains(dns, r) {
				out = append(out, dnsFrom{source: s, resolver: r})
			}
		}
	}
	return out
}

// probeBridgeDNS returns the IPv4 subnets of Docker's default bridge and the IPv4 resolvers Docker gives its
// containers; nothing for a daemon without a default bridge.
func (h *Host) probeBridgeDNS(ctx context.Context) ([]netip.Prefix, []netip.Addr, error) {
	res, err := h.docker.NetworkInspect(ctx, network.NetworkBridge, client.NetworkInspectOptions{})
	if cerrdefs.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("inspect the default bridge: %w", err)
	}
	var subs []netip.Prefix
	for _, c := range res.Network.IPAM.Config {
		if s := c.Subnet.Masked(); s.IsValid() && s.Addr().Is4() && !slices.Contains(subs, s) {
			subs = append(subs, s)
		}
	}
	if len(subs) == 0 {
		return nil, nil, nil
	}
	image := h.helperImage(ctx)
	if image == "" {
		return nil, nil, fmt.Errorf("no image for the DNS probe")
	}
	name := "fh-dns-probe-" + h.stackID() + "-" + strings.ToLower(rand.Text()[:8])
	out, err := h.runHelper(ctx, "the DNS probe", dnsProbeBox(name, image, h.stackID()), bridgeDNSTimeout)
	if err != nil {
		return nil, nil, err
	}
	return subs, parseResolvConf([]byte(out)), nil
}
