//go:build integration

package store_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/store"
)

// accountModules is the account_modules collection of database db, read and written as stored.
func accountModules(t *testing.T, db string) *mongo.Collection {
	t.Helper()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	return client.Database(db).Collection("account_modules")
}

// accessFamily is an account with its owner and two members, the module school visible to everyone, and the
// registry over the store.
type accessFamily struct {
	s          *store.Store
	db         string
	mods       *modules.Service
	acc        core.Account
	owner      core.Person
	bob, carol core.Person
}

func newAccessFamily(t *testing.T) accessFamily {
	t.Helper()
	s, db := newStoreDB(t)
	mods := modules.New(s, admintest.NewDeployer(), nil, nil, modules.Options{})
	t.Cleanup(func() { _ = mods.OnStop(ctx) })
	acc := seedAccount(t, s, "A")
	f := accessFamily{s: s, db: db, mods: mods, acc: acc, owner: seedPerson(t, s, acc.ID, "Alice", false)}
	member := func(name string) core.Person {
		p := core.Person{ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: acc.ID, Name: name,
			Role: core.RoleMember, CreatedAt: ms()}
		require.NoError(t, s.People().Create(ctx, p))
		return p
	}
	f.bob, f.carol = member("Bob"), member("Carol")
	now := ms()
	for _, id := range []core.ModuleID{"school", "notes"} {
		require.NoError(t, s.Modules().Put(ctx, core.Module{ID: id, Name: string(id), Manifest: []byte(`{"contract":1}`),
			State: core.ModuleRunning, Visibility: core.Visibility{All: true}, DeployedAt: now, UpdatedAt: now}))
	}
	return f
}

func (f accessFamily) row(t *testing.T, m core.ModuleID) core.AccountModule {
	t.Helper()
	am, err := f.s.Modules().GetAccountModule(ctx, f.acc.ID, m)
	require.NoError(t, err)
	return am
}

// TestModuleAccessRoundTrip: the access fields round-trip; a row open to the whole family stores none of them, and a
// row written before they existed reads as the whole family, with no migration.
func TestModuleAccessRoundTrip(t *testing.T) {
	f := newAccessFamily(t)
	now := ms()
	am := core.AccountModule{AccountID: f.acc.ID, ModuleID: "school", Enabled: true, Configured: true, UpdatedAt: now,
		Access: core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID, f.carol.ID}}}
	require.NoError(t, f.s.Modules().SetAccountModule(ctx, am))
	assert.Equal(t, am, f.row(t, "school"))
	list, err := f.s.Modules().ListAccountModules(ctx, f.acc.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, am, list[0])

	col := accountModules(t, f.db)
	var doc bson.M
	require.NoError(t, col.FindOne(ctx, bson.D{{Key: "_id", Value: string(f.acc.ID) + "|school"}}).Decode(&doc))
	assert.Equal(t, true, doc["access_selected"])
	assert.Equal(t, bson.A{string(f.bob.ID), string(f.carol.ID)}, doc["access_people"])

	// The owner alone: selected with no list.
	am.Access = core.ModuleAccess{Selected: true}
	require.NoError(t, f.s.Modules().SetAccountModule(ctx, am))
	assert.Equal(t, am, f.row(t, "school"))

	// The whole family stores no access field.
	am.Access = core.ModuleAccess{}
	require.NoError(t, f.s.Modules().SetAccountModule(ctx, am))
	doc = bson.M{}
	require.NoError(t, col.FindOne(ctx, bson.D{{Key: "_id", Value: string(f.acc.ID) + "|school"}}).Decode(&doc))
	assert.NotContains(t, doc, "access_selected")
	assert.NotContains(t, doc, "access_people")
	assert.Equal(t, am, f.row(t, "school"))

	// A document of an earlier hub, as it wrote them.
	_, err = col.InsertOne(ctx, bson.D{{Key: "_id", Value: string(f.acc.ID) + "|notes"},
		{Key: "account_id", Value: string(f.acc.ID)}, {Key: "module_id", Value: "notes"}, {Key: "enabled", Value: true},
		{Key: "configured", Value: false}, {Key: "updated_at", Value: now}})
	require.NoError(t, err)
	old := f.row(t, "notes")
	assert.Equal(t, core.ModuleAccess{}, old.Access)
	assert.True(t, old.Enabled)
	for _, p := range []core.Person{f.owner, f.bob, f.carol} {
		ok, err := f.mods.May(ctx, p, "notes")
		require.NoError(t, err)
		assert.True(t, ok, "an old row is the whole family: %s", p.Name)
	}
}

