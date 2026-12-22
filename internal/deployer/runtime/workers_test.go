package runtime

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

const (
	testToken   = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" // 43 characters of base64url
	testAccount = "0123456789abcdef"
	fwBridgedOn = "fh-firewall: bridged: on\nfh-firewall: applied (nft) for 10.231.0.0/16 172.17.0.0/16\n"
)

// browserManifest gives a module the worker kind browser, at most two.
func browserManifest(m *contract.Manifest) {
	m.Storage.Volume = true
	m.Workers = map[string]contract.Worker{"browser": {Command: []string{"/app/worker", "--fast"}, Max: 2,
		Limits: contract.Limits{Memory: "1536m", CPUs: 1.5, PIDs: 512}, Shm: "512m", Tmpfs: "2g"}}
}

// recordEgress is a WorkerEgress that records its calls into the fake Docker's call list, so their order against
// the containers' is visible.
type recordEgress struct {
	d    *fakeDocker
	mu   sync.Mutex
	nets map[string]WorkerNet
	err  error
}

func (e *recordEgress) Prepare(_ context.Context, w WorkerNet) error {
	e.d.mu.Lock()
	e.d.call("egress prepare %s %s", w.ID, w.IP)
	e.d.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.nets == nil {
		e.nets = map[string]WorkerNet{}
	}
	e.nets[w.ID] = w
	return e.err
}

func (e *recordEgress) Release(_ context.Context, id string) error {
	e.d.mu.Lock()
	e.d.call("egress release %s", id)
	e.d.mu.Unlock()
	return nil
}

// workerUnit is a unit env with a running module "web" that has workers, the firewall reporting bridged traffic on,
// and a recording egress.
func workerUnit(t *testing.T) (*uenv, jobs.Spec, *recordEgress) {
	t.Helper()
	u := newUnit(t)
	u.d.output["fh-firewall-"] = fwBridgedOn
	eg := &recordEgress{d: u.d}
	u.rt.SetWorkerEgress(eg)
	s := u.module("web", "a", browserManifest)
	require.NoError(t, u.rt.Reconcile(t.Context(), nil))
	require.NoError(t, u.rt.Start(t.Context(), s))
	// The build network has the pool's first /24, the module's network the second. The fake gives no dynamic
	// addresses: the main container's, as Docker would.
	sub, _, err := u.h.moduleSubnet(t.Context(), "web")
	require.NoError(t, err)
	require.Equal(t, "10.231.1.0/24", sub.String())
	u.d.mu.Lock()
	u.d.containerLocked(MainName("web")).nets[NetworkName("web")].IPAddress = netip.MustParseAddr("10.231.1.2")
	u.d.mu.Unlock()
	return u, s, eg
}

func workerReq(id string) deployapi.WorkerRequest {
	return deployapi.WorkerRequest{Module: "web", Worker: "browser", ID: id, Account: testAccount, Token: testToken}
}

