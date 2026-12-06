package jobs

// Module bindings, kept data, rebuilds, crash loops and the allowlist on start.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/allow"
)

const (
	schoolRepo = "github.com/example/school-module"
	otherRepo  = "github.com/example/any-other-repo"
)

// A deploy of school from another repo that the documented allowlist pattern matches is refused, before anything
// is fetched, and school keeps running.
func TestAnotherRepoCannotReplaceAModule(t *testing.T) {
	pattern := []string{"github.com/example/*@main"} // a name wildcard with refs still matches every repo of the owner
	for _, s := range []string{schoolRepo, otherRepo} {
		r, err := allow.ParseRepo(s)
		require.NoError(t, err)
		require.True(t, allow.Match(pattern, r), "%s matches the documented pattern", s)
	}

	h := newHarness(t)
	h.fetch.id, h.fetch.secrets = "school", []string{"ALERT_WEBHOOK"}
	r := h.open()
	j := h.run(r.Deploy("school", deployapi.DeployRequest{Repo: schoolRepo, Commit: c1}))
	require.Equal(t, deployapi.JobSucceeded, j.State, steps(j))
	require.NoError(t, r.SetSecrets(t.Context(), "school", map[string]string{"ALERT_WEBHOOK": "https://hooks.example/abc"}))
	fetched := len(h.fetch.fetched)

	tests := []struct {
		name string
		req  deployapi.DeployRequest
	}{
		{"another repo", deployapi.DeployRequest{Repo: otherRepo, Commit: c2}},
		{"another owner's spelling", deployapi.DeployRequest{Repo: "github.com/Example/school-module", Commit: c2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := r.Deploy("school", tt.req)
			require.ErrorIs(t, err, core.ErrConflict)
			assert.Contains(t, err.Error(),
				"school is bound to github.com/example/school-module; to move it to another repo, remove it with its data first")
		})
	}
	assert.Len(t, h.fetch.fetched, fetched, "a refused deploy fetches nothing")
	info, err := r.Module("school")
	require.NoError(t, err)
	assert.Equal(t, schoolRepo, info.Repo)
	assert.Equal(t, c1, h.rt.Running("school"))

	j = h.run(r.Deploy("school", deployapi.DeployRequest{Repo: "https://github.com/example/school-module.git", Commit: c2}))
	require.Equal(t, deployapi.JobSucceeded, j.State, "the same repo deploys as before: %v", steps(j))
	assert.Equal(t, c2, h.rt.Running("school"))
}

// The binding is checked again under the lock that changes the record, so a deploy that passed the first check
// cannot take an id that got bound elsewhere while it built.
func TestBindingIsCheckedAgainAtTheSwap(t *testing.T) {
	h := newHarness(t)
	h.rt.sandboxGate = make(chan struct{})
	r := h.open()
	j, err := r.Deploy("hello", deployapi.DeployRequest{Repo: otherRepo, Commit: c1})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(h.rt.Calls()) >= 2 }, 5*time.Second, time.Millisecond)

	r.mutate(func(st *state) { st.Kept["hello"] = &tombstone{Repo: "github.com/example/hello", Commit: c3} })
	close(h.rt.sandboxGate)
	got := h.run(j, nil)
	require.Equal(t, deployapi.JobFailed, got.State)
	assert.Equal(t, deployapi.JobFailed, got.Steps[5].State)
	assert.Contains(t, got.Steps[5].Detail, "hello is bound to github.com/example/hello;")
	assert.NotContains(t, h.rt.Calls(), "swap hello ->1111")
	_, err = r.Module("hello")
	require.ErrorIs(t, err, core.ErrNotFound)
}

// A rollback to a version of another repo (a state from before the bindings) is refused too.
func TestRollbackKeepsTheBinding(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c2, nil).State)
	r.mutate(func(st *state) { st.Modules["hello"].Previous.Repo = otherRepo })

	j := h.run(r.Rollback("hello"))
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Contains(t, j.Steps[1].Detail, "is bound to github.com/example/hello")
	assert.Equal(t, c2, h.rt.Running("hello"))
}

