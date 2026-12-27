package notify

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/internal/pushrelay/fcm/fcmtest"
	"github.com/devXpro/family-hub/pkg/contract"
)

// fcmToken is a made-up FCM registration token of a device: mixed case, ':' and '-', as Google's are.
func fcmToken(device string) string {
	return "fMx" + device + ":APA91bH-Token_" + strings.Repeat("Qz", 40)
}

// fcmPhone stores an Android phone of Alice with an FCM token, and keys k when k is set.
func (e *env) fcmPhone(id string, k *phone) Device {
	e.t.Helper()
	d := e.device(id, alice, false)
	d.Platform, d.Bundle, d.Name, d.VoIPToken, d.AlertToken, d.FCMToken = PlatformAndroid, androidApp,
		DeviceAndroid, "", "", fcmToken(id)
	if k != nil {
		d.Keys = &DeviceKeys{Sign: k.signPub(), Agree: k.agreePub(), SetAt: e.clk.now()}
	}
	require.NoError(e.t, e.st.PutDevice(ctx, d))
	return d
}

// TestFCMTokenRegisters: an Android phone puts its FCM token with its session or its own secret, as the app got it;
// it then takes alerts and calls. A token of another shape, or one on an Apple device, is refused.
func TestFCMTokenRegisters(t *testing.T) {
	e := newAndroidEnv(t)
	const id = "dAlice-Android-00001"
	body := androidBody(bytes.Repeat([]byte{7}, 32))
	body["fcm_token"] = fcmToken(id)
	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, body)
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	assert.Equal(t, true, a.body["device"].(map[string]any)["alerts"])
	secret := a.body["secret"].(string)
	d, err := e.st.GetDevice(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, fcmToken(id), d.FCMToken, "case kept")

	own := func(b map[string]any) answer {
		return e.do(nobody, http.MethodPost, PublicPrefix+"/devices/"+id+"/tokens", b, "Authorization", "Device "+secret)
	}
	newToken := fcmToken("renewed-000000001")
	require.Equal(t, http.StatusNoContent, own(map[string]any{"fcm_token": newToken}).code)
	d, _ = e.st.GetDevice(ctx, id)
	assert.Equal(t, newToken, d.FCMToken)
	require.Equal(t, http.StatusNoContent, own(map[string]any{"fcm_token": ""}).code)
	d, _ = e.st.GetDevice(ctx, id)
	assert.Empty(t, d.FCMToken, `"" clears it`)
	e.clk.add(time.Minute)
	assert.Equal(t, http.StatusBadRequest, own(map[string]any{"fcm_token": "short"}).code)

	for name, token := range map[string]string{"short": "abc", "a slash": fcmToken(id) + "/x",
		"a space": "fMx token with spaces 0123456789", "too long": strings.Repeat("a", 1025)} {
		a = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"fcm_token": token})
		assert.Equal(t, http.StatusBadRequest, a.code, name)
	}
	ios := e.register(aliceApp, "dAlice-iPhone-000001", false)
	require.Equal(t, http.StatusCreated, ios.code)
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-iPhone-000001", map[string]any{"fcm_token": fcmToken(id)})
	assert.Equal(t, http.StatusBadRequest, a.code, "an iPhone has no FCM token")
	iosSecret := ios.body["secret"].(string)
	a = e.do(nobody, http.MethodPost, PublicPrefix+"/devices/dAlice-iPhone-000001/tokens",
		map[string]any{"fcm_token": fcmToken(id)}, "Authorization", "Device "+iosSecret)
	assert.Equal(t, http.StatusBadRequest, a.code)
	a = e.do(nobody, http.MethodPost, PublicPrefix+"/devices/dAlice-iPhone-000001/tokens",
		map[string]any{"fcm_token": ""}, "Authorization", "Device "+iosSecret)
	assert.Equal(t, http.StatusNoContent, a.code, "an empty one is none, as in a PUT")
}

