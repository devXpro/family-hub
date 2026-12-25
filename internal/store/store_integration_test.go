//go:build integration

package store_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/store"
)

var ctx = context.Background()

// ms returns now in UTC at the precision Mongo keeps.
func ms() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

func hash(s string) []byte { return []byte("hash-" + s) }

func seedAccount(t *testing.T, s core.Store, name string) core.Account {
	t.Helper()
	a := core.Account{ID: core.AccountID(core.NewID(core.PrefixAccount)), Name: name, CreatedAt: ms()}
	require.NoError(t, s.Accounts().Create(ctx, a))
	return a
}

func seedPerson(t *testing.T, s core.Store, a core.AccountID, name string, superadmin bool) core.Person {
	t.Helper()
	p := core.Person{
		ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: a, Name: name, Role: core.RoleOwner,
		Superadmin: superadmin, CreatedAt: ms(),
	}
	require.NoError(t, s.People().Create(ctx, p))
	return p
}

func TestMigrationsAndIndexes(t *testing.T) {
	s, dbName := newStoreDB(t)

	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	db := client.Database(dbName)

	var rec []bson.M
	cur, err := db.Collection("schema_migrations").Find(ctx, bson.D{})
	require.NoError(t, err)
	require.NoError(t, cur.All(ctx, &rec))
	require.Len(t, rec, 2)

	// Opening again applies nothing new.
	s2, err := store.Open(ctx, mongoURI, store.Config{Database: dbName}, zap.NewNop())
	require.NoError(t, err)
	require.NoError(t, s2.Close())
	n, err := db.Collection("schema_migrations").CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)

	names, err := db.ListCollectionNames(ctx, bson.D{})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"accounts", "people", "passkeys", "sessions", "invites", "oauth_clients",
		"oauth_codes", "oauth_grants", "oauth_tokens", "modules", "account_modules", "person_erases", "module_alerts",
		"hub_settings", "person_setups", "tab_pins", "bundle_choices", "notify_devices", "notify_switches", "notify_items", "audit",
		"schema_migrations", "live_sessions", "tunnels", "workers", "worker_limits"}, names,
		"no legacy_keys in a new database")
	specs, err := db.Collection("person_setups").Indexes().ListSpecifications(ctx)
	require.NoError(t, err)
	var keys []string
	for _, sp := range specs {
		keys = append(keys, sp.Name)
	}
	assert.ElementsMatch(t, []string{"_id_", "account_id_1", "module_id_1", "person_id_1"}, keys)

	// TTL indexes: codes, tokens and sessions by expires_at, invites 7 days after it.
	wantTTL := map[string]int32{"oauth_codes": 0, "oauth_tokens": 0, "sessions": 0, "invites": 7 * 24 * 3600}
	for coll, want := range wantTTL {
		specs, err := db.Collection(coll).Indexes().ListSpecifications(ctx)
		require.NoError(t, err)
		var found bool
		for _, sp := range specs {
			if sp.ExpireAfterSeconds != nil {
				found = true
				assert.Equal(t, want, *sp.ExpireAfterSeconds, coll)
			}
		}
		assert.True(t, found, "no TTL index on %s", coll)
	}
	_ = s
}

func TestModules(t *testing.T) {
	s := newStore(t)
	now := ms()
	m := core.Module{ID: "school", Name: "School", Repo: "github.com/example/school-module", Path: "app", Commit: "abc",
		Version: "1.0.0", Manifest: []byte(`{"contract":1}`), State: core.ModuleRunning, Upstream: "http://fh-mod-school:8080",
		Visibility: core.Visibility{All: false, Accounts: []core.AccountID{"acc_a", "acc_b"}}, DeployedAt: now, UpdatedAt: now}
	require.NoError(t, s.Modules().Put(ctx, m))
	got, err := s.Modules().Get(ctx, m.ID)
	require.NoError(t, err)
	assert.Equal(t, m, got)

	m.State = core.ModuleStopped
	m.Visibility = core.Visibility{All: true}
	m.Tag = "v1.1.0" // a record without one (above) reads back without one
	require.NoError(t, s.Modules().Put(ctx, m), "Put replaces")
	got, _ = s.Modules().Get(ctx, m.ID)
	assert.Equal(t, m, got)

	k := core.Module{ID: "photos", Name: "K", State: core.ModuleRunning, DeployedAt: now, UpdatedAt: now}
	require.NoError(t, s.Modules().Put(ctx, k))
	list, err := s.Modules().List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, core.ModuleID("photos"), list[0].ID, "sorted by id")

	am := core.AccountModule{AccountID: "acc_a", ModuleID: "school", Enabled: true, Configured: false, UpdatedAt: now}
	require.NoError(t, s.Modules().SetAccountModule(ctx, am))
	am.Configured = true
	require.NoError(t, s.Modules().SetAccountModule(ctx, am), "SetAccountModule replaces")
	gam, err := s.Modules().GetAccountModule(ctx, "acc_a", "school")
	require.NoError(t, err)
	assert.Equal(t, am, gam)
	_, err = s.Modules().GetAccountModule(ctx, "acc_a", "photos")
	assert.ErrorIs(t, err, core.ErrNotFound)
	require.NoError(t, s.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_a", ModuleID: "photos", UpdatedAt: now}))
	ams, err := s.Modules().ListAccountModules(ctx, "acc_a")
	require.NoError(t, err)
	require.Len(t, ams, 2)
	assert.Equal(t, core.ModuleID("photos"), ams[0].ModuleID)

	require.NoError(t, s.Modules().Delete(ctx, "school"))
	assert.ErrorIs(t, s.Modules().Delete(ctx, "school"), core.ErrNotFound)
	_, err = s.Modules().Get(ctx, "school")
	assert.ErrorIs(t, err, core.ErrNotFound)
}

