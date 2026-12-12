package gateway

// Per-person module access at the gateway's doors: mcpguard asks the hub's catalog (modules.Catalog over the
// registry) whether the token's person may use the module, at /mcp/<id> and at the app API alike. A person the owner
// left out gets the answer of a module that is off for the account, and the module is never called; the owner and
// the people picked pass; a module open to the whole family behaves as before. In this harness Carol is the owner of
// another account, so Dana, a member of Alice's, is the one left out.

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// withDana adds Dana, a member of account acc_a, with a token of an assistant for hello (tok-dana) and one of the
// native app memoapp for notes (tok-memo-dana), and Alice's own memoapp token for notes (tok-memo-alice).
func withDana(h *harness) {
	h.people.set(func(p map[core.PersonID]core.Person) {
		p["per_dana"] = core.Person{ID: "per_dana", AccountID: "acc_a", Name: "Dana", Role: core.RoleMember}
	})
	access := func(p core.PersonID, m core.ModuleID, as core.Assistant) core.AccessInfo {
		return core.AccessInfo{GrantID: "grt_" + core.GrantID(p) + "_" + core.GrantID(m), PersonID: p, AccountID: "acc_a",
			ResourceID: m, ClientID: "cli_" + core.ClientID(as), Assistant: as, Scope: contract.ScopeMCP}
	}
	added := map[string]core.AccessInfo{
		"tok-dana":       access("per_dana", "hello", core.AssistantChatGPT),
		"tok-memo-dana":  access("per_dana", "notes", "app:memoapp"),
		"tok-memo-alice": access("per_alice", "notes", "app:memoapp"),
	}
	h.tokens.set(func(f *fakeTokens) {
		for tok, info := range added {
			f.tokens[tok] = info
		}
	})
	for tok, info := range added {
		h.grants.add(tok, info.GrantID)
	}
}

const pingCall = `{"jsonrpc":"2.0","id":1,"method":"ping"}`

func TestMCPDoorFollowsModuleAccess(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	withDana(h)
	mcp := func(tok string) answer {
		return h.do(t, h.request(t, http.MethodPost, "/mcp/hello", "Bearer "+tok, strings.NewReader(pingCall)))
	}
	off := mcp("tok-carol") // hello is off for Carol's account
	require.Equal(t, http.StatusForbidden, off.status, "body %s", off.body)

	t.Run("open to the whole family, everyone passes", func(t *testing.T) {
		for _, tok := range []string{"tok-alice", "tok-bob", "tok-dana"} {
			a := mcp(tok)
			assert.Equal(t, http.StatusOK, a.status, "%s: %s", tok, a.body)
		}
	})

	h.registry.selectPeople("hello", "per_bob")
	t.Run("the person left out gets the answer of a module that is off", func(t *testing.T) {
		before := len(h.module.requests())
		a := mcp("tok-dana")
		require.Equal(t, http.StatusForbidden, a.status, "body %s", a.body)
		assert.Equal(t, codeForbidden, a.errorCode(t))
		assert.Equal(t, string(off.body), string(a.body), "the same bytes as a module off for the account")
		assert.Empty(t, a.header.Get("WWW-Authenticate"), "no reconnect hint: the token is fine, the person is not")
		assert.Equal(t, gatewayCSP, a.header.Get("Content-Security-Policy"))
		assert.Len(t, h.module.requests(), before, "the module is never called")
		assert.Contains(t, h.registry.askedAbout(), core.PersonID("per_dana"),
			"mcpguard asked the hub's catalog about the token's person")
	})
	t.Run("the owner and the person picked pass", func(t *testing.T) {
		for _, tok := range []string{"tok-alice", "tok-bob"} {
			a := mcp(tok)
			assert.Equal(t, http.StatusOK, a.status, "%s: %s", tok, a.body)
		}
	})

	h.registry.selectPeople("hello")
	t.Run("the owner alone", func(t *testing.T) {
		assert.Equal(t, http.StatusOK, mcp("tok-alice").status)
		assert.Equal(t, http.StatusForbidden, mcp("tok-bob").status)
		assert.Equal(t, http.StatusForbidden, mcp("tok-dana").status)
	})

	h.registry.selectPeople("hello", "per_bob", "per_dana")
	t.Run("ticked again, the same token passes", func(t *testing.T) {
		assert.Equal(t, http.StatusOK, mcp("tok-dana").status)
	})
	h.requireNoSecrets(t, "tok-alice", "tok-bob", "tok-dana", "tok-carol")
}

