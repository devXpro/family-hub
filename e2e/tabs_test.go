//go:build integration

package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

// TestEndToEndTab opens the tab of hello through the real stack: the browser's session → the hub's tab route → a
// signed call to the container → the document checked by the hub, and an action of a row on the way back.
func TestEndToEndTab(t *testing.T) {
	h := startHub(t)
	alice := h.browser()
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	token := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(token)
	alice.register(h.device(), token, "Alice", "Family")
	alice.json(http.MethodPut, "/api/admin/modules/hello/visibility", map[string]any{"all": true, "accounts": []string{}},
		http.StatusOK, nil)

	// Switched off: no tab for the account yet.
	status, _, body := alice.do(http.MethodGet, "/api/account/modules/hello/tab", nil)
	require.Equal(t, http.StatusForbidden, status, string(body))
	assert.Contains(t, string(body), "module_off")
	// A module that is switched off is not among the pins, and cannot be pinned.
	status, _, body = alice.do(http.MethodGet, "/api/me/tabs", nil)
	require.Equal(t, http.StatusOK, status, string(body))
	assert.JSONEq(t, `{"modules":[]}`, string(body))
	status, _, _ = alice.do(http.MethodPut, "/api/me/tabs/hello", map[string]any{"pinned": true})
	assert.Equal(t, http.StatusNotFound, status)
	alice.json(http.MethodPost, "/api/account/modules/hello/enable", nil, http.StatusNoContent, nil)

	// The account lists the tab's label and icon from the manifest.
	var acc struct {
		Modules []struct {
			ID  string        `json:"id"`
			Tab *contract.Tab `json:"tab"`
		} `json:"modules"`
	}
	alice.json(http.MethodGet, "/api/account", nil, http.StatusOK, &acc)
	require.Len(t, acc.Modules, 1)
	require.NotNil(t, acc.Modules[0].Tab)
	tabRU := acc.Modules[0].Tab.Title["ru"]
	assert.NotEmpty(t, tabRU)
	assert.Equal(t, contract.Tab{Title: map[string]string{"en": "Notes", "ru": tabRU}, Icon: "list"}, *acc.Modules[0].Tab)

	// The person's pin of the tab: off until set, theirs alone, and the account payload says it too.
	type pinList struct {
		Modules []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Pinned bool   `json:"pinned"`
		} `json:"modules"`
	}
	var pins pinList
	alice.json(http.MethodGet, "/api/me/tabs", nil, http.StatusOK, &pins)
	require.Len(t, pins.Modules, 1)
	assert.Equal(t, "hello", pins.Modules[0].ID)
	assert.NotEmpty(t, pins.Modules[0].Name)
	assert.False(t, pins.Modules[0].Pinned)
	alice.json(http.MethodPut, "/api/me/tabs/hello", map[string]any{"pinned": true}, http.StatusNoContent, nil)
	alice.json(http.MethodGet, "/api/me/tabs", nil, http.StatusOK, &pins)
	assert.True(t, pins.Modules[0].Pinned)
	var pinned struct {
		Modules []struct {
			Tab *struct {
				Pinned bool `json:"pinned"`
			} `json:"tab"`
		} `json:"modules"`
	}
	alice.json(http.MethodGet, "/api/account", nil, http.StatusOK, &pinned)
	require.Len(t, pinned.Modules, 1)
	require.NotNil(t, pinned.Modules[0].Tab)
	assert.True(t, pinned.Modules[0].Tab.Pinned)
	alice.json(http.MethodPut, "/api/me/tabs/nobody", map[string]any{"pinned": true}, http.StatusNotFound, nil)
	alice.json(http.MethodPut, "/api/me/tabs/hello", map[string]any{"pinned": "yes"}, http.StatusBadRequest, nil)
	anonymous := h.browser()
	status, _, _ = anonymous.do(http.MethodGet, "/api/me/tabs", nil)
	assert.Equal(t, http.StatusUnauthorized, status)
	alice.json(http.MethodPut, "/api/me/tabs/hello", map[string]any{"pinned": false}, http.StatusNoContent, nil)
	alice.json(http.MethodGet, "/api/me/tabs", nil, http.StatusOK, &pins)
	assert.False(t, pins.Modules[0].Pinned)

	openTab := func(lang string) contract.TabDocument {
		t.Helper()
		status, _, body := alice.do(http.MethodGet, "/api/account/modules/hello/tab?lang="+lang, nil)
		require.Equal(t, http.StatusOK, status, string(body))
		doc, err := contract.ParseTabDocument(body)
		require.NoError(t, err)
		return doc
	}
	doc := openTab("en")
	assert.Equal(t, "Notes", doc.Title)
	assert.Empty(t, doc.Sections)
	require.NotNil(t, doc.Empty)

	// Two notes through the assistant, then the tab shows them in the viewer's language.
	s := h.mcpSession("hello", alice.connect("hello", chatgptReturn, "ChatGPT"))
	callText(t, s, "note_add", map[string]any{"text": "buy milk"})
	callText(t, s, "note_add", map[string]any{"text": "pick up the kids\nat three"})
	assert.Contains(t, callText(t, s, "note_send", map[string]any{"text": "hello phone"}), "Sent")

	doc = openTab("ru")
	assert.Equal(t, tabRU, doc.Title, "the tab speaks the viewer's language")
	require.Len(t, doc.Sections, 1)
	rows := doc.Sections[0].Rows
	require.Len(t, rows, 2)
	assert.Equal(t, "pick up the kids", rows[0].Title)
	assert.Equal(t, "at three", rows[0].Subtitle)
	assert.Equal(t, "buy milk", rows[1].Title)
	del := actionOf(t, rows[1].Actions, "delete")
	assert.NotEqual(t, "Delete", del.Title, "the action is translated too")
	assert.NotEmpty(t, del.Title)
	assert.Equal(t, contract.ActionDestructive, del.Style)

	// An action: delete the first note. The answer is the tab as it is now.
	act := map[string]string{"section": doc.Sections[0].ID, "row": rows[1].ID, "action": del.ID}
	status, _, body = alice.do(http.MethodPost, "/api/account/modules/hello/tab/action?lang=ru", act)
	require.Equal(t, http.StatusOK, status, string(body))
	res, err := contract.ParseTabActionResult(body)
	require.NoError(t, err)
	assert.NotEmpty(t, res.Toast)
	assert.NotEqual(t, "Note deleted", res.Toast, "the toast is in the viewer's language")
	require.NotNil(t, res.Document)
	require.Len(t, res.Document.Sections[0].Rows, 1)
	assert.Equal(t, "pick up the kids", res.Document.Sections[0].Rows[0].Title)
	assert.NotContains(t, callText(t, s, "note_list", nil), "milk", "the module did delete it")
	var revs struct {
		DocumentRev string `json:"document_rev"`
	}
	require.NoError(t, json.Unmarshal(body, &revs))
	assert.Regexp(t, `^[A-Za-z0-9_-]{22}$`, revs.DocumentRev)

	// Revisions through the real stack (docs/CONTRACT.md, "Revisions"): the tab has an ETag, the action's answer gave
	// the rev of the same bytes, and an If-None-Match that names it is a 304 without a body.
	status, header, body := alice.do(http.MethodGet, "/api/account/modules/hello/tab?lang=ru", nil)
	require.Equal(t, http.StatusOK, status, string(body))
	assert.Equal(t, `"`+revs.DocumentRev+`"`, header.Get("ETag"), "the answer's document_rev is the tab's ETag")
	status, header, body = alice.conditional("/api/account/modules/hello/tab?lang=ru", `W/"`+revs.DocumentRev+`"`)
	assert.Equal(t, http.StatusNotModified, status)
	assert.Empty(t, body)
	assert.Contains(t, header.Get("Cache-Control"), "no-store")
	status, _, _ = alice.conditional("/api/account/modules/hello/tab?lang=en", `"`+revs.DocumentRev+`"`)
	assert.Equal(t, http.StatusOK, status, "another language is another document")

	// Batch pages through the real gateway: hello has no row pages, so each entry is gone or an error, never the
	// whole request.
	status, _, body = alice.do(http.MethodGet, "/api/account/modules/hello/tab/pages?row=notes/n1&row=notes/n2", nil)
	require.Equal(t, http.StatusOK, status, string(body))
	var batch struct {
		Pages []struct{ Section, Row, Status string } `json:"pages"`
	}
	require.NoError(t, json.Unmarshal(body, &batch))
	require.Len(t, batch.Pages, 2)
	assert.Equal(t, "n2", batch.Pages[1].Row)
	assert.Contains(t, []string{"gone", "error"}, batch.Pages[0].Status)

	// The same action again: the module says the row is gone, and the hub passes its sentence on as a refusal.
	status, _, body = alice.do(http.MethodPost, "/api/account/modules/hello/tab/action?lang=ru", act)
	require.Equal(t, http.StatusUnprocessableEntity, status, string(body))
	var refusal struct{ Error, Message string }
	require.NoError(t, json.Unmarshal(body, &refusal))
	assert.Equal(t, "action_refused", refusal.Error)
	assert.NotEmpty(t, refusal.Message)
	assert.NotEqual(t, "That note is already gone.", refusal.Message, "the refusal is in the viewer's language")

	// What the hub refuses before the module is asked.
	status, _, _ = alice.do(http.MethodPost, "/api/account/modules/hello/tab/action", map[string]string{"section": "x y"})
	assert.Equal(t, http.StatusBadRequest, status)
	status, _, _ = alice.do(http.MethodGet, "/api/account/modules/nobody/tab", nil)
	assert.Equal(t, http.StatusNotFound, status)
	anon := h.browser()
	status, _, _ = anon.do(http.MethodGet, "/api/account/modules/hello/tab", nil)
	assert.Equal(t, http.StatusUnauthorized, status)
}

// conditional is a GET of path with If-None-Match: inm.
func (b *browser) conditional(path, inm string) (int, http.Header, []byte) {
	b.h.t.Helper()
	req, err := http.NewRequestWithContext(b.h.t.Context(), http.MethodGet, b.h.url+path, nil)
	require.NoError(b.h.t, err)
	req.Header.Set("If-None-Match", inm)
	resp, err := b.hc.Do(req)
	require.NoError(b.h.t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(b.h.t, err)
	return resp.StatusCode, resp.Header, raw
}
