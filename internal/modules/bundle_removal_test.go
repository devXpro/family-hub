package modules_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/bundle"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
)

// TestRemovalPullsTheModuleFromEveryBundle: removing a module, with its data kept or wiped, and a module the deployer
// forgot, take it out of every person's bundle choice, as they revoke its grants. A module deployed later under the
// same id (other code, even another repository) is then in nobody's bundle until they tick it again, with a step-up:
// the bundle never carries a consent across a removal.
func TestRemovalPullsTheModuleFromEveryBundle(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	visible := func(id core.ModuleID) {
		m, _, err := s.Get(ctx, id)
		require.NoError(t, err)
		m.Visibility = core.Visibility{All: true}
		require.NoError(t, st.Modules().Put(ctx, m))
	}
	dep.SetInfo(info("photos", strings.Repeat("1", 40), "running"))
	dep.SetInfo(info("notes", strings.Repeat("1", 40), "running"))
	require.NoError(t, s.Sync(ctx))
	visible("photos")
	visible("notes")
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "A"}))
	for _, id := range []core.ModuleID{"photos", "notes"} {
		require.NoError(t, st.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a", ModuleID: id,
			Enabled: true, Configured: true}))
	}
	tick := func(p core.PersonID) {
		require.NoError(t, st.Bundles().Put(ctx, "acc_a", p, core.BundleChoice{
			Modules: []core.ModuleID{"notes", "photos"}, Seen: []core.ModuleID{"notes", "photos"}}))
	}
	choice := func(p core.PersonID) core.BundleChoice {
		c, ok, err := st.Bundles().Get(ctx, "acc_a", p)
		require.NoError(t, err)
		require.True(t, ok)
		return c
	}
	pulled := func(why string) {
		t.Helper()
		for _, p := range []core.PersonID{"per_bob", "per_dana"} {
			c := choice(p)
			assert.Equal(t, []core.ModuleID{"notes"}, c.Modules, "%s: %s's tick of photos is gone", why, p)
			assert.Equal(t, []core.ModuleID{"notes"}, c.Seen, "%s: photos is new to %s when it comes back", why, p)
		}
	}
	tick("per_bob")
	tick("per_dana")

	// Removed, the data kept.
	_, err := s.Remove(ctx, "photos", false, "per_root", "ip")
	require.NoError(t, err)
	pulled("a removal that keeps the data")

	// The deployer forgets it; meanwhile a tick came back (a save that raced the removal).
	tick("per_bob")
	tick("per_dana")
	dep.DropInfo("photos")
	require.NoError(t, s.Sync(ctx))
	pulled("a module the deployer forgot")

	// Deployed again under the same id, from another repository, and made visible by the admin: in nobody's bundle.
	again := info("photos", strings.Repeat("2", 40), "running")
	again.Repo = "github.com/someone-else/photos"
	dep.SetInfo(again)
	require.NoError(t, s.Sync(ctx))
	visible("photos")
	sel := bundle.New(bundle.Deps{Registry: s, Store: st, Caller: admintest.NewCaller()})
	bob := core.Person{ID: "per_bob", AccountID: "acc_a", Name: "Bob", Role: core.RoleMember}
	got, err := sel.Effective(ctx, bob)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"notes"}, got, "the new code is not in Bob's bundle without a new tick")
	card, err := sel.Card(ctx, core.Viewer{Person: bob, Account: core.Account{ID: "acc_a"}})
	require.NoError(t, err)
	for _, m := range card.Modules {
		if m.ID == "photos" {
			assert.False(t, m.Selected, "unticked")
			assert.True(t, m.New, "and new")
		}
	}
}

// TestRemovalFailsWhenTheBundlesCannotBePulled: a removal whose bundle choices cannot be updated is an error, as one
// whose grants cannot be revoked, so the admin sees it and tries again.
func TestRemovalFailsWhenTheBundlesCannotBePulled(t *testing.T) {
	s, st, dep := newService(t, modules.Options{})
	ctx := t.Context()
	dep.SetInfo(info("photos", strings.Repeat("1", 40), "running"))
	require.NoError(t, s.Sync(ctx))
	st.Fail("Bundles.DeleteModule", errors.New("down"))
	_, err := s.Remove(ctx, "photos", false, "per_root", "ip")
	require.Error(t, err)

	dep.DropInfo("photos")
	require.Error(t, s.Sync(ctx), "a forget that cannot pull the module fails the sync, which runs again")
}
