package workers

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Release lets worker id go for reason: the record says stopping, the module gets POST
// /hub/v1/workers/{id}/release in the background, and ReleaseGrace later the worker is removed whatever the module
// did. A worker released already keeps its first deadline. An unknown worker is core.ErrNotFound.
func (s *Service) Release(ctx context.Context, id, reason string) error {
	rec, fresh, err := s.d.Store.MarkWorkerReleased(ctx, id, s.now(), reason)
	if err != nil {
		return err
	}
	if !fresh {
		rec, err = s.d.Store.GetWorker(ctx, id)
		if err != nil {
			return err // gone meanwhile: core.ErrNotFound
		}
	}
	s.setDeadline(rec)
	if !fresh {
		return nil
	}
	s.log.Info("workers: releasing a worker", zap.String("module", string(rec.Module)), zap.String("id", id),
		zap.String("reason", reason))
	s.goBackground(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, s.opts.CallTimeout)
		defer cancel()
		if err := s.d.Releaser.ReleaseWorker(ctx, rec.Module, rec.Account, rec.Person, rec.ID, reason); err != nil {
			s.log.Warn("workers: the module did not take a release; the worker goes at its deadline",
				zap.String("module", string(rec.Module)), zap.String("id", id), zap.Error(err))
		}
	})
	return nil
}

// setDeadline remembers when a released worker goes at the latest: ReleaseGrace after its release.
func (s *Service) setDeadline(rec Record) {
	at := s.now()
	if rec.ReleasedAt != nil {
		at = *rec.ReleasedAt
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.deadlines[rec.ID]; !ok {
		s.deadlines[rec.ID] = at.Add(s.opts.ReleaseGrace)
	}
}

// removeDue removes every released worker whose deadline has come: the forced removal. A removal that fails is
// tried again on the next tick.
func (s *Service) removeDue(ctx context.Context) {
	now := s.now()
	var due []string
	s.mu.Lock()
	for id, at := range s.deadlines {
		if !now.Before(at) {
			due = append(due, id)
		}
	}
	s.mu.Unlock()
	for _, id := range due {
		rec, err := s.d.Store.GetWorker(ctx, id)
		if errors.Is(err, core.ErrNotFound) {
			rec = Record{ID: id} // its record went meanwhile: the container goes all the same
		} else if err != nil {
			s.log.Warn("workers: read a released worker; it is tried again", zap.String("id", id), zap.Error(err))
			continue
		}
		if err := s.d.Deployer.DeleteWorker(ctx, id); err != nil {
			s.log.Warn("workers: the forced removal of a worker failed; it is tried again", zap.String("id", id),
				zap.Error(err))
			continue
		}
		if err := s.d.Store.DeleteWorker(ctx, id); err != nil {
			s.log.Warn("workers: drop a worker's record", zap.String("id", id), zap.Error(err))
			continue
		}
		s.gone(rec)
		s.log.Info("workers: removed a released worker at its deadline", zap.String("id", id))
	}
}

// Forget implements modules.Drainer: the data of module id is gone, and the superadmin's limits of its kinds go too.
func (s *Service) Forget(ctx context.Context, id core.ModuleID) error {
	return s.d.Store.DeleteWorkerLimits(ctx, id)
}

// Drain implements modules.Drainer: before a job that replaces or stops module id, its workers are released
// (contract.ReleaseModule), and Drain returns once they are gone, or after their grace and the forced removal. Until
// done is called no new worker of the module starts.
func (s *Service) Drain(ctx context.Context, id core.ModuleID, action string) (done func()) {
	// Under the module's lock: a create either recorded its worker before (it is listed below) or sees the drain.
	unlock := s.lockModule(id)
	s.mu.Lock()
	s.draining[id]++
	s.mu.Unlock()
	recs, err := s.recordsOf(ctx, id)
	unlock()
	done = func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.draining[id]--; s.draining[id] <= 0 {
			delete(s.draining, id)
		}
	}
	if err != nil {
		s.log.Error("workers: list a module's workers before a job; the deployer removes them", zap.Error(err))
		return done
	}
	if len(recs) == 0 {
		return done
	}
	s.log.Info("workers: releasing a module's workers before a job", zap.String("module", string(id)),
		zap.String("job", action), zap.Int("workers", len(recs)))
	for _, r := range recs {
		if err := s.Release(ctx, r.ID, contract.ReleaseModule); err != nil && !errors.Is(err, core.ErrNotFound) {
			s.log.Warn("workers: release a worker", zap.String("id", r.ID), zap.Error(err))
		}
	}
	s.waitGone(ctx, id, s.now().Add(s.opts.ReleaseGrace+s.opts.DrainExtra))
	return done
}

