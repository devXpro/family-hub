//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
)

// TestNotifyHubItems: a hub alert (no module) keeps its three flags and its group's collapse id, is due with the hub's
// own items, and its key is taken once per person.
func TestNotifyHubItems(t *testing.T) {
	n := newStore(t).Notify()
	now := ms()
	it := testItem("ntf_hubaaaaaaaaaaaaa", "", "hub|tunnel|f-0123456789abcdef|1|down|per_aaaaaaaaaaaaaaaa", now)
	it.Hub, it.Quiet, it.OwnersOnly, it.Collapse = true, true, true, "0123456789abcdef0123456789abcdef"
	require.NoError(t, n.InsertItem(ctx, it))
	got, err := n.GetItem(ctx, it.ID)
	require.NoError(t, err)
	assert.Equal(t, it, got)
	again := testItem("ntf_hubbbbbbbbbbbbbb", "", it.ItemID, now)
	again.Hub = true
	assert.ErrorIs(t, n.InsertItem(ctx, again), core.ErrConflict, "the key is taken")

	due, err := n.DueModules(ctx, now.Add(time.Minute))
	require.NoError(t, err)
	assert.Contains(t, due, core.ModuleID(""), "with the hub's own items")
	ids, err := n.ModuleIDs(ctx)
	require.NoError(t, err)
	assert.NotContains(t, ids, core.ModuleID(""), "no module the sweep could drop")
}
