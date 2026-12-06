//go:build integration

package runtime

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/allow"
	"github.com/devXpro/family-hub/internal/deployer/build"
	"github.com/devXpro/family-hub/internal/deployer/jobs"
)

// dirFetcher checks a module out by copying a local directory: the commit is whatever it is asked for.
type dirFetcher struct {
	dir     string
	fetches int
}

func (f *dirFetcher) Fetch(_ context.Context, _ allow.Repo, ref, dst string, log io.Writer) (string, error) {
	f.fetches++
	_, _ = fmt.Fprintf(log, "copied %s\n", ref)
	return ref, copyTree(f.dir, dst)
}

// Granted grants every commit, as Fetch serves any.
func (f *dirFetcher) Granted(context.Context, allow.Repo, string, string, io.Writer) error {
	return nil
}

type allowAll struct{}

func (allowAll) Allowed(allow.Repo) (bool, error) { return true, nil }
func (allowAll) List() ([]string, error)          { return []string{"github.com/example/*"}, nil }

// runner is the deployer's jobs runner over this env's stack, a fresh Runtime and the module builder, as one
// deployer process.
func (e *env) runner(f *dirFetcher, b *build.Builder) *jobs.Runner {
	e.t.Helper()
	h, err := NewHost(e.h.cfg, dockerAPI, zaptest.NewLogger(e.t))
	require.NoError(e.t, err)
	rt := New(h, zaptest.NewLogger(e.t))
	e.t.Cleanup(rt.Close)
	cfg := jobs.Config{
		StateFile: e.stack + "/data/deployer/state.json",
		JobsDir:   e.stack + "/data/deployer/jobs",
		WorkDir:   e.stack + "/data/deployer/work",
	}
	r := jobs.New(cfg, jobs.Deps{
		Fetcher: f, Builder: b, Allow: allowAll{}, Runtime: rt, Log: zaptest.NewLogger(e.t),
	})
	require.NoError(e.t, r.Open(e.t.Context()))
	return r
}

// finished waits for a job to end; the runner has no other signal for it.
func finished(t *testing.T, r *jobs.Runner, id string) deployapi.Job {
	t.Helper()
	var j deployapi.Job
	require.Eventually(t, func() bool {
		var err error
		j, err = r.Job(id)
		return err == nil && j.State != deployapi.JobRunning && j.State != deployapi.JobQueued
	}, 10*time.Minute, 250*time.Millisecond)
	return j
}

// The whole deployer path on real Docker: deploy through the runner (fetch, check, build on the module builder on
// the build network, image, sandbox, swap), a stop of the deployer (what SIGTERM triggers) stopping every module, a
// start after the images were deleted rebuilding the image from the recorded commit and starting the module, and a
// remove with the data.
func TestIntegrationDeployRestartRebuild(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	id := moduleID("t42e")
	f := &dirFetcher{dir: helloDir(t, id)}
	commit := randHex(20)
	image := build.Tag(id, commit)
	t.Cleanup(func() {
		_, _ = dockerAPI.ImageRemove(context.Background(), image, client.ImageRemoveOptions{Force: true, PruneChildren: true})
	})

	b := e.moduleBuilder()
	r := e.runner(f, b)
	job, err := r.Deploy(id, deployapi.DeployRequest{Repo: "github.com/example/t42", Commit: commit})
	require.NoError(t, err)
	done := finished(t, r, job.ID)
	require.Equal(t, deployapi.JobSucceeded, done.State, "%+v\n%s", done.Steps, done.LogTail)
	assert.Contains(t, done.LogTail, "PASS health", "the sandbox ran the conformance suite")
	got, ok := e.hubGet("http://" + MainName(id) + ":8080/healthz")
	require.True(t, ok, got)

	// The deployer stops: every module stops, and the desired state stays.
	require.NoError(t, r.Close(context.Background()))
	assert.False(t, e.inspect(MainName(id)).Container.State.Running, "the deployer's stop stops its modules")

	// A move, or a prune: the image is gone. The next deployer rebuilds it from the recorded commit.
	_, err = dockerAPI.ImageRemove(ctx, image, client.ImageRemoveOptions{Force: true, PruneChildren: true})
	require.NoError(t, err)
	fetches := f.fetches
	r2 := e.runner(f, b)
	require.Eventually(t, func() bool {
		m, err := r2.Module(id)
		return err == nil && m.State == string(core.ModuleRunning)
	}, 10*time.Minute, 500*time.Millisecond, "the module runs again")
	assert.Greater(t, f.fetches, fetches, "the source was fetched again")
	_, err = dockerAPI.ImageInspect(ctx, image)
	require.NoError(t, err, "the image was rebuilt")
	got, ok = e.hubGet("http://" + MainName(id) + ":8080/healthz")
	assert.True(t, ok, got)

	job, err = r2.Remove(id, true)
	require.NoError(t, err)
	done = finished(t, r2, job.ID)
	require.Equal(t, deployapi.JobSucceeded, done.State, "%+v", done.Steps)
	assert.True(t, e.gone(MainName(id)))
	assert.True(t, e.netGone(NetworkName(id)))
	require.NoError(t, r2.Close(context.Background()))
}
