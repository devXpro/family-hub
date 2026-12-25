// Package live is the hub's relay of live sessions (docs/CONTRACT.md, "Live sessions"; docs/SECURITY.md, "Live
// sessions"). A module streams a screen to one person's viewer and gets that person's input back:
//   - the module asks for a session over the request channel (ops live.create and live.delete, registered on
//     internal/modreq); the session is bound to one person of one account and stored (Store), so a restart of the hub
//     within its life loses nothing;
//   - the person's viewer opens GET /api/account/modules/{id}/live/{session} with a WebSocket upgrade, signed in as
//     for any account route (a browser's cookie, or the app's session header), from the hub's own origin;
//   - the hub checks the session, the person and their access, then opens a WebSocket to the module's
//     GET /hub/v1/live/{session} with the viewer's identity (scope live) and relays every message both ways,
//     unchanged, within the limits of package contract (live.go). It closes the viewer with the contract's codes.
//
// One viewer per session: a new one replaces the old (4002). The person's access is checked again every
// Options.AccessRecheck and when the owner leaves people out of the module (AccessLost): when it ends, the viewer is
// closed (4003). Logs hold ids, counts and close codes, never a frame or a message.
package live

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/websocket"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modreq"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Session is a live session: one module's, for one person of one account, until ExpiresAt.
type Session struct {
	ID      string
	Module  core.ModuleID
	Account core.AccountID
	Person  core.PersonID
	Title   string
	// Request is the id of the module's request that made it (modreq.RequestID): the same request again answers this
	// session, never a second one. Empty for a session made outside a request.
	Request   string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Store keeps the sessions; internal/store implements it (the live_sessions collection, whose documents expire at
// ExpiresAt).
type Store interface {
	// InsertSession stores s; core.ErrConflict when its id is taken.
	InsertSession(ctx context.Context, s Session) error
	// GetSession returns session id, or core.ErrNotFound. A session past its ExpiresAt may still be found for a
	// while (documents expire in the background): the caller checks ExpiresAt.
	GetSession(ctx context.Context, id string) (Session, error)
	// FindSessionByRequest returns the session module m made for its request id, or core.ErrNotFound. A module's
	// request id names at most one session (InsertSession answers core.ErrConflict for a second one).
	FindSessionByRequest(ctx context.Context, m core.ModuleID, request string) (Session, error)
	// DeleteSession deletes session id if it is module m's; none is no error.
	DeleteSession(ctx context.Context, m core.ModuleID, id string) error
	// CountSessions counts the sessions of module m that are open at now: of person p, or of everyone when p is "".
	CountSessions(ctx context.Context, m core.ModuleID, p core.PersonID, now time.Time) (int, error)
	// DeletePersonSessions deletes every session of person p of account a.
	DeletePersonSessions(ctx context.Context, a core.AccountID, p core.PersonID) error
}

// People finds a person; core.PersonStore implements it.
type People interface {
	Get(ctx context.Context, id core.PersonID) (core.Person, error)
}

// Dialer opens the WebSocket of a live session to its module for its viewer; internal/gateway's Caller implements it.
type Dialer interface {
	DialLive(ctx context.Context, m core.ModuleID, v core.Viewer, session string) (*websocket.Conn, error)
}

// Options tune the relay. The zero value is the production setting.
type Options struct {
	AccessRecheck time.Duration    // how often a viewer's access is checked again; 0 means a minute
	Idle          time.Duration    // no frame and no input this long closes the viewer; 0 means contract.LiveIdleSeconds
	Ping          time.Duration    // how often the viewer is pinged; 0 means contract.LivePingSeconds
	Tick          time.Duration    // how often a relay looks at its idle time; 0 means a second
	WriteTimeout  time.Duration    // one message's write to either side; 0 means 10 s
	ReplaceWait   time.Duration    // how long a new viewer waits for the old one to close; 0 means 10 s
	Now           func() time.Time // nil: the system clock
}

func (o Options) withDefaults() Options {
	o.AccessRecheck = cmp.Or(o.AccessRecheck, time.Minute)
	o.Idle = cmp.Or(o.Idle, contract.LiveIdleSeconds*time.Second)
	o.Ping = cmp.Or(o.Ping, contract.LivePingSeconds*time.Second)
	o.Tick = cmp.Or(o.Tick, time.Second)
	o.WriteTimeout = cmp.Or(o.WriteTimeout, 10*time.Second)
	o.ReplaceWait = cmp.Or(o.ReplaceWait, 10*time.Second)
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// Deps are what the service needs.
type Deps struct {
	Store    Store
	Registry core.ModuleRegistry
	People   People
	Sessions core.Sessions
	Dialer   Dialer
	Site     core.Site
	Log      *zap.Logger // nil discards
}

// Service is the relay and the live ops; it is safe for concurrent use.
type Service struct {
	deps     Deps
	opts     Options
	log      *zap.Logger
	connects *connectLimit

	createMu sync.Mutex                    // guards creates
	creates  map[core.ModuleID]*sync.Mutex // per module: counting its open sessions and storing a new one is one step

	mu      sync.Mutex
	relays  map[string]*relay // by session id: the one viewer of each session
	stopped bool              // OnStop ran: no viewer is let in
	// ended are the sessions their modules ended, by id, until their ExpiresAt: a viewer of its own one that comes
	// after is told it ended (contract.LiveCloseEnded), not that there is no such session. Memory only.
	ended map[string]Session

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

var _ core.RouteRegistrar = (*Service)(nil)

// New returns a Service.
func New(d Deps, o Options) *Service {
	if d.Log == nil {
		d.Log = zap.NewNop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{deps: d, opts: o.withDefaults(), log: d.Log, connects: newConnectLimit(),
		creates: map[core.ModuleID]*sync.Mutex{}, relays: map[string]*relay{}, ended: map[string]Session{}, ctx: ctx,
		cancel: cancel}
}

// OnStop closes every viewer and its module connection (1001 going away) and waits for them: the HTTP server's
// shutdown does not know of the connections it handed over.
func (s *Service) OnStop(ctx context.Context) error {
	s.mu.Lock()
	s.stopped = true
	s.mu.Unlock()
	s.cancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) now() time.Time { return s.opts.Now().UTC() }

// Ops are the live ops of the request channel, contract.OpLiveCreate and contract.OpLiveDelete.
func (s *Service) Ops() []modreq.Op {
	return []modreq.Op{
		{Name: contract.OpLiveCreate, Handler: s.create},
		{Name: contract.OpLiveDelete, Handler: s.delete},
	}
}

// The forms of the ids the hub gives accounts and people (core.NewID).
var (
	accountPattern = regexp.MustCompile(`^` + core.PrefixAccount + `_[a-z2-7]{16}$`)
	personPattern  = regexp.MustCompile(`^` + core.PrefixPerson + `_[a-z2-7]{16}$`)
)

// create is contract.OpLiveCreate for module m: a session for one person of one account who may use the module, at
// most contract.LivePerPerson of them per person and contract.LivePerModule per module. It is idempotent by the
// request's id: the same request again (handed out again after a restart of the hub, whose own memory of ids is gone)
// answers the session it made, as it was, never a second one; a request id the module used for another account or
// person is 400 invalid.
func (s *Service) create(ctx context.Context, m modreq.Ref, args json.RawMessage) (int, string, any) {
	var a contract.LiveCreate
	if args == nil || json.Unmarshal(args, &a) != nil {
		return 400, contract.LiveErrInvalid, nil
	}
	title, ok := cleanTitle(a.Title)
	if !ok || !accountPattern.MatchString(a.Account) || !personPattern.MatchString(a.Person) || a.TTL < 0 ||
		a.TTL > contract.LiveMaxTTL {
		return 400, contract.LiveErrInvalid, nil
	}
	ttl := time.Duration(cmp.Or(a.TTL, contract.LiveDefaultTTL)) * time.Second
	account, person := core.AccountID(a.Account), core.PersonID(a.Person)
	log := s.log.With(zap.String("module", string(m.ID)), zap.String("account", a.Account),
		zap.String("person", a.Person))

	now := s.now()
	p, err := s.deps.People.Get(ctx, person)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return 403, contract.LiveErrNoAccess, nil
	case err != nil:
		log.Warn("live: cannot read the person of a new session", zap.Error(err))
		return 503, contract.LiveErrUnavailable, nil
	case p.AccountID != account || !p.Active(now):
		return 403, contract.LiveErrNoAccess, nil
	}
	may, err := s.deps.Registry.May(ctx, p, m.ID)
	switch {
	case err != nil:
		log.Warn("live: cannot read the person's access to the module", zap.Error(err))
		return 503, contract.LiveErrUnavailable, nil
	case !may:
		return 403, contract.LiveErrNoAccess, nil
	}

	lock := s.createLock(m.ID)
	lock.Lock()
	defer lock.Unlock()
	request := modreq.RequestID(ctx)
	if request != "" {
		status, code, res, done := s.again(ctx, m.ID, request, account, person, log)
		if done {
			return status, code, res
		}
	}
	for _, c := range []struct {
		person core.PersonID
		limit  int
	}{{person, contract.LivePerPerson}, {"", contract.LivePerModule}} {
		n, err := s.deps.Store.CountSessions(ctx, m.ID, c.person, now)
		if err != nil {
			log.Warn("live: cannot count the open sessions", zap.Error(err))
			return 503, contract.LiveErrUnavailable, nil
		}
		if n >= c.limit {
			log.Info("live: refused a session: too many open", zap.Int("limit", c.limit))
			return 429, contract.LiveErrTooMany, contract.LiveLimit{Limit: c.limit}
		}
	}
	sess := Session{Module: m.ID, Account: account, Person: person, Title: title, Request: request, CreatedAt: now,
		ExpiresAt: now.Add(ttl).Truncate(time.Second)}
	for range 3 {
		sess.ID = newSessionID()
		err = s.deps.Store.InsertSession(ctx, sess)
		if !errors.Is(err, core.ErrConflict) {
			break
		}
		if request != "" { // the request's session, stored meanwhile; else the id was taken: another one
			if status, code, res, done := s.again(ctx, m.ID, request, account, person, log); done {
				return status, code, res
			}
		}
	}
	if err != nil {
		log.Warn("live: cannot store a session", zap.Error(err))
		return 503, contract.LiveErrUnavailable, nil
	}
	log.Info("live: a session started", zap.String("session", sess.ID), zap.Duration("ttl", ttl))
	return 201, "", createdOf(sess)
}

// createLock is module m's lock of creates: one module's creates never wait for another's (its limits are its own).
func (s *Service) createLock(m core.ModuleID) *sync.Mutex {
	s.createMu.Lock()
	defer s.createMu.Unlock()
	l := s.creates[m]
	if l == nil {
		l = &sync.Mutex{}
		s.creates[m] = l
	}
	return l
}

// again answers a request of module m that made a session before (done), or says there is none: that session as it
// was (201, even past its end), or 400 invalid when the module used the request id for another account or person.
func (s *Service) again(ctx context.Context, m core.ModuleID, request string, a core.AccountID, p core.PersonID,
	log *zap.Logger) (status int, code string, res any, done bool) {
	old, err := s.deps.Store.FindSessionByRequest(ctx, m, request)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return 0, "", nil, false
	case err != nil:
		log.Warn("live: cannot look a request's session up", zap.Error(err))
		return 503, contract.LiveErrUnavailable, nil, true
	case old.Account != a || old.Person != p:
		log.Warn("live: the module used a request id for another session", zap.String("request", request))
		return 400, contract.LiveErrInvalid, nil, true
	}
	log.Info("live: a request came again; it gets its session again", zap.String("session", old.ID),
		zap.String("request", request))
	return 201, "", createdOf(old), true
}

// createdOf is the result of contract.OpLiveCreate for session x.
func createdOf(x Session) contract.LiveCreated {
	return contract.LiveCreated{Session: x.ID, ExpiresAt: x.ExpiresAt.UTC().Format(time.RFC3339),
		Path: contract.LiveViewerPath(string(x.Module), x.ID)}
}

// delete is contract.OpLiveDelete for module m: the session ends and its viewer, if any, is closed with
// contract.LiveCloseEnded. A session that is unknown, over or another module's is 204 too, and stays as it is.
func (s *Service) delete(ctx context.Context, m modreq.Ref, args json.RawMessage) (int, string, any) {
	var a contract.LiveDelete
	if args == nil || json.Unmarshal(args, &a) != nil || !contract.LiveSessionPattern.MatchString(a.Session) {
		return 400, contract.LiveErrInvalid, nil
	}
	// Read first, to tell a late viewer of the person's own session that it ended; a failed read only loses that.
	sess, readErr := s.deps.Store.GetSession(ctx, a.Session)
	if err := s.deps.Store.DeleteSession(ctx, m.ID, a.Session); err != nil {
		s.log.Warn("live: cannot delete a session", zap.String("module", string(m.ID)),
			zap.String("session", a.Session), zap.Error(err))
		return 503, contract.LiveErrUnavailable, nil
	}
	if readErr == nil && sess.Module == m.ID {
		s.noteEnded(sess)
	}
	n := s.endWhere(func(r *relay) bool { return r.sess.ID == a.Session && r.sess.Module == m.ID }, endedByModule)
	s.log.Info("live: a session ended by its module", zap.String("module", string(m.ID)),
		zap.String("session", a.Session), zap.Int("viewers", n))
	return 204, "", nil
}

// maxEnded is how many ended sessions the hub remembers at most: past it, a late viewer gets
// contract.LiveCloseUnknown as before.
const maxEnded = 4096

// noteEnded remembers x, ended by its module, until its ExpiresAt; those past theirs go first.
func (s *Service) noteEnded(x Session) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.ended) >= maxEnded {
		for id, e := range s.ended {
			if !now.Before(e.ExpiresAt) {
				delete(s.ended, id)
			}
		}
	}
	if len(s.ended) < maxEnded && now.Before(x.ExpiresAt) {
		s.ended[x.ID] = x
	}
}

// endedFor reports whether session id is one its module ended, of module m and viewer v, within its time.
func (s *Service) endedFor(id string, m core.ModuleID, v core.Viewer) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.ended[id]
	return ok && e.Module == m && e.Account == v.Account.ID && e.Person == v.Person.ID && s.now().Before(e.ExpiresAt)
}

