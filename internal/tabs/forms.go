package tabs

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/internal/httpx"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/confirm"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

// The forms of a module's tab (docs/CONTRACT.md, "Forms"; docs/DESIGN.md §8.9): the hub's apps draw the manifest's
// form, ask the module what it needs now, and send it the values through these routes. The hub checks the shape of the
// values, never their meaning, and keeps, logs and audits none of them.

// codeFormRefused is the code of a module's refusal of a form; the module's own code is in "code".
const codeFormRefused = "form_refused"

// codeDeviceRequired is the 403 of a form with fields sealed to the device sent by anything but the app: only the app
// on the person's iPhone seals to the device (the code of a confirmation the web cannot approve, too).
const codeDeviceRequired = "device_required"

// DeviceKeys is what the forms need of the people's device keys (docs/PUSH.md, "Device keys"); *notify.Service is
// one.
type DeviceKeys interface {
	// AgreeKIDs are the key ids of the key agreement keys of person p's phones in account a, sorted.
	AgreeKIDs(ctx context.Context, a core.AccountID, p core.PersonID) ([]string, error)
	// HoldsAgreeKey reports whether kid is one of them.
	HoldsAgreeKey(ctx context.Context, a core.AccountID, p core.PersonID, kid string) (bool, error)
}

// maxFormBody caps the body of a form: FormMaxFields values of FormMaxValueBytes each, with room for JSON's escapes.
const maxFormBody = 256 << 10

// formFieldJSON is a field of a form as the apps get it: the manifest's field, and the module's prefill of it.
type formFieldJSON struct {
	Key          string            `json:"key"`
	Label        map[string]string `json:"label"`
	Type         string            `json:"type"`
	Required     bool              `json:"required"`
	Seal         string            `json:"seal,omitempty"`
	Autocomplete string            `json:"autocomplete,omitempty"`
	// Scan and Pins are the field's contract.SetupField.Scan and Pins, for the iPhone app (the web ignores them).
	Scan string `json:"scan,omitempty"`
	Pins string `json:"pins,omitempty"`
	// Options are the options of a choice or people field, labels already in the request's language: the module's per
	// opening ones (contract.FormState.Options) when it sent any for the field, else the manifest's static ones.
	Options []contract.FormOption `json:"options,omitempty"`
	Value   string                `json:"value,omitempty"`
	// Help is the manifest's help line under the input (contract.SetupField.Help), language code -> text.
	Help map[string]string `json:"help,omitempty"`
}

// formJSON is GET .../forms/{form}: the manifest's form, every text as a language map, merged with the module's
// contract.FormState.
type formJSON struct {
	ID          string            `json:"id"`
	Title       map[string]string `json:"title"`
	Description map[string]string `json:"description,omitempty"`
	Submit      map[string]string `json:"submit,omitempty"`
	Fields      []formFieldJSON   `json:"fields"`
	Key         *contract.SealKey `json:"key,omitempty"`
	Notice      string            `json:"notice,omitempty"`
	Device      *formDeviceJSON   `json:"device,omitempty"`
	// Bundle is the module's stored bundle offered for the sealed prefill (contract.FormState.Bundle), to the app's
	// session only and only when prefillBundle takes it.
	Bundle *contract.FormBundle `json:"bundle,omitempty"`
}

// formDeviceJSON is what the app needs to fill a form with fields sealed to the device (docs/CONTRACT.md, "Sealed to
// the device"), given to the app's session only: the key ids (confirm.KID) of the agree keys of the person's phones,
// the keys the hub takes a bundle sealed to, [] when none. The app seals to its own key, never to one it is sent:
// these are ids, no keys. When its own key's id is not among them, the hub would refuse its bundle, so it asks the
// person to set the phone up for confirmations before anything is typed.
type formDeviceJSON struct {
	Agree []string `json:"agree"`
}

// formRefusedJSON is the 422 of a module's refusal of a form: its sentence, the field it is about, and its code.
type formRefusedJSON struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
	Code    string `json:"code,omitempty"`
}

