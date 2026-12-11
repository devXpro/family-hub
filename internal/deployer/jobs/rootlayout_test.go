package jobs

// A module lives at its repo's root. A module deployed from a directory by an earlier version (notes
// ran from app) keeps running, restarting, being rebuilt and rolling back on the versions it recorded; only a
// new deploy goes to the root, and as it comes from the same repo, the binding lets it.

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/pkg/contract"
)

// writeDirState writes the state.json of an earlier deployer: school runs from app at c1 and ran at c3 before.
func writeDirState(t *testing.T, h *harness) {
	t.Helper()
	at := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	man := contract.Manifest{Contract: 1, ID: "school", Name: "School", Version: "1.0.0",
		HTTP: contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"}, Secrets: []string{"SCHOOL_SEND_MODE"},
		LegacyREST: true} //nolint:staticcheck // the deprecated field on purpose: old manifests still parse
	v := func(commit string) version {
		return version{Repo: schoolRepo, Path: "app", Commit: commit, Manifest: man, DeployedAt: at}
	}
	prev := v(c3)
	st := newState()
	st.Modules["school"] = &record{ID: "school", Desired: core.ModuleRunning, State: core.ModuleRunning, Since: at,
		Current: v(c1), Previous: &prev}
	require.NoError(t, st.save(h.config().StateFile))
}

// setDir puts the fetched module files under dir of the checkout ("" is the root).
func (f *fakeFetcher) setDir(dir string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dir = dir
}

// lastContext is the build context of the last build, relative to the job's checkout ("." is its root).
func (b *fakeBuilder) lastContext(t *testing.T) string {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	require.NotEmpty(t, b.contexts, "nothing was built")
	ctx := b.contexts[len(b.contexts)-1]
	for dir := ctx; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if filepath.Base(dir) == "src" {
			rel, err := filepath.Rel(dir, ctx)
			require.NoError(t, err)
			return rel
		}
	}
	t.Fatalf("build context %s is not in a checkout", ctx)
	return ""
}

// A module that runs from a directory restarts on a fresh server (its image rebuilt from the recorded commit and
// directory), stops and starts, and rolls back to its recorded previous version, rebuilt from that directory too.
func TestRecordedDirectoryKeepsWorking(t *testing.T) {
	h := newHarness(t)
	h.fetch.id, h.fetch.dir = "school", "app"
	writeDirState(t, h)
	r := h.open() // no image on this server: the boot rebuilds it

	j := h.wait()
	require.Equal(t, deployapi.JobStart, j.Kind)
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, c1, h.rt.Running("school"))
	assert.Equal(t, []string{c1}, h.fetch.fetched, "rebuilt from the recorded commit")
	assert.Equal(t, "app", h.builder.lastContext(t), "and from the recorded directory")
	info, err := r.Module("school")
	require.NoError(t, err)
	assert.Equal(t, "app", info.Path)
	assert.Equal(t, c1, info.Commit)
	assert.Equal(t, c3, info.PrevCommit)
	assert.True(t, info.Manifest.LegacyREST, //nolint:staticcheck // SA1019: the field the hub ignores, as recorded
		"a recorded manifest with legacy_rest stays as it was")

	require.Equal(t, deployapi.JobSucceeded, h.run(r.Stop("school")).State)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Start("school")).State)
	assert.Equal(t, c1, h.rt.Running("school"))
	assert.Len(t, h.fetch.fetched, 1, "the image exists now: nothing is fetched")

	// A new deploy cannot name the directory.
	_, err = r.Deploy("school", deployapi.DeployRequest{Repo: schoolRepo, Path: "app", Commit: c2})
	require.ErrorIs(t, err, check.ErrInvalid)
	assert.Contains(t, err.Error(), "leave path empty")
	assert.Len(t, h.fetch.fetched, 1)

	// A rollback swaps the recorded previous version back in, rebuilt from its directory; a second one goes forward.
	j = h.run(r.Rollback("school"))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, c3, h.rt.Running("school"))
	assert.Equal(t, []string{c1, c3}, h.fetch.fetched)
	assert.Equal(t, "app", h.builder.lastContext(t))
	info, err = r.Module("school")
	require.NoError(t, err)
	assert.Equal(t, c3, info.Commit)
	assert.Equal(t, "app", info.Path)

	require.Equal(t, deployapi.JobSucceeded, h.run(r.Rollback("school")).State)
	assert.Equal(t, c1, h.rt.Running("school"))
}

