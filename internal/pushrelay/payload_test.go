package pushrelay

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestOnlyTheHubsPayloadShapes: a VoIP payload is exactly r and s, an alert exactly the hub's aps with r and s; any
// other payload is 400 bad_request and nothing reaches Apple.
func TestOnlyTheHubsPayloadShapes(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	aps := func(alert, rest string) string {
		return `{"aps":{"alert":` + alert + `,` + rest + `},"r":"` + deviceID + `","s":"` + sealed + `"}`
	}
	const (
		goodAlert = `{"title-loc-key":"PUSH_TITLE","loc-key":"PUSH_BODY"}`
		goodRest  = `"sound":"default","mutable-content":1,"interruption-level":"active"`
	)
	for name, tc := range map[string]struct {
		pushType, payload string
	}{
		"voip: another field":          {PushVoIP, `{"r":"` + deviceID + `","s":"` + sealed + `","url":"https://evil.example"}`},
		"voip: an aps":                 {PushVoIP, `{"aps":{},"r":"` + deviceID + `","s":"` + sealed + `"}`},
		"voip: no r":                   {PushVoIP, `{"s":"` + sealed + `"}`},
		"voip: no s":                   {PushVoIP, `{"r":"` + deviceID + `"}`},
		"voip: r of 15":                {PushVoIP, string(voipJSON(strings.Repeat("r", 15), sealed))},
		"voip: r of 65":                {PushVoIP, string(voipJSON(strings.Repeat("r", 65), sealed))},
		"voip: r with a dot":           {PushVoIP, string(voipJSON("dev1.Abcdefgh_123", sealed))},
		"voip: r a number":             {PushVoIP, `{"r":1234567890123456,"s":"` + sealed + `"}`},
		"voip: s empty":                {PushVoIP, string(voipJSON(deviceID, ""))},
		"voip: s plain text":           {PushVoIP, string(voipJSON(deviceID, "Call me back"))},
		"voip: s unpadded":             {PushVoIP, string(voipJSON(deviceID, "U0VBTEVEUEFZTE9BRA"))},
		"voip: s base64url":            {PushVoIP, string(voipJSON(deviceID, "-_-_"))},
		"voip: s with stray bits":      {PushVoIP, string(voipJSON(deviceID, "QR=="))},
		"voip: s too long":             {PushVoIP, string(voipJSON(deviceID, strings.Repeat("A", MaxSealed+4)))},
		"voip: the alert's shape":      {PushVoIP, aps(goodAlert, goodRest)},
		"alert: the voip's shape":      {PushAlert, string(voipJSON(deviceID, sealed))},
		"alert: a plaintext title":     {PushAlert, aps(`{"title":"Sign in","title-loc-key":"PUSH_TITLE","loc-key":"PUSH_BODY"}`, goodRest)},
		"alert: a string":              {PushAlert, aps(`"Sign in at https://evil.example"`, goodRest)},
		"alert: another title key":     {PushAlert, aps(`{"title-loc-key":"OTHER","loc-key":"PUSH_BODY"}`, goodRest)},
		"alert: another body key":      {PushAlert, aps(`{"title-loc-key":"PUSH_TITLE","loc-key":"OTHER"}`, goodRest)},
		"alert: loc-args":              {PushAlert, aps(`{"title-loc-key":"PUSH_TITLE","loc-key":"PUSH_BODY","loc-args":["x"]}`, goodRest)},
		"alert: no sound":              {PushAlert, aps(goodAlert, `"mutable-content":1,"interruption-level":"active"`)},
		"alert: another sound":         {PushAlert, aps(goodAlert, `"sound":"alarm.caf","mutable-content":1,"interruption-level":"active"`)},
		"alert: not mutable":           {PushAlert, aps(goodAlert, `"sound":"default","mutable-content":0,"interruption-level":"active"`)},
		"alert: mutable as a string":   {PushAlert, aps(goodAlert, `"sound":"default","mutable-content":"1","interruption-level":"active"`)},
		"alert: critical":              {PushAlert, aps(goodAlert, `"sound":"default","mutable-content":1,"interruption-level":"critical"`)},
		"alert: passive":               {PushAlert, aps(goodAlert, `"sound":"default","mutable-content":1,"interruption-level":"passive"`)},
		"alert: no interruption level": {PushAlert, aps(goodAlert, `"sound":"default","mutable-content":1`)},
		"alert: a badge":               {PushAlert, aps(goodAlert, goodRest+`,"badge":9`)},
		"alert: a url beside":          {PushAlert, strings.TrimSuffix(aps(goodAlert, goodRest), "}") + `,"url":"https://evil.example"}`},
		"alert: no aps":                {PushAlert, `{"r":"` + deviceID + `","s":"` + sealed + `"}`},
		"alert: aps null":              {PushAlert, `{"aps":null,"r":"` + deviceID + `","s":"` + sealed + `"}`},
		"alert: r short":               {PushAlert, string(alertJSON("active", "short", sealed))},
		"alert: s plain text":          {PushAlert, string(alertJSON("active", deviceID, "Sign in"))},
	} {
		in := voip(token(1))
		if tc.pushType == PushAlert {
			in = alert(token(1))
		}
		in.Payload = json.RawMessage(tc.payload)
		status, _, refusal := r.push(h, in)
		require.Equal(t, http.StatusBadRequest, status, name)
		require.Equal(t, RefusedBadRequest, refusal.Error, name)
	}
	require.Empty(t, r.apns.Requests())

	// The hub's own shapes go, the alert at either level, byte for byte.
	for _, in := range []SendRequest{voip(token(2)), alert(token(2)),
		func() SendRequest {
			in := alert(token(2))
			in.Payload = alertJSON("time-sensitive", deviceID, sealed)
			return in
		}(),
	} {
		status, _, refusal := r.push(h, in)
		require.Equal(t, http.StatusOK, status, "%+v", refusal)
		reqs := r.apns.Requests()
		require.Equal(t, string(in.Payload), string(reqs[len(reqs)-1].Body))
	}

	// Another spelling of the same shape (spaces, another order, a key twice, another case, escapes) goes to Apple as
	// the hub would have written it, so that Apple never reads it otherwise than the relay did.
	for name, payload := range map[string]string{
		"spaces and order": ` { "s" : "` + sealed + `" , "r" : "` + deviceID + `" } `,
		"a key twice":      `{"r":"` + deviceID + `","s":"QUJD","s":"` + sealed + `"}`,
		"another case":     `{"R":"` + deviceID + `","s":"` + sealed + `"}`,
		"escapes":          `{"r":"` + deviceID + `","s":"U` + sealed[1:] + `"}`,
	} {
		in := voip(token(3))
		in.Payload = json.RawMessage(payload)
		status, _, refusal := r.push(h, in)
		require.Equal(t, http.StatusOK, status, "%s: %+v", name, refusal)
		reqs := r.apns.Requests()
		require.Equal(t, string(voipJSON(deviceID, sealed)), string(reqs[len(reqs)-1].Body), name)
	}
	in := alert(token(3))
	in.Payload = json.RawMessage(`{"r":"` + deviceID + `","s":"` + sealed + `","aps":{"interruption-level":"active",` +
		`"mutable-content":1,"sound":"default","alert":{"loc-key":"PUSH_BODY","title-loc-key":"PUSH_TITLE"}}}`)
	status, _, refusal := r.push(h, in)
	require.Equal(t, http.StatusOK, status, "%+v", refusal)
	reqs := r.apns.Requests()
	require.Equal(t, string(alertJSON("active", deviceID, sealed)), string(reqs[len(reqs)-1].Body))
}
