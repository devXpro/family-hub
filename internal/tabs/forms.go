package tabs

import (
	"errors"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/gateway"
	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

// The forms of a module's tab (docs/CONTRACT.md, "Forms"; docs/DESIGN.md §8.9): the hub's apps draw the manifest's
// form, ask the module what it needs now, and send it the values through these routes. The hub checks the shape of the
// values, never their meaning, and keeps, logs and audits none of them.

// codeFormRefused is the code of a module's refusal of a form; the module's own code is in "code".
const codeFormRefused = "form_refused"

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
	Value        string            `json:"value,omitempty"`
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
}

// formRefusedJSON is the 422 of a module's refusal of a form: its sentence, the field it is about, and its code.
type formRefusedJSON struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
	Code    string `json:"code,omitempty"`
}

// formBody is the body of POST .../forms/{form}. Bundle is read only to refuse it: this hub does not check bundles
// sealed to the device yet (contract.FormRequest.Bundle), so it passes none to a module.
type formBody struct {
	Values  map[string]string `json:"values"`
	Section string            `json:"section"`
	Row     string            `json:"row"`
	Action  string            `json:"action"`
	Bundle  string            `json:"bundle"`
}

// bundleMessage is the 400 of a bundle sealed to the device, which this hub does not check yet.
const bundleMessage = "this hub does not take values sealed to the device yet"

// getForm is GET /api/account/modules/{id}/forms/{form}?lang=<tag>&section=<id>&row=<id>&action=<id>: the form for
// the viewer, opened by that action (section and row empty for an action of the document). It shares the tab's read
// limit. 200 formJSON; 422 form_refused when the module will not open it now.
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
	for _, f := range form.Fields {
		out.Fields = append(out.Fields, formFieldJSON{Key: f.Key, Label: f.Label, Type: f.Type, Required: f.Required,
			Seal: f.Seal, Autocomplete: f.Autocomplete, Value: st.Values[f.Key]})
	}
	c.JSON(http.StatusOK, out)
}

// postForm is POST /api/account/modules/{id}/forms/{form}?lang=<tag> with {"values","section","row","action"}: sends
// the module what the viewer filled in. Before the module is asked, every key must be a field of the form, every value
// at most contract.FormMaxValueBytes of text, a sealed field's "" or sealed (so a plaintext never leaves the hub), a
// datetime field's "" or a date-time contract.ParseDatetime takes, and the ids those of an action; a bundle, and a
// value of a field sealed to the device, are refused until the hub checks bundles. 200 {document?,
// toast?}; 422 form_refused with the module's sentence. CSRF and the write limit run before, as for every write
// under /api/account.
func (h *Handler) postForm(c *gin.Context) {
	m, man, ok := h.tabModule(c)
	if !ok {
		return
	}
	id, form, ok := formOf(c, man)
	if !ok {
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
	if body.Bundle != "" {
		fail(c, http.StatusBadRequest, codeInvalid, bundleMessage)
		return
	}
	if msg := checkValues(form, body.Values); msg != "" {
		fail(c, http.StatusBadRequest, codeInvalid, msg)
		return
	}
	res, err := h.Caller.FormSubmit(c.Request.Context(), m, viewer(c), langOf(c.Query("lang")), id, form,
		contract.FormRequest{Values: body.Values, Section: body.Section, Row: body.Row, Action: body.Action})
	if refusal, ok := errors.AsType[*gateway.FormRefusal](err); ok {
		failForm(c, refusal)
		return
	}
	if err != nil {
		h.failCall(c, m, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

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
// most, never a value.
func checkValues(form contract.Form, values map[string]string) string {
	types := make(map[string]string, len(form.Fields))
	device := make(map[string]bool)
	for _, f := range form.Fields {
		types[f.Key] = f.Type
		device[f.Key] = f.Seal == contract.SealDevice
	}
	for k, v := range values {
		typ, known := types[k]
		switch {
		case !known:
			return strconv.Quote(clipKey(k)) + " is not a field of this form"
		case device[k]:
			return k + " is sealed to the device and never travels in values; " + bundleMessage
		case len(v) > contract.FormMaxValueBytes || !utf8.ValidString(v):
			return "the value of " + k + " is too long or not text"
		case typ == contract.FieldSealed && !sealed.Valid(v):
			return "the value of " + k + " must be sealed on the device"
		case typ == contract.FieldDatetime && !contract.ValidDatetime(v):
			return "the value of " + k + " must be an RFC 3339 date-time with a UTC offset"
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