// The hub no longer uses legacy_keys, and nothing that runs by itself drops it. A database of an older hub
// keeps the collection and its rows across a start, a person's removal and an account's deletion; the operator drops
// it by hand.
func TestLegacyKeysAreLeftAsTheyAre(t *testing.T) {
	s, dbName := newStoreDB(t)
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	legacy := client.Database(dbName).Collection("legacy_keys")

	acc := seedAccount(t, s, "Family")
	owner := seedPerson(t, s, acc.ID, "Owner", false)
	member := seedPerson(t, s, acc.ID, "Member", false)
	_, err = legacy.InsertMany(ctx, []any{
		bson.D{{Key: "_id", Value: hash("k1")}, {Key: "module_id", Value: "photos"},
			{Key: "person_id", Value: string(member.ID)}, {Key: "label", Value: "Site"}},
		bson.D{{Key: "_id", Value: hash("k2")}, {Key: "module_id", Value: "school"},
			{Key: "person_id", Value: string(owner.ID)}, {Key: "label", Value: "Site"}},
	})
	require.NoError(t, err)
	count := func() int64 {
		n, err := legacy.CountDocuments(ctx, bson.D{})
		require.NoError(t, err)
		return n
	}

	again, err := store.Open(ctx, mongoURI, store.Config{Database: dbName}, zap.NewNop())
	require.NoError(t, err)
	require.NoError(t, again.Close())
	assert.EqualValues(t, 2, count(), "a start leaves it")
	require.NoError(t, s.People().Delete(ctx, member.ID))
	assert.EqualValues(t, 2, count(), "a person's removal leaves it")
	require.NoError(t, s.Accounts().Delete(ctx, acc.ID))
	assert.EqualValues(t, 2, count(), "an account's deletion leaves it")
}

// TestHubCollectionsJoinTheTransaction writes the hub's collections inside the gatekeeper's Tx: they commit and roll
// back with the gatekeeper's rows, and a nested Tx joins the outer one.
// TestPersonErases: deleting a person queues their erase in the same transaction (a failed transaction queues
// nothing); ListDue gives the unfinished due erases, oldest first; deleting the account drops its erases.
func TestPersonErases(t *testing.T) {
	s := newStore(t)
	acc := seedAccount(t, s, "A")
	p1 := seedPerson(t, s, acc.ID, "One", false)
	p2 := seedPerson(t, s, acc.ID, "Two", false)
	p3 := seedPerson(t, s, acc.ID, "Three", false)

	require.NoError(t, s.People().Delete(ctx, p1.ID))
	e, err := s.PersonErases().Get(ctx, p1.ID)
	require.NoError(t, err)
	assert.Equal(t, core.PersonErase{Person: p1.ID, Account: acc.ID, Reason: core.EraseRemoved,
		CreatedAt: e.CreatedAt}, e)
	assert.WithinDuration(t, time.Now(), e.CreatedAt, time.Minute)

	boom := errors.New("boom")
	err = s.Tx(ctx, func(ctx context.Context) error {
		require.NoError(t, s.People().Delete(ctx, p2.ID))
		return boom
	})
	require.ErrorIs(t, err, boom)
	_, err = s.PersonErases().Get(ctx, p2.ID)
	require.ErrorIs(t, err, core.ErrNotFound, "rolled back with the delete")
	_, err = s.People().Get(ctx, p2.ID)
	require.NoError(t, err)
	assert.ErrorIs(t, s.People().Delete(ctx, "per_nobody"), core.ErrNotFound)

	now := ms()
	fin := now.Add(-time.Hour)
	require.NoError(t, s.PersonErases().Put(ctx, core.PersonErase{Person: p3.ID, Account: acc.ID,
		Reason: core.EraseInactive, Done: []core.ModuleID{"a", "b"}, Attempts: 2, NextAt: now.Add(-time.Minute),
		LastError: "x", CreatedAt: now}))
	require.NoError(t, s.PersonErases().Put(ctx, core.PersonErase{Person: "per_later", Account: acc.ID,
		Reason: core.EraseRemoved, NextAt: now.Add(time.Hour), CreatedAt: now}))
	require.NoError(t, s.PersonErases().Put(ctx, core.PersonErase{Person: "per_done", Account: acc.ID,
		Reason: core.EraseInactive, CreatedAt: now, Finished: &fin}))
	due, err := s.PersonErases().ListDue(ctx, now, 10)
	require.NoError(t, err)
	require.Len(t, due, 2)
	assert.Equal(t, p1.ID, due[0].Person, "a zero NextAt is due first")
	assert.Equal(t, core.PersonErase{Person: p3.ID, Account: acc.ID, Reason: core.EraseInactive,
		Done: []core.ModuleID{"a", "b"}, Attempts: 2, NextAt: now.Add(-time.Minute), LastError: "x",
		CreatedAt: now}, due[1])
	due, err = s.PersonErases().ListDue(ctx, now, 1)
	require.NoError(t, err)
	assert.Len(t, due, 1)
	got, err := s.PersonErases().Get(ctx, "per_done")
	require.NoError(t, err)
	assert.Equal(t, fin, *got.Finished)

	require.NoError(t, s.PersonErases().Delete(ctx, "per_later"))
	require.NoError(t, s.PersonErases().Delete(ctx, "per_later"), "deleting twice is fine")

	require.NoError(t, s.Accounts().Delete(ctx, acc.ID))
	due, err = s.PersonErases().ListDue(ctx, now.Add(24*time.Hour), 10)
	require.NoError(t, err)
	assert.Empty(t, due, "the account's erases went with it")
}