func callIndex(calls []string, prefix string) int {
	return slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

// The worker box: the module's image and user, the worker's command and limits, its own tmpfs and shm, the module's
// bridge alone with a fixed address, and nothing of the module's: no secrets, KEK, JWKS, /data or database.
func TestWorkerBox(t *testing.T) {
	s := spec("web", browserManifest)
	s.Commit, s.Image = strings.Repeat("a", 40), "fh-mod-web:aaaaaaaaaaaa"
	w := s.Manifest.Workers["browser"]
	sizes, err := w.Sizes()
	require.NoError(t, err)
	e := workerEntry{id: "w-0123456789abcdef", module: "web", kind: "browser", account: testAccount,
		ip: netip.MustParseAddr("10.231.1.128"), subnet: netip.MustParsePrefix("10.231.1.0/24")}
	box := workerBox{spec: s, kind: "browser", sizes: sizes, user: user{UID: 65532, GID: 65532, Spec: "65532:65532"},
		volumes: map[string]struct{}{"/data": {}}, entry: e, token: testToken, stack: "stackid12345"}
	o := box.create()

	assert.Equal(t, "fh-mod-web.w-0123456789abcdef", o.Name)
	cfg, hc := o.Config, o.HostConfig
	assert.Equal(t, s.Image, cfg.Image, "the module's current image")
	assert.Equal(t, "65532:65532", cfg.User)
	assert.Equal(t, []string{}, cfg.Entrypoint, "the image's entrypoint is cleared")
	assert.Equal(t, []string{"/app/worker", "--fast"}, cfg.Cmd)
	assert.ElementsMatch(t, []string{
		"HUB_MODULE_ID=web", "HUB_WORKER_NAME=browser", "HUB_WORKER_ID=w-0123456789abcdef",
		"HUB_WORKER_TOKEN=" + testToken, "HUB_MODULE_URL=http://fh-mod-web:8080",
	}, cfg.Env, "exactly the worker's variables: no HUB_KEK_FILE, HUB_SECRETS_DIR, HUB_JWKS_FILE, HUB_DATA_DIR or HUB_DB_URL_FILE")
	assert.Equal(t, map[string]string{
		LabelStack: "stackid12345", LabelModule: "web", LabelCommit: s.Commit, LabelRole: RoleWorker,
		LabelWorker: "browser", LabelWorkerID: "w-0123456789abcdef", LabelAccount: testAccount,
	}, cfg.Labels)
	assert.Equal(t, []string{"NONE"}, cfg.Healthcheck.Test)

	assert.Empty(t, hc.Mounts, "no bind mount: no /run/secrets, /run/hub or /data of the module")
	assert.Empty(t, hc.Binds)
	assert.Equal(t, map[string]string{
		"/tmp":  "rw,noexec,nosuid,nodev,size=67108864",
		"/work": "rw,noexec,nosuid,nodev,size=2147483648,mode=0700,uid=65532,gid=65532",
		"/data": "ro,noexec,nosuid,nodev,size=4k,mode=0500,uid=65532,gid=65532",
	}, hc.Tmpfs, "the image's VOLUME /data gets an empty read-only tmpfs, never an anonymous volume")
	assert.Equal(t, int64(512<<20), hc.ShmSize)
	assert.True(t, hc.ReadonlyRootfs)
	assert.Equal(t, []string{"ALL"}, hc.CapDrop)
	assert.Empty(t, hc.CapAdd)
	assert.Equal(t, []string{"no-new-privileges:true"}, hc.SecurityOpt)
	assert.Equal(t, container.IPCModePrivate, hc.IpcMode)
	assert.Equal(t, container.RestartPolicyDisabled, hc.RestartPolicy.Name)
	assert.False(t, hc.Privileged)
	assert.Empty(t, hc.PortBindings)
	assert.Equal(t, int64(1536<<20), hc.Memory)
	assert.Equal(t, hc.Memory, hc.MemorySwap, "no swap")
	assert.Equal(t, int64(1.5e9), hc.NanoCPUs)
	require.NotNil(t, hc.PidsLimit)
	assert.Equal(t, int64(512), *hc.PidsLimit)
	assert.Equal(t, container.NetworkMode("fh-mod-web"), hc.NetworkMode)
	require.Len(t, o.NetworkingConfig.EndpointsConfig, 1, "the module's bridge alone, never its database network")
	ep := o.NetworkingConfig.EndpointsConfig["fh-mod-web"]
	require.NotNil(t, ep)
	assert.Equal(t, netip.MustParseAddr("10.231.1.128"), ep.IPAMConfig.IPv4Address)

	// Without VOLUME /data in the image there is nothing at /data at all.
	box.volumes = nil
	_, has := box.create().HostConfig.Tmpfs["/data"]
	assert.False(t, has)
}

// A worker starts in the order that keeps its traffic in bounds: the address, the firewall's rules for it, its route,
// then the container. The addresses come from .128 up, past every one in use.
func TestCreateWorker(t *testing.T) {
	u, s, eg := workerUnit(t)
	ctx := t.Context()
	before := len(u.d.Calls())

	got, err := u.rt.CreateWorker(ctx, workerReq("w-0000000000000001"))
	require.NoError(t, err)
	assert.Equal(t, "10.231.1.128", got.IP)
	calls := u.d.Calls()[before:]
	fw := callIndex(calls, "create fh-firewall-")
	prep := callIndex(calls, "egress prepare w-0000000000000001 10.231.1.128")
	created := callIndex(calls, "create fh-mod-web.w-0000000000000001")
	started := callIndex(calls, "start fh-mod-web.w-0000000000000001")
	require.True(t, fw >= 0 && prep >= 0 && created >= 0 && started >= 0, "%v", calls)
	assert.Less(t, fw, prep, "the rules before the route")
	assert.Less(t, prep, created, "the route before the container")
	assert.Less(t, created, started)
	assert.Contains(t, u.h.fwArgs, "10.231.1.128=10.231.1.0/24,10.231.1.2:8080",
		"the worker reaches the main process on http.port, and nothing else of its /24")
	c := u.d.byName("fh-mod-web.w-0000000000000001")
	require.NotNil(t, c)
	assert.True(t, c.running)
	assert.Equal(t, s.Image, c.cfg.Image)
	ip, ok := u.h.WorkerIP("w-0000000000000001")
	assert.True(t, ok)
	assert.Equal(t, netip.MustParseAddr("10.231.1.128"), ip, "the tunnel code's lookup")
	assert.Equal(t, netip.MustParsePrefix("10.231.1.0/24"), eg.nets["w-0000000000000001"].Subnet)

	// An address in use by another endpoint (Docker gave it to something else) is skipped.
	u.d.addContainer("fh-other", nil)
	u.d.mu.Lock()
	other := u.d.containerLocked("fh-other")
	other.nets[NetworkName("web")] = &network.EndpointSettings{IPAMConfig: &network.EndpointIPAMConfig{IPv4Address: netip.MustParseAddr("10.231.1.129")}}
	u.d.networkLocked(NetworkName("web")).containers[other.id] = true
	u.d.mu.Unlock()
	got, err = u.rt.CreateWorker(ctx, workerReq("w-0000000000000002"))
	require.NoError(t, err)
	assert.Equal(t, "10.231.1.130", got.IP)

	// The manifest's max holds whatever the hub asks.
	_, err = u.rt.CreateWorker(ctx, workerReq("w-0000000000000003"))
	require.ErrorIs(t, err, core.ErrConflict)
	assert.Contains(t, err.Error(), "max")

	list, err := u.rt.Workers(ctx)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, deployapi.WorkerInfo{ID: "w-0000000000000001", Module: "web", Worker: "browser", Account: testAccount,
		IP: "10.231.1.128", State: "running", StartedAt: list[0].StartedAt}, list[0])
	assert.False(t, list[0].StartedAt.IsZero())
}

