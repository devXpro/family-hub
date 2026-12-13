package admin_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gkpeople "github.com/devXpro/mcp-gatekeeper/people"

	"github.com/devXpro/family-hub/internal/core"
)

// selfDelete is the part of GET /api/account that offers deleting your own account.
type selfDelete struct {
	SelfDelete *string `json:"self_delete"`
}

// selfDeleteOf is the viewer's "self_delete" of GET /api/account ("" when absent).
func (e *env) selfDeleteOf(token string) string {
	e.t.Helper()
	got := decodeJSON[selfDelete](e.t, e.do(http.MethodGet, "/api/account", nil, token))
	if got.SelfDelete == nil {
		return ""
	}
	return *got.SelfDelete
}

// TestSelfDelete: on the hub's API, a member deletes their own account with DELETE /api/me. The hub's rows of them go
// with them (the tab pin, their place in a module's list of selected people, the connection), every session of
// theirs ends, their erase from the modules is queued with the reason of a removal, and the family's log says they
// left. A co-owner leaves while another owner remains; the last owner and the superadmin are refused, before any
// passkey is asked for.
func TestSelfDelete(t *testing.T) {
	e := newEnv(t)
	acc, alice, bob, carol := e.family()
	e.module("school", core.Visibility{All: true})
	e.enable(acc.ID, "school", true)
	e.only(alice, "school", bob, carol)
	require.NoError(t, e.st.TabPins().Set(t.Context(), acc.ID, bob.ID, "school", true))
	g := e.grant(bob, core.AssistantChatGPT)
	bobTok, bobApp, aliceTok := e.session(bob, true), e.session(bob, false), e.session(alice, true)

	assert.Equal(t, gkpeople.SelfDeleteAllowed, e.selfDeleteOf(bobTok))
	assert.Equal(t, gkpeople.SelfDeleteLastOwner, e.selfDeleteOf(aliceTok))

	w := e.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Bobby"}, bobTok)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	w = e.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Bob"}, bobTok)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())

	_, err := e.st.People().Get(t.Context(), bob.ID)
	require.ErrorIs(t, err, core.ErrNotFound, "Bob is gone")
	pe, err := e.st.PersonErases().Get(t.Context(), bob.ID)
	require.NoError(t, err, "his erase from the modules is queued")
	assert.Equal(t, core.EraseRemoved, pe.Reason)
	assert.Equal(t, acc.ID, pe.Account)
	pins, err := e.st.TabPins().Pinned(t.Context(), acc.ID, bob.ID)
	require.NoError(t, err)
	assert.Empty(t, pins, "his pin went")
	am, err := e.st.Modules().GetAccountModule(t.Context(), acc.ID, "school")
	require.NoError(t, err)
	assert.Equal(t, []core.PersonID{carol.ID}, am.Access.People, "he is off the list of selected people")
	_, err = e.st.OAuth().GetGrant(t.Context(), g.ID)
	require.ErrorIs(t, err, core.ErrNotFound, "his connection went")
	assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, "/api/account", nil, bobApp).Code,
		"his other session ended too")
	assert.Contains(t, e.auditActions(acc.ID), gkpeople.ActionMemberLeave)

	// A co-owner leaves while Alice remains; then Alice is the last owner again.
	dana := e.person(acc, "Dana", core.RoleOwner, false)
	danaTok := e.session(dana, true)
	assert.Equal(t, gkpeople.SelfDeleteAllowed, e.selfDeleteOf(danaTok))
	assert.Equal(t, gkpeople.SelfDeleteAllowed, e.selfDeleteOf(aliceTok), "while Dana is an owner too")
	w = e.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Dana"}, danaTok)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())

	// The last owner is refused, with or without a fresh passkey, and so is the superadmin.
	assert.Equal(t, gkpeople.SelfDeleteLastOwner, e.selfDeleteOf(aliceTok))
	for _, tok := range []string{aliceTok, e.session(alice, false)} {
		w = e.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Alice"}, tok)
		require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
		assert.Equal(t, gkpeople.CodeLastOwner, errCode(t, w))
	}
	_, root := e.account("Riley's family", "Riley", true)
	rootTok := e.session(root, true)
	assert.Equal(t, gkpeople.SelfDeleteSuperadmin, e.selfDeleteOf(rootTok))
	w = e.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Riley"}, rootTok)
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	assert.Equal(t, gkpeople.CodeSuperadmin, errCode(t, w))
	_, err = e.st.People().Get(t.Context(), alice.ID)
	require.NoError(t, err, "Alice stays")
	_, err = e.st.People().Get(t.Context(), root.ID)
	require.NoError(t, err, "the superadmin stays")
}
