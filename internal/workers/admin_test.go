package workers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

func init() { gin.SetMode(gin.TestMode) }

// call sends a request to the superadmin routes as the session's viewer.
func (e *tenv) call(method, path, body string) (int, map[string]any) {
	e.t.Helper()
	r := gin.New()
	e.s.RegisterRoutes(r)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (e *tenv) as(person core.PersonID, stepUp bool) {
	p := e.ppl[person]
	e.sess.mu.Lock()
	defer e.sess.mu.Unlock()
	e.sess.viewer = &core.Viewer{Person: p, Account: core.Account{ID: p.AccountID}}
	e.sess.stepUp = stepUp
}

// The superadmin sees each module's workers with the families' and people's names, never their ids, sets the limit
// within the manifest's max and stops a worker through the release; the writes need step-up and are audited.
func TestAdminRoutes(t *testing.T) {
	e := newTenv(t)
	a := e.mustCreate("per_member")
	const base = "/api/admin/modules/browser/workers"

	code, _ := e.call(http.MethodGet, base, "")
	assert.Equal(t, http.StatusUnauthorized, code, "no session")
	e.as("per_owner", true)
	code, _ = e.call(http.MethodGet, base, "")
	assert.Equal(t, http.StatusForbidden, code, "a family's owner is no superadmin")

	e.as("per_admin", false)
	code, got := e.call(http.MethodGet, base, "")
	require.Equal(t, http.StatusOK, code, "%v", got)
	assert.EqualValues(t, 2, got["limit"], "min(max, 2)")
	assert.EqualValues(t, 4, got["max"])
	workers := got["workers"].([]any)
	require.Len(t, workers, 1)
	w := workers[0].(map[string]any)
	assert.Equal(t, a.ID, w["id"])
	assert.Equal(t, "Family A", w["family"])
	assert.Equal(t, "Member", w["person"])
	assert.Equal(t, "running", w["state"])
	assert.NotContains(t, w, "account", "names, never ids")
	assert.Equal(t, []any{map[string]any{"worker": "browser", "limit": 2.0, "max": 4.0, "running": 1.0}}, got["kinds"])

	code, _ = e.call(http.MethodGet, "/api/admin/modules/notes/workers", "")
	assert.Equal(t, http.StatusNotFound, code, "a module without workers")
	code, _ = e.call(http.MethodGet, "/api/admin/modules/absent/workers", "")
	assert.Equal(t, http.StatusNotFound, code)

	// The limit: step-up first.
	code, got = e.call(http.MethodPut, base, `{"limit":3}`)
	assert.Equal(t, http.StatusForbidden, code)
	assert.Equal(t, "step_up_required", got["error"])
	e.as("per_admin", true)
	for _, bad := range []string{`{"limit":0}`, `{"limit":5}`, `{"limit":2,"worker":"camera"}`, `{"limit":"2"}`,
		`{"limit":2,"extra":1}`, `[]`, ``} {
		code, _ = e.call(http.MethodPut, base, bad)
		assert.Equal(t, http.StatusBadRequest, code, bad)
	}
	code, got = e.call(http.MethodPut, base, `{"limit":3}`)
	require.Equal(t, http.StatusOK, code, "%v", got)
	assert.EqualValues(t, 3, got["limit"])
	limits, err := e.store.WorkerLimits(t.Context(), "browser")
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"browser": 3}, limits)
	code, _ = e.call(http.MethodPut, base, `{"limit":4,"worker":"browser"}`)
	assert.Equal(t, http.StatusOK, code, "the kind by name")

	// Stop: the release flow, reason admin.
	code, got = e.call(http.MethodPost, base+"/"+a.ID+"/stop", "")
	require.Equal(t, http.StatusAccepted, code, "%v", got)
	assert.Equal(t, map[string]any{"id": a.ID, "state": "stopping"}, got)
	calls := e.waitReleases(1)
	assert.Equal(t, contract.ReleaseAdmin, calls[0].reason)
	code, _ = e.call(http.MethodPost, base+"/w-ffffffffffffffff/stop", "")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = e.call(http.MethodPost, "/api/admin/modules/notes/workers/"+a.ID+"/stop", "")
	assert.Equal(t, http.StatusNotFound, code, "another module's worker")
	e.as("per_admin", false)
	b := e.mustCreate("per_owner")
	code, _ = e.call(http.MethodPost, base+"/"+b.ID+"/stop", "")
	assert.Equal(t, http.StatusForbidden, code, "stop needs step-up")

	actions := map[string]int{}
	for _, entry := range e.audit.entries {
		actions[entry.Action]++
		assert.Equal(t, core.PersonID("per_admin"), entry.Actor)
		assert.Equal(t, "browser", entry.Target)
	}
	assert.Equal(t, map[string]int{ActionLimit: 2, ActionStop: 1}, actions)
}
