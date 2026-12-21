package notify

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

// result is the item's final result state and reason.
func result(t *testing.T, it Item) string {
	t.Helper()
	require.Equal(t, StateDone, it.State)
	require.NotNil(t, it.Result)
	if it.Result.Reason != "" {
		return it.Result.State + "/" + it.Result.Reason
	}
	return it.Result.State
}

func TestAlertIsDelivered(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	e.device("dAlice-Watch-0000001", alice, true)
	oi := e.item("r1", contract.NotifyAlert, alice)
	oi.Subtitle, oi.URL, oi.Urgent = "from Bella", "https://maps.example.org/r?id=42", true
	ids := e.take(oi)

	it := e.deliver(ids[0])
	assert.Equal(t, contract.ResultDelivered, result(t, it))
	assert.True(t, it.ResultPending)
	assert.Empty(t, it.Title+it.Body+it.Subtitle+it.URL, "the texts are forgotten once done")

	pushes := e.relay.pushes()
	require.Len(t, pushes, 1, "a watch without an alert token of its own gets none")
	req := pushes[0]
	assert.Equal(t, phone.AlertToken, req.Token)
	assert.Equal(t, pushrelay.PushAlert, req.PushType)
	assert.Equal(t, iosApp, req.Topic)
	assert.Equal(t, pushrelay.EnvProduction, req.Env)
	assert.Equal(t, 10, req.Priority)
	assert.Equal(t, e.clk.now().Add(24*time.Hour).Unix(), req.Expiration, "an alert lives a day")
	assert.Equal(t, ids[0], req.CollapseID, "a second push of the alert replaces the first")
	assert.Equal(t, apnsID(ids[0], phone.ID), req.ID)
	p, outer := e.open(req)
	assert.Equal(t, Plain{V: 1, Hub: hubURL, Kind: "alert", ID: ids[0], Module: "notes", ModuleName: "Hello notes",
		Title: "Pills", Subtitle: "from Bella", Body: "Take the pills.", URL: oi.URL, Urgent: true,
		T0: e.clk.now().UnixMilli()}, p)
	assert.Equal(t, "time-sensitive", outer["aps"].(map[string]any)["interruption-level"])
	d, err := e.st.GetDevice(ctx, phone.ID)
	require.NoError(t, err)
	assert.Equal(t, e.clk.now(), d.LastUsedAt)

	// The result reaches the module once.
	e.svc.sendResults(ctx, "notes")
	e.svc.sendResults(ctx, "notes")
	res := e.mods.gotResults()
	require.Len(t, res, 1)
	assert.Equal(t, sentResult{Module: "notes", Account: accA, Person: alice, Result: contract.NotifyResult{ID: "r1",
		State: contract.ResultDelivered, At: e.clk.now().Format(timeFormat)}}, res[0])
	assert.False(t, e.st.item(t, ids[0]).ResultPending)
}

// TestLiveAlert: an alert's live session reaches the device in the sealed payload, and only there.
func TestLiveAlert(t *testing.T) {
	e := newEnv(t)
	e.device("dAlice-iPhone-000001", alice, false)
	oi := e.item("r1", contract.NotifyAlert, alice)
	oi.Live = &contract.LiveRef{Session: "l-0123456789abcdef"}
	ids := e.take(oi)
	assert.Equal(t, "l-0123456789abcdef", e.st.item(t, ids[0]).Live)
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[0])))
	pushes := e.relay.pushes()
	require.Len(t, pushes, 1)
	assert.NotContains(t, string(pushes[0].Payload), "l-0123456789abcdef", "sealed, never in clear")
	p, _ := e.open(pushes[0])
	assert.Equal(t, "l-0123456789abcdef", p.Live)
	assert.Equal(t, "notes", p.Module, "the session is the module's")
	assert.Empty(t, p.URL)
}

