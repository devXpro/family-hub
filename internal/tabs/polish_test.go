package tabs_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/pkg/contract"
)

// fakeFinder is a tabs.ConfirmFinder: the hub's id of each module item id it holds open, or err.
type fakeFinder struct {
	mu    sync.Mutex
	open  map[string]string
	err   error
	calls []finderCall
}

type finderCall struct {
	module  core.ModuleID
	account core.AccountID
	person  core.PersonID
	item    string
	since   time.Time
	wait    time.Duration
}

func (f *fakeFinder) OpenConfirm(_ context.Context, m core.ModuleID, a core.AccountID, p core.PersonID, itemID string,
	since time.Time, wait time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, finderCall{m, a, p, itemID, since, wait})
	return f.open[itemID], f.err
}

// polishModule deploys module id with a tab and the form pick: a people field and a text field with a help line.
func (e *env) polishModule(id string) {
	e.t.Helper()
	man := contract.Manifest{Contract: 1, ID: id, Name: id, Version: "1.0.0",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "read_x", Title: "Read", Access: "read"}}, Tab: notesTab,
		Forms: map[string]contract.Form{"pick": {Title: map[string]string{"en": "Pick"}, Fields: []contract.SetupField{
			{Key: "who", Label: map[string]string{"en": "Who"}, Type: contract.FieldPeople},
			{Key: "note", Label: map[string]string{"en": "Note"}, Type: contract.FieldText,
				Help: map[string]string{"en": "Shown to you only", "ru": "Видно только вам"}},
		}}}}
	e.deploy(man, core.Visibility{All: true})
	e.enable(core.ModuleID(id))
}

// family adds seven people to the account who joined long before its owner and member, so they hold the first seven
// places of the family's order, and returns them in that order.
func (e *env) family() []core.Person {
	e.t.Helper()
	t0 := time.Date(2020, 1, 1, 9, 0, 0, 0, time.UTC)
	var out []core.Person
	for i := range 7 {
		p := core.Person{ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: e.acc.ID, Name: "Kid",
			Role: core.RoleMember, CreatedAt: t0.Add(time.Duration(i) * time.Hour)}
		require.NoError(e.t, e.st.People().Create(e.t.Context(), p))
		out = append(out, p)
	}
	return out
}

