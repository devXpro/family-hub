//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/workers"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The workers' records round-trip, move only from the states they may, and go with their person and with their
// account; the limits round-trip per module and kind.
func TestWorkers(t *testing.T) {
	s := newStore(t)
	w := s.Workers()
	acc := seedAccount(t, s, "A")
	other := seedAccount(t, s, "B")
	p1 := seedPerson(t, s, acc.ID, "One", false)
	p2 := seedPerson(t, s, acc.ID, "Two", false)
	p3 := seedPerson(t, s, other.ID, "Three", false)
	now := ms()
	rec := func(id string, p core.Person, at time.Time) workers.Record {
		return workers.Record{ID: id, Module: "browser", Kind: "browser", Account: p.AccountID, Person: p.ID,
			TokenHash: []byte{1, 2, 3}, State: contract.WorkerStarting, StartedAt: at}
	}
	require.NoError(t, w.PutWorker(ctx, rec("w-0000000000000002", p2, now.Add(time.Second))))
	require.NoError(t, w.PutWorker(ctx, rec("w-0000000000000001", p1, now)))
	tunneled := rec("w-0000000000000003", p3, now.Add(2*time.Second))
	tunneled.Route = workers.Route{Tunnel: "f-0011223344556677", KillSwitch: true, LAN: true}
	tunneled.RequestID = "r-0123456789abcdef"
	require.NoError(t, w.PutWorker(ctx, tunneled))

	got, err := w.GetWorker(ctx, "w-0000000000000001")
	require.NoError(t, err)
	assert.Equal(t, rec("w-0000000000000001", p1, now), got)
	got, err = w.GetWorker(ctx, "w-0000000000000003")
	require.NoError(t, err)
	assert.Equal(t, tunneled, got, "the route round-trips")
	// The LAN switch is the one part of a route that changes while the worker runs.
	require.NoError(t, w.SetWorkerLAN(ctx, tunneled.ID, false))
	got, _ = w.GetWorker(ctx, tunneled.ID)
	assert.Equal(t, workers.Route{Tunnel: "f-0011223344556677", KillSwitch: true}, got.Route)
	require.NoError(t, w.SetWorkerLAN(ctx, tunneled.ID, true))
	got, _ = w.GetWorker(ctx, tunneled.ID)
	assert.Equal(t, tunneled, got, "and back")
	require.NoError(t, w.SetWorkerLAN(ctx, "w-ffffffffffffffff", true), "a worker that is gone is no error")
	_, err = w.GetWorker(ctx, "w-ffffffffffffffff")
	assert.ErrorIs(t, err, core.ErrNotFound)
	all, err := w.ListWorkers(ctx)
	require.NoError(t, err)
	require.Len(t, all, 3)
	assert.Equal(t, []string{"w-0000000000000001", "w-0000000000000002", "w-0000000000000003"},
		[]string{all[0].ID, all[1].ID, all[2].ID}, "the oldest first")

	ok, err := w.MarkWorkerRunning(ctx, "w-0000000000000001")
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = w.MarkWorkerRunning(ctx, "w-0000000000000001")
	require.NoError(t, err)
	assert.False(t, ok, "only a starting worker moves to running")

	released := now.Add(time.Minute)
	r, fresh, err := w.MarkWorkerReleased(ctx, "w-0000000000000001", released, contract.ReleaseAdmin)
	require.NoError(t, err)
	assert.True(t, fresh)
	assert.Equal(t, contract.WorkerStopping, r.State)
	assert.Equal(t, released, *r.ReleasedAt)
	assert.Equal(t, contract.ReleaseAdmin, r.Reason)
	_, fresh, err = w.MarkWorkerReleased(ctx, "w-0000000000000001", released.Add(time.Hour), contract.ReleaseModule)
	require.NoError(t, err)
	assert.False(t, fresh, "released once")
	got, err = w.GetWorker(ctx, "w-0000000000000001")
	require.NoError(t, err)
	assert.Equal(t, released, *got.ReleasedAt, "the first release's time stays")
	_, _, err = w.MarkWorkerReleased(ctx, "w-ffffffffffffffff", released, contract.ReleaseAdmin)
	assert.ErrorIs(t, err, core.ErrNotFound)
	ok, err = w.MarkWorkerRunning(ctx, "w-0000000000000001")
	require.NoError(t, err)
	assert.False(t, ok, "a released worker never runs again")

	// The module's hold: set, read back, cleared; only the worker of that module.
	until := now.Add(40 * time.Minute)
	ok, err = w.SetWorkerHold(ctx, "w-0000000000000002", "browser", &until)
	require.NoError(t, err)
	assert.True(t, ok)
	got, _ = w.GetWorker(ctx, "w-0000000000000002")
	require.NotNil(t, got.HoldUntil)
	assert.Equal(t, until, *got.HoldUntil)
	ok, err = w.SetWorkerHold(ctx, "w-0000000000000002", "notes", nil)
	require.NoError(t, err)
	assert.False(t, ok, "another module's worker")
	got, _ = w.GetWorker(ctx, "w-0000000000000002")
	assert.NotNil(t, got.HoldUntil, "is left alone")
	ok, err = w.SetWorkerHold(ctx, "w-0000000000000002", "browser", nil)
	require.NoError(t, err)
	assert.True(t, ok)
	got, _ = w.GetWorker(ctx, "w-0000000000000002")
	assert.Nil(t, got.HoldUntil)
	ok, err = w.SetWorkerHold(ctx, "w-ffffffffffffffff", "browser", &until)
	require.NoError(t, err)
	assert.False(t, ok, "a worker that is gone")

	require.NoError(t, w.DeleteWorker(ctx, "w-0000000000000002"))
	require.NoError(t, w.DeleteWorker(ctx, "w-0000000000000002"), "deleting twice is fine")

	// The limits.
	limits, err := w.WorkerLimits(ctx, "browser")
	require.NoError(t, err)
	assert.Empty(t, limits)
	require.NoError(t, w.SetWorkerLimit(ctx, "browser", "browser", 3, now))
	require.NoError(t, w.SetWorkerLimit(ctx, "browser", "camera", 1, now))
	require.NoError(t, w.SetWorkerLimit(ctx, "browser", "browser", 4, now))
	require.NoError(t, w.SetWorkerLimit(ctx, "other", "browser", 1, now))
	limits, err = w.WorkerLimits(ctx, "browser")
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"browser": 4, "camera": 1}, limits)

	// A person's records go with them, an account's with it; the others stay.
	require.NoError(t, w.PutWorker(ctx, rec("w-0000000000000004", p2, now)))
	require.NoError(t, s.People().Delete(ctx, p2.ID))
	_, err = w.GetWorker(ctx, "w-0000000000000004")
	assert.ErrorIs(t, err, core.ErrNotFound, "the person's record went with them")
	_, err = w.GetWorker(ctx, "w-0000000000000001")
	require.NoError(t, err)
	require.NoError(t, s.Accounts().Delete(ctx, acc.ID))
	_, err = w.GetWorker(ctx, "w-0000000000000001")
	assert.ErrorIs(t, err, core.ErrNotFound, "the account's records went with it")
	_, err = w.GetWorker(ctx, "w-0000000000000003")
	require.NoError(t, err, "another account's stay")
	limits, err = w.WorkerLimits(ctx, "browser")
	require.NoError(t, err)
	assert.Len(t, limits, 2, "the limits are the module's, not an account's")

	// A module whose data is wiped loses its limits; another module keeps its own.
	require.NoError(t, w.DeleteWorkerLimits(ctx, "browser"))
	limits, err = w.WorkerLimits(ctx, "browser")
	require.NoError(t, err)
	assert.Empty(t, limits)
	limits, err = w.WorkerLimits(ctx, "other")
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"browser": 1}, limits)
}