func TestCreateWorkerRefuses(t *testing.T) {
	u, _, eg := workerUnit(t)
	ctx := t.Context()
	bad := func(edit func(r *deployapi.WorkerRequest)) deployapi.WorkerRequest {
		r := workerReq("w-00000000000000aa")
		edit(&r)
		return r
	}
	for name, req := range map[string]deployapi.WorkerRequest{
		"module id":     bad(func(r *deployapi.WorkerRequest) { r.Module = "Web" }),
		"worker name":   bad(func(r *deployapi.WorkerRequest) { r.Worker = "Browser" }),
		"unknown kind":  bad(func(r *deployapi.WorkerRequest) { r.Worker = "camera" }),
		"worker id":     bad(func(r *deployapi.WorkerRequest) { r.ID = "w-123" }),
		"raw account":   bad(func(r *deployapi.WorkerRequest) { r.Account = "acc_abcdefghijklmnop" }),
		"short token":   bad(func(r *deployapi.WorkerRequest) { r.Token = "abc" }),
		"token padding": bad(func(r *deployapi.WorkerRequest) { r.Token = testToken[:42] + "=" }),
		"route source": bad(func(r *deployapi.WorkerRequest) {
			r.Route = &deployapi.WorkerRoute{Source: deployapi.WorkerRouteSource{Worker: "w-00000000000000bb"}, Tunnel: "hub"}
		}),
		"route of a module": bad(func(r *deployapi.WorkerRequest) {
			r.Route = &deployapi.WorkerRoute{Source: deployapi.WorkerRouteSource{Module: "web", Worker: r.ID}, Tunnel: "hub"}
		}),
		"tunnel id": bad(func(r *deployapi.WorkerRequest) {
			r.Route = &deployapi.WorkerRoute{Source: deployapi.WorkerRouteSource{Worker: r.ID}, Tunnel: "family"}
		}),
	} {
		_, err := u.rt.CreateWorker(ctx, req)
		assert.ErrorIs(t, err, check.ErrInvalid, name)
		assert.NotContains(t, err.Error(), testToken, "%s: the token never shows", name)
	}
	_, err := u.rt.CreateWorker(ctx, bad(func(r *deployapi.WorkerRequest) { r.Module = "absent" }))
	assert.ErrorIs(t, err, core.ErrConflict, "a module that does not run")
	assert.Equal(t, 0, u.countCalls("create fh-mod-web.w-"), "nothing was created")

	// A tunnel route on a deployer without tunnels: refused, and everything it made is gone again.
	plain, _, _ := workerUnit(t)
	plain.rt.SetWorkerEgress(nil)
	for _, tunnel := range []string{"hub", "f-0123456789abcdef"} {
		_, err = plain.rt.CreateWorker(ctx, bad(func(r *deployapi.WorkerRequest) {
			r.Route = &deployapi.WorkerRoute{Source: deployapi.WorkerRouteSource{Worker: r.ID}, Tunnel: tunnel, KillSwitch: true}
		}))
		require.ErrorIs(t, err, core.ErrConflict, tunnel)
		assert.Contains(t, err.Error(), "runs no tunnels")
	}
	assert.Equal(t, 0, plain.countCalls("create fh-mod-web.w-"), "no container for a route it cannot keep")
	_, has := plain.h.workers.get("w-00000000000000aa")
	assert.False(t, has, "and no record")
	_, err = plain.rt.CreateWorker(ctx, bad(func(r *deployapi.WorkerRequest) {
		r.Route = &deployapi.WorkerRoute{Source: deployapi.WorkerRouteSource{Worker: r.ID}}
	}))
	require.NoError(t, err, "a route without a tunnel is direct")

	// The egress refuses: nothing is left, and the rules for it go again.
	eg.err = core.ErrConflict
	_, err = u.rt.CreateWorker(ctx, workerReq("w-00000000000000cc"))
	require.ErrorIs(t, err, core.ErrConflict)
	assert.Nil(t, u.d.byName("fh-mod-web.w-00000000000000cc"))
	assert.NotContains(t, strings.Join(u.h.fwArgs, " "), "--worker", "the last apply has no rules of the worker")
	assert.Equal(t, 1, u.countCalls("egress release w-00000000000000cc"))
	eg.err = nil

	// Bridged traffic does not pass iptables: the workers' rules would see nothing, so no worker starts.
	u.d.output["fh-firewall-"] = "fh-firewall: bridged: off\nfh-firewall: applied (nft) for 10.231.0.0/16\n"
	_, err = u.rt.CreateWorker(ctx, workerReq("w-00000000000000dd"))
	require.ErrorIs(t, err, core.ErrConflict)
	assert.Contains(t, err.Error(), "br_netfilter")
	assert.Nil(t, u.d.byName("fh-mod-web.w-00000000000000dd"))
	u.d.output["fh-firewall-"] = fwBridgedOn

	// While the firewall is down nothing starts.
	u.rt.fwDown.Store(true)
	_, err = u.rt.CreateWorker(ctx, workerReq("w-00000000000000ee"))
	require.ErrorIs(t, err, core.ErrConflict)
	u.rt.fwDown.Store(false)

	// An id twice is refused.
	_, err = u.rt.CreateWorker(ctx, workerReq("w-00000000000000ff"))
	require.NoError(t, err)
	_, err = u.rt.CreateWorker(ctx, workerReq("w-00000000000000ff"))
	assert.ErrorIs(t, err, core.ErrConflict)
}

