package runtime

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/sandbox"
	"github.com/devXpro/family-hub/pkg/contract"
)

func TestReconcile(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	keep := u.module("keep", "a", nil)
	withDB := u.module("store", "b", func(m *contract.Manifest) { m.Storage.Database = contract.DatabaseMongo })
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	stack := u.h.stackID()
	require.NotEmpty(t, stack)
	assert.Equal(t, 1, u.countCalls("create fh-firewall-"), "the firewall is applied")
	require.NoError(t, u.rt.Start(ctx, keep))

	// What a crashed run or a removed module left behind.
	ours := func(extra map[string]string) map[string]string {
		l := map[string]string{LabelStack: stack}
		for k, v := range extra {
			l[k] = v
		}
		return l
	}
	u.d.addContainer("fh-sbx-old", ours(map[string]string{LabelSandbox: "old", LabelModule: "keep"}))
	u.d.addContainer("fh-firewall-old", ours(map[string]string{LabelRole: RoleFirewall}))
	u.d.addContainer("fh-mod-gone", ours(map[string]string{LabelModule: "gone", LabelRole: RoleMain}))
	u.d.addContainer("fh-mod-keep_stale", ours(map[string]string{LabelModule: "keep", LabelRole: RoleProcess,
		LabelCommit: strings.Repeat("0", 40)}))
	u.d.addContainer("hubctl-keep-check", map[string]string{LabelModule: "keep", LabelRole: RoleMain}) // not this stack's
	u.d.addNetwork("fh-sbx-old", "10.231.200.0/24", ours(map[string]string{LabelSandbox: "old", LabelModule: "keep", LabelRole: roleNetSandbox}), true)
	u.d.addNetwork("fh-mod-gone", "10.231.201.0/24", ours(map[string]string{LabelModule: "gone", LabelRole: roleNetModule}), false)
	require.NoError(t, os.MkdirAll(filepath.Join(u.stack, "data/deployer/sandbox/old/secrets"), 0o700))
	leave, err := u.h.join(ctx, NetworkName("keep"))
	require.NoError(t, err)
	_ = leave // the run crashed before it left

	keepID := u.d.byName(MainName("keep")).id
	require.NoError(t, u.rt.Reconcile(ctx, []jobs.Spec{keep, withDB}))
	for _, gone := range []string{"fh-sbx-old", "fh-firewall-old", "fh-mod-gone", "fh-mod-keep_stale"} {
		assert.Nil(t, u.d.byName(gone), "%s is removed", gone)
	}
	assert.Nil(t, u.d.netByName("fh-sbx-old"))
	assert.Nil(t, u.d.netByName("fh-mod-gone"))
	assert.NotNil(t, u.d.byName("hubctl-keep-check"), "what is not this stack's stays")
	assert.Equal(t, keepID, u.d.byName(MainName("keep")).id, "the running module is left alone")
	assert.NotContains(t, u.d.byName(selfName).nets, NetworkName("keep"), "the deployer left the module's network")
	_, err = os.Stat(filepath.Join(u.stack, "data/deployer/sandbox/old"))
	assert.True(t, os.IsNotExist(err), "old sandbox files go")

	// Every module's networks exist, with the hub on the module networks.
	for _, n := range []string{"fh-mod-keep", "fh-mod-store", "fh-mod-store-db"} {
		assert.NotNil(t, u.d.netByName(n), n)
	}
	hub := u.d.byName("fh-hub")
	assert.Contains(t, hub.nets, "fh-mod-store")
	assert.NotContains(t, hub.nets, "fh-mod-store-db")

	assert.Error(t, u.rt.Reconcile(ctx, []jobs.Spec{{ID: "BAD"}}), "a damaged record is refused")
}