// TestModuleAlerts: the alerts by (module, account) round-trip, list sorted, and go with their account and with their
// module; another account's and another module's stay.
func TestModuleAlerts(t *testing.T) {
	s := newStore(t)
	now := ms()
	gone, kept := seedAccount(t, s, "Gone"), seedAccount(t, s, "Kept")
	require.NoError(t, s.Modules().Put(ctx, core.Module{ID: "school", Name: "L", State: core.ModuleRunning,
		DeployedAt: now, UpdatedAt: now}))
	rec := now.Add(time.Minute)
	want := []core.ModuleAlert{
		{Module: "photos", Account: kept.ID, DownSince: now},
		{Module: "school", DownSince: now, NotifiedDown: true},
		{Module: "school", Account: gone.ID, DownSince: now, NotifiedDown: true, RecoveredAt: &rec},
		{Module: "school", Account: kept.ID, DownSince: now.Add(-time.Hour)},
	}
	for _, a := range want {
		require.NoError(t, s.ModuleAlerts().Put(ctx, a))
	}
	if gone.ID > kept.ID { // the ids are random: the list is sorted by module, then account
		want[2], want[3] = want[3], want[2]
	}
	got, err := s.ModuleAlerts().List(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, got, "sorted by module, then account")

	for i := range want {
		want[i].NotifiedDown = true
		require.NoError(t, s.ModuleAlerts().Put(ctx, want[i]), "Put replaces")
	}
	got, _ = s.ModuleAlerts().List(ctx)
	assert.Equal(t, want, got)

	require.NoError(t, s.Accounts().Delete(ctx, gone.ID))
	got, _ = s.ModuleAlerts().List(ctx)
	left := []core.ModuleAlert{want[0], want[1], want[2]}
	if want[2].Account == gone.ID {
		left[2] = want[3]
	}
	assert.Equal(t, left, got, "the account's alerts went with it")

	require.NoError(t, s.Modules().Delete(ctx, "school"))
	got, _ = s.ModuleAlerts().List(ctx)
	assert.Equal(t, []core.ModuleAlert{want[0]}, got, "the module's alerts went with it")

	require.NoError(t, s.ModuleAlerts().Delete(ctx, "photos", kept.ID))
	require.NoError(t, s.ModuleAlerts().Delete(ctx, "photos", kept.ID), "deleting twice is fine")
	got, _ = s.ModuleAlerts().List(ctx)
	assert.Empty(t, got)
}

// TestTelegramSettings: none until saved, then the saved ones, replaced by the next.
func TestTelegramSettings(t *testing.T) {
	s := newStore(t)
	_, err := s.Settings().Telegram(ctx)
	require.ErrorIs(t, err, core.ErrNotFound)
	tg := core.TelegramSettings{BotToken: "123:abc", ChatID: "-100", UpdatedAt: ms()}
	require.NoError(t, s.Settings().PutTelegram(ctx, tg))
	got, err := s.Settings().Telegram(ctx)
	require.NoError(t, err)
	assert.Equal(t, tg, got)
	tg.ChatID = "42"
	require.NoError(t, s.Settings().PutTelegram(ctx, tg))
	got, _ = s.Settings().Telegram(ctx)
	assert.Equal(t, tg, got)
}

// telegramV110 is the Telegram document as a hub before v1.2.0 decodes it.
type telegramV110 struct {
	ID        string    `bson:"_id"`
	BotToken  string    `bson:"bot_token"`
	ChatID    string    `bson:"chat_id"`
	UpdatedAt time.Time `bson:"updated_at"`
}

// rawTelegram returns the Telegram document of database db as stored.
func rawTelegram(t *testing.T, db string) bson.M {
	t.Helper()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	var doc bson.M
	require.NoError(t, client.Database(db).Collection("hub_settings").FindOne(ctx, bson.D{{Key: "_id", Value: "telegram"}}).Decode(&doc))
	return doc
}

