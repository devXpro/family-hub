package live

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modreq"
	"github.com/devXpro/family-hub/pkg/contract"
)

const hubURL = "https://hub.example.com"

// The people of the tests: Alice and Bob in one family, Carol in another.
const (
	accA  core.AccountID = "acc_aaaaaaaaaaaaaaaa"
	accB  core.AccountID = "acc_bbbbbbbbbbbbbbbb"
	alice core.PersonID  = "per_aaaaaaaaaaaaaaaa"
	bob   core.PersonID  = "per_bbbbbbbbbbbbbbbb"
	carol core.PersonID  = "per_cccccccccccccccc"
)

// memStore is a Store in memory.
type memStore struct {
	mu   sync.Mutex
	rows map[string]Session
	fail error
}

func newMemStore() *memStore { return &memStore{rows: map[string]Session{}} }

func (m *memStore) InsertSession(_ context.Context, s Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	if _, ok := m.rows[s.ID]; ok {
		return core.ErrConflict
	}
	for _, x := range m.rows {
		if s.Request != "" && x.Module == s.Module && x.Request == s.Request {
			return core.ErrConflict
		}
	}
	m.rows[s.ID] = s
	return nil
}

func (m *memStore) FindSessionByRequest(_ context.Context, mod core.ModuleID, request string) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return Session{}, m.fail
	}
	for _, x := range m.rows {
		if request != "" && x.Module == mod && x.Request == request {
			return x, nil
		}
	}
	return Session{}, core.ErrNotFound
}

func (m *memStore) GetSession(_ context.Context, id string) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return Session{}, m.fail
	}
	s, ok := m.rows[id]
	if !ok {
		return Session{}, core.ErrNotFound
	}
	return s, nil
}

func (m *memStore) DeleteSession(_ context.Context, mod core.ModuleID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	if s, ok := m.rows[id]; ok && s.Module == mod {
		delete(m.rows, id)
	}
	return nil
}

func (m *memStore) CountSessions(_ context.Context, mod core.ModuleID, p core.PersonID, now time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return 0, m.fail
	}
	n := 0
	for _, s := range m.rows {
		if s.Module == mod && (p == "" || s.Person == p) && s.ExpiresAt.After(now) {
			n++
		}
	}
	return n, nil
}

func (m *memStore) DeletePersonSessions(_ context.Context, a core.AccountID, p core.PersonID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, s := range m.rows {
		if s.Account == a && s.Person == p {
			delete(m.rows, id)
		}
	}
	return nil
}

func (m *memStore) put(s Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[s.ID] = s
}

func (m *memStore) has(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[id]
	return ok
}

// fakeRegistry: modules by id, switches by account, the people left out per module.
type fakeRegistry struct {
	mu      sync.Mutex
	mods    map[core.ModuleID]core.Module
	on      map[core.AccountID]map[core.ModuleID]bool
	leftOut map[core.ModuleID]map[core.PersonID]bool
	fail    error
}

func (f *fakeRegistry) Get(_ context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return core.Module{}, contract.Manifest{}, f.fail
	}
	m, ok := f.mods[id]
	if !ok {
		return core.Module{}, contract.Manifest{}, core.ErrNotFound
	}
	return m, contract.Manifest{ID: string(id), Requests: true}, nil
}

func (f *fakeRegistry) List(context.Context) ([]core.Module, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []core.Module
	for _, m := range f.mods {
		out = append(out, m)
	}
	return out, nil
}

func (f *fakeRegistry) Enabled(_ context.Context, a core.AccountID, m core.ModuleID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.on[a][m], nil
}

func (f *fakeRegistry) Allowed(_ context.Context, p core.Person, m core.ModuleID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.leftOut[m][p.ID], nil
}

func (f *fakeRegistry) May(ctx context.Context, p core.Person, m core.ModuleID) (bool, error) {
	f.mu.Lock()
	fail := f.fail
	f.mu.Unlock()
	if fail != nil {
		return false, fail
	}
	on, _ := f.Enabled(ctx, p.AccountID, m)
	ok, _ := f.Allowed(ctx, p, m)
	return on && ok, nil
}

