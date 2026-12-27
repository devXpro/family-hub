package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The notification service's collections (internal/notify, docs/PUSH.md): the people's devices, their switches per
// module, and the notifications with their calls and results. Deleting an account deletes all three of its rows;
// deleting a person deletes their devices and switches (cascade).
const (
	colNotifyDevices  = "notify_devices"
	colNotifySwitches = "notify_switches"
	colNotifyItems    = "notify_items"
)

// sealKeyAAD binds a device's sealed seal key to the device: a sealed value copied into another device's document
// does not open.
const sealKeyAAD = "family-hub notify_devices seal_key v1|"

// Notify returns the notification service's store (notify.Store).
func (s *Store) Notify() notify.Store { return notifyStore{s} }

type notifyStore struct{ s *Store }

var _ notify.Store = notifyStore{}

type notifyDeviceDoc struct {
	ID         string `bson:"_id"`
	Account    string `bson:"account_id"`
	Person     string `bson:"person_id"`
	Platform   string `bson:"platform"`
	Bundle     string `bson:"bundle"`
	Env        string `bson:"env"`
	VoIPToken  string `bson:"voip_token"`
	AlertToken string `bson:"alert_token"`
	FCMToken   string `bson:"fcm_token,omitempty"` // an Android device's; left out on Apple's
	// SealKey is the device's seal key sealed with the settings key (SettingsKey.sealFor, sealKeyAAD + the id).
	SealKey      string    `bson:"seal_key"`
	Name         string    `bson:"name"`
	Ring         bool      `bson:"ring"`
	SecretHash   []byte    `bson:"secret_hash"`
	CredentialID []byte    `bson:"credential_id,omitempty"`
	CreatedAt    time.Time `bson:"created_at"`
	LastUsedAt   time.Time `bson:"last_used_at"`
	// Slot is the device's place among its person's, 1 to the limit, unique per person (AddDevice); 0 (left out): a
	// device PutDevice inserted.
	Slot int `bson:"slot,omitempty"`
	// Keys are an iPhone's public device keys (docs/PUSH.md, "Device keys"); left out when it has none.
	Keys *notifyDeviceKeys `bson:"keys,omitempty"`
	// ConfirmFeatures are the confirmation features the device's app listed (docs/PUSH.md, "confirm_features"); left
	// out when there are none.
	ConfirmFeatures []string `bson:"confirm_features,omitempty"`
	// Lang is the language the device's app shows the hub in; left out when it said none.
	Lang string `bson:"lang,omitempty"`
}

// notifyDeviceKeys are a device's public keys, each the 65-byte P-256 point.
type notifyDeviceKeys struct {
	Sign  []byte    `bson:"sign"`
	Agree []byte    `bson:"agree"`
	SetAt time.Time `bson:"set_at"`
}

// deviceDoc is the document of d without its slot; its seal key is sealed with the settings key.
func (n notifyStore) deviceDoc(d notify.Device) (notifyDeviceDoc, error) {
	if n.s.key == nil {
		return notifyDeviceDoc{}, errors.New("store: no settings key to seal a device's key")
	}
	sealed, err := n.s.key.sealFor(sealKeyAAD+d.ID, string(d.SealKey))
	if err != nil {
		return notifyDeviceDoc{}, err
	}
	doc := notifyDeviceDoc{ID: d.ID, Account: string(d.Account), Person: string(d.Person), Platform: d.Platform,
		Bundle: d.Bundle, Env: d.Env, VoIPToken: d.VoIPToken, AlertToken: d.AlertToken, FCMToken: d.FCMToken,
		SealKey: sealed, Name: d.Name,
		Ring: d.Ring, SecretHash: d.SecretHash, CredentialID: d.CredentialID, CreatedAt: d.CreatedAt,
		LastUsedAt: d.LastUsedAt, ConfirmFeatures: d.ConfirmFeatures, Lang: d.Lang}
	if k := d.Keys; k != nil {
		doc.Keys = &notifyDeviceKeys{Sign: k.Sign, Agree: k.Agree, SetAt: k.SetAt}
	}
	return doc, nil
}

