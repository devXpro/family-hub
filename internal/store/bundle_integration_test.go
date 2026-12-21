//go:build integration

package store_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/bundle"
	"github.com/devXpro/family-hub/internal/core"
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