// TestAlertGoesToThePhoneAndTheWatch: an alert reaches every device with an alert token, each on its own bundle, sealed
// for it alone, and the same collapse id lets the system show one notification at the best destination.
func TestAlertGoesToThePhoneAndTheWatch(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	watch := e.alertWatch("dAlice-Watch-0000001", alice)
	oi := e.item("r1", contract.NotifyAlert, alice)
	ids := e.take(oi)

	it := e.deliver(ids[0])
	assert.Equal(t, contract.ResultDelivered, result(t, it))
	assert.Equal(t, []string{TargetSent, TargetSent}, []string{it.Targets[0].Status, it.Targets[1].Status})

	byToken := map[string]pushrelay.SendRequest{}
	for _, req := range e.relay.pushes() {
		byToken[req.Token] = req
	}
	require.Len(t, byToken, 2, "two relay requests")
	pr, wr := byToken[phone.AlertToken], byToken[watch.AlertToken]
	assert.Equal(t, iosApp, pr.Topic)
	assert.Equal(t, watchApp, wr.Topic)
	for _, r := range []pushrelay.SendRequest{pr, wr} {
		assert.Equal(t, pushrelay.PushAlert, r.PushType)
		assert.Equal(t, ids[0], r.CollapseID, "the same collapse id on every device")
		assert.Equal(t, pushrelay.EnvProduction, r.Env)
	}
	assert.NotEqual(t, pr.ID, wr.ID, "an apns-id of its own for each device")
	assert.Equal(t, apnsID(ids[0], phone.ID), pr.ID)
	assert.Equal(t, apnsID(ids[0], watch.ID), wr.ID)

	// Each payload opens with its own device's key and AAD, and with no other's.
	for _, c := range []struct {
		req   pushrelay.SendRequest
		dev   Device
		other Device
	}{{pr, phone, watch}, {wr, watch, phone}} {
		p, outer := e.open(c.req)
		assert.Equal(t, c.dev.ID, outer["r"])
		assert.Equal(t, ids[0], p.ID)
		assert.Equal(t, "alert", p.Kind)
		sealed := outer["s"].(string)
		_, err := Open(e.devKeys[c.dev.ID], AAD(c.dev.Bundle, c.dev.ID), sealed)
		require.NoError(t, err)
		_, err = Open(e.devKeys[c.other.ID], AAD(c.dev.Bundle, c.dev.ID), sealed)
		assert.Error(t, err, "another device's key")
		_, err = Open(e.devKeys[c.dev.ID], AAD(c.other.Bundle, c.dev.ID), sealed)
		assert.Error(t, err, "another bundle")
		_, err = Open(e.devKeys[c.dev.ID], AAD(c.dev.Bundle, c.other.ID), sealed)
		assert.Error(t, err, "another device id")
	}
}

// TestAlertToAWatchAlone: a person whose only device is a watch with an alert token gets the alert; a watch without
// one gets none.
func TestAlertToAWatchAlone(t *testing.T) {
	e := newEnv(t)
	watch := e.alertWatch("dAlice-Watch-0000001", alice)
	ids := e.take(e.item("r1", contract.NotifyAlert, alice))
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[0])))
	pushes := e.relay.pushes()
	require.Len(t, pushes, 1)
	assert.Equal(t, watch.AlertToken, pushes[0].Token)
	assert.Equal(t, watchApp, pushes[0].Topic)

	e2 := newEnv(t)
	e2.device("dAlice-Watch-0000001", alice, true)
	ids = e2.take(e2.item("r1", contract.NotifyAlert, alice))
	assert.Equal(t, contract.ResultNoDevices, result(t, e2.deliver(ids[0])))
	assert.Empty(t, e2.relay.pushes())
}

// capOf is the capability of the push sent to device.
func (e *env) capOf(device string) string {
	e.t.Helper()
	for _, req := range e.relay.pushes() {
		p, outer := e.open(req)
		if outer["r"] == device && p.Cap != "" {
			return p.Cap
		}
	}
	e.t.Fatalf("no call pushed to %s", device)
	return ""
}