func TestTabPeopleColors(t *testing.T) {
	e := newEnv(t)
	e.polishModule("notes")
	fam := e.family()
	other := e.person(core.Account{ID: "acc_other"}, "Dana", core.RoleOwner) // another family's person
	tok := e.session(e.member)
	seven := 7
	people := func() []contract.TabPerson {
		return []contract.TabPerson{
			{ID: string(fam[0].ID), Name: "A", Color: &seven}, // a module's colour never passes
			{ID: string(fam[6].ID), Name: "G"},
			{ID: string(other.ID), Name: "Dana", Color: &seven},
			{ID: "per_unknown", Name: "Zed"},
		}
	}
	colorsOf := func(list []contract.TabPerson) []any {
		var out []any
		for _, p := range list {
			if p.Color == nil {
				out = append(out, nil)
			} else {
				out = append(out, *p.Color)
			}
		}
		return out
	}
	want := []any{1, 6, nil, nil} // purple for the first to join, indigo for the seventh; none outside the family

	doc := sampleDoc()
	doc.Sections[0].Rows[0].People = people()
	e.caller.doc = doc
	w := e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got contract.TabDocument
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, want, colorsOf(got.Sections[0].Rows[0].People), "tab document")

	e.caller.page = contract.TabPage{Version: 1, Title: "P", Blocks: []contract.TabBlock{
		{Type: contract.BlockPeople, People: people()}}}
	w = e.do(http.MethodGet, "/api/account/modules/notes/tab/page?section=mine&row=n1", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var page contract.TabPage
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
	assert.Equal(t, want, colorsOf(page.Blocks[0].People), "page")

	resDoc := sampleDoc()
	resDoc.Sections[0].Rows[0].People = people()
	e.caller.result = contract.TabActionResult{Document: &resDoc}
	w = e.do(http.MethodPost, "/api/account/modules/notes/tab/action",
		map[string]string{"section": "mine", "row": "n1", "action": "done"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var res contract.TabActionResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
	assert.Equal(t, want, colorsOf(res.Document.Sections[0].Rows[0].People), "action result")

	resDoc = sampleDoc()
	resDoc.Sections[0].Rows[0].People = people()
	e.caller.result = contract.TabActionResult{Document: &resDoc}
	w = e.do(http.MethodPost, "/api/account/modules/notes/forms/pick",
		map[string]any{"values": map[string]string{"note": "x"}, "action": "add"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	res = contract.TabActionResult{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
	assert.Equal(t, want, colorsOf(res.Document.Sections[0].Rows[0].People), "form result")

	e.caller.state = contract.FormState{Options: map[string][]contract.FormOption{"who": {
		{ID: string(fam[1].ID), Label: "B"}, {ID: string(e.owner.ID), Label: "Alice", Me: true},
		{ID: "per_unknown", Label: "Zed", Color: &seven}}}}
	w = e.do(http.MethodGet, "/api/account/modules/notes/forms/pick?action=add", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var form struct {
		Fields []struct {
			Key     string                `json:"key"`
			Options []contract.FormOption `json:"options"`
		} `json:"fields"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &form))
	opts := form.Fields[0].Options
	require.Len(t, opts, 3)
	require.NotNil(t, opts[0].Color)
	assert.Equal(t, 4, *opts[0].Color, "teal for the second to join")
	require.NotNil(t, opts[1].Color, "the owner joined eighth or ninth")
	assert.Contains(t, []int{7, 1}, *opts[1].Color)
	assert.Nil(t, opts[2].Color)
}

// TestTabPeopleColorsOfSomeoneWhoLeft: a person no longer in the family has no colour.
func TestTabPeopleColorsOfSomeoneWhoLeft(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.member)
	doc := sampleDoc()
	doc.Sections[0].Rows[0].People = []contract.TabPerson{{ID: string(e.owner.ID), Name: "Alice"}}
	e.caller.doc = doc
	require.NoError(t, e.st.People().Delete(t.Context(), e.owner.ID))
	w := e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), `"color"`, "a person who left the family has no colour")
}

// TestTabWithoutNewFieldsKeepsItsBytes: a document that uses none of the additions, and names nobody of the family,
// is answered exactly as before.
func TestTabWithoutNewFieldsKeepsItsBytes(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	tok := e.session(e.member)
	doc := sampleDoc()
	doc.Sections[0].Rows[0].People = []contract.TabPerson{{ID: "p_1", Name: "Zed", Initial: "Z"}}
	doc.Sections[0].Rows[0].Actions = []contract.TabAction{{ID: "done", Title: "Done", Icon: "plus"}}
	e.caller.doc = doc
	want, err := json.Marshal(doc)
	require.NoError(t, err)
	w := e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, string(want), w.Body.String())

	etag := w.Header().Get("ETag")

	// The answer of an action adds only document_rev, the ETag GET .../tab gave for the same bytes.
	e.caller.result = contract.TabActionResult{Toast: "Done", Document: &doc}
	want, err = json.Marshal(e.caller.result)
	require.NoError(t, err)
	want = append(want[:len(want)-1], []byte(`,"document_rev":`+etag+`}`)...)
	w = e.do(http.MethodPost, "/api/account/modules/notes/tab/action",
		map[string]string{"section": "mine", "row": "n1", "action": "done"}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, string(want), w.Body.String())
	assert.Empty(t, e.finder.calls, "no confirm, no look for one")
}

func TestTabConfirmPassThrough(t *testing.T) {
	e := newEnv(t)
	e.polishModule("notes")
	app := asApp(e.appSession(e.member))
	e.finder.open = map[string]string{"notes:lr_7": "ntf_k3v7q2m9x4b8c1d5"}
	answer := func(w *httptest.ResponseRecorder) map[string]any {
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var out map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	action := func(opts ...reqOpt) map[string]any {
		return answer(e.do(http.MethodPost, "/api/account/modules/notes/tab/action",
			map[string]string{"section": "mine", "row": "n1", "action": "pair"}, "", opts...))
	}
	submit := func(opts ...reqOpt) map[string]any {
		return answer(e.do(http.MethodPost, "/api/account/modules/notes/forms/pick",
			map[string]any{"values": map[string]string{"note": "x"}, "action": "add"}, "", opts...))
	}

	// Held open: the app gets the hub's id of it, the one it opens, with the toast for apps that predate it.
	e.caller.result = contract.TabActionResult{Toast: "Confirm on your iPhone", Confirm: "notes:lr_7"}
	before := time.Now()
	assert.Equal(t, map[string]any{"toast": "Confirm on your iPhone", "confirm": "ntf_k3v7q2m9x4b8c1d5"}, action(app))
	assert.Equal(t, map[string]any{"toast": "Confirm on your iPhone", "confirm": "ntf_k3v7q2m9x4b8c1d5"}, submit(app))
	after := time.Now()
	require.Len(t, e.finder.calls, 2)
	for _, c := range e.finder.calls {
		assert.False(t, c.since.Before(before) || c.since.After(after), "only what the hub took since the request started")
		c.since = time.Time{}
		assert.Equal(t, finderCall{module: "notes", account: e.acc.ID, person: e.member.ID, item: "notes:lr_7",
			wait: 3 * time.Second}, c, "looked for as this module's, for this person, for up to 3 s")
	}

	// A browser's session never opens one in place: no confirm, and no wait.
	tok := e.session(e.member)
	browser := func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: gatekeeper.Brand.SessionCookie, Value: tok, Secure: true, HttpOnly: true,
			SameSite: http.SameSiteStrictMode})
	}
	assert.Equal(t, map[string]any{"toast": "Confirm on your iPhone"}, action(browser))
	assert.Equal(t, map[string]any{"toast": "Confirm on your iPhone"}, submit(browser))
	assert.Len(t, e.finder.calls, 2, "the browser's answers looked for nothing")

	// Not held by then (another person's, another module's, ended, or never taken): dropped.
	e.caller.result = contract.TabActionResult{Toast: "Confirm on your iPhone", Confirm: "notes:lr_8"}
	assert.Equal(t, map[string]any{"toast": "Confirm on your iPhone"}, action(app))
	assert.Equal(t, map[string]any{"toast": "Confirm on your iPhone"}, submit(app))

	// The store fails: dropped as well, and the answer still goes out.
	e.finder.err = errors.New("store down")
	e.caller.result = contract.TabActionResult{Toast: "Confirm on your iPhone", Confirm: "notes:lr_7"}
	assert.Equal(t, map[string]any{"toast": "Confirm on your iPhone"}, action(app))
	assert.Equal(t, map[string]any{"toast": "Confirm on your iPhone"}, submit(app))
}

func TestFormHelpPassesThrough(t *testing.T) {
	e := newEnv(t)
	e.polishModule("notes")
	tok := e.session(e.member)
	w := e.do(http.MethodGet, "/api/account/modules/notes/forms/pick?action=add", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"id":"pick","title":{"en":"Pick"},"fields":[
		{"key":"who","label":{"en":"Who"},"type":"people","required":false},
		{"key":"note","label":{"en":"Note"},"type":"text","required":false,
		 "help":{"en":"Shown to you only","ru":"Видно только вам"}}]}`, w.Body.String())
}
