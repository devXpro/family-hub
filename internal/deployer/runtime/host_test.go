package runtime

import (
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
)

func TestLocate(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.h.prepare(ctx))
	s := u.h.selfInfo()
	assert.Equal(t, u.d.byName(selfName).id, s.ID)
	assert.Equal(t, "sha256:deployer-image", s.Image, "the firewall helper runs from the deployer's own image")
	assert.Equal(t, "/srv/stack", s.HostStack, "the host path of the /stack mount")
	assert.Equal(t, []netip.Addr{netip.MustParseAddr("192.168.65.7")}, s.DNS)
	assert.Equal(t, "/srv/stack/data/hub/keys/identity.jwks", u.h.hostPath(fileJWKS))
	_, err := os.Stat(filepath.Join(u.stack, "data", "deployer", StoreFile))
	assert.NoError(t, err, "the stack's id is made")

	// FD_DNS wins over the resolv.conf.
	u2 := newUnit(t, func(c *Config) { c.DNS = []netip.Addr{netip.MustParseAddr("10.0.0.2")} })
	require.NoError(t, u2.h.prepare(ctx))
	assert.Equal(t, []netip.Addr{netip.MustParseAddr("10.0.0.2")}, u2.h.selfInfo().DNS)

	for name, breakIt := range map[string]func(u *uenv){
		"not in a container": func(u *uenv) { u.h.cfg.Self = "no-such-container" },
		"no stack mount":     func(u *uenv) { u.h.cfg.StackMount = "/elsewhere" },
		"another stack folder": func(u *uenv) {
			u.d.mu.Lock()
			delete(u.d.files[u.d.containerLocked(selfName).id], path.Join("/stack/data/deployer", StoreFile))
			u.d.mu.Unlock()
		},
	} {
		u := newUnit(t)
		breakIt(u)
		assert.Error(t, u.h.prepare(ctx), name)
	}
}

// On Linux a deployer that is not root could not give the files it mounts to the images' users, so it refuses to
// start anything instead of running modules that cannot read their own secrets.
func TestPrepareNeedsRootOnLinux(t *testing.T) {
	old := asRoot
	t.Cleanup(func() { asRoot = old })
	ctx := t.Context()

	asRoot = func() bool { return false }
	u := newUnit(t)
	u.h.needRoot = true
	err := u.h.prepare(ctx)
	require.ErrorContains(t, err, "must run as root")
	_, statErr := os.Stat(filepath.Join(u.stack, "data", "deployer", StoreFile))
	assert.True(t, os.IsNotExist(statErr), "nothing is made")

	asRoot = func() bool { return true }
	require.NoError(t, u.h.prepare(ctx), "root may")
}

func TestEnsureNetworkAllocatesFromThePool(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.h.prepare(ctx))
	u.d.addNetwork("someone-else", "10.231.1.0/24", nil, false)
	subnet := func(name string) netip.Prefix { return u.d.netByName(name).subnet }

	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-a", module: "a", role: roleNetModule}))
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-b", module: "b", role: roleNetModule}))
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-b-db", module: "b", role: roleNetDB, internal: true}))
	assert.Equal(t, "10.231.0.0/24", subnet("fh-mod-a").String())
	assert.Equal(t, "10.231.2.0/24", subnet("fh-mod-b").String(), "a /24 that Docker already uses is skipped")
	assert.Equal(t, "10.231.3.0/24", subnet("fh-mod-b-db").String())
	n := u.d.netByName("fh-mod-b-db")
	assert.True(t, n.opts.Internal)
	assert.Equal(t, map[string]string{LabelStack: u.h.stackID(), LabelModule: "b", LabelRole: roleNetDB}, n.opts.Labels)
	assert.False(t, *n.opts.EnableIPv6)

	// Ensuring again changes nothing; a move recreates the network with its recorded subnet.
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-a", module: "a", role: roleNetModule}))
	assert.Equal(t, 3, u.countCalls("network create"))
	u.d.mu.Lock()
	delete(u.d.networks, u.d.networkLocked("fh-mod-b").id)
	u.d.mu.Unlock()
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-b", module: "b", role: roleNetModule}))
	assert.Equal(t, "10.231.2.0/24", subnet("fh-mod-b").String(), "recorded in runtime.json")

	// A sandbox network holds its subnet only while it exists.
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-sbx-r1", module: "a", role: roleNetSandbox, internal: true, sandbox: "r1"}))
	assert.Equal(t, "10.231.4.0/24", subnet("fh-sbx-r1").String())
	recorded, err := u.h.store.Subnets()
	require.NoError(t, err)
	assert.NotContains(t, recorded, "fh-sbx-r1")
	require.NoError(t, u.h.removeNetwork(ctx, "fh-sbx-r1"))
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-c", module: "c", role: roleNetModule}))
	assert.Equal(t, "10.231.4.0/24", subnet("fh-mod-c").String(), "freed again")
}