func (f *fakeRegistry) set(fn func(f *fakeRegistry)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

// fakePeople holds the people.
type fakePeople struct {
	mu     sync.Mutex
	people map[core.PersonID]core.Person
}

func (f *fakePeople) Get(_ context.Context, id core.PersonID) (core.Person, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.people[id]
	if !ok {
		return core.Person{}, core.ErrNotFound
	}
	return p, nil
}

// fakeSessions takes "Authorization: Session <token>"; a token not in the map is no session.
type fakeSessions struct {
	mu     sync.Mutex
	tokens map[string]core.PersonID
	people *fakePeople
	calls  atomic.Int32
}

func (f *fakeSessions) Viewer(r *http.Request) (core.Viewer, error) {
	f.calls.Add(1)
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Session ")
	f.mu.Lock()
	p, known := f.tokens[tok]
	f.mu.Unlock()
	if !ok || !known {
		return core.Viewer{}, core.ErrNoSession
	}
	person, err := f.people.Get(r.Context(), p)
	if err != nil {
		return core.Viewer{}, core.ErrNoSession
	}
	return core.Viewer{Person: person, Account: core.Account{ID: person.AccountID, Name: "Family"}}, nil
}

func (f *fakeSessions) RequireViewer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := f.Viewer(r)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"no_session","message":"sign in"}`))
			return
		}
		next.ServeHTTP(w, r.WithContext(core.WithViewer(r.Context(), v)))
	})
}

func (f *fakeSessions) RequireStepUp(next http.Handler) http.Handler { return next }
func (f *fakeSessions) SameOrigin(next http.Handler) http.Handler    { return next }

func (f *fakeSessions) revoke(tok string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.tokens, tok)
}

// fakeModule is a module's live WebSocket: every connection it accepts goes to conns.
type fakeModule struct {
	t      *testing.T
	srv    *httptest.Server
	conns  chan *modConn
	status atomic.Int32 // an HTTP status to answer instead of upgrading
}

// modConn is one connection of the hub to the module.
type modConn struct {
	c       *websocket.Conn
	session string
	got     chan wsMsg
	closed  chan websocket.StatusCode // the close status the module saw (-1: the connection just dropped)
}

type wsMsg struct {
	typ  websocket.MessageType
	data []byte
}

func newFakeModule(t *testing.T) *fakeModule {
	t.Helper()
	m := &fakeModule{t: t, conns: make(chan *modConn, 16)}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, ok := strings.CutPrefix(r.URL.Path, "/hub/v1/live/")
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if code := m.status.Load(); code != 0 {
			w.WriteHeader(int(code))
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		c.SetReadLimit(-1)
		mc := &modConn{c: c, session: session, got: make(chan wsMsg, 1024), closed: make(chan websocket.StatusCode, 1)}
		m.conns <- mc
		for {
			typ, data, err := c.Read(context.Background())
			if err != nil {
				code := websocket.CloseStatus(err)
				mc.closed <- code
				return
			}
			mc.got <- wsMsg{typ, data}
		}
	}))
	t.Cleanup(m.srv.Close)
	return m
}

// next is the next connection of the hub.
func (m *fakeModule) next(t *testing.T) *modConn {
	t.Helper()
	select {
	case c := <-m.conns:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("the hub never connected to the module")
		return nil
	}
}

func (c *modConn) send(t *testing.T, typ websocket.MessageType, data []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, c.c.Write(ctx, typ, data))
}

func (c *modConn) recv(t *testing.T) wsMsg {
	t.Helper()
	select {
	case m := <-c.got:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("the module got nothing")
		return wsMsg{}
	}
}

func (c *modConn) closedWith(t *testing.T) websocket.StatusCode {
	t.Helper()
	select {
	case code := <-c.closed:
		return code
	case <-time.After(15 * time.Second):
		t.Fatal("the module's connection never closed")
		return 0
	}
}

// dialer dials the fake module straight, without an identity (internal/gateway's DialLive has its own tests).
type dialer struct {
	url   string
	fail  atomic.Pointer[error]
	calls atomic.Int32
}

func (d *dialer) DialLive(ctx context.Context, m core.ModuleID, _ core.Viewer, session string) (*websocket.Conn,
	error) {
	d.calls.Add(1)
	if e := d.fail.Load(); e != nil {
		return nil, *e
	}
	c, h, err := dial(ctx, d.url+contract.LivePath(session), nil)
	if err != nil {
		if h.status == http.StatusNotFound {
			return nil, &gateway.UpstreamError{Module: m, Status: 404, Err: gateway.ErrLiveUnknown}
		}
		return nil, &gateway.UpstreamError{Module: m, Err: err}
	}
	return c, nil
}

// handshake is what a dial got back: the status and the header of the handshake's answer.
type handshake struct {
	status int
	header http.Header
}

// dial is websocket.Dial that answers the handshake's status and header instead of its response.
func dial(ctx context.Context, u string, o *websocket.DialOptions) (*websocket.Conn, handshake, error) {
	c, resp, err := websocket.Dial(ctx, u, o)
	var h handshake
	if resp != nil {
		h = handshake{status: resp.StatusCode, header: resp.Header}
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	return c, h, err
}

// env is a live service behind the hub's real HTTP engine (internal/httpx: its middlewares included), with a fake
// module, registry, people and sign-ins.
type env struct {
	t      *testing.T
	store  *memStore
	reg    *fakeRegistry
	people *fakePeople
	sess   *fakeSessions
	mod    *fakeModule
	dial   *dialer
	svc    *Service
	srv    *httptest.Server
	logs   *observer.ObservedLogs
}

func newEnv(t *testing.T, o Options) *env {
	t.Helper()
	e := &env{t: t, store: newMemStore()}
	e.mod = newFakeModule(t)
	e.dial = &dialer{url: e.mod.srv.URL}
	e.reg = &fakeRegistry{
		mods: map[core.ModuleID]core.Module{
			"browser": {ID: "browser", State: core.ModuleRunning, Visibility: core.Visibility{All: true}},
			"camera":  {ID: "camera", State: core.ModuleRunning, Visibility: core.Visibility{All: true}},
			"stopped": {ID: "stopped", State: core.ModuleStopped, Visibility: core.Visibility{All: true}},
		},
		on: map[core.AccountID]map[core.ModuleID]bool{
			accA: {"browser": true, "camera": true, "stopped": true},
			accB: {"browser": true},
		},
		leftOut: map[core.ModuleID]map[core.PersonID]bool{},
	}
	disabled := time.Now().Add(-time.Hour)
	e.people = &fakePeople{people: map[core.PersonID]core.Person{
		alice:                  {ID: alice, AccountID: accA, Name: "Alice", Role: core.RoleOwner},
		bob:                    {ID: bob, AccountID: accA, Name: "Bob", Role: core.RoleMember},
		carol:                  {ID: carol, AccountID: accB, Name: "Carol", Role: core.RoleOwner},
		"per_dddddddddddddddd": {ID: "per_dddddddddddddddd", AccountID: accA, Name: "Gone", DisabledAt: &disabled},
	}}
	e.sess = &fakeSessions{people: e.people, tokens: map[string]core.PersonID{
		"tok-alice": alice, "tok-alice-2": alice, "tok-bob": bob, "tok-carol": carol}}
	obs, logs := observer.New(zapcore.DebugLevel)
	e.logs = logs
	e.svc = New(Deps{Store: e.store, Registry: e.reg, People: e.people, Sessions: e.sess, Dialer: e.dial,
		Site: core.Site{PublicURL: hubURL, RPID: "hub.example.com", ClientIP: core.ClientIPRemote},
		Log:  zap.New(obs)}, o)
	e.svc.connects.burst = 1000 // TestViewerRefusedBeforeTheUpgrade checks the real limit
	engine := httpx.NewEngine([]core.RouteRegistrar{e.svc}, core.Site{PublicURL: hubURL, ClientIP: core.ClientIPRemote},
		httpx.Config{}, nil, zap.New(obs))
	e.srv = httptest.NewServer(engine)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = e.svc.OnStop(ctx)
		e.srv.Close()
	})
	return e
}

// session stores a session of module m for person p (of p's account) that lives d.
func (e *env) session(id string, m core.ModuleID, p core.PersonID, d time.Duration) Session {
	person, err := e.people.Get(context.Background(), p)
	require.NoError(e.t, err)
	s := Session{ID: id, Module: m, Account: person.AccountID, Person: p, CreatedAt: time.Now().UTC(),
		ExpiresAt: time.Now().UTC().Add(d)}
	e.store.put(s)
	return s
}

// dialViewer opens the viewer's WebSocket of module m and session id with token (none: no sign-in) and extra headers.
func (e *env) dialViewer(m core.ModuleID, id, token string, extra ...string) (*websocket.Conn, handshake, error) {
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Session "+token)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		h.Set(extra[i], extra[i+1])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, got, err := dial(ctx, e.srv.URL+"/api/account/modules/"+string(m)+"/live/"+id,
		&websocket.DialOptions{HTTPHeader: h})
	if c != nil {
		c.SetReadLimit(-1)
	}
	return c, got, err
}

// view opens a viewer of the browser module that must connect, and reads the hub's own first message, the session's
// (contract.LiveSessionInfo).
func (e *env) view(id, token string, extra ...string) *websocket.Conn {
	e.t.Helper()
	c, _, err := e.dialViewer("browser", id, token, extra...)
	require.NoError(e.t, err)
	e.t.Cleanup(func() { _ = c.CloseNow() })
	first := read(e.t, c)
	require.Equal(e.t, websocket.MessageText, first.typ)
	var info contract.LiveSessionInfo
	require.NoError(e.t, json.Unmarshal(first.data, &info), "%s", first.data)
	require.Equal(e.t, contract.LiveMsgSession, info.T, "the hub's message comes first")
	return c
}

// read reads the viewer's next message.
func read(t *testing.T, c *websocket.Conn) wsMsg {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	typ, data, err := c.Read(ctx)
	require.NoError(t, err)
	return wsMsg{typ, data}
}

// closeOf reads the viewer until its connection ends and returns the close code and reason.
func closeOf(t *testing.T, c *websocket.Conn) (websocket.StatusCode, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for {
		_, _, err := c.Read(ctx)
		if err == nil {
			continue
		}
		var ce websocket.CloseError
		if errors.As(err, &ce) {
			return ce.Code, ce.Reason
		}
		require.NoError(t, ctx.Err(), "the viewer was never closed")
		return -1, err.Error()
	}
}

// create runs live.create for module m with args.
func (e *env) create(m core.ModuleID, args any) (int, string, any) {
	raw, err := json.Marshal(args)
	require.NoError(e.t, err)
	return e.svc.create(context.Background(), modreq.Ref{ID: m}, raw)
}

func text(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
