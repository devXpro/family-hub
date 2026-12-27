// Package deploy_test tests the pure functions of deploy/get.sh, the one-command installer: the URL check, the mode
// choice and the official-modules list parser. Each test sources the script in bash (which runs no main when
// sourced) and calls one function.
package deploy_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// call sources get.sh and runs fn with args and stdin; it returns stdout, stderr and the exit code.
func call(t *testing.T, stdin, fn string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	script, err := filepath.Abs("get.sh")
	require.NoError(t, err)
	// $0 is not the script's path, so the script sees itself sourced and runs no main.
	all := append([]string{"-c", `f=$1; shift; source "$f" && "$@"`, "get-test", script, fn}, args...)
	cmd := exec.CommandContext(t.Context(), "bash", all...) //nolint:gosec // test helper: runs this repo's script
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		code = exit.ExitCode()
	default:
		require.NoError(t, err)
	}
	return out.String(), errOut.String(), code
}

func TestSourcingRunsNothing(t *testing.T) {
	out, errOut, code := call(t, "", "true")
	assert.Equal(t, 0, code)
	assert.Empty(t, out)
	assert.Empty(t, errOut)
}

func TestNormalizeURL(t *testing.T) {
	good := map[string]string{
		"https://hub.example.com":       "https://hub.example.com",
		"hub.example.com":               "https://hub.example.com",
		"  HTTPS://Hub.Example.COM/  ":  "https://hub.example.com",
		"https://hub.example.com:8443":  "https://hub.example.com:8443",
		"https://a-b.c-d.example.co.uk": "https://a-b.c-d.example.co.uk",
		"https://xn--bcher-kva.example": "https://xn--bcher-kva.example",
	}
	for in, want := range good {
		out, _, code := call(t, "", "normalize_url", in)
		assert.Equal(t, 0, code, in)
		assert.Equal(t, want+"\n", out, in)
	}
	bad := []string{
		"",
		"http://hub.example.com",                              // https only
		"ftp://hub.example.com",                               //
		"https://localhost",                                   // passkeys need a domain
		"https://203.0.113.7",                                 // an IP address
		"https://hub.example.com/path",                        // no path
		"https://hub.example.com?x=1",                         // no query
		"https://user@hub.example.com",                        // no user info
		"https://-hub.example.com",                            // a label starts with a letter or digit
		"https://hub-.example.com",                            // and ends with one
		"https://hub..example.com",                            // no empty label
		"https://hub_1.example.com",                           // no underscore
		"https://hub.example.com:0",                           // ports 1-65535
		"https://hub.example.com:70000",                       //
		"https://hub.example.com:",                            //
		"https://hub.example.com.",                            // no trailing dot
		"https://hub.example.123",                             // the last label starts with a letter
		"https://hub example.com",                             //
		"https://hub.example.com\n:80 {}",                     // nothing that could reach the Caddyfile as tokens
		"https://" + strings.Repeat("a", 64) + ".example.com", // a label is at most 63
	}
	for _, in := range bad {
		out, _, code := call(t, "", "normalize_url", in)
		assert.NotEqual(t, 0, code, "%q", in)
		assert.Empty(t, out, "%q", in)
	}
}

func TestURLFitsMode(t *testing.T) {
	cases := []struct {
		url, mode string
		ok        bool
	}{
		{"https://hub.example.com", "caddy", true},
		{"https://hub.example.com", "tunnel", true},
		{"https://hub.example.com", "proxy", true},
		{"https://hub.example.com:8443", "proxy", true},
		{"https://hub.example.com:8443", "caddy", false},
		{"https://hub.example.com:443", "tunnel", false},
	}
	for _, c := range cases {
		_, _, code := call(t, "", "url_fits_mode", c.url, c.mode)
		assert.Equal(t, c.ok, code == 0, "%s in %s mode", c.url, c.mode)
	}
	out, _, _ := call(t, "", "url_host", "https://hub.example.com:8443")
	assert.Equal(t, "hub.example.com\n", out)
	out, _, _ = call(t, "", "url_port", "https://hub.example.com")
	assert.Empty(t, out)
}

