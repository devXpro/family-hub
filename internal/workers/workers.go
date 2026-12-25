// Package workers is the hub's side of a module's workers (docs/CONTRACT.md "Workers", docs/SECURITY.md "Workers"):
// throw-away containers, one per person, that a module asks for over its requests channel (workers.create,
// workers.list and workers.delete; the module asking is always the module the hub polled) and that the deployer runs.
//
// The hub checks that the person belongs to the family, that the family has the module on and that the person may use
// it; it keeps the server's limit of each kind (the superadmin's, min(max, 2) until set) and answers 429 busy above
// it; it resolves the worker's egress (Router: the family's tunnel, the hub tunnel or direct) and asks the deployer to
// start the worker, answering once its container has started. It keeps a record of every worker, with only the
// hash of its token, and reconciles the records with the deployer's containers: what the hub does not know goes.
//
// When someone else needs a worker gone (the superadmin, a job that replaces or stops the module, the person losing
// the module), the hub sends POST /hub/v1/workers/{id}/release to the module, which saves what it must and deletes
// the worker; 30 s after the release the hub removes it anyway.
package workers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/tunnels"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Record is the hub's record of one worker. It never holds the token: TokenHash is its sha256.
type Record struct {
	ID         string
	Module     core.ModuleID
	Kind       string // the key of the manifest's workers
	Account    core.AccountID
	Person     core.PersonID
	TokenHash  []byte
	State      string // contract.WorkerStarting, WorkerRunning or WorkerStopping
	StartedAt  time.Time
	ReleasedAt *time.Time // when the release was sent: the worker goes at the latest ReleaseGrace later
	Reason     string     // why it was released: contract.ReleaseAdmin, ReleaseModule, ReleaseAccess or ReleaseRoute
	Route      Route      // resolved at its start; a tunnel's route joins the desired tunnel state (TunnelRoutes)
	// RequestID is the id of the module's request that made the worker (r-<16 hex>), "" when none was given. The same
	// request offered again (the hub restarted before its answer went out) removes this worker and makes a new one.
	RequestID string
	// HoldUntil is the module's hold of the worker (contract.OpWorkersHold), shown to the superadmin; nil without one.
	HoldUntil *time.Time
}

// Store keeps the records and the superadmin's limits; internal/store implements it on MongoDB. Deleting an account or
// a person deletes their records (the store's cascade): the next reconcile removes what of them still runs.
type Store interface {
	// PutWorker inserts or replaces the record of r.ID.
	PutWorker(ctx context.Context, r Record) error
	// GetWorker returns the record of id, or an error wrapping core.ErrNotFound.
	GetWorker(ctx context.Context, id string) (Record, error)
	// ListWorkers returns every record, the oldest first.
	ListWorkers(ctx context.Context) ([]Record, error)
	// MarkWorkerRunning moves worker id from starting to running; false when it is not starting (any more).
	MarkWorkerRunning(ctx context.Context, id string) (bool, error)
	// MarkWorkerReleased moves worker id, starting or running, to stopping with the time and the reason of its
	// release, and returns the record; false when it is stopping already or gone.
	MarkWorkerReleased(ctx context.Context, id string, at time.Time, reason string) (Record, bool, error)
	// DeleteWorker removes the record of id; a missing one is no error.
	DeleteWorker(ctx context.Context, id string) error
	// SetWorkerLAN sets the LAN switch of worker id's route, the one part of a route that changes while the worker
	// runs (Reroute); a worker that is gone is no error.
	SetWorkerLAN(ctx context.Context, id string, lan bool) error
	// SetWorkerHold sets (nil: clears) the hold of worker id of module m; false when there is no such worker of m.
	SetWorkerHold(ctx context.Context, id string, m core.ModuleID, until *time.Time) (bool, error)
	// WorkerLimits returns the limits the superadmin set for module m's kinds of workers.
	WorkerLimits(ctx context.Context, m core.ModuleID) (map[string]int, error)
	// SetWorkerLimit sets the limit of kind of module m.
	SetWorkerLimit(ctx context.Context, m core.ModuleID, kind string, limit int, at time.Time) error
	// DeleteWorkerLimits removes every limit of module m.
	DeleteWorkerLimits(ctx context.Context, m core.ModuleID) error
}

// Deployer is the part of the deployer the workers need; internal/deployclient's Client has it.
type Deployer interface {
	CreateWorker(ctx context.Context, req deployapi.WorkerRequest) (deployapi.WorkerStarted, error)
	DeleteWorker(ctx context.Context, id string) error
	Workers(ctx context.Context) ([]deployapi.WorkerInfo, error)
}