func TestStartStop(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	s := u.module("school", "a", func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true, Database: contract.DatabaseMongo}
		m.Processes = map[string]contract.Process{"worker": {Command: []string{"entrypoint-sync", "school-module", "worker"}}}
	})
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	require.NoError(t, u.rt.Start(ctx, s))
	for _, name := range []string{"fh-mod-school", "fh-mod-school_worker", "fh-mod-school.db"} {
		c := u.d.byName(name)
		require.NotNil(t, c, name)
		assert.True(t, c.running, name)
	}
	main := u.d.byName("fh-mod-school")
	assert.Equal(t, "/srv/stack/data/deployer/secrets/school", main.host.Mounts[1].Source, "host paths come from the stack mount")
	db := u.d.byName("fh-mod-school.db")
	assert.Contains(t, db.nets, "fh-mod-school-db")
	assert.Len(t, db.nets, 1)
	assert.Equal(t, 1, u.countCalls("pull "+MongoImage), "the pinned database image")
	assert.NotContains(t, u.d.byName(selfName).nets, "fh-mod-school", "the deployer left after the health check")
	assert.Equal(t, 1, u.countCalls("connect "+selfName+" fh-mod-school")-u.countCalls("connect "+selfName+" fh-mod-school-db"))
	assert.NotContains(t, u.d.byName(selfName).nets, "fh-mod-school-db", "and the database's network after its wait")

	// Starting again leaves what runs alone; a stopped process is created again.
	require.NoError(t, u.rt.Start(ctx, s))
	assert.Equal(t, 3, u.countCalls("create fh-mod-school"))
	u.d.exit("fh-mod-school_worker", 1)
	require.NoError(t, u.rt.Start(ctx, s))
	assert.Equal(t, 4, u.countCalls("create fh-mod-school"))
	assert.Equal(t, main.id, u.d.byName("fh-mod-school").id)

	// Stop: the main container and the processes, then the database last.
	before := len(u.d.Calls())
	require.NoError(t, u.rt.Stop(ctx, s))
	stops := slices.DeleteFunc(slices.Clone(u.d.Calls()[before:]), func(c string) bool { return !strings.HasPrefix(c, "stop ") })
	require.Len(t, stops, 3, "%v", stops)
	assert.Equal(t, "stop fh-mod-school.db", stops[2], "the database stops last")
	for _, name := range []string{"fh-mod-school", "fh-mod-school_worker", "fh-mod-school.db"} {
		assert.False(t, u.d.byName(name).running, name)
	}
	require.NoError(t, u.rt.Stop(ctx, s), "stopping a stopped module is fine")
	require.NoError(t, u.rt.Stop(ctx, u.module("never", "c", nil)), "and one that never ran")
}

// An image's VOLUME /data without storage.volume gets a small tmpfs, never an anonymous volume outside the stack.
func TestImageVolumeGetsTmpfs(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := u.module("vols", "a", nil)
	u.d.addImage(s.Image, "65532", "/data", "/tmp")
	u.labelImage(s)
	require.NoError(t, u.rt.Start(ctx, s))
	main := u.d.byName(MainName("vols"))
	assert.Contains(t, main.host.Tmpfs["/data"], "size=16m")
	assert.Equal(t, tmpfsTmp, main.host.Tmpfs["/tmp"])
	assert.Equal(t, "65532", main.cfg.User)
	_, err := os.Stat(filepath.Join(u.stack, "data/modules/vols/data"))
	assert.True(t, os.IsNotExist(err), "no /data folder without storage.volume")
}

func TestStartRefuses(t *testing.T) {
	u := newUnit(t, func(c *Config) { c.Issuer = "" })
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	err := u.rt.Start(ctx, u.module("aa", "a", nil))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "FD_HUB_ISSUER")

	u = newUnit(t)
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := u.module("root", "a", nil)
	u.d.addImage(s.Image, "0")
	u.labelImage(s)
	err = u.rt.Start(ctx, s)
	require.Error(t, err, "an image that runs as root is never started")
	assert.Contains(t, err.Error(), "numeric non-zero uid")
	assert.Nil(t, u.d.byName(MainName("root")))

	// The tag holds 12 characters of the commit: an image tagged so that is another commit's, or no build's at all,
	// is refused before a container is made from it, in the runtime and in the sandbox.
	for name, labels := range map[string]map[string]string{
		"another commit": {LabelModule: "tagged", LabelCommit: strings.Repeat("a", 12) + strings.Repeat("f", 28)},
		"another module": {LabelModule: "other", LabelCommit: strings.Repeat("a", 40)},
		"no labels":      nil,
	} {
		other := u.module("tagged", "a", nil)
		u.d.labelImage(other.Image, labels)
		err = u.rt.Start(ctx, other)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "is not module tagged at commit "+other.Commit, name)
		assert.Nil(t, u.d.byName(MainName("tagged")), name)
		_, err = u.h.Isolate(ctx, other, sandbox.Files{JWKS: []byte(`{"keys":[]}`)})
		assert.ErrorContains(t, err, "is not module tagged", name)
	}

	bad := u.module("bb", "b", nil)
	bad.Manifest.ID = "other"
	assert.Error(t, u.rt.Start(ctx, bad), "the manifest's id must be the module's")

	sick := u.module("sick", "c", nil)
	u.setSick(MainName("sick"), true)
	started := time.Now()
	err = u.rt.Start(ctx, sick)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "did not answer GET /healthz with 200")
	assert.Less(t, time.Since(started), 10*time.Second)
}

