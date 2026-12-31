package admin_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The code the fake module shows: one that appears nowhere else, so any copy of it in a log or an audit entry shows.
const pairingCode = "QX7R-K2M9"

// codeManifest is a module whose setup asks for a phone number, then shows a code to type on another device: the
// second step has only a code field (a waiting step).
func codeManifest(scope string) contract.Manifest {
	m := manifest("notes")
	m.SetupScope = scope
	m.PersonDelete = scope == contract.SetupScopePerson
	m.SetupSteps = []contract.SetupStep{
		{ID: "phone", Note: map[string]string{"en": "Your phone number"}},
		{ID: "link", Note: map[string]string{"en": "Type the code on your other device"}},
	}
	m.Setup = []contract.SetupField{
		{Key: "phone", Label: map[string]string{"en": "Phone"}, Type: contract.FieldText, Required: true, Step: "phone"},
		{Key: "pairing", Label: map[string]string{"en": "Pairing code"}, Type: contract.FieldCode, Step: "link"},
	}
	return m
}

type codeSetupResp struct {
	Fields []struct {
		Key  string `json:"key"`
		Type string `json:"type"`
		Step string `json:"step"`
	} `json:"fields"`
	Step  string            `json:"step"`
	Note  map[string]string `json:"note"`
	Codes map[string]string `json:"codes"`
}

// setCodeSetup makes the fake module answer st for owner at module id, in either scope.
func (e *env) setCodeSetup(id string, scope string, owner core.Person, st contract.SetupState) {
	if scope == contract.SetupScopePerson {
		e.caller.SetPersonSetup(core.ModuleID(id), owner.ID, st)
		return
	}
	e.caller.SetSetup(core.ModuleID(id), owner.AccountID, st)
}

// TestSetupCodes: the hub passes the codes of the step a module names (none: the first), for an account-scoped and a
// person-scoped setup, on a read and on the answer to a write; the code reaches no log line and no audit entry.
func TestSetupCodes(t *testing.T) {
	for _, scope := range []string{contract.SetupScopeAccount, contract.SetupScopePerson} {
		t.Run(scope, func(t *testing.T) {
			e := newEnv(t)
			acc, owner := e.account("Kowalscy", "Alice", false)
			e.moduleWith("notes", core.Visibility{All: true}, codeManifest(scope))
			e.enable(acc.ID, "notes", false)
			e.setCodeSetup("notes", scope, owner, contract.SetupState{Step: "link",
				Fields: map[string]bool{"phone": true, "pairing": false},
				Codes:  map[string]string{"pairing": pairingCode}})

			w := e.do(http.MethodGet, setupPath("notes"), nil, e.session(owner, false))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			got := decodeJSON[codeSetupResp](t, w)
			assert.Equal(t, "link", got.Step)
			assert.Equal(t, map[string]string{"pairing": pairingCode}, got.Codes)
			assert.Equal(t, "Type the code on your other device", got.Note["en"])
			require.Len(t, got.Fields, 2)
			assert.Equal(t, contract.FieldCode, got.Fields[1].Type)
			assert.Equal(t, "link", got.Fields[1].Step)

			// A PUT with no values (with step-up, as any setup write) answers the current state; it carries the code too.
			w = e.do(http.MethodPut, setupPath("notes"), values(), e.session(owner, true))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, map[string]string{"pairing": pairingCode}, decodeJSON[codeSetupResp](t, w).Codes)
			calls := e.caller.Calls()
			assert.Empty(t, calls[len(calls)-1].Values)

			for _, en := range e.st.AuditEntries() {
				raw, err := json.Marshal(en)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), pairingCode)
				if en.Action == "module.setup" {
					assert.Empty(t, en.Detail["fields"], "a re-read names no field")
				}
			}
			assert.Contains(t, e.auditActions(acc.ID), "module.setup")
			assert.NotContains(t, e.allLogs(), pairingCode)

			// No code at the other step: the answer has no codes key at all.
			e.setCodeSetup("notes", scope, owner, contract.SetupState{Fields: map[string]bool{"phone": false}})
			w = e.do(http.MethodGet, setupPath("notes"), nil, e.session(owner, false))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.NotContains(t, w.Body.String(), `"codes"`)
		})
	}
}