// PutDevice inserts or replaces the device; its seal key is stored sealed with the settings key only. A device's
// slot (AddDevice) stays as it is.
func (n notifyStore) PutDevice(ctx context.Context, d notify.Device) error {
	doc, err := n.deviceDoc(d)
	if err != nil {
		return err
	}
	c := n.s.c(colNotifyDevices)
	raw, err := bson.Marshal(doc)
	if err != nil {
		return c.wrap("put", err)
	}
	var set bson.D
	if err := bson.Unmarshal(raw, &set); err != nil {
		return c.wrap("put", err)
	}
	set = slices.DeleteFunc(set, func(e bson.E) bool { return e.Key == "_id" })
	// Fields that are empty are left out of the document; unset them so that a replace is a replace.
	var unset bson.D
	for _, f := range []string{"credential_id", "keys", "confirm_features", "lang"} {
		if !slices.ContainsFunc(set, func(e bson.E) bool { return e.Key == f }) {
			unset = append(unset, bson.E{Key: f, Value: ""})
		}
	}
	update := bson.D{{Key: "$set", Value: set}}
	if len(unset) > 0 {
		update = append(update, bson.E{Key: "$unset", Value: unset})
	}
	if _, err := c.c.UpdateOne(ctx, idIs(d.ID), update, options.UpdateOne().SetUpsert(true)); err != nil {
		return c.wrap("put", err)
	}
	return nil
}

// AddDevice inserts a new device into one of its person's free slots (1 to limit). The unique index on
// (person_id, slot) lets one of two parallel registrations for the last slot through only: the other one looks again
// and finds none free.
func (n notifyStore) AddDevice(ctx context.Context, d notify.Device, limit int) error {
	doc, err := n.deviceDoc(d)
	if err != nil {
		return err
	}
	c := n.s.c(colNotifyDevices)
	for range limit + 1 {
		held, err := findAll[struct {
			Slot int `bson:"slot"`
		}](ctx, c, kv("person_id", string(d.Person)), nil)
		if err != nil {
			return err
		}
		if len(held) >= limit {
			return notify.ErrTooManyDevices
		}
		taken := map[int]bool{}
		for _, h := range held {
			taken[h.Slot] = true
		}
		slot := 1
		for taken[slot] {
			slot++
		}
		doc.Slot = slot
		_, err = c.c.InsertOne(ctx, doc)
		if err == nil {
			return nil
		}
		if !mongo.IsDuplicateKeyError(err) {
			return c.wrap("add", err)
		}
		if _, gerr := findOne[notifyDeviceDoc](ctx, c, idIs(d.ID)); gerr == nil {
			return c.wrap("add", core.ErrConflict)
		}
	}
	return notify.ErrTooManyDevices
}

// device is the stored device; a seal key that does not open (a new settings key) is nil.
func (n notifyStore) device(d notifyDeviceDoc) notify.Device {
	var key []byte
	if n.s.key != nil {
		if v, err := n.s.key.openFor(sealKeyAAD+d.ID, d.SealKey); err == nil {
			key = []byte(v)
		}
	}
	out := notify.Device{ID: d.ID, Account: core.AccountID(d.Account), Person: core.PersonID(d.Person),
		Platform: d.Platform, Bundle: d.Bundle, Env: d.Env, VoIPToken: d.VoIPToken, AlertToken: d.AlertToken,
		FCMToken: d.FCMToken, SealKey: key, Name: d.Name, Ring: d.Ring, SecretHash: d.SecretHash,
		CredentialID: d.CredentialID, CreatedAt: utc(d.CreatedAt), LastUsedAt: utc(d.LastUsedAt),
		ConfirmFeatures: d.ConfirmFeatures, Lang: d.Lang}
	if k := d.Keys; k != nil {
		out.Keys = &notify.DeviceKeys{Sign: k.Sign, Agree: k.Agree, SetAt: utc(k.SetAt)}
	}
	return out
}

func (n notifyStore) GetDevice(ctx context.Context, id string) (notify.Device, error) {
	d, err := findOne[notifyDeviceDoc](ctx, n.s.c(colNotifyDevices), idIs(id))
	if err != nil {
		return notify.Device{}, err
	}
	return n.device(d), nil
}

func (n notifyStore) ListDevices(ctx context.Context, p core.PersonID) ([]notify.Device, error) {
	docs, err := findAll[notifyDeviceDoc](ctx, n.s.c(colNotifyDevices), kv("person_id", string(p)),
		bson.D{{Key: "created_at", Value: 1}, {Key: "_id", Value: 1}})
	if err != nil {
		return nil, err
	}
	out := make([]notify.Device, len(docs))
	for i, d := range docs {
		out[i] = n.device(d)
	}
	return out, nil
}