// TestFCMCallAndAlert: an Android phone's call and alert go to the relay as FCM pushes: service fcm, the app's
// applicationId as the topic, no env, apns-id or collapse id, the call's end as its expiration, and the sealed {r, s}
// that opens for the app and the device. Its test pushes work.
func TestFCMCallAndAlert(t *testing.T) {
	e := newAndroidEnv(t)
	d := e.fcmPhone("dAlice-Android-00001", nil)
	call := e.deliver(e.take(e.item("c1", contract.NotifyCall, alice))[0])
	assert.Equal(t, StateRinging, call.State)
	alert := e.deliver(e.take(e.item("a1", contract.NotifyAlert, alice))[0])
	require.NotNil(t, alert.Result)
	assert.Equal(t, contract.ResultDelivered, alert.Result.State)

	pushes := e.relay.pushes()
	require.Len(t, pushes, 2)
	for i, want := range []string{pushrelay.PushVoIP, pushrelay.PushAlert} {
		req := pushes[i]
		assert.Equal(t, pushrelay.ServiceFCM, req.Service)
		assert.Equal(t, d.FCMToken, req.Token)
		assert.Equal(t, want, req.PushType)
		assert.Equal(t, androidApp, req.Topic)
		assert.Empty(t, req.Env)
		assert.Empty(t, req.ID)
		assert.Empty(t, req.CollapseID)
		assert.Equal(t, priorityNow, req.Priority)
		p, outer := e.open(req)
		assert.Len(t, outer, 2, "r and s only")
		assert.Equal(t, d.ID, outer["r"])
		assert.Equal(t, "Pills", p.Title)
		if want == pushrelay.PushVoIP {
			assert.Equal(t, call.Call.Exp.Unix(), req.Expiration)
			assert.Equal(t, contract.NotifyCall, p.Kind)
			assert.Len(t, p.Cap, 43)
		}
	}

	for i, kind := range []string{"call", "alert"} {
		a := e.do(aliceBrowser, http.MethodPost, "/api/me/devices/"+d.ID+"/test", map[string]any{"kind": kind})
		require.Equal(t, http.StatusAccepted, a.code, kind)
		e.deliver(a.body["id"].(string))
		pushes = e.relay.pushes()
		require.Len(t, pushes, 3+i, kind)
		req := pushes[2+i]
		assert.Equal(t, pushrelay.ServiceFCM, req.Service, kind)
		assert.Equal(t, []string{pushrelay.PushVoIP, pushrelay.PushAlert}[i], req.PushType, kind)
		p, _ := e.open(req)
		assert.Equal(t, KindTest, p.Kind, kind)
		// The phone never sees the push type: a test call is the test push with exp, cap and api, as every call.
		if kind == "call" {
			assert.NotZero(t, p.Exp, kind)
			assert.Len(t, p.Cap, 43, kind)
			assert.NotEmpty(t, p.API, kind)
		} else {
			assert.Zero(t, p.Exp, kind)
			assert.Empty(t, p.Cap+p.API, kind)
		}
	}
}

// sealedKeys is the sealed JSON of push req, every key as the app reads it.
func (e *env) sealedKeys(req pushrelay.SendRequest) map[string]any {
	e.t.Helper()
	var outer struct{ R, S string }
	require.NoError(e.t, json.Unmarshal(req.Payload, &outer))
	d, err := e.st.GetDevice(ctx, outer.R)
	require.NoError(e.t, err)
	padded, err := Open(e.devKeys[outer.R], AAD(d.Bundle, outer.R), outer.S)
	require.NoError(e.t, err)
	var m map[string]any
	require.NoError(e.t, json.Unmarshal(Unpad(padded), &m))
	return m
}

