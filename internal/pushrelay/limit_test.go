package pushrelay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/pushrelay/apns/apnstest"
)

// apnsBad is Apple's answer to a token that is not one of its own.
var apnsBad = apnstest.Reply{Status: http.StatusBadRequest, Reason: badDeviceToken}

// realStart gives the relay's addresses the start they have outside the tests (the rig starts them full).
func (r *rig) realStart() {
	r.s.perAddr.start, r.s.per48.start = addrStart, net48Start
}

// TestNewAddressesStartSmall: an address new to the relay gets 10 pushes at once, then one a second up to 300.
func TestNewAddressesStartSmall(t *testing.T) {
	r := newRig(t)
	r.realStart()
	for i := range addrStart {
		require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, i)
	}
	requireLimited(t, r.post(SendPath, []byte("{}"), ""), "1")
	r.clock.Advance(time.Second)
	require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, "a second later")
	requireLimited(t, r.post(SendPath, []byte("{}"), ""), "1")
	r.clock.Advance(299 * time.Second) // it grows at the normal rate up to the whole burst
	for i := range 299 {
		require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, i)
	}
	requireLimited(t, r.post(SendPath, []byte("{}"), ""), "1")
}

// TestIPv6CountsBy48Too: the /64s of one /48 share a bucket as well (20 at once, then 2 a second), so that a /48
// cannot buy 300 pushes per /64.
func TestIPv6CountsBy48Too(t *testing.T) {
	r := newRig(t)
	r.realStart()
	for n := range 2 { // two /64s of one /48: 10 each, the /48's 20 in all
		r.from = fmt.Sprintf("[2001:db8:1:%x::1]:4000", n)
		for i := range addrStart {
			require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, "%d/%d", n, i)
		}
	}
	r.from = "[2001:db8:1:ff::1]:4000"
	w := r.post(SendPath, []byte("{}"), "")
	requireLimited(t, w, "1")
	require.Contains(t, w.Body.String(), "this network")
	r.from = "[2001:db8:2::1]:4000"
	require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, "another /48")
	r.from = "192.0.2.77:4000"
	require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, "IPv4 has no /48")
}

// TestTheTablesAreCapped: past its cap, a table refuses keys it does not hold yet (429, the relay is busy), while the
// keys it holds go on; a sweep makes room again.
func TestTheTablesAreCapped(t *testing.T) {
	requireBusy := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		requireLimited(t, w, "60")
		require.Contains(t, w.Body.String(), "busy")
	}
	t.Run("addresses", func(t *testing.T) {
		r := newRig(t)
		r.s.perAddr.max = 2
		for _, from := range []string{"198.51.100.1:1", "198.51.100.2:1"} {
			r.from = from
			require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code)
		}
		r.from = "198.51.100.3:1"
		requireBusy(t, r.post(SendPath, []byte("{}"), ""))
		r.from = "198.51.100.1:1"
		require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, "a known address goes on")
		r.clock.Advance(addrBurst*time.Second + sweepEvery) // both buckets full again: forgotten at the next sweep
		r.from = "198.51.100.3:1"
		require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code, "room after the sweep")
	})
	t.Run("IPv6 networks", func(t *testing.T) {
		r := newRig(t)
		r.s.per48.max = 1
		r.from = "[2001:db8:1::1]:1"
		require.Equal(t, http.StatusUnauthorized, r.post(SendPath, []byte("{}"), "").Code)
		r.from = "[2001:db8:2::1]:1"
		requireBusy(t, r.post(SendPath, []byte("{}"), ""))
	})
	t.Run("hub keys", func(t *testing.T) {
		r := newRig(t)
		r.s.perKey[PushVoIP].max = 1
		h := newHub(t)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(1))).Code)
		requireBusy(t, r.signed(newHub(t), voip(token(1))))
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(2))).Code, "a known hub goes on")
	})
	t.Run("device tokens and pairs", func(t *testing.T) {
		r := newRig(t)
		r.s.perToken[PushVoIP].max = 1
		h := newHub(t)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(1))).Code)
		requireBusy(t, r.signed(h, voip(token(2))))
		require.Equal(t, http.StatusOK, r.signed(h, alert(token(2))).Code, "alerts have their own table")

		r = newRig(t)
		r.s.perPair[PushAlert].max = 1
		require.Equal(t, http.StatusOK, r.signed(h, alert(token(1))).Code)
		requireBusy(t, r.signed(newHub(t), alert(token(1))))
		require.Equal(t, http.StatusOK, r.signed(h, alert(token(1))).Code, "a known pair goes on")
	})
	t.Run("bad-token counts", func(t *testing.T) {
		r := newRig(t)
		r.s.badAddr.max, r.s.badKey.max = 1, 1
		h := newHub(t)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(1))).Code)
		r.from = "198.51.100.9:1"
		requireBusy(t, r.post(SendPath, []byte("{}"), ""))
		r.from = ""
		requireBusy(t, r.signed(newHub(t), voip(token(1))))
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(2))).Code)
	})
	t.Run("signatures", func(t *testing.T) {
		r := newRig(t)
		r.s.replays.max = 2
		h := newHub(t)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(1))).Code)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(2))).Code)
		requireBusy(t, r.signed(h, voip(token(3))))
		r.clock.Advance(2 * replayKeep) // every signature is forgotten after twice replayKeep at the most
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(3))).Code)
		require.Len(t, r.apns.Requests(), 3)
	})
}