func (n notifyStore) DeleteDevice(ctx context.Context, id string) error {
	return n.s.c(colNotifyDevices).deleteOne(ctx, idIs(id))
}

func (n notifyStore) DeleteDeviceWithVoIPToken(ctx context.Context, id, token string) error {
	return n.s.c(colNotifyDevices).deleteOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "voip_token", Value: token}})
}

func (n notifyStore) DeleteDeviceWithFCMToken(ctx context.Context, id, token string) error {
	if token == "" { // a device without the token is not the one FCM refused
		return core.ErrNotFound
	}
	return n.s.c(colNotifyDevices).deleteOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "fcm_token", Value: token}})
}

func (n notifyStore) BoundDevices(ctx context.Context) ([]notify.Device, error) {
	docs, err := findAll[struct {
		ID           string `bson:"_id"`
		Account      string `bson:"account_id"`
		Person       string `bson:"person_id"`
		CredentialID []byte `bson:"credential_id"`
	}](ctx, n.s.c(colNotifyDevices), kv("credential_id", bson.D{{Key: "$exists", Value: true}}), idIs(1))
	if err != nil {
		return nil, err
	}
	out := make([]notify.Device, 0, len(docs))
	for _, d := range docs {
		if len(d.CredentialID) > 0 {
			out = append(out, notify.Device{ID: d.ID, Account: core.AccountID(d.Account),
				Person: core.PersonID(d.Person), CredentialID: d.CredentialID})
		}
	}
	return out, nil
}

func (n notifyStore) DevicesWithToken(ctx context.Context, token string) ([]notify.Device, error) {
	docs, err := findAll[notifyDeviceDoc](ctx, n.s.c(colNotifyDevices),
		bson.D{{Key: "$or", Value: bson.A{kv("voip_token", token), kv("alert_token", token)}}}, idIs(1))
	if err != nil {
		return nil, err
	}
	out := make([]notify.Device, len(docs))
	for i, d := range docs {
		out[i] = n.device(d)
	}
	return out, nil
}

func (n notifyStore) DevicesWithFCMToken(ctx context.Context, token string) ([]notify.Device, error) {
	docs, err := findAll[notifyDeviceDoc](ctx, n.s.c(colNotifyDevices), kv("fcm_token", token), idIs(1))
	if err != nil {
		return nil, err
	}
	out := make([]notify.Device, len(docs))
	for i, d := range docs {
		out[i] = n.device(d)
	}
	return out, nil
}

func (n notifyStore) ClearToken(ctx context.Context, id, token string) error {
	c := n.s.c(colNotifyDevices)
	for _, field := range []string{"voip_token", "alert_token"} {
		if err := c.updateMany(ctx, bson.D{{Key: "_id", Value: id}, {Key: field, Value: token}},
			bson.D{{Key: "$set", Value: kv(field, "")}}); err != nil {
			return err
		}
	}
	return nil
}

func (n notifyStore) ClearFCMToken(ctx context.Context, id, token string) error {
	return n.s.c(colNotifyDevices).updateMany(ctx, bson.D{{Key: "_id", Value: id}, {Key: "fcm_token", Value: token}},
		bson.D{{Key: "$set", Value: kv("fcm_token", "")}})
}

func (n notifyStore) TouchDevice(ctx context.Context, id string, at time.Time) error {
	return n.s.c(colNotifyDevices).updateMany(ctx, idIs(id), bson.D{{Key: "$set", Value: kv("last_used_at", at)}})
}

func (n notifyStore) ClearAlertToken(ctx context.Context, id string) error {
	return n.s.c(colNotifyDevices).updateMany(ctx, idIs(id), bson.D{{Key: "$set", Value: kv("alert_token", "")}})
}

type notifySwitchDoc struct {
	ID      string `bson:"_id"` // account | person | module
	Account string `bson:"account_id"`
	Person  string `bson:"person_id"`
	Module  string `bson:"module_id"`
	Alert   *bool  `bson:"alert,omitempty"`
	Call    *bool  `bson:"call,omitempty"`
	Confirm *bool  `bson:"confirm,omitempty"`
}

