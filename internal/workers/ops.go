package workers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/tunnels"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Reply is the answer to one op of the requests channel: the status, the error code and the JSON body of the call of
// the workers API it mirrors (docs/CONTRACT.md, "Workers"). The body of an error goes in Result too, as the requests
// channel carries it: 429 busy has contract.WorkerBusy, 503 unavailable contract.WorkerUnavailable.
type Reply struct {
	Status int    `json:"status"`
	Error  string `json:"error,omitempty"`
	Result any    `json:"result,omitempty"`
}

func reply(status int, code string, result any) Reply {
	return Reply{Status: status, Error: code, Result: result}
}

func invalid() Reply {
	return reply(http.StatusBadRequest, contract.WorkerErrInvalid, nil)
}

func unavailable(reason string) Reply {
	return reply(http.StatusServiceUnavailable, contract.WorkerErrUnavailable, contract.WorkerUnavailable{Reason: reason})
}

func noAccess() Reply { return reply(http.StatusForbidden, contract.WorkerErrNoAccess, nil) }

// Create is workers.create for module m, made by the module's request requestID (r-<16 hex>; "" for none): a worker
// of args.Worker for args.Person of args.Account. It answers once the worker's container has started. A request id
// that made a worker of m before is that request offered again, after a restart of the hub lost its answer: that
// worker goes (its token was never kept, so it cannot be answered again) and a new one is made, so a lost answer
// never holds a place of the limit.
func (s *Service) Create(ctx context.Context, m core.ModuleID, requestID string, args contract.WorkerCreate) Reply {
	if !reHubID.MatchString(args.Account) || !reHubID.MatchString(args.Person) || args.Worker == "" ||
		(requestID != "" && !reRequestID.MatchString(requestID)) {
		return invalid()
	}
	if requestID != "" {
		if ok := s.dropOffered(ctx, m, requestID); !ok {
			return unavailable("the hub could not remove the worker of this request's first offer")
		}
	}
	mod, man, err := s.d.Modules.Get(ctx, m)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return unavailable("the module is not deployed")
	case err != nil:
		s.log.Error("workers: look up a module", zap.String("module", string(m)), zap.Error(err))
		return unavailable("the hub could not look up the module")
	}
	_, ok := man.Workers[args.Worker]
	if !ok {
		return reply(http.StatusBadRequest, contract.WorkerErrUnknownWorker, nil)
	}
	if mod.State != core.ModuleRunning {
		return unavailable("the module is " + string(mod.State))
	}
	if s.isDraining(m) {
		return unavailable("the module is being updated or stopped")
	}
	if ok, err := s.mayUse(ctx, m, core.AccountID(args.Account), core.PersonID(args.Person)); err != nil {
		s.log.Error("workers: check a person's access", zap.String("module", string(m)), zap.Error(err))
		return unavailable("the hub could not check the person's access")
	} else if !ok {
		return noAccess()
	}

	rec, token, busy, err := s.reserve(ctx, m, man, args, requestID)
	switch {
	case errors.Is(err, errDraining):
		return unavailable("the module is being updated or stopped")
	case errors.Is(err, errClosing):
		return unavailable("the worker's tunnel is being changed")
	case errors.Is(err, errRoute):
		s.log.Warn("workers: resolve a worker's route", zap.String("module", string(m)), zap.Error(err))
		return unavailable("the hub could not resolve the worker's route")
	case err != nil:
		s.log.Error("workers: record a worker", zap.String("module", string(m)), zap.Error(err))
		return unavailable("the hub could not record the worker")
	case busy != nil:
		return reply(http.StatusTooManyRequests, contract.WorkerErrBusy, *busy)
	}
	started, reason := s.start(ctx, rec, token)
	if !started {
		s.forget(context.WithoutCancel(ctx), rec)
		return unavailable(reason)
	}
	s.log.Info("workers: started a worker", zap.String("module", string(m)), zap.String("worker", rec.Kind),
		zap.String("id", rec.ID), zap.String("account", string(rec.Account)), zap.String("person", string(rec.Person)))
	return reply(http.StatusCreated, "", contract.WorkerCreated{ID: rec.ID, Token: token, StartedAt: rec.StartedAt})
}

