package tabs_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The tests of «screen = one frame» (docs/CONTRACT.md, "Revisions", "Batch pages", "The page in the answer").

const pagesPath = "/api/account/modules/notes/tab/pages"

func ifNoneMatch(v string) reqOpt { return func(r *http.Request) { r.Header.Set("If-None-Match", v) } }

// rev is the rev of an ETag header: without W/ and the quotes.
func rev(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	tag := w.Header().Get("ETag")
	require.Regexp(t, `^"[A-Za-z0-9_-]{22}"$`, tag)
	return strings.Trim(tag, `"`)
}

func TestETagAndNotModified(t *testing.T) {
	for _, path := range []string{"/api/account/modules/notes/tab?lang=en", pagePath + "?section=mine&row=n1",
		"/api/account/modules/notes/forms/new_note?action=add"} {
		t.Run(path, func(t *testing.T) {
			e := newEnv(t) // a read bucket of its own
			e.formsModule("notes", core.Visibility{All: true})
			e.enable("notes")
			e.caller.doc, e.caller.page = sampleDoc(), samplePage()
			e.caller.state = contract.FormState{Values: map[string]string{"text": "hi"}}
			tok := e.session(e.member)
			w := e.do(http.MethodGet, path, nil, tok)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			r := rev(t, w)
			body := w.Body.String()
			assert.Equal(t, r, rev(t, e.do(http.MethodGet, path, nil, tok)), "the same bytes, the same rev")

			for _, inm := range []string{`"` + r + `"`, `W/"` + r + `"`, `"other", "` + r + `"`, ` W/"x" ,W/"` + r + `"`} {
				before := e.calls()
				w = e.do(http.MethodGet, path, nil, tok, ifNoneMatch(inm))
				assert.Equal(t, http.StatusNotModified, w.Code, inm)
				assert.Empty(t, w.Body.String(), "a 304 has no body")
				assert.Equal(t, `"`+r+`"`, w.Header().Get("ETag"))
				assert.Contains(t, w.Header().Get("Cache-Control"), "no-store", "a 304 stays no-store")
				assert.Equal(t, before+1, e.calls(), "the module is asked for a 304 too")
			}
			for _, inm := range []string{"*", r, `"` + r[:21] + `"`, `"` + r + `x"`, `"another-rev-of-22-chr"`} {
				w = e.do(http.MethodGet, path, nil, tok, ifNoneMatch(inm))
				assert.Equal(t, http.StatusOK, w.Code, inm)
				assert.Equal(t, body, w.Body.String())
			}
		})
	}
}

func TestRevFollowsTheBytes(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.caller.doc = sampleDoc()
	tok := e.session(e.member)
	const path = "/api/account/modules/notes/tab"
	first := rev(t, e.do(http.MethodGet, path, nil, tok))

	e.caller.doc.Sections[0].Rows[0].Title = "Milk!"
	w := e.do(http.MethodGet, path, nil, tok, ifNoneMatch(`"`+first+`"`))
	require.Equal(t, http.StatusOK, w.Code, "a changed document is sent again")
	assert.NotEqual(t, first, rev(t, w))
	assert.NotEqual(t, first, rev(t, e.do(http.MethodGet, path+"?lang=de", nil, e.session(e.member))),
		"another language is another document")
}