func TestSwap(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	v1 := u.module("notes", "1", nil)
	v2 := u.module("notes", "2", nil)
	v3 := u.module("notes", "3", nil)
	log := &memLog{}

	restored, err := u.rt.Swap(ctx, nil, v1, log)
	require.NoError(t, err)
	assert.False(t, restored)
	assert.Equal(t, v1.Commit, u.d.byName("fh-mod-notes").cfg.Labels[LabelCommit])
	assert.Contains(t, log.String(), "runs "+v1.Commit[:12]+" and is healthy")

	// v2 dies at once: it is removed and v1 runs again.
	u.d.onStart = func(f *fakeDocker, c *fakeContainer) {
		if c.cfg.Labels[LabelCommit] == v2.Commit {
			f.exit(c.name, 3)
		}
	}
	restored, err = u.rt.Swap(ctx, &v1, v2, log)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exited with code 3")
	assert.True(t, restored)
	assert.Equal(t, v1.Commit, u.d.byName("fh-mod-notes").cfg.Labels[LabelCommit])
	assert.True(t, u.d.byName("fh-mod-notes").running)

	// v3 is healthy and replaces v1.
	restored, err = u.rt.Swap(ctx, &v1, v3, log)
	require.NoError(t, err)
	assert.False(t, restored)
	assert.Equal(t, v3.Commit, u.d.byName("fh-mod-notes").cfg.Labels[LabelCommit])

	// The previous version cannot start either: the error says both, and restored is false.
	v4 := u.module("notes", "4", nil)
	u.d.onStart = func(f *fakeDocker, c *fakeContainer) { f.exit(c.name, 2) }
	restored, err = u.rt.Swap(ctx, &v3, v4, log)
	require.Error(t, err)
	assert.False(t, restored)
	assert.Contains(t, err.Error(), "starting the previous version again failed too")

	// A first deploy that fails leaves neither containers nor networks.
	restored, err = u.rt.Swap(ctx, nil, u.module("fresh", "5", nil), log)
	require.Error(t, err)
	assert.False(t, restored)
	assert.Nil(t, u.d.byName("fh-mod-fresh"))
	assert.Nil(t, u.d.netByName("fh-mod-fresh"))

	other := u.module("other", "6", nil)
	_, err = u.rt.Swap(ctx, &other, v1, log)
	assert.Error(t, err, "a swap stays within one module")
}

func TestSwapDropsAnUnusedDatabase(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	withDB := u.module("notes", "1", func(m *contract.Manifest) { m.Storage.Database = contract.DatabaseMongo })
	without := u.module("notes", "2", nil)
	_, err := u.rt.Swap(ctx, nil, withDB, &memLog{})
	require.NoError(t, err)
	require.NotNil(t, u.d.byName(DBName("notes")))
	_, err = u.rt.Swap(ctx, &withDB, without, &memLog{})
	require.NoError(t, err)
	assert.Nil(t, u.d.byName(DBName("notes")), "the database container goes")
	assert.Nil(t, u.d.netByName(DBNetworkName("notes")))
	_, err = os.Stat(filepath.Join(u.stack, "data/modules/notes/db"))
	assert.NoError(t, err, "its files stay for a rollback")
}