func TestEnsureNetworkRefusesWhatIsNotItsOwn(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.h.prepare(ctx))
	u.d.addNetwork("fh-mod-x", "10.231.9.0/24", map[string]string{LabelModule: "x"}, false)
	err := u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-x", module: "x", role: roleNetModule})
	require.Error(t, err, "another stack's network")
	assert.Contains(t, err.Error(), "not this stack's")

	// Module "x" with a database owns fh-mod-x-db; a module called "x-db" may not take it as its own network.
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-y-db", module: "y", role: roleNetDB, internal: true}))
	err = u.h.ensureNetwork(ctx, netSpec{name: NetworkName("y-db"), module: "y-db", role: roleNetModule})
	require.Error(t, err)

	u.d.addNetwork("fh-mod-z", "10.231.8.0/24", map[string]string{LabelStack: "otherstack"}, false)
	assert.Error(t, u.h.removeNetwork(ctx, "fh-mod-z"), "never removes another stack's network")
	assert.NotNil(t, u.d.netByName("fh-mod-z"))
}

func TestPoolExhausted(t *testing.T) {
	u := newUnit(t, func(c *Config) { c.SubnetPool = netip.MustParsePrefix("10.231.0.0/23") })
	ctx := t.Context()
	require.NoError(t, u.h.prepare(ctx))
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-a", module: "a", role: roleNetModule}))
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-b", module: "b", role: roleNetModule}))
	err := u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-c", module: "c", role: roleNetModule})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no free /24")
}

func TestHubJoinsModuleNetworksOnly(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.h.prepare(ctx))
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-a", module: "a", role: roleNetModule}))
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-a-db", module: "a", role: roleNetDB, internal: true}))
	require.NoError(t, u.h.attachHub(ctx, "a"))
	hub := u.d.byName("fh-hub")
	require.Contains(t, hub.nets, "fh-mod-a")
	assert.Equal(t, gwLast, hub.nets["fh-mod-a"].GwPriority, "a module network never becomes the hub's default route")
	assert.NotContains(t, hub.nets, "fh-mod-a-db", "never the database network")
	require.NoError(t, u.h.attachHub(ctx, "a"))
	assert.Equal(t, 1, u.countCalls("connect fh-hub"), "joined once")

	require.NoError(t, u.h.detachHub(ctx, "fh-mod-a"))
	assert.NotContains(t, u.d.byName("fh-hub").nets, "fh-mod-a")
	require.NoError(t, u.h.detachHub(ctx, "fh-mod-a"), "taking it off twice is fine")

	noHub := newUnit(t, func(c *Config) { c.Hub = "" })
	require.NoError(t, noHub.h.attachHub(ctx, "a"), "without FD_HUB_CONTAINER the join is skipped")
	missing := newUnit(t, func(c *Config) { c.Hub = "fh-hub-not-yet" })
	require.NoError(t, missing.h.attachHub(ctx, "a"), "a hub that does not exist yet is joined later")
}

