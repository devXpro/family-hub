package pushrelay

// Regression tests of the SR2 security review's proofs of concept: each one failed against the relay before its fix
// and is turned around here.

import (
	"encoding/hex"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// SR2-01: the hub key's bucket was spent before the per-pair and per-token ones, and shared by alerts and calls. A
// module that sent each person its allowed alerts to an iPhone and a watch (two pushes each) made the relay refuse
// the pushes of the pair buckets, and every one of them still cost the key: the hub's calls were refused with 429.
// Now the key has one bucket per push type and spends it only for a push the pair and the token admitted.
func TestSR2AlertFanOutDoesNotSpendTheHubsCalls(t *testing.T) {
	for _, people := range []int{6, 10} {
		t.Run(fmt.Sprintf("%d people", people), func(t *testing.T) {
			const devices = 2 // an iPhone and a watch, each with an alert token
			r := newRig(t)
			h := newHub(t)
			n, alertsLimited, callsLimited := 0, 0, 0
			for round := range 180 { // one hour, an alert per person every 20 s
				r.clock.Advance(20 * time.Second)
				for p := range people {
					for dev := range devices {
						in := alert(token(100*p + dev))
						if dev == 1 {
							in.Topic = "com.devxpro.familyhub.watchkitapp"
						}
						r.from = fmt.Sprintf("198.51.100.%d:4000", n%200) // keep the per-address limit out of the way
						if r.signed(h, in).Code == http.StatusTooManyRequests {
							alertsLimited++
						}
						n++
					}
				}
				r.from = "198.51.100.250:4000"
				if r.signed(h, voip(token(90000+round))).Code == http.StatusTooManyRequests {
					callsLimited++
				}
			}
			require.Positive(t, alertsLimited, "the flood is real: the pair buckets refuse most of it")
			require.Zero(t, callsLimited, "and not one call is refused")
		})
	}
}

// SR2-01: alerts and calls have a bucket of their own per hub key.
func TestSR2TheKeyHasABucketPerPushType(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	for i := range keyBurst {
		r.from = fmt.Sprintf("198.51.100.%d:4000", i%200)
		require.Equal(t, http.StatusOK, r.signed(h, alert(token(1000+i))).Code, i)
	}
	r.from = "198.51.100.250:4000"
	requireLimited(t, r.signed(h, alert(token(1))), "2")
	require.Equal(t, http.StatusOK, r.signed(h, voip(token(1))).Code, "the alerts' bucket is empty, the calls' is not")

	for i := range keyBurst - 1 { // the calls' own bucket has one token fewer now
		r.from = fmt.Sprintf("198.51.100.%d:4000", i%200)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(5000+i))).Code, i)
	}
	r.from = "198.51.100.250:4000"
	requireLimited(t, r.signed(h, voip(token(2))), "2")
}

// SR2-01: a push the pair's or the token's bucket refuses costs the hub key nothing.
func TestSR2APushThePairRefusesCostsTheKeyNothing(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	for range alertPairBurst {
		require.Equal(t, http.StatusOK, r.signed(h, alert(token(1))).Code)
	}
	spent := r.s.perKey[PushAlert].m[string(h.pub())].tokens
	for range 50 {
		requireLimited(t, r.signed(h, alert(token(1))), "60")
	}
	require.Equal(t, spent, r.s.perKey[PushAlert].m[string(h.pub())].tokens, "the key's bucket did not move")

	other := newHub(t) // the device's own bucket refuses another hub: the same
	for i := range alertTokenBurst - alertPairBurst {
		require.Equal(t, http.StatusOK, r.signed(newHub(t), alert(token(1))).Code, i)
	}
	require.Equal(t, http.StatusOK, r.signed(other, alert(token(2))).Code)
	spent = r.s.perKey[PushAlert].m[string(other.pub())].tokens
	requireLimited(t, r.signed(other, alert(token(1))), "30")
	require.Equal(t, spent, r.s.perKey[PushAlert].m[string(other.pub())].tokens)
}

// SR2-01: when the hub key's bucket refuses, the pair's and the token's tokens come back: the refusal is the hub's,
// not the device's.
func TestSR2AKeyRefusalGivesTheDeviceItsTokensBack(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	for i := range keyBurst {
		r.from = fmt.Sprintf("198.51.100.%d:4000", i%200)
		require.Equal(t, http.StatusOK, r.signed(h, alert(token(1000+i))).Code, i)
	}
	r.from = "198.51.100.250:4000"
	for range 10 {
		requireLimited(t, r.signed(h, alert(token(1))), "2")
	}
	pair := string(h.pub()) + tag(mustHex(t, token(1)))
	require.InDelta(t, alertPairBurst, r.s.perPair[PushAlert].m[pair].tokens, 0.01, "the pair kept its whole burst")
	require.InDelta(t, alertTokenBurst, r.s.perToken[PushAlert].m[tag(mustHex(t, token(1)))].tokens, 0.01,
		"and so did the token")
	r.clock.Advance(2 * time.Second)
	require.Equal(t, http.StatusOK, r.signed(h, alert(token(1))).Code, "the key has a token again, the device is untouched")
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}
