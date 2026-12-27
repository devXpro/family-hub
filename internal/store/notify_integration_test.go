//go:build integration

package store_test

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/pkg/contract"
)

func testDevice(id string, a core.AccountID, p core.PersonID, voip string, at time.Time) notify.Device {
	return notify.Device{ID: id, Account: a, Person: p, Platform: notify.PlatformIOS, Bundle: "com.example.app",
		Env: "production", VoIPToken: voip, AlertToken: "", SealKey: bytes.Repeat([]byte{0x5a}, 32),
		Name: notify.DeviceIPhone, Ring: true, SecretHash: hash("secret-" + id), CredentialID: []byte("cred-" + id),
		CreatedAt: at, LastUsedAt: at}
}

// rawDoc returns the document id of collection coll of database db as stored.
func rawDoc(t *testing.T, db, coll, id string) bson.M {
	t.Helper()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	var doc bson.M
	require.NoError(t, client.Database(db).Collection(coll).FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&doc))
	return doc
}

func TestNotifyDevices(t *testing.T) {
	s, db := newStoreDB(t)
	n := s.Notify()
	now := ms()
	d1 := testDevice("dAlice-iPhone-000001", "acc_a", "per_alice", "aa01", now)
	d2 := testDevice("dAlice-Watch-0000001", "acc_a", "per_alice", "aa02", now.Add(time.Second))
	d2.Platform, d2.Name, d2.Ring = notify.PlatformWatchOS, notify.DeviceWatch, false
	d3 := testDevice("dBella-iPhone-000002", "acc_a", "per_bella", "bb01", now)
	d3.AlertToken = "bb02"
	for _, d := range []notify.Device{d1, d2, d3} {
		require.NoError(t, n.PutDevice(ctx, d))
	}

	got, err := n.GetDevice(ctx, d1.ID)
	require.NoError(t, err)
	assert.Equal(t, d1, got)
	list, err := n.ListDevices(ctx, "per_alice")
	require.NoError(t, err)
	assert.Equal(t, []notify.Device{d1, d2}, list, "oldest first")

	// The seal key is stored sealed only, bound to its device.
	raw := rawDoc(t, db, "notify_devices", d1.ID)
	sealed, _ := raw["seal_key"].(string)
	assert.True(t, len(sealed) > 3 && sealed[:3] == "v1.", "sealed: %q", sealed)
	assert.NotContains(t, sealed, "WlpaWlpa", "no base64 of the key bytes")
	other := reopen(t, db, 9).Notify()
	got, err = other.GetDevice(ctx, d1.ID)
	require.NoError(t, err)
	assert.Nil(t, got.SealKey, "another settings key does not open it")
	assert.Equal(t, d1.VoIPToken, got.VoIPToken)

	// Touch, clear the alert token, find and clear the holders of a token.
	later := now.Add(time.Minute)
	require.NoError(t, n.TouchDevice(ctx, d3.ID, later))
	require.NoError(t, n.ClearAlertToken(ctx, d3.ID))
	require.NoError(t, n.TouchDevice(ctx, "dNobody-0000000000", later), "a missing device is fine")
	got, err = n.GetDevice(ctx, d3.ID)
	require.NoError(t, err)
	assert.Equal(t, later, got.LastUsedAt)
	assert.Empty(t, got.AlertToken)

	holders, err := n.DevicesWithToken(ctx, "aa02")
	require.NoError(t, err)
	require.Len(t, holders, 1)
	assert.Equal(t, d2.ID, holders[0].ID)
	assert.Equal(t, d2.SealKey, holders[0].SealKey, "a whole device")
	holders, err = n.DevicesWithToken(ctx, "zz99")
	require.NoError(t, err)
	assert.Empty(t, holders)
	d4 := testDevice("dBella-Watch-0000004", "acc_a", "per_bella", "cc01", now)
	d4.AlertToken = "cc01"
	require.NoError(t, n.PutDevice(ctx, d4))
	require.NoError(t, n.ClearToken(ctx, d4.ID, "cc01"))
	require.NoError(t, n.ClearToken(ctx, d2.ID, "cc01"), "a token the device does not hold changes nothing")
	require.NoError(t, n.ClearToken(ctx, "dNobody-0000000000", "cc01"), "a missing device is fine")
	got, err = n.GetDevice(ctx, d4.ID)
	require.NoError(t, err)
	assert.Empty(t, got.VoIPToken)
	assert.Empty(t, got.AlertToken)
	got, err = n.GetDevice(ctx, d2.ID)
	require.NoError(t, err)
	assert.Equal(t, "aa02", got.VoIPToken)

	// A device is deleted for a refused VoIP token only while it still holds that token (SR2-03).
	assert.ErrorIs(t, n.DeleteDeviceWithVoIPToken(ctx, d2.ID, "old-token"), core.ErrNotFound, "a newer token")
	assert.ErrorIs(t, n.DeleteDeviceWithVoIPToken(ctx, "dNobody-0000000000", "aa02"), core.ErrNotFound, "a missing device")
	got, err = n.GetDevice(ctx, d2.ID)
	require.NoError(t, err, "the device with a newer token stays")
	assert.Equal(t, "aa02", got.VoIPToken)
	require.NoError(t, n.DeleteDeviceWithVoIPToken(ctx, d2.ID, "aa02"))
	_, err = n.GetDevice(ctx, d2.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)

	require.NoError(t, n.DeleteDevice(ctx, d1.ID))
	assert.ErrorIs(t, n.DeleteDevice(ctx, d1.ID), core.ErrNotFound)
	_, err = n.GetDevice(ctx, d1.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)
}

