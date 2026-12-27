package alerts_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/alerts"
	"github.com/devXpro/family-hub/internal/core"
)

// TestSend: the hub's other admin alerts go to the saved chat, a quiet one without a sound; without settings they are
// ErrNotConfigured, and no error holds the token.
func TestSend(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/bot"+botToken+"/sendMessage", r.URL.Path)
		var body map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		mu.Lock()
		defer mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"ok":false,"description":"Bad Gateway"}`)
			return
		}
		got = append(got, body)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(srv.Close)
	st := admintest.NewStore()
	w := alerts.New(st, admintest.NewCaller(), nil, alerts.NewTelegram(srv.URL), nil, nil, alerts.Options{})

	require.ErrorIs(t, w.Send(t.Context(), "down", false), alerts.ErrNotConfigured)
	require.NoError(t, st.Settings().PutTelegram(t.Context(), core.TelegramSettings{BotToken: botToken, ChatID: chatID}))
	require.NoError(t, w.Send(t.Context(), "Family Hub: the hub tunnel is down", false))
	require.NoError(t, w.Send(t.Context(), "Family Hub: the hub tunnel is back", true))
	require.Len(t, got, 2)
	assert.Equal(t, map[string]any{"chat_id": chatID, "text": "Family Hub: the hub tunnel is down"}, got[0])
	assert.Equal(t, map[string]any{"chat_id": chatID, "text": "Family Hub: the hub tunnel is back",
		"disable_notification": true}, got[1])

	mu.Lock()
	fail = true
	mu.Unlock()
	err := w.Send(t.Context(), "x", false)
	require.Error(t, err)
	assert.False(t, strings.Contains(err.Error(), botToken), "the token is cut out")
}
