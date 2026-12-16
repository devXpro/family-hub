package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/mcp-gatekeeper/adminsock"
	"github.com/devXpro/mcp-gatekeeper/tunnel/cloudflare"

	"github.com/devXpro/family-hub/internal/core"
)

const testTunnelID = "6ff42ae2-765d-4adf-8112-31c55c1551ef"

// fakeCF plays cloudflared for the tunnel commands: login prints the link and saves a certificate (or waits on block,
// or fails), create writes the credentials, route dns answers dnsOut, delete succeeds.
type fakeCF struct {
	mu        sync.Mutex
	calls     []string
	block     chan struct{} // login waits for it to close, or for its context
	waiting   chan struct{} // closed when a login waits on block
	loginFail bool
	dnsOut    string
}

func (f *fakeCF) Run(ctx context.Context, env, args []string, line func(string)) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, strings.Join(args, " "))
	block := f.block
	f.mu.Unlock()
	value := func(key string) string {
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, key+"="); ok {
				return v
			}
		}
		return ""
	}
	switch args[1] {
	case "login":
		line("https://dash.cloudflare.com/argotunnel?aud=&callback=https%3A%2F%2Flogin.cloudflareaccess.org%2Fabc")
		if block != nil {
			close(f.waiting)
			select {
			case <-ctx.Done():
				return "context canceled\n", ctx.Err()
			case <-block:
			}
		}
		if f.loginFail {
			return "Failed to fetch resource\n", errors.New("exit status 1")
		}
		cert := value("TUNNEL_ORIGIN_CERT")
		if err := os.MkdirAll(filepath.Dir(cert), 0o700); err != nil {
			return "", err
		}
		return "", os.WriteFile(cert, []byte("CERT"), 0o600)
	case "create":
		return "", os.WriteFile(args[3], []byte(`{"TunnelID":"`+testTunnelID+`"}`), 0o600)
	case "route":
		if f.dnsOut != "" {
			return f.dnsOut, errors.New("exit status 1")
		}
		return "Added CNAME\n", nil
	case "delete":
		return "", nil
	}
	return "", errors.New("unexpected " + strings.Join(args, " "))
}

func withFakeCF(t *testing.T, h *harness, f *fakeCF) {
	t.Helper()
	tunnel, err := cloudflare.New(cloudflare.Options{Runner: f, Dir: h.c.cfg.TunnelDir, Service: h.c.cfg.TunnelService,
		TempDir: t.TempDir(), NamePrefix: tunnelNamePrefix, StartHint: tunnelStartHint, StopHint: tunnelStopHint})
	require.NoError(t, err)
	h.c.tunnel = tunnel
}

// The installer tells an expired authorization and an existing DNS record from other failures by these words of
// the command's error: keep them in step with deploy/get.sh.
func TestCloudflareConnectErrorsTheInstallerReads(t *testing.T) {
	h := newHarness(t, fakeRegistry{})
	withFakeCF(t, h, &fakeCF{loginFail: true})
	out, err := h.run(t, "cloudflare connect", "--hostname", "hub.example.com")
	require.ErrorIs(t, err, cloudflare.ErrNotAuthorized)
	assert.Contains(t, err.Error(), "authorization did not complete")
	assert.Contains(t, out, "https://dash.cloudflare.com/argotunnel")
	assert.Contains(t, out, "cloudflared waits for it for several minutes")

	withFakeCF(t, h, &fakeCF{dnsOut: "Failed to add route: code: 1003, reason: An A, AAAA, or CNAME record with that " +
		"host already exists.\n"})
	_, err = h.run(t, "cloudflare connect", "--hostname", "hub.example.com")
	require.ErrorIs(t, err, cloudflare.ErrDNSRecordExists)
	assert.Contains(t, err.Error(), "already has a DNS record")
	assert.Empty(t, h.st.AuditEntries())

	f := &fakeCF{}
	withFakeCF(t, h, f)
	out, err = h.run(t, "cloudflare connect", "--hostname", "hub.example.com", "--overwrite-dns")
	require.NoError(t, err, out)
	assert.Contains(t, f.calls, "tunnel route dns --overwrite-dns "+testTunnelID+" hub.example.com")
	entries := h.st.AuditEntries()
	require.Len(t, entries, 1)
	assert.Equal(t, "admin.cloudflare.connect", entries[0].Action)
}

