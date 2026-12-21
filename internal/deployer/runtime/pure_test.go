package runtime

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/pkg/contract"
)

func TestNames(t *testing.T) {
	assert.Equal(t, "fh-mod-school", MainName("school"))
	assert.Equal(t, "fh-mod-school", NetworkName("school"))
	assert.Equal(t, "fh-mod-school-db", DBNetworkName("school"))
	assert.Equal(t, "fh-mod-school_worker", ProcessName("school", "worker"))
	assert.Equal(t, "fh-mod-school.db", DBName("school"))
	// A process called "db" and a module called "x-db" never take another container's name.
	assert.NotEqual(t, DBName("x"), ProcessName("x", "db"))
	assert.NotEqual(t, DBName("x"), MainName("x-db"))
	assert.NotEqual(t, ProcessName("a", "b-c"), ProcessName("a-b", "c"))
}

func TestParseUser(t *testing.T) {
	for _, tt := range []struct {
		in       string
		uid, gid int
		ok       bool
	}{
		{"65532", 65532, 65532, true},
		{"65532:65532", 65532, 65532, true},
		{"1000:100", 1000, 100, true},
		{"1000:0", 1000, 0, true},
		{"0", 0, 0, false},
		{"0:0", 0, 0, false},
		{"", 0, 0, false},
		{"root", 0, 0, false},
		{"nobody:nogroup", 0, 0, false},
		{"1000:staff", 0, 0, false},
		{"-1", 0, 0, false},
		{"99999999999", 0, 0, false},
	} {
		u, err := parseUser(tt.in)
		if !tt.ok {
			assert.Error(t, err, tt.in)
			continue
		}
		require.NoError(t, err, tt.in)
		assert.Equal(t, user{UID: tt.uid, GID: tt.gid, Spec: tt.in}, u)
	}
}

func TestParseResolvConf(t *testing.T) {
	addrs := func(ss ...string) []netip.Addr {
		var out []netip.Addr
		for _, s := range ss {
			out = append(out, netip.MustParseAddr(s))
		}
		return out
	}
	for _, tt := range []struct {
		name, conf string
		want       []netip.Addr
	}{
		{"docker's comment, host and plain", "nameserver 127.0.0.11\noptions ndots:0\n\n# ExtServers: [host(192.168.65.7) 10.0.0.2]\n",
			addrs("192.168.65.7", "10.0.0.2")},
		{"a loopback upstream counts for nothing", "nameserver 127.0.0.11\n# ExtServers: [host(127.0.0.53)]\n", nil},
		{"plain nameservers without the comment", "nameserver 1.1.1.1\nnameserver 127.0.0.11\nnameserver ::1\nnameserver fd00::1\nnameserver 8.8.8.8\n",
			addrs("1.1.1.1", "8.8.8.8")},
		{"duplicates once", "# ExtServers: [10.0.0.2 host(10.0.0.2)]\n", addrs("10.0.0.2")},
		{"garbage", "nameserver\n# ExtServers: [nope]\nsearch x\n", nil},
		{"empty", "", nil},
	} {
		assert.Equal(t, tt.want, parseResolvConf([]byte(tt.conf)), tt.name)
	}
}

func TestOwnContainerID(t *testing.T) {
	id := "ab46e49dd6c6870e03450b4044546c900772b10f938f93f54b1ee30a9d3b0ba7"
	mi := "263 253 254:1 /docker/containers/" + id + "/hostname /etc/hostname ro,relatime - ext4 /dev/vda1 rw\n"
	assert.Equal(t, id, ownContainerID([]byte(mi), "custom-host"))
	mi = "1 2 3:4 /var/lib/docker/containers/" + id + "/resolv.conf /etc/resolv.conf rw - ext4 /dev/sda1 rw\n"
	assert.Equal(t, id, ownContainerID([]byte(mi), ""))
	assert.Equal(t, "ab46e49dd6c6", ownContainerID(nil, "ab46e49dd6c6"), "Docker's default host name")
	assert.Empty(t, ownContainerID(nil, "my-mac.local"), "not in a container")
	assert.Empty(t, ownContainerID([]byte("1 2 3:4 / / rw - ext4 /dev/sda1 rw\n"), ""))
}

