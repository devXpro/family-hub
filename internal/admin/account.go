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
	"github.com/devXpro/family-hub/pkg/contract/sealed"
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
	// The manifest's setup scope, steps and error texts, only when it declares them: the web app's static texts.
	SetupScope  string                       `json:"setup_scope,omitempty"`
	SetupSteps  []contract.SetupStep         `json:"setup_steps,omitempty"`
	SetupErrors map[string]map[string]string `json:"setup_errors,omitempty"`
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
	Step     string            `json:"step,omitempty"`
}

// setupJSON is a setup state as the web app gets it. The fields after Error are there only for a module that
// declares setup steps or sealed fields, so the answers of every other module stay as they were. Every text in it
// comes from the manifest: of the module's runtime answer only the flags, the error code, the step id and the key
// pass.
type setupJSON struct {
	Fields     []setupFieldJSON  `json:"fields"`
	Configured bool              `json:"configured"`
	Error      string            `json:"error,omitempty"`
	Step       string            `json:"step,omitempty"`       // the step to show, with setup_steps
	Key        *contract.SealKey `json:"key,omitempty"`        // the key the step's sealed fields are sealed to
	Note       map[string]string `json:"note,omitempty"`       // the manifest's note of Step
	ErrorText  map[string]string `json:"error_text,omitempty"` // the manifest's text of Error
}

// setupOf renders st for the web app. It refuses (an upstream error) an answer that names a step the manifest does
// not declare or publishes a key no browser may seal to.
func setupOf(m core.ModuleID, man contract.Manifest, st contract.SetupState) (setupJSON, error) {
	out := setupJSON{Fields: []setupFieldJSON{}, Configured: st.Configured, Error: clipCode(st.Error)}
	for _, f := range man.Setup {
		out.Fields = append(out.Fields, setupFieldJSON{Key: f.Key, Label: f.Label, Type: f.Type, Required: f.Required,
			Set: st.Fields[f.Key], Step: f.Step})
	}
	if len(man.SetupSteps) > 0 {
		out.Step = man.SetupSteps[0].ID
		if st.Step != "" {
			i := slices.IndexFunc(man.SetupSteps, func(s contract.SetupStep) bool { return s.ID == st.Step })
			if i < 0 {
				return setupJSON{}, upstream(m, "the module "+string(m)+" named a setup step its manifest does not declare")
			}
			out.Step = st.Step
		}
		for _, s := range man.SetupSteps {
			if s.ID == out.Step && len(s.Note) > 0 {
				out.Note = s.Note
			}
		}
	}
	if st.Key != nil && hasSealed(man) {
		if err := sealed.CheckKey(*st.Key); err != nil {
			return setupJSON{}, upstream(m, "the module "+string(m)+" published a sealing key that cannot be used")
		}
		key := *st.Key
		out.Key = &key
	}
	if text, ok := man.SetupErrors[out.Error]; ok && out.Error != "" {
		out.ErrorText = text
	}
	return out, nil
}

// hasSealed reports whether the manifest has a sealed setup field.
func hasSealed(man contract.Manifest) bool {
	return slices.ContainsFunc(man.Setup, func(f contract.SetupField) bool { return f.Type == contract.FieldSealed })
}

// personScope reports whether the module's setup is per person (contract.SetupScopePerson).
func personScope(man contract.Manifest) bool { return man.SetupScope == contract.SetupScopePerson }

var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// clipCode passes on a module's setup error only when it is a short code such as "invalid_credentials": a module
// must not smuggle text (or data) to the browser through it.
func clipCode(s string) string {
	if s == "" || codePattern.MatchString(s) {
		return s
	}
	return "error"
}

// getSetup is GET /api/account/modules/{id}/setup: which fields of the viewer's account (of the viewer, for a
// person-scoped module) are set, never the values.
func (h *Handler) getSetup(c *gin.Context) {
	m, man, ok := h.visibleModule(c)
	if !ok {
		return
	}
	ctx, v := c.Request.Context(), viewer(c)
	if !h.admit(c, h.lim.moduleReads, m.ID, man) {
		return
	}
	st, err := h.Caller.GetSetup(ctx, m.ID, v)
	if err != nil {
		h.failModule(c, m.ID, err)
		return
	}
	h.answerSetup(c, m.ID, man, st)
}

