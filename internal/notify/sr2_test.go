package notify

// Regression tests of the SR2 security review: each fails before its fix and passes after.

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

// pushesTo counts the relay requests that went to token.
func (e *env) pushesTo(token string) int {
	n := 0
	for _, r := range e.relay.pushes() {
		if r.Token == token {
			n++
		}
	}
	return n
}

// TestSR2AlertDeliveredWaitsForTheWatch (SR2-04): the iPhone takes the alert and the watch's push gets a 429. The alert
// used to finish `delivered` at once and the watch's push was never tried again; now the item stays open for the
// watch, which gets its push in a later round, and the iPhone's is not sent twice. The module hears `delivered` once,
// when the item finishes.
func TestSR2AlertDeliveredWaitsForTheWatch(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	w := e.alertWatch("dAlice-Watch-0000001", alice)
	e.relay.answer(w.AlertToken, relayAnswer{err: relayRefusal(pushrelay.RefusedRateLimited, 5*time.Second)},
		relayAnswer{ans: pushrelay.Answer{Status: 200}})
	ids := e.take(e.item("r1", contract.NotifyAlert, alice))

	it := e.deliver(ids[0])
	assert.Equal(t, StatePending, it.State, "open for the watch")
	assert.Nil(t, it.Result)
	assert.Equal(t, "Pills", it.Title, "the texts are kept until it finishes")
	e.svc.sendResults(ctx, "notes")
	assert.Empty(t, e.mods.gotResults(), "no result yet")

	e.clk.add(time.Minute)
	it = e.deliver(ids[0])
	assert.Equal(t, contract.ResultDelivered, result(t, it))
	assert.Equal(t, []string{TargetSent, TargetSent}, []string{it.Targets[0].Status, it.Targets[1].Status})
	assert.Empty(t, it.Title, "the texts are forgotten at the finish")
	assert.Equal(t, 1, e.pushesTo(phone.AlertToken), "the iPhone's push is never sent again")
	assert.Equal(t, 2, e.pushesTo(w.AlertToken))

	e.svc.sendResults(ctx, "notes")
	e.svc.sendResults(ctx, "notes")
	res := e.mods.gotResults()
	require.Len(t, res, 1)
	assert.Equal(t, contract.ResultDelivered, res[0].Result.State)
}

// TestSR2AlertWithAFailingDeviceEndsAtItsDeadline (SR2-04): while one device keeps failing, the module waits for its
// result until the alert's deadline, then hears `delivered` once (a device took it) or `failed` (none did).
func TestSR2AlertWithAFailingDeviceEndsAtItsDeadline(t *testing.T) {
	for _, phoneTakesIt := range []bool{true, false} {
		e := newEnv(t)
		phone := e.device("dAlice-iPhone-000001", alice, false)
		w := e.alertWatch("dAlice-Watch-0000001", alice)
		e.relay.answer(w.AlertToken, relayAnswer{err: relayRefusal(pushrelay.RefusedRateLimited, 5*time.Second)})
		if !phoneTakesIt {
			e.relay.answer(phone.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 503}})
		}
		oi := e.item("r1", contract.NotifyAlert, alice)
		deadline := e.clk.now().Add(10 * time.Minute)
		oi.ExpiresAt = deadline.Format(time.RFC3339)
		ids := e.take(oi)

		it := e.deliver(ids[0])
		for range 30 {
			if it.State == StateDone {
				break
			}
			assert.Nil(t, it.Result, "open until the deadline")
			e.clk.add(time.Minute)
			it = e.deliver(ids[0])
		}
		want := contract.ResultDelivered
		if !phoneTakesIt {
			want = contract.ResultFailed
		}
		assert.Equal(t, want, result(t, it), "phone takes it: %v", phoneTakesIt)
		assert.False(t, e.clk.now().Before(deadline), "not before the deadline")
		assert.Greater(t, e.pushesTo(w.AlertToken), 2, "the watch is tried again and again")
		if phoneTakesIt {
			assert.Equal(t, 1, e.pushesTo(phone.AlertToken), "a push sent is never sent again")
		}
		e.svc.sendResults(ctx, "notes")
		res := e.mods.gotResults()
		require.Len(t, res, 1, "exactly one result")
		assert.Equal(t, want, res[0].Result.State)
	}
}

