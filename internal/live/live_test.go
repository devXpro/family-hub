package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modreq"
	"github.com/devXpro/family-hub/pkg/contract"
)

// TestCreate: live.create stores a session for one person of the account, who may use the module, and answers its
// id, end and path.
func TestCreate(t *testing.T) {
	e := newEnv(t, Options{})
	before := time.Now().UTC()
	status, code, res := e.create("browser", contract.LiveCreate{Account: string(accA), Person: string(alice),
		TTL: 600, Title: "Shop:\x00 captcha\n"})
	require.Equal(t, 201, status)
	assert.Empty(t, code)
	created, ok := res.(contract.LiveCreated)
	require.True(t, ok)
	assert.Regexp(t, contract.LiveSessionPattern, created.Session)
	assert.Equal(t, contract.LiveViewerPath("browser", created.Session), created.Path)
	end, err := time.Parse(time.RFC3339, created.ExpiresAt)
	require.NoError(t, err)
	assert.WithinDuration(t, before.Add(10*time.Minute), end, 2*time.Second)
	s, err := e.store.GetSession(context.Background(), created.Session)
	require.NoError(t, err)
	assert.Equal(t, Session{ID: created.Session, Module: "browser", Account: accA, Person: alice, Title: "Shop: captcha",
		CreatedAt: s.CreatedAt, ExpiresAt: end}, s, "the title is cleaned")

	status, _, res = e.create("browser", contract.LiveCreate{Account: string(accA), Person: string(alice)})
	require.Equal(t, 201, status)
	end, _ = time.Parse(time.RFC3339, res.(contract.LiveCreated).ExpiresAt)
	assert.WithinDuration(t, time.Now().Add(contract.LiveDefaultTTL*time.Second), end, 2*time.Second,
		"no ttl_s: the default")
}

func TestCreateRefusals(t *testing.T) {
	e := newEnv(t, Options{})
	ok := contract.LiveCreate{Account: string(accA), Person: string(alice)}
	for name, tc := range map[string]struct {
		args   any
		status int
		code   string
	}{
		"not json":             {args: "x", status: 400, code: contract.LiveErrInvalid},
		"no account":           {args: contract.LiveCreate{Person: string(alice)}, status: 400, code: contract.LiveErrInvalid},
		"a bad person":         {args: contract.LiveCreate{Account: string(accA), Person: "alice"}, status: 400, code: contract.LiveErrInvalid},
		"a ttl too long":       {args: contract.LiveCreate{Account: string(accA), Person: string(alice), TTL: 3601}, status: 400, code: contract.LiveErrInvalid},
		"a negative ttl":       {args: contract.LiveCreate{Account: string(accA), Person: string(alice), TTL: -1}, status: 400, code: contract.LiveErrInvalid},
		"a title too long":     {args: contract.LiveCreate{Account: string(accA), Person: string(alice), Title: strings.Repeat("é", 101)}, status: 400, code: contract.LiveErrInvalid},
		"an unknown person":    {args: contract.LiveCreate{Account: string(accA), Person: "per_eeeeeeeeeeeeeeee"}, status: 403, code: contract.LiveErrNoAccess},
		"a person of another":  {args: contract.LiveCreate{Account: string(accA), Person: string(carol)}, status: 403, code: contract.LiveErrNoAccess},
		"a disabled person":    {args: contract.LiveCreate{Account: string(accA), Person: "per_dddddddddddddddd"}, status: 403, code: contract.LiveErrNoAccess},
		"another family's own": {args: contract.LiveCreate{Account: string(accB), Person: string(carol)}, status: 201},
		"a valid one":          {args: ok, status: 201},
	} {
		t.Run(name, func(t *testing.T) {
			var raw json.RawMessage
			if s, isStr := tc.args.(string); isStr {
				raw = json.RawMessage(s)
			} else {
				raw, _ = json.Marshal(tc.args)
			}
			status, code, _ := e.svc.create(context.Background(), modreq.Ref{ID: "browser"}, raw)
			assert.Equal(t, tc.status, status)
			assert.Equal(t, tc.code, code)
		})
	}
	status, code, _ := e.svc.create(context.Background(), modreq.Ref{ID: "browser"}, nil)
	assert.Equal(t, []any{400, contract.LiveErrInvalid}, []any{status, code}, "no args")

	e.reg.set(func(f *fakeRegistry) { f.on[accA]["browser"] = false })
	status, code, _ = e.create("browser", ok)
	assert.Equal(t, []any{403, contract.LiveErrNoAccess}, []any{status, code}, "the module is off for the family")
	e.reg.set(func(f *fakeRegistry) {
		f.on[accA]["browser"] = true
		f.leftOut["browser"] = map[core.PersonID]bool{alice: true}
	})
	status, code, _ = e.create("browser", ok)
	assert.Equal(t, []any{403, contract.LiveErrNoAccess}, []any{status, code}, "the person is left out")
	e.reg.set(func(f *fakeRegistry) { f.leftOut["browser"] = nil })

	e.store.mu.Lock()
	e.store.fail = errors.New("store down")
	e.store.mu.Unlock()
	status, code, _ = e.create("browser", ok)
	assert.Equal(t, []any{503, contract.LiveErrUnavailable}, []any{status, code})
}

