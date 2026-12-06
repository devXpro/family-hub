package runtime

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

// When the firewall cannot be applied again the modules fail closed. Their main and process containers and
// the build network's are paused, nothing starts, swaps or is restarted, and the first apply that works unpauses
// them.
func TestFirewallDownPausesTheModules(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := u.module("notes", "a", func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true, Database: contract.DatabaseMongo}
		m.Processes = map[string]contract.Process{"worker": {Command: []string{"/w"}}}
	})
	require.NoError(t, u.rt.Start(ctx, s))
	u.d.addContainer("fh-modules", nil, BuildNetwork) // the modules' BuildKit
	main, worker, db := MainName("notes"), ProcessName("notes", "worker"), DBName("notes")
	paused := func(name string) bool {
		u.d.mu.Lock()
		defer u.d.mu.Unlock()
		return u.d.containerLocked(name).paused
	}

	u.d.exitCode["fh-firewall-"] = 1
	u.rt.recheckFirewall(ctx)
	assert.True(t, paused(main))
	assert.True(t, paused(worker))
	assert.True(t, paused("fh-modules"), "the modules' BuildKit")
	assert.False(t, paused(db), "the database's network has no route out")
	assert.False(t, paused("fh-hub"))
	assert.False(t, paused(selfName))
	require.ErrorIs(t, u.rt.FirewallDown(), errFirewallDown)
	assert.Contains(t, u.logged(zapcore.ErrorLevel), "the firewall is down: the modules are paused until it is applied again")

	require.ErrorIs(t, u.rt.Start(ctx, s), errFirewallDown)
	next := u.module("notes", "b", nil)
	restored, err := u.rt.Swap(ctx, &s, next, &memLog{})
	require.ErrorIs(t, err, errFirewallDown)
	assert.False(t, restored)
	assert.True(t, paused(main), "the running version is left as it was")
	assert.Nil(t, u.d.byName(MainName("notes")+"-b"), "nothing of the next version")
	u.rt.wantMu.Lock()
	assert.Equal(t, s.Commit, u.rt.want["notes"].Commit, "the supervisor still keeps the running version")
	u.rt.wantMu.Unlock()

	u.d.exit(worker, 1)
	u.rt.supervise(ctx)
	assert.False(t, u.d.byName(worker).running, "the supervisor restarts nothing meanwhile")

	// Every failed recheck pauses again what runs.
	u.d.mu.Lock()
	u.d.containerLocked(main).paused = false
	u.d.mu.Unlock()
	u.rt.recheckFirewall(ctx)
	assert.True(t, paused(main))
	assert.Len(t, u.logs.FilterMessage("the firewall is down: the modules are paused until it is applied again").All(), 1,
		"said once")

	u.d.exitCode["fh-firewall-"] = 0
	u.rt.recheckFirewall(ctx)
	assert.False(t, paused(main))
	assert.False(t, paused("fh-modules"))
	require.NoError(t, u.rt.FirewallDown())
	assert.Contains(t, u.logged(zapcore.WarnLevel), "the firewall is in place again: the modules run again")
	u.rt.supervise(ctx)
	assert.True(t, u.d.byName(worker).running, "the supervisor restarts again")
	require.NoError(t, u.rt.Start(ctx, s))
}

// A module stopped while the firewall is down is killed at once: Docker would unpause it for the stop's grace. Its
// database is stopped as usual.
func TestStopWhileTheFirewallIsDownKills(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := u.module("notes", "a", func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true, Database: contract.DatabaseMongo}
	})
	require.NoError(t, u.rt.Start(ctx, s))
	u.d.exitCode["fh-firewall-"] = 1
	u.rt.recheckFirewall(ctx)

	require.NoError(t, u.rt.Stop(ctx, s))
	calls := u.d.Calls()
	assert.Contains(t, calls, "kill "+MainName("notes"))
	assert.NotContains(t, calls, "stop "+MainName("notes"))
	assert.Contains(t, calls, "stop "+DBName("notes"))
	c := u.d.byName(MainName("notes"))
	assert.False(t, c.running)
	assert.Equal(t, int64(137), c.code)
}

// On the containerd image store every build of the deployer's image makes a new image index around the same platform
// manifest. `docker compose up -d --build` of an unchanged deployer keeps its container, whose image id is then gone:
// the firewall helper runs from the image's name instead, so no re-apply fails and nothing is paused, and a deployer
// started again in that container still reconciles.
func TestFirewallHelperOutlivesARebuildOfTheDeployersImage(t *testing.T) {
	const name, oldID = "family-hub/deployer:local", "sha256:deployer-image"
	setup := func() *uenv {
		u := newUnit(t)
		u.d.addImage(name, "0")
		u.d.mu.Lock()
		c := u.d.containerLocked(selfName)
		c.cfg.Image, c.imageID = name, oldID // compose created it from the name, which named oldID then
		u.d.mu.Unlock()
		return u
	}
	rebuild := func(u *uenv) {
		u.d.mu.Lock()
		delete(u.d.images, oldID)
		u.d.mu.Unlock()
	}
	ctx := t.Context()

	u := setup()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	assert.Equal(t, oldID, u.h.ownImage(ctx), "the deployer's own image, by id, while it exists")
	s := u.module("notes", "a", nil)
	require.NoError(t, u.rt.Start(ctx, s))

	rebuild(u)
	u.rt.recheckFirewall(ctx)
	require.NoError(t, u.rt.FirewallDown(), "the firewall is applied again")
	assert.False(t, u.d.byName(MainName("notes")).paused)
	assert.Equal(t, name, u.h.ownImage(ctx), "by name once the id is gone")
	assert.Contains(t, u.logged(zapcore.WarnLevel), "the deployer's own image id is gone (its image was built again); "+
		"the firewall helper runs from the image's name until the deployer's container is created again")

	// The deployer's container started again after the rebuild.
	u2 := setup()
	rebuild(u2)
	require.NoError(t, u2.rt.Reconcile(ctx, nil))
}

// A deployer that starts after one that paused the modules unpauses them once its firewall is in place.
func TestReconcileUnpausesWhatWasPaused(t *testing.T) {
	u := newUnit(t)
	ctx := t.Context()
	require.NoError(t, u.rt.Reconcile(ctx, nil))
	s := u.module("notes", "a", nil)
	require.NoError(t, u.rt.Start(ctx, s))
	u.d.exitCode["fh-firewall-"] = 1
	u.rt.recheckFirewall(ctx)
	require.True(t, u.d.byName(MainName("notes")).paused)

	u.d.exitCode["fh-firewall-"] = 0
	again := New(u.h, nil)
	t.Cleanup(again.Close)
	require.NoError(t, again.Reconcile(ctx, []jobs.Spec{s}))
	assert.False(t, u.d.byName(MainName("notes")).paused)
	assert.True(t, slices.Contains(u.d.Calls(), "unpause "+MainName("notes")))
}