// mayUse reports whether person p is of account a, active, and may use module m now (core.ModuleRegistry.May: the
// family has it on and the person is let in).
func (s *Service) mayUse(ctx context.Context, m core.ModuleID, a core.AccountID, p core.PersonID) (bool, error) {
	person, err := s.d.People.Get(ctx, p)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if person.AccountID != a || !person.Active(s.d.Now()) {
		return false, nil
	}
	return s.d.Modules.May(ctx, person, m)
}

// errDraining refuses a new worker of a module whose drain began meanwhile.
var errDraining = errors.New("workers: the module is being drained")

// errClosing refuses a new worker whose tunnel's profile is about to go or change (DrainTunnel).
var errClosing = errors.New("workers: the worker's tunnel is being changed")

// errRoute is a worker's route that the tunnels could not resolve.
var errRoute = errors.New("workers: the worker's route cannot be resolved")

// reserve resolves the new worker's route, counts the module's workers of the kind against its limit and, below it,
// records the worker as starting. busy is set at the limit. It holds the module's lock, as a drain of the module does
// while it begins (Drain), so a worker is either recorded before the drain lists the module's workers, or refused.
// No lock spans the tunnels: once the record is in, the route is resolved again and the tunnel's closing checked again,
// so a DrainTunnel or a change (Reroute) that began meanwhile either lists the record or is seen here, and then the
// record goes again (and the create is tried once more with the route as it is now, or refused).
func (s *Service) reserve(ctx context.Context, m core.ModuleID, man contract.Manifest, args contract.WorkerCreate,
	requestID string) (Record, string, *contract.WorkerBusy, error) {
	unlock := s.lockModule(m)
	defer unlock()
	for try := 0; ; try++ {
		rec, token, busy, err := s.reserveOnce(ctx, m, man, args, requestID)
		if !errors.Is(err, errRouteMoved) || try > 0 {
			if errors.Is(err, errRouteMoved) {
				err = errClosing
			}
			return rec, token, busy, err
		}
	}
}

// errRouteMoved is a worker's route that the tunnels resolve otherwise once its record is in: a change came meanwhile.
var errRouteMoved = errors.New("workers: the worker's route changed while it was recorded")

func (s *Service) reserveOnce(ctx context.Context, m core.ModuleID, man contract.Manifest, args contract.WorkerCreate,
	requestID string) (Record, string, *contract.WorkerBusy, error) {
	if s.isDraining(m) {
		return Record{}, "", nil, errDraining
	}
	router, _ := s.routes()
	acc := core.AccountID(args.Account)
	route, err := router.RouteForWorker(ctx, acc, m)
	if err != nil {
		return Record{}, "", nil, fmt.Errorf("%w: %w", errRoute, err)
	}
	if s.isClosing(route.Tunnel) {
		return Record{}, "", nil, errClosing
	}
	limits, err := s.limits(ctx, m, man)
	if err != nil {
		return Record{}, "", nil, err
	}
	recs, err := s.recordsOf(ctx, m)
	if err != nil {
		return Record{}, "", nil, err
	}
	running := 0
	for _, r := range recs {
		if r.Kind == args.Worker {
			running++
		}
	}
	if limit := limits[args.Worker]; running >= limit {
		return Record{}, "", &contract.WorkerBusy{Running: running, Limit: limit}, nil
	}
	token := newToken()
	rec := Record{ID: newWorkerID(), Module: m, Kind: args.Worker, Account: acc,
		Person: core.PersonID(args.Person), TokenHash: tokenHash(token), State: contract.WorkerStarting,
		StartedAt: s.now(), Route: route, RequestID: requestID}
	if err := s.d.Store.PutWorker(ctx, rec); err != nil {
		return Record{}, "", nil, err
	}
	again, err := router.RouteForWorker(ctx, acc, m)
	var why error
	switch {
	case s.isClosing(route.Tunnel):
		why = errClosing
	case err != nil:
		why = fmt.Errorf("%w: %w", errRoute, err)
	case again != route:
		why = errRouteMoved
	default:
		return rec, token, nil, nil
	}
	if err := s.d.Store.DeleteWorker(context.WithoutCancel(ctx), rec.ID); err != nil {
		s.log.Warn("workers: drop the record of a worker that did not start; the reconcile does it", zap.String("id",
			rec.ID), zap.Error(err))
	}
	s.gone(rec)
	return Record{}, "", nil, why
}

