//go:build integration

package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/live"
	"github.com/devXpro/family-hub/internal/live/livetest"
	"github.com/devXpro/family-hub/internal/modreq"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/outbox"
	"github.com/devXpro/family-hub/pkg/contract/requests"
)

const screenModule = "screen"

func screenManifest(t *testing.T) contract.Manifest {
	t.Helper()
	m := ringManifest(t)
	m.ID, m.Name, m.Description = screenModule, "Screen", "A module that shows its screen"
	m.Notify = []string{contract.NotifyAlert}
	m.Requests = true
	require.Empty(t, contract.Validate(m))
	return m
}

// screenFixture is a module with live sessions: it asks the hub for sessions over the request channel, streams a
// frame every 50 ms to every connection the hub opens and echoes each input as a state message.
type screenFixture struct {
	t     *testing.T
	rq    *requests.Client
	box   *outbox.Memory
	frame []byte

	mu     sync.Mutex
	claims []contract.IdentityClaims
	inputs []string
}

func runScreenFixture(t *testing.T, jwks, issuer string) (*screenFixture, string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	img.Set(2, 2, color.RGBA{G: 180, A: 255})
	var jpg bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpg, img, nil))
	f := &screenFixture{t: t, rq: requests.New(), box: outbox.NewMemory(), frame: jpg.Bytes()}
	v, err := contract.NewVerifier(contract.VerifierConfig{JWKSFile: jwks, Issuer: issuer, ModuleID: screenModule})
	require.NoError(t, err)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	f.rq.Register(mux, v)
	(&outbox.Handler{Store: f.box, Poll: 100 * time.Millisecond}).Register(mux, v)
	mux.Handle("POST "+contract.PathNotifyResult, v.Middleware(contract.ScopeNotify)(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })))
	mux.Handle("GET "+contract.PathLive, v.Middleware(contract.ScopeLive)(http.HandlerFunc(f.serveLive)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

// serveLive is the module's WebSocket of a session: meta and state, then frames, and each input echoed back.
func (f *screenFixture) serveLive(w http.ResponseWriter, r *http.Request) {
	claims, _ := contract.ClaimsFromContext(r.Context())
	f.mu.Lock()
	f.claims = append(f.claims, claims)
	f.mu.Unlock()
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	write := func(typ websocket.MessageType, b []byte) error {
		wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
		defer wcancel()
		return c.Write(wctx, typ, b)
	}
	meta, _ := json.Marshal(contract.LiveMeta{T: contract.LiveMsgMeta, W: 8, H: 6, Title: "Shop",
		URL: "https://shop.example.net/checkout"})
	_ = write(websocket.MessageText, meta)
	state, _ := json.Marshal(contract.LiveState{T: contract.LiveMsgState, State: contract.LiveStateLive})
	_ = write(websocket.MessageText, state)
	go func() {
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if write(websocket.MessageBinary, append([]byte{contract.LiveFrame}, f.frame...)) != nil {
					return
				}
			}
		}
	}()
	for {
		_, msg, err := c.Read(ctx)
		if err != nil {
			return
		}
		var m contract.LiveMessage
		_ = json.Unmarshal(msg, &m)
		f.mu.Lock()
		f.inputs = append(f.inputs, string(msg))
		f.mu.Unlock()
		echo, _ := json.Marshal(contract.LiveState{T: contract.LiveMsgState, State: contract.LiveStateLive,
			Reason: "got " + m.T})
		if m.T == contract.LiveMsgDone {
			echo, _ = json.Marshal(contract.LiveState{T: contract.LiveMsgState, State: contract.LiveStateDone})
		}
		if write(websocket.MessageText, echo) != nil {
			return
		}
	}
}

// create asks the hub for a session over the request channel.
func (f *screenFixture) create(t *testing.T, acc, person string, ttl int) (contract.RequestResult, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	res, err := f.rq.Do(ctx, contract.OpLiveCreate, contract.LiveCreate{Account: acc, Person: person, TTL: ttl,
		Title: "Shop: captcha"})
	require.NoError(t, err, "the hub never answered the request")
	var created contract.LiveCreated
	if res.OK() {
		require.NoError(t, requests.Decode(res, &created))
	}
	return res, created.Session
}

func (f *screenFixture) do(t *testing.T, op string, args any) contract.RequestResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	res, err := f.rq.Do(ctx, op, args)
	require.NoError(t, err)
	return res
}