// TestRevNeverMatchesAcross: the same bytes give another rev for another person, another module, another row and
// another kind of document, so a rev one of them got is never a 304 for another.
func TestRevNeverMatchesAcross(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.module("lists", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.enable("lists")
	e.caller.doc, e.caller.page = sampleDoc(), samplePage()
	alice, bella := e.session(e.owner), e.session(e.member)

	notesA := e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, alice)
	notesB := e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, bella)
	listsA := e.do(http.MethodGet, "/api/account/modules/lists/tab", nil, alice)
	require.Equal(t, notesA.Body.String(), notesB.Body.String(), "the same bytes for both")
	require.Equal(t, notesA.Body.String(), listsA.Body.String(), "the same bytes for both modules")
	ra, rb, rl := rev(t, notesA), rev(t, notesB), rev(t, listsA)
	assert.NotEqual(t, ra, rb, "two people")
	assert.NotEqual(t, ra, rl, "two modules")

	assert.Equal(t, http.StatusOK, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, bella,
		ifNoneMatch(`"`+ra+`"`)).Code, "Alice's rev is no 304 for Bella")
	assert.Equal(t, http.StatusOK, e.do(http.MethodGet, "/api/account/modules/lists/tab", nil, alice,
		ifNoneMatch(`"`+ra+`"`)).Code, "a rev of notes is no 304 for lists")

	p1 := e.do(http.MethodGet, pagePath+"?section=mine&row=n1", nil, alice)
	p2 := e.do(http.MethodGet, pagePath+"?section=mine&row=n2", nil, alice)
	require.Equal(t, p1.Body.String(), p2.Body.String())
	assert.NotEqual(t, rev(t, p1), rev(t, p2), "two rows")
	assert.Equal(t, http.StatusOK, e.do(http.MethodGet, pagePath+"?section=mine&row=n2", nil, alice,
		ifNoneMatch(`"`+rev(t, p1)+`"`)).Code)

	// Alice's other session shares her revs: a rev is per person, not per session.
	assert.Equal(t, http.StatusNotModified, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil,
		e.session(e.owner), ifNoneMatch(`"`+ra+`"`)).Code)
}

func TestNotModifiedTakesARead(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.caller.doc = sampleDoc()
	tok := e.session(e.member)
	e.frozen = time.Unix(1_800_000_000, 0)
	const path = "/api/account/modules/notes/tab"
	r := rev(t, e.do(http.MethodGet, path, nil, tok))
	for range 19 {
		require.Equal(t, http.StatusNotModified, e.do(http.MethodGet, path, nil, tok, ifNoneMatch(`"`+r+`"`)).Code)
	}
	w := e.do(http.MethodGet, path, nil, tok, ifNoneMatch(`"`+r+`"`))
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.Empty(t, w.Header().Get("ETag"), "an error carries no ETag")
}

type pagesAnswer struct {
	Pages []struct {
		Section string          `json:"section"`
		Row     string          `json:"row"`
		Status  string          `json:"status"`
		Rev     string          `json:"rev"`
		Page    json.RawMessage `json:"page"`
		Error   string          `json:"error"`
	} `json:"pages"`
}

func pagesOf(t *testing.T, w *httptest.ResponseRecorder) pagesAnswer {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var out pagesAnswer
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}

// rowsQuery is the query of a batch of rows.
func rowsQuery(rows ...string) string {
	q := url.Values{"row": rows}
	return q.Encode()
}

// pageOfRow is a page whose title is its row, and the module's answers: gone for "gone*", an upstream failure for
// "down*".
func pageOfRow(section, row string) (contract.TabPage, error) {
	switch {
	case strings.HasPrefix(row, "gone"):
		return contract.TabPage{}, gateway.ErrPageGone
	case strings.HasPrefix(row, "down"):
		return contract.TabPage{}, &gateway.UpstreamError{Module: "notes", Status: 500, Err: errors.New("secret detail")}
	}
	p := samplePage()
	p.Title = section + "/" + row
	return p, nil
}

