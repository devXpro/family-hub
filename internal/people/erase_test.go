package people_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/people"
	"github.com/devXpro/family-hub/pkg/contract"
)

// clock is a settable core.Clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// eraseEnv is newEnv with a PersonEraser on a settable clock. Modules "rem" and "rem2" declare person_delete,
// "plain" does not.
type eraseEnv struct {
	*env
	clk *clock
	pe  *people.PersonEraser
}

func newEraseEnv(t *testing.T) *eraseEnv {
	t.Helper()
	e := newEnv(t)
	for id, pd := range map[string]bool{"rem": true, "rem2": true, "plain": false} {
		e.dep.SetInfo(deployapi.ModuleInfo{ID: id, Commit: strings.Repeat("1", 40), State: "running",
			Manifest: contract.Manifest{ID: id, Name: id, PersonDelete: pd}})
	}
	require.NoError(t, e.mods.Sync(t.Context()))
	clk := &clock{t: time.Now().UTC().Truncate(time.Millisecond)}
	return &eraseEnv{env: e, clk: clk, pe: people.NewPersonEraser(e.st, e.caller, e.mods, nil, clk.now,
		people.PersonEraserOptions{})}
}

func (e *eraseEnv) member(t *testing.T, a core.AccountID) core.Person {
	t.Helper()
	p := core.Person{ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: a, Name: "Guest",
		Role: core.RoleMember, CreatedAt: time.Now()}
	require.NoError(t, e.st.People().Create(t.Context(), p))
	return p
}

func (e *eraseEnv) personCalls() []string {
	var out []string
	for _, c := range e.caller.Calls() {
		if c.Method == "DeletePerson" {
			out = append(out, string(c.Module)+" "+string(c.Account)+" "+string(c.Person))
		}
	}
	return out
}

func (e *eraseEnv) audits(action string) []core.AuditEntry {
	var out []core.AuditEntry
	for _, a := range e.st.AuditEntries() {
		if a.Action == action {
			out = append(out, a)
		}
	}
	return out
}

// TestRemovedPersonIsErasedFromTheModules: removing a member queues the erase in the removal's transaction; the
// next round asks every module of the account that declares person_delete, switched on or off, and no other.
func TestRemovedPersonIsErasedFromTheModules(t *testing.T) {
	e := newEraseEnv(t)
	acc, owner := e.account(t, "A")
	other, _ := e.account(t, "B")
	guest := e.member(t, acc.ID)
	e.switchRow(t, acc.ID, "rem", true, true)
	e.switchRow(t, acc.ID, "rem2", false, false)
	e.switchRow(t, acc.ID, "plain", true, true)
	e.switchRow(t, other.ID, "rem", true, true)

	require.NoError(t, e.svc.RemoveMember(t.Context(), acc.ID, guest.ID, owner.ID, "203.0.113.1"))
	q, err := e.st.PersonErases().Get(t.Context(), guest.ID)
	require.NoError(t, err)
	assert.Equal(t, core.EraseRemoved, q.Reason)
	assert.Equal(t, acc.ID, q.Account)

	require.NoError(t, e.pe.Run(t.Context()))
	assert.ElementsMatch(t, []string{
		"rem " + string(acc.ID) + " " + string(guest.ID), "rem2 " + string(acc.ID) + " " + string(guest.ID),
	}, e.personCalls())
	_, err = e.st.PersonErases().Get(t.Context(), guest.ID)
	assert.ErrorIs(t, err, core.ErrNotFound, "a removed person's erase is dropped once done")
	done := e.audits(people.ActionPersonErase)
	require.Len(t, done, 1)
	assert.Equal(t, acc.ID, done[0].AccountID)
	assert.Equal(t, string(guest.ID), done[0].Target)
	assert.Equal(t, map[string]string{"reason": core.EraseRemoved, "modules": "rem,rem2"}, done[0].Detail)

	require.NoError(t, e.pe.Run(t.Context()))
	assert.Len(t, e.personCalls(), 2, "idempotent: nothing more to do")
}

