// Package bundle is the hub's one connector for several services (docs/DESIGN.md, "Bundle choices"). This file is the
// choice of a person: which services they ticked for their bundle, what the card of those ticks shows, and which
// services are in the bundle right now.
package bundle

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// ErrNotShown is what Save wraps when an id is not on the person's card: errors.Is(err, ErrNotShown), or errors.As
// with *NotShownError for the id.
var ErrNotShown = errors.New("bundle: the module is not shown to the person")

// NotShownError is the refusal of Save for a module that is not shown to the person: it does not exist, is not
// running, is off or hidden for their account, they may not use it, or it is not set up for them and was never
// ticked.
type NotShownError struct{ Module core.ModuleID }

func (e *NotShownError) Error() string {
	return "bundle: the module " + string(e.Module) + " is not shown to the person"
}

// Is makes errors.Is(err, ErrNotShown) hold.
func (e *NotShownError) Is(target error) bool { return target == ErrNotShown }

// ErrAdds is what Update wraps when it was told not to add anything and the change would add a service: errors.Is(err,
// ErrAdds), or errors.As with *AddsError for the ids.
var ErrAdds = errors.New("bundle: the change adds a module to the bundle")

// AddsError is the refusal of Update with mayAdd false for a change that adds services to the bundle. Nothing was
// saved.
type AddsError struct{ Added []core.ModuleID }

func (e *AddsError) Error() string { return "bundle: the change adds modules to the bundle" }

// Is makes errors.Is(err, ErrAdds) hold.
func (e *AddsError) Is(target error) bool { return target == ErrAdds }

// Registry is what Selection needs of the modules: core.ModuleRegistry's List and May.
type Registry interface {
	List(ctx context.Context) ([]core.Module, error)
	May(ctx context.Context, p core.Person, m core.ModuleID) (bool, error)
}

// StatusCaller asks a module whether it is set up for the viewer: core.ModuleCaller's Status, the call of
// GET /api/account/modules/{id}/status. The caller bounds it with its own status timeout (10 s by default).
type StatusCaller interface {
	Status(ctx context.Context, m core.ModuleID, v core.Viewer) (contract.Status, error)
}

