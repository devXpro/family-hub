package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/devXpro/family-hub/pkg/contract"
)

// The tab (docs/CONTRACT.md, "Tabs"): the hub asks for a document about the person who looks, in their language, and
// draws it with its own components. The module describes: plain text, ids, actions; no markup.

const (
	sectionNotes = "notes"
	actionDelete = "delete"
	maxTabBody   = 4 << 10
)

// texts are the words of the tab in one language. A real module would keep a table for every language it speaks; the
// hub's languages are many, so an answer in English is always acceptable.
type texts struct {
	title, delete, confirm, deleted, emptyTitle, emptyText, gone string
}

var (
	english = texts{"Notes", "Delete", "Delete this note?", "Note deleted", "No notes yet",
		"Ask your assistant to add the first one.", "That note is already gone."}
	russian = texts{"Заметки", "Удалить", "Удалить эту заметку?", "Заметка удалена", "Заметок пока нет",
		"Попросите ассистента добавить первую.", "Эта заметка уже удалена."}
)

// textsFor picks the language of Accept-Language, which carries one tag.
func textsFor(acceptLanguage string) texts {
	if strings.HasPrefix(strings.ToLower(acceptLanguage), "ru") {
		return russian
	}
	return english
}

// serveTab answers GET /hub/v1/tab: the notes of the person's family as rows, newest first, each with a delete action.
func (s *store) serveTab(w http.ResponseWriter, r *http.Request) {
	c, _ := contract.ClaimsFromContext(r.Context())
	writeJSON(w, http.StatusOK, s.tabDocument(c.Account, textsFor(r.Header.Get("Accept-Language"))))
}

func (s *store) tabDocument(acc string, t texts) contract.TabDocument {
	greeting, notes := s.snapshot(acc)
	doc := contract.TabDocument{Version: contract.TabDocumentVersion, Title: t.title,
		Empty: &contract.TabEmpty{Title: t.emptyTitle, Text: t.emptyText}, Sections: []contract.TabSection{}}
	if len(notes) == 0 {
		return doc
	}
	rows := make([]contract.TabRow, 0, min(len(notes), contract.TabMaxRows))
	for i := len(notes) - 1; i >= 0 && len(rows) < contract.TabMaxRows; i-- {
		title, rest, _ := strings.Cut(notes[i].text, "\n")
		rows = append(rows, contract.TabRow{
			ID: notes[i].id, Emoji: "📝", Title: clip(strings.TrimSpace(title), contract.TabMaxText),
			Subtitle: clip(strings.TrimSpace(rest), contract.TabMaxSubtitle),
			Actions: []contract.TabAction{{ID: actionDelete, Title: t.delete, Style: contract.ActionDestructive,
				Confirm: t.confirm}},
		})
	}
	doc.Sections = append(doc.Sections, contract.TabSection{ID: sectionNotes, Title: greeting, Rows: rows})
	return doc
}

// serveTabAction answers POST /hub/v1/tab/action. It checks that the row and the action still exist for this family
// (the person's document may be minutes old) and answers the document as it is now.
func (s *store) serveTabAction(w http.ResponseWriter, r *http.Request) {
	c, _ := contract.ClaimsFromContext(r.Context())
	t := textsFor(r.Header.Get("Accept-Language"))
	var req contract.TabActionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTabBody)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid", "message": "the body is not a tab action"})
		return
	}
	if req.Section != sectionNotes || req.Action != actionDelete || !s.remove(c.Account, req.Row) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "gone", "message": t.gone})
		return
	}
	doc := s.tabDocument(c.Account, t)
	writeJSON(w, http.StatusOK, contract.TabActionResult{Document: &doc, Toast: t.deleted})
}

// clip cuts s to at most n characters, ending it with "…" when it had to cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