func TestCallIsAnswered(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	watch := e.device("dAlice-Watch-0000001", alice, true)
	quiet := e.device("dAlice-iPad-00000001", alice, false)
	quiet.Ring = false
	require.NoError(t, e.st.PutDevice(ctx, quiet))
	oi := e.item("r1", contract.NotifyCall, alice)
	oi.Speech, oi.RingFor = "Time for the pills.", 30
	ids := e.take(oi)
	id := ids[0]
	t0 := e.clk.now()

	it := e.deliver(id)
	assert.Equal(t, StateRinging, it.State)
	assert.Equal(t, t0.Add(30*time.Second), it.Call.Exp)
	assert.Equal(t, t0.Add(45*time.Second), it.NextAt, "looked at again when the ring is over, plus 15 s")
	pushes := e.relay.pushes()
	require.Len(t, pushes, 2, "every device with ring on; not the iPad")
	topics := map[string]string{}
	for _, req := range pushes {
		assert.Equal(t, pushrelay.PushVoIP, req.PushType)
		assert.Equal(t, 10, req.Priority)
		assert.Equal(t, t0.Add(30*time.Second).Unix(), req.Expiration)
		topics[req.Token] = req.Topic
		p, outer := e.open(req)
		assert.Len(t, outer, 2)
		assert.Equal(t, "call", p.Kind)
		assert.Equal(t, id, p.ID)
		assert.Equal(t, "Time for the pills.", p.Speech)
		assert.Equal(t, t0.UnixMilli(), p.T0)
		assert.Equal(t, t0.Add(30*time.Second).UnixMilli(), p.Exp)
		assert.Equal(t, hubURL+"/api/notify/public/v1", p.API)
		assert.Len(t, p.Cap, 43)
	}
	assert.Equal(t, map[string]string{phone.VoIPToken: iosApp + ".voip", watch.VoIPToken: watchApp + ".voip"}, topics)
	phoneCap, watchCap := e.capOf(phone.ID), e.capOf(watch.ID)
	assert.NotEqual(t, phoneCap, watchCap)
	for _, tg := range it.Targets {
		assert.Len(t, tg.CapHash, sha256.Size, "only the sha256 is kept")
	}

	// A capability answers only for its own device; an unknown call or capability is not found.
	assert.ErrorIs(t, e.svc.Answer(ctx, id, phoneCap, watch.ID, CallAnswered), errNoCall)
	assert.ErrorIs(t, e.svc.Answer(ctx, id, "nope", phone.ID, CallAnswered), errNoCall)
	assert.ErrorIs(t, e.svc.Answer(ctx, "ntf_zzzzzzzzzzzzzzzz", phoneCap, phone.ID, CallAnswered), errNoCall)

	e.clk.add(5 * time.Second)
	require.NoError(t, e.svc.Answer(ctx, id, watchCap, watch.ID, CallAnswered))
	require.NoError(t, e.svc.Answer(ctx, id, phoneCap, phone.ID, CallDeclined), "a later answer changes nothing")
	it = e.st.item(t, id)
	assert.Equal(t, contract.ResultAnswered, result(t, it))
	assert.Equal(t, DeviceWatch, it.Result.Device)
	assert.Equal(t, CallAnswered, it.Call.State)
	require.NotNil(t, it.CapsUntil)
	assert.Equal(t, e.clk.now().Add(time.Hour), *it.CapsUntil)

	e.svc.sendResults(ctx, "notes")
	res := e.mods.gotResults()
	require.Len(t, res, 1)
	assert.Equal(t, contract.NotifyResult{ID: "r1", State: contract.ResultAnswered, Device: "Apple Watch",
		At: e.clk.now().Format(timeFormat)}, res[0].Result)

	// The capabilities answer GET for an hour after the end, then are forgotten.
	e.clk.add(time.Hour - time.Second)
	_, err := e.svc.callOf(ctx, id)
	require.NoError(t, err)
	e.clk.add(2 * time.Second)
	_, err = e.svc.callOf(ctx, id)
	assert.ErrorIs(t, err, errNoCall)
	e.svc.sweep(ctx)
	for _, tg := range e.st.item(t, id).Targets {
		assert.Nil(t, tg.CapHash)
	}
}

func TestCallIsMissedAndDeclined(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	ids := e.take(e.item("r1", contract.NotifyCall, alice), e.item("r2", contract.NotifyCall, alice))
	e.deliver(ids[0])
	e.clk.add(45*time.Second + 14*time.Second)
	it := e.deliver(ids[0])
	assert.Equal(t, StateRinging, it.State, "still within the 15 s after the ring")
	require.NoError(t, e.svc.Answer(ctx, ids[0], e.capOf(phone.ID), phone.ID, CallAnswered))
	assert.Equal(t, contract.ResultAnswered, result(t, e.st.item(t, ids[0])), "an answer in the grace counts")

	e.deliver(ids[1])
	e.clk.add(60 * time.Second)
	it = e.deliver(ids[1])
	assert.Equal(t, contract.ResultMissed, result(t, it))
	assert.Equal(t, CallMissed, it.Call.State)
	var cap2 string
	for _, req := range e.relay.pushes() {
		if p, _ := e.open(req); p.ID == ids[1] {
			cap2 = p.Cap
		}
	}
	require.NoError(t, e.svc.Answer(ctx, ids[1], cap2, phone.ID, CallAnswered), "too late: a no-op")
	assert.Equal(t, contract.ResultMissed, result(t, e.st.item(t, ids[1])))

	ids = e.take(e.item("r3", contract.NotifyCall, alice))
	e.deliver(ids[0])
	var cap3 string
	for _, req := range e.relay.pushes() {
		if p, _ := e.open(req); p.ID == ids[0] {
			cap3 = p.Cap
		}
	}
	require.NoError(t, e.svc.Answer(ctx, ids[0], cap3, phone.ID, CallDeclined))
	it = e.st.item(t, ids[0])
	assert.Equal(t, contract.ResultDeclined, result(t, it))
	assert.Equal(t, DeviceIPhone, it.Result.Device)
}

