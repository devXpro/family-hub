package modules_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

func info(id, commit, state string) deployapi.ModuleInfo {
	return deployapi.ModuleInfo{ID: id, Repo: "github.com/example/" + id, Path: "", Commit: commit, State: state,
		Upstream: "http://fh-mod-" + id + ":8080", Since: time.Date(2026, 11, 20, 10, 0, 0, 123456789, time.UTC),
		Manifest: contract.Manifest{Contract: 1, ID: id, Name: "Mod " + id, Version: "2.0",
			HTTP: contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"}}}
}

func newService(t *testing.T, o modules.Options) (*modules.Service, *admintest.Store, *admintest.Deployer) {
	t.Helper()
	st, dep := admintest.NewStore(), admintest.NewDeployer()
	s := modules.New(st, dep, nil, nil, o)
	t.Cleanup(func() { require.NoError(t, s.OnStop(context.Background())) })
	return s, st, dep
}

func TestSync(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	c1, c2 := strings.Repeat("1", 40), strings.Repeat("2", 40)
	dep.SetInfo(info("school", c1, "running"))
	dep.SetInfo(info("odd", c1, "exploded"))
	dep.SetInfo(info("Bad_ID", c1, "running"))
	require.NoError(t, s.Sync(ctx))

	m, man, err := s.Get(ctx, "school")
	require.NoError(t, err)
	assert.Equal(t, "Mod school", m.Name)
	assert.Equal(t, "2.0", m.Version)
	assert.Equal(t, c1, m.Commit)
	assert.Equal(t, core.ModuleRunning, m.State)
	assert.Equal(t, "http://fh-mod-school:8080", m.Upstream)
	assert.Equal(t, "/mcp", man.HTTP.MCP)
	assert.Equal(t, time.Date(2026, 11, 20, 10, 0, 0, 123000000, time.UTC), m.DeployedAt)
	odd, _, err := s.Get(ctx, "odd")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleFailed, odd.State, "an unknown state counts as failed")
	_, _, err = s.Get(ctx, "Bad_ID")
	require.ErrorIs(t, err, core.ErrNotFound)

	// The hub's visibility survives; an unchanged module is not rewritten; DeployedAt moves with the commit only.
	m.Visibility = core.Visibility{Accounts: []core.AccountID{"acc_a"}}
	require.NoError(t, st.Modules().Put(ctx, m))
	stamp := m.UpdatedAt
	require.NoError(t, s.Sync(ctx))
	m, _, err = s.Get(ctx, "school")
	require.NoError(t, err)
	assert.Equal(t, []core.AccountID{"acc_a"}, m.Visibility.Accounts)
	assert.Equal(t, stamp, m.UpdatedAt, "nothing changed, nothing written")

	later := info("school", c1, "stopped")
	later.Since = time.Now().UTC()
	dep.SetInfo(later)
	require.NoError(t, s.Sync(ctx))
	m, _, err = s.Get(ctx, "school")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleStopped, m.State)
	assert.Equal(t, time.Date(2026, 11, 20, 10, 0, 0, 123000000, time.UTC), m.DeployedAt, "same commit, same deploy")
	newer := info("school", c2, "running")
	newer.Since = time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	dep.SetInfo(newer)
	require.NoError(t, s.Sync(ctx))
	m, _, err = s.Get(ctx, "school")
	require.NoError(t, err)
	assert.Equal(t, newer.Since, m.DeployedAt)
	assert.Equal(t, []core.AccountID{"acc_a"}, m.Visibility.Accounts)

	// A module the deployer forgot is dropped, its grants revoked, the event audited; the switches stay.
	g := core.Grant{ID: "grt_a", PersonID: "per_a", AccountID: "acc_a", ClientID: "cli_a", ResourceID: "school",
		CreatedAt: time.Now()}
	require.NoError(t, st.OAuth().PutGrant(ctx, g))
	require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a", ModuleID: "school",
		Enabled: true}))
	dep.DropInfo("school")
	require.NoError(t, s.Sync(ctx))
	_, _, err = s.Get(ctx, "school")
	require.ErrorIs(t, err, core.ErrNotFound)
	got, err := st.OAuth().GetGrant(ctx, "grt_a")
	require.NoError(t, err)
	assert.NotNil(t, got.RevokedAt)
	_, err = st.Modules().GetAccountModule(ctx, "acc_a", "school")
	require.NoError(t, err)
	var actions []string
	for _, e := range st.AuditEntries() {
		actions = append(actions, e.Action)
	}
	assert.Contains(t, actions, modules.ActionVanished)

	// A deployer that does not answer changes nothing.
	dep.SetErr("Modules", errors.New("down"))
	require.Error(t, s.Sync(ctx))
	_, _, err = s.Get(ctx, "odd")
	require.NoError(t, err)
}

func TestEnabled(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	dep.SetInfo(info("school", strings.Repeat("1", 40), "running"))
	require.NoError(t, s.Sync(ctx))
	set := func(vis core.Visibility) {
		m, err := st.Modules().Get(ctx, "school")
		require.NoError(t, err)
		m.Visibility = vis
		require.NoError(t, st.Modules().Put(ctx, m))
	}
	cases := []struct {
		name   string
		vis    core.Visibility
		module core.ModuleID
		on     *bool
		want   bool
	}{
		{"unknown module", core.Visibility{All: true}, "nope", ptr(true), false},
		{"visible, no switch", core.Visibility{All: true}, "school", nil, false},
		{"visible, off", core.Visibility{All: true}, "school", ptr(false), false},
		{"visible to all, on", core.Visibility{All: true}, "school", ptr(true), true},
		{"visible to the account, on", core.Visibility{Accounts: []core.AccountID{"acc_a"}}, "school", ptr(true), true},
		{"visible to others, on", core.Visibility{Accounts: []core.AccountID{"acc_b"}}, "school", ptr(true), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set(tc.vis)
			if tc.on != nil {
				require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a",
					ModuleID: tc.module, Enabled: *tc.on}))
			}
			got, err := s.Enabled(ctx, "acc_a", tc.module)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
	st.Fail("Modules.Get", errors.New("down"))
	_, err := s.Enabled(ctx, "acc_a", "school")
	require.Error(t, err)
}

