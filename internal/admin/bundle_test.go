package admin_test

import (
	"crypto/sha256"
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/admin"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

type bundleModuleResp struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Icon       string `json:"icon"`
	Selected   bool   `json:"selected"`
	New        bool   `json:"new"`
	NeedsSetup bool   `json:"needs_setup"`
}

type bundleResp struct {
	Name    string             `json:"name"`
	MCPURL  string             `json:"mcp_url"`
	Saved   bool               `json:"saved"`
	Modules []bundleModuleResp `json:"modules"`
}

// bundleEnv is a family of Alice (owner) and Bob (member), and the made-up services notes, photos and calendar, which
// run, are on for the family and are set up.
type bundleEnv struct {
	*env
	acc        core.Account
	alice, bob core.Person
}

func newBundleEnv(t *testing.T) *bundleEnv {
	t.Helper()
	e := newEnv(t)
	acc, alice := e.account("Smiths", "Alice", false)
	b := &bundleEnv{env: e, acc: acc, alice: alice, bob: e.person(acc, "Bob", core.RoleMember, false)}
	b.service("calendar", true)
	b.service("notes", true)
	b.service("photos", true)
	return b
}

// service deploys a service, switches it on for the family and sets it up or not.
func (b *bundleEnv) service(id string, setUp bool) {
	b.t.Helper()
	b.module(id, core.Visibility{All: true})
	b.enable(b.acc.ID, core.ModuleID(id), setUp)
	b.setUp(id, setUp)
}

func (b *bundleEnv) setUp(id string, on bool) {
	b.caller.SetStatus(core.ModuleID(id), b.acc.ID, contract.Status{Configured: on, Healthy: true})
}

