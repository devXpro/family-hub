package runtime

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/internal/deployer/sandbox"
	"github.com/devXpro/family-hub/pkg/contract"
)

// withDB is a module of u with a database of kind.
func withDB(u *uenv, id, commit, kind string) jobs.Spec {
	return u.module(id, commit, func(m *contract.Manifest) { m.Storage.Database = kind })
}

// noModuleBefore fails the test when, at a dial of the database db, a container named main exists already: the
// module must start only once its database accepts connections.
func noModuleBefore(t *testing.T, u *uenv, db, main string) {
	t.Helper()
	u.onDial = func(host string) {
		if host == db && u.d.byName(main) != nil {
			t.Errorf("%s exists while %s is not ready yet", main, db)
		}
	}
}

// A module starts only once its database accepts connections: a first start initializes the database (seconds, a
// minute or more on a slow CPU), and a module that asks it once at start would exit before it is healthy. Both kinds,
// on their own ports.
func TestStartWaitsForItsDatabase(t *testing.T) {
	for kind, port := range map[string]string{contract.DatabaseMongo: "27017", contract.DatabasePostgres: "5432"} {
		u := newUnit(t, func(c *Config) { c.DBReadyTimeout = 2 * time.Second })
		ctx := t.Context()
		require.NoError(t, u.rt.Reconcile(ctx, nil))
		s := withDB(u, "school", "a", kind)
		u.setNotReady(DBName("school"), 3)
		noModuleBefore(t, u, DBName("school"), MainName("school"))
		log := &memLog{}
		require.NoError(t, u.rt.up(ctx, s, log), kind)
		assert.Equal(t, 4, u.dialsTo(DBName("school")), "%s: refused three times, then accepted", kind)
		assert.True(t, u.d.byName(MainName("school")).running, kind)
		assert.Equal(t, DBName("school")+":"+port, u.dialed(DBName("school"))[0], "%s: its own port", kind)
		assert.Contains(t, log.String(), "start: waiting for school's database to accept connections\n")
		assert.NotContains(t, u.d.byName(selfName).nets, DBNetworkName("school"), "the deployer left its network")

		// Running already, it is asked once and the module goes on.
		u.onDial = nil
		require.NoError(t, u.rt.Start(ctx, s), kind)
		assert.Equal(t, 5, u.dialsTo(DBName("school")), kind)
	}
}

// A database that never accepts, or that stops first, is an error that says so, and the module never starts.
func TestStartDatabaseNotReady(t *testing.T) {
	u := newUnit(t, func(c *Config) { c.DBReadyTimeout = 150 * time.Millisecond })
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := withDB(u, "school", "a", contract.DatabaseMongo)
	u.setNotReady(DBName("school"), -1)
	err := u.rt.Start(ctx, s)
	require.Error(t, err)
	assert.Equal(t, "the database fh-mod-school.db did not accept connections within 150ms (docker logs fh-mod-school.db "+
		"says why)", err.Error())
	assert.Nil(t, u.d.byName(MainName("school")), "the module did not start")
	assert.Greater(t, u.dialsTo(DBName("school")), 2, "asked again and again")
	assert.NotContains(t, u.d.byName(selfName).nets, DBNetworkName("school"))

	// It stops while it initializes.
	v := newUnit(t)
	require.NoError(t, v.rt.Reconcile(ctx, nil))
	s = withDB(v, "school", "a", contract.DatabaseMongo)
	v.setNotReady(DBName("school"), -1)
	v.onDial = func(host string) {
		if host == DBName("school") {
			v.d.exit(DBName("school"), 1)
		}
	}
	err = v.rt.Start(ctx, s)
	require.Error(t, err)
	assert.Equal(t, "the database fh-mod-school.db exited with code 1 before it accepted connections", err.Error())
	assert.Nil(t, v.d.byName(MainName("school")))
}

