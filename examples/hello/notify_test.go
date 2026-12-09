package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

func TestNoteSendQueuesAnAlertForTheCaller(t *testing.T) {
	ts, signer := start(t)
	a := connect(t, ts, signer, "acc_a")
	out := func(query string) contract.Outbox {
		status, body := hubCall(t, ts, signer, http.MethodGet, contract.PathOutbox+query, contract.ScopeOutbox, "", "", nil)
		require.Equal(t, http.StatusOK, status, string(body))
		var box contract.Outbox
		require.NoError(t, json.Unmarshal(body, &box))
		return box
	}
	assert.Empty(t, out("?wait=0").Items)

	assert.Contains(t, callText(t, a, "note_send", map[string]any{"text": "  pick up Bella at 15:00  "}), "Sent")
	box := out("?wait=0")
	require.Len(t, box.Items, 1)
	it := box.Items[0]
	assert.Equal(t, "acc_a", it.Account)
	assert.Equal(t, "per_acc_a", it.Person, "the caller, as the identity names them")
	assert.Equal(t, contract.NotifyAlert, it.Kind)
	assert.Equal(t, "pick up Bella at 15:00", it.Body)
	assert.NotEmpty(t, it.Title)
	assert.Empty(t, it.URL, "a tap opens the module's tab")
	assert.True(t, strings.HasPrefix(it.ID, "note-send:"))
	_, err := time.Parse(time.RFC3339, it.CreatedAt)
	require.NoError(t, err)

	// A second call is a second item; an acknowledged item is gone.
	callText(t, a, "note_send", map[string]any{"text": "again"})
	box = out("")
	require.Len(t, box.Items, 2)
	assert.NotEqual(t, box.Items[0].ID, box.Items[1].ID)
	ack, err := json.Marshal(contract.OutboxAck{IDs: []string{box.Items[0].ID, "unknown"}})
	require.NoError(t, err)
	status, _ := hubCall(t, ts, signer, http.MethodPost, contract.PathOutboxAck, contract.ScopeOutbox, "", "", ack)
	assert.Equal(t, http.StatusNoContent, status)
	box = out("")
	require.Len(t, box.Items, 1)
	assert.Equal(t, "again", box.Items[0].Body)
}

func TestNoteSendRefusesBadNotes(t *testing.T) {
	ts, signer := start(t)
	a := connect(t, ts, signer, "acc_a")
	for _, text := range []string{"", "   ", strings.Repeat("x", contract.ItemMaxBody+1)} {
		res, err := a.CallTool(t.Context(), &mcp.CallToolParams{Name: "note_send", Arguments: map[string]any{"text": text}})
		require.NoError(t, err)
		assert.True(t, res.IsError, "%d characters", len(text))
	}
	status, body := hubCall(t, ts, signer, http.MethodGet, contract.PathOutbox, contract.ScopeOutbox, "", "", nil)
	require.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"items":[]}`, string(body))
	// The longest note the contract allows goes through.
	callText(t, a, "note_send", map[string]any{"text": strings.Repeat("я", contract.ItemMaxBody)})
}

func TestDeletingAnAccountDropsItsQueuedItems(t *testing.T) {
	ts, signer := start(t)
	callText(t, connect(t, ts, signer, "acc_a"), "note_send", map[string]any{"text": "a"})
	callText(t, connect(t, ts, signer, "acc_b"), "note_send", map[string]any{"text": "b"})
	status, _ := hubCall(t, ts, signer, http.MethodDelete, contract.PathAccount, contract.ScopeDelete, "acc_a", "", nil)
	require.Equal(t, http.StatusNoContent, status)
	_, body := hubCall(t, ts, signer, http.MethodGet, contract.PathOutbox, contract.ScopeOutbox, "", "", nil)
	var box contract.Outbox
	require.NoError(t, json.Unmarshal(body, &box))
	require.Len(t, box.Items, 1)
	assert.Equal(t, "acc_b", box.Items[0].Account)
}

func TestNotifyResultTakesAnyWellFormedResult(t *testing.T) {
	ts, signer := start(t)
	for _, res := range []contract.NotifyResult{
		{ID: "never-heard-of", State: contract.ResultDelivered, At: "2026-12-01T10:00:00Z"},
		{ID: "x", State: contract.ResultRefused, Reason: contract.RefusedDisabled, At: "2026-12-01T10:00:00Z"},
	} {
		body, err := json.Marshal(res)
		require.NoError(t, err)
		status, _ := hubCall(t, ts, signer, http.MethodPost, contract.PathNotifyResult, contract.ScopeNotify, "acc_a", "", body)
		assert.Equal(t, http.StatusNoContent, status)
	}
	status, _ := hubCall(t, ts, signer, http.MethodPost, contract.PathNotifyResult, contract.ScopeNotify, "acc_a", "", []byte(`{`))
	assert.Equal(t, http.StatusBadRequest, status)
	body := []byte(`{"id":"x","state":"delivered","at":"2026-12-01T10:00:00Z"}`)
	for _, scope := range []string{"", contract.ScopeStatus, contract.ScopeOutbox} {
		status, _ = hubCall(t, ts, signer, http.MethodPost, contract.PathNotifyResult, scope, "acc_a", "", body)
		assert.Equal(t, http.StatusUnauthorized, status, "scope %q", scope)
	}
}