func TestBatchPages(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.caller.pageFn = pageOfRow
	tok := e.session(e.member)

	single := e.do(http.MethodGet, pagePath+"?section=mine&row=n2&lang=de", nil, tok)
	require.Equal(t, http.StatusOK, single.Code)
	held := rev(t, single)
	e.caller.pages = nil

	w := e.do(http.MethodGet, pagesPath+"?lang=de&"+rowsQuery("mine/n1", "mine/n2/"+held, "mine/gone1", "mine/down1",
		"other/n3/stale-rev"), nil, tok)
	assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	assert.Empty(t, w.Header().Get("ETag"), "the batch itself has no ETag")
	assert.NotContains(t, w.Body.String(), "secret detail")
	out := pagesOf(t, w)
	require.Len(t, out.Pages, 5)

	n1 := out.Pages[0]
	assert.Equal(t, []string{"mine", "n1", "page"}, []string{n1.Section, n1.Row, n1.Status})
	one := e.do(http.MethodGet, pagePath+"?section=mine&row=n1&lang=de", nil, tok)
	assert.Equal(t, one.Body.String(), string(n1.Page), "the bytes of the single route")
	assert.Equal(t, rev(t, one), n1.Rev, "the rev of the single route")

	assert.Equal(t, "same", out.Pages[1].Status)
	assert.Equal(t, held, out.Pages[1].Rev)
	assert.Empty(t, out.Pages[1].Page)
	assert.Equal(t, "gone", out.Pages[2].Status)
	assert.Empty(t, out.Pages[2].Rev)
	assert.Equal(t, []string{"error", "upstream"}, []string{out.Pages[3].Status, out.Pages[3].Error})
	assert.Equal(t, []string{"other", "n3", "page"}, []string{out.Pages[4].Section, out.Pages[4].Row, out.Pages[4].Status},
		"a stale rev gets the page")

	require.Len(t, e.caller.pages, 6) // the five of the batch and the single read after it
	for _, call := range e.caller.pages[:5] {
		assert.Equal(t, e.member.ID, call.viewer.Person.ID, "every row is asked with the viewer's own identity")
		assert.Equal(t, "de", call.lang)
	}
}

func TestBatchPagesRefusals(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.module("plain", core.Visibility{All: true}, nil)
	e.module("other-only", core.Visibility{Accounts: []core.AccountID{"acc_other"}}, notesTab)
	e.module("off", core.Visibility{All: true}, notesTab)
	e.module("mine", core.Visibility{All: true}, notesTab)
	for _, m := range []core.ModuleID{"notes", "plain", "other-only", "mine"} {
		e.enable(m)
	}
	e.only("mine") // the owner only
	e.caller.pageFn = pageOfRow
	tok := e.session(e.member)
	q := "?" + rowsQuery("mine/n1")
	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf("mine/n%d", i)
	}

	for _, tt := range []struct {
		name, path string
		status     int
		code       string
	}{
		{"a module that does not exist", "/api/account/modules/nobody/tab/pages" + q, 404, "not_found"},
		{"a module without a tab", "/api/account/modules/plain/tab/pages" + q, 404, "not_found"},
		{"a module hidden from the account", "/api/account/modules/other-only/tab/pages" + q, 404, "not_found"},
		{"a module the person is left out of", "/api/account/modules/mine/tab/pages" + q, 404, "not_found"},
		{"a module switched off", "/api/account/modules/off/tab/pages" + q, 403, "module_off"},
		{"no row", pagesPath, 400, "invalid"},
		{"21 rows", pagesPath + "?" + rowsQuery(many...), 400, "invalid"},
		{"a row twice", pagesPath + "?" + rowsQuery("mine/n1", "mine/n1/abc"), 400, "invalid"},
		{"a row without a section", pagesPath + "?" + rowsQuery("n1"), 400, "invalid"},
		{"four parts", pagesPath + "?" + rowsQuery("mine/n1/abc/def"), 400, "invalid"},
		{"an id that is no id", pagesPath + "?" + rowsQuery("mine/a b"), 400, "invalid"},
		{"an empty row", pagesPath + "?" + rowsQuery("mine/"), 400, "invalid"},
		{"a rev that is no rev", pagesPath + "?" + rowsQuery("mine/n1/a.b"), 400, "invalid"},
		{"an empty rev", pagesPath + "?" + rowsQuery("mine/n1/"), 400, "invalid"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := e.do(http.MethodGet, tt.path, nil, tok)
			require.Equal(t, tt.status, w.Code, w.Body.String())
			assert.Equal(t, tt.code, errOf(t, w).Error)
		})
	}
	assert.Zero(t, e.calls(), "none of them reached a module")
	assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, pagesPath+q, nil, "").Code)

	out := pagesOf(t, e.do(http.MethodGet, "/api/account/modules/mine/tab/pages"+q, nil, e.session(e.owner)))
	assert.Equal(t, "page", out.Pages[0].Status, "the owner reads it")
	many[20] = many[0] + "x"
	assert.Len(t, pagesOf(t, e.do(http.MethodGet, pagesPath+"?"+rowsQuery(many[1:]...), nil, tok)).Pages, 20)
}