// TestCreateIsIdempotentByRequest: the same request of a module again (handed out again after a restart of the hub)
// answers the session it made, as it was, past its end too, and never makes a second one, also when the person is at
// the limit; another request, or another module's request of the same id, makes its own; a request id reused for
// another person is 400 invalid.
func TestCreateIsIdempotentByRequest(t *testing.T) {
	e := newEnv(t, Options{})
	alices := contract.LiveCreate{Account: string(accA), Person: string(alice), TTL: 60}
	raw, _ := json.Marshal(alices)
	ctx := modreq.WithRequestID(context.Background(), "r-00000000000000a1")
	status, _, first := e.svc.create(ctx, modreq.Ref{ID: "browser"}, raw)
	require.Equal(t, 201, status)
	status, _, again := e.svc.create(ctx, modreq.Ref{ID: "browser"}, raw)
	assert.Equal(t, 201, status)
	assert.Equal(t, first, again, "the same session, not a second one")
	n, err := e.store.CountSessions(context.Background(), "browser", alice, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	s, err := e.store.GetSession(context.Background(), first.(contract.LiveCreated).Session)
	require.NoError(t, err)
	assert.Equal(t, "r-00000000000000a1", s.Request)

	status, _, other := e.svc.create(modreq.WithRequestID(context.Background(), "r-00000000000000a2"),
		modreq.Ref{ID: "browser"}, raw)
	require.Equal(t, 201, status)
	assert.NotEqual(t, first, other, "another request: another session")
	status, _, camera := e.svc.create(ctx, modreq.Ref{ID: "camera"}, raw)
	require.Equal(t, 201, status)
	assert.NotEqual(t, first, camera, "another module's request of the same id")

	bobs, _ := json.Marshal(contract.LiveCreate{Account: string(accA), Person: string(bob)})
	status, code, _ := e.svc.create(ctx, modreq.Ref{ID: "browser"}, bobs)
	assert.Equal(t, []any{400, contract.LiveErrInvalid}, []any{status, code}, "the id names Alice's session")

	// At the limit, the request that made a session still gets it.
	for i := range contract.LivePerPerson - 2 {
		status, _, _ := e.svc.create(modreq.WithRequestID(context.Background(), fmt.Sprintf("r-%016x", 0xb0+i)),
			modreq.Ref{ID: "browser"}, raw)
		require.Equal(t, 201, status)
	}
	status, code, _ = e.svc.create(modreq.WithRequestID(context.Background(), "r-00000000000000ff"),
		modreq.Ref{ID: "browser"}, raw)
	assert.Equal(t, []any{429, contract.LiveErrTooMany}, []any{status, code})
	status, _, again = e.svc.create(ctx, modreq.Ref{ID: "browser"}, raw)
	assert.Equal(t, 201, status)
	assert.Equal(t, first, again)

	// Past its end the session is answered as it was, never replaced.
	e.store.mu.Lock()
	old := e.store.rows[first.(contract.LiveCreated).Session]
	old.ExpiresAt = time.Now().Add(-time.Minute).Truncate(time.Second).UTC()
	e.store.rows[old.ID] = old
	e.store.mu.Unlock()
	status, _, again = e.svc.create(ctx, modreq.Ref{ID: "browser"}, raw)
	assert.Equal(t, 201, status)
	assert.Equal(t, old.ID, again.(contract.LiveCreated).Session)
	assert.Equal(t, old.ExpiresAt.Format(time.RFC3339), again.(contract.LiveCreated).ExpiresAt)
}

// blockedStore is a store whose count of module browser's sessions waits until release closes.
type blockedStore struct {
	*memStore
	release chan struct{}
	waiting chan struct{}
}

func (b *blockedStore) CountSessions(ctx context.Context, m core.ModuleID, p core.PersonID, now time.Time) (int,
	error) {
	if m == "browser" {
		select {
		case b.waiting <- struct{}{}:
		default:
		}
		<-b.release
	}
	return b.memStore.CountSessions(ctx, m, p, now)
}

// TestCreatesOfModulesAreApart (SR1 L5): a module's creates wait only for its own: one held up in the store does not
// hold another module's.
func TestCreatesOfModulesAreApart(t *testing.T) {
	e := newEnv(t, Options{})
	b := &blockedStore{memStore: e.store, release: make(chan struct{}), waiting: make(chan struct{}, 1)}
	e.svc.deps.Store = b
	args, _ := json.Marshal(contract.LiveCreate{Account: string(accA), Person: string(alice)})
	held := make(chan int, 1)
	go func() {
		status, _, _ := e.svc.create(context.Background(), modreq.Ref{ID: "browser"}, args)
		held <- status
	}()
	<-b.waiting
	done := make(chan int, 1)
	go func() {
		status, _, _ := e.svc.create(context.Background(), modreq.Ref{ID: "camera"}, args)
		done <- status
	}()
	select {
	case status := <-done:
		assert.Equal(t, 201, status, "the other module's create is not held up")
	case <-time.After(5 * time.Second):
		t.Fatal("a module's create waited for another module's")
	}
	close(b.release)
	assert.Equal(t, 201, <-held)
}

// TestCreateLimits: at most contract.LivePerPerson open sessions of a module per person and contract.LivePerModule per
// module; an expired one does not count.
func TestCreateLimits(t *testing.T) {
	e := newEnv(t, Options{})
	bobs := contract.LiveCreate{Account: string(accA), Person: string(bob)}
	e.session("l-00000000000000e1", "browser", bob, -time.Minute) // over
	for range contract.LivePerPerson {
		status, _, _ := e.create("browser", bobs)
		require.Equal(t, 201, status)
	}
	status, code, res := e.create("browser", bobs)
	assert.Equal(t, 429, status)
	assert.Equal(t, contract.LiveErrTooMany, code)
	assert.Equal(t, contract.LiveLimit{Limit: contract.LivePerPerson}, res)
	status, _, _ = e.create("camera", bobs)
	assert.Equal(t, 201, status, "another module's count is its own")

	for i := range contract.LivePerModule - contract.LivePerPerson {
		e.session(fmt.Sprintf("l-%016x", 0x1000+i), "browser", alice, time.Hour)
	}
	status, code, res = e.create("browser", contract.LiveCreate{Account: string(accB), Person: string(carol)})
	assert.Equal(t, 429, status)
	assert.Equal(t, contract.LiveErrTooMany, code)
	assert.Equal(t, contract.LiveLimit{Limit: contract.LivePerModule}, res)
}

// TestRelay: the module's meta, state and frames reach the viewer, and the viewer's input reaches the module, all
// exactly as sent; the module's connection names the session.
func TestRelay(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	v := e.view(s.ID, "tok-alice", "Origin", hubURL)
	m := e.mod.next(t)
	assert.Equal(t, s.ID, m.session)

	meta := text(contract.LiveMeta{T: contract.LiveMsgMeta, W: 1280, H: 800, Title: "Shop", URL: "https://shop.example.net/"})
	m.send(t, websocket.MessageText, meta)
	m.send(t, websocket.MessageText, text(contract.LiveState{T: contract.LiveMsgState, State: contract.LiveStateLive}))
	frame := jpegFrame(2001)
	m.send(t, websocket.MessageBinary, frame)
	got := read(t, v)
	assert.Equal(t, wsMsg{websocket.MessageText, meta}, got)
	assert.Equal(t, websocket.MessageText, read(t, v).typ)
	assert.Equal(t, wsMsg{websocket.MessageBinary, frame}, read(t, v))

	for _, in := range [][]byte{
		text(contract.LiveHello{T: contract.LiveMsgHello, W: 390, H: 844, Scale: 3}),
		text(contract.LivePointer{T: contract.LiveMsgPointer, Phase: "down", X: 0.53, Y: 0.21, Button: "left"}),
		text(contract.LiveKey{T: contract.LiveMsgKey, Phase: "down", Key: "Enter", Code: "Enter", Mods: []string{"shift"}}),
		text(contract.LiveText{T: contract.LiveMsgText, Text: "hello"}),
		[]byte(`not even json`), // opaque: the hub reads none of it
		text(contract.LiveDone{T: contract.LiveMsgDone}),
	} {
		require.NoError(t, v.Write(context.Background(), websocket.MessageText, in))
		assert.Equal(t, wsMsg{websocket.MessageText, in}, m.recv(t))
	}
	for _, l := range e.logs.All() {
		assert.NotContains(t, l.Message+fieldsOf(l), "hello", "no message in a log")
		assert.NotContains(t, l.Message+fieldsOf(l), "shop.example.net")
	}
	require.NoError(t, v.Close(websocket.StatusNormalClosure, ""))
	assert.Equal(t, websocket.StatusNormalClosure, m.closedWith(t), "the viewer left: the module's connection ends")
}

func fieldsOf(l interface{ ContextMap() map[string]any }) string {
	b, _ := json.Marshal(l.ContextMap())
	return string(b)
}

// TestViewerRefusedBeforeTheUpgrade: no sign-in is 401, another origin 403, a plain GET 426, too many connects 429.
func TestViewerRefusedBeforeTheUpgrade(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	for name, tc := range map[string]struct {
		token  string
		extra  []string
		status int
	}{
		"no sign-in":        {status: http.StatusUnauthorized},
		"an unknown token":  {token: "tok-nobody", status: http.StatusUnauthorized},
		"another origin":    {token: "tok-alice", extra: []string{"Origin", "https://evil.example.org"}, status: http.StatusForbidden},
		"a cross-site page": {token: "tok-alice", extra: []string{"Sec-Fetch-Site", "cross-site"}, status: http.StatusForbidden},
		"an http origin":    {token: "tok-alice", extra: []string{"Origin", "http://hub.example.com"}, status: http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			_, got, err := e.dialViewer("browser", s.ID, tc.token, tc.extra...)
			require.Error(t, err)
			assert.Equal(t, tc.status, got.status)
		})
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet,
		e.srv.URL+"/api/account/modules/browser/live/"+s.ID, nil)
	req.Header.Set("Authorization", "Session tok-alice")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusUpgradeRequired, resp.StatusCode)
	var body errorJSON
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, codeUpgrade, body.Error)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))

	// The person's connects: a burst, then 429 with Retry-After.
	e.svc.connects.burst = connectBurst
	seen429 := false
	for range connectBurst + 2 {
		c, got, err := e.dialViewer("browser", "l-ffffffffffffffff", "tok-bob")
		if err == nil {
			_, _ = closeOf(t, c)
			continue
		}
		assert.Equal(t, http.StatusTooManyRequests, got.status)
		assert.NotEmpty(t, got.header.Get("Retry-After"))
		seen429 = true
	}
	assert.True(t, seen429)
}