// An update waits too: the next version starts once the database accepts connections (a database that runs already
// is asked once).
func TestSwapWaitsForTheDatabase(t *testing.T) {
	u := newUnit(t, func(c *Config) { c.DBReadyTimeout = 2 * time.Second })
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	cur := withDB(u, "school", "a", contract.DatabaseMongo)
	require.NoError(t, u.rt.Start(ctx, cur))
	u.d.exit(DBName("school"), 0) // stopped, as after a reboot: the swap starts it again
	next := withDB(u, "school", "b", contract.DatabaseMongo)
	u.setNotReady(DBName("school"), 2)
	u.onDial = func(host string) {
		if host == DBName("school") {
			if c := u.d.byName(MainName("school")); c != nil && c.cfg.Labels[LabelCommit] == next.Commit {
				t.Errorf("the next version runs before its database is ready")
			}
		}
	}
	restored, err := u.rt.Swap(ctx, &cur, next, &memLog{})
	require.NoError(t, err)
	assert.False(t, restored)
	assert.Equal(t, next.Commit, u.d.byName(MainName("school")).cfg.Labels[LabelCommit])
}

// The sandbox starts the module only once its throwaway database accepts connections; one that does not in time
// ends the sandbox with that error, and nothing of it stays.
func TestIsolateWaitsForItsDatabase(t *testing.T) {
	u := newUnit(t, func(c *Config) { c.DBReadyTimeout = 2 * time.Second })
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := withDB(u, "notes", "a", contract.DatabaseMongo)
	files := sandbox.Files{JWKS: []byte(`{"keys":[]}`), Secrets: map[string][]byte{"HUB_KEK": []byte("k")}}
	var run string
	u.onDial = func(host string) {
		if strings.HasPrefix(host, "fh-sbx-") && strings.HasSuffix(host, ".db") {
			run = strings.TrimSuffix(strings.TrimPrefix(host, "fh-sbx-"), ".db")
			if u.d.byName(sandboxName(run)) != nil {
				t.Errorf("the sandbox's module exists before its database is ready")
			}
		}
	}
	u.notReadyPrefix("fh-sbx-", 2)
	iso, err := u.h.Isolate(ctx, s, files)
	require.NoError(t, err)
	require.NotEmpty(t, run)
	assert.Equal(t, 3, u.dialsTo(sandboxDBName(run)))
	require.NoError(t, iso.WaitHealthy(ctx))
	require.NoError(t, iso.Close(ctx))

	v := newUnit(t, func(c *Config) { c.DBReadyTimeout = 100 * time.Millisecond })
	require.NoError(t, v.rt.Reconcile(ctx, nil))
	s = withDB(v, "notes", "a", contract.DatabaseMongo)
	v.notReadyPrefix("fh-sbx-", -1)
	_, err = v.h.Isolate(ctx, s, files)
	require.Error(t, err)
	assert.Regexp(t, `^the database fh-sbx-[a-z0-9]+\.db did not accept connections within 100ms`, err.Error())
	for _, c := range v.d.Calls() {
		assert.False(t, strings.HasPrefix(c, "create fh-sbx-") && !strings.HasSuffix(c, ".db"), "no module: %s", c)
	}
	v.d.mu.Lock()
	for _, c := range v.d.containers {
		assert.False(t, strings.HasPrefix(c.name, "fh-sbx-"), "left behind: %s", c.name)
	}
	for _, n := range v.d.networks {
		assert.False(t, strings.HasPrefix(n.name, "fh-sbx-"), "left behind: %s", n.name)
	}
	v.d.mu.Unlock()
}

// The supervisor brings a module back database first: while the database is down or does not accept connections, the
// module's other containers wait for a later round.
func TestSupervisorStartsTheDatabaseFirst(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := withDB(u, "notes", "a", contract.DatabaseMongo)
	require.NoError(t, u.rt.Start(ctx, s))
	t0 := time.Now()
	u.rt.now = func() time.Time { return t0 }
	running := func(name string) bool { return u.d.byName(name).running }

	u.d.exit(MainName("notes"), 1)
	u.d.exit(DBName("notes"), 137)
	u.setNotReady(DBName("notes"), 1) // it starts, but initializes for a moment
	u.rt.supervise(ctx)
	assert.True(t, running(DBName("notes")), "the database starts again")
	assert.False(t, running(MainName("notes")), "the module waits for it")

	u.rt.supervise(ctx)
	assert.True(t, running(MainName("notes")), "it accepts connections now: the module starts")

	// A module whose database runs and accepts is restarted at once, as before.
	u.d.exit(MainName("notes"), 1)
	u.rt.now = func() time.Time { return t0.Add(time.Hour) }
	u.rt.supervise(ctx)
	assert.True(t, running(MainName("notes")))
}