// reopen opens another store on database db with the settings key of bytes b (0: none).
func reopen(t *testing.T, db string, b byte) *store.Store {
	t.Helper()
	var opts []store.Option
	if b != 0 {
		opts = append(opts, store.WithSettingsKey(testSettingsKey(t, b)))
	}
	s, err := store.Open(ctx, mongoURI, store.Config{Database: db}, zap.NewNop(), opts...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

const botToken = "123456:AAtest-token_value"

// TestTelegramTokenIsSealed: the bot token is stored sealed only, and a hub before v1.2.0 reads the document
// as one without a token, its chat id intact.
func TestTelegramTokenIsSealed(t *testing.T) {
	s, db := newStoreDB(t)
	tg := core.TelegramSettings{BotToken: botToken, ChatID: "-100", UpdatedAt: ms()}
	require.NoError(t, s.Settings().PutTelegram(ctx, tg))
	got, err := s.Settings().Telegram(ctx)
	require.NoError(t, err)
	assert.Equal(t, tg, got)

	raw := rawTelegram(t, db)
	assert.Empty(t, raw["bot_token"])
	sealed, _ := raw["bot_token_sealed"].(string)
	assert.True(t, strings.HasPrefix(sealed, "v1."), "sealed: %q", sealed)
	for k, v := range raw {
		assert.NotContains(t, fmt.Sprint(v), "AAtest", "field %s", k)
	}

	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	var old telegramV110
	require.NoError(t, client.Database(db).Collection("hub_settings").FindOne(ctx, bson.D{{Key: "_id", Value: "telegram"}}).Decode(&old))
	assert.Empty(t, old.BotToken, "no token for an older hub")
	assert.Equal(t, "-100", old.ChatID)
	assert.True(t, tg.UpdatedAt.Equal(old.UpdatedAt))

	tg.BotToken = ""
	require.NoError(t, s.Settings().PutTelegram(ctx, tg))
	assert.NotContains(t, rawTelegram(t, db), "bot_token_sealed", "a cleared token leaves nothing sealed")
}

// TestPlainTokenIsSealedOnStart: a plain token of a hub before v1.2.0 reads as it is, and the next start with the
// settings key seals it; a store without a key writes no token.
func TestPlainTokenIsSealedOnStart(t *testing.T) {
	_, db := newStoreDB(t)
	at := ms()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	_, err = client.Database(db).Collection("hub_settings").InsertOne(ctx,
		telegramV110{ID: "telegram", BotToken: botToken, ChatID: "-100", UpdatedAt: at})
	require.NoError(t, err)

	keyless := reopen(t, db, 0)
	got, err := keyless.Settings().Telegram(ctx)
	require.NoError(t, err)
	assert.Equal(t, botToken, got.BotToken, "a plain token reads as it is")
	require.Error(t, keyless.Settings().PutTelegram(ctx, got), "no key, no token written")
	assert.Equal(t, botToken, rawTelegram(t, db)["bot_token"], "nothing changed")

	s := reopen(t, db, 7)
	raw := rawTelegram(t, db)
	assert.Empty(t, raw["bot_token"])
	sealed, _ := raw["bot_token_sealed"].(string)
	require.True(t, strings.HasPrefix(sealed, "v1."), "sealed: %q", sealed)
	got, err = s.Settings().Telegram(ctx)
	require.NoError(t, err)
	assert.Equal(t, core.TelegramSettings{BotToken: botToken, ChatID: "-100", UpdatedAt: at}, got)

	reopen(t, db, 7)
	assert.Equal(t, sealed, rawTelegram(t, db)["bot_token_sealed"], "a sealed token is left as it is")
}

// TestUnreadableTokenReadsAsUnset: a token sealed with a key the hub no longer has reads as not set, so the
// superadmin can enter it again; the chat id stays.
func TestUnreadableTokenReadsAsUnset(t *testing.T) {
	s, db := newStoreDB(t)
	require.NoError(t, s.Settings().PutTelegram(ctx, core.TelegramSettings{BotToken: botToken, ChatID: "-100", UpdatedAt: ms()}))
	other := reopen(t, db, 9)
	got, err := other.Settings().Telegram(ctx)
	require.NoError(t, err)
	assert.Empty(t, got.BotToken)
	assert.Equal(t, "-100", got.ChatID)
	got.BotToken = "654321:BBnew"
	require.NoError(t, other.Settings().PutTelegram(ctx, got))
	got, err = other.Settings().Telegram(ctx)
	require.NoError(t, err)
	assert.Equal(t, "654321:BBnew", got.BotToken)
}

// TestAlertSettings: none until saved, then the saved list, replaced by the next (an empty one too); the Telegram
// document beside it is not touched.
func TestAlertSettings(t *testing.T) {
	s := newStore(t)
	_, err := s.Settings().Alerts(ctx)
	require.ErrorIs(t, err, core.ErrNotFound)
	tg := core.TelegramSettings{BotToken: "123:abc", ChatID: "-100", UpdatedAt: ms()}
	require.NoError(t, s.Settings().PutTelegram(ctx, tg))

	a := core.AlertSettings{Watched: []core.ModuleID{"diary", "notes"}, UpdatedAt: ms()}
	require.NoError(t, s.Settings().PutAlerts(ctx, a))
	got, err := s.Settings().Alerts(ctx)
	require.NoError(t, err)
	assert.Equal(t, a, got)

	a.Watched = []core.ModuleID{}
	require.NoError(t, s.Settings().PutAlerts(ctx, a))
	got, _ = s.Settings().Alerts(ctx)
	assert.Equal(t, a, got)
	gotTg, _ := s.Settings().Telegram(ctx)
	assert.Equal(t, tg, gotTg)
}

func TestHubCollectionsJoinTheTransaction(t *testing.T) {
	s := newStore(t)
	now := ms()
	boom := errors.New("boom")
	err := s.Tx(ctx, func(ctx context.Context) error {
		if err := s.Accounts().Create(ctx, core.Account{ID: "acc_gone", Name: "Rolled back", CreatedAt: now}); err != nil {
			return err
		}
		if err := s.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: "acc_gone", ModuleID: "school",
			Enabled: true, UpdatedAt: now}); err != nil {
			return err
		}
		if err := s.PersonErases().Put(ctx, core.PersonErase{Person: "per_rolled", Account: "acc_gone",
			Reason: core.EraseRemoved, CreatedAt: now}); err != nil {
			return err
		}
		return boom
	})
	require.ErrorIs(t, err, boom)
	_, err = s.Accounts().Get(ctx, "acc_gone")
	assert.ErrorIs(t, err, core.ErrNotFound, "the gatekeeper's row rolled back")
	_, err = s.Modules().GetAccountModule(ctx, "acc_gone", "school")
	assert.ErrorIs(t, err, core.ErrNotFound, "the switch rolled back with it")
	_, err = s.PersonErases().Get(ctx, "per_rolled")
	assert.ErrorIs(t, err, core.ErrNotFound, "the person erase rolled back with it")

	require.NoError(t, s.Tx(ctx, func(ctx context.Context) error {
		a := core.Account{ID: "acc_tx", Name: "Committed", CreatedAt: now}
		if err := s.Accounts().Create(ctx, a); err != nil {
			return err
		}
		return s.Tx(ctx, func(ctx context.Context) error { // nested: joins the outer one
			return s.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: a.ID, ModuleID: "school",
				Enabled: true, UpdatedAt: now})
		})
	}))
	_, err = s.Modules().GetAccountModule(ctx, "acc_tx", "school")
	assert.NoError(t, err)

	err = s.Tx(ctx, func(ctx context.Context) error {
		if err := s.Modules().DeleteAccountModule(ctx, "acc_tx", "school"); err != nil {
			return err
		}
		return boom
	})
	require.ErrorIs(t, err, boom)
	_, err = s.Modules().GetAccountModule(ctx, "acc_tx", "school")
	assert.NoError(t, err, "the delete rolled back")
}