// lockModule takes module m's lock for a create's count and insert, and for the start of a drain of m.
func (s *Service) lockModule(m core.ModuleID) (unlock func()) {
	s.mu.Lock()
	l := s.modLocks[m]
	if l == nil {
		l = &sync.Mutex{}
		s.modLocks[m] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// dropOffered removes the worker that module m's request requestID made before, if any, from the deployer and the
// records; false when it could not be removed (the deployer refused).
func (s *Service) dropOffered(ctx context.Context, m core.ModuleID, requestID string) bool {
	recs, err := s.recordsOf(ctx, m)
	if err != nil {
		s.log.Error("workers: list a module's workers", zap.String("module", string(m)), zap.Error(err))
		return false
	}
	for _, r := range recs {
		if r.RequestID != requestID {
			continue
		}
		s.log.Info("workers: a request offered again; the worker of its first offer goes",
			zap.String("module", string(m)), zap.String("request", requestID), zap.String("id", r.ID))
		if err := s.d.Deployer.DeleteWorker(ctx, r.ID); err != nil {
			s.log.Warn("workers: remove a worker", zap.String("id", r.ID), zap.Error(err))
			return false
		}
		if err := s.d.Store.DeleteWorker(ctx, r.ID); err != nil {
			s.log.Warn("workers: drop a worker's record", zap.String("id", r.ID), zap.Error(err))
			return false
		}
		s.gone(r)
	}
	return true
}

// wireRoute is a worker's route in the tunnel state's format, source the worker; nil when it goes direct.
func wireRoute(rec Record) *deployapi.WorkerRoute {
	if rec.Route.Tunnel == "" {
		return nil
	}
	return &deployapi.WorkerRoute{Source: deployapi.WorkerRouteSource{Worker: rec.ID}, Tunnel: rec.Route.Tunnel,
		KillSwitch: rec.Route.KillSwitch, LAN: rec.Route.LAN}
}

// start asks the deployer to start the worker; reason says why it did not start. A worker through a tunnel has its
// route in the desired tunnel state first (TunnelSync, with the record now in TunnelRoutes), and inline in the start.
func (s *Service) start(ctx context.Context, rec Record, token string) (bool, string) {
	route := wireRoute(rec)
	if _, sync := s.routes(); route != nil && sync != nil {
		if err := sync.Sync(ctx); err != nil {
			s.log.Warn("workers: send a worker's route to the deployer", zap.String("id", rec.ID), zap.Error(err))
			return false, "the hub could not hand the worker's route to the deployer"
		}
	}
	_, err := s.d.Deployer.CreateWorker(ctx, deployapi.WorkerRequest{Module: string(rec.Module), Worker: rec.Kind,
		ID: rec.ID, Account: AccountHash(rec.Account), Token: token, Route: route})
	if err != nil {
		s.log.Warn("workers: the deployer did not start a worker", zap.String("id", rec.ID), zap.Error(err))
		return false, deployerReason(err)
	}
	if _, err := s.d.Store.MarkWorkerRunning(ctx, rec.ID); err != nil {
		// The container runs; the record says starting until the next reconcile sees it.
		s.log.Warn("workers: mark a worker running", zap.String("id", rec.ID), zap.Error(err))
	}
	return true, ""
}

// deployerReasons are the texts a module is told for the deployer's refusals of a start, by a phrase of the
// deployer's message (internal/deployer/runtime), first match first: the deployer's words name the server's networks,
// addresses and tunnels, which are no module's business.
var deployerReasons = []struct{ phrase, reason string }{
	{"kill switch is on", "the worker's tunnel is not in place, and its kill switch keeps it from going without"},
	{"tunnels' record cannot be read", "the server's tunnels cannot be read"},
	{"is to go through the tunnel", "the worker's tunnel is not on the server yet"},
	{"route of an earlier worker", "the server still takes down the route of an earlier worker"},
	{"bridged traffic", "the server cannot keep a worker apart from the rest of its module's network"},
	{"manifest's max", "as many workers of the kind run as the manifest allows"},
	{"no free worker address", "the module's network has no free address for another worker"},
	{"firewall could not be applied", "the server's firewall is down"},
	{"deleted while it started", "the worker was deleted while it started"},
	{"does not run", "the module does not run on the server"},
}

// deployerReason is what a module is told when the deployer refused or failed a start: a fixed text for a refusal
// (deployerReasons, else a general one), a general one for a failure, whose cause stays in the hub's log.
func deployerReason(err error) string {
	de, ok := errors.AsType[*deployclient.Error](err)
	if !ok || de.Status == http.StatusInternalServerError {
		return "the deployer did not start the worker"
	}
	for _, r := range deployerReasons {
		if strings.Contains(de.Message, r.phrase) {
			return "the deployer refused: " + r.reason
		}
	}
	return "the deployer refused the worker"
}

// forget removes a worker that did not start from the deployer and from the records; what fails is left to the
// reconcile.
func (s *Service) forget(ctx context.Context, rec Record) {
	if err := s.d.Deployer.DeleteWorker(ctx, rec.ID); err != nil {
		s.log.Warn("workers: remove a worker; the reconcile tries again", zap.String("id", rec.ID), zap.Error(err))
	}
	if err := s.d.Store.DeleteWorker(ctx, rec.ID); err != nil {
		s.log.Warn("workers: drop a worker's record", zap.String("id", rec.ID), zap.Error(err))
	}
	s.gone(rec)
}

// gone ends what the hub holds of a worker whose record went: its deadline and, for one through a tunnel, its route
// in the desired tunnel state (sent again in the background; the deployer keeps a route of a worker that is not there
// as pending until then).
func (s *Service) gone(rec Record) {
	s.mu.Lock()
	delete(s.deadlines, rec.ID)
	s.mu.Unlock()
	if _, sync := s.routes(); rec.Route.Tunnel != "" && sync != nil {
		s.goBackground(func(ctx context.Context) {
			if err := sync.Sync(ctx); err != nil {
				s.log.Warn("workers: send the tunnel state without a worker that went", zap.String("id", rec.ID),
					zap.Error(err))
			}
		})
	}
}

// TunnelRoutes are the routes of the workers that go through a tunnel, source {"worker": id}, for the desired tunnel
// state (the tunnels' ExtraRoutes): every recorded worker's, starting, running or released, until its record goes.
func (s *Service) TunnelRoutes(ctx context.Context) ([]deployapi.WorkerRoute, error) {
	recs, err := s.d.Store.ListWorkers(ctx)
	if err != nil {
		return nil, err
	}
	out := []deployapi.WorkerRoute{}
	for _, r := range recs {
		if route := wireRoute(r); route != nil {
			out = append(out, *route)
		}
	}
	return out, nil
}

// Hold is workers.hold for module m: it keeps (or, with no until or one not ahead, clears) the module's hold of one of
// its workers, which the superadmin's list shows. An until past contract.WorkerMaxHoldSeconds (and the skew) ahead is
// 400 invalid; a worker that is gone or another module's is 204 and nothing changes.
func (s *Service) Hold(ctx context.Context, m core.ModuleID, args contract.WorkerHold) Reply {
	if !reWorkerID.MatchString(args.ID) {
		return invalid()
	}
	now := s.now()
	until := args.Until
	switch {
	case until == nil:
	case until.After(now.Add((contract.WorkerMaxHoldSeconds + contract.WorkerHoldSkewSeconds) * time.Second)):
		return invalid()
	case !until.After(now):
		until = nil
	default:
		u := until.UTC().Truncate(time.Millisecond)
		until = &u
	}
	if _, err := s.d.Store.SetWorkerHold(ctx, args.ID, m, until); err != nil {
		s.log.Warn("workers: keep a worker's hold", zap.String("id", args.ID), zap.Error(err))
		return unavailable("the hub could not keep the hold")
	}
	return reply(http.StatusNoContent, "", nil)
}

// TunnelWorkers lists the workers whose route goes through tunnel (a WireID), the oldest first (the tunnels'
// WorkerRoutes): the sessions of a family's card, starting, running or released, until their record goes.
func (s *Service) TunnelWorkers(ctx context.Context, tunnel string) ([]tunnels.TunnelWorker, error) {
	recs, err := s.d.Store.ListWorkers(ctx)
	if err != nil {
		return nil, err
	}
	var out []tunnels.TunnelWorker
	for _, r := range recs {
		if tunnel != "" && r.Route.Tunnel == tunnel {
			out = append(out, tunnels.TunnelWorker{ID: r.ID, Module: r.Module, Person: r.Person})
		}
	}
	return out, nil
}

// List is workers.list for module m: its workers that run or are on their way, and its limits.
func (s *Service) List(ctx context.Context, m core.ModuleID) Reply {
	_, man, err := s.d.Modules.Get(ctx, m)
	if err != nil {
		return unavailable("the hub could not look up the module")
	}
	limits, err := s.limits(ctx, m, man)
	if err != nil {
		return unavailable("the hub could not read the limits")
	}
	recs, err := s.recordsOf(ctx, m)
	if err != nil {
		return unavailable("the hub could not read its workers")
	}
	out := contract.WorkerList{Limits: limits, Workers: make([]contract.WorkerInfo, 0, len(recs))}
	for _, kind := range slices.Sorted(maps.Keys(limits)) {
		out.Limit += limits[kind]
	}
	for _, r := range recs {
		out.Workers = append(out.Workers, contract.WorkerInfo{ID: r.ID, Worker: r.Kind, Account: string(r.Account),
			Person: string(r.Person), StartedAt: r.StartedAt, State: r.State})
	}
	slices.SortFunc(out.Workers, func(a, b contract.WorkerInfo) int {
		return cmp.Or(a.StartedAt.Compare(b.StartedAt), cmp.Compare(a.ID, b.ID))
	})
	return reply(http.StatusOK, "", out)
}

// Delete is workers.delete for module m: worker args.ID goes, at once. A worker that is gone, or that is another
// module's, is 204 as well: a module can never touch another's.
func (s *Service) Delete(ctx context.Context, m core.ModuleID, args contract.WorkerDelete) Reply {
	if !reWorkerID.MatchString(args.ID) {
		return invalid()
	}
	rec, err := s.d.Store.GetWorker(ctx, args.ID)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return reply(http.StatusNoContent, "", nil)
	case err != nil:
		return unavailable("the hub could not read the worker")
	case rec.Module != m:
		return reply(http.StatusNoContent, "", nil)
	}
	if err := s.d.Deployer.DeleteWorker(ctx, rec.ID); err != nil {
		s.log.Warn("workers: remove a worker", zap.String("id", rec.ID), zap.Error(err))
		return unavailable(deployerReason(err))
	}
	if err := s.d.Store.DeleteWorker(ctx, rec.ID); err != nil {
		s.log.Warn("workers: drop a worker's record; the reconcile does", zap.String("id", rec.ID), zap.Error(err))
	}
	s.gone(rec)
	s.log.Info("workers: a module removed a worker", zap.String("module", string(m)), zap.String("id", rec.ID))
	return reply(http.StatusNoContent, "", nil)
}
