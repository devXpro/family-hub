package pushrelay

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"regexp"
)

// The payloads the relay sends: exactly the hub's (internal/notify), so that whoever signs a request, the official app
// gets only a sealed payload it opens or drops, and at worst shows its own fallback words. The relay checks their shape
// and never looks inside s.
//
//	voip:  {"r":"<device id>","s":"<sealed>"}
//	alert: {"aps":{"alert":{"title-loc-key":"PUSH_TITLE","loc-key":"PUSH_BODY"},"sound":"default","mutable-content":1,
//	        "interruption-level":"active"|"time-sensitive"},"r":"<device id>","s":"<sealed>"}
const (
	// MaxSealed bounds s: the standard base64 of the largest sealed payload a VoIP push holds (a 12-byte nonce,
	// 14 blocks of 256 bytes and a 16-byte tag; one block more is over Apple's 5120 bytes).
	MaxSealed = 4816

	alertTitleKey      = "PUSH_TITLE"
	alertBodyKey       = "PUSH_BODY"
	alertSound         = "default"
	levelActive        = "active"
	levelTimeSensitive = "time-sensitive"
)

// devicePattern is the shape of a hub's device id, r.
var devicePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

type voipShape struct {
	R string `json:"r"`
	S string `json:"s"`
}

type alertShape struct {
	APS struct {
		Alert struct {
			TitleLocKey string `json:"title-loc-key"`
			LocKey      string `json:"loc-key"`
		} `json:"alert"`
		Sound             string `json:"sound"`
		MutableContent    int    `json:"mutable-content"`
		InterruptionLevel string `json:"interruption-level"`
	} `json:"aps"`
	R string `json:"r"`
	S string `json:"s"`
}

// canonicalPayload checks that raw is a payload of pushType's shape and returns it as the relay sends it to Apple:
// encoded again, in the hub's own field order, so that no duplicate key, other spelling or extra field reaches Apple.
// For the hub's own payloads that is the very bytes it sent.
func canonicalPayload(pushType string, raw []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var v any
	switch pushType {
	case PushVoIP:
		var p voipShape
		if dec.Decode(&p) != nil || !sealedShape(p.R, p.S) {
			return nil, false
		}
		v = p
	case PushAlert:
		var p alertShape
		if dec.Decode(&p) != nil || !sealedShape(p.R, p.S) {
			return nil, false
		}
		a := p.APS
		if a.Alert.TitleLocKey != alertTitleKey || a.Alert.LocKey != alertBodyKey || a.Sound != alertSound ||
			a.MutableContent != 1 || a.InterruptionLevel != levelActive && a.InterruptionLevel != levelTimeSensitive {
			return nil, false
		}
		v = p
	default:
		return nil, false
	}
	out, err := json.Marshal(v)
	return out, err == nil
}

// fcmData checks that raw is the payload of an FCM push, {"r","s"} exactly as a VoIP push's, and returns it as FCM's
// data and its size as FCM counts it (FCMDataSize).
func fcmData(raw []byte) (data map[string]string, size int, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p voipShape
	if dec.Decode(&p) != nil || dec.More() || !sealedShape(p.R, p.S) {
		return nil, 0, false
	}
	return map[string]string{"r": p.R, "s": p.S}, FCMDataSize(p.R, p.S), true
}

// sealedShape: r is a device id; s is standard, padded base64 of at most MaxSealed characters.
func sealedShape(r, s string) bool {
	if !devicePattern.MatchString(r) || s == "" || len(s) > MaxSealed {
		return false
	}
	_, err := base64.StdEncoding.Strict().DecodeString(s)
	return err == nil
}
