package tabs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/pkg/contract"
)

// answerJSON is the 200 of a tab action and of a form submission (docs/CONTRACT.md, "The page in the answer"): the
// module's contract.TabActionResult as the hub passes it on, the rev of its document, and, when the request asked
// with page=1 and named a row, that row's page as GET .../tab/page would answer it right after (or page_gone).
type answerJSON struct {
	contract.TabActionResult
	// DocumentRev is the rev GET .../tab gives for Document's bytes, in the request's language; set with Document.
	DocumentRev string `json:"document_rev,omitempty"`
	// Page is the row's page, the bytes GET .../tab/page sends, and PageRev its rev.
	Page    json.RawMessage `json:"page,omitempty"`
	PageRev string          `json:"page_rev,omitempty"`
	// PageGone says the module answered the row is gone for the person.
	PageGone bool `json:"page_gone,omitempty"`
}

// answer writes the 200 of a tab action or a form submission of module m with result res: the people colours, the
// rev of the document, the page of section/row when the request says page=1 (withPage), and the confirmation
// (passConfirm, which may wait for it).
func (h *Handler) answer(c *gin.Context, m core.ModuleID, started time.Time, lang, section, row string,
	res contract.TabActionResult) {
	v := viewer(c)
	colors := h.colorsOf(c.Request.Context(), v.Account.ID)
	out := answerJSON{}
	if res.Document != nil {
		colors.document(res.Document)
		body, err := marshal(*res.Document)
		if err != nil {
			h.failCall(c, m, err)
			return
		}
		out.DocumentRev = h.rev(v, m, revTab, nil, lang, body)
	}
	if c.Query("page") == "1" && section != "" && row != "" {
		if !h.withPage(c, m, lang, section, row, colors, &out) {
			return
		}
	}
	h.passConfirm(c, m, v, started, &res)
	out.TabActionResult = res
	c.JSON(http.StatusOK, out)
}

// answerPageTimeout bounds the page read after an action or a form. What the person asked for is done by then, so its
// answer does not wait for a slow page: the app then reads the page itself.
const answerPageTimeout = 3 * time.Second

// withPage reads the page of section/row for the request's viewer after the module did what it was asked, into out:
// the page and its rev, or page_gone. It takes no tab read: it is part of a write, which the write limit counts. A
// failed read leaves both out (the app reads the page itself, as from an older hub) and is logged without the content.
// It reports false when the client went away and nothing is to be answered.
func (h *Handler) withPage(c *gin.Context, m core.ModuleID, lang, section, row string, colors *familyColors,
	out *answerJSON) bool {
	v := viewer(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), answerPageTimeout)
	defer cancel()
	page, err := h.Caller.TabPage(ctx, m, v, lang, section, row)
	switch {
	case errors.Is(err, gateway.ErrPageGone):
		out.PageGone = true
		return true
	case err != nil && httpx.ClientGone(c, h.log, err):
		return false
	case err != nil:
		h.log.Info("tabs: the page after an answer could not be read; left out", zap.String("module", string(m)),
			zap.Error(err))
		return true
	}
	colors.page(&page)
	body, err := marshal(page)
	if err != nil {
		h.log.Error("tabs: cannot encode a page", zap.String("module", string(m)), zap.Error(err))
		return true
	}
	out.Page, out.PageRev = body, h.rev(v, m, revPage, []string{section, row}, lang, body)
	return true
}