// TestDeleteCascades builds two accounts with everything attached and checks that deleting one removes all of its
// rows and none of the other's.
func TestDeleteCascades(t *testing.T) {
	s := newStore(t)
	now := ms()

	type fixture struct {
		acc    core.Account
		person core.Person
		grant  core.GrantID
		hash   []byte
	}
	build := func(name string) fixture {
		acc := seedAccount(t, s, name)
		p := seedPerson(t, s, acc.ID, name+" owner", false)
		require.NoError(t, s.Passkeys().Add(ctx, core.Passkey{ID: core.NewID(core.PrefixPasskey), PersonID: p.ID,
			CredentialID: []byte(name), CreatedAt: now}))
		require.NoError(t, s.Sessions().Create(ctx, core.Session{IDHash: hash("sess" + name), PersonID: p.ID, CreatedAt: now,
			LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}))
		require.NoError(t, s.Invites().Create(ctx, core.Invite{ID: "inv_" + name, TokenHash: hash("inv" + name),
			Kind: core.InviteMember, AccountID: acc.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}))
		g := core.Grant{ID: core.GrantID("grt_" + name), PersonID: p.ID, AccountID: acc.ID, ClientID: "cli_a", ResourceID: "school", CreatedAt: now}
		require.NoError(t, s.OAuth().PutGrant(ctx, g))
		require.NoError(t, s.OAuth().PutToken(ctx, core.Token{Hash: hash("tok" + name), GrantID: g.ID, Kind: core.TokenAccess,
			Family: "f" + name, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}))
		require.NoError(t, s.OAuth().PutCode(ctx, core.AuthCode{CodeHash: hash("code" + name), GrantID: g.ID, ClientID: "cli_a",
			CreatedAt: now, ExpiresAt: now.Add(time.Hour)}))
		require.NoError(t, s.Modules().SetAccountModule(ctx, core.AccountModule{AccountID: acc.ID, ModuleID: "school", Enabled: true, UpdatedAt: now}))
		require.NoError(t, s.Audit().Append(ctx, core.AuditEntry{At: now, AccountID: acc.ID, Actor: p.ID, Action: "test.seed"}))
		return fixture{acc: acc, person: p, grant: g.ID, hash: hash(name)}
	}
	doomed, kept := build("Doomed"), build("Kept")
	require.NoError(t, s.Modules().Put(ctx, core.Module{ID: "school", Name: "L", State: core.ModuleRunning, DeployedAt: now, UpdatedAt: now,
		Visibility: core.Visibility{Accounts: []core.AccountID{doomed.acc.ID, kept.acc.ID}}}))

	// present reports whether any row of the fixture's account is left.
	present := func(name string, f fixture) map[string]bool {
		has := func(err error) bool { return !errors.Is(err, core.ErrNotFound) && assert.NoError(t, err) }
		out := map[string]bool{}
		_, err := s.Accounts().Get(ctx, f.acc.ID)
		out["account"] = has(err)
		_, err = s.People().Get(ctx, f.person.ID)
		out["person"] = has(err)
		pk, err := s.Passkeys().ListByPerson(ctx, f.person.ID)
		require.NoError(t, err)
		out["passkey"] = len(pk) > 0
		_, err = s.Sessions().Get(ctx, hash("sess"+name))
		out["session"] = has(err)
		inv, err := s.Invites().ListByAccount(ctx, f.acc.ID)
		require.NoError(t, err)
		out["invite"] = len(inv) > 0
		_, err = s.OAuth().GetGrant(ctx, f.grant)
		out["grant"] = has(err)
		_, err = s.OAuth().GetToken(ctx, hash("tok"+name))
		out["token"] = has(err)
		_, err = s.OAuth().ConsumeCode(ctx, hash("code"+name), now) // consuming is fine at the end of the test
		out["code"] = has(err)
		_, err = s.Modules().GetAccountModule(ctx, f.acc.ID, "school")
		out["switch"] = has(err)
		return out
	}
	for k, v := range present("Doomed", doomed) {
		require.True(t, v, "fixture %s", k)
	}

	require.NoError(t, s.Accounts().Delete(ctx, doomed.acc.ID))
	for k, v := range present("Doomed", doomed) {
		assert.False(t, v, "%s of the deleted account must be gone", k)
	}
	audit, err := s.Audit().ListByAccount(ctx, doomed.acc.ID, "", 10)
	require.NoError(t, err)
	assert.Len(t, audit, 1, "audit entries stay")
	mod, err := s.Modules().Get(ctx, "school")
	require.NoError(t, err)
	assert.Equal(t, []core.AccountID{kept.acc.ID}, mod.Visibility.Accounts, "the account leaves the visibility list")

	for k, v := range present("Kept", kept) {
		assert.True(t, v, "%s of the other account must stay", k)
	}

	// Deleting one person removes only their own rows.
	second := seedPerson(t, s, kept.acc.ID, "Second", false)
	require.NoError(t, s.Passkeys().Add(ctx, core.Passkey{ID: core.NewID(core.PrefixPasskey), PersonID: second.ID, CredentialID: []byte("second"), CreatedAt: now}))
	sg := core.Grant{ID: "grt_second", PersonID: second.ID, AccountID: kept.acc.ID, ClientID: "cli_b", ResourceID: "school", CreatedAt: now}
	require.NoError(t, s.OAuth().PutGrant(ctx, sg))
	require.NoError(t, s.OAuth().PutToken(ctx, core.Token{Hash: hash("tok-second"), GrantID: sg.ID, Kind: core.TokenRefresh, Family: "fs", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}))
	require.NoError(t, s.People().Delete(ctx, second.ID))
	_, err = s.OAuth().GetGrant(ctx, sg.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)
	_, err = s.OAuth().GetToken(ctx, hash("tok-second"))
	assert.ErrorIs(t, err, core.ErrNotFound)
	pk, _ := s.Passkeys().ListByPerson(ctx, second.ID)
	assert.Empty(t, pk)
	_, err = s.People().Get(ctx, kept.person.ID)
	assert.NoError(t, err, "the other person stays")
	_, err = s.OAuth().GetGrant(ctx, kept.grant)
	assert.NoError(t, err)
}

