package bundle_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/bundle"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// registry is a fake bundle.Registry: the modules in the order they were added, and the people each one refuses.
type registry struct {
	mu      sync.Mutex
	mods    []core.Module
	refused map[core.ModuleID]map[core.PersonID]bool
	err     error
}

func (r *registry) List(context.Context) ([]core.Module, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]core.Module(nil), r.mods...), r.err
}

func (r *registry) May(_ context.Context, p core.Person, m core.ModuleID) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.refused[m][p.ID], nil
}

func (r *registry) set(id core.ModuleID, state core.ModuleState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.mods {
		if r.mods[i].ID == id {
			r.mods[i].State = state
		}
	}
}

func (r *registry) refuse(id core.ModuleID, p core.PersonID, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refused[id] == nil {
		r.refused[id] = map[core.PersonID]bool{}
	}
	r.refused[id][p] = on
}

type env struct {
	t      *testing.T
	st     *admintest.Store
	reg    *registry
	caller *admintest.Caller
	sel    *bundle.Selection
	now    time.Time
	alice  core.Person
	bob    core.Person
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, st: admintest.NewStore(), caller: admintest.NewCaller(),
		reg:   &registry{refused: map[core.ModuleID]map[core.PersonID]bool{}},
		now:   time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
		alice: core.Person{ID: "p_alice", AccountID: "acc_a", Name: "Alice", Role: core.RoleOwner},
		bob:   core.Person{ID: "p_bob", AccountID: "acc_a", Name: "Bob", Role: core.RoleMember}}
	e.sel = bundle.New(bundle.Deps{Registry: e.reg, Store: e.st, Caller: e.caller, Now: func() time.Time { return e.now }})
	return e
}

// module adds a running module; its status for the account says setUp.
func (e *env) module(id core.ModuleID, setUp bool) {
	e.t.Helper()
	m := core.Module{ID: id, Name: "Module " + string(id), State: core.ModuleRunning}
	e.reg.mu.Lock()
	e.reg.mods = append(e.reg.mods, m)
	e.reg.mu.Unlock()
	e.setUp(id, setUp)
}

// setUp changes what the module says and moves the clock past the status cache, so the next read asks it.
func (e *env) setUp(id core.ModuleID, on bool) {
	e.now = e.now.Add(time.Minute)
	e.caller.SetStatus(id, "acc_a", contract.Status{Configured: on, Healthy: true})
}

func (e *env) viewer(p core.Person) core.Viewer {
	return core.Viewer{Person: p, Account: core.Account{ID: p.AccountID}}
}

func (e *env) effective(p core.Person) []core.ModuleID {
	e.t.Helper()
	got, err := e.sel.Effective(e.t.Context(), p)
	require.NoError(e.t, err)
	return got
}

func (e *env) card(p core.Person) bundle.Card {
	e.t.Helper()
	c, err := e.sel.Card(e.t.Context(), e.viewer(p))
	require.NoError(e.t, err)
	return c
}

func (e *env) save(p core.Person, ids ...core.ModuleID) []core.ModuleID {
	e.t.Helper()
	added, err := e.sel.Save(e.t.Context(), e.viewer(p), ids)
	require.NoError(e.t, err)
	return added
}

func (e *env) stored(p core.Person) (core.BundleChoice, bool) {
	e.t.Helper()
	c, ok, err := e.st.Bundles().Get(e.t.Context(), p.AccountID, p.ID)
	require.NoError(e.t, err)
	return c, ok
}

func (e *env) statusCalls() int {
	n := 0
	for _, c := range e.caller.Calls() {
		if c.Method == "Status" {
			n++
		}
	}
	return n
}

func ids(s ...core.ModuleID) []core.ModuleID { return append([]core.ModuleID{}, s...) }

func cardIDs(c bundle.Card) []core.ModuleID {
	out := []core.ModuleID{}
	for _, m := range c.Modules {
		out = append(out, m.ID)
	}
	return out
}

