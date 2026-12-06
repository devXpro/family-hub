package jobs

// A module is updated by its release tags. A deploy by tag checks the tag against its commit and the
// manifest's version and records it; the version that runs is never deployed again.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/check"
)

const helloRepo = "github.com/example/hello"

func (h *harness) deployTag(commit, tag string) deployapi.Job {
	h.t.Helper()
	return h.run(h.r.Deploy("hello", deployapi.DeployRequest{Repo: helloRepo, Commit: commit, Tag: tag}))
}

func (h *harness) setVersion(v string) {
	h.fetch.mu.Lock()
	defer h.fetch.mu.Unlock()
	h.fetch.version = v
}

func failedStep(j deployapi.Job) deployapi.Step {
	for _, s := range j.Steps {
		if s.State == deployapi.JobFailed {
			return s
		}
	}
	return deployapi.Step{}
}

func TestDeployByReleaseTag(t *testing.T) {
	h := newHarness(t)
	h.fetch.tags = map[string]string{"v1.0.0": c1, "v1.1.0": c2}
	r := h.open()

	j := h.deployTag(c1, "v1.0.0")
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, []string{"v1.0.0"}, h.fetch.fetched, "the tag is resolved again, not trusted")
	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c1, info.Commit)
	assert.Equal(t, "v1.0.0", info.Tag, "the tag is recorded")
	state, err := os.ReadFile(h.config().StateFile)
	require.NoError(t, err)
	assert.Contains(t, string(state), `"tag": "v1.0.0"`)

	// v1.1.0 whose manifest still says 1.0.0 is refused at the check, and nothing changes.
	j = h.deployTag(c2, "v1.1.0")
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Equal(t, StepCheck, failedStep(j).Name)
	assert.Contains(t, failedStep(j).Detail, "tag v1.1.0 does not match the manifest version 1.0.0")
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c1, info.Commit)

	h.setVersion("1.1.0")
	j = h.deployTag(c2, "v1.1.0")
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c2, info.Commit)
	assert.Equal(t, "v1.1.0", info.Tag)
	assert.Equal(t, c1, info.PrevCommit)

	// A rollback brings the previous version back with its tag, and forward again.
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Rollback("hello")).State)
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, []string{c1, "v1.0.0"}, []string{info.Commit, info.Tag})
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Rollback("hello")).State)
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, []string{c2, "v1.1.0"}, []string{info.Commit, info.Tag})

	// A deploy by commit records no tag.
	j = h.deploy(c3, nil)
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c3, info.Commit)
	assert.Empty(t, info.Tag)
	state, err = os.ReadFile(h.config().StateFile)
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(state), `"tag"`), "an empty tag is left out of the file: only the previous version has one")
}

// The tag moved between the plan and the deploy: the deploy stops at the fetch instead of installing another commit.
func TestDeployRefusesATagThatMoved(t *testing.T) {
	h := newHarness(t)
	h.fetch.tags = map[string]string{"v1.0.0": c3}
	r := h.open()
	j := h.deployTag(c1, "v1.0.0")
	require.Equal(t, deployapi.JobFailed, j.State)
	assert.Equal(t, StepFetch, failedStep(j).Name)
	assert.Contains(t, failedStep(j).Detail, "the tag v1.0.0 names commit "+c3+" now, not "+c1)
	_, err := r.Module("hello")
	require.ErrorIs(t, err, core.ErrNotFound, "nothing was installed")
	assert.Empty(t, h.builder.built)
}

func TestDeployRefusesATagThatIsNoRelease(t *testing.T) {
	for _, tag := range []string{"v1.1", "1.1.0", "v1.1.0-rc1", "main", "v01.1.0"} {
		h := newHarness(t)
		_, err := h.open().Deploy("hello", deployapi.DeployRequest{Repo: helloRepo, Commit: c1, Tag: tag})
		require.ErrorIs(t, err, check.ErrInvalid, tag)
		assert.Contains(t, err.Error(), "is not a release tag")
		assert.Empty(t, h.fetch.fetched)
	}
}

// The version that runs is never deployed again, by commit or by tag; start, stop and secrets still work.
func TestTheInstalledCommitIsNeverDeployedAgain(t *testing.T) {
	h := newHarness(t)
	h.fetch.secrets = []string{"API_KEY"}
	h.fetch.tags = map[string]string{"v1.0.0": c1}
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State)

	for _, tag := range []string{"", "v1.0.0"} {
		_, err := r.Deploy("hello", deployapi.DeployRequest{Repo: helloRepo, Commit: c1, Tag: tag})
		require.ErrorIs(t, err, core.ErrConflict, tag)
		assert.Contains(t, err.Error(), "already installed: hello runs commit 111111111111")
	}
	assert.Equal(t, []string{c1}, h.fetch.fetched, "refused before anything is fetched")

	require.Equal(t, deployapi.JobSucceeded, h.run(r.Stop("hello")).State)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Start("hello")).State)
	require.NoError(t, r.SetSecrets(t.Context(), "hello", map[string]string{"API_KEY": "new"}))
	_, err := r.Deploy("hello", deployapi.DeployRequest{Repo: helloRepo, Commit: c1})
	require.ErrorIs(t, err, core.ErrConflict, "a stopped and started module is still that version")

	require.Equal(t, deployapi.JobSucceeded, h.deploy(c2, nil).State, "another commit deploys")
	require.Equal(t, deployapi.JobSucceeded, h.deploy(c1, nil).State, "and so does the one before it")
}

