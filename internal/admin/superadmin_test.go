package admin_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/pkg/contract"
)

func TestAdminAccounts(t *testing.T) {
	e := newEnv(t)
	mine, root := e.account("Admins", "Root", true)
	acc, owner := e.account("Kowalscy", "Alice", false)
	e.person(acc, "Bob", core.RoleMember, false)
	e.module("school", core.Visibility{All: true})
	e.enable(acc.ID, "school", true)
	tok := e.session(root, true)

	type row struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Members   int    `json:"members"`
		Modules   int    `json:"modules"`
		CreatedAt string `json:"created_at"`
	}
	w := e.do(http.MethodGet, "/api/admin/accounts", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	rows := decodeJSON[[]row](t, w)
	require.Len(t, rows, 2)
	k := rows[0]
	if k.ID != string(acc.ID) {
		k = rows[1]
	}
	assert.Equal(t, row{ID: string(acc.ID), Name: "Kowalscy", Members: 2, Modules: 1, CreatedAt: k.CreatedAt}, k)
	assert.NotContains(t, w.Body.String(), "Bob", "counts only, never the members")
	// With recovery links on, a row names the account's owners (not superadmins): whom the superadmin may recover.
	owners := decodeJSON[[]struct {
		ID     string            `json:"id"`
		Owners []json.RawMessage `json:"owners"`
	}](t, w)
	for _, r := range owners {
		if r.ID == string(acc.ID) {
			require.Len(t, r.Owners, 1)
			assert.JSONEq(t, `{"id":"`+string(owner.ID)+`","name":"Alice","recovery":null}`, string(r.Owners[0]))
		} else {
			assert.Empty(t, r.Owners, "the superadmin's own account: no owner but the superadmin")
		}
	}

	// Create an account: the superadmin gets the owner's invite and does not join it.
	w = e.do(http.MethodPost, "/api/admin/accounts", map[string]string{"name": "Nowakowie", "owner_name": "Jan"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	created := decodeJSON[struct {
		Account struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"account"`
		Invite struct {
			URL       string `json:"url"`
			ExpiresAt string `json:"expires_at"`
		} `json:"invite"`
	}](t, w)
	assert.Equal(t, "Nowakowie", created.Account.Name)
	assert.True(t, strings.HasPrefix(created.Invite.URL, publicURL+"/join#t="))
	invs, err := e.st.Invites().ListByAccount(t.Context(), core.AccountID(created.Account.ID))
	require.NoError(t, err)
	require.Len(t, invs, 1)
	assert.Equal(t, core.InviteOwner, invs[0].Kind)
	assert.Equal(t, "Jan", invs[0].Name)
	ps, err := e.st.People().ListByAccount(t.Context(), core.AccountID(created.Account.ID))
	require.NoError(t, err)
	assert.Empty(t, ps)
	assert.Contains(t, e.auditActions(""), "account.create")

	for _, body := range []map[string]string{{"name": "", "owner_name": "Jan"}, {"name": "X", "owner_name": ""},
		{"name": "a\tb", "owner_name": "Jan"}} {
		w = e.do(http.MethodPost, "/api/admin/accounts", body, tok)
		assert.Equal(t, http.StatusBadRequest, w.Code, body)
		assert.Equal(t, "invalid", errCode(t, w))
	}

	// A failing invite rolls the account back.
	before, err := e.st.Accounts().List(t.Context())
	require.NoError(t, err)
	e.st.Fail("Invites.Create", errors.New("disk full"))
	w = e.do(http.MethodPost, "/api/admin/accounts", map[string]string{"name": "Ghost", "owner_name": "Jan"}, tok)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "internal", errCode(t, w))
	assert.NotContains(t, w.Body.String(), "disk full")
	e.st.Fail("Invites.Create", nil)
	after, err := e.st.Accounts().List(t.Context())
	require.NoError(t, err)
	assert.Len(t, after, len(before))

	// Delete: not your own, the confirm must match, then everything goes.
	w = e.do(http.MethodDelete, "/api/admin/accounts/"+string(mine.ID), map[string]string{"confirm": "Admins"}, tok)
	assert.Equal(t, http.StatusConflict, w.Code)
	w = e.do(http.MethodDelete, "/api/admin/accounts/acc_unknown", map[string]string{"confirm": "x"}, tok)
	assert.Equal(t, http.StatusNotFound, w.Code)
	w = e.do(http.MethodDelete, "/api/admin/accounts/"+string(acc.ID), map[string]string{"confirm": "Nowakowie"}, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	e.caller.SetErr("DeleteAccount", "school", errors.New("module did not answer"))
	w = e.do(http.MethodDelete, "/api/admin/accounts/"+string(acc.ID), map[string]string{"confirm": "Kowalscy"}, tok)
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Contains(t, w.Body.String(), `"module":"school"`)
	e.caller.SetErr("DeleteAccount", "school", nil)
	w = e.do(http.MethodDelete, "/api/admin/accounts/"+string(acc.ID), map[string]string{"confirm": "Kowalscy"}, tok)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	_, err = e.st.Accounts().Get(t.Context(), acc.ID)
	require.ErrorIs(t, err, core.ErrNotFound)
	_, err = e.st.People().Get(t.Context(), owner.ID)
	require.ErrorIs(t, err, core.ErrNotFound)
	calls := e.caller.Calls()
	last := calls[len(calls)-1]
	assert.Equal(t, "DeleteAccount", last.Method)
	assert.Equal(t, acc.ID, last.Account)
	assert.Equal(t, root.ID, last.Person, "the superadmin is the actor")
	for _, en := range e.st.AuditEntries() {
		if en.Action == "account.delete" {
			assert.Equal(t, "superadmin", en.Detail["by"])
			assert.Empty(t, en.AccountID)
		}
	}
}

type adminModuleResp struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Version    string `json:"version"`
	Repo       string `json:"repo"`
	Path       string `json:"path"`
	Commit     string `json:"commit"`
	State      string `json:"state"`
	DeployedAt string `json:"deployed_at"`
	Visibility struct {
		All      bool     `json:"all"`
		Accounts []string `json:"accounts"`
	} `json:"visibility"`
	EnabledIn int      `json:"enabled_in"`
	Secrets   []string `json:"secrets"`
	Workers   bool     `json:"workers"`
}

func TestAdminModules(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	acc, owner := e.account("Kowalscy", "Alice", false)
	other, _ := e.account("Nowakowie", "Jan", false)
	e.module("school", core.Visibility{Accounts: []core.AccountID{acc.ID}})
	e.module("photos", core.Visibility{})
	e.enable(acc.ID, "school", false)
	e.enable(other.ID, "school", false) // on, but not visible to them: not counted
	g := e.grant(owner, core.AssistantChatGPT)
	tok := e.session(root, true)

	w := e.do(http.MethodGet, "/api/admin/modules", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	mods := decodeJSON[[]adminModuleResp](t, w)
	require.Len(t, mods, 2)
	assert.Equal(t, "photos", mods[0].ID)
	assert.NotNil(t, mods[0].Visibility.Accounts)
	l := mods[1]
	assert.Equal(t, "school", l.ID)
	assert.Equal(t, "School", l.Name)
	assert.Equal(t, "1.0.0", l.Version)
	assert.Equal(t, "github.com/example/school", l.Repo)
	assert.Equal(t, "app", l.Path)
	assert.Equal(t, strings.Repeat("a", 40), l.Commit)
	assert.Equal(t, "running", l.State)
	assert.Equal(t, []string{string(acc.ID)}, l.Visibility.Accounts)
	assert.Equal(t, 1, l.EnabledIn)

	// Plan passes through; the hub refuses junk before the deployer.
	e.dep.PlanAnswer = deployapi.PlanResponse{Allowed: true, Commit: strings.Repeat("b", 40),
		Manifest: manifest("school")}
	w = e.do(http.MethodPost, "/api/admin/modules/plan",
		map[string]string{"repo": "github.com/example/school-module", "ref": "stable"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	plan := decodeJSON[deployapi.PlanResponse](t, w)
	assert.True(t, plan.Allowed)
	assert.Equal(t, "school", plan.Manifest.ID)
	assert.Contains(t, w.Body.String(), `"problems":[]`)
	assert.Contains(t, e.dep.Calls(), "Plan github.com/example/school-module@stable:")
	for _, body := range []map[string]string{{"repo": "", "ref": "main"}, {"repo": "x", "ref": ""},
		{"repo": "x", "ref": "main", "path": "../etc"}} {
		w = e.do(http.MethodPost, "/api/admin/modules/plan", body, tok)
		assert.Equal(t, http.StatusBadRequest, w.Code, body)
	}
	// A module is at its repo's root; a request that names a directory is refused before the deployer.
	calls := len(e.dep.Calls())
	w = e.do(http.MethodPost, "/api/admin/modules/plan",
		map[string]string{"repo": "github.com/example/school-module", "ref": "main", "path": "app"}, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "invalid", errCode(t, w))
	assert.Contains(t, w.Body.String(), "path must be empty: a module's hub-module.yaml and Dockerfile are at its repo's root")
	w = e.do(http.MethodPost, "/api/admin/modules/school/deploy", map[string]any{"repo": "github.com/example/school-module",
		"commit": strings.Repeat("c", 40), "path": "app"}, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "path must be empty")
	assert.Len(t, e.dep.Calls(), calls, "nothing reached the deployer")

	// Deploy: the job comes back; the audit has the secret names, never the values.
	const value = "sk-very-secret-value"
	deploy := map[string]any{"repo": "github.com/example/school-module", "commit": strings.Repeat("c", 40),
		"secrets": map[string]string{"SEND_MODE": value}}
	w = e.do(http.MethodPost, "/api/admin/modules/school/deploy", deploy, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	job := decodeJSON[deployapi.Job](t, w)
	assert.Equal(t, "deploy", job.Kind)
	assert.Equal(t, "school", job.Module)
	assert.Equal(t, value, e.dep.Secrets("school")["SEND_MODE"])
	assert.NotContains(t, w.Body.String(), value)

	w = e.do(http.MethodGet, "/api/admin/jobs/"+job.ID, nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, job.ID, decodeJSON[deployapi.Job](t, w).ID)
	assert.Equal(t, http.StatusNotFound, e.do(http.MethodGet, "/api/admin/jobs/job_404", nil, tok).Code)

	badDeploys := []map[string]any{
		{"repo": "x", "commit": "abc"},
		{"repo": "", "commit": strings.Repeat("c", 40)},
		{"repo": "x", "commit": strings.Repeat("c", 40), "secrets": map[string]string{"HUB_KEK": "x"}},
		{"repo": "x", "commit": strings.Repeat("c", 40), "secrets": map[string]string{"lower": "x"}},
	}
	for _, body := range badDeploys {
		w = e.do(http.MethodPost, "/api/admin/modules/school/deploy", body, tok)
		assert.Equal(t, http.StatusBadRequest, w.Code, body)
		assert.Equal(t, "invalid", errCode(t, w))
	}

	// rollback, start, stop.
	for _, action := range []string{"rollback", "start", "stop"} {
		w = e.do(http.MethodPost, "/api/admin/modules/school/"+action, nil, tok)
		require.Equal(t, http.StatusOK, w.Code, action)
		assert.Equal(t, action, decodeJSON[deployapi.Job](t, w).Kind)
	}

	// Secrets.
	w = e.do(http.MethodPut, "/api/admin/modules/school/secrets",
		map[string]any{"values": map[string]string{"API_TOKEN": value}}, tok)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.Equal(t, value, e.dep.Secrets("school")["API_TOKEN"])
	w = e.do(http.MethodPut, "/api/admin/modules/school/secrets", map[string]any{"values": map[string]string{}}, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	// Remove: data is required; the grants of the module are revoked.
	w = e.do(http.MethodDelete, "/api/admin/modules/school", nil, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	w = e.do(http.MethodDelete, "/api/admin/modules/school?data=all", nil, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	w = e.do(http.MethodDelete, "/api/admin/modules/school?data=wipe", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "remove", decodeJSON[deployapi.Job](t, w).Kind)
	assert.Contains(t, e.dep.Calls(), "Remove school wipe")
	gr, err := e.st.OAuth().GetGrant(t.Context(), g.ID)
	require.NoError(t, err)
	assert.NotNil(t, gr.RevokedAt)

	// The audit: system entries, names only.
	sys := e.auditActions("")
	for _, a := range []string{"module.deploy", "module.rollback", "module.start", "module.stop", "module.secrets",
		"module.remove"} {
		assert.Contains(t, sys, a)
	}
	for _, en := range e.st.AuditEntries() {
		assert.NotContains(t, strings.Join(mapValues(en.Detail), " "), value)
		if en.Action == "module.deploy" {
			assert.Equal(t, "SEND_MODE", en.Detail["secrets"])
		}
	}
	assert.NotContains(t, e.allLogs(), value)
}

func TestDeployerErrors(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	tok := e.session(root, true)
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{&deployclient.Error{Status: 400, Code: "invalid", Message: "bad module path"}, 400, "invalid"},
		{&deployclient.Error{Status: 403, Code: "forbidden", Message: "the repo is not on the allowlist"}, 403, "forbidden"},
		{&deployclient.Error{Status: 404, Code: "not_found", Message: "no such module"}, 404, "not_found"},
		{&deployclient.Error{Status: 409, Code: "conflict", Message: "a job is running"}, 409, "conflict"},
		{&deployclient.Error{Status: 500, Code: "internal", Message: "boom"}, 502, "upstream"},
		{errors.New("dial unix /run/deployer.sock: connection refused"), 502, "upstream"},
	}
	for _, tc := range cases {
		e.dep.SetErr("Start", tc.err)
		w := e.do(http.MethodPost, "/api/admin/modules/school/start", nil, tok)
		assert.Equal(t, tc.status, w.Code, tc.err.Error())
		assert.Equal(t, tc.code, errCode(t, w))
		assert.NotContains(t, w.Body.String(), "deployer.sock")
	}
	e.dep.SetErr("Allowlist", errors.New("down"))
	assert.Equal(t, http.StatusBadGateway, e.do(http.MethodGet, "/api/admin/allowlist", nil, tok).Code)
	e.dep.SetErr("Allowlist", nil)
	e.dep.Patterns = []string{"github.com/example/*"}
	w := e.do(http.MethodGet, "/api/admin/allowlist", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"patterns":["github.com/example/*"]}`, w.Body.String())
}

func TestVisibility(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	acc, _ := e.account("Kowalscy", "Alice", false)
	e.module("school", core.Visibility{})
	e.enable(acc.ID, "school", false)
	tok := e.session(root, true)

	on, err := e.mods.Enabled(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.False(t, on, "a switch alone does not open a module the account may not see")

	w := e.do(http.MethodPut, "/api/admin/modules/school/visibility",
		map[string]any{"all": false, "accounts": []string{string(acc.ID), string(acc.ID)}}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	row := decodeJSON[adminModuleResp](t, w)
	assert.Equal(t, []string{string(acc.ID)}, row.Visibility.Accounts)
	assert.Equal(t, 1, row.EnabledIn)
	on, err = e.mods.Enabled(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.True(t, on)

	// The visibility survives a sync.
	require.NoError(t, e.mods.Sync(t.Context()))
	m, err := e.st.Modules().Get(t.Context(), "school")
	require.NoError(t, err)
	assert.Equal(t, []core.AccountID{acc.ID}, m.Visibility.Accounts)

	w = e.do(http.MethodPut, "/api/admin/modules/school/visibility",
		map[string]any{"all": true, "accounts": []string{string(acc.ID)}}, tok)
	require.Equal(t, http.StatusOK, w.Code)
	row = decodeJSON[adminModuleResp](t, w)
	assert.True(t, row.Visibility.All)
	assert.Empty(t, row.Visibility.Accounts)

	w = e.do(http.MethodPut, "/api/admin/modules/school/visibility",
		map[string]any{"accounts": []string{"acc_unknown"}}, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	w = e.do(http.MethodPut, "/api/admin/modules/nope/visibility", map[string]any{"all": true}, tok)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, e.auditActions(""), "module.visibility")
}

// TestNoDataPath proves the isolation rule: the superadmin, whose own account works like anyone
// else's, never gets another account's members, connections, audit, setup state or module status from any route.
// The one exception, the admin alerts, carries a module id, an account id and times: the status detail and the
// names of the family never pass, there or in the logs.
func TestNoDataPath(t *testing.T) {
	e := newEnv(t)
	mine, root := e.account("Admins", "Root", true)
	acc, owner := e.account("Kowalscy", "Alice", false)
	bob := e.person(acc, "Bob-Secret-Name", core.RoleMember, false)
	e.module("school", core.Visibility{All: true})
	e.enable(acc.ID, "school", true)
	e.enable(mine.ID, "school", true)
	g := e.grant(bob, core.AssistantClaude)
	_, err := e.auth.IssueInvite(t.Context(), core.InviteMember, acc.ID, "Invitee-Secret", owner.ID)
	require.NoError(t, err)
	require.NoError(t, e.st.Audit().Append(t.Context(), core.AuditEntry{At: time.Now(), AccountID: acc.ID,
		Actor: bob.ID, Action: "test.private", Target: "audit-secret"}))
	e.caller.SetStatus("school", acc.ID, contract.Status{Configured: true, Detail: "status-secret"})
	require.NoError(t, e.st.ModuleAlerts().Put(t.Context(), core.ModuleAlert{Module: "school", Account: acc.ID,
		DownSince: time.Now().Add(-20 * time.Minute)}))
	require.NoError(t, e.st.Settings().PutAlerts(t.Context(), core.AlertSettings{Watched: []core.ModuleID{"school"}}))
	require.NoError(t, e.alerts.Run(t.Context()), "the watcher reads the unhealthy status, detail and all")
	e.caller.SetSetup("school", acc.ID, contract.SetupState{Fields: map[string]bool{"login": true},
		Error: "setup_secret"})
	tok := e.session(root, true)

	secrets := []string{"Bob-Secret-Name", "Invitee-Secret", "audit-secret", "test.private", "status-secret",
		"setup_secret", string(bob.ID), string(g.ID)}
	gets := []string{"/api/account", "/api/account/connections", "/api/account/audit",
		"/api/account/modules/school/setup", "/api/account/modules/school/status", "/api/admin/accounts",
		"/api/admin/modules", "/api/admin/audit", "/api/admin/alerts", "/api/admin/alerts/telegram"}
	for _, path := range gets {
		w := e.do(http.MethodGet, path, nil, tok)
		require.Equal(t, http.StatusOK, w.Code, path+": "+w.Body.String())
		for _, s := range secrets {
			assert.NotContains(t, w.Body.String(), s, path)
		}
	}
	w := e.do(http.MethodGet, "/api/admin/alerts", nil, tok)
	assert.JSONEq(t, `[{"kind":"module","module":"school","account":"`+string(acc.ID)+`","since":"`+
		e.st.Alerts()[0].DownSince.Format("2006-01-02T15:04:05.000Z07:00")+`"}]`, w.Body.String(),
		"the alert: its kind, module, account id and time, nothing more")
	assert.NotContains(t, e.allLogs(), "status-secret")
	assert.NotContains(t, e.allLogs(), "Kowalscy")
	// The account routes take no account id: a query or body naming the other account changes nothing.
	w = e.do(http.MethodGet, "/api/account?account="+string(acc.ID)+"&id="+string(acc.ID), nil, tok)
	assert.Equal(t, string(mine.ID), decodeJSON[accountResp](t, w).ID)
	for _, c := range e.caller.Calls() {
		if c.Method == "HubStatus" {
			continue // the watcher's own background call, which keeps nothing but healthy
		}
		assert.Equal(t, mine.ID, c.Account, "module calls go for the superadmin's own account only")
	}
	// Writes cannot reach the other account's things either.
	assert.Equal(t, http.StatusNotFound, e.do(http.MethodDelete, "/api/account/connections/"+string(g.ID), nil, tok).Code)
	assert.Equal(t, http.StatusNotFound, e.do(http.MethodDelete, "/api/account/members/"+string(bob.ID), nil, tok).Code)
	// The superadmin recovers owners only: another family's member is not found, by either route.
	assert.Equal(t, http.StatusNotFound,
		e.do(http.MethodPost, "/api/admin/owners/"+string(bob.ID)+"/recovery", nil, tok).Code)
	assert.Equal(t, http.StatusNotFound,
		e.do(http.MethodPost, "/api/account/members/"+string(bob.ID)+"/recovery", nil, tok).Code)
	invs, err := e.st.Invites().ListByAccount(t.Context(), acc.ID)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, e.do(http.MethodDelete, "/api/account/invites/"+invs[0].ID, nil, tok).Code)
}

// TestAdminModuleTitle: an admin module carries its manifest's tab title per language, so the admin pages name it as
// the tab does; a module without a tab has none and is named by its manifest name.
func TestAdminModuleTitle(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	man := manifest("school")
	man.Tab = &contract.Tab{Title: map[string]string{"en": "School", "ru": "Школа"}, Icon: "globe"}
	e.moduleWith("school", core.Visibility{All: true}, man)
	e.module("photos", core.Visibility{All: true})
	tok := e.session(root, true)

	type titled struct {
		ID    string            `json:"id"`
		Name  string            `json:"name"`
		Title map[string]string `json:"title"`
	}
	w := e.do(http.MethodGet, "/api/admin/modules", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	mods := decodeJSON[[]titled](t, w)
	require.Len(t, mods, 2)
	assert.Equal(t, "photos", mods[0].ID)
	assert.Nil(t, mods[0].Title)
	assert.NotContains(t, w.Body.String(), `"title":null`)
	assert.Equal(t, map[string]string{"en": "School", "ru": "Школа"}, mods[1].Title)
}
