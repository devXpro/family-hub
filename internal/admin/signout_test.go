package admin_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// signOutValues is the disconnect of personManifest: every setup key "".
func signOutValues() map[string]any { return values("login", "", "password", "", "code", "") }

// connect records the viewer's own setup of module m as connected, as a configured setup answer would.
func (e *env) connect(p core.Person, m core.ModuleID) {
	e.t.Helper()
	require.NoError(e.t, e.st.PersonSetups().Put(e.t.Context(), core.PersonSetup{Account: p.AccountID, Module: m,
		Person: p.ID, UpdatedAt: time.Now()}))
}

func (e *env) isConnected(p core.Person, m core.ModuleID) bool {
	e.t.Helper()
	ok, err := e.st.PersonSetups().Has(e.t.Context(), p.AccountID, m, p.ID)
	require.NoError(e.t, err)
	return ok
}

// TestSignOutWhenOff: who may write a person-scoped setup, for the owner and a member, with the module switched on,
// switched off or hidden from the account, a sign-out (every key "") or a login, with the person's setup connected
// in the hub's record or not. A sign-out always works where the person can see the module or is connected to it; a
// login only while it is on; a hidden module stays the 404 (owner) or 403 forbidden (member) it is today for anyone
// not connected. A refusal comes before step-up and reaches neither the module, the limiter nor the audit.
func TestSignOutWhenOff(t *testing.T) {
	type want struct {
		status int
		code   string // "" for 200
	}
	ok := want{http.StatusOK, ""}
	off := want{http.StatusForbidden, "module_off"}
	notFound := want{http.StatusNotFound, "not_found"}
	forbidden := want{http.StatusForbidden, "forbidden"}
	expect := func(owner bool, state string, signOut, connected bool) want {
		switch {
		case state == "on":
			return ok
		case state == "off" && signOut:
			return ok
		case state == "off":
			return off
		case !connected && owner: // hidden, not connected: as today
			return notFound
		case !connected:
			return forbidden
		case signOut:
			return ok
		}
		return off
	}
	for _, owner := range []bool{true, false} {
		for _, state := range []string{"on", "off", "hidden"} {
			for _, signOut := range []bool{true, false} {
				for _, connected := range []bool{true, false} {
					name := fmt.Sprintf("owner=%v/%s/signout=%v/connected=%v", owner, state, signOut, connected)
					t.Run(name, func(t *testing.T) {
						e := newEnv(t)
						acc, alice := e.account("Kowalscy", "Alice", false)
						other, _ := e.account("Nowakowie", "Jan", false)
						who := alice
						if !owner {
							who = e.person(acc, "Bob", core.RoleMember, false)
						}
						vis := core.Visibility{All: true}
						if state == "hidden" {
							vis = core.Visibility{Accounts: []core.AccountID{other.ID}}
						}
						e.moduleWith("notes", vis, personManifest("notes"))
						require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{
							AccountID: acc.ID, ModuleID: "notes", Enabled: state != "off", Configured: false,
							UpdatedAt: time.Now()}), "hidden: switched on before the superadmin hid it")
						if connected {
							e.connect(who, "notes")
						}
						body := values("login", "bob", "code", "123456")
						answer := contract.SetupState{Configured: true}
						if signOut {
							body, answer = signOutValues(), contract.SetupState{}
						}
						e.caller.SetPersonSetup("notes", who.ID, answer)
						w := expect(owner, state, signOut, connected)

						if w.status != http.StatusOK {
							// Refused before step-up (the same answer with or without it), except the owner's 404
							// for a hidden module, which comes after step-up, as today.
							for _, stepUp := range []bool{false, true} {
								if w == notFound && !stepUp {
									continue
								}
								got := e.do(http.MethodPut, setupPath("notes"), body, e.session(who, stepUp))
								assert.Equal(t, w.status, got.Code, got.Body.String())
								assert.Equal(t, w.code, errCode(t, got))
							}
							assert.Empty(t, e.caller.Calls(), "nothing reaches the module")
							assert.Empty(t, e.auditActions(acc.ID))
							assert.Equal(t, connected, e.isConnected(who, "notes"), "the record is untouched")
							return
						}
						got := e.do(http.MethodPut, setupPath("notes"), body, e.session(who, false))
						assert.Equal(t, "step_up_required", errCode(t, got), "a write still needs step-up")
						got = e.do(http.MethodPut, setupPath("notes"), body, e.session(who, true))
						require.Equal(t, http.StatusOK, got.Code, got.Body.String())
						calls := e.caller.Calls()
						require.Len(t, calls, 1)
						assert.Equal(t, "PutSetup", calls[0].Method)
						assert.Equal(t, who.ID, calls[0].Person)
						assert.Equal(t, []string{"module.setup"}, e.auditActions(acc.ID))
						assert.Equal(t, !signOut, e.isConnected(who, "notes"), "the record follows the answer")
					})
				}
			}
		}
	}
}