// AccessLost implements core.AccessWatcher: people of account a may no longer use module m, so their viewers of m
// are closed with contract.LiveCloseAccess.
func (s *Service) AccessLost(_ context.Context, a core.AccountID, m core.ModuleID, people []core.PersonID) {
	n := s.endWhere(func(r *relay) bool {
		return r.sess.Account == a && r.sess.Module == m && slices.Contains(people, r.sess.Person)
	}, accessEnded)
	if n > 0 {
		s.log.Info("live: closed the viewers of people left out of a module", zap.String("module", string(m)),
			zap.Int("viewers", n))
	}
}

// ErasePerson is the hub's own part of a person's erase (internal/people's HubEraser): their sessions are deleted and
// their viewers closed with contract.LiveCloseAccess. It may run again.
func (s *Service) ErasePerson(ctx context.Context, a core.AccountID, p core.PersonID) error {
	s.endWhere(func(r *relay) bool { return r.sess.Account == a && r.sess.Person == p }, accessEnded)
	return s.deps.Store.DeletePersonSessions(ctx, a, p)
}

// endWhere ends every relay match picks with why and returns how many.
func (s *Service) endWhere(match func(*relay) bool, why ending) int {
	s.mu.Lock()
	var hit []*relay
	for _, r := range s.relays {
		if match(r) {
			hit = append(hit, r)
		}
	}
	s.mu.Unlock()
	for _, r := range hit {
		r.end(why)
	}
	return len(hit)
}

// newSessionID returns "l-" and 16 random hex digits (contract.LiveSessionPattern).
func newSessionID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error since Go 1.24
	return "l-" + hex.EncodeToString(b)
}

// cleanTitle is s without control and format characters (a line break becomes a space), trimmed; ok is false when s
// is not UTF-8 or longer than contract.LiveMaxTitle characters.
func cleanTitle(s string) (string, bool) {
	if !utf8.ValidString(s) {
		return "", false
	}
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == ' ' || r == ' ':
			return ' '
		case r == '‌' || r == '‍':
			return r
		case unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s))
	return s, utf8.RuneCountInString(s) <= contract.LiveMaxTitle
}

// watchers is two access watchers in one.
type watchers []core.AccessWatcher

func (w watchers) AccessLost(ctx context.Context, a core.AccountID, m core.ModuleID, people []core.PersonID) {
	for _, x := range w {
		x.AccessLost(ctx, a, m, people)
	}
}

// WithAccessWatcher is w, the graph's access watcher (the notification service's), that also tells s. Decorate the
// graph's core.AccessWatcher with it at the root, so that the admin API's change of access reaches both.
func WithAccessWatcher(w core.AccessWatcher, s *Service) core.AccessWatcher { return watchers{w, s} }