// TestModuleAccessWritersKeepTheList: switching, the setup flag and Touch keep the list.
func TestModuleAccessWritersKeepTheList(t *testing.T) {
	f := newAccessFamily(t)
	want := core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID}}
	stored, without, err := f.mods.SetAccess(ctx, f.acc.ID, "school", want, f.owner.ID, "203.0.113.9")
	require.NoError(t, err)
	assert.Equal(t, want, stored)
	assert.Equal(t, []core.PersonID{f.carol.ID}, without)

	require.NoError(t, f.mods.SetEnabled(ctx, f.acc.ID, "school", true, f.owner.ID, "ip"))
	assert.Equal(t, want, f.row(t, "school").Access)
	require.NoError(t, f.mods.SetConfigured(ctx, f.acc.ID, "school", true))
	assert.Equal(t, want, f.row(t, "school").Access)
	require.NoError(t, f.mods.Touch(ctx, f.acc.ID, "school"))
	require.NoError(t, f.mods.SetEnabled(ctx, f.acc.ID, "school", false, f.owner.ID, "ip"))
	am := f.row(t, "school")
	assert.Equal(t, want, am.Access)
	assert.True(t, am.Configured)
	assert.False(t, am.Enabled)
}

// pausingStore is the real store whose first GetAccountModule after arm() stops after its read until released.
type pausingStore struct {
	*store.Store
	mu               sync.Mutex
	armed            bool
	readDone, resume chan struct{}
}

func (p *pausingStore) arm() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.armed, p.readDone, p.resume = true, make(chan struct{}), make(chan struct{})
}

func (p *pausingStore) Modules() core.ModuleStore {
	return pausingModules{ModuleStore: p.Store.Modules(), p: p}
}

type pausingModules struct {
	core.ModuleStore
	p *pausingStore
}

func (m pausingModules) GetAccountModule(ctx context.Context, a core.AccountID, id core.ModuleID) (core.AccountModule,
	error) {
	am, err := m.ModuleStore.GetAccountModule(ctx, a, id)
	m.p.mu.Lock()
	paused := m.p.armed
	m.p.armed = false
	m.p.mu.Unlock()
	if paused {
		close(m.p.readDone)
		<-m.p.resume
	}
	return am, err
}

// TestModuleAccessSurvivesConcurrentWriters: a writer of the row (the setup flag, Touch) that read it before the
// owner's SetAccess committed and writes after it must not put the old access back; its transaction re-runs on the
// new row.
func TestModuleAccessSurvivesConcurrentWriters(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f accessFamily)
		race  func(s *modules.Service, f accessFamily) error
		check func(t *testing.T, am core.AccountModule)
	}{
		{"SetConfigured on an existing row", func(t *testing.T, f accessFamily) {
			require.NoError(t, f.s.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: f.acc.ID,
				ModuleID: "school", Enabled: true, UpdatedAt: ms()}))
		}, func(s *modules.Service, f accessFamily) error {
			return s.SetConfigured(ctx, f.acc.ID, "school", true)
		}, func(t *testing.T, am core.AccountModule) {
			assert.True(t, am.Enabled)
			assert.True(t, am.Configured, "the setup flag is written too")
		}},
		{"Touch on a module without a row", func(*testing.T, accessFamily) {},
			func(s *modules.Service, f accessFamily) error { return s.Touch(ctx, f.acc.ID, "school") },
			func(t *testing.T, am core.AccountModule) {
				assert.False(t, am.Enabled)
				assert.False(t, am.Configured)
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccessFamily(t)
			tc.setup(t, f)
			p := &pausingStore{Store: f.s}
			s := modules.New(p, admintest.NewDeployer(), nil, nil, modules.Options{})
			t.Cleanup(func() { _ = s.OnStop(ctx) })
			p.arm()
			done := make(chan error, 1)
			go func() { done <- tc.race(s, f) }()
			<-p.readDone
			want := core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID}}
			_, _, err := s.SetAccess(ctx, f.acc.ID, "school", want, f.owner.ID, "")
			require.NoError(t, err)
			close(p.resume)
			require.NoError(t, <-done)
			am := f.row(t, "school")
			assert.Equal(t, want, am.Access, "the list stays")
			tc.check(t, am)
			ok, err := s.Allowed(ctx, f.carol, "school")
			require.NoError(t, err)
			assert.False(t, ok, "the person left out stays out")
		})
	}
}