func TestRemove(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := u.module("notes", "a", func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true, Database: contract.DatabasePostgres}
		m.Secrets = []string{"TOKEN"}
	})
	require.NoError(t, u.rt.Start(ctx, s))
	require.NoError(t, u.rt.SetSecrets(ctx, s, map[string]string{"TOKEN": "v"}))

	require.NoError(t, u.rt.Remove(ctx, s, false))
	for _, name := range []string{"fh-mod-notes", "fh-mod-notes.db"} {
		assert.Nil(t, u.d.byName(name), name)
	}
	assert.Nil(t, u.d.netByName("fh-mod-notes"))
	assert.Nil(t, u.d.netByName("fh-mod-notes-db"))
	assert.NotContains(t, u.d.byName("fh-hub").nets, "fh-mod-notes", "the hub left")
	for _, dir := range []string{"data/modules/notes", "data/deployer/secrets/notes/TOKEN", "data/deployer/dbauth/notes"} {
		_, err := os.Stat(filepath.Join(u.stack, dir))
		assert.NoError(t, err, "%s is kept without wipe", dir)
	}
	recorded, err := u.h.store.Subnets()
	require.NoError(t, err)
	assert.Equal(t, []string{BuildNetwork}, slices.Collect(maps.Keys(recorded)), "the module's subnets are free again")

	require.NoError(t, u.rt.Remove(ctx, s, true))
	for _, dir := range []string{"data/modules/notes", "data/deployer/secrets/notes", "data/deployer/dbauth/notes"} {
		_, err := os.Stat(filepath.Join(u.stack, dir))
		assert.True(t, os.IsNotExist(err), "%s is wiped", dir)
	}

	// Before the stack ever made anything, a remove only deletes files.
	fresh := newUnit(t)
	require.NoError(t, os.MkdirAll(filepath.Join(fresh.stack, "data/modules/xx/data"), 0o700))
	require.NoError(t, fresh.rt.Remove(ctx, fresh.module("xx", "a", nil), true))
	_, err = os.Stat(filepath.Join(fresh.stack, "data/modules/xx"))
	assert.True(t, os.IsNotExist(err))
}

func TestSetSecrets(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	s := u.module("notes", "a", func(m *contract.Manifest) { m.Secrets = []string{"API_KEY", "MODE"} })
	require.NoError(t, u.rt.SetSecrets(ctx, s, map[string]string{"API_KEY": "k1", "MODE": "draft"}))
	dir := filepath.Join(u.stack, "data/deployer/secrets/notes")
	for name, want := range map[string]string{"API_KEY": "k1", "MODE": "draft"} {
		got, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: the test's own stack
		require.NoError(t, err)
		assert.Equal(t, want, string(got))
		assert.Equal(t, os.FileMode(0o400), mode(t, filepath.Join(dir, name)))
	}
	for _, bad := range []string{contract.SecretKEK, contract.SecretDBURL, "UNDECLARED", "../x"} {
		err := u.rt.SetSecrets(ctx, s, map[string]string{bad: "v"})
		require.Error(t, err, bad)
		assert.NotContains(t, err.Error(), "v\"", "never the value")
	}
}

func TestRedactModule(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	s := u.module("notes", "a", func(m *contract.Manifest) {
		m.Storage.Database = contract.DatabaseMongo
		m.Secrets = []string{"API_KEY"}
	})
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	require.NoError(t, u.rt.SetSecrets(ctx, s, map[string]string{"API_KEY": "the-key"}))
	log := &memLog{}
	_, err := u.rt.Swap(ctx, nil, s, log)
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(u.stack, "data/deployer/secrets/notes", contract.SecretDBURL))
	require.NoError(t, err)
	password, err := urlPassword(string(raw), dbKinds[contract.DatabaseMongo])
	require.NoError(t, err)
	assert.Contains(t, log.redacted, "the-key")
	assert.Contains(t, log.redacted, string(raw))
	assert.Contains(t, log.redacted, password)
	kek, err := os.ReadFile(filepath.Join(u.stack, "data/deployer/secrets/notes", contract.SecretKEK))
	require.NoError(t, err)
	assert.Contains(t, log.redacted, string(kek))
}