func TestParseMode(t *testing.T) {
	want := map[string]string{
		"": "caddy", "1": "caddy", "a": "caddy", "Caddy": "caddy", "\tcaddy": "caddy",
		"2": "tunnel", "b": "tunnel", "tunnel": "tunnel", "cloudflare": "tunnel",
		"3": "proxy", "c": "proxy", "PROXY": "proxy",
	}
	for in, mode := range want {
		out, _, code := call(t, "", "parse_mode", in)
		assert.Equal(t, 0, code, "%q", in)
		assert.Equal(t, mode+"\n", out, "%q", in)
	}
	for _, in := range []string{"4", "nginx", "caddy tunnel"} {
		_, _, code := call(t, "", "parse_mode", in)
		assert.NotEqual(t, 0, code, "%q", in)
	}
}

// TestModeFromCompose reads the mode of an existing stack from the include list install.sh writes.
func TestModeFromCompose(t *testing.T) {
	header := "name: family-hub\ninclude:\n  - path:\n      - src/deploy/compose.yml\n"
	cases := []struct{ mode, text string }{
		{"tunnel", header +
			"      # - src/deploy/compose.proxy.yml   # proxy mode (and Caddy mode, with the next line)\n" +
			"      # - src/deploy/compose.caddy.yml   # Caddy mode\n    env_file: .env\n"},
		{"proxy", header + "      - src/deploy/compose.proxy.yml\n" +
			"      # - src/deploy/compose.caddy.yml   # Caddy mode\n    env_file: .env\n"},
		{"caddy", header + "      - src/deploy/compose.proxy.yml\n      - src/deploy/compose.caddy.yml\n" +
			"    env_file: .env\n"},
		// A stack installed before Caddy mode.
		{"tunnel", header + "      # - src/deploy/compose.proxy.yml   # proxy mode\n    env_file: .env\n"},
	}
	for _, c := range cases {
		f := filepath.Join(t.TempDir(), "compose.yml")
		require.NoError(t, os.WriteFile(f, []byte(c.text), 0o600))
		out, _, code := call(t, "", "mode_from_compose", f)
		assert.Equal(t, 0, code)
		assert.Equal(t, c.mode+"\n", out, c.text)
	}
}

func TestAnswerYes(t *testing.T) {
	cases := []struct {
		answer, def string
		code        int
	}{
		{"", "y", 0}, {"", "n", 1}, {"y", "n", 0}, {"YES", "n", 0}, {" n ", "y", 1}, {"No", "y", 1},
		{"maybe", "y", 2}, {"yy", "n", 2},
	}
	for _, c := range cases {
		_, _, code := call(t, "", "answer_yes", c.answer, c.def)
		assert.Equal(t, c.code, code, "%q default %s", c.answer, c.def)
	}
}

func TestParseModules(t *testing.T) {
	list := strings.Join([]string{
		"# Family Hub: the official modules",
		"",
		"github.com/example/notes@main # Notes",
		"github.com/example/tasks@main,stable\r",
		"  github.com/example/photos@v1   #   Photo album  ",
		"github.com/example/*@main # a wildcard is refused",
		"github.com/example/nope # no refs: refused",
		"https://github.com/example/notes@main # a scheme is refused",
		"github.com/example/notes@main;rm -rf / # junk is refused",
		"github.com/example/bell@main # Bell \x1b[31mred\x07",
		"example.org/team/calendar@release/2026 # Calendar",
	}, "\n") // no newline after the last line
	out, errOut, code := call(t, list, "parse_modules")
	assert.Equal(t, 0, code)
	assert.Equal(t, strings.Join([]string{
		"github.com/example/notes@main\tNotes",
		"github.com/example/tasks@main,stable\ttasks",
		"github.com/example/photos@v1\tPhoto album",
		"github.com/example/bell@main\tBell [31mred",
		"example.org/team/calendar@release/2026\tCalendar",
	}, "\n")+"\n", out)
	for _, line := range []string{"line 6", "line 7", "line 8", "line 9"} {
		assert.Contains(t, errOut, line+": not host/owner/repo@ref,ref; skipped")
	}

	var many strings.Builder
	for i := range 60 {
		many.WriteString("github.com/example/m" + strconv.Itoa(i) + "@main\n")
	}
	out, errOut, _ = call(t, many.String(), "parse_modules")
	assert.Equal(t, 50, strings.Count(out, "\n"))
	assert.Contains(t, errOut, "more than 50 entries")

	out, _, _ = call(t, "github.com/example/long@main # "+strings.Repeat("x", 100)+"\n", "parse_modules")
	assert.Equal(t, "github.com/example/long@main\t"+strings.Repeat("x", 60)+"\n", out)
}

