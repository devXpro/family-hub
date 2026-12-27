//go:build integration

package runtime

import (
	"context"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

func (e *env) gone(name string) bool {
	_, err := dockerAPI.ContainerInspect(context.Background(), name, client.ContainerInspectOptions{})
	return err != nil
}

func (e *env) netGone(name string) bool {
	_, err := dockerAPI.NetworkInspect(context.Background(), name, client.NetworkInspectOptions{})
	return err != nil
}

// Swap with rollback (§5.7): a version that dies is removed and the previous one runs again; a healthy one
// replaces it; a failed first deploy leaves no containers or networks.
func TestIntegrationSwapWithRollback(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	id := moduleID("t42s")
	v1 := e.probeSpec(id, []string{"serve", ":8080", "--version", "v1"}, nil)
	dies := e.probeSpec(id, []string{"serve", ":8080", "--version", "v2", "--exit-after", "1s", "--health", "503"}, nil)
	v3 := e.probeSpec(id, []string{"serve", ":8080", "--version", "v3"}, nil)
	require.NoError(t, e.rt.Reconcile(ctx, nil))

	log := &testLog{}
	restored, err := e.rt.Swap(ctx, nil, v1, log)
	require.NoError(t, err, log.String())
	assert.False(t, restored)
	got, _ := e.hubGet("http://" + MainName(id) + ":8080/")
	assert.Equal(t, "version v1", got)

	started := time.Now()
	log = &testLog{}
	restored, err = e.rt.Swap(ctx, &v1, dies, log)
	require.Error(t, err)
	assert.Less(t, time.Since(started), 50*time.Second, "a dying version is noticed before the 60 s are over")
	assert.Contains(t, err.Error(), "exited with code 3")
	assert.True(t, restored, "the previous version runs again")
	got, _ = e.hubGet("http://" + MainName(id) + ":8080/")
	assert.Equal(t, "version v1", got)
	assert.Equal(t, v1.Commit, e.inspect(MainName(id)).Container.Config.Labels[LabelCommit])
	assert.Contains(t, log.String(), "runs "+v1.Commit[:12]+" again")

	restored, err = e.rt.Swap(ctx, &v1, v3, &testLog{})
	require.NoError(t, err)
	assert.False(t, restored)
	got, _ = e.hubGet("http://" + MainName(id) + ":8080/")
	assert.Equal(t, "version v3", got)
	cs, err := e.h.owned(ctx, map[string]string{LabelModule: id})
	require.NoError(t, err)
	assert.Len(t, cs, 1, "only the new version's container is left")

	first := moduleID("t42f")
	bad := e.probeSpec(first, []string{"serve", ":8080", "--exit-after", "1s", "--health", "503"}, nil)
	restored, err = e.rt.Swap(ctx, nil, bad, &testLog{})
	require.Error(t, err)
	assert.False(t, restored)
	assert.True(t, e.gone(MainName(first)), "a failed first deploy leaves no container")
	assert.True(t, e.netGone(NetworkName(first)), "nor its network")
}

// A managed Mongo: the module's own user (no user or cluster administration), on an internal network only, with
// the profile where the image allows it; stopped after the module, and its files kept across a remove without wipe.
func TestIntegrationManagedMongo(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	id := moduleID("t42m")
	spec := e.probeSpec(id, []string{"serve", ":8080"}, func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true, Database: contract.DatabaseMongo}
	})
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.Start(ctx, spec))

	db := e.inspect(DBName(id)).Container
	assert.Equal(t, MongoImage, db.Config.Image)
	assert.Equal(t, "999:999", db.Config.User)
	assert.True(t, db.HostConfig.ReadonlyRootfs)
	assert.Equal(t, []string{"ALL"}, db.HostConfig.CapDrop)
	assert.Contains(t, db.HostConfig.SecurityOpt, "no-new-privileges:true")
	assert.Equal(t, RoleDB, db.Config.Labels[LabelRole])
	assert.Len(t, db.NetworkSettings.Networks, 1, "the database is on its internal network only")
	ep := db.NetworkSettings.Networks[DBNetworkName(id)]
	require.NotNil(t, ep)
	assert.Contains(t, ep.Aliases, "db")
	dbNet, err := dockerAPI.NetworkInspect(ctx, DBNetworkName(id), client.NetworkInspectOptions{})
	require.NoError(t, err)
	assert.True(t, dbNet.Network.Internal)
	assert.NotContains(t, e.inspect(e.hub).Container.NetworkSettings.Networks, DBNetworkName(id), "the hub never joins it")
	assert.Contains(t, e.inspect(MainName(id)).Container.Config.Env, "HUB_DB_URL_FILE=/run/secrets/HUB_DB_URL")

	raw, err := os.ReadFile(filepath.Join(e.stack, "data", "deployer", "secrets", id, contract.SecretDBURL)) //nolint:gosec // G304: the test's own stack
	require.NoError(t, err)
	u, err := url.Parse(string(raw))
	require.NoError(t, err)
	assert.Equal(t, "hub", u.User.Username(), "the module's own user, never root")
	assert.Equal(t, "db:27017", u.Host)
	assert.Equal(t, "/", u.Path, "no fixed database")
	assert.Equal(t, "admin", u.Query().Get("authSource"))
	fi, err := os.Stat(filepath.Join(e.stack, "data", "deployer", "secrets", id, contract.SecretDBURL))
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o400), fi.Mode().Perm())

	check := func() {
		t.Helper()
		got, ok := e.hubGet("http://" + MainName(id) + ":8080/db")
		assert.True(t, ok, "the module's database works: %s", got)
		assert.Equal(t, "db ok", got, "it creates, indexes and drops a database, and may not create users")
	}
	require.Eventually(t, func() bool {
		got, _ := e.hubGet("http://" + MainName(id) + ":8080/db")
		return got == "db ok"
	}, 60*time.Second, time.Second)
	check()
	e.dbFiles(id, contract.DatabaseMongo)
	assert.True(t, e.reach(MainName(id), "1.1.1.1:443"), "with its database network the module still reaches the internet")

	require.NoError(t, e.rt.Stop(ctx, spec))
	mainState := e.inspect(MainName(id)).Container.State
	dbState := e.inspect(DBName(id)).Container.State
	assert.False(t, mainState.Running)
	assert.False(t, dbState.Running)
	assert.GreaterOrEqual(t, dbState.FinishedAt, mainState.FinishedAt, "the database stops last")

	require.NoError(t, e.rt.Remove(ctx, spec, false))
	assert.True(t, e.gone(DBName(id)))
	assert.True(t, e.netGone(DBNetworkName(id)))
	assert.False(t, isEmptyDir(filepath.Join(e.stack, "data", "modules", id, "db")), "the database's files stay")
	require.NoError(t, e.rt.Start(ctx, spec))
	require.Eventually(t, func() bool {
		got, _ := e.hubGet("http://" + MainName(id) + ":8080/db")
		return got == "db ok"
	}, 60*time.Second, time.Second, "the kept database starts again with its credentials")
	require.NoError(t, e.rt.Remove(ctx, spec, true))
	_, err = os.Stat(filepath.Join(e.stack, "data", "modules", id))
	assert.True(t, os.IsNotExist(err))
}

