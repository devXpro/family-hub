package tabs

import (
	"errors"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
)

// Exports of a module's tab (docs/CONTRACT.md, "Exports"): a tab action of kind export (contract.TabAction.Export) is
// run by the iPhone app itself. It asks for the list of rows to tick (a document action) and for the bundles of the
// ticked rows (or of the action's own row) through this route; the hub passes the bundles to the app's session alone,
// with the export's mapping from its own copy of the manifest, after checking each bundle's form, shape and key. The
// hub never stores, logs, audits or echoes a bundle.

// maxExportBody caps the body of a tab export: the ids of an action, an export id and up to TabMaxExportIDs row ids.
const maxExportBody = 16 << 10

// The rules a bundle of an export's answer can break; the hub drops the item and logs the rule once per module.
const (
	dropForm  = "form"  // the bundle's form is none of the export's forms
	dropShape = "shape" // the bundle is no bundle sealed to a device (confirm.ValidBundle)
	dropKey   = "key"   // the bundle is sealed to a key none of the person's iPhones holds
)

// exportBody is the body of POST .../tab/export. IDs is a pointer so that an empty list is told from none.
type exportBody struct {
	Section string    `json:"section"`
	Row     string    `json:"row"`
	Action  string    `json:"action"`
	Export  string    `json:"export"`
	IDs     *[]string `json:"ids"`
}

// exportListJSON is the 200 of an export without ids: the manifest's export and the rows to tick.
type exportListJSON struct {
	Export contract.Export           `json:"export"`
	Items  []contract.TabExportEntry `json:"items"`
}

// exportBundlesJSON is the 200 of an export with ids: the manifest's export, the bundles that passed the hub's checks
// and how many did not.
type exportBundlesJSON struct {
	Export  contract.Export            `json:"export"`
	Items   []contract.TabExportBundle `json:"items"`
	Dropped int                        `json:"dropped"`
}

// exportIDsMessage is the 400 of an export whose ids are not 1..TabMaxExportIDs unique row ids.
const exportIDsMessage = "ids must be absent, or 1 to 50 unique ids of the form [A-Za-z0-9._:-], 1 to 128 characters"

// export is POST /api/account/modules/{id}/tab/export?lang=<tag> with {"section","row","action","export","ids"?}: the
// app's session only (403 device_required otherwise, before the body is read), the checks of a tab action (the module's
// tab, its switch, the person's access, the write limit), the ids of an action, an export of the module's manifest,
// and ids absent or 1..contract.TabMaxExportIDs unique row ids. Without ids: 200 {"export","items"} with the module's
// list; with ids: 200 {"export","items","dropped"} with the bundles that are of one of the export's forms, have a
// bundle's shape and are sealed to one of the person's iPhones (the rest dropped and counted). A module's refusal is
// 422 action_refused with its sentence.
func (h *Handler) export(c *gin.Context) {
	m, man, ok := h.tabModule(c)
	if !ok {
		return
	}
	if !fromApp(c) {
		fail(c, http.StatusForbidden, codeDeviceRequired, "only the Family Hub app on the person's iPhone exports")
		return
	}
	var body exportBody
	if !decodeBodyMax(c, &body, maxExportBody) {
		return
	}
	req := contract.TabExportRequest{Section: body.Section, Row: body.Row, Action: body.Action, Export: body.Export}
	if !contract.ValidTabActionRequest(contract.TabActionRequest{Section: req.Section, Row: req.Row, Action: req.Action}) {
		fail(c, http.StatusBadRequest, codeInvalid, idsMessage)
		return
	}
	exp, ok := man.Exports[req.Export]
	if !ok {
		fail(c, http.StatusBadRequest, codeInvalid, "export must name an export of the module")
		return
	}
	if body.IDs != nil {
		req.IDs = append([]string{}, *body.IDs...)
	}
	if !contract.ValidTabExportRequest(req) {
		fail(c, http.StatusBadRequest, codeInvalid, exportIDsMessage)
		return
	}
	v := viewer(c)
	ctx := c.Request.Context()
	list, bundles, err := h.Caller.TabExport(ctx, m, v, langOf(c.Query("lang")), req)
	if refusal, ok := errors.AsType[*gateway.TabRefusal](err); ok {
		fail(c, http.StatusUnprocessableEntity, codeRefused, refusal.Message)
		return
	}
	if err != nil {
		h.failCall(c, m, err)
		return
	}
	if req.IDs == nil {
		c.JSON(http.StatusOK, exportListJSON{Export: exp, Items: list.Items})
		return
	}
	kids, err := h.agreeKIDs(ctx, v.Account.ID, v.Person.ID)
	if err != nil {
		h.failCall(c, m, err)
		return
	}
	out := exportBundlesJSON{Export: exp, Items: []contract.TabExportBundle{}}
	for _, it := range bundles.Items {
		rule := ""
		switch {
		case !slices.Contains(exp.Forms, it.Bundle.Form):
			rule = dropForm
		case !confirm.ValidBundle(it.Bundle.Value):
			rule = dropShape
		case !slices.Contains(kids, confirm.BundleKID(it.Bundle.Value)):
			rule = dropKey
		}
		if rule != "" {
			out.Dropped++
			h.warnExportDrop(m, rule)
			continue
		}
		out.Items = append(out.Items, it)
	}
	c.JSON(http.StatusOK, out)
}

// warnExportDrop logs, once per module and rule, that the hub dropped an item of module m's export answer: the rule
// only, never the item.
func (h *Handler) warnExportDrop(m core.ModuleID, rule string) {
	if _, seen := h.exportWarned.LoadOrStore(string(m)+"/"+rule, true); seen {
		return
	}
	h.log.Warn("tabs: dropped a bundle of a module's export (docs/CONTRACT.md, \"Exports\")",
		zap.String("module", string(m)), zap.String("rule", rule))
}
