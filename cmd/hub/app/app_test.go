package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/adminsock"
	"github.com/devXpro/mcp-gatekeeper/people/actorname"
	gkstore "github.com/devXpro/mcp-gatekeeper/store"
	"github.com/devXpro/mcp-gatekeeper/tunnel/cloudflare"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/live"
	"github.com/devXpro/family-hub/internal/modreq"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/internal/tunnels"
	"github.com/devXpro/family-hub/internal/workers"
	"github.com/devXpro/family-hub/pkg/contract"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	cfg, err := config.Load(map[string]string{
		"FH_PUBLIC_URL": "https://hub.example.com", "FH_MONGO_URI_FILE": "/nonexistent/mongo.uri",
		"FH_DATA_DIR": t.TempDir(), "FH_TUNNEL_DIR": filepath.Join(t.TempDir(), "tunnel"),
	})
	require.NoError(t, err)
	return cfg
}

// TestGraph checks that every module's needs are met, without building anything (no Mongo, no files).
func TestGraph(t *testing.T) {
	require.NoError(t, fx.ValidateApp(Options(testConfig(t), zap.NewNop()), httpx.Serve))
}

func TestStampedStore(t *testing.T) {
	st := admintest.NewStore()
	ctx := context.Background()
	require.NoError(t, st.People().Create(ctx, core.Person{ID: "per_a", AccountID: "acc_a", Name: "Alice"}))
	s := stampAudit(fxtest.NewLifecycle(t), st, zap.NewNop())
	require.NoError(t, s.Audit().Append(ctx, core.AuditEntry{Actor: "per_a", Action: "auth.login"}))
	require.NoError(t, s.Tx(ctx, func(ctx context.Context) error {
		return s.Audit().Append(ctx, core.AuditEntry{Actor: "per_a", Action: "oauth.grant.create"})
	}))
	require.NoError(t, s.Audit().Append(ctx, core.AuditEntry{Action: "admin.identity.rotate"}))
	got := st.AuditEntries()
	require.Len(t, got, 3)
	for _, e := range got[:2] {
		name, _ := actorname.Split(e)
		assert.Equal(t, "Alice", name, e.Action)
	}
	assert.Empty(t, got[2].Detail[actorname.Key], "no actor, no name")
}

// TestLoginFailsAreCapped: failed anonymous sign-ins from a burst of address groups get 30 entries of their
// own, then about one a minute; the rest are added up into one entry without an address a minute. Other entries,
// and failures of a known account, always pass.
func TestLoginFailsAreCapped(t *testing.T) {
	st := admintest.NewStore()
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	f := newLoginFails(func() time.Time { return now })
	s := stampedStore{Store: st, fails: f}
	fail := func(ip string, count int) core.AuditEntry {
		return core.AuditEntry{At: now, Action: actionLoginFail, IP: ip, Detail: map[string]string{"count": strconv.Itoa(count)}}
	}
	for i := range 1000 {
		require.NoError(t, s.Audit().Append(ctx, fail(fmt.Sprintf("2001:db8:0:%x::/64", i), 2)))
	}
	require.NoError(t, s.Audit().Append(ctx, core.AuditEntry{At: now, Action: "auth.login"}))
	require.NoError(t, s.Audit().Append(ctx, core.AuditEntry{At: now, AccountID: "acc_a", Action: actionLoginFail}))
	require.Len(t, st.AuditEntries(), 32, "30 groups of their own, the sign-in and the account's own entry")

	f.flush(ctx, st.Audit(), zap.NewNop())
	got := st.AuditEntries()
	require.Len(t, got, 33)
	held := got[32]
	assert.Equal(t, actionLoginFail, held.Action)
	assert.Empty(t, held.IP)
	assert.Empty(t, held.AccountID)
	assert.Equal(t, strconv.Itoa(970*2), held.Detail["count"])
	f.flush(ctx, st.Audit(), zap.NewNop())
	assert.Len(t, st.AuditEntries(), 33, "nothing held, nothing written")

	// An hour on, the bucket is full again.
	now = now.Add(time.Hour)
	for i := range 100 {
		require.NoError(t, s.Audit().Append(ctx, fail(fmt.Sprintf("192.0.2.%d", i), 1)))
	}
	f.flush(ctx, st.Audit(), zap.NewNop())
	got = st.AuditEntries()
	require.Len(t, got, 33+30+1, "the bucket holds at most 30")
	assert.Equal(t, "70", got[len(got)-1].Detail["count"])
}

