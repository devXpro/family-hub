package admin_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

// sealKey is one module key for the package's tests: an RSA 3072 key takes a while to make.
var sealKey = func() *sealed.KeyPair {
	k, err := sealed.NewKeyPair()
	if err != nil {
		panic(err)
	}
	return k
}()

// personManifest is a module whose setup is per person, in two steps, with a sealed field.
func personManifest(id string) contract.Manifest {
	m := manifest(id)
	m.PersonDelete = true
	m.SetupScope = contract.SetupScopePerson
	m.SetupSteps = []contract.SetupStep{
		{ID: "login", Note: map[string]string{"en": "Sign in to the service", "ru": "Sign in to the service (ru)"}},
		{ID: "code"},
	}
	m.Setup = []contract.SetupField{
		{Key: "login", Label: map[string]string{"en": "Login"}, Type: contract.FieldText, Required: true, Step: "login"},
		{Key: "password", Label: map[string]string{"en": "Password"}, Type: contract.FieldSealed, Required: true,
			Step: "login"},
		{Key: "code", Label: map[string]string{"en": "Code"}, Type: contract.FieldText, Required: true, Step: "code"},
	}
	m.SetupErrors = map[string]map[string]string{"invalid_code": {"en": "The code is wrong", "ru": "The code is wrong (ru)"}}
	return m
}

type personSetupResp struct {
	setupResp
	Step      string            `json:"step"`
	Key       *contract.SealKey `json:"key"`
	Note      map[string]string `json:"note"`
	ErrorText map[string]string `json:"error_text"`
}

func setupPath(id string) string { return "/api/account/modules/" + id + "/setup" }

func values(kv ...string) map[string]any {
	v := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		v[kv[i]] = kv[i+1]
	}
	return map[string]any{"values": v}
}

