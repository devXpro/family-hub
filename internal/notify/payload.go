package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/devXpro/family-hub/internal/pushrelay"
)

// Plain is the JSON inside a sealed payload (docs/PUSH.md, "The sealed payload"). Empty fields are left out; the
// field order is the one of docs/snippets/push-vector.json.
type Plain struct {
	V          int    `json:"v"`
	Hub        string `json:"hub"`
	Kind       string `json:"kind"` // contract.NotifyCall, contract.NotifyAlert, contract.NotifyConfirm or KindTest
	ID         string `json:"id"`
	Module     string `json:"module,omitempty"`
	ModuleName string `json:"module_name,omitempty"`
	Title      string `json:"title,omitempty"`
	Subtitle   string `json:"subtitle,omitempty"`
	Body       string `json:"body,omitempty"`
	Speech     string `json:"speech,omitempty"`
	URL        string `json:"url,omitempty"`
	Live       string `json:"live,omitempty"` // alerts: a live session of module (docs/CONTRACT.md, "Live sessions")
	Urgent     bool   `json:"urgent,omitempty"`
	Code       string `json:"code,omitempty"` // confirmations: the code the sheet shows
	T0         int64  `json:"t0,omitempty"`   // calls: when the hub sent the push, Unix milliseconds
	Exp        int64  `json:"exp,omitempty"`  // calls: when it stops ringing; confirmations: their end
	Cap        string `json:"cap,omitempty"`  // calls and confirmations: the device's own capability
	API        string `json:"api,omitempty"`  // calls and confirmations: the public API
	// quiet is a hub alert without a sound (Item.Quiet), and collapse the collapse id of a hub alert of a group
	// (Item.Collapse). On Apple they change the outer payload and the request only, never the sealed JSON; an Android
	// phone's push has no place for them but the sealed JSON (fcmPlain).
	quiet    bool
	collapse string
}

// fcmPlain is the sealed JSON of an Android phone's push: Plain, then what an iPhone's push says outside the seal,
// which an FCM data message holds only in the clear (docs/PUSH.md, "Android"): quiet, as a quiet alert's aps has no
// sound, and collapse, as its apns-collapse-id. Empty fields are left out.
type fcmPlain struct {
	Plain
	Quiet    bool   `json:"quiet,omitempty"`
	Collapse string `json:"collapse,omitempty"`
}

// sealedJSON is the JSON sealed in a push of shape: p, and for shapeFCM its quiet and collapse too.
func sealedJSON(p Plain, shape string) ([]byte, error) {
	var v any = p
	if shape == shapeFCM {
		v = fcmPlain{Plain: p, Quiet: p.quiet, Collapse: p.collapse}
	}
	b, err := marshal(v)
	if err != nil {
		return nil, fmt.Errorf("notify: encode the payload: %w", err)
	}
	return b, nil
}

// KindTest is the kind of a hub-originated test call or alert in a payload: no module, no title.
const KindTest = "test"

// PayloadVersion is Plain.V.
const PayloadVersion = 1

// The app's own strings an alert falls back to when its Notification Service Extension cannot open the payload.
const (
	locTitle = "PUSH_TITLE"
	locBody  = "PUSH_BODY"
)

// Interruption levels of an alert.
const (
	levelActive        = "active"
	levelTimeSensitive = "time-sensitive"
	levelPassive       = "passive" // a quiet hub alert: no sound, no banner of its own
)

// ellipsis ends a text the hub shortened to fit the push.
const ellipsis = "…"

// errTooLarge: the payload does not fit Apple's limit even with body and speech dropped. It cannot happen within the
// contract's limits (TestPayloadWorstCaseFits): the texts are cleaned at intake (cleanText), the url holds no character
// JSON escapes (httpsURL), and marshal writes '<', '>' and '&' as they are.
var errTooLarge = errors.New("notify: the payload does not fit the push")

// marshal is json.Marshal without HTML escaping, which would write each '<', '>' and '&' in six bytes and break the
// size budget (SR1-10). JSON readers take both forms alike.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

type alertPayload struct {
	APS aps    `json:"aps"`
	R   string `json:"r"`
	S   string `json:"s"`
}

type aps struct {
	Alert             apsAlert `json:"alert"`
	Sound             string   `json:"sound,omitempty"` // "default"; none for a quiet hub alert
	MutableContent    int      `json:"mutable-content"`
	InterruptionLevel string   `json:"interruption-level"`
}

type apsAlert struct {
	TitleLocKey string `json:"title-loc-key"`
	LocKey      string `json:"loc-key"`
}

