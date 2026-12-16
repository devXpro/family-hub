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
	"testing"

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
wait_connector() { echo CONNECTOR; }
`

func TestConnectTunnelExpiredLink(t *testing.T) {
	// Someone at the terminal gets a fresh link and connects.
	out, errOut, code := sh(t, tunnelStub+`INTERACTIVE=1; outcomes=(expired ok); connect_tunnel; echo "DOWN=[$EDGE_DOWN]"`)
	require.Equal(t, 0, code, errOut)
	assert.Equal(t, 2, strings.Count(out, "CONNECT --hostname hub.example.com\n"), out)
	assert.Contains(t, out, "The link expired before Cloudflare was authorized.\nASKED: Press Enter for a new link, "+
		"Ctrl-C to stop: \n")
	assert.Contains(t, errOut, "the Cloudflare authorization did not complete")
	assert.Contains(t, out, "CONNECTOR\n")
	assert.Contains(t, out, "Required: a Cloudflare Cache Rule")
	assert.Contains(t, out, "DOWN=[]")

	// With --yes nobody is asked: the hub is not reachable, and the run ends with the command that finishes it.
	out, _, code = sh(t, tunnelStub+`INTERACTIVE=0; outcomes=(expired); connect_tunnel; echo "DOWN=[$EDGE_DOWN]"; unreachable`)
	require.Equal(t, 0, code)
	assert.Equal(t, 1, strings.Count(out, "CONNECT "))
	assert.NotContains(t, out, "ASKED")
	assert.NotContains(t, out, "CONNECTOR")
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

// A re-run whose tunnel is set up: nothing to do while cloudflared runs; a stopped cloudflared is started and waited
// for.
func TestConnectTunnelConnected(t *testing.T) {
	const connected = `MODE=tunnel; PUBLIC_URL=https://hub.example.com
dc() {
	case "$*" in
	"exec -T hub hub admin status") echo "tunnel         hub.example.com via family-hub-hub-example-com (6ff42ae2-765d-4adf-8112-31c55c1551ef)" ;;
	"ps --status running -q cloudflared") [ "$running" = 0 ] || echo 0123456789ab ;;
	*) echo "unexpected dc $*" >&2; return 1 ;;
	esac
}
wait_connector() { echo CONNECTOR; }
`
	out, errOut, code := sh(t, connected+`running=1; connect_tunnel; echo "DOWN=[$EDGE_DOWN]"`)
	assert.Equal(t, 0, code)
	assert.Empty(t, errOut)
	assert.Equal(t, "The Cloudflare Tunnel of hub.example.com is set up.\nDOWN=[]\n", out)
	out, _, _ = sh(t, connected+`running=0; connect_tunnel`)
	assert.Equal(t, "The Cloudflare Tunnel of hub.example.com is set up.\nCONNECTOR\n", out)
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
	"exec -T deployer deployer allow add "*) echo "added ${*:7}" ;;
	"exec -T hub hub admin module install --if-missing "*)
		echo "INSTALL ${*:9}"
		local o=${outcomes[$installs]:-ok}
		installs=$((installs + 1))
		if [ "$o" = fail ]; then
			echo "hub admin module install: Tasks was not installed: building the image failed: exit status 1" >&2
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
			"  - Tasks was not installed: building the image failed: exit status 1\n",
		"The hub works without them. To try again, run the same command again (it installs only what is missing):\n" +
			"  curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash\n",
	} {
		assert.Contains(t, out, want)
	}
	assert.NotContains(t, out, "NONE FAILED")
	assert.Contains(t, errOut, "hub admin module install: Tasks was not installed", "the error as the hub said it")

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