func TestModuleLimits(t *testing.T) {
	l, err := moduleLimits(contract.Limits{})
	require.NoError(t, err)
	assert.Equal(t, limits{memory: 512 << 20, nanoCPUs: 1e9, pids: 256}, l, "the defaults of §5.8")
	l, err = moduleLimits(contract.Limits{Memory: "1200m", CPUs: 2, PIDs: 512})
	require.NoError(t, err)
	assert.Equal(t, limits{memory: 1200 << 20, nanoCPUs: 2e9, pids: 512}, l)
	for _, bad := range []contract.Limits{{Memory: "3g"}, {Memory: "lots"}, {CPUs: 2.5}, {CPUs: -1}, {PIDs: 1025}, {PIDs: -1}} {
		_, err := moduleLimits(bad)
		assert.Error(t, err, "%+v is above the caps", bad)
	}
}

func TestFirewallArgs(t *testing.T) {
	got := firewallArgs([]netip.Prefix{DefaultSubnetPool, netip.MustParsePrefix("172.17.0.0/16"), netip.MustParsePrefix("fdec::/64")},
		[]fwIface{{name: "docker0", subnet: netip.MustParsePrefix("172.17.0.0/16")}, {name: "br-0123456789ab", subnet: netip.MustParsePrefix("10.231.0.0/24")}},
		[]netip.Addr{netip.MustParseAddr("192.168.65.7")}, nil)
	assert.Equal(t, []string{"apply", "--source", "10.231.0.0/16", "--source", "172.17.0.0/16", "--source", "fdec::/64",
		"--iface", "docker0=172.17.0.0/16", "--iface", "br-0123456789ab=10.231.0.0/24", "--dns", "192.168.65.7"}, got)

	// The default bridge's own resolvers come last, each for its source.
	got = firewallArgs([]netip.Prefix{DefaultSubnetPool, netip.MustParsePrefix("172.17.0.0/16")}, nil, nil,
		[]dnsFrom{{source: netip.MustParsePrefix("172.17.0.0/16"), resolver: netip.MustParseAddr("192.168.5.2")}})
	assert.Equal(t, []string{"apply", "--source", "10.231.0.0/16", "--source", "172.17.0.0/16",
		"--dns-from", "172.17.0.0/16=192.168.5.2"}, got)
}

func TestParseFirewall(t *testing.T) {
	r := parseFirewall("fh-firewall: missing: the IPv4 chain FAMILY-HUB\n" +
		"fh-firewall: changed: the IPv6 jump from INPUT to FAMILY-HUB-INPUT was not its first rule\n" +
		"fh-firewall: note: no source has IPv6 any more: the IPv6 rules are removed\n" +
		"something else\n" +
		"fh-firewall: applied (iptables-nft) for 10.231.0.0/16\n")
	assert.Equal(t, fwReport{
		missing: []string{"the IPv4 chain FAMILY-HUB"},
		changed: []string{"the IPv6 jump from INPUT to FAMILY-HUB-INPUT was not its first rule"},
		notes:   []string{"no source has IPv6 any more: the IPv6 rules are removed"},
		summary: "fh-firewall: applied (iptables-nft) for 10.231.0.0/16",
	}, r)
	assert.Equal(t, fwReport{summary: "fh-firewall: in place (iptables-nft) for 10.231.0.0/16"},
		parseFirewall("fh-firewall: in place (iptables-nft) for 10.231.0.0/16\n"))
}

func TestBridgeName(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	assert.Equal(t, "br-0123456789ab", bridgeName(network.Network{ID: id, Driver: "bridge"}), "Docker's default name")
	assert.Equal(t, "docker0", bridgeName(network.Network{ID: id, Driver: "bridge",
		Options: map[string]string{"com.docker.network.bridge.name": "docker0"}}))
	assert.Empty(t, bridgeName(network.Network{ID: id, Driver: "macvlan"}), "not a bridge")
}