func ptr[T any](v T) *T { return &v }

func TestSwitchesAndFlags(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	dep.SetInfo(info("school", strings.Repeat("1", 40), "running"))
	require.NoError(t, s.Sync(ctx))

	// Configured false on an untouched module writes nothing; true makes an off row.
	require.NoError(t, s.SetConfigured(ctx, "acc_a", "school", false))
	_, err := st.Modules().GetAccountModule(ctx, "acc_a", "school")
	require.ErrorIs(t, err, core.ErrNotFound)
	require.NoError(t, s.SetConfigured(ctx, "acc_a", "school", true))
	am, err := st.Modules().GetAccountModule(ctx, "acc_a", "school")
	require.NoError(t, err)
	assert.True(t, am.Configured)
	assert.False(t, am.Enabled)

	// Touch makes an off row once and keeps an existing one.
	require.NoError(t, s.Touch(ctx, "acc_b", "school"))
	_, err = st.Modules().GetAccountModule(ctx, "acc_b", "school")
	require.NoError(t, err)

	// Switching on a module the account may not see is not found; off works.
	require.ErrorIs(t, s.SetEnabled(ctx, "acc_a", "school", true, "per_a", "ip"), core.ErrNotFound)
	require.NoError(t, s.SetEnabled(ctx, "acc_a", "school", false, "per_a", "ip"))
	require.ErrorIs(t, s.SetEnabled(ctx, "acc_a", "nope", false, "per_a", "ip"), core.ErrNotFound)
	am, err = st.Modules().GetAccountModule(ctx, "acc_a", "school")
	require.NoError(t, err)
	assert.True(t, am.Configured, "switching keeps the setup flag")
}

func TestRemove(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	dep.SetInfo(info("school", strings.Repeat("1", 40), "running"))
	require.NoError(t, s.Sync(ctx))
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "A"}))
	require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a", ModuleID: "school",
		Enabled: true, Configured: true}))
	require.NoError(t, st.OAuth().PutGrant(ctx, core.Grant{ID: "grt_a", AccountID: "acc_a", ResourceID: "school"}))

	// A refused removal leaves the grants alone.
	dep.SetErr("Remove", errors.New("busy"))
	_, err := s.Remove(ctx, "school", true, "per_root", "ip")
	require.Error(t, err)
	g, err := st.OAuth().GetGrant(ctx, "grt_a")
	require.NoError(t, err)
	assert.Nil(t, g.RevokedAt)
	dep.SetErr("Remove", nil)

	j, err := s.Remove(ctx, "school", false, "per_root", "ip")
	require.NoError(t, err)
	assert.Equal(t, deployapi.JobRemove, j.Kind)
	g, err = st.OAuth().GetGrant(ctx, "grt_a")
	require.NoError(t, err)
	assert.NotNil(t, g.RevokedAt)
	am, err := st.Modules().GetAccountModule(ctx, "acc_a", "school")
	require.NoError(t, err)
	assert.True(t, am.Configured, "keep leaves the setup flags")

	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_b", Name: "B"}))
	require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_b", ModuleID: "notes",
		Enabled: true}))
	_, err = s.Remove(ctx, "school", true, "per_root", "ip")
	require.NoError(t, err)
	_, err = st.Modules().GetAccountModule(ctx, "acc_a", "school")
	require.NoError(t, err, "an accepted wipe is not a done one: the rows wait for the job")

	_, err = s.Remove(ctx, "NOT AN ID", false, "per_root", "ip")
	require.ErrorIs(t, err, core.ErrNotFound)
}

func newWatched(t *testing.T) (*modules.Service, *admintest.Store, *admintest.Deployer, chan deployapi.Job) {
	t.Helper()
	ended := make(chan deployapi.Job, 16)
	s, st, dep := newService(t, modules.Options{PollEvery: time.Millisecond, SyncEvery: time.Hour,
		OnJobEnd: func(j deployapi.Job) { ended <- j }})
	return s, st, dep, ended
}

func waitEnd(t *testing.T, ended <-chan deployapi.Job) deployapi.Job {
	t.Helper()
	select {
	case j := <-ended:
		return j
	case <-time.After(10 * time.Second):
		t.Fatal("the job's end was not seen")
		return deployapi.Job{}
	}
}

func actions(st *admintest.Store, action string) []core.AuditEntry {
	var out []core.AuditEntry
	for _, e := range st.AuditEntries() {
		if e.Action == action {
			out = append(out, e)
		}
	}
	return out
}