type voipPayload struct {
	R string `json:"r"`
	S string `json:"s"`
}

// sealTarget is the device a payload is sealed for.
type sealTarget struct {
	key    []byte
	bundle string
	device string
}

// shapeFCM is the payload of an Android device's push, a call or an alert alike: {"r","s"} as a VoIP push's, sent as
// an FCM data message, which holds pushrelay.MaxFCMData bytes of keys and values (pushrelay.FCMDataSize). With a
// device id of 64 characters that is 11 blocks of sealed plaintext, as an alert's on Apple, where a VoIP push holds 14.
const shapeFCM = "fcm"

// Payload is the push payload of p for t: the outer JSON of shape (pushrelay.PushAlert, PushVoIP, or shapeFCM) around
// p sealed with t's key, at most pushrelay.MaxPayload[shape] bytes (for shapeFCM, MaxFCMData as FCM counts them). When
// it would be larger, p's body is shortened, then its speech, each ending in "…".
func buildPayload(p Plain, shape string, t sealTarget) ([]byte, error) {
	limit, ok := pushrelay.MaxPayload[shape]
	size := func(outer []byte, _ string) int { return len(outer) }
	if shape == shapeFCM {
		limit, ok = pushrelay.MaxFCMData, true
		size = func(_ []byte, s string) int { return pushrelay.FCMDataSize(t.device, s) }
	}
	if !ok {
		return nil, fmt.Errorf("notify: unknown push type %q", shape)
	}
	pushType := shape
	if shape == shapeFCM {
		pushType = pushrelay.PushVoIP // the same {"r","s"}
	}
	fits := func(p Plain) (bool, error) {
		plain, err := sealedJSON(p, shape)
		if err != nil {
			return false, err
		}
		s := strings.Repeat("A", sealedSize(len(plain)))
		outer, err := outerPayload(pushType, timeSensitive(p), p.quiet, t.device, s)
		if err != nil {
			return false, err
		}
		return size(outer, s) <= limit, nil
	}
	p, err := fit(p, fits)
	if err != nil {
		return nil, err
	}
	plain, err := sealedJSON(p, shape)
	if err != nil {
		return nil, err
	}
	s, err := Seal(t.key, t.bundle, t.device, plain)
	if err != nil {
		return nil, err
	}
	return outerPayload(pushType, timeSensitive(p), p.quiet, t.device, s)
}

// timeSensitive says whether the alert of p breaks through Focus: an urgent alert, and a confirmation the hub marked
// urgent (the first contract.ConfirmUrgentPerHour of an hour, per person and module).
func timeSensitive(p Plain) bool { return p.Urgent }

// outerPayload is the JSON Apple gets: the alert's aps with the app's fallback strings, or a VoIP push's r and s only.
// A quiet alert has no sound and is passive.
func outerPayload(pushType string, urgent, quiet bool, device, s string) ([]byte, error) {
	var v any = voipPayload{R: device, S: s}
	if pushType == pushrelay.PushAlert {
		level, sound := levelActive, "default"
		switch {
		case quiet:
			level, sound = levelPassive, ""
		case urgent:
			level = levelTimeSensitive
		}
		v = alertPayload{APS: aps{Alert: apsAlert{TitleLocKey: locTitle, LocKey: locBody}, Sound: sound,
			MutableContent: 1, InterruptionLevel: level}, R: device, S: s}
	}
	b, err := marshal(v)
	if err != nil {
		return nil, fmt.Errorf("notify: encode the push: %w", err)
	}
	return b, nil
}

// fit returns p, or p with its body and then its speech shortened as little as needed for fits.
func fit(p Plain, fits func(Plain) (bool, error)) (Plain, error) {
	ok, err := fits(p)
	if err != nil || ok {
		return p, err
	}
	for _, field := range []*string{&p.Body, &p.Speech} {
		runes := []rune(*field)
		if len(runes) == 0 {
			continue
		}
		cut := func(n int) string {
			return strings.TrimRightFunc(string(runes[:n]), unicode.IsSpace) + ellipsis
		}
		// The longest prefix that fits, by bisection: the size grows with the prefix.
		lo, hi := -1, len(runes)-1 // lo fits (-1: nothing yet), hi+1 does not
		for lo < hi {
			mid := (lo + hi + 1) / 2
			*field = cut(mid)
			ok, err := fits(p)
			if err != nil {
				return p, err
			}
			if ok {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		if lo >= 0 {
			*field = cut(lo)
			return p, nil
		}
		*field = ""
		if ok, err := fits(p); err != nil || ok {
			return p, err
		}
	}
	return p, errTooLarge
}