func TestConfig(t *testing.T) {
	c, err := Config{StackDir: "/stack/"}.withDefaults()
	require.NoError(t, err)
	assert.Equal(t, "/stack", c.StackDir)
	assert.Equal(t, "/stack", c.StackMount)
	assert.Equal(t, DefaultSubnetPool, c.SubnetPool)
	assert.Equal(t, HealthTimeout, c.HealthTimeout)
	assert.Equal(t, time.Minute, c.FirewallEvery, "decision 4: the firewall is applied again every 60 s")
	assert.Equal(t, BuildNetwork, c.BuildNetwork)
	assert.Equal(t, build.DefaultNetwork, BuildNetwork, "unset, FD_BUILD_NETWORK means one network for the runtime and the module builder")
	assert.NotNil(t, c.Dial)
	for _, bad := range []Config{
		{StackDir: "stack"},
		{StackDir: "/stack", StackMount: "stack"},
		{StackDir: "/stack", SubnetPool: netip.MustParsePrefix("fd00::/64")},
		{StackDir: "/stack", SubnetPool: netip.MustParsePrefix("10.0.0.0/7")},
		{StackDir: "/stack", SubnetPool: netip.MustParsePrefix("10.231.0.0/25")},
		{StackDir: "/stack", SubnetPool: netip.MustParsePrefix("10.231.1.0/16")},
		{StackDir: "/stack", BuildNetwork: "build"},
		{StackDir: "/stack", BuildNetwork: "fh-mod-build"},
		{StackDir: "/stack", BuildNetwork: "fh-sbx-build"},
		{StackDir: "/stack", BuildNetwork: "fh-Build"},
	} {
		_, err := bad.withDefaults()
		assert.Error(t, err, "%+v", bad)
	}
	dns, err := ParseDNS([]string{"192.168.65.7", "", "10.0.0.2"})
	require.NoError(t, err)
	assert.Len(t, dns, 2)
	for _, bad := range [][]string{{"nope"}, {"fd00::1"}} {
		_, err := ParseDNS(bad)
		assert.Error(t, err, "%v", bad)
	}
}

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "deployer", StoreFile)
	s := newStore(path)
	stack, err := s.Stack(false)
	require.NoError(t, err)
	assert.Empty(t, stack, "no id until something is made")
	_, err = os.Stat(path)
	assert.True(t, os.IsNotExist(err))

	stack, err = s.Stack(true)
	require.NoError(t, err)
	assert.Regexp(t, `^[a-z2-7]{12}$`, stack)
	require.NoError(t, s.SetSubnet("fh-mod-a", netip.MustParsePrefix("10.231.0.0/24")))
	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())

	again := newStore(path)
	got, err := again.Stack(true)
	require.NoError(t, err)
	assert.Equal(t, stack, got, "the id survives a restart")
	subnets, err := again.Subnets()
	require.NoError(t, err)
	assert.Equal(t, map[string]netip.Prefix{"fh-mod-a": netip.MustParsePrefix("10.231.0.0/24")}, subnets)
	require.NoError(t, again.SetSubnet("fh-mod-a", netip.Prefix{}))
	subnets, err = newStore(path).Subnets()
	require.NoError(t, err)
	assert.Empty(t, subnets)

	for _, bad := range []string{
		`{`,
		`{"version":2,"stack":"","subnets":{}}`,
		`{"version":1,"stack":"UPPER","subnets":{}}`,
		`{"version":1,"stack":"","subnets":{"fh-mod-a":"nope"}}`,
		`{"version":1,"stack":"","subnets":{"other":"10.0.0.0/24"}}`,
		`{"version":1,"stack":"","subnets":{},"extra":1}`,
	} {
		require.NoError(t, os.WriteFile(path, []byte(bad), 0o600))
		_, err := newStore(path).Stack(false)
		assert.Error(t, err, "a damaged %s fails closed: %s", StoreFile, bad)
	}
}

func TestURLPassword(t *testing.T) {
	mongo, pg := dbKinds[contract.DatabaseMongo], dbKinds[contract.DatabasePostgres]
	p, err := urlPassword(mongo.url("s3cr3t-pw"), mongo)
	require.NoError(t, err)
	assert.Equal(t, "s3cr3t-pw", p)
	p, err = urlPassword(pg.url("other"), pg)
	require.NoError(t, err)
	assert.Equal(t, "other", p)
	for _, bad := range []string{pg.url("x"), "mongodb://root:x@db:27017/", "mongodb://hub@db:27017/", "::"} {
		_, err := urlPassword(bad, mongo)
		assert.Error(t, err, bad)
		assert.NotContains(t, err.Error(), "x@", "the error never shows the URL")
	}
	assert.Equal(t, "mongodb://hub:pw@db:27017/?authSource=admin", mongo.url("pw"), "no database name, authSource=admin")
	assert.Equal(t, "postgres://hub:pw@db:5432/hub?sslmode=disable", pg.url("pw"))
}