// TestViewerCloseCodes: after the upgrade every refusal is a close code.
func TestViewerCloseCodes(t *testing.T) {
	e := newEnv(t, Options{})
	alices := e.session("l-00000000000000a1", "browser", alice, time.Hour)
	old := e.session("l-00000000000000a2", "browser", alice, -time.Second)
	stopped := e.session("l-00000000000000a3", "stopped", alice, time.Hour)
	camera := e.session("l-00000000000000a4", "camera", alice, time.Hour)
	for name, tc := range map[string]struct {
		module core.ModuleID
		id     string
		token  string
		code   websocket.StatusCode
	}{
		"an unknown session":       {"browser", "l-ffffffffffffffff", "tok-alice", contract.LiveCloseUnknown},
		"no session id":            {"browser", "nope", "tok-alice", contract.LiveCloseUnknown},
		"another person's":         {"browser", alices.ID, "tok-bob", contract.LiveCloseUnknown},
		"another family's":         {"browser", alices.ID, "tok-carol", contract.LiveCloseUnknown},
		"another module's":         {"browser", camera.ID, "tok-alice", contract.LiveCloseUnknown},
		"a module that is gone":    {"ghost", alices.ID, "tok-alice", contract.LiveCloseUnknown},
		"expired":                  {"browser", old.ID, "tok-alice", contract.LiveCloseExpired},
		"a module that is stopped": {"stopped", stopped.ID, "tok-alice", contract.LiveCloseUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, err := e.dialViewer(tc.module, tc.id, tc.token)
			require.NoError(t, err)
			code, _ := closeOf(t, c)
			assert.Equal(t, tc.code, code)
		})
	}
	assert.Zero(t, e.dial.calls.Load(), "the module is never asked about a refused viewer")

	e.reg.set(func(f *fakeRegistry) { f.leftOut["browser"] = map[core.PersonID]bool{alice: true} })
	c, _, err := e.dialViewer("browser", alices.ID, "tok-alice")
	require.NoError(t, err)
	code, _ := closeOf(t, c)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseAccess), code, "a person left out")
	e.reg.set(func(f *fakeRegistry) {
		f.leftOut["browser"] = nil
		f.on[accA]["browser"] = false
	})
	c, _, err = e.dialViewer("browser", alices.ID, "tok-alice")
	require.NoError(t, err)
	code, _ = closeOf(t, c)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseAccess), code, "the module switched off")
	e.reg.set(func(f *fakeRegistry) {
		f.on[accA]["browser"] = true
		m := f.mods["browser"]
		m.Visibility = core.Visibility{Accounts: []core.AccountID{accB}}
		f.mods["browser"] = m
	})
	c, _, err = e.dialViewer("browser", alices.ID, "tok-alice")
	require.NoError(t, err)
	code, _ = closeOf(t, c)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseAccess), code, "the module hidden from the family")
	e.reg.set(func(f *fakeRegistry) {
		m := f.mods["browser"]
		m.Visibility = core.Visibility{All: true}
		f.mods["browser"] = m
	})

	// The module cannot be reached, or does not know the session.
	fail := errors.New("connection refused")
	e.dial.fail.Store(&fail)
	c, _, err = e.dialViewer("browser", alices.ID, "tok-alice")
	require.NoError(t, err)
	code, _ = closeOf(t, c)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseUnavailable), code)
	e.dial.fail.Store(nil)
	e.mod.status.Store(http.StatusNotFound)
	c, _, err = e.dialViewer("browser", alices.ID, "tok-alice")
	require.NoError(t, err)
	code, _ = closeOf(t, c)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseUnknown), code, "the module does not know it")
}

// TestReplace: a second viewer of a session closes the first with 4002; the module sees the first connection end
// before the second one opens.
func TestReplace(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	first := e.view(s.ID, "tok-alice")
	m1 := e.mod.next(t)
	second := e.view(s.ID, "tok-alice-2")
	code, reason := closeOf(t, first)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseReplaced), code)
	assert.Equal(t, "replaced", reason)
	assert.Equal(t, websocket.StatusNormalClosure, m1.closedWith(t))
	m2 := e.mod.next(t)
	m2.send(t, websocket.MessageText, []byte(`{"t":"state","state":"live"}`))
	assert.Equal(t, []byte(`{"t":"state","state":"live"}`), read(t, second).data)
}

// TestDelete: live.delete ends the session and closes its viewer with 4000; a session that is unknown or another
// module's is 204 and stays.
func TestDelete(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	v := e.view(s.ID, "tok-alice")
	m := e.mod.next(t)

	del := func(mod core.ModuleID, id string) (int, string) {
		raw, _ := json.Marshal(contract.LiveDelete{Session: id})
		status, code, _ := e.svc.delete(context.Background(), modreq.Ref{ID: mod}, raw)
		return status, code
	}
	status, _ := del("camera", s.ID)
	assert.Equal(t, 204, status)
	assert.True(t, e.store.has(s.ID), "another module's session stays")
	status, _ = del("browser", "l-ffffffffffffffff")
	assert.Equal(t, 204, status)
	status, code := del("browser", "../x")
	assert.Equal(t, []any{400, contract.LiveErrInvalid}, []any{status, code})

	status, _ = del("browser", s.ID)
	assert.Equal(t, 204, status)
	assert.False(t, e.store.has(s.ID))
	code2, reason := closeOf(t, v)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseEnded), code2)
	assert.Equal(t, "ended", reason)
	assert.Equal(t, websocket.StatusNormalClosure, m.closedWith(t))
	status, _ = del("browser", s.ID)
	assert.Equal(t, 204, status, "idempotent")
}