func TestNotifySwitches(t *testing.T) {
	n := newStore(t).Notify()
	off, on := false, true
	require.NoError(t, n.PutSwitch(ctx, notify.Switch{Account: "acc_a", Person: "per_alice", Module: "notes", Call: &off}))
	require.NoError(t, n.PutSwitch(ctx, notify.Switch{Account: "acc_a", Person: "per_alice", Module: "hello", Alert: &on}))
	require.NoError(t, n.PutSwitch(ctx, notify.Switch{Account: "acc_a", Person: "per_bella", Module: "notes", Alert: &off}))
	require.NoError(t, n.PutSwitch(ctx, notify.Switch{Account: "acc_a", Person: "per_alice", Module: "notes", Call: &off,
		Alert: &off}))
	require.NoError(t, n.PutSwitch(ctx, notify.Switch{Account: "acc_a", Person: "per_alice", Module: "vault",
		Confirm: &off}))
	list, err := n.ListSwitches(ctx, "acc_a", "per_alice")
	require.NoError(t, err)
	assert.Equal(t, []notify.Switch{
		{Account: "acc_a", Person: "per_alice", Module: "hello", Alert: &on},
		{Account: "acc_a", Person: "per_alice", Module: "notes", Alert: &off, Call: &off},
		{Account: "acc_a", Person: "per_alice", Module: "vault", Confirm: &off},
	}, list)
}

func testItem(id, module, itemID string, now time.Time) notify.Item {
	return notify.Item{ID: id, Module: core.ModuleID(module), ItemID: itemID, Account: "acc_a", Person: "per_alice",
		Kind: contract.NotifyAlert, Title: "Hello", CreatedAt: now, ExpiresAt: now.Add(time.Hour), TakenAt: now,
		State: notify.StatePending, NextAt: now, ForgetAt: now.Add(7 * 24 * time.Hour)}
}

