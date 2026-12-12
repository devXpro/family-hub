// Package pushrelay is the push relay of docs/PUSH.md ("The relay"): a small stateless server that sends Apple's pushes
// to the official app with the developer team's key on behalf of any hub, so that the key lives in one place only, and
// Firebase Cloud Messaging's to an Android app with its Firebase project's service account. A relay may hold either or
// both. A hub signs every request with an Ed25519 key of its own; the relay knows a hub by that key alone, sees device
// tokens and sealed payloads, and keeps nothing.
//
// This file is the wire between a hub and the relay: the request, the answers and the signature. The hub's client and
// the relay's server both use it.
package pushrelay

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The wire:
//
//	POST /v1/send
//	Authorization: Push <public key>.<unix seconds>.<signature>     (base64url without padding; decimal)
//	Content-Type: application/json
//	{"token":"<hex>","env":"production","push_type":"voip","topic":"<bundle>.voip","priority":10,
//	 "expiration":1765357245,"collapse_id":"","id":"<uuid>","payload":{"r":"…","s":"…"}}
//
// The signature is Ed25519 by the hub's key over
//
//	"family hub push relay v1\n" + method + "\n" + path + "\n" + unix seconds + "\n" + hex(SHA-256(body))
//
// and the time must be within Skew of the relay's clock. 200 is Apple's own answer to the push (Answer), whatever it
// was; any other status is the relay's refusal (Refusal) and the push never reached Apple.
const (
	// SendPath is the relay's one sending endpoint.
	SendPath = "/v1/send"
	// InfoPath answers Info.
	InfoPath = "/v1/info"
	// HealthPath answers 200 once the relay serves.
	HealthPath = "/healthz"
	// Scheme is the Authorization scheme of a request.
	Scheme = "Push"
	// Skew is how far a request's time may be from the relay's clock.
	Skew = 60 * time.Second
	// MaxRequest bounds the body of a request: the payload and the fields around it.
	MaxRequest = 8 << 10

	// label begins every message a hub signs for the relay, so that no other signature of the same key can pass.
	label = "family hub push relay v1"
)

// Push types. On FCM a "voip" push is a call: a high-priority data message that lives until the ring ends.
const (
	PushAlert = "alert"
	PushVoIP  = "voip"
)

// Services a push goes through: Apple's (the default, "" too), or Firebase Cloud Messaging for an Android app.
const (
	ServiceAPNs = "apns"
	ServiceFCM  = "fcm"
)

// MaxFCMData is FCM's limit for a data message: its keys and values together (FCMDataSize).
const MaxFCMData = 4096

// FCMDataSize is what FCM counts of the data payload {"r": r, "s": s}: its keys and values, in bytes.
func FCMDataSize(r, s string) int { return len("r") + len(r) + len("s") + len(s) }

// fcmToken is the shape of an FCM registration token (or of a Firebase installation id): letters, digits, '_', '-'
// and ':'. Google names no length; 1024 leaves room and bounds the request.
var fcmToken = regexp.MustCompile(`^[A-Za-z0-9_:-]+$`)

// Bounds of an FCM token's length.
const (
	minFCMToken = 16
	maxFCMToken = 1024
)

// ValidFCMToken reports whether t has the shape of an FCM registration token.
func ValidFCMToken(t string) bool {
	return len(t) >= minFCMToken && len(t) <= maxFCMToken && fcmToken.MatchString(t)
}

// Apple's environments.
const (
	EnvProduction = "production"
	EnvSandbox    = "sandbox"
)

// MaxPayload is Apple's limit for the payload of a push of each type.
var MaxPayload = map[string]int{PushAlert: 4096, PushVoIP: 5120}

// SendRequest is the body of POST /v1/send: one push, as the relay sends it to Apple.
//
// With Service ServiceFCM: Token is the FCM registration token as the app got it (ValidFCMToken), Env, CollapseID and ID
// are empty, Topic is the Android app's applicationId (one of the relay's FCM apps), and Payload is {"r","s"} for both
// push types, at most MaxFCMData as FCM counts it (FCMDataSize).
type SendRequest struct {
	Service    string          `json:"service,omitempty"`     // "" or ServiceAPNs: Apple; ServiceFCM: FCM
	Token      string          `json:"token"`                 // the device's token, hex (Apple's)
	Env        string          `json:"env"`                   // EnvProduction or EnvSandbox (Apple's)
	PushType   string          `json:"push_type"`             // PushAlert or PushVoIP
	Topic      string          `json:"topic"`                 // one of the relay's topics; "<bundle>.voip" for PushVoIP
	Priority   int             `json:"priority"`              // 10, or 5
	Expiration int64           `json:"expiration"`            // Unix seconds; 0: at once or never
	CollapseID string          `json:"collapse_id,omitempty"` // at most 64 bytes
	ID         string          `json:"id,omitempty"`          // the apns-id, a UUID
	Payload    json.RawMessage `json:"payload"`               // a JSON object of at most MaxPayload[PushType] bytes
}