// TestEndToEndLive is a live session through the real hub (the Fx graph, its HTTP engine and middlewares, Mongo):
// a fixture module asks for a session over the request channel the hub polls, sends an alert that names it (the
// push's sealed payload carries it), and streams frames; the person's viewer (package livetest, signed in with a
// passkey as the app is) sees them and its input reaches the module, which echoes it. Another person's viewer, a
// page of another origin and a plain GET are refused; a second viewer replaces the first (4002); the module's
// live.delete ends the session (4000); a session's end closes its viewer (4001); the module switched off closes it
// (4003); the limits of the contract hold. No token, passkey or frame reaches a log line.
func TestEndToEndLive(t *testing.T) {
	relay := &fakeRelay{t: t}
	relaySrv := httptest.NewServer(relay)
	t.Cleanup(relaySrv.Close)
	dep := admintest.NewDeployer()
	var fixture *screenFixture
	h := startHubWith(t, map[string]string{
		"FH_PUSH_RELAY":  relaySrv.URL,
		"FH_APP_BUNDLES": "ios:" + ringBundle + ",watchos:" + ringBundle + ".watchkitapp",
	}, fx.Options(
		fx.Decorate(func(core.Deployer) core.Deployer { return dep }),
		fx.Supply(live.Options{AccessRecheck: 300 * time.Millisecond}),
		fx.Supply(modreq.Options{SyncEvery: 200 * time.Millisecond}),
	), func(h *hub, cfg config.Config) {
		var upstream string
		fixture, upstream = runScreenFixture(t, filepath.Join(cfg.Identity().KeysDir(), "identity.jwks"), h.url)
		dep.SetInfo(deployapi.ModuleInfo{ID: screenModule, Repo: "github.com/example/screen", Path: "app",
			Commit: strings.Repeat("cd", 20), State: string(core.ModuleRunning), Upstream: upstream,
			Manifest: screenManifest(t), Since: time.Now().UTC()})
	})
	hc := &http.Client{Transport: h.transport()}
	ctx := t.Context()

	// Alice, the first person, signs up with a passkey as the app does; the test client keeps it.
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	alicePerson, aliceToken, err := livetest.SignUp(ctx, hc, h.url, setup, "Alice", "Example Family")
	require.NoError(t, err)
	h.secret(aliceToken)
	h.secret(base64.StdEncoding.EncodeToString(alicePerson.Credential.Key.Data))
	phone := h.appClient()
	phone.token = aliceToken
	var me signedIn
	code, raw := phone.do(http.MethodGet, "/api/me", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	require.NoError(t, json.Unmarshal(raw, &me))
	acc, alice := string(me.Account.ID), string(me.Person.ID)
	require.NotEmpty(t, acc)
	require.NotEmpty(t, alice)
	code, raw = phone.do(http.MethodPut, "/api/admin/modules/"+screenModule+"/visibility",
		map[string]any{"all": true, "accounts": []string{}})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	code, raw = phone.do(http.MethodPost, "/api/account/modules/"+screenModule+"/enable", nil)
	require.Equal(t, http.StatusNoContent, code, "%s", raw)

	// Bob joins the family with an invite; signing in again gives a new session.
	code, raw = phone.do(http.MethodPost, "/api/account/invites", map[string]string{"name": "Bob"})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var invite struct {
		URL string `json:"url"`
	}
	require.NoError(t, json.Unmarshal(raw, &invite))
	bobPerson, bobToken, err := livetest.SignUp(ctx, hc, h.url, h.joinToken(invite.URL), "Bob", "")
	require.NoError(t, err)
	h.secret(bobToken)
	bobToken, err = livetest.Login(ctx, hc, bobPerson)
	require.NoError(t, err, "a test person signs in again with the passkey it kept")
	h.secret(bobToken)
	bobPhone := h.appClient()
	bobPhone.token = bobToken
	var bobMe signedIn
	code, raw = bobPhone.do(http.MethodGet, "/api/me", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	require.NoError(t, json.Unmarshal(raw, &bobMe))
	bob := string(bobMe.Person.ID)

	// Alice's iPhone, for the alert.
	sealKey := make([]byte, 32)
	_, _ = rand.Read(sealKey)
	h.secret(base64.StdEncoding.EncodeToString(sealKey))
	const deviceID = "dAlice-iPhone-live-001"
	alertToken := strings.Repeat("b7", 32)
	h.secret(alertToken)
	voipToken := strings.Repeat("a7", 32)
	h.secret(voipToken)
	code, raw = phone.do(http.MethodPut, "/api/me/devices/"+deviceID, map[string]any{"platform": "ios",
		"bundle": ringBundle, "env": "production", "voip_token": voipToken, "alert_token": alertToken,
		"seal_key": base64.StdEncoding.EncodeToString(sealKey), "name": "iPhone"})
	require.Equal(t, http.StatusCreated, code, "%s", raw)
	var reg struct {
		Secret string `json:"secret"`
	}
	require.NoError(t, json.Unmarshal(raw, &reg))
	h.secret(reg.Secret)

	// 1. The module asks for a session over the request channel; an op the hub does not have is refused.
	res := fixture.do(t, "nope.op", nil)
	assert.Equal(t, contract.RequestResult{Status: http.StatusBadRequest, Error: contract.RequestUnknownOp}, res)
	res, session := fixture.create(t, acc, alice, 600)
	require.Equal(t, http.StatusCreated, res.Status, "%+v", res)
	assert.Regexp(t, contract.LiveSessionPattern, session)
	var created contract.LiveCreated
	require.NoError(t, requests.Decode(res, &created))
	assert.Equal(t, "/live/"+screenModule+"/"+session, created.Path)
	res, _ = fixture.create(t, acc, "per_aaaaaaaaaaaaaaaa", 60)
	assert.Equal(t, http.StatusForbidden, res.Status, "nobody of the family")
	assert.Equal(t, contract.LiveErrNoAccess, res.Error)
	res, _ = fixture.create(t, acc, alice, contract.LiveMaxTTL+1)
	assert.Equal(t, http.StatusBadRequest, res.Status)

	// 2. An alert names the session; the push's sealed payload carries it.
	require.NoError(t, fixture.box.Add(contract.OutboxItem{ID: "help:1", Account: acc, Person: alice,
		Kind: contract.NotifyAlert, Title: "Solve the captcha", Live: &contract.LiveRef{Session: session},
		CreatedAt: time.Now().UTC().Format(time.RFC3339)}))
	var push []byte
	require.Eventually(t, func() bool {
		for _, p := range relay.pushes() {
			push = p.Payload
			return true
		}
		return false
	}, 30*time.Second, 50*time.Millisecond, "the alert never reached the relay")
	assert.NotContains(t, string(push), session, "the session id travels sealed")
	var outer struct {
		S string `json:"s"`
	}
	require.NoError(t, json.Unmarshal(push, &outer))
	padded, err := notify.Open(sealKey, notify.AAD(ringBundle, deviceID), outer.S)
	require.NoError(t, err)
	var plain notify.Plain
	require.NoError(t, json.Unmarshal(bytes.TrimRight(padded, "\x00"), &plain))
	assert.Equal(t, session, plain.Live)
	assert.Equal(t, screenModule, plain.Module)

	// 3. Alice's viewer: meta, state, frames; her input reaches the module, which echoes it.
	view := func(token, session string) *livetest.Client {
		t.Helper()
		dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		c, err := livetest.Dial(dctx, livetest.Config{Hub: h.url, Module: screenModule, Session: session,
			Token: token, HTTPClient: hc})
		require.NoError(t, err)
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	wait := func(c *livetest.Client, kind string) livetest.Event {
		t.Helper()
		wctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		ev, err := c.Wait(wctx, kind)
		require.NoError(t, err, "waiting for %s, got %+v", kind, ev)
		return ev
	}
	closed := func(c *livetest.Client) livetest.Event {
		t.Helper()
		ev := wait(c, livetest.KindClose)
		return ev
	}
	viewer := view(aliceToken, session)
	fctx, fcancel := context.WithTimeout(ctx, 15*time.Second)
	first, err := viewer.Next(fctx)
	fcancel()
	require.NoError(t, err)
	assert.Equal(t, livetest.KindSession, first.Kind, "the hub's own message comes first")
	assert.Equal(t, "Shop: captcha", first.Session.Title, "the title stored at live.create")
	ev := wait(viewer, livetest.KindMeta)
	assert.Equal(t, 8, ev.Meta.W)
	assert.Equal(t, "https://shop.example.net/checkout", ev.Meta.URL)
	assert.Equal(t, contract.LiveStateLive, wait(viewer, livetest.KindState).State.State)
	frame := wait(viewer, livetest.KindFrame)
	assert.Equal(t, fixture.frame, frame.Frame)
	saved, err := livetest.SaveFrame(t.TempDir(), 1, frame.Frame, true)
	require.NoError(t, err)
	st, err := os.Stat(saved)
	require.NoError(t, err)
	assert.Positive(t, st.Size())
	require.NoError(t, viewer.Hello(ctx, 390, 844, 3))
	require.NoError(t, viewer.Click(ctx, 0.5, 0.4))
	require.NoError(t, viewer.Press(ctx, "Enter", "Enter"))
	require.NoError(t, viewer.Text(ctx, "Text-marker-1"))
	require.NoError(t, viewer.Done(ctx))
	echoes := map[string]bool{}
	for len(echoes) < 5 {
		ev := wait(viewer, livetest.KindState)
		echoes[ev.State.Reason+"/"+ev.State.State] = true
	}
	assert.True(t, echoes["got text/live"] && echoes["/done"] && echoes["got hello/live"], "%v", echoes)
	fixture.mu.Lock()
	assert.Contains(t, fixture.inputs, `{"t":"text","text":"Text-marker-1"}`, "the input reaches the module unchanged")
	c := fixture.claims[0]
	fixture.mu.Unlock()
	assert.Equal(t, contract.ScopeLive, c.Scope)
	assert.Equal(t, contract.ClientHub, c.Client)
	assert.Equal(t, acc, c.Account)
	assert.Equal(t, alice, c.Subject)
	assert.Equal(t, "Alice", c.Name)

	// 4. Bob opens Alice's session: unknown to him. A page of another origin and a plain GET never upgrade.
	bobView := view(bobToken, session)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseUnknown), closed(bobView).Code)
	wsURL := h.url + "/api/account/modules/" + screenModule + "/live/" + session
	_, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: hc, HTTPHeader: http.Header{
		"Authorization": {"Session " + aliceToken}, "Origin": {"https://evil.example.org"}}})
	require.Error(t, err)
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	_, resp, err = websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: hc})
	require.Error(t, err)
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "no sign-in")
	code, raw = phone.do(http.MethodGet, "/api/account/modules/"+screenModule+"/live/"+session, nil)
	assert.Equal(t, http.StatusUpgradeRequired, code, "%s", raw)

	// 5. A second viewer of Alice replaces the first.
	second := view(aliceToken, session)
	ev = closed(viewer)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseReplaced), ev.Code)
	wait(second, livetest.KindFrame)

	// 6. The module ends the session: its viewer is closed with 4000, and the session is gone. Alice's viewer that
	// comes after is told it ended (4000), never that it is no session of hers.
	res = fixture.do(t, contract.OpLiveDelete, contract.LiveDelete{Session: session})
	assert.Equal(t, http.StatusNoContent, res.Status)
	ev = closed(second)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseEnded), ev.Code)
	gone := view(aliceToken, session)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseEnded), closed(gone).Code)
	res = fixture.do(t, contract.OpLiveDelete, contract.LiveDelete{Session: session})
	assert.Equal(t, http.StatusNoContent, res.Status, "idempotent")

	// 7. A session's end closes its viewer.
	_, short := fixture.create(t, acc, alice, 2)
	brief := view(aliceToken, short)
	wait(brief, livetest.KindFrame)
	ev = closed(brief)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseExpired), ev.Code)

	// 8. Bob's own session; the family's owner switches the module off: his viewer is closed with 4003.
	res, bobs := fixture.create(t, acc, bob, 600)
	require.Equal(t, http.StatusCreated, res.Status)
	bobLive := view(bobToken, bobs)
	wait(bobLive, livetest.KindFrame)
	code, raw = phone.do(http.MethodPost, "/api/account/modules/"+screenModule+"/disable", nil)
	require.Equal(t, http.StatusNoContent, code, "%s", raw)
	ev = closed(bobLive)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseAccess), ev.Code)
	res, _ = fixture.create(t, acc, bob, 600)
	assert.Equal(t, http.StatusForbidden, res.Status, "no new session while the module is off")
	code, raw = phone.do(http.MethodPost, "/api/account/modules/"+screenModule+"/enable", nil)
	require.Equal(t, http.StatusNoContent, code, "%s", raw)

	// 9. At most four open sessions per person.
	open := 1 // Bob's from step 8 is still open
	for {
		res, _ = fixture.create(t, acc, bob, 600)
		if res.Status != http.StatusCreated {
			break
		}
		open++
		require.LessOrEqual(t, open, contract.LivePerPerson)
	}
	assert.Equal(t, contract.LivePerPerson, open)
	assert.Equal(t, http.StatusTooManyRequests, res.Status)
	assert.Equal(t, contract.LiveErrTooMany, res.Error)
	assert.JSONEq(t, `{"limit":4}`, string(res.Result))

	logs := h.allLogs()
	for _, s := range h.secrets {
		assert.NotContains(t, logs, s, "a secret reached the logs")
	}
	assert.NotContains(t, logs, "Text-marker-1", "no input reaches a log")
	assert.NotContains(t, logs, "shop.example.net", "no message of the module reaches a log")
	assert.Contains(t, logs, session, "the logs name the session by id")
}