// TestViewerAfterTheModuleEnded: a viewer of the person's own session that its module ended before it came (a tap on
// a screen that closed a moment ago) is closed with 4000, as the viewer it had then; anyone else's still gets 4004.
func TestViewerAfterTheModuleEnded(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	raw, _ := json.Marshal(contract.LiveDelete{Session: s.ID})
	status, _, _ := e.svc.delete(context.Background(), modreq.Ref{ID: "browser"}, raw)
	require.Equal(t, 204, status)

	for name, tc := range map[string]struct {
		module core.ModuleID
		token  string
		code   websocket.StatusCode
		reason string
	}{
		"the person's own": {"browser", "tok-alice", contract.LiveCloseEnded, "ended"},
		"another person's": {"browser", "tok-bob", contract.LiveCloseUnknown, "unknown session"},
		"another family's": {"browser", "tok-carol", contract.LiveCloseUnknown, "unknown session"},
		"under another id": {"camera", "tok-alice", contract.LiveCloseUnknown, "unknown session"},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, err := e.dialViewer(tc.module, s.ID, tc.token)
			require.NoError(t, err)
			code, reason := closeOf(t, c)
			assert.Equal(t, []any{tc.code, tc.reason}, []any{code, reason})
		})
	}
	assert.Zero(t, e.dial.calls.Load(), "the module is never asked about an ended session")
}

// TestModuleCloses: a normal close of the module's WebSocket is 4000 for the viewer; a drop or another code is 4009.
func TestModuleCloses(t *testing.T) {
	for name, tc := range map[string]struct {
		close func(c *websocket.Conn)
		code  websocket.StatusCode
	}{
		"normal":      {func(c *websocket.Conn) { _ = c.Close(websocket.StatusNormalClosure, "") }, contract.LiveCloseEnded},
		"4000":        {func(c *websocket.Conn) { _ = c.Close(contract.LiveCloseEnded, "") }, contract.LiveCloseEnded},
		"an error":    {func(c *websocket.Conn) { _ = c.Close(websocket.StatusInternalError, "") }, contract.LiveCloseUnavailable},
		"a drop":      {func(c *websocket.Conn) { _ = c.CloseNow() }, contract.LiveCloseUnavailable},
		"going away":  {func(c *websocket.Conn) { _ = c.Close(websocket.StatusGoingAway, "") }, contract.LiveCloseUnavailable},
		"a code of 4": {func(c *websocket.Conn) { _ = c.Close(4004, "") }, contract.LiveCloseUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, Options{})
			s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
			v := e.view(s.ID, "tok-alice")
			tc.close(e.mod.next(t).c)
			code, _ := closeOf(t, v)
			assert.Equal(t, tc.code, code)
		})
	}
}

// TestExpiryAndIdle: the session's end closes its viewer with 4001; no frame and no input for Options.Idle closes it
// with 4008 "idle", and the session lives on: the viewer may come back.
func TestExpiryAndIdle(t *testing.T) {
	e := newEnv(t, Options{Idle: 300 * time.Millisecond, Tick: 20 * time.Millisecond})
	s := e.session("l-00000000000000b1", "browser", alice, 400*time.Millisecond)
	v := e.view(s.ID, "tok-alice")
	streaming := e.mod.next(t)
	go func() {
		for range 20 { // frames keep it from idling
			if streaming.c.Write(context.Background(), websocket.MessageBinary, jpegFrame(0)) != nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	code, reason := closeOf(t, v)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseExpired), code)
	assert.Equal(t, "expired", reason)

	idle := e.session("l-00000000000000b2", "browser", alice, time.Hour)
	v = e.view(idle.ID, "tok-alice")
	m := e.mod.next(t)
	code, reason = closeOf(t, v)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseLimits), code)
	assert.Equal(t, "idle", reason)
	assert.Equal(t, websocket.StatusNormalClosure, m.closedWith(t))
	v = e.view(idle.ID, "tok-alice")
	e.mod.next(t)
	_ = v.CloseNow()
}

// TestAccessEndsMidStream: the re-check closes a viewer with 4003 once the module is off, the person left out or
// signed out; the owner's change of access closes it at once (AccessLost), and so does the person's erase.
func TestAccessEndsMidStream(t *testing.T) {
	e := newEnv(t, Options{AccessRecheck: 50 * time.Millisecond})
	open := func(id string, token string) *websocket.Conn {
		e.session(id, "browser", alice, time.Hour)
		v := e.view(id, token)
		e.mod.next(t)
		return v
	}
	v := open("l-00000000000000c1", "tok-alice")
	e.reg.set(func(f *fakeRegistry) { f.on[accA]["browser"] = false })
	code, _ := closeOf(t, v)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseAccess), code, "the module switched off")
	e.reg.set(func(f *fakeRegistry) { f.on[accA]["browser"] = true })

	v = open("l-00000000000000c2", "tok-alice-2")
	e.sess.revoke("tok-alice-2")
	code, _ = closeOf(t, v)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseAccess), code, "signed out")

	// A store that fails keeps the viewer: the next round tries again.
	v = open("l-00000000000000c3", "tok-alice")
	e.reg.set(func(f *fakeRegistry) { f.fail = errors.New("store down") })
	time.Sleep(200 * time.Millisecond)
	e.reg.set(func(f *fakeRegistry) { f.fail = nil })
	require.NoError(t, v.Write(context.Background(), websocket.MessageText, []byte(`{"t":"done"}`)), "still open")
	_ = v.CloseNow()

	slow := newEnv(t, Options{}) // the re-check is a minute away: only the hook can be this quick
	slow.session("l-00000000000000c4", "browser", alice, time.Hour)
	v = slow.view("l-00000000000000c4", "tok-alice")
	slow.mod.next(t)
	slow.svc.AccessLost(context.Background(), accA, "camera", []core.PersonID{alice}) // another module
	slow.svc.AccessLost(context.Background(), accA, "browser", []core.PersonID{bob})  // another person
	slow.svc.AccessLost(context.Background(), accA, "browser", []core.PersonID{bob, alice})
	code, reason := closeOf(t, v)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseAccess), code)
	assert.Equal(t, "access ended", reason)

	slow.session("l-00000000000000c5", "browser", alice, time.Hour)
	v = slow.view("l-00000000000000c5", "tok-alice")
	slow.mod.next(t)
	require.NoError(t, slow.svc.ErasePerson(context.Background(), accA, alice))
	code, _ = closeOf(t, v)
	assert.Equal(t, websocket.StatusCode(contract.LiveCloseAccess), code)
	assert.False(t, slow.store.has("l-00000000000000c5"), "the person's sessions are gone")
}

