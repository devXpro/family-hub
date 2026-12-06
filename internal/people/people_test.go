package people_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/mcp-gatekeeper/auth"
	gkpeople "github.com/devXpro/mcp-gatekeeper/people"
	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/people"
	"github.com/devXpro/family-hub/pkg/contract"
)

type env struct {
	st     *admintest.Store
	dep    *admintest.Deployer
	caller *admintest.Caller
	mods   *modules.Service
	svc    *gkpeople.Service
}

// newEnv is "delete everything" as the hub runs it: the gatekeeper's people service with this package's Eraser.
func newEnv(t *testing.T) *env {
	t.Helper()
	st, dep, caller := admintest.NewStore(), admintest.NewDeployer(), admintest.NewCaller()
	site := core.Site{PublicURL: "https://hub.test", ClientIP: core.ClientIPRemote}
	a, err := auth.New(auth.Options{Site: site, Brand: gatekeeper.Brand, Store: st})
	require.NoError(t, err)
	mods := modules.New(st, dep, nil, nil, modules.Options{})
	t.Cleanup(func() { _ = mods.OnStop(context.Background()) })
	svc, err := gkpeople.New(gkpeople.Options{Site: site, Brand: gatekeeper.Brand, Sessions: a, Store: st,
		Inviter: gatekeeper.Inviter(a), Revoker: &admintest.Revoker{Store: st}, NormalizeName: auth.NormalizeName,
		Eraser: people.New(st, caller, mods, nil, nil)})
	require.NoError(t, err)
	return &env{st: st, dep: dep, caller: caller, mods: mods, svc: svc}
}

func (e *env) account(t *testing.T, name string) (core.Account, core.Person) {
	t.Helper()
	acc := core.Account{ID: core.AccountID(core.NewID(core.PrefixAccount)), Name: name, CreatedAt: time.Now()}
	require.NoError(t, e.st.Accounts().Create(t.Context(), acc))
	p := core.Person{ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: acc.ID, Name: "Owner",
		Role: core.RoleOwner, CreatedAt: time.Now()}
	require.NoError(t, e.st.People().Create(t.Context(), p))
	return acc, p
}

func (e *env) deployed(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		e.dep.SetInfo(deployapi.ModuleInfo{ID: id, Commit: strings.Repeat("1", 40), State: "running",
			Manifest: contract.Manifest{ID: id, Name: id}})
	}
	require.NoError(t, e.mods.Sync(t.Context()))
}

func (e *env) switchRow(t *testing.T, a core.AccountID, m core.ModuleID, on, configured bool) {
	t.Helper()
	require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{AccountID: a, ModuleID: m,
		Enabled: on, Configured: configured}))
}

func TestDeleteAccountReachesEveryModuleTheAccountUsed(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account(t, "A")
	other, _ := e.account(t, "B")
	e.deployed(t, "on", "off", "configured", "foreign")
	e.switchRow(t, acc.ID, "on", true, false)
	e.switchRow(t, acc.ID, "off", false, false)
	e.switchRow(t, acc.ID, "configured", false, true)
	e.switchRow(t, other.ID, "foreign", true, true)

	// The client hanging up does not stop the erasure.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.NoError(t, e.svc.DeleteAccount(ctx, acc.ID, owner.ID, "ip", "owner"))

	var reached []string
	for _, c := range e.caller.Calls() {
		assert.Equal(t, acc.ID, c.Account)
		reached = append(reached, string(c.Module))
	}
	assert.ElementsMatch(t, []string{"on", "off", "configured"}, reached)
	_, err := e.st.Accounts().Get(t.Context(), acc.ID)
	require.ErrorIs(t, err, core.ErrNotFound)
	_, err = e.st.Modules().GetAccountModule(t.Context(), acc.ID, "on")
	require.ErrorIs(t, err, core.ErrNotFound, "the switches went with the account")
	am, err := e.st.Modules().GetAccountModule(t.Context(), other.ID, "foreign")
	require.NoError(t, err)
	assert.True(t, am.Enabled)

	var entry core.AuditEntry
	for _, en := range e.st.AuditEntries() {
		if en.Action == gkpeople.ActionDelete {
			entry = en
		}
	}
	assert.Equal(t, "configured,off,on", entry.Detail["modules"])
	assert.NotContains(t, entry.Detail, "skipped")
	assert.NotContains(t, entry.Detail, actorname.Key, "an owner's name stays out of the system entry")
	assert.Empty(t, entry.IP)

	// Deleting it again: not found.
	require.ErrorIs(t, e.svc.DeleteAccount(t.Context(), acc.ID, owner.ID, "ip", "owner"), core.ErrNotFound)
}

