package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/core"
)

// MaxAccessPeople caps the people of one module's access list.
const MaxAccessPeople = 100

// Access modes as the API and the audit name them.
const (
	AccessAll      = "all"
	AccessSelected = "selected"
)

// AllowedBy reports whether person p may use the module of row am, apart from whether it is on (am.Enabled): false
// for a person of another account than the row's; true for the account's owner; true while the module is open to the
// whole family; otherwise whether the owner picked p. The zero row (an account without a row of the module, as a
// lookup in Switches returns it) is the whole family.
//
// The zero row carries no account, so it cannot tell p's account from another: am must be a row of p's own account
// (read for p.AccountID, or looked up in Switches(p.AccountID)), never one of a map of another account's rows, or a
// person of that other account passes as "the whole family".
func AllowedBy(am core.AccountModule, p core.Person) bool {
	if am.AccountID != "" && am.AccountID != p.AccountID {
		return false
	}
	if p.Role == core.RoleOwner || !am.Access.Selected {
		return true
	}
	return slices.Contains(am.Access.People, p.ID)
}

// Allowed implements core.ModuleRegistry: whether person p may use module id apart from whether it is on for p's
// account (Enabled). The owner always; without a row of the module, the whole family.
func (s *Service) Allowed(ctx context.Context, p core.Person, id core.ModuleID) (bool, error) {
	if p.Role == core.RoleOwner {
		return true, nil
	}
	am, err := s.st.Modules().GetAccountModule(ctx, p.AccountID, id)
	if errors.Is(err, core.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("modules: switch of %s: %w", id, err)
	}
	return AllowedBy(am, p), nil
}

// May implements core.ModuleRegistry: whether person p may use module id now, Enabled for p's account and Allowed
// for p, from one read of the module and one of its row.
func (s *Service) May(ctx context.Context, p core.Person, id core.ModuleID) (bool, error) {
	am, ok, err := s.visibleSwitch(ctx, p.AccountID, id)
	if err != nil || !ok {
		return false, err
	}
	return am.Enabled && AllowedBy(am, p), nil
}

// visibleSwitch returns account a's row of module id; ok is false when the module does not exist, is hidden from a
// or a has no row of it.
func (s *Service) visibleSwitch(ctx context.Context, a core.AccountID, id core.ModuleID) (core.AccountModule, bool,
	error) {
	m, err := s.st.Modules().Get(ctx, id)
	if errors.Is(err, core.ErrNotFound) {
		return core.AccountModule{}, false, nil
	}
	if err != nil {
		return core.AccountModule{}, false, fmt.Errorf("modules: get %s: %w", id, err)
	}
	return s.switchIn(ctx, m, a)
}

// switchIn is visibleSwitch of the record m.
func (s *Service) switchIn(ctx context.Context, m core.Module, a core.AccountID) (core.AccountModule, bool, error) {
	if !Visible(m, a) {
		return core.AccountModule{}, false, nil
	}
	am, err := s.st.Modules().GetAccountModule(ctx, a, m.ID)
	if errors.Is(err, core.ErrNotFound) {
		return core.AccountModule{}, false, nil
	}
	if err != nil {
		return core.AccountModule{}, false, fmt.Errorf("modules: switch of %s: %w", m.ID, err)
	}
	return am, true, nil
}

// mayIn is May for the record m (bundleRegistry): the bundle has the record already.
func (s *Service) mayIn(ctx context.Context, p core.Person, m core.Module) (bool, error) {
	am, ok, err := s.switchIn(ctx, m, p.AccountID)
	if err != nil || !ok {
		return false, err
	}
	return am.Enabled && AllowedBy(am, p), nil
}

