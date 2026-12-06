package admin_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
)

// A native app's grant (MemoApp, assistant "app:memoapp") is one of the person's connections like an
// assistant's: listed with its app and the client's own name, revoked by the person or the owner, hidden from other
// members.
func TestNativeAppConnections(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	bob := e.person(acc, "Bob", core.RoleMember, false)
	e.module("school", core.Visibility{All: true})
	gBob := e.grant(bob, "app:memoapp")
	gOwner := e.grant(owner, core.AssistantClaude)
	ownerTok, bobTok := e.session(owner, false), e.session(bob, false)

	list := decodeJSON[[]connResp](t, e.do(http.MethodGet, "/api/account/connections", nil, ownerTok))
	require.Len(t, list, 2)
	byID := map[string]connResp{}
	for _, c := range list {
		byID[c.GrantID] = c
	}
	app := byID[string(gBob.ID)]
	assert.Equal(t, "app:memoapp", app.Assistant)
	assert.Equal(t, "app:memoapp client", app.ClientName, "the name the app registered with")
	assert.Equal(t, "school", app.Resource)
	assert.Equal(t, "Bob", app.Person.Name)
	id, ok := core.AppIDOf(core.Assistant(app.Assistant))
	assert.True(t, ok)
	assert.Equal(t, "memoapp", id)

	list = decodeJSON[[]connResp](t, e.do(http.MethodGet, "/api/account/connections", nil, bobTok))
	require.Len(t, list, 1, "a member sees only her own")
	assert.Equal(t, string(gBob.ID), list[0].GrantID)

	w := e.do(http.MethodDelete, "/api/account/connections/"+string(gOwner.ID), nil, bobTok)
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	w = e.do(http.MethodDelete, "/api/account/connections/"+string(gBob.ID), nil, bobTok)
	assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.Equal(t, []core.GrantID{gBob.ID}, e.rev.Calls())
	list = decodeJSON[[]connResp](t, e.do(http.MethodGet, "/api/account/connections", nil, ownerTok))
	require.Len(t, list, 1, "the revoked grant is gone")
	assert.Equal(t, string(gOwner.ID), list[0].GrantID)
}