// waitGone waits until module id has no worker records, or until the deadline: the deployer's job removes what is
// left with the module.
func (s *Service) waitGone(ctx context.Context, id core.ModuleID, deadline time.Time) {
	poll := time.NewTicker(min(s.opts.Tick, 250*time.Millisecond))
	defer poll.Stop()
	for {
		recs, err := s.recordsOf(ctx, id)
		if err == nil && len(recs) == 0 {
			return
		}
		if !s.now().Before(deadline) {
			s.log.Warn("workers: a module's workers are still there after their grace; its job goes on",
				zap.String("module", string(id)), zap.Int("workers", len(recs)))
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		}
	}
}

// reconcile holds the records against the deployer's containers: a container the hub does not know is removed, a
// record whose container is gone is dropped (one that is starting gets StartingGrace), a released worker of before a
// restart gets its deadline back, a person who may no longer use the module gets their workers released, and so does
// a worker whose way out the tunnels resolve otherwise now (Reroute); a new LAN switch alone is taken live.
func (s *Service) reconcile(ctx context.Context) {
	infos, err := s.d.Deployer.Workers(ctx)
	if err != nil {
		s.log.Warn("workers: list the deployer's workers; the next round tries again", zap.Error(err))
		return
	}
	recs, err := s.d.Store.ListWorkers(ctx)
	if err != nil {
		s.log.Warn("workers: list the records", zap.Error(err))
		return
	}
	known := make(map[string]bool, len(recs))
	for _, r := range recs {
		known[r.ID] = true
	}
	there := make(map[string]bool, len(infos))
	for _, info := range infos {
		there[info.ID] = true
		if known[info.ID] {
			continue
		}
		if err := s.d.Deployer.DeleteWorker(ctx, info.ID); err != nil {
			s.log.Warn("workers: remove a worker the hub does not know", zap.String("id", info.ID), zap.Error(err))
			continue
		}
		s.log.Info("workers: removed a worker the hub does not know", zap.String("module", info.Module),
			zap.String("id", info.ID))
	}
	now, lan := s.now(), false
	for _, r := range recs {
		switch {
		case !there[r.ID] && (r.State != contract.WorkerStarting || now.Sub(r.StartedAt) > s.opts.StartingGrace):
			if err := s.d.Store.DeleteWorker(ctx, r.ID); err != nil {
				s.log.Warn("workers: drop the record of a worker that is gone", zap.String("id", r.ID), zap.Error(err))
				continue
			}
			s.gone(r)
		case r.State == contract.WorkerStopping:
			s.setDeadline(r)
			lan = s.rerouteOne(ctx, r) || lan // released already: only its LAN switch follows
		case r.State == contract.WorkerStarting && there[r.ID] && now.Sub(r.StartedAt) > s.opts.StartingGrace:
			// Its start answered long ago, but the record was not moved on.
			if _, err := s.d.Store.MarkWorkerRunning(ctx, r.ID); err != nil {
				s.log.Warn("workers: mark a worker running", zap.String("id", r.ID), zap.Error(err))
			}
		case r.State == contract.WorkerRunning:
			ok, err := s.mayUse(ctx, r.Module, r.Account, r.Person)
			if err != nil {
				s.log.Warn("workers: check a person's access again", zap.String("id", r.ID), zap.Error(err))
				continue
			}
			if !ok {
				if err := s.Release(ctx, r.ID, contract.ReleaseAccess); err != nil && !errors.Is(err, core.ErrNotFound) {
					s.log.Warn("workers: release the worker of a person without access", zap.String("id", r.ID),
						zap.Error(err))
				}
				continue
			}
			lan = s.rerouteOne(ctx, r) || lan // a change of the tunnels that came another way than their API
		}
	}
	if lan {
		s.syncLAN(ctx)
	}
}