// TestSignOutNeedsEveryKeyEmpty: only a PUT that clears every setup key is a sign-out; a partial clear, an extra
// value or an empty PUT is a login attempt and gets module_off while the module is off.
func TestSignOutNeedsEveryKeyEmpty(t *testing.T) {
	e := newEnv(t)
	_, alice := e.account("Kowalscy", "Alice", false)
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	tok := e.session(alice, true)
	for _, body := range []map[string]any{
		values("login", "", "password", ""),
		values("login", "", "password", "", "code", "1"),
		values(),
		{},
	} {
		w := e.do(http.MethodPut, setupPath("notes"), body, tok)
		assert.Equal(t, http.StatusForbidden, w.Code, "%v", body)
		assert.Equal(t, "module_off", errCode(t, w))
		assert.Equal(t, "the module is switched off for the account", decodeJSON[map[string]string](t, w)["message"])
	}
	assert.Empty(t, e.caller.Calls())
}

// TestAccountScopeIgnoresTheSwitch: an account-scoped module keeps today's rules: the owner writes it switched on
// or off, a member never; no record is kept for it.
func TestAccountScopeIgnoresTheSwitch(t *testing.T) {
	e := newEnv(t)
	acc, alice := e.account("Kowalscy", "Alice", false)
	bob := e.person(acc, "Bob", core.RoleMember, false)
	e.module("school", core.Visibility{All: true})
	e.caller.SetSetup("school", acc.ID, contract.SetupState{Configured: true})
	w := e.do(http.MethodPut, setupPath("school"), values("login", "alice"), e.session(alice, true))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	w = e.do(http.MethodPut, setupPath("school"), values("login", "", "password", ""), e.session(bob, true))
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "forbidden", errCode(t, w))
	assert.Empty(t, e.st.PersonSetupRecords())
}

type leavingResp struct {
	Modules []struct {
		ID string `json:"id"`
	} `json:"modules"`
	Leaving []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Hidden bool   `json:"hidden"`
	} `json:"leaving"`
}