// answerSetup answers a module's setup state. The account's configured flag follows an account-scoped setup only:
// a person-scoped one is each person's own, and the flag would flip with whoever looked last.
func (h *Handler) answerSetup(c *gin.Context, m core.ModuleID, man contract.Manifest, st contract.SetupState) {
	out, err := setupOf(m, man, st)
	if err != nil {
		h.log.Warn("admin: a module answered a setup state the hub refuses", zap.String("module", string(m)),
			zap.Error(err))
		h.fail(c, err)
		return
	}
	if !personScope(man) {
		if err := h.Modules.SetConfigured(c.Request.Context(), viewer(c).Account.ID, m, st.Configured); err != nil {
			h.fail(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, out)
}

type valuesBody struct {
	Values map[string]string `json:"values"`
}

// errOwnerOnly is the answer to a member who writes an account-scoped setup, as the gatekeeper's RequireOwner gives it.
var errOwnerOnly = newError(http.StatusForbidden, codeForbidden, "only the owner of the account may do this")

// setupWriter guards PUT /api/account/modules/{id}/setup before step-up. A member passes only to a person-scoped
// module switched on for the account (memberWritesSetup), where every person sets their own; everyone else goes
// through owner (RequireOwner), so a member is told "forbidden" rather than asked for a passkey.
func (h *Handler) setupWriter(owner gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		v, id := viewer(c), core.ModuleID(c.Param("id"))
		if v.Person.Role != core.RoleOwner && modules.ValidID(id) {
			if m, man, err := h.Modules.Get(c.Request.Context(), id); err == nil && h.memberWritesSetup(c, m, man) {
				c.Next()
				return
			}
		}
		owner(c)
	}
}

// memberWritesSetup reports whether a member of the viewer's account may write their own setup of module m: only a
// person-scoped module that is visible to the account and switched on there. The owner may write any visible
// module's setup, on or off. A store error counts as no.
func (h *Handler) memberWritesSetup(c *gin.Context, m core.Module, man contract.Manifest) bool {
	a := viewer(c).Account.ID
	if !personScope(man) || !modules.Visible(m, a) {
		return false
	}
	on, err := h.Modules.Enabled(c.Request.Context(), a, m.ID)
	return err == nil && on
}

// putSetup is PUT /api/account/modules/{id}/setup: the owner's for any setup, each member's own for a person-scoped
// module switched on for the account (the identity token names the viewer; no parameter names another person). The
// values go to the module only: the hub never stores, logs, audits or echoes them. A sealed field takes "" or a
// sealed value only, so a plaintext never leaves the hub.
func (h *Handler) putSetup(c *gin.Context) {
	m, man, ok := h.visibleModule(c)
	if !ok {
		return
	}
	if viewer(c).Person.Role != core.RoleOwner && !h.memberWritesSetup(c, m, man) {
		h.fail(c, errOwnerOnly)
		return
	}
	var body valuesBody
	if err := decode(c, &body); err != nil {
		h.fail(c, err)
		return
	}
	types := make(map[string]string, len(man.Setup))
	for _, f := range man.Setup {
		types[f.Key] = f.Type
	}
	for k, val := range body.Values {
		typ, known := types[k]
		if !known {
			h.fail(c, invalid(strconv.Quote(clip(k, 64))+" is not a setup field of this module"))
			return
		}
		if len(val) > maxSetupValue || !utf8.ValidString(val) {
			h.fail(c, invalid("the value of "+k+" is too long or not text"))
			return
		}
		if typ == contract.FieldSealed && !sealed.Valid(val) {
			h.fail(c, invalid("the value of "+k+" must be sealed in the browser"))
			return
		}
	}
	ctx, v := c.Request.Context(), viewer(c)
	if !h.admit(c, h.lim.setupWrites, m.ID, man) {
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
	names := make([]string, 0, len(body.Values))
	for k := range body.Values {
		names = append(names, k)
	}
	slices.Sort(names)
	h.audit(c, core.AuditEntry{AccountID: v.Account.ID, Actor: v.Person.ID, Action: ActionSetup, Target: string(m.ID),
		Detail: map[string]string{"fields": strings.Join(names, ",")}})
	h.answerSetup(c, m.ID, man, st)
}

// moduleStatus is GET /api/account/modules/{id}/status: contract.Status of the viewer's account.
func (h *Handler) moduleStatus(c *gin.Context) {
	m, man, ok := h.visibleModule(c)
	if !ok {
		return
	}
	ctx, v := c.Request.Context(), viewer(c)
	if !h.admit(c, h.lim.moduleReads, m.ID, man) {
		return
	}
	st, err := h.Caller.Status(ctx, m.ID, v)
	if err != nil {
		h.failModule(c, m.ID, err)
		return
	}
	if !personScope(man) { // a person-scoped status is the viewer's own: it leaves the account's flag alone
		if err := h.Modules.SetConfigured(ctx, v.Account.ID, m.ID, st.Configured); err != nil {
			h.fail(c, err)
			return
		}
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
			MCPURL: h.Site.PublicURL + core.MCPPaths.Path(m.ID), SetupScope: man.SetupScope,
			SetupSteps: man.SetupSteps, SetupErrors: man.SetupErrors})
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