// A removal with the data kept leaves a tombstone that keeps the binding, survives a restart and
// becomes the record again at the next deploy; a wipe of the kept data is a job of its own and frees the id.
func TestKeptDataTombstone(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	deploy := func(repo, commit string) (deployapi.Job, error) {
		return r.Deploy("hello", deployapi.DeployRequest{Repo: repo, Commit: commit})
	}
	require.Equal(t, deployapi.JobSucceeded, h.run(deploy("github.com/example/hello", c1)).State)

	before := time.Now().UTC()
	j := h.run(r.Remove("hello", false))
	require.Equal(t, deployapi.JobSucceeded, j.State)
	assert.Equal(t, "removed; its data is kept", j.Steps[0].Detail)
	_, err := r.Module("hello")
	require.ErrorIs(t, err, core.ErrNotFound)
	assert.Empty(t, r.Modules())
	st, err := loadState(h.config().StateFile)
	require.NoError(t, err)
	kept := st.Kept["hello"]
	require.NotNil(t, kept)
	assert.Equal(t, tombstone{Repo: "github.com/example/hello", Commit: c1, RemovedAt: kept.RemovedAt}, *kept)
	assert.False(t, kept.RemovedAt.Before(before.Truncate(time.Second)), "removed_at is the removal's time")

	for _, f := range []func(string) (deployapi.Job, error){r.Start, r.Stop, r.Rollback} {
		_, err := f("hello")
		require.ErrorIs(t, err, core.ErrNotFound, "a kept module is not deployed")
	}
	_, err = r.Remove("hello", false)
	require.ErrorIs(t, err, core.ErrNotFound, "data=keep of a kept module stays 404")

	// A restart remembers the binding.
	require.NoError(t, r.Close(t.Context()))
	r = h.open()
	_, err = deploy(otherRepo, c2)
	require.ErrorIs(t, err, core.ErrConflict)
	assert.Contains(t, err.Error(), "hello is bound to github.com/example/hello;")

	// The same repo: the tombstone becomes the record.
	require.Equal(t, deployapi.JobSucceeded, h.run(deploy("github.com/example/hello", c2)).State)
	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c2, info.Commit)
	st, err = loadState(h.config().StateFile)
	require.NoError(t, err)
	assert.Empty(t, st.Kept)

	// Kept again, then wiped: a wipe-only job with only the id, and the id is free.
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Remove("hello", false)).State)
	j = h.run(r.Remove("hello", true))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, deployapi.JobRemove, j.Kind)
	assert.Equal(t, []string{"remove=succeeded"}, steps(j))
	assert.Equal(t, "its kept data is wiped", j.Steps[0].Detail)
	assert.Equal(t, Spec{ID: "hello"}, h.rt.lastRemoved(), "the runtime gets only the id")
	assert.Contains(t, h.rt.Calls(), "remove hello wipe=true")
	st, err = loadState(h.config().StateFile)
	require.NoError(t, err)
	assert.Empty(t, st.Kept)
	_, err = r.Remove("hello", true)
	require.ErrorIs(t, err, core.ErrNotFound, "nothing is kept any more")

	require.Equal(t, deployapi.JobSucceeded, h.run(deploy(otherRepo, c3)).State, "a wiped id may be bound anew")
}

// A removal with its data wiped leaves no tombstone and frees the id at once.
func TestRemoveWithWipeFreesTheID(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	j := h.run(r.Remove("hello", true))
	require.Equal(t, deployapi.JobSucceeded, j.State)
	assert.Equal(t, "removed with its data", j.Steps[0].Detail)
	assert.Equal(t, c1, h.rt.lastRemoved().Commit, "a deployed module is removed with its full spec")
	_, err := r.Remove("hello", true)
	require.ErrorIs(t, err, core.ErrNotFound)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Deploy("hello", deployapi.DeployRequest{Repo: otherRepo, Commit: c2})).State)
}

// Files that an older removal kept, without a tombstone (a state from before tombstones), can be wiped as well.
func TestWipeKeptFilesWithoutATombstone(t *testing.T) {
	for _, rel := range []string{"data/modules/old", "data/deployer/secrets/old", "data/deployer/dbauth/old"} {
		t.Run(rel, func(t *testing.T) {
			h := newHarness(t)
			require.NoError(t, os.MkdirAll(filepath.Join(h.dir, rel), 0o700))
			r := h.open()
			_, err := r.Remove("old", false)
			require.ErrorIs(t, err, core.ErrNotFound)
			_, err = r.Remove("none", true)
			require.ErrorIs(t, err, core.ErrNotFound)
			_, err = r.Remove("../old", true)
			require.Error(t, err)

			j := h.run(r.Remove("old", true))
			require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
			assert.Equal(t, Spec{ID: "old"}, h.rt.lastRemoved())
		})
	}
}

