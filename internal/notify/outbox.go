package notify

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The pace of an outbox loop.
const (
	pollRetryFirst = time.Second // after a failed poll, doubled each time
	pollRetryMax   = time.Minute
	pollStoreRetry = 5 * time.Second // after the hub could not store an answer
	pollMinGap     = time.Second     // between two empty answers of a module that does not wait
)

// outboxLoop is the running poll of one module's outbox.
type outboxLoop struct {
	cancel context.CancelFunc
}

// syncLoops runs one outbox loop per running module whose manifest declares notify, and stops the others.
func (s *Service) syncLoops(ctx context.Context) {
	mods, err := s.Registry.List(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("notify: cannot list the modules", zap.Error(err))
		}
		return
	}
	want := map[core.ModuleID]bool{}
	for _, m := range mods {
		if m.State != core.ModuleRunning {
			continue
		}
		if man, err := modules.ManifestOf(m); err == nil && len(man.Notify) > 0 {
			want[m.ID] = true
		}
	}
	s.loopMu.Lock()
	defer s.loopMu.Unlock()
	for id, l := range s.loops {
		if !want[id] {
			l.cancel()
			delete(s.loops, id)
		}
	}
	for id := range want {
		if s.loops[id] != nil || ctx.Err() != nil {
			continue
		}
		lctx, cancel := context.WithCancel(ctx)
		s.loops[id] = &outboxLoop{cancel: cancel}
		s.wg.Go(func() { s.pollOutbox(lctx, id) })
	}
}

// pollOutbox asks module m for its outbox, stores the items and acknowledges them, one request at a time, until ctx
// ends. A module that fails is asked again after a delay that doubles up to pollRetryMax.
func (s *Service) pollOutbox(ctx context.Context, m core.ModuleID) {
	log := s.log.With(zap.String("module", string(m)))
	var delay time.Duration
	fails := 0
	for {
		if delay > 0 {
			t := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
		if ctx.Err() != nil {
			return
		}
		started := time.Now()
		out, err := s.Modules.Outbox(ctx, m, s.opts.OutboxWait)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			fails++
			delay = pollRetryFirst << min(fails-1, 6)
			delay = min(delay, pollRetryMax)
			if fails == 1 {
				log.Warn("notify: the module's outbox does not answer; asking again later", zap.Error(err))
			}
			continue
		}
		if fails > 0 {
			log.Info("notify: the module's outbox answers again", zap.Int("failures", fails))
		}
		fails, delay = 0, 0
		items := out.Items
		if len(items) > contract.OutboxMaxItems {
			items = items[:contract.OutboxMaxItems]
		}
		ids, err := s.Take(ctx, m, items)
		if len(ids) > 0 {
			if aerr := s.Modules.OutboxAck(ctx, m, ids); aerr != nil && ctx.Err() == nil {
				log.Warn("notify: the module did not take the acknowledgement; its items come again and are dropped "+
					"as known", zap.Error(aerr))
			}
			kick(s.wake)
		}
		if err != nil {
			if ctx.Err() == nil {
				log.Warn("notify: cannot store the module's items", zap.Error(err))
			}
			delay = pollStoreRetry
			continue
		}
		if len(items) == 0 && time.Since(started) < pollMinGap {
			delay = pollMinGap
		}
	}
}

// Take stores the outbox items of module m and returns the ids to acknowledge: every item stored now or before.
// Each is checked against the contract first; one that breaks a rule, or of a kind the manifest does not declare, is
// stored already refused, and so is every item of a hub that sends no pushes. An item whose id, account or person is
// not well formed cannot get a result: it is acknowledged and dropped with a warning. On a store error the ids taken
// so far come back with it.
func (s *Service) Take(ctx context.Context, m core.ModuleID, items []contract.OutboxItem) ([]string, error) {
	if len(items) == 0 {
		return nil, nil
	}
	_, man, err := s.Registry.Get(ctx, m)
	if err != nil {
		return nil, err
	}
	now := s.now()
	var ids []string
	for _, oi := range items {
		oi = cleanItem(oi)
		if !reportable(oi) {
			s.log.Warn("notify: dropped an outbox item without a valid id, account or person",
				zap.String("module", string(m)))
			ids = append(ids, oi.ID)
			continue
		}
		created, _ := time.Parse(time.RFC3339, oi.CreatedAt)
		it := Item{ID: core.NewID("ntf"), Module: m, ItemID: oi.ID, Account: core.AccountID(oi.Account),
			Person: core.PersonID(oi.Person), Kind: oi.Kind, Title: oi.Title, Subtitle: oi.Subtitle, Body: oi.Body,
			Speech: oi.Speech, URL: oi.URL, Urgent: oi.Urgent, RingFor: oi.RingFor, CreatedAt: created.UTC(),
			ExpiresAt: lifeOf(oi), TakenAt: now, State: StatePending, NextAt: now, ForgetAt: now.Add(forgetAfter)}
		reason := refusal(oi, man.Notify)
		if reason == "" && !s.Config.On() {
			reason = contract.RefusedDisabled
		}
		if reason != "" {
			s.finish(&it, Result{State: contract.ResultRefused, Reason: reason}, now)
			s.log.Info("notify: refused an outbox item", zap.String("module", string(m)),
				zap.String("notification", it.ID), zap.String("reason", reason))
		}
		err := s.Store.InsertItem(ctx, it)
		if errors.Is(err, core.ErrConflict) {
			ids = append(ids, oi.ID) // taken before: acknowledged again, never sent twice
			continue
		}
		if err != nil {
			return ids, err
		}
		s.log.Debug("notify: took an outbox item", zap.String("module", string(m)), zap.String("notification", it.ID),
			zap.String("kind", it.Kind))
		ids = append(ids, oi.ID)
	}
	return ids, nil
}