// TestFCMQuietAndCollapse: an FCM push has no aps and no collapse id, so what an iPhone's hub alert says there travels
// sealed to an Android phone: "quiet": true for a quiet one, and "collapse", its group's apns-collapse-id, for one of a
// group. An alert without a group has no collapse (the app replaces by its id, as Apple does), and an iPhone's sealed
// JSON never has either.
func TestFCMQuietAndCollapse(t *testing.T) {
	e := newAndroidEnv(t)
	e.fcmPhone("dAlice-Android-00001", nil)
	e.device("dAlice-iPhone-000001", alice, false)
	group := "tunnel|f-0123456789abcdef|1766402520000"
	for _, kind := range []string{"down", "restored"} {
		require.NoError(t, e.svc.SendHubAlert(ctx, HubAlert{Account: accA, People: []core.PersonID{alice},
			Key: group + "|" + kind, Title: "Home tunnel", Body: kind, Group: group, Quiet: kind == "restored"}))
		e.deliver(e.hubItem(group+"|"+kind, alice).ID)
	}
	require.NoError(t, e.svc.SendHubAlert(ctx, HubAlert{Account: accA, People: []core.PersonID{alice}, Key: "lone",
		Title: "x"}))
	e.deliver(e.hubItem("lone", alice).ID)
	var android, iphone []pushrelay.SendRequest
	for _, req := range e.relay.pushes() {
		if req.Service == pushrelay.ServiceFCM {
			android = append(android, req)
		} else {
			iphone = append(iphone, req)
		}
	}
	require.Len(t, android, 3)
	require.Len(t, iphone, 3)
	collapse := iphone[0].CollapseID
	require.Len(t, collapse, 32)

	down, back, lone := e.sealedKeys(android[0]), e.sealedKeys(android[1]), e.sealedKeys(android[2])
	assert.Equal(t, collapse, down["collapse"], "the iPhone's apns-collapse-id")
	assert.Equal(t, collapse, back["collapse"], "the restored replaces the down")
	assert.NotContains(t, down, "quiet")
	assert.Equal(t, true, back["quiet"])
	assert.Equal(t, "restored", back["body"])
	assert.NotContains(t, lone, "collapse")
	assert.NotContains(t, lone, "quiet")
	for _, req := range android {
		assert.Empty(t, req.CollapseID)
		assert.NotContains(t, string(req.Payload), "aps")
	}
	for i, req := range iphone {
		m := e.sealedKeys(req)
		assert.NotContains(t, m, "quiet", i)
		assert.NotContains(t, m, "collapse", i)
	}
	_, outer := e.open(iphone[1])
	assert.Equal(t, "passive", outer["aps"].(map[string]any)["interruption-level"])
}

// TestFCMHubAlertLanguage: an Android phone that takes alerts says the person's language for a hub alert as an iPhone
// does, when it was used last; one without an FCM token does not.
func TestFCMHubAlertLanguage(t *testing.T) {
	e := newAndroidEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	phone.Lang, phone.LastUsedAt = "de", e.clk.now().Add(-time.Hour)
	require.NoError(t, e.st.PutDevice(ctx, phone))
	android := e.fcmPhone("dAlice-Android-00001", nil)
	android.Lang, android.LastUsedAt = "ru", e.clk.now()
	require.NoError(t, e.st.PutDevice(ctx, android))
	mute := e.fcmPhone("dAlice-Android-00002", nil)
	mute.Lang, mute.LastUsedAt, mute.FCMToken = "uk", e.clk.now().Add(time.Hour), ""
	require.NoError(t, e.st.PutDevice(ctx, mute))
	texts := map[string]HubText{"ru": {Title: "Туннель не работает"}, "de": {Title: "Der Tunnel ist aus"},
		"uk": {Title: "Тунель не працює"}}
	require.NoError(t, e.svc.SendHubAlert(ctx, HubAlert{Account: accA, People: []core.PersonID{alice}, Key: "k",
		Title: "The tunnel is down", Texts: texts}))
	assert.Equal(t, "Туннель не работает", e.hubItem("k", alice).Title)
}

// TestFCMRetryAfterHoldsNoIPhone: the Android relay's Retry-After, or a pause of Android pushes, never holds back an
// iPhone of the same item that is still to get it: the next round is the iPhone's backoff, and the Android phone is
// tried with it (paused, it is not sent to). With no other device left to try, the Android relay's Retry-After counts.
func TestFCMRetryAfterHoldsNoIPhone(t *testing.T) {
	e := newAndroidEnv(t)
	relay := &fakeRelay{answers: map[string][]relayAnswer{}}
	e.svc.AndroidRelay = relay
	d := e.fcmPhone("dAlice-Android-00001", nil)
	ios := e.device("dAlice-iPhone-000001", alice, false)
	relay.answer(d.FCMToken, relayAnswer{err: relayRefusal(pushrelay.RefusedRateLimited, 6*time.Hour)})
	e.relay.answer(ios.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 503}}, relayAnswer{ans: pushrelay.Answer{
		Status: 200}})
	id := e.take(e.item("a1", contract.NotifyAlert, alice))[0]
	it := e.deliver(id)
	assert.Equal(t, e.clk.now().Add(retryFirst), it.NextAt, "the iPhone's backoff, not the Android relay's 6 h")

	e.clk.add(retryFirst)
	it = e.deliver(id)
	assert.Equal(t, TargetSent, targetOf(t, it, ios.ID).Status, "the iPhone got it at its own retry")
	assert.Equal(t, TargetPending, targetOf(t, it, d.ID).Status)
	assert.Equal(t, e.clk.now().Add(6*time.Hour), it.NextAt, "the Android phone alone: its relay's Retry-After")
	assert.Len(t, relay.pushes(), 2, "tried again with the iPhone")

	// Google refusing the Android relay's account pauses Android pushes; an iPhone that Apple answers 503 is tried
	// again at its backoff, and the paused Android phone is not sent to meanwhile.
	e = newAndroidEnv(t)
	relay = &fakeRelay{answers: map[string][]relayAnswer{}}
	e.svc.AndroidRelay = relay
	d = e.fcmPhone("dAlice-Android-00001", nil)
	ios = e.device("dAlice-iPhone-000001", alice, false)
	relay.answer(d.FCMToken, relayAnswer{err: relayRefusal(pushrelay.RefusedKey, 0)})
	e.relay.answer(ios.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 503}})
	id = e.take(e.item("a1", contract.NotifyAlert, alice))[0]
	it = e.deliver(id)
	assert.Equal(t, e.clk.now().Add(retryFirst), it.NextAt, "not the 10 minutes of the pause")
	e.clk.add(retryFirst)
	it = e.deliver(id)
	assert.Equal(t, e.clk.now().Add(2*retryFirst), it.NextAt, "doubled, the iPhone's")
	assert.Len(t, relay.pushes(), 1, "paused: not sent again")
	assert.Len(t, e.relay.pushes(), 2)
}

