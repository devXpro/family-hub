package gatekeeper

// Per-person module access through the hub's real wiring: newOAuth over the hub's catalog (modules.Catalog) and the
// module registry (modules.Service) on the in-memory store, with the gatekeeper's own sessions. The consent of a
// person the owner left out is refused as for a module that is off for the family, a code or a refresh token of
// theirs made before is invalid_grant, and the same ones work again once the owner ticks them. A switch-off for the
// whole family keeps the connections: the token endpoint asks only about the person.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/auth"
	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// accessHub is the hub's OAuth server over the real module registry: module notes, running and visible to every
// account, in Alice's family with Bob and Carol, members, each signed in with a fresh step-up.
type accessHub struct {
	t        *testing.T
	st       *admintest.Store
	engine   *gin.Engine
	acc      core.AccountID
	client   core.ClientID
	sessions map[core.PersonID]string // the session cookie of each person
	alice    core.Person
	bob      core.Person
	carol    core.Person
}

func newAccessHub(t *testing.T) *accessHub {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	ctx := t.Context()
	st := admintest.NewStore()
	site := core.Site{PublicURL: publicURL, ClientIP: core.ClientIPRemote}
	a, err := auth.New(auth.Options{Site: site, Brand: Brand, Store: st})
	require.NoError(t, err)
	mods := modules.New(st, admintest.NewDeployer(), zap.NewNop(), nil, modules.Options{})
	srv, err := newOAuth(oauthParams{Site: site, Store: st, Sessions: a, Modules: mods, Log: zap.NewNop()})
	require.NoError(t, err)
	routes, err := httpx.Mount(srv, OAuthRoutes...)
	require.NoError(t, err)
	h := &accessHub{t: t, st: st, engine: gin.New(), acc: "acc_family", sessions: map[core.PersonID]string{}}
	routes.RegisterRoutes(h.engine)

	man, err := json.Marshal(contract.Manifest{Contract: contract.Version, ID: "notes", Name: "Notes",
		Version: "1.0.0", HTTP: contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "note_list", Title: "List the notes", Access: contract.AccessRead}}})
	require.NoError(t, err)
	require.NoError(t, st.Modules().Put(ctx, core.Module{ID: "notes", Name: "Notes", Manifest: man,
		State: core.ModuleRunning, Visibility: core.Visibility{All: true}}))
	now := time.Now().UTC()
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: h.acc, Name: "Example family", CreatedAt: now}))
	h.alice = h.person("per_alice", "Alice", core.RoleOwner)
	h.bob = h.person("per_bob", "Bob", core.RoleMember)
	h.carol = h.person("per_carol", "Carol", core.RoleMember)
	h.setRow(true, core.ModuleAccess{})

	h.client = core.ClientID("https://claude.ai/example-client.json")
	require.NoError(t, st.OAuth().PutClient(ctx, core.OAuthClient{ID: h.client, Kind: core.ClientCIMD,
		Assistant: core.AssistantClaude, Name: "Claude", RedirectURIs: []string{claudeCallback}, AuthMethod: "none",
		FetchedAt: now, CreatedAt: now}))
	return h
}

// person makes a person of the family, signed in with a fresh step-up.
func (h *accessHub) person(id core.PersonID, name string, role core.Role) core.Person {
	h.t.Helper()
	now := time.Now().UTC()
	p := core.Person{ID: id, AccountID: h.acc, Name: name, Role: role, CreatedAt: now}
	require.NoError(h.t, h.st.People().Create(h.t.Context(), p))
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	require.NoError(h.t, h.st.Sessions().Create(h.t.Context(), core.Session{IDHash: sum[:], PersonID: p.ID,
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour), StepUpUntil: now.Add(5 * time.Minute)}))
	h.sessions[p.ID] = token
	return p
}

// setRow writes the family's row of notes directly, as a change that has not revoked anything (yet) leaves it.
func (h *accessHub) setRow(enabled bool, acc core.ModuleAccess) {
	h.t.Helper()
	require.NoError(h.t, h.st.Modules().SetAccountModule(h.t.Context(), core.AccountModule{AccountID: h.acc,
		ModuleID: "notes", Enabled: enabled, Access: acc, UpdatedAt: time.Now().UTC()}))
}

