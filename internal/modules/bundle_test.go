package modules_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	gk "github.com/devXpro/mcp-gatekeeper/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// bundleRegistry is core.ModuleRegistry over maps: every module is on for everybody unless kept.
type bundleRegistry struct {
	mods  map[core.ModuleID]core.Module
	mans  map[core.ModuleID]contract.Manifest
	kept  map[core.ModuleID]bool // May says no
	err   error
	mayOf error
}

func (r *bundleRegistry) Get(_ context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) {
	if r.err != nil {
		return core.Module{}, contract.Manifest{}, r.err
	}
	m, ok := r.mods[id]
	if !ok {
		return core.Module{}, contract.Manifest{}, core.ErrNotFound
	}
	return m, r.mans[id], nil
}

// List is every module, with its manifest in the record as the registry keeps it.
func (r *bundleRegistry) List(context.Context) ([]core.Module, error) {
	if r.err != nil {
		return nil, r.err
	}
	out := make([]core.Module, 0, len(r.mods))
	for id, m := range r.mods {
		raw, err := json.Marshal(r.mans[id])
		if err != nil {
			return nil, err
		}
		m.Manifest = raw
		out = append(out, m)
	}
	return out, nil
}
func (r *bundleRegistry) Enabled(context.Context, core.AccountID, core.ModuleID) (bool, error) {
	return true, nil
}
func (r *bundleRegistry) Allowed(context.Context, core.Person, core.ModuleID) (bool, error) {
	return true, nil
}
func (r *bundleRegistry) May(_ context.Context, _ core.Person, id core.ModuleID) (bool, error) {
	return !r.kept[id], r.mayOf
}

type staticSelector struct {
	ids []core.ModuleID
	err error
}

func (s staticSelector) Effective(context.Context, core.Person) ([]core.ModuleID, error) {
	return s.ids, s.err
}

func newBundleRegistry() *bundleRegistry {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r := &bundleRegistry{mods: map[core.ModuleID]core.Module{}, mans: map[core.ModuleID]contract.Manifest{},
		kept: map[core.ModuleID]bool{}}
	add := func(id string, at time.Duration, state core.ModuleState, name string, tools ...contract.Tool) {
		r.mods[core.ModuleID(id)] = core.Module{ID: core.ModuleID(id), Name: id, State: state, DeployedAt: t0.Add(at)}
		r.mans[core.ModuleID(id)] = contract.Manifest{ID: id, Name: name, Tools: tools}
	}
	add("zeta", 0, core.ModuleRunning, "Zeta", contract.Tool{Name: "beta_list", Title: "List", Access: contract.AccessRead})
	add("alpha", time.Hour, core.ModuleRunning, "Alpha",
		contract.Tool{Name: "alpha_send", Title: "Send", Access: contract.AccessWrite},
		contract.Tool{Name: "alpha_list", Access: contract.AccessRead})
	add("beta", time.Hour, core.ModuleRunning, "", contract.Tool{Name: "get", Access: contract.AccessRead},
		contract.Tool{Name: "zeta_beta_list", Access: contract.AccessRead}) // zeta's beta_list in the bundle: both out
	add("stopped", 0, core.ModuleStopped, "Stopped", contract.Tool{Name: "x", Access: contract.AccessRead})
	return r
}

var alicePerson = core.Person{ID: "per_alice", AccountID: "acc_a", Role: core.RoleOwner}

func TestBundleMembers(t *testing.T) {
	r := newBundleRegistry()
	r.kept["kept"] = true
	r.mods["kept"] = core.Module{ID: "kept", State: core.ModuleRunning}
	sel := staticSelector{ids: []core.ModuleID{"beta", "alpha", "gone", "stopped", "kept", "zeta", "alpha", "all"}}
	ms, err := modules.BundleMembers(t.Context(), r, sel, alicePerson)
	require.NoError(t, err)
	var ids []core.ModuleID
	for _, m := range ms {
		ids = append(ids, m.Module.ID)
	}
	assert.Equal(t, []core.ModuleID{"zeta", "alpha", "beta"}, ids,
		"running and allowed, each once, by deploy time, then by id")
	assert.Equal(t, "beta", ms[2].Name(), "the record's name without a manifest name")

	_, err = modules.BundleMembers(t.Context(), r, staticSelector{err: errors.New("down")}, alicePerson)
	require.Error(t, err)
	r.mayOf = errors.New("down")
	_, err = modules.BundleMembers(t.Context(), r, sel, alicePerson)
	require.Error(t, err)
	r.mayOf, r.err = nil, errors.New("down")
	_, err = modules.BundleMembers(t.Context(), r, sel, alicePerson)
	require.Error(t, err)
}