// TestSetupCodesRefused: an answer with a code for anything but a code field of the step it names (none: the
// first), or a code that is not contract.ValidSetupCode, is a bad answer (502 upstream), on a read and on the answer
// to a write; neither the answer nor a log line repeats the code or its key.
func TestSetupCodesRefused(t *testing.T) {
	m := codeManifest(contract.SetupScopeAccount)
	m.Setup = append(m.Setup, contract.SetupField{Key: "hint", Label: map[string]string{"en": "Hint"},
		Type: contract.FieldCode, Step: "phone"})
	require.Empty(t, contract.Validate(m))
	// A fresh family per case: each case's PUT is a setup write, and those are 5 per 10 minutes.
	family := func(t *testing.T) (*env, core.AccountID, string) {
		e := newEnv(t)
		acc, owner := e.account("Kowalscy", "Alice", false)
		e.moduleWith("notes", core.Visibility{All: true}, m)
		e.module("school", core.Visibility{All: true})
		e.enable(acc.ID, "notes", false)
		e.enable(acc.ID, "school", false)
		return e, acc.ID, e.session(owner, true)
	}

	for _, tt := range []struct {
		name  string
		st    contract.SetupState
		marks []string
	}{
		{"a key the manifest does not have", contract.SetupState{Step: "link",
			Codes: map[string]string{"pairing": pairingCode, "zz-unknown-key": pairingCode}}, []string{"zz-unknown-key"}},
		{"a field the person types", contract.SetupState{Step: "phone", Codes: map[string]string{"phone": pairingCode}}, nil},
		{"a code field of another step", contract.SetupState{Step: "link", Codes: map[string]string{"hint": pairingCode}}, nil},
		{"no step is the first", contract.SetupState{Codes: map[string]string{"pairing": pairingCode}}, nil},
		{"lower case", contract.SetupState{Step: "link", Codes: map[string]string{"pairing": "qx7r-k2m9"}},
			[]string{"qx7r-k2m9"}},
		{"too long", contract.SetupState{Step: "link",
			Codes: map[string]string{"pairing": strings.Repeat("Q", contract.SetupCodeMax+1)}},
			[]string{strings.Repeat("Q", contract.SetupCodeMax+1)}},
		{"a dash at the end", contract.SetupState{Step: "link", Codes: map[string]string{"pairing": "QX7R-"}}, []string{"QX7R-"}},
		{"empty", contract.SetupState{Step: "link", Codes: map[string]string{"pairing": ""}}, nil},
		{"text in it", contract.SetupState{Step: "link", Codes: map[string]string{"pairing": "<b>QX7R</b>"}},
			[]string{"<b>", "QX7R"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, acc, tok := family(t)
			e.caller.SetSetup("notes", acc, tt.st)
			for _, method := range []string{http.MethodGet, http.MethodPut} {
				var body any
				if method == http.MethodPut {
					body = values()
				}
				w := e.do(method, setupPath("notes"), body, tok)
				assert.Equal(t, http.StatusBadGateway, w.Code, "%s: %s", method, w.Body.String())
				assert.Equal(t, "upstream", errCode(t, w))
				for _, mark := range append(tt.marks, pairingCode) {
					assert.NotContains(t, w.Body.String(), mark)
					assert.NotContains(t, e.allLogs(), mark)
				}
			}
		})
	}

	// A module without code fields may not send one either.
	e, acc, tok := family(t)
	e.caller.SetSetup("school", acc, contract.SetupState{Codes: map[string]string{"login": pairingCode}})
	w := e.do(http.MethodGet, setupPath("school"), nil, tok)
	assert.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.NotContains(t, e.allLogs(), pairingCode)
}

