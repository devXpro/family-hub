package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// maxRefusalBytes caps what the hub reads of a module's 4xx answer to a tab action.
const maxRefusalBytes = 16 << 10

// maxRefusalChars is the longest message of a module's refusal that the hub passes on.
const maxRefusalChars = 200

// TabRefusal is a module's refusal of a tab action: a 4xx with {"error","message"}. Message is plain text, cleaned of
// control characters and cut to maxRefusalChars; the module's own error code is not passed on.
type TabRefusal struct {
	Module  core.ModuleID
	Status  int
	Message string
}

func (e *TabRefusal) Error() string {
	return fmt.Sprintf("module %s: refused the tab action with status %d", e.Module, e.Status)
}

// Tab asks module m for the tab document of the viewer: GET /hub/v1/tab with scope tab, signed for the viewer's
// account, person, name and role, and lang in Accept-Language. The answer is checked with contract.ParseTabDocument,
// then contract.CheckTabForms against the manifest's forms; a module that is down, slow, answers anything but 200 or
// breaks a rule of the document is an *UpstreamError whose cause names the rule broken, never the content. Like the
// hub's other calls it does not check whether the module is on for the account; the tab route does.
func (c *Caller) Tab(ctx context.Context, m core.ModuleID, v core.Viewer, lang string) (contract.TabDocument, error) {
	who, err := viewerSubject(v)
	if err != nil {
		return contract.TabDocument{}, err
	}
	// Opening a tab, and its refresh, is frequent: Debug when it works.
	hc := hubCall{lvl: zapcore.DebugLevel, scope: contract.ScopeTab, method: http.MethodGet, path: contract.PathTab,
		lang: lang, limit: contract.TabMaxDocumentBytes}
	a, err := c.tabCall(ctx, m, who, hc)
	if err != nil {
		return contract.TabDocument{}, err
	}
	if a.status != http.StatusOK {
		return contract.TabDocument{}, c.failTab(m, who, hc.scope, &UpstreamError{Module: m, Status: a.status})
	}
	doc, err := contract.ParseTabDocument(a.body)
	if err == nil {
		err = contract.CheckTabForms(doc, a.forms)
	}
	if err != nil {
		return contract.TabDocument{}, c.failTab(m, who, hc.scope, &UpstreamError{Module: m, Status: a.status, Err: err})
	}
	return doc, nil
}

// ErrPageGone is what TabPage returns when the module answers 404 {"error":"gone"}: the row has no page for the person
// any more. It is no upstream failure; the tab route answers 404 gone.
var ErrPageGone = errors.New("gateway: the row's page is gone")

// TabPage asks module m for the page of a row of the viewer's tab: GET /hub/v1/tab/page?section=&row= with scope tab,
// like Tab (lang in Accept-Language). The ids must be contract.ValidTabID. The answer is checked with
// contract.ParseTabPage, then contract.CheckTabPageForms against the manifest's forms. A 404 with {"error":"gone"} is
// ErrPageGone; a module that is down, slow, answers anything else but 200 or breaks a rule of the page is an
// *UpstreamError whose cause names the rule broken, never the content.
func (c *Caller) TabPage(ctx context.Context, m core.ModuleID, v core.Viewer, lang, section, row string) (contract.TabPage,
	error) {
	who, err := viewerSubject(v)
	if err != nil {
		return contract.TabPage{}, err
	}
	if !contract.ValidTabID(section) || !contract.ValidTabID(row) {
		return contract.TabPage{}, errors.New("gateway: not the ids of a row")
	}
	// The ids match ^[A-Za-z0-9._:-]{1,128}$, so they need no escaping in a query.
	hc := hubCall{lvl: zapcore.DebugLevel, scope: contract.ScopeTab, method: http.MethodGet, path: contract.PathTabPage,
		query: "section=" + section + "&row=" + row, lang: lang, limit: contract.TabMaxDocumentBytes}
	a, err := c.tabCall(ctx, m, who, hc)
	if err != nil {
		return contract.TabPage{}, err
	}
	if a.status == http.StatusNotFound {
		var gone struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(a.body, &gone) == nil && gone.Error == "gone" {
			return contract.TabPage{}, ErrPageGone
		}
	}
	if a.status != http.StatusOK {
		return contract.TabPage{}, c.failTab(m, who, hc.scope, &UpstreamError{Module: m, Status: a.status})
	}
	page, err := contract.ParseTabPage(a.body)
	if err == nil {
		err = contract.CheckTabPageForms(page, a.forms)
	}
	if err != nil {
		return contract.TabPage{}, c.failTab(m, who, hc.scope, &UpstreamError{Module: m, Status: a.status, Err: err})
	}
	return page, nil
}