func TestNotifyItems(t *testing.T) {
	n := newStore(t).Notify()
	now := ms()

	a := testItem("ntf_aaaaaaaaaaaaaaaa", "notes", "r1", now)
	require.NoError(t, n.InsertItem(ctx, a))
	assert.ErrorIs(t, n.InsertItem(ctx, testItem("ntf_bbbbbbbbbbbbbbbb", "notes", "r1", now)), core.ErrConflict,
		"the module's id is taken")
	require.NoError(t, n.InsertItem(ctx, testItem("ntf_cccccccccccccccc", "hello", "r1", now.Add(time.Second))),
		"another module may use the same id")
	got, err := n.GetItem(ctx, a.ID)
	require.NoError(t, err)
	assert.Equal(t, a, got)

	// Versions: a write over a stale version is a conflict, as is one of an item that is gone.
	got.State, got.Attempts = notify.StateRinging, 1
	exp := now.Add(45 * time.Second)
	got.Call = &notify.Call{T0: now, Exp: exp, State: notify.CallRinging}
	got.Targets = []notify.Target{{Device: "dAlice-iPhone-000001", Name: notify.DeviceIPhone,
		Status: notify.TargetSent, CapHash: hash("cap")}}
	got.NextAt = exp
	require.NoError(t, n.UpdateItem(ctx, got))
	assert.ErrorIs(t, n.UpdateItem(ctx, got), core.ErrConflict)
	ghost := got
	ghost.ID = "ntf_zzzzzzzzzzzzzzzz"
	assert.ErrorIs(t, n.UpdateItem(ctx, ghost), core.ErrConflict)
	cur, err := n.GetItem(ctx, a.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, cur.Version)
	got.Version = 1
	assert.Equal(t, got, cur)

	due, err := n.ListDue(ctx, "notes", now, 10)
	require.NoError(t, err)
	require.Len(t, due, 0, "the call is due at its end")
	mods, err := n.DueModules(ctx, now)
	require.NoError(t, err)
	assert.Empty(t, mods, "the other item is due a second later")
	mods, err = n.DueModules(ctx, exp)
	require.NoError(t, err)
	assert.ElementsMatch(t, []core.ModuleID{"notes", "hello"}, mods)
	require.NoError(t, n.InsertItem(ctx, testItem("ntf_dddddddddddddddd", "notes", "r2", now.Add(2*time.Second))))
	due, err = n.ListDue(ctx, "notes", exp, 10)
	require.NoError(t, err)
	require.Len(t, due, 2, "notes' only")
	assert.Equal(t, "ntf_dddddddddddddddd", due[0].ID, "the earliest first")
	due, err = n.ListDue(ctx, "hello", exp, 10)
	require.NoError(t, err)
	require.Len(t, due, 1)
	assert.Equal(t, "ntf_cccccccccccccccc", due[0].ID)
	count, err := n.CountOpen(ctx, "notes", 10)
	require.NoError(t, err)
	assert.Equal(t, 2, count)
	count, err = n.CountOpen(ctx, "notes", 1)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "up to the limit")
	open, err := n.ListOpen(ctx, "acc_a", "per_alice")
	require.NoError(t, err)
	assert.Len(t, open, 3)
	dd, err := n.GetItem(ctx, "ntf_dddddddddddddddd")
	require.NoError(t, err)
	dd.State = notify.StateDone
	require.NoError(t, n.UpdateItem(ctx, dd))

	// Done, with a result pending, and capabilities until an hour after the end.
	end := exp.Add(15 * time.Second)
	until := end.Add(time.Hour)
	cur.State, cur.Result = notify.StateDone, &notify.Result{State: contract.ResultMissed, At: end}
	cur.ResultPending, cur.ResultNextAt, cur.CapsUntil = true, end, &until
	cur.Call.State, cur.Call.EndedAt = notify.CallMissed, &end
	require.NoError(t, n.UpdateItem(ctx, cur))
	due, err = n.ListDue(ctx, "notes", until, 10)
	require.NoError(t, err)
	assert.Empty(t, due, "a done item is never due")
	count, err = n.CountOpen(ctx, "notes", 10)
	require.NoError(t, err)
	assert.Zero(t, count)
	results, err := n.ListResultsDue(ctx, "notes", end, 10)
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, contract.ResultMissed, results[0].Result.State)
	results, err = n.ListResultsDue(ctx, "hello", end, 10)
	require.NoError(t, err)
	assert.Empty(t, results, "per module")
	open, err = n.ListOpen(ctx, "acc_a", "per_alice")
	require.NoError(t, err)
	assert.Len(t, open, 1)

	require.NoError(t, n.PurgeCaps(ctx, until))
	kept, err := n.GetItem(ctx, a.ID)
	require.NoError(t, err)
	assert.NotNil(t, kept.Targets[0].CapHash, "kept until the hour has passed")
	require.NoError(t, n.PurgeCaps(ctx, until.Add(time.Millisecond)))
	purged, err := n.GetItem(ctx, a.ID)
	require.NoError(t, err)
	assert.Nil(t, purged.Targets[0].CapHash)
	assert.Nil(t, purged.CapsUntil)
	assert.Equal(t, kept.Version+1, purged.Version, "a purge is a write: a round that read before loses")

	ids, err := n.ModuleIDs(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []core.ModuleID{"notes", "hello"}, ids)
	require.NoError(t, n.PutSwitch(ctx, notify.Switch{Account: "acc_a", Person: "per_alice", Module: "notes"}))
	require.NoError(t, n.DropModule(ctx, "notes"))
	_, err = n.GetItem(ctx, a.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)
	sws, err := n.ListSwitches(ctx, "acc_a", "per_alice")
	require.NoError(t, err)
	assert.Empty(t, sws)
	ids, err = n.ModuleIDs(ctx)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"hello"}, ids)
}