// TestFxModule starts the store through its Fx module from a URI file.
func TestFxModule(t *testing.T) {
	uriFile := filepath.Join(t.TempDir(), "mongo-uri")
	require.NoError(t, os.WriteFile(uriFile, []byte(mongoURI+"\n"), 0o600))

	var s core.Store
	app := fxtest.New(t,
		fx.Supply(store.Config{URIFile: uriFile, Database: "t_fx_" + core.NewID("x")}, zap.NewNop(), testSettingsKey(t, 1)),
		store.Module,
		fx.Populate(&s),
	)
	app.RequireStart()
	a := core.Account{ID: "acc_fx", Name: "Fx", CreatedAt: ms()}
	require.NoError(t, s.Accounts().Create(ctx, a))
	app.RequireStop()
}

// TestPersonSetups: the records of connected personal setups, by (account, module, person); deleting a person or an
// account takes theirs along, in the delete's transaction; DeleteModule drops a module's.
func TestPersonSetups(t *testing.T) {
	s := newStore(t)
	acc, other := seedAccount(t, s, "A"), seedAccount(t, s, "B")
	p1, p2 := seedPerson(t, s, acc.ID, "One", false), seedPerson(t, s, acc.ID, "Two", false)
	p3 := seedPerson(t, s, other.ID, "Three", false)
	put := func(a core.AccountID, m core.ModuleID, p core.PersonID) {
		require.NoError(t, s.PersonSetups().Put(ctx, core.PersonSetup{Account: a, Module: m, Person: p,
			UpdatedAt: ms()}))
	}
	put(acc.ID, "notes", p1.ID)
	put(acc.ID, "notes", p1.ID) // replaces
	put(acc.ID, "photos", p1.ID)
	put(acc.ID, "notes", p2.ID)
	put(other.ID, "notes", p3.ID)

	has, err := s.PersonSetups().Has(ctx, acc.ID, "notes", p1.ID)
	require.NoError(t, err)
	assert.True(t, has)
	has, err = s.PersonSetups().Has(ctx, other.ID, "notes", p1.ID)
	require.NoError(t, err)
	assert.False(t, has, "another account's")
	mods, err := s.PersonSetups().ListByPerson(ctx, acc.ID, p1.ID)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"notes", "photos"}, mods)

	require.NoError(t, s.PersonSetups().Delete(ctx, acc.ID, "photos", p1.ID))
	require.NoError(t, s.PersonSetups().Delete(ctx, acc.ID, "photos", p1.ID), "a missing one is no error")
	mods, err = s.PersonSetups().ListByPerson(ctx, acc.ID, p1.ID)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"notes"}, mods)

	require.NoError(t, s.People().Delete(ctx, p2.ID))
	has, err = s.PersonSetups().Has(ctx, acc.ID, "notes", p2.ID)
	require.NoError(t, err)
	assert.False(t, has, "gone with the person")

	put(acc.ID, "drafts", p1.ID)
	require.NoError(t, s.PersonSetups().DeleteModule(ctx, "drafts"))
	mods, err = s.PersonSetups().ListByPerson(ctx, acc.ID, p1.ID)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"notes"}, mods)

	require.NoError(t, s.Accounts().Delete(ctx, acc.ID))
	mods, err = s.PersonSetups().ListByPerson(ctx, acc.ID, p1.ID)
	require.NoError(t, err)
	assert.Empty(t, mods, "gone with the account")
	has, err = s.PersonSetups().Has(ctx, other.ID, "notes", p3.ID)
	require.NoError(t, err)
	assert.True(t, has, "another account's stays")
}