// TestSetupPutRefusesCodeKeys: a setup write that carries a code field's key, with a value or "", is 400 invalid
// before the module is called or anything is audited.
func TestSetupPutRefusesCodeKeys(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	e.moduleWith("notes", core.Visibility{All: true}, codeManifest(contract.SetupScopePerson))
	e.enable(acc.ID, "notes", false)
	tok := e.session(owner, true)

	for _, body := range []map[string]any{
		values("pairing", pairingCode),
		values("pairing", ""),
		values("phone", "", "pairing", ""),
		values("phone", "+48 600 000 000", "pairing", pairingCode),
	} {
		w := e.do(http.MethodPut, setupPath("notes"), body, tok)
		assert.Equal(t, http.StatusBadRequest, w.Code, "%v: %s", body, w.Body.String())
		assert.Equal(t, "invalid", errCode(t, w))
		assert.NotContains(t, w.Body.String(), pairingCode)
	}
	assert.Empty(t, e.caller.Calls())
	assert.Empty(t, e.auditActions(acc.ID))
	assert.NotContains(t, e.allLogs(), pairingCode)
}

// TestSignOutSkipsCodeKeys: the disconnect is every setup key but the code fields' "": it is relayed while the module
// is switched off; with a code key it is no sign-out (module_off there, invalid while the module is on).
func TestSignOutSkipsCodeKeys(t *testing.T) {
	e := newEnv(t)
	acc, alice := e.account("Kowalscy", "Alice", false)
	e.moduleWith("notes", core.Visibility{All: true}, codeManifest(contract.SetupScopePerson))
	tok := e.session(alice, true)

	// Switched off: only the sign-out passes, and it names no code key.
	w := e.do(http.MethodPut, setupPath("notes"), values("phone", "", "pairing", ""), tok)
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.Equal(t, "module_off", errCode(t, w))
	assert.Empty(t, e.caller.Calls())
	w = e.do(http.MethodPut, setupPath("notes"), values("phone", ""), tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	calls := e.caller.Calls()
	require.Len(t, calls, 1)
	assert.Equal(t, map[string]string{"phone": ""}, calls[0].Values)
	var fields []string
	for _, en := range e.st.AuditEntries() {
		if en.Action == "module.setup" {
			fields = append(fields, en.Detail["fields"])
		}
	}
	assert.Equal(t, []string{"phone"}, fields, "the audit names the non-code keys only")

	// Switched on: a code key is refused as invalid.
	e.enable(acc.ID, "notes", false)
	w = e.do(http.MethodPut, setupPath("notes"), values("phone", "", "pairing", ""), tok)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "invalid", errCode(t, w))
	assert.Len(t, e.caller.Calls(), 1)
}

// TestAccountHasSetup: GET /api/account says per module whether its manifest has a setup field, for the owner and a
// member alike.
func TestAccountHasSetup(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	e.module("school", core.Visibility{All: true})
	bare := manifest("vault")
	bare.Setup = nil
	e.moduleWith("vault", core.Visibility{All: true}, bare)
	e.moduleWith("notes", core.Visibility{All: true}, codeManifest(contract.SetupScopeAccount))
	for _, id := range []core.ModuleID{"school", "vault", "notes"} {
		e.enable(acc.ID, id, false)
	}

	for _, p := range []core.Person{owner, member} {
		var raw struct {
			Modules []map[string]json.RawMessage `json:"modules"`
		}
		w := e.do(http.MethodGet, "/api/account", nil, e.session(p, false))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &raw))
		got := map[string]string{}
		for _, m := range raw.Modules {
			var id string
			require.NoError(t, json.Unmarshal(m["id"], &id))
			got[id] = string(m["has_setup"])
		}
		assert.Equal(t, map[string]string{"school": "true", "vault": "false", "notes": "true"}, got, p.Name)
	}
}

