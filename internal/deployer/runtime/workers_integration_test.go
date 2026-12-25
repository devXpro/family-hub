//go:build integration

package runtime

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

// workerModule is a probe module with a managed database, a process and the worker kind "probe": a probe that
// serves :9090, so another worker can try to reach it.
func (e *env) workerModule(id string, cmd ...string) jobs.Spec {
	e.t.Helper()
	if len(cmd) == 0 {
		cmd = []string{"/probe", "serve", ":9090", "--version", "worker"}
	}
	return e.probeSpec(id, []string{"serve", ":8080", "--version", "main"}, func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true, Database: contract.DatabasePostgres}
		m.Secrets = []string{"API_KEY"}
		m.Processes = map[string]contract.Process{"side": {Command: []string{"/probe", "serve", ":9091", "--version", "side"}}}
		m.Workers = map[string]contract.Worker{"probe": {Command: cmd, Max: 3,
			Limits: contract.Limits{Memory: "128m", CPUs: 0.5, PIDs: 64}, Shm: "96m", Tmpfs: "80m"}}
	})
}

func newToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(b)
}

func newWorkerID(t *testing.T) string {
	t.Helper()
	return "w-" + randHex(8)
}

// orderEgress checks, from the host, what is in place when the runtime hands it a new worker: the firewall's rules for
// the worker's address are, and its container is not yet.
type orderEgress struct {
	e     *env
	mu    sync.Mutex
	facts map[string]string // worker id -> what Prepare found
}