func TestDeleteWorker(t *testing.T) {
	u, _, _ := workerUnit(t)
	ctx := t.Context()
	_, err := u.rt.CreateWorker(ctx, workerReq("w-0000000000000001"))
	require.NoError(t, err)
	require.NoError(t, u.rt.DeleteWorker(ctx, "w-0000000000000001"))
	assert.Nil(t, u.d.byName("fh-mod-web.w-0000000000000001"))
	_, ok := u.h.WorkerIP("w-0000000000000001")
	assert.False(t, ok)
	assert.NotContains(t, strings.Join(u.h.fwArgs, " "), "10.231.1.128", "its rules go with it")
	assert.Equal(t, 1, u.countCalls("egress release w-0000000000000001"))
	require.NoError(t, u.rt.DeleteWorker(ctx, "w-0000000000000001"), "idempotent")
	require.NoError(t, u.rt.DeleteWorker(ctx, "w-0000000000000009"), "one that never was")
	assert.ErrorIs(t, u.rt.DeleteWorker(ctx, "../etc"), check.ErrInvalid)

	// The address is free again.
	got, err := u.rt.CreateWorker(ctx, workerReq("w-0000000000000002"))
	require.NoError(t, err)
	assert.Equal(t, "10.231.1.128", got.IP)
}

