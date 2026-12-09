package notify

// Regression tests of the SR1 security review: each fails before its fix and passes after.

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"golang.org/x/time/rate"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/internal/pushrelay/apns"
	"github.com/devXpro/family-hub/internal/pushrelay/apns/apnstest"
	"github.com/devXpro/family-hub/pkg/contract"
)

// TestSR1HTMLEscapingKeepsTheSizeBudget (SR1-10): an alert within every limit of the contract fits Apple's 4 KiB,
// although its texts are full of '<', '>' and '&', which json.Marshal would write in six bytes each.
func TestSR1HTMLEscapingKeepsTheSizeBudget(t *testing.T) {
	url := "https://shop.example/?" + strings.Repeat("&", contract.ItemMaxURLBytes-len("https://shop.example/?"))
	require.True(t, httpsURL(url), "the hub takes the URL")
	p := Plain{V: 1, Hub: "https://hub.example.com", Kind: contract.NotifyAlert, ID: "ntf_aaaaaaaaaaaaaaaa",
		Module: "shop", ModuleName: "Shop", Title: strings.Repeat("<", 100), Subtitle: strings.Repeat(">", 100),
		Body: "short", URL: url}
	key := make([]byte, 32)
	b, err := buildPayload(p, pushrelay.PushAlert, sealTarget{key: key, bundle: iosApp, device: "dAlice-iPhone-000001"})
	require.NoError(t, err)
	assert.LessOrEqual(t, len(b), 4096)
	got, _ := openPayload(t, key, iosApp, "dAlice-iPhone-000001", b)
	assert.Equal(t, p, got, "nothing had to be shortened")
}

// TestPayloadWorstCaseFits (SR1-10): every field at the longest the contract and the hub allow, in the characters that
// cost the most bytes once in JSON, still fits both pushes: only body and speech are shortened.
func TestPayloadWorstCaseFits(t *testing.T) {
	const (
		four = "🙂"      // four bytes of UTF-8, never escaped
		sep  = "\u2028" // escaped as \u2028 (six bytes); only in the module's name, which the hub does not clean
	)
	hub := "https://" + strings.Repeat("h", 100) + ".example.com"
	device := strings.Repeat("d", 64)
	key := make([]byte, 32)
	url := "https://example.com/?" + strings.Repeat("&<>'", (contract.ItemMaxURLBytes-21)/4)
	require.True(t, httpsURL(url))
	for _, worst := range []struct {
		name, pushType string
		p              Plain
	}{
		{"alert", pushrelay.PushAlert, Plain{V: 1, Hub: hub, Kind: contract.NotifyAlert, ID: "ntf_aaaaaaaaaaaaaaaa",
			Module: strings.Repeat("m", 31), ModuleName: strings.Repeat(sep, 40), Title: strings.Repeat(four, 100),
			Subtitle: strings.Repeat(four, 100), Body: strings.Repeat(four, 500), URL: url, Urgent: true,
			T0: 1765357200000}},
		{"call", pushrelay.PushVoIP, Plain{V: 1, Hub: hub, Kind: contract.NotifyCall, ID: "ntf_aaaaaaaaaaaaaaaa",
			Module: strings.Repeat("m", 31), ModuleName: strings.Repeat(sep, 40), Title: strings.Repeat(four, 100),
			Subtitle: strings.Repeat(four, 100), Body: strings.Repeat("\"\n", 250),
			Speech: strings.Repeat(four, 500), T0: 1765357200000, Exp: 1765357260000,
			Cap: strings.Repeat("c", 43), API: hub + PublicPrefix}},
	} {
		b, err := buildPayload(worst.p, worst.pushType, sealTarget{key: key, bundle: iosApp, device: device})
		require.NoError(t, err, worst.name)
		assert.LessOrEqual(t, len(b), pushrelay.MaxPayload[worst.pushType], worst.name)
		got, _ := openPayload(t, key, iosApp, device, b)
		assert.Equal(t, worst.p.Title, got.Title, worst.name)
		assert.Equal(t, worst.p.Subtitle, got.Subtitle, worst.name)
		assert.Equal(t, worst.p.URL, got.URL, worst.name)
		assert.Equal(t, worst.p.ModuleName, got.ModuleName, worst.name)
	}
}