func TestBundleToolsForTheConsent(t *testing.T) {
	r := newBundleRegistry()
	b, err := modules.BundleOf(t.Context(), r, staticSelector{ids: []core.ModuleID{"alpha", "zeta", "beta"}},
		alicePerson)
	require.NoError(t, err)
	assert.Equal(t, []gk.ToolInfo{
		{Name: "alpha_send", Title: "Send", Access: "write", Group: "Alpha"},
		{Name: "alpha_list", Title: "alpha_list", Access: "read", Group: "Alpha"},
		{Name: "beta_get", Title: "get", Access: "read", Group: "beta"},
	}, b.ConsentTools(), "zeta's and beta's tools named zeta_beta_list are both left out")
	assert.Len(t, b.Members, 3, "they are members still: the door logs them")

	b, err = modules.BundleOf(t.Context(), r, staticSelector{ids: []core.ModuleID{"zeta"}}, alicePerson)
	require.NoError(t, err)
	assert.Empty(t, b.ConsentTools(), "beta is not in this bundle, but the hub knows it: zeta's tool stays out")
	assert.Equal(t, []modules.LeftOut{{Module: "zeta", Tool: "beta_list", Name: "zeta_beta_list",
		Reason: modules.LeftOutNameTaken, Others: []core.ModuleID{"beta"}}}, b.LeftOut)

	r.err = errors.New("down")
	_, err = modules.BundleOf(t.Context(), r, staticSelector{ids: []core.ModuleID{"alpha"}}, alicePerson)
	require.Error(t, err)
}

// TestMakeBundleLeavesOutWhatTwoClaim: no order decides between two modules, so no update or tick can move a name
// from one module to another. Two tools with one bundle name are both left out, in one module or two, in either
// order, whether the other module is in the person's bundle or only known to the hub; a name over 64 characters is
// left out. Two members with the same name are told apart by their id.
func TestMakeBundleLeavesOutWhatTwoClaim(t *testing.T) {
	member := func(id, name string, at time.Duration, tools ...string) modules.BundleMember {
		m := modules.BundleMember{Module: core.Module{ID: core.ModuleID(id), Name: id,
			DeployedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(at)},
			Manifest: contract.Manifest{ID: id, Name: name}}
		for _, n := range tools {
			m.Manifest.Tools = append(m.Manifest.Tools, contract.Tool{Name: n, Access: contract.AccessRead})
		}
		return m
	}
	names := func(b modules.Bundle) []string {
		var out []string
		for _, t := range b.Tools {
			out = append(out, t.Name)
		}
		return out
	}

	photos := member("photos", "Photos", 0, "album_list", "album_show")
	album := member("album", "Album", time.Hour, "photos_album_list", "album_new") // keeps photos_album_list
	notes := member("notes", "Notes", 0, "list", "notes_list", "notes_find")       // notes_list twice
	long := member("long", "Long", 0, "x_"+strings.Repeat("y", 60), "ok")

	t.Run("one bundle name in two modules", func(t *testing.T) {
		b := modules.MakeBundle([]modules.BundleMember{album, photos}, nil)
		assert.Equal(t, []string{"album_new", "photos_album_show"}, names(b),
			"photos_album_list is neither album's nor photos'")
		assert.Equal(t, []string{"photos_album_show", "album_new"},
			names(modules.MakeBundle([]modules.BundleMember{photos, album}, nil)), "whichever comes first")
		assert.Contains(t, b.LeftOut, modules.LeftOut{Module: "photos", Tool: "album_list", Name: "photos_album_list",
			Reason: modules.LeftOutNameTaken, Others: []core.ModuleID{"album"}})
		assert.Contains(t, b.LeftOut, modules.LeftOut{Module: "album", Tool: "photos_album_list",
			Name: "photos_album_list", Reason: modules.LeftOutNameTaken, Others: []core.ModuleID{"photos"}})

		b = modules.MakeBundle([]modules.BundleMember{photos}, []contract.Manifest{album.Manifest})
		assert.Equal(t, []string{"photos_album_show"}, names(b), "album is not ticked, but the name is not photos' either")
	})
	t.Run("one bundle name in one module", func(t *testing.T) {
		b := modules.MakeBundle([]modules.BundleMember{notes}, nil)
		assert.Equal(t, []string{"notes_find"}, names(b), "list and notes_list are both notes_list")
	})
	t.Run("too long", func(t *testing.T) {
		b := modules.MakeBundle([]modules.BundleMember{long}, nil)
		assert.Equal(t, []string{"long_ok"}, names(b))
		assert.Equal(t, []modules.LeftOut{{Module: "long", Tool: "x_" + strings.Repeat("y", 60),
			Name: "long_x_" + strings.Repeat("y", 60), Reason: modules.LeftOutNameTooLong}}, b.LeftOut)
	})
	t.Run("one name, two modules", func(t *testing.T) {
		other := member("photos-old", "Photos", 0, "album_list")
		b := modules.MakeBundle([]modules.BundleMember{photos, other}, nil)
		assert.Equal(t, "Photos (photos)", b.Members[0].Name())
		assert.Equal(t, "Photos (photos-old)", b.Members[1].Name())
		groups := map[string]bool{}
		for _, ti := range b.ConsentTools() {
			groups[ti.Group] = true
		}
		assert.Equal(t, map[string]bool{"Photos (photos)": true, "Photos (photos-old)": true}, groups,
			"the consent groups by module")
		assert.Equal(t, "Photos", modules.MakeBundle([]modules.BundleMember{photos}, nil).Members[0].Name())
	})
}

