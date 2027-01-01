package conformance

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

const goodTabJSON = `{"version":1,"sections":[{"id":"s","rows":[{"id":"r","title":"A note",
"actions":[{"id":"delete","title":"Delete","style":"destructive","confirm":"Sure?"}]}]}]}`

const goodPageTabJSON = `{"version":1,"sections":[{"id":"s","rows":[{"id":"r","title":"A note","page":true}]}]}`

// notifyTabFaults break one rule of the outbox, the result or the tab each.
type notifyTabFaults struct {
	outboxUnsigned    bool   // GET /hub/v1/outbox takes any request
	outboxAnyScope    bool   // ... takes any scope (status, here)
	outboxBody        string // overrides the answer of GET /hub/v1/outbox
	ackStatus         int    // overrides the 204 of ack
	resultUnsigned    bool
	resultStatus      int // overrides the 204 of result
	tabUnsigned       bool
	tabAnyScope       bool
	tabBody           string // overrides the document
	tabStatus         int
	tabNotJSONContent bool
	pages             bool   // the tab has a row with a page
	pageBody          string // overrides the page; setting any page fault serves GET /hub/v1/tab/page
	pageUnsigned      bool
	pageAnyScope      bool
	pageNoGone        bool   // answers every row, even one it does not have
	exportUnsigned    bool   // POST /hub/v1/tab/export takes any request
	exportStatus      int    // overrides the 404 of an export of an unknown action
	exportBody        string // overrides its {"error","message"}
	// tabTicks and pageTicks make the document (the page) differ on the first that many reads that pass the guard,
	// then stay: 1 is a relative time that ticks over once, a large number a fresh token on every read.
	tabTicks, pageTicks int
	reads               *atomic.Int32 // counts the reads of the tab and the page that pass the guard
}

// tick is body with a counter in it while the read is one of the first ticks.
func (n notifyTabFaults) tick(body string, ticks int) string {
	if n.reads == nil || ticks == 0 {
		return body
	}
	if i := int(n.reads.Add(1)); i <= ticks {
		return strings.Replace(body, `"A note"`, `"A note `+strconv.Itoa(i)+`"`, 1)
	}
	return body
}

// pageOn reports whether the module serves a page: the tab document then has a row with page: true.
func (n notifyTabFaults) pageOn() bool {
	return n.pageBody != "" || n.pageUnsigned || n.pageAnyScope || n.pageNoGone || n.pages
}

