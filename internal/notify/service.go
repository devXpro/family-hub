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
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"go.uber.org/zap"
	"golang.org/x/time/rate"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Relay is the hub's push relay. Send sends one push: the answer is Apple's (pushrelay.Answer); an error is the
// relay's refusal (*pushrelay.RefusalError) or no answer at all. Info is the relay's GET /v1/info. The hub's client
// is internal/pushrelay's Client; tests use a fake.
type Relay interface {
	Send(ctx context.Context, req pushrelay.SendRequest) (pushrelay.Answer, error)
	Info(ctx context.Context) (pushrelay.Info, error)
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
// does not say (a session older than gatekeeper v0.7.0). A device remembers it, and is dropped once that passkey is
// gone; a device registered without one skips that check.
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
	// AndroidRelay is the relay of an Android device's pushes (Config.AndroidRelay); nil: Relay.
	AndroidRelay Relay
	Key          RelayKey
	Sessions     core.Sessions
	// Credential gives the passkey of the viewer's session; nil is core.Session.CredentialID.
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
	urgent *windows
	public *publicLimits

	relay relayState // the environments the relay serves, and the paused ones

	wake   chan struct{}
	intake map[core.ModuleID]*rate.Limiter // per module: the items the hub takes (intakeRate), under loopMu

	flightMu sync.Mutex
	inFlight map[string]bool
	workers  chan struct{} // a slot per delivery in flight
	fcmSends chan struct{} // a slot per FCM push in flight: half the workers (push)

	loopMu sync.Mutex
	loops  map[core.ModuleID]*outboxLoop

	// confirmMu makes counting a person's open confirmations and admitting one a single step (ConfirmMaxPending).
	confirmMu sync.Mutex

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
		d.Credential = func(v core.Viewer) []byte { return v.Session.CredentialID }
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{Deps: d, opts: o.withDefaults(), log: d.Log, limits: newWindows(limitWindow), tests: newWindows(limitWindow), urgent: newWindows(urgentWindow),
		public: newPublicLimits(), wake: make(chan struct{}, 1), intake: map[core.ModuleID]*rate.Limiter{},
		inFlight: map[string]bool{}, workers: make(chan struct{}, o.withDefaults().Workers), loops: map[core.ModuleID]*outboxLoop{}, ctx: ctx, cancel: cancel}
	s.fcmSends = make(chan struct{}, max(1, s.opts.Workers/2))
	s.capKey = d.Key.Cap
	if len(s.capKey) == 0 {
		// No key loaded (a test): the capabilities last as long as this process. newFx refuses this.
		s.capKey = make([]byte, capKeyBytes)
		_, _ = rand.Read(s.capKey) // crypto/rand.Read never returns an error since Go 1.24
	}
	return s
}

// now is the service's clock in UTC, at the millisecond the store keeps.
func (s *Service) now() time.Time { return s.opts.Now().UTC().Truncate(time.Millisecond) }

// OnStart runs the background work: the dispatcher of due items, the outbox and results loops of the modules, the
// sweeper and the reader of the relay's info (and of the Android relay's, FH_PUSH_RELAY_ANDROID's, with an Android
// app).
func (s *Service) OnStart(context.Context) error {
	if s.Config.On() && s.Relay == nil {
		s.log.Error("notify: pushes are on but no push relay client is wired; every push fails")
	}
	s.every(s.opts.DispatchEvery, s.wake, s.dispatch)
	s.every(s.opts.SyncEvery, nil, s.syncLoops)
	s.every(s.opts.SweepEvery, nil, s.sweep)
	s.every(relayInfoEvery, nil, s.refreshRelayInfo)
	if s.AndroidRelay != nil && s.Config.Bundles[PlatformAndroid] != "" {
		s.every(relayInfoEvery, nil, s.refreshAndroidRelayInfo)
	}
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

// dispatchBatch bounds the due items one look takes, all modules together, and each module's.
const dispatchBatch = 100

// dispatch delivers the due items, at most Workers at once, each item by one goroutine at a time. The modules take
// turns (SR1-06): one bounded query per module, then one item of each in turn, so a module with many due items never
// holds back another's.
func (s *Service) dispatch(ctx context.Context) {
	due, err := s.dueItems(ctx, s.now())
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

// dueItems are at most dispatchBatch due items, the modules in turn, each module's oldest first.
func (s *Service) dueItems(ctx context.Context, now time.Time) ([]Item, error) {
	mods, err := s.Store.DueModules(ctx, now)
	if err != nil {
		return nil, err
	}
	lists := make([][]Item, 0, len(mods))
	for _, m := range mods {
		l, err := s.Store.ListDue(ctx, m, now, dispatchBatch)
		if err != nil {
			return nil, err
		}
		lists = append(lists, l)
	}
	var out []Item
	for i := 0; len(out) < dispatchBatch; i++ {
		took := false
		for _, l := range lists {
			if i < len(l) && len(out) < dispatchBatch {
				out = append(out, l[i])
				took = true
			}
		}
		if !took {
			break
		}
	}
	return out, nil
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

// sweep forgets the capabilities of calls that ended more than an hour ago, the limits' old counts, everything of a
// module the registry no longer has, and the devices whose passkey is gone.
func (s *Service) sweep(ctx context.Context) {
	now := s.now()
	s.limits.sweep(now)
	s.tests.sweep(now)
	s.urgent.sweep(now)
	if err := s.Store.PurgeCaps(ctx, now); err != nil && ctx.Err() == nil {
		s.log.Warn("notify: cannot forget old capabilities", zap.Error(err))
	}
	if err := s.dropRemovedModules(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("notify: cannot drop the data of removed modules", zap.Error(err))
	}
	if err := s.dropUnboundDevices(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("notify: cannot drop the devices of deleted passkeys", zap.Error(err))
	}
}

// dropUnboundDevices deletes every device whose passkey is gone or no longer its person's (SR1-18), so a lost phone
// is cut off within a sweep of its passkey's deletion, not at its person's next push.
func (s *Service) dropUnboundDevices(ctx context.Context) error {
	devices, err := s.Store.BoundDevices(ctx)
	if err != nil {
		return err
	}
	for _, d := range devices {
		if _, err := s.alive(ctx, d); err != nil {
			return err
		}
	}
	return nil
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
// it at every round of the person's erase). Each open item ends refused (person), a ringing call and an open
// confirmation too, and their capabilities are forgotten at once. It may run again: a second run finds nothing.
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
		if it.Call != nil || it.Confirm != nil {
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