func TestSupervisor(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	s := u.module("notes", "a", nil)
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	require.NoError(t, u.rt.Start(ctx, s))
	t0 := time.Now()
	u.rt.now = func() time.Time { return t0 }
	running := func() bool { return u.d.byName(MainName("notes")).running }

	u.d.exit(MainName("notes"), 1)
	u.rt.supervise(ctx)
	assert.True(t, running(), "a crashed container starts again")
	u.d.exit(MainName("notes"), 1)
	u.rt.supervise(ctx)
	assert.False(t, running(), "within its backoff it waits")
	u.rt.now = func() time.Time { return t0.Add(1500 * time.Millisecond) }
	u.rt.supervise(ctx)
	assert.True(t, running())

	// A module busy with a job is the job's.
	unlock, err := u.rt.lock(ctx, "notes")
	require.NoError(t, err)
	u.d.exit(MainName("notes"), 1)
	u.rt.now = func() time.Time { return t0.Add(time.Hour) }
	u.rt.supervise(ctx)
	assert.False(t, running())
	unlock()

	require.NoError(t, u.rt.Stop(ctx, s))
	u.rt.supervise(ctx)
	assert.False(t, running(), "a stopped module stays stopped")

	// The hub off a module network is joined again.
	u.d.cut("fh-hub", "fh-mod-notes")
	u.rt.supervise(ctx)
	assert.True(t, u.d.onNet("fh-hub", "fh-mod-notes"))
}

func TestHubWatcher(t *testing.T) {
	u := newUnit(t, func(c *Config) { c.SuperviseEvery = time.Hour })
	ctx := t.Context()
	s := u.module("notes", "a", nil)
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	require.NoError(t, u.rt.Start(ctx, s))
	// compose recreates the hub: a new container of the same name, on its own networks only.
	u.d.drop("fh-hub")
	u.d.addContainer("fh-hub", nil, "fh-edge")
	require.False(t, u.d.onNet("fh-hub", "fh-mod-notes"))
	u.d.events <- events.Message{Type: events.ContainerEventType, Action: events.ActionStart}
	require.Eventually(t, func() bool { return u.d.onNet("fh-hub", "fh-mod-notes") }, 5*time.Second, 20*time.Millisecond,
		"Docker's start event joins the recreated hub at once")
}

func TestIsolate(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := u.module("notes", "a", func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true, Database: contract.DatabaseMongo}
		m.Processes = map[string]contract.Process{"worker": {Command: []string{"/w"}}}
	})
	iso, err := u.h.Isolate(ctx, s, sandbox.Files{JWKS: []byte(`{"keys":[]}`), Secrets: map[string][]byte{"HUB_KEK": []byte("k")}})
	require.NoError(t, err)
	inner := iso.(*isolated)
	name := sandboxName(inner.run)
	n := u.d.netByName(name)
	require.NotNil(t, n)
	assert.True(t, n.opts.Internal, "no egress")
	assert.Equal(t, inner.run, n.opts.Labels[LabelSandbox])
	main := u.d.byName(name)
	require.NotNil(t, main)
	assert.Contains(t, main.cfg.Env, "HUB_ISSUER="+sandbox.Issuer)
	assert.Contains(t, main.host.Tmpfs, "/data", "an empty temporary /data")
	assert.Len(t, main.nets, 1)
	assert.Nil(t, u.d.byName(ProcessName("notes", "worker")), "processes do not run in the sandbox")
	db := u.d.byName(sandboxDBName(inner.run))
	require.NotNil(t, db)
	assert.Contains(t, db.host.Tmpfs, "/data/db")
	assert.Equal(t, []string{"db"}, db.nets[name].Aliases)
	assert.Len(t, iso.Redact(), 2, "the database's throwaway password and URL")
	assert.Equal(t, "http://"+name+":8080", iso.BaseURL())
	require.NoError(t, iso.WaitHealthy(ctx))
	assert.Contains(t, u.d.byName(selfName).nets, name, "the deployer joined the sandbox")
	_, err = os.Stat(filepath.Join(u.stack, "data/deployer/sandbox", inner.run, "secrets", "HUB_DB_URL"))
	require.NoError(t, err)

	require.NoError(t, iso.Close(ctx))
	assert.Nil(t, u.d.byName(name))
	assert.Nil(t, u.d.byName(sandboxDBName(inner.run)))
	assert.Nil(t, u.d.netByName(name))
	assert.NotContains(t, u.d.byName(selfName).nets, name)
	_, err = os.Stat(filepath.Join(u.stack, "data/deployer/sandbox", inner.run))
	assert.True(t, os.IsNotExist(err))
	stored, err := u.h.StoredSecrets(s)
	require.NoError(t, err)
	assert.Empty(t, stored)
}