// TestChecks: every check of docs/CONTRACT.md ends the item with its own result, and nothing is sent.
func TestChecks(t *testing.T) {
	for name, tt := range map[string]struct {
		setup func(e *env)
		item  func(e *env) contract.OutboxItem
		want  string
	}{
		"module off for the account": {
			setup: func(e *env) { e.reg.enable(accA, "notes", false) },
			want:  "refused/not_enabled",
		},
		"module removed": {
			setup: func(e *env) { e.reg.remove("notes") },
			want:  "refused/not_enabled",
		},
		"kind no longer declared": {
			setup: func(e *env) {
				e.reg.put(core.Module{ID: "notes", Name: "Hello notes", State: core.ModuleRunning},
					contract.Manifest{ID: "notes", Notify: []string{contract.NotifyAlert}})
			},
			want: "refused/kind",
		},
		"person of another account": {
			item: func(e *env) contract.OutboxItem { return e.item("r1", contract.NotifyCall, dana) },
			want: "refused/person",
		},
		"unknown person": {
			item: func(e *env) contract.OutboxItem { return e.item("r1", contract.NotifyCall, "per_nobodyaaaaaaaaaa") },
			want: "refused/person",
		},
		"disabled person": {
			setup: func(e *env) {
				p := e.hub.people[alice]
				at := e.clk.now().Add(-time.Hour)
				p.DisabledAt = &at
				e.hub.people[alice] = p
			},
			want: "refused/person",
		},
		"term over": {
			setup: func(e *env) {
				p := e.hub.people[alice]
				at := e.clk.now()
				p.AccessUntil = &at
				e.hub.people[alice] = p
			},
			want: "refused/person",
		},
		"switched off": {
			setup: func(e *env) {
				off := false
				require.NoError(t, e.st.PutSwitch(ctx, Switch{Account: accA, Person: alice, Module: "notes", Call: &off}))
			},
			want: contract.ResultOff,
		},
		"expired": {
			item: func(e *env) contract.OutboxItem {
				oi := e.item("r1", contract.NotifyCall, alice)
				oi.ExpiresAt = e.clk.now().Format(time.RFC3339)
				return oi
			},
			want: contract.ResultExpired,
		},
		"a call taken too late": {
			item: func(e *env) contract.OutboxItem {
				oi := e.item("r1", contract.NotifyCall, alice)
				oi.CreatedAt = e.clk.now().Add(-11 * time.Minute).Format(time.RFC3339)
				return oi
			},
			want: contract.ResultExpired,
		},
		"no devices": {
			setup: func(e *env) { require.NoError(t, e.st.DeleteDevice(ctx, "dAlice-iPhone-000001")) },
			want:  contract.ResultNoDevices,
		},
		"ring off on every device": {
			setup: func(e *env) {
				d, _ := e.st.GetDevice(ctx, "dAlice-iPhone-000001")
				d.Ring = false
				require.NoError(t, e.st.PutDevice(ctx, d))
			},
			want: contract.ResultNoDevices,
		},
		"the device's passkey is gone": {
			setup: func(e *env) {
				d, _ := e.st.GetDevice(ctx, "dAlice-iPhone-000001")
				d.CredentialID = []byte("cred-gone")
				require.NoError(t, e.st.PutDevice(ctx, d))
			},
			want: contract.ResultNoDevices,
		},
		"the device's passkey is someone else's": {
			setup: func(e *env) {
				d, _ := e.st.GetDevice(ctx, "dAlice-iPhone-000001")
				d.CredentialID = []byte("cred-bella")
				require.NoError(t, e.st.PutDevice(ctx, d))
				e.hub.passkeys["cred-bella"] = core.Passkey{PersonID: bella, CredentialID: []byte("cred-bella")}
			},
			want: contract.ResultNoDevices,
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.device("dAlice-iPhone-000001", alice, false)
			oi := e.item("r1", contract.NotifyCall, alice)
			if tt.item != nil {
				oi = tt.item(e)
			}
			ids := e.take(oi)
			if tt.setup != nil { // after the item is taken: the checks run when it is delivered
				tt.setup(e)
			}
			assert.Equal(t, tt.want, result(t, e.deliver(ids[0])))
			assert.Empty(t, e.relay.pushes())
			if strings.Contains(name, "passkey") {
				_, err := e.st.GetDevice(ctx, "dAlice-iPhone-000001")
				assert.ErrorIs(t, err, core.ErrNotFound, "the device is dropped")
			}
		})
	}
}