// TestLoginFailsFlushAtStop: the hub writes the failures it held back when it stops.
func TestLoginFailsFlushAtStop(t *testing.T) {
	st := admintest.NewStore()
	lc := fxtest.NewLifecycle(t)
	s := stampAudit(lc, st, zap.NewNop())
	lc.RequireStart()
	for i := range 40 {
		require.NoError(t, s.Audit().Append(t.Context(), core.AuditEntry{At: time.Now().UTC(), Action: actionLoginFail,
			IP: fmt.Sprintf("192.0.2.%d", i), Detail: map[string]string{"count": "1"}}))
	}
	require.Len(t, st.AuditEntries(), 30)
	lc.RequireStop()
	got := st.AuditEntries()
	require.Len(t, got, 31)
	assert.Empty(t, got[30].IP)
	assert.Equal(t, "10", got[30].Detail["count"])
}

type fakeKeys struct {
	rotated int
	err     error
}

func (k *fakeKeys) Rotate() (string, error) {
	if k.err != nil {
		return "", k.err
	}
	k.rotated++
	return "kid-new", nil
}

func (k *fakeKeys) JWKS() []byte { return []byte(`{"keys":[{"kid":"kid-new"},{"kid":"kid-old"}]}`) }

type fakeRegistry struct {
	mods []core.Module
	mans map[core.ModuleID]contract.Manifest
	err  error
}

func (r fakeRegistry) Get(_ context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) {
	for _, m := range r.mods {
		if m.ID == id {
			return m, r.mans[id], nil
		}
	}
	return core.Module{}, contract.Manifest{}, core.ErrNotFound
}

func (r fakeRegistry) List(context.Context) ([]core.Module, error) { return r.mods, r.err }

func (r fakeRegistry) Enabled(context.Context, core.AccountID, core.ModuleID) (bool, error) {
	return false, nil
}

func (r fakeRegistry) Allowed(context.Context, core.Person, core.ModuleID) (bool, error) {
	return true, nil
}

func (r fakeRegistry) May(context.Context, core.Person, core.ModuleID) (bool, error) {
	return false, nil
}

// scriptedDeployer is the admin tests' fake deployer whose Job answers come from a script, in order (the last one
// again and again), so a test walks a job through its steps; without a script it answers as the fake does.
type scriptedDeployer struct {
	*admintest.Deployer
	mu     sync.Mutex
	script []deployapi.Job
	asked  int
}

func (d *scriptedDeployer) setScript(jobs ...deployapi.Job) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.script, d.asked = jobs, 0
}

func (d *scriptedDeployer) Job(ctx context.Context, id string) (deployapi.Job, error) {
	d.mu.Lock()
	if len(d.script) == 0 {
		d.mu.Unlock()
		return d.Deployer.Job(ctx, id)
	}
	j := d.script[min(d.asked, len(d.script)-1)]
	d.asked++
	d.mu.Unlock()
	j.ID = id
	return j, nil
}

type harness struct {
	c    *cmds
	st   *admintest.Store
	keys *fakeKeys
	dep  *scriptedDeployer
}

func newHarness(t *testing.T, reg fakeRegistry) *harness {
	t.Helper()
	cfg := testConfig(t)
	tunnel, err := cloudflare.New(cloudflare.Options{Runner: cloudflare.ExecRunner{Binary: "no-such-cloudflared"},
		Dir: cfg.TunnelDir, Service: cfg.TunnelService})
	require.NoError(t, err)
	h := &harness{st: admintest.NewStore(), keys: &fakeKeys{}, dep: &scriptedDeployer{Deployer: admintest.NewDeployer()}}
	// The flows' own watchers and syncs stay out of the way: an hour between their ticks.
	mods := modules.New(h.st, h.dep, zap.NewNop(), nil, modules.Options{PollEvery: time.Hour, SyncEvery: time.Hour})
	t.Cleanup(func() { _ = mods.OnStop(context.Background()) })
	h.c = &cmds{cfg: cfg, keys: h.keys, st: h.st, dep: h.dep, reg: reg, mods: mods, log: zap.NewNop(),
		now:    func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) },
		tunnel: tunnel, pollEvery: time.Millisecond}
	require.NoError(t, h.st.People().Create(context.Background(),
		core.Person{ID: "per_alice", AccountID: "acc_fam", Name: "Alice"}))
	return h
}

