package admin_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The API follow-ups the SPA asked for.

func moduleIDs(got accountResp) map[string]bool {
	out := map[string]bool{}
	for _, m := range got.Modules {
		out[m.ID] = m.Enabled
	}
	return out
}

// The owner sees every module visible to the account, on or off, so one can be switched on; a member sees only
// the enabled ones, and a module that is not visible to the account shows to nobody.
func TestGetAccountModulesByRole(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	other, _ := e.account("Nowakowie", "Jan", false)
	e.module("school", core.Visibility{All: true})
	e.module("photos", core.Visibility{Accounts: []core.AccountID{acc.ID}})
	e.module("hidden", core.Visibility{Accounts: []core.AccountID{other.ID}})
	e.enable(acc.ID, "school", true) // school on

	ownerView := decodeJSON[accountResp](t, e.do(http.MethodGet, "/api/account", nil, e.session(owner, false)))
	assert.Equal(t, map[string]bool{"school": true, "photos": false}, moduleIDs(ownerView))
	memberView := decodeJSON[accountResp](t, e.do(http.MethodGet, "/api/account", nil, e.session(member, false)))
	assert.Equal(t, map[string]bool{"school": true}, moduleIDs(memberView))

	// The owner switches photos on: now the member sees it too.
	w := e.do(http.MethodPost, "/api/account/modules/photos/enable", nil, e.session(owner, true))
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	memberView = decodeJSON[accountResp](t, e.do(http.MethodGet, "/api/account", nil, e.session(member, false)))
	assert.Equal(t, map[string]bool{"school": true, "photos": true}, moduleIDs(memberView))

	// Nothing enabled: the member's list is empty, not null.
	e2 := newEnv(t)
	acc2, _ := e2.account("Solo", "Owner", false)
	m2 := e2.person(acc2, "Kid", core.RoleMember, false)
	e2.module("school", core.Visibility{All: true})
	w = e2.do(http.MethodGet, "/api/account", nil, e2.session(m2, false))
	assert.Contains(t, w.Body.String(), `"modules":[]`)
}

type auditRow struct {
	ID        string            `json:"id"`
	Action    string            `json:"action"`
	Actor     *string           `json:"actor"`
	ActorName string            `json:"actor_name"`
	Detail    map[string]string `json:"detail"`
}

func hasKey(m map[string]string, k string) bool { _, ok := m[k]; return ok }

func rowOf(t *testing.T, rows []auditRow, action string) auditRow {
	t.Helper()
	for _, r := range rows {
		if r.Action == action {
			return r
		}
	}
	require.Failf(t, "no audit row", "action %s", action)
	return auditRow{}
}

// Entries the hub writes carry the actor's name as it was; the API shows the current name, falls back to the stored
// one when the person is gone, and never lists the reserved key among the details.
func TestAccountAuditActorName(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	e.module("school", core.Visibility{All: true})
	ownerTok := e.session(owner, true)

	// Written by the hub: an invite, a switch and a setup, by the owner; a member who is then removed.
	require.Equal(t, http.StatusOK, e.do(http.MethodPost, "/api/account/invites", map[string]string{"name": "Babcia"},
		ownerTok).Code)
	require.Equal(t, http.StatusNoContent, e.do(http.MethodPost, "/api/account/modules/school/enable", nil,
		ownerTok).Code)
	require.NoError(t, e.st.Audit().Append(t.Context(), core.AuditEntry{At: time.Now(), AccountID: acc.ID,
		Actor: member.ID, Action: "test.member", Detail: map[string]string{actorname.Key: "Bob", "k": "v"}}))
	require.NoError(t, e.st.People().Delete(t.Context(), member.ID))

	for _, e1 := range e.st.AuditEntries() {
		if e1.Action == "account.invite.create" || e1.Action == "module.enable" {
			assert.Equal(t, "Alice", e1.Detail[actorname.Key], e1.Action+" is stamped when it is written")
		}
	}

	rows := decodeJSON[[]auditRow](t, e.do(http.MethodGet, "/api/account/audit", nil, ownerTok))
	for _, action := range []string{"account.invite.create", "module.enable"} {
		r := rowOf(t, rows, action)
		assert.Equal(t, "Alice", r.ActorName, action)
		assert.False(t, hasKey(r.Detail, actorname.Key), action)
	}
	gone := rowOf(t, rows, "test.member")
	assert.Equal(t, "Bob", gone.ActorName, "the person is gone: the stored name")
	assert.Equal(t, map[string]string{"k": "v"}, gone.Detail)
	require.NotNil(t, gone.Actor)
	assert.Equal(t, string(member.ID), *gone.Actor)

	// A rename shows at once, whatever the entry stored.
	require.NoError(t, e.st.People().Rename(t.Context(), owner.ID, "Roma"))
	rows = decodeJSON[[]auditRow](t, e.do(http.MethodGet, "/api/account/audit", nil, ownerTok))
	assert.Equal(t, "Roma", rowOf(t, rows, "account.invite.create").ActorName)

	// An entry nobody named (written by another package, person gone): no name, and no detail key.
	require.NoError(t, e.st.Audit().Append(t.Context(), core.AuditEntry{At: time.Now(), AccountID: acc.ID,
		Actor: "per_ghost", Action: "test.ghost"}))
	rows = decodeJSON[[]auditRow](t, e.do(http.MethodGet, "/api/account/audit", nil, ownerTok))
	ghost := rowOf(t, rows, "test.ghost")
	assert.Empty(t, ghost.ActorName)
	assert.NotNil(t, ghost.Detail)
}