// The switch rows of a wiped module go when its job succeeded, never when it failed; each end is audited.
func TestRemoveWipeWaitsForTheJob(t *testing.T) {
	for _, tc := range []struct {
		state    string
		rowsGone bool
		action   string
	}{
		{deployapi.JobSucceeded, true, modules.ActionRemoveDone},
		{deployapi.JobFailed, false, modules.ActionRemoveFail},
	} {
		t.Run(tc.state, func(t *testing.T) {
			s, st, dep, ended := newWatched(t)
			ctx := t.Context()
			dep.SetInfo(info("school", strings.Repeat("1", 40), "running"))
			require.NoError(t, s.Sync(ctx))
			require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "A"}))
			require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a",
				ModuleID: "school", Enabled: true}))
			require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a",
				ModuleID: "notes", Enabled: true}))

			j, err := s.Remove(ctx, "school", true, "per_root", "ip")
			require.NoError(t, err)
			dep.Finish(j.ID, tc.state)
			assert.Equal(t, tc.state, waitEnd(t, ended).State)

			_, err = st.Modules().GetAccountModule(ctx, "acc_a", "school")
			if tc.rowsGone {
				require.ErrorIs(t, err, core.ErrNotFound)
			} else {
				require.NoError(t, err)
			}
			_, err = st.Modules().GetAccountModule(ctx, "acc_a", "notes")
			require.NoError(t, err, "another module's rows stay")
			got := actions(st, tc.action)
			require.Len(t, got, 1)
			assert.Equal(t, j.ID, got[0].Detail["job"])
			assert.Empty(t, got[0].AccountID)
		})
	}
}

// Durably: a wipe a previous run of the hub started is found in the system audit and finished on start;
// one that ended (done or failed), a keep, a later deploy, and a wipe older than the deployer keeps jobs are left.
func TestResumeWipesAfterARestart(t *testing.T) {
	st, dep := admintest.NewStore(), admintest.NewDeployer()
	ctx := t.Context()
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "A"}))
	ids := []core.ModuleID{"school", "notes", "gone", "kept", "again", "old"}
	for _, id := range ids {
		require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a", ModuleID: id}))
	}
	job := func(id core.ModuleID, state string) string {
		j, err := dep.Remove(ctx, id, true)
		require.NoError(t, err)
		if state != "" {
			dep.Finish(j.ID, state)
		}
		return j.ID
	}
	now := time.Now().UTC()
	add := func(at time.Time, action string, id core.ModuleID, detail map[string]string) {
		require.NoError(t, st.Audit().Append(ctx, core.AuditEntry{At: at, Action: action, Target: string(id),
			Detail: detail}))
	}
	wipe := func(j string) map[string]string { return map[string]string{"data": "wipe", "job": j} }
	jl, jk, jg, ja, jo := job("school", deployapi.JobSucceeded), job("notes", deployapi.JobFailed),
		job("gone", deployapi.JobSucceeded), job("again", deployapi.JobSucceeded), job("old", deployapi.JobSucceeded)
	add(now.Add(-31*24*time.Hour), modules.ActionRemove, "old", wipe(jo))
	add(now, modules.ActionRemove, "school", wipe(jl))
	add(now, modules.ActionStop, "school", nil) // not a decider: the wipe below it is still found
	add(now, modules.ActionRemove, "notes", wipe(jk))
	add(now, modules.ActionRemove, "gone", wipe(jg))
	add(now, modules.ActionRemoveDone, "gone", map[string]string{"job": jg})
	add(now, modules.ActionRemove, "kept", map[string]string{"data": "keep", "job": "job_x"})
	add(now, modules.ActionRemove, "again", wipe(ja))
	add(now, modules.ActionDeploy, "again", map[string]string{"job": "job_y"})

	ended := make(chan deployapi.Job, 16)
	s := modules.New(st, dep, nil, nil, modules.Options{PollEvery: time.Millisecond, SyncEvery: time.Hour,
		OnJobEnd: func(j deployapi.Job) { ended <- j }})
	t.Cleanup(func() { require.NoError(t, s.OnStop(context.Background())) })
	require.NoError(t, s.OnStart(ctx))
	seen := map[string]string{}
	for range 2 {
		j := waitEnd(t, ended)
		seen[j.ID] = j.State
	}
	assert.Equal(t, map[string]string{jl: deployapi.JobSucceeded, jk: deployapi.JobFailed}, seen)

	rows := map[core.ModuleID]bool{}
	list, err := st.Modules().ListAccountModules(ctx, "acc_a")
	require.NoError(t, err)
	for _, am := range list {
		rows[am.ModuleID] = true
	}
	assert.Equal(t, map[core.ModuleID]bool{"notes": true, "gone": true, "kept": true, "again": true, "old": true},
		rows, "only school's succeeded wipe dropped rows")
	require.Len(t, actions(st, modules.ActionRemoveDone), 2) // gone's old one and school's new one
	require.Len(t, actions(st, modules.ActionRemoveFail), 1)

	// The next start finds nothing pending: both wipes ended in the audit. Resuming runs between the first and the
	// second sync, and a watcher it started reports to OnJobEnd at the latest when the service stops.
	synced := make(chan error, 64)
	s2 := modules.New(st, dep, nil, nil, modules.Options{PollEvery: time.Millisecond, SyncEvery: time.Millisecond,
		OnJobEnd: func(j deployapi.Job) { ended <- j }, OnSync: func(err error) { synced <- err }})
	t.Cleanup(func() { require.NoError(t, s2.OnStop(context.Background())) })
	require.NoError(t, s2.OnStart(ctx))
	<-synced //nolint:errcheck // the first sync: only that it ran matters here
	<-synced //nolint:errcheck // the second: resuming ran before it
	require.NoError(t, s2.OnStop(ctx))
	select {
	case j := <-ended:
		t.Fatalf("a finished wipe was watched again: %s", j.ID)
	default:
	}
	require.Len(t, actions(st, modules.ActionRemoveFail), 1, "no second fail entry")
}