// TestSetupEmptyPutIsAWrite: the apps re-read a waiting step with a GET ("Check" included), so a PUT with no values
// is a setup write like any other: it needs step-up and takes a write token (5 per 10 minutes). A bare session, a
// member's included, gets step_up_required, reaches no module and writes no audit entry, also for a module without a
// code field.
func TestSetupEmptyPutIsAWrite(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	bob := e.person(acc, "Bob", core.RoleMember, false)
	e.moduleWith("notes", core.Visibility{All: true}, codeManifest(contract.SetupScopePerson))
	e.module("school", core.Visibility{All: true}) // login + password, no code field
	e.enable(acc.ID, "notes", false)
	e.enable(acc.ID, "school", false)

	bare := e.session(bob, false)
	for i := range 30 {
		w := e.do(http.MethodPut, setupPath("notes"), values(), bare)
		require.Equal(t, http.StatusForbidden, w.Code, "check %d: %s", i+1, w.Body.String())
		require.Equal(t, "step_up_required", errCode(t, w))
	}
	for _, body := range []any{values(), map[string]any{}} {
		w := e.do(http.MethodPut, setupPath("school"), body, e.session(owner, false))
		assert.Equal(t, http.StatusForbidden, w.Code, "%v: %s", body, w.Body.String())
		assert.Equal(t, "step_up_required", errCode(t, w))
	}
	assert.Empty(t, e.caller.Calls())
	assert.Empty(t, e.auditActions(acc.ID), "a bare session audits nothing")

	// With step-up an empty PUT is a write: it uses up the tries of the login like any other.
	tok := e.session(owner, true)
	for i := range 5 {
		w := e.do(http.MethodPut, setupPath("notes"), values(), tok)
		require.Equal(t, http.StatusOK, w.Code, "write %d: %s", i+1, w.Body.String())
	}
	w := e.do(http.MethodPut, setupPath("notes"), values("phone", "+48 600 000 000"), tok)
	assert.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
	w = e.do(http.MethodPut, setupPath("notes"), values(), tok)
	assert.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
	w = e.do(http.MethodGet, setupPath("notes"), nil, tok)
	assert.Equal(t, http.StatusOK, w.Code, "the re-read, a GET, still passes: %s", w.Body.String())
}

// TestSetupCodesOnlyForTheOwnerOfAnAccountSetup: only the owner does an account-scoped setup, so only the owner gets
// its codes; a member's read of it shows the flags and the step without them.
func TestSetupCodesOnlyForTheOwnerOfAnAccountSetup(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	e.moduleWith("notes", core.Visibility{All: true}, codeManifest(contract.SetupScopeAccount))
	e.enable(acc.ID, "notes", false)
	e.setCodeSetup("notes", contract.SetupScopeAccount, owner, contract.SetupState{Step: "link",
		Fields: map[string]bool{"phone": true}, Codes: map[string]string{"pairing": pairingCode}})

	w := e.do(http.MethodGet, setupPath("notes"), nil, e.session(member, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), pairingCode, "a member reads the owner's live code")
	assert.NotContains(t, w.Body.String(), `"codes"`)
	assert.Equal(t, "link", decodeJSON[codeSetupResp](t, w).Step)

	w = e.do(http.MethodGet, setupPath("notes"), nil, e.session(owner, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, map[string]string{"pairing": pairingCode}, decodeJSON[codeSetupResp](t, w).Codes)
}

// TestSetupCodesNotWhileOff: a person-scoped login is refused while the module is switched off or hidden for the
// family, or the owner left the person out (403 module_off), so the setup read shows no code then either: nobody
// finishes such a login on another device. The read itself (the keys of the sign-out) still answers.
func TestSetupCodesNotWhileOff(t *testing.T) {
	for _, state := range []string{"off", "hidden", "left out"} {
		t.Run(state, func(t *testing.T) {
			e := newEnv(t)
			acc, alice, bob, _ := e.family()
			other, _ := e.account("Nowakowie", "Jan", false)
			e.moduleWith("notes", core.Visibility{All: true}, codeManifest(contract.SetupScopePerson))
			e.enable(acc.ID, "notes", false)
			e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{Step: "link",
				Fields: map[string]bool{"phone": true}, Codes: map[string]string{"pairing": pairingCode}})
			tok := e.session(bob, false)
			w := e.do(http.MethodGet, setupPath("notes"), nil, tok)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, map[string]string{"pairing": pairingCode}, decodeJSON[codeSetupResp](t, w).Codes)

			switch state {
			case "off":
				require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{AccountID: acc.ID,
					ModuleID: "notes", Enabled: false, UpdatedAt: time.Now().UTC()}))
			case "hidden":
				e.moduleWith("notes", core.Visibility{Accounts: []core.AccountID{other.ID}},
					codeManifest(contract.SetupScopePerson))
			case "left out":
				e.only(alice, "notes")
			}
			w = e.do(http.MethodGet, setupPath("notes"), nil, tok)
			require.Equal(t, http.StatusOK, w.Code, "the code on screen kept the read reachable: %s", w.Body.String())
			assert.NotContains(t, w.Body.String(), pairingCode, "a code of a login the hub refuses")
			assert.Equal(t, "link", decodeJSON[codeSetupResp](t, w).Step)
			w = e.do(http.MethodPut, setupPath("notes"), values("phone", "+48 600 000 000"), e.session(bob, true))
			assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			assert.Equal(t, "module_off", errCode(t, w))
		})
	}
}