func TestPasskeyThatStillExistsKeepsTheDevice(t *testing.T) {
	e := newEnv(t)
	d := e.device("dAlice-iPhone-000001", alice, false)
	d.CredentialID = []byte("cred-alice")
	require.NoError(t, e.st.PutDevice(ctx, d))
	e.hub.passkeys["cred-alice"] = core.Passkey{PersonID: alice, CredentialID: []byte("cred-alice")}
	ids := e.take(e.item("r1", contract.NotifyAlert, alice))
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[0])))
}

// TestTakeRefusesBeforeStoring: an item that breaks a rule is stored already refused; one that cannot be reported
// is acknowledged and dropped; an id taken before is acknowledged again and not stored twice.
func TestTake(t *testing.T) {
	e := newEnv(t)
	e.device("dAlice-iPhone-000001", alice, false)
	bad := map[string]func(oi *contract.OutboxItem){
		"no title":          func(oi *contract.OutboxItem) { oi.Title = "" },
		"long title":        func(oi *contract.OutboxItem) { oi.Title = strings.Repeat("é", 101) },
		"long body":         func(oi *contract.OutboxItem) { oi.Body = strings.Repeat("é", 501) },
		"speech on alert":   func(oi *contract.OutboxItem) { oi.Speech = "hi" },
		"http url":          func(oi *contract.OutboxItem) { oi.URL = "http://example.com" },
		"long url":          func(oi *contract.OutboxItem) { oi.URL = "https://example.com/" + strings.Repeat("u", 1010) },
		"ring_for on alert": func(oi *contract.OutboxItem) { oi.RingFor = 30 },
		"bad created_at":    func(oi *contract.OutboxItem) { oi.CreatedAt = "yesterday" },
		"bad expires_at":    func(oi *contract.OutboxItem) { oi.ExpiresAt = "tomorrow" },
		"bad utf-8":         func(oi *contract.OutboxItem) { oi.Body = "\xff" },
		"live and a url": func(oi *contract.OutboxItem) {
			oi.URL, oi.Live = "https://example.com", &contract.LiveRef{Session: "l-0123456789abcdef"}
		},
		"live of no session": func(oi *contract.OutboxItem) { oi.Live = &contract.LiveRef{Session: "l-xyz"} },
		"live empty":         func(oi *contract.OutboxItem) { oi.Live = &contract.LiveRef{} },
	}
	var items []contract.OutboxItem
	for name, change := range bad {
		oi := e.item("bad-"+strings.ReplaceAll(name, " ", "_"), contract.NotifyAlert, alice)
		change(&oi)
		items = append(items, oi)
	}
	callBad := e.item("bad-call-ring", contract.NotifyCall, alice)
	callBad.RingFor = 10
	urgentCall := e.item("bad-call-urgent", contract.NotifyCall, alice)
	urgentCall.Urgent = true
	liveCall := e.item("bad-call-live", contract.NotifyCall, alice)
	liveCall.Live = &contract.LiveRef{Session: "l-0123456789abcdef"}
	kind := e.item("bad-kind", "sms", alice)
	noAcc := e.item("no-acc", contract.NotifyAlert, alice)
	noAcc.Account = "family"
	noID := e.item("", contract.NotifyAlert, alice)
	items = append(items, callBad, urgentCall, liveCall, kind, noAcc, noID)

	ids, err := e.svc.Take(ctx, "notes", items)
	require.NoError(t, err)
	assert.Len(t, ids, len(items), "everything is acknowledged")
	for name := range bad {
		it := e.st.byItemID(t, "notes", "bad-"+strings.ReplaceAll(name, " ", "_"))
		assert.Equal(t, "refused/invalid", result(t, it), name)
		assert.True(t, it.ResultPending)
	}
	assert.Equal(t, "refused/invalid", result(t, e.st.byItemID(t, "notes", "bad-call-ring")))
	assert.Equal(t, "refused/invalid", result(t, e.st.byItemID(t, "notes", "bad-call-urgent")))
	assert.Equal(t, "refused/invalid", result(t, e.st.byItemID(t, "notes", "bad-call-live")), "live is an alert's")
	assert.Equal(t, "refused/kind", result(t, e.st.byItemID(t, "notes", "bad-kind")))
	assert.Len(t, e.st.items, len(bad)+4, "the unreportable ones are dropped")

	// Taken before: acknowledged again, stored once.
	good := e.item("good", contract.NotifyAlert, alice)
	ids, err = e.svc.Take(ctx, "notes", []contract.OutboxItem{good, good})
	require.NoError(t, err)
	assert.Equal(t, []string{"good", "good"}, ids)
	assert.Len(t, e.st.items, len(bad)+5)

	// A store failure returns the ids taken so far.
	e.st.failNext = errBoom
	ids, err = e.svc.Take(ctx, "notes", []contract.OutboxItem{e.item("x1", contract.NotifyAlert, alice)})
	assert.ErrorIs(t, err, errBoom)
	assert.Empty(t, ids)
}