func (h *harness) run(t *testing.T, name string, args ...string) (string, error) {
	t.Helper()
	for _, c := range h.c.list() {
		if c.Name == name {
			var out bytes.Buffer
			if args == nil {
				args = []string{}
			}
			err := c.Run(t.Context(), adminsock.Invocation{Args: args, Out: &out})
			return out.String(), err
		}
	}
	t.Fatalf("no command %q", name)
	return "", nil
}

func TestCommandsRegister(t *testing.T) {
	h := newHarness(t, fakeRegistry{})
	err := adminsock.NewRegistry().Add(h.c.list()...)
	require.NoError(t, err, "names the registry accepts")
	var names []string
	for _, c := range h.c.list() {
		names = append(names, c.Name)
	}
	assert.Equal(t, []string{"status", "rotate-identity", "cloudflare connect", "cloudflare disconnect",
		"module install"}, names, "there are no legacy-key commands")
}

func TestStatus(t *testing.T) {
	h := newHarness(t, fakeRegistry{mods: []core.Module{
		{ID: "hello", State: core.ModuleRunning, Commit: "0123456789abcdef0123456789abcdef01234567"},
	}})
	out, err := h.run(t, "status")
	require.NoError(t, err)
	for _, want := range []string{"https://hub.example.com", "database", "ok", "none yet: run `hub admin setup-link`",
		"kid-new, kid-old", "ok, 0 modules", "hello running 0123456789ab",
		"not connected (Cloudflare Tunnel mode needs `hub admin cloudflare connect --hostname hub.example.com`; " +
			"Caddy and proxy mode need none)"} {
		assert.Contains(t, out, want)
	}

	// The tunnel's row in the words of each edge.
	for edge, want := range map[string]string{
		config.EdgeTunnel: "tunnel         not connected: run `hub admin cloudflare connect --hostname hub.example.com`\n",
		config.EdgeCaddy:  "tunnel         none: Caddy serves the hub (Caddy mode)\n",
		config.EdgeProxy:  "tunnel         none: your reverse proxy serves the hub (proxy mode)\n",
	} {
		h.c.cfg.Edge = edge
		out, err := h.run(t, "status")
		require.NoError(t, err)
		assert.Contains(t, out, want, edge)
		if edge != config.EdgeProxy {
			assert.NotContains(t, out, "proxy mode", "%s mode is not proxy mode", edge)
		}
	}
	h.c.cfg.Edge = ""

	// A connected tunnel, a superadmin, a deployer that is down.
	require.NoError(t, os.MkdirAll(h.c.cfg.TunnelDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(h.c.cfg.TunnelDir, cloudflare.RecordFile),
		[]byte(`{"name":"family-hub-x","id":"6ff42ae2-765d-4adf-8112-31c55c1551ef","hostname":"hub.example.com"}`), 0o600))
	require.NoError(t, h.st.People().Create(context.Background(),
		core.Person{ID: "per_super", AccountID: "acc_fam", Name: "S", Superadmin: true}))
	h.dep.SetErr("Modules", errors.New("dial unix /run/family-hub/deployer.sock: connect: no such file"))
	out, err = h.run(t, "status")
	require.NoError(t, err)
	assert.Contains(t, out, "superadmin     set")
	assert.Contains(t, out, "unreachable: dial unix")
	assert.Contains(t, out, "hub.example.com via family-hub-x (6ff42ae2-765d-4adf-8112-31c55c1551ef)\n")

	// A tunnel left from tunnel mode in a stack that runs Caddy now: the row says so, and how to remove it.
	h.c.cfg.Edge = config.EdgeCaddy
	out, err = h.run(t, "status")
	require.NoError(t, err)
	assert.Contains(t, out, "hub.example.com via family-hub-x (6ff42ae2-765d-4adf-8112-31c55c1551ef), left from "+
		"tunnel mode: this stack runs in caddy mode (`hub admin cloudflare disconnect` removes the tunnel)\n")

	_, err = h.run(t, "status", "extra")
	require.ErrorIs(t, err, adminsock.ErrUsage)
}

