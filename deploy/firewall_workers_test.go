package deploy_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A worker reaches its module's main process on its port and nothing else of its module's /24; a worker whose module
// has no main process running gets the drop alone. FAMILY-HUB sends IPv4 to the workers' chain once, after the replies
// and before the sources' rules, so a worker's traffic out of its /24 meets the module pool's rules on the way back.
func TestFirewallWorkerRules(t *testing.T) {
	const setup = `SOURCES4=(10.231.0.0/16); SOURCES6=(fd00::/64); DNS=(192.168.65.7)
WORKERS=(10.231.3.130=10.231.3.0/24,10.231.3.2:8080 10.231.3.131=10.231.3.0/24,10.231.3.2:8080 10.231.4.128=10.231.4.0/24)
`
	out, errOut, code := firewall(t, setup+`wrk_rules`)
	require.Equal(t, 0, code, errOut)
	assert.Equal(t, `-A FAMILY-HUB-WRK -s 10.231.3.130/32 -d 10.231.3.2/32 -p tcp -m tcp --dport 8080 -j RETURN
-A FAMILY-HUB-WRK -s 10.231.3.130/32 -d 10.231.3.0/24 -j DROP
-A FAMILY-HUB-WRK -s 10.231.3.131/32 -d 10.231.3.2/32 -p tcp -m tcp --dport 8080 -j RETURN
-A FAMILY-HUB-WRK -s 10.231.3.131/32 -d 10.231.3.0/24 -j DROP
-A FAMILY-HUB-WRK -s 10.231.4.128/32 -d 10.231.4.0/24 -j DROP
`, out)

	out, errOut, code = firewall(t, setup+`fwd_rules 4`)
	require.Equal(t, 0, code, errOut)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	jump := "-A FAMILY-HUB -j FAMILY-HUB-WRK"
	assert.Equal(t, 1, strings.Count(out, jump+"\n"), "one jump")
	i := indexOf(lines, jump)
	require.Positive(t, i)
	assert.Equal(t, "-A FAMILY-HUB -m conntrack --ctstate RELATED,ESTABLISHED --ctdir REPLY -j RETURN", lines[i-1],
		"right after the replies")
	assert.Equal(t, "-A FAMILY-HUB -s 10.231.0.0/16 -m physdev --physdev-is-bridged -j RETURN", lines[i+1],
		"before the pool's bridged traffic passes")

	out, errOut, code = firewall(t, setup+`fwd_rules 6`)
	require.Equal(t, 0, code, errOut)
	assert.NotContains(t, out, "FAMILY-HUB-WRK", "workers are IPv4 only")

	// Without workers the chain is empty, and FAMILY-HUB still jumps to it: a worker that comes or goes changes the
	// workers' chain alone.
	out, errOut, code = firewall(t, `SOURCES4=(10.231.0.0/16); wrk_rules; fwd_rules 4`)
	require.Equal(t, 0, code, errOut)
	assert.NotContains(t, out, "-A FAMILY-HUB-WRK")
	assert.Contains(t, out, jump+"\n")
}

func indexOf(lines []string, want string) int {
	for i, l := range lines {
		if l == want {
			return i
		}
	}
	return -1
}

func TestFirewallWorkerArgs(t *testing.T) {
	for _, bad := range []string{"10.231.3.130", "10.231.3.130=", "10.231.3.130=10.231.3.0", "10.231.3.300=10.231.3.0/24",
		"x=10.231.3.0/24", "10.231.3.130=10.231.3.0/24,", "10.231.3.130=10.231.3.0/24,10.231.3.2",
		"10.231.3.130=10.231.3.0/24,10.231.3.2:0", "10.231.3.130=10.231.3.0/24,10.231.3.2:65536",
		"10.231.3.130=10.231.3.0/24,10.231.3.2:http", "fd00::5=fd00::/64", "10.231.3.130=10.231.3.0/24,fd00::2:80",
		"10.231.3.130=10.231.3.0/24;id", "$(id)=10.231.3.0/24"} {
		_, errOut, code := firewall(t, `apply --source 10.231.0.0/16 --worker '`+bad+`'`)
		assert.Equal(t, 1, code, bad)
		assert.Contains(t, errOut, "not IP=CIDR[,IP:PORT]", bad)
	}
	for _, good := range []string{"10.231.3.130=10.231.3.0/24", "10.231.3.130=10.231.3.0/24,10.231.3.2:8080",
		"10.231.3.254=10.231.3.0/24,10.231.3.2:65535"} {
		_, errOut, code := firewall(t, `is_worker '`+good+`'`)
		assert.Equal(t, 0, code, "%s: %s", good, errOut)
	}
}

// The kernel's switch decides whether bridged traffic meets the workers' rules at all: on only at 1.
func TestFirewallBridged(t *testing.T) {
	dir := t.TempDir()
	for content, want := range map[string]string{"1\n": "on", "0\n": "off", "": "off"} {
		out, errOut, code := firewall(t, `printf '`+strings.TrimSuffix(content, "\n")+`' > `+dir+`/nf; BRIDGE_NF=`+dir+`/nf; bridged`)
		require.Equal(t, 0, code, errOut)
		assert.Equal(t, want+"\n", out, "%q", content)
	}
	out, errOut, code := firewall(t, `BRIDGE_NF=`+dir+`/missing; bridged`)
	require.Equal(t, 0, code, errOut)
	assert.Equal(t, "off\n", out, "no br_netfilter")
}