// hangingRelay is an Android relay that never answers: every push waits until the hub gives up on it. It counts the
// pushes in flight, and the most at once.
type hangingRelay struct {
	mu            sync.Mutex
	flight, most  int
	sent, expired int
}

func (r *hangingRelay) Send(ctx context.Context, _ pushrelay.SendRequest) (pushrelay.Answer, error) {
	r.mu.Lock()
	r.sent++
	r.flight++
	r.most = max(r.most, r.flight)
	r.mu.Unlock()
	<-ctx.Done()
	r.mu.Lock()
	r.flight--
	r.expired++
	r.mu.Unlock()
	return pushrelay.Answer{}, ctx.Err()
}

func (*hangingRelay) Info(context.Context) (pushrelay.Info, error) { return pushrelay.Info{}, nil }

func (r *hangingRelay) counts() (flight, most, sent int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.flight, r.most, r.sent
}

// TestFCMSlowRelayHoldsNoIPhone: an Android relay that hangs holds at most half of the hub's delivery workers, so with
// more Android pushes due than there are workers, another person's iPhone call and alert still go out at once; the
// Android pushes that found the FCM slots taken wait for their next round, pending, without being sent. An FCM push
// gives up after fcmSendTimeout, Apple's keep sendTimeout.
func TestFCMSlowRelayHoldsNoIPhone(t *testing.T) {
	e := newAndroidEnv(t)
	e.svc.opts = Options{Now: e.clk.now, DispatchEvery: 10 * time.Millisecond, ResultsEvery: time.Hour,
		SyncEvery: time.Hour, SweepEvery: time.Hour}.withDefaults()
	require.Equal(t, 8, e.svc.opts.Workers, "the production setting")
	relay := &hangingRelay{}
	e.svc.AndroidRelay = relay
	e.fcmPhone("dAlice-Android-00001", nil)
	phone := e.device("dBella-iPhone-000001", bella, false)
	var android []string
	for i := range 12 { // more than the hub's 8 workers
		android = append(android, e.take(e.item(fmt.Sprintf("a%d", i), contract.NotifyAlert, alice))...)
	}
	require.NoError(t, e.svc.OnStart(ctx))
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, e.svc.OnStop(stop))
	})
	require.Eventually(t, func() bool {
		flight, _, _ := relay.counts()
		return flight >= 4
	}, 5*time.Second, time.Millisecond, "Android pushes hang at the relay")

	start := time.Now()
	e.take(e.item("call", contract.NotifyCall, bella), e.item("note", contract.NotifyAlert, bella))
	require.Eventually(t, func() bool {
		var call, alert bool
		for _, p := range e.relay.pushes() {
			call = call || p.Token == phone.VoIPToken
			alert = alert || p.Token == phone.AlertToken
		}
		return call && alert
	}, 3*time.Second, 5*time.Millisecond, "the iPhone's call and alert wait for the Android relay")
	t.Logf("with the Android relay hanging, the iPhone's call and alert went out after %v",
		time.Since(start).Round(time.Millisecond))

	_, most, sent := relay.counts()
	assert.Equal(t, 4, most, "never more than half the workers at the Android relay")
	assert.Equal(t, 4, sent, "the others were not sent")
	// An Android push that found the slots taken is tried again at its next round; the 4 in flight hold their round's
	// lease.
	assert.Eventually(t, func() bool {
		waiting := 0
		for _, id := range android {
			it := e.st.item(t, id)
			if it.Attempts == 1 && it.State == StatePending && len(it.Targets) == 1 &&
				it.Targets[0].Status == TargetPending && it.NextAt.Equal(e.clk.now().Add(retryFirst)) {
				waiting++
			}
		}
		return waiting == 8
	}, 3*time.Second, 5*time.Millisecond)
	assert.Less(t, fcmSendTimeout, sendTimeout)
}

