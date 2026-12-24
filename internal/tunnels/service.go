// Package tunnels is the hub's side of the WireGuard tunnels the services' traffic can leave the server through
// (docs/SECURITY.md, "Tunnels"): the superadmin's hub tunnel routes whole shared modules, a family's own tunnel (its
// home router) routes that family's workers. The hub is the policy brain: it parses and checks the profiles
// with its own strict parser, keeps them sealed (tunnels, internal/store), resolves every precedence rule, and sends
// the deployer one flat desired state (internal/deployclient) on every change, on start and whenever the deployer is
// behind. It polls the deployer's status, and a route that goes blocked or direct because its tunnel is down is one
// incident: a push to the family's owners (internal/notify) or a Telegram message to the superadmin (internal/alerts),
// and a quiet one when it is over.
//
// "Tunnel" here is never the Cloudflare Tunnel that serves the hub (cmd/hub's `cloudflare connect`).
//
// Logs and alerts hold ids and times only; a profile's private and preshared keys are never logged or answered.
package tunnels

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"sync"
	"time"
	_ "time/tzdata" // the alert days are Europe/Warsaw's, also in an image without a zone database

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/notify"
)

// Deployer is the deployer's tunnel API; internal/deployclient's Client is one.
type Deployer interface {
	PutTunnels(ctx context.Context, st deployclient.TunnelState) (int64, error)
	Tunnels(ctx context.Context) (deployclient.TunnelsStatus, error)
	CheckTunnel(ctx context.Context, id string) (deployclient.TunnelCheck, error)
}

// FamilyNotifier sends a hub-originated alert to people's devices; internal/notify's Service is one.
type FamilyNotifier interface {
	SendHubAlert(ctx context.Context, a notify.HubAlert) error
}

// AdminNotifier sends a text to the superadmin's Telegram chat (quiet: without a sound); internal/alerts' Watcher is
// one. It answers alerts.ErrNotConfigured while Telegram is not set up.
type AdminNotifier interface {
	Send(ctx context.Context, text string, quiet bool) error
}

// ExtraRoutes adds routes to the desired state. The workers' (source {worker: id}) come through it; a route to a
// tunnel the state does not hold is left out.
type ExtraRoutes interface {
	TunnelRoutes(ctx context.Context) ([]deployclient.TunnelRoute, error)
}

// WorkerRoutes holds the workers whose traffic a change of the tunnels would move (internal/workers' Service): a
// worker's route is fixed for its life, and a change that would move it releases the worker instead. A removal or a
// new profile of a tunnel waits until the workers through it are gone (DrainTunnel), so none of their traffic takes
// another way, and no worker starts through the tunnel until done is called, once the change is stored and sent;
// after any other change, and once a tunnel is left out of the desired state, the workers whose route is another now
// are released (Reroute, DrainTunnel in the background).
type WorkerRoutes interface {
	DrainTunnel(ctx context.Context, tunnel string) (done func())
	Reroute(ctx context.Context)
	// RouteWorkers lists every worker with the tunnel its route goes through, the oldest first: the sessions of the
	// tunnel cards, which a change of a card's row would end.
	RouteWorkers(ctx context.Context) ([]RouteWorker, error)
}

// RouteWorker is a worker: its module, its family and person, and the tunnel its route goes through.
type RouteWorker struct {
	ID      string
	Module  core.ModuleID
	Account core.AccountID
	Person  core.PersonID
	Tunnel  string // a WireID; "" for the server's own line
}

// ErrUnavailable is a hub whose deployer does not manage tunnels.
var ErrUnavailable = errors.New("tunnels: the deployer does not manage tunnels")

// Options tune the service. The zero value is the production setting.
type Options struct {
	PollEvery time.Duration // how often the deployer's status is read; 0 means 20 s
	// RestoreAfter is how long a tunnel's routes must stay back before its incident ends with a "restored"; down again
	// sooner, the incident goes on. 0 means 10 minutes.
	RestoreAfter time.Duration
	// ResendAfter: a state the deployer lost is sent again this long after the last send at the earliest; 0 means 2
	// minutes.
	ResendAfter time.Duration
	// Reserved are ranges no profile's address may be in: the module networks and the edge network (fh-edge).
	Reserved []netip.Prefix
}