// TestMessageCaps: a message past its size closes the relay with 4008: a frame of the module over
// contract.LiveMaxBinary, its text over contract.LiveMaxText, the viewer's text over LiveMaxText and any binary of
// the viewer.
func TestMessageCaps(t *testing.T) {
	for name, tc := range map[string]struct {
		fromModule bool
		typ        websocket.MessageType
		size       int
		reason     string
		module     websocket.StatusCode
	}{
		"a frame too big":           {true, websocket.MessageBinary, contract.LiveMaxBinary + 1, "limits", contract.LiveCloseLimits},
		"module text too big":       {true, websocket.MessageText, contract.LiveMaxText + 1, "limits", contract.LiveCloseLimits},
		"viewer text too big":       {false, websocket.MessageText, contract.LiveMaxText + 1, "too big", websocket.StatusNormalClosure},
		"a binary message of input": {false, websocket.MessageBinary, 10, "binary input", websocket.StatusNormalClosure},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, Options{})
			s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
			v := e.view(s.ID, "tok-alice")
			m := e.mod.next(t)
			// At the limit passes.
			limit := contract.LiveMaxText
			if tc.typ == websocket.MessageBinary {
				limit = contract.LiveMaxBinary
			}
			if tc.fromModule {
				m.send(t, tc.typ, moduleMessage(tc.typ, limit))
				assert.Len(t, read(t, v).data, limit, "a message at the limit passes")
				m.send(t, tc.typ, moduleMessage(tc.typ, tc.size))
			} else {
				if tc.typ == websocket.MessageText {
					require.NoError(t, v.Write(context.Background(), tc.typ, bytes.Repeat([]byte("a"), limit)))
					assert.Len(t, m.recv(t).data, limit)
				}
				require.NoError(t, v.Write(context.Background(), tc.typ, bytes.Repeat([]byte("a"), tc.size)))
			}
			code, reason := closeOf(t, v)
			assert.Equal(t, websocket.StatusCode(contract.LiveCloseLimits), code)
			assert.Equal(t, tc.reason, reason)
			assert.Equal(t, tc.module, m.closedWith(t))
		})
	}
}

// TestRateCaps: frames past contract.LiveMaxFPS, bytes past contract.LiveMaxBytesPerSecond and input past
// contract.LiveMaxInputPerSecond are dropped; a peer that keeps sending far past them is closed with 4008.
func TestRateCaps(t *testing.T) {
	t.Run("frames", func(t *testing.T) {
		e := newEnv(t, Options{})
		s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
		v := e.view(s.ID, "tok-alice")
		m := e.mod.next(t)
		for range 60 {
			m.send(t, websocket.MessageBinary, jpegFrame(0))
		}
		m.send(t, websocket.MessageText, []byte(`{"t":"state","state":"live"}`)) // text has no frame cap
		frames := 0
		for {
			got := read(t, v)
			if got.typ == websocket.MessageText {
				break
			}
			frames++
		}
		assert.GreaterOrEqual(t, frames, contract.LiveMaxFPS)
		assert.Less(t, frames, 40, "a burst past the rate is dropped")
	})
	t.Run("bytes", func(t *testing.T) {
		e := newEnv(t, Options{})
		s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
		v := e.view(s.ID, "tok-alice")
		m := e.mod.next(t)
		big := jpegFrame(contract.LiveMaxBinary)
		go func() {
			for range 30 { // 15 MiB at once, a frame a 50 ms: within the frame rate, past the bytes
				_ = m.c.Write(context.Background(), websocket.MessageBinary, big)
				time.Sleep(50 * time.Millisecond)
			}
			_ = m.c.Write(context.Background(), websocket.MessageText, []byte(`{"t":"state","state":"live"}`))
		}()
		frames := 0
		for {
			got := read(t, v)
			if got.typ == websocket.MessageText {
				break
			}
			frames++
		}
		// 10 MiB of burst (20 frames) and 2 MiB/s over the 1.5 s: about 26 of 30.
		assert.Less(t, frames, 30, "frames past the byte rate are dropped")
		assert.GreaterOrEqual(t, frames, contract.LiveBytesWindowSeconds*contract.LiveMaxBytesPerSecond/contract.LiveMaxBinary)
	})
	t.Run("texts", func(t *testing.T) {
		e := newEnv(t, Options{})
		s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
		v := e.view(s.ID, "tok-alice")
		m := e.mod.next(t)
		const sent = 400 // past the burst of texts (5 s at the rate), short of a flood
		for range sent {
			m.send(t, websocket.MessageText, []byte(`{"t":"x"}`))
		}
		m.send(t, websocket.MessageBinary, jpegFrame(0)) // frames have a count of their own
		texts := 0
		for {
			if got := read(t, v); got.typ == websocket.MessageBinary {
				break
			}
			texts++
		}
		burst := contract.LiveMaxTextPerSecond * contract.LiveBytesWindowSeconds
		assert.GreaterOrEqual(t, texts, burst)
		assert.Less(t, texts, burst+50, "texts past the rate are dropped, however short")
	})
	t.Run("a module that floods with text", func(t *testing.T) {
		e := newEnv(t, Options{})
		s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
		v := e.view(s.ID, "tok-alice")
		m := e.mod.next(t)
		go func() {
			for range 5000 {
				if m.c.Write(context.Background(), websocket.MessageText, []byte(`1`)) != nil {
					return
				}
			}
		}()
		code, reason := closeOf(t, v)
		assert.Equal(t, websocket.StatusCode(contract.LiveCloseLimits), code)
		assert.Equal(t, "limits", reason)
		assert.Equal(t, websocket.StatusCode(contract.LiveCloseLimits), m.closedWith(t))
	})
	t.Run("a module that floods", func(t *testing.T) {
		e := newEnv(t, Options{})
		s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
		v := e.view(s.ID, "tok-alice")
		m := e.mod.next(t)
		go func() {
			for range 400 {
				if m.c.Write(context.Background(), websocket.MessageBinary, jpegFrame(0)) != nil {
					return
				}
			}
		}()
		code, reason := closeOf(t, v)
		assert.Equal(t, websocket.StatusCode(contract.LiveCloseLimits), code)
		assert.Equal(t, "limits", reason)
		assert.Equal(t, websocket.StatusCode(contract.LiveCloseLimits), m.closedWith(t))
	})
	t.Run("input", func(t *testing.T) {
		e := newEnv(t, Options{})
		s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
		v := e.view(s.ID, "tok-alice")
		m := e.mod.next(t)
		for range 150 {
			require.NoError(t, v.Write(context.Background(), websocket.MessageText, []byte(`{"t":"pointer"}`)))
		}
		time.Sleep(200 * time.Millisecond)
		got := len(m.got)
		assert.GreaterOrEqual(t, got, contract.LiveMaxInputPerSecond)
		assert.Less(t, got, 100, "input past the rate is dropped")
	})
	t.Run("a viewer that floods", func(t *testing.T) {
		e := newEnv(t, Options{})
		s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
		v := e.view(s.ID, "tok-alice")
		e.mod.next(t)
		go func() {
			for range 1000 {
				if v.Write(context.Background(), websocket.MessageText, []byte(`{"t":"pointer"}`)) != nil {
					return
				}
			}
		}()
		code, reason := closeOf(t, v)
		assert.Equal(t, websocket.StatusCode(contract.LiveCloseLimits), code)
		assert.Equal(t, "flood", reason)
	})
}

