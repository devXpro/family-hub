package tabs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The batch pages (docs/CONTRACT.md, "Batch pages"): GET /api/account/modules/{id}/tab/pages answers the pages of up
// to maxBatchPages rows of one module in one request, so an app can hold the pages of the rows it shows before the
// person taps one. The hub asks the module's own GET /hub/v1/tab/page for each row, with the viewer's identity, as the
// single route does: modules need nothing new.
const (
	// maxBatchPages is the most rows a batch names.
	maxBatchPages = 20
	// batchInFlight is the most page calls of one batch at a time.
	batchInFlight = 4
	// batchTimeout bounds the whole batch; the entries not done by then are errors.
	batchTimeout = 12 * time.Second
)

// Statuses of a batch entry.
const (
	pageStatusPage  = "page"
	pageStatusSame  = "same"
	pageStatusGone  = "gone"
	pageStatusError = "error"
)

// reRev is the shape of a rev a client sends back in a batch: opaque, but of the rev alphabet and bounded.
var reRev = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// pagesMessage is the 400 of a batch whose rows have the wrong shape.
const pagesMessage = "row must be given 1 to 20 times, each <section>/<row> or <section>/<row>/<rev> with ids of the " +
	"form [A-Za-z0-9._:-] (1 to 128 characters) and a rev of [A-Za-z0-9_-], and no row twice"

// pageEntry is one entry of the batch's answer.
type pageEntry struct {
	Section string          `json:"section"`
	Row     string          `json:"row"`
	Status  string          `json:"status"`
	Rev     string          `json:"rev,omitempty"`
	Page    json.RawMessage `json:"page,omitempty"`
	Error   string          `json:"error,omitempty"`
}

type pagesJSON struct {
	Pages []pageEntry `json:"pages"`
}

// pageAsk is a row a batch names, and the rev the client holds of its page ("" for none).
type pageAsk struct {
	section, row, rev string
}

// parsePageAsks reads the batch's row parameters, or reports false.
func parsePageAsks(rows []string) ([]pageAsk, bool) {
	if len(rows) == 0 || len(rows) > maxBatchPages {
		return nil, false
	}
	asks := make([]pageAsk, 0, len(rows))
	seen := make(map[[2]string]bool, len(rows))
	for _, r := range rows {
		parts := strings.Split(r, "/")
		if len(parts) < 2 || len(parts) > 3 || !contract.ValidTabID(parts[0]) || !contract.ValidTabID(parts[1]) {
			return nil, false
		}
		a := pageAsk{section: parts[0], row: parts[1]}
		if len(parts) == 3 {
			if !reRev.MatchString(parts[2]) {
				return nil, false
			}
			a.rev = parts[2]
		}
		key := [2]string{a.section, a.row}
		if seen[key] {
			return nil, false
		}
		seen[key] = true
		asks = append(asks, a)
	}
	return asks, true
}

// getPages is GET /api/account/modules/{id}/tab/pages?lang=<tag>&row=<section>/<row>[/<rev>]…: the pages of up to 20
// rows of the viewer's tab, in the order asked, each "page" (with its rev, the bytes and the rev GET .../tab/page
// gives), "same" (the rev asked is the page's), "gone" or "error". The checks of the single route run once (session,
// per-person access, a tab, the switch); the batch takes one tab read, and one token of the fan-out limit per row
// (both or none: 429 rate_limited with Retry-After, and the module is not asked).
func (h *Handler) getPages(c *gin.Context) {
	m, _, ok := h.tabModule(c)
	if !ok {
		return
	}
	asks, ok := parsePageAsks(c.QueryArray("row"))
	if !ok {
		fail(c, http.StatusBadRequest, codeInvalid, pagesMessage)
		return
	}
	if !h.admitRead(c) {
		return
	}
	v := viewer(c)
	if ok, wait := h.fan.takeN(v.Person.ID, h.now(), float64(len(asks))); !ok {
		h.reads.giveBack(v.Person.ID)
		failLimited(c, wait)
		return
	}
	lang := langOf(c.Query("lang"))
	pages, errs := h.fetchPages(c.Request.Context(), m, v, lang, asks)
	if errors.Is(c.Request.Context().Err(), context.Canceled) {
		c.AbortWithStatus(httpx.StatusClientClosed) // the client went away: nobody reads the answer
		return
	}
	colors := h.colorsOf(c.Request.Context(), v.Account.ID)
	out := pagesJSON{Pages: make([]pageEntry, len(asks))}
	for i, a := range asks {
		e := pageEntry{Section: a.section, Row: a.row}
		switch err := errs[i]; {
		case errors.Is(err, gateway.ErrPageGone):
			e.Status = pageStatusGone
		case err != nil:
			e.Status, e.Error = pageStatusError, h.entryError(m, err)
		default:
			colors.page(&pages[i])
			body, merr := marshal(pages[i])
			if merr != nil {
				e.Status, e.Error = pageStatusError, h.entryError(m, merr)
				break
			}
			e.Rev = h.rev(v, m, revPage, []string{a.section, a.row}, lang, body)
			if a.rev != "" && a.rev == e.Rev {
				e.Status = pageStatusSame
			} else {
				e.Status, e.Page = pageStatusPage, body
			}
		}
		out.Pages[i] = e
	}
	c.JSON(http.StatusOK, out)
}

// errPagePanic is a page read of a batch that panicked, already logged.
var errPagePanic = errors.New("tabs: a panic in reading a page")

// fetchPages asks module m for the page of every row of asks, batchInFlight at a time, within batchTimeout. A panic in
// one of the reads is that entry's error: the recovery of the request's own goroutine does not reach these, and an
// unrecovered panic would end the hub.
func (h *Handler) fetchPages(ctx context.Context, m core.ModuleID, v core.Viewer, lang string, asks []pageAsk) (
	[]contract.TabPage, []error) {
	ctx, cancel := context.WithTimeout(ctx, batchTimeout)
	defer cancel()
	pages, errs := make([]contract.TabPage, len(asks)), make([]error, len(asks))
	slots := make(chan struct{}, batchInFlight)
	var wg sync.WaitGroup
	for i, a := range asks {
		wg.Go(func() {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				errs[i] = ctx.Err()
				return
			}
			defer func() { <-slots }()
			defer func() {
				if p := recover(); p != nil {
					h.log.Error("tabs: a panic in reading a page of a batch", zap.String("module", string(m)),
						zap.Any("panic", p), zap.Stack("stack"))
					errs[i] = errPagePanic
				}
			}()
			pages[i], errs[i] = h.Caller.TabPage(ctx, m, v, lang, a.section, a.row)
		})
	}
	wg.Wait()
	return pages, errs
}

// entryError is the error code of a failed batch entry: upstream for a module that failed or ran out of time (the
// gateway's log says why), internal for anything else, which is logged here without the content.
func (h *Handler) entryError(m core.ModuleID, err error) string {
	switch {
	case errors.Is(err, gateway.ErrUpstream), errors.Is(err, context.DeadlineExceeded), errors.Is(err, core.ErrNotFound):
		return codeUpstream
	case errors.Is(err, errPagePanic):
		return codeInternal
	default:
		h.log.Error("tabs: a page of a batch failed", zap.String("module", string(m)), zap.Error(err))
		return codeInternal
	}
}
