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
// account, person, name and role, and lang in Accept-Language. The answer is checked with contract.ParseTabDocument;
// a module that is down, slow, answers anything but 200 or breaks a rule of the document is an *UpstreamError whose
// cause names the rule broken, never the content. Like the hub's other calls it does not check whether the module is
// on for the account; the tab route does.
func (c *Caller) Tab(ctx context.Context, m core.ModuleID, v core.Viewer, lang string) (contract.TabDocument, error) {
	who, err := viewerSubject(v)
	if err != nil {
		return contract.TabDocument{}, err
	}
	// Opening a tab, and its refresh, is frequent: Debug when it works.
	a, err := c.tabCall(ctx, zapcore.DebugLevel, m, who, http.MethodGet, contract.PathTab, nil, lang,
		contract.TabMaxDocumentBytes)
	if err != nil {
		return contract.TabDocument{}, err
	}
	if a.status != http.StatusOK {
		return contract.TabDocument{}, c.failTab(m, who, &UpstreamError{Module: m, Status: a.status})
	}
	doc, err := contract.ParseTabDocument(a.body)
	if err != nil {
		return contract.TabDocument{}, c.failTab(m, who, &UpstreamError{Module: m, Status: a.status, Err: err})
	}
	return doc, nil
}

// TabAction runs an action of a row of the viewer's tab: POST /hub/v1/tab/action with scope tab, and lang in
// Accept-Language like Tab (the toast and the new document come back in it). A 200 answer is
// checked with contract.ParseTabActionResult. A 4xx with a {"error","message"} body (not 401, which is the hub's own
// identity refused) is a *TabRefusal; anything else is an *UpstreamError, as for Tab.
func (c *Caller) TabAction(ctx context.Context, m core.ModuleID, v core.Viewer, lang string,
	req contract.TabActionRequest) (contract.TabActionResult, error) {
	who, err := viewerSubject(v)
	if err != nil {
		return contract.TabActionResult{}, err
	}
	body, err := json.Marshal(req)
	if err != nil {
		return contract.TabActionResult{}, fmt.Errorf("gateway: encode the tab action: %w", err)
	}
	a, err := c.tabCall(ctx, zapcore.InfoLevel, m, who, http.MethodPost, contract.PathTabAction, body, lang,
		contract.TabMaxDocumentBytes)
	if err != nil {
		return contract.TabActionResult{}, err
	}
	switch {
	case a.status == http.StatusOK:
		res, err := contract.ParseTabActionResult(a.body)
		if err != nil {
			return contract.TabActionResult{}, c.failTab(m, who, &UpstreamError{Module: m, Status: a.status, Err: err})
		}
		return res, nil
	case a.status >= 400 && a.status < 500 && a.status != http.StatusUnauthorized:
		var refusal struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(a.body, &refusal) == nil {
			if msg := contract.CleanTabText(refusal.Message); strings.TrimSpace(msg) != "" {
				msg = cutChars(msg, maxRefusalChars)
				return contract.TabActionResult{}, &TabRefusal{Module: m, Status: a.status, Message: msg}
			}
		}
		return contract.TabActionResult{}, c.failTab(m, who, &UpstreamError{Module: m, Status: a.status,
			Err: errors.New("a 4xx answer without a {\"error\",\"message\"} body")})
	}
	return contract.TabActionResult{}, c.failTab(m, who, &UpstreamError{Module: m, Status: a.status})
}

// failTab logs a failed tab call (the rule broken or the status, never the content) and returns err.
func (c *Caller) failTab(m core.ModuleID, who subject, err error) error {
	c.log.Warn("hub call failed", zap.String("module", string(m)), zap.String("account", string(who.account)),
		zap.String("person", string(who.person)), zap.String("scope", contract.ScopeTab), zap.Error(err))
	return err
}

type tabAnswer struct {
	status int
	body   []byte
}

// tabCall makes one signed request with scope tab to module m and reads the answer: at most limit bytes of a 200 (one
// more is left in for ParseTab* to refuse as too big), maxRefusalBytes of anything else. It fails (as an
// *UpstreamError) only when there is no usable answer; the caller judges the status.
func (c *Caller) tabCall(ctx context.Context, lvl zapcore.Level, m core.ModuleID, who subject, method, path string,
	body []byte, lang string, limit int64) (a tabAnswer, err error) {
	start := time.Now()
	defer func() {
		if err != nil {
			c.log.Warn("hub call failed", zap.String("module", string(m)), zap.String("account", string(who.account)),
				zap.String("person", string(who.person)), zap.String("scope", contract.ScopeTab),
				zap.String("method", method), zap.Duration("duration", time.Since(start)), zap.Error(err))
			return
		}
		c.log.Log(lvl, "hub call", zap.String("module", string(m)), zap.String("account", string(who.account)),
			zap.String("person", string(who.person)), zap.String("scope", contract.ScopeTab),
			zap.String("method", method), zap.Int("status", a.status), zap.Duration("duration", time.Since(start)))
	}()

	mod, _, err := c.modules.Get(ctx, m)
	if err != nil {
		return a, fmt.Errorf("module %s: %w", m, err)
	}
	if mod.State != core.ModuleRunning {
		return a, &UpstreamError{Module: m, Err: fmt.Errorf("the module is %s", mod.State)}
	}
	u, err := upstreamURL(mod, path, "")
	if err != nil {
		return a, &UpstreamError{Module: m, Err: err}
	}
	ctx, cancel := context.WithTimeout(ctx, c.opts.StatusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return a, fmt.Errorf("module %s: %w", m, err)
	}
	token, err := c.mint.token(who, mod.ID, contract.ClientHub, contract.ScopeTab, req, body)
	if err != nil {
		return a, fmt.Errorf("module %s: %w", m, err)
	}
	req.Header.Set("Accept", "application/json")
	if lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	if body != nil {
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
		readMax = limit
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
