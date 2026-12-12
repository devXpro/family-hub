package admin

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
)

// accessJSON is who in the family may use a module, as GET /api/account (the owner's view) and PUT
// /api/account/modules/{id}/access answer it: {"mode": "all"} or {"mode": "selected", "people": [...]}, with
// people only, and always as an array, in selected.
type accessJSON struct {
	Mode   string           `json:"mode"`
	People *[]core.PersonID `json:"people,omitempty"`
}

// accessOf renders a stored access.
func accessOf(a core.ModuleAccess) *accessJSON {
	if !a.Selected {
		return &accessJSON{Mode: modules.AccessAll}
	}
	people := append([]core.PersonID{}, a.People...)
	return &accessJSON{Mode: modules.AccessSelected, People: &people}
}

// accessBody is the body of PUT /api/account/modules/{id}/access. People is a pointer so that a list sent with
// "all" is told apart from none.
type accessBody struct {
	Mode   string           `json:"mode"`
	People *[]core.PersonID `json:"people"`
}

// putAccess is PUT /api/account/modules/{id}/access (owner, step-up): who in the family may use module {id}, the
// whole family ({"mode": "all"}, no people) or the owner and the people listed ({"mode": "selected", "people": [...]};
// people is required, missing or null is 400 invalid, and the owner alone is "people": []). A module hidden from the
// family is the 404 of one that does not exist; one switched off takes a list, so the owner can prepare it before
// switching it on. The answer is the access as stored (the owner's id dropped, duplicates dropped, sorted). The
// people left without access lose their grants of the module and their pin of its tab in the same transaction
// (modules.Service.SetAccess); after it committed the AccessWatcher, when there is one, hears who they are.
func (h *Handler) putAccess(c *gin.Context) {
	m, _, ok := h.visibleModule(c)
	if !ok {
		return
	}
	var body accessBody
	if err := decode(c, &body); err != nil {
		h.fail(c, err)
		return
	}
	var acc core.ModuleAccess
	switch body.Mode {
	case modules.AccessAll:
		if body.People != nil {
			h.fail(c, invalid("people go with the mode selected only"))
			return
		}
	case modules.AccessSelected:
		if body.People == nil {
			h.fail(c, invalid(`the mode selected needs people (the owner alone is "people": [])`))
			return
		}
		acc.Selected, acc.People = true, *body.People
		if len(acc.People) > modules.MaxAccessPeople {
			h.fail(c, invalid("at most 100 people may be picked"))
			return
		}
	default:
		h.fail(c, invalid(`mode must be "all" or "selected"`))
		return
	}
	ctx, v := c.Request.Context(), viewer(c)
	stored, without, err := h.Modules.SetAccess(ctx, v.Account.ID, m.ID, acc, v.Person.ID, h.ip(c))
	if errors.Is(err, core.ErrNotFound) {
		h.fail(c, errNoModule)
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	if h.AccessWatcher != nil && len(without) > 0 {
		h.AccessWatcher.AccessLost(ctx, v.Account.ID, m.ID, without)
	}
	c.JSON(http.StatusOK, accessOf(stored))
}