// targetOf is the target of device in item it.
func targetOf(t *testing.T, it Item, device string) Target {
	t.Helper()
	for _, tg := range it.Targets {
		if tg.Device == device {
			return tg
		}
	}
	require.Failf(t, "no target", "device %s", device)
	return Target{}
}

// TestFCMTokenIsNoAPNsToken: an FCM token is matched against FCM tokens only. An Android phone that registers an
// iPhone's APNs token as its FCM token (hex is a valid FCM token too) neither deletes its person's iPhone nor clears
// another person's token; the same FCM token on another Android phone still settles it as on an iPhone.
func TestFCMTokenIsNoAPNsToken(t *testing.T) {
	e := newAndroidEnv(t)
	alicePhone := e.device("dAlice-iPhone-000001", alice, false)
	bellaPhone := e.device("dBella-iPhone-000001", bella, false)
	for _, tc := range []struct {
		app   who
		id    string
		token string
	}{
		{aliceApp, "dAlice-Android-00001", alicePhone.VoIPToken},
		{aliceApp, "dAlice-Android-00002", alicePhone.AlertToken},
		{bellaApp, "dBella-Android-00001", bellaPhone.AlertToken},
	} {
		body := androidBody(bytes.Repeat([]byte{7}, 32))
		body["fcm_token"] = tc.token
		a := e.do(tc.app, http.MethodPut, "/api/me/devices/"+tc.id, body)
		require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	}
	for _, want := range []Device{alicePhone, bellaPhone} {
		got, err := e.st.GetDevice(ctx, want.ID)
		require.NoError(t, err, want.ID)
		assert.Equal(t, want.VoIPToken, got.VoIPToken, want.ID)
		assert.Equal(t, want.AlertToken, got.AlertToken, want.ID)
	}

	// The same FCM token: Alice's reinstall replaces her older entry; on Bella's phone it is cleared.
	body := androidBody(bytes.Repeat([]byte{8}, 32))
	body["fcm_token"] = alicePhone.VoIPToken
	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-Android-00003", body)
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	_, err := e.st.GetDevice(ctx, "dAlice-Android-00001")
	require.ErrorIs(t, err, core.ErrNotFound, "her reinstall")
	body["fcm_token"] = bellaPhone.AlertToken
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-Android-00003", body)
	require.Equal(t, http.StatusOK, a.code, "%v", a.body)
	got, err := e.st.GetDevice(ctx, "dBella-Android-00001")
	require.NoError(t, err)
	assert.Empty(t, got.FCMToken, "another person's: cleared, never deleted")
}

// TestFCMConfirm: an Android phone with keys and an FCM token gets a confirmation's push, sealed as an iPhone's,
// with its own capability; muted, it gets none and stays a quiet device.
func TestFCMConfirm(t *testing.T) {
	e := newAndroidEnv(t)
	k := newPhone(t, "dAlice-Android-00001")
	e.fcmPhone(k.id, &k)
	oi := e.confirmItem("c1", alice, contract.RequiresDevice)
	id := e.takeVault(oi)[0]
	it := e.deliver(id)
	require.Len(t, it.Targets, 1)
	assert.Equal(t, TargetSent, it.Targets[0].Status)
	pushes := e.relay.pushes()
	require.Len(t, pushes, 1)
	assert.Equal(t, pushrelay.ServiceFCM, pushes[0].Service)
	assert.Equal(t, pushrelay.PushAlert, pushes[0].PushType)
	p, _ := e.open(pushes[0])
	assert.Equal(t, contract.NotifyConfirm, p.Kind)
	assert.Equal(t, "4821", p.Code)
	assert.Equal(t, e.capOfItem(k.id, id), p.Cap)
	a := e.answerConfirm(id, k.answerBody(t, p.Cap, oi, "approved", "", ms(e.clk.now()), "", true))
	require.Equal(t, http.StatusNoContent, a.code, "%v", a.body)
}