// A wipe the deployer answers 404 (it kept nothing) drops the switch rows at once; without rows the 404
// is the answer. Kept lists what the registry lacks but rows still name.
func TestRemoveWipeOfNothingKept(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "A"}))
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_b", Name: "B"}))
	dep.SetInfo(info("notes", strings.Repeat("1", 40), "running"))
	require.NoError(t, s.Sync(ctx))
	for _, am := range []core.AccountModule{{AccountID: "acc_a", ModuleID: "school"},
		{AccountID: "acc_b", ModuleID: "school", Configured: true}, {AccountID: "acc_a", ModuleID: "notes"}} {
		require.NoError(t, st.Modules().SetAccountModule(ctx, am))
	}
	kept, err := s.Kept(ctx)
	require.NoError(t, err)
	assert.Equal(t, []modules.KeptModule{{ID: "school", Accounts: 2}}, kept, "notes is deployed")

	dep.SetErr("Remove", fmt.Errorf("deployer: %w", core.ErrNotFound))
	j, err := s.Remove(ctx, "school", false, "per_root", "ip")
	require.ErrorIs(t, err, core.ErrNotFound, "keep never drops rows")
	assert.Empty(t, j.ID)
	kept, err = s.Kept(ctx)
	require.NoError(t, err)
	require.Len(t, kept, 1)

	j, err = s.Remove(ctx, "school", true, "per_root", "ip")
	require.NoError(t, err)
	assert.Empty(t, j.ID, "no job: nothing was kept")
	kept, err = s.Kept(ctx)
	require.NoError(t, err)
	assert.Empty(t, kept)
	got := actions(st, modules.ActionRemove)
	require.Len(t, got, 1)
	assert.Equal(t, map[string]string{"data": "wipe", "job": "", "kept": "none", "accounts": "2"},
		withoutName(got[0].Detail))

	_, err = s.Remove(ctx, "school", true, "per_root", "ip")
	require.ErrorIs(t, err, core.ErrNotFound, "nothing kept and no rows")
	_, err = st.Modules().GetAccountModule(ctx, "acc_a", "notes")
	require.NoError(t, err)

	// Any other refusal of a wipe drops nothing.
	require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a", ModuleID: "school"}))
	dep.SetErr("Remove", errors.New("busy"))
	_, err = s.Remove(ctx, "school", true, "per_root", "ip")
	require.Error(t, err)
	_, err = st.Modules().GetAccountModule(ctx, "acc_a", "school")
	require.NoError(t, err)
}

func withoutName(d map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range d {
		if k != actorname.Key {
			out[k] = v
		}
	}
	return out
}

// A new commit, repo or path of a module, or its return after it vanished, is told to every account with a
// switch row of it, in the account's own log, once; an unchanged sync and a first deploy tell nobody.
func TestSyncTellsTheFamiliesOfNewCode(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	for _, a := range []core.AccountID{"acc_a", "acc_b", "acc_c"} {
		require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: a, Name: string(a)}))
	}
	c1, c2 := strings.Repeat("1", 40), strings.Repeat("2", 40)
	dep.SetInfo(info("school", c1, "running"))
	require.NoError(t, s.Sync(ctx))
	assert.Empty(t, actions(st, modules.ActionDeploy), "a first deploy has no families yet")
	require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a", ModuleID: "school",
		Enabled: true}))
	require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_b", ModuleID: "school",
		Configured: true})) // switched off, but its data is there

	byAccount := func() map[core.AccountID][]map[string]string {
		out := map[core.AccountID][]map[string]string{}
		for _, e := range actions(st, modules.ActionDeploy) {
			assert.Equal(t, "school", e.Target)
			assert.Empty(t, e.Actor)
			assert.Empty(t, e.IP)
			out[e.AccountID] = append(out[e.AccountID], e.Detail)
		}
		return out
	}

	stopped := info("school", c1, "stopped")
	dep.SetInfo(stopped)
	require.NoError(t, s.Sync(ctx))
	assert.Empty(t, byAccount(), "a state change is not new code")

	dep.SetInfo(info("school", c2, "running"))
	require.NoError(t, s.Sync(ctx))
	require.NoError(t, s.Sync(ctx))
	got := byAccount()
	require.Len(t, got, 2)
	require.Len(t, got["acc_a"], 1)
	assert.Equal(t, map[string]string{"repo": "github.com/example/school", "path": "", "commit": c2, "version": "2.0",
		"prev_commit": c1}, got["acc_a"][0])
	require.Len(t, got["acc_b"], 1)

	moved := info("school", c2, "running")
	moved.Repo, moved.Path = "github.com/example/other", "sub"
	dep.SetInfo(moved)
	require.NoError(t, s.Sync(ctx))
	got = byAccount()
	require.Len(t, got["acc_a"], 2)
	assert.Equal(t, "github.com/example/school", got["acc_a"][1]["prev_repo"])
	assert.Equal(t, "", got["acc_a"][1]["prev_path"])
	assert.Equal(t, "sub", got["acc_a"][1]["path"])

	// Back after it vanished: a deploy over kept data, told without a previous commit.
	dep.DropInfo("school")
	require.NoError(t, s.Sync(ctx))
	dep.SetInfo(info("school", c1, "running"))
	require.NoError(t, s.Sync(ctx))
	got = byAccount()
	require.Len(t, got["acc_a"], 3)
	assert.NotContains(t, got["acc_a"][2], "prev_commit")
	assert.Empty(t, got["acc_c"])

	// A notice that cannot be written keeps the old record, so the next sync tells it again.
	st.Fail("Audit.Append", errors.New("down"))
	dep.SetInfo(info("school", c2, "running"))
	require.Error(t, s.Sync(ctx))
	st.Fail("Audit.Append", nil)
	m, err := st.Modules().Get(ctx, "school")
	require.NoError(t, err)
	assert.Equal(t, c1, m.Commit)
	require.NoError(t, s.Sync(ctx))
	assert.Len(t, byAccount()["acc_a"], 4)
}

