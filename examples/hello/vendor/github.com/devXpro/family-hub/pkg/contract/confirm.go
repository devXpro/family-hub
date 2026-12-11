package contract

// Confirmations (docs/CONTRACT.md, "Confirmations"): a module that declares NotifyConfirm in Manifest.Notify asks a
// person to approve something on their phone. It leaves an OutboxItem of kind NotifyConfirm in its outbox, the hub
// pushes it to the person's phone, the phone shows a confirmation sheet and signs the person's decision with a Secure
// Enclave key (after Face ID), and the hub reports the decision with POST /hub/v1/notify/result (NotifyResult.Confirm).
//
// A confirmation may carry a re-seal request (ConfirmReseal): values the module stores sealed to the person's own
// device (SealDevice, package confirm), which the phone opens after the approval and seals again, together with the
// module's Context, to a receiver's short-lived key. Only the receiver can open that envelope.
//
// This file holds the wire types and names only; package confirm has the formats, the checks and the crypto.

// NotifyConfirm is the kind of a confirmation: a value of Manifest.Notify and OutboxItem.Kind. The person gets no
// switch for it: a confirmation is always something the person (or their assistant) just asked for.
const NotifyConfirm = "confirm"

// Who may approve a confirmation (OutboxItem.Requires).
const (
	// RequiresDevice: only a phone of the person that registered its device keys (docs/PUSH.md, "Device keys"),
	// with Face ID. Required with a re-seal request.
	RequiresDevice = "device"
	// RequiresAny: such a phone, or the hub's web app with a passkey (a fresh step-up).
	RequiresAny = "any"
)

// Where a sealed setup or form field is sealed (SetupField.Seal).
const (
	// SealModule (the default, also when SetupField.Seal is empty): to the module's own key (package sealed); the
	// module opens the value.
	SealModule = "module"
	// SealDevice: to the Secure Enclave key of the person's own phone that fills the field (package confirm); the
	// module stores a value it cannot open, and gets it back in the clear only inside a re-seal envelope for a
	// receiver of its own, after the person approved a confirmation. Only the iPhone app fills such a field.
	SealDevice = "device"
)

// States of a confirmation's result (NotifyResult.State), besides ResultNoDevices, ResultExpired, ResultFailed and
// ResultRefused.
const (
	ResultApproved = "approved" // the person approved it (NotifyResult.Confirm says how)
	ResultDenied   = "denied"   // the person denied it
)

// Reasons of a confirmation's ResultFailed and ResultNoDevices (NotifyResult.Reason).
const (
	// ReasonReceiverChanged: the phone has pinned another identity key for this receiver id; it refused (TOFU).
	ReasonReceiverChanged = "receiver_changed"
	// ReasonReceiverKey: the receiver's short-lived key is expired, too long-lived, or not signed by its identity key.
	ReasonReceiverKey = "receiver_key"
	// ReasonOpen: a value of the re-seal request did not open on the phone (sealed for another module, account,
	// person, field or device key, or damaged).
	ReasonOpen = "open"
	// ReasonUntrusted: the person declined to trust a receiver the phone did not know yet.
	ReasonUntrusted = "untrusted"
	// ReasonKeyGone (with ResultNoDevices): no device of the person holds the key the re-seal values are sealed to
	// any more (the phone was removed, reset, or Face ID was enrolled again). The values are lost: ask the person to
	// enter them again.
	ReasonKeyGone = "key_gone"
	// ReasonNoKeys (with ResultNoDevices): the person has no phone that can confirm (no app, or an app too old to
	// register device keys), and the item requires one.
	ReasonNoKeys = "no_keys"
)

// How a decision was made (ConfirmAnswer.Via).
const (
	ViaDevice  = "device"  // a phone signed it with its device signing key, after Face ID
	ViaPasskey = "passkey" // the web app, with a fresh passkey step-up (RequiresAny only)
	ViaSession = "session" // a denial from any signed-in session of the person (never an approval)
)

// Limits of a confirmation. Text lengths count Unicode characters (code points); the others bytes.
const (
	ConfirmMaxLines        = 6    // OutboxItem.Lines
	ConfirmMaxLine         = 120  // each line, 1..120 characters
	ConfirmLifeMin         = 30   // seconds: ExpiresAt - CreatedAt at least
	ConfirmLifeMax         = 900  // seconds: ExpiresAt - CreatedAt at most
	ConfirmMaxValues       = 4    // ConfirmReseal.Values, at least 1
	ConfirmMaxContext      = 1024 // ConfirmReseal.Context, printable ASCII
	ConfirmMaxReceiverName = 40   // ConfirmReceiver.Name, 1..40 characters
	ConfirmMaxPending      = 3    // confirmations open at once per person and module; the next is refused rate_limited
	ConfirmMaxPerHour      = 20   // confirmations per person and module in an hour; the next is refused rate_limited
	ConfirmAnswerGrace     = 15   // seconds after ExpiresAt the hub still takes an answer decided before ExpiresAt
)