// formBody is the body of POST .../forms/{form}. Bundle is the submission's fields sealed to the device
// (contract.FormRequest.Bundle), passed to the module as it came once checkBundle took it.
type formBody struct {
	Values  map[string]string `json:"values"`
	Section string            `json:"section"`
	Row     string            `json:"row"`
	Action  string            `json:"action"`
	Bundle  string            `json:"bundle"`
}

// getForm is GET /api/account/modules/{id}/forms/{form}?lang=<tag>&section=<id>&row=<id>&action=<id>: the form for
// the viewer, opened by that action (section and row empty for an action of the document). It shares the tab's read
// limit, and has an ETag as the tab's (rev.go). 200 formJSON, with "device" for the app's session when the form has fields sealed to the device, and the
// module's offered "bundle" for the app's session when prefillBundle takes it (never a browser's); 422
// form_refused when the module will not open it now.
func (h *Handler) getForm(c *gin.Context) {
	m, man, ok := h.tabModule(c)
	if !ok {
		return
	}
	id, form, ok := formOf(c, man)
	if !ok {
		return
	}
	opener := contract.TabActionRequest{Section: c.Query("section"), Row: c.Query("row"), Action: c.Query("action")}
	if !contract.ValidTabActionRequest(opener) {
		fail(c, http.StatusBadRequest, codeInvalid, idsMessage)
		return
	}
	if !h.admitRead(c) {
		return
	}
	st, err := h.Caller.Form(c.Request.Context(), m, viewer(c), langOf(c.Query("lang")), id, form, opener)
	if refusal, ok := errors.AsType[*gateway.FormRefusal](err); ok {
		failForm(c, refusal)
		return
	}
	if err != nil {
		h.failCall(c, m, err)
		return
	}
	out := formJSON{ID: id, Title: form.Title, Description: form.Description, Submit: form.Submit,
		Fields: make([]formFieldJSON, 0, len(form.Fields)), Key: st.Key, Notice: st.Notice}
	colors := h.colorsOf(c.Request.Context(), viewer(c).Account.ID)
	for _, f := range form.Fields {
		value := st.Values[f.Key]
		if f.Pins != "" && value != "" {
			// A module never prefills a pins field: the phone must keep only what the person entered on it.
			value = ""
			h.warnPinsPrefill(m, id, f.Key)
		}
		options := fieldOptions(f, st.Options[f.Key], langOf(c.Query("lang")))
		if f.Type == contract.FieldPeople {
			colors.options(options)
		}
		out.Fields = append(out.Fields, formFieldJSON{Key: f.Key, Label: f.Label, Type: f.Type, Required: f.Required,
			Seal: f.Seal, Autocomplete: f.Autocomplete, Scan: f.Scan, Pins: f.Pins, Options: options, Value: value,
			Help: f.Help})
	}
	if sealsToDevice(form) && fromApp(c) {
		v := viewer(c)
		kids, err := h.agreeKIDs(c.Request.Context(), v.Account.ID, v.Person.ID)
		if err != nil {
			if httpx.ClientGone(c, h.log, err) {
				return
			}
			h.log.Error("tabs: cannot read the device keys", zap.String("module", string(m)), zap.Error(err))
			fail(c, http.StatusInternalServerError, codeInternal, "internal error")
			return
		}
		out.Device = &formDeviceJSON{Agree: kids}
	}
	if fromApp(c) {
		out.Bundle = h.prefillBundle(m, id, man, form, out.Fields, st.Bundle)
	}
	h.serveDoc(c, m, revForm, []string{id, opener.Section, opener.Row, opener.Action}, langOf(c.Query("lang")), out)
}

