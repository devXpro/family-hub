//go:build integration

package store_test

import (
	"crypto/sha256"
	"encoding/base64"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/store"
	"github.com/devXpro/family-hub/internal/tunnels"
)

// wgKey is a made-up WireGuard key of the tests.
func wgKey(seed string) string {
	sum := sha256.Sum256([]byte("store tunnels test key " + seed))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func testProfile() tunnels.Profile {
	return tunnels.Profile{PrivateKey: wgKey("private"), Address: netip.MustParsePrefix("10.66.0.2/32"), MTU: 1420,
		PeerKey: wgKey("peer"), PresharedKey: wgKey("psk"), EndpointHost: "vpn.example.net", EndpointPort: 51820,
		Keepalive: 25}
}

// rawTunnel is a tunnel's document as Mongo keeps it.
func rawTunnel(t *testing.T, db, key string) bson.M {
	t.Helper()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	var doc bson.M
	require.NoError(t, client.Database(db).Collection("tunnels").FindOne(ctx, bson.D{{Key: "_id", Value: key}}).
		Decode(&doc))
	return doc
}

func TestTunnels(t *testing.T) {
	s, db := newStoreDB(t)
	ts := s.TunnelStore()
	_, err := ts.Tunnel(ctx, tunnels.HubKey)
	require.ErrorIs(t, err, core.ErrNotFound)

	p := testProfile()
	warnings := []tunnels.Problem{{Code: tunnels.CodeDNSIgnored, Line: 4, Message: "DNS is not used", Warning: true}}
	f := tunnels.FactsOf(p, warnings)
	at := ms()
	by := core.PersonID("per_superadminaaaaaaa")
	require.NoError(t, ts.SetProfile(ctx, tunnels.HubKey, "", p, f, tunnels.Change{By: by, At: at}))
	rec, err := ts.Tunnel(ctx, tunnels.HubKey)
	require.NoError(t, err)
	require.NotNil(t, rec.Profile)
	assert.Equal(t, p, *rec.Profile, "the profile opens back")
	assert.Equal(t, &f, rec.Facts)
	assert.False(t, rec.Unreadable)
	assert.Equal(t, at, rec.ProfileAt)
	assert.Equal(t, by, rec.UpdatedBy)
	assert.Empty(t, rec.Account)
	assert.Equal(t, []tunnels.Event{{Kind: tunnels.EventProfile, At: at}}, rec.Events)

	// The keys are kept sealed only: not in the document, in any form.
	doc := rawTunnel(t, db, tunnels.HubKey)
	all := strings.ToLower(bsonString(t, doc))
	for _, secret := range []string{p.PrivateKey, p.PresharedKey} {
		assert.NotContains(t, all, strings.ToLower(secret))
		raw, _ := base64.StdEncoding.DecodeString(secret)
		assert.NotContains(t, all, strings.ToLower(base64.RawURLEncoding.EncodeToString(raw)))
	}
	assert.Contains(t, doc, "profile_sealed")
	assert.NotContains(t, doc, "account_id", "the hub's tunnel has no account")

	// A profile that breaks a rule is not kept, and the one before stays.
	for _, bad := range []func(*tunnels.Profile){
		func(b *tunnels.Profile) { b.PeerKey = "not a key" },
		func(b *tunnels.Profile) { b.PrivateKey = "" },
		func(b *tunnels.Profile) { b.Address = netip.MustParsePrefix("fd00::2/128") },
		func(b *tunnels.Profile) { b.EndpointPort = 0 },
	} {
		b := testProfile()
		bad(&b)
		require.Error(t, ts.SetProfile(ctx, tunnels.HubKey, "", b, tunnels.FactsOf(b, nil),
			tunnels.Change{By: by, At: ms()}))
	}
	rec, err = ts.Tunnel(ctx, tunnels.HubKey)
	require.NoError(t, err)
	assert.Equal(t, p, *rec.Profile)
	assert.Len(t, rec.Events, 1)

	// Switches and rows are targeted writes: the profile stays.
	require.NoError(t, ts.SetSwitches(ctx, tunnels.HubKey, "", true, tunnels.Change{By: by, At: ms()}))
	off := false
	require.NoError(t, ts.SetModule(ctx, tunnels.HubKey, "", tunnels.ModuleRow{ID: "portal", On: true, KillSwitch: &off},
		tunnels.Change{By: by, At: ms()}))
	require.NoError(t, ts.SetModule(ctx, tunnels.HubKey, "", tunnels.ModuleRow{ID: "school", On: true},
		tunnels.Change{By: by, At: ms()}))
	rec, err = ts.Tunnel(ctx, tunnels.HubKey)
	require.NoError(t, err)
	assert.True(t, rec.KillSwitch)
	assert.Equal(t, p, *rec.Profile)
	assert.Equal(t, map[core.ModuleID]tunnels.ModuleRow{"portal": {ID: "portal", On: true, KillSwitch: &off},
		"school": {ID: "school", On: true}}, rec.Modules)
	require.NoError(t, ts.SetModule(ctx, tunnels.HubKey, "", tunnels.ModuleRow{ID: "school"},
		tunnels.Change{By: by, At: ms()}))
	rec, _ = ts.Tunnel(ctx, tunnels.HubKey)
	assert.NotContains(t, rec.Modules, core.ModuleID("school"), "a row that says nothing goes")
	require.NoError(t, ts.SetModule(ctx, "acc:acc_nobodyaaaaaaaaaa", "acc_nobodyaaaaaaaaaa",
		tunnels.ModuleRow{ID: "school"}, tunnels.Change{By: by, At: ms()}))
	_, err = ts.Tunnel(ctx, "acc:acc_nobodyaaaaaaaaaa")
	assert.ErrorIs(t, err, core.ErrNotFound, "an empty row makes no tunnel")

	// A module whose data is wiped leaves every tunnel (core.Store's part, which internal/modules calls).
	require.NoError(t, ts.SetModule(ctx, tunnels.HubKey, "", tunnels.ModuleRow{ID: "school", On: true},
		tunnels.Change{By: by, At: ms()}))
	require.NoError(t, s.Tunnels().DeleteModule(ctx, "school"))
	require.NoError(t, s.Tunnels().DeleteModule(ctx, "nothing"))
	rec, _ = ts.Tunnel(ctx, tunnels.HubKey)
	assert.Equal(t, map[core.ModuleID]tunnels.ModuleRow{"portal": {ID: "portal", On: true, KillSwitch: &off}},
		rec.Modules)

	// The incident: set, read back, cleared; the events keep the last 20; a tunnel that is gone is not made again.
	since, alerted := ms().Add(-3*time.Minute), tunnels.AlertCount{Day: "2026-12-21", Sent: 2}
	inc := tunnels.Incident{Since: since, Blocked: true, Notified: true, Muted: true}
	require.NoError(t, ts.SetIncident(ctx, tunnels.HubKey, &inc, &alerted,
		&tunnels.Event{Kind: tunnels.EventDownBlocked, At: since}))
	rec, _ = ts.Tunnel(ctx, tunnels.HubKey)
	assert.Equal(t, &inc, rec.Incident)
	assert.Equal(t, alerted, rec.Alerts)
	for i := range 25 {
		require.NoError(t, ts.SetIncident(ctx, tunnels.HubKey, nil, nil,
			&tunnels.Event{Kind: tunnels.EventRestored, At: since.Add(time.Duration(i) * time.Second)}))
	}
	rec, _ = ts.Tunnel(ctx, tunnels.HubKey)
	assert.Nil(t, rec.Incident)
	require.Len(t, rec.Events, tunnels.MaxEvents)
	assert.Equal(t, since.Add(24*time.Second), rec.Events[tunnels.MaxEvents-1].At, "the newest last")
	assert.Equal(t, alerted, rec.Alerts, "an incident cleared keeps the count of the day")
	err = ts.SetIncident(ctx, "acc:acc_goneaaaaaaaaaaaa", &inc, nil, nil)
	require.ErrorIs(t, err, core.ErrNotFound)
	_, err = ts.Tunnel(ctx, "acc:acc_goneaaaaaaaaaaaa")
	assert.ErrorIs(t, err, core.ErrNotFound)

	// The last exit check: kept, read back, replaced; a tunnel that is gone is not made again.
	check := tunnels.Check{OK: true, ExitIP: "203.0.113.7", Country: "PL", Colo: "WAW", At: ms()}
	require.NoError(t, ts.SetCheck(ctx, tunnels.HubKey, check))
	rec, _ = ts.Tunnel(ctx, tunnels.HubKey)
	assert.Equal(t, &check, rec.Check)
	failed := tunnels.Check{Error: "the check through the tunnel failed", At: ms()}
	require.NoError(t, ts.SetCheck(ctx, tunnels.HubKey, failed))
	rec, _ = ts.Tunnel(ctx, tunnels.HubKey)
	assert.Equal(t, &failed, rec.Check)
	require.ErrorIs(t, ts.SetCheck(ctx, "acc:acc_goneaaaaaaaaaaaa", check), core.ErrNotFound)
	_, err = ts.Tunnel(ctx, "acc:acc_goneaaaaaaaaaaaa")
	assert.ErrorIs(t, err, core.ErrNotFound)

	// A new profile clears the incident and the last check.
	require.NoError(t, ts.SetIncident(ctx, tunnels.HubKey, &inc, nil, nil))
	require.NoError(t, ts.SetProfile(ctx, tunnels.HubKey, "", p, f, tunnels.Change{By: by, At: ms()}))
	rec, _ = ts.Tunnel(ctx, tunnels.HubKey)
	assert.Nil(t, rec.Incident)
	assert.Nil(t, rec.Check)

	// A family's tunnel goes with its account; the person who changed it last goes from it with them.
	acc := seedAccount(t, s, "Family")
	seedPerson(t, s, acc.ID, "Owner", false)
	member := seedPerson(t, s, acc.ID, "Member", false)
	key := tunnels.AccountKey(acc.ID)
	require.NoError(t, ts.SetProfile(ctx, key, acc.ID, p, f, tunnels.Change{By: member.ID, At: ms()}))
	require.NoError(t, s.People().Delete(ctx, member.ID))
	rec, err = ts.Tunnel(ctx, key)
	require.NoError(t, err)
	assert.Empty(t, rec.UpdatedBy, "a deleted person is named nowhere")
	assert.NotContains(t, rawTunnel(t, db, key), "updated_by")
	rec, _ = ts.Tunnel(ctx, tunnels.HubKey)
	assert.Equal(t, by, rec.UpdatedBy, "another person's name stays")
	list, err := ts.Tunnels(ctx)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, key, list[0].Key, "by key")
	assert.Equal(t, acc.ID, list[0].Account)
	assert.Equal(t, tunnels.HubKey, list[1].Key)

	// A sealed profile copied into another tunnel does not open there.
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	hubSealed := rawTunnel(t, db, tunnels.HubKey)["profile_sealed"]
	_, err = client.Database(db).Collection("tunnels").UpdateOne(ctx, bson.D{{Key: "_id", Value: key}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "profile_sealed", Value: hubSealed}}}})
	require.NoError(t, err)
	rec, err = ts.Tunnel(ctx, key)
	require.NoError(t, err)
	assert.True(t, rec.Unreadable)
	assert.Nil(t, rec.Profile)
	assert.NotNil(t, rec.Facts, "the facts still show")

	require.NoError(t, s.Accounts().Delete(ctx, acc.ID))
	_, err = ts.Tunnel(ctx, key)
	assert.ErrorIs(t, err, core.ErrNotFound, "deleting the account deletes its tunnel")
	_, err = ts.Tunnel(ctx, tunnels.HubKey)
	require.NoError(t, err, "and only its own")

	// Another settings key: the profile reads as unreadable, nothing else changes.
	other, err := store.Open(ctx, mongoURI, store.Config{Database: db}, zap.NewNop(),
		store.WithSettingsKey(testSettingsKey(t, 8)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })
	rec, err = other.TunnelStore().Tunnel(ctx, tunnels.HubKey)
	require.NoError(t, err)
	assert.True(t, rec.Unreadable)
	assert.True(t, rec.KillSwitch)

	require.NoError(t, ts.DeleteTunnel(ctx, tunnels.HubKey))
	require.NoError(t, ts.DeleteTunnel(ctx, tunnels.HubKey), "a missing tunnel is no error")
	_, err = ts.Tunnel(ctx, tunnels.HubKey)
	assert.ErrorIs(t, err, core.ErrNotFound)
}