// TestSR1IntakeCleansTexts (SR1-11): control and format characters (bidi overrides, invisible marks) are stripped
// from an item's texts when the hub takes it; the joiners of emoji stay, and "\n" stays in body and speech only. A URL
// that holds such a character is refused.
func TestSR1IntakeCleansTexts(t *testing.T) {
	e := newEnv(t)
	it := e.item("a1", contract.NotifyAlert, alice)
	it.Title = "Sch\u202eool\u200b \u2066notes\u2069\x07\n👨\u200d👩\u200d👧"
	it.Subtitle = "a\tb\u00ad\ufeff"
	it.Body = "line 1\r\nline 2\u2028line 3\U000E0041"
	ids := e.take(it)
	got := e.st.item(t, ids[0])
	assert.Equal(t, "School notes 👨\u200d👩\u200d👧", got.Title)
	assert.Equal(t, "a b", got.Subtitle)
	assert.Equal(t, "line 1\nline 2\nline 3", got.Body)
	assert.Nil(t, got.Result, "taken, not refused")

	call := e.item("c1", contract.NotifyCall, alice)
	call.Speech = "say\u200fit\nnow"
	got = e.st.item(t, e.take(call)[0])
	assert.Equal(t, "sayit\nnow", got.Speech)

	for i, bad := range []string{"https://example.com/\u202eexe.txt", "https://example.com/a\"b",
		"https://example.com/a\\b", "https://example.com/\u2028"} {
		u := e.item("u"+string(rune('0'+i)), contract.NotifyAlert, alice)
		u.URL = bad
		got := e.st.item(t, e.take(u)[0])
		require.NotNil(t, got.Result, bad)
		assert.Equal(t, contract.RefusedInvalid, got.Result.Reason, bad)
	}

	empty := e.item("e1", contract.NotifyAlert, alice)
	empty.Title = "\u202e\u200b"
	got = e.st.item(t, e.take(empty)[0])
	require.NotNil(t, got.Result)
	assert.Equal(t, contract.RefusedInvalid, got.Result.Reason, "nothing left of the title")
}

// TestSR1SandboxDeviceCannotPauseTheHub (SR1-02), with the real relay server and client and a fake Apple per
// environment whose sandbox refuses the relay's production-only key: a person cannot register a sandbox device on a
// relay that serves production only, and a sandbox device that is there anyway (registered before) pauses at most
// its own environment. The other family's call reaches Apple.
func TestSR1SandboxDeviceCannotPauseTheHub(t *testing.T) {
	e := newEnv(t)
	prod, sandbox := apnstest.New(t), apnstest.New(t)
	sandbox.Answer(http.StatusForbidden, "BadEnvironmentKeyIdInToken")
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ac := apns.New(key, "ABCDE12345", "TEAM123456")
	ac.HTTP = &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // test fakes only
	ac.Hosts = map[string]string{pushrelay.EnvProduction: prod.URL(), pushrelay.EnvSandbox: sandbox.URL()}
	relay, err := pushrelay.NewServer(pushrelay.Config{APNs: ac,
		Topics: []string{iosApp, iosApp + ".voip", watchApp, watchApp + ".voip"}})
	require.NoError(t, err)
	rs := httptest.NewServer(relay.Handler())
	defer rs.Close()

	_, hubKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	svc := New(Deps{Config: e.svc.Config, Site: gk.Site{PublicURL: hubURL, ClientIP: gk.ClientIPRemote}, Store: e.st,
		Hub: e.hub, Registry: e.reg, Modules: e.mods, Relay: pushrelay.NewClient(rs.URL, hubKey, nil),
		Key: RelayKey{Private: hubKey}, Sessions: fakeSessions{}, Credential: func(core.Viewer) []byte { return nil },
		Log: zap.NewNop()}, Options{Now: e.clk.now})
	svc.refreshRelayInfo(ctx)
	gin.SetMode(gin.TestMode)
	e.engine = gin.New()
	svc.RegisterRoutes(e.engine)

	// Dana (account B) registers her phone as a development build would: refused.
	danaApp := who{dana, accB, true}
	a := e.do(danaApp, http.MethodPut, "/api/me/devices/dDana-iPhone-0000001", map[string]any{"platform": "ios",
		"bundle": iosApp, "env": "sandbox", "voip_token": tokenHex("dDana-iPhone-0000001", "v"),
		"seal_key": b64(make([]byte, 32)), "name": "iPhone"})
	require.Equal(t, http.StatusConflict, a.code, "%v", a.body)
	assert.Equal(t, "env_unsupported", a.body["error"])
	assert.Contains(t, a.body["message"], "sandbox")

	// A sandbox device registered before: its test call does not stop the hub's production pushes.
	d := e.device("dDana-iPhone-0000001", dana, false)
	d.Env = pushrelay.EnvSandbox
	require.NoError(t, e.st.PutDevice(ctx, d))
	a = e.do(danaApp, http.MethodPost, "/api/me/devices/dDana-iPhone-0000001/test", map[string]any{"kind": "call"})
	require.Equal(t, http.StatusAccepted, a.code, "%v", a.body)
	require.NoError(t, svc.Deliver(ctx, a.body["id"].(string)))
	_, paused := svc.paused(pushrelay.EnvProduction, e.clk.now())
	assert.False(t, paused, "production goes on")

	// Alice (account A), production: her call rings.
	e.device("dAlice-iPhone-000001", alice, false)
	ids, err := svc.Take(ctx, "notes", []contract.OutboxItem{e.item("call-1", contract.NotifyCall, alice)})
	require.NoError(t, err)
	require.Len(t, ids, 1)
	it := e.st.byItemID(t, "notes", "call-1")
	require.NoError(t, svc.Deliver(ctx, it.ID))
	assert.Len(t, prod.Requests(), 1, "the call reached Apple's production host")
	assert.Equal(t, StateRinging, e.st.item(t, it.ID).State)
}

