package notify

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"
	"golang.org/x/time/rate"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// The pace of an outbox loop.
const (
	pollRetryFirst = time.Second // after a failed poll, doubled each time
	pollRetryMax   = time.Minute
	pollStoreRetry = 5 * time.Second // after the hub could not store an answer, or the module took no acknowledgement
	pollMinGap     = time.Second     // between two empty answers of a module that does not wait
	pollOpenWait   = 10 * time.Second
)

// The intake of a module's outbox (SR1-01): the hub takes at most intakeBurst items at once and intakeRate a second
// after that, and does not ask a module that has more than maxOpen items open in the hub. What it does not take stays
// in the module's outbox, which is the module's own storage, until the hub asks again.
const (
	intakeBurst = 100
	intakeRate  = rate.Limit(1) // 60 a minute
	maxOpen     = 500
)

// outboxLoop is the running poll of one module's outbox and its results loop.
type outboxLoop struct {
	cancel  context.CancelFunc
	results chan struct{} // wakes the results loop
}

// syncLoops runs one outbox loop and one results loop per running module whose manifest declares notify, and stops
// the others.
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
		l := &outboxLoop{cancel: cancel, results: make(chan struct{}, 1)}
		s.loops[id] = l
		if s.intake[id] == nil {
			s.intake[id] = rate.NewLimiter(intakeRate, intakeBurst)
		}
		lim := s.intake[id]
		s.wg.Go(func() { s.pollOutbox(lctx, id, lim) })
		s.wg.Go(func() { s.resultsLoop(lctx, id, l.results) })
	}
}

// kickResults wakes the results loop of module m, if it runs.
func (s *Service) kickResults(m core.ModuleID) {
	s.loopMu.Lock()
	defer s.loopMu.Unlock()
	if l := s.loops[m]; l != nil {
		kick(l.results)
	}
}

// pollOutbox asks module m for its outbox, stores the items and acknowledges them, one request at a time, until ctx
// ends. It takes only what the module's intake bucket lim allows and acknowledges only that, and waits while the
// bucket is empty or the module has more than maxOpen items open. A module that fails is asked again after a delay
// that doubles up to pollRetryMax.
func (s *Service) pollOutbox(ctx context.Context, m core.ModuleID, lim *rate.Limiter) {
	log := s.log.With(zap.String("module", string(m)))
	var delay time.Duration
	fails, full := 0, false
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
		delay = 0
		open, err := s.Store.CountOpen(ctx, m, maxOpen+1)
		switch {
		case err != nil:
			if ctx.Err() == nil {
				log.Warn("notify: cannot count the module's open items", zap.Error(err))
			}
			delay = pollStoreRetry
			continue
		case open > maxOpen:
			if !full {
				log.Warn("notify: the module has too many open items; its outbox waits", zap.Int("open", open))
			}
			full, delay = true, pollOpenWait
			continue
		}
		full = false
		if wait := tokenWait(lim, s.now()); wait > 0 {
			delay = wait
			continue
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
		fails = 0
		items := out.Items
		if len(items) > contract.OutboxMaxItems {
			items = items[:contract.OutboxMaxItems]
		}
		now := s.now()
		if allowed := int(lim.TokensAt(now)); len(items) > allowed {
			log.Debug("notify: the module's intake is full; the rest of its answer waits in its outbox",
				zap.Int("taken", allowed), zap.Int("answered", len(items)))
			items = items[:allowed]
		}
		lim.AllowN(now, len(items))
		ids, err := s.Take(ctx, m, items)
		if len(ids) > 0 {
			if aerr := s.Modules.OutboxAck(ctx, m, ids); aerr != nil && ctx.Err() == nil {
				log.Warn("notify: the module did not take the acknowledgement; its items come again and are dropped "+
					"as known", zap.Error(aerr))
				delay = pollStoreRetry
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
		if delay == 0 && len(items) == 0 && time.Since(started) < pollMinGap {
			delay = pollMinGap
		}
	}
}

// liveOf is the session id of an item's live field, or "".
func liveOf(oi contract.OutboxItem) string {
	if oi.Live == nil {
		return ""
	}
	return oi.Live.Session
}

// tokenWait is how long until lim has an item to take at now; 0 when it has one.
func tokenWait(lim *rate.Limiter, now time.Time) time.Duration {
	t := lim.TokensAt(now)
	if t >= 1 {
		return 0
	}
	return time.Duration((1 - t) / float64(lim.Limit()) * float64(time.Second))
}

// Take stores the outbox items of module m and returns the ids to acknowledge: every item stored now or before.
// Each is cleaned (cleanItem; a confirmation is kept exactly as written) and checked against the contract first; one
// that breaks a rule, or of a kind the
// manifest does not declare, is stored already refused, and so is every item of a hub that sends no pushes. An item
// whose id, account or person is not well formed cannot get a result: it is acknowledged and dropped with a warning.
// On a store error the ids taken so far come back with it.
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
		if oi.Kind != contract.NotifyConfirm {
			oi = cleanItem(oi) // a confirmation is refused rather than cleaned (refusal)
		}
		if !reportable(oi) {
			s.log.Warn("notify: dropped an outbox item without a valid id, account or person",
				zap.String("module", string(m)))
			ids = append(ids, oi.ID)
			continue
		}
		created, _ := time.Parse(time.RFC3339, oi.CreatedAt)
		it := Item{ID: core.NewID("ntf"), Module: m, ItemID: oi.ID, Account: core.AccountID(oi.Account),
			Person: core.PersonID(oi.Person), Kind: oi.Kind, Title: oi.Title, Subtitle: oi.Subtitle, Body: oi.Body,
			Speech: oi.Speech, URL: oi.URL, Live: liveOf(oi), Urgent: oi.Urgent, RingFor: oi.RingFor, CreatedAt: created.UTC(),
			ExpiresAt: lifeOf(oi), TakenAt: now, State: StatePending, NextAt: now, ForgetAt: now.Add(forgetAfter)}
		if oi.Kind == contract.NotifyConfirm {
			it.Confirm = &Confirm{Item: oi}
			if oi.Bundle != nil {
				it.Confirm.KID = confirm.BundleKID(oi.Bundle.Value)
			}
		}
		reason := refusal(oi, man.Notify)
		if reason == "" && oi.Kind == contract.NotifyConfirm && confirm.CheckClock(oi, now) != nil {
			reason = contract.RefusedInvalid // the hub's clock bounds a confirmation's life, not the module's
		}
		if reason == "" && oi.Mint != nil && confirm.CheckMintForms(*oi.Mint, man.Forms) != nil {
			reason = contract.RefusedInvalid // a mint makes a bundle of one of the module's own forms
		}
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
			ids = append(ids, oi.ID) // taken before: acknowledged again, not stored twice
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