// gatedEgress holds Prepare until gate is closed.
type gatedEgress struct {
	*recordEgress
	gate chan struct{}
}

func (g *gatedEgress) Prepare(ctx context.Context, w WorkerNet) error {
	if err := g.recordEgress.Prepare(ctx, w); err != nil {
		return err
	}
	<-g.gate
	return nil
}

// A worker deleted while its create runs, before its container is made (its route's gate waits) or once it started
// and before its create recorded that: its create undoes it and fails, and until then its record stays, its rules and
// its route with it, so no container of it runs untracked.
func TestDeleteWorkerWhileItStarts(t *testing.T) {
	u, _, eg := workerUnit(t)
	ctx := t.Context()
	gate := make(chan struct{})
	u.rt.SetWorkerEgress(&gatedEgress{recordEgress: eg, gate: gate})
	w1 := "w-0000000000000001"
	done := make(chan error, 1)
	go func() {
		_, err := u.rt.CreateWorker(context.Background(), workerReq(w1))
		done <- err
	}()
	require.Eventually(t, func() bool { return u.countCalls("egress prepare "+w1+" 10.231.1.128") == 1 }, 5*time.Second,
		10*time.Millisecond)
	require.NoError(t, u.rt.DeleteWorker(ctx, w1))
	_, ok := u.h.WorkerIP(w1)
	assert.True(t, ok, "its record stays while its create runs")
	assert.Contains(t, strings.Join(u.h.fwArgs, " "), "10.231.1.128=", "and its rules")
	close(gate)
	err := <-done
	require.ErrorIs(t, err, core.ErrConflict)
	assert.Contains(t, err.Error(), "deleted while it started")
	assert.Zero(t, u.countCalls("create fh-mod-web."+w1), "no container")
	_, ok = u.h.WorkerIP(w1)
	assert.False(t, ok)
	assert.NotContains(t, strings.Join(u.h.fwArgs, " "), "10.231.1.128")
	assert.Equal(t, 1, u.countCalls("egress release "+w1))

	// Deleted once its container started: its create removes the container.
	u.rt.SetWorkerEgress(eg)
	w2 := "w-0000000000000002"
	var deleted error
	u.d.mu.Lock()
	u.d.onStart = func(_ *fakeDocker, c *fakeContainer) {
		if c.name == WorkerName("web", w2) {
			deleted = u.rt.DeleteWorker(ctx, w2)
		}
	}
	u.d.mu.Unlock()
	_, err = u.rt.CreateWorker(ctx, workerReq(w2))
	require.NoError(t, deleted)
	require.ErrorIs(t, err, core.ErrConflict)
	assert.Equal(t, 1, u.countCalls("start "+WorkerName("web", w2)))
	assert.Nil(t, u.d.byName(WorkerName("web", w2)), "its create removed it")
	_, ok = u.h.WorkerIP(w2)
	assert.False(t, ok)
	assert.NotContains(t, strings.Join(u.h.fwArgs, " "), "10.231.1.128")
}

