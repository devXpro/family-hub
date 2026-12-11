package admin_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/pkg/contract"
)

type accountResp struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Members []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Role     string `json:"role"`
		JoinedAt string `json:"joined_at"`
		You      bool   `json:"you"`
	} `json:"members"`
	Invites []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		ExpiresAt string `json:"expires_at"`
	} `json:"invites"`
	Modules []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Enabled     bool   `json:"enabled"`
		Configured  bool   `json:"configured"`
		Healthy     bool   `json:"healthy"`
		MCPURL      string `json:"mcp_url"`
	} `json:"modules"`
}

func TestGetAccount(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	other, _ := e.account("Nowakowie", "Jan", false)
	e.module("school", core.Visibility{All: true})
	e.module("photos", core.Visibility{Accounts: []core.AccountID{acc.ID}})
	e.module("secret", core.Visibility{Accounts: []core.AccountID{other.ID}})
	e.enable(acc.ID, "school", true)
	_, err := e.auth.IssueInvite(t.Context(), core.InviteMember, acc.ID, "Babcia", owner.ID)
	require.NoError(t, err)
	_, err = e.auth.IssueInvite(t.Context(), core.InviteMember, other.ID, "Stranger", owner.ID)
	require.NoError(t, err)

	w := e.do(http.MethodGet, "/api/account", nil, e.session(owner, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	got := decodeJSON[accountResp](t, w)
	assert.Equal(t, string(acc.ID), got.ID)
	assert.Equal(t, "Kowalscy", got.Name)
	require.Len(t, got.Members, 2)
	assert.Equal(t, "Alice", got.Members[0].Name)
	assert.True(t, got.Members[0].You)
	assert.Equal(t, "owner", got.Members[0].Role)
	assert.False(t, got.Members[1].You)
	_, err = time.Parse(time.RFC3339, got.Members[0].JoinedAt)
	require.NoError(t, err)
	require.Len(t, got.Invites, 1)
	assert.Equal(t, "Babcia", got.Invites[0].Name)
	require.Len(t, got.Modules, 2, "only the modules visible to the account")
	byID := map[string]int{}
	for i, m := range got.Modules {
		byID[m.ID] = i
	}
	l := got.Modules[byID["school"]]
	assert.True(t, l.Enabled)
	assert.True(t, l.Configured)
	assert.True(t, l.Healthy)
	assert.Equal(t, "the school module", l.Description)
	assert.Equal(t, publicURL+"/mcp/school", l.MCPURL)
	assert.False(t, got.Modules[byID["photos"]].Enabled)
	assert.NotContains(t, w.Body.String(), "Stranger")
	assert.NotContains(t, w.Body.String(), "secret")

	// A member sees the account, but not the pending invites.
	got = decodeJSON[accountResp](t, e.do(http.MethodGet, "/api/account", nil, e.session(member, false)))
	assert.Empty(t, got.Invites)
	assert.NotNil(t, got.Invites)
	assert.True(t, got.Members[1].You)
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func TestSwitchModule(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	other, _ := e.account("Nowakowie", "Jan", false)
	e.module("school", core.Visibility{Accounts: []core.AccountID{acc.ID}})
	e.module("hidden", core.Visibility{Accounts: []core.AccountID{other.ID}})
	tok := e.session(owner, true) // switches need step-up

	w := e.do(http.MethodPost, "/api/account/modules/school/enable", nil, tok)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	on, err := e.mods.Enabled(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.True(t, on)

	for _, path := range []string{"/api/account/modules/hidden/enable", "/api/account/modules/nope/enable",
		"/api/account/modules/BAD!/enable"} {
		w = e.do(http.MethodPost, path, nil, tok)
		assert.Equal(t, http.StatusNotFound, w.Code, path)
		assert.Equal(t, "not_found", errCode(t, w))
	}
	on, err = e.mods.Enabled(t.Context(), other.ID, "hidden")
	require.NoError(t, err)
	assert.False(t, on)

	w = e.do(http.MethodPost, "/api/account/modules/school/disable", nil, tok)
	require.Equal(t, http.StatusNoContent, w.Code)
	on, err = e.mods.Enabled(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.False(t, on)
	assert.Equal(t, []string{"module.enable", "module.disable"}, e.auditActions(acc.ID))
}

// TestSwitchesAndSetupNeedStepUp: an owner's session alone neither switches a module nor writes its setup;
// nothing reaches the module or the store until the owner confirms with a passkey, then both work.
func TestSwitchesAndSetupNeedStepUp(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Alice's family", "Alice", false)
	e.module("notes", core.Visibility{All: true})
	e.caller.SetSetup("notes", acc.ID, contract.SetupState{Fields: map[string]bool{"login": true}, Configured: true})
	setup := map[string]any{"values": map[string]string{"login": "alice"}}

	plain := e.session(owner, false)
	for _, path := range []string{"/api/account/modules/notes/enable", "/api/account/modules/notes/disable"} {
		w := e.do(http.MethodPost, path, nil, plain)
		assert.Equal(t, http.StatusForbidden, w.Code, path)
		assert.Equal(t, "step_up_required", errCode(t, w), path)
	}
	w := e.do(http.MethodPut, "/api/account/modules/notes/setup", setup, plain)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "step_up_required", errCode(t, w))
	_, err := e.st.Modules().GetAccountModule(t.Context(), acc.ID, "notes")
	require.ErrorIs(t, err, core.ErrNotFound)
	assert.Empty(t, e.caller.Calls())
	assert.Empty(t, e.auditActions(acc.ID))

	stepped := e.session(owner, true)
	require.Equal(t, http.StatusNoContent, e.do(http.MethodPost, "/api/account/modules/notes/enable", nil, stepped).Code)
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/account/modules/notes/setup", setup, stepped).Code)
	require.Equal(t, http.StatusNoContent, e.do(http.MethodPost, "/api/account/modules/notes/disable", nil, stepped).Code)
	assert.Equal(t, []string{"module.enable", "module.setup", "module.disable"}, e.auditActions(acc.ID))
}

// TestHiddenModuleIsLikeAMissingOne: every account route of a module answers a module hidden from the family
// exactly as one that does not exist, and leaves nothing behind: no switch row, no audit entry, no module call.
func TestHiddenModuleIsLikeAMissingOne(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Alice's family", "Alice", false)
	other, _ := e.account("Bob's family", "Bob", false)
	e.module("private-notes", core.Visibility{Accounts: []core.AccountID{other.ID}})
	tok := e.session(owner, true)
	setup := map[string]any{"values": map[string]string{"login": "alice"}}
	for _, rt := range []struct {
		method, action string
		body           any
	}{
		{http.MethodPost, "enable", nil},
		{http.MethodPost, "disable", nil},
		{http.MethodGet, "setup", nil},
		{http.MethodPut, "setup", setup},
		{http.MethodGet, "status", nil},
	} {
		hidden := e.do(rt.method, "/api/account/modules/private-notes/"+rt.action, rt.body, tok)
		missing := e.do(rt.method, "/api/account/modules/no-such/"+rt.action, rt.body, tok)
		assert.Equal(t, http.StatusNotFound, hidden.Code, rt.method+" "+rt.action)
		assert.Equal(t, missing.Code, hidden.Code, rt.method+" "+rt.action)
		assert.JSONEq(t, missing.Body.String(), hidden.Body.String(), rt.method+" "+rt.action)
	}
	_, err := e.st.Modules().GetAccountModule(t.Context(), acc.ID, "private-notes")
	require.ErrorIs(t, err, core.ErrNotFound, "no switch row in the family")
	assert.Empty(t, e.auditActions(acc.ID))
	assert.Empty(t, e.caller.Calls())
}

type setupResp struct {
	Fields []struct {
		Key      string            `json:"key"`
		Label    map[string]string `json:"label"`
		Type     string            `json:"type"`
		Required bool              `json:"required"`
		Set      bool              `json:"set"`
	} `json:"fields"`
	Configured bool   `json:"configured"`
	Error      string `json:"error"`
}

func TestSetup(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	other, _ := e.account("Nowakowie", "Jan", false)
	e.module("school", core.Visibility{All: true})
	e.module("hidden", core.Visibility{Accounts: []core.AccountID{other.ID}})
	tok := e.session(owner, true) // setup writes need step-up
	const password = "hunter2-very-secret"

	// GET before anything is set.
	w := e.do(http.MethodGet, "/api/account/modules/school/setup", nil, e.session(member, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got := decodeJSON[setupResp](t, w)
	require.Len(t, got.Fields, 2)
	assert.Equal(t, "login", got.Fields[0].Key)
	assert.Equal(t, "Login (ru)", got.Fields[0].Label["ru"])
	assert.Equal(t, "secret", got.Fields[1].Type)
	assert.True(t, got.Fields[1].Required)
	assert.False(t, got.Fields[0].Set)
	assert.False(t, got.Configured)

	// PUT goes to the module for the viewer's account only.
	e.caller.SetSetup("school", acc.ID, contract.SetupState{Fields: map[string]bool{"login": true, "password": true},
		Configured: true})
	w = e.do(http.MethodPut, "/api/account/modules/school/setup",
		map[string]any{"values": map[string]string{"login": "alice", "password": password}}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got = decodeJSON[setupResp](t, w)
	assert.True(t, got.Configured)
	assert.True(t, got.Fields[1].Set)
	assert.NotContains(t, w.Body.String(), password, "values are never echoed")
	calls := e.caller.Calls()
	last := calls[len(calls)-1]
	assert.Equal(t, "PutSetup", last.Method)
	assert.Equal(t, acc.ID, last.Account)
	assert.Equal(t, owner.ID, last.Person)
	assert.Equal(t, password, last.Values["password"])
	am, err := e.st.Modules().GetAccountModule(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.True(t, am.Configured)
	assert.False(t, am.Enabled, "setting a module up does not switch it on")

	// The audit names the fields, never the values; no log line holds them.
	var found bool
	for _, en := range e.st.AuditEntries() {
		if en.Action == "module.setup" {
			found = true
			assert.Equal(t, acc.ID, en.AccountID)
			assert.Equal(t, "login,password", en.Detail["fields"])
		}
		assert.NotContains(t, strings.Join(mapValues(en.Detail), " "), password)
	}
	assert.True(t, found)
	assert.NotContains(t, e.allLogs(), password)
	assert.NotContains(t, e.allLogs(), "alice")

	cases := []struct {
		name   string
		path   string
		body   any
		prep   func()
		status int
		code   string
	}{
		{"an unknown field", "/api/account/modules/school/setup",
			map[string]any{"values": map[string]string{"token": "x"}}, nil, http.StatusBadRequest, "invalid"},
		{"a module of another account", "/api/account/modules/hidden/setup",
			map[string]any{"values": map[string]string{}}, nil, http.StatusNotFound, "not_found"},
		{"an unknown module", "/api/account/modules/nope/setup",
			map[string]any{"values": map[string]string{}}, nil, http.StatusNotFound, "not_found"},
		{"a wrong type", "/api/account/modules/school/setup", map[string]any{"values": []string{"x"}}, nil,
			http.StatusBadRequest, "invalid"},
		{"the module refuses the values", "/api/account/modules/school/setup",
			map[string]any{"values": map[string]string{"login": "x"}},
			func() {
				e.caller.SetErr("PutSetup", "school", &gateway.UpstreamError{Module: "school", Status: 400})
			}, http.StatusBadRequest, "invalid"},
		{"the module is down", "/api/account/modules/school/setup",
			map[string]any{"values": map[string]string{"login": "x"}},
			func() {
				e.caller.SetErr("PutSetup", "school", &gateway.UpstreamError{Module: "school", Err: errors.New("dial")})
			}, http.StatusBadGateway, "upstream"},
	}
	for _, tc := range cases {
		if tc.prep != nil {
			tc.prep()
		}
		w := e.do(http.MethodPut, tc.path, tc.body, tok)
		assert.Equal(t, tc.status, w.Code, tc.name+": "+w.Body.String())
		assert.Equal(t, tc.code, errCode(t, w), tc.name)
		if tc.code == "upstream" {
			assert.Contains(t, w.Body.String(), `"module":"school"`)
		}
	}
	// GET for a module of another account is refused before any call.
	w = e.do(http.MethodGet, "/api/account/modules/hidden/setup", nil, tok)
	assert.Equal(t, http.StatusNotFound, w.Code)
	for _, c := range e.caller.Calls() {
		assert.Equal(t, acc.ID, c.Account, "every module call is for the viewer's account")
		assert.Equal(t, core.ModuleID("school"), c.Module)
	}
}

func TestSetupRow(t *testing.T) {
	// A setup that fails at the module still leaves a switch row, so deleting the account reaches the module.
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	e.module("school", core.Visibility{All: true})
	e.caller.SetErr("PutSetup", "school", &gateway.UpstreamError{Module: "school", Status: 500})
	w := e.do(http.MethodPut, "/api/account/modules/school/setup",
		map[string]any{"values": map[string]string{"login": "x"}}, e.session(owner, true))
	require.Equal(t, http.StatusBadGateway, w.Code)
	_, err := e.st.Modules().GetAccountModule(t.Context(), acc.ID, "school")
	require.NoError(t, err)
}

func TestModuleStatus(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	other, otherOwner := e.account("Nowakowie", "Jan", false)
	e.module("school", core.Visibility{All: true})
	e.caller.SetStatus("school", acc.ID, contract.Status{Configured: true, Healthy: true, Detail: "synced"})
	e.caller.SetStatus("school", other.ID, contract.Status{Configured: false, Detail: "theirs"})

	w := e.do(http.MethodGet, "/api/account/modules/school/status", nil, e.session(owner, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	got := decodeJSON[contract.Status](t, w)
	assert.Equal(t, contract.Status{Configured: true, Healthy: true, Detail: "synced"}, got)
	am, err := e.st.Modules().GetAccountModule(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.True(t, am.Configured, "the module's answer updates the setup flag")

	got = decodeJSON[contract.Status](t, e.do(http.MethodGet, "/api/account/modules/school/status", nil,
		e.session(otherOwner, false)))
	assert.Equal(t, "theirs", got.Detail)

	e.caller.SetErr("Status", "school", &gateway.UpstreamError{Module: "school", Status: 503})
	w = e.do(http.MethodGet, "/api/account/modules/school/status", nil, e.session(owner, false))
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Equal(t, "upstream", errCode(t, w))
	w = e.do(http.MethodGet, "/api/account/modules/nope/status", nil, e.session(owner, false))
	assert.Equal(t, http.StatusNotFound, w.Code)
}

type connResp struct {
	GrantID    string `json:"grant_id"`
	Resource   string `json:"resource"`
	Assistant  string `json:"assistant"`
	ClientName string `json:"client_name"`
	Person     struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"person"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
}

func TestDeleteAccount(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	other, otherOwner := e.account("Nowakowie", "Jan", false)
	e.module("school", core.Visibility{All: true})
	e.module("photos", core.Visibility{All: true})
	e.module("unused", core.Visibility{All: true})
	e.enable(acc.ID, "school", true)
	require.NoError(t, e.mods.SetConfigured(t.Context(), acc.ID, "photos", true)) // configured, off
	e.enable(other.ID, "school", true)
	e.grant(member, core.AssistantClaude)
	tok := e.session(owner, true)

	w := e.do(http.MethodDelete, "/api/account", map[string]string{"confirm": "kowalscy"}, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "invalid", errCode(t, w))
	assert.Empty(t, e.caller.Calls())

	// One module fails: 502 with its id; the account stays, its modules are off.
	e.caller.SetErr("DeleteAccount", "photos", &gateway.UpstreamError{Module: "photos", Status: 500})
	w = e.do(http.MethodDelete, "/api/account", map[string]string{"confirm": "Kowalscy"}, tok)
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Equal(t, "upstream", errCode(t, w))
	assert.Contains(t, w.Body.String(), `"module":"photos"`)
	_, err := e.st.Accounts().Get(t.Context(), acc.ID)
	require.NoError(t, err)
	on, err := e.mods.Enabled(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.False(t, on, "the account's modules are off while it is being erased")

	// The retry succeeds.
	e.caller.SetErr("DeleteAccount", "photos", nil)
	w = e.do(http.MethodDelete, "/api/account", map[string]string{"confirm": "Kowalscy"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{}`, w.Body.String())
	assert.Contains(t, w.Header().Get("Set-Cookie"), gatekeeper.Brand.SessionCookie+"=;")
	_, err = e.st.Accounts().Get(t.Context(), acc.ID)
	require.ErrorIs(t, err, core.ErrNotFound)
	_, err = e.st.People().Get(t.Context(), member.ID)
	require.ErrorIs(t, err, core.ErrNotFound)

	var erased []string
	for _, c := range e.caller.Calls() {
		require.Equal(t, "DeleteAccount", c.Method)
		assert.Equal(t, acc.ID, c.Account, "only this account is erased")
		assert.Equal(t, owner.ID, c.Person)
		erased = append(erased, string(c.Module))
	}
	assert.ElementsMatch(t, []string{"photos", "school", "photos", "school"}, erased,
		"both tries reach every module the account used, and no other")

	// The other account is untouched; the deletion is a system audit entry.
	on, err = e.mods.Enabled(t.Context(), other.ID, "school")
	require.NoError(t, err)
	assert.True(t, on)
	_, err = e.st.People().Get(t.Context(), otherOwner.ID)
	require.NoError(t, err)
	assert.Contains(t, e.auditActions(""), "account.delete")
	assert.Contains(t, e.auditActions(acc.ID), "account.delete.fail")
	for _, en := range e.st.AuditEntries() {
		if en.Action == "account.delete" {
			assert.Equal(t, "owner", en.Detail["by"])
			assert.Equal(t, "photos,school", en.Detail["modules"])
			assert.Empty(t, en.IP, "an owner's address stays out of the system audit")
		}
	}
	assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, "/api/account", nil, tok).Code)
}
