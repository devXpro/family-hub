package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The bundle's defences against what the security review found (docs/SECURITY.md, "Bundle door").

// TestBundleRefusesBatches: a JSON-RPC batch would run all its calls at once on one place in "all" (the SDK takes
// batches from a client that names no protocol version, i.e. 2025-03-26). The door refuses any batch with the
// protocol's invalid-request error before the SDK, and no module is called.
func TestBundleRefusesBatches(t *testing.T) {
	b := newBundleHarness(t, Options{})
	var msgs []string
	for i := range 4 {
		tool := "photos_album_list"
		if i%2 == 1 {
			tool = "notes_list"
		}
		msgs = append(msgs, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q}}`, i+1, tool))
	}
	for _, body := range []string{
		"[" + strings.Join(msgs, ",") + "]",
		" \r\n\t[" + msgs[0] + "]",
		`[]`,
	} {
		for _, version := range []string{"", "2025-03-26", "2025-06-18"} {
			a := b.rpc(t, "tok-all-alice", version, body)
			require.Equal(t, http.StatusBadRequest, a.status, "%s", a.body)
			assert.Equal(t, "application/json", a.header.Get("Content-Type"))
			var msg struct {
				JSONRPC string          `json:"jsonrpc"`
				ID      json.RawMessage `json:"id"`
				Error   struct {
					Code int `json:"code"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(a.body, &msg), "%s", a.body)
			assert.Equal(t, "2.0", msg.JSONRPC)
			assert.Equal(t, "null", string(msg.ID))
			assert.Equal(t, -32600, msg.Error.Code)
		}
	}
	assert.Empty(t, toolCalls(b.photos), "no module is called")
	assert.Empty(t, toolCalls(b.notes))
	assert.Empty(t, b.photos.requests(), "not even for the definitions")
	assert.Empty(t, b.notes.requests())

	// One call still works.
	a := b.rpc(t, "tok-all-alice", "", msgs[0])
	require.Equal(t, http.StatusOK, a.status, "%s", a.body)
	assert.Len(t, toolCalls(b.photos), 1)
}
