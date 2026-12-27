package deploy_test

// The installer's flows that talk to the stack (the tunnel's authorization, the reverse proxy's check, the official
// modules' installs, the end of a run), with the stack stubbed: each test sources get.sh, replaces dc (docker compose)
// and the terminal's ask with shell functions, and runs one function.

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sh sources get.sh in bash, then runs code: stubs, settings and the call under test. It returns stdout, stderr and the
// exit code.
func sh(t *testing.T, code string) (stdout, stderr string, exit int) {
	t.Helper()
	script, err := filepath.Abs("get.sh")
	require.NoError(t, err)
	// The terminal: each question takes the next of $answers ("" is Enter); EOF is the end of the input, which pause
	// reports and ask reads as Enter.
	prelude := `WORK=$(mktemp -d); trap 'rm -rf "$WORK"' EXIT
answers=(); asked=0
ask() { printf 'ASKED: %s\n' "$1"; ANSWER=${answers[$asked]:-}; asked=$((asked + 1)); [ "$ANSWER" != EOF ] || ANSWER=""; }
pause() { printf 'ASKED: %s\n' "$1"; ANSWER=${answers[$asked]:-}; asked=$((asked + 1)); [ "$ANSWER" != EOF ]; }
sleep() { :; }
`
	cmd := exec.CommandContext(t.Context(), "bash", "-c", `source "$1"; eval "$2"`, "get-test", script, prelude+code) //nolint:gosec // test helper: runs this repo's script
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
	return out.String(), errOut.String(), exit
}

func TestCPUCheck(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
		return p
	}
	avx := write("avx", "processor\t: 0\nflags\t\t: fpu vme sse4_2 avx avx2 aes\n")
	noAVX := write("noavx", "processor\t: 0\nflags\t\t: fpu vme sse4_2 aes avx2x\n")
	atomics := write("atomics", "processor\t: 0\nFeatures\t: fp asimd evtstrm aes atomics cpuid\n")
	oldARM := write("oldarm", "processor\t: 0\nFeatures\t: fp asimd evtstrm crc32 cpuid\n")

	out, _, code := call(t, "", "cpu_check", "amd64", avx)
	assert.Equal(t, 0, code)
	assert.Empty(t, out)
	out, _, code = call(t, "", "cpu_check", "amd64", noAVX)
	assert.Equal(t, 1, code, "no AVX stops the install")
	assert.Contains(t, out, "this CPU has no AVX")
	assert.Contains(t, out, "MongoDB 8")
	assert.Equal(t, 1, strings.Count(out, "\n"), "one message, one line")
	_, _, code = call(t, "", "cpu_check", "amd64", filepath.Join(dir, "missing"))
	assert.Equal(t, 1, code)

	_, _, code = call(t, "", "cpu_check", "arm64", atomics)
	assert.Equal(t, 0, code)
	out, _, code = call(t, "", "cpu_check", "arm64", oldARM)
	assert.Equal(t, 2, code, "an older ARM core is a warning")
	assert.Contains(t, out, "ARMv8.2-A")
	_, _, code = call(t, "", "cpu_check", "arm64", noAVX)
	assert.Equal(t, 2, code)
}

func TestModuleSource(t *testing.T) {
	for entry, want := range map[string]string{
		"github.com/example/notes@main":          "github.com/example/notes@main",
		"github.com/example/tasks@main,stable":   "github.com/example/tasks@main",
		"example.org/team/calendar@release/2026": "example.org/team/calendar@release/2026",
	} {
		out, _, code := call(t, "", "module_source", entry)
		assert.Equal(t, 0, code)
		assert.Equal(t, want+"\n", out, entry)
	}
}

func TestRerunCommand(t *testing.T) {
	out, _, _ := sh(t, `rerun_command`)
	assert.Equal(t, "curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash\n", out)
	out, _, _ = sh(t, `ORIG_ARGS=(--public-url https://hub.example.com --mode tunnel --yes); rerun_command`)
	assert.Equal(t, "curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash -s -- --public-url "+
		"https://hub.example.com --mode tunnel --yes\n", out)
	out, _, _ = sh(t, `ORIG_ARGS=(--dir '/srv/family hub'); rerun_command --overwrite-dns`)
	assert.Equal(t, "curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash -s -- --dir /srv/family\\ hub "+
		"--overwrite-dns\n", out)
	out, _, _ = sh(t, `rerun_command --overwrite-dns`)
	assert.Equal(t, "curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash -s -- --overwrite-dns\n", out)
}

func TestOwnTunnel(t *testing.T) {
	f := filepath.Join(t.TempDir(), "tunnel.json")
	require.NoError(t, os.WriteFile(f, []byte("{\n  \"name\": \"family-hub-hub-example-com\",\n  \"id\": "+
		"\"6ff42ae2-765d-4adf-8112-31c55c1551ef\",\n  \"hostname\": \"hub.example.com\"\n}\n"), 0o600))
	_, _, code := call(t, "", "own_tunnel", "hub.example.com", f)
	assert.Equal(t, 0, code)
	_, _, code = call(t, "", "own_tunnel", "other.example.com", f)
	assert.NotEqual(t, 0, code)
	_, _, code = call(t, "", "own_tunnel", "hub.example.com", filepath.Join(t.TempDir(), "none.json"))
	assert.NotEqual(t, 0, code)
}

// A re-run in tunnel mode says nothing about the DNS record of its own tunnel; a fresh install says what happens to
// a record that is there.
func TestCheckDNSTunnel(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "data", "tunnel"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "data", "tunnel", "tunnel.json"),
		[]byte(`{"name": "x", "id": "6ff42ae2-765d-4adf-8112-31c55c1551ef", "hostname": "hub.example.com"}`), 0o600))
	stub := `resolve() { echo "104.16.0.1 104.16.0.2"; }; MODE=tunnel; PUBLIC_URL=https://hub.example.com; `
	out, errOut, code := sh(t, stub+`DIR=`+dir+`; check_dns`)
	assert.Equal(t, 0, code)
	assert.Empty(t, out+errOut, "the stack's own tunnel record")

	fresh := stub + `DIR=` + t.TempDir() + `; `
	out, _, _ = sh(t, fresh+`INTERACTIVE=1; check_dns`)
	assert.Contains(t, out, "hub.example.com resolves to 104.16.0.1 104.16.0.2 now")
	assert.Contains(t, out, "the installer asks before it replaces that")
	assert.NotContains(t, out, "--overwrite-dns")
	out, _, _ = sh(t, fresh+`INTERACTIVE=0; check_dns`)
	assert.Contains(t, out, "then add --overwrite-dns to replace it")
	out, _, _ = sh(t, fresh+`OVERWRITE_DNS=1; check_dns`)
	assert.Contains(t, out, "the tunnel replaces its DNS record with its own CNAME (--overwrite-dns)")
	out, _, _ = sh(t, `resolve() { :; }; MODE=tunnel; PUBLIC_URL=https://hub.example.com; DIR=/nonexistent; check_dns`)
	assert.Empty(t, out, "no record yet")
}