// Answer is the relay's 200: what Apple, or FCM, answered (FCM's error code as the reason: "UNREGISTERED").
type Answer struct {
	Status int    `json:"status"`
	Reason string `json:"reason,omitempty"`
	APNsID string `json:"apns_id,omitempty"`
}

// Refusal is the relay's own refusal, any status but 200: the push never reached Apple.
type Refusal struct {
	Error string `json:"error"` // one of the Refused* codes
	Words string `json:"words"` // a sentence for people
}

// Codes of a Refusal.
const (
	RefusedUnauthorized = "unauthorized"     // 401: no, a malformed or a wrong signature, or a time off by more than Skew
	RefusedBadRequest   = "bad_request"      // 400: the body breaks a rule of SendRequest
	RefusedTopic        = "topic"            // 403: the relay does not serve the topic
	RefusedEnv          = "env"              // 403: the relay does not serve the environment (its key is for another)
	RefusedTooLarge     = "too_large"        // 413: the payload or the request is too large
	RefusedRateLimited  = "rate_limited"     // 429 with Retry-After
	RefusedKey          = "refused"          // 502: Apple (or Google) refuses the relay's key; try again much later
	RefusedUnreachable  = "apns_unreachable" // 502: Apple could not be reached
	// RefusedFCMUnreachable is 502: FCM, or Google's token endpoint, could not be reached.
	RefusedFCMUnreachable = "fcm_unreachable"
)

// Info is the answer of GET /v1/info.
type Info struct {
	Version string   `json:"version"`
	Topics  []string `json:"topics,omitempty"` // Apple's; none on a relay without APNs
	Envs    []string `json:"envs,omitempty"`   // the environments the relay's key serves: EnvProduction, EnvSandbox
	FCM     []string `json:"fcm,omitempty"`    // the Android apps (applicationIds) the relay sends FCM messages to
}

// Authorization is the Authorization header of a request with this method, path and body at now, signed by the hub's
// key (sign is the key's ed25519.Sign).
func Authorization(pub ed25519.PublicKey, sign func([]byte) []byte, method, path string, body []byte, now time.Time) string {
	ts := now.Unix()
	enc := base64.RawURLEncoding
	return Scheme + " " + enc.EncodeToString(pub) + "." + strconv.FormatInt(ts, 10) + "." +
		enc.EncodeToString(sign(message(method, path, ts, body)))
}

// message is what a hub signs for a request.
func message(method, path string, ts int64, body []byte) []byte {
	sum := sha256.Sum256(body)
	return []byte(label + "\n" + method + "\n" + path + "\n" + strconv.FormatInt(ts, 10) + "\n" + hex.EncodeToString(sum[:]))
}

// Errors of Verify.
var (
	ErrNotSigned = errors.New("the request is not signed (Authorization: Push <key>.<time>.<signature>)")
	ErrClock     = errors.New("the request's time is more than 60 s off the relay's: check the hub's clock")
	ErrSignature = errors.New("the signature does not match the request")
)

// Verify checks a request's Authorization header against its method, path and body at now, and returns the public
// key that signed it.
func Verify(header, method, path string, body []byte, now time.Time) (ed25519.PublicKey, error) {
	pub, _, err := verify(header, method, path, body, now)
	return pub, err
}

// verify is Verify that returns the signature too: the relay remembers it to refuse the same request sent again. One
// key's signature of one message is the only one that verifies (Go's Ed25519 refuses non-canonical signatures).
func verify(header, method, path string, body []byte, now time.Time) (ed25519.PublicKey, [ed25519.SignatureSize]byte, error) {
	var signature [ed25519.SignatureSize]byte
	scheme, cred, _ := strings.Cut(header, " ")
	parts := strings.Split(cred, ".")
	if !strings.EqualFold(scheme, Scheme) || len(parts) != 3 {
		return nil, signature, ErrNotSigned
	}
	pub, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	ts, err2 := strconv.ParseInt(parts[1], 10, 64)
	sig, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || len(pub) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return nil, signature, ErrNotSigned
	}
	if off := now.Sub(time.Unix(ts, 0)); off > Skew || off < -Skew {
		return nil, signature, ErrClock
	}
	if !ed25519.Verify(pub, message(method, path, ts, body), sig) {
		return nil, signature, ErrSignature
	}
	copy(signature[:], sig)
	return pub, signature, nil
}
