package deploy_test

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// firewall sources deploy/firewall/fh-firewall.sh (which then runs no main) and runs code after it; it returns stdout,
// stderr and the exit code. It needs bash 4.3 or later, like the helper's image: the script uses namerefs.
func firewall(t *testing.T, code string) (stdout, stderr string, exit int) {
	t.Helper()
	script, err := filepath.Abs(filepath.Join("firewall", "fh-firewall.sh"))
	require.NoError(t, err)
	const guard = `((BASH_VERSINFO[0] * 100 + BASH_VERSINFO[1] >= 403)) || exit 99; `
	cmd := exec.CommandContext(t.Context(), "bash", "-c", guard+`source "$1"; eval "$2"`, "fw-test", script, code) //nolint:gosec // test helper: runs this repo's script
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		exit = ee.ExitCode()
	default:
		require.NoError(t, err)
	}
	if exit == 99 {
		t.Skip("bash older than 4.3 (namerefs); the helper's image has bash 5")
	}
	return out.String(), errOut.String(), exit
}

// The default bridge's own resolvers (--dns-from) open DNS for it alone: the module pool and the stack's other
// networks keep exactly their rules, and a resolver every source may ask already gets no second rule.
func TestFirewallDNSFrom(t *testing.T) {
	const setup = `SOURCES4=(10.231.0.0/16 172.17.0.0/16); DNS=(192.168.65.7)
DNSFROM=(172.17.0.0/16=192.168.5.2 172.17.0.0/16=192.168.65.7 172.17.0.0/16=168.63.129.16)
`
	out, errOut, code := firewall(t, setup+`fwd_rules 4`)
	require.Equal(t, 0, code, errOut)
	rule := func(s, d, p string) string {
		return "-A FAMILY-HUB -s " + s + " -d " + d + "/32 -p " + p + " -m " + p + " --dport 53 -j RETURN\n"
	}
	for _, p := range []string{"udp", "tcp"} {
		assert.Contains(t, out, rule("172.17.0.0/16", "192.168.5.2", p), "the default bridge's upstream")
		assert.NotContains(t, out, rule("10.231.0.0/16", "192.168.5.2", p), "never for the modules")
		assert.Equal(t, 1, strings.Count(out, rule("172.17.0.0/16", "192.168.65.7", p)), "no second rule")
		assert.Equal(t, 1, strings.Count(out, rule("172.17.0.0/16", "168.63.129.16", p)), "Azure's is open already")
	}
	// The DNS rules of a source come before its drops of the private ranges.
	assert.Less(t, strings.Index(out, rule("172.17.0.0/16", "192.168.5.2", "udp")),
		strings.Index(out, "-A FAMILY-HUB -s 172.17.0.0/16 -d 192.168.0.0/16 -j DROP\n"))

	out, errOut, code = firewall(t, setup+`in_rules 4`)
	require.Equal(t, 0, code, errOut)
	in := func(s, d string) string {
		return "-A FAMILY-HUB-INPUT -s " + s + " -d " + d + "/32 -p udp -m udp --dport 53 -j RETURN\n"
	}
	assert.Contains(t, out, in("172.17.0.0/16", "192.168.5.2"), "a resolver on the host itself, too")
	assert.NotContains(t, out, in("10.231.0.0/16", "192.168.5.2"))
	assert.Less(t, strings.Index(out, in("172.17.0.0/16", "192.168.5.2")),
		strings.Index(out, "-A FAMILY-HUB-INPUT -s 172.17.0.0/16 -j DROP\n"))

	// Without --dns-from the rules are what they were.
	plain, _, _ := firewall(t, `SOURCES4=(10.231.0.0/16 172.17.0.0/16); DNS=(192.168.65.7); fwd_rules 4; in_rules 4`)
	assert.NotContains(t, plain, "192.168.5.2")
}

func TestFirewallDNSFromArgs(t *testing.T) {
	for _, bad := range []string{"172.17.0.0/16", "172.17.0.0/16=", "172.17.0.0=192.168.5.2", "172.17.0.0/16=fd00::53",
		"172.17.0.0/16=192.168.5.300", "x=192.168.5.2"} {
		_, errOut, code := firewall(t, `apply --source 10.231.0.0/16 --dns-from '`+bad+`'`)
		assert.Equal(t, 1, code, bad)
		assert.Contains(t, errOut, "fh-firewall: not CIDR=IP (IPv4): "+bad, bad)
	}
}