// tunnelStub plays the stack for connect_tunnel: the status says not connected, and each connect answers the next
// outcome of $outcomes (ok, expired, dns, other).
const tunnelStub = `MODE=tunnel; PUBLIC_URL=https://hub.example.com; DIR=/opt/family-hub
connects=0
dc() {
	case "$*" in
	"exec -T hub hub admin status") echo "tunnel         not connected: run" ;;
	"exec -T hub hub admin cloudflare connect"*)
		echo "CONNECT ${*:8}"
		local o=${outcomes[$connects]:-ok}
		connects=$((connects + 1))
		case $o in
		ok) echo "Done: tunnel family-hub-hub-example-com serves https://hub.example.com." ;;
		expired) echo "hub admin cloudflare connect: the Cloudflare authorization did not complete (Failed to fetch resource): the link works only while cloudflared waits for it, several minutes; run the command again for a fresh one" >&2; return 1 ;;
		dns) echo "hub admin cloudflare connect: hub.example.com already has a DNS record; run again with --overwrite-dns to point it at this tunnel" >&2; return 1 ;;
		*) echo "hub admin cloudflare connect: could not create the tunnel: network down" >&2; return 1 ;;
		esac
		;;
	*) echo "unexpected dc $*" >&2; return 1 ;;
	esac
}
check_tunnel() { echo "CHECK $2"; }
`

func TestConnectTunnelExpiredLink(t *testing.T) {
	// Someone at the terminal gets a fresh link and connects.
	out, errOut, code := sh(t, tunnelStub+`INTERACTIVE=1; outcomes=(expired ok); connect_tunnel; echo "DOWN=[$EDGE_DOWN]"`)
	require.Equal(t, 0, code, errOut)
	assert.Equal(t, 2, strings.Count(out, "CONNECT --hostname hub.example.com\n"), out)
	assert.Contains(t, out, "The link expired before Cloudflare was authorized.\nASKED: Press Enter for a new link, "+
		"Ctrl-C to stop: \n")
	assert.Contains(t, errOut, "the Cloudflare authorization did not complete")
	assert.Contains(t, out, "CHECK new\n")
	assert.Contains(t, out, "Required: a Cloudflare Cache Rule")
	assert.Contains(t, out, "DOWN=[]")

	// With --yes nobody is asked: the hub is not reachable, and the run ends with the command that finishes it.
	out, _, code = sh(t, tunnelStub+`INTERACTIVE=0; outcomes=(expired); connect_tunnel; echo "DOWN=[$EDGE_DOWN]"; unreachable`)
	require.Equal(t, 0, code)
	assert.Equal(t, 1, strings.Count(out, "CONNECT "))
	assert.NotContains(t, out, "ASKED")
	assert.NotContains(t, out, "CHECK")
	assert.NotContains(t, out, "Cache Rule")
	assert.Contains(t, out, "DOWN=[the Cloudflare Tunnel of hub.example.com is not connected: Cloudflare was not "+
		"authorized while the link worked]")
	assert.Contains(t, out, "Family Hub runs on this server, but it is not reachable from outside: the Cloudflare "+
		"Tunnel of hub.example.com is not connected")
	assert.Contains(t, out, "So there is no setup link yet.")
	assert.Contains(t, out, "\n  curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash\n")

	// The end of the input at "press Enter" stops the wait instead of asking for one link after another.
	out, _, _ = sh(t, tunnelStub+`INTERACTIVE=1; outcomes=(expired expired ok); answers=(EOF); connect_tunnel; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Equal(t, 1, strings.Count(out, "CONNECT "))
	assert.Contains(t, out, "DOWN=[the Cloudflare Tunnel of hub.example.com is not connected: Cloudflare was not "+
		"authorized while the link worked]")
}

func TestConnectTunnelDNSRecord(t *testing.T) {
	// The person lets the tunnel replace the record: a new link, with --overwrite-dns.
	out, errOut, code := sh(t, tunnelStub+`INTERACTIVE=1; outcomes=(dns ok); answers=(y); connect_tunnel; echo "DOWN=[$EDGE_DOWN]"`)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "CONNECT --hostname hub.example.com\n")
	assert.Contains(t, out, "CONNECT --hostname hub.example.com --overwrite-dns\n")
	assert.Contains(t, out, "ASKED: hub.example.com has a DNS record of its own. Replace it with the tunnel's (with a "+
		"new authorization link)? [y/N] ")
	assert.Contains(t, out, "DOWN=[]")

	// They do not: the command that finishes says how to replace it.
	out, _, _ = sh(t, tunnelStub+`INTERACTIVE=1; outcomes=(dns); answers=(n); connect_tunnel; unreachable`)
	assert.Equal(t, 1, strings.Count(out, "CONNECT "))
	assert.Contains(t, out, "has a DNS record of its own, and the tunnel was not allowed to replace it")
	assert.Contains(t, out, "\n  curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash -s -- --overwrite-dns\n")

	// --overwrite-dns from the start.
	out, _, _ = sh(t, tunnelStub+`INTERACTIVE=0; OVERWRITE_DNS=1; outcomes=(ok); connect_tunnel`)
	assert.Contains(t, out, "CONNECT --hostname hub.example.com --overwrite-dns\n")

	// Another failure: a new try on Enter, nothing with --yes.
	out, _, _ = sh(t, tunnelStub+`INTERACTIVE=1; outcomes=(other ok); connect_tunnel; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Contains(t, out, "ASKED: Press Enter to try again, Ctrl-C to stop: ")
	assert.Contains(t, out, "DOWN=[]")
	out, _, _ = sh(t, tunnelStub+`INTERACTIVE=0; outcomes=(other); connect_tunnel; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Contains(t, out, "DOWN=[the Cloudflare Tunnel of hub.example.com is not connected: could not create the "+
		"tunnel: network down]")
}

// A re-run decides from the stack's files whether its tunnel is set up (never from the hub's status, which says
// nothing when the hub does not answer), and then checks it end to end. A record without its config.yml is a connect
// that stopped half-way: it connects again.
func TestConnectTunnelSetUp(t *testing.T) {
	dir := t.TempDir()
	td := filepath.Join(dir, "data", "tunnel")
	require.NoError(t, os.MkdirAll(td, 0o700))
	for name, text := range map[string]string{ //nolint:gosec // G101: a test tunnel's record, no credential
		"tunnel.json":      `{"name": "family-hub-hub-example-com", "id": "6ff42ae2-765d-4adf-8112-31c55c1551ef", "hostname": "hub.example.com"}`,
		"credentials.json": `{"TunnelID": "6ff42ae2-765d-4adf-8112-31c55c1551ef"}`,
		"config.yml":       "tunnel: 6ff42ae2-765d-4adf-8112-31c55c1551ef\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(td, name), []byte(text), 0o600))
	}
	stub := `MODE=tunnel; PUBLIC_URL=https://hub.example.com; DIR=` + dir + `
dc() {
	case "$*" in
	"exec -T hub hub admin cloudflare connect"*) echo CONNECT ;;
	*) echo "unexpected dc $*" >&2; return 1 ;;
	esac
}
check_tunnel() { echo "CHECK $2"; }
`
	out, errOut, code := sh(t, stub+`connect_tunnel; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Equal(t, 0, code)
	assert.Empty(t, errOut, "no status asked")
	assert.Equal(t, "The Cloudflare Tunnel of hub.example.com is set up.\nCHECK rerun\nDOWN=[]\n", out)

	require.NoError(t, os.Remove(filepath.Join(td, "config.yml")))
	out, _, _ = sh(t, stub+`connect_tunnel`)
	assert.Contains(t, out, "CONNECT\n")
	assert.Contains(t, out, "CHECK new\n")
	assert.NotContains(t, out, "is set up")
}

