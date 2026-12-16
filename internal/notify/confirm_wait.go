package notify

import (
	"context"
	"time"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// confirmPoll is how often OpenConfirm reads the store while it waits.
const confirmPoll = 100 * time.Millisecond

// OpenConfirm returns the hub's id (ntf_…, the id of GET /api/me/confirms/{id} and of the push) of the open
// confirmation that module m wrote as its outbox item itemID for person p of account a (contract.TabActionResult's
// confirm), waiting up to wait for the module's outbox loop to take it and for its devices to be chosen. Only an item
// the hub took at or after since (the start of the request whose answer names it) counts, so an answer cannot name a
// confirmation that was already waiting, e.g. an assistant's request. It returns "" when the hub does not hold such a
// confirmation by then: none was taken, the item is another module's, person's or kind, it was taken before since,
// or it has ended. It reads the store only and never asks the module. This is defence in depth: the phone checks the
// confirmation it opens itself (docs/CONTRACT.md, "A confirmation in place").
func (s *Service) OpenConfirm(ctx context.Context, m core.ModuleID, a core.AccountID, p core.PersonID, itemID string,
	since time.Time, wait time.Duration) (string, error) {
	since = since.UTC().Truncate(time.Millisecond) // the store keeps TakenAt to the millisecond
	deadline := time.Now().Add(wait)
	for {
		open, err := s.Store.ListOpen(ctx, a, p)
		if err != nil {
			return "", err
		}
		now := s.now()
		for _, it := range open {
			if it.Module == m && it.ItemID == itemID && it.Kind == contract.NotifyConfirm && it.Confirm != nil &&
				it.Confirm.Admitted && it.State != StateDone && now.Before(it.ExpiresAt) && !it.TakenAt.Before(since) {
				return it.ID, nil
			}
		}
		left := time.Until(deadline)
		if left <= 0 {
			return "", nil
		}
		t := time.NewTimer(min(confirmPoll, left))
		select {
		case <-ctx.Done():
			t.Stop()
			return "", ctx.Err()
		case <-t.C:
		}
	}
}
