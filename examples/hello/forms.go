package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/devXpro/family-hub/pkg/contract"
	"github.com/devXpro/family-hub/pkg/contract/sealed"
)

// The form (docs/CONTRACT.md, "Forms"): hub-module.yaml declares the form "note" with a text, a date-time and a sealed
// secret. The tab's "Add" (an action of the whole document) and each row's "Edit" open it; the hub's apps draw it,
// ask GET /hub/v1/forms/note what it needs now (the sealing key, and the row's values to edit), and send the values
// with POST /hub/v1/forms/note. The module checks the action and the values itself: the hub only checks their shape.

const (
	formNote    = "note"
	actionAdd   = "add"
	actionEdit  = "edit"
	fieldText   = "text"
	fieldWhen   = "when"
	fieldSecret = "secret"
)

// formTexts are the words of the form's answers. The sample answers in English; a module may answer in the language of
// Accept-Language.
var formTexts = struct {
	notice, added, saved, gone, empty, tooLong, when, keyExpired, secret, updateApp string
}{
	notice:     "A secret is sealed on your device: this module only learns that it opened.",
	added:      "Note added",
	saved:      "Note saved",
	gone:       "That note is already gone.",
	empty:      "Write something first.",
	tooLong:    "The note is too long.",
	when:       "Pick a date and a time.",
	keyExpired: "The form expired. Send it again.",
	secret:     "The secret could not be opened.",
	updateApp:  "Update the app to add or edit notes here.",
}

// sealKey is the module's sealing key, made the first time a form needs it. A real module replaces it regularly; a
// value sealed to a key it no longer holds is answered key_expired, and the apps fetch the new key.
func (s *store) sealKey() (*sealed.KeyPair, error) {
	s.keyOnce.Do(func() { s.key, s.keyErr = sealed.NewKeyPair() })
	return s.key, s.keyErr
}

// serveForm answers GET and POST /hub/v1/forms/{form}.
func (s *store) serveForm(w http.ResponseWriter, r *http.Request) {
	c, _ := contract.ClaimsFromContext(r.Context())
	if r.PathValue("form") != formNote {
		refuseForm(w, http.StatusNotFound, "not_found", "No such form.", "")
		return
	}
	key, err := s.sealKey()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal", "message": "no key"})
		return
	}
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		s.formState(w, c.Account, key, contract.TabActionRequest{Section: q.Get("section"), Row: q.Get("row"),
			Action: q.Get("action")})
		return
	}
	var req contract.FormRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, contract.MaxBodyBytes)).Decode(&req); err != nil {
		refuseForm(w, http.StatusBadRequest, "invalid", "The form could not be read.", "")
		return
	}
	s.formSubmit(w, c, key, req, textsFor(r.Header.Get("Accept-Language")))
}

// formState answers GET: the key for the sealed field, and the note's values when the form edits one. Only an action
// the person's tab has opens the form: "add" of the document, or "edit" of a note of the family that still exists.
func (s *store) formState(w http.ResponseWriter, acc string, key *sealed.KeyPair, opener contract.TabActionRequest) {
	pub := key.Public()
	st := contract.FormState{Key: &pub, Notice: formTexts.notice}
	switch {
	case opener == contract.TabActionRequest{Action: actionAdd}:
	case opener.Section == sectionNotes && opener.Action == actionEdit:
		n, ok := s.find(acc, opener.Row)
		if !ok {
			refuseForm(w, http.StatusNotFound, "gone", formTexts.gone, "")
			return
		}
		st.Values = map[string]string{fieldText: n.text}
		if n.when != "" {
			st.Values[fieldWhen] = n.when
		}
	default:
		refuseForm(w, http.StatusNotFound, "gone", formTexts.gone, "")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// formSubmit answers POST: it checks the action and every value (required, length, the date-time), opens the sealed
// secret and forgets it, then adds or changes the note and answers the tab as it is now.
func (s *store) formSubmit(w http.ResponseWriter, c contract.IdentityClaims, key *sealed.KeyPair, req contract.FormRequest,
	t texts) {
	opener := contract.TabActionRequest{Section: req.Section, Row: req.Row, Action: req.Action}
	edit := opener.Section == sectionNotes && opener.Action == actionEdit
	if opener != (contract.TabActionRequest{Action: actionAdd}) && !edit {
		refuseForm(w, http.StatusNotFound, "gone", formTexts.gone, "")
		return
	}
	text, err := checkNote(req.Values[fieldText])
	if err != nil {
		msg := formTexts.tooLong
		if strings.TrimSpace(req.Values[fieldText]) == "" {
			msg = formTexts.empty
		}
		refuseForm(w, http.StatusBadRequest, "invalid_text", msg, fieldText)
		return
	}
	when := req.Values[fieldWhen]
	if !contract.ValidDatetime(when) {
		refuseForm(w, http.StatusBadRequest, "invalid_when", formTexts.when, fieldWhen)
		return
	}
	secret := false
	if v := req.Values[fieldSecret]; v != "" {
		plain, err := sealed.OpenForm(key, v, c.Audience, c.Account, c.Subject, formNote, fieldSecret)
		switch {
		case errors.Is(err, sealed.ErrUnknownKey):
			refuseForm(w, http.StatusBadRequest, contract.FormErrorKeyExpired, formTexts.keyExpired, fieldSecret)
			return
		case err != nil:
			refuseForm(w, http.StatusBadRequest, "invalid_secret", formTexts.secret, fieldSecret)
			return
		}
		clear(plain) // a real module uses the secret here; the sample only needed to know that it opened
		secret = true
	}

	toast := formTexts.added
	if edit {
		toast = formTexts.saved
		if !s.update(c.Account, opener.Row, text, when, secret) {
			refuseForm(w, http.StatusNotFound, "gone", formTexts.gone, "")
			return
		}
	} else if _, err := s.addNote(c.Account, note{text: text, when: when, secret: secret}); err != nil {
		refuseForm(w, http.StatusConflict, "full", "Your family has too many notes.", "")
		return
	}
	doc := s.tabDocument(c.Account, t)
	writeJSON(w, http.StatusOK, contract.TabActionResult{Document: &doc, Toast: toast})
}

// refuseForm answers a refusal the apps show: message at field, or above the fields when field is "".
func refuseForm(w http.ResponseWriter, status int, code, message, field string) {
	writeJSON(w, status, contract.FormRefusal{Error: code, Message: message, Field: field})
}