// prefillBundle is the bundle a module offered with a form's state (docs/CONTRACT.md, "Sealed prefill") as the hub
// passes it to the app's session: kept when confirm.PrefillProblem finds nothing wrong with its shape, against the
// values as the hub passes them on (a dropped pins prefill included), else dropped and logged once per module, form
// and rule, never with its content. The caller passes it to the app's session only; a browser never gets one.
func (h *Handler) prefillBundle(m core.ModuleID, id string, man contract.Manifest, form contract.Form,
	fields []formFieldJSON, b *contract.FormBundle) *contract.FormBundle {
	if b == nil {
		return nil
	}
	values := make(map[string]string, len(fields))
	for _, f := range fields {
		values[f.Key] = f.Value
	}
	rule := confirm.PrefillProblem(man.Forms, form, values, *b)
	if rule == "" {
		return b
	}
	if _, seen := h.pinsWarned.LoadOrStore(string(m)+"/"+id+"/bundle:"+rule, struct{}{}); !seen {
		h.log.Warn("tabs: a module offered a bundle the hub does not pass on (docs/CONTRACT.md, \"Sealed prefill\")",
			zap.String("module", string(m)), zap.String("form", id), zap.String("rule", rule))
	}
	return nil
}

// fieldOptions are the options to show for field f: the module's per-opening options when it sent any, else f's static
// ones with their labels in lang. Nil for a field that is neither a choice nor a people field.
func fieldOptions(f contract.SetupField, opened []contract.FormOption, lang string) []contract.FormOption {
	if f.Type != contract.FieldChoice && f.Type != contract.FieldPeople {
		return nil
	}
	if len(opened) > 0 {
		return opened
	}
	out := make([]contract.FormOption, 0, len(f.Options))
	for _, o := range f.Options {
		out = append(out, contract.FormOption{ID: o.ID, Label: pickLabel(o.Label, lang), Emoji: o.Emoji})
	}
	return out
}

// pickLabel is the text of a language map in lang: the exact tag, then its language ("pt-BR" -> "pt"), then English.
func pickLabel(texts map[string]string, lang string) string {
	if t, ok := texts[lang]; ok {
		return t
	}
	if base, _, found := strings.Cut(lang, "-"); found {
		if t, ok := texts[base]; ok {
			return t
		}
	}
	return texts["en"]
}

// warnPinsPrefill logs once per module, form and field that a module prefilled a pins field, which the hub drops.
func (h *Handler) warnPinsPrefill(m core.ModuleID, form, field string) {
	if _, seen := h.pinsWarned.LoadOrStore(string(m)+"/"+form+"/"+field, struct{}{}); seen {
		return
	}
	h.log.Warn("tabs: a module prefilled a pins field, dropped (docs/CONTRACT.md, \"Scan and pins\")",
		zap.String("module", string(m)), zap.String("form", form), zap.String("field", field))
}

// agreeKIDs is DeviceKeys.AgreeKIDs, [] without device keys.
func (h *Handler) agreeKIDs(ctx context.Context, a core.AccountID, p core.PersonID) ([]string, error) {
	if h.Keys == nil {
		return []string{}, nil
	}
	kids, err := h.Keys.AgreeKIDs(ctx, a, p)
	if kids == nil {
		kids = []string{}
	}
	return kids, err
}

