package admin_test

import (
	"encoding/json"
	"image/color"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// only lets the owner and the people named, and nobody else of the owner's account, use module m (the owner's PUT
// .../access, through the module service).
func (e *env) only(owner core.Person, m core.ModuleID, people ...core.Person) {
	e.t.Helper()
	acc := core.ModuleAccess{Selected: true, People: []core.PersonID{}}
	for _, p := range people {
		acc.People = append(acc.People, p.ID)
	}
	_, _, err := e.mods.SetAccess(e.t.Context(), owner.AccountID, m, acc, owner.ID, "198.51.100.7")
	require.NoError(e.t, err)
}

// family is an account with Alice (the owner), Bob and Carol (members).
func (e *env) family() (core.Account, core.Person, core.Person, core.Person) {
	e.t.Helper()
	acc, alice := e.account("Alice's family", "Alice", false)
	return acc, alice, e.person(acc, "Bob", core.RoleMember, false), e.person(acc, "Carol", core.RoleMember, false)
}

// moduleIDs is the ids of GET /api/account's "modules" for token.
func (e *env) moduleIDs(token string) []string {
	e.t.Helper()
	got := decodeJSON[leavingResp](e.t, e.do(http.MethodGet, "/api/account", nil, token))
	out := []string{}
	for _, m := range got.Modules {
		out = append(out, m.ID)
	}
	return out
}

// TestAccountLeftOut: GET /api/account lists a module open to selected people to the owner (with its access) and to
// the people picked, and not at all to a member left out; a module open to the whole family is listed to everyone as
// before.
func TestAccountLeftOut(t *testing.T) {
	e := newEnv(t)
	acc, alice, bob, carol := e.family()
	e.module("school", core.Visibility{All: true})
	e.module("photos", core.Visibility{All: true})
	e.enable(acc.ID, "school", true)
	e.enable(acc.ID, "photos", true)
	e.only(alice, "school", bob)

	assert.Equal(t, []string{"photos", "school"}, e.moduleIDs(e.session(alice, false)), "the owner is never left out")
	assert.Equal(t, []string{"photos", "school"}, e.moduleIDs(e.session(bob, false)))
	w := e.do(http.MethodGet, "/api/account", nil, e.session(carol, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, []string{"photos"}, e.moduleIDs(e.session(carol, false)), "no card of the module")
	assert.NotContains(t, w.Body.String(), "school", "not even its name")

	// The owner's payload names the list; a member's names none.
	got := decodeJSON[struct {
		Modules []map[string]json.RawMessage `json:"modules"`
	}](t, e.do(http.MethodGet, "/api/account", nil, e.session(alice, false)))
	require.Len(t, got.Modules, 2)
	assert.JSONEq(t, `{"mode":"selected","people":["`+string(bob.ID)+`"]}`, string(got.Modules[1]["access"]))
	assert.NotContains(t, e.do(http.MethodGet, "/api/account", nil, e.session(bob, false)).Body.String(), `"access"`)

	// Back to the whole family: Carol sees it again.
	_, _, err := e.mods.SetAccess(t.Context(), acc.ID, "school", core.ModuleAccess{}, alice.ID, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"photos", "school"}, e.moduleIDs(e.session(carol, false)))
}

// TestLeavingLeftOut: a person left out of a person-scoped module their own setup is still connected to keeps it in
// "leaving" as hidden (the "no longer available" card with "Sign out" only), whether the module is on or off; a
// person picked keeps the card of a module that is on; a person left out and not connected sees nothing of it.
func TestLeavingLeftOut(t *testing.T) {
	e := newEnv(t)
	acc, alice, bob, carol := e.family()
	dana := e.person(acc, "Dana", core.RoleMember, false)
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	e.moduleWith("drafts", core.Visibility{All: true}, personManifest("drafts"))
	e.enable(acc.ID, "notes", false)
	e.only(alice, "notes", bob)
	e.only(alice, "drafts", bob) // off and left out
	for _, p := range []core.Person{alice, bob, carol} {
		e.connect(p, "notes")
	}
	e.connect(carol, "drafts")

	leaving := func(p core.Person) leavingResp {
		return decodeJSON[leavingResp](t, e.do(http.MethodGet, "/api/account", nil, e.session(p, false)))
	}
	got := leaving(carol)
	assert.Empty(t, got.Modules, "no card of either")
	require.Len(t, got.Leaving, 2)
	assert.Equal(t, "drafts", got.Leaving[0].ID)
	assert.True(t, got.Leaving[0].Hidden, "off and left out: hidden too")
	assert.Equal(t, "notes", got.Leaving[1].ID)
	assert.True(t, got.Leaving[1].Hidden, "on for the family, but Carol only signs out")

	for _, p := range []core.Person{alice, bob} {
		got = leaving(p)
		assert.Empty(t, got.Leaving, p.Name)
		require.Len(t, got.Modules, 1+boolInt(p.Role == core.RoleOwner), p.Name)
	}
	got = leaving(dana)
	assert.Empty(t, got.Leaving, "left out and never connected: nothing")
	assert.Empty(t, got.Modules)

	// A module open to the whole family is a card again, the sign-out row goes.
	_, _, err := e.mods.SetAccess(t.Context(), acc.ID, "notes", core.ModuleAccess{}, alice.ID, "")
	require.NoError(t, err)
	got = leaving(carol)
	require.Len(t, got.Modules, 1)
	assert.Equal(t, "notes", got.Modules[0].ID)
	require.Len(t, got.Leaving, 1)
	assert.Equal(t, "drafts", got.Leaving[0].ID)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestIconsLeftOut: a module's icon is shown to the owner and the people picked, never to a person left out (the
// list skips it, the icon is the 404 of one that does not exist), unless the module is on their "leaving" list; the
// superadmin sees every icon as before; a module open to the whole family shows its icon to everyone.
func TestIconsLeftOut(t *testing.T) {
	e := newEnv(t)
	acc, alice, bob, carol := e.family()
	dana := e.person(acc, "Dana", core.RoleMember, false)
	_, super := e.account("Admins", "Eve", true)
	blue := iconPNG(t, 128, color.NRGBA{B: 0xff, A: 0xff})
	e.moduleWith("school", core.Visibility{All: true}, withIcon("school", blue))
	e.moduleWith("photos", core.Visibility{All: true}, withIcon("photos", blue))
	notes := personManifest("notes")
	notes.Icon = blue
	e.moduleWith("notes", core.Visibility{All: true}, notes)
	for _, m := range []core.ModuleID{"school", "photos", "notes"} {
		e.enable(acc.ID, m, true)
	}
	e.only(alice, "school", bob)
	e.only(alice, "notes", bob)
	e.connect(carol, "notes") // left out, still signed in: her sign-out card keeps its icon

	icons := func(p core.Person) []string {
		w := e.do(http.MethodGet, "/api/account/icons", nil, e.session(p, false))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		return keys(decodeJSON[map[string]string](t, w))
	}
	all := []string{"notes", "photos", "school"}
	assert.Equal(t, all, icons(alice))
	assert.Equal(t, all, icons(bob))
	assert.Equal(t, all, icons(super), "the superadmin as before")
	assert.Equal(t, []string{"notes", "photos"}, icons(carol))
	assert.Equal(t, []string{"photos"}, icons(dana))

	icon := func(m string, p core.Person) *testResponse {
		w := e.do(http.MethodGet, "/api/account/icons/"+m, nil, e.session(p, false))
		return &testResponse{code: w.Code, header: w.Header(), body: w.Body.Bytes()}
	}
	for _, p := range []core.Person{alice, bob, super} {
		assert.Equal(t, http.StatusOK, icon("school", p).code, p.Name)
	}
	assert.Equal(t, http.StatusOK, icon("notes", carol).code, "on her leaving list")
	assert.Equal(t, http.StatusOK, icon("photos", carol).code, "open to the whole family")
	missing := icon("nothing", carol)
	for _, tc := range []struct {
		m string
		p core.Person
	}{{"school", carol}, {"school", dana}, {"notes", dana}} {
		r := icon(tc.m, tc.p)
		assert.Equal(t, missing.code, r.code, "%s for %s", tc.m, tc.p.Name)
		assert.Equal(t, string(missing.body), string(r.body), "%s for %s", tc.m, tc.p.Name)
	}
	assert.Equal(t, http.StatusNotFound, missing.code)

	// A failed lookup of the sign-out cards drops only their icons.
	e.st.Fail("PersonSetups.ListByPerson", assert.AnError)
	assert.Equal(t, []string{"photos"}, icons(carol))
	assert.Equal(t, all, icons(bob))
	e.st.Fail("PersonSetups.ListByPerson", nil)
	e.st.Fail("Modules.GetAccountModule", assert.AnError)
	assert.Equal(t, http.StatusInternalServerError, icon("school", carol).code, "a store error is no answer")
}

// TestStatusLeftOut: GET .../status is the 404 of a module that does not exist for a person left out, and asks the
// module nothing; the owner and a person picked read it, and anyone reads a module open to the whole family.
func TestStatusLeftOut(t *testing.T) {
	e := newEnv(t)
	acc, alice, bob, carol := e.family()
	e.module("school", core.Visibility{All: true})
	e.module("photos", core.Visibility{All: true})
	e.enable(acc.ID, "school", true)
	e.enable(acc.ID, "photos", true)
	e.only(alice, "school", bob)
	e.caller.SetStatus("school", acc.ID, contract.Status{Configured: true, Healthy: true})
	e.caller.SetStatus("photos", acc.ID, contract.Status{Configured: true, Healthy: true})
	status := func(m string, p core.Person) (int, string) {
		w := e.do(http.MethodGet, "/api/account/modules/"+m+"/status", nil, e.session(p, false))
		return w.Code, w.Body.String()
	}

	code, body := status("school", carol)
	assert.Equal(t, http.StatusNotFound, code, body)
	missingCode, missingBody := status("nothing", carol)
	assert.Equal(t, missingCode, code)
	assert.JSONEq(t, missingBody, body, "the same answer as a module that does not exist")
	assert.Empty(t, e.caller.Calls(), "nothing reaches the module")

	for _, p := range []core.Person{alice, bob} {
		code, body = status("school", p)
		assert.Equal(t, http.StatusOK, code, "%s: %s", p.Name, body)
	}
	code, body = status("photos", carol)
	assert.Equal(t, http.StatusOK, code, body)

	e.st.Fail("Modules.GetAccountModule", assert.AnError)
	code, _ = status("school", carol)
	assert.Equal(t, http.StatusInternalServerError, code)
}

// TestAccountSetupLeftOut: an account-scoped setup is read by a person left out as a module that does not exist
// (404), and their write is the member's forbidden before step-up, as for a module that does not exist; the owner's
// setup is unchanged and a person picked reads it as before.
func TestAccountSetupLeftOut(t *testing.T) {
	e := newEnv(t)
	acc, alice, bob, carol := e.family()
	e.module("school", core.Visibility{All: true})
	e.enable(acc.ID, "school", false)
	e.only(alice, "school", bob)
	e.caller.SetSetup("school", acc.ID, contract.SetupState{Configured: true,
		Fields: map[string]bool{"login": true, "password": true}})

	get := func(m string, p core.Person) (int, string) {
		w := e.do(http.MethodGet, setupPath(m), nil, e.session(p, false))
		return w.Code, w.Body.String()
	}
	code, body := get("school", carol)
	assert.Equal(t, http.StatusNotFound, code, body)
	_, missing := get("nothing", carol)
	assert.JSONEq(t, missing, body)
	for _, stepUp := range []bool{false, true} {
		w := e.do(http.MethodPut, setupPath("school"), values("login", "carol"), e.session(carol, stepUp))
		m := e.do(http.MethodPut, setupPath("nothing"), values("login", "carol"), e.session(carol, stepUp))
		assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
		assert.Equal(t, "forbidden", errCode(t, w))
		assert.Equal(t, m.Code, w.Code)
		assert.JSONEq(t, m.Body.String(), w.Body.String(), "the same answer as a module that does not exist")
	}
	assert.Empty(t, e.caller.Calls(), "nothing reaches the module")

	code, body = get("school", bob)
	assert.Equal(t, http.StatusOK, code, body)
	code, body = get("school", alice)
	assert.Equal(t, http.StatusOK, code, body)
	w := e.do(http.MethodPut, setupPath("school"), values("login", "alice", "password", "pw"), e.session(alice, true))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
}

// TestPersonSetupLeftOut: a person left out of a person-scoped module is treated as for a module hidden from the
// family. Not signed in, its setup is the answer of a module that does not exist (404 to read, the member's
// forbidden to write, before step-up). Signed in, they read their own setup and sign out, and nothing else: any other
// write is 403 module_off before step-up, whether the module is on or off, and reaches nothing. After the sign-out
// the module is gone for them. A person picked writes as before.
func TestPersonSetupLeftOut(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(map[bool]string{true: "on", false: "off"}[on], func(t *testing.T) {
			e := newEnv(t)
			acc, alice, bob, carol := e.family()
			dana := e.person(acc, "Dana", core.RoleMember, false)
			e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
			require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{AccountID: acc.ID,
				ModuleID: "notes", Enabled: on, UpdatedAt: time.Now()}))
			e.only(alice, "notes", bob)
			e.connect(carol, "notes")
			e.caller.SetPersonSetup("notes", carol.ID, contract.SetupState{Configured: true, Step: "code",
				Fields: map[string]bool{"login": true, "password": true, "code": true}})
			login := values("login", "carol", "code", "123456")

			// Dana, left out and never signed in: the answers of a module that does not exist.
			w := e.do(http.MethodGet, setupPath("notes"), nil, e.session(dana, false))
			m := e.do(http.MethodGet, setupPath("nothing"), nil, e.session(dana, false))
			assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
			assert.JSONEq(t, m.Body.String(), w.Body.String())
			for _, body := range []map[string]any{login, signOutValues()} {
				w = e.do(http.MethodPut, setupPath("notes"), body, e.session(dana, true))
				m = e.do(http.MethodPut, setupPath("nothing"), body, e.session(dana, true))
				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				assert.JSONEq(t, m.Body.String(), w.Body.String())
			}
			assert.Empty(t, e.caller.Calls(), "nothing of Dana's reaches the module")

			// Carol, left out and signed in: any write but the sign-out is module_off before step-up.
			for _, stepUp := range []bool{false, true} {
				w = e.do(http.MethodPut, setupPath("notes"), login, e.session(carol, stepUp))
				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				assert.Equal(t, "module_off", errCode(t, w))
			}
			assert.Empty(t, e.caller.Calls(), "the refused writes reach nothing")
			assert.Zero(t, countOf(e.auditActions(acc.ID), "module.setup"), "nothing of it is audited")

			// She reads her own state, the keys of her sign-out.
			w = e.do(http.MethodGet, setupPath("notes"), nil, e.session(carol, false))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			got := decodeJSON[personSetupResp](t, w)
			assert.True(t, got.Configured)
			assert.Len(t, got.Fields, 3)

			// The sign-out still needs step-up, then reaches the module naming her.
			w = e.do(http.MethodPut, setupPath("notes"), signOutValues(), e.session(carol, false))
			assert.Equal(t, "step_up_required", errCode(t, w))
			e.caller.SetPersonSetup("notes", carol.ID, contract.SetupState{})
			w = e.do(http.MethodPut, setupPath("notes"), signOutValues(), e.session(carol, true))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			calls := e.caller.Calls()
			require.Len(t, calls, 2)
			assert.Equal(t, "PutSetup", calls[1].Method)
			assert.Equal(t, carol.ID, calls[1].Person)
			assert.False(t, e.isConnected(carol, "notes"))

			// Signed out, the module is gone for her.
			assert.Empty(t, decodeJSON[leavingResp](t, e.do(http.MethodGet, "/api/account", nil,
				e.session(carol, false))).Leaving)
			w = e.do(http.MethodGet, setupPath("notes"), nil, e.session(carol, false))
			assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())

			// Bob, picked, writes his own login while the module is on; the owner too.
			e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{Configured: true})
			e.caller.SetPersonSetup("notes", alice.ID, contract.SetupState{Configured: true})
			for _, p := range []core.Person{bob, alice} {
				w = e.do(http.MethodPut, setupPath("notes"), login, e.session(p, true))
				if on {
					assert.Equal(t, http.StatusOK, w.Code, "%s: %s", p.Name, w.Body.String())
				} else {
					assert.Equal(t, "module_off", errCode(t, w), p.Name)
				}
			}
		})
	}
}