func TestDeleteAccountKeepsTheAccountWhenAModuleFails(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account(t, "A")
	e.deployed(t, "alpha", "beta", "gamma")
	for _, m := range []core.ModuleID{"alpha", "beta", "gamma"} {
		e.switchRow(t, acc.ID, m, true, true)
	}
	e.caller.SetErr("DeleteAccount", "gamma", errors.New("timeout"))
	e.caller.SetErr("DeleteAccount", "beta", errors.New("timeout"))

	err := e.svc.DeleteAccount(t.Context(), acc.ID, owner.ID, "ip", "owner")
	me, ok := errors.AsType[*people.ModuleError](err)
	require.True(t, ok, err)
	assert.Equal(t, core.ModuleID("beta"), me.Module, "the first failure by module id")
	_, err = e.st.Accounts().Get(t.Context(), acc.ID)
	require.NoError(t, err)
	_, err = e.st.People().Get(t.Context(), owner.ID)
	require.NoError(t, err)

	// A store failure at the end keeps the account too; the next try finishes it.
	e.caller.SetErr("DeleteAccount", "gamma", nil)
	e.caller.SetErr("DeleteAccount", "beta", nil)
	e.st.Fail("Accounts.Delete", errors.New("primary stepped down"))
	require.Error(t, e.svc.DeleteAccount(t.Context(), acc.ID, owner.ID, "ip", "owner"))
	_, err = e.st.Accounts().Get(t.Context(), acc.ID)
	require.NoError(t, err)
	e.st.Fail("Accounts.Delete", nil)
	require.NoError(t, e.svc.DeleteAccount(t.Context(), acc.ID, owner.ID, "ip", "owner"))
}

func TestDeleteAccountCallsModulesInParallel(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account(t, "A")
	e.deployed(t, "alpha", "beta")
	e.switchRow(t, acc.ID, "alpha", true, true)
	e.switchRow(t, acc.ID, "beta", true, true)
	// Every call waits at the gate; it opens only once both calls wait there, which sequential calls never do.
	gate, waiting := make(chan struct{}), make(chan struct{}, 2)
	e.caller.Block, e.caller.Waiting = gate, waiting
	done := make(chan error, 1)
	go func() { done <- e.svc.DeleteAccount(t.Context(), acc.ID, owner.ID, "ip", "owner") }()
	timeout := time.After(10 * time.Second)
	for range 2 {
		select {
		case <-waiting:
		case <-timeout:
			t.Fatal("the module calls do not run in parallel")
		}
	}
	close(gate)
	require.NoError(t, <-done)
}

// A module the account has a switch row for and the registry lacks (removed with its data kept, or no
// longer reported by the deployer) fails the deletion closed. The modules that are there erase the account anyway;
// the account and its rows stay, so a retry after the module is back reaches it.
func TestDeleteAccountFailsClosedOnAModuleTheRegistryLost(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account(t, "A")
	e.deployed(t, "here")
	e.switchRow(t, acc.ID, "here", true, true)
	e.switchRow(t, acc.ID, "gone", false, true) // the registry no longer has it

	err := e.svc.DeleteAccount(t.Context(), acc.ID, owner.ID, "ip", "owner")
	me, ok := errors.AsType[*people.ModuleError](err)
	require.True(t, ok, err)
	assert.Equal(t, core.ModuleID("gone"), me.Module)
	require.ErrorIs(t, err, people.ErrModuleGone)
	_, err = e.st.Accounts().Get(t.Context(), acc.ID)
	require.NoError(t, err, "the account stays")
	_, err = e.st.Modules().GetAccountModule(t.Context(), acc.ID, "gone")
	require.NoError(t, err, "the switch row stays, so a retry reaches the module")
	var reached []core.ModuleID
	for _, c := range e.caller.Calls() {
		reached = append(reached, c.Module)
	}
	assert.Equal(t, []core.ModuleID{"here"}, reached, "the modules that are there erase it anyway")
	var fail core.AuditEntry
	for _, en := range e.st.AuditEntries() {
		if en.Action == gkpeople.ActionDeleteFail {
			fail = en
		}
	}
	assert.Equal(t, acc.ID, fail.AccountID)
	assert.Equal(t, "gone", fail.Detail["module"])
	assert.Equal(t, "not_deployed", fail.Detail["reason"])

	// The module comes back: the retry erases the account there too, and the account goes.
	e.deployed(t, "here", "gone")
	require.NoError(t, e.svc.DeleteAccount(t.Context(), acc.ID, owner.ID, "ip", "owner"))
	reached = nil
	for _, c := range e.caller.Calls() {
		reached = append(reached, c.Module)
	}
	assert.ElementsMatch(t, []core.ModuleID{"here", "here", "gone"}, reached)
	_, err = e.st.Accounts().Get(t.Context(), acc.ID)
	require.ErrorIs(t, err, core.ErrNotFound)
}
