package main

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/runtime"
)

func TestRuntimeConfig(t *testing.T) {
	cfg, err := loadConfig(map[string]string{"FD_STACK_DIR": "/opt/family-hub"})
	require.NoError(t, err)
	rc, err := runtimeConfig(cfg.jobs(), map[string]string{})
	require.NoError(t, err)
	assert.Equal(t, runtime.Config{StackDir: "/opt/family-hub", SubnetPool: runtime.DefaultSubnetPool}, rc,
		"the stack folder of state.json, the default pool, and no hub: the join is skipped with a warning")

	rc, err = runtimeConfig(cfg.jobs(), map[string]string{
		"FD_HUB_ISSUER": "https://hub.example", "FD_HUB_CONTAINER": "fh-hub", "FD_SUBNET_POOL": "10.232.0.0/16",
		"FD_DNS": "192.168.65.7,10.0.0.2", "FD_FIREWALL_IMAGE": "fh-firewall:dev", "FD_SELF": "fh-deployer",
		"FD_BUILD_NETWORK": "fh-build-two", "FD_TUNNEL_IMAGE": "fh-tunnel:dev",
	})
	require.NoError(t, err)
	assert.Equal(t, runtime.Config{
		StackDir: "/opt/family-hub", Issuer: "https://hub.example", Hub: "fh-hub", Self: "fh-deployer",
		SubnetPool: netip.MustParsePrefix("10.232.0.0/16"), FirewallImage: "fh-firewall:dev",
		DNS:          []netip.Addr{netip.MustParseAddr("192.168.65.7"), netip.MustParseAddr("10.0.0.2")},
		BuildNetwork: "fh-build-two", Tunnels: runtime.TunnelOptions{Image: "fh-tunnel:dev"},
	}, rc)

	for _, bad := range []map[string]string{{"FD_SUBNET_POOL": "ten"}, {"FD_DNS": "resolver"}, {"FD_DNS": "fd00::1"}} {
		_, err := runtimeConfig(cfg.jobs(), bad)
		assert.Error(t, err, "%v", bad)
	}
	_, err = runtimeConfig(jobs.Config{StateFile: "/elsewhere/state.json"}, map[string]string{})
	assert.Error(t, err, "the stack folder comes only from <stack>/data/deployer/state.json")
}