// Store is what Selection needs of the hub's store: core.Store's Bundles and Tx.
type Store interface {
	Bundles() core.BundleStore
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Deps are what a Selection needs.
type Deps struct {
	Registry Registry
	Store    Store
	Caller   StatusCaller
	// CardProbeTimeout bounds each status call that Card makes, so that one module that hangs does not hold the
	// Services page for the caller's whole status timeout; the call that runs out counts as not set up. Zero: no
	// bound beyond the caller's own. Effective and Update never use it: what they store must not depend on a slow
	// answer.
	CardProbeTimeout time.Duration
	// Now is the clock of UpdatedAt; time.Now when nil.
	Now core.Clock
	Log *zap.Logger // zap.NewNop() when nil
}

// Selection is the choice of each person for their bundle, and the rules that turn it into the services in the bundle.
// It is safe for concurrent use.
type Selection struct {
	reg    Registry
	store  Store
	caller StatusCaller
	probe  time.Duration
	cache  *statusCache
	now    core.Clock
	log    *zap.Logger
}

// New returns a Selection over d.
func New(d Deps) *Selection {
	s := &Selection{reg: d.Registry, store: d.Store, caller: d.Caller, probe: d.CardProbeTimeout, cache: newStatusCache(maxStatusEntries), now: d.Now, log: d.Log}
	if s.now == nil {
		s.now = time.Now
	}
	if s.log == nil {
		s.log = zap.NewNop()
	}
	return s
}

// CardModule is one service on a person's card. The card lists the services that are shown to the person, sorted by
// id.
type CardModule struct {
	ID   core.ModuleID
	Name string
	// HasIcon says the module's manifest carries an icon; the bytes and their hash are the icons route's (GET
	// /api/account/icons).
	HasIcon bool
	// Selected is whether the service is ticked: after a save the person's tick, before one it is on.
	Selected bool
	// New is a service the person's last save did not know: shown now, not in what the card showed then. Never true
	// before a first save.
	New bool
	// NeedsSetup is a service the person ticked that answered it is not set up (a failed or timed-out status call does
	// not count: that is unknown and the service shows as usual). Its setup broke or went away since. It stays on the card, so it can
	// be unticked, and in the bundle.
	NeedsSetup bool
}

// Card is what a person's Services card shows for the bundle.
type Card struct {
	// Saved says the person saved their ticks at least once, or a bundle call fixed the default for them.
	Saved   bool
	Modules []CardModule
}

// state is what the rules start from, read once.
type state struct {
	choice core.BundleChoice
	saved  bool
	// cands are the running modules the person may use, by id.
	cands []core.Module
	// setUp are the ids of cands that answered configured; read only when asked for.
	setUp map[core.ModuleID]bool
	// unknown are the ids of cands whose status call failed or timed out: neither set up nor known to be broken.
	unknown map[core.ModuleID]bool
}

// viewerOf is the Viewer of the module calls of person p.
func viewerOf(p core.Person) core.Viewer {
	return core.Viewer{Person: p, Account: core.Account{ID: p.AccountID}}
}

// candidates returns the modules that are running and that person p may use now (ModuleRegistry.May: on for their
// account, visible to it, and not left out for them), sorted by id.
func (s *Selection) candidates(ctx context.Context, p core.Person) ([]core.Module, error) {
	all, err := s.reg.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("bundle: list the modules: %w", err)
	}
	var out []core.Module
	for _, m := range all {
		if m.State != core.ModuleRunning {
			continue
		}
		may, err := s.reg.May(ctx, p, m.ID)
		if err != nil {
			return nil, fmt.Errorf("bundle: may %s use %s: %w", p.ID, m.ID, err)
		}
		if may {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(x, y core.Module) int { return cmp.Compare(x.ID, y.ID) })
	return out, nil
}

// configured asks every module of cands, at once, whether it is set up for p: the status call of
// GET /api/account/modules/{id}/status, whose Configured is what the Services page shows as set up. A module whose
// call fails is unknown: it is never set up, but it is not known to be broken either. A call that ends because ctx did
// is the caller's error, never "not set up". It returns the ids that answered configured and the ids that are unknown.
//
// With cached, a module that answered in the last 30 s is not asked again, and one whose probe failed in the last 5 s
// stays unknown without a call. Either way every answer is kept for the next read. With timeout above zero each call
// is bounded by it; one that runs out is unknown.
func (s *Selection) configured(ctx context.Context, p core.Person, cands []core.Module, timeout time.Duration,
	cached bool) (setUp, unknown map[core.ModuleID]bool, err error) {
	v := viewerOf(p)
	ok := make([]bool, len(cands))
	known := make([]bool, len(cands))
	var wg sync.WaitGroup
	for i, m := range cands {
		wg.Go(func() {
			key := statusKey{account: p.AccountID, person: p.ID, module: m.ID}
			if cached {
				if configured, answered, hit := s.cache.get(key, s.now()); hit {
					ok[i], known[i] = configured, answered
					return
				}
			}
			callCtx := ctx
			if timeout > 0 {
				var cancel context.CancelFunc
				callCtx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			st, err := s.caller.Status(callCtx, m.ID, v)
			if err != nil {
				if ctx.Err() == nil {
					s.log.Warn("bundle: a module's status failed; it is unknown", zap.String("module", string(m.ID)),
						zap.Error(err))
					s.cache.put(key, false, false, s.now())
				}
				return
			}
			ok[i], known[i] = st.Configured, true
			s.cache.put(key, st.Configured, true, s.now())
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	setUp = make(map[core.ModuleID]bool, len(cands))
	unknown = map[core.ModuleID]bool{}
	for i, m := range cands {
		switch {
		case ok[i]:
			setUp[m.ID] = true
		case !known[i]:
			unknown[m.ID] = true
		}
	}
	return setUp, unknown, nil
}

// read loads the person's choice and their candidates, and with withSetup the set-up flags of the candidates.
//
// A positive probe bounds each status call (Deps.CardProbeTimeout); cached lets the status cache answer.
func (s *Selection) read(ctx context.Context, p core.Person, withSetup bool, probe time.Duration,
	cached bool) (state, error) {
	choice, saved, err := s.store.Bundles().Get(ctx, p.AccountID, p.ID)
	if err != nil {
		return state{}, fmt.Errorf("bundle: read the choice of %s: %w", p.ID, err)
	}
	cands, err := s.candidates(ctx, p)
	if err != nil {
		return state{}, err
	}
	st := state{choice: choice, saved: saved, cands: cands}
	if withSetup {
		if st.setUp, st.unknown, err = s.configured(ctx, p, cands, probe, cached); err != nil {
			return state{}, err
		}
	}
	return st, nil
}

// ticked reports whether module id is in the person's saved ticks.
func (st state) ticked(id core.ModuleID) bool { return slices.Contains(st.choice.Modules, id) }

// shown returns the candidates on the card: the ones that are set up, and the ones the person ticked even if their
// setup broke later. Before a first save nothing is ticked.
func (st state) shown() []core.Module {
	var out []core.Module
	for _, m := range st.cands {
		if st.setUp[m.ID] || st.ticked(m.ID) {
			out = append(out, m)
		}
	}
	return out
}

// defaults returns the ids of the candidates that are set up: the bundle of a person who never chose, everything
// shown ticked. They are sorted, as cands is.
func (st state) defaults() []core.ModuleID {
	out := []core.ModuleID{}
	for _, m := range st.cands {
		if st.setUp[m.ID] {
			out = append(out, m.ID)
		}
	}
	return out
}

// inBundle returns the saved ticks that are candidates: the bundle of a person who chose, sorted by id.
func (st state) inBundle() []core.ModuleID {
	out := []core.ModuleID{}
	for _, m := range st.cands {
		if st.ticked(m.ID) {
			out = append(out, m.ID)
		}
	}
	return out
}

// Effective returns the modules in p's bundle now, sorted by id.
//
// A person who saved has ticked ∩ candidates; no module is asked, as this is on the path of every MCP request. A
// person who never saved gets the default (every candidate that is set up), asked of the modules once, and it is
// stored right away with Seen equal to it, so what shows up later is new to them and comes unticked. Two calls racing
// for the first time agree: the first stored choice wins.
func (s *Selection) Effective(ctx context.Context, p core.Person) ([]core.ModuleID, error) {
	st, err := s.read(ctx, p, false, 0, false)
	if err != nil {
		return nil, err
	}
	if st.saved {
		return st.inBundle(), nil
	}
	if st.setUp, st.unknown, err = s.configured(ctx, p, st.cands, 0, true); err != nil {
		return nil, err
	}
	def := st.defaults()
	out := def
	err = s.store.Tx(ctx, func(ctx context.Context) error {
		got, saved, err := s.store.Bundles().Get(ctx, p.AccountID, p.ID)
		if err != nil {
			return err
		}
		if saved { // a save or a racing call came first
			st.choice = got
			out = st.inBundle()
			return nil
		}
		out = def
		return s.store.Bundles().Put(ctx, p.AccountID, p.ID,
			core.BundleChoice{Modules: def, Seen: def, UpdatedAt: s.now().UTC()})
	})
	if err != nil {
		return nil, fmt.Errorf("bundle: store the default of %s: %w", p.ID, err)
	}
	return out, nil
}

// Card returns what v's Services card shows: whether they ever saved, and each service shown to them, sorted by id.
// It never writes. It asks the candidates whether they are set up.
func (s *Selection) Card(ctx context.Context, v core.Viewer) (Card, error) {
	st, err := s.read(ctx, v.Person, true, s.probe, true)
	if err != nil {
		return Card{}, err
	}
	return st.card(), nil
}

// card is the Services card of what st holds.
func (st state) card() Card {
	out := Card{Saved: st.saved, Modules: []CardModule{}}
	for _, m := range st.shown() {
		cm := CardModule{ID: m.ID, Name: m.Name, HasIcon: hasIcon(m)}
		if st.saved {
			cm.Selected = st.ticked(m.ID)
			cm.New = !slices.Contains(st.choice.Seen, m.ID)
			// Only a module that answered configured=false needs setup; one that did not answer is unknown, shown as is.
			cm.NeedsSetup = cm.Selected && !st.setUp[m.ID] && !st.unknown[m.ID]
		} else {
			cm.Selected = true // set up and shown: the default has everything ticked
		}
		out.Modules = append(out.Modules, cm)
	}
	return out
}

// hasIcon says module m's manifest carries an icon. A broken manifest has none.
func hasIcon(m core.Module) bool {
	man, err := modules.ManifestOf(m)
	return err == nil && len(man.Icon) > 0
}

// Change is what Update did: the services it put into the person's bundle and the ones it took out, both sorted and
// never nil, and the card as it is after the save.
type Change struct {
	Added   []core.ModuleID
	Removed []core.ModuleID
	Card    Card
}

// Save replaces v's ticks with ids and returns added, the ids that were not in their bundle before (Effective), sorted:
// the API asks for a Face ID step-up when it is not empty. It is Update with the adding allowed.
func (s *Selection) Save(ctx context.Context, v core.Viewer, ids []core.ModuleID) ([]core.ModuleID, error) {
	ch, err := s.Update(ctx, v, ids, true)
	return ch.Added, err
}

// Update replaces v's ticks with ids. It refuses an id that is not shown to the person with a *NotShownError, and
// then changes nothing. With mayAdd false it also refuses, with an *AddsError and no change, a list that would put a
// service into the bundle that is not in it now (Effective); a list that only takes services out passes. Which
// services are in the bundle now is read once, for both the refusal and the save, in one transaction with the save
// and after the status calls: a change that landed while the modules were asked (the person's own removal) is what
// the decision is made against, so a PUT that read the ticks before it cannot write a removed service back without a
// step-up. What the card showed is kept as Seen, so nothing it showed is new next time.
//
// Update never reads the status cache (what it stores must rest on fresh answers), and after a save it drops what the
// cache kept for the person.
//
// Ticks of modules that are not candidates now (stopped for an update, switched off, the person left out) are not on
// the card and so not in ids; Update keeps them as they were, so they come back with the module.
func (s *Selection) Update(ctx context.Context, v core.Viewer, ids []core.ModuleID, mayAdd bool) (Change, error) {
	p := v.Person
	st, err := s.read(ctx, p, true, 0, false) // the status calls, outside the transaction
	if err != nil {
		return Change{}, err
	}
	var ch Change
	err = s.store.Tx(ctx, func(ctx context.Context) error {
		choice, saved, err := s.store.Bundles().Get(ctx, p.AccountID, p.ID)
		if err != nil {
			return fmt.Errorf("bundle: read the choice of %s: %w", p.ID, err)
		}
		st.choice, st.saved = choice, saved
		if ch, err = st.update(ids, mayAdd, s.now().UTC()); err != nil {
			return err
		}
		if err := s.store.Bundles().Put(ctx, p.AccountID, p.ID, st.choice); err != nil {
			return fmt.Errorf("bundle: save the choice of %s: %w", p.ID, err)
		}
		return nil
	})
	if err != nil {
		return Change{}, err
	}
	s.cache.forget(p.AccountID, p.ID) // the person changed their ticks: what they read next is asked afresh
	ch.Card = st.card()
	return ch, nil
}

// update works out the change of st to ids, refusing it as Update does, and leaves the new choice in st, made at now.
func (st *state) update(ids []core.ModuleID, mayAdd bool, now time.Time) (Change, error) {
	shown := st.shown()
	want := make([]core.ModuleID, 0, len(ids))
	for _, id := range ids {
		if !slices.ContainsFunc(shown, func(m core.Module) bool { return m.ID == id }) {
			return Change{}, &NotShownError{Module: id}
		}
		want = append(want, id)
	}
	slices.Sort(want)
	want = slices.Compact(want)

	before := st.defaults() // the bundle of a person who never chose is the default, not what is stored
	if st.saved {
		before = st.inBundle()
	}
	ch := Change{Added: []core.ModuleID{}, Removed: []core.ModuleID{}}
	for _, id := range want {
		if !slices.Contains(before, id) {
			ch.Added = append(ch.Added, id)
		}
	}
	for _, id := range before {
		if !slices.Contains(want, id) {
			ch.Removed = append(ch.Removed, id)
		}
	}
	if !mayAdd && len(ch.Added) > 0 {
		return Change{}, &AddsError{Added: ch.Added}
	}

	seen := make([]core.ModuleID, len(shown))
	for i, m := range shown {
		seen[i] = m.ID
	}
	keep := slices.Clone(want)
	for _, id := range st.choice.Modules {
		if !slices.Contains(seen, id) { // not a candidate now: not on the card, so the person did not untick it
			keep = append(keep, id)
			seen = append(seen, id) // they ticked it once, so it is not new when it comes back
		}
	}
	st.choice, st.saved = core.BundleChoice{Modules: keep, Seen: seen, UpdatedAt: now}, true
	return ch, nil
}
