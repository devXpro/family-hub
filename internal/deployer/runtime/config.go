package runtime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// DefaultSubnetPool is FD_SUBNET_POOL's default: every module network gets a /24 of it.
var DefaultSubnetPool = netip.MustParsePrefix("10.231.0.0/16")

// FirewallCommand is where the firewall script (deploy/firewall/fh-firewall.sh) lives in the helper's image: the
// deployer's own image in the stack, an image built from deploy/firewall in tests.
const FirewallCommand = "/usr/local/bin/fh-firewall"

// Timeouts of docs/SECURITY.md §5.
const (
	StopGrace     = 30 * time.Second // a container's SIGTERM grace
	HealthTimeout = 60 * time.Second // a started module must answer its health check within it
	// DBReadyTimeout bounds the wait for a started database to accept connections, before its module starts: a first
	// start initializes it first, a minute or more on a slow CPU.
	DBReadyTimeout = 3 * time.Minute
)

// Config of the runtime.
type Config struct {
	// StackDir is the stack folder as this process sees it (FD_STACK_DIR, /stack in the stack).
	StackDir string
	// StackMount is the stack folder's path inside the deployer's container, the destination of its bind mount;
	// StackDir when empty. Tests run the runtime outside the container that stands in for the deployer.
	StackMount string
	// Issuer is the hub's public URL (FD_HUB_ISSUER), the modules' $HUB_ISSUER. Start and Swap refuse without it.
	Issuer string
	// SubnetPool holds the module networks, a /24 each (FD_SUBNET_POOL); DefaultSubnetPool when invalid.
	SubnetPool netip.Prefix
	// Hub is the hub's container (FD_HUB_CONTAINER, fh-hub in the stack), joined to every fh-mod-<id> network.
	// Without it the runtime skips the join and warns.
	Hub string
	// Self is the deployer's own container; found through /proc/self/mountinfo and the host name when empty.
	Self string
	// FirewallImage runs the firewall helper (FD_FIREWALL_IMAGE); the deployer's own image when empty.
	FirewallImage string
	// DNS are the resolvers the firewall keeps open (FD_DNS); read from the deployer's resolv.conf when empty.
	DNS []netip.Addr
	// Dial reaches the containers of a network the deployer joined; a plain dialer when nil. Tests on a Mac,
	// where no container address is reachable, dial through the container that stands in for the deployer.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// SuperviseEvery is how often the supervisor checks the hub's networks and restarts crashed containers;
	// 10 s when zero, never when negative.
	SuperviseEvery time.Duration
	// FirewallEvery is how often the supervisor applies the firewall again (docs/SECURITY.md §5); 60 s
	// when zero, never when negative.
	FirewallEvery time.Duration
	// BuildNetwork is the network module builds run on (FD_BUILD_NETWORK); BuildNetwork when empty.
	BuildNetwork string
	// HealthTimeout bounds the wait for a started module's health check; HealthTimeout when zero. Tests shorten it.
	HealthTimeout time.Duration
	// DBReadyTimeout bounds the wait for a started database to accept connections; DBReadyTimeout when zero. Tests
	// shorten it.
	DBReadyTimeout time.Duration
	// Tunnels configures the hub's WireGuard tunnels (tunnels.go).
	Tunnels TunnelOptions
}

func (c Config) withDefaults() (Config, error) {
	if !filepath.IsAbs(c.StackDir) {
		return c, fmt.Errorf("runtime: the stack folder %q is not absolute", c.StackDir)
	}
	c.StackDir = filepath.Clean(c.StackDir)
	if c.StackMount == "" {
		c.StackMount = c.StackDir
	}
	if !filepath.IsAbs(c.StackMount) {
		return c, fmt.Errorf("runtime: the stack mount %q is not absolute", c.StackMount)
	}
	if !c.SubnetPool.IsValid() {
		c.SubnetPool = DefaultSubnetPool
	}
	if err := validPool(c.SubnetPool); err != nil {
		return c, err
	}
	if c.Dial == nil {
		d := &net.Dialer{Timeout: 5 * time.Second}
		c.Dial = d.DialContext
	}
	if c.SuperviseEvery == 0 {
		c.SuperviseEvery = 10 * time.Second
	}
	if c.FirewallEvery == 0 {
		c.FirewallEvery = time.Minute
	}
	if c.HealthTimeout <= 0 {
		c.HealthTimeout = HealthTimeout
	}
	if c.DBReadyTimeout <= 0 {
		c.DBReadyTimeout = DBReadyTimeout
	}
	if c.BuildNetwork == "" {
		c.BuildNetwork = BuildNetwork
	}
	if !reBuildNetwork.MatchString(c.BuildNetwork) || strings.HasPrefix(c.BuildNetwork, "fh-mod-") ||
		strings.HasPrefix(c.BuildNetwork, "fh-sbx-") {
		return c, fmt.Errorf("runtime: the build network %q must be fh-<name>, and not a module's or a sandbox's", c.BuildNetwork)
	}
	return c, nil
}

// reBuildNetwork is a network name that runtime.json accepts.
var reBuildNetwork = regexp.MustCompile(`^fh-[a-z0-9][a-z0-9-]{0,40}$`)

func validPool(p netip.Prefix) error {
	switch {
	case !p.Addr().Is4():
		return errors.New("runtime: the subnet pool must be IPv4")
	case p.Bits() < 8 || p.Bits() > 24:
		return fmt.Errorf("runtime: the subnet pool %s must be a /8 to a /24", p)
	case p.Masked() != p:
		return fmt.Errorf("runtime: the subnet pool %s has host bits set", p)
	}
	return nil
}

// ParseDNS parses a comma-separated list of IPv4 resolvers, as FD_DNS holds it.
func ParseDNS(list []string) ([]netip.Addr, error) {
	var out []netip.Addr
	for _, s := range list {
		if s == "" {
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil || !a.Is4() {
			return nil, fmt.Errorf("runtime: %q is not an IPv4 resolver", s)
		}
		out = append(out, a)
	}
	return out, nil
}