// ReleaseCaller sends the release to a module (POST /hub/v1/workers/{id}/release, scope workers, the worker's
// account and person in the identity); internal/gateway's Caller has it. nil means the module took it.
type ReleaseCaller interface {
	ReleaseWorker(ctx context.Context, m core.ModuleID, a core.AccountID, p core.PersonID, id, reason string) error
}

// Route is where a new worker's traffic goes: a tunnel's id, "hub" or "f-<16 hex>", or "" for the server's own line
// (direct), with the route's kill switch and LAN switch as the tunnels resolve them (tunnels.Service.RouteForWorker).
type Route = tunnels.WorkerRoute

// Router resolves a new worker's route: through the family's tunnel when the family put the module there, else
// through the hub tunnel when it holds the module, else direct. The tunnels' Service implements it; DirectRoutes is
// the default.
type Router interface {
	RouteForWorker(ctx context.Context, account core.AccountID, module core.ModuleID) (Route, error)
}

// TunnelSync sends the desired tunnel state to the deployer, with the routes of the workers (TunnelRoutes): the
// tunnels' Service.Sync. The Service calls it before it starts a worker whose route goes through a tunnel, so the
// deployer holds the worker's route before the worker exists, and after such a worker went.
type TunnelSync interface {
	Sync(ctx context.Context) error
}

// DirectRoutes is the Router of a hub without tunnels: every worker goes direct, as its module does.
type DirectRoutes struct{}

// RouteForWorker implements Router.
func (DirectRoutes) RouteForWorker(context.Context, core.AccountID, core.ModuleID) (Route, error) {
	return Route{}, nil
}

// People finds the person of a request, and a family's people for their colours; core.PersonStore has it.
type People interface {
	Get(ctx context.Context, id core.PersonID) (core.Person, error)
	ListByAccount(ctx context.Context, a core.AccountID) ([]core.Person, error)
}

// Accounts finds a family's name for the superadmin; core.AccountStore has it.
type Accounts interface {
	Get(ctx context.Context, id core.AccountID) (core.Account, error)
}

// Deps are what the Service works with.
type Deps struct {
	Store    Store
	People   People
	Accounts Accounts
	Audit    core.AuditStore
	Modules  core.ModuleRegistry
	Deployer Deployer
	Releaser ReleaseCaller
	Router   Router     // nil: DirectRoutes (SetRouting changes it)
	Tunnels  TunnelSync // nil: no tunnel state to send (SetRouting changes it)
	Site     core.Site
	Sessions core.Sessions // the superadmin routes
	Log      *zap.Logger   // nil discards
	Now      core.Clock    // nil is time.Now
}

// Options tune the Service; the zero value is the production setting.
type Options struct {
	// ReleaseGrace is how long after a release the hub removes the worker anyway; 30 s
	// (contract.WorkerReleaseGraceSeconds).
	ReleaseGrace time.Duration
	// Tick is how often due removals are made; 1 s.
	Tick time.Duration
	// ReconcileEvery is how often the records are held against the deployer's containers and the people's access is
	// checked again; 30 s.
	ReconcileEvery time.Duration
	// StartingGrace is how long a record may be starting without a container before a reconcile drops it; 2 min.
	StartingGrace time.Duration
	// CallTimeout bounds the release call to the module; 10 s.
	CallTimeout time.Duration
	// DrainExtra is how long past the grace a drain waits for the last forced removal; 10 s.
	DrainExtra time.Duration
}

func (o Options) withDefaults() Options {
	if o.ReleaseGrace <= 0 {
		o.ReleaseGrace = contract.WorkerReleaseGraceSeconds * time.Second
	}
	if o.Tick <= 0 {
		o.Tick = time.Second
	}
	if o.ReconcileEvery <= 0 {
		o.ReconcileEvery = 30 * time.Second
	}
	if o.StartingGrace <= 0 {
		o.StartingGrace = 2 * time.Minute
	}
	if o.CallTimeout <= 0 {
		o.CallTimeout = 10 * time.Second
	}
	if o.DrainExtra <= 0 {
		o.DrainExtra = 10 * time.Second
	}
	return o
}

