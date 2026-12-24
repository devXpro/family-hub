package tunnels_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
)

// lanScope is one of the two tunnels the card serves, set up with a profile and two modules it may route.
type lanScope struct {
	name, path   string
	plain, fresh string // a session without step-up and one with it
	modA, modB   string
	route        func(t *testing.T, mod string) bool // whether mod's traffic reaches the home network now
}

// lanScopes are the hub's tunnel (modules routed whole) and a family's (the modules' workers routed).
func lanScopes(t *testing.T, e *env) []lanScope {
	t.Helper()
	e.module("portal", nil)
	e.module("school", nil)
	e.module("browser", nil, "browser")
	e.module("mail", nil, "mail")
	acc, owner := e.account("Family", false)
	_, super := e.account("Admins", true)
	for _, m := range []core.ModuleID{"browser", "mail"} {
		_, err := e.mods.SetVisibility(t.Context(), m, core.Visibility{All: true}, super.ID, "")
		require.NoError(t, err)
		require.NoError(t, e.mods.SetEnabled(t.Context(), acc.ID, m, true, owner.ID, ""))
	}
	hub := lanScope{name: "hub", path: "/api/admin/tunnel", plain: e.session(super, false),
		fresh: e.session(super, true), modA: "portal", modB: "school",
		route: func(t *testing.T, mod string) bool {
			t.Helper()
			for _, r := range e.dep.Last().Routes {
				if r.Source.Module == mod {
					return r.LAN
				}
			}
			return false
		}}
	fam := lanScope{name: "family", path: "/api/account/tunnel", plain: e.session(owner, false),
		fresh: e.session(owner, true), modA: "browser", modB: "mail",
		route: func(t *testing.T, mod string) bool {
			t.Helper()
			r, err := e.svc.RouteForWorker(t.Context(), acc.ID, core.ModuleID(mod))
			require.NoError(t, err)
			require.False(t, r.Direct(), "%s goes through the family's tunnel", mod)
			return r.LAN
		}}
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, hub.path+"/profile",
		map[string]string{"conf": conf("vpn.example.net:51820")}, hub.fresh).Code)
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, fam.path+"/profile",
		map[string]string{"conf": confWith("10.66.0.3/32", "home.example.net:51820")}, fam.fresh).Code)
	return []lanScope{hub, fam}
}

// TestGeneralLANRefused: the tunnel has no general home-network switch any more; a request that still sends one is a
// 400 that says where the switch is now, whatever its value, and changes nothing, the kill switch next to it neither.
func TestGeneralLANRefused(t *testing.T) {
	e := newEnv(t)
	for _, sc := range lanScopes(t, e) {
		for _, body := range []map[string]any{{"lan": true}, {"lan": false}, {"lan": nil},
			{"kill_switch": true, "lan": false}} {
			w := e.do(http.MethodPut, sc.path+"/settings", body, sc.fresh)
			require.Equal(t, http.StatusBadRequest, w.Code, "%s %v: %s", sc.name, body, w.Body.String())
			assert.Equal(t, "invalid", errCode(t, w))
			assert.Contains(t, w.Body.String(), "modules/{id}", "%s: it says where the switch is", sc.name)
		}
		s := decode[map[string]any](t, e.do(http.MethodGet, sc.path, nil, sc.fresh))
		assert.Equal(t, false, s["kill_switch"], "%s: nothing stored", sc.name)
		assert.NotContains(t, s, "lan", "%s: the state has no general switch", sc.name)

		w := e.do(http.MethodPut, sc.path+"/settings", map[string]any{"kill_switch": true}, sc.plain)
		require.Equal(t, http.StatusOK, w.Code, "%s: the kill switch alone: %s", sc.name, w.Body.String())
		assert.Equal(t, http.StatusBadRequest, e.do(http.MethodPut, sc.path+"/settings", map[string]any{},
			sc.plain).Code, "%s: an empty body", sc.name)
	}
}