func TestCatalogServesTheBundle(t *testing.T) {
	r := newBundleRegistry()
	cat := modules.Catalog(r, staticSelector{ids: []core.ModuleID{"alpha"}})
	ctx := t.Context()

	info, err := cat.Resource(ctx, contract.BundleID)
	require.NoError(t, err)
	assert.Equal(t, "Family Hub", info.Name)
	assert.NotEmpty(t, info.Description)
	assert.Empty(t, info.Tools, "the tools are per person")
	on, err := cat.Available(ctx, "acc_any", contract.BundleID)
	require.NoError(t, err)
	assert.True(t, on)
	ok, err := cat.AllowedFor(ctx, alicePerson, contract.BundleID)
	require.NoError(t, err)
	assert.True(t, ok)
	gone := time.Now().Add(-time.Hour)
	ok, err = cat.AllowedFor(ctx, core.Person{ID: "per_off", DisabledAt: &gone}, contract.BundleID)
	require.NoError(t, err)
	assert.False(t, ok, "a person who is not active")

	info, err = cat.ResourceFor(ctx, alicePerson, contract.BundleID)
	require.NoError(t, err)
	assert.Equal(t, []gk.ToolInfo{{Name: "alpha_send", Title: "Send", Access: "write", Group: "Alpha"},
		{Name: "alpha_list", Title: "alpha_list", Access: "read", Group: "Alpha"}}, info.Tools)

	info, err = cat.ResourceFor(ctx, alicePerson, "alpha")
	require.NoError(t, err)
	assert.Equal(t, "Alpha", info.Name)
	assert.Equal(t, []gk.ToolInfo{
		{Name: "alpha_send", Title: "Send", Access: "write"}, {Name: "alpha_list", Access: "read"},
	}, info.Tools, "a module as before: its own names, no groups")

	off := modules.Catalog(r, nil)
	_, err = off.Resource(ctx, contract.BundleID)
	require.ErrorIs(t, err, core.ErrNotFound, "no selector, no bundle")
	on, err = off.Available(ctx, "acc_any", contract.BundleID)
	require.NoError(t, err)
	assert.False(t, on)
	ok, err = off.AllowedFor(ctx, alicePerson, contract.BundleID)
	require.NoError(t, err)
	assert.False(t, ok)
}

// countingModules is a module store that counts the full records read from it.
type countingModules struct {
	core.ModuleStore
	mu         sync.Mutex
	lists, get int
}

func (c *countingModules) List(ctx context.Context) ([]core.Module, error) {
	c.mu.Lock()
	c.lists++
	c.mu.Unlock()
	return c.ModuleStore.List(ctx)
}