// TabAction runs an action of the viewer's tab, of a row or of the whole document (Section and Row empty): POST
// /hub/v1/tab/action with scope tab, and lang in Accept-Language like Tab (the toast and the new document come back
// in it). A request that is not contract.ValidTabActionRequest is refused before the module is asked. A 200 answer is
// checked with contract.ParseTabActionResult and its document with contract.CheckTabForms. A 4xx with a
// {"error","message"} body (not 401, which is the hub's own identity refused) is a *TabRefusal; anything else is an
// *UpstreamError, as for Tab.
func (c *Caller) TabAction(ctx context.Context, m core.ModuleID, v core.Viewer, lang string,
	req contract.TabActionRequest) (contract.TabActionResult, error) {
	who, err := viewerSubject(v)
	if err != nil {
		return contract.TabActionResult{}, err
	}
	if !contract.ValidTabActionRequest(req) {
		return contract.TabActionResult{}, errors.New("gateway: not the ids of a tab action")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return contract.TabActionResult{}, fmt.Errorf("gateway: encode the tab action: %w", err)
	}
	hc := hubCall{lvl: zapcore.InfoLevel, scope: contract.ScopeTab, method: http.MethodPost,
		path: contract.PathTabAction, body: body, lang: lang, limit: contract.TabMaxDocumentBytes}
	a, err := c.tabCall(ctx, m, who, hc)
	if err != nil {
		return contract.TabActionResult{}, err
	}
	switch {
	case a.status == http.StatusOK:
		return c.actionResult(m, who, hc.scope, a)
	case refusalStatus(a.status):
		var refusal struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(a.body, &refusal) == nil {
			if msg := contract.CleanTabText(refusal.Message); strings.TrimSpace(msg) != "" {
				msg = cutChars(msg, maxRefusalChars)
				return contract.TabActionResult{}, &TabRefusal{Module: m, Status: a.status, Message: msg}
			}
		}
		return contract.TabActionResult{}, c.failTab(m, who, hc.scope, &UpstreamError{Module: m, Status: a.status,
			Err: errors.New("a 4xx answer without a {\"error\",\"message\"} body")})
	}
	return contract.TabActionResult{}, c.failTab(m, who, hc.scope, &UpstreamError{Module: m, Status: a.status})
}

// actionResult checks the 200 answer of a tab action or a form: contract.ParseTabActionResult, and the forms its
// document names (contract.CheckTabForms).
func (c *Caller) actionResult(m core.ModuleID, who subject, scope string, a tabAnswer) (contract.TabActionResult,
	error) {
	res, err := contract.ParseTabActionResult(a.body)
	if err == nil && res.Document != nil {
		err = contract.CheckTabForms(*res.Document, a.forms)
	}
	if err != nil {
		return contract.TabActionResult{}, c.failTab(m, who, scope, &UpstreamError{Module: m, Status: a.status, Err: err})
	}
	return res, nil
}

// refusalStatus reports whether a module's answer with status is a refusal of the person's request: any 4xx but 401,
// which is the hub's own identity refused.
func refusalStatus(status int) bool {
	return status >= 400 && status < 500 && status != http.StatusUnauthorized
}