// A managed Postgres: the module's role may create databases but is no superuser.
func TestIntegrationManagedPostgres(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	id := moduleID("t42g")
	spec := e.probeSpec(id, []string{"serve", ":8080"}, func(m *contract.Manifest) {
		m.Storage = contract.Storage{Database: contract.DatabasePostgres}
	})
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.Start(ctx, spec))
	db := e.inspect(DBName(id)).Container
	assert.Equal(t, PostgresImage, db.Config.Image)
	assert.Equal(t, "70:70", db.Config.User)
	assert.True(t, db.HostConfig.ReadonlyRootfs)

	raw, err := os.ReadFile(filepath.Join(e.stack, "data", "deployer", "secrets", id, contract.SecretDBURL)) //nolint:gosec // G304: the test's own stack
	require.NoError(t, err)
	local := strings.Replace(string(raw), "@db:5432", "@127.0.0.1:5432", 1)
	psql := func(sql string) (string, bool) {
		return e.exec(DBName(id), "psql", local, "-tAc", sql)
	}
	require.Eventually(t, func() bool { _, ok := psql("select 1"); return ok }, 60*time.Second, time.Second)
	out, ok := psql("select rolsuper, rolcreatedb, rolcreaterole from pg_roles where rolname = current_user")
	require.True(t, ok, out)
	assert.Equal(t, "f|t|f", strings.TrimSpace(out), "no superuser, may create databases, may not create roles")
	out, ok = psql("create database acc_probe")
	assert.True(t, ok, out)
	out, ok = psql("drop database acc_probe")
	assert.True(t, ok, out)
	got, ok := e.hubGet("http://" + MainName(id) + ":8080/db")
	assert.True(t, ok, got)
	e.dbFiles(id, contract.DatabasePostgres)
}