func (c *countingModules) Get(ctx context.Context, id core.ModuleID) (core.Module, error) {
	c.mu.Lock()
	c.get++
	c.mu.Unlock()
	return c.ModuleStore.Get(ctx, id)
}

func (c *countingModules) reads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lists + c.get
}

// countingStore is a store whose module store counts its reads.
type countingStore struct {
	*admintest.Store
	mods *countingModules
}

func (c countingStore) Modules() core.ModuleStore { return c.mods }

// TestBundleReadsALightSnapshotOfTheRegistry: the bundle reads the module records once, without their icons, and
// again only after the service wrote a record (a sync, a visibility change, a module that went): a bundle request
// costs no read of any module record, however many modules the hub has.
func TestBundleReadsALightSnapshotOfTheRegistry(t *testing.T) {
	inner, dep := admintest.NewStore(), admintest.NewDeployer()
	st := countingStore{Store: inner, mods: &countingModules{ModuleStore: inner.Modules()}}
	s := modules.New(st, dep, nil, nil, modules.Options{})
	t.Cleanup(func() { require.NoError(t, s.OnStop(context.Background())) })
	ctx := t.Context()
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "a", CreatedAt: time.Now()}))
	icon := []byte("\x89PNG an icon of the module")
	for _, id := range []string{"school", "notes", "photos"} {
		i := info(id, strings.Repeat("1", 40), "running")
		i.Manifest.Icon = icon
		i.Manifest.Tools = []contract.Tool{{Name: id + "_list", Access: contract.AccessRead}}
		dep.SetInfo(i)
	}
	require.NoError(t, s.Sync(ctx))
	for _, id := range []core.ModuleID{"school", "notes", "photos"} {
		_, err := s.SetVisibility(ctx, id, core.Visibility{All: true}, "", "")
		require.NoError(t, err)
		require.NoError(t, s.SetEnabled(ctx, "acc_a", id, true, "per_alice", ""))
	}
	sel := staticSelector{ids: []core.ModuleID{"school", "notes"}}

	b, err := modules.BundleOf(ctx, s, sel, alicePerson)
	require.NoError(t, err)
	require.Len(t, b.Members, 2)
	for _, m := range b.Members {
		assert.Nil(t, m.Manifest.Icon, "no icon in what the bundle keeps")
		assert.Nil(t, m.Module.Manifest)
	}
	assert.Len(t, b.Tools, 2)
	before := st.mods.reads()
	for range 5 {
		_, err = modules.BundleOf(ctx, s, sel, alicePerson)
		require.NoError(t, err)
	}
	assert.Equal(t, before, st.mods.reads(), "no module record is read again")

	i := info("school", strings.Repeat("2", 40), "running")
	i.Manifest.Name = "School 2"
	i.Manifest.Tools = []contract.Tool{{Name: "school_list", Access: contract.AccessRead}}
	dep.SetInfo(i)
	require.NoError(t, s.Sync(ctx))
	b, err = modules.BundleOf(ctx, s, sel, alicePerson)
	require.NoError(t, err)
	assert.Equal(t, "School 2", b.Members[len(b.Members)-1].Name(), "a sync's write is seen at once")

	dep.DropInfo("school")
	require.NoError(t, s.Sync(ctx))
	b, err = modules.BundleOf(ctx, s, sel, alicePerson)
	require.NoError(t, err)
	require.Len(t, b.Members, 1, "a module that went is gone at once")
	assert.Equal(t, core.ModuleID("notes"), b.Members[0].Module.ID)
}