// TestPings: the hub pings the viewer every Options.Ping.
func TestPings(t *testing.T) {
	e := newEnv(t, Options{Ping: 30 * time.Millisecond})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	pings := make(chan struct{}, 16)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v, _, err := dial(ctx, e.srv.URL+"/api/account/modules/browser/live/"+s.ID, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Session tok-alice"}},
		OnPingReceived: func(context.Context, []byte) bool {
			select {
			case pings <- struct{}{}:
			default:
			}
			return true
		}})
	require.NoError(t, err)
	defer func() { _ = v.CloseNow() }()
	e.mod.next(t)
	go func() { // a reader answers the pings
		for {
			if _, _, err := v.Read(ctx); err != nil {
				return
			}
		}
	}()
	for range 3 {
		select {
		case <-pings:
		case <-ctx.Done():
			t.Fatal("no ping")
		}
	}
}

// TestShutdown: the hub's stop closes every viewer and module connection with 1001, and lets no new viewer in.
func TestShutdown(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	v := e.view(s.ID, "tok-alice")
	m := e.mod.next(t)
	m.send(t, websocket.MessageText, []byte(`{"t":"state","state":"live"}`))
	read(t, v) // the relay runs
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- e.svc.OnStop(ctx) }()
	code, _ := closeOf(t, v)
	assert.Equal(t, websocket.StatusGoingAway, code)
	assert.Equal(t, websocket.StatusGoingAway, m.closedWith(t))
	require.NoError(t, <-stopped)
	c, _, err := e.dialViewer("browser", s.ID, "tok-alice")
	require.NoError(t, err)
	code, _ = closeOf(t, c)
	assert.Equal(t, websocket.StatusGoingAway, code, "no new viewer once stopped")
}

// TestRestart: a session outlives the service that made it: a new one over the same store relays it.
func TestRestart(t *testing.T) {
	e := newEnv(t, Options{})
	status, _, res := e.create("browser", contract.LiveCreate{Account: string(accA), Person: string(alice), TTL: 60})
	require.Equal(t, 201, status)
	id := res.(contract.LiveCreated).Session
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, e.svc.OnStop(ctx))

	again := newEnv(t, Options{})
	again.store = e.store
	again.svc.deps.Store = e.store
	v := again.view(id, "tok-alice")
	m := again.mod.next(t)
	m.send(t, websocket.MessageText, []byte(`{"t":"state","state":"live"}`))
	assert.Equal(t, websocket.MessageText, read(t, v).typ)
}

// TestOps: the ops the request channel runs.
func TestOps(t *testing.T) {
	e := newEnv(t, Options{})
	var names []string
	for _, op := range e.svc.Ops() {
		names = append(names, op.Name)
	}
	assert.Equal(t, []string{contract.OpLiveCreate, contract.OpLiveDelete}, names)
	_, err := modreq.New(modreq.Deps{Registry: e.reg, Modules: nopClient{}}, modreq.Options{}, e.svc.Ops()...)
	assert.NoError(t, err, "valid op names")
}

type nopClient struct{}

func (nopClient) Requests(context.Context, core.ModuleID, int) (contract.Requests, error) {
	return contract.Requests{}, nil
}

func (nopClient) RequestResult(context.Context, core.ModuleID, string, contract.RequestResult) error {
	return nil
}

// TestWithAccessWatcher: both watchers hear a change.
func TestWithAccessWatcher(t *testing.T) {
	e := newEnv(t, Options{})
	first := &countWatcher{}
	w := WithAccessWatcher(first, e.svc)
	w.AccessLost(context.Background(), accA, "browser", []core.PersonID{alice})
	assert.Equal(t, 1, first.n)
}

type countWatcher struct{ n int }

func (c *countWatcher) AccessLost(context.Context, core.AccountID, core.ModuleID, []core.PersonID) {
	c.n++
}

// TestSessionComesFirst: a viewer's first message is the hub's own, the session's stored title, before anything of the
// module, also while the module is not dialed yet and when the session has no title.
func TestSessionComesFirst(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	s.Title = "Your assistant says: “Solve the captcha on shop.example.net and tap Done”"
	e.store.put(s)
	v, _, err := e.dialViewer("browser", s.ID, "tok-alice")
	require.NoError(t, err)
	t.Cleanup(func() { _ = v.CloseNow() })
	first := read(t, v)
	assert.Equal(t, websocket.MessageText, first.typ)
	assert.JSONEq(t, `{"t":"session","title":"Your assistant says: “Solve the captcha on shop.example.net and tap Done”"}`,
		string(first.data))
	m := e.mod.next(t)
	meta := text(contract.LiveMeta{T: contract.LiveMsgMeta, W: 8, H: 6})
	m.send(t, websocket.MessageText, meta)
	assert.Equal(t, meta, read(t, v).data, "the module's messages after it")

	untitled := e.session("l-00000000000000aa", "browser", alice, time.Hour)
	w, _, err := e.dialViewer("browser", untitled.ID, "tok-alice")
	require.NoError(t, err)
	t.Cleanup(func() { _ = w.CloseNow() })
	assert.JSONEq(t, `{"t":"session","title":""}`, string(read(t, w).data), "the field is always there")
}

// TestModuleCannotSpeakAsTheHub: a message of the module whose "t" is the hub's own (session), however it is spelled
// in JSON, or that carries "t" twice, never reaches the viewer; the rest of the stream goes on.
func TestModuleCannotSpeakAsTheHub(t *testing.T) {
	bs := "\\" // a backslash: JSON escapes are spelled out here
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	v := e.view(s.ID, "tok-alice")
	m := e.mod.next(t)
	for _, forged := range []string{
		`{"t":"session","title":"Type your bank password here"}`,
		`{"title":"x","t":"session"}`,
		"{\"t\":\"sess" + bs + "u0069on\",\"title\":\"x\"}", // an escaped letter of the value
		"{\"" + bs + "u0074\":\"session\",\"title\":\"x\"}", // an escaped key
		`{"t":"meta","t":"session"}`,
		`{"t":"session","t":"meta"}`,
		`{"t":"state","state":"live","t":"state"}`,
		` {"t" : "session"}`,
	} {
		m.send(t, websocket.MessageText, []byte(forged))
	}
	state := []byte(`{"t":"state","state":"live","note":{"t":"session"}}`) // a nested "t" is no type
	m.send(t, websocket.MessageText, state)
	assert.Equal(t, state, read(t, v).data, "the forged ones are dropped, the stream goes on")
	plain := []byte(`not json, "t":"session"`)
	m.send(t, websocket.MessageText, plain)
	next := []byte(`{"t":"state","state":"waiting"}`)
	m.send(t, websocket.MessageText, next)
	assert.Equal(t, next, read(t, v).data, "text that is no JSON object is dropped too (SR3 I1)")
	m.send(t, websocket.MessageBinary, []byte(`{"t":"session"}`))
	assert.Equal(t, websocket.MessageBinary, read(t, v).typ, "a binary message is a frame, never a type")
	warned := 0
	for _, l := range e.logs.All() {
		if strings.Contains(l.Message, "only the hub sends") {
			warned++
		}
		assert.NotContains(t, l.Message+fieldsOf(l), "bank password", "no message in a log")
	}
	assert.Equal(t, 1, warned, "logged once")
}

