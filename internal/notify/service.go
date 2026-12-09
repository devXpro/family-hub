// Package notify is the hub's notification service (docs/PUSH.md, docs/CONTRACT.md "Notifications"): it pulls the
// outboxes of the modules that declare notify, checks every item, seals it for each device of the person and sends it
// through the push relay, keeps the state of calls and answers the public call API, and reports one result per item
// to its module. It also serves the people's device and switch API (/api/me/devices, /api/me/notify) and the devices'
// own token updates.
//
// Logs hold ids only: never a title, a text, a token, a key, a secret or a capability.
package notify

import (
	"cmp"
	"context"
	"errors"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Relay sends one push through the push relay: the answer is Apple's (pushrelay.Answer), an error is the relay's
// refusal or no answer at all. The hub's client is internal/pushrelay's; tests use a fake. A refusal error that
// implements RelayRefusal is told apart by its code; any other error counts as an unreachable relay.
type Relay interface {
	Send(ctx context.Context, req pushrelay.SendRequest) (pushrelay.Answer, error)
}

// RelayRefusal is how a Relay's error carries the relay's own refusal (pushrelay.Refusal): its code (one of
// pushrelay's Refused* codes) and the Retry-After of a 429 (zero when there was none).
type RelayRefusal interface {
	error
	RefusalCode() string
	RetryAfterHint() time.Duration
}

// ModuleClient makes the hub's signed calls of the notification contract to a module (internal/gateway's Caller).
type ModuleClient interface {
	// Outbox is GET /hub/v1/outbox?wait=<wait> with scope outbox.
	Outbox(ctx context.Context, m core.ModuleID, wait int) (contract.Outbox, error)
	// OutboxAck is POST /hub/v1/outbox/ack with scope outbox.
	OutboxAck(ctx context.Context, m core.ModuleID, ids []string) error
	// NotifyResult is POST /hub/v1/notify/result with scope notify, for person p of account a.
	NotifyResult(ctx context.Context, m core.ModuleID, a core.AccountID, p core.PersonID, r contract.NotifyResult) error
}

// CredentialOf returns the credential id of the passkey the viewer's session signed in with, or nil when the session
// does not say (gatekeeper releases before core.Session carries it). A device remembers it, and is dropped once that
// passkey is gone.
type CredentialOf func(core.Viewer) []byte

// Options tune the service. The zero value is the production setting.
type Options struct {
	Now           func() time.Time // nil: the system clock
	DispatchEvery time.Duration    // how often due items are looked for; 0 means 1 s
	ResultsEvery  time.Duration    // how often due results are looked for; 0 means 2 s
	SyncEvery     time.Duration    // how often the outbox loops follow the registry; 0 means 5 s
	SweepEvery    time.Duration    // how often capabilities, limits and removed modules are cleaned; 0 means 1 min
	Workers       int              // items delivered at once; 0 means 8
	OutboxWait    int              // the wait of GET /hub/v1/outbox; 0 means contract.OutboxMaxWait
}

func (o Options) withDefaults() Options {
	o.DispatchEvery = cmp.Or(o.DispatchEvery, time.Second)
	o.ResultsEvery = cmp.Or(o.ResultsEvery, 2*time.Second)
	o.SyncEvery = cmp.Or(o.SyncEvery, 5*time.Second)
	o.SweepEvery = cmp.Or(o.SweepEvery, time.Minute)
	o.Workers = cmp.Or(o.Workers, 8)
	o.OutboxWait = cmp.Or(o.OutboxWait, contract.OutboxMaxWait)
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

// Deps are what the service needs.
type Deps struct {
	Config   Config
	Site     core.Site
	Store    Store
	Hub      core.Store // people and passkeys
	Registry core.ModuleRegistry
	Modules  ModuleClient
	Relay    Relay // nil with pushes on: every send fails as unreachable, and that is logged
	Key      RelayKey
	Sessions core.Sessions
	// Credential gives the passkey of the viewer's session; nil gives none.
	Credential CredentialOf
	Log        *zap.Logger
}

// Service is the notification service; it is safe for concurrent use.
type Service struct {
	Deps
	opts   Options
	log    *zap.Logger
	capKey []byte

	limits *windows
	tests  *windows
	public *publicLimits

	pauseMu     sync.Mutex
	pausedUntil time.Time // the relay refused the hub's pushes (pushrelay.RefusedKey): nothing is sent until then

	wake    chan struct{}
	results chan struct{}

	flightMu sync.Mutex
	inFlight map[string]bool
	workers  chan struct{} // a slot per delivery in flight

	loopMu sync.Mutex
	loops  map[core.ModuleID]*outboxLoop

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New returns a Service.
func New(d Deps, o Options) *Service {
	if d.Log == nil {
		d.Log = zap.NewNop()
	}
	if d.Credential == nil {
		d.Credential = func(core.Viewer) []byte { return nil }
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{Deps: d, opts: o.withDefaults(), log: d.Log, limits: newWindows(), tests: newWindows(),
		public: newPublicLimits(), wake: make(chan struct{}, 1), results: make(chan struct{}, 1),
		inFlight: map[string]bool{}, workers: make(chan struct{}, o.withDefaults().Workers), loops: map[core.ModuleID]*outboxLoop{}, ctx: ctx, cancel: cancel}
	if d.Key.Private != nil {
		s.capKey = d.Key.CapKey()
	}
	return s
}

// now is the service's clock in UTC, at the millisecond the store keeps.
func (s *Service) now() time.Time { return s.opts.Now().UTC().Truncate(time.Millisecond) }

// OnStart runs the background work: the dispatcher of due items, the results, the outbox loops and the sweeper.
func (s *Service) OnStart(context.Context) error {
	if s.Config.On() && s.Relay == nil {
		s.log.Error("notify: pushes are on but no push relay client is wired; every push fails")
	}
	s.every(s.opts.DispatchEvery, s.wake, s.dispatch)
	s.every(s.opts.ResultsEvery, s.results, s.sendResults)
	s.every(s.opts.SyncEvery, nil, s.syncLoops)
	s.every(s.opts.SweepEvery, nil, s.sweep)
	return nil
}

// OnStop stops the background work and waits for it, the outbox loops and the deliveries in flight included.
func (s *Service) OnStop(ctx context.Context) error {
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

// every runs fn now and then every d, and whenever kick fires, until the service stops.
func (s *Service) every(d time.Duration, kick <-chan struct{}, fn func(ctx context.Context)) {
	s.wg.Go(func() {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			fn(s.ctx)
			select {
			case <-s.ctx.Done():
				return
			case <-t.C:
			case <-kick:
			}
		}
	})
}

// kick wakes the loop of ch without blocking.
func kick(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// dispatch delivers the due items, at most Workers at once, each item by one goroutine at a time.
func (s *Service) dispatch(ctx context.Context) {
	due, err := s.Store.ListDue(ctx, s.now(), 100)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("notify: cannot list the due items", zap.Error(err))
		}
		return
	}
	for _, it := range due {
		if !s.claim(it.ID) {
			continue
		}
		select {
		case s.workers <- struct{}{}:
		case <-ctx.Done():
			s.release(it.ID)
			return
		}
		s.wg.Go(func() {
			defer func() { <-s.workers }()
			defer s.release(it.ID)
			if err := s.Deliver(ctx, it.ID); err != nil && ctx.Err() == nil {
				s.log.Warn("notify: a delivery round failed", zap.String("notification", it.ID), zap.Error(err))
			}
		})
	}
}

func (s *Service) claim(id string) bool {
	s.flightMu.Lock()
	defer s.flightMu.Unlock()
	if s.inFlight[id] {
		return false
	}
	s.inFlight[id] = true
	return true
}

func (s *Service) release(id string) {
	s.flightMu.Lock()
	defer s.flightMu.Unlock()
	delete(s.inFlight, id)
}

// sweep forgets the capabilities of calls that ended more than an hour ago, the limits' old counts, and everything
// of a module the registry no longer has.
func (s *Service) sweep(ctx context.Context) {
	now := s.now()
	s.limits.sweep(now)
	s.tests.sweep(now)
	if err := s.Store.PurgeCaps(ctx, now); err != nil && ctx.Err() == nil {
		s.log.Warn("notify: cannot forget old capabilities", zap.Error(err))
	}
	if err := s.dropRemovedModules(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("notify: cannot drop the data of removed modules", zap.Error(err))
	}
}

// dropRemovedModules deletes the items and switches of every module the registry no longer has.
func (s *Service) dropRemovedModules(ctx context.Context) error {
	ids, err := s.Store.ModuleIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		_, _, err := s.Registry.Get(ctx, id)
		if err == nil {
			continue
		}
		if !errors.Is(err, core.ErrNotFound) {
			return err
		}
		if err := s.Store.DropModule(ctx, id); err != nil {
			return err
		}
		s.log.Info("notify: dropped the items and switches of a removed module", zap.String("module", string(id)))
	}
	return nil
}

// ErasePerson drops person p's devices and switches, and ends their notifications still open: the hub's own part of
// a person who left the account, was disabled or reached the end of their term (internal/people's PersonEraser calls
// it at every round of the person's erase). Each open item ends refused (person), a ringing call too, and a call's
// capabilities are forgotten at once. It may run again: a second run finds nothing.
func (s *Service) ErasePerson(ctx context.Context, a core.AccountID, p core.PersonID) error {
	if err := s.Store.DropPerson(ctx, a, p); err != nil {
		return err
	}
	open, err := s.Store.ListOpen(ctx, a, p)
	if err != nil {
		return err
	}
	for _, it := range open {
		if err := s.end(ctx, it, Result{State: contract.ResultRefused, Reason: contract.RefusedPerson}); err != nil {
			return err
		}
	}
	if len(open) > 0 {
		s.log.Info("notify: ended the open notifications of a person who left", zap.String("person", string(p)),
			zap.Int("count", len(open)))
	}
	return nil
}

// end finishes item it with r unless it is done, its capabilities forgotten at once; another writer's change is read
// again first.
func (s *Service) end(ctx context.Context, it Item, r Result) error {
	for range 5 {
		if it.State == StateDone {
			return nil
		}
		now := s.now()
		s.finish(&it, r, now)
		if it.Call != nil {
			it.CapsUntil = &now
		}
		err := s.Store.UpdateItem(ctx, it)
		if !errors.Is(err, core.ErrConflict) {
			return err
		}
		if it, err = s.Store.GetItem(ctx, it.ID); err != nil {
			if errors.Is(err, core.ErrNotFound) {
				return nil
			}
			return err
		}
	}
	return errors.New("notify: the item keeps changing")
}

// paused reports until when the relay refuses the hub's pushes, if it does at now.
func (s *Service) paused(now time.Time) (time.Time, bool) {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	return s.pausedUntil, now.Before(s.pausedUntil)
}

// pause stops sending until now + relayPause.
func (s *Service) pause(now time.Time) {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	if until := now.Add(relayPause); until.After(s.pausedUntil) {
		s.pausedUntil = until
		s.log.Error("notify: the push relay refuses the hub's pushes (Apple refuses its key); sending stops for a while",
			zap.Time("until", until))
	}
}
