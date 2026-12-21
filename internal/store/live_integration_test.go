//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/live"
	"github.com/devXpro/family-hub/internal/store"
)

func liveSession(id string, m core.ModuleID, a core.AccountID, p core.PersonID, at time.Time,
	ttl time.Duration) live.Session {
	return live.Session{ID: id, Module: m, Account: a, Person: p, Title: "Shop: captcha", CreatedAt: at,
		ExpiresAt: at.Add(ttl)}
}

// TestLiveSessions: a session reads back as written, an id taken is a conflict, the counts see open sessions only,
// and a delete is the module's own and idempotent.
func TestLiveSessions(t *testing.T) {
	l := newStore(t).Live()
	now := ms()
	alice := liveSession("l-0000000000000001", "browser", "acc_a", "per_alice", now, 15*time.Minute)
	require.NoError(t, l.InsertSession(ctx, alice))
	require.ErrorIs(t, l.InsertSession(ctx, alice), core.ErrConflict)
	got, err := l.GetSession(ctx, alice.ID)
	require.NoError(t, err)
	assert.Equal(t, alice, got)
	_, err = l.GetSession(ctx, "l-ffffffffffffffff")
	require.ErrorIs(t, err, core.ErrNotFound)

	require.NoError(t, l.InsertSession(ctx, liveSession("l-0000000000000002", "browser", "acc_a", "per_alice", now,
		time.Minute)))
	require.NoError(t, l.InsertSession(ctx, liveSession("l-0000000000000003", "browser", "acc_a", "per_bob", now,
		time.Minute)))
	// Past its end already: not open, whatever the TTL monitor has done so far.
	require.NoError(t, l.InsertSession(ctx, liveSession("l-0000000000000004", "browser", "acc_a", "per_alice",
		now.Add(-time.Hour), time.Minute)))
	require.NoError(t, l.InsertSession(ctx, liveSession("l-0000000000000005", "camera", "acc_a", "per_alice", now,
		time.Minute)))
	n, err := l.CountSessions(ctx, "browser", "per_alice", now)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	n, err = l.CountSessions(ctx, "browser", "", now)
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	n, err = l.CountSessions(ctx, "browser", "per_alice", now.Add(2*time.Minute))
	require.NoError(t, err)
	assert.Equal(t, 1, n, "only the one that is still open")

	require.NoError(t, l.DeleteSession(ctx, "camera", alice.ID), "another module's session stays")
	_, err = l.GetSession(ctx, alice.ID)
	require.NoError(t, err)
	require.NoError(t, l.DeleteSession(ctx, "browser", alice.ID))
	_, err = l.GetSession(ctx, alice.ID)
	require.ErrorIs(t, err, core.ErrNotFound)
	require.NoError(t, l.DeleteSession(ctx, "browser", alice.ID), "idempotent")

	require.NoError(t, l.DeletePersonSessions(ctx, "acc_a", "per_alice"))
	for id, want := range map[string]bool{"l-0000000000000002": false, "l-0000000000000003": true,
		"l-0000000000000005": false} {
		_, err := l.GetSession(ctx, id)
		assert.Equal(t, want, err == nil, id)
	}
}

// TestLiveSessionsByRequest: a module's request id names one session at most: a second session of the same request
// is a conflict, the same id of another module or no id at all is not; the request's session is found again.
func TestLiveSessionsByRequest(t *testing.T) {
	l := newStore(t).Live()
	now := ms()
	first := liveSession("l-00000000000000d1", "browser", "acc_a", "per_alice", now, time.Hour)
	first.Request = "r-00000000000000d1"
	require.NoError(t, l.InsertSession(ctx, first))
	again := liveSession("l-00000000000000d2", "browser", "acc_a", "per_alice", now, time.Hour)
	again.Request = first.Request
	require.ErrorIs(t, l.InsertSession(ctx, again), core.ErrConflict, "one session per request")
	camera := again
	camera.Module = "camera"
	require.NoError(t, l.InsertSession(ctx, camera), "another module's request of the same id")
	for _, id := range []string{"l-00000000000000d3", "l-00000000000000d4"} {
		require.NoError(t, l.InsertSession(ctx, liveSession(id, "browser", "acc_a", "per_alice", now, time.Hour)),
			"sessions without a request id")
	}
	got, err := l.FindSessionByRequest(ctx, "browser", first.Request)
	require.NoError(t, err)
	assert.Equal(t, first, got)
	_, err = l.FindSessionByRequest(ctx, "browser", "r-ffffffffffffffff")
	require.ErrorIs(t, err, core.ErrNotFound)
	_, err = l.FindSessionByRequest(ctx, "browser", "")
	require.ErrorIs(t, err, core.ErrNotFound)
}