func notifyTabModule(n notifyTabFaults) faults {
	return faults{extra: func(mux *http.ServeMux, guard func(string, http.Handler) http.Handler) {
		status := func(w http.ResponseWriter, code int) { w.WriteHeader(code) }
		pick := func(code, def int) int {
			if code != 0 {
				return code
			}
			return def
		}
		maybe := func(scope string, off bool, h http.Handler) http.Handler {
			if off {
				return h
			}
			return guard(scope, h)
		}
		// A module with a weaker check than the contract: any scope at all.
		anyScope := func(h http.Handler, scopes ...string) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for _, s := range scopes {
					rec := &probe{ResponseWriter: w}
					guard(s, h).ServeHTTP(rec, r.Clone(r.Context()))
					if rec.code != http.StatusUnauthorized {
						return
					}
				}
				status(w, http.StatusUnauthorized)
			})
		}
		outbox := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			body := `{"items":[{"id":"n-1","acc":"acc_1","person":"per_1","kind":"alert","title":"Hi","created_at":"2026-12-01T10:00:00Z"}]}`
			if n.outboxBody != "" {
				body = n.outboxBody
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		})
		switch {
		case n.outboxAnyScope:
			mux.Handle("GET "+contract.PathOutbox, anyScope(outbox, contract.ScopeOutbox, contract.ScopeStatus))
		default:
			mux.Handle("GET "+contract.PathOutbox, maybe(contract.ScopeOutbox, n.outboxUnsigned, outbox))
		}
		mux.Handle("POST "+contract.PathOutboxAck, guard(contract.ScopeOutbox, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var ack contract.OutboxAck
			if json.NewDecoder(r.Body).Decode(&ack) != nil {
				status(w, http.StatusBadRequest)
				return
			}
			status(w, pick(n.ackStatus, http.StatusNoContent))
		})))
		mux.Handle("POST "+contract.PathNotifyResult, maybe(contract.ScopeNotify, n.resultUnsigned, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			status(w, pick(n.resultStatus, http.StatusNoContent))
		})))
		tab := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if !n.tabNotJSONContent {
				w.Header().Set("Content-Type", "application/json")
			}
			w.WriteHeader(pick(n.tabStatus, http.StatusOK))
			body := goodTabJSON
			if n.pageOn() {
				body = goodPageTabJSON
			}
			if n.tabBody != "" {
				body = n.tabBody
			}
			_, _ = io.WriteString(w, n.tick(body, n.tabTicks))
		})
		if n.pageOn() {
			page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Query().Get("row") != "r" && !n.pageNoGone {
					w.WriteHeader(http.StatusNotFound)
					_, _ = io.WriteString(w, `{"error":"gone","message":"The row is gone"}`)
					return
				}
				body := `{"version":1,"title":"A note","blocks":[{"type":"text","text":"Hello"}]}`
				if n.pageBody != "" {
					body = n.pageBody
				}
				_, _ = io.WriteString(w, n.tick(body, n.pageTicks))
			})
			if n.pageAnyScope {
				mux.Handle("GET "+contract.PathTabPage, anyScope(page, contract.ScopeTab, contract.ScopeStatus))
			} else {
				mux.Handle("GET "+contract.PathTabPage, maybe(contract.ScopeTab, n.pageUnsigned, page))
			}
		}
		if n.tabAnyScope {
			mux.Handle("GET "+contract.PathTab, anyScope(tab, contract.ScopeTab, contract.ScopeStatus))
		} else {
			mux.Handle("GET "+contract.PathTab, maybe(contract.ScopeTab, n.tabUnsigned, tab))
		}
		export := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req contract.TabExportRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Export == "" {
				status(w, http.StatusBadRequest)
				return
			}
			body := `{"error":"gone","message":"That action is gone."}`
			if n.exportBody != "" {
				body = n.exportBody
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(pick(n.exportStatus, http.StatusNotFound))
			_, _ = io.WriteString(w, body)
		})
		mux.Handle("POST "+contract.PathTabExport, maybe(contract.ScopeTab, n.exportUnsigned, export))
	}}
}

// probe records the status a handler wrote, and drops everything it wrote while the status is 401.
type probe struct {
	http.ResponseWriter
	code int
}

func (p *probe) WriteHeader(code int) {
	p.code = code
	if code != http.StatusUnauthorized {
		p.ResponseWriter.WriteHeader(code)
	}
}

func (p *probe) Write(b []byte) (int, error) {
	if p.code == 0 {
		p.WriteHeader(http.StatusOK)
	}
	if p.code == http.StatusUnauthorized {
		return len(b), nil
	}
	return p.ResponseWriter.Write(b)
}

func notifyTabManifest() contract.Manifest {
	m := manifest()
	m.Notify = []string{contract.NotifyAlert}
	m.Tab = &contract.Tab{Title: map[string]string{"en": "Notes"}, Icon: "list"}
	return m
}

func TestRunNotifyAndTab(t *testing.T) {
	r := runWith(t, notifyTabModule(notifyTabFaults{}), notifyTabManifest())
	assert.True(t, r.OK(), r.String())
	assert.Len(t, r.Checks, 24+7+4)
	for _, name := range []string{"refuse: unsigned outbox", "refuse: wrong scope on outbox", "refuse: outbox with a person",
		"outbox: get", "outbox: ack", "refuse: unsigned result", "notify: result",
		"refuse: unsigned tab", "refuse: wrong scope on tab", "tab: get", "tab: two reads, same bytes"} {
		assert.Contains(t, r.String(), "PASS "+name+"\n")
	}

	t.Run("only notify", func(t *testing.T) {
		m := notifyTabManifest()
		m.Tab = nil
		r := runWith(t, notifyTabModule(notifyTabFaults{}), m)
		assert.True(t, r.OK(), r.String())
		assert.Len(t, r.Checks, 24+7)
		assert.NotContains(t, r.String(), "tab")
	})
	t.Run("only tab", func(t *testing.T) {
		m := notifyTabManifest()
		m.Notify = nil
		r := runWith(t, notifyTabModule(notifyTabFaults{}), m)
		assert.True(t, r.OK(), r.String())
		assert.Len(t, r.Checks, 24+4)
		assert.NotContains(t, r.String(), "outbox")
	})
}