// A connect still waiting for its authorization (its operator pressed Ctrl-C, and docker compose exec left it
// running) gives way to the next one.
func TestCloudflareConnectNewestWins(t *testing.T) {
	h := newHarness(t, fakeRegistry{})
	first := &fakeCF{block: make(chan struct{}), waiting: make(chan struct{})}
	withFakeCF(t, h, first)
	done := make(chan error, 1)
	go func() {
		_, err := h.run(t, "cloudflare connect", "--hostname", "hub.example.com")
		done <- err
	}()
	select {
	case <-first.waiting:
	case <-time.After(10 * time.Second):
		t.Fatal("the first connect never waited for its authorization")
	}

	// The same connector (the hub has one): the second login answers at once.
	first.mu.Lock()
	first.block = nil
	first.mu.Unlock()
	var out bytes.Buffer
	cmd := commandNamed(t, h, "cloudflare connect")
	err := cmd.Run(t.Context(), adminsock.Invocation{Args: []string{"--hostname", "hub.example.com"}, Out: &out})
	require.NoError(t, err, out.String())
	assert.Contains(t, out.String(), "Stopping an earlier `cloudflare connect` or `disconnect` that still waits")
	select {
	case err := <-done:
		require.ErrorIs(t, err, cloudflare.ErrNotAuthorized, "the first one ended without its authorization")
	case <-time.After(10 * time.Second):
		t.Fatal("the first connect did not end")
	}
	rec, err := cloudflare.ReadRecord(h.c.cfg.TunnelDir)
	require.NoError(t, err)
	assert.Equal(t, "hub.example.com", rec.Hostname)
}

func commandNamed(t *testing.T, h *harness, name string) adminsock.Command {
	t.Helper()
	for _, c := range h.c.list() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no command %q", name)
	return adminsock.Command{}
}

func TestCloudflareDisconnect(t *testing.T) {
	h := newHarness(t, fakeRegistry{})
	f := &fakeCF{}
	withFakeCF(t, h, f)
	_, err := h.run(t, "cloudflare disconnect")
	require.ErrorIs(t, err, core.ErrNotFound, "the admin socket's not_found")
	assert.Equal(t, "this hub has no Cloudflare Tunnel to disconnect (data/tunnel names none)", err.Error())
	require.ErrorIs(t, err, cloudflare.ErrNotConnected)
	assert.Empty(t, f.calls, "cloudflared never ran")

	_, err = h.run(t, "cloudflare connect", "--hostname", "hub.example.com")
	require.NoError(t, err)
	_, err = h.run(t, "cloudflare disconnect", "extra")
	require.ErrorIs(t, err, adminsock.ErrUsage)

	// The certificate holds no token here, so the DNS record stays: the tunnel and its files still go.
	f.calls = nil
	out, err := h.run(t, "cloudflare disconnect")
	require.ErrorIs(t, err, cloudflare.ErrDNSRecordKept)
	assert.Contains(t, err.Error(), "delete its CNAME in the Cloudflare dashboard")
	assert.Equal(t, []string{"tunnel login", "tunnel delete -f " + testTunnelID}, f.calls)
	assert.Contains(t, out, "Stop the tunnel's connector: docker compose stop cloudflared")
	rec, err := cloudflare.ReadRecord(h.c.cfg.TunnelDir)
	require.NoError(t, err)
	assert.Equal(t, cloudflare.Record{}, rec)
	entries := h.st.AuditEntries()
	require.Len(t, entries, 2)
	assert.Equal(t, "admin.cloudflare.disconnect", entries[1].Action)
	assert.Equal(t, "hub.example.com", entries[1].Target)
	assert.Equal(t, testTunnelID, entries[1].Detail["tunnel"])

	// The status row has no tunnel any more.
	out, err = h.run(t, "status")
	require.NoError(t, err)
	assert.Contains(t, out, "not connected")
}