func TestPushOffRefusesEverything(t *testing.T) {
	e := newEnvWith(t, RelayOff)
	ids := e.take(e.item("r1", contract.NotifyCall, alice))
	assert.Equal(t, "refused/disabled", result(t, e.st.item(t, ids[0])))
}

func TestLimits(t *testing.T) {
	e := newEnv(t)
	e.device("dAlice-iPhone-000001", alice, false)
	var items []contract.OutboxItem
	for i := range 13 {
		items = append(items, e.item(fmt.Sprintf("c%d", i), contract.NotifyCall, alice))
	}
	for i := range 31 {
		items = append(items, e.item(fmt.Sprintf("a%d", i), contract.NotifyAlert, alice))
	}
	items = append(items, e.item("bella", contract.NotifyCall, bella))
	ids := e.take(items...)
	got := map[string]int{}
	for _, id := range ids {
		if it := e.deliver(id); it.State == StateDone {
			got[result(t, it)]++
		}
	}
	assert.Equal(t, 30, got[contract.ResultDelivered], "30 alerts")
	assert.Equal(t, 2, got["refused/rate_limited"])
	assert.Equal(t, 1, got[contract.ResultNoDevices])
	ringing := 0
	for _, id := range ids {
		if e.st.item(t, id).State == StateRinging {
			ringing++
		}
	}
	assert.Equal(t, 12, ringing)

	// Ten minutes later the window is free again.
	e.clk.add(10*time.Minute + time.Second)
	ids = e.take(e.item("later", contract.NotifyAlert, alice))
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[0])))
}

func TestModuleLimit(t *testing.T) {
	w := newWindows(limitWindow)
	now := time.Now()
	for range limitModule {
		ok, _ := w.allow(now, []string{"m|notes"}, []int{limitModule})
		require.True(t, ok)
	}
	ok, wait := w.allow(now.Add(time.Minute), []string{"m|notes"}, []int{limitModule})
	assert.False(t, ok)
	assert.Equal(t, 9*time.Minute, wait)
	ok, _ = w.allow(now.Add(10*time.Minute+time.Millisecond), []string{"m|notes"}, []int{limitModule})
	assert.True(t, ok)
	w.sweep(now.Add(time.Hour))
	assert.Empty(t, w.m)
}

// TestAppleAnswers: 410 and the two 400s drop the token (a device without a VoIP token is dropped, an alert token
// cleared); 429 and 5xx are tried again; another 4xx fails.
func TestAppleAnswers(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	watch := e.device("dAlice-Watch-0000001", alice, true)
	e.relay.answer(watch.VoIPToken, relayAnswer{ans: pushrelay.Answer{Status: 410, Reason: "Unregistered"}})
	e.relay.answer(phone.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 400, Reason: "BadDeviceToken"}})

	ids := e.take(e.item("c1", contract.NotifyCall, alice), e.item("a1", contract.NotifyAlert, alice))
	assert.Equal(t, StateRinging, e.deliver(ids[0]).State, "the phone rings")
	_, err := e.st.GetDevice(ctx, watch.ID)
	assert.ErrorIs(t, err, core.ErrNotFound, "the watch is dropped")
	it := e.deliver(ids[1])
	assert.Equal(t, contract.ResultFailed, result(t, it))
	d, err := e.st.GetDevice(ctx, phone.ID)
	require.NoError(t, err)
	assert.Empty(t, d.AlertToken, "the alert token is cleared, the device stays")

	// A watch's own alert token that Apple refuses for good is cleared, as an iPhone's; the watch stays.
	ew := newEnv(t)
	w := ew.alertWatch("dAlice-Watch-0000001", alice)
	ew.relay.answer(w.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 410, Reason: "Unregistered"}})
	wids := ew.take(ew.item("a1", contract.NotifyAlert, alice))
	assert.Equal(t, contract.ResultFailed, result(t, ew.deliver(wids[0])))
	wd, err := ew.st.GetDevice(ctx, w.ID)
	require.NoError(t, err)
	assert.Empty(t, wd.AlertToken, "the watch's alert token is cleared")
	assert.NotEmpty(t, wd.VoIPToken, "its VoIP token is not")

	// 429, then 503, then 200: tried again with backoff while the item lives.
	e2 := newEnv(t)
	p2 := e2.device("dBella-iPhone-000002", bella, false)
	e2.relay.answer(p2.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 429, Reason: "TooManyRequests"}},
		relayAnswer{ans: pushrelay.Answer{Status: 503}}, relayAnswer{ans: pushrelay.Answer{Status: 200}})
	ids = e2.take(e2.item("a1", contract.NotifyAlert, bella))
	it = e2.deliver(ids[0])
	assert.Equal(t, StatePending, it.State)
	assert.Equal(t, e2.clk.now().Add(2*time.Second), it.NextAt)
	e2.clk.add(2 * time.Second)
	it = e2.deliver(ids[0])
	assert.Equal(t, e2.clk.now().Add(4*time.Second), it.NextAt, "doubled")
	e2.clk.add(4 * time.Second)
	assert.Equal(t, contract.ResultDelivered, result(t, e2.deliver(ids[0])))
	assert.Len(t, e2.relay.pushes(), 3)

	// Another refusal of Apple fails for good.
	e3 := newEnv(t)
	p3 := e3.device("dBella-iPhone-000002", bella, false)
	e3.relay.answer(p3.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 400, Reason: "PayloadTooLarge"}})
	ids = e3.take(e3.item("a1", contract.NotifyAlert, bella))
	assert.Equal(t, contract.ResultFailed, result(t, e3.deliver(ids[0])))
}