// checkStub plays check_tunnel's helpers: each probe answers the next of $probes (ok, unresolved or what is wrong;
// the last one again when they run out), and the restart registers when $registered is 1. check_tunnel calls the
// probe in a command substitution, a subshell, so the count lives in a file.
const checkStub = `PUBLIC_URL=https://hub.example.com; DIR=/opt/family-hub
echo 0 >"$WORK/probes"
tunnel_probe() {
	local n o
	n=$(cat "$WORK/probes")
	echo $((n + 1)) >"$WORK/probes"
	o=${probes[$n]:-${probes[${#probes[@]}-1]}}
	[ "$o" = ok ] || echo "$o"
}
wait_connector() {
	echo RESTART
	EDGE_DOWN=""
	[ "$registered" = 1 ] || EDGE_DOWN="the tunnel is set up, but cloudflared has not connected to Cloudflare within a minute"
}
`

// check_tunnel checks the tunnel end to end on every run: a re-run whose cloudflared runs without being registered
// (port 7844 blocked, a restart loop) restarts it and ends unreachable (exit 1) when it still does not answer.
func TestCheckTunnel(t *testing.T) {
	const down530 = "Cloudflare reaches no cloudflared of the tunnel (HTTP 530)"
	run := func(code string) (string, string) {
		out, errOut, _ := sh(t, checkStub+code+`; echo "DOWN=[$EDGE_DOWN]"; echo "PROBES=$(cat "$WORK/probes")"`)
		return out, errOut
	}
	out, _ := run(`probes=(ok); check_tunnel hub.example.com rerun`)
	assert.Equal(t, "https://hub.example.com answers through the tunnel.\nDOWN=[]\nPROBES=1\n", out, "no restart")

	out, _ = run(`probes=("` + down530 + `" ok); registered=1; check_tunnel hub.example.com rerun`)
	assert.Equal(t, "https://hub.example.com does not answer through the tunnel ("+down530+"): restarting "+
		"cloudflared.\nRESTART\nhttps://hub.example.com answers through the tunnel.\nDOWN=[]\nPROBES=2\n", out)

	// The reviewer's case: cloudflared runs, but never registers.
	out, _ = run(`probes=("` + down530 + `"); registered=0; check_tunnel hub.example.com rerun`)
	assert.Contains(t, out, "RESTART\nDOWN=[the tunnel is set up, but cloudflared has not connected to Cloudflare "+
		"within a minute]\nPROBES=1\n")

	// Registered, but Cloudflare still does not reach it: half a minute of checks, then unreachable.
	out, _ = run(`probes=("` + down530 + `"); registered=1; check_tunnel hub.example.com rerun`)
	assert.Contains(t, out, "DOWN=[https://hub.example.com does not answer through the tunnel: "+down530+"]\nPROBES=16\n")

	// Right after a new connect a name this server cannot resolve yet proves nothing: the registration decides.
	out, _ = run(`probes=(unresolved); registered=1; check_tunnel hub.example.com new`)
	assert.Contains(t, out, "RESTART\nhub.example.com does not resolve on this server yet (its resolver may remember "+
		"that it had no record), so it was not checked from here; cloudflared is connected: open https://hub.example.com "+
		"on your phone.\nDOWN=[]\nPROBES=1\n")
	// A challenge of the zone's bot protection proves nothing either way: the registration decides, and the person
	// learns of the skip rule.
	out, _ = run(`probes=(challenged); registered=1; check_tunnel hub.example.com rerun`)
	assert.Contains(t, out, "RESTART\nCloudflare answers https://hub.example.com with a challenge (the zone's bot "+
		"protection), so the hub was not checked through it; cloudflared is connected. If an assistant cannot connect, "+
		"add the WAF skip rule (docs/INSTALL.md, \"Cloudflare rules\").\nDOWN=[]\nPROBES=2\n")
	// On a re-run the CNAME is gone.
	out, _ = run(`probes=(unresolved); registered=1; check_tunnel hub.example.com rerun`)
	assert.Contains(t, out, "does not answer through the tunnel (it does not resolve): restarting cloudflared.\n")
	assert.Contains(t, out, "DOWN=[hub.example.com does not resolve, here nor with Cloudflare's DNS: its CNAME to the "+
		"tunnel is gone (docker compose exec hub hub admin cloudflare connect --hostname hub.example.com points it at "+
		"the tunnel again)]")
}

// tunnel_probe asks through Cloudflare, with this server's resolver first, then Cloudflare's DNS over HTTPS.
func TestTunnelProbe(t *testing.T) {
	const curlStub = `
curl() {
	local a prev="" hdr="" doh=0 r
	for a in "$@"; do
		[ "$a" != --doh-url ] || doh=1
		[ "$prev" != -D ] || hdr=$a
		prev=$a
	done
	echo "doh=$doh" >>"$WORK/curls"
	r=$plain
	[ "$doh" = 0 ] || r=$dohr
	case $r in
	2) echo "curl: option --doh-url: is unknown" >&2; return 2 ;;
	6) echo "curl: (6) Could not resolve host: hub.example.com" >&2; echo 000; return 6 ;;
	28) echo "curl: (28) Connection timed out after 10001 milliseconds" >&2; echo 000; return 28 ;;
	challenge) printf 'HTTP/2 403\r\ncf-mitigated: challenge\r\n\r\n' >"$hdr"; echo 403 ;;
	*) printf 'HTTP/2 %s\r\n\r\n' "$r" >"$hdr"; echo "$r" ;;
	esac
}
`
	cases := []struct{ plain, doh, want, curls string }{
		{"200", "", "", "doh=0"},
		{"530", "", "Cloudflare reaches no cloudflared of the tunnel (HTTP 530)", "doh=0"},
		{"502", "", "the tunnel does not reach the hub (HTTP 502)", "doh=0"},
		{"404", "", "HTTP 404 instead of the hub's 200", "doh=0"},
		{"28", "", "Connection timed out after 10001 milliseconds", "doh=0"},
		{"6", "200", "", "doh=0 doh=1"},
		{"6", "530", "Cloudflare reaches no cloudflared of the tunnel (HTTP 530)", "doh=0 doh=1"},
		{"6", "6", "unresolved", "doh=0 doh=1"},
		{"6", "2", "unresolved", "doh=0 doh=1"},
		{"challenge", "", "challenged", "doh=0"},
		{"403", "", "HTTP 403 instead of the hub's 200", "doh=0"},
	}
	for _, c := range cases {
		out, errOut, code := sh(t, curlStub+`plain=`+c.plain+`; dohr=`+c.doh+`; tunnel_probe hub.example.com; echo "CURLS=$(paste -sd' ' "$WORK/curls")"`)
		require.Equal(t, 0, code, errOut)
		want := "CURLS=" + c.curls + "\n"
		if c.want != "" {
			want = c.want + "\n" + want
		}
		assert.Equal(t, want, out, "%+v", c)
	}
}