func TestRunCatchesNotifyAndTab(t *testing.T) {
	item := func(extra string) string {
		return `{"items":[{"id":"n-1","acc":"a","person":"p","kind":"alert","title":"Hi","created_at":"2026-12-01T10:00:00Z"` + extra + `}]}`
	}
	tests := []struct {
		name string
		f    notifyTabFaults
		want []string
	}{
		{"outbox unsigned", notifyTabFaults{outboxUnsigned: true}, []string{
			"refuse: unsigned outbox", "refuse: wrong scope on outbox", "refuse: outbox with a person"}},
		{"outbox takes another scope", notifyTabFaults{outboxAnyScope: true}, []string{"refuse: wrong scope on outbox"}},
		{"outbox is not JSON", notifyTabFaults{outboxBody: `nope`}, []string{"outbox: get"}},
		{"outbox item without a title", notifyTabFaults{outboxBody: item(`,"title":""`)}, []string{"outbox: get"}},
		{"outbox item of another kind", notifyTabFaults{outboxBody: item(`,"kind":"call"`)}, []string{"outbox: get"}},
		{"outbox item with a bad id", notifyTabFaults{outboxBody: item(`,"id":"has space"`)}, []string{"outbox: get"}},
		{"outbox item with a bad time", notifyTabFaults{outboxBody: item(`,"created_at":"yesterday"`)}, []string{"outbox: get"}},
		{"outbox item with an http url", notifyTabFaults{outboxBody: item(`,"url":"http://example.com"`)}, []string{"outbox: get"}},
		{"outbox item with a ring on an alert", notifyTabFaults{outboxBody: item(`,"ring_for":30`)}, []string{"outbox: get"}},
		{"outbox item with a long body", notifyTabFaults{outboxBody: item(`,"body":"` + strings.Repeat("x", 501) + `"`)}, []string{"outbox: get"}},
		{"outbox not oldest first", notifyTabFaults{outboxBody: `{"items":[
			{"id":"a","acc":"a","person":"p","kind":"alert","title":"t","created_at":"2026-12-01T10:00:02Z"},
			{"id":"b","acc":"a","person":"p","kind":"alert","title":"t","created_at":"2026-12-01T10:00:01Z"}]}`}, []string{"outbox: get"}},
		{"ack answers 200", notifyTabFaults{ackStatus: http.StatusOK}, []string{"outbox: ack"}},
		{"ack answers 404", notifyTabFaults{ackStatus: http.StatusNotFound}, []string{"outbox: ack"}},
		{"result unsigned", notifyTabFaults{resultUnsigned: true}, []string{"refuse: unsigned result"}},
		{"result 404 for an unknown id", notifyTabFaults{resultStatus: http.StatusNotFound}, []string{"notify: result"}},
		{"tab unsigned", notifyTabFaults{tabUnsigned: true}, []string{"refuse: unsigned tab", "refuse: wrong scope on tab"}},
		{"tab takes another scope", notifyTabFaults{tabAnyScope: true}, []string{"refuse: wrong scope on tab"}},
		{"tab answers 500", notifyTabFaults{tabStatus: http.StatusInternalServerError}, []string{"tab: get"}},
		{"tab is not JSON content", notifyTabFaults{tabNotJSONContent: true}, []string{"tab: get"}},
		{"tab breaks a rule", notifyTabFaults{tabBody: `{"version":2}`}, []string{"tab: get"}},
		{"tab is not a document", notifyTabFaults{tabBody: `[1]`}, []string{"tab: get"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, notifyTabModule(tt.f), notifyTabManifest())
			assert.False(t, r.OK())
			assert.Equal(t, tt.want, failed(r), r.String())
		})
	}
}