func (n notifyStore) ListSwitches(ctx context.Context, a core.AccountID, p core.PersonID) ([]notify.Switch, error) {
	docs, err := findAll[notifySwitchDoc](ctx, n.s.c(colNotifySwitches),
		bson.D{{Key: "account_id", Value: string(a)}, {Key: "person_id", Value: string(p)}}, kv("module_id", 1))
	if err != nil {
		return nil, err
	}
	out := make([]notify.Switch, len(docs))
	for i, d := range docs {
		out[i] = notify.Switch{Account: core.AccountID(d.Account), Person: core.PersonID(d.Person),
			Module: core.ModuleID(d.Module), Alert: d.Alert, Call: d.Call, Confirm: d.Confirm}
	}
	return out, nil
}

func (n notifyStore) PutSwitch(ctx context.Context, sw notify.Switch) error {
	id := string(sw.Account) + "|" + string(sw.Person) + "|" + string(sw.Module)
	return n.s.c(colNotifySwitches).upsert(ctx, id, notifySwitchDoc{ID: id, Account: string(sw.Account),
		Person: string(sw.Person), Module: string(sw.Module), Alert: sw.Alert, Call: sw.Call, Confirm: sw.Confirm})
}

type notifyItemDoc struct {
	ID             string           `bson:"_id"`
	Module         string           `bson:"module_id"`
	ItemID         string           `bson:"item_id"`
	Account        string           `bson:"account_id"`
	Person         string           `bson:"person_id"`
	Kind           string           `bson:"kind"`
	Test           bool             `bson:"test,omitempty"`
	Device         string           `bson:"device,omitempty"`
	Title          string           `bson:"title,omitempty"`
	Subtitle       string           `bson:"subtitle,omitempty"`
	Body           string           `bson:"body,omitempty"`
	Speech         string           `bson:"speech,omitempty"`
	URL            string           `bson:"url,omitempty"`
	Live           string           `bson:"live,omitempty"`
	Urgent         bool             `bson:"urgent,omitempty"`
	RingFor        int              `bson:"ring_for,omitempty"`
	CreatedAt      time.Time        `bson:"created_at"`
	ExpiresAt      time.Time        `bson:"expires_at"`
	TakenAt        time.Time        `bson:"taken_at"`
	State          string           `bson:"state"`
	NextAt         time.Time        `bson:"next_at"`
	Attempts       int              `bson:"attempts"`
	Targets        []notifyTarget   `bson:"targets,omitempty"`
	Call           *notifyCallDoc   `bson:"call,omitempty"`
	Confirm        *notifyConfirm   `bson:"confirm,omitempty"`
	Result         *notifyResultDoc `bson:"result,omitempty"`
	ResultPending  bool             `bson:"result_pending"`
	ResultNextAt   time.Time        `bson:"result_next_at"`
	ResultAttempts int              `bson:"result_attempts"`
	CapsUntil      *time.Time       `bson:"caps_until,omitempty"`
	ForgetAt       time.Time        `bson:"forget_at"` // a TTL index removes the item then
	Version        int              `bson:"version"`
	// Hub, Quiet and OwnersOnly: an alert of the hub's own (notify.SendHubAlert), one without a sound, one for the
	// account's owners only.
	Hub        bool `bson:"hub,omitempty"`
	Quiet      bool `bson:"quiet,omitempty"`
	OwnersOnly bool `bson:"owners_only,omitempty"`
	// Collapse is a hub alert's apns-collapse-id of its group; left out for none.
	Collapse string `bson:"collapse,omitempty"`
}

type notifyTarget struct {
	Device  string `bson:"device"`
	Name    string `bson:"name"`
	Status  string `bson:"status"`
	CapHash []byte `bson:"cap_hash,omitempty"`
}

type notifyCallDoc struct {
	T0      time.Time  `bson:"t0"`
	Exp     time.Time  `bson:"exp"`
	State   string     `bson:"state"`
	By      string     `bson:"by,omitempty"`
	EndedAt *time.Time `bson:"ended_at,omitempty"`
}

type notifyResultDoc struct {
	State   string               `bson:"state"`
	Reason  string               `bson:"reason,omitempty"`
	Device  string               `bson:"device,omitempty"`
	At      time.Time            `bson:"at"`
	Confirm *notifyConfirmAnswer `bson:"confirm,omitempty"`
}