// wait_connector restarts cloudflared and waits for its registration; a connector that does not register, or does not
// start, leaves the hub unreachable (exit 1), not installed.
func TestWaitConnector(t *testing.T) {
	const stub = `DIR=/opt/family-hub
dc() {
	case "$1" in
	restart) echo "RESTART ${*:2}"; [ "$restart" = ok ] ;;
	logs) [ "$registered" = 0 ] || echo 'INF Registered tunnel connection connIndex=0 event=0 protocol=quic' ;;
	esac
}
`
	out, _, code := sh(t, stub+`restart=ok; registered=1; wait_connector; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Equal(t, 0, code)
	assert.Equal(t, "RESTART cloudflared\ncloudflared is connected to Cloudflare.\nDOWN=[]\n", out)

	out, _, _ = sh(t, stub+`restart=ok; registered=0; wait_connector; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Contains(t, out, "DOWN=[the tunnel is set up, but cloudflared has not connected to Cloudflare within a minute "+
		"(docker compose -f /opt/family-hub/compose.yml logs cloudflared says why)]")

	out, _, code = sh(t, stub+`restart=no; wait_connector; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Equal(t, 0, code, "a failed restart does not end the run on the spot")
	assert.Contains(t, out, "DOWN=[the tunnel is set up, but cloudflared did not start")
}

// Caddy mode: no certificate in time leaves the hub unreachable (exit 1) with --yes; someone at the terminal checks
// again.
func TestCheckHTTPS(t *testing.T) {
	const stub = `MODE=caddy; PUBLIC_URL=https://hub.example.com; DIR=/opt/family-hub
echo 0 >"$WORK/checks"
caddy_https() { local n; n=$(cat "$WORK/checks"); echo $((n + 1)) >"$WORK/checks"; [ "$n" -ge "$after" ]; }
`
	out, _, _ := sh(t, stub+`after=0; check_https; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Contains(t, out, "https://hub.example.com answers with a valid certificate\nDOWN=[]\n")

	out, _, _ = sh(t, stub+`after=100; INTERACTIVE=0; check_https; echo "DOWN=[$EDGE_DOWN]"`)
	assert.NotContains(t, out, "ASKED")
	assert.Contains(t, out, "DOWN=[https://hub.example.com has no working certificate yet: Caddy keeps trying, but the "+
		"DNS of hub.example.com must point at this server and ports 80 and 443 must reach it from the internet")

	out, _, _ = sh(t, stub+`after=41; INTERACTIVE=1; check_https; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Contains(t, out, "ASKED: Fix it, then press Enter to check again (Ctrl-C to stop): \n"+
		"https://hub.example.com answers with a valid certificate\nDOWN=[]\n")

	// The end of the input stops the wait instead of asking again and again.
	out, _, _ = sh(t, stub+`after=100; INTERACTIVE=1; answers=(EOF); check_https; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Equal(t, 1, strings.Count(out, "ASKED"))
	assert.Contains(t, out, "DOWN=[https://hub.example.com has no working certificate yet")
}

func TestProxyDiagnosis(t *testing.T) {
	cases := []struct {
		rc, code, pport string
		want            string
	}{
		{"0", "200", "443", ""},
		{"0", "502", "443", "port 443 answers for hub.example.com, but cannot reach the hub (HTTP 502): forward to http://127.0.0.1:8080"},
		{"0", "404", "443", "but not with the hub (HTTP 404): the server block of hub.example.com is missing (server_name hub.example.com)"},
		{"7", "000", "443", "nothing listens on port 443 of this server: start your reverse proxy with a server block for " +
			"hub.example.com (listen 443 ssl)"},
		{"7", "000", "8443", "nothing listens on port 8443 of this server"},
		{"0", "502", "8443", "port 8443 answers for hub.example.com"},
		{"28", "000", "443", "does not answer in time (is your reverse proxy up, a firewall in the way?)"},
		{"60", "000", "443", "the certificate your proxy serves for hub.example.com is not one a browser trusts for it (SSL " +
			"certificate problem: self-signed certificate)"},
		{"60", "000", "443", "an internal CA), run this again with --proxy-ca <that CA's certificate>"},
		{"35", "000", "443", "the certificate your proxy serves"},
		{"52", "000", "443", "does not speak HTTPS"},
		{"6", "000", "443", "https://hub.example.com/healthz cannot be read here (SSL certificate problem"},
	}
	for _, c := range cases {
		out, _, code := call(t, "", "proxy_diagnosis", c.rc, c.code, "SSL certificate problem: self-signed certificate",
			"hub.example.com", c.pport, "8080")
		assert.Equal(t, 0, code, "never fails: the caller reads what it says")
		if c.want == "" {
			assert.Empty(t, out)
			continue
		}
		assert.Contains(t, out, c.want, "%s %s", c.rc, c.code)
		assert.Equal(t, 1, strings.Count(out, "\n"), "one line")
		assert.False(t, strings.HasSuffix(out, ".\n"), "no full stop: the caller adds one")
	}
}

// proxyStub's probe answers the next result of $results (ok, or a failure). check_proxy runs it in a command
// substitution, a subshell, so the count lives in a file.
const proxyStub = `MODE=proxy; PUBLIC_URL=https://hub.example.com; DIR=/nonexistent; PORT=8081
echo 0 >"$WORK/probes"
proxy_probe() {
	local n
	n=$(cat "$WORK/probes")
	echo $((n + 1)) >"$WORK/probes"
	echo "PROBE $1 $2 $3" >&2
	[ "${results[$n]:-}" = ok ] || echo "nothing listens on port $2 of this server: start your reverse proxy with a server block for $1"
}
`

// proxy_probe asks 127.0.0.1, then each of this server's own addresses, always with the host's name pinned to that
// address: never the public DNS, which may point at another server whose 200 would prove nothing here.
func TestProxyProbe(t *testing.T) {
	const curlStub = `probe_addrs() { printf '%s\n' 203.0.113.7 2001:db8::7; }
curl() {
	local a prev="" res="" ca=""
	for a in "$@"; do
		case $prev in --resolve) res=$a ;; --cacert) ca=$a ;; esac
		prev=$a
	done
	echo "CURL ${res:-NONE} ${ca:+cacert}" >>"$WORK/curls"
	[ -z "$ca" ] || cat "$ca" >>"$WORK/curls"
	if [ "${res##*:443:}" = "$listen" ]; then echo 200; return 0; fi
	echo "curl: (7) Failed to connect to hub.example.com port 443 after 0 ms: Couldn't connect to server" >&2
	echo 000
	return 7
}
`
	probe := func(listen, extra string) (string, string) {
		out, errOut, code := sh(t, curlStub+extra+`listen='`+listen+`'; proxy_probe hub.example.com 443 8080; echo "---"; cat "$WORK/curls"`)
		require.Equal(t, 0, code, errOut)
		why, curls, _ := strings.Cut(out, "---\n")
		assert.NotContains(t, curls, "CURL NONE", "every request pins the address")
		return why, curls
	}
	why, curls := probe("127.0.0.1", "")
	assert.Empty(t, why)
	assert.Equal(t, "CURL hub.example.com:443:127.0.0.1 \n", curls)

	why, curls = probe("203.0.113.7", "")
	assert.Empty(t, why)
	assert.Equal(t, "CURL hub.example.com:443:127.0.0.1 \nCURL hub.example.com:443:203.0.113.7 \n", curls)

	why, curls = probe("[2001:db8::7]", "")
	assert.Empty(t, why, "an IPv6 address in brackets")
	assert.Contains(t, curls, "CURL hub.example.com:443:[2001:db8::7] \n")

	// Nothing listens anywhere: the first answer says it, and the public DNS is never asked.
	why, curls = probe("nowhere", "")
	assert.Equal(t, 3, strings.Count(curls, "CURL "))
	assert.Contains(t, why, "nothing listens on port 443 of this server")

	// --proxy-ca: the system's certificates and that CA.
	ca := filepath.Join(t.TempDir(), "origin-ca.pem")
	require.NoError(t, os.WriteFile(ca, []byte("-----BEGIN CERTIFICATE-----\nORIGIN CA\n-----END CERTIFICATE-----\n"), 0o600))
	why, curls = probe("127.0.0.1", `PROXY_CA=`+ca+`; `)
	assert.Empty(t, why)
	assert.Contains(t, curls, "CURL hub.example.com:443:127.0.0.1 cacert\n")
	assert.Contains(t, curls, "ORIGIN CA\n")
}

// probe_addrs leaves out Docker's bridges: this server's packets from the stack's subnets are dropped by the hub's
// firewall, so a probe there would wait for its timeout and hide what the real interfaces say.
func TestProbeAddrs(t *testing.T) {
	out, errOut, code := sh(t, `ip() {
	cat <<'IP'
2: eth0    inet 192.168.5.15/24 metric 100 brd 192.168.5.255 scope global dynamic eth0\       valid_lft 86000sec
2: eth0    inet6 2001:db8::15/64 scope global dynamic mngtmpaddr noprefixroute \       valid_lft 86000sec
3: docker0    inet 172.17.0.1/16 brd 172.17.255.255 scope global docker0\       valid_lft forever
4: br-0123456789ab    inet 172.18.0.1/16 brd 172.18.255.255 scope global br-0123456789ab\       valid_lft forever
5: eth1.10@eth1    inet 10.0.10.2/24 scope global eth1.10\       valid_lft forever
IP
}
probe_addrs`)
	require.Equal(t, 0, code, errOut)
	assert.Equal(t, "192.168.5.15\n2001:db8::15\n10.0.10.2\n", out)
}

func TestCheckProxy(t *testing.T) {
	// A first install shows the block, and someone at the terminal fixes the proxy and checks again.
	out, errOut, code := sh(t, proxyStub+`EXISTING=0; INTERACTIVE=1; results=(no ok); check_proxy; echo "DOWN=[$EDGE_DOWN]"`)
	require.Equal(t, 0, code, errOut)
	assert.Equal(t, 2, strings.Count(errOut, "PROBE hub.example.com 443 8081"))
	for _, want := range []string{
		"forwards everything to the hub on 127.0.0.1:8081",
		"X-Forwarded-For", "X-Forwarded-Proto", "neither buffers nor compresses /mcp/", "up to 1 hour",
		"server {\n    listen 443 ssl;\n", "    server_name hub.example.com;\n",
		"    ssl_certificate     /etc/letsencrypt/live/hub.example.com/fullchain.pem;\n",
		"        proxy_pass http://127.0.0.1:8081;\n",
		"        proxy_set_header X-Forwarded-For $remote_addr;\n",
		"passes WebSocket upgrades through",
		"map $http_upgrade $connection_upgrade {\n    default upgrade;\n    ''      close;\n}\n",
		"        proxy_set_header Upgrade $http_upgrade;\n",
		"        proxy_set_header Connection $connection_upgrade;\n",
		"        proxy_buffering off;\n", "        proxy_read_timeout 1h;\n",
		"hub.example.com {\n\treverse_proxy 127.0.0.1:8081 {\n\t\tflush_interval -1\n\t}\n}\n",
		"https://hub.example.com does not answer through your reverse proxy yet: nothing listens on port 443",
		"ASKED: Set it up as above, then press Enter to check again (Ctrl-C to stop): ",
		"https://hub.example.com answers through your reverse proxy.",
		"DOWN=[]",
	} {
		assert.Contains(t, out, want)
	}

	// With --yes it stops at the first failure, and says why the hub is not reachable.
	out, _, _ = sh(t, proxyStub+`EXISTING=0; INTERACTIVE=0; results=(no); check_proxy; echo "DOWN=[$EDGE_DOWN]"`)
	assert.NotContains(t, out, "ASKED")
	assert.Contains(t, out, "DOWN=[https://hub.example.com does not answer through your reverse proxy: nothing listens")

	// A re-run whose proxy works: one line, no block.
	out, _, _ = sh(t, proxyStub+`EXISTING=1; INTERACTIVE=1; results=(ok); check_proxy`)
	assert.Contains(t, out, "https://hub.example.com answers through your reverse proxy.")
	assert.NotContains(t, out, "server {")

	// The end of the input stops the wait.
	out, _, _ = sh(t, proxyStub+`EXISTING=1; INTERACTIVE=1; results=(no no no); answers=(EOF); check_proxy; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Equal(t, 1, strings.Count(out, "ASKED"))
	assert.Contains(t, out, "DOWN=[https://hub.example.com does not answer through your reverse proxy")

	// A public URL with a port: the proxy serves that port, and the probe asks it.
	out, errOut, _ = sh(t, proxyStub+`PUBLIC_URL=https://hub.example.com:8443; EXISTING=0; INTERACTIVE=0; results=(ok); check_proxy`)
	assert.Contains(t, errOut, "PROBE hub.example.com 8443 8081")
	for _, want := range []string{
		"serves https://hub.example.com:8443 and forwards", "for hub.example.com on port 8443",
		"    listen 8443 ssl;\n    listen [::]:8443 ssl;\n",
		"hub.example.com:8443 {\n\treverse_proxy 127.0.0.1:8081 {",
		"https://hub.example.com:8443 answers through your reverse proxy.",
	} {
		assert.Contains(t, out, want)
	}
}

// moduleStub plays the stack for the official modules: the deployer answers, and each install answers the next
// outcome of $outcomes (ok, fail).
const moduleStub = `DIR=/opt/family-hub
installs=0
dc() {
	case "$*" in
	"exec -T hub hub admin status") echo "deployer       ok, 0 modules" ;;
	"exec -T hub hub admin help") echo "  module install [--if-missing] [--timeout <duration>] <repo>@<ref>" ;;
	"exec -T deployer deployer allow add "*) echo "added ${*:7}" ;;
	"exec -T hub hub admin module install --if-missing "*)
		echo "INSTALL ${*:9}"
		local o=${outcomes[$installs]:-ok}
		installs=$((installs + 1))
		if [ "$o" = fail ]; then
			printf 'hub admin module install: Tasks was not installed: building the image failed: exit\033[2J status 1\a\n' >&2
			return 1
		fi
		echo "Notes is installed and running (1m2s)."
		;;
	*) echo "unexpected dc $*" >&2; return 1 ;;
	esac
}
MODULE_LIST=$(printf 'github.com/example/notes@main\tNotes\ngithub.com/example/tasks@main,stable\tTasks\ngithub.com/example/photos@v1\tPhotos')
`

func TestAddModules(t *testing.T) {
	out, errOut, code := sh(t, moduleStub+`outcomes=(ok fail ok); add_modules; echo "OK=$MODULES_OK"
modules_failed || echo "NONE FAILED"`)
	require.Equal(t, 0, code, errOut)
	for _, want := range []string{
		"  Notes: added github.com/example/notes@main\n",
		"  Tasks: added github.com/example/tasks@main,stable\n",
		"==> Installing the official modules, one at a time (the first build of each takes a few minutes)\n",
		"\n[1/3] Notes (github.com/example/notes@main)\nINSTALL github.com/example/notes@main\n",
		"\n[2/3] Tasks (github.com/example/tasks@main)\nINSTALL github.com/example/tasks@main\n",
		"\n[3/3] Photos (github.com/example/photos@v1)\nINSTALL github.com/example/photos@v1\n",
		"OK=1",
		"Not every official module was installed:\n" +
			"  - Tasks was not installed: building the image failed: exit[2J status 1\n",
		"The hub works without them. To try again, run the same command again (it installs only what is missing):\n" +
			"  curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash\n",
	} {
		assert.Contains(t, out, want)
	}
	assert.NotContains(t, out, "NONE FAILED")
	assert.Contains(t, errOut, "hub admin module install: Tasks was not installed: building the image failed: exit[2J "+
		"status 1\n", "the error as the hub said it, without its control characters")
	assert.NotContains(t, out+errOut, "\x1b")
	assert.NotContains(t, out+errOut, "\a")

	out, _, _ = sh(t, moduleStub+`outcomes=(ok ok ok); add_modules; modules_failed || echo "NONE FAILED"`)
	assert.Contains(t, out, "NONE FAILED")

	// No modules accepted: nothing runs.
	out, errOut, _ = sh(t, `MODULE_LIST=""; dc() { echo "unexpected dc $*" >&2; }; add_modules; echo "OK=$MODULES_OK"`)
	assert.Equal(t, "OK=0\n", out)
	assert.Empty(t, errOut)

	// The hub cannot reach the deployer: each module is named, nothing is installed.
	out, _, _ = sh(t, moduleStub+`dc() { case "$*" in "exec -T hub hub admin status") echo "deployer       unreachable: x" ;;
		"exec -T deployer deployer allow add "*) echo added ;; *) echo "INSTALL?" ;; esac; }
		add_modules; modules_failed`)
	assert.NotContains(t, out, "INSTALL?")
	assert.Contains(t, out, "  - Notes: not installed, the hub cannot reach the deployer")
}

// A repo the allowlist holds with other refs already (an earlier list, or allowed by hand) is no failure: the install
// goes on, and its plan holds the ref to the allowlist's.
func TestAddModulesAlreadyAllowed(t *testing.T) {
	out, errOut, code := sh(t, moduleStub+`dc() {
	case "$*" in
	"exec -T hub hub admin status") echo "deployer       ok, 1 modules" ;;
	"exec -T hub hub admin help") echo "  module install [--if-missing] <repo>@<ref>" ;;
	"exec -T deployer deployer allow add "*)
		echo "deployer: github.com/example/notes is already allowed as github.com/example/notes@stable; remove it first to change its refs" >&2
		return 1 ;;
	"exec -T hub hub admin module install --if-missing "*) echo "INSTALL ${*:9}" ;;
	esac
}
MODULE_LIST=$(printf 'github.com/example/notes@main,v1\tNotes')
add_modules; modules_failed || echo "NONE FAILED"`)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "  Notes: allowed already, as github.com/example/notes@stable\n")
	assert.Contains(t, out, "INSTALL github.com/example/notes@main\n")
	assert.Contains(t, out, "NONE FAILED")
}

// A stack whose src/ predates `hub admin module install` (a re-run over v1.14.0 or older keeps src/): the modules
// are allowed only, nothing fails, and the run says to upgrade.
func TestAddModulesOldHub(t *testing.T) {
	out, errOut, code := sh(t, moduleStub+`dc() {
	case "$*" in
	"exec -T hub hub admin status") echo "deployer       ok, 0 modules" ;;
	"exec -T hub hub admin help") printf 'usage: hub admin <command>\n  status\n  cloudflare connect --hostname <host>\n' ;;
	"exec -T deployer deployer allow add "*) echo "added ${*:7}" ;;
	*) echo "INSTALL? $*" ;;
	esac
}
git() { echo v1.14.0; }
add_modules; modules_failed || echo "NONE FAILED"; echo "OLD=$OLD_HUB OK=$MODULES_OK"
SETUP_STATE=link; PUBLIC_URL=https://hub.example.com; MODE=caddy; next_steps`)
	require.Equal(t, 0, code, errOut)
	assert.NotContains(t, out, "INSTALL?")
	assert.Contains(t, out, "  Notes: added github.com/example/notes@main\n")
	assert.Contains(t, out, "This hub (v1.14.0) predates `hub admin module install`: the official modules are on its "+
		"allowlist, but not installed. Upgrade it (docs/INSTALL.md, \"Upgrades\") and run this again, or install them in "+
		"Admin, Install a module.")
	assert.Contains(t, out, "NONE FAILED")
	assert.Contains(t, out, "OLD=1 OK=0")
	assert.Contains(t, out, "2. The official modules are allowed, not installed: upgrade the hub")
}

// The state of the official modules (data/official-modules): what this installer was asked about. A re-run offers
// only what it never asked about, installs again only what it was asked to and could not, and never touches a module
// it installed, even one someone removed since.
func TestOfficialModulesState(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "data"), 0o700))
	state := filepath.Join(dir, "data", "official-modules")
	out, errOut, code := sh(t, moduleStub+`DIR=`+dir+`; outcomes=(ok fail)
MODULE_LIST=$(printf 'github.com/example/notes@main\tNotes\ngithub.com/example/tasks@main,stable\tTasks')
DECLINED=$(printf 'github.com/example/photos@v1\tPhotos')
add_modules`)
	require.Equal(t, 0, code, errOut+out)
	b, err := os.ReadFile(state) //nolint:gosec // G304: the test's own file
	require.NoError(t, err)
	assert.Equal(t, "github.com/example/photos@v1\tPhotos\tdeclined\n"+
		"github.com/example/notes@main\tNotes\tinstalled\n"+
		"github.com/example/tasks@main,stable\tTasks\tpending\n", string(b), "each repo keeps its line")
	fi, err := os.Stat(state)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())

	// The list has the three and a new one; Notes was removed in Admin since. The re-run asks about the new one only,
	// and installs Tasks again without asking.
	list := `curl() { printf '%s\n' 'github.com/example/notes@main # Notes' 'github.com/example/tasks@main # Tasks' \
	'github.com/example/photos@v1 # Photos' 'github.com/example/bell@main # Bell'; }
module_manifest() { printf 'id: x\negress: [api.example.com]\n'; }
`
	out, errOut, code = sh(t, list+`DIR=`+dir+`; MODULES=1; INTERACTIVE=1; answers=(y); ask_modules
printf 'LIST[%s]\n' "$MODULE_LIST"`)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "Installing again what an earlier run accepted but could not install: Tasks.\n")
	assert.Equal(t, 1, strings.Count(out, "ASKED"), out)
	assert.Contains(t, out, "  Bell                     github.com/example/bell@main\n")
	assert.NotContains(t, out, "  Notes ")
	assert.NotContains(t, out, "  Photos ")
	assert.Contains(t, out, "LIST[github.com/example/tasks@main,stable\tTasks\ngithub.com/example/bell@main\tBell]\n")

	// Nothing new: nothing asked, only the pending one.
	out, _, _ = sh(t, `curl() { printf '%s\n' 'github.com/example/notes@main' 'github.com/example/Tasks@v2'; }
DIR=`+dir+`; MODULES=1; INTERACTIVE=1; ask_modules; printf 'LIST[%s]\n' "$MODULE_LIST"`)
	assert.NotContains(t, out, "ASKED")
	assert.Contains(t, out, "LIST[github.com/example/tasks@main,stable\tTasks]\n", "the repo, whatever its case and refs")

	// --no-modules: nothing at all.
	out, _, _ = sh(t, `curl() { echo "CURL"; }; DIR=`+dir+`; MODULES=0; ask_modules; printf 'LIST[%s]\n' "$MODULE_LIST"`)
	assert.Equal(t, "LIST[]\n", out)
}