func (o *orderEgress) Prepare(ctx context.Context, w WorkerNet) error {
	shown, err := hostTool(ctx, "fh-firewall show")
	fact := ""
	switch {
	case err != nil:
		fact = "show failed: " + shown
	case !strings.Contains(shown, "-A FAMILY-HUB-WRK -s "+w.IP.String()+"/32 -d "+w.Subnet.String()+" -j DROP"):
		fact = "no drop rule for " + w.IP.String()
	default:
		fact = "rules"
	}
	if _, err := dockerAPI.ContainerInspect(ctx, WorkerName(w.Module, w.ID), client.ContainerInspectOptions{}); err == nil {
		fact += ", container exists"
	} else {
		fact += ", no container"
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.facts == nil {
		o.facts = map[string]string{}
	}
	o.facts[w.ID] = fact
	return nil
}

func (o *orderEgress) Release(context.Context, string) error { return nil }

// startWorker starts a worker of kind probe for the test account.
func (e *env) startWorker(spec jobs.Spec) (string, string, string) {
	e.t.Helper()
	id, token := newWorkerID(e.t), newToken(e.t)
	got, err := e.rt.CreateWorker(e.t.Context(), deployapi.WorkerRequest{Module: spec.ID, Worker: "probe", ID: id,
		Account: "0123456789abcdef", Token: token})
	require.NoError(e.t, err)
	return id, token, got.IP
}

// dfKiB is the size of the file system at path in a container, in KiB.
func (e *env) dfKiB(container, path string) int {
	e.t.Helper()
	out, ok := e.exec(container, "df", "-k", path)
	require.True(e.t, ok, out)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(e.t, lines, 2, out)
	n, err := strconv.Atoi(strings.Fields(lines[1])[1])
	require.NoError(e.t, err, out)
	return n
}

// Isolation, from inside a real worker: it holds none of the module's secrets, key, data, hub keys or database, and
// of everything on its module's network it reaches the main process's http.port alone; DNS and the internet stay
// open. Every blocked target is first shown reachable from elsewhere, and the worker's own blocks are shown to be the
// firewall's by taking it away.
func TestIntegrationWorkerIsolation(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.standIns()
	macPort := ""
	if desktop {
		macPort = macListener(t)
	}
	order := &orderEgress{e: e}
	e.rt.SetWorkerEgress(order)
	id := moduleID("t42w")
	spec := e.workerModule(id)
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.SetSecrets(ctx, spec, map[string]string{"API_KEY": "the-api-key-value"}))
	require.NoError(t, e.rt.Start(ctx, spec))
	if !e.h.bridgeFiltered() {
		// The host passes no bridged traffic through iptables: the workers' rules would see nothing, so none starts.
		_, err := e.rt.CreateWorker(ctx, deployapi.WorkerRequest{Module: id, Worker: "probe", ID: newWorkerID(t),
			Account: "0123456789abcdef", Token: newToken(t)})
		require.ErrorContains(t, err, "br_netfilter")
		t.Skip("this host does not pass bridged traffic through iptables (bridge-nf-call-iptables): workers are " +
			"refused here, as they must be; the isolation itself is not run")
	}

	w1, token1, ip1 := e.startWorker(spec)
	w2, _, ip2 := e.startWorker(spec)
	name1, name2 := WorkerName(id, w1), WorkerName(id, w2)
	main, side, db := MainName(id), ProcessName(id, "side"), DBName(id)
	net := NetworkName(id)

	// The fixed addresses: the first two of .128-.254 of the module's /24, given before the container existed, its
	// rules before that.
	subnet := netip.MustParsePrefix(e.subnetOf(net, false))
	base := subnet.Addr().As4()
	base[3] = 128
	assert.Equal(t, netip.AddrFrom4(base).String(), ip1)
	base[3] = 129
	assert.Equal(t, netip.AddrFrom4(base).String(), ip2)
	assert.Equal(t, ip1, e.ipOn(name1, net))
	ep := e.inspect(name1).Container.NetworkSettings.Networks[net]
	require.NotNil(t, ep.IPAMConfig)
	assert.Equal(t, ip1, ep.IPAMConfig.IPv4Address.String(), "a static address")
	order.mu.Lock()
	assert.Equal(t, "rules, no container", order.facts[w1], "the rules came before the container")
	assert.Equal(t, "rules, no container", order.facts[w2])
	order.mu.Unlock()

	// The box, as Docker was told.
	c := e.inspect(name1).Container
	hc := c.HostConfig
	assert.True(t, hc.ReadonlyRootfs)
	assert.Equal(t, []string{"ALL"}, hc.CapDrop)
	assert.Empty(t, hc.CapAdd)
	assert.Contains(t, hc.SecurityOpt, "no-new-privileges:true")
	assert.False(t, hc.Privileged)
	assert.Equal(t, container.RestartPolicyDisabled, hc.RestartPolicy.Name)
	assert.Equal(t, container.IPCModePrivate, hc.IpcMode)
	assert.Empty(t, hc.PortBindings)
	assert.Equal(t, int64(128<<20), hc.Memory)
	assert.Equal(t, int64(5e8), hc.NanoCPUs)
	assert.Equal(t, int64(64), *hc.PidsLimit)
	assert.Empty(t, c.Mounts, "nothing is mounted from the host: no /run/secrets, /run/hub or /data")
	assert.Len(t, c.NetworkSettings.Networks, 1, "the module's bridge alone, never its database network")
	assert.Equal(t, RoleWorker, c.Config.Labels[LabelRole])
	assert.Equal(t, w1, c.Config.Labels[LabelWorkerID])
	assert.Equal(t, "0123456789abcdef", c.Config.Labels[LabelAccount])

	// What the process inside has: the worker's variables only, and none of the module's files.
	env, ok := e.exec(name1, "env")
	require.True(t, ok, env)
	for _, want := range []string{"HUB_MODULE_ID=" + id, "HUB_WORKER_NAME=probe", "HUB_WORKER_ID=" + w1,
		"HUB_WORKER_TOKEN=" + token1, "HUB_MODULE_URL=http://" + main + ":8080"} {
		assert.Contains(t, env, want+"\n")
	}
	for _, never := range []string{"HUB_KEK_FILE", "HUB_SECRETS_DIR", "HUB_JWKS_FILE", "HUB_DATA_DIR", "HUB_DB_URL_FILE",
		"HUB_ISSUER", "the-api-key-value"} {
		assert.NotContains(t, env, never)
	}
	for _, path := range []string{"/run/secrets", "/run/secrets/HUB_KEK", "/run/secrets/API_KEY", "/run/hub",
		"/run/hub/identity.jwks", "/data"} {
		_, ok := e.exec(name1, "test", "-e", path)
		assert.False(t, ok, "%s does not exist in the worker", path)
	}
	mounts, ok := e.exec(name1, "cat", "/proc/self/mounts")
	require.True(t, ok, mounts)
	for _, never := range []string{" /run/secrets ", " /run/hub ", " /data "} {
		assert.NotContains(t, mounts, never)
	}
	out, ok := e.exec(name1, "/probe", "selfcheck")
	require.True(t, ok, out)
	var facts map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &facts), out)
	assert.Equal(t, "65532 65532 65532 65532", facts["Uid"], "the image's user")
	assert.Equal(t, "0000000000000000", facts["CapEff"])
	assert.Equal(t, "0000000000000000", facts["CapBnd"])
	assert.Equal(t, "1", facts["NoNewPrivs"])
	assert.Equal(t, "2", facts["Seccomp"])
	assert.Equal(t, "false", facts["root_writable"])
	assert.Equal(t, "true", facts["tmp_writable"])
	assert.Equal(t, "false", facts["tmp_exec"], "/tmp is noexec")
	_, ok = e.exec(name1, "touch", "/work/profile")
	assert.True(t, ok, "/work is writable")
	owner, ok := e.exec(name1, "stat", "-c", "%u:%g %a", "/work")
	require.True(t, ok, owner)
	assert.Equal(t, "65532:65532 700", strings.TrimSpace(owner))
	assert.Equal(t, 80<<10, e.dfKiB(name1, "/work"), "/work is the manifest's tmpfs")
	assert.Equal(t, 64<<10, e.dfKiB(name1, "/tmp"))
	assert.Equal(t, 96<<10, e.dfKiB(name1, "/dev/shm"), "/dev/shm is the manifest's shm")

	// The network. Wait until the second worker serves, and open a second port on the main container.
	require.Eventually(t, func() bool { return e.reach(main, ip2+":9090") }, 20*time.Second, 200*time.Millisecond)
	_, err := dockerCLI("exec", "-d", main, "/probe", "serve", ":8081", "--version", "other")
	require.NoError(t, err)
	mainIP := e.ipOn(main, net)
	hubOnNet := e.ipOn(e.hub, net)
	sideIP := e.ipOn(side, net)
	dbIP := e.ipOn(db, DBNetworkName(id))
	mongo := e.ipOn(e.mongo, e.core)
	gw := e.gateway(net)
	require.Eventually(t, func() bool { return e.reach(e.hub, mainIP+":8081") }, 10*time.Second, 200*time.Millisecond)
	// The targets are real: the module itself reaches them all.
	for what, target := range map[string]string{
		"the hub on the module's /24": hubOnNet + ":8080", "a process": sideIP + ":9091", "another worker": ip2 + ":9090",
		"the database": dbIP + ":5432",
	} {
		assert.True(t, e.reach(main, target), "the main container reaches %s (%s)", what, target)
	}

	got, ok := e.exec(name1, "/probe", "get", "http://"+main+":8080/")
	assert.True(t, ok, got)
	assert.Equal(t, "version main", got, "the worker reaches the main process by HUB_MODULE_URL")
	assert.True(t, e.reach(name1, "1.1.1.1:443"), "the internet")
	out, ok = e.exec(name1, "/probe", "resolve", "example.com")
	assert.True(t, ok, "DNS: %s", out)
	blocked := map[string]string{
		"the main container on another port": mainIP + ":8081",
		"the hub's API on the module's /24":  hubOnNet + ":8080",
		"the module's process":               sideIP + ":9091",
		"another worker":                     ip2 + ":9090",
		"the module's database":              dbIP + ":5432",
		"the hub's Mongo":                    mongo + ":27017",
		"the host (gateway)":                 gw + ":" + hostPort,
		"the metadata endpoint":              metaIP + ":80",
	}
	if desktop {
		blocked["the LAN (the Mac)"] = "host.docker.internal:" + macPort
	}
	for what, target := range blocked {
		assert.False(t, e.reach(name1, target), "a worker cannot reach %s (%s)", what, target)
	}
	_, ok = e.exec(name1, "/probe", "resolve", "db")
	assert.False(t, ok, "the database's name does not even resolve: the worker is not on its network")

	// Without the firewall the worker would reach the rest of its /24: the rules above are what stops it.
	e.removeFirewall()
	assert.True(t, e.reach(name1, ip2+":9090"), "without the firewall: another worker")
	assert.True(t, e.reach(name1, hubOnNet+":8080"), "without the firewall: the hub")
	require.NoError(t, e.h.applyFirewall(ctx, false))
	assert.False(t, e.reach(name1, ip2+":9090"))
	assert.False(t, e.reach(name1, hubOnNet+":8080"))
	shown := e.show()
	assert.Contains(t, shown, "-A FAMILY-HUB -j FAMILY-HUB-WRK\n")
	assert.Contains(t, shown, "-A FAMILY-HUB-WRK -s "+ip1+"/32 -d "+mainIP+"/32 -p tcp -m tcp --dport 8080 -j RETURN\n")
	assert.Contains(t, shown, "-A FAMILY-HUB-WRK -s "+ip1+"/32 -d "+subnet.String()+" -j DROP\n")

	// Delete: the container and its rules go; again is fine.
	require.NoError(t, e.rt.DeleteWorker(ctx, w2))
	_, err = dockerAPI.ContainerInspect(ctx, name2, client.ContainerInspectOptions{})
	assert.Error(t, err, "the deleted worker is gone")
	assert.NotContains(t, e.show(), " "+ip2+"/32 ")
	require.NoError(t, e.rt.DeleteWorker(ctx, w2))
	list, err := e.rt.Workers(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, w1, list[0].ID)
	assert.Equal(t, ip1, list[0].IP)

	// A stop takes the workers with the module, first.
	require.NoError(t, e.rt.Stop(ctx, spec))
	_, err = dockerAPI.ContainerInspect(ctx, name1, client.ContainerInspectOptions{})
	assert.Error(t, err, "a stopped module has no workers")
	e.rt.supervise(ctx)
	assert.NotContains(t, e.show(), "FAMILY-HUB-WRK -s ", "and no worker rules")
}