// TestPersonSetup: in a person-scoped module every person of the account reads and writes their own setup, a member
// included; each module call names that person; the account's configured flag is never written from it.
func TestPersonSetup(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	e.enable(acc.ID, "notes", false) // a member writes only to a module switched on for the family
	e.caller.SetPersonSetup("notes", owner.ID, contract.SetupState{Configured: true, Step: "code",
		Fields: map[string]bool{"login": true, "password": true, "code": true}})
	e.caller.SetPersonSetup("notes", member.ID, contract.SetupState{Step: "login", Key: new(sealKey.Public()),
		Fields: map[string]bool{"login": false, "password": false, "code": false}})

	got := decodeJSON[personSetupResp](t, e.do(http.MethodGet, setupPath("notes"), nil, e.session(owner, false)))
	assert.True(t, got.Configured)
	assert.Equal(t, "code", got.Step)
	assert.Nil(t, got.Key)
	assert.Nil(t, got.Note, "the code step has no note")
	require.Len(t, got.Fields, 3)
	assert.Equal(t, "login", got.Fields[0].Key)
	assert.Equal(t, "sealed", got.Fields[1].Type)

	memberTok := e.session(member, true)
	got = decodeJSON[personSetupResp](t, e.do(http.MethodGet, setupPath("notes"), nil, memberTok))
	assert.False(t, got.Configured)
	assert.Equal(t, "login", got.Step)
	require.NotNil(t, got.Key)
	assert.Equal(t, sealKey.Public(), *got.Key)
	assert.Equal(t, "Sign in to the service", got.Note["en"])

	// The member writes their own setup: a sealed password and a login.
	password, err := sealed.Seal(*got.Key, []byte("member-password"), "notes", string(acc.ID), string(member.ID),
		"password")
	require.NoError(t, err)
	w := e.do(http.MethodPut, setupPath("notes"), values("login", "bob", "password", password), memberTok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), password, "a sealed value is never echoed")
	calls := e.caller.Calls()
	last := calls[len(calls)-1]
	assert.Equal(t, "PutSetup", last.Method)
	assert.Equal(t, member.ID, last.Person, "the module call names the member")
	assert.Equal(t, acc.ID, last.Account)
	assert.Equal(t, password, last.Values["password"], "the sealed value reaches the module as it is")

	// The owner's PUT names the owner; "forget me" is every key "".
	w = e.do(http.MethodPut, setupPath("notes"), values("login", "", "password", "", "code", ""),
		e.session(owner, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	calls = e.caller.Calls()
	assert.Equal(t, owner.ID, calls[len(calls)-1].Person)

	// A person-scoped status is the viewer's own too: no call of any kind wrote the account's flag.
	e.caller.SetStatus("notes", acc.ID, contract.Status{Configured: true, Healthy: true})
	require.Equal(t, http.StatusOK, e.do(http.MethodGet, "/api/account/modules/notes/status", nil, memberTok).Code)
	am, err := e.st.Modules().GetAccountModule(t.Context(), acc.ID, "notes")
	require.NoError(t, err, "the PUT made the switch row")
	assert.False(t, am.Configured, "a person-scoped setup leaves the account's configured flag alone")

	// The audit names the actor and the fields, never a value; no log line holds one.
	var actors []core.PersonID
	for _, en := range e.st.AuditEntries() {
		if en.Action == "module.setup" {
			actors = append(actors, en.Actor)
		}
		assert.NotContains(t, strings.Join(mapValues(en.Detail), " "), password)
	}
	assert.Equal(t, []core.PersonID{member.ID, owner.ID}, actors)
	assert.NotContains(t, e.allLogs(), password)
	assert.NotContains(t, e.allLogs(), "member-password")

	// Nobody reaches another person's setup: no call ever named anyone but the viewer.
	for _, c := range e.caller.Calls() {
		assert.Contains(t, []core.PersonID{owner.ID, member.ID}, c.Person)
	}
}

// TestSetupWritersByScope: a member writes a person-scoped setup of a module switched on for the family, with
// step-up, and is refused (not asked for a passkey, nothing reaches the module) for an account-scoped one, a hidden
// one and a missing one (403 forbidden), and for a login to a person-scoped one that is visible but not switched on
// (403 module_off). TestSignOutWhenOff covers the rest of the off and hidden cases.
func TestSetupWritersByScope(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	other, _ := e.account("Nowakowie", "Jan", false)
	e.module("school", core.Visibility{All: true})
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	e.moduleWith("drafts", core.Visibility{All: true}, personManifest("drafts"))
	e.moduleWith("photos", core.Visibility{Accounts: []core.AccountID{other.ID}}, personManifest("photos"))
	e.enable(acc.ID, "school", false)
	e.enable(acc.ID, "notes", false)
	e.enable(other.ID, "photos", false)

	for _, stepUp := range []bool{false, true} {
		tok := e.session(member, stepUp)
		for _, id := range []string{"school", "drafts", "photos", "no-such", "BAD!"} {
			w := e.do(http.MethodPut, setupPath(id), values("login", "bob"), tok)
			assert.Equal(t, http.StatusForbidden, w.Code, id)
			want := "forbidden"
			if id == "drafts" {
				want = "module_off"
			}
			assert.Equal(t, want, errCode(t, w), id)
		}
	}
	assert.Empty(t, e.caller.Calls())

	// The person-scoped module still needs step-up.
	w := e.do(http.MethodPut, setupPath("notes"), values("login", "bob"), e.session(member, false))
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "step_up_required", errCode(t, w))
	assert.Empty(t, e.caller.Calls())
	w = e.do(http.MethodPut, setupPath("notes"), values("login", "bob"), e.session(member, true))
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

	// Nor does the owner log in to a person-scoped module that is not switched on.
	w = e.do(http.MethodPut, setupPath("drafts"), values("login", "alice"), e.session(owner, true))
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.Equal(t, "module_off", errCode(t, w))
	assert.Len(t, e.caller.Calls(), 1)
}