// The supervisor removes the workers that are not this deployer's, whose module stopped or moved to another version,
// or that ended; a worker is never restarted.
func TestReapWorkers(t *testing.T) {
	u, s, _ := workerUnit(t)
	ctx := t.Context()
	stack := u.h.stackID()
	_, err := u.rt.CreateWorker(ctx, workerReq("w-0000000000000001"))
	require.NoError(t, err)
	_, err = u.rt.CreateWorker(ctx, workerReq("w-0000000000000002"))
	require.NoError(t, err)
	// One of an earlier run, and one of another version.
	u.d.addContainer("fh-mod-web.w-00000000000000aa", map[string]string{LabelStack: stack, LabelModule: "web",
		LabelRole: RoleWorker, LabelWorkerID: "w-00000000000000aa", LabelCommit: s.Commit}, NetworkName("web"))
	u.d.addContainer("fh-mod-web.w-00000000000000bb", map[string]string{LabelStack: stack, LabelModule: "web",
		LabelRole: RoleWorker, LabelWorkerID: "w-00000000000000bb", LabelCommit: strings.Repeat("b", 40)})
	u.d.exit("fh-mod-web.w-0000000000000002", 1) // it ended

	u.rt.supervise(ctx)
	assert.NotNil(t, u.d.byName("fh-mod-web.w-0000000000000001"), "a worker that runs stays")
	for _, gone := range []string{"fh-mod-web.w-00000000000000aa", "fh-mod-web.w-00000000000000bb", "fh-mod-web.w-0000000000000002"} {
		assert.Nil(t, u.d.byName(gone), gone)
	}
	assert.Equal(t, 0, u.countCalls("start fh-mod-web.w-0000000000000002")-1, "never restarted")
	_, ok := u.h.WorkerIP("w-0000000000000002")
	assert.False(t, ok)
	assert.NotContains(t, strings.Join(u.h.fwArgs, " "), "10.231.1.129", "the ended worker's rules are gone")

	// Its container vanishes by hand: the record goes.
	u.d.drop("fh-mod-web.w-0000000000000001")
	u.rt.supervise(ctx)
	_, ok = u.h.WorkerIP("w-0000000000000001")
	assert.False(t, ok)

	// The main process moves (a restart): the next round applies the rules with its new address.
	_, err = u.rt.CreateWorker(ctx, workerReq("w-0000000000000003"))
	require.NoError(t, err)
	u.d.mu.Lock()
	u.d.containerLocked(MainName("web")).nets[NetworkName("web")].IPAddress = netip.MustParseAddr("10.231.1.7")
	u.d.mu.Unlock()
	u.rt.supervise(ctx)
	assert.Contains(t, u.h.fwArgs, "10.231.1.128=10.231.1.0/24,10.231.1.7:8080")

	// The module stops: its workers go first, while the main container still runs.
	before := len(u.d.Calls())
	require.NoError(t, u.rt.Stop(ctx, s))
	calls := u.d.Calls()[before:]
	w, m := slices.Index(calls, "stop fh-mod-web.w-0000000000000003"), slices.Index(calls, "stop fh-mod-web")
	require.True(t, w >= 0 && m >= 0, "%v", calls)
	assert.Less(t, w, m, "the worker stops before the main container")
	assert.Nil(t, u.d.byName("fh-mod-web.w-0000000000000003"), "a worker is removed, never kept stopped")
}