// Before asking, the installer shows each module's repo and what its manifest declares; yes installs (allows, builds
// and starts) them, no records the answer.
func TestAskModules(t *testing.T) {
	const stub = `DIR=/nonexistent; MODULES=1
curl() { printf '%s\n' 'github.com/example/notes@main # Notes' 'github.com/example/private@main # Private'; }
module_manifest() {
	case $1 in
	*notes*) printf 'id: notes\negress:\n  - api.example.com\nnotify: [alert]\nsecrets:\n  - NOTES_KEY\n' ;;
	esac
}
`
	out, errOut, code := sh(t, stub+`INTERACTIVE=1; answers=(y); ask_modules; printf 'LIST[%s] DECLINED[%s]\n' "$MODULE_LIST" "$DECLINED"`)
	require.Equal(t, 0, code, errOut)
	for _, want := range []string{
		"Installing a module adds its repository to the allowlist, then builds and starts it.",
		"  Notes                    github.com/example/notes@main\n" +
			"                           egress: api.example.com; notifications: alert; secrets: NOTES_KEY\n",
		"  Private                  github.com/example/private@main\n" +
			"                           (its manifest cannot be read from here; the install shows what it declares)\n",
		"ASKED: Install these modules (add them to the allowlist, build and start them)? [Y/n] ",
		"LIST[github.com/example/notes@main\tNotes\ngithub.com/example/private@main\tPrivate] DECLINED[]",
	} {
		assert.Contains(t, out, want)
	}
	out, _, _ = sh(t, stub+`INTERACTIVE=1; answers=(n); ask_modules; printf 'LIST[%s] DECLINED[%s]\n' "$MODULE_LIST" "$DECLINED"`)
	assert.Contains(t, out, "LIST[] DECLINED[github.com/example/notes@main\tNotes\ngithub.com/example/private@main\tPrivate]")
	// --yes: the same lines, and the default.
	out, _, _ = sh(t, stub+`INTERACTIVE=0; ask_modules`)
	assert.Contains(t, out, "egress: api.example.com; notifications: alert; secrets: NOTES_KEY\n")
	assert.Contains(t, out, "Install these modules (add them to the allowlist, build and start them)? yes (the default)\n")
}