// ConfirmReseal is the optional re-seal request of a confirmation: after the person approves, the phone opens Values
// (sealed to its own device key) and seals them, with Context, to Receiver.Key in an envelope only the receiver
// opens. It needs RequiresDevice. Every string is hashed into the request exactly as written (confirm.RequestHash).
type ConfirmReseal struct {
	// Values are 1..ConfirmMaxValues values sealed to the person's device (confirm.ValidDeviceValue), all to the same
	// device key; the hub pushes the confirmation to the phone that holds that key only.
	Values []ConfirmValue `json:"values"`
	// Context is the module's own, at most ConfirmMaxContext bytes of printable ASCII (0x20-0x7E), e.g. its request
	// id, the site and an expiry: the phone copies it into the envelope unchanged, and it is part of the request hash.
	Context string `json:"context,omitempty"`
	// Receiver is who gets the envelope.
	Receiver ConfirmReceiver `json:"receiver"`
}

// ConfirmValue is one value of a re-seal request.
type ConfirmValue struct {
	// Name is the value's key in the envelope, ^[a-z][a-z0-9_]{0,31}$, unique in the request.
	Name string `json:"name"`
	// Field is the field the value was sealed for, which the phone needs to open it: "setup/<key>" for a setup
	// field, "form/<form>/<key>" for a form field (confirm.SetupField, confirm.FormField).
	Field string `json:"field"`
	// Value is the device-sealed value as the module got it: "dsealed.v1.<kid>.<ciphertext>".
	Value string `json:"value"`
}

// ConfirmReceiver names the receiver of a re-seal envelope: a component of the module's own (e.g. a daemon on the
// person's computer) that holds a long-term identity key and makes a short-lived key for each use. Keys are
// base64url without padding of an uncompressed P-256 point (65 bytes, X9.63).
type ConfirmReceiver struct {
	// ID is the module's own id of the receiver, ^[A-Za-z0-9._:-]{1,64}$. The phone pins Identity per (hub, module,
	// ID) the first time the person trusts it; a later different Identity for the same ID is refused. A module that
	// pairs a receiver again with a new identity key gives it a new ID.
	ID string `json:"id"`
	// Name is what the phone shows, 1..ConfirmMaxReceiverName characters, e.g. "Mac (Paseo)".
	Name string `json:"name"`
	// Identity is the receiver's long-term ECDSA P-256 public key.
	Identity string `json:"identity"`
	// Key is the receiver's short-lived P-256 key agreement key, the HPKE recipient of the envelope.
	Key string `json:"key"`
	// KeyExp is when Key expires, Unix seconds; the phone refuses an expired key and one valid for more than
	// confirm.MaxReceiverKeyLife from now.
	KeyExp int64 `json:"key_exp"`
	// KeySig is Identity's ECDSA P-256 SHA-256 signature, r||s (64 bytes) in base64url without padding, over
	// confirm.ReceiverKeyStatement(hub, module, ID, Key, KeyExp).
	KeySig string `json:"key_sig"`
}

// ConfirmAnswer is the decision of a confirmation in its result (NotifyResult.Confirm): with ResultApproved,
// ResultDenied, and a ResultFailed the phone reported. confirm.VerifyAnswer checks a device's signature.
type ConfirmAnswer struct {
	// Via is ViaDevice, ViaPasskey or ViaSession.
	Via string `json:"via"`
	// DecidedAt is when the person decided, Unix milliseconds (the phone's clock for ViaDevice, the hub's otherwise).
	DecidedAt int64 `json:"decided_at"`
	// The rest is for ViaDevice only.
	//
	// DeviceKey is the key id (confirm.KID) of the signing key, DevicePub that key (base64url of the 65-byte point).
	// A module that wants to may pin it per person on first sight.
	DeviceKey string `json:"device_key,omitempty"`
	DevicePub string `json:"device_pub,omitempty"`
	// Request is the request hash (confirm.RequestHash) the phone signed, base64url without padding.
	Request string `json:"request,omitempty"`
	// Sig is the signature, r||s in base64url without padding, over confirm.Decision.Statement.
	Sig string `json:"sig,omitempty"`
	// Envelope is the re-seal envelope ("fhenv.v1.<kid>.<ciphertext>"), only with ResultApproved and a re-seal
	// request. Hand it to the receiver; the module cannot open it.
	Envelope string `json:"envelope,omitempty"`
}
