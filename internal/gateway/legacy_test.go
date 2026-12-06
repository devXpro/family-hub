package gateway

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The hub serves no REST door for legacy_rest. Module hello's manifest still says legacy_rest: true, and nothing is
// served for it: /legacy/<id>/… is the hub's 404 for every method and credential, no /api/v1 of a module is reachable through the hub, and nothing reaches the module.
func TestTheLegacyDoorIsGone(t *testing.T) {
	h := newHarness(t, Options{}, CallerOptions{})
	_, man, err := h.registry.Get(t.Context(), "hello")
	require.NoError(t, err)
	require.True(t, man.LegacyREST) //nolint:staticcheck // SA1019: the field the hub ignores is what this test is about

	for _, tt := range []struct{ method, path, auth string }{
		{http.MethodGet, "/legacy/hello/tools", "Bearer legacy-bob"},
		{http.MethodPost, "/legacy/hello/tools/note_add", "Bearer legacy-bob"},
		{http.MethodGet, "/legacy/hello/attachments/doc-12", "Bearer tok-alice"},
		{http.MethodDelete, "/legacy/hello/x", ""},
		{http.MethodGet, "/api/hello/v1/tools", "Bearer tok-alice"},
		{http.MethodGet, "/api/hello/v1/tools", "Bearer tok-memo-hello"},
	} {
		a := h.do(t, h.request(t, tt.method, tt.path, tt.auth, strings.NewReader(`{}`)))
		assert.Equal(t, http.StatusNotFound, a.status, "%s %s: %s", tt.method, tt.path, a.body)
	}
	assert.Empty(t, h.module.requests(), "nothing reaches the module")
	for _, e := range h.callEntries() {
		assert.NotEqual(t, "legacy", e.ContextMap()["door"])
	}
}