// TestRelayRefusals: rate_limited waits Retry-After; refused stops all sending for 10 minutes, and the items fail as
// they expire; an unreachable relay is tried again; a bad request fails.
func TestRelayRefusals(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	e.relay.answer(phone.AlertToken,
		relayAnswer{err: relayRefusal(pushrelay.RefusedRateLimited, 30*time.Second)},
		relayAnswer{err: errBoom}, relayAnswer{})
	ids := e.take(e.item("a1", contract.NotifyAlert, alice))
	it := e.deliver(ids[0])
	assert.Equal(t, e.clk.now().Add(30*time.Second), it.NextAt, "Retry-After")
	e.clk.add(30 * time.Second)
	it = e.deliver(ids[0])
	assert.Equal(t, StatePending, it.State, "unreachable: tried again")
	e.clk.add(time.Minute)
	e.relay.answer(phone.AlertToken)
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[0])))

	// refused: the hub stops sending for 10 minutes.
	e.relay.answer(phone.VoIPToken, relayAnswer{err: relayRefusal(pushrelay.RefusedKey, 0)})
	ids = e.take(e.item("c1", contract.NotifyCall, alice), e.item("a2", contract.NotifyAlert, alice))
	it = e.deliver(ids[0])
	assert.Equal(t, StatePending, it.State)
	n := len(e.relay.pushes())
	it = e.deliver(ids[1])
	assert.Len(t, e.relay.pushes(), n, "nothing is sent while paused")
	assert.Equal(t, e.clk.now().Add(10*time.Minute), it.NextAt)
	e.clk.add(45 * time.Second)
	assert.Equal(t, contract.ResultFailed, result(t, e.deliver(ids[0])), "the call fails when its ring would end")
	e.clk.add(10 * time.Minute)
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[1])), "sending again after the pause")
	assert.NotEmpty(t, e.logs.FilterMessageSnippet("refuses the hub's pushes").All())

	// A refusal of the request itself fails.
	e.relay.answer(phone.AlertToken, relayAnswer{err: relayRefusal(pushrelay.RefusedTopic, 0)})
	ids = e.take(e.item("a3", contract.NotifyAlert, alice))
	assert.Equal(t, contract.ResultFailed, result(t, e.deliver(ids[0])))
}

func TestAlertFailsAtItsExpiry(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	e.relay.answer(phone.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 500}})
	oi := e.item("a1", contract.NotifyAlert, alice)
	oi.ExpiresAt = e.clk.now().Add(time.Minute).Format(time.RFC3339)
	ids := e.take(oi)
	for range 20 {
		it := e.deliver(ids[0])
		if it.State == StateDone {
			break
		}
		require.False(t, it.NextAt.After(e.clk.now().Add(time.Minute)), "never after the expiry")
		e.clk.add(it.NextAt.Sub(e.clk.now()))
	}
	it := e.st.item(t, ids[0])
	assert.Equal(t, contract.ResultFailed, result(t, it))
	assert.False(t, it.Result.At.After(e.clk.now()))
}