// valid_entry follows the deployer's own rules (internal/deployer/allow): nothing git would read as an option or a
// revision expression gets through.
func TestValidEntry(t *testing.T) {
	for _, e := range []string{
		"github.com/example/notes@main",
		"github.com/example/notes@main,stable",
		"github.com/Example/Notes.js@v1.2.0",
		"example.org/team/calendar@release/2026",
		"git.example.co.uk/a-b/c_d@feature/x-1",
		"github.com/example/notes@_draft",
		"github.com/example/notes@0123456789abcdef0123456789abcdef01234567",
	} {
		_, _, code := call(t, "", "valid_entry", e)
		assert.Equal(t, 0, code, e)
	}
	for _, e := range []string{
		"github.com/example/notes",          // no refs
		"github.com/example/notes@",         //
		"github.com/example/notes@-main",    // an option to git
		"github.com/example/notes@main,-v1", //
		"github.com/example/notes@a..b",     // a range
		"github.com/example/notes@a//b",     //
		"github.com/example/notes@main/",    //
		"github.com/example/notes@v1.",      //
		"github.com/example/notes@main.lock",
		"github.com/example/notes@main,",  // an empty ref
		"github.com/example/notes@,main",  //
		"github.com/example/notes@a,,b",   //
		"github.com/example/notes@ma in",  //
		"github.com/example/notes@main@x", //
		"github.com/example/..@main",      // a repo of dots
		"github.com/../notes@main",        //
		"github.com/-example/notes@main",  // an owner that starts with a dash
		"github.com/example/-notes@main",  //
		"github.com/example/.notes@main",  //
		"-github.com/example/notes@main",  // a host that starts with a dash
		"github..com/example/notes@main",  //
		"GitHub.com/example/notes@main",   // a host in capitals
		"github.com/example/*@main",       // a wildcard
		"github.com/example/notes/x@main", // a path
		"https://github.com/example/notes@main",
	} {
		_, _, code := call(t, "", "valid_entry", e)
		assert.NotEqual(t, 0, code, "%q", e)
	}
}

// manifest_caps says in one line what a hub-module.yaml declares: egress, notify, secrets, as block or flow lists,
// with comments, quotes, CRLF and control characters dropped, and nothing of the other keys.
func TestManifestCaps(t *testing.T) {
	manifest := strings.Join([]string{
		"contract: 1",
		"id: telegram",
		"name: Telegram # the name",
		"egress:",
		"  - api.telegram.org   # the Bot API",
		`  - "*.telegram.org"`,
		"notify: [alert, 'call']",
		"secrets:",
		"  - TG_API_ID\r",
		"  - TG_\x1b[31mHASH",
		"tools:",
		"  - name: send",
		"    egress: not-a-top-level-key",
		"storage:",
		"  database: postgres",
	}, "\n")
	out, _, code := call(t, manifest, "manifest_caps")
	assert.Equal(t, 0, code)
	assert.Equal(t, "egress: api.telegram.org, *.telegram.org; notifications: alert, call; secrets: TG_API_ID, "+
		"TG_[31mHASH\n", out)

	out, _, _ = call(t, "id: notes\negress: []\nnotify:\nsecrets: [ ]\n", "manifest_caps")
	assert.Equal(t, "egress: none declared; no notifications; no secrets\n", out)
	out, _, _ = call(t, "secrets: KEY\negress: api.example.com\n", "manifest_caps")
	assert.Equal(t, "egress: api.example.com; no notifications; secrets: KEY\n", out)
	out, _, _ = call(t, "egress: ["+strings.Repeat("a.example.com,", 40)+"]\n", "manifest_caps")
	assert.LessOrEqual(t, len(out), 301, "one line of at most 300 characters")
}

