package workers

// A worker's route is fixed for its life: the tunnels resolve it once, when the worker starts (Create), the record
// keeps it, and the desired tunnel state carries it (TunnelRoutes) until the record goes. A change of the tunnels that
// would move a worker's traffic another way releases the worker instead (contract.ReleaseRoute): the module saves what
// it must and ends the session with that reason, and its next worker takes the new way.
//   - DrainTunnel: before a tunnel's profile goes or is replaced, the workers through it are released and the change
//     waits until they are gone, so none of their packets takes another way meanwhile, and no worker starts through
//     the tunnel until the change is stored and sent;
//   - Reroute: after any other change (a family's tick, a switch, a row of the hub's tunnel), the workers whose route
//     the tunnels resolve otherwise now are released; their route stays in the desired state until they go. The
//     reconcile does the same every ReconcileEvery, for a change that came another way.

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// DrainTunnel releases every worker that goes through tunnel ("hub" or "f-<16 hex>"), for reason route, and returns
// once they are gone, or after their grace and the forced removal, or when ctx ends. From its start until done is
// called no new worker starts through tunnel (Create answers 503): the caller calls it once the change is stored and
// sent, so that no worker starts on the profile that goes. done may be called more than once.
func (s *Service) DrainTunnel(ctx context.Context, tunnel string) (done func()) {
	if tunnel == "" {
		return func() {}
	}
	// The tunnel is closing before the workers are listed: a create either recorded its worker before (it is listed
	// below) or sees the tunnel closing once its record is in, and takes the record back (reserve).
	s.mu.Lock()
	s.closing[tunnel]++
	s.mu.Unlock()
	recs, err := s.d.Store.ListWorkers(ctx)
	var once sync.Once
	done = func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.closing[tunnel]--; s.closing[tunnel] <= 0 {
				delete(s.closing, tunnel)
			}
		})
	}
	if err != nil {
		s.log.Error("workers: list the workers before a tunnel changes; their routes may move", zap.Error(err))
		return done
	}
	ids := map[string]bool{}
	for _, r := range recs {
		if r.Route.Tunnel != tunnel {
			continue
		}
		ids[r.ID] = true
		if err := s.Release(ctx, r.ID, contract.ReleaseRoute); err != nil && !errors.Is(err, core.ErrNotFound) {
			s.log.Warn("workers: release a worker", zap.String("id", r.ID), zap.Error(err))
		}
	}
	if len(ids) == 0 {
		return done
	}
	s.log.Info("workers: releasing the workers of a tunnel before it changes", zap.String("tunnel", tunnel),
		zap.Int("workers", len(ids)))
	s.waitIDsGone(ctx, ids, s.now().Add(s.opts.ReleaseGrace+s.opts.DrainExtra))
	return done
}

// isClosing reports whether the profile of tunnel is about to go or be replaced (DrainTunnel).
func (s *Service) isClosing(tunnel string) bool {
	if tunnel == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing[tunnel] > 0
}

// waitIDsGone waits until none of ids has a record, or until the deadline or the end of ctx: the forced removal has
// had its time then.
func (s *Service) waitIDsGone(ctx context.Context, ids map[string]bool, deadline time.Time) {
	poll := time.NewTicker(min(s.opts.Tick, 250*time.Millisecond))
	defer poll.Stop()
	for {
		recs, err := s.d.Store.ListWorkers(ctx)
		left := 0
		for _, r := range recs {
			if ids[r.ID] {
				left++
			}
		}
		if err == nil && left == 0 {
			return
		}
		if !s.now().Before(deadline) {
			s.log.Warn("workers: workers of a tunnel are still there after their grace; the change goes on",
				zap.Int("workers", left))
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		}
	}
}

// Reroute releases, for reason route, every worker whose route the tunnels resolve otherwise now than at its start.
// A create that resolved its route before the change either recorded its worker before the list (it is listed here)
// or resolves the route again once its record is in, and sees the change (reserve).
func (s *Service) Reroute(ctx context.Context) {
	recs, err := s.d.Store.ListWorkers(ctx)
	if err != nil {
		s.log.Warn("workers: list the workers to check their routes; the reconcile does it again", zap.Error(err))
		return
	}
	for _, r := range recs {
		if r.State != contract.WorkerStopping {
			s.rerouteOne(ctx, r)
		}
	}
}

// rerouteOne releases worker r, for reason route, when its route is another now.
func (s *Service) rerouteOne(ctx context.Context, r Record) {
	router, _ := s.routes()
	route, err := router.RouteForWorker(ctx, r.Account, r.Module)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return // the module went: its drain or the reconcile removes the worker
	case err != nil:
		s.log.Warn("workers: resolve a worker's route again", zap.String("id", r.ID), zap.Error(err))
		return
	case route == r.Route:
		return
	}
	s.log.Info("workers: a worker's route changed; it is released", zap.String("module", string(r.Module)),
		zap.String("id", r.ID), zap.String("from", r.Route.Tunnel), zap.String("to", route.Tunnel))
	if err := s.Release(ctx, r.ID, contract.ReleaseRoute); err != nil && !errors.Is(err, core.ErrNotFound) {
		s.log.Warn("workers: release a worker whose route changed", zap.String("id", r.ID), zap.Error(err))
	}
}