// TestDefaultIsEverySetUpModule: a person who never chose has every running, allowed, set-up module, and it is
// written down at once with Seen equal to it.
func TestDefaultIsEverySetUpModule(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.module("calendar", false) // not set up
	e.module("stopped", true)
	e.reg.set("stopped", core.ModuleStopped)
	e.module("refused", true)
	e.reg.refuse("refused", e.alice.ID, true)

	assert.Equal(t, ids("notes", "photos"), e.effective(e.alice))
	c, ok := e.stored(e.alice)
	require.True(t, ok, "the first bundle call persisted the default")
	assert.Equal(t, ids("notes", "photos"), c.Modules)
	assert.Equal(t, ids("notes", "photos"), c.Seen)
	assert.Equal(t, e.now, c.UpdatedAt)
	_, ok = e.stored(e.bob)
	assert.False(t, ok, "the default is the person's own")
}

// TestDefaultIsStoredOnce: later calls read the stored choice and ask no module; what appears later is new and off.
func TestDefaultIsStoredOnce(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", false)
	assert.Equal(t, ids("notes"), e.effective(e.alice))
	asked := e.statusCalls()
	assert.Equal(t, 2, asked, "every candidate once")

	e.setUp("photos", true)
	e.module("calendar", true)
	assert.Equal(t, ids("notes"), e.effective(e.alice), "what became set up is not in the bundle by itself")
	assert.Equal(t, asked, e.statusCalls(), "a person who chose is not asked on the hot path")

	c := e.card(e.alice)
	assert.True(t, c.Saved)
	assert.Equal(t, []bundle.CardModule{
		{ID: "calendar", Name: "Module calendar", New: true},
		{ID: "notes", Name: "Module notes", Selected: true},
		{ID: "photos", Name: "Module photos", New: true},
	}, c.Modules)
}

// TestEffectiveEmptyDefaultIsStored: nothing set up is a choice too, and the person's modules set up later are new.
func TestEffectiveEmptyDefaultIsStored(t *testing.T) {
	e := newEnv(t)
	e.module("notes", false)
	assert.Equal(t, ids(), e.effective(e.alice))
	c, ok := e.stored(e.alice)
	require.True(t, ok)
	assert.Empty(t, c.Modules)
	assert.Empty(t, c.Seen)
}