func TestNextSteps(t *testing.T) {
	base := `DIR=/opt/family-hub; PUBLIC_URL=https://hub.example.com; MODE=caddy; `
	out, _, _ := sh(t, base+`SETUP_STATE=link; MODULES_OK=1; next_steps`)
	assert.Contains(t, out, "1. Open the setup link above on your phone")
	assert.Contains(t, out, "2. Sign in, open Admin and each module: under Access, Who can use it, pick the families")
	assert.Contains(t, out, "3. Everything at a glance")

	// A re-run: there is a superadmin already, and no link above.
	out, _, _ = sh(t, base+`SETUP_STATE=superadmin; MODULES_OK=0; next_steps`)
	assert.NotContains(t, out, "setup link above")
	assert.Contains(t, out, "1. Sign in at https://hub.example.com with your passkey.")
	assert.Contains(t, out, "2. Sign in, open Admin, Install a module")

	out, _, _ = sh(t, base+`SETUP_STATE=""; next_steps`)
	assert.NotContains(t, out, "setup link above")
	assert.Contains(t, out, "1. The link for your first passkey: cd /opt/family-hub && docker compose exec hub hub admin setup-link")
}

func TestSetupLinkState(t *testing.T) {
	out, _, _ := sh(t, `PUBLIC_URL=https://hub.example.com; dc() { echo "superadmin     set"; }; setup_link; echo "STATE=$SETUP_STATE"`)
	assert.Contains(t, out, "The hub has its superadmin already")
	assert.Contains(t, out, "STATE=superadmin")
	out, _, _ = sh(t, `dc() { case "$*" in *status) echo "superadmin     none yet: run" ;; *) echo "LINK $*" ;; esac; }
setup_link; echo "STATE=$SETUP_STATE"`)
	assert.Contains(t, out, "LINK exec -T hub hub admin --qr setup-link")
	assert.Contains(t, out, "STATE=link")
}