func TestRunTabPage(t *testing.T) {
	r := runWith(t, notifyTabModule(notifyTabFaults{pages: true}), notifyTabManifest())
	assert.True(t, r.OK(), r.String())
	assert.Len(t, r.Checks, 24+7+4+5)
	for _, name := range []string{"refuse: unsigned tab page", "refuse: wrong scope on tab page", "tab: page",
		"tab: page, two reads, same bytes", "tab: page of an unknown row"} {
		assert.Contains(t, r.String(), "PASS "+name+"\n")
	}

	tests := []struct {
		name string
		f    notifyTabFaults
		want []string
	}{
		{"page unsigned", notifyTabFaults{pageUnsigned: true}, []string{"refuse: unsigned tab page", "refuse: wrong scope on tab page"}},
		{"page takes another scope", notifyTabFaults{pageAnyScope: true}, []string{"refuse: wrong scope on tab page"}},
		{"page breaks a rule", notifyTabFaults{pageBody: `{"version":1}`}, []string{"tab: page"}},
		{"page names a form it lacks", notifyTabFaults{pageBody: `{"version":1,"title":"x","edit":{"id":"e","title":"Edit","form":"ghost"}}`},
			[]string{"tab: page"}},
		{"unknown row is answered", notifyTabFaults{pageNoGone: true}, []string{"tab: page of an unknown row"}},
		{"page differs on every read", notifyTabFaults{pages: true, pageTicks: 1000, reads: &atomic.Int32{}},
			[]string{"tab: page, two reads, same bytes"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, notifyTabModule(tt.f), notifyTabManifest())
			assert.Equal(t, tt.want, failed(r), r.String())
		})
	}
}

// TestRunTabTwoReads: a document that differs on every read fails "two reads, same bytes"; one that ticks over once
// between the first two reads (a relative time at a minute boundary) passes.
func TestRunTabTwoReads(t *testing.T) {
	r := runWith(t, notifyTabModule(notifyTabFaults{tabTicks: 1000, reads: &atomic.Int32{}}), notifyTabManifest())
	assert.Equal(t, []string{"tab: two reads, same bytes"}, failed(r), r.String())
	assert.Contains(t, r.String(), "three reads in a row of the tab document answered different bytes")
	assert.NotContains(t, r.String(), "A note 2", "the failure never quotes the content")

	r = runWith(t, notifyTabModule(notifyTabFaults{tabTicks: 1, reads: &atomic.Int32{}}), notifyTabManifest())
	assert.True(t, r.OK(), r.String())
	r = runWith(t, notifyTabModule(notifyTabFaults{pages: true, pageTicks: 1, reads: &atomic.Int32{}}),
		notifyTabManifest())
	assert.True(t, r.OK(), r.String())
}

// TestRunTabTitle: a document title that is not the tab's label is a warning that names the languages; the label's own
// word, or no title, is none.
func TestRunTabTitle(t *testing.T) {
	run := func(title string, labels map[string]string) string {
		m := notifyTabManifest()
		m.Tab.Title = labels
		r := runWith(t, notifyTabModule(notifyTabFaults{tabBody: `{"version":1,"title":"` + title + `","sections":[]}`}), m)
		assert.True(t, r.OK(), r.String())
		return r.String()
	}
	out := run("Notes", map[string]string{"en": "Notes", "de": "Notizen", "pl": "Notatki"})
	assert.Contains(t, out, "tab: title: the document's title is not the tab's label in de, pl,")
	assert.NotContains(t, run("Notes", map[string]string{"en": "Notes"}), "tab: title")
	assert.NotContains(t, run("", map[string]string{"en": "Notes", "de": "Notizen"}), "tab: title")
}

func TestRunNotifyTabAbsentWhenNotDeclared(t *testing.T) {
	// The routes are there, but a manifest without notify and tab never asks for them.
	r := runWith(t, notifyTabModule(notifyTabFaults{outboxUnsigned: true, tabUnsigned: true}), manifest())
	assert.True(t, r.OK(), r.String())
	assert.Len(t, r.Checks, 24)
}