// selected opens notes to the owner and people only.
func selected(people ...core.PersonID) core.ModuleAccess {
	return core.ModuleAccess{Selected: true, People: people}
}

func (h *accessHub) serve(r *http.Request) *httptest.ResponseRecorder {
	r.RemoteAddr = "203.0.113.10:40000"
	w := httptest.NewRecorder()
	h.engine.ServeHTTP(w, r)
	return w
}

// txn is one connection request of the client to notes, as the browser that started it holds it.
type txn struct {
	id, verifier, binding string
}

// start sends the client's authorization request and returns the transaction the hub keeps for consent.
func (h *accessHub) start() txn {
	h.t.Helper()
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	verifier := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type": {"code"}, "client_id": {string(h.client)}, "redirect_uri": {claudeCallback},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"resource": {publicURL + "/mcp/notes"}, "state": {"st_example"},
	}
	w := h.serve(httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil))
	requireConsent(h.t, w, "authorize")
	id, _ := strings.CutPrefix(w.Header().Get("Location"), "/consent?txn=")
	tx := txn{id: id, verifier: verifier}
	for _, line := range w.Header().Values("Set-Cookie") {
		if c, err := http.ParseSetCookie(line); err == nil && c.Name == Brand.TxnCookie {
			tx.binding = c.Value
		}
	}
	require.NotEmpty(h.t, tx.binding, "the binding cookie")
	return tx
}

// consent is a consent API call of p in the browser of tx: the view (GET) or the answer (POST .../approve).
func (h *accessHub) consent(method string, tx txn, p core.Person) *httptest.ResponseRecorder {
	path := "/api/oauth/txn/" + tx.id
	if method == http.MethodPost {
		path += "/approve"
	}
	r := httptest.NewRequest(method, path, nil)
	if method == http.MethodPost {
		r.Header.Set(Brand.CSRFHeader, "1")
		r.Header.Set("Origin", publicURL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	r.AddCookie(&http.Cookie{Name: Brand.SessionCookie, Value: h.sessions[p.ID], Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode})
	r.AddCookie(&http.Cookie{Name: Brand.TxnCookie, Value: tx.binding, Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode})
	return h.serve(r)
}

// code walks a whole consent of p and returns the code with its verifier.
func (h *accessHub) code(p core.Person) (code, verifier string) {
	h.t.Helper()
	tx := h.start()
	require.Equal(h.t, http.StatusOK, h.consent(http.MethodGet, tx, p).Code, "the view of %s", p.Name)
	w := h.consent(http.MethodPost, tx, p)
	require.Equal(h.t, http.StatusOK, w.Code, "the answer of %s: %s", p.Name, w.Body.String())
	var out struct {
		RedirectURL string `json:"redirect_url"`
	}
	require.NoError(h.t, json.Unmarshal(w.Body.Bytes(), &out))
	u, err := url.Parse(out.RedirectURL)
	require.NoError(h.t, err)
	require.NotEmpty(h.t, u.Query().Get("code"))
	return u.Query().Get("code"), tx.verifier
}

// token is a request to the token endpoint with form.
func (h *accessHub) token(form url.Values) *httptest.ResponseRecorder {
	form.Set("client_id", string(h.client))
	r := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return h.serve(r)
}

func (h *accessHub) exchange(code, verifier string) *httptest.ResponseRecorder {
	return h.token(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {claudeCallback},
		"code_verifier": {verifier}})
}

func (h *accessHub) refresh(rt string) *httptest.ResponseRecorder {
	return h.token(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}})
}

// tokens reads a token answer, which must be a success, and returns its refresh token.
func tokens(t *testing.T, w *httptest.ResponseRecorder, what string) string {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, "%s: %s", what, w.Body.String())
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.NotEmpty(t, out.AccessToken, what)
	require.NotEmpty(t, out.RefreshToken, what)
	return out.RefreshToken
}

func requireInvalidGrant(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	require.Equal(t, http.StatusBadRequest, w.Code, "%s: %s", what, w.Body.String())
	var out struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	assert.Equal(t, "invalid_grant", out.Error, what)
}