// TestAccountLeaving: GET /api/account lists in "leaving" the person-scoped modules switched off or hidden for the
// account that the viewer is connected to, and nothing else; it is always present; "modules" is unchanged.
func TestAccountLeaving(t *testing.T) {
	e := newEnv(t)
	acc, alice := e.account("Kowalscy", "Alice", false)
	bob := e.person(acc, "Bob", core.RoleMember, false)
	other, _ := e.account("Nowakowie", "Jan", false)
	e.module("school", core.Visibility{All: true})
	for _, id := range []string{"notes", "photos", "drafts"} {
		e.moduleWith(id, core.Visibility{All: true}, personManifest(id))
	}
	e.moduleWith("hidden", core.Visibility{Accounts: []core.AccountID{other.ID}}, personManifest("hidden"))
	e.enable(acc.ID, "photos", false) // on: not leaving
	e.enable(acc.ID, "hidden", false) // switched on before the superadmin hid it
	for _, id := range []core.ModuleID{"notes", "photos", "hidden"} {
		e.connect(bob, id)
	}
	e.connect(alice, "drafts")

	raw := e.do(http.MethodGet, "/api/account", nil, e.session(bob, false)).Body.Bytes()
	var got leavingResp
	require.NoError(t, json.Unmarshal(raw, &got))
	require.Len(t, got.Leaving, 2)
	assert.Equal(t, "hidden", got.Leaving[0].ID)
	assert.Equal(t, "Hidden", got.Leaving[0].Name)
	assert.True(t, got.Leaving[0].Hidden)
	assert.Equal(t, "notes", got.Leaving[1].ID)
	assert.False(t, got.Leaving[1].Hidden)
	require.Len(t, got.Modules, 1, "a member's modules are the switched-on ones, as before")
	assert.Equal(t, "photos", got.Modules[0].ID)

	// Alice sees her own: drafts, off; not Bob's.
	got = decodeJSON[leavingResp](t, e.do(http.MethodGet, "/api/account", nil, e.session(alice, false)))
	require.Len(t, got.Leaving, 1)
	assert.Equal(t, "drafts", got.Leaving[0].ID)
	assert.Len(t, got.Modules, 4, "the owner's modules are the visible ones, as before")

	// Someone connected to nothing gets an empty list, never null; a hidden module is not named to them.
	carol := e.person(acc, "Carol", core.RoleMember, false)
	body := e.do(http.MethodGet, "/api/account", nil, e.session(carol, false)).Body.String()
	assert.Contains(t, body, `"leaving":[]`)
	assert.NotContains(t, body, "hidden")

	// After signing out, the module is gone for that person.
	e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{})
	w := e.do(http.MethodPut, setupPath("notes"), signOutValues(), e.session(bob, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got = decodeJSON[leavingResp](t, e.do(http.MethodGet, "/api/account", nil, e.session(bob, false)))
	require.Len(t, got.Leaving, 1)
	assert.Equal(t, "hidden", got.Leaving[0].ID)
}

// TestAccountLeavingStoreError: a failed lookup of the record leaves "leaving" empty and logs it, and the page still
// answers with its modules.
func TestAccountLeavingStoreError(t *testing.T) {
	e := newEnv(t)
	acc, _ := e.account("Kowalscy", "Alice", false)
	bob := e.person(acc, "Bob", core.RoleMember, false)
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	e.moduleWith("photos", core.Visibility{All: true}, personManifest("photos"))
	e.enable(acc.ID, "photos", false)
	e.connect(bob, "notes") // off: leaving, were the lookup to work
	e.st.Fail("PersonSetups.ListByPerson", errors.New("boom"))

	w := e.do(http.MethodGet, "/api/account", nil, e.session(bob, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"leaving":[]`)
	got := decodeJSON[leavingResp](t, w)
	assert.Empty(t, got.Leaving)
	require.Len(t, got.Modules, 1)
	assert.Equal(t, "photos", got.Modules[0].ID)
	logged := e.logs.FilterMessage("admin: cannot list the modules to sign out of").All()
	require.Len(t, logged, 1)
	assert.Equal(t, zapcore.WarnLevel, logged[0].Level)

	e.st.Fail("PersonSetups.ListByPerson", nil)
	got = decodeJSON[leavingResp](t, e.do(http.MethodGet, "/api/account", nil, e.session(bob, false)))
	require.Len(t, got.Leaving, 1, "the next read tries again")
	assert.Equal(t, "notes", got.Leaving[0].ID)
}

// TestPersonSetupRecordLifecycle: the record is set by a configured setup answer (GET or PUT), dropped by one that
// is not configured, and goes with the person, the account and a wiped module; account-scoped modules keep none.
func TestPersonSetupRecordLifecycle(t *testing.T) {
	ended := make(chan deployapi.Job, 8)
	e := newEnvWith(t, modules.Options{PollEvery: time.Millisecond, OnJobEnd: func(j deployapi.Job) { ended <- j }})
	acc, alice := e.account("Kowalscy", "Alice", true)
	bob := e.person(acc, "Bob", core.RoleMember, false)
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	e.moduleWith("photos", core.Visibility{All: true}, personManifest("photos"))
	e.enable(acc.ID, "notes", false)
	e.enable(acc.ID, "photos", false)
	get := func(p core.Person, m string) {
		t.Helper()
		w := e.do(http.MethodGet, setupPath(m), nil, e.session(p, false))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	}

	// Set by a GET, dropped by a GET, set by a PUT.
	e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{Configured: true})
	get(bob, "notes")
	assert.True(t, e.isConnected(bob, "notes"))
	e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{Step: "code"})
	get(bob, "notes")
	assert.False(t, e.isConnected(bob, "notes"), "a half-done setup is not connected")
	e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{Configured: true})
	w := e.do(http.MethodPut, setupPath("notes"), values("code", "123456"), e.session(bob, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.True(t, e.isConnected(bob, "notes"))
	for _, p := range []core.Person{alice, bob} {
		e.caller.SetPersonSetup("photos", p.ID, contract.SetupState{Configured: true})
		get(p, "photos")
	}
	e.caller.SetPersonSetup("notes", alice.ID, contract.SetupState{Configured: true})
	get(alice, "notes")
	assert.Len(t, e.st.PersonSetupRecords(), 4)

	// The records hold ids and a time only.
	for _, r := range e.st.PersonSetupRecords() {
		assert.Equal(t, acc.ID, r.Account)
		assert.False(t, r.UpdatedAt.IsZero())
	}

	// A wiped module takes its records along, once the wipe succeeded.
	w = e.do(http.MethodDelete, "/api/admin/modules/photos?data=wipe", nil, e.session(alice, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Len(t, e.st.PersonSetupRecords(), 4, "accepted is not done")
	e.dep.DropInfo("photos")
	e.dep.Finish(decodeJSON[deployapi.Job](t, w).ID, deployapi.JobSucceeded)
	waitJob(t, ended)
	assert.False(t, e.isConnected(alice, "photos"))
	assert.False(t, e.isConnected(bob, "photos"))
	assert.Len(t, e.st.PersonSetupRecords(), 2)

	// A removed person takes theirs along.
	w = e.do(http.MethodDelete, "/api/account/members/"+string(bob.ID), nil, e.session(alice, true))
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	require.Len(t, e.st.PersonSetupRecords(), 1)
	assert.Equal(t, alice.ID, e.st.PersonSetupRecords()[0].Person)

	// And a deleted account all of its own.
	require.NoError(t, e.st.Accounts().Delete(t.Context(), acc.ID))
	assert.Empty(t, e.st.PersonSetupRecords())
}

// TestMemberSignsOutAfterTheOwnerSwitchesOff is the security review's reproduction, now passing: a member signed in
// to a person-scoped module (the hub learns it from a relayed setup answer) can still sign out after the owner
// switches the module off, and is then out of it for good.
func TestMemberSignsOutAfterTheOwnerSwitchesOff(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	e.enable(acc.ID, "notes", false)
	e.caller.SetPersonSetup("notes", member.ID, contract.SetupState{Configured: true, Step: "code",
		Fields: map[string]bool{"login": true, "password": true, "code": true}})
	w := e.do(http.MethodGet, setupPath("notes"), nil, e.session(member, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.True(t, e.isConnected(member, "notes"))

	w = e.do(http.MethodPost, "/api/account/modules/notes/disable", nil, e.session(owner, true))
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())

	e.caller.SetPersonSetup("notes", member.ID, contract.SetupState{})
	n := len(e.caller.Calls())
	w = e.do(http.MethodPut, setupPath("notes"), signOutValues(), e.session(member, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	calls := e.caller.Calls()
	require.Len(t, calls, n+1, "the sign-out reaches the module")
	assert.Equal(t, "PutSetup", calls[n].Method)
	assert.Equal(t, member.ID, calls[n].Person)
	assert.False(t, e.isConnected(member, "notes"))

	w = e.do(http.MethodPut, setupPath("notes"), values("code", "123456"), e.session(member, true))
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), `"module_off"`)
	assert.Len(t, e.caller.Calls(), n+1)
}

// TestGetSetupWhenOffOrHidden: reading one's own person-scoped setup state is unchanged while the module is on or
// off; for a module hidden from the account a connected person still reads it (the web app takes the sign-out's
// keys from it), and anyone else gets the 404 of a module that does not exist, before the module is asked.
func TestGetSetupWhenOffOrHidden(t *testing.T) {
	for _, owner := range []bool{true, false} {
		for _, state := range []string{"on", "off", "hidden"} {
			for _, connected := range []bool{true, false} {
				name := fmt.Sprintf("owner=%v/%s/connected=%v", owner, state, connected)
				t.Run(name, func(t *testing.T) {
					e := newEnv(t)
					acc, alice := e.account("Kowalscy", "Alice", false)
					other, _ := e.account("Nowakowie", "Jan", false)
					who := alice
					if !owner {
						who = e.person(acc, "Bob", core.RoleMember, false)
					}
					vis := core.Visibility{All: true}
					if state == "hidden" {
						vis = core.Visibility{Accounts: []core.AccountID{other.ID}}
					}
					e.moduleWith("notes", vis, personManifest("notes"))
					require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{
						AccountID: acc.ID, ModuleID: "notes", Enabled: state != "off", UpdatedAt: time.Now()}))
					if connected {
						e.connect(who, "notes")
					}
					e.caller.SetPersonSetup("notes", who.ID, contract.SetupState{Configured: true, Step: "code",
						Fields: map[string]bool{"login": true, "password": true, "code": true}})

					got := e.do(http.MethodGet, setupPath("notes"), nil, e.session(who, false))
					if state == "hidden" && !connected {
						assert.Equal(t, http.StatusNotFound, got.Code, got.Body.String())
						assert.Equal(t, "not_found", errCode(t, got))
						assert.Empty(t, e.caller.Calls(), "nothing reaches the module")
						assert.False(t, e.isConnected(who, "notes"))
						return
					}
					require.Equal(t, http.StatusOK, got.Code, got.Body.String())
					var body struct {
						Configured bool `json:"configured"`
						Fields     []struct {
							Key string `json:"key"`
						} `json:"fields"`
					}
					require.NoError(t, json.Unmarshal(got.Body.Bytes(), &body))
					assert.True(t, body.Configured)
					assert.Len(t, body.Fields, 3, "the sign-out's keys")
					calls := e.caller.Calls()
					require.Len(t, calls, 1)
					assert.Equal(t, "GetSetup", calls[0].Method)
					assert.Equal(t, who.ID, calls[0].Person)
					assert.True(t, e.isConnected(who, "notes"), "the record follows the answer")
				})
			}
		}
	}
}

// TestHiddenGetDropsTheRecord: a connected person's read of a hidden module that answers "not configured" drops the
// record, and the module is a 404 for them from then on.
func TestHiddenGetDropsTheRecord(t *testing.T) {
	e := newEnv(t)
	acc, _ := e.account("Kowalscy", "Alice", false)
	other, _ := e.account("Nowakowie", "Jan", false)
	bob := e.person(acc, "Bob", core.RoleMember, false)
	e.moduleWith("notes", core.Visibility{Accounts: []core.AccountID{other.ID}}, personManifest("notes"))
	e.connect(bob, "notes")
	e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{})
	got := e.do(http.MethodGet, setupPath("notes"), nil, e.session(bob, false))
	require.Equal(t, http.StatusOK, got.Code, got.Body.String())
	assert.False(t, e.isConnected(bob, "notes"))
	got = e.do(http.MethodGet, setupPath("notes"), nil, e.session(bob, false))
	assert.Equal(t, http.StatusNotFound, got.Code)
	assert.Len(t, e.caller.Calls(), 1)
}

// TestAccountPeopleColors: GET /api/account's "people_colors" gives each person of the viewer's family the palette
// index of the family's order (the first to join purple, then teal, orange, ...), the same the tabs carry, and names
// nobody of another family.
func TestAccountPeopleColors(t *testing.T) {
	e := newEnv(t)
	acc, alice := e.account("Kowalscy", "Alice", false)
	bob := e.person(acc, "Bob", core.RoleMember, false)
	carol := e.person(acc, "Carol", core.RoleMember, false)
	_, jan := e.account("Nowakowie", "Jan", false)

	for _, p := range []core.Person{alice, carol} {
		got := decodeJSON[struct {
			Colors map[string]int `json:"people_colors"`
		}](t, e.do(http.MethodGet, "/api/account", nil, e.session(p, false)))
		assert.Equal(t, map[string]int{string(alice.ID): 1, string(bob.ID): 4, string(carol.ID): 2}, got.Colors)
		assert.NotContains(t, got.Colors, string(jan.ID))
	}
}