func TestJoinCountsAndLeaves(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.h.prepare(ctx))
	require.NoError(t, u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-a", module: "a", role: roleNetModule}))
	leave1, err := u.h.join(ctx, "fh-mod-a")
	require.NoError(t, err)
	leave2, err := u.h.join(ctx, "fh-mod-a")
	require.NoError(t, err)
	self := u.d.byName(selfName)
	assert.Equal(t, gwLast, self.nets["fh-mod-a"].GwPriority)
	leave1()
	assert.Contains(t, u.d.byName(selfName).nets, "fh-mod-a", "still used by the second wait")
	leave2()
	assert.NotContains(t, u.d.byName(selfName).nets, "fh-mod-a")
	assert.Equal(t, 1, u.countCalls("connect "+selfName))
}

func TestApplyFirewall(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.h.prepare(ctx))
	var helper *fakeContainer
	u.d.onStart = func(f *fakeDocker, c *fakeContainer) {
		if c.cfg.Labels[LabelRole] == RoleFirewall {
			copyC := *c
			helper = &copyC
			f.exit(c.name, 0)
		}
	}
	require.NoError(t, u.h.applyFirewall(ctx, false))
	require.NotNil(t, helper)
	assert.Equal(t, "sha256:deployer-image", helper.cfg.Image)
	assert.Equal(t, []string{FirewallCommand}, helper.cfg.Entrypoint)
	assert.Equal(t, []string{"apply", "--source", "10.231.0.0/16", "--source", "172.17.0.0/16",
		"--iface", "docker0=172.17.0.0/16", "--dns", "192.168.65.7"}, helper.cfg.Cmd,
		"the module pool and the default bridge, where build steps run, and the default bridge's interface")
	assert.Equal(t, network.NetworkHost, string(helper.host.NetworkMode))
	assert.Equal(t, []string{"NET_ADMIN", "NET_RAW"}, helper.host.CapAdd)
	assert.Nil(t, u.d.byName(helper.name), "the helper is removed")

	u.d.onStart = nil
	u.d.exitCode["fh-firewall-"] = 1
	u.d.output["fh-firewall-"] = "fh-firewall: Docker's DOCKER-USER chain was not found\n"
	err := u.h.applyFirewall(ctx, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "DOCKER-USER chain was not found")

	fw := newUnit(t, func(c *Config) { c.FirewallImage = "fh-firewall:dev" })
	fw.d.onStart = func(f *fakeDocker, c *fakeContainer) {
		helper = c
		f.exit(c.name, 0)
	}
	fw.d.addImage("fh-firewall:dev", "0")
	require.NoError(t, fw.h.prepare(ctx))
	require.NoError(t, fw.h.applyFirewall(ctx, false))
	assert.Equal(t, "fh-firewall:dev", helper.cfg.Image, "FD_FIREWALL_IMAGE wins")
}

// The firewall's inputs: the pool, Docker's default bridge with its IPv6 subnet, a network of the
// stack outside the pool, and the bridges of the stack's networks with their subnets; never a sandbox's, never
// another stack's.
func TestFirewallInputs(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	u.d.setBridge("bridge", "docker0", "fdec:be05:1d65::/64")
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	stack := u.h.stackID()
	ours := map[string]string{LabelStack: stack, LabelModule: "old", LabelRole: roleNetModule}
	u.d.addNetwork("fh-mod-old", "10.99.7.0/24", ours, false) // made before FD_SUBNET_POOL changed
	u.d.addNetwork("fh-sbx-run", "10.231.9.0/24", map[string]string{LabelStack: stack, LabelSandbox: "run",
		LabelModule: "a", LabelRole: roleNetSandbox}, true)
	u.d.addNetwork("fh-mod-else", "10.231.8.0/24", map[string]string{LabelStack: "otherstack0000"}, false)
	u.d.setBridge("fh-mod-old", "br-old", "")

	sources, ifaces, err := u.h.firewallInputs(ctx)
	require.NoError(t, err)
	build := u.d.netByName(BuildNetwork)
	require.NotNil(t, build)
	assert.Equal(t, []netip.Prefix{DefaultSubnetPool, netip.MustParsePrefix("10.99.7.0/24"),
		netip.MustParsePrefix("172.17.0.0/16"), netip.MustParsePrefix("fdec:be05:1d65::/64")}, sources,
		"the pool first, then what lies outside it, the default bridge's IPv6 subnet included")
	assert.Equal(t, []fwIface{
		{name: "br-" + build.id[:12], subnet: build.subnet},
		{name: "br-old", subnet: netip.MustParsePrefix("10.99.7.0/24")},
		{name: "docker0", subnet: netip.MustParsePrefix("172.17.0.0/16")},
		{name: "docker0", subnet: netip.MustParsePrefix("fdec:be05:1d65::/64")},
	}, ifaces, "the bridges of the default bridge and of this stack's networks, the sandbox's aside")
	again, ifaces2, err := u.h.firewallInputs(ctx)
	require.NoError(t, err)
	assert.Equal(t, sources, again, "the same networks give the same arguments")
	assert.Equal(t, ifaces, ifaces2)
}