// TestFCMLargestCallFits: every field at the longest the contract and the hub allow, in the characters that cost the
// most bytes, fits FCM's 4096 bytes of a data message with a device id of 64 characters: body and speech are
// shortened, nothing else. A confirmation at its longest fits whole, and a quiet hub alert of a group keeps its title.
func TestFCMLargestCallFits(t *testing.T) {
	const (
		four = "🙂"
		sep  = " "
	)
	hub := "https://" + strings.Repeat("h", 100) + ".example.com"
	device := strings.Repeat("d", 64)
	key := make([]byte, 32)
	url := "https://example.com/?" + strings.Repeat("&<>'", (contract.ItemMaxURLBytes-21)/4)
	require.True(t, httpsURL(url))
	for _, worst := range []Plain{
		{V: 1, Hub: hub, Kind: contract.NotifyCall, ID: "ntf_aaaaaaaaaaaaaaaa", Module: strings.Repeat("m", 31),
			ModuleName: strings.Repeat(sep, 40), Title: strings.Repeat(four, 100), Subtitle: strings.Repeat(four, 100),
			Body: strings.Repeat("\"\n", 250), Speech: strings.Repeat(four, 500), URL: url, Urgent: true,
			T0: 1765357200000, Exp: 1765357260000, Cap: strings.Repeat("c", 43), API: hub + PublicPrefix},
		{V: 1, Hub: hub, Kind: contract.NotifyAlert, ID: "ntf_aaaaaaaaaaaaaaaa", Module: strings.Repeat("m", 31),
			ModuleName: strings.Repeat(sep, 40), Title: strings.Repeat(four, 100), Subtitle: strings.Repeat(four, 100),
			Body: strings.Repeat(four, 500), URL: url, Urgent: true, T0: 1765357200000},
		{V: 1, Hub: hub, Kind: contract.NotifyConfirm, ID: "ntf_aaaaaaaaaaaaaaaa", Module: strings.Repeat("m", 31),
			ModuleName: strings.Repeat(sep, 40) + " · " + strings.Repeat("m", 31), Title: strings.Repeat(four, 100),
			Code: strings.Repeat("9", 8), Urgent: true, T0: 1765357200000, Exp: 1765357260000,
			Cap: strings.Repeat("c", 43), API: hub + PublicPrefix},
		{V: 1, Hub: hub, Kind: contract.NotifyAlert, ID: "ntf_aaaaaaaaaaaaaaaa", Title: strings.Repeat(four, 100),
			Body: strings.Repeat(four, 500), T0: 1765357200000, quiet: true, collapse: strings.Repeat("c", 32)},
	} {
		b, err := buildPayload(worst, shapeFCM, sealTarget{key: key, bundle: androidApp, device: device})
		require.NoError(t, err, worst.Kind)
		got, outer := openPayload(t, key, androidApp, device, b)
		s := outer["s"].(string)
		assert.LessOrEqual(t, pushrelay.FCMDataSize(device, s), pushrelay.MaxFCMData, worst.Kind)
		assert.Equal(t, worst.Title, got.Title, worst.Kind)
		assert.Equal(t, worst.Subtitle, got.Subtitle, worst.Kind)
		assert.Equal(t, worst.URL, got.URL, worst.Kind)
		assert.Equal(t, worst.ModuleName, got.ModuleName, worst.Kind)
		assert.Equal(t, worst.Cap, got.Cap, worst.Kind)
		assert.Equal(t, worst.Code, got.Code, worst.Kind)
		if worst.Kind == contract.NotifyCall {
			assert.True(t, strings.HasSuffix(got.Speech, "…"), "the speech is shortened")
			assert.Greater(t, utf8.RuneCountInString(got.Speech)+utf8.RuneCountInString(got.Body), 50,
				"as little as needed")
		}
		if worst.Kind == contract.NotifyConfirm {
			assert.Equal(t, worst, got, "a confirmation fits whole")
		}
	}

	// The same call keeps more of its texts in Apple's 5120 bytes: the budgets differ, the format does not.
	apple, err := buildPayload(Plain{V: 1, Hub: hubURL, Kind: contract.NotifyCall, ID: "ntf_aaaaaaaaaaaaaaaa",
		Body: strings.Repeat(four, 500), Speech: strings.Repeat(four, 500)}, pushrelay.PushVoIP, sealTarget{key: key, bundle: iosApp, device: device})
	require.NoError(t, err)
	android, err := buildPayload(Plain{V: 1, Hub: hubURL, Kind: contract.NotifyCall, ID: "ntf_aaaaaaaaaaaaaaaa",
		Body: strings.Repeat(four, 500), Speech: strings.Repeat(four, 500)}, shapeFCM, sealTarget{key: key, bundle: androidApp, device: device})
	require.NoError(t, err)
	var a, g map[string]string
	require.NoError(t, json.Unmarshal(apple, &a))
	require.NoError(t, json.Unmarshal(android, &g))
	assert.Greater(t, len(a["s"]), len(g["s"]))
}