// TestSealedFieldsRefusePlaintext: a sealed field takes "" or a value of the sealed form only. A plaintext is
// refused with 400 before anything reaches the module or the store, and the refusal does not echo it.
func TestSealedFieldsRefusePlaintext(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	e.enable(acc.ID, "notes", false) // nobody logs in to a person-scoped module that is off
	tok := e.session(owner, true)
	const plain = "plain-password-marker"

	for _, bad := range []string{plain, sealed.Prefix + plain, sealed.Prefix + "kid." + plain,
		sealed.Prefix + "kid." + strings.Repeat("A", 100)} {
		w := e.do(http.MethodPut, setupPath("notes"), values("login", "alice", "password", bad), tok)
		assert.Equal(t, http.StatusBadRequest, w.Code, bad)
		assert.Equal(t, "invalid", errCode(t, w))
		assert.NotContains(t, w.Body.String(), plain)
	}
	assert.Empty(t, e.caller.Calls())
	am, err := e.st.Modules().GetAccountModule(t.Context(), acc.ID, "notes")
	require.NoError(t, err)
	assert.False(t, am.Configured, "the switch row is untouched")
	assert.Empty(t, e.auditActions(acc.ID))
	assert.NotContains(t, e.allLogs(), plain)

	// "" clears, as for every field; a sealed value passes.
	value, err := sealed.Seal(sealKey.Public(), []byte(plain), "notes", string(acc.ID), string(owner.ID), "password")
	require.NoError(t, err)
	for _, ok := range []string{"", value} {
		w := e.do(http.MethodPut, setupPath("notes"), values("password", ok), tok)
		assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	}
	assert.Len(t, e.caller.Calls(), 2)
	assert.NotContains(t, e.allLogs(), value)
}

// TestSetupStepsAndKeys: the hub passes a declared step (none: the first), the step's note and the manifest's text
// of the error code; it refuses (502) an undeclared step and a key no browser may seal to.
func TestSetupStepsAndKeys(t *testing.T) {
	e := newEnv(t)
	_, owner := e.account("Kowalscy", "Alice", false)
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	e.enable(owner.AccountID, "notes", false) // nobody logs in to a person-scoped module that is off
	tok := e.session(owner, false)
	get := func(st contract.SetupState) (int, personSetupResp, string) {
		e.caller.SetPersonSetup("notes", owner.ID, st)
		w := e.do(http.MethodGet, setupPath("notes"), nil, tok)
		var out personSetupResp
		if w.Code == http.StatusOK {
			out = decodeJSON[personSetupResp](t, w)
		}
		return w.Code, out, w.Body.String()
	}

	code, got, _ := get(contract.SetupState{})
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "login", got.Step, "no step is the first")
	assert.Equal(t, "Sign in to the service (ru)", got.Note["ru"])

	code, got, _ = get(contract.SetupState{Step: "code", Error: "invalid_code"})
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "invalid_code", got.Error)
	assert.Equal(t, map[string]string{"en": "The code is wrong", "ru": "The code is wrong (ru)"}, got.ErrorText)

	code, got, body := get(contract.SetupState{Step: "code", Error: "Wrong code, try 1234"})
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "error", got.Error, "a module's text never reaches the browser")
	assert.Nil(t, got.ErrorText)
	assert.NotContains(t, body, "1234")

	code, _, body = get(contract.SetupState{Step: "elsewhere"})
	assert.Equal(t, http.StatusBadGateway, code)
	assert.Contains(t, body, `"error":"upstream"`)
	assert.NotContains(t, body, "elsewhere")

	bad := sealKey.Public()
	bad.Alg = "RSA-OAEP"
	short := sealKey.Public()
	short.SPKI = short.SPKI[:40]
	for _, k := range []contract.SealKey{bad, short, {KID: "x", Alg: sealed.Alg, SPKI: "bm90IGEga2V5"}} {
		code, _, body = get(contract.SetupState{Key: &k})
		assert.Equal(t, http.StatusBadGateway, code, body)
	}

	// The PUT's answer is checked the same way.
	e.caller.SetPersonSetup("notes", owner.ID, contract.SetupState{Step: "elsewhere"})
	w := e.do(http.MethodPut, setupPath("notes"), values("code", "123456"), e.session(owner, true))
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Contains(t, e.auditActions(owner.AccountID), "module.setup", "the module got the values: audited")
}

