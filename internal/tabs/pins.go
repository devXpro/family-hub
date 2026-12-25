package tabs

import (
	"cmp"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/internal/modules"
)

// pinModule is a module of GET /api/me/tabs: one the viewer sees that declares a tab, and whether they pinned it to
// their tab bar.
type pinModule struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Pinned bool   `json:"pinned"`
}

// seenTabs returns the modules that declare a tab and the viewer may use now (modules.Service.May: their account sees
// them and has them on, and the owner did not leave the viewer out of them), sorted by id.
func (h *Handler) seenTabs(c *gin.Context) ([]core.Module, bool) {
	ctx, p := c.Request.Context(), viewer(c).Person
	mods, err := h.Modules.List(ctx)
	if err != nil {
		h.failInternal(c, err)
		return nil, false
	}
	var out []core.Module
	for _, m := range mods {
		man, err := modules.ManifestOf(m)
		if err != nil || man.Tab == nil {
			continue
		}
		may, err := h.Modules.May(ctx, p, m.ID)
		if err != nil {
			h.failInternal(c, err)
			return nil, false
		}
		if may {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(x, y core.Module) int { return cmp.Compare(x.ID, y.ID) })
	return out, true
}

func (h *Handler) failInternal(c *gin.Context, err error) {
	if httpx.ClientGone(c, h.log, err) {
		return
	}
	h.log.Error("tabs: request failed", zap.String("route", c.FullPath()), zap.Error(err))
	fail(c, http.StatusInternalServerError, codeInternal, "internal error")
}

// getPins is GET /api/me/tabs: the modules the viewer sees among the family's that declare a tab, each with the
// viewer's own pin (off when never set).
func (h *Handler) getPins(c *gin.Context) {
	v := viewer(c)
	mods, ok := h.seenTabs(c)
	if !ok {
		return
	}
	pinned, err := h.Pins.Pinned(c.Request.Context(), v.Account.ID, v.Person.ID)
	if err != nil {
		h.failInternal(c, err)
		return
	}
	out := make([]pinModule, 0, len(mods))
	for _, m := range mods {
		out = append(out, pinModule{ID: string(m.ID), Name: m.Name, Pinned: slices.Contains(pinned, m.ID)})
	}
	c.JSON(http.StatusOK, gin.H{"modules": out})
}

// putPin is PUT /api/me/tabs/{module} {"pinned": bool}: pins or unpins the module's tab for the viewer. A module the
// viewer does not see, or one without a tab, is 404, the same answer for both.
func (h *Handler) putPin(c *gin.Context) {
	var body struct {
		Pinned *bool `json:"pinned"`
	}
	if !decodeBody(c, &body) {
		return
	}
	if body.Pinned == nil {
		fail(c, http.StatusBadRequest, codeInvalid, "give pinned: true or false")
		return
	}
	mods, ok := h.seenTabs(c)
	if !ok {
		return
	}
	id := core.ModuleID(c.Param("module"))
	if !slices.ContainsFunc(mods, func(m core.Module) bool { return m.ID == id }) {
		fail(c, http.StatusNotFound, codeNotFound, "no such module")
		return
	}
	v := viewer(c)
	if err := h.Pins.Set(c.Request.Context(), v.Account.ID, v.Person.ID, id, *body.Pinned); err != nil {
		h.failInternal(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