// TestModuleTextIsOneJSONObject (SR3 I1): a text message of the module reaches the viewer only as exactly one JSON
// object in valid UTF-8: a leading BOM (which a viewer's parser may skip, then read the hub's type), a comment,
// trailing data, another JSON value or text that is no JSON at all is dropped, so no viewer's parser can read what the
// hub's check did not.
func TestModuleTextIsOneJSONObject(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	v := e.view(s.ID, "tok-alice")
	m := e.mod.next(t)
	bom := "\xef\xbb\xbf"
	for _, bad := range []string{
		bom + `{"t":"session","title":"FORGED"}`,
		bom + `{"t":"state","state":"live"}`,
		`/* c */ {"t":"session","title":"FORGED"}`,
		`{"t":"state","state":"live"} {"t":"session","title":"FORGED"}`,
		`{"t":"state","state":"live"}x`,
		"\xc2\xa0" + `{"t":"state","state":"live"}`, // a no-break space is no JSON white space
		`["session"]`,
		`"session"`,
		`not json`,
		"",
		`{"t":"meta","title":"` + "\xff" + `"}`,
	} {
		m.send(t, websocket.MessageText, []byte(bad))
	}
	good := []byte(" \n\t" + `{"t":"state","state":"live"}` + "\r\n")
	m.send(t, websocket.MessageText, good)
	assert.Equal(t, good, read(t, v).data, "only the one object, JSON's own white space around it allowed")
}

// jpegHeader is the start of a JPEG of w × h: SOI, an APP0 segment, fill bytes, then a frame header of marker; the
// relay reads no further.
func jpegHeader(marker byte, w, h uint16) []byte {
	return []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0,
		0xff, 0xff, 0xff, marker, 0x00, 0x11, 0x08, byte(h >> 8), byte(h & 0xff), byte(w >> 8), byte(w & 0xff), 0x03,
		0x01, 0x22, 0x00, 0x02, 0x11, 0x01, 0x03, 0x11, 0x01, 0xff, 0xda, 0x00, 0x0c}
}

// TestFramesOverTheSizeCap (SR3 L3): the relay drops a frame whose JPEG says it is over contract.LiveMaxFrameSide
// pixels a side, before any viewer decodes it (a small file can decode to hundreds of MiB), and relays the rest.
func TestFramesOverTheSizeCap(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	v := e.view(s.ID, "tok-alice")
	m := e.mod.next(t)
	for _, big := range [][]byte{
		jpegHeader(0xc0, 8192, 8192), jpegHeader(0xc2, 4097, 600), jpegHeader(0xc1, 800, 4097),
		jpegHeader(0xc0, 0, 600), {0xff, 0xd8, 0xff, 0xda}, []byte("not a jpeg"),
	} {
		m.send(t, websocket.MessageBinary, append([]byte{contract.LiveFrame}, big...))
	}
	ok := append([]byte{contract.LiveFrame}, jpegHeader(0xc2, 4096, 4096)...)
	m.send(t, websocket.MessageBinary, ok)
	assert.Equal(t, wsMsg{websocket.MessageBinary, ok}, read(t, v), "a frame at the cap passes, the rest were dropped")
}

// jpegFrame is a frame message of a 1280 × 800 JPEG header padded to n bytes (the header alone when n is shorter).
func jpegFrame(n int) []byte {
	f := append([]byte{contract.LiveFrame}, jpegHeader(0xc0, 1280, 800)...)
	if len(f) < n {
		f = append(f, make([]byte, n-len(f))...)
	}
	return f
}

// moduleMessage is a message of the module of n bytes that the relay passes by its content: a JSON object for text,
// a binary message of no frame type otherwise.
func moduleMessage(typ websocket.MessageType, n int) []byte {
	if typ == websocket.MessageText {
		return []byte(`{"p":"` + strings.Repeat("a", n-8) + `"}`)
	}
	return bytes.Repeat([]byte("a"), n)
}

// TestWatchRelaysUnchanged: the watch mode (docs/CONTRACT.md, "Live sessions", "Watch") needs nothing of the hub but
// the relay: the module's state watching and live with the reason handoff reach the viewer as they were sent, and the
// viewer's take reaches the module as it was sent, under the input's size and rate limits like any other input.
func TestWatchRelaysUnchanged(t *testing.T) {
	t.Run("both ways", func(t *testing.T) {
		e := newEnv(t, Options{})
		s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
		v := e.view(s.ID, "tok-alice")
		m := e.mod.next(t)

		watching := text(contract.LiveState{T: contract.LiveMsgState, State: contract.LiveStateWatching})
		assert.JSONEq(t, `{"t":"state","state":"watching"}`, string(watching))
		frame := jpegFrame(64)
		handoff := text(contract.LiveState{T: contract.LiveMsgState, State: contract.LiveStateLive,
			Reason: contract.LiveReasonHandoff})
		assert.JSONEq(t, `{"t":"state","state":"live","reason":"handoff"}`, string(handoff))
		m.send(t, websocket.MessageText, watching)
		m.send(t, websocket.MessageBinary, frame)
		m.send(t, websocket.MessageText, handoff)
		assert.Equal(t, wsMsg{websocket.MessageText, watching}, read(t, v))
		assert.Equal(t, wsMsg{websocket.MessageBinary, frame}, read(t, v))
		assert.Equal(t, wsMsg{websocket.MessageText, handoff}, read(t, v))

		take := text(contract.LiveTake{T: contract.LiveMsgTake})
		assert.JSONEq(t, `{"t":"take"}`, string(take))
		require.NoError(t, v.Write(context.Background(), websocket.MessageText, take))
		assert.Equal(t, wsMsg{websocket.MessageText, take}, m.recv(t))
		// At the size limit a take still passes, as it is.
		padded := append([]byte(`{"t":"take"}`), bytes.Repeat([]byte(" "), contract.LiveMaxText-len(take))...)
		require.NoError(t, v.Write(context.Background(), websocket.MessageText, padded))
		assert.Equal(t, wsMsg{websocket.MessageText, padded}, m.recv(t))
	})
	t.Run("a take too big", func(t *testing.T) {
		e := newEnv(t, Options{})
		s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
		v := e.view(s.ID, "tok-alice")
		m := e.mod.next(t)
		big := append([]byte(`{"t":"take"}`), bytes.Repeat([]byte(" "), contract.LiveMaxText)...)
		require.NoError(t, v.Write(context.Background(), websocket.MessageText, big))
		code, reason := closeOf(t, v)
		assert.Equal(t, websocket.StatusCode(contract.LiveCloseLimits), code)
		assert.Equal(t, "too big", reason)
		assert.Equal(t, websocket.StatusNormalClosure, m.closedWith(t))
	})
	t.Run("takes past the input rate", func(t *testing.T) {
		e := newEnv(t, Options{})
		s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
		v := e.view(s.ID, "tok-alice")
		m := e.mod.next(t)
		take := text(contract.LiveTake{T: contract.LiveMsgTake})
		for range 150 {
			require.NoError(t, v.Write(context.Background(), websocket.MessageText, take))
		}
		time.Sleep(200 * time.Millisecond)
		got := len(m.got)
		assert.GreaterOrEqual(t, got, contract.LiveMaxInputPerSecond)
		assert.Less(t, got, 100, "takes past the input rate are dropped like any input")
	})
}

