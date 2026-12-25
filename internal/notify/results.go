package notify

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The results' queue: each item's result goes to its module with POST /hub/v1/notify/result until the module answers
// 2xx, after a delay that doubles up to resultRetryMax, for at most resultLife; then it is dropped with a warning. The
// queue is the items' own field, so it survives restarts.
const (
	resultRetryFirst = 5 * time.Second
	resultRetryMax   = 10 * time.Minute
	resultLife       = 24 * time.Hour
	resultBatch      = 100
)

// resultsLoop sends module m's due results every ResultsEvery and whenever kickCh fires, until ctx ends. Each module
// has its own loop, batch and timer (SR1-06): a slow module delays only its own results.
func (s *Service) resultsLoop(ctx context.Context, m core.ModuleID, kickCh <-chan struct{}) {
	t := time.NewTicker(s.opts.ResultsEvery)
	defer t.Stop()
	for {
		s.sendResults(ctx, m)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kickCh:
		}
	}
}

// sendResults sends module m's due results, at most resultBatch, one at a time.
func (s *Service) sendResults(ctx context.Context, m core.ModuleID) {
	due, err := s.Store.ListResultsDue(ctx, m, s.now(), resultBatch)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("notify: cannot list the due results", zap.String("module", string(m)), zap.Error(err))
		}
		return
	}
	for _, it := range due {
		if ctx.Err() != nil {
			return
		}
		if err := s.SendResult(ctx, it); err != nil && ctx.Err() == nil {
			s.log.Warn("notify: cannot record a result's delivery", zap.String("notification", it.ID), zap.Error(err))
		}
	}
}

// SendResult sends item it's result to its module once, and records the outcome: taken, to be sent again, or dropped
// after resultLife. A confirmation's envelope and minted bundle are forgotten once the result is taken or dropped.
func (s *Service) SendResult(ctx context.Context, it Item) error {
	if it.Result == nil || it.Module == "" {
		return nil
	}
	r := contract.NotifyResult{ID: it.ItemID, State: it.Result.State, Reason: it.Result.Reason,
		Device: it.Result.Device, At: rfc3339(it.Result.At), Confirm: it.Result.Confirm}
	sendErr := s.Modules.NotifyResult(ctx, it.Module, it.Account, it.Person, r)
	if sendErr != nil && ctx.Err() != nil {
		return nil
	}
	now := s.now()
	pending, attempts, next := false, it.ResultAttempts+1, it.ResultNextAt
	switch {
	case sendErr == nil:
		s.log.Debug("notify: the module took a result", zap.String("module", string(it.Module)),
			zap.String("notification", it.ID), zap.String("state", r.State))
	case now.Sub(it.Result.At) >= resultLife:
		s.log.Warn("notify: a module never took a result; it is dropped", zap.String("module", string(it.Module)),
			zap.String("notification", it.ID), zap.Int("attempts", attempts))
	default:
		pending, next = true, now.Add(resultBackoff(attempts))
	}
	for range 5 {
		it.ResultPending, it.ResultAttempts, it.ResultNextAt = pending, attempts, next
		if !pending && it.Result != nil && it.Result.Confirm != nil &&
			(it.Result.Confirm.Envelope != "" || it.Result.Confirm.Bundle != "") {
			// The module took the envelope and the minted bundle (or never will): the hub keeps them no longer.
			a := *it.Result.Confirm
			a.Envelope, a.Bundle = "", ""
			it.Result.Confirm = &a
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
		if !it.ResultPending {
			return nil
		}
	}
	return errors.New("notify: the item keeps changing")
}

// resultBackoff is the delay after the n-th failed delivery of a result.
func resultBackoff(n int) time.Duration {
	d := resultRetryFirst
	for i := 1; i < n && d < resultRetryMax; i++ {
		d *= 2
	}
	return min(d, resultRetryMax)
}