func (b *bundleEnv) get(token string) bundleResp {
	b.t.Helper()
	w := b.do(http.MethodGet, "/api/account/bundle", nil, token)
	require.Equal(b.t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(b.t, "no-store", w.Header().Get("Cache-Control"))
	return decodeJSON[bundleResp](b.t, w)
}

func (b *bundleEnv) put(token string, ids ...string) *httptest.ResponseRecorder {
	b.t.Helper()
	if ids == nil {
		ids = []string{}
	}
	return b.do(http.MethodPut, "/api/account/bundle", map[string]any{"modules": ids}, token)
}

func bundleIDs(m []bundleModuleResp) []string {
	out := []string{}
	for _, x := range m {
		out = append(out, x.ID)
	}
	return out
}

func selected(m []bundleModuleResp) []string {
	out := []string{}
	for _, x := range m {
		if x.Selected {
			out = append(out, x.ID)
		}
	}
	return out
}

func (b *bundleEnv) audits() []core.AuditEntry {
	var out []core.AuditEntry
	for _, en := range b.st.AuditEntries() {
		if en.Action == admin.ActionBundleUpdate {
			out = append(out, en)
		}
	}
	return out
}

func (b *bundleEnv) stored(p core.Person) (core.BundleChoice, bool) {
	b.t.Helper()
	c, ok, err := b.st.Bundles().Get(b.t.Context(), p.AccountID, p.ID)
	require.NoError(b.t, err)
	return c, ok
}

// TestBundleGetDefault: before any save everything shown is ticked, nothing is new, and the card names the
// connector and its address.
func TestBundleGetDefault(t *testing.T) {
	b := newBundleEnv(t)
	got := b.get(b.session(b.alice, false))
	assert.Equal(t, "Family Hub", got.Name)
	assert.Equal(t, "https://hub.test/mcp/all", got.MCPURL)
	assert.False(t, got.Saved)
	assert.Equal(t, []string{"calendar", "notes", "photos"}, bundleIDs(got.Modules))
	for _, m := range got.Modules {
		assert.True(t, m.Selected, m.ID)
		assert.False(t, m.New, m.ID)
		assert.False(t, m.NeedsSetup, m.ID)
		assert.Empty(t, m.Icon, "no icon in the manifest")
	}
	assert.Equal(t, "Notes", got.Modules[1].Name)
	_, ok := b.stored(b.alice)
	assert.False(t, ok, "reading the card writes nothing")
}

// TestBundleGetEmptyIsAnArray: with nothing shown the bundle is still there, with an empty list and not null.
func TestBundleGetEmptyIsAnArray(t *testing.T) {
	e := newEnv(t)
	_, owner := e.account("Smiths", "Alice", false)
	w := e.do(http.MethodGet, "/api/account/bundle", nil, e.session(owner, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"name":"Family Hub","mcp_url":"https://hub.test/mcp/all","saved":false,"modules":[]}`, w.Body.String())
}

// TestBundleIsNotInTheAccountPayload: GET /api/account, which every screen loads, carries no bundle and asks no module
// anything: a module that hangs cannot slow it.
func TestBundleIsNotInTheAccountPayload(t *testing.T) {
	b := newBundleEnv(t)
	before := len(b.caller.Calls())
	w := b.do(http.MethodGet, "/api/account", nil, b.session(b.alice, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.NotContains(t, body, "bundle")
	assert.Len(t, b.caller.Calls(), before, "no module was called")
}

// TestBundleGetAfterSave: the saved ticks, a service that came later (new, unticked), a ticked one whose setup broke
// (needs_setup, still listed), and one that is not set up and never ticked (not listed).
func TestBundleGetAfterSave(t *testing.T) {
	b := newBundleEnv(t)
	tok := b.session(b.alice, true)
	w := b.put(tok, "notes", "photos")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	b.service("mail", true)   // comes later
	b.service("draft", false) // not set up, never ticked
	b.setUp("photos", false)  // ticked, then broke

	got := b.get(tok)
	assert.True(t, got.Saved)
	assert.Equal(t, []string{"calendar", "mail", "notes", "photos"}, bundleIDs(got.Modules))
	assert.Equal(t, []string{"notes", "photos"}, selected(got.Modules))
	by := map[string]bundleModuleResp{}
	for _, m := range got.Modules {
		by[m.ID] = m
	}
	assert.True(t, by["mail"].New)
	assert.False(t, by["mail"].Selected, "a service that comes later is off")
	assert.False(t, by["calendar"].New, "the save knew calendar")
	assert.True(t, by["photos"].NeedsSetup)
	assert.False(t, by["notes"].NeedsSetup)
	assert.False(t, by["calendar"].NeedsSetup, "needs_setup is for a ticked service")
}

// TestBundleIcon: a card row carries the hash of the module's icon, the one GET /api/account/icons gives.
func TestBundleIcon(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Smiths", "Alice", false)
	e.moduleWith("photos", core.Visibility{All: true}, withIcon("photos", iconPNG(t, 128, color.NRGBA{R: 1, G: 2, B: 3, A: 255})))
	e.enable(acc.ID, "photos", true)
	e.module("notes", core.Visibility{All: true})
	e.enable(acc.ID, "notes", true)
	e.caller.SetStatus("photos", acc.ID, contract.Status{Configured: true})
	e.caller.SetStatus("notes", acc.ID, contract.Status{Configured: true})
	tok := e.session(owner, true)

	icons := decodeJSON[map[string]string](t, e.do(http.MethodGet, "/api/account/icons", nil, tok))
	require.NotEmpty(t, icons["photos"])
	b := &bundleEnv{env: e, acc: acc, alice: owner}
	got := b.get(tok)
	require.Len(t, got.Modules, 2)
	assert.Equal(t, "notes", got.Modules[0].ID)
	assert.Empty(t, got.Modules[0].Icon)
	assert.Equal(t, icons["photos"], got.Modules[1].Icon)

	w := b.put(tok, "photos")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, icons["photos"], decodeJSON[bundleResp](t, w).Modules[1].Icon, "the answer of a save too")
}

// TestBundlePutRemovesWithoutStepUp: unticking needs no fresh step-up.
func TestBundlePutRemovesWithoutStepUp(t *testing.T) {
	b := newBundleEnv(t)
	tok := b.session(b.alice, false)

	w := b.put(tok, "calendar", "notes")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	got := decodeJSON[bundleResp](t, w)
	assert.True(t, got.Saved)
	assert.Equal(t, "https://hub.test/mcp/all", got.MCPURL)
	assert.Equal(t, []string{"calendar", "notes", "photos"}, bundleIDs(got.Modules))
	assert.Equal(t, []string{"calendar", "notes"}, selected(got.Modules))
	assert.False(t, got.Modules[2].New, "the save saw photos")
	c, ok := b.stored(b.alice)
	require.True(t, ok)
	assert.Equal(t, []core.ModuleID{"calendar", "notes"}, c.Modules)
	assert.Equal(t, got, b.get(tok), "GET shows what the save answered")

	w = b.put(tok)
	require.Equal(t, http.StatusOK, w.Code, "an empty list unticks everything: %s", w.Body.String())
	assert.Empty(t, selected(decodeJSON[bundleResp](t, w).Modules))
}

// TestBundlePutAddNeedsStepUp: a change that adds a service is refused without a fresh step-up, and nothing is saved
// or audited; with one it goes through.
func TestBundlePutAddNeedsStepUp(t *testing.T) {
	b := newBundleEnv(t)
	noStep, step := b.session(b.alice, false), b.session(b.alice, true)
	require.Equal(t, http.StatusOK, b.put(noStep, "notes").Code)
	stored, _ := b.stored(b.alice)
	audits := len(b.audits())

	w := b.put(noStep, "notes", "photos")
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.Equal(t, "step_up_required", errCode(t, w))
	after, _ := b.stored(b.alice)
	assert.Equal(t, stored, after, "nothing is saved")
	assert.Len(t, b.audits(), audits, "nothing is audited")
	assert.Equal(t, []string{"notes"}, selected(b.get(noStep).Modules))

	// An old step-up does not count.
	stale := b.session(b.alice, false)
	sum := sha256.Sum256([]byte(stale))
	require.NoError(t, b.st.Sessions().SetStepUp(t.Context(), sum[:], time.Now().Add(-time.Minute)))
	assert.Equal(t, http.StatusForbidden, b.put(stale, "notes", "photos").Code)

	w = b.put(step, "notes", "photos")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, []string{"notes", "photos"}, selected(decodeJSON[bundleResp](t, w).Modules))
	after, _ = b.stored(b.alice)
	assert.Equal(t, []core.ModuleID{"notes", "photos"}, after.Modules)
}

// TestBundlePutDefaultNeedsNoStepUp: before a first save the bundle is the default (everything), so saving the
// default as it is, or less, adds nothing.
func TestBundlePutDefaultNeedsNoStepUp(t *testing.T) {
	b := newBundleEnv(t)
	w := b.put(b.session(b.alice, false), "calendar", "notes", "photos")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.True(t, decodeJSON[bundleResp](t, w).Saved)
	assert.Empty(t, b.audits(), "no service changed, so nothing to audit")
}

// TestBundlePutRefusedIds: an id that is not on the viewer's card is 400 invalid, with the step-up or without, and
// nothing changes.
func TestBundlePutRefusedIds(t *testing.T) {
	b := newBundleEnv(t)
	b.service("draft", false) // not set up and never ticked
	tok := b.session(b.alice, true)

	for _, id := range []string{"nope", "draft", "Not A Module", "../etc", ""} {
		w := b.put(tok, "notes", id)
		assert.Equal(t, http.StatusBadRequest, w.Code, "%q: %s", id, w.Body.String())
		assert.Equal(t, "invalid", errCode(t, w), id)
	}
	_, ok := b.stored(b.alice)
	assert.False(t, ok, "nothing is saved")
	assert.Empty(t, b.audits())

	// The body.
	for name, body := range map[string]any{"no modules": map[string]any{}, "null": map[string]any{"modules": nil},
		"not a list": map[string]any{"modules": "notes"}} {
		w := b.do(http.MethodPut, "/api/account/bundle", body, tok)
		assert.Equal(t, http.StatusBadRequest, w.Code, "%s: %s", name, w.Body.String())
		assert.Equal(t, "invalid", errCode(t, w), name)
	}
	many := make([]string, 101)
	for i := range many {
		many[i] = "notes"
	}
	assert.Equal(t, http.StatusBadRequest, b.put(tok, many...).Code, "an absurd list")
}

// TestBundleMemberCannotTickWhatTheyMayNotUse: a member the owner left out of a service neither sees it on the card
// nor can tick it, however fresh their step-up is; and the owner's own card still shows it.
func TestBundleMemberCannotTickWhatTheyMayNotUse(t *testing.T) {
	b := newBundleEnv(t)
	_, _, err := b.mods.SetAccess(t.Context(), b.acc.ID, "photos", core.ModuleAccess{Selected: true}, b.alice.ID, "")
	require.NoError(t, err)
	bob := b.session(b.bob, true)

	assert.Equal(t, []string{"calendar", "notes"}, bundleIDs(b.get(bob).Modules))
	w := b.put(bob, "notes", "photos")
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "invalid", errCode(t, w))
	_, ok := b.stored(b.bob)
	assert.False(t, ok)
	assert.Equal(t, []string{"calendar", "notes", "photos"}, bundleIDs(b.get(b.session(b.alice, false)).Modules))
	assert.Equal(t, http.StatusOK, b.put(bob, "notes").Code, "what they may use is theirs to tick")

	// A service the owner switched off is gone from every card, and the member's earlier tick of it is kept
	// quietly for when it comes back.
	require.NoError(t, b.mods.SetEnabled(t.Context(), b.acc.ID, "notes", false, b.alice.ID, ""))
	assert.Equal(t, []string{"calendar"}, bundleIDs(b.get(bob).Modules))
}

// TestBundleTicksArePerPerson: Bob's ticks are his own.
func TestBundleTicksArePerPerson(t *testing.T) {
	b := newBundleEnv(t)
	require.Equal(t, http.StatusOK, b.put(b.session(b.bob, false), "notes").Code)
	assert.Equal(t, []string{"notes"}, selected(b.get(b.session(b.bob, false)).Modules))
	got := b.get(b.session(b.alice, false))
	assert.False(t, got.Saved)
	assert.Equal(t, []string{"calendar", "notes", "photos"}, selected(got.Modules))
}

// TestBundleAudit: a change of services appends bundle.update, with the person as the target and the ids that went in
// and out, ids only.
func TestBundleAudit(t *testing.T) {
	b := newBundleEnv(t)
	noStep, step := b.session(b.alice, false), b.session(b.alice, true)

	require.Equal(t, http.StatusOK, b.put(noStep, "notes").Code) // calendar, photos out
	require.Equal(t, http.StatusOK, b.put(noStep, "notes").Code) // no change
	require.Equal(t, http.StatusOK, b.put(step, "calendar", "photos").Code)
	en := b.audits()
	require.Len(t, en, 2, "a save that changes no service is not audited")

	assert.Equal(t, b.acc.ID, en[0].AccountID)
	assert.Equal(t, b.alice.ID, en[0].Actor)
	assert.Equal(t, string(b.alice.ID), en[0].Target)
	// Ids only: the audit stamps the actor's name, and nothing else.
	delete(en[0].Detail, "actor_name")
	delete(en[1].Detail, "actor_name")
	assert.Equal(t, map[string]string{"removed": "calendar,photos"}, en[0].Detail)
	assert.Equal(t, map[string]string{"added": "calendar,photos", "removed": "notes"}, en[1].Detail)
	assert.NotEmpty(t, en[0].IP)

	list := decodeJSON[[]struct {
		Action string `json:"action"`
		Target string `json:"target"`
	}](t, b.do(http.MethodGet, "/api/account/audit", nil, step))
	found := 0
	for _, a := range list {
		if a.Action == "bundle.update" {
			found++
		}
	}
	assert.Equal(t, 2, found, "the account's audit lists them")
}

// TestBundleGuards: no session is 401, a write without the CSRF header is 403 forbidden.
func TestBundleGuards(t *testing.T) {
	b := newBundleEnv(t)
	w := b.put("", "notes")
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	w = b.do(http.MethodPut, "/api/account/bundle", map[string]any{"modules": []string{}}, b.session(b.alice, true), noCSRF)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "forbidden", errCode(t, w))
	_, ok := b.stored(b.alice)
	assert.False(t, ok)
}

// bundleGrant makes a live grant of p of the bundle's resource.
func (b *bundleEnv) bundleGrant(p core.Person, assistant core.Assistant) core.Grant {
	return b.putGrant(p, assistant, contract.BundleID)
}

// grantOf makes a live grant of p of module m.
func (b *bundleEnv) grantOf(p core.Person, m core.ModuleID) core.Grant {
	return b.putGrant(p, core.AssistantClaude, m)
}

func (b *bundleEnv) putGrant(p core.Person, assistant core.Assistant, resource core.ModuleID) core.Grant {
	b.t.Helper()
	cl := core.OAuthClient{ID: core.ClientID(core.NewID(core.PrefixClient)), Kind: core.ClientDCR, Assistant: assistant,
		Name: string(assistant) + " client", CreatedAt: time.Now().UTC()}
	require.NoError(b.t, b.st.OAuth().PutClient(b.t.Context(), cl))
	g := core.Grant{ID: core.GrantID(core.NewID(core.PrefixGrant)), PersonID: p.ID, AccountID: p.AccountID,
		ClientID: cl.ID, ResourceID: resource, Scope: "mcp", CreatedAt: b.at()}
	require.NoError(b.t, b.st.OAuth().PutGrant(b.t.Context(), g))
	return g
}

// TestBundleConnections: a grant of the bundle's resource ("all") is listed with the module grants, with its resource
// id for the app to name «Family Hub», and revoked by DELETE like any other. Removing a module or leaving a person out
// of it keeps it.
func TestBundleConnections(t *testing.T) {
	b := newBundleEnv(t)
	gAll := b.bundleGrant(b.bob, core.AssistantClaude)
	gNotes := b.grantOf(b.bob, "notes")
	bobTok, aliceTok := b.session(b.bob, false), b.session(b.alice, false)

	list := decodeJSON[[]connResp](t, b.do(http.MethodGet, "/api/account/connections", nil, bobTok))
	require.Len(t, list, 2)
	res := map[string]string{}
	for _, c := range list {
		res[c.GrantID] = c.Resource
		assert.Equal(t, "Bob", c.Person.Name)
	}
	assert.Equal(t, map[string]string{string(gAll.ID): "all", string(gNotes.ID): "notes"}, res)
	assert.Len(t, decodeJSON[[]connResp](t, b.do(http.MethodGet, "/api/account/connections", nil, aliceTok)), 2, "the owner sees it too")

	// The module's access list takes the person out of notes: the notes grant goes, the bundle's stays (the door
	// narrows the bundle by itself on every request).
	_, without, err := b.mods.SetAccess(t.Context(), b.acc.ID, "notes", core.ModuleAccess{Selected: true}, b.alice.ID, "")
	require.NoError(t, err)
	assert.Equal(t, []core.PersonID{b.bob.ID}, without)
	list = decodeJSON[[]connResp](t, b.do(http.MethodGet, "/api/account/connections", nil, bobTok))
	require.Len(t, list, 1)
	assert.Equal(t, "all", list[0].Resource)

	w := b.do(http.MethodDelete, "/api/account/connections/"+string(gAll.ID), nil, bobTok)
	assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.Equal(t, []core.GrantID{gAll.ID}, b.rev.Calls())
	assert.Empty(t, decodeJSON[[]connResp](t, b.do(http.MethodGet, "/api/account/connections", nil, bobTok)))
	g, err := b.st.OAuth().GetGrant(t.Context(), gAll.ID)
	require.NoError(t, err)
	assert.NotNil(t, g.RevokedAt, "revoked in the store")

	// The owner may revoke a member's bundle connection, a member not another's.
	gBob := b.bundleGrant(b.bob, core.AssistantChatGPT)
	gAlice := b.bundleGrant(b.alice, core.AssistantClaude)
	assert.Equal(t, http.StatusForbidden, b.do(http.MethodDelete, "/api/account/connections/"+string(gAlice.ID), nil, bobTok).Code)
	assert.Equal(t, http.StatusNoContent, b.do(http.MethodDelete, "/api/account/connections/"+string(gBob.ID), nil, aliceTok).Code)
}

// TestBundleGrantSurvivesModuleViews: a grant of "all" breaks neither the superadmin's module list nor the account
// page, and is not a missing module anywhere.
func TestBundleGrantSurvivesModuleViews(t *testing.T) {
	b := newBundleEnv(t)
	_, root := b.account("Admins", "Root", true)
	b.bundleGrant(b.alice, core.AssistantClaude)
	b.bundleGrant(root, core.AssistantClaude)

	w := b.do(http.MethodGet, "/api/admin/modules", nil, b.session(root, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	w = b.do(http.MethodGet, "/api/admin/modules/kept", nil, b.session(root, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	w = b.do(http.MethodGet, "/api/account", nil, b.session(b.alice, false))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, []string{"calendar", "notes", "photos"}, bundleIDs(b.get(b.session(b.alice, false)).Modules))
}

// statusCalls counts the status calls the hub made to modules so far.
func (b *bundleEnv) statusCalls() int {
	n := 0
	for _, c := range b.caller.Calls() {
		if c.Method == "Status" {
			n++
		}
	}
	return n
}

// TestBundleGetKeepsStatusAnswers: reading the card twice asks each module once; the person's own save asks again
// and drops what was kept.
func TestBundleGetKeepsStatusAnswers(t *testing.T) {
	b := newBundleEnv(t)
	tok := b.session(b.alice, true)
	b.get(tok)
	assert.Equal(t, 3, b.statusCalls())
	b.get(tok)
	assert.Equal(t, 3, b.statusCalls(), "kept")

	require.Equal(t, http.StatusOK, b.put(tok, "notes").Code)
	assert.Equal(t, 6, b.statusCalls(), "the save asks afresh")
	b.setUp("photos", false) // behind the cache dropped by the save: the next read asks again
	b.get(tok)
	assert.Equal(t, 9, b.statusCalls())
	b.get(tok)
	assert.Equal(t, 9, b.statusCalls())
}