func (o Options) withDefaults() Options {
	o.PollEvery = cmp.Or(o.PollEvery, 20*time.Second)
	o.RestoreAfter = cmp.Or(o.RestoreAfter, 10*time.Minute)
	o.ResendAfter = cmp.Or(o.ResendAfter, 2*time.Minute)
	return o
}

// alertZone is where an alert day begins and ends: the families' own time (MaxAlertsPerDay).
const alertZone = "Europe/Warsaw"

// Deps are what the service needs.
type Deps struct {
	Store    Store
	Hub      core.Store // people (the family's owners) and the audit
	Registry core.ModuleRegistry
	Deployer Deployer       // nil: tunnels are not available on this hub
	Notifier FamilyNotifier // nil: no pushes to the families
	Admin    AdminNotifier  // nil: no Telegram messages
	Extra    ExtraRoutes    // nil: none
	Workers  WorkerRoutes   // nil: no workers to release
	Sessions core.Sessions
	Site     core.Site
	Log      *zap.Logger
	Clock    core.Clock // nil: the system clock
}

// Service is the tunnels' policy, their API and their watch. It is safe for concurrent use; the hub runs one.
type Service struct {
	Deps
	opts Options
	log  *zap.Logger
	now  func() time.Time
	zone *time.Location // alertZone

	// writeMu orders the writes that read a tunnel first: the API's and the watch's.
	writeMu sync.Mutex

	syncMu      sync.Mutex
	lastHash    string    // the state the deployer took last, and its generation
	lastGen     int64     //
	lastPutAt   time.Time //
	pendingHash string    // a state that did not go through yet, and the generation it was given
	pendingGen  int64     //
	syncErr     string    // the last failure, so it is logged once
	refused     map[string]refusal
	broken      map[string]brokenMark // the tunnels the last compile left out, by key (logged when it changes)
	overRoutes  bool                  // the last compile left routes out past MaxRoutes (logged when it changes)

	// pub is what the answers show of the sync, so that a read never waits for a send in flight.
	pubMu sync.Mutex
	pub   syncView

	statusMu  sync.Mutex
	status    deployclient.TunnelsStatus
	statusAt  time.Time // zero: never read
	statusErr string

	checks *limiter

	kick   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New returns a Service.
func New(d Deps, o Options) *Service {
	if d.Log == nil {
		d.Log = zap.NewNop()
	}
	clock := d.Clock
	if clock == nil {
		clock = time.Now
	}
	zone, err := time.LoadLocation(alertZone) // time/tzdata is embedded: it is always there
	if err != nil {
		zone = time.UTC
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{Deps: d, opts: o.withDefaults(), log: d.Log, zone: zone,
		now:     func() time.Time { return clock().UTC().Truncate(time.Millisecond) },
		refused: map[string]refusal{}, broken: map[string]brokenMark{},
		checks: newLimiter(checksPerMinute, time.Minute), kick: make(chan struct{}, 1), ctx: ctx, cancel: cancel}
}

// OnStart sends the desired state and reads the status now, then every PollEvery and after every change, until
// OnStop.
func (s *Service) OnStart(context.Context) error {
	if s.Deployer == nil {
		s.log.Info("tunnels: this hub's deployer client does not manage tunnels; they are not available")
		return nil
	}
	s.wg.Go(func() {
		t := time.NewTicker(s.opts.PollEvery)
		defer t.Stop()
		for {
			s.Round(s.ctx)
			select {
			case <-s.ctx.Done():
				return
			case <-t.C:
			case <-s.kick:
			}
		}
	})
	return nil
}

// OnStop stops the background work and waits for it.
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

// wake asks the loop for a round soon, without blocking.
func (s *Service) wake() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Round is one turn of the loop: the deployer's status, the desired state sent when it changed or the deployer is
// behind, and the incidents. It is not safe to run concurrently with itself.
func (s *Service) Round(ctx context.Context) {
	if s.Deployer == nil {
		return
	}
	st, err := s.Deployer.Tunnels(ctx)
	if errors.Is(err, core.ErrNotFound) {
		// A deployer without the tunnels' endpoints (an older one): not available here, nothing else wrong.
		st, err = deployclient.TunnelsStatus{Reason: "this server's deployer does not run tunnels"}, nil
	}
	s.setStatus(st, err)
	gen := int64(-1)
	if err == nil {
		gen = st.Generation
	}
	_ = s.sync(ctx, gen)
	if err != nil {
		return
	}
	if err := s.watch(ctx, st); err != nil && ctx.Err() == nil {
		s.log.Warn("tunnels: the incident watch failed", zap.Error(err))
	}
}

// Sync compiles the desired state and sends it to the deployer when it changed: the API calls it after every change,
// and the workers before one whose route it added (ExtraRoutes) starts.
func (s *Service) Sync(ctx context.Context) error {
	if s.Deployer == nil {
		return ErrUnavailable
	}
	return s.sync(ctx, s.deployerGeneration())
}

// sync is Sync under syncMu; deployerGen is the generation the deployer reported, -1 when unknown. A state the
// deployer refuses because of one tunnel (it names it) goes again at once without that tunnel, which stays out for
// refusedFor or until it changes.
func (s *Service) sync(ctx context.Context, deployerGen int64) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	for range MaxTunnels + 1 {
		st, err := s.syncOnce(ctx, deployerGen)
		id := refusedTunnel(err, st)
		if id == "" {
			return s.noteSync(err)
		}
		for _, t := range st.Tunnels {
			if t.ID == id {
				s.refused[id] = refusal{hash: specHash(t), at: s.now()}
			}
		}
		s.log.Warn("tunnels: the deployer refused one tunnel; it is left out and the rest goes again",
			zap.String("tunnel", id))
	}
	return s.noteSync(errors.New("tunnels: the deployer keeps refusing the state"))
}

// Messages of the deployer that name the one tunnel it refuses (internal/deployer/tunnel's State.Validate).
var (
	refusedID    = regexp.MustCompile(`the tunnel (hub|f-[0-9a-f]{16})\b`)
	refusedIndex = regexp.MustCompile(`tunnels\[([0-9]{1,3})\]`)
)

// refusedTunnel is the tunnel of st a 400 of the deployer names, or "".
func refusedTunnel(err error, st deployclient.TunnelState) string {
	var de *deployclient.Error
	if !errors.As(err, &de) || de.Status != http.StatusBadRequest {
		return ""
	}
	id := ""
	if m := refusedID.FindStringSubmatch(de.Message); m != nil {
		id = m[1]
	} else if m := refusedIndex.FindStringSubmatch(de.Message); m != nil {
		if i, err := strconv.Atoi(m[1]); err == nil && i < len(st.Tunnels) {
			id = st.Tunnels[i].ID
		}
	}
	for _, t := range st.Tunnels {
		if t.ID == id {
			return id
		}
	}
	return ""
}

// syncOnce compiles the state and sends it when it changed or the deployer is behind; syncMu is held. It returns the
// state it sent or meant to send.
func (s *Service) syncOnce(ctx context.Context, deployerGen int64) (deployclient.TunnelState, error) {
	st, broken, err := s.desired(ctx)
	if err != nil {
		return st, err
	}
	s.noteBroken(broken)
	hash, err := hashOf(st)
	if err != nil {
		return st, err
	}
	known := deployerGen >= 0
	var gen int64
	switch {
	case known && deployerGen > max(s.lastGen, s.pendingGen):
		// The deployer is ahead of this hub (its counter went back, e.g. a restored database): go above it.
		gen, err = s.Store.NextGeneration(ctx, deployerGen)
	case hash == s.lastHash && (!known || deployerGen >= s.lastGen || s.now().Sub(s.lastPutAt) < s.opts.ResendAfter):
		return st, nil
	case hash == s.lastHash:
		gen = s.lastGen // the deployer took it but is behind: the same state again
	case hash == s.pendingHash:
		gen = s.pendingGen // a send that failed, again
	default:
		gen, err = s.Store.NextGeneration(ctx, max(s.lastGen, s.pendingGen))
	}
	if err != nil {
		return st, err
	}
	st.Generation = gen
	s.pendingHash, s.pendingGen = hash, gen
	if _, err := s.Deployer.PutTunnels(ctx, st); err != nil {
		if errors.Is(err, core.ErrConflict) {
			// The deployer keeps a later generation, or another state under this one: the next try takes a new one.
			s.pendingHash, s.pendingGen, s.lastHash = "", 0, ""
		}
		return st, err
	}
	s.lastHash, s.lastGen, s.lastPutAt = hash, gen, s.now()
	s.pendingHash, s.pendingGen = "", 0
	s.log.Info("tunnels: the desired state went to the deployer", zap.Int64("generation", gen),
		zap.Int("tunnels", len(st.Tunnels)), zap.Int("routes", len(st.Routes)))
	s.wake()
	return st, nil
}

// noteBroken keeps what the compile left out, for the answers, and logs a tunnel once when it goes out and when it is
// back; syncMu is held.
func (s *Service) noteBroken(broken map[string]brokenMark) {
	for key, m := range broken {
		if s.broken[key].why != m.why {
			s.log.Warn("tunnels: a tunnel is left out of the desired state; the others go on", zap.String("tunnel", key),
				zap.String("why", m.why))
		}
		if _, was := s.broken[key]; !was && s.Workers != nil {
			// Its workers' routes cannot be applied any more: they go, for reason route.
			s.wg.Go(func() {
				ctx, cancel := context.WithTimeout(s.ctx, drainTimeout)
				defer cancel()
				s.Workers.DrainTunnel(ctx, WireID(key))() // nothing to store: the compile left it out already
			})
		}
	}
	for key := range s.broken {
		if _, still := broken[key]; !still {
			s.log.Info("tunnels: a tunnel left out is back in the desired state, or gone", zap.String("tunnel", key))
		}
	}
	s.broken = broken
}

// syncView is the state of the sync as the answers show it.
type syncView struct {
	sent    bool                  // the deployer took a state of this run
	gen     int64                 // the generation it took last
	pending bool                  // a state waits to go (a change, or a send that failed)
	broken  map[string]brokenMark // the tunnels the last compile left out, by key
}

// noteSync publishes the state of the sync, logs a failure once and its end once, and returns err; syncMu is held.
func (s *Service) noteSync(err error) error {
	s.publish(syncView{sent: s.lastHash != "", gen: s.lastGen, pending: s.pendingHash != "" || err != nil,
		broken: maps.Clone(s.broken)})
	switch {
	case err != nil && err.Error() != s.syncErr:
		s.syncErr = err.Error()
		s.log.Warn("tunnels: the desired state cannot go to the deployer; tried again every round", zap.Error(err))
	case err == nil && s.syncErr != "":
		s.syncErr = ""
		s.log.Info("tunnels: the desired state reaches the deployer again")
	}
	return err
}

func (s *Service) publish(v syncView) {
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	s.pub = v
}

func (s *Service) published() syncView {
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	return s.pub
}

// setStatus keeps the status the deployer answered, or notes that it did not (the last good one stays).
func (s *Service) setStatus(st deployclient.TunnelsStatus, err error) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if err != nil {
		if s.statusErr == "" {
			s.log.Warn("tunnels: cannot read the deployer's tunnel status", zap.Error(err))
		}
		s.statusErr = err.Error()
		return
	}
	if s.statusErr != "" {
		s.log.Info("tunnels: the deployer's tunnel status reads again")
	}
	s.status, s.statusAt, s.statusErr = st, s.now(), ""
}

// statusView is the status as the API shows it.
type statusView struct {
	status deployclient.TunnelsStatus
	at     time.Time // zero: never read
	fresh  bool      // read in the last three rounds
	failed bool      // the last read failed
}

func (s *Service) snapshot() statusView {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	fresh := !s.statusAt.IsZero() && s.now().Sub(s.statusAt) <= 3*s.opts.PollEvery
	return statusView{status: s.status, at: s.statusAt, fresh: fresh, failed: s.statusErr != ""}
}

// deployerGeneration is the generation of a fresh status, else -1.
func (s *Service) deployerGeneration() int64 {
	if v := s.snapshot(); v.fresh && !v.failed {
		return v.status.Generation
	}
	return -1
}

// applied reports whether the deployer has applied the latest state the hub made: its tunnel daemon's generation when
// the deployer says it (applied_generation), else the one it keeps.
func (s *Service) applied() bool {
	v, p := s.snapshot(), s.published()
	gen := v.status.Generation
	if v.status.AppliedGeneration != nil {
		gen = *v.status.AppliedGeneration
	}
	return v.fresh && !v.failed && p.sent && !p.pending && gen >= p.gen
}