// notifyConfirm is a confirmation's state. Item is the module's item as JSON, so that every string the phone hashes
// comes back exactly as the hub took it; it is empty once the confirmation has ended.
type notifyConfirm struct {
	Item     string `bson:"item,omitempty"`
	KID      string `bson:"kid,omitempty"`
	Admitted bool   `bson:"admitted,omitempty"`
}

// notifyConfirmAnswer is a confirmation's decision (contract.ConfirmAnswer); the envelope and the minted bundle are
// gone once the module took the result.
type notifyConfirmAnswer struct {
	Via       string `bson:"via"`
	DecidedAt int64  `bson:"decided_at"`
	DeviceKey string `bson:"device_key,omitempty"`
	DevicePub string `bson:"device_pub,omitempty"`
	Request   string `bson:"request,omitempty"`
	Sig       string `bson:"sig,omitempty"`
	Envelope  string `bson:"envelope,omitempty"`
	Bundle    string `bson:"bundle,omitempty"`
}

// confirmDoc is the stored form of a confirmation's state; an item that does not encode cannot happen (its fields are
// strings, numbers and a map of strings).
func confirmDoc(c *notify.Confirm) *notifyConfirm {
	if c == nil {
		return nil
	}
	d := &notifyConfirm{KID: c.KID, Admitted: c.Admitted}
	if c.Item.ID != "" {
		raw, _ := json.Marshal(c.Item)
		d.Item = string(raw)
	}
	return d
}

func (d *notifyConfirm) toConfirm() *notify.Confirm {
	if d == nil {
		return nil
	}
	c := &notify.Confirm{KID: d.KID, Admitted: d.Admitted}
	if d.Item != "" {
		_ = json.Unmarshal([]byte(d.Item), &c.Item) // written by confirmDoc
	}
	return c
}

func itemDoc(it notify.Item) notifyItemDoc {
	d := notifyItemDoc{ID: it.ID, Module: string(it.Module), ItemID: it.ItemID, Account: string(it.Account),
		Person: string(it.Person), Kind: it.Kind, Test: it.Test, Device: it.Device, Title: it.Title,
		Subtitle: it.Subtitle, Body: it.Body, Speech: it.Speech, URL: it.URL, Live: it.Live, Urgent: it.Urgent,
		RingFor: it.RingFor, CreatedAt: it.CreatedAt, ExpiresAt: it.ExpiresAt, TakenAt: it.TakenAt, State: it.State,
		NextAt:   it.NextAt,
		Attempts: it.Attempts, ResultPending: it.ResultPending, ResultNextAt: it.ResultNextAt,
		ResultAttempts: it.ResultAttempts, CapsUntil: optTime(it.CapsUntil), ForgetAt: it.ForgetAt,
		Version: it.Version, Confirm: confirmDoc(it.Confirm), Hub: it.Hub, Quiet: it.Quiet, OwnersOnly: it.OwnersOnly,
		Collapse: it.Collapse}
	for _, t := range it.Targets {
		d.Targets = append(d.Targets, notifyTarget{Device: t.Device, Name: t.Name, Status: t.Status,
			CapHash: t.CapHash})
	}
	if c := it.Call; c != nil {
		d.Call = &notifyCallDoc{T0: c.T0, Exp: c.Exp, State: c.State, By: c.By, EndedAt: optTime(c.EndedAt)}
	}
	if r := it.Result; r != nil {
		d.Result = &notifyResultDoc{State: r.State, Reason: r.Reason, Device: r.Device, At: r.At}
		if a := r.Confirm; a != nil {
			d.Result.Confirm = &notifyConfirmAnswer{Via: a.Via, DecidedAt: a.DecidedAt, DeviceKey: a.DeviceKey,
				DevicePub: a.DevicePub, Request: a.Request, Sig: a.Sig, Envelope: a.Envelope, Bundle: a.Bundle}
		}
	}
	return d
}

