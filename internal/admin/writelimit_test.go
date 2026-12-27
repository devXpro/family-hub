package admin_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
)

// TestAuditedWritesAreLimited: on the hub's engine, an owner re-enabling a module and a member renaming their
// own passkey get about 60 writes a minute each, then 429 rate_limited; the audit holds only the writes that went
// through. Reads are not counted.
func TestAuditedWritesAreLimited(t *testing.T) {
	e := newEnv(t)
	ar, err := httpx.Mount(e.auth, gatekeeper.AuthRoutes...)
	require.NoError(t, err)
	pr, err := httpx.Mount(e.people, gatekeeper.PeopleRoutes...)
	require.NoError(t, err)
	e.engine = httpx.NewEngine([]core.RouteRegistrar{ar, pr, e.admin}, coreSite(), httpx.Config{}, e.auth, zap.NewNop())
	acc, owner := e.account("Alice's family", "Alice", false)
	e.module("school", core.Visibility{All: true})
	tok := e.session(owner, true)
	codes := map[int]int{}
	for range 100 {
		codes[e.do(http.MethodPost, "/api/account/modules/school/enable", nil, tok).Code]++
	}
	assert.InDelta(t, 60, codes[http.StatusNoContent], 2, "%v", codes)
	assert.Equal(t, 100, codes[http.StatusNoContent]+codes[http.StatusTooManyRequests], "%v", codes)
	assert.Equal(t, codes[http.StatusNoContent], countOf(e.auditActions(acc.ID), modules.ActionEnable))
	for range 100 {
		require.Equal(t, http.StatusOK, e.do(http.MethodGet, "/api/account", nil, tok).Code)
	}

	member := e.person(acc, "Bella", core.RoleMember, false)
	pk := core.Passkey{ID: core.NewID(core.PrefixPasskey), PersonID: member.ID, CredentialID: []byte("credential-1"),
		Name: "phone", CreatedAt: time.Now().UTC()}
	require.NoError(t, e.st.Passkeys().Add(t.Context(), pk))
	mtok := e.session(member, false)
	codes = map[int]int{}
	for i := range 100 {
		name := map[string]string{"name": fmt.Sprintf("phone %d", i%2)}
		codes[e.do(http.MethodPatch, "/api/me/passkeys/"+pk.ID, name, mtok).Code]++
	}
	assert.InDelta(t, 60, codes[http.StatusOK], 2, "%v", codes)
	assert.Equal(t, 100, codes[http.StatusOK]+codes[http.StatusTooManyRequests], "%v", codes)
	assert.Equal(t, codes[http.StatusOK], countOf(e.auditActions(acc.ID), "auth.passkey.rename"))
}

func countOf(actions []string, action string) int {
	n := 0
	for _, a := range actions {
		if a == action {
			n++
		}
	}
	return n
}

// TestRemediesPassWhenTheFamilyIsOverBudget: on the hub's engine, members' writes refused as owner-only (403) take
// nothing, so each member still gets 40 renames after 40 refusals. When the members have used up the family's minute
// budget, the owner gets 429 on an ordinary write, but still revokes a connection, removes a member and signs out
// other devices, the superadmin still stops and rolls back a module, and a member still deletes their own account.
func TestRemediesPassWhenTheFamilyIsOverBudget(t *testing.T) {
	e := newEnv(t)
	ar, err := httpx.Mount(e.auth, gatekeeper.AuthRoutes...)
	require.NoError(t, err)
	pr, err := httpx.Mount(e.people, gatekeeper.PeopleRoutes...)
	require.NoError(t, err)
	e.engine = httpx.NewEngine([]core.RouteRegistrar{ar, pr, e.admin}, coreSite(), httpx.Config{}, e.auth, zap.NewNop())
	acc, owner := e.account("Alice's family", "Alice", true)
	e.module("school", core.Visibility{All: true})
	e.enable(acc.ID, "school", true)

	var members []core.Person
	for _, name := range []string{"Bella", "Bob", "Carol"} {
		m := e.person(acc, name, core.RoleMember, false)
		members = append(members, m)
		pk := core.Passkey{ID: core.NewID(core.PrefixPasskey), PersonID: m.ID, CredentialID: []byte("credential-" + name),
			Name: "phone", CreatedAt: time.Now().UTC()}
		require.NoError(t, e.st.Passkeys().Add(t.Context(), pk))
		tok := e.session(m, true)
		for i := range 40 {
			w := e.do(http.MethodPost, "/api/account/modules/school/disable", nil, tok)
			require.Equal(t, http.StatusForbidden, w.Code, "%s's refused write %d: %s", name, i, w.Body)
		}
		for i := range 40 {
			name := map[string]string{"name": fmt.Sprintf("phone %d", i%2)}
			w := e.do(http.MethodPatch, "/api/me/passkeys/"+pk.ID, name, tok)
			require.Equal(t, http.StatusOK, w.Code, "%s's rename %d: %s", m.Name, i, w.Body)
		}
	}

	tok := e.session(owner, true)
	w := e.do(http.MethodPost, "/api/account/modules/school/disable", nil, tok)
	require.Equal(t, http.StatusTooManyRequests, w.Code, "the family's budget is used up: %s", w.Body)

	g := e.grant(members[0], core.AssistantChatGPT)
	w = e.do(http.MethodDelete, "/api/account/connections/"+string(g.ID), nil, tok)
	assert.Equal(t, http.StatusNoContent, w.Code, "revoke a connection: %s", w.Body)
	w = e.do(http.MethodDelete, "/api/account/members/"+string(members[1].ID), nil, tok)
	assert.Equal(t, http.StatusNoContent, w.Code, "remove a member: %s", w.Body)
	for _, op := range []string{"stop", "rollback"} {
		w = e.do(http.MethodPost, "/api/admin/modules/school/"+op, nil, tok)
		assert.NotContains(t, []int{http.StatusTooManyRequests, http.StatusUnauthorized, http.StatusForbidden}, w.Code,
			"%s a module: %s", op, w.Body)
	}
	w = e.do(http.MethodPost, "/api/me/sessions/revoke", nil, tok)
	assert.Equal(t, http.StatusNoContent, w.Code, "sign out other devices: %s", w.Body)

	// A member deletes their own account while the family's budget is still used up.
	carol := e.session(members[2], true)
	w = e.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Carol"}, carol)
	assert.Equal(t, http.StatusNoContent, w.Code, "delete my account: %s", w.Body)
	_, err = e.st.People().Get(t.Context(), members[2].ID)
	assert.ErrorIs(t, err, core.ErrNotFound, "Carol is gone")
}