// Service is the hub's workers: the module ops, the release and its forced removal, the drain of a module's jobs,
// the reconcile and the superadmin routes (admin.go).
type Service struct {
	d    Deps
	opts Options
	log  *zap.Logger

	mu        sync.Mutex
	draining  map[core.ModuleID]int // the jobs in flight that drain a module: no new worker meanwhile
	closing   map[string]int        // the tunnels whose profile is about to go or change (DrainTunnel): none through them
	deadlines map[string]time.Time  // released workers, by id: removed by then at the latest
	// modLocks, under mu, are one lock per module: a create's count and insert, and the start of a drain of it.
	modLocks map[core.ModuleID]*sync.Mutex

	routing sync.RWMutex // guards d.Router and d.Tunnels (SetRouting)

	life   sync.Mutex
	ctx    context.Context // background work: the release calls and the loops
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New returns a Service; OnStart runs its loops.
func New(d Deps, o Options) *Service {
	if d.Log == nil {
		d.Log = zap.NewNop()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Router == nil {
		d.Router = DirectRoutes{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{d: d, opts: o.withDefaults(), log: d.Log, draining: map[core.ModuleID]int{},
		closing: map[string]int{}, deadlines: map[string]time.Time{}, modLocks: map[core.ModuleID]*sync.Mutex{},
		ctx: ctx, cancel: cancel}
}

func (s *Service) now() time.Time { return s.d.Now().UTC() }

// SetRouting sets the Router of new workers and the TunnelSync of the desired tunnel state; a nil Router is
// DirectRoutes. It is the way to wire the tunnels' Service without a cycle (that Service takes this one as its
// ExtraRoutes): fx.Invoke(func(w *workers.Service, t *tunnels.Service) { w.SetRouting(t, t) }).
func (s *Service) SetRouting(r Router, t TunnelSync) {
	if r == nil {
		r = DirectRoutes{}
	}
	s.routing.Lock()
	defer s.routing.Unlock()
	s.d.Router, s.d.Tunnels = r, t
}

func (s *Service) routes() (Router, TunnelSync) {
	s.routing.RLock()
	defer s.routing.RUnlock()
	return s.d.Router, s.d.Tunnels
}

// OnStart reconciles once, rebuilds the deadlines of the workers released before a restart, and starts the loops.
func (s *Service) OnStart(context.Context) error {
	s.goBackground(func(ctx context.Context) {
		s.reconcile(ctx)
		tick := time.NewTicker(s.opts.Tick)
		defer tick.Stop()
		rec := time.NewTicker(s.opts.ReconcileEvery)
		defer rec.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				s.removeDue(ctx)
			case <-rec.C:
				s.reconcile(ctx)
			}
		}
	})
	return nil
}

// OnStop stops the loops and waits for the release calls in flight. Workers keep running: the records stay, and the
// next start reconciles them.
func (s *Service) OnStop(context.Context) error {
	s.life.Lock()
	s.cancel()
	s.life.Unlock()
	s.wg.Wait()
	return nil
}

// goBackground runs fn on the background context unless the Service stopped.
func (s *Service) goBackground(fn func(ctx context.Context)) {
	s.life.Lock()
	defer s.life.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		fn(s.ctx)
	}()
}

// AccountHash is an account id as the deployer labels a worker with it: 16 hex characters of its sha256, so the
// raw id never lands on the host.
func AccountHash(a core.AccountID) string {
	sum := sha256.Sum256([]byte(a))
	return hex.EncodeToString(sum[:8])
}

func newWorkerID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error since Go 1.24
	return "w-" + hex.EncodeToString(b)
}

func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

var (
	reWorkerID  = regexp.MustCompile(`^w-[0-9a-f]{16}$`)
	reHubID     = regexp.MustCompile(`^[a-z0-9]{1,16}_[a-z0-9]{1,64}$`) // core.NewID's shape: prefix, "_", base32
	reRequestID = regexp.MustCompile(`^r-[0-9a-f]{16}$`)                // a module's request id (the requests channel)
)

// limits returns the server's limit of each kind of man's workers: the superadmin's (never above max), else
// min(max, contract.WorkerDefaultLimit).
func (s *Service) limits(ctx context.Context, m core.ModuleID, man contract.Manifest) (map[string]int, error) {
	set, err := s.d.Store.WorkerLimits(ctx, m)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(man.Workers))
	for kind, w := range man.Workers {
		n := min(w.Max, contract.WorkerDefaultLimit)
		if v, ok := set[kind]; ok && v >= 1 {
			n = min(v, w.Max)
		}
		out[kind] = n
	}
	return out, nil
}

// recordsOf returns the records of module m, the oldest first.
func (s *Service) recordsOf(ctx context.Context, m core.ModuleID) ([]Record, error) {
	all, err := s.d.Store.ListWorkers(ctx)
	if err != nil {
		return nil, err
	}
	out := all[:0:0]
	for _, r := range all {
		if r.Module == m {
			out = append(out, r)
		}
	}
	return out, nil
}

// isDraining reports whether a job that replaces or stops module m is in flight.
func (s *Service) isDraining(m core.ModuleID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.draining[m] > 0
}
