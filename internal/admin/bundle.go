package admin

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/httpsec"

	"github.com/devXpro/family-hub/internal/bundle"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// ActionBundleUpdate audits a change of a person's bundle ticks: the ids of the services it added and removed.
const ActionBundleUpdate = "bundle.update"

// maxBundleModules bounds a list of ticks; a hub has a few dozen modules at most.
const maxBundleModules = 100

// BundleChoices is what the Handler needs of the bundle's ticks: *bundle.Selection.
type BundleChoices interface {
	Card(ctx context.Context, v core.Viewer) (bundle.Card, error)
	Update(ctx context.Context, v core.Viewer, ids []core.ModuleID, mayAdd bool) (bundle.Change, error)
}

var _ BundleChoices = (*bundle.Selection)(nil)

// errStepUp is the answer of a write that needs a fresh passkey assertion, as the gatekeeper's RequireStepUp gives it.
var errStepUp = newError(http.StatusForbidden, httpsec.CodeStepUp, "confirm with your passkey first")

// bundleJSON is the answer of GET and PUT /api/account/bundle: the viewer's Services card for the bundle, the one extra connector that carries the services they ticked.
type bundleJSON struct {
	Name   string `json:"name"`
	MCPURL string `json:"mcp_url"`
	// Saved says the viewer saved their ticks, or a bundle call fixed the default for them. Before that everything
	// shown is ticked.
	Saved bool `json:"saved"`
	// Modules are the services shown to the viewer (set up, usable by them), sorted by id; empty when there are none.
	Modules []bundleModuleJSON `json:"modules"`
}

type bundleModuleJSON struct {
	ID   core.ModuleID `json:"id"`
	Name string        `json:"name"`
	// Icon is the hash of the module's icon, as GET /api/account/icons gives it: the icon is
	// /api/account/icons/{id}?v=<icon>. Absent for a module without an icon.
	Icon     string `json:"icon,omitempty"`
	Selected bool   `json:"selected"`
	// New is a service the viewer's last save did not know; it comes unticked.
	New bool `json:"new"`
	// NeedsSetup is a ticked service whose setup broke since; it stays in the bundle and can be unticked.
	NeedsSetup bool `json:"needs_setup"`
}

// bundleOf renders card; mods are the installed modules, for the icons.
func (h *Handler) bundleOf(card bundle.Card, mods []core.Module) bundleJSON {
	byID := make(map[core.ModuleID]core.Module, len(mods))
	for _, m := range mods {
		byID[m.ID] = m
	}
	out := bundleJSON{Name: modules.BundleName, MCPURL: h.Site.PublicURL + core.MCPPaths.Path(contract.BundleID),
		Saved: card.Saved, Modules: make([]bundleModuleJSON, 0, len(card.Modules))}
	for _, cm := range card.Modules {
		row := bundleModuleJSON{ID: cm.ID, Name: cm.Name, Selected: cm.Selected, New: cm.New, NeedsSetup: cm.NeedsSetup}
		if cm.HasIcon {
			_, row.Icon = h.iconOf(byID[cm.ID])
		}
		out.Modules = append(out.Modules, row)
	}
	return out
}

// getBundle is GET /api/account/bundle: the viewer's Services card for the bundle. It is its own route, not part of
// GET /api/account: it asks the modules whether they are set up for the viewer (answers are kept for 30 s), and the
// payload every screen loads must never wait for a module.
func (h *Handler) getBundle(c *gin.Context) {
	ctx := c.Request.Context()
	card, err := h.Bundle.Card(ctx, viewer(c))
	if err != nil {
		h.fail(c, err)
		return
	}
	mods, err := h.Modules.List(ctx)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, h.bundleOf(card, mods))
}

type bundleBody struct {
	// Modules is a pointer so that a missing list is told apart from the empty one, which unticks everything.
	Modules *[]core.ModuleID `json:"modules"`
}

// putBundle is PUT /api/account/bundle: the viewer's own ticks, replaced by {"modules": [...]}. An id that is not on
// their card (unknown, off, hidden, not set up and never ticked, or not theirs to use) is 400 invalid and nothing
// changes. A change that adds a service to their bundle needs a fresh step-up (403 step_up_required, nothing saved): a
// stolen session must not widen a live connection quietly; a change that only removes needs none. It answers the new
// "bundle". A change of services is audited as bundle.update with their ids.
func (h *Handler) putBundle(c *gin.Context) {
	var body bundleBody
	if err := decode(c, &body); err != nil {
		h.fail(c, err)
		return
	}
	if body.Modules == nil {
		h.fail(c, invalid(`modules is required (an empty list unticks everything)`))
		return
	}
	if len(*body.Modules) > maxBundleModules {
		h.fail(c, invalid("at most 100 modules may be ticked"))
		return
	}
	for _, id := range *body.Modules {
		if !modules.ValidID(id) {
			h.fail(c, invalid(`"`+clip(string(id), 64)+`" is not a module id`))
			return
		}
	}
	ctx, v := c.Request.Context(), viewer(c)
	fresh := h.now().Before(v.Session.StepUpUntil)
	ch, err := h.Bundle.Update(ctx, v, *body.Modules, fresh)
	if ns, ok := errors.AsType[*bundle.NotShownError](err); ok {
		h.fail(c, invalid(`"`+clip(string(ns.Module), 64)+`" is not a service you can put in the bundle`))
		return
	}
	if errors.Is(err, bundle.ErrAdds) {
		h.fail(c, errStepUp)
		return
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	if len(ch.Added) > 0 || len(ch.Removed) > 0 {
		detail := map[string]string{}
		if len(ch.Added) > 0 {
			detail["added"] = joinIDs(ch.Added)
		}
		if len(ch.Removed) > 0 {
			detail["removed"] = joinIDs(ch.Removed)
		}
		h.audit(c, core.AuditEntry{AccountID: v.Account.ID, Actor: v.Person.ID, Action: ActionBundleUpdate,
			Target: string(v.Person.ID), Detail: detail})
	}
	mods, err := h.Modules.List(ctx)
	if err != nil {
		h.log.Warn("admin: cannot list the modules for the bundle's icons", zap.Error(err))
		mods = nil // the ticks are saved: answer without icons rather than fail
	}
	c.JSON(http.StatusOK, h.bundleOf(ch.Card, mods))
}

func joinIDs(ids []core.ModuleID) string {
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = string(id)
	}
	return strings.Join(s, ",")
}