// TestWatch: a started job is polled to its end, and the registry is synced after it, with no sleeps.
func TestWatch(t *testing.T) {
	synced := make(chan error, 64)
	s, _, dep := newService(t, modules.Options{PollEvery: time.Millisecond, SyncEvery: time.Hour,
		OnSync: func(err error) { synced <- err }})
	ctx := t.Context()
	require.NoError(t, s.OnStart(ctx))
	require.NoError(t, <-synced) // the first sync on start

	j, err := s.Deploy(ctx, "school", deployapi.DeployRequest{Repo: "github.com/example/school",
		Commit: strings.Repeat("1", 40)}, "per_root", "ip")
	require.NoError(t, err)
	assert.Equal(t, deployapi.JobQueued, j.State)
	dep.SetInfo(info("school", strings.Repeat("1", 40), "running"))
	dep.Finish(j.ID, deployapi.JobSucceeded)

	deadline := time.After(10 * time.Second)
	for {
		select {
		case <-synced: //nolint:errcheck // a sync ran: look again
		case <-deadline:
			t.Fatal("the registry did not catch up with the finished job")
		}
		if _, _, err := s.Get(ctx, "school"); err == nil {
			break
		}
	}

	// A finished job seen through Job queues a sync too.
	dep.DropInfo("school")
	got, err := s.Job(ctx, j.ID)
	require.NoError(t, err)
	assert.Equal(t, deployapi.JobSucceeded, got.State)
	for {
		select {
		case <-synced: //nolint:errcheck // a sync ran: look again
		case <-deadline:
			t.Fatal("no sync after a finished job was read")
		}
		if _, _, err := s.Get(ctx, "school"); errors.Is(err, core.ErrNotFound) {
			break
		}
	}
	require.NoError(t, s.OnStop(ctx))
	s.Kick() // after stop: nothing runs, nothing panics
}

// TestStartConverges: after a restart the deployer reports its modules stopped until its start jobs ran them again.
// The registry catches up with them within a few job polls, not at the next periodic sync (a minute here).
func TestStartConverges(t *testing.T) {
	synced := make(chan error, 64)
	s, _, dep := newService(t, modules.Options{PollEvery: time.Millisecond, OnSync: func(err error) { synced <- err }})
	ctx := t.Context()
	c1 := strings.Repeat("1", 40)
	dep.SetInfo(info("school", c1, "stopped"))
	dep.SetInfo(info("notes", c1, "stopped"))
	require.NoError(t, s.OnStart(ctx))
	require.NoError(t, <-synced) // the first sync on start sees them still stopped
	m, _, err := s.Get(ctx, "school")
	require.NoError(t, err)
	require.Equal(t, core.ModuleStopped, m.State)

	dep.SetInfo(info("school", c1, "running")) // the deployer's start jobs end
	dep.SetInfo(info("notes", c1, "running"))
	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-synced: //nolint:errcheck // a sync ran: look again
		case <-deadline:
			t.Fatal("the registry did not catch up with the modules the deployer started")
		}
		a, _, err := s.Get(ctx, "school")
		require.NoError(t, err)
		b, _, err := s.Get(ctx, "notes")
		require.NoError(t, err)
		if a.State == core.ModuleRunning && b.State == core.ModuleRunning {
			break
		}
	}
	quiet(t, synced, 2) // all run: the fast syncs end
}

// TestStartSettlesWithAModuleDown: a module that stays down shows as reported, and the fast syncs after start end
// at SettleFor (a fake clock) all the same.
func TestStartSettlesWithAModuleDown(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC).UnixNano())
	synced := make(chan error, 64)
	st, dep := admintest.NewStore(), admintest.NewDeployer()
	s := modules.New(st, dep, nil, func() time.Time { return time.Unix(0, clock.Load()) },
		modules.Options{PollEvery: time.Millisecond, OnSync: func(err error) { synced <- err }})
	t.Cleanup(func() { require.NoError(t, s.OnStop(context.Background())) })
	ctx := t.Context()
	c1 := strings.Repeat("1", 40)
	dep.SetInfo(info("school", c1, "running"))
	dep.SetInfo(info("notes", c1, "failed"))
	require.NoError(t, s.OnStart(ctx))
	for range 3 { // fast syncs while one module is down
		require.NoError(t, <-synced)
	}
	m, _, err := s.Get(ctx, "notes")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleFailed, m.State, "a module that is down shows down")

	clock.Add(int64(3 * time.Minute)) // the default SettleFor
	quiet(t, synced, 3)
	m, _, err = s.Get(ctx, "notes")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleFailed, m.State)
}

// quiet waits until no sync came for 100 ms, allowing at most n more (the ones already on their way).
func quiet(t *testing.T, synced <-chan error, n int) {
	t.Helper()
	for i := 0; ; i++ {
		select {
		case <-synced: //nolint:errcheck // counting syncs: their errors are not this helper's point
			require.Less(t, i, n, "the syncs after start did not slow down")
		case <-time.After(100 * time.Millisecond):
			return
		}
	}
}

