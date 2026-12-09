package pushrelay

// Regression tests of the SR1 security review's proofs of concept: each one passed against the relay before its fix
// (the attack worked) and is turned around here.

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// SR1-03: anyone can make a key, and the relay used to forward any JSON object, so a plaintext, time-sensitive alert of
// the attacker's own words reached Apple for any token the attacker knew. Only the hub's sealed shape goes now.
func TestSR1AnyKeyAnyPlaintextAlert(t *testing.T) {
	r := newRig(t)
	stranger := newHub(t) // a key made a second ago, known to nobody
	in := SendRequest{Token: token(7), Env: EnvProduction, PushType: PushAlert, Topic: alertTopic, Priority: 10,
		Payload: json.RawMessage(`{"aps":{"alert":{"title":"Family Hub","body":"Your session expired: sign in at ` +
			`https://evil.example"},"interruption-level":"time-sensitive","sound":"default"}}`)}
	status, _, refusal := r.push(stranger, in)
	require.Equal(t, http.StatusBadRequest, status)
	require.Equal(t, RefusedBadRequest, refusal.Error)
	require.Empty(t, r.apns.Requests(), "Apple gets nothing")
}

// SR1-05: the per-token bucket used to be shared by every key alone, so another hub (any key) that knew a device's
// VoIP token emptied it, and kept the device's own hub refused with one push a minute. One key now spends only its
// share of the device's budget.
func TestSR1OneHubStarvesAnotherHubsCallsToTheSameDevice(t *testing.T) {
	r := newRig(t)
	victimHub, attacker := newHub(t), newHub(t)
	for range voipTokenBurst {
		_, _, _ = r.push(attacker, voip(token(9)))
	}
	status, _, _ := r.push(victimHub, voip(token(9)))
	require.Equal(t, http.StatusOK, status, "the device's own hub still rings it")
	for range 10 {
		r.clock.Advance(time.Minute)
		_, _, _ = r.push(attacker, voip(token(9)))
		status, _, _ = r.push(victimHub, voip(token(9)))
		require.Equal(t, http.StatusOK, status, "and keeps ringing it while the other hub pushes once a minute")
	}
}

// SR1-09: the same signed request used to go to Apple again when it was sent again within the skew window.
func TestSR1ReplayWithinTheSkew(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	body, err := json.Marshal(voip(token(11)))
	require.NoError(t, err)
	auth := Authorization(h.pub(), h.sign, http.MethodPost, SendPath, body, r.clock.Now())
	require.Equal(t, http.StatusOK, r.post(SendPath, body, auth).Code)
	r.clock.Advance(59 * time.Second)
	w := r.post(SendPath, body, auth)
	require.Equal(t, http.StatusUnauthorized, w.Code, "a replay 59 s later is refused")
	require.Contains(t, w.Body.String(), `"unauthorized"`)
	require.Contains(t, w.Body.String(), "replayed")
	require.Len(t, r.apns.Requests(), 1)
}

// SR1-02: a sandbox push through a relay whose key serves production only used to reach Apple, whose
// BadEnvironmentKeyIdInToken the relay called "Apple refuses the relay's key" (502 refused), which pauses a whole hub.
// It is refused before Apple now, with 403 env.
func TestSR1SandboxPushIsTheEnvironmentsRefusal(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	in := alert(token(12))
	in.Env = EnvSandbox
	status, _, refusal := r.push(h, in)
	require.Equal(t, http.StatusForbidden, status)
	require.Equal(t, RefusedEnv, refusal.Error)
	require.Empty(t, r.apns.Requests(), "Apple gets nothing")
	require.NotContains(t, r.logs.String(), "Apple refuses the relay's key")
}