// TestModuleAccessChangeRevokes: SetAccess on the real store revokes the left-out person's grant of the module with
// its tokens and drops their pin of it, in one transaction with the row and the audit entry.
func TestModuleAccessChangeRevokes(t *testing.T) {
	f := newAccessFamily(t)
	now := ms()
	grant := func(id string, p core.Person, m core.ModuleID) core.GrantID {
		g := core.Grant{ID: core.GrantID("grt_" + id), PersonID: p.ID, AccountID: f.acc.ID, ClientID: "cli_" + core.ClientID(id),
			ResourceID: m, CreatedAt: now}
		require.NoError(t, f.s.OAuth().PutGrant(ctx, g))
		require.NoError(t, f.s.OAuth().PutToken(ctx, core.Token{Hash: hash("tok" + id), GrantID: g.ID,
			Kind: core.TokenRefresh, Family: "f" + id, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}))
		return g.ID
	}
	carolSchool, carolNotes, bobSchool := grant("cs", f.carol, "school"), grant("cn", f.carol, "notes"),
		grant("bs", f.bob, "school")
	for _, p := range []core.Person{f.bob, f.carol} {
		require.NoError(t, f.s.TabPins().Set(ctx, f.acc.ID, p.ID, "school", true))
	}

	_, without, err := f.mods.SetAccess(ctx, f.acc.ID, "school",
		core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID}}, f.owner.ID, "203.0.113.9")
	require.NoError(t, err)
	assert.Equal(t, []core.PersonID{f.carol.ID}, without)
	for id, revoked := range map[core.GrantID]bool{carolSchool: true, carolNotes: false, bobSchool: false} {
		g, err := f.s.OAuth().GetGrant(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, revoked, g.RevokedAt != nil, id)
	}
	tok, err := f.s.OAuth().GetToken(ctx, hash("tokcs"))
	require.NoError(t, err)
	assert.NotNil(t, tok.RevokedAt, "the grant's tokens go with it")
	pinned, err := f.s.TabPins().Pinned(ctx, f.acc.ID, f.carol.ID)
	require.NoError(t, err)
	assert.Empty(t, pinned)
	pinned, err = f.s.TabPins().Pinned(ctx, f.acc.ID, f.bob.ID)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"school"}, pinned)
	audit, err := f.s.Audit().ListByAccount(ctx, f.acc.ID, "", 10)
	require.NoError(t, err)
	require.Len(t, audit, 1)
	assert.Equal(t, modules.ActionAccess, audit[0].Action)
	assert.Equal(t, "1", audit[0].Detail["revoked"])
}

// TestModuleAccessCascade: removing a person pulls them from every access list, in the delete's transaction; the
// other people stay listed.
func TestModuleAccessCascade(t *testing.T) {
	f := newAccessFamily(t)
	both := core.ModuleAccess{Selected: true, People: []core.PersonID{f.bob.ID, f.carol.ID}}
	for _, m := range []core.ModuleID{"school", "notes"} {
		_, _, err := f.mods.SetAccess(ctx, f.acc.ID, m, both, f.owner.ID, "ip")
		require.NoError(t, err)
	}
	other := seedAccount(t, f.s, "B")
	require.NoError(t, f.s.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: other.ID, ModuleID: "school",
		UpdatedAt: ms(), Access: core.ModuleAccess{Selected: true, People: []core.PersonID{"per_elsewhere"}}}))

	require.NoError(t, f.s.People().Delete(ctx, f.bob.ID))
	for _, m := range []core.ModuleID{"school", "notes"} {
		assert.Equal(t, core.ModuleAccess{Selected: true, People: []core.PersonID{f.carol.ID}}, f.row(t, m).Access, m)
	}
	require.NoError(t, f.s.People().Delete(ctx, f.carol.ID))
	for _, m := range []core.ModuleID{"school", "notes"} {
		assert.Equal(t, core.ModuleAccess{Selected: true}, f.row(t, m).Access, "%s: the owner alone is left", m)
	}
	am, err := f.s.Modules().GetAccountModule(ctx, other.ID, "school")
	require.NoError(t, err)
	assert.Equal(t, []core.PersonID{"per_elsewhere"}, am.Access.People, "another account's list stays")
}