func TestResultsAreRetriedThenDropped(t *testing.T) {
	e := newEnv(t)
	ids := e.take(e.item("r1", contract.NotifyAlert, alice))
	assert.Equal(t, contract.ResultNoDevices, result(t, e.deliver(ids[0])))
	e.mods.resultErr = errBoom
	e.svc.sendResults(ctx, "notes")
	it := e.st.item(t, ids[0])
	assert.True(t, it.ResultPending)
	assert.Equal(t, 1, it.ResultAttempts)
	assert.Equal(t, e.clk.now().Add(5*time.Second), it.ResultNextAt)
	e.svc.sendResults(ctx, "notes")
	assert.Equal(t, 1, e.st.item(t, ids[0]).ResultAttempts, "not due yet")
	e.clk.add(5 * time.Second)
	e.svc.sendResults(ctx, "notes")
	assert.Equal(t, e.clk.now().Add(10*time.Second), e.st.item(t, ids[0]).ResultNextAt, "doubled")
	assert.Equal(t, 10*time.Minute, resultBackoff(20), "at most 10 minutes")

	e.clk.add(24 * time.Hour)
	e.svc.sendResults(ctx, "notes")
	assert.False(t, e.st.item(t, ids[0]).ResultPending, "dropped after a day")
	assert.NotEmpty(t, e.logs.FilterMessageSnippet("never took a result").All())

	// A module that answers takes it at once.
	e.mods.resultErr = nil
	ids = e.take(e.item("r2", contract.NotifyAlert, alice))
	e.deliver(ids[0])
	e.svc.sendResults(ctx, "notes")
	require.Len(t, e.mods.gotResults(), 1)
	assert.Equal(t, "r2", e.mods.gotResults()[0].Result.ID)
}

// TestErasePerson: a person who leaves loses their devices and switches, and their open items end refused (person),
// a ringing call too, whose capabilities stop working at once.
func TestErasePerson(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	e.device("dBella-iPhone-000002", bella, false)
	off := false
	require.NoError(t, e.st.PutSwitch(ctx, Switch{Account: accA, Person: alice, Module: "notes", Alert: &off}))
	ids := e.take(e.item("c1", contract.NotifyCall, alice), e.item("a1", contract.NotifyCall, alice),
		e.item("b1", contract.NotifyCall, bella))
	e.deliver(ids[0])
	capability := e.capOf(phone.ID)

	require.NoError(t, e.svc.ErasePerson(ctx, accA, alice))
	require.NoError(t, e.svc.ErasePerson(ctx, accA, alice), "again: nothing left")
	devs, _ := e.st.ListDevices(ctx, alice)
	assert.Empty(t, devs)
	sws, _ := e.st.ListSwitches(ctx, accA, alice)
	assert.Empty(t, sws)
	assert.Equal(t, "refused/person", result(t, e.st.item(t, ids[0])))
	assert.Equal(t, "refused/person", result(t, e.st.item(t, ids[1])))
	assert.ErrorIs(t, e.svc.Answer(ctx, ids[0], capability, phone.ID, CallAnswered), errNoCall)
	assert.Equal(t, StatePending, e.st.item(t, ids[2]).State, "Bella's stays")
	devs, _ = e.st.ListDevices(ctx, bella)
	assert.Len(t, devs, 1)
}

func TestRemovedModuleIsDropped(t *testing.T) {
	e := newEnv(t)
	ids := e.take(e.item("r1", contract.NotifyAlert, alice))
	require.NoError(t, e.st.PutSwitch(ctx, Switch{Account: accA, Person: alice, Module: "notes"}))
	e.svc.sweep(ctx)
	_ = e.st.item(t, ids[0])
	e.reg.remove("notes")
	e.svc.sweep(ctx)
	_, err := e.st.GetItem(ctx, ids[0])
	assert.ErrorIs(t, err, core.ErrNotFound)
	assert.Empty(t, e.st.switches)
}

// TestLogsHoldNoContent: titles, texts, tokens, keys and capabilities never reach a log line.
func TestLogsHoldNoContent(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	e.relay.answer(phone.VoIPToken, relayAnswer{ans: pushrelay.Answer{Status: 410}})
	oi := e.item("r1", contract.NotifyCall, alice)
	oi.Title, oi.Speech = "Secret-title-marker", "Secret-speech-marker"
	ids := e.take(oi)
	e.deliver(ids[0])
	for _, entry := range e.logs.All() {
		line := entry.Message
		for k, v := range entry.ContextMap() {
			line += " " + k + "=" + toString(v)
		}
		for _, secret := range []string{"Secret-title-marker", "Secret-speech-marker", phone.VoIPToken,
			phone.AlertToken, b64(phone.SealKey)} {
			assert.NotContains(t, line, secret)
		}
	}
	assert.NotEmpty(t, e.logs.All())
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