// TestAccountScopeAnswersUnchanged: a module without the new manifest keys answers exactly as before: no setup
// scope, steps or errors in the account's module list, and no step, key, note or error text in its setup state, even
// when the module sends a step or a key.
func TestAccountScopeAnswersUnchanged(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	e.module("school", core.Visibility{All: true})
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	e.caller.SetSetup("school", acc.ID, contract.SetupState{Configured: true, Step: "login", Key: new(sealKey.Public()),
		Fields: map[string]bool{"login": true, "password": true}})

	var raw struct {
		Modules []map[string]json.RawMessage `json:"modules"`
	}
	require.NoError(t, json.Unmarshal(e.do(http.MethodGet, "/api/account", nil, e.session(owner, false)).Body.Bytes(),
		&raw))
	require.Len(t, raw.Modules, 2)
	for _, m := range raw.Modules {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		switch string(m["id"]) {
		case `"school"`: // the owner's view: "access" and "has_setup" are the only keys added since
			assert.ElementsMatch(t, []string{"id", "name", "description", "enabled", "configured", "healthy", "mcp_url",
				"access", "has_setup"}, keys)
		case `"notes"`:
			assert.JSONEq(t, `"person"`, string(m["setup_scope"]))
			assert.JSONEq(t, `[{"id":"login","note":{"en":"Sign in to the service","ru":"Sign in to the service (ru)"}},`+
				`{"id":"code"}]`, string(m["setup_steps"]))
			assert.JSONEq(t, `{"invalid_code":{"en":"The code is wrong","ru":"The code is wrong (ru)"}}`,
				string(m["setup_errors"]))
		}
	}

	w := e.do(http.MethodGet, setupPath("school"), nil, e.session(owner, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"fields":[`+
		`{"key":"login","label":{"en":"Login","ru":"Login (ru)"},"type":"text","required":true,"set":true},`+
		`{"key":"password","label":{"en":"Password"},"type":"secret","required":true,"set":true}],`+
		`"configured":true}`, w.Body.String())
	am, err := e.st.Modules().GetAccountModule(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.True(t, am.Configured, "an account-scoped setup still writes the flag")
}

// TestSetupFieldsCarryAutocomplete: a setup field's autofill hint reaches the clients with the field, and a field
// without one has no key for it.
func TestSetupFieldsCarryAutocomplete(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	m := manifest("school")
	m.Setup[0].Autocomplete = contract.AutocompleteUsername
	m.Setup[1].Autocomplete = contract.AutocompleteCurrentPassword
	e.moduleWith("school", core.Visibility{All: true}, m)
	e.caller.SetSetup("school", acc.ID, contract.SetupState{Fields: map[string]bool{"login": true}})

	w := e.do(http.MethodGet, setupPath("school"), nil, e.session(owner, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"fields":[`+
		`{"key":"login","label":{"en":"Login","ru":"Login (ru)"},"type":"text","required":true,"set":true,"autocomplete":"username"},`+
		`{"key":"password","label":{"en":"Password"},"type":"secret","required":true,"set":false,"autocomplete":"current-password"}],`+
		`"configured":false}`, w.Body.String())
}

// TestPersonSetupLimitsArePerPerson: the setup write limit of a person-scoped module is each person's, so one
// person's tries do not lock out the rest of the family; an account-scoped module keeps one bucket per account.
func TestPersonSetupLimitsArePerPerson(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	e.moduleWith("notes", core.Visibility{All: true}, personManifest("notes"))
	e.enable(acc.ID, "notes", false) // a member writes only to a module switched on for the family
	memberTok, ownerTok := e.session(member, true), e.session(owner, true)
	for range 5 {
		require.Equal(t, http.StatusOK, e.do(http.MethodPut, setupPath("notes"), values("login", "bob"), memberTok).Code)
	}
	w := e.do(http.MethodPut, setupPath("notes"), values("login", "bob"), memberTok)
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Equal(t, http.StatusOK, e.do(http.MethodPut, setupPath("notes"), values("login", "alice"), ownerTok).Code,
		"the owner's bucket is their own")
}