// System entries show the superadmin's own name; an owner who deleted their account is not named.
func TestSystemAuditActorName(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	acc, owner := e.account("Kowalscy", "Alice", false)
	e.module("school", core.Visibility{All: true})
	rootTok := e.session(root, true)

	// The superadmin changes the visibility: a system entry with the current name.
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/admin/modules/school/visibility",
		map[string]any{"all": true}, rootTok).Code)
	// An owner deletes their account: the person is gone when the entry is read.
	w := e.do(http.MethodDelete, "/api/account", map[string]string{"confirm": acc.Name}, e.session(owner, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	rows := decodeJSON[[]auditRow](t, e.do(http.MethodGet, "/api/admin/audit", nil, rootTok))
	vis := rowOf(t, rows, "module.visibility")
	assert.Equal(t, "Root", vis.ActorName)
	assert.False(t, hasKey(vis.Detail, actorname.Key))
	del := rowOf(t, rows, "account.delete")
	assert.Empty(t, del.ActorName, "an owner of another account is not named in a system entry")
	assert.False(t, hasKey(del.Detail, actorname.Key))
	assert.Equal(t, "owner", del.Detail["by"])
}

// The names of the manifest's secrets are listed per module, [] when it has none; the values never are.
func TestAdminModulesSecretNames(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	e.module("plain", core.Visibility{All: true})
	man := manifest("tokens")
	man.Secrets = []string{"API_TOKEN", "OTHER_KEY"}
	e.dep.SetInfo(deployapi.ModuleInfo{ID: "tokens", Repo: "github.com/example/tokens", Path: ".",
		Commit: strings.Repeat("c", 40), State: string(core.ModuleRunning), Upstream: "http://fh-mod-tokens:8080",
		Manifest: man, Since: time.Now().UTC()})
	require.NoError(t, e.mods.Sync(t.Context()))
	tok := e.session(root, true)

	const value = "s3cr3t-value-9f2"
	w := e.do(http.MethodPut, "/api/admin/modules/tokens/secrets",
		map[string]any{"values": map[string]string{"API_TOKEN": value}}, tok)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())

	w = e.do(http.MethodGet, "/api/admin/modules", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), value)
	mods := decodeJSON[[]adminModuleResp](t, w)
	require.Len(t, mods, 2)
	byID := map[string]adminModuleResp{}
	for _, m := range mods {
		byID[m.ID] = m
	}
	assert.Equal(t, []string{"API_TOKEN", "OTHER_KEY"}, byID["tokens"].Secrets)
	assert.NotNil(t, byID["plain"].Secrets)
	assert.Empty(t, byID["plain"].Secrets)
	assert.Contains(t, w.Body.String(), `"secrets":[]`)

	// The visibility answer is a module row too.
	w = e.do(http.MethodPut, "/api/admin/modules/tokens/visibility", map[string]any{"all": true}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, []string{"API_TOKEN", "OTHER_KEY"}, decodeJSON[adminModuleResp](t, w).Secrets)
}

// A module row says whether its manifest declares workers: the apps ask for the sessions of those modules only
// (L1: the admin page asked every module and got 404s).
func TestAdminModulesSayWhichDeclareWorkers(t *testing.T) {
	e := newEnv(t)
	_, root := e.account("Admins", "Root", true)
	e.module("plain", core.Visibility{All: true})
	man := manifest("browser")
	man.Workers = map[string]contract.Worker{"browser": {Command: []string{"/app/worker"}, Max: 4}}
	e.moduleWith("browser", core.Visibility{All: true}, man)
	tok := e.session(root, true)

	w := e.do(http.MethodGet, "/api/admin/modules", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	byID := map[string]adminModuleResp{}
	for _, m := range decodeJSON[[]adminModuleResp](t, w) {
		byID[m.ID] = m
	}
	assert.True(t, byID["browser"].Workers)
	assert.False(t, byID["plain"].Workers)
	assert.Contains(t, w.Body.String(), `"workers":false`)
}