// TestARecordedNamespaceIsIgnored: a module record that a hub of an earlier contract stored with namespace (a
// manifest field the contract retired; it used to be the bundle's service word) still reads, lists, runs and
// bundles after this hub boots on it, its tools named by the id, as a module without the field. Neither its first
// sync, which stores the record without the field, nor its next version changes a person's choices, grants or
// consent.
func TestARecordedNamespaceIsIgnored(t *testing.T) {
	st, dep := admintest.NewStore(), admintest.NewDeployer()
	ctx := t.Context()
	earlier := modules.New(st, dep, nil, nil, modules.Options{})
	t.Cleanup(func() { require.NoError(t, earlier.OnStop(context.Background())) })
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "a", CreatedAt: time.Now()}))
	c1, c2 := strings.Repeat("1", 40), strings.Repeat("2", 40)
	v := info("diary", c1, "running")
	v.Manifest.Tools = []contract.Tool{{Name: "school_grades", Access: contract.AccessRead},
		{Name: "diary_send", Access: contract.AccessWrite}}
	dep.SetInfo(v)
	require.NoError(t, earlier.Sync(ctx))
	_, err := earlier.SetVisibility(ctx, "diary", core.Visibility{All: true}, "", "")
	require.NoError(t, err)
	require.NoError(t, earlier.SetEnabled(ctx, "acc_a", "diary", true, "per_alice", ""))

	rec, err := st.Modules().Get(ctx, "diary")
	require.NoError(t, err)
	var raw map[string]any
	require.NoError(t, json.Unmarshal(rec.Manifest, &raw))
	raw["namespace"] = "school"
	rec.Manifest, err = json.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, st.Modules().Put(ctx, rec))
	choice := core.BundleChoice{Modules: []core.ModuleID{"diary"}, Seen: []core.ModuleID{"diary"},
		UpdatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	require.NoError(t, st.Bundles().Put(ctx, "acc_a", "per_alice", choice))
	for _, g := range []core.Grant{{ID: "grt_door", AccountID: "acc_a", PersonID: "per_alice", ResourceID: "diary"},
		{ID: "grt_all", AccountID: "acc_a", PersonID: "per_alice", ResourceID: contract.BundleID}} {
		require.NoError(t, st.OAuth().PutGrant(ctx, g))
	}
	audited := len(st.AuditEntries())

	s := modules.New(st, dep, nil, nil, modules.Options{}) // this hub boots on that store
	t.Cleanup(func() { require.NoError(t, s.OnStop(context.Background())) })
	sel := staticSelector{ids: []core.ModuleID{"diary"}}
	check := func(when string) {
		t.Helper()
		m, man, err := s.Get(ctx, "diary")
		require.NoError(t, err, when)
		assert.Equal(t, core.ModuleRunning, m.State, when)
		assert.Equal(t, v.Manifest.Tools, man.Tools, "%s: the module's own door keeps its names", when)
		all, err := s.List(ctx)
		require.NoError(t, err, when)
		require.Len(t, all, 1, when)
		b, err := modules.BundleOf(ctx, s, sel, alicePerson)
		require.NoError(t, err, when)
		var names []string
		for _, bt := range b.Tools {
			names = append(names, bt.Name)
		}
		assert.Equal(t, []string{"diary_school_grades", "diary_send"}, names, "%s: named by the id", when)
		assert.Empty(t, b.LeftOut, when)
		info, err := modules.Catalog(s, sel).ResourceFor(ctx, alicePerson, contract.BundleID)
		require.NoError(t, err, when)
		require.Len(t, info.Tools, 2, when)
		assert.Equal(t, "diary_school_grades", info.Tools[0].Name, "%s: the consent shows the door's names", when)

		got, ok, err := st.Bundles().Get(ctx, "acc_a", "per_alice")
		require.NoError(t, err, when)
		require.True(t, ok, when)
		assert.Equal(t, choice.Modules, got.Modules, "%s: the ticks stay", when)
		for _, id := range []core.GrantID{"grt_door", "grt_all"} {
			g, err := st.OAuth().GetGrant(ctx, id)
			require.NoError(t, err, when)
			assert.Nil(t, g.RevokedAt, "%s: %s stays", when, id)
		}
		for _, e := range st.AuditEntries()[audited:] {
			assert.NotEqual(t, modules.ActionToolsAdded, e.Action, when)
			assert.NotEqual(t, "module.consent.reset", e.Action, when)
		}
	}
	check("as stored")

	require.NoError(t, s.Sync(ctx)) // the deployer reports the same version
	rec, err = st.Modules().Get(ctx, "diary")
	require.NoError(t, err)
	assert.NotContains(t, string(rec.Manifest), "namespace", "the sync stores the record without the field")
	assert.Empty(t, st.AuditEntries()[audited:], "the same code: nothing to tell")
	check("after the sync")

	v.Commit, v.Manifest.Version = c2, "2.1"
	dep.SetInfo(v)
	require.NoError(t, s.Sync(ctx))
	check("after a new version")
}