// postForm is POST /api/account/modules/{id}/forms/{form}?lang=<tag> with
// {"values","section","row","action","bundle"?}: sends the module what the viewer filled in. Before the module is
// asked, every key must be a field of the form, every value at most contract.FormMaxValueBytes of text, a sealed
// field's "" or sealed (so a plaintext never leaves the hub), a datetime field's "" or a date-time
// contract.ParseDatetime takes, the ids those of an action, and the bundle as checkBundle says. A form with fields
// sealed to the device takes nothing but the app's session (403 device_required), and never a value of such a field
// in values. 200 {document?, document_rev?, toast?, confirm?, live?} and, with page=1, the row's page, as for a tab
// action (answer); 422 form_refused with the
// module's sentence. CSRF and the write limit run before, as for every write under /api/account.
func (h *Handler) postForm(c *gin.Context) {
	started := time.Now() // an answer may name only a confirmation taken from now on (passConfirm)
	m, man, ok := h.tabModule(c)
	if !ok {
		return
	}
	id, form, ok := formOf(c, man)
	if !ok {
		return
	}
	if sealsToDevice(form) && !fromApp(c) {
		fail(c, http.StatusForbidden, codeDeviceRequired, "only the Family Hub app on an iPhone fills this form in")
		return
	}
	var body formBody
	if !decodeBodyMax(c, &body, maxFormBody) {
		return
	}
	opener := contract.TabActionRequest{Section: body.Section, Row: body.Row, Action: body.Action}
	if !contract.ValidTabActionRequest(opener) {
		fail(c, http.StatusBadRequest, codeInvalid, idsMessage)
		return
	}
	if msg := checkValues(form, body.Values); msg != "" {
		fail(c, http.StatusBadRequest, codeInvalid, msg)
		return
	}
	if body.Bundle != "" {
		msg, err := h.checkBundle(c.Request.Context(), viewer(c), form, body)
		if err != nil {
			if httpx.ClientGone(c, h.log, err) {
				return
			}
			h.log.Error("tabs: cannot read the device keys", zap.String("module", string(m)), zap.Error(err))
			fail(c, http.StatusInternalServerError, codeInternal, "internal error")
			return
		}
		if msg != "" {
			fail(c, http.StatusBadRequest, codeInvalid, msg)
			return
		}
	}
	res, err := h.Caller.FormSubmit(c.Request.Context(), m, viewer(c), langOf(c.Query("lang")), id, form,
		contract.FormRequest{Values: body.Values, Section: body.Section, Row: body.Row, Action: body.Action,
			Bundle: body.Bundle})
	if refusal, ok := errors.AsType[*gateway.FormRefusal](err); ok {
		failForm(c, refusal)
		return
	}
	if err != nil {
		h.failCall(c, m, err)
		return
	}
	h.answer(c, m, started, langOf(c.Query("lang")), body.Section, body.Row, res)
}

// checkBundle checks the bundle of a submission to form by viewer v (docs/CONTRACT.md, "Sealed to the device") and
// returns what is wrong, or "": the form has a field sealed to the device; the bundle has the shape and the size of
// one, a 64-byte signature included (confirm.ValidBundle: only the phone holds the key that verifies it); it has room
// for the text fields of the submission it binds (confirm.BundleHolds: the hub cannot open it, the phone checks the
// bound values exactly); and it is sealed to the agree key of one of the person's phones (DeviceKeys.HoldsAgreeKey).
// The answers still say "iPhones", as the iPhone app shows them; an Android app shows its own words.
// The answer never names a value or the bundle. The values were checked before (checkValues), so no field sealed to
// the device is among them.
func (h *Handler) checkBundle(ctx context.Context, v core.Viewer, form contract.Form, body formBody) (string, error) {
	if !sealsToDevice(form) {
		return "this form has no field sealed to the device: send no bundle", nil
	}
	if !confirm.ValidBundle(body.Bundle) {
		return "the bundle must be " + confirm.DevicePrefix + "<kid>.<ciphertext>.<signature>, at most " +
			strconv.Itoa(confirm.DeviceMaxValueLen) + " characters", nil
	}
	if !confirm.BundleHolds(body.Bundle, boundValues(form, body.Values)) {
		return "the bundle has no room for the text fields it must bind", nil
	}
	if h.Keys == nil {
		return "the bundle must be sealed to the key of one of your iPhones", nil
	}
	held, err := h.Keys.HoldsAgreeKey(ctx, v.Account.ID, v.Person.ID, confirm.BundleKID(body.Bundle))
	if err != nil {
		return "", err
	}
	if !held {
		return "the bundle must be sealed to the key of one of your iPhones", nil
	}
	return "", nil
}