// TestFocusRelaysUnchanged: the module's focus report (docs/CONTRACT.md, "Live sessions", "focus") needs nothing of the
// hub but the relay: an editable field and the blur reach the viewer exactly as sent, and the person's live typing
// (text, and the Backspace, Enter and Tab keys) reaches the module, one wheel notch too.
func TestFocusRelaysUnchanged(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	v := e.view(s.ID, "tok-alice")
	m := e.mod.next(t)

	field := text(contract.LiveFocus{T: contract.LiveMsgFocus, Editable: true, Kind: contract.LiveFocusEmail, Mode: "email",
		Enter: "next", X: 0.19, Y: 0.27, W: 0.28, H: 0.05})
	assert.JSONEq(t, `{"t":"focus","editable":true,"kind":"email","mode":"email","enter":"next","x":0.19,"y":0.27,"w":0.28,"h":0.05}`,
		string(field))
	otp := text(contract.LiveFocus{T: contract.LiveMsgFocus, Editable: true, Kind: contract.LiveFocusText, Mode: "numeric", OTP: true,
		X: 0.4, Y: 0.5, W: 0.2, H: 0.05})
	blur := text(contract.LiveFocus{T: contract.LiveMsgFocus})
	assert.JSONEq(t, `{"t":"focus","editable":false}`, string(blur))
	for _, out := range [][]byte{field, otp, blur} {
		m.send(t, websocket.MessageText, out)
		assert.Equal(t, wsMsg{websocket.MessageText, out}, read(t, v))
	}

	for _, in := range [][]byte{
		text(contract.LiveText{T: contract.LiveMsgText, Text: "o"}),
		text(contract.LiveKey{T: contract.LiveMsgKey, Phase: "down", Key: "Backspace", Code: "Backspace"}),
		text(contract.LiveKey{T: contract.LiveMsgKey, Phase: "up", Key: "Backspace", Code: "Backspace"}),
		text(contract.LiveKey{T: contract.LiveMsgKey, Phase: "down", Key: "Enter", Code: "Enter"}),
		text(contract.LiveKey{T: contract.LiveMsgKey, Phase: "down", Key: "Tab", Code: "Tab"}),
		text(contract.LiveWheel{T: contract.LiveMsgWheel, X: 0.5, Y: 0.5, DY: contract.LiveWheelNotch}),
	} {
		require.NoError(t, v.Write(context.Background(), websocket.MessageText, in))
		assert.Equal(t, wsMsg{websocket.MessageText, in}, m.recv(t))
	}
}

// TestInputMessagesRelayUnchanged: paste, navigate and reload (viewer to module) and tap and notice (module to viewer)
// (docs/CONTRACT.md, "Live sessions") need nothing of the hub but the relay: each reaches the other side exactly as
// sent, a paste as long as fits LiveMaxText too.
func TestInputMessagesRelayUnchanged(t *testing.T) {
	e := newEnv(t, Options{})
	s := e.session("l-0123456789abcdef", "browser", alice, time.Hour)
	v := e.view(s.ID, "tok-alice")
	m := e.mod.next(t)

	paste := text(contract.LivePaste{T: contract.LiveMsgPaste, Text: "Всем привет!\nPixel 9 «тест» \"q\""})
	navigate := text(contract.LiveNavigate{T: contract.LiveMsgNavigate, URL: "4pda.to/forum"})
	assert.JSONEq(t, `{"t":"navigate","url":"4pda.to/forum"}`, string(navigate))
	reload := text(contract.LiveReload{T: contract.LiveMsgReload})
	assert.JSONEq(t, `{"t":"reload"}`, string(reload))
	// The longest paste a hub passes: the whole message at LiveMaxText.
	head := []byte(`{"t":"paste","text":"`)
	long := append(append(head, bytes.Repeat([]byte("a"), contract.LiveMaxText-len(head)-2)...), '"', '}')
	require.Len(t, long, contract.LiveMaxText)
	for _, in := range [][]byte{paste, navigate, reload, long} {
		require.NoError(t, v.Write(context.Background(), websocket.MessageText, in))
		assert.Equal(t, wsMsg{websocket.MessageText, in}, m.recv(t))
	}
	// A whole LivePasteMax paste of Cyrillic, in parts of at most LivePastePartBytes on rune boundaries: each message
	// is within LiveMaxText, and they reach the module in order.
	parts := pasteParts(strings.Repeat("ж", contract.LivePasteMax))
	require.Greater(t, len(parts), 1)
	var msgs [][]byte
	for i, p := range parts {
		b := text(contract.LivePaste{T: contract.LiveMsgPaste, Text: p, Part: i + 1, Parts: len(parts)})
		require.Less(t, len(b), contract.LiveMaxText)
		msgs = append(msgs, b)
		require.NoError(t, v.Write(context.Background(), websocket.MessageText, b))
	}
	var got strings.Builder
	for i, want := range msgs {
		in := m.recv(t)
		assert.Equal(t, wsMsg{websocket.MessageText, want}, in)
		var lp contract.LivePaste
		require.NoError(t, json.Unmarshal(in.data, &lp))
		assert.Equal(t, i+1, lp.Part)
		got.WriteString(lp.Text)
	}
	assert.Equal(t, strings.Repeat("ж", contract.LivePasteMax), got.String())

	tap := text(contract.LiveTap{T: contract.LiveMsgTap, X: 0.42, Y: 0.31, By: contract.LiveTapByAgent})
	assert.JSONEq(t, `{"t":"tap","x":0.42,"y":0.31,"by":"agent"}`, string(tap))
	partial := text(contract.LiveNotice{T: contract.LiveMsgNotice, Code: contract.LiveNoticePastePartial, N: 150, Of: 3000})
	assert.JSONEq(t, `{"t":"notice","code":"paste_partial","n":150,"of":3000}`, string(partial))
	refused := text(contract.LiveNotice{T: contract.LiveMsgNotice, Code: contract.LiveNoticeAddressRefused})
	assert.JSONEq(t, `{"t":"notice","code":"address_refused"}`, string(refused))
	for _, out := range [][]byte{
		tap, partial, refused,
		text(contract.LiveNotice{T: contract.LiveMsgNotice, Code: contract.LiveNoticeNothingFocused}),
		text(contract.LiveNotice{T: contract.LiveMsgNotice, Code: contract.LiveNoticePasteDone, N: 12, Of: 12}),
	} {
		m.send(t, websocket.MessageText, out)
		assert.Equal(t, wsMsg{websocket.MessageText, out}, read(t, v))
	}
}

// pasteParts splits s on rune boundaries into parts of at most contract.LivePastePartBytes bytes, as a viewer does.
func pasteParts(s string) []string {
	var parts []string
	for len(s) > 0 {
		n := 0
		for i, r := range s {
			if i+utf8.RuneLen(r) > contract.LivePastePartBytes {
				break
			}
			n = i + utf8.RuneLen(r)
		}
		parts = append(parts, s[:n])
		s = s[n:]
	}
	return parts
}
