package notify

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
)

// accessLostTimeout bounds the work of one AccessLost.
const accessLostTimeout = time.Minute

// AccessLost implements core.AccessWatcher: people of account a may no longer use module m (the owner changed who may
// use it). Every open item of theirs of m is made due now and the dispatcher woken, so that its next round, which
// checks the person's access, ends it refused (no_access): a ringing call stops, an open confirmation ends, and the
// module gets the result. It returns at once: the work runs detached from ctx (the owner's request may end first),
// bounded by accessLostTimeout and by the service's life. It may run again for the same people (people lists everyone
// without access, not only the newly left out): an item already due or done is left alone.
func (s *Service) AccessLost(ctx context.Context, a core.AccountID, m core.ModuleID, people []core.PersonID) {
	people = slices.Clone(people)
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), accessLostTimeout)
	stop := context.AfterFunc(s.ctx, cancel)
	go func() {
		defer cancel()
		defer stop()
		s.endAccess(wctx, a, m, people)
	}()
}

// endAccess is AccessLost's work: every open item of module m of people of account a is made due now, then the
// dispatcher is woken.
func (s *Service) endAccess(ctx context.Context, a core.AccountID, m core.ModuleID, people []core.PersonID) {
	n := 0
	for _, p := range people {
		open, err := s.Store.ListOpen(ctx, a, p)
		if err != nil {
			s.log.Warn("notify: cannot list the open notifications of a person left out of a module",
				zap.String("module", string(m)), zap.Error(err))
			break
		}
		for _, it := range open {
			if it.Module != m {
				continue
			}
			if err := s.dueNow(ctx, it); err != nil {
				s.log.Warn("notify: cannot end a notification of a person left out of a module",
					zap.String("notification", it.ID), zap.Error(err))
				continue
			}
			n++
		}
	}
	if n > 0 {
		s.log.Info("notify: ending the open notifications of people left out of a module",
			zap.String("module", string(m)), zap.Int("count", n))
	}
	kick(s.wake)
}

// dueNow makes open item it due now, so that its next round runs at once; an item that is done, or due already, is
// left alone. Another writer's change is read again first.
func (s *Service) dueNow(ctx context.Context, it Item) error {
	for range 5 {
		now := s.now()
		if it.State == StateDone || !it.NextAt.After(now) {
			return nil
		}
		it.NextAt = now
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

// leftOutOf reports whether the owner left the person of item it out of its module (core.ModuleRegistry.Allowed is
// false). Only that: a module switched off for the family, or a person gone or of another account than the item's,
// is not "left out" here, and those items keep their behaviour from before per-person access (the rounds' checks, the
// person's erase).
func (s *Service) leftOutOf(ctx context.Context, it Item) (bool, error) {
	p, err := s.Hub.People().Get(ctx, it.Person)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if p.AccountID != it.Account {
		return false, nil
	}
	ok, err := s.Registry.Allowed(ctx, p, it.Module)
	return !ok && err == nil, err
}

// leftOut is what a route of item it does when the owner left its person out of its module: it decides nothing and
// makes the item due now, so that its next round ends it (refused, no_access), detached from the request.
func (s *Service) leftOut(c *gin.Context, it Item) {
	if err := s.dueNow(context.WithoutCancel(c.Request.Context()), it); err != nil {
		s.log.Warn("notify: cannot make a notification due", zap.String("notification", it.ID), zap.Error(err))
	}
	kick(s.wake)
}

// publicMay reports whether a public route may go on with item it, which it found by one of its capabilities: true
// unless the owner left the item's person out of its module (leftOutOf). Then the item is leftOut and the request is
// answered as for an unknown item: charged to its client address (write: the POST bucket), 429 past the limit, else
// the one 404.
func (s *Service) publicMay(c *gin.Context, it Item, write bool) bool {
	out, err := s.leftOutOf(c.Request.Context(), it)
	if err != nil {
		s.fail(c, err)
		return false
	}
	if !out {
		return true
	}
	s.leftOut(c, it)
	if s.allowPublic(c, write) {
		notFound(c)
	}
	return false
}