func TestTheHubsCatalogIsPersonal(t *testing.T) {
	cat := modules.Catalog(registry{}, nil)
	_, ok := any(cat).(gk.PersonalCatalog)
	assert.True(t, ok, "oauth.New and mcpguard.New find AllowedFor on the very value the hub passes them")
}

func TestConsentFollowsModuleAccess(t *testing.T) {
	h := newAccessHub(t)

	// The answer of a module that is off for the family, which a person left out must get byte for byte.
	h.setRow(false, core.ModuleAccess{})
	tx := h.start()
	offView, offAnswer := h.consent(http.MethodGet, tx, h.bob), h.consent(http.MethodPost, tx, h.bob)
	require.Equal(t, http.StatusForbidden, offView.Code, offView.Body.String())
	require.Equal(t, http.StatusForbidden, offAnswer.Code, offAnswer.Body.String())

	h.setRow(true, selected(h.bob.ID))
	t.Run("the person left out: the view and the answer are 403 as for a module that is off", func(t *testing.T) {
		tx := h.start()
		view := h.consent(http.MethodGet, tx, h.carol)
		assert.Equal(t, http.StatusForbidden, view.Code)
		assert.Equal(t, offView.Body.String(), view.Body.String())
		answer := h.consent(http.MethodPost, tx, h.carol)
		assert.Equal(t, http.StatusForbidden, answer.Code)
		assert.Equal(t, offAnswer.Body.String(), answer.Body.String())
		grants, err := h.st.OAuth().ListGrantsByAccount(t.Context(), h.acc)
		require.NoError(t, err)
		assert.Empty(t, grants, "no grant is made")
	})
	t.Run("the owner and the person picked connect", func(t *testing.T) {
		for _, p := range []core.Person{h.alice, h.bob} {
			code, verifier := h.code(p)
			tokens(t, h.exchange(code, verifier), p.Name)
		}
	})

	h.setRow(true, core.ModuleAccess{})
	t.Run("open to the whole family, the same person connects", func(t *testing.T) {
		code, verifier := h.code(h.carol)
		tokens(t, h.exchange(code, verifier), "Carol")
	})
}

func TestTokensFollowModuleAccess(t *testing.T) {
	h := newAccessHub(t)

	// Carol connects while the module is open to the whole family, and has a second code she has not traded yet.
	code, verifier := h.code(h.carol)
	rt := tokens(t, h.exchange(code, verifier), "Carol's first connection")
	code, verifier = h.code(h.carol)
	bobCode, bobVerifier := h.code(h.bob)
	aliceRT := tokens(t, h.exchange(h.code(h.alice)), "Alice")

	// The owner leaves Carol out; her grant was made before and is still live (a write that revoked nothing).
	h.setRow(true, selected(h.bob.ID))
	t.Run("the person left out: the code and the refresh are invalid_grant", func(t *testing.T) {
		requireInvalidGrant(t, h.exchange(code, verifier), "the code exchange")
		requireInvalidGrant(t, h.refresh(rt), "the refresh")
	})
	t.Run("the owner and the person picked go on", func(t *testing.T) {
		tokens(t, h.exchange(bobCode, bobVerifier), "Bob's code")
		aliceRT = tokens(t, h.refresh(aliceRT), "Alice's refresh")
	})

	h.setRow(true, selected(h.bob.ID, h.carol.ID))
	t.Run("ticked again, the same code and refresh token work", func(t *testing.T) {
		tokens(t, h.exchange(code, verifier), "the code exchange")
		rt = tokens(t, h.refresh(rt), "the refresh")
	})

	h.setRow(false, selected(h.bob.ID, h.carol.ID))
	t.Run("switched off for the family, the connections stay", func(t *testing.T) {
		rt = tokens(t, h.refresh(rt), "Carol's refresh")
		tokens(t, h.refresh(aliceRT), "Alice's refresh")
	})

	h.setRow(false, selected(h.bob.ID))
	t.Run("switched off and left out, the refresh is invalid_grant", func(t *testing.T) {
		requireInvalidGrant(t, h.refresh(rt), "the refresh")
	})
}