// dbFiles checks the owners and modes of a module's database files: the passwords and the init script are the
// database user's alone, as are its data files; HUB_DB_URL is the module's.
func (e *env) dbFiles(id, kind string) {
	e.t.Helper()
	db := dbKinds[kind].user
	e.private(filepath.Join("data", "deployer", "secrets", id), user{UID: 65532, GID: 65532})
	e.private(filepath.Join("data", "deployer", "dbauth", id), db)
	e.owned(filepath.Join(e.stack, "data", "modules", id, "db"), db, 0o700)
}

// Reconcile removes what is this stack's and stale (sandboxes, helpers, removed modules, old versions), and never
// what is not its own.
func TestIntegrationReconcileCleansUp(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	keep := e.probeSpec(moduleID("t42k"), []string{"serve", ":8080"}, nil)
	ghost := e.probeSpec(moduleID("t42x"), []string{"serve", ":8080"}, nil)
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.Start(ctx, keep))
	require.NoError(t, e.rt.Start(ctx, ghost))
	stack := e.h.stackID()
	keepID := e.inspect(MainName(keep.ID)).Container.ID

	label := func(kv ...string) []string {
		var args []string
		for _, l := range kv {
			args = append(args, "--label", l)
		}
		return args
	}
	sandboxNet := "fh-sbx-" + e.tag
	e.cli(append(append([]string{"network", "create", "--internal"}, label(LabelStack+"="+stack, LabelSandbox+"=x", LabelModule+"="+keep.ID, LabelRole+"=sandbox")...), sandboxNet)...)
	run := func(name string, labels ...string) {
		e.cli(append(append([]string{"create", "--name", name}, label(labels...)...), alpine, "true")...)
	}
	run("fh-t42-sbx-"+e.tag, LabelStack+"="+stack, LabelSandbox+"=x", LabelModule+"="+keep.ID)
	run("fh-t42-old-"+e.tag, LabelStack+"="+stack, LabelModule+"="+keep.ID, LabelRole+"=main", LabelCommit+"="+strings.Repeat("0", 40))
	run("fh-t42-fw-"+e.tag, LabelStack+"="+stack, LabelRole+"="+RoleFirewall)
	run("fh-t42-foreign-"+e.tag, LabelModule+"="+keep.ID, LabelRole+"=main", testLabel+"="+e.tag) // e.g. a hubctl check
	leave, err := e.h.join(ctx, NetworkName(keep.ID))
	require.NoError(t, err)
	_ = leave // a crashed run never left

	require.NoError(t, e.rt.Reconcile(ctx, []jobs.Spec{keep}))
	for _, name := range []string{"fh-t42-sbx-" + e.tag, "fh-t42-old-" + e.tag, "fh-t42-fw-" + e.tag, MainName(ghost.ID)} {
		assert.True(t, e.gone(name), "%s is removed", name)
	}
	assert.True(t, e.netGone(sandboxNet))
	assert.True(t, e.netGone(NetworkName(ghost.ID)), "a removed module's network goes")
	assert.False(t, e.gone("fh-t42-foreign-"+e.tag), "what is not this stack's stays")
	assert.Equal(t, keepID, e.inspect(MainName(keep.ID)).Container.ID, "the running module is left alone")
	assert.NotContains(t, e.inspect(e.dep).Container.NetworkSettings.Networks, NetworkName(keep.ID),
		"the deployer left the module's network")
	assert.Contains(t, e.inspect(e.hub).Container.NetworkSettings.Networks, NetworkName(keep.ID))
	subnets, err := e.h.store.Subnets()
	require.NoError(t, err)
	assert.Contains(t, subnets, NetworkName(keep.ID))
	assert.NotContains(t, subnets, NetworkName(ghost.ID), "its subnet is free again")
	assert.False(t, e.netGone(e.h.cfg.BuildNetwork), "the build network is kept")
	assert.True(t, DefaultSubnetPool.Contains(subnets[e.h.cfg.BuildNetwork].Addr()), "with a /24 of the pool")
	assert.NotContains(t, e.inspect(e.hub).Container.NetworkSettings.Networks, e.h.cfg.BuildNetwork, "never the hub's")
}