// TestFCMDeadToken: FCM's UNREGISTERED (the app is gone) drops the Android device that still holds the token, as
// Apple's refusal of a VoIP token drops an iPhone; SENDER_ID_MISMATCH (another Firebase project's token, most likely the
// relay's setting) clears the token only, so the phone keeps its keys. INVALID_ARGUMENT fails the push and keeps the
// device; QUOTA_EXCEEDED and UNAVAILABLE are tried again.
func TestFCMDeadToken(t *testing.T) {
	for _, tc := range []struct {
		ans     pushrelay.Answer
		status  string
		gone    bool
		cleared bool
	}{
		{pushrelay.Answer{Status: 404, Reason: fcmUnregistered}, TargetDropped, true, true},
		{pushrelay.Answer{Status: 403, Reason: fcmMismatch}, TargetDropped, false, true},
		{pushrelay.Answer{Status: 400, Reason: "INVALID_ARGUMENT"}, TargetFailed, false, false},
		{pushrelay.Answer{Status: 429, Reason: "QUOTA_EXCEEDED"}, TargetPending, false, false},
		{pushrelay.Answer{Status: 503, Reason: "UNAVAILABLE"}, TargetPending, false, false},
		{pushrelay.Answer{Status: 404, Reason: "NOT_FOUND"}, TargetFailed, false, false},
	} {
		e := newAndroidEnv(t)
		k := newPhone(t, "dAlice-Android-00001")
		d := e.fcmPhone(k.id, &k)
		e.relay.answer(d.FCMToken, relayAnswer{ans: tc.ans})
		it := e.deliver(e.take(e.item("a1", contract.NotifyAlert, alice))[0])
		require.Len(t, it.Targets, 1)
		assert.Equal(t, tc.status, it.Targets[0].Status, tc.ans.Reason)
		got, err := e.st.GetDevice(ctx, d.ID)
		assert.Equal(t, tc.gone, err != nil, tc.ans.Reason)
		if err == nil {
			assert.Equal(t, tc.cleared, got.FCMToken == "", tc.ans.Reason)
			assert.NotNil(t, got.Keys, "the keys stay")
		}
	}

	// A device FCM says is gone, with keys and an open confirmation it alone could take: the confirmation ends at its
	// next look, a minute on, key_gone, not at its end.
	e := newAndroidEnv(t)
	k := newPhone(t, "dAlice-Android-00001")
	d := e.fcmPhone(k.id, &k)
	oi := e.confirmItem("c1", alice, contract.RequiresDevice)
	oi.Bundle = &contract.ConfirmBundle{Form: "add", Value: bundleFor(t, k, "https://a.example.com"), Show: 10}
	id := e.takeVault(oi)[0]
	e.relay.answer(d.FCMToken, relayAnswer{ans: pushrelay.Answer{Status: 404, Reason: fcmUnregistered}})
	e.deliver(id)
	e.clk.add(confirmRecheck)
	it := e.deliver(id)
	require.NotNil(t, it.Result)
	assert.Equal(t, contract.ResultNoDevices, it.Result.State)
	assert.Equal(t, contract.ReasonKeyGone, it.Result.Reason)

	// A token the device replaced while the push was on its way keeps the device.
	e = newAndroidEnv(t)
	d = e.fcmPhone("dAlice-Android-00001", nil)
	require.ErrorIs(t, e.st.DeleteDeviceWithFCMToken(ctx, d.ID, "fMxOldTokenOfThisDevice:0123456789"), core.ErrNotFound)
	require.ErrorIs(t, e.st.DeleteDeviceWithFCMToken(ctx, d.ID, ""), core.ErrNotFound)
	_, err := e.st.GetDevice(ctx, d.ID)
	assert.NoError(t, err)
}