// The swap checks again, under the lock that changes the record: a deploy whose version became the installed one
// while it ran stops there.
func TestTheSwapRefusesTheInstalledCommit(t *testing.T) {
	h := newHarness(t)
	h.rt.sandboxGate = make(chan struct{})
	r := h.open()
	j, err := r.Deploy("hello", deployapi.DeployRequest{Repo: helloRepo, Commit: c1})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return strings.Contains(strings.Join(h.rt.Calls(), "\n"), "sandbox hello 1111")
	}, 5*time.Second, 5*time.Millisecond)
	r.mutate(func(st *state) { // as if another deploy of c1 had finished meanwhile
		st.Modules["hello"] = &record{ID: "hello", Desired: core.ModuleRunning, State: core.ModuleRunning,
			Current: version{Repo: helloRepo, Commit: c1}}
	})
	close(h.rt.sandboxGate)
	got := h.run(j, nil)
	require.Equal(t, deployapi.JobFailed, got.State)
	assert.Equal(t, StepSwap, failedStep(got).Name)
	assert.Contains(t, failedStep(got).Detail, "already installed")
	assert.NotContains(t, h.rt.Calls(), "swap hello ->1111")
}

// A record whose previous version is the current one (two deploys of one commit in an earlier version) still rolls back.
func TestRollbackOfTheSameCommitStillWorks(t *testing.T) {
	h := newHarness(t)
	st := newState()
	v := version{Repo: helloRepo, Commit: c1, DeployedAt: time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)}
	prev := v
	st.Modules["hello"] = &record{ID: "hello", Desired: core.ModuleStopped, State: core.ModuleStopped, Current: v,
		Previous: &prev}
	require.NoError(t, st.save(h.config().StateFile))
	r := h.open()
	h.builder.images = map[string]bool{"fh-mod-hello:111111111111": true}
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Rollback("hello")).State)
}

// A module recorded from a directory by an earlier version moves to the root at the same commit: that is a new version.
func TestTheRootAtTheRecordedCommitIsANewVersion(t *testing.T) {
	h := newHarness(t)
	h.fetch.id = "school"
	h.fetch.secrets = []string{"SCHOOL_SEND_MODE"}
	writeDirState(t, h) // school runs from app at c1
	h.builder.images = map[string]bool{build.Tag("school", c1): true}
	r := h.open()
	start := h.wait() // the boot starts it
	require.Equal(t, deployapi.JobStart, start.Kind)
	require.Equal(t, deployapi.JobSucceeded, start.State, start.LogTail)
	j := h.run(r.Deploy("school", deployapi.DeployRequest{Repo: schoolRepo, Commit: c1}))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	info, err := r.Module("school")
	require.NoError(t, err)
	assert.Equal(t, []string{c1, ""}, []string{info.Commit, info.Path})
	_, err = r.Deploy("school", deployapi.DeployRequest{Repo: schoolRepo, Commit: c1})
	require.ErrorIs(t, err, core.ErrConflict, "now it is the installed version")
}

type fakeReleases struct{ got []string }

func (f *fakeReleases) Check(_ context.Context, m deployapi.ModuleInfo, refresh bool) deployapi.Release {
	f.got = append(f.got, m.ID+" "+m.Commit+" "+m.Tag)
	if refresh {
		f.got = append(f.got, "refresh")
	}
	return deployapi.Release{Module: m.ID, State: deployapi.ReleaseLatest}
}

func TestRelease(t *testing.T) {
	h := newHarness(t)
	h.fetch.tags = map[string]string{"v1.0.0": c1}
	r := h.open()
	_, err := r.Release(t.Context(), "hello", false)
	require.ErrorIs(t, err, core.ErrNotFound)
	require.Equal(t, deployapi.JobSucceeded, h.deployTag(c1, "v1.0.0").State)

	got, err := r.Release(t.Context(), "hello", false)
	require.NoError(t, err)
	assert.Equal(t, deployapi.ReleaseUnknown, got.State, "a runner without a checker cannot tell")
	assert.Equal(t, deployapi.ReleaseRef{Commit: c1, Tag: "v1.0.0", Version: "1.0.0"}, got.Installed)

	rel := &fakeReleases{}
	r.d.Releases = rel
	got, err = r.Release(t.Context(), "hello", true)
	require.NoError(t, err)
	assert.Equal(t, deployapi.ReleaseLatest, got.State)
	assert.Equal(t, []string{"hello " + c1 + " v1.0.0", "refresh"}, rel.got, "the checker gets the record")
}