// A module that crash-loops: after 3 restarts within 10 minutes it is crashing, which the jobs runner
// shows as failed, until it has run for 10 minutes without a restart. A stop or a start begins the count again.
func TestCrashing(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	s := u.module("notes", "a", nil)
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	require.NoError(t, u.rt.Start(ctx, s))
	reporter, ok := jobs.Runtime(u.rt).(jobs.CrashReporter)
	require.True(t, ok, "the jobs runner finds it by a type assertion")
	t0 := time.Now()
	at := func(d time.Duration) { u.rt.now = func() time.Time { return t0.Add(d) } }
	crash := func(d time.Duration) {
		t.Helper()
		u.d.exit(MainName("notes"), 1)
		at(d)
		u.rt.supervise(ctx)
		require.True(t, u.d.byName(MainName("notes")).running, "restarted at %s", d)
	}

	crash(0)
	crash(time.Minute)
	assert.False(t, reporter.Crashing("notes"), "two restarts are no crash loop")
	crash(2 * time.Minute)
	assert.True(t, reporter.Crashing("notes"), "three within 10 minutes are")
	assert.False(t, reporter.Crashing("other"))
	assert.NotEmpty(t, u.logged(zapcore.WarnLevel), "and the deployer says so")

	at(11 * time.Minute)
	u.rt.supervise(ctx)
	assert.True(t, reporter.Crashing("notes"), "9 minutes after the last restart it still is")
	u.d.exit(MainName("notes"), 1)
	at(12*time.Minute + 30*time.Second)
	u.rt.supervise(ctx)
	assert.True(t, reporter.Crashing("notes"), "down, it never settles")
	at(22 * time.Minute)
	u.rt.supervise(ctx)
	assert.True(t, reporter.Crashing("notes"), "restarted at 12:30: not yet 10 minutes of running")
	at(23 * time.Minute)
	u.rt.supervise(ctx)
	assert.False(t, reporter.Crashing("notes"), "10 minutes of running end it")

	crash(30 * time.Minute)
	crash(31 * time.Minute)
	crash(32 * time.Minute)
	require.True(t, reporter.Crashing("notes"))
	require.NoError(t, u.rt.Stop(ctx, s))
	assert.False(t, reporter.Crashing("notes"), "a stopped module is no crash loop")
	require.NoError(t, u.rt.Start(ctx, s))
	assert.False(t, reporter.Crashing("notes"), "and a start begins the count again")
}

// The jobs runner wipes the kept data of a module it no longer has a record of with Remove(Spec{ID: id}, true):
// the id alone reaches every file the module left, and its containers and networks.
func TestRemoveWithOnlyTheID(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := u.module("notes", "a", func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true, Database: contract.DatabaseMongo}
		m.Secrets = []string{"TOKEN"}
	})
	require.NoError(t, u.rt.Start(ctx, s))
	require.NoError(t, u.rt.SetSecrets(ctx, s, map[string]string{"TOKEN": "v"}))
	require.NoError(t, u.rt.Remove(ctx, s, false), "removed with its data kept")
	kept := []string{"data/modules/notes", "data/deployer/secrets/notes", "data/deployer/dbauth/notes"}
	for _, dir := range kept {
		_, err := os.Stat(filepath.Join(u.stack, dir))
		require.NoError(t, err, "%s is kept", dir)
	}

	require.NoError(t, u.rt.Remove(ctx, jobs.Spec{ID: "notes"}, true))
	for _, dir := range kept {
		_, err := os.Stat(filepath.Join(u.stack, dir))
		assert.True(t, os.IsNotExist(err), "%s is wiped from the id alone", dir)
	}

	again := u.module("again", "b", func(m *contract.Manifest) { m.Storage.Volume = true })
	require.NoError(t, u.rt.Start(ctx, again))
	require.NoError(t, u.rt.Remove(ctx, jobs.Spec{ID: "again"}, true))
	assert.Nil(t, u.d.byName(MainName("again")), "a container of the id goes too")
	assert.Nil(t, u.d.netByName(NetworkName("again")))
	assert.NotContains(t, u.d.byName("fh-hub").nets, NetworkName("again"))
	_, err := os.Stat(filepath.Join(u.stack, "data/modules/again"))
	assert.True(t, os.IsNotExist(err))
	require.NoError(t, u.rt.Remove(ctx, jobs.Spec{ID: "again"}, true), "with nothing left it is fine")
	assert.Error(t, u.rt.Remove(ctx, jobs.Spec{ID: "../x"}, true), "the id is checked")
}