func TestCheckItem(t *testing.T) {
	kinds := []string{contract.NotifyAlert, contract.NotifyCall}
	ok := contract.OutboxItem{ID: "a:1", Account: "acc", Person: "per", Kind: contract.NotifyCall, Title: "Wake up",
		RingFor: 30, CreatedAt: "2026-12-01T10:00:00+01:00", ExpiresAt: "2026-12-01T10:10:00Z", Speech: "It is time"}
	require.NoError(t, checkItem(ok, kinds))
	alert := contract.OutboxItem{ID: "a-2", Account: "acc", Person: "per", Kind: contract.NotifyAlert, Title: "Hi",
		URL: "https://example.com/x", Urgent: true, CreatedAt: "2026-12-01T10:00:00Z"}
	require.NoError(t, checkItem(alert, kinds))

	bad := []func(*contract.OutboxItem){
		func(i *contract.OutboxItem) { i.RingFor = 14 },
		func(i *contract.OutboxItem) { i.RingFor = 61 },
		func(i *contract.OutboxItem) { i.URL = "https://example.com" },
		func(i *contract.OutboxItem) { i.Urgent = true },
		func(i *contract.OutboxItem) { i.Title = strings.Repeat("é", 101) },
		func(i *contract.OutboxItem) { i.Speech = strings.Repeat("é", 501) },
		func(i *contract.OutboxItem) { i.Subtitle = strings.Repeat("é", 101) },
		func(i *contract.OutboxItem) { i.ID = "" },
		func(i *contract.OutboxItem) { i.Account = "" },
		func(i *contract.OutboxItem) { i.Person = "" },
		func(i *contract.OutboxItem) { i.ExpiresAt = "soon" },
		func(i *contract.OutboxItem) { i.Kind = "sms" },
	}
	for i, f := range bad {
		it := ok
		f(&it)
		assert.Error(t, checkItem(it, kinds), "call case %d", i)
	}
	long := alert
	long.URL = "https://example.com/" + strings.Repeat("a", contract.ItemMaxURLBytes)
	assert.Error(t, checkItem(long, kinds))
	callKindMissing := ok
	assert.Error(t, checkItem(callKindMissing, []string{contract.NotifyAlert}), "a kind the manifest does not declare")
}

func TestCheckConfirmItem(t *testing.T) {
	kinds := []string{contract.NotifyAlert, contract.NotifyConfirm}
	ok := contract.OutboxItem{ID: "c:1", Account: "acc", Person: "per", Kind: contract.NotifyConfirm, Title: "Send it?",
		Lines: []string{"To: Bella"}, Code: "AB12", Requires: contract.RequiresAny, CreatedAt: "2026-12-01T10:00:00Z",
		ExpiresAt: "2026-12-01T10:05:00Z"}
	require.NoError(t, checkItem(ok, kinds))
	assert.Error(t, checkItem(ok, []string{contract.NotifyAlert}), "a kind the manifest does not declare")
	for name, f := range map[string]func(*contract.OutboxItem){
		"no code":         func(i *contract.OutboxItem) { i.Code = "" },
		"no expiry":       func(i *contract.OutboxItem) { i.ExpiresAt = "" },
		"a body":          func(i *contract.OutboxItem) { i.Body = "text" },
		"a newline":       func(i *contract.OutboxItem) { i.Lines = []string{"a\nb"} },
		"an empty bundle": func(i *contract.OutboxItem) { i.Bundle = &contract.ConfirmBundle{} },
		"no require":      func(i *contract.OutboxItem) { i.Requires = "" },
	} {
		it := ok
		f(&it)
		assert.Error(t, checkItem(it, kinds), name)
	}
}