func TestRotateIdentity(t *testing.T) {
	h := newHarness(t, fakeRegistry{})
	out, err := h.run(t, "rotate-identity")
	require.NoError(t, err)
	assert.Contains(t, out, "kid-new")
	assert.Equal(t, 1, h.keys.rotated)
	entries := h.st.AuditEntries()
	require.Len(t, entries, 1)
	assert.Equal(t, "admin.identity.rotate", entries[0].Action)
	assert.Empty(t, entries[0].AccountID, "a system entry")

	h.keys.err = errors.New("disk full")
	_, err = h.run(t, "rotate-identity")
	require.ErrorContains(t, err, "disk full")
}

func TestCloudflareConnectChecksTheHost(t *testing.T) {
	h := newHarness(t, fakeRegistry{})
	_, err := h.run(t, "cloudflare connect")
	require.ErrorIs(t, err, adminsock.ErrUsage)
	assert.Contains(t, err.Error(), "--hostname is required")

	_, err = h.run(t, "cloudflare connect", "--hostname", "other.example.com")
	require.ErrorIs(t, err, adminsock.ErrUsage)
	assert.Contains(t, err.Error(), "not the host of FH_PUBLIC_URL")

	// The right host reaches cloudflared, which is not installed here.
	_, err = h.run(t, "cloudflare connect", "--hostname", "HUB.example.com")
	require.ErrorContains(t, err, "not installed")
	assert.Empty(t, h.st.AuditEntries())
}

func TestGatekeeperGetsTheStampedStore(t *testing.T) {
	cfg := testConfig(t)
	uri := filepath.Join(t.TempDir(), "mongo.uri")
	require.NoError(t, os.WriteFile(uri, []byte("mongodb://127.0.0.1:1/"), 0o600))
	cfg.Store.URIFile = uri
	dir, err := os.MkdirTemp("/tmp", "fh-app-") // the admin socket's path must fit in 103 bytes
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cfg.AdminSocket = filepath.Join(dir, "admin.sock")
	var (
		gs gkstore.Store
		cs core.Store
	)
	app := fx.New(Options(cfg, zap.NewNop()), fx.Populate(&gs, &cs), fx.NopLogger)
	require.NoError(t, app.Err())
	assert.IsType(t, stampedStore{}, gs)
	assert.Equal(t, cs, gs)
}

// TestNotifyHearsAccessChanges: the graph's core.AccessWatcher, which the admin API calls after a change of module
// access, is the notification service and the live relay.
func TestNotifyHearsAccessChanges(t *testing.T) {
	cfg := testConfig(t)
	uri := filepath.Join(t.TempDir(), "mongo.uri")
	require.NoError(t, os.WriteFile(uri, []byte("mongodb://127.0.0.1:1/"), 0o600))
	cfg.Store.URIFile = uri
	dir, err := os.MkdirTemp("/tmp", "fh-app-") // the admin socket's path must fit in 103 bytes
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cfg.AdminSocket = filepath.Join(dir, "admin.sock")
	var (
		w     core.AccessWatcher
		svc   *notify.Service
		relay *live.Service
	)
	app := fx.New(Options(cfg, zap.NewNop()), fx.Populate(&w, &svc, &relay), fx.NopLogger)
	require.NoError(t, app.Err())
	require.NotNil(t, svc)
	require.NotNil(t, relay)
	assert.Equal(t, live.WithAccessWatcher(svc, relay), w)
}

// TestWorkersWiring: the request channel serves the workers' ops besides the live relay's, the tunnels' desired
// state takes the routes of the workers, and a change of the tunnels reaches the workers.
func TestWorkersWiring(t *testing.T) {
	cfg := testConfig(t)
	uri := filepath.Join(t.TempDir(), "mongo.uri")
	require.NoError(t, os.WriteFile(uri, []byte("mongodb://127.0.0.1:1/"), 0o600))
	cfg.Store.URIFile = uri
	dir, err := os.MkdirTemp("/tmp", "fh-app-") // the admin socket's path must fit in 103 bytes
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cfg.AdminSocket = filepath.Join(dir, "admin.sock")
	var (
		req *modreq.Service
		ws  *workers.Service
		ts  *tunnels.Service
	)
	app := fx.New(Options(cfg, zap.NewNop()), fx.Populate(&req, &ws, &ts), fx.NopLogger)
	require.NoError(t, app.Err())
	assert.Subset(t, req.Ops(), []string{contract.OpWorkersCreate, contract.OpWorkersList, contract.OpWorkersDelete,
		contract.OpWorkersHold, contract.OpLiveCreate, contract.OpLiveDelete})
	assert.Same(t, ws, ts.Extra)
	assert.Same(t, ws, ts.Workers)
}