// TestPersonEraseRetriesAModuleThatIsDown: a module that fails is asked again after a delay that doubles; the
// modules that answered are not asked again; failures are audited at attempts 1, 2, 4…
func TestPersonEraseRetriesAModuleThatIsDown(t *testing.T) {
	e := newEraseEnv(t)
	acc, owner := e.account(t, "A")
	guest := e.member(t, acc.ID)
	e.switchRow(t, acc.ID, "rem", true, true)
	e.switchRow(t, acc.ID, "rem2", true, true)
	e.caller.SetErr("DeletePerson", "rem2", errors.New("module rem2: call failed with status 503"))
	require.NoError(t, e.svc.RemoveMember(t.Context(), acc.ID, guest.ID, owner.ID, ""))

	require.NoError(t, e.pe.Run(t.Context()))
	q, err := e.st.PersonErases().Get(t.Context(), guest.ID)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"rem"}, q.Done)
	assert.Equal(t, 1, q.Attempts)
	assert.Equal(t, e.clk.now().Add(30*time.Second), q.NextAt)
	assert.Contains(t, q.LastError, "rem2")
	fails := e.audits(people.ActionPersonEraseFail)
	require.Len(t, fails, 1)
	assert.Equal(t, "rem2", fails[0].Detail["module"])
	assert.Equal(t, "1", fails[0].Detail["attempt"])

	require.NoError(t, e.pe.Run(t.Context()))
	assert.Len(t, e.personCalls(), 2, "not due yet")

	for i, delay := range []time.Duration{30 * time.Second, time.Minute} {
		e.clk.add(delay)
		require.NoError(t, e.pe.Run(t.Context()))
		q, err = e.st.PersonErases().Get(t.Context(), guest.ID)
		require.NoError(t, err)
		assert.Equal(t, i+2, q.Attempts)
	}
	assert.Equal(t, e.clk.now().Add(2*time.Minute), q.NextAt, "30 s, 1 min, 2 min…")
	assert.Len(t, e.audits(people.ActionPersonEraseFail), 2, "attempt 3 is not audited")

	e.caller.SetErr("DeletePerson", "rem2", nil)
	e.clk.add(2 * time.Minute)
	require.NoError(t, e.pe.Run(t.Context()))
	calls := e.personCalls()
	assert.Len(t, calls, 5, "rem once, rem2 four times")
	_, err = e.st.PersonErases().Get(t.Context(), guest.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)
	done := e.audits(people.ActionPersonErase)
	require.Len(t, done, 1)
	assert.Equal(t, "rem,rem2", done[0].Detail["modules"])
}

// TestPersonEraseWaitsForAModuleNotDeployed: a module the account has a switch for and the registry no longer has
// may hold the person still: the erase stays and is tried again.
func TestPersonEraseWaitsForAModuleNotDeployed(t *testing.T) {
	e := newEraseEnv(t)
	acc, owner := e.account(t, "A")
	guest := e.member(t, acc.ID)
	e.switchRow(t, acc.ID, "gone", true, true)
	require.NoError(t, e.svc.RemoveMember(t.Context(), acc.ID, guest.ID, owner.ID, ""))
	require.NoError(t, e.pe.Run(t.Context()))
	q, err := e.st.PersonErases().Get(t.Context(), guest.ID)
	require.NoError(t, err)
	assert.Nil(t, q.Finished)
	assert.Equal(t, 1, q.Attempts)
	fails := e.audits(people.ActionPersonEraseFail)
	require.Len(t, fails, 1)
	assert.Equal(t, "not_deployed", fails[0].Detail["cause"])
	assert.Empty(t, e.personCalls())
}

// TestInactivePersonIsErased: a disabled person and one past their term are queued by the sweep and erased; the
// finished erase stays, so the next sweeps do not ask again; access given back drops it, and a later end erases
// again.
func TestInactivePersonIsErased(t *testing.T) {
	e := newEraseEnv(t)
	acc, _ := e.account(t, "A")
	e.switchRow(t, acc.ID, "rem", true, true)
	disabled, guest, active := e.member(t, acc.ID), e.member(t, acc.ID), e.member(t, acc.ID)
	require.NoError(t, e.st.People().Disable(t.Context(), disabled.ID, e.clk.now()))
	past := e.clk.now().Add(-time.Minute)
	require.NoError(t, e.st.People().SetAccess(t.Context(), guest.ID, &past, nil))

	require.NoError(t, e.pe.Run(t.Context()))
	assert.ElementsMatch(t, []string{
		"rem " + string(acc.ID) + " " + string(disabled.ID), "rem " + string(acc.ID) + " " + string(guest.ID),
	}, e.personCalls())
	_, err := e.st.PersonErases().Get(t.Context(), active.ID)
	assert.ErrorIs(t, err, core.ErrNotFound, "an active person is left alone")
	q, err := e.st.PersonErases().Get(t.Context(), guest.ID)
	require.NoError(t, err)
	assert.Equal(t, core.EraseInactive, q.Reason)
	require.NotNil(t, q.Finished)

	e.clk.add(time.Minute)
	require.NoError(t, e.pe.Run(t.Context()))
	assert.Len(t, e.personCalls(), 2, "a finished erase is not queued again")

	require.NoError(t, e.st.People().SetAccess(t.Context(), guest.ID, nil, nil))
	e.clk.add(time.Minute)
	require.NoError(t, e.pe.Run(t.Context()))
	_, err = e.st.PersonErases().Get(t.Context(), guest.ID)
	assert.ErrorIs(t, err, core.ErrNotFound, "access given back drops the erase")

	past = e.clk.now()
	require.NoError(t, e.st.People().SetAccess(t.Context(), guest.ID, &past, nil))
	e.clk.add(time.Minute)
	require.NoError(t, e.pe.Run(t.Context()))
	assert.Len(t, e.personCalls(), 3, "a later end erases again")
}