// TestRunConfirmOutbox: a module that declares confirm passes with a well-formed confirmation in its outbox, and fails
// "outbox: get" with one the hub would refuse.
func TestRunConfirmOutbox(t *testing.T) {
	m := notifyTabManifest()
	m.Notify = []string{contract.NotifyAlert, contract.NotifyConfirm}
	confirmItem := func(extra string) string {
		return `{"items":[{"id":"c-1","acc":"a","person":"p","kind":"confirm","title":"Send it?","lines":["To: Bella"],` +
			`"code":"4821","requires":"any","created_at":"2026-12-01T10:00:00Z","expires_at":"2026-12-01T10:02:00Z"` +
			extra + `}]}`
	}
	r := runWith(t, notifyTabModule(notifyTabFaults{outboxBody: confirmItem("")}), m)
	assert.True(t, r.OK(), r.String())
	// A trust confirmation (pair a receiver): requires device, no bundle.
	const identity = "BC_fj_Vw26lRt2GoZc42Gx-uy9jDsvO5vmw_naRLPcz8xFHuIWz1u31aXSkd140KBAmgJ5vkG8TQKW8QoVDuFq0"
	trust := func(id, name, key string) string {
		return `,"trust":{"id":"` + id + `","name":"` + name + `","identity":"` + key + `"}`
	}
	r = runWith(t, notifyTabModule(notifyTabFaults{outboxBody: confirmItem(`,"requires":"device"` +
		trust("rcv_1", "macbook-pro", identity))}), m)
	assert.True(t, r.OK(), r.String())
	for name, extra := range map[string]string{
		"trust with requires any":      trust("rcv_1", "macbook-pro", identity),
		"trust with a bundle":          `,"requires":"device","bundle":{"form":"add","value":"dsealed.v2.x.y.z","show":5}` + trust("rcv_1", "macbook-pro", identity),
		"trust with a bad id":          `,"requires":"device"` + trust("rcv 1", "macbook-pro", identity),
		"trust without a name":         `,"requires":"device"` + trust("rcv_1", "", identity),
		"trust with no key":            `,"requires":"device"` + trust("rcv_1", "macbook-pro", "AAAA"),
		"without a code":               `,"code":""`,
		"with a body":                  `,"body":"text"`,
		"with a line break":            `,"lines":["a\nb"]`,
		"with a bidi control":          `,"title":"Send \u202eit?"`,
		"living longer than 15 min":    `,"expires_at":"2026-12-01T10:16:00Z"`,
		"created in the future":        `,"created_at":"2099-01-01T10:00:00Z","expires_at":"2099-01-01T10:02:00Z"`,
		"with a bundle but any":        `,"bundle":{"form":"add","value":"dsealed.v2.x.y.z","show":5}`,
		"without requires":             `,"requires":""`,
		"of a kind it did not declare": `,"kind":"call","ring_for":5`,
	} {
		r := runWith(t, notifyTabModule(notifyTabFaults{outboxBody: confirmItem(extra)}), m)
		assert.False(t, r.OK(), name)
		assert.Equal(t, []string{"outbox: get"}, failed(r), "%s: %s", name, r.String())
	}
}

// TestRunWarnsOfDocumentActionsWithoutIcons: a document action without an icon is a warning, never a failure.
func TestRunWarnsOfDocumentActionsWithoutIcons(t *testing.T) {
	doc := `{"version":1,"sections":[],"actions":[{"id":"add","title":"Add"},{"id":"more","title":"More"}]}`
	r := runWith(t, notifyTabModule(notifyTabFaults{tabBody: doc}), notifyTabManifest())
	assert.True(t, r.OK(), r.String())
	assert.Empty(t, failed(r))
	assert.Contains(t, r.String(), `WARN tab: document action icons: the document action(s) "add", "more" have no icon`)
	assert.Contains(t, r.String(), ", 1 warnings\n")
	var warn Check
	for _, c := range r.Checks {
		if c.Warn {
			warn = c
		}
	}
	assert.Equal(t, "tab: document action icons", warn.Name)
	assert.True(t, warn.OK)

	r = runWith(t, notifyTabModule(notifyTabFaults{tabBody: `{"version":1,"sections":[],"actions":[{"id":"add",` +
		`"title":"Add","icon":"plus"}]}`}), notifyTabManifest())
	assert.True(t, r.OK(), r.String())
	assert.NotContains(t, r.String(), "WARN")
	assert.NotContains(t, r.String(), "warnings")
}

// TestRunWarnsOfAnAttentionWithoutSubtitle: an attention card without a subtitle is a warning (whose words?), never a
// failure; one with a subtitle passes quietly.
func TestRunWarnsOfAnAttentionWithoutSubtitle(t *testing.T) {
	doc := `{"version":1,"sections":[],"attention":{"title":"Solve the captcha","action":` +
		`{"id":"screen","title":"Open","live":"l-0123456789abcdef"}}}`
	r := runWith(t, notifyTabModule(notifyTabFaults{tabBody: doc}), notifyTabManifest())
	assert.True(t, r.OK(), r.String())
	assert.Contains(t, r.String(), "WARN tab: attention words: the attention card has no subtitle")

	doc = strings.Replace(doc, `"title":"Solve the captcha"`, `"title":"Solve the captcha","subtitle":"Your assistant's request"`, 1)
	r = runWith(t, notifyTabModule(notifyTabFaults{tabBody: doc}), notifyTabManifest())
	assert.True(t, r.OK(), r.String())
	assert.NotContains(t, r.String(), "WARN")
}