func TestNotifyIndexes(t *testing.T) {
	_, dbName := newStoreDB(t)
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(ctx) })
	specs, err := client.Database(dbName).Collection("notify_items").Indexes().ListSpecifications(ctx)
	require.NoError(t, err)
	byName := map[string]bool{}
	for _, sp := range specs {
		byName[sp.Name] = true
		switch sp.Name {
		case "module_id_1_item_id_1":
			require.NotNil(t, sp.Unique)
			assert.True(t, *sp.Unique)
		case "forget_at_1":
			require.NotNil(t, sp.ExpireAfterSeconds)
			assert.EqualValues(t, 0, *sp.ExpireAfterSeconds)
		}
	}
	assert.True(t, byName["module_id_1_item_id_1"] && byName["forget_at_1"] && byName["state_1_next_at_1"], "%v",
		byName)
}

// TestNotifyCascades: deleting a person drops their devices and switches; deleting an account drops everything of
// it in the notification service, and nothing of another account.
func TestNotifyCascades(t *testing.T) {
	s := newStore(t)
	n := s.Notify()
	now := ms()
	doomed := seedAccount(t, s, "Doomed")
	kept := seedAccount(t, s, "Kept")
	alice := seedPerson(t, s, doomed.ID, "Alice", false)
	bella := seedPerson(t, s, kept.ID, "Bella", false)
	carlos := seedPerson(t, s, kept.ID, "Carlos", false)
	for i, p := range []core.Person{alice, bella, carlos} {
		id := "dDevice-of-person-" + string(rune('a'+i))
		require.NoError(t, n.PutDevice(ctx, testDevice(id, p.AccountID, p.ID, "cc0"+string(rune('1'+i)), now)))
		require.NoError(t, n.PutSwitch(ctx, notify.Switch{Account: p.AccountID, Person: p.ID, Module: "notes"}))
		it := testItem("ntf_"+string(rune('a'+i))+"aaaaaaaaaaaaaaa", "notes", "r"+string(rune('1'+i)), now)
		it.Account, it.Person = p.AccountID, p.ID
		require.NoError(t, n.InsertItem(ctx, it))
	}
	count := func(p core.Person) (devices, switches, items int) {
		d, err := n.ListDevices(ctx, p.ID)
		require.NoError(t, err)
		sw, err := n.ListSwitches(ctx, p.AccountID, p.ID)
		require.NoError(t, err)
		it, err := n.ListOpen(ctx, p.AccountID, p.ID)
		require.NoError(t, err)
		return len(d), len(sw), len(it)
	}

	require.NoError(t, s.People().Delete(ctx, carlos.ID))
	d, sw, it := count(carlos)
	assert.Equal(t, []int{0, 0, 1}, []int{d, sw, it}, "a removed person's items wait for the erase to end them")
	d, sw, it = count(bella)
	assert.Equal(t, []int{1, 1, 1}, []int{d, sw, it}, "the other person keeps hers")

	require.NoError(t, s.Accounts().Delete(ctx, doomed.ID))
	d, sw, it = count(alice)
	assert.Equal(t, []int{0, 0, 0}, []int{d, sw, it})
	d, sw, it = count(bella)
	assert.Equal(t, []int{1, 1, 1}, []int{d, sw, it})
}