func (d notifyItemDoc) toItem() notify.Item {
	it := notify.Item{ID: d.ID, Module: core.ModuleID(d.Module), ItemID: d.ItemID, Account: core.AccountID(d.Account),
		Person: core.PersonID(d.Person), Kind: d.Kind, Test: d.Test, Device: d.Device, Title: d.Title,
		Subtitle: d.Subtitle, Body: d.Body, Speech: d.Speech, URL: d.URL, Live: d.Live, Urgent: d.Urgent,
		RingFor: d.RingFor, CreatedAt: utc(d.CreatedAt), ExpiresAt: utc(d.ExpiresAt), TakenAt: utc(d.TakenAt),
		State:  d.State,
		NextAt: utc(d.NextAt), Attempts: d.Attempts, ResultPending: d.ResultPending,
		ResultNextAt: utc(d.ResultNextAt), ResultAttempts: d.ResultAttempts, CapsUntil: optTime(d.CapsUntil),
		ForgetAt: utc(d.ForgetAt), Version: d.Version, Confirm: d.Confirm.toConfirm(), Hub: d.Hub, Quiet: d.Quiet,
		OwnersOnly: d.OwnersOnly, Collapse: d.Collapse}
	for _, t := range d.Targets {
		it.Targets = append(it.Targets, notify.Target{Device: t.Device, Name: t.Name, Status: t.Status,
			CapHash: t.CapHash})
	}
	if c := d.Call; c != nil {
		it.Call = &notify.Call{T0: utc(c.T0), Exp: utc(c.Exp), State: c.State, By: c.By, EndedAt: optTime(c.EndedAt)}
	}
	if r := d.Result; r != nil {
		it.Result = &notify.Result{State: r.State, Reason: r.Reason, Device: r.Device, At: utc(r.At)}
		if a := r.Confirm; a != nil {
			it.Result.Confirm = &contract.ConfirmAnswer{Via: a.Via, DecidedAt: a.DecidedAt, DeviceKey: a.DeviceKey,
				DevicePub: a.DevicePub, Request: a.Request, Sig: a.Sig, Envelope: a.Envelope, Bundle: a.Bundle}
		}
	}
	return it
}

// InsertItem stores a new item; a taken (module, item id) or notification id is core.ErrConflict.
func (n notifyStore) InsertItem(ctx context.Context, it notify.Item) error {
	c := n.s.c(colNotifyItems)
	if _, err := c.c.InsertOne(ctx, itemDoc(it)); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return c.wrap("insert", core.ErrConflict)
		}
		return c.wrap("insert", err)
	}
	return nil
}

func (n notifyStore) GetItem(ctx context.Context, id string) (notify.Item, error) {
	d, err := findOne[notifyItemDoc](ctx, n.s.c(colNotifyItems), idIs(id))
	if err != nil {
		return notify.Item{}, err
	}
	return d.toItem(), nil
}

// UpdateItem replaces the item if it still has the version it.Version, and stores it.Version+1. An item that has
// another version, or is gone, is core.ErrConflict: the caller reads it again.
func (n notifyStore) UpdateItem(ctx context.Context, it notify.Item) error {
	c := n.s.c(colNotifyItems)
	d := itemDoc(it)
	d.Version = it.Version + 1
	res, err := c.c.ReplaceOne(ctx, bson.D{{Key: "_id", Value: it.ID}, {Key: "version", Value: it.Version}}, d)
	if err != nil {
		return c.wrap("update", err)
	}
	if res.MatchedCount == 0 {
		return c.wrap("update", core.ErrConflict)
	}
	return nil
}

// openStates are the states of an item that is not done.
var openStates = bson.A{notify.StatePending, notify.StateRinging}

func (n notifyStore) listItems(ctx context.Context, filter, sort bson.D, limit int) ([]notify.Item, error) {
	c := n.s.c(colNotifyItems)
	opts := options.Find().SetSort(sort)
	if limit > 0 {
		opts.SetLimit(int64(limit))
	}
	cur, err := c.c.Find(ctx, filter, opts)
	if err != nil {
		return nil, c.wrap("list", err)
	}
	var docs []notifyItemDoc
	if err := cur.All(ctx, &docs); err != nil {
		return nil, c.wrap("list", err)
	}
	out := make([]notify.Item, len(docs))
	for i, d := range docs {
		out[i] = d.toItem()
	}
	return out, nil
}