// TestSetupCodeStepCanSignOut: a waiting step finishes outside the hub. An answer with codes counts as connected in
// the hub's record, so a person left out of the module, or one it is switched off for, while their code is on screen
// can still sign out of the login the other device finished (and is listed as leaving); once the module answers no
// codes and not configured (the code expired), the record goes.
func TestSetupCodeStepCanSignOut(t *testing.T) {
	for _, state := range []string{"off", "left out"} {
		t.Run(state, func(t *testing.T) {
			e := newEnv(t)
			acc, alice, bob, _ := e.family()
			e.moduleWith("notes", core.Visibility{All: true}, codeManifest(contract.SetupScopePerson))
			e.enable(acc.ID, "notes", false)
			e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{Step: "link",
				Fields: map[string]bool{"phone": true}, Codes: map[string]string{"pairing": pairingCode}})
			w := e.do(http.MethodGet, setupPath("notes"), nil, e.session(bob, false))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.True(t, e.isConnected(bob, "notes"), "a login in progress counts as connected")

			if state == "off" {
				require.NoError(t, e.st.Modules().SetAccountModule(t.Context(), core.AccountModule{AccountID: acc.ID,
					ModuleID: "notes", Enabled: false, UpdatedAt: time.Now().UTC()}))
			} else {
				e.only(alice, "notes")
			}
			// Bob's other device takes the code: the module is linked for him.
			e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{Configured: true,
				Fields: map[string]bool{"phone": true}})
			got := decodeJSON[leavingResp](t, e.do(http.MethodGet, "/api/account", nil, e.session(bob, false)))
			require.Len(t, got.Leaving, 1)
			assert.Equal(t, "notes", got.Leaving[0].ID)

			e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{Fields: map[string]bool{"phone": false}})
			w = e.do(http.MethodPut, setupPath("notes"), values("phone", ""), e.session(bob, true))
			require.Equal(t, http.StatusOK, w.Code, "Bob signs out of the login he finished: %s", w.Body.String())
			assert.False(t, e.isConnected(bob, "notes"))
		})
	}

	// The code expired: the step before, no codes, not configured. The record goes.
	e := newEnv(t)
	acc, _, bob, _ := e.family()
	e.moduleWith("notes", core.Visibility{All: true}, codeManifest(contract.SetupScopePerson))
	e.enable(acc.ID, "notes", false)
	e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{Step: "link", Fields: map[string]bool{"phone": true},
		Codes: map[string]string{"pairing": pairingCode}})
	tok := e.session(bob, false)
	require.Equal(t, http.StatusOK, e.do(http.MethodGet, setupPath("notes"), nil, tok).Code)
	require.True(t, e.isConnected(bob, "notes"))
	e.caller.SetPersonSetup("notes", bob.ID, contract.SetupState{Step: "phone", Error: "code_expired",
		Fields: map[string]bool{"phone": false}})
	require.Equal(t, http.StatusOK, e.do(http.MethodGet, setupPath("notes"), nil, tok).Code)
	assert.False(t, e.isConnected(bob, "notes"))
}