// Reaping: a worker that ended goes, with its rules; a deployer that starts again finds only leftovers and removes
// them all.
func TestIntegrationWorkerReaping(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	id := moduleID("t42v")
	spec := e.workerModule(id, "/probe", "serve", ":9090", "--exit-after", "3s")
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.Start(ctx, spec))
	short, _, ip := e.startWorker(spec)
	require.Eventually(t, func() bool {
		return !e.inspect(WorkerName(id, short)).Container.State.Running
	}, 20*time.Second, 200*time.Millisecond, "the worker ends by itself")
	e.rt.supervise(ctx)
	_, err := dockerAPI.ContainerInspect(ctx, WorkerName(id, short), client.ContainerInspectOptions{})
	assert.Error(t, err, "an ended worker is removed, never restarted")
	assert.NotContains(t, e.show(), " "+ip+"/32 ", "with its rules")

	// The deployer starts again (a crash, a host restart): this run started no worker, so every one is a leftover.
	long := e.workerModule(id) // the same module, a worker that keeps running
	long.Commit, long.Image = spec.Commit, spec.Image
	long.Manifest.Workers = map[string]contract.Worker{"probe": {Command: []string{"/probe", "serve", ":9090"}, Max: 3}}
	require.NoError(t, e.rt.Start(ctx, long))
	kept, _, _ := e.startWorker(long)
	e.rt.Close()
	h2, err := NewHost(e.h.cfg, dockerAPI, zap.NewNop())
	require.NoError(t, err)
	rt2 := New(h2, zap.NewNop())
	t.Cleanup(rt2.Close)
	require.NoError(t, rt2.Reconcile(ctx, []jobs.Spec{long}))
	_, err = dockerAPI.ContainerInspect(ctx, WorkerName(id, kept), client.ContainerInspectOptions{})
	assert.Error(t, err, "a leftover worker is removed at the deployer's start")
	assert.Equal(t, "running", strings.TrimSpace(e.cli("inspect", "-f", "{{.State.Status}}", MainName(id))),
		"the module itself is left alone")
}
