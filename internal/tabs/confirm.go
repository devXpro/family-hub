package tabs

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// confirmWait is how long a tab action or a form submission waits for the hub to hold the confirmation its answer
// names (contract.TabActionResult.Confirm) before it drops the name.
const confirmWait = 3 * time.Second

// ConfirmFinder finds the open confirmation a module just wrote; *notify.Service is one.
type ConfirmFinder interface {
	// OpenConfirm returns the hub's id of the open confirmation module m wrote as outbox item itemID for person p of
	// account a, taken by the hub at or after since, waiting up to wait for it; "" when the hub does not hold it by
	// then.
	OpenConfirm(ctx context.Context, m core.ModuleID, a core.AccountID, p core.PersonID, itemID string, since time.Time,
		wait time.Duration) (string, error)
}

// passConfirm replaces the module's confirm of res (its outbox item id) by the hub's id of that confirmation, the one
// the app opens (GET /api/me/confirms/{id}), when the request comes from the app's session and the hub holds that
// confirmation open for module m and viewer v, taken at or after started, the start of the request; otherwise it
// drops it, and the apps show the toast as before. A browser's session, which never opens one in place, gets no
// confirm and pays no wait. This is defence in depth: the phone checks what it opens (docs/CONTRACT.md, "A
// confirmation in place").
func (h *Handler) passConfirm(c *gin.Context, m core.ModuleID, v core.Viewer, started time.Time,
	res *contract.TabActionResult) {
	if res.Confirm == "" {
		return
	}
	item := res.Confirm
	res.Confirm = ""
	if h.Confirms == nil || !fromApp(c) {
		return
	}
	id, err := h.Confirms.OpenConfirm(c.Request.Context(), m, v.Account.ID, v.Person.ID, item, started, confirmWait)
	if err != nil {
		h.log.Warn("tabs: cannot look for the confirmation of an answer; dropped", zap.String("module", string(m)),
			zap.Error(err))
		return
	}
	if id == "" {
		h.log.Info("tabs: an answer named a confirmation the hub does not hold open; dropped",
			zap.String("module", string(m)))
		return
	}
	res.Confirm = id
}