// A swap to another version takes the old version's workers away; a start of the same version leaves them.
func TestWorkersFollowTheVersion(t *testing.T) {
	u, s, _ := workerUnit(t)
	ctx := t.Context()
	_, err := u.rt.CreateWorker(ctx, workerReq("w-0000000000000001"))
	require.NoError(t, err)
	require.NoError(t, u.rt.Start(ctx, s))
	assert.NotNil(t, u.d.byName("fh-mod-web.w-0000000000000001"), "the same version keeps its workers")

	next := u.module("web", "c", browserManifest)
	_, err = u.rt.Swap(ctx, &s, next, &memLog{})
	require.NoError(t, err)
	assert.Nil(t, u.d.byName("fh-mod-web.w-0000000000000001"), "a worker of the old version goes")
	_, ok := u.h.WorkerIP("w-0000000000000001")
	assert.False(t, ok)
}

// Before Reconcile no firewall is applied, by a worker's delete or a recheck either: workers a deployer before this one
// left may still run, and the firewall would hold none of their rules (SR2 N8).
func TestNoFirewallBeforeReconcile(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.h.prepare(ctx))
	s := u.module("web", "a", browserManifest)
	leftover := "fh-mod-web.w-00000000000000aa"
	u.d.addContainer(leftover, map[string]string{LabelStack: u.h.stackID(), LabelModule: "web", LabelRole: RoleWorker,
		LabelWorkerID: "w-00000000000000aa", LabelCommit: s.Commit})
	require.NoError(t, u.rt.DeleteWorker(ctx, "w-00000000000000aa"))
	assert.Nil(t, u.d.byName(leftover), "the container goes")
	u.rt.recheckFirewall(ctx)
	assert.Zero(t, u.countCalls("create fh-firewall-"), "no firewall before the reconcile")
	require.NoError(t, u.rt.Reconcile(ctx, []jobs.Spec{s}))
	assert.Equal(t, 1, u.countCalls("create fh-firewall-"))
}

// Every worker found at the deployer's start is a leftover: none is this run's.
func TestReconcileRemovesLeftoverWorkers(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	s := u.module("web", "a", browserManifest)
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	u.d.addContainer("fh-mod-web.w-00000000000000aa", map[string]string{LabelStack: u.h.stackID(), LabelModule: "web",
		LabelRole: RoleWorker, LabelWorkerID: "w-00000000000000aa", LabelCommit: s.Commit})
	require.NoError(t, u.rt.Reconcile(ctx, []jobs.Spec{s}))
	assert.Nil(t, u.d.byName("fh-mod-web.w-00000000000000aa"))
}

// While the firewall is down the workers are paused with the modules; deleting a paused worker kills it at once. The
// first apply that works unpauses the workers this deployer started; one it did not start has no rules in the
// firewall and stays paused until it is removed.
func TestWorkersPauseWithTheFirewall(t *testing.T) {
	u, s, _ := workerUnit(t)
	ctx := t.Context()
	_, err := u.rt.CreateWorker(ctx, workerReq("w-0000000000000001"))
	require.NoError(t, err)
	_, err = u.rt.CreateWorker(ctx, workerReq("w-0000000000000002"))
	require.NoError(t, err)
	leftover := "fh-mod-web.w-00000000000000aa"
	u.d.addContainer(leftover, map[string]string{LabelStack: u.h.stackID(), LabelModule: "web", LabelRole: RoleWorker,
		LabelWorkerID: "w-00000000000000aa", LabelCommit: s.Commit}, NetworkName("web"))
	u.rt.pauseModules(ctx)
	assert.True(t, u.d.byName("fh-mod-web.w-0000000000000001").paused)
	assert.True(t, u.d.byName(leftover).paused)
	require.NoError(t, u.rt.DeleteWorker(ctx, "w-0000000000000001"))
	assert.Equal(t, 1, u.countCalls("kill fh-mod-web.w-0000000000000001"))
	select {
	case <-u.rt.tun.kick:
	default:
	}
	u.rt.resumeModules(ctx)
	assert.Len(t, u.rt.tun.kick, 1, "the tunnels' round is asked for, to put their chain back")
	assert.False(t, u.d.byName("fh-mod-web.w-0000000000000002").paused, "this deployer's worker runs again")
	assert.True(t, u.d.byName(leftover).paused, "a leftover is not in the firewall")
	assert.Zero(t, u.countCalls("unpause "+leftover))
}
