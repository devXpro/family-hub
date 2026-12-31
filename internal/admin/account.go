package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	// HasSetup says the manifest declares at least one setup field (of any type): without one the apps draw no Setup
	// row and never "Needs setup" for the module. A hub that predates it sends no such key, which a client reads as
	// unknown (keep drawing the row).
	HasSetup bool `json:"has_setup"`
	// The manifest's tab (label per language and icon) and the viewer's pin of it, only when the module declares one.
	// The document itself comes from GET /api/account/modules/{id}/tab.
	Tab *accountTabJSON `json:"tab,omitempty"`
	// The manifest's setup scope, steps and error texts, only when it declares them: the web app's static texts.
	SetupScope  string                       `json:"setup_scope,omitempty"`
	SetupSteps  []contract.SetupStep         `json:"setup_steps,omitempty"`
	SetupErrors map[string]map[string]string `json:"setup_errors,omitempty"`
	// Who in the family may use the module, for the owner only: a member's view has no access key.
	Access *accessJSON `json:"access,omitempty"`
}

// accountTabJSON is a module's manifest tab with whether the viewer pinned it to their tab bar (GET /api/me/tabs).
type accountTabJSON struct {
	contract.Tab
	Pinned bool `json:"pinned"`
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

// usableModule is visibleModule for a route of someone who uses the module: a person the owner left out of it
// (modules.Service.Allowed) gets the same 404 as for a module that does not exist.
func (h *Handler) usableModule(c *gin.Context) (core.Module, contract.Manifest, bool) {
	m, man, ok := h.visibleModule(c)
	if !ok {
		return core.Module{}, contract.Manifest{}, false
	}
	allowed, err := h.Modules.Allowed(c.Request.Context(), viewer(c).Person, m.ID)
	if err != nil {
		h.fail(c, err)
		return core.Module{}, contract.Manifest{}, false
	}
	if !allowed {
		h.fail(c, errNoModule)
		return core.Module{}, contract.Manifest{}, false
	}
	return m, man, true
}

// usable reports whether the viewer may use module m apart from whether it is on: it is visible to their account and
// the owner did not leave them out of it (modules.Service.Allowed).
func (h *Handler) usable(c *gin.Context, m core.Module) (bool, error) {
	v := viewer(c)
	if !modules.Visible(m, v.Account.ID) {
		return false, nil
	}
	return h.Modules.Allowed(c.Request.Context(), v.Person, m.ID)
}

type setupFieldJSON struct {
	Key      string            `json:"key"`
	Label    map[string]string `json:"label"`
	Type     string            `json:"type"`
	Required bool              `json:"required"`
	Set      bool              `json:"set"`
	Step     string            `json:"step,omitempty"`
	// Autocomplete is the manifest's autofill hint (contract.AutocompleteTokens), for the input's autocomplete on the
	// web and its UITextContentType in the app.
	Autocomplete string `json:"autocomplete,omitempty"`
	// Help is the manifest's help line under the input (contract.SetupField.Help), language code -> text.
	Help map[string]string `json:"help,omitempty"`
}

// setupJSON is a setup state as the web app gets it. The fields after Error are there only for a module that
// declares setup steps or sealed fields, so the answers of every other module stay as they were. Every text in it
// comes from the manifest: of the module's runtime answer only the flags, the error code, the step id, the key and
// the codes of the step's code fields (contract.ValidSetupCode) pass.
type setupJSON struct {
	Fields     []setupFieldJSON  `json:"fields"`
	Configured bool              `json:"configured"`
	Error      string            `json:"error,omitempty"`
	Step       string            `json:"step,omitempty"`       // the step to show, with setup_steps
	Key        *contract.SealKey `json:"key,omitempty"`        // the key the step's sealed fields are sealed to
	Note       map[string]string `json:"note,omitempty"`       // the manifest's note of Step
	ErrorText  map[string]string `json:"error_text,omitempty"` // the manifest's text of Error
	// Codes are the values of Step's code fields (contract.FieldCode), key -> code: shown to the person, never logged,
	// audited or stored by the hub.
	Codes map[string]string `json:"codes,omitempty"`
}

// setupOf renders st for the web app. It refuses (an upstream error) an answer that names a step the manifest does
// not declare, publishes a key no browser may seal to, or carries a code for anything but a code field of the step it
// names (none: the first) or one that is not contract.ValidSetupCode. No error names a code or its key.
func setupOf(m core.ModuleID, man contract.Manifest, st contract.SetupState) (setupJSON, error) {
	out := setupJSON{Fields: []setupFieldJSON{}, Configured: st.Configured, Error: clipCode(st.Error)}
	for _, f := range man.Setup {
		out.Fields = append(out.Fields, setupFieldJSON{Key: f.Key, Label: f.Label, Type: f.Type, Required: f.Required,
			Set: st.Fields[f.Key], Step: f.Step, Autocomplete: f.Autocomplete, Help: f.Help})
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
	if len(st.Codes) > 0 {
		out.Codes = make(map[string]string, len(st.Codes))
		for k, code := range st.Codes {
			if !slices.ContainsFunc(man.Setup, func(f contract.SetupField) bool {
				return f.Key == k && f.Type == contract.FieldCode && f.Step == out.Step
			}) || !contract.ValidSetupCode(code) {
				return setupJSON{}, upstream(m, "the module "+string(m)+" answered a setup code the hub refuses")
			}
			out.Codes[k] = code
		}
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
// person-scoped module) are set, never the values. A person connected to a person-scoped module hidden from the
// account, or one the owner left them out of, still reads their own state, which names the keys of the sign-out
// (writableModule).
func (h *Handler) getSetup(c *gin.Context) {
	m, man, ok := h.writableModule(c)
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
// The codes go only to the person who may do the setup now (showCodes); a person-scoped answer that carries codes
// counts as connected, so the sign-out of a login in progress stays reachable when the person is left out of the
// module or it is switched off or hidden before the other device takes the code.
func (h *Handler) answerSetup(c *gin.Context, m core.ModuleID, man contract.Manifest, st contract.SetupState) {
	out, err := setupOf(m, man, st)
	if err != nil {
		h.log.Warn("admin: a module answered a setup state the hub refuses", zap.String("module", string(m)),
			zap.Error(err))
		h.fail(c, err)
		return
	}
	ctx, v := c.Request.Context(), viewer(c)
	if personScope(man) {
		if err := h.recordPersonSetup(ctx, v, m, st.Configured || len(out.Codes) > 0); err != nil {
			h.fail(c, err)
			return
		}
	} else if err := h.Modules.SetConfigured(ctx, v.Account.ID, m, st.Configured); err != nil {
		h.fail(c, err)
		return
	}
	if len(out.Codes) > 0 {
		show, err := h.showCodes(ctx, v, m, man)
		if err != nil {
			h.fail(c, err)
			return
		}
		if !show {
			out.Codes = nil
		}
	}
	c.JSON(http.StatusOK, out)
}

// showCodes reports whether viewer v gets the codes of a setup answer of module m: only the person who may do that
// setup now, as putSetup decides it. For an account-scoped setup that is the owner (a member reads the flags only);
// for a person-scoped one the person themself, and only while they may use the module (on for the family, visible to
// it, and not left out by the owner), so nobody finishes a login on another device that the hub would refuse here.
func (h *Handler) showCodes(ctx context.Context, v core.Viewer, m core.ModuleID, man contract.Manifest) (bool, error) {
	if !personScope(man) {
		return v.Person.Role == core.RoleOwner, nil
	}
	return h.Modules.May(ctx, v.Person, m)
}

// recordPersonSetup keeps the hub's record of whether the viewer's own setup of person-scoped module m is connected
// (core.PersonSetup), from the setup state the module just answered for them: configured, or a login in progress
// (an answer with codes).
func (h *Handler) recordPersonSetup(ctx context.Context, v core.Viewer, m core.ModuleID, configured bool) error {
	if !configured {
		return h.Store.PersonSetups().Delete(ctx, v.Account.ID, m, v.Person.ID)
	}
	return h.Store.PersonSetups().Put(ctx, core.PersonSetup{Account: v.Account.ID, Module: m, Person: v.Person.ID,
		UpdatedAt: h.now()})
}

// connected reports whether the hub's record says the viewer's own setup of module m is connected. A store error
// counts as no.
func (h *Handler) connected(c *gin.Context, m core.ModuleID) bool {
	v := viewer(c)
	ok, err := h.Store.PersonSetups().Has(c.Request.Context(), v.Account.ID, m, v.Person.ID)
	return err == nil && ok
}

type valuesBody struct {
	Values map[string]string `json:"values"`
}

// errOwnerOnly is the answer to a member who writes an account-scoped setup, as the gatekeeper's RequireOwner gives it.
var errOwnerOnly = newError(http.StatusForbidden, codeForbidden, "only the owner of the account may do this")

// errModuleOff refuses anything but a sign-out of a person-scoped module switched off or hidden for the account, or
// one the owner left the viewer out of.
var errModuleOff = newError(http.StatusForbidden, codeModuleOff, "the module is switched off for the account")

// setupWriter guards PUT /api/account/modules/{id}/setup before step-up. For a person-scoped module that is
// switched off or hidden for the account, or that the owner left the viewer out of, anything but a sign-out is 403
// module_off, the owner included, so nobody is asked for a passkey for a write the hub refuses. A member passes only
// to a person-scoped module visible to the account that they may use or, with the member's own setup still connected
// (to sign out), one hidden from the account or one the owner left them out of; there every person writes their own,
// and putSetup checks it all again. Everyone else goes through owner (RequireOwner), so a member is told "forbidden"
// rather than asked for a passkey, as for a module that does not exist.
func (h *Handler) setupWriter(owner gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		v, id := viewer(c), core.ModuleID(c.Param("id"))
		if modules.ValidID(id) {
			m, man, err := h.Modules.Get(c.Request.Context(), id)
			if err == nil && personScope(man) {
				use, err := h.usable(c, m)
				if err != nil {
					h.fail(c, err)
					return
				}
				if !use && !h.connected(c, m.ID) {
					owner(c)
					return
				}
				may, err := h.Modules.May(c.Request.Context(), v.Person, m.ID)
				if err == nil && !may && !signOut(man, peekValues(c)) {
					h.fail(c, errModuleOff)
					return
				}
				if v.Person.Role != core.RoleOwner {
					c.Next()
					return
				}
			}
		}
		owner(c)
	}
}

// peekValues reads the "values" of a setup write and puts the body back for putSetup, which decodes and checks it
// properly. Anything it cannot read is no values.
func peekValues(c *gin.Context) map[string]string {
	r := c.Request
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(raw), r.Body))
	var body valuesBody
	if err != nil || len(raw) > maxBody || json.Unmarshal(raw, &body) != nil {
		return nil
	}
	return body.Values
}

// writableModule is usableModule for a setup read or write: it also returns a person-scoped module hidden from the
// account, or one the owner left the viewer out of, when the viewer's own setup of it is connected, so that they can
// read their state and sign out of it. Anyone else gets the 404 of a module that does not exist.
func (h *Handler) writableModule(c *gin.Context) (core.Module, contract.Manifest, bool) {
	id := core.ModuleID(c.Param("id"))
	if !modules.ValidID(id) {
		h.fail(c, errNoModule)
		return core.Module{}, contract.Manifest{}, false
	}
	m, man, err := h.Modules.Get(c.Request.Context(), id)
	switch {
	case errors.Is(err, core.ErrNotFound):
		h.fail(c, errNoModule)
		return core.Module{}, contract.Manifest{}, false
	case err != nil:
		h.fail(c, err)
		return core.Module{}, contract.Manifest{}, false
	}
	use, err := h.usable(c, m)
	if err != nil {
		h.fail(c, err)
		return core.Module{}, contract.Manifest{}, false
	}
	if use || personScope(man) && h.connected(c, m.ID) {
		return m, man, true
	}
	h.fail(c, errNoModule)
	return core.Module{}, contract.Manifest{}, false
}

// signOut reports whether values clear every setup key of the manifest but its code fields (which a PUT never
// carries): the disconnect, "forget me" for a person-scoped module.
func signOut(man contract.Manifest, values map[string]string) bool {
	keys := 0
	for _, f := range man.Setup {
		if f.Type == contract.FieldCode {
			continue
		}
		keys++
		if v, ok := values[f.Key]; !ok || v != "" {
			return false
		}
	}
	return keys > 0 && len(values) == keys
}

// putSetup is PUT /api/account/modules/{id}/setup: the owner's for an account-scoped setup, each person's own for a
// person-scoped one (the identity token names the viewer; no parameter names another person). A person-scoped
// module switched off or hidden for the account, or one the owner left the viewer out of, takes a sign-out only, from
// anyone of the account, the owner included (for a hidden one, or from a person left out, only from a person whose
// setup is connected); anything else there is 403 module_off.
// The values go to the module only: the hub never stores, logs, audits or echoes them. A sealed field takes "" or a
// sealed value only, so a plaintext never leaves the hub; a code field (the module's to fill) takes nothing.
func (h *Handler) putSetup(c *gin.Context) {
	m, man, ok := h.writableModule(c)
	if !ok {
		return
	}
	if !personScope(man) && viewer(c).Person.Role != core.RoleOwner {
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
		if typ == contract.FieldCode {
			h.fail(c, invalid(k+" is a code the module shows; a setup write never carries it"))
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
	if personScope(man) {
		may, err := h.Modules.May(ctx, v.Person, m.ID)
		if err != nil {
			h.fail(c, err)
			return
		}
		if !may && !signOut(man, body.Values) {
			h.fail(c, errModuleOff)
			return
		}
	}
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

// moduleStatus is GET /api/account/modules/{id}/status: contract.Status of the viewer's account. A person left out of
// the module gets the 404 of a module that does not exist.
func (h *Handler) moduleStatus(c *gin.Context) {
	m, man, ok := h.usableModule(c)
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
// viewer's account: all of them for the owner, so they can switch one on, only the enabled ones the owner did not
// leave them out of for a member (modules.AllowedBy). The owner's modules also say who in the family may use them
// ("access"); a member's never do. healthy is the deployer's view (the module runs); the status route asks the
// module. "leaving" lists the person-scoped modules the viewer can only sign out of (leaving); a failed lookup of them
// leaves it empty rather than failing the whole page.
func (h *Handler) AccountFields(ctx context.Context, v core.Viewer) (map[string]any, error) {
	mods, err := h.Modules.List(ctx)
	if err != nil {
		return nil, err
	}
	switches, err := h.Modules.Switches(ctx, v.Account.ID)
	if err != nil {
		return nil, err
	}
	pinned, err := h.Store.TabPins().Pinned(ctx, v.Account.ID, v.Person.ID)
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
		// am is a row of the viewer's own account (switches is Switches(v.Account.ID)), as AllowedBy needs: its zero
		// row is the whole family.
		if !modules.AllowedBy(am, v.Person) {
			continue // a person left out of the module sees no card of it (the owner never is)
		}
		var tab *accountTabJSON
		if man.Tab != nil {
			tab = &accountTabJSON{Tab: *man.Tab, Pinned: slices.Contains(pinned, m.ID)}
		}
		var access *accessJSON
		if v.Person.Role == core.RoleOwner {
			access = accessOf(am.Access) // a module without a row is the whole family
		}
		out = append(out, accountModuleJSON{ID: m.ID, Name: m.Name, Description: man.Description,
			Enabled: am.Enabled, Configured: am.Configured, Healthy: m.State == core.ModuleRunning,
			MCPURL: h.Site.PublicURL + core.MCPPaths.Path(m.ID), HasSetup: len(man.Setup) > 0, SetupScope: man.SetupScope,
			SetupSteps: man.SetupSteps, SetupErrors: man.SetupErrors, Tab: tab, Access: access})
	}
	leaving, err := h.leaving(ctx, v, mods, switches)
	if err != nil {
		// Only the sign-out rows are missing: the page still loads, and the next read tries again.
		h.log.Warn("admin: cannot list the modules to sign out of", zap.Error(err))
		leaving = []leavingJSON{}
	}
	people, err := h.Store.People().ListByAccount(ctx, v.Account.ID)
	if err != nil {
		return nil, fmt.Errorf("admin: list the people: %w", err)
	}
	return map[string]any{"modules": out, "leaving": leaving, "people_colors": peopleColors(people)}, nil
}

// peopleColors is GET /api/account's "people_colors": person id -> the contract.PeoplePalette index the hub gives
// that person of the family (core.FamilyColors), the same as contract.TabPerson.Color on the tabs.
func peopleColors(people []core.Person) map[string]int {
	out := make(map[string]int, len(people))
	for id, c := range core.FamilyColors(people) {
		out[string(id)] = c
	}
	return out
}

// leavingJSON is a person-scoped module the viewer can only sign out of: switched off or hidden for the account, or
// one the owner left the viewer out of, with the viewer's own setup still connected.
type leavingJSON struct {
	ID     core.ModuleID `json:"id"`
	Name   string        `json:"name"`
	Hidden bool          `json:"hidden"` // not visible to the account, or the viewer is left out of it
}

// leaving returns GET /api/account's "leaving": the person-scoped modules switched off or hidden for the viewer's
// account, or that the owner left the viewer out of, where the hub's record says the viewer's own setup is connected.
// A module the viewer is left out of is hidden, like one not visible to the account: its card says only that the
// service is no longer available.
func (h *Handler) leaving(ctx context.Context, v core.Viewer, mods []core.Module,
	switches map[core.ModuleID]core.AccountModule) ([]leavingJSON, error) {
	ids, err := h.Store.PersonSetups().ListByPerson(ctx, v.Account.ID, v.Person.ID)
	if err != nil {
		return nil, fmt.Errorf("admin: list the person setups: %w", err)
	}
	out := []leavingJSON{}
	for _, m := range mods {
		if !slices.Contains(ids, m.ID) {
			continue
		}
		man, err := modules.ManifestOf(m)
		// switches must be the viewer's own account's (AccountFields passes Switches(v.Account.ID)): AllowedBy reads
		// the zero row as the whole family.
		usable := modules.Visible(m, v.Account.ID) && modules.AllowedBy(switches[m.ID], v.Person)
		if err != nil || !personScope(man) || usable && switches[m.ID].Enabled {
			continue
		}
		out = append(out, leavingJSON{ID: m.ID, Name: m.Name, Hidden: !usable})
	}
	return out, nil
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