// The supervisor's recheck: at the start a missing firewall is only noted, since a reboot drops the rules;
// on a recheck it is a warning when a part went missing, or changed while the inputs stayed the same. A change that
// follows new networks is noted, and a firewall in place is quiet.
func TestRecheckFirewall(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	missing := "fh-firewall: missing: the IPv4 jump from INPUT to FAMILY-HUB-INPUT\nfh-firewall: applied (iptables-nft) for x\n"
	changed := "fh-firewall: changed: the rules of the IPv4 chain FAMILY-HUB\nfh-firewall: applied (iptables-nft) for x\n"
	quiet := "fh-firewall: in place (iptables-nft) for x\n"
	warnings := func() int { return len(u.logged(zapcore.WarnLevel)) }

	u.d.output["fh-firewall-"] = missing
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	assert.Zero(t, warnings(), "a missing firewall at the start is expected")
	assert.Contains(t, u.logged(zapcore.InfoLevel), "fh-firewall: applied (iptables-nft) for x")

	u.rt.recheckFirewall(ctx)
	require.Equal(t, 1, warnings(), "missing on a recheck: something on the host removed it")
	warn := u.logs.FilterLevelExact(zapcore.WarnLevel).All()[0]
	assert.Contains(t, warn.Message, "removed or changed on the host")
	assert.Equal(t, []any{"the IPv4 jump from INPUT to FAMILY-HUB-INPUT"}, warn.ContextMap()["missing"])

	u.d.output["fh-firewall-"] = changed
	u.rt.recheckFirewall(ctx)
	assert.Equal(t, 2, warnings(), "changed while the inputs stayed the same")

	u.d.addNetwork("fh-mod-new", "10.231.40.0/24", map[string]string{LabelStack: u.h.stackID(), LabelModule: "new",
		LabelRole: roleNetModule}, false)
	u.rt.recheckFirewall(ctx)
	assert.Equal(t, 2, warnings(), "a change that follows a new network is not a warning")

	u.d.output["fh-firewall-"] = quiet
	infos := len(u.logged(zapcore.InfoLevel))
	u.rt.recheckFirewall(ctx)
	assert.Equal(t, 2, warnings())
	assert.Len(t, u.logged(zapcore.InfoLevel), infos, "a firewall in place says nothing above debug")

	// The build network is made again when it is gone, before the firewall is applied.
	u.d.mu.Lock()
	delete(u.d.networks, u.d.networkLocked(BuildNetwork).id)
	u.d.mu.Unlock()
	u.rt.recheckFirewall(ctx)
	assert.NotNil(t, u.d.netByName(BuildNetwork))

	u.d.exitCode["fh-firewall-"] = 1
	u.rt.recheckFirewall(ctx)
	assert.Contains(t, u.logged(zapcore.ErrorLevel), "apply the firewall again; it is tried again in a minute",
		"a failed recheck is an error in the log, and the next one tries again")
}

// A network of this stack whose subnet lies outside the pool was made before FD_SUBNET_POOL changed: it is refused,
// never used.
func TestAdoptRefusesANetworkOutsideThePool(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.h.prepare(ctx))
	u.d.addNetwork("fh-mod-x", "10.99.7.0/24", map[string]string{LabelStack: u.h.stackID(), LabelModule: "x",
		LabelRole: roleNetModule}, false)
	err := u.h.ensureNetwork(ctx, netSpec{name: "fh-mod-x", module: "x", role: roleNetModule})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "outside FD_SUBNET_POOL 10.231.0.0/16")
	recorded, err := u.h.store.Subnets()
	require.NoError(t, err)
	assert.NotContains(t, recorded, "fh-mod-x")
}

