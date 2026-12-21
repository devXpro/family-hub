package notify

import (
	"context"
	"errors"
	"regexp"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// HubAlert is an alert of the hub's own to people of one account (docs/PUSH.md, "Hub alerts"): it names no module,
// has no switch and reports no result. The tunnels are its first source (a family's tunnel that went down).
type HubAlert struct {
	Account core.AccountID
	People  []core.PersonID // the recipients, people of Account
	// Key names the alert: it is queued once per key and person (the key stays for a week, as the item does), so a
	// caller that sends it again after a restart sends nothing twice.
	Key   string
	Title string
	Body  string
	Quiet bool          // without a sound
	TTL   time.Duration // how long it is worth delivering; 0 is an hour, at most a day
	// OwnersOnly delivers it only to people who are owners of Account when it goes out, not only when it was queued.
	OwnersOnly bool
}

// hubKeyPattern is a HubAlert's key.
var hubKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:|-]{1,96}$`)

// errHubAlert: a HubAlert breaks the rules of an item.
var errHubAlert = errors.New("notify: a hub alert needs a key and a title and a body within an item's limits")

// SendHubAlert queues a as one alert per person, delivered as a module's alert is, to every device of the person that
// takes alerts. A key and person queued before are not queued again. With pushes off it does nothing.
func (s *Service) SendHubAlert(ctx context.Context, a HubAlert) error {
	if !s.Config.On() {
		return nil
	}
	if !hubKeyPattern.MatchString(a.Key) || !text(a.Title, 1, contract.ItemMaxTitle) ||
		!text(a.Body, 0, contract.ItemMaxBody) {
		return errHubAlert
	}
	ttl := a.TTL
	if ttl <= 0 {
		ttl = time.Hour
	}
	ttl = min(ttl, itemMaxLife)
	now := s.now()
	queued := 0
	for _, p := range a.People {
		id := core.NewID("ntf")
		it := Item{ID: id, ItemID: "hub|" + a.Key + "|" + string(p), Account: a.Account, Person: p,
			Kind: contract.NotifyAlert, Hub: true, Quiet: a.Quiet, OwnersOnly: a.OwnersOnly,
			Title: cleanText(a.Title, false), Body: cleanText(a.Body, true), CreatedAt: now, TakenAt: now,
			ExpiresAt: now.Add(ttl), State: StatePending, NextAt: now, ForgetAt: now.Add(forgetAfter)}
		err := s.Store.InsertItem(ctx, it)
		switch {
		case errors.Is(err, core.ErrConflict):
			continue // queued before
		case err != nil:
			return err
		}
		queued++
	}
	if queued > 0 {
		s.log.Info("notify: a hub alert was queued", zap.String("account", string(a.Account)),
			zap.Int("people", queued))
		kick(s.wake)
	}
	return nil
}

// hubChecks are the checks of a round of a hub alert that sends: its person is still an active member of its account,
// and an owner of it for an alert to owners only (else refused person), and at the first round it has not expired. A
// hub alert has no module, switch or access list.
func (s *Service) hubChecks(ctx context.Context, it Item, now time.Time, first bool) (*Result, error) {
	p, err := s.Hub.People().Get(ctx, it.Person)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return nil, err
	}
	if err != nil || p.AccountID != it.Account || !p.Active(now) || it.OwnersOnly && p.Role != core.RoleOwner {
		return refusedWith(contract.RefusedPerson), nil
	}
	if first && !now.Before(it.ExpiresAt) {
		return &Result{State: contract.ResultExpired}, nil
	}
	return nil, nil
}