// TestNotifyDropPerson: DropPerson deletes only that person's devices and switches.
func TestNotifyDropPerson(t *testing.T) {
	n := newStore(t).Notify()
	now := ms()
	require.NoError(t, n.PutDevice(ctx, testDevice("dAlice-iPhone-000001", "acc_a", "per_alice", "aa01", now)))
	require.NoError(t, n.PutDevice(ctx, testDevice("dBella-iPhone-000002", "acc_a", "per_bella", "bb01", now)))
	require.NoError(t, n.PutSwitch(ctx, notify.Switch{Account: "acc_a", Person: "per_alice", Module: "notes"}))
	require.NoError(t, n.DropPerson(ctx, "acc_a", "per_alice"))
	list, err := n.ListDevices(ctx, "per_alice")
	require.NoError(t, err)
	assert.Empty(t, list)
	sws, err := n.ListSwitches(ctx, "acc_a", "per_alice")
	require.NoError(t, err)
	assert.Empty(t, sws)
	list, err = n.ListDevices(ctx, "per_bella")
	require.NoError(t, err)
	assert.Len(t, list, 1)
}

// TestNotifyDeviceLimitHoldsInParallel (SR1-20): registrations of one person in parallel never pass the limit, each
// device holds a slot of its own that an update keeps, and an id taken is a conflict.
func TestNotifyDeviceLimitHoldsInParallel(t *testing.T) {
	s, db := newStoreDB(t)
	n := s.Notify()
	now := ms()
	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := range errs {
		wg.Go(func() {
			d := testDevice(fmt.Sprintf("dAlice-device-%06d", i), "acc_a", "per_alice", fmt.Sprintf("aa%02x", i), now)
			errs[i] = n.AddDevice(ctx, d, 8)
		})
	}
	wg.Wait()
	added, refused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			added++
		case errors.Is(err, notify.ErrTooManyDevices):
			refused++
		default:
			t.Errorf("unexpected: %v", err)
		}
	}
	assert.Equal(t, 8, added)
	assert.Equal(t, 12, refused)
	list, err := n.ListDevices(ctx, "per_alice")
	require.NoError(t, err)
	require.Len(t, list, 8)
	slots := map[int32]bool{}
	for _, d := range list {
		slot, _ := rawDoc(t, db, "notify_devices", d.ID)["slot"].(int32)
		assert.True(t, slot >= 1 && slot <= 8, "slot %d", slot)
		slots[slot] = true
	}
	assert.Len(t, slots, 8, "distinct slots")

	// An update keeps the slot and replaces the rest; a credential left out is gone.
	d := list[0]
	slot := rawDoc(t, db, "notify_devices", d.ID)["slot"]
	d.Ring, d.CredentialID = false, nil
	require.NoError(t, n.PutDevice(ctx, d))
	raw := rawDoc(t, db, "notify_devices", d.ID)
	assert.Equal(t, slot, raw["slot"])
	assert.Equal(t, false, raw["ring"])
	assert.NotContains(t, raw, "credential_id")
	got, err := n.GetDevice(ctx, d.ID)
	require.NoError(t, err)
	assert.Equal(t, d, got)

	// A freed slot is taken again; an id that exists is a conflict; another person has places of their own.
	require.NoError(t, n.DeleteDevice(ctx, list[3].ID))
	require.NoError(t, n.AddDevice(ctx, testDevice("dAlice-device-new001", "acc_a", "per_alice", "bb01", now), 8))
	assert.ErrorIs(t, n.AddDevice(ctx, testDevice("dAlice-device-new002", "acc_a", "per_alice", "bb02", now), 8),
		notify.ErrTooManyDevices)
	assert.ErrorIs(t, n.AddDevice(ctx, testDevice("dAlice-device-new001", "acc_a", "per_bella", "bb03", now), 8),
		core.ErrConflict)
	require.NoError(t, n.AddDevice(ctx, testDevice("dBella-device-000001", "acc_a", "per_bella", "bb04", now), 8))
}