// TestBatchPagesLimits: a batch takes one tab read whatever its rows, and one fan-out token per row; past the fan-out
// burst it is 429 with Retry-After, the module is not asked, and the tab read is given back.
func TestBatchPagesLimits(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.caller.pageFn = pageOfRow
	e.caller.doc = sampleDoc()
	tok := e.session(e.member)
	e.frozen = time.Unix(1_800_000_000, 0)
	rows := make([]string, 20)
	for i := range rows {
		rows[i] = fmt.Sprintf("mine/n%d", i)
	}
	batch := pagesPath + "?" + rowsQuery(rows...)

	for range 5 { // 5 tab reads, 100 fan-out tokens
		assert.Len(t, pagesOf(t, e.do(http.MethodGet, batch, nil, tok)).Pages, 20)
	}
	before := e.calls()
	w := e.do(http.MethodGet, batch, nil, tok)
	require.Equal(t, http.StatusTooManyRequests, w.Code, w.Body.String())
	assert.Equal(t, "rate_limited", errOf(t, w).Error)
	assert.Equal(t, "4", w.Header().Get("Retry-After"), "20 tokens at 300 a minute")
	assert.Equal(t, before, e.calls(), "the module is not asked")

	// 15 tab reads are left: the refused batch gave its read back.
	for i := range 15 {
		require.Equal(t, http.StatusOK, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok).Code, i)
	}
	assert.Equal(t, http.StatusTooManyRequests, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok).Code)

	// Another person has buckets of their own.
	assert.Len(t, pagesOf(t, e.do(http.MethodGet, batch, nil, e.session(e.owner))).Pages, 20)

	// The fan-out bucket refills: 20 tokens in 4 s, but the tab reads too need a token.
	e.frozen = e.frozen.Add(4 * time.Second)
	assert.Len(t, pagesOf(t, e.do(http.MethodGet, batch, nil, tok)).Pages, 20)
}

func TestBatchPagesInFlight(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	var now, peak atomic.Int32
	e.caller.pageFn = func(section, row string) (contract.TabPage, error) {
		n := now.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		now.Add(-1)
		return pageOfRow(section, row)
	}
	rows := make([]string, 20)
	for i := range rows {
		rows[i] = fmt.Sprintf("mine/n%d", i)
	}
	out := pagesOf(t, e.do(http.MethodGet, pagesPath+"?"+rowsQuery(rows...), nil, e.session(e.member)))
	for i, p := range out.Pages {
		assert.Equal(t, rows[i], p.Section+"/"+p.Row, "in the order asked")
		assert.Equal(t, "page", p.Status)
	}
	assert.LessOrEqual(t, peak.Load(), int32(4), "at most 4 page calls at a time")
	assert.Greater(t, peak.Load(), int32(1), "in parallel")
}

// A panic in reading one page is that entry's `internal`: the other pages come, and the hub goes on.
func TestBatchPagesPanic(t *testing.T) {
	e := newEnv(t)
	e.module("notes", core.Visibility{All: true}, notesTab)
	e.enable("notes")
	e.caller.pageFn = func(section, row string) (contract.TabPage, error) {
		if row == "boom" {
			panic("a bug in reading a page")
		}
		return pageOfRow(section, row)
	}
	out := pagesOf(t, e.do(http.MethodGet, pagesPath+"?"+rowsQuery("mine/n1", "mine/boom", "mine/n2"), nil,
		e.session(e.member)))
	require.Len(t, out.Pages, 3)
	assert.Equal(t, "page", out.Pages[0].Status)
	assert.Equal(t, "error", out.Pages[1].Status)
	assert.Equal(t, "internal", out.Pages[1].Error)
	assert.Empty(t, out.Pages[1].Page)
	assert.Equal(t, "page", out.Pages[2].Status)
}