// TestTunnelLANOnlyPerModule: a tunnel stored before the general home-network switch went keeps it in its document,
// and it opens nothing: a module reads as reaching the home network only with its own lan true. A row's lan is kept
// only when it is true.
func TestTunnelLANOnlyPerModule(t *testing.T) {
	s, db := newStoreDB(t)
	ts := s.TunnelStore()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	at := ms()
	_, err = client.Database(db).Collection("tunnels").InsertOne(ctx, bson.D{{Key: "_id", Value: tunnels.HubKey},
		{Key: "kill_switch", Value: false}, {Key: "lan", Value: true},
		{Key: "modules", Value: bson.D{
			{Key: "portal", Value: bson.D{{Key: "on", Value: true}}},
			{Key: "school", Value: bson.D{{Key: "on", Value: true}, {Key: "lan", Value: nil}}},
			{Key: "photos", Value: bson.D{{Key: "on", Value: true}, {Key: "lan", Value: false}}},
			{Key: "mail", Value: bson.D{{Key: "on", Value: true}, {Key: "lan", Value: true}}}}},
		{Key: "created_at", Value: at}, {Key: "updated_at", Value: at}})
	require.NoError(t, err)

	rec, err := ts.Tunnel(ctx, tunnels.HubKey)
	require.NoError(t, err)
	lan := map[core.ModuleID]any{}
	for id, row := range rec.Modules {
		lan[id] = row.LAN
	}
	assert.Equal(t, map[core.ModuleID]any{"portal": false, "school": false, "photos": false, "mail": true}, lan,
		"the old general switch opens nothing")

	by := core.PersonID("per_superadminaaaaaaa")
	require.NoError(t, ts.SetModule(ctx, tunnels.HubKey, "", tunnels.ModuleRow{ID: "mail", On: true},
		tunnels.Change{By: by, At: ms()}))
	assert.Equal(t, bson.D{{Key: "on", Value: true}}, rawRow(t, db, "mail"), "a closed row keeps no lan")
	require.NoError(t, ts.SetModule(ctx, tunnels.HubKey, "", tunnels.ModuleRow{ID: "mail", LAN: true},
		tunnels.Change{By: by, At: ms()}))
	assert.Equal(t, bson.D{{Key: "on", Value: false}, {Key: "lan", Value: true}}, rawRow(t, db, "mail"),
		"a row off with its switch on is kept")
}

// rawRow is module id's row in the hub tunnel's document as Mongo keeps it.
func rawRow(t *testing.T, db, id string) any {
	t.Helper()
	rows, ok := rawTunnel(t, db, tunnels.HubKey)["modules"].(bson.D)
	require.True(t, ok, "the rows are a document")
	for _, e := range rows {
		if e.Key == id {
			return e.Value
		}
	}
	return nil
}

func TestTunnelGeneration(t *testing.T) {
	ts := newStore(t).TunnelStore()
	for _, tt := range []struct{ after, want int64 }{{0, 1}, {0, 2}, {10, 11}, {5, 12}, {12, 13}} {
		got, err := ts.NextGeneration(ctx, tt.after)
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, "after %d", tt.after)
	}
}

// bsonString is the document as Extended JSON, for searching.
func bsonString(t *testing.T, doc bson.M) string {
	t.Helper()
	b, err := bson.MarshalExtJSON(doc, false, false)
	require.NoError(t, err)
	return string(b)
}
