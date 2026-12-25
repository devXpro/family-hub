package deploy_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Workers and tunnels together: FAMILY-HUB jumps to the workers' chain right after the replies and then to the
// tunnels' chain, before every source's rules, so no accept of the tunnels' (LAN out of a tunnel) passes over a
// worker's limits inside its /24. Neither option changes the other's rules, and FAMILY-HUB-INPUT has neither.
func TestFirewallWorkersAndTunnels(t *testing.T) {
	const plain = `SOURCES4=(10.231.0.0/16 172.17.0.0/16); SOURCES6=(fd00::/64); DNS=(192.168.65.7)
IFACES4=(docker0=172.17.0.0/16); IFACES6=(docker0=fd00::/64)
`
	const setup = plain + `WORKERS=(10.231.3.130=10.231.3.0/24,10.231.3.2:8080 10.231.4.128=10.231.4.0/24)
`
	both, errOut, code := firewall(t, setup+`TUNNELS=1; fwd_rules 4`)
	require.Equal(t, 0, code, errOut)
	lines := strings.Split(strings.TrimSpace(both), "\n")
	i := indexOf(lines, "-A FAMILY-HUB -m conntrack --ctstate RELATED,ESTABLISHED --ctdir REPLY -j RETURN")
	require.GreaterOrEqual(t, i, 0)
	require.Greater(t, len(lines), i+3)
	assert.Equal(t, []string{
		"-A FAMILY-HUB -j FAMILY-HUB-WRK",
		"-A FAMILY-HUB -j FAMILY-HUB-TUN",
		"-A FAMILY-HUB -s 10.231.0.0/16 -m physdev --physdev-is-bridged -j RETURN",
	}, lines[i+1:i+4], "after the replies: the workers, the tunnels, then the sources")
	assert.Equal(t, 1, strings.Count(both, "-j FAMILY-HUB-WRK\n"))
	assert.Equal(t, 1, strings.Count(both, "-j FAMILY-HUB-TUN\n"))

	workersOnly, _, _ := firewall(t, setup+`fwd_rules 4`)
	assert.Equal(t, workersOnly, strings.Replace(both, "-A FAMILY-HUB -j FAMILY-HUB-TUN\n", "", 1),
		"--tun adds its jump and nothing else")

	wrk, _, _ := firewall(t, setup+`wrk_rules`)
	wrkTun, _, _ := firewall(t, setup+`TUNNELS=1; wrk_rules`)
	assert.Equal(t, wrk, wrkTun, "the workers' rules do not change with the tunnels")
	assert.NotContains(t, wrk, "FAMILY-HUB-TUN")

	in, _, _ := firewall(t, plain+`in_rules 4`)
	inBoth, _, _ := firewall(t, setup+`TUNNELS=1; in_rules 4`)
	assert.Equal(t, in, inBoth, "FAMILY-HUB-INPUT is the same with workers and tunnels")

	v6, _, _ := firewall(t, setup+`TUNNELS=1; fwd_rules 6`)
	assert.NotContains(t, v6, "FAMILY-HUB-WRK", "IPv4 only")
	assert.NotContains(t, v6, "FAMILY-HUB-TUN", "IPv4 only")
}

// apply with workers and --tun: the tunnels' chain exists (made empty, never declared) before the one transaction
// that replaces FAMILY-HUB, FAMILY-HUB-INPUT and FAMILY-HUB-WRK, whose FAMILY-HUB jumps to both.
func TestFirewallApplyWorkersAndTunnels(t *testing.T) {
	const stub = `LOG=$(mktemp); CHAINS=" DOCKER-USER INPUT FORWARD "
iptables-nft-save() { printf '*filter\n:DOCKER-USER - [0:0]\nCOMMIT\n'; }
ip6tables-nft-save() { return 1; }
ip6tables-legacy-save() { return 1; }
iptables-nft() {
  echo "ipt $*" >>"$LOG"
  case $1 in
    -S) [[ $CHAINS == *" $2 "* ]] || return 1; [[ $2 != FORWARD ]] || echo "-A FORWARD -j DOCKER-USER" ;;
    -N) CHAINS+="$2 " ;;
    -X) CHAINS=${CHAINS/ $2 / } ;;
    -C) return 1 ;;
  esac
  return 0
}
iptables-nft-restore() { echo "restore $*" >>"$LOG"; cat >>"$LOG"; }
`
	out, errOut, code := firewall(t, stub+`apply --source 10.231.0.0/16 --worker 10.231.3.130=10.231.3.0/24,10.231.3.2:8080 --tun; cat "$LOG"`)
	require.Equal(t, 0, code, errOut)
	restore := strings.Index(out, "restore --noflush")
	require.Positive(t, restore, out)
	assert.Less(t, strings.Index(out, "ipt -N FAMILY-HUB-TUN"), restore, "the tunnels' chain first")
	assert.Contains(t, out, ":FAMILY-HUB-WRK - [0:0]\n", "the workers' chain in the transaction")
	assert.NotContains(t, out, ":FAMILY-HUB-TUN", "never the tunnels' chain: that would empty the daemon's rules")
	assert.Contains(t, out, "-A FAMILY-HUB-WRK -s 10.231.3.130/32 -d 10.231.3.2/32 -p tcp -m tcp --dport 8080 -j RETURN\n")
	assert.Contains(t, out, "-A FAMILY-HUB-WRK -s 10.231.3.130/32 -d 10.231.3.0/24 -j DROP\n")
	assert.Less(t, strings.Index(out, "-A FAMILY-HUB -j FAMILY-HUB-WRK\n"), strings.Index(out, "-A FAMILY-HUB -j FAMILY-HUB-TUN\n"))
	assert.Contains(t, out, "1 worker(s); with the tunnels chain FAMILY-HUB-TUN")
}