type answerOut struct {
	Document    *contract.TabDocument `json:"document"`
	DocumentRev string                `json:"document_rev"`
	Toast       string                `json:"toast"`
	Page        json.RawMessage       `json:"page"`
	PageRev     string                `json:"page_rev"`
	PageGone    bool                  `json:"page_gone"`
}

func answerOf(t *testing.T, w *httptest.ResponseRecorder) answerOut {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var out answerOut
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}

func TestPageInTheAnswer(t *testing.T) {
	e := newEnv(t)
	e.formsModule("notes", core.Visibility{All: true})
	e.enable("notes")
	doc := sampleDoc()
	e.caller.doc = doc
	e.caller.result = contract.TabActionResult{Toast: "Done", Document: &doc}
	e.caller.pageFn = pageOfRow
	tok := e.session(e.member)
	const action = "/api/account/modules/notes/tab/action"
	const form = "/api/account/modules/notes/forms/new_note"
	tab := e.do(http.MethodGet, "/api/account/modules/notes/tab?lang=de", nil, tok)
	single := e.do(http.MethodGet, pagePath+"?section=mine&row=n1&lang=de", nil, tok)

	post := func(path string, row string) answerOut {
		var body any = map[string]string{"section": "mine", "row": row, "action": "done"}
		if path == form {
			body = map[string]any{"values": map[string]string{"text": "x"}, "section": "mine", "row": row,
				"action": "edit"}
		}
		return answerOf(t, e.do(http.MethodPost, path+"?lang=de&page=1", body, tok))
	}
	for _, path := range []string{action, form} {
		t.Run(path, func(t *testing.T) {
			e.caller.pages = nil
			out := post(path, "n1")
			assert.Equal(t, rev(t, tab), out.DocumentRev, "the rev GET .../tab gives")
			assert.Equal(t, single.Body.String(), string(out.Page), "the bytes of GET .../tab/page")
			assert.Equal(t, rev(t, single), out.PageRev)
			assert.False(t, out.PageGone)
			assert.Equal(t, "Done", out.Toast)
			require.Len(t, e.caller.pages, 1)
			assert.Equal(t, e.member.ID, e.caller.pages[0].viewer.Person.ID)
			assert.Positive(t, e.caller.pageWithin, "a slow page does not hold the answer")
			assert.LessOrEqual(t, e.caller.pageWithin, 3*time.Second)

			out = post(path, "gone1")
			assert.True(t, out.PageGone)
			assert.Empty(t, out.Page)
			assert.NotEmpty(t, out.DocumentRev)

			out = post(path, "down1")
			assert.False(t, out.PageGone, "a failed read leaves the page out")
			assert.Empty(t, out.Page)
			assert.Empty(t, out.PageRev)
			assert.Equal(t, "Done", out.Toast)
		})
	}

	e.caller.pages = nil
	for _, q := range []string{"?lang=de", "?page=true", "?page=0"} {
		out := answerOf(t, e.do(http.MethodPost, action+q, map[string]string{"section": "mine", "row": "n1",
			"action": "done"}, tok))
		assert.Empty(t, out.Page, q)
	}
	out := answerOf(t, e.do(http.MethodPost, action+"?page=1", map[string]string{"section": "", "row": "",
		"action": "done"}, tok))
	assert.Empty(t, out.Page, "a document action has no page")
	assert.Empty(t, e.caller.pages, "no page asked without page=1 and a row")

	// The page of an answer takes no tab read.
	e.frozen = time.Unix(1_800_000_000, 0)
	for range 20 {
		_ = e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok)
	}
	require.Equal(t, http.StatusTooManyRequests, e.do(http.MethodGet, "/api/account/modules/notes/tab", nil, tok).Code)
	assert.NotEmpty(t, post(action, "n1").Page)

	// A refusal reads no page.
	e.caller.pages = nil
	e.caller.actErr = &gateway.TabRefusal{Message: "No."}
	w := e.do(http.MethodPost, action+"?page=1", map[string]string{"section": "mine", "row": "n1", "action": "done"}, tok)
	assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
	assert.Empty(t, e.caller.pages)
}