// interrupt runs code after sourcing get.sh, in a process group of its own as a terminal's job, and sends SIGINT to
// the whole group (a terminal's Ctrl-C) once the output holds marker; it returns the output and the exit code.
func interrupt(t *testing.T, code, marker string) (string, int) {
	t.Helper()
	script, err := filepath.Abs("get.sh")
	require.NoError(t, err)
	prelude := `source "$1"; WORK=$(mktemp -d); trap 'rm -rf "$WORK"' EXIT` + "\n"
	cmd := exec.CommandContext(t.Context(), "bash", "-c", prelude+code, "get-test", script) //nolint:gosec // test helper: runs this repo's script
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out lockedBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	require.NoError(t, cmd.Start())
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(out.String(), marker) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			t.Fatalf("no %q in %q", marker, out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.NoError(t, syscall.Kill(-cmd.Process.Pid, syscall.SIGINT))
	err = cmd.Wait()
	var ee *exec.ExitError
	require.ErrorAs(t, err, &ee, out.String())
	return out.String(), ee.ExitCode()
}

// lockedBuffer is a bytes.Buffer that a test reads while a process writes it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Ctrl-C outside the prompts (Caddy's first two minutes, cloudflared's registration, the modules' installs, anything
// else after the questions) ends the run with 1 and the command that finishes it, never silently with 130.
func TestInterrupted(t *testing.T) {
	const finish = "  curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash\n"
	out, code := interrupt(t, `MODE=caddy; PUBLIC_URL=https://hub.example.com; DIR=/opt/family-hub; INTERACTIVE=0
caddy_https() { return 1; }; trap interrupted INT; check_https`, "Waiting for Caddy's certificate")
	assert.Equal(t, 1, code, out)
	assert.Contains(t, out, "Family Hub runs on this server, but it is not reachable from outside: https://hub.example.com "+
		"has no working certificate yet")
	assert.Contains(t, out, finish)

	out, code = interrupt(t, `DIR=/opt/family-hub; dc() { case $1 in restart) echo RESTARTED ;; esac; }
trap interrupted INT; wait_connector`, "RESTARTED")
	assert.Equal(t, 1, code, out)
	assert.Contains(t, out, "not reachable from outside: the tunnel is set up, but cloudflared has not connected to "+
		"Cloudflare yet.")
	assert.Contains(t, out, finish)

	out, code = interrupt(t, `DIR=/opt/family-hub
dc() {
	case "$*" in
	"exec -T hub hub admin status") echo "deployer       ok, 0 modules" ;;
	"exec -T hub hub admin help") echo "  module install [--if-missing] <repo>@<ref>" ;;
	"exec -T hub hub admin module install"*) echo INSTALLING; sleep 30 ;;
	esac
}
trap interrupted INT; install_modules "github.com/example/notes@main"$'\t'Notes; echo "NOT REACHED"`, "INSTALLING")
	assert.Equal(t, 1, code, out)
	assert.Contains(t, out, "Stopped (Ctrl-C) while the official modules were being installed. The hub runs, and an "+
		"install that was under\nway goes on in it. To install the rest and get the setup link, run the same command again:\n"+finish)
	assert.NotContains(t, out, "NOT REACHED")

	out, code = interrupt(t, `trap interrupted INT; echo BUILDING; sleep 30`, "BUILDING")
	assert.Equal(t, 1, code, out)
	assert.Contains(t, out, "Stopped (Ctrl-C). Nothing is lost: to finish, run the same command again")
	assert.Contains(t, out, finish)
}

// Ctrl-C at the edge's "press Enter" prompt ends the run at once, with the command that finishes the install: a
// trap of SIGINT that only set a flag would wait for Enter, since bash restarts its read after the trap.
func TestEdgeInterrupted(t *testing.T) {
	script, err := filepath.Abs("get.sh")
	require.NoError(t, err)
	const code = `source "$1"
EDGE_DOWN="the Cloudflare Tunnel of hub.example.com is not connected"
trap edge_interrupted INT
echo waiting
IFS= read -r ANSWER
echo "read returned"`
	cmd := exec.CommandContext(t.Context(), "bash", "-c", code, "get-test", script) //nolint:gosec // test helper: runs this repo's script
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	defer func() { _ = stdin.Close() }()
	var out bytes.Buffer
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	line := make([]byte, len("waiting\n"))
	_, err = io.ReadFull(stdout, line)
	require.NoError(t, err)
	require.NoError(t, cmd.Process.Signal(os.Interrupt))
	_, _ = io.Copy(&out, stdout)
	err = cmd.Wait()
	var ee *exec.ExitError
	require.ErrorAs(t, err, &ee)
	assert.Equal(t, 1, ee.ExitCode())
	assert.NotContains(t, out.String(), "read returned")
	assert.Contains(t, out.String(), "Family Hub runs on this server, but it is not reachable from outside: the "+
		"Cloudflare Tunnel of hub.example.com is not connected.")
	assert.Contains(t, out.String(), "  curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash\n")
}

// The installer has the kernel load WireGuard now and at every boot when the module exists, for the hub's tunnels;
// a kernel without it, or with it built in, gets no line, and a failed modprobe is only a warning.
func TestLoadWireGuard(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "modules-load.d", "family-hub-wireguard.conf")
	stub := `MODULES_LOAD=` + filepath.Join(dir, "modules-load.d") + `
modprobe() { echo "MODPROBE $*"; }
`
	out, errOut, code := sh(t, stub+`modinfo() { printf 'filename: /lib/modules/6.8.0/kernel/drivers/net/wireguard/wireguard.ko.zst\n'; }
load_wireguard`)
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "MODPROBE wireguard")
	assert.Contains(t, out, "WireGuard: loaded, and at every boot ("+conf+")")
	raw, err := os.ReadFile(conf) //nolint:gosec // G304: the test's own file
	require.NoError(t, err)
	assert.Equal(t, "# Family Hub: WireGuard for the tunnels (docs/INSTALL.md)\nwireguard\n", string(raw))

	// Again: the line stays as it is.
	require.NoError(t, os.WriteFile(conf, []byte("wireguard\n"), 0o600))
	out, _, code = sh(t, stub+`modinfo() { echo "filename: /x/wireguard.ko"; }; load_wireguard`)
	assert.Equal(t, 0, code)
	assert.Contains(t, out, "MODPROBE wireguard")
	raw, err = os.ReadFile(conf) //nolint:gosec // G304: the test's own file
	require.NoError(t, err)
	assert.Equal(t, "wireguard\n", string(raw))

	// No module: nothing is written or loaded.
	none := t.TempDir()
	out, _, code = sh(t, `MODULES_LOAD=`+none+`; modprobe() { echo "MODPROBE $*"; }; modinfo() { return 1; }; load_wireguard`)
	assert.Equal(t, 0, code)
	assert.NotContains(t, out, "MODPROBE")
	assert.Contains(t, out, "the hub's tunnels will not be available on this server")
	entries, err := os.ReadDir(none)
	require.NoError(t, err)
	assert.Empty(t, entries)

	// Built in: nothing to load.
	out, _, code = sh(t, `MODULES_LOAD=`+none+`; modprobe() { echo "MODPROBE $*"; }
modinfo() { printf 'name: wireguard\nfilename:       (builtin)\n'; }; load_wireguard`)
	assert.Equal(t, 0, code)
	assert.NotContains(t, out, "MODPROBE")
	assert.Contains(t, out, "WireGuard: built into the kernel")

	// modprobe fails: a warning, and the boot loads it.
	out, errOut, code = sh(t, `MODULES_LOAD=`+t.TempDir()+`; modprobe() { return 1; }; modinfo() { echo ok; }; load_wireguard`)
	assert.Equal(t, 0, code)
	assert.Empty(t, out)
	assert.Contains(t, errOut, "modprobe wireguard failed; it is loaded at the next boot")
}

