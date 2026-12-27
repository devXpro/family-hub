package admin_test

// Regression tests of kept module data: wipes and the owners' view.

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/modules"
)

// waitJob waits until the module service stops watching a job, its follow-up done.
func waitJob(t *testing.T, ended <-chan deployapi.Job) deployapi.Job {
	t.Helper()
	select {
	case j := <-ended:
		return j
	case <-time.After(10 * time.Second):
		t.Fatal("the hub did not see the job end")
		return deployapi.Job{}
	}
}

func watchedEnv(t *testing.T) (*env, chan deployapi.Job) {
	ended := make(chan deployapi.Job, 8)
	return newEnvWith(t, modules.Options{PollEvery: time.Millisecond, OnJobEnd: func(j deployapi.Job) { ended <- j }}),
		ended
}

type keptRow struct {
	ID     string `json:"id"`
	KeptIn int    `json:"kept_in"`
}

// A wipe the deployer accepted and then failed keeps every family's switch row and audits module.remove.fail,
// so the families' "delete everything" still reaches the module, which still holds their data.
func TestFailedWipeKeepsTheSwitchRows(t *testing.T) {
	e, ended := watchedEnv(t)
	_, alice := e.account("Ivanovs", "Alice", true)
	friends, owner := e.account("Friends", "Carol", false)
	e.module("school", core.Visibility{All: true})
	e.enable(friends.ID, "school", true)

	w := e.do(http.MethodDelete, "/api/admin/modules/school?data=wipe", nil, e.session(alice, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	j := decodeJSON[deployapi.Job](t, w)
	e.dep.Finish(j.ID, deployapi.JobFailed)
	waitJob(t, ended)

	_, err := e.st.Modules().GetAccountModule(t.Context(), friends.ID, "school")
	require.NoError(t, err, "the module still holds the family's data")
	var fail *core.AuditEntry
	for _, en := range e.st.AuditEntries() {
		assert.NotEqual(t, modules.ActionRemoveDone, en.Action)
		if en.Action == modules.ActionRemoveFail {
			fail = &en
		}
	}
	require.NotNil(t, fail)
	assert.Equal(t, "school", fail.Target)
	assert.Equal(t, j.ID, fail.Detail["job"])
	assert.Empty(t, fail.AccountID, "a system entry")

	// The module is still deployed (failed): the family's deletion asks it to erase the family.
	w = e.do(http.MethodDelete, "/api/account", map[string]string{"confirm": "Friends"}, e.session(owner, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	calls := e.caller.Calls()
	require.Len(t, calls, 1)
	assert.Equal(t, "DeleteAccount", calls[0].Method)
}

// School was removed with its data kept and is gone from the registry. The superadmin sees it as kept, the
// owner's deletion names it as not deployed, and a wipe of the kept data (typed id) unblocks the family once the
// deployer's job succeeded.
func TestWipeOfKeptData(t *testing.T) {
	e, ended := watchedEnv(t)
	_, alice := e.account("Ivanovs", "Alice", true)
	friends, owner := e.account("Friends", "Carol", false)
	e.module("school", core.Visibility{All: true})
	e.enable(friends.ID, "school", true)
	rootTok, ownerTok := e.session(alice, true), e.session(owner, true)

	w := e.do(http.MethodDelete, "/api/admin/modules/school?data=keep", nil, rootTok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	e.dep.DropInfo("school")
	e.dep.Finish(decodeJSON[deployapi.Job](t, w).ID, deployapi.JobSucceeded)
	waitJob(t, ended)
	_, err := e.st.Modules().Get(t.Context(), "school")
	require.ErrorIs(t, err, core.ErrNotFound)

	// The superadmin's list: the id and a count, nothing of the families. Others get 403.
	w = e.do(http.MethodGet, "/api/admin/modules/kept", nil, rootTok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, []keptRow{{ID: "school", KeptIn: 1}}, decodeJSON[[]keptRow](t, w))
	assert.NotContains(t, w.Body.String(), string(friends.ID))
	w = e.do(http.MethodGet, "/api/admin/modules/kept", nil, ownerTok)
	assert.Equal(t, http.StatusForbidden, w.Code)

	w = e.do(http.MethodDelete, "/api/account", map[string]string{"confirm": "Friends"}, ownerTok)
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"reason":"not_deployed"`)

	// A wipe of a module that is not deployed needs the typed id and step-up.
	for _, body := range []any{nil, map[string]string{"confirm": "School"}, map[string]string{"confirm": "notes"}} {
		w = e.do(http.MethodDelete, "/api/admin/modules/school?data=wipe", body, rootTok)
		require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	}
	w = e.do(http.MethodDelete, "/api/admin/modules/school?data=wipe", map[string]string{"confirm": "school"},
		e.session(alice, false))
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.NotContains(t, e.dep.Calls(), "Remove school wipe", "nothing refused reached the deployer")

	w = e.do(http.MethodDelete, "/api/admin/modules/school?data=wipe", map[string]string{"confirm": "school"}, rootTok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	j := decodeJSON[deployapi.Job](t, w)
	assert.Equal(t, deployapi.JobRemove, j.Kind)
	assert.Contains(t, e.dep.Calls(), "Remove school wipe")
	_, err = e.st.Modules().GetAccountModule(t.Context(), friends.ID, "school")
	require.NoError(t, err, "the rows wait for the job")
	require.NoError(t, e.st.TabPins().Set(t.Context(), friends.ID, owner.ID, "school", true))
	require.NoError(t, e.st.Bundles().Put(t.Context(), friends.ID, owner.ID,
		core.BundleChoice{Modules: []core.ModuleID{"notes", "school"}, Seen: []core.ModuleID{"notes", "school"}}))

	e.dep.Finish(j.ID, deployapi.JobSucceeded)
	waitJob(t, ended)
	_, err = e.st.Modules().GetAccountModule(t.Context(), friends.ID, "school")
	require.ErrorIs(t, err, core.ErrNotFound)
	pinned, err := e.st.TabPins().Pinned(t.Context(), friends.ID, owner.ID)
	require.NoError(t, err)
	assert.Empty(t, pinned, "the pins of a wiped module go with its switch rows")
	choice, ok, err := e.st.Bundles().Get(t.Context(), friends.ID, owner.ID)
	require.NoError(t, err)
	require.True(t, ok, "the choice stays")
	assert.Equal(t, []core.ModuleID{"notes"}, choice.Modules, "a wiped module leaves the bundle choices")
	assert.Equal(t, []core.ModuleID{"notes"}, choice.Seen)
	w = e.do(http.MethodGet, "/api/admin/modules/kept", nil, rootTok)
	assert.Equal(t, "[]", strings.TrimSpace(w.Body.String()))
	var removes, dones int
	for _, en := range e.st.AuditEntries() {
		switch en.Action {
		case modules.ActionRemove:
			removes++
			if en.Detail["data"] == "wipe" {
				assert.Equal(t, alice.ID, en.Actor)
				assert.Equal(t, j.ID, en.Detail["job"])
			}
		case modules.ActionRemoveDone:
			dones++
			assert.Equal(t, j.ID, en.Detail["job"])
		}
	}
	assert.Equal(t, 2, removes)
	assert.Equal(t, 1, dones)

	// The blocked deletion goes through now; the wiped module is not asked.
	w = e.do(http.MethodDelete, "/api/account", map[string]string{"confirm": "Friends"}, ownerTok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Empty(t, e.caller.Calls())
}

// The deployer kept nothing of a module that is not deployed (404): the switch rows go at once and the answer is
// 204; with no rows either, the deployer's 404 is the answer.
func TestWipeWhenNothingIsKept(t *testing.T) {
	e, _ := watchedEnv(t)
	_, alice := e.account("Ivanovs", "Alice", true)
	friends, _ := e.account("Friends", "Carol", false)
	e.enable(friends.ID, "school", true) // a switch row of school, which the registry never had
	rootTok := e.session(alice, true)
	e.dep.SetErr("Remove", &deployclient.Error{Status: http.StatusNotFound, Code: "not_found",
		Message: "school is not deployed and nothing of it is kept"})

	w := e.do(http.MethodDelete, "/api/admin/modules/school?data=wipe", map[string]string{"confirm": "school"}, rootTok)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	_, err := e.st.Modules().GetAccountModule(t.Context(), friends.ID, "school")
	require.ErrorIs(t, err, core.ErrNotFound)
	var entry *core.AuditEntry
	for _, en := range e.st.AuditEntries() {
		if en.Action == modules.ActionRemove {
			entry = &en
		}
	}
	require.NotNil(t, entry, "audited")
	assert.Equal(t, "none", entry.Detail["kept"])
	assert.Equal(t, "wipe", entry.Detail["data"])
	assert.Equal(t, alice.ID, entry.Actor)

	w = e.do(http.MethodDelete, "/api/admin/modules/school?data=wipe", map[string]string{"confirm": "school"}, rootTok)
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "nothing of it is kept")

	// keep of such an id stays the deployer's 404 and touches nothing.
	e.enable(friends.ID, "school", true)
	w = e.do(http.MethodDelete, "/api/admin/modules/school?data=keep", nil, rootTok)
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	_, err = e.st.Modules().GetAccountModule(t.Context(), friends.ID, "school")
	require.NoError(t, err)
}

// A module that holds a family's data, deployed at a new commit or from another repo, leaves an entry in that
// family's log, which the owner reads and a member's own view leaves out. Families without a switch row of it get
// nothing.
func TestOwnersSeeNewModuleCode(t *testing.T) {
	e := newEnv(t)
	e.account("Ivanovs", "Alice", true) // the superadmin, in another family
	friends, owner := e.account("Friends", "Carol", false)
	member := e.person(friends, "Bob", core.RoleMember, false)
	others, _ := e.account("Others", "Jan", false)
	e.module("school", core.Visibility{All: true})
	e.enable(friends.ID, "school", false)
	e.module("school", core.Visibility{All: true}) // the same commit again: nothing new
	assert.NotContains(t, e.auditActions(friends.ID), modules.ActionDeploy)

	next := strings.Repeat("c", 40)
	e.dep.SetInfo(deployapi.ModuleInfo{ID: "school", Repo: "github.com/example/school-fork", Path: "app",
		Commit: next, State: string(core.ModuleRunning), Upstream: "http://fh-mod-school:8080",
		Manifest: manifest("school"), Since: time.Now().UTC()})
	require.NoError(t, e.mods.Sync(t.Context()))
	require.NoError(t, e.mods.Sync(t.Context()))
	assert.Equal(t, []string{modules.ActionDeploy}, filter(e.auditActions(friends.ID), modules.ActionDeploy),
		"one entry per change")
	assert.Empty(t, filter(e.auditActions(others.ID), modules.ActionDeploy))

	type row struct {
		Action string            `json:"action"`
		Target string            `json:"target"`
		Actor  *string           `json:"actor"`
		IP     string            `json:"ip"`
		Detail map[string]string `json:"detail"`
	}
	rows := decodeJSON[[]row](t, e.do(http.MethodGet, "/api/account/audit", nil, e.session(owner, false)))
	var got *row
	for i := range rows {
		if rows[i].Action == modules.ActionDeploy {
			got = &rows[i]
		}
	}
	require.NotNil(t, got, "the owner sees it")
	assert.Equal(t, "school", got.Target)
	assert.Nil(t, got.Actor, "nobody of the family, and not the superadmin's name")
	assert.Empty(t, got.IP)
	assert.Equal(t, next, got.Detail["commit"])
	assert.Equal(t, "github.com/example/school-fork", got.Detail["repo"])
	assert.Equal(t, strings.Repeat("a", 40), got.Detail["prev_commit"])
	assert.Equal(t, "github.com/example/school", got.Detail["prev_repo"])

	rows = decodeJSON[[]row](t, e.do(http.MethodGet, "/api/account/audit", nil, e.session(member, false)))
	for _, r := range rows {
		assert.NotEqual(t, modules.ActionDeploy, r.Action, "a member's own view")
	}
}

func filter(list []string, keep string) []string {
	var out []string
	for _, s := range list {
		if s == keep {
			out = append(out, s)
		}
	}
	return out
}
