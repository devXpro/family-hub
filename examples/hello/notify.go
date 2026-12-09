package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/devXpro/family-hub/pkg/contract"
)

// Notifications (docs/CONTRACT.md, "Notifications"): the module never calls the hub. It writes an item to its outbox
// and the hub, which reads the outbox (the pkg/contract/outbox handler), delivers it to the person's phone and reports
// what became of it to POST /hub/v1/notify/result.

// send queues an alert for one person. The id is new for every call: a tool call is a new request, and nothing here
// could repeat it. A module that sends because of its own state (a reminder, its run) derives the id from that state
// instead, so that a retry after a crash writes the same item.
func (s *store) send(acc, person, body string) error {
	body = strings.TrimSpace(body)
	switch {
	case body == "":
		return errors.New("the note is empty")
	case utf8.RuneCountInString(body) > contract.ItemMaxBody:
		return fmt.Errorf("the note is longer than %d characters", contract.ItemMaxBody)
	}
	return s.out.Add(contract.OutboxItem{
		ID: "note-send:" + rand.Text(), Account: acc, Person: person, Kind: contract.NotifyAlert,
		Title: "A note for you", Body: body,
	})
}

// serveNotifyResult answers POST /hub/v1/notify/result. This module has nothing to do with the outcome of an alert;
// it answers 2xx for every well-formed result, as the contract asks, also for an id it does not know.
func serveNotifyResult(w http.ResponseWriter, r *http.Request) {
	var res contract.NotifyResult
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&res); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid", "message": "the body is not a result"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