// TestFCMThroughTheRelay: the hub's FCM push passes the real relay's checks and reaches (a fake) FCM with the data
// the hub sealed, which opens for the app and the device: the hub's shape and the relay's rules agree.
func TestFCMThroughTheRelay(t *testing.T) {
	e := newAndroidEnv(t)
	f := fcmtest.New(t)
	srv, err := pushrelay.NewServer(pushrelay.Config{FCM: f.Client(), FCMApps: []string{androidApp}})
	require.NoError(t, err)
	relay := httptest.NewServer(srv.Handler())
	t.Cleanup(relay.Close)
	e.svc.Relay = pushrelay.NewClient(relay.URL, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{5}, 32)), nil)
	d := e.fcmPhone("dAlice-Android-00001", nil)
	long := e.item("c1", contract.NotifyCall, alice)
	long.Body, long.Speech = strings.Repeat("🙂", 500), strings.Repeat("🙂", 500)
	it := e.deliver(e.take(long)[0])
	assert.Equal(t, StateRinging, it.State)
	msgs := f.Messages()
	require.Len(t, msgs, 1)
	assert.Equal(t, d.FCMToken, msgs[0].Token)
	assert.Equal(t, "high", msgs[0].Android.Priority)
	padded, err := Open(e.devKeys[d.ID], AAD(androidApp, d.ID), msgs[0].Data["s"])
	require.NoError(t, err)
	var p Plain
	require.NoError(t, json.Unmarshal(Unpad(padded), &p))
	assert.Equal(t, contract.NotifyCall, p.Kind)
	assert.True(t, strings.HasSuffix(p.Body, "…"), "shortened to FCM's size")
}

// TestFCMOwnRelay: with FH_PUSH_RELAY_ANDROID, an Android phone's pushes go to that relay and an iPhone's to
// FH_PUSH_RELAY's; Google refusing the Android relay's account pauses Android pushes only.
func TestFCMOwnRelay(t *testing.T) {
	e := newAndroidEnv(t)
	cfg, err := e.svc.Config.WithAndroidRelay("https://fcm-relay.example.org")
	require.NoError(t, err)
	e.svc.Config = cfg
	android := &fakeRelay{answers: map[string][]relayAnswer{}}
	e.svc.AndroidRelay = android
	d := e.fcmPhone("dAlice-Android-00001", nil)
	ios := e.device("dAlice-iPhone-000001", alice, false)
	e.deliver(e.take(e.item("a1", contract.NotifyAlert, alice))[0])
	require.Len(t, android.pushes(), 1)
	assert.Equal(t, d.FCMToken, android.pushes()[0].Token)
	require.Len(t, e.relay.pushes(), 1)
	assert.Equal(t, ios.AlertToken, e.relay.pushes()[0].Token)

	android.answer(d.FCMToken, relayAnswer{err: relayRefusal(pushrelay.RefusedKey, 0)})
	e.deliver(e.take(e.item("a2", contract.NotifyAlert, alice))[0])
	now := e.clk.now()
	_, paused := e.svc.paused(pauseFCM, now)
	assert.True(t, paused, "Android pushes pause")
	_, paused = e.svc.paused(pushrelay.EnvProduction, now)
	assert.False(t, paused, "Apple's do not")
}

// TestWithAndroidRelay: FH_PUSH_RELAY_ANDROID has FH_PUSH_RELAY's rules, needs pushes on, and empty is FH_PUSH_RELAY.
func TestWithAndroidRelay(t *testing.T) {
	c, err := ParseConfig(DefaultRelay, DefaultBundles+",android:"+androidApp)
	require.NoError(t, err)
	same, err := c.WithAndroidRelay(" ")
	require.NoError(t, err)
	assert.Equal(t, DefaultRelay, same.RelayFor(PlatformAndroid))
	own, err := c.WithAndroidRelay("https://fcm-relay.example.org/")
	require.NoError(t, err)
	assert.Equal(t, "https://fcm-relay.example.org", own.RelayFor(PlatformAndroid))
	assert.Equal(t, DefaultRelay, own.RelayFor(PlatformIOS))
	for _, bad := range []string{"http://fcm.example.org", "https://fcm.example.org/v1", "fcm.example.org",
		"https://u:p@fcm.example.org", "off"} {
		_, err := c.WithAndroidRelay(bad)
		assert.ErrorContains(t, err, "FH_PUSH_RELAY_ANDROID", bad)
	}
	off, err := ParseConfig(RelayOff, "")
	require.NoError(t, err)
	_, err = off.WithAndroidRelay("https://fcm-relay.example.org")
	assert.Error(t, err, "pushes are off")
}