// TestRelayEnvironments (SR1-02): the hub takes the environments from the relay's /v1/info (production alone until
// the relay says, and the last good answer when it does not answer); a refusal of a device's environment or topic
// fails that device only; the relay's refused pauses only the environment it was about.
func TestRelayEnvironments(t *testing.T) {
	e := newEnv(t)
	sandboxWatch := func(id string) answer {
		return e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"platform": "watchos",
			"bundle": watchApp, "env": "sandbox", "voip_token": tokenHex(id, "v"), "seal_key": b64(make([]byte, 32)),
			"name": "Apple Watch"})
	}
	assert.Equal(t, []string{pushrelay.EnvProduction}, e.svc.servedEnvs(), "until the relay says")
	assert.Equal(t, http.StatusConflict, sandboxWatch("dAlice-Watch-0000001").code)

	e.relay.info = pushrelay.Info{Version: "1", Envs: []string{pushrelay.EnvProduction, pushrelay.EnvSandbox}}
	e.svc.refreshRelayInfo(ctx)
	e.relay.mu.Lock()
	e.relay.infoErr = errBoom
	e.relay.mu.Unlock()
	e.svc.refreshRelayInfo(ctx)
	assert.Equal(t, http.StatusCreated, sandboxWatch("dAlice-Watch-0000001").code, "the last good answer")
	// An update that leaves env alone is not refused when the relay stops serving it; one that names it is.
	e.relay.mu.Lock()
	e.relay.info, e.relay.infoErr = pushrelay.Info{Envs: []string{pushrelay.EnvProduction}}, nil
	e.relay.mu.Unlock()
	e.svc.refreshRelayInfo(ctx)
	a := e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-Watch-0000001", map[string]any{"ring": false})
	assert.Equal(t, http.StatusOK, a.code, "%v", a.body)
	a = e.do(aliceApp, http.MethodPut, "/api/me/devices/dAlice-Watch-0000001", map[string]any{"env": "sandbox"})
	assert.Equal(t, http.StatusConflict, a.code)

	// env and topic refusals fail their device only, never pause.
	phone := e.device("dAlice-iPhone-000001", alice, false)
	bellaPhone := e.device("dBella-iPhone-000002", bella, false)
	e.relay.answer(phone.AlertToken, relayAnswer{err: relayRefusal(pushrelay.RefusedEnv, 0)})
	e.relay.answer(bellaPhone.AlertToken, relayAnswer{err: relayRefusal(pushrelay.RefusedTopic, 0)})
	ids := e.take(e.item("a1", contract.NotifyAlert, alice), e.item("a2", contract.NotifyAlert, bella))
	assert.Equal(t, contract.ResultFailed, result(t, e.deliver(ids[0])))
	assert.Equal(t, contract.ResultFailed, result(t, e.deliver(ids[1])))
	for _, env := range []string{pushrelay.EnvProduction, pushrelay.EnvSandbox} {
		_, paused := e.svc.paused(env, e.clk.now())
		assert.False(t, paused, env)
	}

	// refused on a sandbox device pauses sandbox only: production devices go on.
	carlosPhone := e.device("dCarlos-iPhone-00003", carlos, false)
	carlosPhone.Env = pushrelay.EnvSandbox
	require.NoError(t, e.st.PutDevice(ctx, carlosPhone))
	e.relay.answer(carlosPhone.AlertToken, relayAnswer{err: relayRefusal(pushrelay.RefusedKey, 0)})
	e.relay.answer(phone.AlertToken)
	ids = e.take(e.item("a3", contract.NotifyAlert, carlos), e.item("a4", contract.NotifyAlert, alice))
	assert.Equal(t, StatePending, e.deliver(ids[0]).State)
	_, paused := e.svc.paused(pushrelay.EnvSandbox, e.clk.now())
	assert.True(t, paused)
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[1])), "production is not paused")
}