// The next deploy of a module that runs from a directory comes from the root of the same repo: the binding is the
// repo's. Rollbacks go between the root and the recorded directory, and the module's data stays where it is (the
// runtime keeps it by the id: nothing is removed, the secrets stay); a removal with the data kept binds the repo only,
// so the root deploys over the tombstone too; another repo stays refused.
func TestRecordedDirectoryMovesToTheRoot(t *testing.T) {
	h := newHarness(t)
	h.fetch.id, h.fetch.dir, h.fetch.secrets = "school", "app", []string{"SCHOOL_SEND_MODE"}
	h.builder.images = map[string]bool{build.Tag("school", c1): true}
	writeDirState(t, h)
	r := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.wait().State)
	assert.Empty(t, h.fetch.fetched, "the image exists: the boot only starts it")
	require.NoError(t, r.SetSecrets(t.Context(), "school", map[string]string{"SCHOOL_SEND_MODE": "off"}))
	dataIntact := func(when string) {
		t.Helper()
		assert.Equal(t, map[string]string{"SCHOOL_SEND_MODE": "off"}, h.rt.secrets["school"], "secrets %s", when)
		for _, c := range h.rt.Calls() {
			assert.NotContains(t, c, "remove school", "nothing of the module removed %s", when)
		}
	}

	// The repo moved its module to the root.
	h.fetch.setDir("")
	j := h.run(r.Deploy("school", deployapi.DeployRequest{Repo: schoolRepo, Commit: c2}))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, c2, h.rt.Running("school"))
	assert.Equal(t, ".", h.builder.lastContext(t), "built from the root")
	rec, err := r.record("school")
	require.NoError(t, err)
	assert.Equal(t, "", rec.Current.Path)
	require.NotNil(t, rec.Previous)
	assert.Equal(t, version{Repo: schoolRepo, Path: "app", Commit: c1, Manifest: rec.Previous.Manifest,
		DeployedAt: rec.Previous.DeployedAt}, *rec.Previous, "the directory version is the one to roll back to")
	dataIntact("after the update from the root")

	require.Equal(t, deployapi.JobSucceeded, h.run(r.Rollback("school")).State)
	assert.Equal(t, c1, h.rt.Running("school"))
	info, err := r.Module("school")
	require.NoError(t, err)
	assert.Equal(t, "app", info.Path)
	dataIntact("after the rollback")
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Rollback("school")).State)
	info, err = r.Module("school")
	require.NoError(t, err)
	assert.Equal(t, "", info.Path)
	assert.Equal(t, c2, info.Commit)
	dataIntact("forward again")

	_, err = r.Deploy("school", deployapi.DeployRequest{Repo: otherRepo, Commit: c3})
	require.ErrorIs(t, err, core.ErrConflict)

	// Back on the directory version, removed with its data kept: the tombstone keeps the directory on record and
	// binds the repo; the root of that repo deploys over it.
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Rollback("school")).State)
	require.Equal(t, deployapi.JobSucceeded, h.run(r.Remove("school", false)).State)
	st, err := loadState(h.config().StateFile)
	require.NoError(t, err)
	require.NotNil(t, st.Kept["school"])
	assert.Equal(t, "app", st.Kept["school"].Path)
	_, err = r.Deploy("school", deployapi.DeployRequest{Repo: otherRepo, Commit: c3})
	require.ErrorIs(t, err, core.ErrConflict)
	j = h.run(r.Deploy("school", deployapi.DeployRequest{Repo: schoolRepo, Commit: c3}))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.Equal(t, ".", h.builder.lastContext(t))
	info, err = r.Module("school")
	require.NoError(t, err)
	assert.Equal(t, c3, info.Commit)
	assert.Equal(t, "", info.Path)
}