// TestRacingFirstCalls: calls racing for the first time agree and store one choice.
func TestRacingFirstCalls(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	var wg sync.WaitGroup
	got := make([][]core.ModuleID, 8)
	for i := range got {
		wg.Go(func() {
			var err error
			got[i], err = e.sel.Effective(context.Background(), e.alice)
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	for _, g := range got {
		assert.Equal(t, ids("notes", "photos"), g)
	}
}

// gate is a bundle.StatusCaller that holds its first call until release is closed.
type gate struct {
	bundle.StatusCaller
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (g *gate) Status(ctx context.Context, m core.ModuleID, v core.Viewer) (contract.Status, error) {
	st, err := g.StatusCaller.Status(ctx, m, v)
	g.once.Do(func() {
		close(g.entered)
		<-g.release
	})
	return st, err
}

// TestSaveBeatsASlowDefault: a save made while the first bundle call is still asking the modules is not overwritten
// by the default that call worked out.
func TestSaveBeatsASlowDefault(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	g := &gate{StatusCaller: e.caller, entered: make(chan struct{}), release: make(chan struct{})}
	slow := bundle.New(bundle.Deps{Registry: e.reg, Store: e.st, Caller: g, Now: func() time.Time { return e.now }})
	done := make(chan []core.ModuleID)
	go func() {
		got, err := slow.Effective(context.Background(), e.alice)
		assert.NoError(t, err)
		done <- got
	}()
	<-g.entered
	assert.Empty(t, e.save(e.alice), "the person unticks everything meanwhile")
	close(g.release)
	assert.Empty(t, <-done, "the saved choice wins")
	c, ok := e.stored(e.alice)
	require.True(t, ok)
	assert.Empty(t, c.Modules)
}

// TestNeedsSetup: a module ticked whose setup broke stays on the card, flagged, and in the bundle.
func TestNeedsSetup(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.save(e.alice, "notes", "photos")
	e.setUp("photos", false)

	c := e.card(e.alice)
	require.Len(t, c.Modules, 2)
	assert.Equal(t, bundle.CardModule{ID: "photos", Name: "Module photos", Selected: true, NeedsSetup: true}, c.Modules[1])
	assert.False(t, c.Modules[0].NeedsSetup)
	assert.Equal(t, ids("notes", "photos"), e.effective(e.alice), "still in the bundle: the module can say how to set up")

	e.save(e.alice, "notes") // unticking it is allowed
	assert.Equal(t, ids("notes"), e.effective(e.alice))
	assert.Equal(t, ids("notes"), cardIDs(e.card(e.alice)), "an unticked module that is not set up leaves the card")
}

// TestBrokenSetupNeverTickedIsNotShown: not set up and not ticked: not on the card, and Save refuses it.
func TestBrokenSetupNeverTickedIsNotShown(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", false)
	assert.Equal(t, ids("notes"), cardIDs(e.card(e.alice)))
	_, err := e.sel.Save(t.Context(), e.viewer(e.alice), ids("photos"))
	require.ErrorIs(t, err, bundle.ErrNotShown)
}

// TestTickedButExcludedIsNotEffective: a module the person may no longer use is out of the bundle and off the card,
// and their tick of it comes back with their access.
func TestTickedButExcludedIsNotEffective(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.save(e.alice, "notes", "photos")

	e.reg.refuse("photos", e.alice.ID, true)
	assert.Equal(t, ids("notes"), e.effective(e.alice))
	assert.Equal(t, ids("notes"), cardIDs(e.card(e.alice)))

	assert.Empty(t, e.save(e.alice, "notes"), "saving what the card shows adds nothing")
	c, _ := e.stored(e.alice)
	assert.Equal(t, ids("notes", "photos"), c.Modules, "the tick of a module that is not on the card stays")
	assert.Equal(t, ids("notes", "photos"), c.Seen, "ticked once: known")

	e.reg.refuse("photos", e.alice.ID, false)
	assert.Equal(t, ids("notes", "photos"), e.effective(e.alice))
	assert.False(t, e.card(e.alice).Modules[1].New, "it was known before: not new")
}

// TestStoppedModule: a module that is not running is no candidate; its tick waits for it.
func TestStoppedModule(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.save(e.alice, "notes", "photos")

	e.reg.set("photos", core.ModuleDeploying)
	assert.Equal(t, ids("notes"), e.effective(e.alice))
	assert.Equal(t, ids("notes"), cardIDs(e.card(e.alice)))
	_, err := e.sel.Save(t.Context(), e.viewer(e.alice), ids("notes", "photos"))
	var ns *bundle.NotShownError
	require.ErrorAs(t, err, &ns)
	assert.Equal(t, core.ModuleID("photos"), ns.Module)

	e.reg.set("photos", core.ModuleRunning)
	assert.Equal(t, ids("notes", "photos"), e.effective(e.alice))
}

// TestSaveRefusesWhatIsNotShown: an unknown id, a module another person may use, one that is hidden: refused, and
// nothing is stored.
func TestSaveRefusesWhatIsNotShown(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("secret", true)
	e.reg.refuse("secret", e.bob.ID, true)
	for _, id := range []core.ModuleID{"nope", "secret"} {
		_, err := e.sel.Save(t.Context(), e.viewer(e.bob), ids("notes", id))
		var ns *bundle.NotShownError
		require.ErrorAs(t, err, &ns, id)
		require.ErrorIs(t, err, bundle.ErrNotShown)
		assert.Equal(t, id, ns.Module)
	}
	_, ok := e.stored(e.bob)
	assert.False(t, ok, "a refused save changes nothing")
	assert.Equal(t, ids("notes", "secret"), cardIDs(e.card(e.alice)))
}

// TestSaveAdded: added is what was not in the bundle before, sorted and without duplicates.
func TestSaveAdded(t *testing.T) {
	e := newEnv(t)
	e.module("calendar", true)
	e.module("notes", true)
	e.module("photos", true)

	// Never saved: the bundle before was the default, everything set up.
	assert.Empty(t, e.save(e.alice, "notes"), "unticking adds nothing")
	assert.Equal(t, ids("notes"), e.effective(e.alice))
	assert.Equal(t, ids("calendar", "photos"), e.save(e.alice, "photos", "notes", "calendar", "photos"),
		"sorted, no duplicates")
	assert.Equal(t, ids("calendar", "notes", "photos"), e.effective(e.alice))
	assert.Empty(t, e.save(e.alice, "calendar", "notes", "photos"), "the same again adds nothing")
	assert.Empty(t, e.save(e.alice), "unticking everything")
	assert.Equal(t, ids(), e.effective(e.alice))
	assert.Equal(t, ids("notes"), e.save(e.alice, "notes"))
}

// TestSaveAddedAgainstTheEffectiveBundle: a tick of a module the person may not use now is not in the bundle before,
// so it counts as added when the person comes back to it.
func TestSaveAddedAgainstTheEffectiveBundle(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.save(e.alice, "notes", "photos")
	e.reg.refuse("photos", e.alice.ID, true)
	e.reg.refuse("photos", e.alice.ID, false)
	assert.Empty(t, e.save(e.alice, "notes", "photos"), "back in the same moment: nothing changed")
}

// TestSaveSetsSeen: Seen is what the card showed, so a module shown at a save is not new afterwards.
func TestSaveSetsSeen(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.save(e.alice, "notes")
	c, ok := e.stored(e.alice)
	require.True(t, ok)
	assert.Equal(t, ids("notes"), c.Modules)
	assert.Equal(t, ids("notes", "photos"), c.Seen)
	card := e.card(e.alice)
	assert.False(t, card.Modules[1].New, "photos was shown at the save")
	assert.False(t, card.Modules[1].Selected)

	e.module("calendar", true)
	card = e.card(e.alice)
	assert.Equal(t, ids("calendar", "notes", "photos"), cardIDs(card))
	assert.True(t, card.Modules[0].New)
	assert.False(t, card.Modules[0].Selected, "a module that comes later is off")
	assert.Equal(t, ids("notes"), e.effective(e.alice))

	e.save(e.alice, "notes", "calendar")
	assert.False(t, e.card(e.alice).Modules[0].New, "saving knows it")
}

// TestCardBeforeFirstSave: everything shown is ticked, nothing is new, and reading writes nothing.
func TestCardBeforeFirstSave(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", false)
	c := e.card(e.alice)
	assert.False(t, c.Saved)
	assert.Equal(t, []bundle.CardModule{{ID: "notes", Name: "Module notes", Selected: true}}, c.Modules)
	_, ok := e.stored(e.alice)
	assert.False(t, ok, "Card never writes")
}

// TestCardEmptyIsNotNil: a person with nothing to show gets an empty list.
func TestCardEmptyIsNotNil(t *testing.T) {
	e := newEnv(t)
	c := e.card(e.alice)
	assert.NotNil(t, c.Modules)
	assert.Empty(t, c.Modules)
}

// TestStableOrder: the id order, whatever the order of the registry or of the ids given.
func TestStableOrder(t *testing.T) {
	e := newEnv(t)
	for _, id := range []core.ModuleID{"zeta", "alpha", "mid", "beta"} {
		e.module(id, true)
	}
	assert.Equal(t, ids("alpha", "beta", "mid", "zeta"), e.effective(e.alice))
	assert.Equal(t, ids("alpha", "beta", "mid", "zeta"), cardIDs(e.card(e.alice)))
	e.save(e.alice, "zeta", "mid", "alpha")
	assert.Equal(t, ids("alpha", "mid", "zeta"), e.effective(e.alice))
	c, _ := e.stored(e.alice)
	assert.Equal(t, ids("alpha", "mid", "zeta"), c.Modules)
}

// TestStatusFailureIsNotSetUp: a module whose status call fails is not set up, and the others carry on.
func TestStatusFailureIsNotSetUp(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.caller.SetErr("Status", "photos", errors.New("down"))
	assert.Equal(t, ids("notes"), cardIDs(e.card(e.alice)))
	assert.Equal(t, ids("notes"), e.effective(e.alice))
}

// TestFailedProbeKeepsATickedModuleNormal: a status call that fails or times out is unknown, not "needs setup": a
// ticked module stays shown and unflagged, an unticked one that was never shown stays hidden. Only an answer of
// configured=false flags it.
func TestFailedProbeKeepsATickedModuleNormal(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.module("calendar", true)
	e.save(e.alice, "notes", "photos")
	e.caller.SetErr("Status", "photos", errors.New("down"))
	e.caller.SetErr("Status", "calendar", errors.New("down"))

	c := e.card(e.alice)
	assert.Equal(t, ids("notes", "photos"), cardIDs(c), "calendar was never ticked and cannot be asked: hidden")
	for _, m := range c.Modules {
		assert.False(t, m.NeedsSetup, m.ID)
		assert.True(t, m.Selected, m.ID)
	}
	assert.Equal(t, ids("notes", "photos"), e.effective(e.alice))

	// Within the failure cache the answer is still "unknown", not "not set up".
	e.now = e.now.Add(2 * time.Second)
	assert.False(t, e.card(e.alice).Modules[1].NeedsSetup, "a cached failure is unknown too")

	// A real answer of configured=false does flag it.
	e.caller.SetErr("Status", "photos", nil)
	e.setUp("photos", false)
	c = e.card(e.alice)
	require.Len(t, c.Modules, 2)
	assert.True(t, c.Modules[1].NeedsSetup)
}

// TestTimedOutProbeKeepsATickedModuleNormal: the same for a module that hangs past the card's probe timeout.
func TestTimedOutProbeKeepsATickedModuleNormal(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.save(e.alice, "notes", "photos")
	sel := bundle.New(bundle.Deps{Registry: e.reg, Store: e.st, CardProbeTimeout: 20 * time.Millisecond, Now: func() time.Time { return e.now },
		Caller: slowCaller{StatusCaller: e.caller, hang: map[core.ModuleID]bool{"photos": true}}})
	card, err := sel.Card(t.Context(), e.viewer(e.alice))
	require.NoError(t, err)
	require.Equal(t, ids("notes", "photos"), cardIDs(card))
	assert.False(t, card.Modules[1].NeedsSetup)
}

// TestPeopleAreSeparate: a choice is the person's own.
func TestPeopleAreSeparate(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.save(e.alice, "notes")
	assert.Equal(t, ids("notes"), e.effective(e.alice))
	assert.Equal(t, ids("notes", "photos"), e.effective(e.bob), "Bob never chose: the default")
}

// TestCancelledContextStoresNothing: a call that is cancelled must not write the default of a person whose modules
// it could not ask.
func TestCancelledContextStoresNothing(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := e.sel.Effective(ctx, e.alice)
	require.ErrorIs(t, err, context.Canceled)
	_, ok := e.stored(e.alice)
	assert.False(t, ok)
}

// TestStoreFailures: a store or registry that fails fails the call, and the default is not half written.
func TestStoreFailures(t *testing.T) {
	for _, method := range []string{"Bundles.Get", "Bundles.Put"} {
		t.Run(method, func(t *testing.T) {
			e := newEnv(t)
			e.module("notes", true)
			e.st.Fail(method, assert.AnError)
			_, err := e.sel.Effective(t.Context(), e.alice)
			require.ErrorIs(t, err, assert.AnError)
			_, err = e.sel.Card(t.Context(), e.viewer(e.alice))
			if method == "Bundles.Get" {
				require.ErrorIs(t, err, assert.AnError)
			}
			e.st.Fail(method, nil)
			_, ok := e.stored(e.alice)
			assert.False(t, ok)
			assert.Equal(t, ids("notes"), e.effective(e.alice), "and it works again")
		})
	}
	t.Run("registry", func(t *testing.T) {
		e := newEnv(t)
		e.reg.err = assert.AnError
		_, err := e.sel.Effective(t.Context(), e.alice)
		require.ErrorIs(t, err, assert.AnError)
		_, err = e.sel.Save(t.Context(), e.viewer(e.alice), nil)
		require.ErrorIs(t, err, assert.AnError)
	})
	t.Run("save", func(t *testing.T) {
		e := newEnv(t)
		e.module("notes", true)
		e.st.Fail("Bundles.Put", assert.AnError)
		_, err := e.sel.Save(t.Context(), e.viewer(e.alice), ids("notes"))
		require.ErrorIs(t, err, assert.AnError)
	})
}

// TestIcon: the card says whether the manifest has an icon.
func TestIcon(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.reg.mu.Lock()
	var err error
	e.reg.mods[0].Manifest, err = json.Marshal(contract.Manifest{Icon: []byte("png")})
	e.reg.mods[1].Manifest = []byte("not json")
	e.reg.mu.Unlock()
	require.NoError(t, err)
	c := e.card(e.alice)
	assert.True(t, c.Modules[0].HasIcon)
	assert.False(t, c.Modules[1].HasIcon, "a broken manifest has none, and the card still lists the module")
}

// TestDefaultsOnlyAskCandidates: a module that is stopped or refused is not asked at all.
func TestDefaultsOnlyAskCandidates(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("stopped", true)
	e.reg.set("stopped", core.ModuleStopped)
	e.module("refused", true)
	e.reg.refuse("refused", e.alice.ID, true)
	e.effective(e.alice)
	calls := e.caller.Calls()
	require.Len(t, calls, 1)
	assert.Equal(t, core.ModuleID("notes"), calls[0].Module)
	assert.Equal(t, e.alice.ID, calls[0].Person)
	assert.Equal(t, core.AccountID("acc_a"), calls[0].Account)
}

// TestDeleteModulePullsItFromChoices: through the fake store, as the module removal does.
func TestDeleteModulePullsItFromChoices(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.save(e.alice, "notes", "photos")
	require.NoError(t, e.st.Bundles().DeleteModule(t.Context(), "photos"))
	c, ok := e.stored(e.alice)
	require.True(t, ok)
	assert.Equal(t, ids("notes"), c.Modules)
	assert.Equal(t, ids("notes"), c.Seen)
}

// TestUpdateChange: added and removed are measured against the bundle before, and the card is the one after.
func TestUpdateChange(t *testing.T) {
	e := newEnv(t)
	e.module("calendar", true)
	e.module("notes", true)
	e.module("photos", true)

	// Never saved: the bundle before is the default, everything set up.
	ch, err := e.sel.Update(t.Context(), e.viewer(e.alice), ids("notes", "photos"), true)
	require.NoError(t, err)
	assert.Equal(t, ids(), ch.Added)
	assert.Equal(t, ids("calendar"), ch.Removed)
	assert.True(t, ch.Card.Saved)
	assert.Equal(t, e.card(e.alice), ch.Card, "the card of the save is the card read afterwards")

	ch, err = e.sel.Update(t.Context(), e.viewer(e.alice), ids("calendar", "notes"), true)
	require.NoError(t, err)
	assert.Equal(t, ids("calendar"), ch.Added)
	assert.Equal(t, ids("photos"), ch.Removed)

	ch, err = e.sel.Update(t.Context(), e.viewer(e.alice), ids("calendar", "notes"), true)
	require.NoError(t, err)
	assert.Equal(t, ids(), ch.Added, "never nil")
	assert.Equal(t, ids(), ch.Removed, "never nil")
}

// TestUpdateRefusesAddsWhenToldTo: with mayAdd false a change that adds fails with the ids and saves nothing; one that
// only removes, or changes nothing, goes through.
func TestUpdateRefusesAddsWhenToldTo(t *testing.T) {
	e := newEnv(t)
	e.module("calendar", true)
	e.module("notes", true)
	e.module("photos", true)
	e.save(e.alice, "notes")
	before, _ := e.stored(e.alice)

	_, err := e.sel.Update(t.Context(), e.viewer(e.alice), ids("photos", "notes", "calendar"), false)
	var ae *bundle.AddsError
	require.ErrorAs(t, err, &ae)
	require.ErrorIs(t, err, bundle.ErrAdds)
	assert.Equal(t, ids("calendar", "photos"), ae.Added)
	after, _ := e.stored(e.alice)
	assert.Equal(t, before, after, "nothing is saved")

	_, err = e.sel.Update(t.Context(), e.viewer(e.alice), ids("notes"), false)
	require.NoError(t, err, "the same ticks add nothing")
	ch, err := e.sel.Update(t.Context(), e.viewer(e.alice), ids(), false)
	require.NoError(t, err, "removing needs no permission to add")
	assert.Equal(t, ids("notes"), ch.Removed)
	assert.Equal(t, ids(), e.effective(e.alice))

	// A refused id is the not-shown error, whatever mayAdd says.
	_, err = e.sel.Update(t.Context(), e.viewer(e.alice), ids("nope"), false)
	require.ErrorIs(t, err, bundle.ErrNotShown)
}

// TestUpdateDefaultAddsNothing: saving the default as it is, before any save, is no add.
func TestUpdateDefaultAddsNothing(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	ch, err := e.sel.Update(t.Context(), e.viewer(e.bob), ids("notes", "photos"), false)
	require.NoError(t, err)
	assert.Empty(t, ch.Added)
	assert.Empty(t, ch.Removed)
	_, ok := e.stored(e.bob)
	assert.True(t, ok, "and the choice is stored")
}

// slowCaller answers the status of the modules in hang only when its context ends.
type slowCaller struct {
	bundle.StatusCaller
	hang map[core.ModuleID]bool
}

func (c slowCaller) Status(ctx context.Context, m core.ModuleID, v core.Viewer) (contract.Status, error) {
	if c.hang[m] {
		<-ctx.Done()
		return contract.Status{}, ctx.Err()
	}
	return c.StatusCaller.Status(ctx, m, v)
}

// TestCardProbeTimeout: a module that hangs counts as not set up on the card after the probe timeout, and the card
// answers; the parent context ending is still an error.
func TestCardProbeTimeout(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	sel := bundle.New(bundle.Deps{Registry: e.reg, Store: e.st, CardProbeTimeout: 20 * time.Millisecond,
		Caller: slowCaller{StatusCaller: e.caller, hang: map[core.ModuleID]bool{"photos": true}}})

	card, err := sel.Card(t.Context(), e.viewer(e.alice))
	require.NoError(t, err)
	assert.Equal(t, ids("notes"), cardIDs(card), "photos hangs: not set up, so not shown")

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	slow := bundle.New(bundle.Deps{Registry: e.reg, Store: e.st, CardProbeTimeout: time.Hour,
		Caller: slowCaller{StatusCaller: e.caller, hang: map[core.ModuleID]bool{"photos": true}}})
	_, err = slow.Card(ctx, e.viewer(e.alice))
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// TestStatusCache: the card does not ask a module again for 30 s, whatever it says now; then it does.
func TestStatusCache(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", false)
	e.card(e.alice)
	assert.Equal(t, 2, e.statusCalls(), "every candidate once")

	e.caller.SetStatus("photos", "acc_a", contract.Status{Configured: true}) // changes behind the cache
	e.now = e.now.Add(29 * time.Second)
	assert.Equal(t, ids("notes"), cardIDs(e.card(e.alice)))
	assert.Equal(t, 2, e.statusCalls(), "kept for 30 s")

	e.now = e.now.Add(2 * time.Second)
	assert.Equal(t, ids("notes", "photos"), cardIDs(e.card(e.alice)))
	assert.Equal(t, 4, e.statusCalls(), "asked again after the TTL")

	e.card(e.bob)
	assert.Equal(t, 6, e.statusCalls(), "the cache is per person")
}

// TestStatusCacheFailures: a failed probe counts as not set up for 5 s at most, is never kept as set up, and a later
// good answer replaces it.
func TestStatusCacheFailures(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.caller.SetErr("Status", "photos", errors.New("module down"))
	e.now = e.now.Add(time.Minute)

	assert.Equal(t, ids("notes"), cardIDs(e.card(e.alice)), "a failed probe is not set up")
	calls := e.statusCalls()
	e.caller.SetErr("Status", "photos", nil)
	e.now = e.now.Add(4 * time.Second)
	assert.Equal(t, ids("notes"), cardIDs(e.card(e.alice)), "the failure is kept for a moment")
	assert.Equal(t, calls, e.statusCalls(), "so the module is not asked again")

	e.now = e.now.Add(2 * time.Second)
	assert.Equal(t, ids("notes", "photos"), cardIDs(e.card(e.alice)), "5 s later it is asked, and answers")
	assert.Equal(t, calls+1, e.statusCalls(), "only photos is asked: notes is still kept")
}

// TestStatusCacheIsNotKeptForACancelledCall: a call that ends because the caller's context did is nobody's answer.
func TestStatusCacheIsNotKeptForACancelledCall(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := e.sel.Card(ctx, e.viewer(e.alice))
	require.Error(t, err)
	assert.Equal(t, ids("notes"), cardIDs(e.card(e.alice)))
}

// TestStatusCacheSharedWithTheDefault: the first bundle call of a person who never saved reads what the card just
// asked, and asks no module again.
func TestStatusCacheSharedWithTheDefault(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", false)
	e.card(e.alice)
	asked := e.statusCalls()
	assert.Equal(t, ids("notes"), e.effective(e.alice))
	assert.Equal(t, asked, e.statusCalls())
}

// TestUpdateAsksAfreshAndDropsTheCache: a save validates against fresh answers, and what it reads next is asked again.
func TestUpdateAsksAfreshAndDropsTheCache(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("photos", true)
	e.card(e.alice)
	// Behind the cache: photos broke, notes is fine.
	e.caller.SetStatus("photos", "acc_a", contract.Status{Configured: false})
	asked := e.statusCalls()

	_, err := e.sel.Update(t.Context(), e.viewer(e.alice), ids("notes", "photos"), true)
	require.ErrorIs(t, err, bundle.ErrNotShown, "photos is not set up, whatever the cache kept")
	assert.Equal(t, asked+2, e.statusCalls(), "the save asked every candidate")

	e.caller.SetStatus("photos", "acc_a", contract.Status{Configured: true})
	_, err = e.sel.Update(t.Context(), e.viewer(e.alice), ids("notes"), true)
	require.NoError(t, err)
	asked = e.statusCalls()
	assert.Equal(t, ids("notes", "photos"), cardIDs(e.card(e.alice)))
	assert.Equal(t, asked+2, e.statusCalls(), "after a save the card asks again")
	assert.Equal(t, ids("notes", "photos"), cardIDs(e.card(e.alice)))
	assert.Equal(t, asked+2, e.statusCalls(), "and then keeps it")
}

// TestUpdateDecidesOnTheStateItReplaces: Update asks the modules (seconds), then decides and saves on the choice as
// it is at the save. A PUT without a step-up that read the ticks before the person's own removal landed, and writes
// after it, would put the removed service back with no step-up; it is refused as an add instead, and the removal
// stays.
func TestUpdateDecidesOnTheStateItReplaces(t *testing.T) {
	e := newEnv(t)
	e.module("notes", true)
	e.module("vault", true)
	e.save(e.alice, "notes", "vault")
	require.Equal(t, ids("notes", "vault"), e.effective(e.alice))

	g := &gate{StatusCaller: e.caller, entered: make(chan struct{}), release: make(chan struct{})}
	stolen := bundle.New(bundle.Deps{Registry: e.reg, Store: e.st, Caller: g, Now: func() time.Time { return e.now }})
	done := make(chan error, 1)
	go func() {
		_, err := stolen.Update(context.Background(), e.viewer(e.alice), ids("notes", "vault"), false)
		done <- err
	}()
	<-g.entered // the stolen session's PUT has started and is asking the modules

	ch, err := e.sel.Update(t.Context(), e.viewer(e.alice), ids("notes"), false)
	require.NoError(t, err, "Alice takes the vault out; removing needs no step-up")
	assert.Equal(t, ids("vault"), ch.Removed)

	close(g.release)
	err = <-done
	require.ErrorIs(t, err, bundle.ErrAdds, "against the choice it replaces, the PUT adds the vault")
	var adds *bundle.AddsError
	require.ErrorAs(t, err, &adds)
	assert.Equal(t, ids("vault"), adds.Added)
	assert.Equal(t, ids("notes"), e.effective(e.alice), "the vault stays out")

	// With the step-up, the same PUT is an add the person confirmed.
	ch, err = stolen.Update(t.Context(), e.viewer(e.alice), ids("notes", "vault"), true)
	require.NoError(t, err)
	assert.Equal(t, ids("vault"), ch.Added)
}