// TestTabPins: a person's pinned tabs, by (account, person, module); only pinned ones are stored; deleting a person or
// an account takes theirs along; DeleteModule drops a module's.
func TestTabPins(t *testing.T) {
	s := newStore(t)
	acc, other := seedAccount(t, s, "A"), seedAccount(t, s, "B")
	p1, p2 := seedPerson(t, s, acc.ID, "One", false), seedPerson(t, s, acc.ID, "Two", false)
	p3 := seedPerson(t, s, other.ID, "Three", false)
	pins := s.TabPins()
	set := func(a core.AccountID, p core.PersonID, m core.ModuleID, on bool) {
		require.NoError(t, pins.Set(ctx, a, p, m, on))
	}
	pinned := func(a core.AccountID, p core.PersonID) []core.ModuleID {
		got, err := pins.Pinned(ctx, a, p)
		require.NoError(t, err)
		return got
	}
	assert.Empty(t, pinned(acc.ID, p1.ID), "never set is off")

	set(acc.ID, p1.ID, "photos", true)
	set(acc.ID, p1.ID, "notes", true)
	set(acc.ID, p1.ID, "notes", true) // again: still one
	set(acc.ID, p2.ID, "notes", true)
	set(other.ID, p3.ID, "notes", true)
	assert.Equal(t, []core.ModuleID{"notes", "photos"}, pinned(acc.ID, p1.ID))
	assert.Equal(t, []core.ModuleID{"notes"}, pinned(acc.ID, p2.ID), "a pin is the person's own")

	set(acc.ID, p1.ID, "photos", false)
	set(acc.ID, p1.ID, "photos", false) // off again: no error
	assert.Equal(t, []core.ModuleID{"notes"}, pinned(acc.ID, p1.ID))

	require.NoError(t, pins.DeleteModule(ctx, "notes"))
	assert.Empty(t, pinned(acc.ID, p1.ID))
	assert.Empty(t, pinned(other.ID, p3.ID))

	set(acc.ID, p1.ID, "notes", true)
	set(acc.ID, p2.ID, "notes", true)
	set(other.ID, p3.ID, "notes", true)
	require.NoError(t, s.People().Delete(ctx, p2.ID))
	assert.Empty(t, pinned(acc.ID, p2.ID), "gone with the person")
	assert.Equal(t, []core.ModuleID{"notes"}, pinned(acc.ID, p1.ID), "the other person's stay")

	require.NoError(t, s.Accounts().Delete(ctx, acc.ID))
	assert.Empty(t, pinned(acc.ID, p1.ID), "gone with the account")
	assert.Equal(t, []core.ModuleID{"notes"}, pinned(other.ID, p3.ID), "another account's stays")
}