func TestFlowsAudit(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	dep.SetErr("Deploy", errors.New("down"))
	_, err := s.Deploy(ctx, "school", deployapi.DeployRequest{Repo: "r", Commit: strings.Repeat("1", 40)}, "p", "ip")
	require.Error(t, err)
	assert.Empty(t, st.AuditEntries(), "a job the deployer refused is not audited as started")

	dep.SetErr("Deploy", nil)
	_, err = s.Deploy(ctx, "school", deployapi.DeployRequest{Repo: "r", Commit: strings.Repeat("1", 40),
		Secrets: map[string]string{"B": "v1", "A": "v2"}}, "per_root", "203.0.113.9")
	require.NoError(t, err)
	entries := st.AuditEntries()
	require.Len(t, entries, 1)
	e := entries[0]
	assert.Equal(t, modules.ActionDeploy, e.Action)
	assert.Empty(t, e.AccountID)
	assert.Equal(t, core.PersonID("per_root"), e.Actor)
	assert.Equal(t, "A,B", e.Detail["secrets"])
	assert.Equal(t, "203.0.113.9", e.IP)
	assert.NotEmpty(t, e.Detail["job"])

	require.NoError(t, s.SetSecrets(ctx, "school", map[string]string{"TOKEN": "v3"}, "per_root", "ip"))
	assert.Equal(t, "v3", dep.Secrets("school")["TOKEN"])
	for _, e := range st.AuditEntries() {
		for _, v := range e.Detail {
			assert.NotContains(t, []string{"v1", "v2", "v3"}, v)
		}
	}
	patterns, err := s.Allowlist(ctx)
	require.NoError(t, err)
	assert.Empty(t, patterns)
}

// Flow entries carry the actor's name as it was when they were written: a deploy, a secrets change, a switch and a
// visibility change. An actor the store does not know leaves the entry unnamed.
func TestFlowsStampTheActorName(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_1", Name: "A", CreatedAt: time.Now()}))
	require.NoError(t, st.People().Create(ctx, core.Person{ID: "per_root", AccountID: "acc_1", Name: "Root",
		Role: core.RoleOwner, Superadmin: true, CreatedAt: time.Now()}))
	dep.SetInfo(info("school", strings.Repeat("1", 40), "running"))
	require.NoError(t, s.Sync(ctx))

	_, err := s.Deploy(ctx, "school", deployapi.DeployRequest{Repo: "r", Commit: strings.Repeat("1", 40)},
		"per_root", "ip")
	require.NoError(t, err)
	require.NoError(t, s.SetSecrets(ctx, "school", map[string]string{"TOKEN": "v"}, "per_root", "ip"))
	_, err = s.SetVisibility(ctx, "school", core.Visibility{All: true}, "per_root", "ip")
	require.NoError(t, err)
	require.NoError(t, s.SetEnabled(ctx, "acc_1", "school", true, "per_root", "ip"))
	require.NoError(t, s.SetEnabled(ctx, "acc_1", "school", false, "per_ghost", "ip"))

	entries := st.AuditEntries()
	require.Len(t, entries, 5)
	for _, e := range entries[:4] {
		assert.Equal(t, "Root", e.Detail[actorname.Key], e.Action)
	}
	assert.NotContains(t, entries[4].Detail, actorname.Key, "an unknown actor stays unnamed")
}

// A module update never revokes anyone's grants, and a version that gains write tools (a new one, or a read tool
// turned into one) says so in one informational admin entry that names them, sorted; read-only additions, the same
// tools and dropped tools write nothing.
func TestSyncUpdateKeepsGrants(t *testing.T) {
	cases := []struct {
		name  string
		old   []contract.Tool
		new   []contract.Tool
		added string // the detail of the one module.tools.added entry; empty for none
	}{
		{"a new write tool", []contract.Tool{{Name: "read", Access: "read"}},
			[]contract.Tool{{Name: "read", Access: "read"}, {Name: "send", Access: "write"}}, "send"},
		{"a read tool turned write", []contract.Tool{{Name: "mark", Access: "read"}},
			[]contract.Tool{{Name: "mark", Access: "write"}}, "mark"},
		{"an unknown access counts as write", nil, []contract.Tool{{Name: "x", Access: "admin"}}, "x"},
		{"two at once", nil, []contract.Tool{{Name: "b", Access: "write"}, {Name: "a", Access: "write"}}, "a,b"},
		{"a new read tool", []contract.Tool{{Name: "send", Access: "write"}},
			[]contract.Tool{{Name: "send", Access: "write"}, {Name: "list", Access: "read"}}, ""},
		{"the same write tools", []contract.Tool{{Name: "send", Access: "write"}},
			[]contract.Tool{{Name: "send", Access: "write"}}, ""},
		{"a write tool dropped", []contract.Tool{{Name: "send", Access: "write"}, {Name: "read", Access: "read"}},
			[]contract.Tool{{Name: "read", Access: "read"}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, st, dep := newService(t, modules.Options{})
			ctx := t.Context()
			v1 := info("school", strings.Repeat("1", 40), "running")
			v1.Manifest.Tools = tc.old
			dep.SetInfo(v1)
			require.NoError(t, s.Sync(ctx))
			require.NoError(t, st.OAuth().PutGrant(ctx, core.Grant{ID: "grt_a", AccountID: "acc_a", ResourceID: "school"}))
			require.NoError(t, st.OAuth().PutGrant(ctx, core.Grant{ID: "grt_k", AccountID: "acc_a", ResourceID: "notes"}))

			v2 := info("school", strings.Repeat("2", 40), "running")
			v2.Manifest.Version, v2.Manifest.Tools = "2.1", tc.new
			dep.SetInfo(v2)
			require.NoError(t, s.Sync(ctx))
			m, err := st.Modules().Get(ctx, "school")
			require.NoError(t, err)
			assert.Equal(t, "2.1", m.Version, "the new version is stored")
			_, man, err := s.Get(ctx, "school")
			require.NoError(t, err)
			assert.Equal(t, tc.new, man.Tools, "the new tools are served")

			for _, id := range []core.GrantID{"grt_a", "grt_k"} {
				g, err := st.OAuth().GetGrant(ctx, id)
				require.NoError(t, err)
				assert.Nil(t, g.RevokedAt, "%s stays", id)
			}
			var got []core.AuditEntry
			for _, en := range st.AuditEntries() {
				assert.NotEqual(t, "module.consent.reset", en.Action)
				if en.Action == modules.ActionToolsAdded {
					got = append(got, en)
				}
			}
			if tc.added == "" {
				assert.Empty(t, got)
				return
			}
			require.Len(t, got, 1)
			assert.Equal(t, core.ModuleID("school"), core.ModuleID(got[0].Target))
			assert.Equal(t, map[string]string{"tools": tc.added}, got[0].Detail)
			assert.Empty(t, got[0].AccountID, "a system entry")

			// The same version again changes nothing and says nothing more.
			require.NoError(t, s.Sync(ctx))
			n := 0
			for _, en := range st.AuditEntries() {
				if en.Action == modules.ActionToolsAdded {
					n++
				}
			}
			assert.Equal(t, 1, n)
		})
	}
}