// TestSR1TokenReuseKeepsAnotherPersonsDevice (SR1-08): a token registered by a device of another person (here of
// another account) no longer deletes the device that held it: only that token is cleared on it, and the hub logs the
// ids. The holder's other token and its secret stay.
func TestSR1TokenReuseKeepsAnotherPersonsDevice(t *testing.T) {
	e := newEnv(t)
	require.Equal(t, http.StatusCreated, e.register(aliceApp, "dAlice-iPhone-000001", false).code)
	aliceVoIP := tokenHex("dAlice-iPhone-000001", "v")
	danaApp := who{dana, accB, true}
	a := e.do(danaApp, http.MethodPut, "/api/me/devices/dDana-iPhone-0000001", map[string]any{"platform": "ios",
		"bundle": iosApp, "env": "production", "voip_token": aliceVoIP, "seal_key": b64(make([]byte, 32)),
		"name": "iPhone"})
	require.Equal(t, http.StatusCreated, a.code, "%v", a.body)
	d, err := e.st.GetDevice(ctx, "dAlice-iPhone-000001")
	require.NoError(t, err, "Alice's device (account A) is still there")
	assert.Empty(t, d.VoIPToken, "only the colliding token is cleared")
	assert.Equal(t, tokenHex("dAlice-iPhone-000001", "a"), d.AlertToken)
	assert.Len(t, d.SecretHash, 32)
	logs := e.logs.FilterMessageSnippet("another person's device registered a token").All()
	require.Len(t, logs, 1)
	assert.Equal(t, "dAlice-iPhone-000001", logs[0].ContextMap()["device"])
	assert.Equal(t, "dDana-iPhone-0000001", logs[0].ContextMap()["by"])
	assert.NotContains(t, logs[0].Message+toString(logs[0].ContextMap()), aliceVoIP, "ids only")

	// Through the device's own update too: Bella (same account, another person) takes Alice's alert token.
	bellaReg := e.register(bellaApp, "dBella-iPhone-000002", false)
	require.Equal(t, http.StatusCreated, bellaReg.code)
	code := e.do(nobody, http.MethodPost, PublicPrefix+"/devices/dBella-iPhone-000002/tokens",
		map[string]any{"alert_token": tokenHex("dAlice-iPhone-000001", "a")},
		"Authorization", "Device "+bellaReg.body["secret"].(string)).code
	require.Equal(t, http.StatusNoContent, code)
	d, err = e.st.GetDevice(ctx, "dAlice-iPhone-000001")
	require.NoError(t, err)
	assert.Empty(t, d.AlertToken)
}