// The build network (the module builder's BuildKit): a /24 of the pool, IPv4 only, recorded, kept by Reconcile, never the
// hub's; a network of that name that is not this stack's build network is refused.
func TestBuildNetwork(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	n := u.d.netByName(BuildNetwork)
	require.NotNil(t, n)
	assert.Equal(t, map[string]string{LabelStack: u.h.stackID(), LabelRole: roleNetBuild}, n.opts.Labels)
	assert.False(t, n.opts.Internal, "builds fetch base images and packages")
	assert.False(t, *n.opts.EnableIPv6, "IPv4 only")
	assert.True(t, DefaultSubnetPool.Contains(n.subnet.Addr()), "a /24 of the pool, so the firewall covers it")
	assert.Equal(t, 24, n.subnet.Bits())
	recorded, err := u.h.store.Subnets()
	require.NoError(t, err)
	assert.Equal(t, n.subnet, recorded[BuildNetwork], "recorded in runtime.json")

	require.NoError(t, u.rt.Reconcile(ctx, nil))
	assert.Equal(t, n.id, u.d.netByName(BuildNetwork).id, "Reconcile keeps it")
	assert.NotContains(t, u.d.byName("fh-hub").nets, BuildNetwork, "the hub never joins it")
	u.rt.joinHub(ctx)
	assert.NotContains(t, u.d.byName("fh-hub").nets, BuildNetwork)

	other := newUnit(t, func(c *Config) { c.BuildNetwork = "fh-build-b" })
	other.d.addNetwork("fh-build-b", "10.231.50.0/24", map[string]string{LabelStack: "otherstack0000", LabelRole: roleNetBuild}, false)
	err = other.rt.Reconcile(ctx, nil)
	require.Error(t, err, "another stack's build network is never used")
	assert.Contains(t, err.Error(), "FD_BUILD_NETWORK")

	// The module builder made it before the runtime did: a bridge with its own label and no stack id. It is
	// the build network while it has no IPv6 and lies in the pool, and the firewall covers its bridge.
	first := newUnit(t)
	first.d.addNetwork(BuildNetwork, "10.231.255.0/24", map[string]string{LabelRole: builderRole}, false)
	first.d.setBridge(BuildNetwork, "br-builder", "")
	require.NoError(t, first.rt.Reconcile(ctx, nil))
	recorded, err = first.h.store.Subnets()
	require.NoError(t, err)
	assert.Equal(t, netip.MustParsePrefix("10.231.255.0/24"), recorded[BuildNetwork])
	_, ifaces, err := first.h.firewallInputs(ctx)
	require.NoError(t, err)
	assert.Contains(t, ifaces, fwIface{name: "br-builder", subnet: netip.MustParsePrefix("10.231.255.0/24")})
	require.NoError(t, first.rt.Reconcile(ctx, nil))
	assert.NotNil(t, first.d.netByName(BuildNetwork), "and kept")

	for name, edit := range map[string]func(*uenv){
		"outside the pool": func(u *uenv) {
			u.d.addNetwork(BuildNetwork, "10.99.0.0/24", map[string]string{LabelRole: builderRole}, false)
		},
		"with IPv6": func(u *uenv) {
			u.d.addNetwork(BuildNetwork, "10.231.254.0/24", map[string]string{LabelRole: builderRole}, false)
			u.d.setBridge(BuildNetwork, "br-builder", "fd00:1::/64")
		},
		"internal": func(u *uenv) {
			u.d.addNetwork(BuildNetwork, "10.231.254.0/24", map[string]string{LabelRole: builderRole}, true)
		},
	} {
		u := newUnit(t)
		edit(u)
		assert.Error(t, u.rt.Reconcile(ctx, nil), name)
	}
}
