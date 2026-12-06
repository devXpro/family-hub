package admin_test

// Regression tests of the account and admin hardening.

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/modules"
)

// The superadmin removes school with data=keep, and the sync drops it. A family that
// used it deletes everything: 502 upstream with the module, the account stays, and when school is back the retry
// erases the family there and then deletes the account.
func TestDeleteEverythingSkipsKeptModule(t *testing.T) {
	e := newEnv(t)
	_, alice := e.account("Ivanovs", "Alice", true)
	friends, owner := e.account("Friends", "Carol", false)
	e.module("school", core.Visibility{All: true})
	e.enable(friends.ID, "school", true)
	rootTok, ownerTok := e.session(alice, true), e.session(owner, true)

	w := e.do(http.MethodDelete, "/api/admin/modules/school?data=keep", nil, rootTok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	e.dep.DropInfo("school")
	require.NoError(t, e.mods.Sync(t.Context()))

	w = e.do(http.MethodDelete, "/api/account", map[string]string{"confirm": "Friends"}, ownerTok)
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Equal(t, "upstream", errCode(t, w))
	assert.Contains(t, w.Body.String(), `"module":"school"`)
	assert.Contains(t, w.Body.String(), "erase that module's data or deploy it again")
	assert.Contains(t, w.Body.String(), `"reason":"not_deployed"`)
	_, err := e.st.Accounts().Get(t.Context(), friends.ID)
	require.NoError(t, err, "the account stays while school may hold its data")
	assert.Empty(t, e.caller.Calls())
	for _, en := range e.st.AuditEntries() {
		assert.NotEqual(t, "account.delete", en.Action)
		if en.Action == "account.delete.fail" {
			assert.Equal(t, "school", en.Detail["module"])
			assert.Equal(t, "not_deployed", en.Detail["reason"])
		}
	}

	// school comes back on its kept data: the retry reaches it, and only then the account goes.
	e.dep.SetInfo(deployapi.ModuleInfo{ID: "school", Repo: "github.com/example/school", Path: "app",
		Commit: strings.Repeat("b", 40), State: string(core.ModuleRunning), Upstream: "http://fh-mod-school:8080",
		Manifest: manifest("school"), Since: time.Now().UTC()})
	require.NoError(t, e.mods.Sync(t.Context()))
	w = e.do(http.MethodDelete, "/api/account", map[string]string{"confirm": "Friends"}, ownerTok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	calls := e.caller.Calls()
	require.Len(t, calls, 1)
	assert.Equal(t, "DeleteAccount", calls[0].Method)
	assert.Equal(t, core.ModuleID("school"), calls[0].Module)
	assert.Equal(t, friends.ID, calls[0].Account)
	_, err = e.st.Accounts().Get(t.Context(), friends.ID)
	require.ErrorIs(t, err, core.ErrNotFound)
}

// A module removed with wipe deletes its switch rows, so it never blocks a later deletion; only once the wipe
// succeeded.
func TestDeleteEverythingAfterAWipe(t *testing.T) {
	ended := make(chan deployapi.Job, 8)
	e := newEnvWith(t, modules.Options{PollEvery: time.Millisecond, OnJobEnd: func(j deployapi.Job) { ended <- j }})
	_, alice := e.account("Ivanovs", "Alice", true)
	friends, owner := e.account("Friends", "Carol", false)
	e.module("school", core.Visibility{All: true})
	e.enable(friends.ID, "school", true)

	w := e.do(http.MethodDelete, "/api/admin/modules/school?data=wipe", nil, e.session(alice, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	_, err := e.st.Modules().GetAccountModule(t.Context(), friends.ID, "school")
	require.NoError(t, err, "accepted is not done: the rows wait for the job")
	e.dep.DropInfo("school")
	e.dep.Finish(decodeJSON[deployapi.Job](t, w).ID, deployapi.JobSucceeded)
	waitJob(t, ended)
	_, err = e.st.Modules().GetAccountModule(t.Context(), friends.ID, "school")
	require.ErrorIs(t, err, core.ErrNotFound)

	w = e.do(http.MethodDelete, "/api/account", map[string]string{"confirm": "Friends"}, e.session(owner, true))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Empty(t, e.caller.Calls(), "the wiped module has nothing of the account")
}

// Per account and module, 5 setup writes per 10 minutes and 30 setup or status reads a minute; refusals are 429
// rate_limited with Retry-After, and a request the hub refuses itself costs nothing.
func TestSetupAndStatusLimits(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	_, otherOwner := e.account("Nowakowie", "Jan", false)
	e.module("school", core.Visibility{All: true})
	e.module("notes", core.Visibility{All: true})
	tok, memberTok, otherTok := e.session(owner, true), e.session(member, false), e.session(otherOwner, true)
	put := func(module, token string, values map[string]string) *httpResult {
		w := e.do(http.MethodPut, "/api/account/modules/"+module+"/setup", map[string]any{"values": values}, token)
		return &httpResult{code: w.Code, body: w.Body.String(), retry: w.Header().Get("Retry-After")}
	}
	good := map[string]string{"login": "alice"}

	// Refused by the hub before the module: free.
	for range 10 {
		require.Equal(t, http.StatusBadRequest, put("school", tok, map[string]string{"token": "x"}).code)
	}
	for i := range 5 {
		r := put("school", tok, good)
		require.Equal(t, http.StatusOK, r.code, "write %d: %s", i+1, r.body)
	}
	r := put("school", tok, good)
	require.Equal(t, http.StatusTooManyRequests, r.code, r.body)
	assert.Contains(t, r.body, `"error":"rate_limited"`)
	secs, err := strconv.Atoi(r.retry)
	require.NoError(t, err, "Retry-After is whole seconds: %q", r.retry)
	assert.InDelta(t, 120, secs, 2, "one write comes back every 2 minutes")
	assert.Equal(t, http.StatusOK, put("notes", tok, good).code, "another module has its own bucket")
	assert.Equal(t, http.StatusOK, put("school", otherTok, good).code, "another account has its own bucket")
	puts := 0
	for _, c := range e.caller.Calls() {
		if c.Method == "PutSetup" && c.Module == "school" && c.Account == acc.ID {
			puts++
		}
	}
	assert.Equal(t, 5, puts, "the refused write never reached the module")

	// Reads: setup and status share 30 a minute, members and the owner together.
	for i := range 30 {
		route, session := "/api/account/modules/school/status", tok
		if i%2 == 0 {
			route, session = "/api/account/modules/school/setup", memberTok
		}
		w := e.do(http.MethodGet, route, nil, session)
		require.Equal(t, http.StatusOK, w.Code, "read %d: %s", i+1, w.Body.String())
	}
	for _, path := range []string{"/api/account/modules/school/status", "/api/account/modules/school/setup"} {
		w := e.do(http.MethodGet, path, nil, tok)
		require.Equal(t, http.StatusTooManyRequests, w.Code, path)
		assert.Equal(t, "rate_limited", errCode(t, w))
		assert.Equal(t, "2", w.Header().Get("Retry-After"), "one read comes back every 2 seconds")
	}
	assert.Equal(t, http.StatusOK, e.do(http.MethodGet, "/api/account/modules/school/status", nil, otherTok).Code)
	assert.Equal(t, http.StatusOK, e.do(http.MethodGet, "/api/account/modules/notes/status", nil, tok).Code)
}

type httpResult struct {
	code  int
	body  string
	retry string
}

// An account's connections are its OAuth grants only, and an "lk_" id is an unknown connection.
func TestConnectionsAreTheGrantsOnly(t *testing.T) {
	e := newEnv(t)
	_, owner := e.account("Kowalscy", "Alice", false)
	e.module("school", core.Visibility{All: true})
	g := e.grant(owner, core.AssistantChatGPT)
	tok := e.session(owner, false)

	list := decodeJSON[[]connResp](t, e.do(http.MethodGet, "/api/account/connections", nil, tok))
	require.Len(t, list, 1)
	assert.Equal(t, string(g.ID), list[0].GrantID)
	w := e.do(http.MethodDelete, "/api/account/connections/lk_0123456789abcdef", nil, tok)
	assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	assert.Empty(t, e.rev.Calls(), "no grant was revoked")
}