// TestLiveSessionsSurviveANewStore: what one store wrote, another one on the same database reads (a restart of the
// hub within a session's life).
func TestLiveSessionsSurviveANewStore(t *testing.T) {
	first, dbName := newStoreDB(t)
	now := ms()
	s := liveSession("l-00000000000000aa", "browser", "acc_a", "per_alice", now, 10*time.Minute)
	require.NoError(t, first.Live().InsertSession(ctx, s))
	second, err := store.Open(ctx, mongoURI, store.Config{Database: dbName, ConnectTimeout: 10 * time.Second,
		OpTimeout: 30 * time.Second}, zap.NewNop(), store.WithSettingsKey(testSettingsKey(t, 7)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = second.Close() })
	got, err := second.Live().GetSession(ctx, s.ID)
	require.NoError(t, err)
	assert.Equal(t, s, got)
}

// TestLiveIndexes: the expiry is a TTL index; the counts have theirs.
func TestLiveIndexes(t *testing.T) {
	_, dbName := newStoreDB(t)
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	specs, err := client.Database(dbName).Collection("live_sessions").Indexes().ListSpecifications(ctx)
	require.NoError(t, err)
	byName := map[string]bool{}
	for _, sp := range specs {
		byName[sp.Name] = true
		if sp.Name == "expires_at_1" {
			require.NotNil(t, sp.ExpireAfterSeconds)
			assert.EqualValues(t, 0, *sp.ExpireAfterSeconds)
		}
	}
	assert.True(t, byName["expires_at_1"] && byName["module_id_1_person_id_1_expires_at_1"] &&
		byName["module_id_1_request_id_1"], "%v", byName)
}

// TestLiveCascades: deleting a person, an account or a module deletes their sessions and nothing else.
func TestLiveCascades(t *testing.T) {
	s := newStore(t)
	l := s.Live()
	now := ms()
	doomed := seedAccount(t, s, "Doomed")
	kept := seedAccount(t, s, "Kept")
	alice := seedPerson(t, s, doomed.ID, "Alice", false)
	bella := seedPerson(t, s, kept.ID, "Bella", false)
	carlos := seedPerson(t, s, kept.ID, "Carlos", false)
	for i, p := range []core.Person{alice, bella, carlos} {
		require.NoError(t, l.InsertSession(ctx, liveSession("l-00000000000000b"+string(rune('1'+i)), "browser",
			p.AccountID, p.ID, now, time.Hour)))
	}
	require.NoError(t, l.InsertSession(ctx, liveSession("l-00000000000000c1", "camera", bella.AccountID, bella.ID,
		now, time.Hour)))
	open := func(p core.Person, m core.ModuleID) int {
		n, err := l.CountSessions(ctx, m, p.ID, now)
		require.NoError(t, err)
		return n
	}

	require.NoError(t, s.People().Delete(ctx, carlos.ID))
	assert.Zero(t, open(carlos, "browser"))
	assert.Equal(t, 1, open(bella, "browser"), "another person keeps hers")

	require.NoError(t, s.Accounts().Delete(ctx, doomed.ID))
	assert.Zero(t, open(alice, "browser"))
	assert.Equal(t, 1, open(bella, "browser"))

	require.NoError(t, s.Modules().Put(ctx, core.Module{ID: "camera", Name: "Camera", State: core.ModuleRunning}))
	require.NoError(t, s.Modules().Delete(ctx, "camera"))
	assert.Zero(t, open(bella, "camera"), "a module's removal takes its sessions")
	assert.Equal(t, 1, open(bella, "browser"))
}