// An audit entry that cannot be written does not fail the sync: the new version is stored all the same.
func TestSyncToolsAddedAuditFailureKeepsTheSync(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	v1 := info("school", strings.Repeat("1", 40), "running")
	v1.Manifest.Tools = []contract.Tool{{Name: "list", Access: "read"}}
	dep.SetInfo(v1)
	require.NoError(t, s.Sync(ctx))

	st.Fail("Audit.Append", errors.New("down"))
	v2 := info("school", strings.Repeat("2", 40), "running")
	v2.Manifest.Tools = []contract.Tool{{Name: "list", Access: "read"}, {Name: "send", Access: "write"}}
	dep.SetInfo(v2)
	require.NoError(t, s.Sync(ctx))
	st.Fail("Audit.Append", nil)
	m, err := st.Modules().Get(ctx, "school")
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("2", 40), m.Commit)
	for _, en := range st.AuditEntries() {
		assert.NotEqual(t, modules.ActionToolsAdded, en.Action)
	}
}

// An icon is no consent matter: a version whose only change is its icon.png (added, replaced, dropped) is stored
// with the new icon, and every grant stays.
func TestSyncIconChangeKeepsGrants(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	tools := []contract.Tool{{Name: "list", Access: "read"}, {Name: "send", Access: "write"}}
	v := info("school", strings.Repeat("1", 40), "running")
	v.Manifest.Tools = tools
	dep.SetInfo(v)
	require.NoError(t, s.Sync(ctx))
	require.NoError(t, st.OAuth().PutGrant(ctx, core.Grant{ID: "grt_a", AccountID: "acc_a", ResourceID: "school"}))

	for i, icon := range [][]byte{[]byte("first icon"), []byte("second icon"), nil} {
		v := info("school", strings.Repeat(strconv.Itoa(i+2), 40), "running")
		v.Manifest.Tools, v.Manifest.Icon = tools, icon
		dep.SetInfo(v)
		require.NoError(t, s.Sync(ctx))
		_, man, err := s.Get(ctx, "school")
		require.NoError(t, err)
		assert.Equal(t, icon, man.Icon, "the new icon is stored")
		g, err := st.OAuth().GetGrant(ctx, "grt_a")
		require.NoError(t, err)
		assert.Nil(t, g.RevokedAt, "an icon change keeps the grants")
	}
	for _, en := range st.AuditEntries() {
		assert.NotEqual(t, "module.consent.reset", en.Action)
	}
}

// A first deploy with write tools audits no module.tools.added (nothing to compare with) and nothing of the old
// module.consent.reset kind.
func TestSyncFirstDeployAuditsNoToolsAdded(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	v := info("school", strings.Repeat("1", 40), "running")
	v.Manifest.Tools = []contract.Tool{{Name: "send", Access: "write"}}
	dep.SetInfo(v)
	require.NoError(t, s.Sync(t.Context()))
	for _, en := range st.AuditEntries() {
		assert.NotEqual(t, "module.consent.reset", en.Action)
		assert.NotEqual(t, modules.ActionToolsAdded, en.Action, "an icon is no tool change")
		assert.NotEqual(t, modules.ActionToolsAdded, en.Action)
	}
}

// A plan or a deploy reads the repo's root; one that names a directory is refused before the deployer. A
// module the deployer reports with a recorded directory (deployed by an earlier version) stays in the registry as it is, and its
// rollback, start and stop go through; its next deploy, from the root of the same repo, is told to the families as
// new code with the directory it left.
func TestNewDeploysAreFromTheRoot(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	c1, c2 := strings.Repeat("1", 40), strings.Repeat("2", 40)

	_, err := s.Plan(ctx, deployapi.PlanRequest{Repo: "github.com/example/school", Ref: "main", Path: "app"})
	require.ErrorIs(t, err, modules.ErrInvalid)
	assert.Contains(t, err.Error(), "path must be empty")
	_, err = s.Deploy(ctx, "school", deployapi.DeployRequest{Repo: "github.com/example/school", Commit: c2,
		Path: "app"}, "per_root", "ip")
	require.ErrorIs(t, err, modules.ErrInvalid)
	assert.Empty(t, dep.Calls(), "nothing reached the deployer")

	old := info("school", c1, "running")
	old.Path, old.PrevCommit = "app", strings.Repeat("3", 40)
	dep.SetInfo(old)
	require.NoError(t, s.Sync(ctx))
	m, _, err := s.Get(ctx, "school")
	require.NoError(t, err)
	assert.Equal(t, "app", m.Path)
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "acc_a"}))
	require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a", ModuleID: "school",
		Enabled: true}))
	for name, f := range map[string]func(context.Context, core.ModuleID, core.PersonID, string) (deployapi.Job, error){
		"rollback": s.Rollback, "start": s.StartModule, "stop": s.StopModule,
	} {
		_, err := f(ctx, "school", "per_root", "ip")
		require.NoError(t, err, name)
	}

	_, err = s.Plan(ctx, deployapi.PlanRequest{Repo: "github.com/example/school", Ref: "main"})
	require.NoError(t, err)
	_, err = s.Deploy(ctx, "school", deployapi.DeployRequest{Repo: "github.com/example/school", Commit: c2},
		"per_root", "ip")
	require.NoError(t, err)
	assert.Contains(t, dep.Calls(), "Plan github.com/example/school@main:")
	dep.SetInfo(info("school", c2, "running"))
	require.NoError(t, s.Sync(ctx))
	var notices []map[string]string
	for _, e := range actions(st, modules.ActionDeploy) {
		if e.AccountID == "acc_a" {
			notices = append(notices, e.Detail)
		}
	}
	require.Len(t, notices, 1)
	assert.Equal(t, "", notices[0]["path"])
	assert.Equal(t, "app", notices[0]["prev_path"])
	assert.Equal(t, c1, notices[0]["prev_commit"])
}