// TestNotifyConfirm: a device's keys and confirmation features, and a confirmation's item, state and decision, come back exactly as written; the
// item every string of which the phone hashes is kept as JSON, and forgotten with the rest once it is cleared.
func TestNotifyConfirm(t *testing.T) {
	s, db := newStoreDB(t)
	n := s.Notify()
	now := ms()
	d := testDevice("dAlice-iPhone-000001", "acc_a", "per_alice", "aa01", now)
	d.Keys = &notify.DeviceKeys{Sign: bytes.Repeat([]byte{4}, 65), Agree: bytes.Repeat([]byte{5}, 65), SetAt: now}
	d.ConfirmFeatures = []string{contract.ConfirmFeatureTrust}
	d.Lang = "pt-BR"
	require.NoError(t, n.PutDevice(ctx, d))
	got, err := n.GetDevice(ctx, d.ID)
	require.NoError(t, err)
	assert.Equal(t, d, got)
	d.Keys, d.ConfirmFeatures, d.Lang = nil, nil, ""
	require.NoError(t, n.PutDevice(ctx, d), "a replace without keys, features and language")
	got, err = n.GetDevice(ctx, d.ID)
	require.NoError(t, err)
	assert.Nil(t, got.Keys)
	assert.Nil(t, got.ConfirmFeatures)
	assert.Empty(t, got.Lang)
	assert.NotContains(t, rawDoc(t, db, "notify_devices", d.ID), "confirm_features")
	assert.NotContains(t, rawDoc(t, db, "notify_devices", d.ID), "lang")

	oi := contract.OutboxItem{ID: "vault:lr_7", Account: "acc_a", Person: "per_alice", Kind: contract.NotifyConfirm,
		Title: "Log in to <example.com> & more? 👩‍👩‍👧", Lines: []string{"Site: https://login.example.com", "Zoë"},
		Code: "4821", Requires: contract.RequiresDevice, CreatedAt: "2027-01-15T09:00:00+01:00",
		ExpiresAt: "2027-01-15T08:02:00Z", Bundle: &contract.ConfirmBundle{Form: "add", Value: "dsealed.v2.x.y.z",
			Expect: map[string]string{"site": "https://login.example.com"}, Context: `{"v":1,"req":"lr_7"}`,
			Receiver: &contract.ConfirmReceiver{ID: "rcv_mac_1", Name: "Mac (Paseo)", Identity: "AAAA", Key: "BBBB",
				KeyExp: 1800000300, KeyNonce: "lr_7", KeySig: "CCCC"}}}
	it := testItem("ntf_aaaaaaaaaaaaaaaa", "vault", oi.ID, now)
	it.Kind, it.Title = contract.NotifyConfirm, oi.Title
	it.Confirm = &notify.Confirm{Item: oi, KID: "PsWcoui4YFCrX_mcxl4OMw", Admitted: true}
	it.Targets = []notify.Target{{Device: d.ID, Name: notify.DeviceIPhone, Status: notify.TargetQuiet,
		CapHash: hash("cap")}}
	require.NoError(t, n.InsertItem(ctx, it))
	back, err := n.GetItem(ctx, it.ID)
	require.NoError(t, err)
	assert.Equal(t, it, back)
	raw := rawDoc(t, db, "notify_items", it.ID)
	c := fmt.Sprint(raw["confirm"])
	assert.Contains(t, c, "vault:lr_7", "the item is kept as JSON")

	back.State = notify.StateDone
	back.Confirm.Item = contract.OutboxItem{}
	back.Result = &notify.Result{State: contract.ResultApproved, Device: notify.DeviceIPhone, At: now,
		Confirm: &contract.ConfirmAnswer{Via: contract.ViaDevice, DecidedAt: 1800000042123, DeviceKey: "k",
			DevicePub: "p", Request: "r", Sig: "s", Envelope: "fhenv.v1.e.f", Bundle: "dsealed.v2.b"}}
	require.NoError(t, n.UpdateItem(ctx, back))
	done, err := n.GetItem(ctx, it.ID)
	require.NoError(t, err)
	back.Version++
	assert.Equal(t, back, done)
	raw = rawDoc(t, db, "notify_items", it.ID)
	c = fmt.Sprint(raw["confirm"])
	assert.NotContains(t, c, "item", "a cleared item is gone from the document")
}