// exportManifest is notifyTabManifest with a form sealed to the device and an export of it.
func exportManifest() contract.Manifest {
	m := notifyTabManifest()
	l := map[string]string{"en": "x"}
	m.Forms = map[string]contract.Form{"add": {Title: l, Fields: []contract.SetupField{
		{Key: "site", Label: l, Type: contract.FieldText},
		{Key: "login", Label: l, Type: contract.FieldSealed, Seal: contract.SealDevice},
		{Key: "password", Label: l, Type: contract.FieldSealed, Seal: contract.SealDevice, Autocomplete: "new-password"},
	}}}
	m.Exports = map[string]contract.Export{"login": {Kind: contract.ExportPassword, Forms: []string{"add"}, URL: "site",
		Username: "login", Password: "password"}}
	return m
}

// TestRunTabExport: a module with exports must refuse an export of an action it does not have with a 4xx and a
// message, and its identity refusals; its tab may name only declared exports.
func TestRunTabExport(t *testing.T) {
	names := []string{"refuse: unsigned tab export", "refuse: wrong scope on tab export", "tab: export of an unknown action"}
	r := runWith(t, notifyTabModule(notifyTabFaults{}), exportManifest())
	for _, name := range names {
		assert.Contains(t, r.String(), "PASS "+name+"\n")
	}
	assert.Empty(t, tabFailed(r), r.String())
	r = runWith(t, notifyTabModule(notifyTabFaults{}), notifyTabManifest())
	assert.NotContains(t, r.String(), "export", "no exports: not asked")

	tests := []struct {
		name string
		f    notifyTabFaults
		want []string
	}{
		{"export unsigned", notifyTabFaults{exportUnsigned: true}, []string{"refuse: unsigned tab export",
			"refuse: wrong scope on tab export"}},
		{"an unknown action exported", notifyTabFaults{exportStatus: http.StatusOK, exportBody: `{"items":[]}`},
			[]string{"tab: export of an unknown action"}},
		{"a refusal without a message", notifyTabFaults{exportStatus: http.StatusBadRequest, exportBody: `{"error":"x"}`},
			[]string{"tab: export of an unknown action"}},
		{"a refusal that is a 500", notifyTabFaults{exportStatus: http.StatusInternalServerError},
			[]string{"tab: export of an unknown action"}},
		{"a tab naming an export it lacks", notifyTabFaults{tabBody: `{"version":1,"sections":[],"actions":[` +
			`{"id":"export","title":"Move","icon":"share","export":"cards"}]}`}, []string{"tab: get"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runWith(t, notifyTabModule(tt.f), exportManifest())
			assert.Equal(t, tt.want, tabFailed(r), r.String())
		})
	}
}

// TestRunMintOutbox: a mint in the outbox must make a bundle of one of the manifest's forms (confirm.CheckMintForms).
func TestRunMintOutbox(t *testing.T) {
	m := exportManifest()
	m.Notify = []string{contract.NotifyConfirm}
	mint := func(form, values string) string {
		return `{"items":[{"id":"c-1","acc":"a","person":"p","kind":"confirm","title":"Create a login?",` +
			`"code":"4821","requires":"device","created_at":"2026-12-01T10:00:00Z","expires_at":"2026-12-01T10:02:00Z",` +
			`"mint":{"form":"` + form + `","values":` + values + `,"generate":{"password":{"length":20,"symbols":"basic"}},` +
			`"bound":{"site":"https://example.com"}}}]}`
	}
	r := runWith(t, notifyTabModule(notifyTabFaults{outboxBody: mint("add", `{"login":"alice@example.com"}`)}), m)
	assert.NotContains(t, failed(r), "outbox: get", r.String())
	for name, body := range map[string]string{
		"an unknown form":   mint("edit", `{"login":"alice@example.com"}`),
		"a given password":  strings.Replace(mint("add", `{"password":"hunter2hunter2"}`), `"generate":{"password"`, `"generate":{"login"`, 1),
		"a bad mint":        mint("add", `{"login":""}`),
		"requires any mint": strings.Replace(mint("add", `{"login":"a"}`), `"requires":"device"`, `"requires":"any"`, 1),
	} {
		r := runWith(t, notifyTabModule(notifyTabFaults{outboxBody: body}), m)
		assert.Contains(t, failed(r), "outbox: get", "%s: %s", name, r.String())
	}
}

// tabFailed are the failed checks of the tab and its exports (the fixture serves no forms, so those fail anyway).
func tabFailed(r Report) []string {
	var out []string
	for _, name := range failed(r) {
		if strings.HasPrefix(name, "tab") || strings.Contains(name, "tab export") {
			out = append(out, name)
		}
	}
	return out
}