// TestModuleLANOnlyItsOwn: a module's route reaches the home network only with its own lan true; false, null and
// absent are all closed, and nothing a client sent to the tunnel's general settings opens it.
func TestModuleLANOnlyItsOwn(t *testing.T) {
	e := newEnv(t)
	for _, sc := range lanScopes(t, e) {
		// What an older client would send to open the home network for every module: refused now, and in any case
		// it opens nothing.
		e.do(http.MethodPut, sc.path+"/settings", map[string]any{"lan": true}, sc.fresh)

		for _, body := range []map[string]any{{"on": true}, {"on": true, "lan": nil}, {"on": true, "lan": false}} {
			require.Equal(t, http.StatusOK, e.do(http.MethodPut, sc.path+"/modules/"+sc.modA, body, sc.fresh).Code)
			assert.False(t, sc.route(t, sc.modA), "%s %v: closed", sc.name, body)
			s := decode[map[string]any](t, e.do(http.MethodGet, sc.path, nil, sc.fresh))
			assert.Equal(t, false, moduleOf(t, s, sc.modA)["lan"], "%s %v: the row says closed", sc.name, body)
		}
		require.Equal(t, http.StatusOK, e.do(http.MethodPut, sc.path+"/modules/"+sc.modB,
			map[string]any{"on": true, "lan": true}, sc.fresh).Code)
		assert.True(t, sc.route(t, sc.modB), "%s: open with its own switch", sc.name)
		assert.False(t, sc.route(t, sc.modA), "%s: and only for that module", sc.name)
		s := decode[map[string]any](t, e.do(http.MethodGet, sc.path, nil, sc.fresh))
		assert.Equal(t, true, moduleOf(t, s, sc.modB)["lan"])
		assert.NotContains(t, moduleOf(t, s, sc.modB)["effective"], "lan", "no default to resolve")
		assert.NotContains(t, moduleOf(t, s, sc.modB)["defaults"], "lan", "no default to resolve")
	}
}

// TestModuleLANStepUp: a write after which a module's route reaches the home network where it did not before needs a
// fresh passkey, in both scopes, even where an older client had sent the general switch on; closing it, a module off
// with its switch on, and the same row again need none.
func TestModuleLANStepUp(t *testing.T) {
	e := newEnv(t)
	for _, sc := range lanScopes(t, e) {
		put := func(mod string, body map[string]any, tok string) *httptest.ResponseRecorder {
			return e.do(http.MethodPut, sc.path+"/modules/"+mod, body, tok)
		}
		stepUp := func(w *httptest.ResponseRecorder, msg string) {
			t.Helper()
			assert.Equal(t, http.StatusForbidden, w.Code, "%s: %s", sc.name, msg)
			assert.Equal(t, "step_up_required", errCode(t, w), "%s: %s", sc.name, msg)
		}
		e.do(http.MethodPut, sc.path+"/settings", map[string]any{"lan": true}, sc.fresh)

		require.Equal(t, http.StatusOK, put(sc.modA, map[string]any{"on": true}, sc.plain).Code,
			"%s: a module on opens nothing", sc.name)
		stepUp(put(sc.modA, map[string]any{"on": true, "lan": true}, sc.plain), "its own switch on")
		assert.False(t, sc.route(t, sc.modA), "%s: nothing stored", sc.name)
		require.Equal(t, http.StatusOK, put(sc.modA, map[string]any{"on": true, "lan": true}, sc.fresh).Code)
		assert.True(t, sc.route(t, sc.modA))
		assert.Equal(t, http.StatusOK, put(sc.modA, map[string]any{"on": true, "lan": true}, sc.plain).Code,
			"%s: the same row again opens nothing new", sc.name)
		assert.Equal(t, http.StatusOK, put(sc.modA, map[string]any{"on": true, "lan": false}, sc.plain).Code,
			"%s: closing needs none", sc.name)
		assert.False(t, sc.route(t, sc.modA))
		require.Equal(t, http.StatusOK, put(sc.modA, map[string]any{"on": true, "lan": true}, sc.fresh).Code)
		assert.Equal(t, http.StatusOK, put(sc.modA, map[string]any{"on": true}, sc.plain).Code,
			"%s: absent closes, without a passkey", sc.name)
		assert.False(t, sc.route(t, sc.modA))

		assert.Equal(t, http.StatusOK, put(sc.modB, map[string]any{"on": false, "lan": true}, sc.plain).Code,
			"%s: a module off reaches nothing", sc.name)
		stepUp(put(sc.modB, map[string]any{"on": true, "lan": true}, sc.plain), "now it would")
		assert.Equal(t, http.StatusNotFound, put("nothing", map[string]any{"on": true, "lan": true}, sc.plain).Code,
			"%s: no module: 404 before any passkey", sc.name)
	}
}

// moduleOf is module id's row in a state read as JSON.
func moduleOf(t *testing.T, s map[string]any, id string) map[string]any {
	t.Helper()
	mods, _ := s["modules"].([]any)
	for _, m := range mods {
		if row, _ := m.(map[string]any); row["id"] == id {
			return row
		}
	}
	require.Failf(t, "no row", "module %s", id)
	return nil
}
