package modules_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/modules"
)

// drainLog records the drains and their ends, in order with the deployer's calls.
type drainLog struct {
	mu  sync.Mutex
	dep *admintest.Deployer
	log []string
}

func (d *drainLog) add(s string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.log = append(d.log, s)
}

func (d *drainLog) Drain(_ context.Context, id core.ModuleID, action string) func() {
	d.add("drain " + string(id) + " " + action + " after " + strings.Join(d.dep.Calls(), ","))
	return func() { d.add("done " + string(id) + " " + action) }
}

func (d *drainLog) Forget(_ context.Context, id core.ModuleID) error {
	d.add("forget " + string(id))
	return nil
}

func (d *drainLog) entries() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.log...)
}

// The jobs that replace or stop a module's containers drain its workers before the deployer starts them, and end the
// drain once they are over; a start drains nothing.
func TestJobsDrainTheWorkers(t *testing.T) {
	ended := make(chan deployapi.Job, 8)
	st, dep := admintest.NewStore(), admintest.NewDeployer()
	s := modules.New(st, dep, nil, nil, modules.Options{PollEvery: time.Millisecond, SyncEvery: time.Hour,
		OnJobEnd: func(j deployapi.Job) { ended <- j }})
	t.Cleanup(func() { require.NoError(t, s.OnStop(context.Background())) })
	ctx := t.Context()
	require.NoError(t, s.OnStart(ctx))
	d := &drainLog{dep: dep}
	s.SetDrainer(d)
	dep.SetInfo(info("browser", strings.Repeat("1", 40), "running"))

	j, err := s.StopModule(ctx, "browser", "per_admin", "192.0.2.1")
	require.NoError(t, err)
	require.Len(t, d.entries(), 1)
	assert.True(t, strings.HasPrefix(d.entries()[0], "drain browser module.stop after "))
	assert.NotContains(t, d.entries()[0], "Stop", "before the deployer had the job")
	dep.Finish(j.ID, deployapi.JobSucceeded)
	waitEnd(t, ended)
	require.Eventually(t, func() bool { return len(d.entries()) == 2 }, 5*time.Second, time.Millisecond)
	assert.Equal(t, "done browser module.stop", d.entries()[1], "the drain ends with the job")

	_, err = s.StartModule(ctx, "browser", "per_admin", "192.0.2.1")
	require.NoError(t, err)
	assert.Len(t, d.entries(), 2, "a start drains nothing")

	// A job the deployer refuses ends its drain at once.
	dep.SetErr("Rollback", errors.New("refused"))
	_, err = s.Rollback(ctx, "browser", "per_admin", "192.0.2.1")
	require.Error(t, err)
	got := d.entries()
	require.Len(t, got, 4)
	assert.True(t, strings.HasPrefix(got[2], "drain browser module.rollback"))
	assert.Equal(t, "done browser module.rollback", got[3])
}

// A removal whose wipe succeeded has the workers forget the module (the superadmin's limits of its kinds); one that
// failed, or kept the data, does not.
func TestWipeForgetsTheWorkers(t *testing.T) {
	for _, tc := range []struct {
		state      string
		wipe, gone bool
	}{
		{deployapi.JobSucceeded, true, true},
		{deployapi.JobFailed, true, false},
		{deployapi.JobSucceeded, false, false},
	} {
		t.Run(fmt.Sprintf("%s wipe=%v", tc.state, tc.wipe), func(t *testing.T) {
			s, _, dep, ended := newWatched(t)
			ctx := t.Context()
			d := &drainLog{dep: dep}
			s.SetDrainer(d)
			dep.SetInfo(info("school", strings.Repeat("1", 40), "running"))
			require.NoError(t, s.Sync(ctx))
			j, err := s.Remove(ctx, "school", tc.wipe, "per_root", "192.0.2.1")
			require.NoError(t, err)
			dep.Finish(j.ID, tc.state)
			waitEnd(t, ended)
			assert.Equal(t, tc.gone, slices.Contains(d.entries(), "forget school"), "%v", d.entries())
		})
	}
}