// A wipe of kept data takes the module's slot: it is refused while a deploy of the id runs, and a deploy is
// refused while it runs.
func TestWipeOfKeptDataTakesTheSlot(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Remove("hello", false)).State)

	h.rt.swapEntered, h.rt.swapGate = make(chan struct{}, 1), make(chan struct{})
	j, err := r.Deploy("hello", deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: c2})
	require.NoError(t, err)
	<-h.rt.swapEntered
	_, err = r.Remove("hello", true)
	require.ErrorIs(t, err, core.ErrConflict)
	close(h.rt.swapGate)
	require.Equal(t, deployapi.JobSucceeded, h.run(j, nil).State)

	// The deploy won: a wipe now removes the deployed module with its full spec.
	j = h.run(r.Remove("hello", true))
	require.Equal(t, deployapi.JobSucceeded, j.State)
	assert.Equal(t, "removed with its data", j.Steps[0].Detail)
}

// A rebuilt image that fails the sandbox never starts; the module stays down with a failed job.
func TestRebuiltImageFailsTheSandbox(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	require.NoError(t, r.Close(t.Context()))

	h.rt, h.builder = newFakeRuntime(), &fakeBuilder{}
	h.rt.sandboxErr = errors.New("conformance: 2 checks failed")
	r = h.open()
	j := h.wait()
	require.Equal(t, deployapi.JobStart, j.Kind)
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Equal(t, deployapi.JobFailed, j.Steps[0].State)
	assert.Contains(t, j.Steps[0].Detail, "the rebuilt image failed the sandbox: conformance: 2 checks failed")
	assert.Equal(t, deployapi.JobQueued, j.Steps[1].State)
	assert.Equal(t, []string{"reconcile [hello]", "sandbox hello 1111"}, h.rt.Calls(), "never started")
	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleFailed), info.State)

	// The image that failed never took the commit's tag, so the next start builds and checks again.
	assert.Empty(t, h.builder.tags())
	j = h.run(r.Start("hello"))
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Equal(t, []string{"reconcile [hello]", "sandbox hello 1111", "sandbox hello 1111"}, h.rt.Calls(),
		"never started")
	assert.Len(t, h.builder.built, 2)
}

// A repo removed from the allowlist can no longer start or roll back its modules, even when
// their images exist.
func TestStartAndRollbackRecheckTheAllowlist(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c2, nil).State)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Stop("hello")).State)
	fetched := len(h.fetch.fetched)
	h.allow.ok = false

	j := h.run(r.Start("hello"))
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Contains(t, j.Steps[0].Detail, "github.com/example/hello no longer matches the allowlist")
	assert.Empty(t, h.rt.Running("hello"))
	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleFailed), info.State)

	j = h.run(r.Rollback("hello"))
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Contains(t, j.Steps[0].Detail, "no longer matches the allowlist")
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c2, info.Commit, "the rollback never swapped")
	assert.Len(t, h.fetch.fetched, fetched, "the images exist: nothing is fetched")

	// At boot too.
	r.setDesired("hello", core.ModuleRunning)
	require.NoError(t, r.Close(t.Context()))
	h.rt = newFakeRuntime()
	h.open()
	j = h.wait()
	require.Equal(t, deployapi.JobStart, j.Kind)
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.NotContains(t, h.rt.Calls(), "start hello 2222")

	h.allow.ok = true
	require.Equal(t, deployapi.JobSucceeded, h.run(h.r.Start("hello")).State)
}

// An allowlist entry that drops a ref keeps the versions only that ref reached from starting or
// coming back by a rollback, even when their images exist; a version an allowed ref still reaches starts.
func TestStartAndRollbackRecheckTheRefGrant(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c2, nil).State)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Stop("hello")).State)
	fetched, builds := len(h.fetch.fetched), len(h.builder.built)
	h.fetch.ungranted = map[string]bool{c1: true}

	j := h.run(r.Rollback("hello"))
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Contains(t, j.Steps[0].Detail, "not reachable from an allowed ref")
	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c2, info.Commit, "the rollback never swapped")

	j = h.run(r.Start("hello"))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, c2, h.rt.Running("hello"), "c2 is still granted")
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Stop("hello")).State)

	h.fetch.ungranted = map[string]bool{c2: true}
	j = h.run(r.Start("hello"))
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Contains(t, j.Steps[0].Detail, "not reachable from an allowed ref")
	assert.Empty(t, h.rt.Running("hello"))
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleFailed), info.State)
	assert.Equal(t, []string{c1, c2, c2}, h.fetch.granted, "every check asks about the version it would run")
	assert.Len(t, h.fetch.fetched, fetched, "the images exist: nothing is fetched")
	assert.Len(t, h.builder.built, builds, "nothing is rebuilt")

	// At boot too.
	r.setDesired("hello", core.ModuleRunning)
	require.NoError(t, r.Close(t.Context()))
	h.rt = newFakeRuntime()
	h.open()
	j = h.wait()
	require.Equal(t, deployapi.JobStart, j.Kind)
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.NotContains(t, h.rt.Calls(), "start hello 2222")
}

