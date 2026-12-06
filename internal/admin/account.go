package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/people/actorname"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// ActionSetup audits a setup sent to a module: the field names only, never the values.
const ActionSetup = "module.setup"

// Bounds of a setup form.
const maxSetupValue = 4 << 10

type accountModuleJSON struct {
	ID          core.ModuleID `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Enabled     bool          `json:"enabled"`
	Configured  bool          `json:"configured"`
	Healthy     bool          `json:"healthy"`
	MCPURL      string        `json:"mcp_url"`
}

// switchModule is POST /api/account/modules/{id}/enable and /disable (owner). Both answer 404 for a module hidden
// from the viewer's account, as for one that does not exist, so neither tells a family which modules other families
// have.
func (h *Handler) switchModule(on bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		m, _, ok := h.visibleModule(c)
		if !ok {
			return
		}
		v, id := viewer(c), m.ID
		if err := h.Modules.SetEnabled(c.Request.Context(), v.Account.ID, id, on, v.Person.ID, h.ip(c)); err != nil {
			if errors.Is(err, core.ErrNotFound) {
				err = errNoModule
			}
			h.fail(c, err)
			return
		}
		noContent(c)
	}
}

// visibleModule returns module {id} if it is visible to the viewer's account; otherwise it answers 404.
func (h *Handler) visibleModule(c *gin.Context) (core.Module, contract.Manifest, bool) {
	id := core.ModuleID(c.Param("id"))
	if !modules.ValidID(id) {
		h.fail(c, errNoModule)
		return core.Module{}, contract.Manifest{}, false
	}
	m, man, err := h.Modules.Get(c.Request.Context(), id)
	if errors.Is(err, core.ErrNotFound) || err == nil && !modules.Visible(m, viewer(c).Account.ID) {
		h.fail(c, errNoModule)
		return core.Module{}, contract.Manifest{}, false
	}
	if err != nil {
		h.fail(c, err)
		return core.Module{}, contract.Manifest{}, false
	}
	return m, man, true
}

type setupFieldJSON struct {
	Key      string            `json:"key"`
	Label    map[string]string `json:"label"`
	Type     string            `json:"type"`
	Required bool              `json:"required"`
	Set      bool              `json:"set"`
}

type setupJSON struct {
	Fields     []setupFieldJSON `json:"fields"`
	Configured bool             `json:"configured"`
	Error      string           `json:"error,omitempty"`
}

func setupOf(man contract.Manifest, st contract.SetupState) setupJSON {
	out := setupJSON{Fields: []setupFieldJSON{}, Configured: st.Configured, Error: clipCode(st.Error)}
	for _, f := range man.Setup {
		out.Fields = append(out.Fields, setupFieldJSON{Key: f.Key, Label: f.Label, Type: f.Type, Required: f.Required,
			Set: st.Fields[f.Key]})
	}
	return out
}

var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// clipCode passes on a module's setup error only when it is a short code such as "invalid_credentials": a module
// must not smuggle text (or data) to the browser through it.
func clipCode(s string) string {
	if s == "" || codePattern.MatchString(s) {
		return s
	}
	return "error"
}

// getSetup is GET /api/account/modules/{id}/setup: which fields of the viewer's account are set, never the values.
func (h *Handler) getSetup(c *gin.Context) {
	m, man, ok := h.visibleModule(c)
	if !ok {
		return
	}
	ctx, v := c.Request.Context(), viewer(c)
	if !h.admit(c, h.lim.moduleReads, v.Account.ID, m.ID) {
		return
	}
	st, err := h.Caller.GetSetup(ctx, m.ID, v)
	if err != nil {
		h.failModule(c, m.ID, err)
		return
	}
	if err := h.Modules.SetConfigured(ctx, v.Account.ID, m.ID, st.Configured); err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, setupOf(man, st))
}

type valuesBody struct {
	Values map[string]string `json:"values"`
}

// putSetup is PUT /api/account/modules/{id}/setup (owner). The values go to the module only: the hub never stores,
// logs, audits or echoes them.
func (h *Handler) putSetup(c *gin.Context) {
	m, man, ok := h.visibleModule(c)
	if !ok {
		return
	}
	var body valuesBody
	if err := decode(c, &body); err != nil {
		h.fail(c, err)
		return
	}
	keys := make([]string, 0, len(man.Setup))
	for _, f := range man.Setup {
		keys = append(keys, f.Key)
	}
	for k, val := range body.Values {
		if !slices.Contains(keys, k) {
			h.fail(c, invalid(strconv.Quote(clip(k, 64))+" is not a setup field of this module"))
			return
		}
		if len(val) > maxSetupValue || !utf8.ValidString(val) {
			h.fail(c, invalid("the value of "+k+" is too long or not text"))
			return
		}
	}
	ctx, v := c.Request.Context(), viewer(c)
	if !h.admit(c, h.lim.setupWrites, v.Account.ID, m.ID) {
		return
	}
	// The switch row exists before the module gets anything, so deleting the account always reaches it.
	if err := h.Modules.Touch(ctx, v.Account.ID, m.ID); err != nil {
		h.fail(c, err)
		return
	}
	st, err := h.Caller.PutSetup(ctx, m.ID, v, body.Values)
	if err != nil {
		h.failModule(c, m.ID, err)
		return
	}
	if err := h.Modules.SetConfigured(ctx, v.Account.ID, m.ID, st.Configured); err != nil {
		h.fail(c, err)
		return
	}
	names := make([]string, 0, len(body.Values))
	for k := range body.Values {
		names = append(names, k)
	}
	slices.Sort(names)
	h.audit(c, core.AuditEntry{AccountID: v.Account.ID, Actor: v.Person.ID, Action: ActionSetup, Target: string(m.ID),
		Detail: map[string]string{"fields": strings.Join(names, ",")}})
	c.JSON(http.StatusOK, setupOf(man, st))
}

// moduleStatus is GET /api/account/modules/{id}/status: contract.Status of the viewer's account.
func (h *Handler) moduleStatus(c *gin.Context) {
	m, _, ok := h.visibleModule(c)
	if !ok {
		return
	}
	ctx, v := c.Request.Context(), viewer(c)
	if !h.admit(c, h.lim.moduleReads, v.Account.ID, m.ID) {
		return
	}
	st, err := h.Caller.Status(ctx, m.ID, v)
	if err != nil {
		h.failModule(c, m.ID, err)
		return
	}
	if err := h.Modules.SetConfigured(ctx, v.Account.ID, m.ID, st.Configured); err != nil {
		h.fail(c, err)
		return
	}
	st.Detail = clip(st.Detail, 200)
	c.JSON(http.StatusOK, st)
}

// failModule answers a failed ModuleCaller call: the module refusing a setup (400 or 422) is invalid, any other
// failure upstream with the module, a module the registry lost not found.
func (h *Handler) failModule(c *gin.Context, m core.ModuleID, err error) {
	if ue, ok := errors.AsType[*gateway.UpstreamError](err); ok {
		if ue.Status == http.StatusBadRequest || ue.Status == http.StatusUnprocessableEntity {
			h.fail(c, invalid("the module refused the values"))
			return
		}
		h.log.Warn("admin: a module call failed", zap.Error(err))
		h.fail(c, upstream(m, "the module "+string(m)+" did not answer"))
		return
	}
	if errors.Is(err, core.ErrNotFound) {
		h.fail(c, errNoModule)
		return
	}
	h.fail(c, err)
}

func (h *Handler) audit(c *gin.Context, e core.AuditEntry) {
	e.At, e.IP = h.now(), h.ip(c)
	e = actorname.Stamp(c.Request.Context(), h.Store.People(), e)
	if err := h.Store.Audit().Append(c.Request.Context(), e); err != nil {
		h.log.Error("admin: cannot audit", zap.Error(err))
	}
}

// clip cuts s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// AccountFields implements gkpeople.AccountFields: GET /api/account's "modules", the modules visible to the
// viewer's account: all of them for the owner, so they can switch one on, only the enabled ones for a member.
// healthy is the deployer's view (the module runs); the status route asks the module.
func (h *Handler) AccountFields(ctx context.Context, v core.Viewer) (map[string]any, error) {
	mods, err := h.Modules.List(ctx)
	if err != nil {
		return nil, err
	}
	switches, err := h.Modules.Switches(ctx, v.Account.ID)
	if err != nil {
		return nil, err
	}
	out := []accountModuleJSON{}
	for _, m := range mods {
		if !modules.Visible(m, v.Account.ID) {
			continue
		}
		man, _ := modules.ManifestOf(m) // a broken manifest shows without a description
		am := switches[m.ID]
		if !am.Enabled && v.Person.Role != core.RoleOwner {
			continue // a member sees what is on; the owner also sees what can be switched on
		}
		out = append(out, accountModuleJSON{ID: m.ID, Name: m.Name, Description: man.Description,
			Enabled: am.Enabled, Configured: am.Configured, Healthy: m.State == core.ModuleRunning,
			MCPURL: h.Site.PublicURL + core.MCPPaths.Path(m.ID)})
	}
	return map[string]any{"modules": out}, nil
}

// SummaryFields implements gkpeople.SummaryFields: the "modules" of a row of GET /api/admin/accounts, how many
// modules account a has switched on. A count only: the superadmin never sees an account's data.
func (h *Handler) SummaryFields(ctx context.Context, a core.AccountID) (map[string]any, error) {
	ams, err := h.Store.Modules().ListAccountModules(ctx, a)
	if err != nil {
		return nil, fmt.Errorf("admin: list the switches: %w", err)
	}
	on := 0
	for _, am := range ams {
		if am.Enabled {
			on++
		}
	}
	return map[string]any{"modules": on}, nil
}