// TestBundleChoices: a person's bundle choice by (account, person), ids sorted and without duplicates; deleting a
// person or an account takes theirs along; DeleteModule pulls a module from every choice.
func TestBundleChoices(t *testing.T) {
	s, dbName := newStoreDB(t)
	acc, other := seedAccount(t, s, "A"), seedAccount(t, s, "B")
	p1, p2 := seedPerson(t, s, acc.ID, "One", false), seedPerson(t, s, acc.ID, "Two", false)
	p3 := seedPerson(t, s, other.ID, "Three", false)
	bundles := s.Bundles()
	at := time.Date(2026, 12, 21, 12, 0, 0, 123_000_000, time.UTC)
	get := func(a core.AccountID, p core.PersonID) (core.BundleChoice, bool) {
		c, ok, err := bundles.Get(ctx, a, p)
		require.NoError(t, err)
		return c, ok
	}
	put := func(a core.AccountID, p core.PersonID, c core.BundleChoice) {
		require.NoError(t, bundles.Put(ctx, a, p, c))
	}

	_, ok := get(acc.ID, p1.ID)
	assert.False(t, ok, "never chose")

	put(acc.ID, p1.ID, core.BundleChoice{Modules: []core.ModuleID{"photos", "notes", "notes"},
		Seen: []core.ModuleID{"photos", "notes", "calendar"}, UpdatedAt: at})
	c, ok := get(acc.ID, p1.ID)
	require.True(t, ok)
	assert.Equal(t, []core.ModuleID{"notes", "photos"}, c.Modules, "sorted, no duplicates")
	assert.Equal(t, []core.ModuleID{"calendar", "notes", "photos"}, c.Seen)
	assert.True(t, at.Equal(c.UpdatedAt))

	put(acc.ID, p1.ID, core.BundleChoice{Modules: []core.ModuleID{"notes"}, Seen: []core.ModuleID{"notes"}, UpdatedAt: at})
	c, _ = get(acc.ID, p1.ID)
	assert.Equal(t, []core.ModuleID{"notes"}, c.Modules, "Put replaces")
	put(acc.ID, p1.ID, core.BundleChoice{UpdatedAt: at})
	c, ok = get(acc.ID, p1.ID)
	require.True(t, ok, "an empty choice is a choice")
	assert.NotNil(t, c.Modules)
	assert.Empty(t, c.Modules)

	// One document per person: the unique index on (account, person) is made.
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	specs, err := client.Database(dbName).Collection("bundle_choices").Indexes().ListSpecifications(ctx)
	require.NoError(t, err)
	var unique bool
	for _, sp := range specs {
		unique = unique || sp.Name == "account_id_1_person_id_1" && sp.Unique != nil && *sp.Unique
	}
	assert.True(t, unique, "unique index on (account_id, person_id)")

	put(acc.ID, p1.ID, core.BundleChoice{Modules: []core.ModuleID{"notes", "photos"}, Seen: []core.ModuleID{"notes", "photos"}})
	put(acc.ID, p2.ID, core.BundleChoice{Modules: []core.ModuleID{"notes"}, Seen: []core.ModuleID{"calendar", "notes"}})
	put(other.ID, p3.ID, core.BundleChoice{Modules: []core.ModuleID{"notes"}, Seen: []core.ModuleID{"notes"}})
	require.NoError(t, bundles.DeleteModule(ctx, "notes"))
	require.NoError(t, bundles.DeleteModule(ctx, "never-there"))
	c, _ = get(acc.ID, p1.ID)
	assert.Equal(t, []core.ModuleID{"photos"}, c.Modules)
	assert.Equal(t, []core.ModuleID{"photos"}, c.Seen)
	c, ok = get(acc.ID, p2.ID)
	require.True(t, ok, "the choice stays, with the module pulled")
	assert.Empty(t, c.Modules)
	assert.Equal(t, []core.ModuleID{"calendar"}, c.Seen)
	c, _ = get(other.ID, p3.ID)
	assert.Empty(t, c.Modules)

	put(acc.ID, p2.ID, core.BundleChoice{Modules: []core.ModuleID{"photos"}})
	put(other.ID, p3.ID, core.BundleChoice{Modules: []core.ModuleID{"photos"}})
	require.NoError(t, s.People().Delete(ctx, p2.ID))
	_, ok = get(acc.ID, p2.ID)
	assert.False(t, ok, "gone with the person")
	_, ok = get(acc.ID, p1.ID)
	assert.True(t, ok, "the other person's stays")

	require.NoError(t, s.Accounts().Delete(ctx, acc.ID))
	_, ok = get(acc.ID, p1.ID)
	assert.False(t, ok, "gone with the account")
	c, ok = get(other.ID, p3.ID)
	require.True(t, ok, "another account's stays")
	assert.Equal(t, []core.ModuleID{"photos"}, c.Modules)
}
