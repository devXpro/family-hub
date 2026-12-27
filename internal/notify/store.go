package notify

import (
	"context"
	"errors"
	"time"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Device is one install of the app (or of its watch app) for one person on this hub (docs/PUSH.md, "Devices").
type Device struct {
	ID         string // the app's own id for this hub, ^[A-Za-z0-9_-]{16,64}$
	Account    core.AccountID
	Person     core.PersonID
	Platform   string // PlatformIOS, PlatformWatchOS or PlatformAndroid
	Bundle     string
	Env        string // pushrelay.EnvProduction or EnvSandbox
	VoIPToken  string // hex; an Apple device always has one, an Android device never
	AlertToken string // hex; optional, an iPhone's or a watch's own; an Android device never
	// FCMToken is an Android device's FCM registration token, as the app got it (case matters): its calls and alerts
	// both; optional, and never an Apple device's.
	FCMToken string
	// SealKey is the device's key of sealed payloads. The store keeps it sealed with the hub's settings key; nil when
	// it cannot be opened any more (a new settings key).
	SealKey []byte
	Name    string // DeviceIPhone, DeviceWatch or DeviceAndroid
	Ring    bool
	// SecretHash is the sha256 of the device's secret (the credential of its own token updates).
	SecretHash []byte
	// CredentialID is the passkey the registering session signed in with; nil when the session did not say.
	CredentialID []byte
	CreatedAt    time.Time
	LastUsedAt   time.Time
	// Keys are the public parts of a phone's hardware-held keys, an iPhone's Secure Enclave or an Android phone's
	// Keystore (docs/PUSH.md, "Device keys"); nil: the device cannot confirm.
	Keys *DeviceKeys
	// ConfirmFeatures are the kinds of confirmation beyond the basic ones that the device's app said it can approve
	// (docs/PUSH.md, "confirm_features"), only those the hub knows (confirmFeatures), sorted, without repeats; nil:
	// none.
	ConfirmFeatures []string
	// Lang is the BCP 47 tag of the language the device's app shows the hub in ("" when it said none): the hub's own
	// alerts (SendHubAlert) are written in it.
	Lang string
}

// DeviceKeys are a device's two public keys, each the 65-byte uncompressed P-256 point, and when they were set.
type DeviceKeys struct {
	Sign  []byte // verifies the device's decisions on confirmations
	Agree []byte // the key agreement key bundles are sealed to
	SetAt time.Time
}

// Switch is a person's own switches of one module's kinds; nil is never set, which is on.
type Switch struct {
	Account core.AccountID
	Person  core.PersonID
	Module  core.ModuleID
	Alert   *bool
	Call    *bool
	// Confirm is the push of the module's confirmations: off, they go to no phone's lock screen (TargetQuiet), and
	// wait in the app's list and on the web until they expire. It never refuses or denies one.
	Confirm *bool
}

// States of an Item.
const (
	StatePending = "pending" // not sent yet, or sent again at NextAt
	StateRinging = "ringing" // a call that rings on at least one device
	StateDone    = "done"    // Result is final
)

// States of a target's push.
const (
	TargetPending = "pending" // to be sent (again)
	TargetSent    = "sent"    // Apple accepted it
	TargetDropped = "dropped" // the device or its token is gone
	TargetFailed  = "failed"  // refused for good
	// TargetQuiet is a device that can confirm but takes no alerts: it gets no push, and answers from the app's list
	// of open confirmations (GET /api/me/confirms).
	TargetQuiet = "quiet"
)

// Item is one notification: a module's outbox item, or a test of the hub's own (Test, no Module).
type Item struct {
	ID       string        // the notification id, ntf_…: the payload's id and the call's id
	Module   core.ModuleID // empty for a test
	ItemID   string        // the module's id of the item; a test's is ID
	Account  core.AccountID
	Person   core.PersonID
	Kind     string // contract.NotifyAlert, contract.NotifyCall or contract.NotifyConfirm
	Test     bool
	Device   string // a test's one device
	Title    string
	Subtitle string
	Body     string
	Speech   string
	URL      string
	Live     string // an alert's live session (contract.OutboxItem.Live), its id
	Urgent   bool
	RingFor  int // seconds; 0 is contract.ItemRingDefault
	// CreatedAt is the module's; ExpiresAt is when the item stops being worth delivering; TakenAt is when the hub
	// stored it.
	CreatedAt time.Time
	ExpiresAt time.Time
	TakenAt   time.Time
	State     string
	NextAt    time.Time // the next round, while State is not done
	Attempts  int       // rounds that sent something
	Targets   []Target
	Call      *Call
	Confirm   *Confirm // a confirmation's (Kind contract.NotifyConfirm)
	Result    *Result
	// ResultPending: the module has not taken the result yet (POST /hub/v1/notify/result).
	ResultPending  bool
	ResultNextAt   time.Time
	ResultAttempts int
	// CapsUntil is when the call's capabilities are forgotten; nil while it rings, or when there is none.
	CapsUntil *time.Time
	// ForgetAt is when the store forgets the item, its id included.
	ForgetAt time.Time
	// Version counts the item's writes: UpdateItem writes only over the version it read.
	Version int
	// Hub is an alert of the hub's own (SendHubAlert): no Module, no switch, no result.
	Hub bool
	// Quiet is a hub alert that comes without a sound.
	Quiet bool
	// OwnersOnly is a hub alert for the account's owners only: a person who is no longer one when a round delivers it
	// gets nothing (refused person).
	OwnersOnly bool
	// Collapse is the apns-collapse-id of a hub alert of a group (HubAlert.Group); "": its own id.
	Collapse string
}

// Target is one device of an item.
type Target struct {
	Device  string
	Name    string // the device's kind, for the result of a call answered on it
	Status  string
	CapHash []byte // calls: the sha256 of the device's capability
}

// States of a Call; the final ones are the results of the same names.
const (
	CallRinging  = "ringing"
	CallAnswered = contract.ResultAnswered
	CallDeclined = contract.ResultDeclined
	CallMissed   = contract.ResultMissed
)

// Call is the state of a call (docs/PUSH.md, "Calls").
type Call struct {
	T0      time.Time // when the hub first sent it
	Exp     time.Time // when it stops ringing
	State   string
	By      string // the kind of device it was answered or declined on
	EndedAt *time.Time
}

// Confirm is the state of a confirmation (docs/CONTRACT.md, "Confirmations").
type Confirm struct {
	// Item is the module's item exactly as the hub took it, never cleaned: the phone hashes what the hub hands it
	// (confirm.RequestHash). It is forgotten when the confirmation ends.
	Item contract.OutboxItem
	// KID is the key id of the device key the item's bundle is sealed to (confirm.BundleKID); "" without a bundle.
	KID string
	// Admitted: the checks and the limits passed and the devices were chosen (Targets, each with a capability).
	Admitted bool
}

// Result is what became of an item (contract.NotifyResult).
type Result struct {
	State  string
	Reason string
	Device string
	At     time.Time
	// Confirm is a confirmation's decision. Its envelope and minted bundle are forgotten once the module took the
	// result.
	Confirm *contract.ConfirmAnswer
}

// Store keeps the devices, the switches and the items. Lookups of something missing are core.ErrNotFound.
type Store interface {
	// PutDevice inserts or replaces the device d.ID.
	PutDevice(ctx context.Context, d Device) error
	// AddDevice inserts the new device d unless its person has limit devices or more: ErrTooManyDevices then, also
	// when requests in parallel race for the last place; core.ErrConflict when the id is taken.
	AddDevice(ctx context.Context, d Device, limit int) error
	GetDevice(ctx context.Context, id string) (Device, error)
	// ListDevices returns person p's devices, the oldest first.
	ListDevices(ctx context.Context, p core.PersonID) ([]Device, error)
	// DeleteDevice deletes a device; a missing one is core.ErrNotFound.
	DeleteDevice(ctx context.Context, id string) error
	// DeleteDeviceWithVoIPToken deletes device id only while its VoIP token is still token; a missing device, or one
	// whose token has changed meanwhile, is core.ErrNotFound and stays.
	DeleteDeviceWithVoIPToken(ctx context.Context, id, token string) error
	// DeleteDeviceWithFCMToken is DeleteDeviceWithVoIPToken for an Android device's FCM token.
	DeleteDeviceWithFCMToken(ctx context.Context, id, token string) error
	// BoundDevices returns every device that remembers a passkey, with its ID, Account, Person and CredentialID only.
	BoundDevices(ctx context.Context) ([]Device, error)
	// DevicesWithToken returns every device of the hub whose VoIP or alert token is token.
	DevicesWithToken(ctx context.Context, token string) ([]Device, error)
	// DevicesWithFCMToken returns every device of the hub whose FCM token is token: an FCM token is matched against FCM
	// tokens only, never an APNs one (an APNs token in hex is a valid FCM token too).
	DevicesWithFCMToken(ctx context.Context, token string) ([]Device, error)
	// ClearToken clears the VoIP token and the alert token of device id that are token; a missing one is not an
	// error.
	ClearToken(ctx context.Context, id, token string) error
	// ClearFCMToken clears the FCM token of device id while it is token; a missing one is not an error.
	ClearFCMToken(ctx context.Context, id, token string) error
	// TouchDevice sets a device's LastUsedAt; a missing one is not an error.
	TouchDevice(ctx context.Context, id string, at time.Time) error
	// ClearAlertToken drops a device's alert token; a missing one is not an error.
	ClearAlertToken(ctx context.Context, id string) error

	// ListSwitches returns person p's switches in account a.
	ListSwitches(ctx context.Context, a core.AccountID, p core.PersonID) ([]Switch, error)
	// PutSwitch inserts or replaces the switch of (s.Account, s.Person, s.Module).
	PutSwitch(ctx context.Context, s Switch) error

	// InsertItem stores a new item; core.ErrConflict when its (Module, ItemID) is taken.
	InsertItem(ctx context.Context, it Item) error
	GetItem(ctx context.Context, id string) (Item, error)
	// UpdateItem replaces the item it.ID if its stored Version is it.Version, and stores Version+1; another version, or
	// an item that is gone, is core.ErrConflict.
	UpdateItem(ctx context.Context, it Item) error
	// DueModules returns the modules (and "" for the hub's own tests) that have items not done whose NextAt is not
	// after now.
	DueModules(ctx context.Context, now time.Time) ([]core.ModuleID, error)
	// ListDue returns at most limit items of module m ("": the tests) that are not done and whose NextAt is not after
	// now, the oldest NextAt first.
	ListDue(ctx context.Context, m core.ModuleID, now time.Time, limit int) ([]Item, error)
	// ListResultsDue returns at most limit items of module m whose result is pending and due at now, the oldest first.
	ListResultsDue(ctx context.Context, m core.ModuleID, now time.Time, limit int) ([]Item, error)
	// CountOpen counts the items of module m that are not done, up to limit.
	CountOpen(ctx context.Context, m core.ModuleID, limit int) (int, error)
	// ListOpen returns the items of person p of account a that are not done.
	ListOpen(ctx context.Context, a core.AccountID, p core.PersonID) ([]Item, error)
	// PurgeCaps forgets the capabilities of the calls whose CapsUntil is before now.
	PurgeCaps(ctx context.Context, now time.Time) error

	// DropPerson deletes person p's devices and switches (p of account a).
	DropPerson(ctx context.Context, a core.AccountID, p core.PersonID) error
	// DropModule deletes module m's items and switches.
	DropModule(ctx context.Context, m core.ModuleID) error
	// ModuleIDs returns the modules the store holds items or switches of.
	ModuleIDs(ctx context.Context) ([]core.ModuleID, error)
}

// ErrTooManyDevices is AddDevice's refusal: the person has the most devices allowed.
var ErrTooManyDevices = errors.New("notify: the person has too many devices")