func TestAPIDoorFollowsModuleAccess(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	withDana(h)
	api := func(tok string) answer {
		return h.do(t, h.request(t, http.MethodGet, "/api/notes/v1/tasks", "Bearer "+tok, nil))
	}
	off := api("tok-memo-carol") // notes is off for Carol's account
	require.Equal(t, http.StatusForbidden, off.status, "body %s", off.body)

	t.Run("open to the whole family, everyone passes", func(t *testing.T) {
		for _, tok := range []string{"tok-memo-alice", "tok-memo", "tok-memo-dana"} {
			a := api(tok)
			assert.Equal(t, http.StatusOK, a.status, "%s: %s", tok, a.body)
		}
	})

	h.registry.selectPeople("notes", "per_bob")
	t.Run("the person left out gets the answer of a module that is off", func(t *testing.T) {
		before := len(h.notes.requests())
		a := api("tok-memo-dana")
		require.Equal(t, http.StatusForbidden, a.status, "body %s", a.body)
		assert.Equal(t, codeForbidden, a.errorCode(t))
		assert.Equal(t, string(off.body), string(a.body), "the same bytes as a module off for the account")
		assert.Empty(t, a.header.Get("WWW-Authenticate"))
		assert.Len(t, h.notes.requests(), before, "the module is never called")
	})
	t.Run("the owner and the person picked pass", func(t *testing.T) {
		for _, tok := range []string{"tok-memo-alice", "tok-memo"} {
			a := api(tok)
			assert.Equal(t, http.StatusOK, a.status, "%s: %s", tok, a.body)
		}
	})
	t.Run("the public sub-path names nobody and is not asked", func(t *testing.T) {
		asked := len(h.registry.askedAbout())
		a := h.do(t, h.request(t, http.MethodGet, "/api/notes/public/v1/ring", "", nil))
		assert.Equal(t, http.StatusOK, a.status, "body %s", a.body)
		assert.Len(t, h.registry.askedAbout(), asked)
	})
	h.requireNoSecrets(t, "tok-memo", "tok-memo-alice", "tok-memo-dana", "tok-memo-carol")
}

func TestAccessCheckFailureAtTheDoors(t *testing.T) {
	for _, path := range []string{"/mcp/hello", "/api/notes/v1/tasks"} {
		t.Run(path, func(t *testing.T) {
			h := newHarness(t, Options{}, CallerOptions{})
			withDana(h)
			h.registry.failAllowed(errors.New("mongo is down"))
			method, tok, body := http.MethodPost, "tok-dana", io.Reader(strings.NewReader(pingCall))
			if strings.HasPrefix(path, "/api/") {
				method, tok, body = http.MethodGet, "tok-memo-dana", nil
			}
			a := h.do(t, h.request(t, method, path, "Bearer "+tok, body))
			require.Equal(t, http.StatusInternalServerError, a.status, "body %s", a.body)
			assert.Equal(t, codeInternal, a.errorCode(t))
			assert.NotContains(t, string(a.body), "mongo", "no detail in the answer")
			assert.Empty(t, h.module.requests())
			assert.Empty(t, h.notes.requests())
			assert.Equal(t, 1, h.logs.FilterMessageSnippet("mcpguard: ").Len(), "the cause is logged")
		})
	}
}
