//go:build integration

package store_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/mcp-gatekeeper/store/mongostore"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/bundle"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/store"
	"github.com/devXpro/family-hub/pkg/contract"
)

// fixedRegistry is a bundle.Registry of running modules everyone may use.
type fixedRegistry []core.Module

func (r fixedRegistry) List(context.Context) ([]core.Module, error) { return r, nil }

func (fixedRegistry) May(context.Context, core.Person, core.ModuleID) (bool, error) { return true, nil }

// TestBundleSelection: the bundle's rules over the real store. Calls racing for the first time store one default and
// agree on it (the unique index and the transaction), and a save keeps what it stored.
func TestBundleSelection(t *testing.T) {
	s := newStore(t)
	acc := seedAccount(t, s, "A")
	alice := seedPerson(t, s, acc.ID, "Alice", false)
	caller := admintest.NewCaller()
	reg := fixedRegistry{}
	for _, id := range []core.ModuleID{"photos", "notes", "calendar"} {
		reg = append(reg, core.Module{ID: id, Name: string(id), State: core.ModuleRunning})
		caller.SetStatus(id, acc.ID, contract.Status{Configured: id != "calendar", Healthy: true})
	}
	sel := bundle.New(bundle.Deps{Registry: reg, Store: s, Caller: caller,
		Now: func() time.Time { return time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) }})
	v := core.Viewer{Person: alice, Account: acc}

	var wg sync.WaitGroup
	got := make([][]core.ModuleID, 8)
	for i := range got {
		wg.Go(func() {
			var err error
			got[i], err = sel.Effective(ctx, alice)
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	for _, g := range got {
		assert.Equal(t, []core.ModuleID{"notes", "photos"}, g)
	}
	c, ok, err := s.Bundles().Get(ctx, acc.ID, alice.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, []core.ModuleID{"notes", "photos"}, c.Modules)
	assert.Equal(t, []core.ModuleID{"notes", "photos"}, c.Seen)

	added, err := sel.Save(ctx, v, []core.ModuleID{"notes"})
	require.NoError(t, err)
	assert.Empty(t, added)
	eff, err := sel.Effective(ctx, alice)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"notes"}, eff)

	caller.SetStatus("calendar", acc.ID, contract.Status{Configured: true, Healthy: true})
	card, err := sel.Card(ctx, v)
	require.NoError(t, err)
	require.Len(t, card.Modules, 3)
	assert.True(t, card.Saved)
	assert.True(t, card.Modules[0].New, "calendar: set up after the first call")
	assert.False(t, card.Modules[0].Selected)
	assert.True(t, card.Modules[1].Selected, "notes")
	assert.False(t, card.Modules[2].Selected, "photos: unticked")
	assert.False(t, card.Modules[2].New)
}

// pausedStore is the store whose Bundles pauses the first Get inside a transaction (paused, then resume), and counts
// those Gets.
type pausedStore struct {
	*store.Store
	once           sync.Once
	paused, resume chan struct{}
	inTx           atomic.Int64
}

func (p *pausedStore) Bundles() core.BundleStore {
	return pausedBundles{BundleStore: p.Store.Bundles(), p: p}
}

type pausedBundles struct {
	core.BundleStore
	p *pausedStore
}

func (b pausedBundles) Get(ctx context.Context, a core.AccountID, p core.PersonID) (core.BundleChoice, bool, error) {
	c, ok, err := b.BundleStore.Get(ctx, a, p)
	if mongostore.InTx(ctx) {
		b.p.inTx.Add(1)
		b.p.once.Do(func() {
			close(b.p.paused)
			<-b.p.resume
		})
	}
	return c, ok, err
}

// TestBundleUpdateDecidesInsideItsTransaction (SR2 I-b): Update reads the choice and writes the new one in one
// transaction, so a change that commits between its read and its write makes its write conflict, and Mongo's retry
// decides again on the choice it now replaces: a PUT of a stolen session that started while Alice took the vault out
// cannot put the vault back without a step-up.
func TestBundleUpdateDecidesInsideItsTransaction(t *testing.T) {
	s := newStore(t)
	acc := seedAccount(t, s, "A")
	alice := seedPerson(t, s, acc.ID, "Alice", false)
	caller := admintest.NewCaller()
	reg := fixedRegistry{}
	for _, id := range []core.ModuleID{"notes", "vault"} {
		reg = append(reg, core.Module{ID: id, Name: string(id), State: core.ModuleRunning})
		caller.SetStatus(id, acc.ID, contract.Status{Configured: true, Healthy: true})
	}
	var tick atomic.Int64 // a clock that moves, as in production: every save writes a new updated_at
	now := func() time.Time { return time.Date(2026, 12, 21, 12, 0, int(tick.Add(1)), 0, time.UTC) }
	sel := bundle.New(bundle.Deps{Registry: reg, Store: s, Caller: caller, Now: now})
	v := core.Viewer{Person: alice, Account: acc}
	_, err := sel.Update(ctx, v, []core.ModuleID{"notes", "vault"}, true)
	require.NoError(t, err)

	paused := &pausedStore{Store: s, paused: make(chan struct{}), resume: make(chan struct{})}
	stolen := bundle.New(bundle.Deps{Registry: reg, Store: paused, Caller: caller, Now: now})
	done := make(chan error, 1)
	go func() {
		_, err := stolen.Update(ctx, v, []core.ModuleID{"notes", "vault"}, false)
		done <- err
	}()
	select {
	case <-paused.paused: // the stolen PUT has read [notes vault] in its transaction
	case <-time.After(30 * time.Second):
		t.Fatal("the stolen PUT never read the choice")
	}
	ch, err := sel.Update(ctx, v, []core.ModuleID{"notes"}, false)
	require.NoError(t, err, "Alice takes the vault out meanwhile, and commits")
	assert.Equal(t, []core.ModuleID{"vault"}, ch.Removed)
	close(paused.resume)

	err = <-done
	require.ErrorIs(t, err, bundle.ErrAdds, "retried on what it replaces, the stolen PUT adds the vault")
	assert.GreaterOrEqual(t, paused.inTx.Load(), int64(2), "its transaction ran again")
	c, _, err := s.Bundles().Get(ctx, acc.ID, alice.ID)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"notes"}, c.Modules, "the vault stays out")
}