// A manifest with legacy_rest (an obsolete field) syncs as any other, and the hub says once per
// module that it ignores the field; one without it says nothing.
func TestLegacyRESTIsIgnoredWithAWarning(t *testing.T) {
	zc, logs := observer.New(zapcore.WarnLevel)
	st, dep := admintest.NewStore(), admintest.NewDeployer()
	s := modules.New(st, dep, zap.New(zc), nil, modules.Options{})
	t.Cleanup(func() { require.NoError(t, s.OnStop(context.Background())) })
	ctx := t.Context()
	c1, c2 := strings.Repeat("1", 40), strings.Repeat("2", 40)

	old := info("school", c1, "running")
	old.Path = "app"
	old.Manifest.LegacyREST = true //nolint:staticcheck // SA1019: a manifest with the obsolete field
	dep.SetInfo(old)
	dep.SetInfo(info("photos", c1, "running"))
	require.NoError(t, s.Sync(ctx))
	require.NoError(t, s.Sync(ctx))
	old.Commit = c2
	dep.SetInfo(old)
	require.NoError(t, s.Sync(ctx))

	_, man, err := s.Get(ctx, "school")
	require.NoError(t, err)
	assert.True(t, man.LegacyREST, "the manifest is kept as the deployer recorded it") //nolint:staticcheck // SA1019
	warned := logs.FilterMessageSnippet("legacy_rest").All()
	require.Len(t, warned, 1, "once per module")
	assert.Equal(t, "school", warned[0].ContextMap()["module"])
}

// The registry keeps the release tag the deployer recorded; a deploy and the families' notices name it, and
// the release check passes through.
func TestReleaseTags(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	c1, c2 := strings.Repeat("1", 40), strings.Repeat("2", 40)
	dep.SetInfo(info("tasks", c1, "running"))
	require.NoError(t, s.Sync(ctx))
	m, _, err := s.Get(ctx, "tasks")
	require.NoError(t, err)
	assert.Empty(t, m.Tag)
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "acc_a"}))
	require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a", ModuleID: "tasks",
		Enabled: true}))

	_, err = s.Deploy(ctx, "tasks", deployapi.DeployRequest{Repo: "github.com/example/tasks", Commit: c2,
		Tag: "v1.1.0"}, "per_root", "ip")
	require.NoError(t, err)
	assert.Contains(t, dep.Calls(), "Deploy tasks github.com/example/tasks@"+c2+" v1.1.0")
	var deployed map[string]string
	for _, e := range actions(st, modules.ActionDeploy) {
		if e.AccountID == "" {
			deployed = e.Detail
		}
	}
	assert.Equal(t, "v1.1.0", deployed["tag"])

	next := info("tasks", c2, "running")
	next.Tag = "v1.1.0"
	dep.SetInfo(next)
	require.NoError(t, s.Sync(ctx))
	m, _, err = s.Get(ctx, "tasks")
	require.NoError(t, err)
	assert.Equal(t, "v1.1.0", m.Tag)
	var told map[string]string
	for _, e := range actions(st, modules.ActionDeploy) {
		if e.AccountID == "acc_a" {
			told = e.Detail
		}
	}
	assert.Equal(t, "v1.1.0", told["tag"])
	assert.Equal(t, c1, told["prev_commit"])

	// A tag alone changing is a change of the record too (a rollback swaps commit and tag together).
	next.Tag = ""
	dep.SetInfo(next)
	require.NoError(t, s.Sync(ctx))
	m, _, err = s.Get(ctx, "tasks")
	require.NoError(t, err)
	assert.Empty(t, m.Tag)

	want := deployapi.Release{Module: "tasks", State: deployapi.ReleaseLatest,
		Installed: deployapi.ReleaseRef{Commit: c2, Tag: "v1.1.0", Version: "1.1.0"}}
	dep.SetRelease(want)
	got, err := s.Release(ctx, "tasks", true)
	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.Contains(t, dep.Calls(), "Release tasks refresh=true")
	_, err = s.Release(ctx, "Bad_ID", false)
	require.ErrorIs(t, err, core.ErrNotFound)
	dep.SetErr("Release", errors.New("deployer down"))
	_, err = s.Release(ctx, "tasks", false)
	require.Error(t, err)

	_, err = s.Deploy(ctx, "tasks", deployapi.DeployRequest{Repo: "github.com/example/tasks", Commit: c1,
		Tag: "v1.0.0\x00"}, "per_root", "ip")
	require.ErrorIs(t, err, modules.ErrInvalid, "a tag with control characters")
}