// TestSR1DeviceLimitUnderParallelPuts (SR1-20): registrations in parallel never give a person more than 8 devices;
// the ones past the limit get 409 too_many_devices.
func TestSR1DeviceLimitUnderParallelPuts(t *testing.T) {
	e := newEnv(t)
	codes := make([]int, 20)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			id := fmt.Sprintf("dAlice-device-%06d", i)
			codes[i] = e.do(aliceApp, http.MethodPut, "/api/me/devices/"+id, map[string]any{"platform": "ios",
				"bundle": iosApp, "env": "production", "voip_token": tokenHex(id, "v"), "seal_key": b64(make([]byte, 32)),
				"name": "iPhone"}).code
		})
	}
	wg.Wait()
	created := 0
	for _, c := range codes {
		if c == http.StatusCreated {
			created++
		} else {
			assert.Equal(t, http.StatusConflict, c)
		}
	}
	assert.Equal(t, maxDevices, created)
	list, err := e.st.ListDevices(ctx, alice)
	require.NoError(t, err)
	assert.Len(t, list, maxDevices)
}

// TestSR1DuplicatesCanBeTold (SR1-09): delivery is at least once, so every push says which notification it is. A
// push sent again (Apple asked for a retry) carries the same apns-id, collapse id and t0; another device's push of the
// same notification has its own apns-id; a call has no collapse id.
func TestSR1DuplicatesCanBeTold(t *testing.T) {
	e := newEnv(t)
	phone := e.device("dAlice-iPhone-000001", alice, false)
	e.relay.answer(phone.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 503}},
		relayAnswer{ans: pushrelay.Answer{Status: 200}})
	ids := e.take(e.item("a1", contract.NotifyAlert, alice))
	e.deliver(ids[0])
	e.clk.add(time.Minute)
	assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[0])))
	pushes := e.relay.pushes()
	require.Len(t, pushes, 2)
	first, again := pushes[0], pushes[1]
	assert.Equal(t, first.ID, again.ID)
	assert.Regexp(t, `^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, first.ID)
	assert.Equal(t, ids[0], first.CollapseID)
	assert.Equal(t, ids[0], again.CollapseID)
	p1, _ := e.open(first)
	p2, _ := e.open(again)
	assert.NotZero(t, p1.T0)
	assert.Equal(t, p1.T0, p2.T0, "t0 is the item's, not the round's")
	assert.Equal(t, p1.ID, p2.ID)

	other := e.device("dAlice-iPhone-000002", alice, false)
	call := e.take(e.item("c1", contract.NotifyCall, alice))
	e.deliver(call[0])
	calls := e.relay.pushes()[2:]
	require.Len(t, calls, 2)
	byToken := map[string]string{phone.VoIPToken: phone.ID, other.VoIPToken: other.ID}
	for _, p := range calls {
		assert.Empty(t, p.CollapseID)
		assert.Equal(t, apnsID(call[0], byToken[p.Token]), p.ID)
	}
	assert.NotEqual(t, calls[0].ID, calls[1].ID, "per device")
}

// floodModules is a module that answers every outbox poll at once with 100 items it never sent before, and counts
// the items the hub acknowledges.
type floodModules struct {
	n, polls, acked atomic.Int64
}

func (f *floodModules) Outbox(_ context.Context, _ core.ModuleID, _ int) (contract.Outbox, error) {
	f.polls.Add(1)
	items := make([]contract.OutboxItem, 100)
	for i := range items {
		id := f.n.Add(1)
		items[i] = contract.OutboxItem{ID: fmt.Sprintf("flood-%d", id), Account: string(accA), Person: string(alice),
			Kind: contract.NotifyAlert, Title: "x", CreatedAt: "2026-12-10T09:00:00Z"}
	}
	return contract.Outbox{Items: items}, nil
}

func (f *floodModules) OutboxAck(_ context.Context, _ core.ModuleID, ids []string) error {
	f.acked.Add(int64(len(ids)))
	return nil
}

func (f *floodModules) NotifyResult(context.Context, core.ModuleID, core.AccountID, core.PersonID,
	contract.NotifyResult) error {
	return nil
}

// TestSR1OutboxIntakeIsBounded (SR1-01): a module that answers every poll at once with 100 new items gets at most the
// intake bucket's worth stored (the clock stands still, so the bucket does not refill), and only those acknowledged:
// the rest stays in its outbox.
func TestSR1OutboxIntakeIsBounded(t *testing.T) {
	e := newEnv(t)
	flood := &floodModules{}
	svc := New(Deps{Config: e.svc.Config, Site: e.svc.Site, Store: e.st, Hub: e.hub, Registry: e.reg, Modules: flood,
		Relay: e.relay, Key: e.svc.Key, Sessions: fakeSessions{}, Log: zap.NewNop()}, Options{Now: e.clk.now})
	lctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	svc.pollOutbox(lctx, "notes", rate.NewLimiter(intakeRate, intakeBurst))
	e.st.mu.Lock()
	stored := len(e.st.items)
	e.st.mu.Unlock()
	assert.Equal(t, intakeBurst, stored, "the bucket's worth, no more")
	assert.EqualValues(t, stored, flood.acked.Load(), "only what was stored is acknowledged")
	assert.LessOrEqual(t, flood.polls.Load(), int64(2), "an empty bucket waits before it asks again")
}

// TestSR1IntakeWaitsForOpenItems (SR1-01): a module with more than 500 items open in the hub is not asked for more
// until they go below.
func TestSR1IntakeWaitsForOpenItems(t *testing.T) {
	e := newEnv(t)
	for i := range maxOpen + 1 {
		require.NoError(t, e.st.InsertItem(ctx, Item{ID: fmt.Sprintf("ntf_open%012d", i), Module: "notes",
			ItemID: fmt.Sprintf("open-%d", i), State: StatePending, NextAt: e.clk.now().Add(time.Hour)}))
	}
	lctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	e.svc.pollOutbox(lctx, "notes", rate.NewLimiter(intakeRate, intakeBurst))
	e.mods.mu.Lock()
	defer e.mods.mu.Unlock()
	assert.Zero(t, e.mods.polls)
	assert.Len(t, e.logs.FilterMessageSnippet("too many open items").All(), 1)
}

// TestSR1FailedAckWaits (SR1-01): after an acknowledgement the module did not take, the hub waits pollStoreRetry
// before it asks again, instead of spinning on poll, duplicate inserts and a failing acknowledgement.
func TestSR1FailedAckWaits(t *testing.T) {
	e := newEnv(t)
	e.mods.mu.Lock()
	e.mods.ackErr = errBoom
	e.mods.outbox["notes"] = []contract.OutboxItem{e.item("a1", contract.NotifyAlert, alice)}
	e.mods.mu.Unlock()
	lctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	e.svc.pollOutbox(lctx, "notes", rate.NewLimiter(intakeRate, intakeBurst))
	e.mods.mu.Lock()
	defer e.mods.mu.Unlock()
	assert.Equal(t, 1, e.mods.polls)
}

// TestSR1SlowModuleDelaysOnlyItself (SR1-06): a module that never answers its results does not hold back another
// module's results, and a module with many due items does not hold back another's delivery.
func TestSR1SlowModuleDelaysOnlyItself(t *testing.T) {
	e := newEnv(t)
	e.svc.opts = Options{Now: e.clk.now, DispatchEvery: time.Hour, ResultsEvery: 10 * time.Millisecond,
		SyncEvery: 10 * time.Millisecond, SweepEvery: time.Hour}.withDefaults()
	e.reg.put(core.Module{ID: "slow", Name: "Slow", State: core.ModuleRunning},
		contract.Manifest{ID: "slow", Notify: []string{contract.NotifyAlert}})
	e.mods.slow = "slow"
	now := e.clk.now()
	for i := range 3 {
		it := Item{ID: fmt.Sprintf("ntf_slow%012d", i), Module: "slow", ItemID: fmt.Sprintf("s%d", i),
			Account: accA, Person: alice, Kind: contract.NotifyAlert, State: StatePending}
		e.svc.finish(&it, Result{State: contract.ResultDelivered}, now)
		require.NoError(t, e.st.InsertItem(ctx, it))
	}
	require.NoError(t, e.svc.OnStart(ctx))
	defer func() {
		stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		require.NoError(t, e.svc.OnStop(stopCtx))
	}()
	time.Sleep(100 * time.Millisecond) // slow's results are being sent, and hang
	// A result of notes becomes due afterwards: it does not wait for slow's.
	it := Item{ID: "ntf_notes00000000001", Module: "notes", ItemID: "n1", Account: accA, Person: alice,
		Kind: contract.NotifyAlert, State: StatePending}
	e.svc.finish(&it, Result{State: contract.ResultDelivered}, now)
	require.NoError(t, e.st.InsertItem(ctx, it))
	require.Eventually(t, func() bool { return len(e.mods.gotResults()) == 1 }, 2*time.Second, 10*time.Millisecond,
		"notes gets its result while slow hangs")

	// Delivery: 100 due items of a flooding module, then one of notes: notes' comes among the first two.
	for i := range dispatchBatch {
		require.NoError(t, e.st.InsertItem(ctx, Item{ID: fmt.Sprintf("ntf_flood%011d", i), Module: "slow",
			ItemID: fmt.Sprintf("f%d", i), State: StatePending, NextAt: now.Add(-time.Hour)}))
	}
	require.NoError(t, e.st.InsertItem(ctx, Item{ID: "ntf_notes00000000002", Module: "notes", ItemID: "n2",
		State: StatePending, NextAt: now}))
	due, err := e.svc.dueItems(ctx, now)
	require.NoError(t, err)
	require.Len(t, due, dispatchBatch)
	assert.Contains(t, []string{due[0].ID, due[1].ID}, "ntf_notes00000000002")
}

// TestSR1PublicAddressTableCannotLockOut (SR1-12): with the address table full, a new address takes the place of the
// one seen longest ago instead of being refused; and a ringing device with its valid capability gets through even
// when its address has spent its buckets.
func TestSR1PublicAddressTableCannotLockOut(t *testing.T) {
	l := newPublicLimits()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	for i := range maxPublicAddresses {
		ok, _ := l.allow(fmt.Sprintf("2001:db8:%x:%x::1", i/0x10000, i%0x10000), false, now.Add(time.Duration(i)))
		require.True(t, ok)
	}
	ok, _ := l.allow("192.0.2.77", false, now.Add(time.Second))
	assert.True(t, ok, "a new address is not refused")
	l.mu.Lock()
	assert.Len(t, l.address, maxPublicAddresses)
	_, oldest := l.address[addressKey("2001:db8:0:0::1")]
	l.mu.Unlock()
	assert.False(t, oldest, "the one seen longest ago made room")

	e := newEnv(t)
	e.device("dAlice-iPhone-000001", alice, false)
	ids := e.take(e.item("c1", contract.NotifyCall, alice))
	e.deliver(ids[0])
	capability := e.capOf("dAlice-iPhone-000001")
	bad := PublicPrefix + "/calls/" + ids[0] + "?cap=wrong"
	drain := func(method, path string, body any) {
		for range 100 {
			if e.do(nobody, method, path, body).code == http.StatusTooManyRequests {
				return
			}
		}
		t.Fatal("never limited")
	}
	drain(http.MethodGet, bad, nil)
	drain(http.MethodPost, PublicPrefix+"/calls/"+ids[0]+"/decline", map[string]any{"cap": "wrong"})
	a := e.do(nobody, http.MethodGet, PublicPrefix+"/calls/"+ids[0]+"?cap="+capability, nil)
	assert.Equal(t, http.StatusOK, a.code, "a valid capability is not charged")
	assert.Equal(t, http.StatusNoContent, e.do(nobody, http.MethodPost, PublicPrefix+"/calls/"+ids[0]+"/answer",
		map[string]any{"cap": capability, "device": "dAlice-iPhone-000001"}).code)
	assert.Equal(t, http.StatusTooManyRequests, e.do(nobody, http.MethodGet, bad, nil).code, "a wrong one still is")
}

// TestSR1SweepDropsDevicesOfDeletedPasskeys (SR1-18): once a device's passkey is deleted (a lost phone), the minute's
// sweep drops the device without waiting for a push to its person; its secret stops working with it. A device whose
// passkey exists, or that knows none, stays.
func TestSR1SweepDropsDevicesOfDeletedPasskeys(t *testing.T) {
	e := newEnv(t)
	e.cred = []byte("cred-alice")
	reg := e.register(aliceApp, "dAlice-iPhone-000001", false)
	require.Equal(t, http.StatusCreated, reg.code)
	e.cred = []byte("cred-bella")
	require.Equal(t, http.StatusCreated, e.register(bellaApp, "dBella-iPhone-000002", false).code)
	e.cred = nil
	require.Equal(t, http.StatusCreated, e.register(bellaApp, "dBella-iPhone-000003", false).code)
	e.hub.passkeys["cred-bella"] = core.Passkey{PersonID: bella, CredentialID: []byte("cred-bella")}

	e.svc.sweep(ctx) // Alice's passkey is gone
	_, err := e.st.GetDevice(ctx, "dAlice-iPhone-000001")
	assert.ErrorIs(t, err, core.ErrNotFound)
	code := e.do(nobody, http.MethodPost, PublicPrefix+"/devices/dAlice-iPhone-000001/tokens",
		map[string]any{"voip_token": tokenHex("dSomeone-else-00001", "v")}, "Authorization", "Device "+reg.body["secret"].(string)).code
	assert.Equal(t, http.StatusNotFound, code, "its secret is dead too")
	for _, id := range []string{"dBella-iPhone-000002", "dBella-iPhone-000003"} {
		_, err := e.st.GetDevice(ctx, id)
		assert.NoError(t, err, id)
	}
	assert.Empty(t, e.relay.pushes(), "nothing had to be sent")
}

// TestSR1ChecksAtEveryRound (SR1-19): an alert retried after its first round is not sent once the person switched
// alerts off (off), the module was switched off for the account (refused not_enabled), or the person left (refused
// person).
func TestSR1ChecksAtEveryRound(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(e *env)
		state  string
		reason string
	}{
		{"switch", func(e *env) {
			off := false
			require.NoError(t, e.st.PutSwitch(ctx, Switch{Account: accA, Person: alice, Module: "notes", Alert: &off}))
		}, contract.ResultOff, ""},
		{"module", func(e *env) { e.reg.enable(accA, "notes", false) }, contract.ResultRefused,
			contract.RefusedNotEnabled},
		{"person", func(e *env) {
			e.hub.mu.Lock()
			defer e.hub.mu.Unlock()
			p := e.hub.people[alice]
			p.AccountID = accB
			e.hub.people[alice] = p
		}, contract.ResultRefused, contract.RefusedPerson},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			phone := e.device("dAlice-iPhone-000001", alice, false)
			e.relay.answer(phone.AlertToken, relayAnswer{ans: pushrelay.Answer{Status: 503}},
				relayAnswer{ans: pushrelay.Answer{Status: 200}})
			ids := e.take(e.item("a1", contract.NotifyAlert, alice))
			assert.Equal(t, StatePending, e.deliver(ids[0]).State, "Apple asked for a retry")
			c.change(e)
			e.clk.add(time.Minute)
			it := e.deliver(ids[0])
			require.NotNil(t, it.Result)
			assert.Equal(t, c.state, it.Result.State)
			assert.Equal(t, c.reason, it.Result.Reason)
			assert.Len(t, e.relay.pushes(), 1, "not sent again")
		})
	}
}

// TestSR1UrgentAlertsAreLimited (SR1-22): a module gets at most 10 urgent (time-sensitive) alerts per person an hour;
// past that its alerts go as ordinary ones, and the hour after they are urgent again.
func TestSR1UrgentAlertsAreLimited(t *testing.T) {
	e := newEnv(t)
	e.device("dAlice-iPhone-000001", alice, false)
	level := func(id string) string {
		e.t.Helper()
		ids := e.take(func() contract.OutboxItem {
			it := e.item(id, contract.NotifyAlert, alice)
			it.Urgent = true
			return it
		}())
		assert.Equal(t, contract.ResultDelivered, result(t, e.deliver(ids[0])))
		p := e.relay.pushes()
		_, outer := e.open(p[len(p)-1])
		return outer["aps"].(map[string]any)["interruption-level"].(string)
	}
	for i := range limitUrgent {
		require.Equal(t, "time-sensitive", level(fmt.Sprintf("u%d", i)))
	}
	assert.Equal(t, "active", level("u-over"))
	p := e.relay.pushes()
	plain, _ := e.open(p[len(p)-1])
	assert.False(t, plain.Urgent)
	e.clk.add(time.Hour)
	assert.Equal(t, "time-sensitive", level("u-later"))
}