// boundValues are the values a submission's bundle binds (confirm.Bundle.Bound): its text fields that are not empty.
func boundValues(form contract.Form, values map[string]string) map[string]string {
	bound := make(map[string]string)
	for _, f := range form.Fields {
		if v := values[f.Key]; f.Type == contract.FieldText && v != "" {
			bound[f.Key] = v
		}
	}
	return bound
}

// sealsToDevice reports whether form has a field sealed to the device.
func sealsToDevice(form contract.Form) bool {
	for _, f := range form.Fields {
		if f.Seal == contract.SealDevice {
			return true
		}
	}
	return false
}

// fromApp reports whether the request comes with the session of the hub's own app, the only client that seals to a
// device; a browser's session does not.
func fromApp(c *gin.Context) bool { return viewer(c).Session.Kind == gk.SessionApp }

// formOf finds form {form} among the manifest's forms, or answers 404 not_found and reports false.
func formOf(c *gin.Context, man contract.Manifest) (string, contract.Form, bool) {
	id := c.Param("form")
	form, ok := man.Forms[id]
	if !ok {
		fail(c, http.StatusNotFound, codeNotFound, "no such form")
		return "", contract.Form{}, false
	}
	return id, form, true
}

// checkValues checks the values sent for form and returns what is wrong, or "". The answer names a key of the form at
// most, never a value. A choice or people value must name options of the manifest's when the field has them; the hub
// keeps no state of the options a module offered per opening, so the module checks those itself.
func checkValues(form contract.Form, values map[string]string) string {
	fields := make(map[string]contract.SetupField, len(form.Fields))
	for _, f := range form.Fields {
		fields[f.Key] = f
	}
	for k, v := range values {
		f, known := fields[k]
		limit := contract.FormMaxValueBytes
		if f.Type == contract.FieldTextarea {
			limit = contract.FormMaxTextareaBytes
		}
		switch {
		case !known:
			return strconv.Quote(clipKey(k)) + " is not a field of this form"
		case f.Seal == contract.SealDevice:
			return k + " is sealed to the device: it travels in the bundle, never in values"
		case len(v) > limit || !utf8.ValidString(v):
			return "the value of " + k + " is too long or not text"
		case f.Type == contract.FieldSealed && !sealed.Valid(v):
			return "the value of " + k + " must be sealed on the device"
		case f.Type == contract.FieldDatetime && !contract.ValidDatetime(v):
			return "the value of " + k + " must be an RFC 3339 date-time with a UTC offset"
		case f.Type == contract.FieldTextarea && !contract.ValidFormValue(f, v, nil):
			return "the value of " + k + " must be at most " + strconv.Itoa(contract.FormMaxTextarea) + " characters"
		case f.Type == contract.FieldEmoji && !contract.ValidFormValue(f, v, nil):
			return "the value of " + k + " must be one emoji"
		case f.Type == contract.FieldChoice && !contract.ValidFormValue(f, v, contract.StaticOptionIDs(f)):
			return "the value of " + k + " must be the id of one of its options"
		case f.Type == contract.FieldPeople && !contract.ValidFormValue(f, v, contract.StaticOptionIDs(f)):
			return "the value of " + k + " must be option ids joined by commas, at most " +
				strconv.Itoa(contract.FormMaxOptions) + ", without repeats"
		}
	}
	return ""
}

// clipKey cuts an unknown key to 64 bytes for the answer.
func clipKey(k string) string {
	if len(k) <= 64 {
		return k
	}
	for i := 64; i > 0; i-- {
		if utf8.RuneStart(k[i]) {
			return k[:i]
		}
	}
	return ""
}

// failForm answers a module's refusal of a form: 422 form_refused with its sentence, its field and its code.
func failForm(c *gin.Context, r *gateway.FormRefusal) {
	c.AbortWithStatusJSON(http.StatusUnprocessableEntity, formRefusedJSON{Error: codeFormRefused, Message: r.Message,
		Field: r.Field, Code: r.FormRefusal.Error})
}