func TestClean(t *testing.T) {
	out, _, code := call(t, "a\x1b[31mb\x07\tc\nd\r\x7f\x00e\n", "clean")
	assert.Equal(t, 0, code)
	assert.Equal(t, "a[31mb\tc\nde\n", out)
}

// --proxy-ca takes a readable PEM certificate, in proxy mode only.
func TestProxyCAFlag(t *testing.T) {
	dir := t.TempDir()
	ca := filepath.Join(dir, "origin-ca.pem")
	require.NoError(t, os.WriteFile(ca, []byte("-----BEGIN CERTIFICATE-----\nX\n-----END CERTIFICATE-----\n"), 0o600))
	notPEM := filepath.Join(dir, "key.txt")
	require.NoError(t, os.WriteFile(notPEM, []byte("hello\n"), 0o600))
	script, err := filepath.Abs("get.sh")
	require.NoError(t, err)
	run := func(code string) (string, int) {
		cmd := exec.CommandContext(t.Context(), "bash", "-c", `source "$1"; `+code, "get-test", script) //nolint:gosec // test helper
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return string(out), ee.ExitCode()
		}
		require.NoError(t, err)
		return string(out), 0
	}
	out, code := run(`parse_args --proxy-ca origin-ca.pem --yes; echo "CA=$PROXY_CA"`)
	assert.Equal(t, 0, code, out)
	assert.Contains(t, out, "CA="+ca, "made absolute")
	out, code = run(`parse_args --proxy-ca key.txt`)
	assert.Equal(t, 1, code)
	assert.Contains(t, out, "--proxy-ca key.txt is not a readable PEM certificate")
	out, code = run(`parse_args --proxy-ca missing.pem`)
	assert.Equal(t, 1, code)
	assert.Contains(t, out, "is not a readable PEM certificate")
	out, code = run(`parse_args --proxy-ca origin-ca.pem --yes --public-url https://hub.example.com --mode caddy; wizard`)
	assert.Equal(t, 1, code)
	assert.Contains(t, out, "--proxy-ca belongs to proxy mode")
	out, code = run(`parse_args --proxy-ca origin-ca.pem --yes --public-url https://hub.example.com --mode proxy; wizard; echo OK`)
	assert.Equal(t, 0, code, out)
	assert.Contains(t, out, "OK")
}

func TestForeignAddrs(t *testing.T) {
	out, _, _ := call(t, "", "foreign_addrs", "203.0.113.7 2001:db8::7", "10.0.0.5 203.0.113.7 2001:db8::7")
	assert.Empty(t, out)
	out, _, _ = call(t, "", "foreign_addrs", "203.0.113.7 198.51.100.9", "203.0.113.70 203.0.113.7")
	assert.Equal(t, "198.51.100.9\n", out)
	out, _, _ = call(t, "", "foreign_addrs", "203.0.113.7", "")
	assert.Equal(t, "203.0.113.7\n", out)
}

func TestVersionAtLeast(t *testing.T) {
	cases := []struct {
		v  string
		ok bool
	}{
		{"28.0.2", true}, {"28.0.10", true}, {"28.1.0", true}, {"29.0.0", true},
		{"28.0.1", false}, {"27.5.1", false}, {"20.10.24+dfsg1", false}, {"28.0", false},
	}
	for _, c := range cases {
		_, _, code := call(t, "", "version_at_least", c.v, "28.0.2")
		assert.Equal(t, c.ok, code == 0, c.v)
	}
}