// TestSR2AlertSwitchedOffAfterADeviceTookIt: a device took the alert, then the person switches the module's alerts off
// while the watch's push is pending. The module's result stays `delivered`, not `off`.
func TestSR2AlertSwitchedOffAfterADeviceTookIt(t *testing.T) {
	e := newEnv(t)
	e.device("dBella-iPhone-000001", bella, false)
	w := e.alertWatch("dBella-Watch-0000002", bella)
	e.relay.answer(w.AlertToken, relayAnswer{err: relayRefusal(pushrelay.RefusedRateLimited, 5*time.Second)})
	ids := e.take(e.item("r1", contract.NotifyAlert, bella))
	require.Equal(t, StatePending, e.deliver(ids[0]).State)

	off := false
	require.NoError(t, e.st.PutSwitch(ctx, Switch{Account: accA, Person: bella, Module: "notes", Alert: &off}))
	e.clk.add(time.Minute)
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[0])))
}

// racyRelay answers 410 for the old token after the device has sent a new one while the push was with Apple.
type racyRelay struct {
	*fakeRelay
	e        *env
	device   string
	newToken string
}

func (r *racyRelay) Send(c context.Context, req pushrelay.SendRequest) (pushrelay.Answer, error) {
	_, _ = r.fakeRelay.Send(c, req)
	d, err := r.e.st.GetDevice(c, r.device)
	if err == nil && req.Token != r.newToken {
		if req.PushType == pushrelay.PushVoIP {
			d.VoIPToken = r.newToken
		} else {
			d.AlertToken = r.newToken
		}
		_ = r.e.st.PutDevice(c, d) // the device's own update lands while the push is with Apple
	}
	return pushrelay.Answer{Status: 410, Reason: "Unregistered"}, nil
}

//nolint:gosec // G101: a made-up device token
const freshToken = "0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e"

// TestSR2GoneAnswerKeepsANewerAlertToken (SR2-03): a 410 for the old alert token used to clear the token the watch sent
// meanwhile, and nothing sent it again. Only the refused token goes now.
func TestSR2GoneAnswerKeepsANewerAlertToken(t *testing.T) {
	e := newEnv(t)
	w := e.alertWatch("dAlice-Watch-0000001", alice)
	e.svc.Relay = &racyRelay{fakeRelay: e.relay, e: e, device: w.ID, newToken: freshToken}
	ids := e.take(e.item("r1", contract.NotifyAlert, alice))
	e.deliver(ids[0])
	d, err := e.st.GetDevice(ctx, w.ID)
	require.NoError(t, err)
	assert.Equal(t, freshToken, d.AlertToken, "the fresh token the watch just sent stays")
}

// TestSR2GoneAnswerKeepsADeviceWithANewerVoIPToken (SR2-03): a 410 for a VoIP token deleted the device although it had
// sent a new one meanwhile. The device is deleted only while it holds the refused token.
func TestSR2GoneAnswerKeepsADeviceWithANewerVoIPToken(t *testing.T) {
	e := newEnv(t)
	w := e.device("dAlice-Watch-0000001", alice, true)
	e.svc.Relay = &racyRelay{fakeRelay: e.relay, e: e, device: w.ID, newToken: freshToken}
	ids := e.take(e.item("r1", contract.NotifyCall, alice))
	e.deliver(ids[0])
	d, err := e.st.GetDevice(ctx, w.ID)
	require.NoError(t, err, "the device is still there")
	assert.Equal(t, freshToken, d.VoIPToken)

	// And a device that still holds the refused token is deleted, as before.
	e2 := newEnv(t)
	p := e2.device("dAlice-iPhone-000001", alice, false)
	e2.relay.answer(p.VoIPToken, relayAnswer{ans: pushrelay.Answer{Status: 410, Reason: "Unregistered"}})
	ids = e2.take(e2.item("r1", contract.NotifyCall, alice))
	e2.deliver(ids[0])
	_, err = e2.st.GetDevice(ctx, p.ID)
	assert.Error(t, err, "the device is gone")
}