func (n notifyStore) DueModules(ctx context.Context, now time.Time) ([]core.ModuleID, error) {
	c := n.s.c(colNotifyItems)
	var ids []string
	if err := c.c.Distinct(ctx, "module_id", bson.D{
		{Key: "state", Value: bson.D{{Key: "$in", Value: openStates}}},
		{Key: "next_at", Value: bson.D{{Key: "$lte", Value: now}}},
	}).Decode(&ids); err != nil {
		return nil, c.wrap("distinct", err)
	}
	out := make([]core.ModuleID, len(ids))
	for i, id := range ids {
		out[i] = core.ModuleID(id)
	}
	return out, nil
}

func (n notifyStore) ListDue(ctx context.Context, m core.ModuleID, now time.Time, limit int) ([]notify.Item, error) {
	return n.listItems(ctx, bson.D{
		{Key: "module_id", Value: string(m)},
		{Key: "state", Value: bson.D{{Key: "$in", Value: openStates}}},
		{Key: "next_at", Value: bson.D{{Key: "$lte", Value: now}}},
	}, bson.D{{Key: "next_at", Value: 1}, {Key: "_id", Value: 1}}, limit)
}

func (n notifyStore) ListResultsDue(ctx context.Context, m core.ModuleID, now time.Time,
	limit int) ([]notify.Item, error) {
	return n.listItems(ctx, bson.D{
		{Key: "module_id", Value: string(m)},
		{Key: "result_pending", Value: true},
		{Key: "result_next_at", Value: bson.D{{Key: "$lte", Value: now}}},
	}, bson.D{{Key: "result_next_at", Value: 1}, {Key: "_id", Value: 1}}, limit)
}

func (n notifyStore) CountOpen(ctx context.Context, m core.ModuleID, limit int) (int, error) {
	c := n.s.c(colNotifyItems)
	count, err := c.c.CountDocuments(ctx, bson.D{
		{Key: "module_id", Value: string(m)},
		{Key: "state", Value: bson.D{{Key: "$in", Value: openStates}}},
	}, options.Count().SetLimit(int64(limit)))
	if err != nil {
		return 0, c.wrap("count", err)
	}
	return int(count), nil
}

func (n notifyStore) ListOpen(ctx context.Context, a core.AccountID, p core.PersonID) ([]notify.Item, error) {
	return n.listItems(ctx, bson.D{
		{Key: "person_id", Value: string(p)}, {Key: "account_id", Value: string(a)},
		{Key: "state", Value: bson.D{{Key: "$in", Value: openStates}}},
	}, bson.D{{Key: "_id", Value: 1}}, 0)
}

// PurgeCaps forgets the capabilities of the calls whose CapsUntil has passed.
func (n notifyStore) PurgeCaps(ctx context.Context, now time.Time) error {
	return n.s.c(colNotifyItems).updateMany(ctx, kv("caps_until", bson.D{{Key: "$lt", Value: now}}),
		bson.D{
			{Key: "$unset", Value: bson.D{{Key: "targets.$[].cap_hash", Value: ""}, {Key: "caps_until", Value: ""}}},
			{Key: "$inc", Value: kv("version", 1)},
		})
}

func (n notifyStore) DropPerson(ctx context.Context, a core.AccountID, p core.PersonID) error {
	filter := bson.D{{Key: "account_id", Value: string(a)}, {Key: "person_id", Value: string(p)}}
	for _, name := range []string{colNotifyDevices, colNotifySwitches} {
		if err := n.s.c(name).deleteMany(ctx, filter); err != nil {
			return err
		}
	}
	return nil
}

func (n notifyStore) DropModule(ctx context.Context, m core.ModuleID) error {
	for _, name := range []string{colNotifyItems, colNotifySwitches} {
		if err := n.s.c(name).deleteMany(ctx, kv("module_id", string(m))); err != nil {
			return err
		}
	}
	return nil
}

func (n notifyStore) ModuleIDs(ctx context.Context) ([]core.ModuleID, error) {
	seen := map[string]bool{}
	var out []core.ModuleID
	for _, name := range []string{colNotifyItems, colNotifySwitches} {
		c := n.s.c(name)
		res := c.c.Distinct(ctx, "module_id", bson.D{})
		var ids []string
		if err := res.Decode(&ids); err != nil {
			return nil, c.wrap("distinct", err)
		}
		for _, id := range ids {
			if id != "" && !seen[id] {
				seen[id] = true
				out = append(out, core.ModuleID(id))
			}
		}
	}
	return out, nil
}