// The supervisor starts a crashed container again, with a backoff, and joins the hub back to the module networks:
// after it left one, and after `docker compose up` recreated its container.
func TestIntegrationSupervisor(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	crashy := e.probeSpec(moduleID("t42c"), []string{"serve", ":8080", "--exit-after", "3s"}, nil)
	steady := e.probeSpec(moduleID("t42v"), []string{"serve", ":8080", "--version", "steady"}, nil)
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.Start(ctx, crashy))
	require.NoError(t, e.rt.Start(ctx, steady))
	running := func() bool { return e.inspect(MainName(crashy.ID)).Container.State.Running }
	at := func(t0 time.Time) { e.rt.now = func() time.Time { return t0 } }
	t0 := time.Now()
	require.Eventually(t, func() bool { return !running() }, 30*time.Second, 200*time.Millisecond)
	at(t0)
	e.rt.supervise(ctx)
	assert.True(t, running(), "restarted")
	require.Eventually(t, func() bool { return !running() }, 30*time.Second, 200*time.Millisecond)
	at(t0.Add(500 * time.Millisecond))
	e.rt.supervise(ctx)
	assert.False(t, running(), "a crash within the backoff (1 s after the first restart) waits")
	at(t0.Add(1500 * time.Millisecond))
	e.rt.supervise(ctx)
	assert.True(t, running(), "restarted after the backoff")
	e.rt.now = time.Now

	hubOn := func(id string) bool {
		_, on := e.inspect(e.hub).Container.NetworkSettings.Networks[NetworkName(id)]
		return on
	}
	e.cli("network", "disconnect", NetworkName(steady.ID), e.hub)
	e.rt.supervise(ctx)
	assert.True(t, hubOn(steady.ID), "the hub is back")

	// Docker's start event of the recreated hub joins it at once, without a supervisor round.
	old := e.inspect(e.hub).Container.ID
	e.cli("rm", "-f", "-v", e.hub)
	e.startHub()
	require.NotEqual(t, old, e.inspect(e.hub).Container.ID)
	require.Eventually(t, func() bool { return hubOn(steady.ID) && hubOn(crashy.ID) }, 15*time.Second, 200*time.Millisecond,
		"the recreated hub joins every module network")
	got, ok := e.hubGet("http://" + MainName(steady.ID) + ":8080/")
	assert.True(t, ok, got)
	assert.Equal(t, "version steady", got, "and reaches the module")

	require.NoError(t, e.rt.Stop(ctx, crashy))
	e.rt.supervise(ctx)
	assert.False(t, running(), "a stopped module stays stopped")
}
