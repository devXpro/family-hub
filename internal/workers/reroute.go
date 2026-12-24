package workers

// A worker's way out is fixed for its life: the tunnels resolve its route once, when the worker starts (Create), the
// record keeps it, and the desired tunnel state carries it (TunnelRoutes) until the record goes. A change of the
// tunnels that would move a worker's traffic another way (its tunnel or its kill switch) releases the worker instead
// (contract.ReleaseRoute): the module saves what it must and ends the session with that reason, and its next worker
// takes the new way. Its LAN switch alone moves nothing, it only says which private destinations the deployer's
// firewall lets through, so it follows a change live: the record takes it and the desired state goes again.
//   - DrainTunnel: before a tunnel's profile goes or is replaced, the workers through it are released and the change
//     waits until they are gone, so none of their packets takes another way meanwhile, and no worker starts through
//     the tunnel until the change is stored and sent;
//   - Reroute: after any other change (a family's tick, a switch, a row of the hub's tunnel), the workers whose way
//     the tunnels resolve otherwise now are released; their route stays in the desired state until they go. A worker
//     whose route differs only in LAN keeps running with the new LAN. The reconcile does the same every
//     ReconcileEvery, for a change that came another way.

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

// Reroute releases, for reason route, every worker whose way out the tunnels resolve otherwise now than at its start,
// and gives every worker, a released one too, its LAN switch as it is now (rerouteOne). A create that resolved its
// route before the change either recorded its worker before the list (it is listed here) or resolves the route again
// once its record is in, and sees the change (reserve).
func (s *Service) Reroute(ctx context.Context) {
	recs, err := s.d.Store.ListWorkers(ctx)
	if err != nil {
		s.log.Warn("workers: list the workers to check their routes; the reconcile does it again", zap.Error(err))
		return
	}
	lan := false
	for _, r := range recs {
		lan = s.rerouteOne(ctx, r) || lan
	}
	if lan {
		s.syncLAN(ctx)
	}
}

// rerouteOne compares worker r's route with the one the tunnels resolve now. Another tunnel or kill switch releases
// it, for reason route (a worker that is stopping already is left to go); another LAN switch alone is stored in its
// record, and true says so: the caller sends the desired state again (syncLAN).
func (s *Service) rerouteOne(ctx context.Context, r Record) (lan bool) {
	router, _ := s.routes()
	route, err := router.RouteForWorker(ctx, r.Account, r.Module)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return false // the module went: its drain or the reconcile removes the worker
	case err != nil:
		s.log.Warn("workers: resolve a worker's route again", zap.String("id", r.ID), zap.Error(err))
		return false
	case route == r.Route:
		return false
	case route.Tunnel == r.Route.Tunnel && route.KillSwitch == r.Route.KillSwitch:
		// Only the home network opens or closes: the same way out, so the worker goes on.
		if err := s.d.Store.SetWorkerLAN(ctx, r.ID, route.LAN); err != nil {
			s.log.Warn("workers: store a worker's LAN switch; the reconcile tries again", zap.String("id", r.ID),
				zap.Error(err))
			return false
		}
		s.log.Info("workers: a worker's LAN switch changed; it goes on", zap.String("module", string(r.Module)),
			zap.String("id", r.ID), zap.Bool("lan", route.LAN))
		return true
	case r.State == contract.WorkerStopping:
		return false
	}
	s.log.Info("workers: a worker's route changed; it is released", zap.String("module", string(r.Module)),
		zap.String("id", r.ID), zap.String("from", r.Route.Tunnel), zap.String("to", route.Tunnel))
	if err := s.Release(ctx, r.ID, contract.ReleaseRoute); err != nil && !errors.Is(err, core.ErrNotFound) {
		s.log.Warn("workers: release a worker whose route changed", zap.String("id", r.ID), zap.Error(err))
	}
	return false
}

// syncLAN sends the desired tunnel state with the workers' new LAN switches to the deployer, whose firewall applies
// them to the running workers; one that does not go now goes with the tunnels' next round.
func (s *Service) syncLAN(ctx context.Context) {
	if _, sync := s.routes(); sync != nil {
		if err := sync.Sync(ctx); err != nil {
			s.log.Warn("workers: send the workers' new LAN switches to the deployer", zap.Error(err))
		}
	}
}
