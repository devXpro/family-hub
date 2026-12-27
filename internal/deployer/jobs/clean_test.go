package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/build"
)

// fakeCleaner blocks until released, so the tests can hold a clean job running.
type fakeCleaner struct {
	started chan string
	release chan error
}

func newFakeCleaner() *fakeCleaner {
	return &fakeCleaner{started: make(chan string, 4), release: make(chan error, 4)}
}

func (c *fakeCleaner) CleanDisk(ctx context.Context, job string, log io.Writer) (string, error) {
	c.started <- job
	_, _ = fmt.Fprintln(log, "removed 3 images, 1.3 GB")
	select {
	case err := <-c.release:
		return "freed 1.3 GB", err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (h *harness) withCleaner(c DiskCleaner) *Runner {
	h.t.Helper()
	r := h.open()
	r.d.Cleaner = c
	return r
}

func TestCleanJob(t *testing.T) {
	h := newHarness(t)
	c := newFakeCleaner()
	r := h.withCleaner(c)
	j, err := r.Clean()
	require.NoError(t, err)
	assert.Equal(t, JobClean, j.Kind)
	assert.Empty(t, j.Module)
	assert.Equal(t, j.ID, <-c.started, "the cleaner knows its job, which the disk answer reports")

	_, err = r.Clean()
	assert.True(t, IsBusy(err), "a second clean waits: %v", err)
	_, err = r.Deploy("hello", deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: c1})
	assert.True(t, IsBusy(err), "no deploy beside a clean: its new image is no module's yet")
	assert.True(t, errors.Is(err, core.ErrConflict))

	c.release <- nil
	done := h.run(j, nil)
	assert.Equal(t, deployapi.JobSucceeded, done.State)
	assert.Equal(t, []string{"clean=succeeded"}, steps(done))
	assert.Equal(t, "freed 1.3 GB", done.Steps[0].Detail)
	assert.Contains(t, done.LogTail, "removed 3 images")
	got, err := r.Job(j.ID)
	require.NoError(t, err)
	assert.Equal(t, done.ID, got.ID)

	// After it, a deploy runs; while the deploy runs, a clean is refused.
	h.rt.swapEntered, h.rt.swapGate = make(chan struct{}, 1), make(chan struct{})
	dj, err := r.Deploy("hello", deployapi.DeployRequest{Repo: "github.com/example/hello", Commit: c1})
	require.NoError(t, err)
	<-h.rt.swapEntered
	_, err = r.Clean()
	assert.True(t, IsBusy(err), "no clean beside a deploy: %v", err)
	close(h.rt.swapGate)
	h.run(dj, nil)
	j, err = r.Clean()
	require.NoError(t, err)
	<-c.started
	c.release <- errors.New("remove image 1234: boom")
	assert.Equal(t, deployapi.JobFailed, h.run(j, nil).State)
}

func TestCleanWithoutACleaner(t *testing.T) {
	r := newHarness(t).open()
	_, err := r.Clean()
	assert.ErrorIs(t, err, core.ErrNotFound)
}

func TestCleanLeavesOtherJobsAlone(t *testing.T) {
	h := newHarness(t)
	c := newFakeCleaner()
	r := h.withCleaner(c)
	h.deploy(c1, nil)
	j, err := r.Clean()
	require.NoError(t, err)
	<-c.started
	st, err := r.Stop("hello")
	require.NoError(t, err, "a stop is no deploy")
	h.run(st, nil)
	c.release <- nil
	h.run(j, nil)
}

func TestKeptImages(t *testing.T) {
	h := newHarness(t)
	r := h.open()
	h.deploy(c1, nil)
	assert.Equal(t, map[string][]string{"hello": {build.Tag("hello", c1)}}, r.KeptImages())
	h.deploy(c2, nil)
	assert.Equal(t, map[string][]string{"hello": {build.Tag("hello", c2), build.Tag("hello", c1)}},
		r.KeptImages(), "the current and the previous")
}