// SetAccess sets who in account a may use module id, by actor from ip, and returns the access as stored and the
// people of a without access after the change. The module must exist and be visible to a, else core.ErrNotFound; it
// may be switched off. With acc.Selected the list must name people of a only and at most MaxAccessPeople ids (else
// ErrInvalid); the owners are dropped from it (they always have access), and so are duplicates, and it is sorted;
// without it the list is dropped.
//
// In one transaction it writes the row (an off one when a has none and the access is selected; with the whole family
// and no row it writes none, as the absent row already reads so), then, for every person of a without access
// after the change (not only the newly excluded, so leftovers are swept too), revokes their live grants of the module
// with their tokens, of every client, and deletes their tab pin of it, and audits ActionAccess. Nothing else of
// those people is touched: the module keeps their data, their setup and their notification switches stay.
func (s *Service) SetAccess(ctx context.Context, a core.AccountID, id core.ModuleID, acc core.ModuleAccess,
	actor core.PersonID, ip string) (core.ModuleAccess, []core.PersonID, error) {
	m, err := s.st.Modules().Get(ctx, id)
	if err != nil {
		return core.ModuleAccess{}, nil, fmt.Errorf("modules: get %s: %w", id, err)
	}
	if !Visible(m, a) {
		return core.ModuleAccess{}, nil, fmt.Errorf("modules: %s is not visible to the account: %w", id, core.ErrNotFound)
	}
	if len(acc.People) > MaxAccessPeople {
		return core.ModuleAccess{}, nil, fmt.Errorf("modules: at most %d people may be picked: %w", MaxAccessPeople,
			ErrInvalid)
	}
	now := s.now()
	var (
		stored  core.ModuleAccess
		without []core.PersonID
	)
	err = s.st.Tx(ctx, func(ctx context.Context) error {
		people, err := s.st.People().ListByAccount(ctx, a)
		if err != nil {
			return fmt.Errorf("modules: list the people: %w", err)
		}
		stored, err = normalAccess(acc, people)
		if err != nil {
			return err
		}
		am, err := s.st.Modules().GetAccountModule(ctx, a, id)
		found := err == nil
		if errors.Is(err, core.ErrNotFound) {
			am, err = core.AccountModule{AccountID: a, ModuleID: id}, nil
		}
		if err != nil {
			return fmt.Errorf("modules: switch of %s: %w", id, err)
		}
		am.Access, am.UpdatedAt = stored, now
		// Without a row the module is already open to the whole family; a row would only put the module in the
		// account's erase set.
		if found || stored.Selected {
			if err := s.st.Modules().SetAccountModule(ctx, am); err != nil {
				return fmt.Errorf("modules: set the access of %s: %w", id, err)
			}
		}
		without = nil
		out := map[core.PersonID]bool{}
		for _, p := range people {
			if !AllowedBy(am, p) {
				without = append(without, p.ID)
				out[p.ID] = true
			}
		}
		revoked, err := s.revokeOf(ctx, a, id, out, now)
		if err != nil {
			return err
		}
		for _, p := range without {
			if err := s.st.TabPins().Set(ctx, a, p, id, false); err != nil {
				return fmt.Errorf("modules: unpin %s: %w", id, err)
			}
		}
		mode := AccessAll
		if stored.Selected {
			mode = AccessSelected
		}
		detail := map[string]string{"mode": mode, "people": fmt.Sprint(len(stored.People)),
			"revoked": fmt.Sprint(revoked)}
		return s.st.Audit().Append(ctx, actorname.Stamp(ctx, s.st.People(), core.AuditEntry{At: now, AccountID: a,
			Actor: actor, Action: ActionAccess, Target: string(id), Detail: detail, IP: ip}))
	})
	if err != nil {
		return core.ModuleAccess{}, nil, err
	}
	return stored, without, nil
}

// normalAccess is acc as stored: without Selected no list; with it the people of acc that are people of the account
// and not its owners, once each, sorted, and never nil. A person of another account (or none) is ErrInvalid.
func normalAccess(acc core.ModuleAccess, people []core.Person) (core.ModuleAccess, error) {
	if !acc.Selected {
		return core.ModuleAccess{}, nil
	}
	byID := make(map[core.PersonID]core.Person, len(people))
	for _, p := range people {
		byID[p.ID] = p
	}
	list := []core.PersonID{}
	for _, id := range acc.People {
		p, ok := byID[id]
		if !ok {
			return core.ModuleAccess{}, fmt.Errorf("modules: the list names someone who is not a person of the "+
				"account: %w", ErrInvalid)
		}
		if p.Role != core.RoleOwner {
			list = append(list, id)
		}
	}
	slices.Sort(list)
	return core.ModuleAccess{Selected: true, People: slices.Compact(list)}, nil
}

// revokeOf revokes the live grants of module id that people of account a hold, with their tokens, and returns how
// many it revoked.
func (s *Service) revokeOf(ctx context.Context, a core.AccountID, id core.ModuleID, people map[core.PersonID]bool,
	now time.Time) (int, error) {
	if len(people) == 0 {
		return 0, nil
	}
	grants, err := s.st.OAuth().ListGrantsByAccount(ctx, a)
	if err != nil {
		return 0, fmt.Errorf("modules: list the grants: %w", err)
	}
	n := 0
	for _, g := range grants {
		if g.ResourceID != id || g.RevokedAt != nil || !people[g.PersonID] {
			continue
		}
		if err := s.st.OAuth().RevokeGrant(ctx, g.ID, now); err != nil {
			return 0, fmt.Errorf("modules: revoke a grant of %s: %w", id, err)
		}
		n++
	}
	return n, nil
}