// TestNotifyAndroidDevice: an Android device's FCM token is kept as it came (case matters), found, cleared and the
// device deleted with it as a VoIP token's; an Apple device's document has no fcm_token at all. An FCM token and an
// APNs token are never matched or cleared as each other.
func TestNotifyAndroidDevice(t *testing.T) {
	s, db := newStoreDB(t)
	n := s.Notify()
	now := ms()
	d := testDevice("dAlice-Android-00001", "acc_a", "per_alice", "", now)
	d.Platform, d.Name, d.FCMToken = notify.PlatformAndroid, notify.DeviceAndroid, "fMxToken:APA91b-Mixed_Case"
	ios := testDevice("dAlice-iPhone-000001", "acc_a", "per_alice", "aa01", now)
	require.NoError(t, n.PutDevice(ctx, d))
	require.NoError(t, n.PutDevice(ctx, ios))
	got, err := n.GetDevice(ctx, d.ID)
	require.NoError(t, err)
	assert.Equal(t, d, got)
	assert.NotContains(t, rawDoc(t, db, "notify_devices", ios.ID), "fcm_token")

	held, err := n.DevicesWithFCMToken(ctx, d.FCMToken)
	require.NoError(t, err)
	require.Len(t, held, 1)
	assert.Equal(t, d.ID, held[0].ID)
	held, err = n.DevicesWithFCMToken(ctx, "fmxtoken:apa91b-mixed_case")
	require.NoError(t, err)
	assert.Empty(t, held, "another case is another token")
	held, err = n.DevicesWithToken(ctx, d.FCMToken)
	require.NoError(t, err)
	assert.Empty(t, held, "an FCM token is no APNs token")
	held, err = n.DevicesWithFCMToken(ctx, ios.VoIPToken)
	require.NoError(t, err)
	assert.Empty(t, held, "an APNs token is no FCM token")

	other := testDevice("dBob-Android-000001", "acc_a", "per_bob", "", now)
	other.Platform, other.Name, other.FCMToken = notify.PlatformAndroid, notify.DeviceAndroid, ios.VoIPToken
	require.NoError(t, n.PutDevice(ctx, other))
	require.NoError(t, n.ClearToken(ctx, other.ID, ios.VoIPToken))
	require.NoError(t, n.ClearFCMToken(ctx, ios.ID, ios.VoIPToken))
	got, err = n.GetDevice(ctx, other.ID)
	require.NoError(t, err)
	assert.Equal(t, ios.VoIPToken, got.FCMToken, "ClearToken leaves an FCM token alone")
	got, err = n.GetDevice(ctx, ios.ID)
	require.NoError(t, err)
	assert.Equal(t, ios.VoIPToken, got.VoIPToken, "ClearFCMToken leaves an APNs token alone")

	require.ErrorIs(t, n.DeleteDeviceWithFCMToken(ctx, d.ID, "fMxOther:APA91b"), core.ErrNotFound)
	require.ErrorIs(t, n.DeleteDeviceWithFCMToken(ctx, ios.ID, ""), core.ErrNotFound, "no token is not a match")
	require.NoError(t, n.ClearFCMToken(ctx, d.ID, d.FCMToken))
	got, err = n.GetDevice(ctx, d.ID)
	require.NoError(t, err)
	assert.Empty(t, got.FCMToken)
	got.FCMToken = "fMxNew:APA91b"
	require.NoError(t, n.PutDevice(ctx, got))
	require.NoError(t, n.DeleteDeviceWithFCMToken(ctx, d.ID, "fMxNew:APA91b"))
	_, err = n.GetDevice(ctx, d.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)
}