// TestPersonEraseOfADeletedAccountGoes: deleting the account drops its queued erases (the modules erased the
// whole account first).
func TestPersonEraseOfADeletedAccountGoes(t *testing.T) {
	e := newEraseEnv(t)
	acc, owner := e.account(t, "A")
	guest := e.member(t, acc.ID)
	require.NoError(t, e.svc.RemoveMember(t.Context(), acc.ID, guest.ID, owner.ID, ""))
	require.NoError(t, e.st.Accounts().Delete(t.Context(), acc.ID))
	_, err := e.st.PersonErases().Get(t.Context(), guest.ID)
	assert.ErrorIs(t, err, core.ErrNotFound)
}

// TestPersonEraserRunsInTheBackground: OnStart works the queue without a call to Run; OnStop waits for it.
func TestPersonEraserRunsInTheBackground(t *testing.T) {
	e := newEraseEnv(t)
	acc, owner := e.account(t, "A")
	guest := e.member(t, acc.ID)
	e.switchRow(t, acc.ID, "rem", true, true)
	require.NoError(t, e.svc.RemoveMember(t.Context(), acc.ID, guest.ID, owner.ID, ""))
	pe := people.NewPersonEraser(e.st, e.caller, e.mods, nil, e.clk.now,
		people.PersonEraserOptions{Every: 10 * time.Millisecond})
	require.NoError(t, pe.OnStart(context.Background()))
	assert.Eventually(t, func() bool { return len(e.personCalls()) == 1 }, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, pe.OnStop(context.Background()))
}

// TestPersonEraseDropsTheirPersonSetups: a module that erased a person holds no setup of theirs any more, so the
// hub's record of it goes with the round that saw it done; a module that failed keeps it until it is done.
func TestPersonEraseDropsTheirPersonSetups(t *testing.T) {
	e := newEraseEnv(t)
	acc, _ := e.account(t, "A")
	e.switchRow(t, acc.ID, "rem", true, true)
	e.switchRow(t, acc.ID, "rem2", false, false)
	guest, active := e.member(t, acc.ID), e.member(t, acc.ID)
	for _, p := range []core.Person{guest, active} {
		for _, m := range []core.ModuleID{"rem", "rem2"} {
			require.NoError(t, e.st.PersonSetups().Put(t.Context(), core.PersonSetup{Account: acc.ID, Module: m,
				Person: p.ID, UpdatedAt: e.clk.now()}))
		}
	}
	require.NoError(t, e.st.People().Disable(t.Context(), guest.ID, e.clk.now()))
	e.caller.SetErr("DeletePerson", "rem2", errors.New("down"))

	require.NoError(t, e.pe.Run(t.Context()))
	mods, err := e.st.PersonSetups().ListByPerson(t.Context(), acc.ID, guest.ID)
	require.NoError(t, err)
	assert.Equal(t, []core.ModuleID{"rem2"}, mods, "rem erased the guest; rem2 has not yet")
	mods, err = e.st.PersonSetups().ListByPerson(t.Context(), acc.ID, active.ID)
	require.NoError(t, err)
	assert.Len(t, mods, 2, "nobody else's record goes")

	e.caller.SetErr("DeletePerson", "rem2", nil)
	e.clk.add(time.Hour)
	require.NoError(t, e.pe.Run(t.Context()))
	mods, err = e.st.PersonSetups().ListByPerson(t.Context(), acc.ID, guest.ID)
	require.NoError(t, err)
	assert.Empty(t, mods)
}

// hubEraser records the hub's own erases of a person and fails while err is set.
type hubEraser struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (h *hubEraser) ErasePerson(_ context.Context, a core.AccountID, p core.PersonID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, string(a)+" "+string(p))
	return h.err
}

// TestPersonEraseRunsTheHubsOwnErase: every round erases the hub's own data of the person first; while that fails,
// no module is asked and the erase stays queued.
func TestPersonEraseRunsTheHubsOwnErase(t *testing.T) {
	e := newEraseEnv(t)
	hub := &hubEraser{err: errors.New("store down")}
	e.pe = people.NewPersonEraser(e.st, e.caller, e.mods, nil, e.clk.now,
		people.PersonEraserOptions{Hub: []people.HubEraser{hub}})
	acc, owner := e.account(t, "A")
	guest := e.member(t, acc.ID)
	e.switchRow(t, acc.ID, "rem", true, true)
	require.NoError(t, e.svc.RemoveMember(t.Context(), acc.ID, guest.ID, owner.ID, ""))

	require.Error(t, e.pe.Run(t.Context()))
	assert.Empty(t, e.personCalls(), "the modules wait for the hub's own erase")
	_, err := e.st.PersonErases().Get(t.Context(), guest.ID)
	require.NoError(t, err, "still queued")

	hub.err = nil
	require.NoError(t, e.pe.Run(t.Context()))
	assert.Equal(t, []string{"rem " + string(acc.ID) + " " + string(guest.ID)}, e.personCalls())
	assert.Equal(t, []string{string(acc.ID) + " " + string(guest.ID), string(acc.ID) + " " + string(guest.ID)},
		hub.calls)
}