// TestMostlyBadTokensAreBlocked: an address or a hub key more than 25 of whose last 50 pushes Apple answered
// BadDeviceToken is refused for an hour (429), before anything else; 25 of 50 is not enough.
func TestMostlyBadTokensAreBlocked(t *testing.T) {
	// pushes sends n pushes Apple answers BadDeviceToken and then good ones, up to 50: from h, or from a new hub each
	// when h is nil; from one address, or from a new one each when spread.
	pushes := func(t *testing.T, r *rig, h *testHub, bad int, spread bool) {
		t.Helper()
		for i := range badWindow {
			if i < bad {
				r.apns.Then(apnsBad)
			}
			signer := newHub(t)
			if h != nil {
				signer = *h
			}
			if spread {
				r.from = fmt.Sprintf("198.51.100.%d:1", i)
			}
			status, answer, _ := r.push(signer, voip(token(1000+i)))
			require.Equal(t, http.StatusOK, status, i)
			require.Equal(t, i < bad, answer.Reason == badDeviceToken, i)
		}
		r.from = ""
	}
	t.Run("a hub key", func(t *testing.T) {
		r := newRig(t)
		h := newHub(t)
		pushes(t, r, &h, badMost, true)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(1))).Code, "25 of 50 is not most")

		r = newRig(t)
		pushes(t, r, &h, badMost+1, true)
		w := r.signed(h, voip(token(1)))
		requireLimited(t, w, "3600")
		require.Contains(t, w.Body.String(), "bad device tokens")
		require.Contains(t, r.logs.String(), "a hub blocked for an hour")
		require.Equal(t, http.StatusOK, r.signed(newHub(t), voip(token(1))).Code, "another hub goes on")
		r.clock.Advance(badBlock)
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(2))).Code, "an hour later")
	})
	t.Run("an address", func(t *testing.T) {
		r := newRig(t)
		pushes(t, r, nil, badMost+1, false)
		requireLimited(t, r.post(SendPath, []byte("{}"), ""), "3600") // refused before its signature is read
		require.Contains(t, r.logs.String(), "an address blocked for an hour")
		r.from = "198.51.100.200:1"
		require.Equal(t, http.StatusOK, r.signed(newHub(t), voip(token(1))).Code, "another address goes on")
		r.from = ""
		r.clock.Advance(badBlock)
		require.Equal(t, http.StatusOK, r.signed(newHub(t), voip(token(2))).Code, "an hour later")
	})
	t.Run("only the last 50 count", func(t *testing.T) {
		r := newRig(t)
		h := newHub(t)
		pushes(t, r, &h, badMost, true) // 25 bad, then 25 good
		pushes(t, r, &h, 0, true)       // 50 good: the bad ones are out of the window
		for i := range badMost + 1 {    // 26 bad: only the 26th makes the last 50 mostly bad
			r.apns.Then(apnsBad)
			r.from = fmt.Sprintf("198.51.100.%d:1", 100+i)
			require.Equal(t, http.StatusOK, r.signed(h, voip(token(2000+i))).Code, i)
		}
		r.from = ""
		requireLimited(t, r.signed(h, voip(token(1))), "3600")
	})
}

// TestASignatureGoesToAppleOnce: the same request sent in parallel reaches Apple once; a request the relay refused
// before Apple (here for the hub's limit) is not remembered, and goes once allowed.
func TestASignatureGoesToAppleOnce(t *testing.T) {
	r := newRig(t)
	h := newHub(t)
	body, err := json.Marshal(voip(token(1)))
	require.NoError(t, err)
	auth := Authorization(h.pub(), h.sign, http.MethodPost, SendPath, body, r.clock.Now())
	codes := make(chan int, 20)
	var wg sync.WaitGroup
	for range cap(codes) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, SendPath, bytes.NewReader(body))
			req.Header.Set("Authorization", auth)
			w := httptest.NewRecorder()
			r.s.Handler().ServeHTTP(w, req)
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	count := map[int]int{}
	for c := range codes {
		count[c]++
	}
	require.Equal(t, map[int]int{http.StatusOK: 1, http.StatusUnauthorized: cap(codes) - 1}, count)
	require.Len(t, r.apns.Requests(), 1)

	r = newRig(t)
	for i := range keyBurst {
		require.Equal(t, http.StatusOK, r.signed(h, voip(token(1000+i))).Code, i)
	}
	body, err = json.Marshal(voip(token(1)))
	require.NoError(t, err)
	auth = Authorization(h.pub(), h.sign, http.MethodPost, SendPath, body, r.clock.Now())
	requireLimited(t, r.post(SendPath, body, auth), "2")
	r.clock.Advance(2 * time.Second)
	require.Equal(t, http.StatusOK, r.post(SendPath, body, auth).Code, "the same request, now within the limit")
	require.Equal(t, http.StatusUnauthorized, r.post(SendPath, body, auth).Code, "and only once")
}