// A repo that cannot be read does not keep a module down: the check is skipped with a warning in the job's log.
func TestStartWhenTheRefGrantCannotBeChecked(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Stop("hello")).State)
	h.fetch.grantErr = errors.New("git clone: exit status 128: could not resolve host")

	j := h.run(r.Start("hello"))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Contains(t, j.LogTail, "could not read github.com/example/hello to check that an allowed ref still reaches "+c1)
	assert.Equal(t, c1, h.rt.Running("hello"))
	assert.Equal(t, 1, h.logs.FilterMessage("check a module's commit against the allowed refs").Len())
}

// A running module that crash-loops shows as failed while the runtime says so.
func TestCrashingModuleShowsFailed(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)

	h.rt.setCrashing(map[string]bool{"hello": true})
	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleFailed), info.State)
	assert.Equal(t, string(core.ModuleFailed), r.Modules()[0].State)
	rec, err := r.record("hello")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleRunning, rec.State, "the record is not changed: the view follows the runtime")

	h.rt.setCrashing(map[string]bool{"hello": false})
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleRunning), info.State)

	require.Equal(t, deployapi.JobSucceeded, h.run(r.Stop("hello")).State)
	h.rt.setCrashing(map[string]bool{"hello": true})
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleStopped), info.State, "only a running module can crash-loop")
}

// While the runtime's firewall is down the modules are paused. No deploy, rollback or start launches, a
// step that would build or start a module fails, running modules show as failed, and stop and remove still work.
func TestFirewallDownStopsTheJobsThatStartModules(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c2, nil).State)
	down := errors.New("the firewall could not be applied again")
	h.rt.setFirewallDown(down)

	_, err := r.Deploy("hello", deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: c3})
	require.ErrorIs(t, err, core.ErrConflict)
	require.ErrorIs(t, err, down)
	_, err = r.Rollback("hello")
	require.ErrorIs(t, err, core.ErrConflict)
	_, err = r.Start("hello")
	require.ErrorIs(t, err, core.ErrConflict)
	require.ErrorIs(t, r.ensureReady(t.Context()), down, "a job that was already running stops at its next step")

	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleFailed), info.State, "a paused module does not answer")
	assert.Equal(t, string(core.ModuleFailed), r.Modules()[0].State)
	rec, err := r.record("hello")
	require.NoError(t, err)
	assert.Equal(t, core.ModuleRunning, rec.State, "the record is not changed: the view follows the runtime")
	assert.Equal(t, c2, rec.Current.Commit)
	assert.Equal(t, c2, h.rt.Running("hello"), "nothing was swapped")

	require.Equal(t, deployapi.JobSucceeded, h.run(r.Stop("hello")).State, "stop still works")
	h.rt.setFirewallDown(nil)
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleStopped), info.State)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Start("hello")).State, "once it is back, jobs run again")
}

// plainRuntime hides the fake's Crashing: a Runtime without CrashReporter.
type plainRuntime struct{ Runtime }

func TestRuntimeWithoutCrashReporter(t *testing.T) {
	h := newHarness(t)
	h.rt.setCrashing(map[string]bool{"hello": true})
	h.done = make(chan deployapi.Job, 64)
	r := New(h.config(), Deps{Planner: fakePlanner{}, Fetcher: h.fetch, Builder: h.builder, Allow: h.allow,
		Runtime: plainRuntime{h.rt}})
	r.onFinish = func(j deployapi.Job) { h.done <- j }
	require.NoError(t, r.Open(t.Context()))
	t.Cleanup(func() { _ = r.Close(context.Background()) })
	j := h.run(r.Deploy("hello", deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: c1}))
	require.Equal(t, deployapi.JobSucceeded, j.State)
	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, string(core.ModuleRunning), info.State)
}