// Where systemd-networkd manages the network, the installer keeps it from deleting the tunnel daemon's ip rules and
// routes: a drop-in with the keys this systemd knows, written once.
func TestNetworkdKeepForeign(t *testing.T) {
	stub := func(dir, version, active string) string {
		return `NETWORKD_CONF=` + dir + `
systemctl() {
  case $1 in
    is-active) [ "` + active + `" = yes ] ;;
    --version) printf 'systemd ` + version + `\n+PAM +AUDIT -APPARMOR\n' ;;
  esac
}
networkd_keep_foreign`
	}
	dir := filepath.Join(t.TempDir(), "networkd.conf.d")
	conf := filepath.Join(dir, "family-hub.conf")
	out, errOut, code := sh(t, stub(dir, "255 (255.4-1ubuntu8)", "yes"))
	require.Equal(t, 0, code, errOut)
	assert.Contains(t, out, "systemd-networkd: keeps the tunnels' rules and routes from its next start ("+conf+")")
	raw, err := os.ReadFile(conf) //nolint:gosec // G304: the test's own file
	require.NoError(t, err)
	assert.Equal(t, "# Family Hub: the tunnel daemon's ip rules and routes are not networkd's to delete (docs/INSTALL.md)\n"+
		"[Network]\nManageForeignRoutingPolicyRules=no\nManageForeignRoutes=no\n", string(raw))

	// Run again: nothing to write, nothing said.
	out, _, code = sh(t, stub(dir, "255 (255.4-1ubuntu8)", "yes"))
	assert.Equal(t, 0, code)
	assert.Empty(t, out)

	// systemd 246 to 248 knows only ManageForeignRoutes=.
	old := filepath.Join(t.TempDir(), "d")
	_, _, code = sh(t, stub(old, "247 (247.3-7+deb11u4)", "yes"))
	assert.Equal(t, 0, code)
	raw, err = os.ReadFile(filepath.Join(old, "family-hub.conf")) //nolint:gosec // G304: the test's own file
	require.NoError(t, err)
	assert.Contains(t, string(raw), "[Network]\nManageForeignRoutes=no\n")
	assert.NotContains(t, string(raw), "RoutingPolicyRules")

	// Older still, or networkd not running: no drop-in.
	for _, c := range []struct{ version, active string }{{"245 (245.4)", "yes"}, {"255 (255.4)", "no"}} {
		none := filepath.Join(t.TempDir(), "d")
		_, _, code = sh(t, stub(none, c.version, c.active))
		assert.Equal(t, 0, code)
		assert.NoDirExists(t, none, "%v", c)
	}
}