// failTab logs a failed tab or form call (the rule broken or the status, never the content) and returns err.
func (c *Caller) failTab(m core.ModuleID, who subject, scope string, err error) error {
	c.log.Warn("hub call failed", zap.String("module", string(m)), zap.String("account", string(who.account)),
		zap.String("person", string(who.person)), zap.String("scope", scope), zap.Error(err))
	return err
}

// hubCall is one call of the tab's or the forms' kind: its scope, method, path and raw query, body and language, the
// most bytes of a 200 it reads, and the level it is logged at when it works.
type hubCall struct {
	lvl                        zapcore.Level
	scope, method, path, query string
	body                       []byte
	lang                       string
	limit                      int64
}

type tabAnswer struct {
	status int
	body   []byte
	forms  map[string]contract.Form // the forms of the manifest the call was made with
}

// tabCall makes one signed request of hc's scope (tab or form) to module m and reads the answer: at most hc.limit
// bytes of a 200 (one more is left in for the parsers to refuse as too big), maxRefusalBytes of anything else. It
// fails (as an *UpstreamError) only when there is no usable answer; the caller judges the status.
func (c *Caller) tabCall(ctx context.Context, m core.ModuleID, who subject, hc hubCall) (a tabAnswer, err error) {
	start := time.Now()
	defer func() {
		if err != nil {
			c.log.Warn("hub call failed", zap.String("module", string(m)), zap.String("account", string(who.account)),
				zap.String("person", string(who.person)), zap.String("scope", hc.scope),
				zap.String("method", hc.method), zap.Duration("duration", time.Since(start)), zap.Error(err))
			return
		}
		c.log.Log(hc.lvl, "hub call", zap.String("module", string(m)), zap.String("account", string(who.account)),
			zap.String("person", string(who.person)), zap.String("scope", hc.scope),
			zap.String("method", hc.method), zap.Int("status", a.status), zap.Duration("duration", time.Since(start)))
	}()

	mod, man, err := c.modules.Get(ctx, m)
	if err != nil {
		return a, fmt.Errorf("module %s: %w", m, err)
	}
	if mod.State != core.ModuleRunning {
		return a, &UpstreamError{Module: m, Err: fmt.Errorf("the module is %s", mod.State)}
	}
	a.forms = man.Forms
	u, err := upstreamURL(mod, hc.path, hc.query)
	if err != nil {
		return a, &UpstreamError{Module: m, Err: err}
	}
	ctx, cancel := context.WithTimeout(ctx, c.opts.StatusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, hc.method, u.String(), bytes.NewReader(hc.body))
	if err != nil {
		return a, fmt.Errorf("module %s: %w", m, err)
	}
	token, err := c.mint.token(who, mod.ID, contract.ClientHub, hc.scope, req, hc.body)
	if err != nil {
		return a, fmt.Errorf("module %s: %w", m, err)
	}
	req.Header.Set("Accept", "application/json")
	if hc.lang != "" {
		req.Header.Set("Accept-Language", hc.lang)
	}
	if hc.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	setHubHeaders(req, contract.IdentityHeader, token, core.NewID("req"))

	resp, err := c.client.client.Do(req)
	if err != nil {
		return a, &UpstreamError{Module: m, Err: err}
	}
	defer resp.Body.Close()
	readMax := int64(maxRefusalBytes)
	if resp.StatusCode == http.StatusOK {
		readMax = hc.limit
	}
	a.status = resp.StatusCode
	if a.body, err = io.ReadAll(io.LimitReader(resp.Body, readMax+1)); err != nil {
		return a, &UpstreamError{Module: m, Status: a.status, Err: fmt.Errorf("read the answer: %w", err)}
	}
	return a, nil
}

// cutChars cuts s to at most n characters, ending it with "…" when it had to cut.
func cutChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}
