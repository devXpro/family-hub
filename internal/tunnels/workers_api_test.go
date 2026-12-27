package tunnels_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/tunnels"
	"github.com/devXpro/family-hub/pkg/contract"
)

// fakeWorkers records what the tunnels ask of the workers: a drain, with the endpoint of the drained tunnel's profile
// then (held when it does not open, gone without one) and its endpoint in the last state the deployer took (- for
// none), and the drain's done with both again.
type fakeWorkers struct {
	st      *tunnels.MemStore
	dep     *tunnels.FakeDeployer
	mu      sync.Mutex
	calls   []string
	workers []tunnels.RouteWorker // RouteWorkers' answer
}

func (f *fakeWorkers) DrainTunnel(ctx context.Context, tunnel string) func() {
	f.note(ctx, "drain", tunnel)
	var once sync.Once
	return func() { once.Do(func() { f.note(context.Background(), "done", tunnel) }) }
}

func (f *fakeWorkers) note(ctx context.Context, what, tunnel string) {
	stored := "gone"
	if recs, err := f.st.Tunnels(ctx); err == nil {
		for _, r := range recs {
			switch {
			case tunnels.WireID(r.Key) != tunnel:
			case r.Profile != nil:
				stored = r.Profile.EndpointHost
			case r.Unreadable:
				stored = "held"
			}
		}
	}
	sent := "-"
	if f.dep != nil {
		for _, t := range f.dep.Last().Tunnels {
			if t.ID == tunnel && t.WireGuard != nil {
				sent, _, _ = strings.Cut(t.WireGuard.Peer.Endpoint, ":")
			}
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, what+" "+tunnel+" "+stored+" "+sent)
}

func (f *fakeWorkers) Reroute(context.Context) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "reroute")
}

func (f *fakeWorkers) RouteWorkers(context.Context) ([]tunnels.RouteWorker, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.workers), nil
}

// take returns the calls so far and forgets them.
func (f *fakeWorkers) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

// A change of the tunnels that would move workers' traffic releases them: a new or removed profile of a tunnel waits
// for the workers through it to go first (the drain sees the profile still there, stored and sent), and no worker
// starts through it until the change is stored and sent (its done); every other change has the workers whose route
// is another now released (reroute). A refused upload and the same profile again move nothing.
func TestWorkersFollowTheTunnels(t *testing.T) {
	e := newEnv(t)
	fw := &fakeWorkers{st: e.tst, dep: e.dep}
	e.svc.Workers = fw
	acc, owner := e.account("Family", false)
	tok := e.session(owner, true)
	fam := tunnels.WireID(tunnels.AccountKey(acc.ID))
	put := func(c string) int {
		return e.do(http.MethodPut, "/api/account/tunnel/profile", map[string]string{"conf": c}, tok).Code
	}

	require.Equal(t, http.StatusOK, put(conf("home.example.net:51820")))
	assert.Equal(t, []string{"reroute"}, fw.take(), "a first profile: the workers of its modules are another way now")
	require.Equal(t, http.StatusOK, put(conf("home.example.net:51820")))
	assert.Equal(t, []string{"reroute"}, fw.take(), "the same profile again: no drain")
	require.Equal(t, http.StatusBadRequest, put(conf("192.168.1.1:51820")))
	assert.Empty(t, fw.take(), "a refused profile changes nothing")
	require.Equal(t, http.StatusOK, put(conf("other.example.net:51820")))
	assert.Equal(t, []string{"drain " + fam + " home.example.net home.example.net",
		"done " + fam + " other.example.net other.example.net", "reroute"}, fw.take(),
		"a new profile: its workers go while the old one still runs, and none starts until the new one is sent")

	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/account/tunnel/settings",
		map[string]any{"kill_switch": true}, tok).Code)
	assert.Equal(t, []string{"reroute"}, fw.take(), "a switch: the workers whose route it changes")

	require.Equal(t, http.StatusNoContent, e.do(http.MethodDelete, "/api/account/tunnel", nil, tok).Code)
	assert.Equal(t, []string{"drain " + fam + " other.example.net other.example.net", "done " + fam + " gone -",
		"reroute"}, fw.take(), "a removal: its workers go before the tunnel does")

	// The hub's tunnel the same way.
	_, super := e.account("Admins", true)
	superTok := e.session(super, true)
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/admin/tunnel/profile",
		map[string]string{"conf": confWith("10.66.0.3/32", "vpn.example.net:51820")}, superTok).Code)
	fw.take()
	require.Equal(t, http.StatusNoContent, e.do(http.MethodDelete, "/api/admin/tunnel", nil, superTok).Code)
	assert.Equal(t, []string{"drain hub vpn.example.net vpn.example.net", "done hub gone -", "reroute"}, fw.take())

	// A family tunnel the compile leaves out (its profile does not open any more): its workers go too.
	require.Equal(t, http.StatusOK, put(conf("home.example.net:51820")))
	fw.take()
	e.tst.MarkUnreadable(tunnels.AccountKey(acc.ID))
	e.svc.Round(t.Context())
	require.Eventually(t, func() bool {
		fw.mu.Lock()
		defer fw.mu.Unlock()
		return slices.ContainsFunc(fw.calls, func(c string) bool { return strings.HasPrefix(c, "drain "+fam) })
	}, 5*time.Second, 10*time.Millisecond, "the workers of a tunnel left out are released")
}

// workerRoutes are the workers' routes the tunnels add to the desired state (ExtraRoutes), n of them through tunnel.
type workerRoutes struct {
	n      int
	tunnel string
}

func (w workerRoutes) TunnelRoutes(context.Context) ([]deployclient.TunnelRoute, error) {
	out := make([]deployclient.TunnelRoute, w.n)
	for i := range out {
		out[i] = deployclient.TunnelRoute{Source: deployclient.RouteSource{Worker: fmt.Sprintf("w-%016x", i)},
			Tunnel: w.tunnel}
	}
	return out, nil
}

// TestModuleRowAtTheRouteCap (SR2 N5): with as many routes as the deployer takes, a new module row of the hub's
// tunnel is refused (409 too_many_routes), so it never takes the place of a running worker's route; a row that goes
// through already, or goes out, is no new route.
func TestModuleRowAtTheRouteCap(t *testing.T) {
	e := newEnv(t)
	e.module("portal", ptr(true))
	e.module("school", ptr(true))
	_, super := e.account("Admins", true)
	tok := e.session(super, true)
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/admin/tunnel/profile",
		map[string]string{"conf": conf("vpn.example.net:51820")}, tok).Code)
	row := func(id string, on bool) *httptest.ResponseRecorder {
		return e.do(http.MethodPut, "/api/admin/tunnel/modules/"+id, map[string]any{"on": on}, tok)
	}
	require.Equal(t, http.StatusOK, row("portal", true).Code)

	e.svc.Extra = workerRoutes{n: tunnels.MaxRoutes - 1, tunnel: "hub"} // with portal's: the cap
	w := row("school", true)
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	assert.Equal(t, "too_many_routes", decode[map[string]any](t, w)["error"])
	assert.Equal(t, http.StatusOK, row("portal", true).Code, "a row that goes through already")
	assert.Equal(t, http.StatusOK, row("portal", false).Code, "a row that goes out")
	assert.Equal(t, http.StatusOK, row("school", true).Code, "room again")
}

// Each route of the tunnel's JSON says its error's code, the deployer's own, and the superadmin its words.
func TestRouteErrorCodeInTheAnswer(t *testing.T) {
	e := newEnv(t)
	e.module("portal", ptr(true))
	_, super := e.account("Admins", true)
	tok := e.session(super, true)
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/admin/tunnel/profile",
		map[string]string{"conf": conf("vpn.example.net:51820")}, tok).Code)
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/admin/tunnel/modules/portal", map[string]any{"on": true},
		tok).Code)
	refused := "routes[0] has the same source already"
	e.dep.SetStatus(deployclient.TunnelsStatus{Generation: e.dep.Last().Generation, Available: true,
		Tunnels: []deployclient.TunnelStatus{{ID: "hub", State: deployclient.TunnelUp}},
		Routes: []deployclient.RouteStatus{{Source: deployclient.RouteSource{Module: "portal"}, Tunnel: "hub",
			State: deployclient.RouteError, Error: refused, Code: deployclient.RouteCodeRefused}}})
	e.svc.Round(t.Context())
	type answer struct {
		Modules []struct {
			ID    string `json:"id"`
			Route *struct {
				State     string `json:"state"`
				Error     string `json:"error"`
				ErrorCode string `json:"error_code"`
			} `json:"route"`
		} `json:"modules"`
	}
	w := e.do(http.MethodGet, "/api/admin/tunnel", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	s := decode[answer](t, w)
	require.Len(t, s.Modules, 1)
	require.NotNil(t, s.Modules[0].Route)
	assert.Equal(t, deployclient.RouteError, s.Modules[0].Route.State)
	assert.Equal(t, tunnels.RouteErrorRefused, s.Modules[0].Route.ErrorCode)
	assert.Equal(t, refused, s.Modules[0].Route.Error, "the superadmin reads the deployer's words")
}

// A family's card lists, under each module, the workers through the family's tunnel: their person with the family's
// colour and their route in the family's words; the route counts are theirs. The last exit check is kept with the
// tunnel until a new profile.
func TestFamilySessionsAndCheck(t *testing.T) {
	e := newEnv(t)
	fw := &fakeWorkers{st: e.tst, dep: e.dep}
	e.svc.Workers = fw
	acc, owner := e.account("Family", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	tok := e.session(owner, true)
	_, super := e.account("Admins", true)
	e.module("browser", ptr(true), "browser")
	_, err := e.mods.SetVisibility(t.Context(), "browser", core.Visibility{All: true}, super.ID, "")
	require.NoError(t, err)
	require.NoError(t, e.mods.SetEnabled(t.Context(), acc.ID, "browser", true, owner.ID, ""))
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/account/tunnel/profile",
		map[string]string{"conf": conf("home.example.net:51820")}, tok).Code)
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/account/tunnel/modules/browser",
		map[string]any{"on": true}, tok).Code)
	fam := tunnels.WireID(tunnels.AccountKey(acc.ID))

	s := decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, tok))
	require.Len(t, s.Modules, 1)
	require.NotNil(t, s.Modules[0].Sessions)
	assert.Empty(t, *s.Modules[0].Sessions, "a family's row lists its sessions, none yet")
	assert.Equal(t, map[string]int{"tunnel": 0, "pending": 0, "blocked": 0, "direct": 0, "error": 0}, s.RouteCounts)
	assert.Equal(t, "module", s.Modules[0].Defaults.KillSwitch.Source)

	fw.workers = []tunnels.RouteWorker{
		{ID: "w-aaaaaaaaaaaaaaaa", Module: "browser", Account: acc.ID, Person: owner.ID, Tunnel: fam},
		{ID: "w-bbbbbbbbbbbbbbbb", Module: "browser", Account: acc.ID, Person: member.ID, Tunnel: fam},
		{ID: "w-cccccccccccccccc", Module: "browser", Account: acc.ID, Person: member.ID, Tunnel: "hub"},
	}
	e.dep.SetStatus(deployclient.TunnelsStatus{Generation: e.dep.Last().Generation, Available: true,
		Tunnels: []deployclient.TunnelStatus{{ID: fam, State: deployclient.TunnelUp}},
		Routes: []deployclient.RouteStatus{
			{Source: deployclient.RouteSource{Worker: "w-aaaaaaaaaaaaaaaa"}, Tunnel: fam, State: deployclient.RouteTunnel},
			{Source: deployclient.RouteSource{Worker: "w-cccccccccccccccc"}, Tunnel: "hub", State: deployclient.RouteError,
				Error: "internal words", Code: deployclient.RouteCodeError},
		}})
	e.svc.Round(t.Context())
	s = decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, tok))
	sessions := *s.Modules[0].Sessions
	require.Len(t, sessions, 2, "only the workers through this family's tunnel")
	assert.Equal(t, string(owner.ID), sessions[0].Person)
	assert.Equal(t, "Family owner", sessions[0].Name)
	require.NotNil(t, sessions[0].Color)
	assert.Equal(t, contract.FamilyColorIndex(0), *sessions[0].Color, "the family's first person: purple")
	require.NotNil(t, sessions[0].Route)
	assert.Equal(t, deployclient.RouteTunnel, sessions[0].Route.State)
	assert.Equal(t, "Bob", sessions[1].Name)
	assert.Equal(t, contract.FamilyColorIndex(1), *sessions[1].Color)
	assert.Nil(t, sessions[1].Route, "no status yet")
	assert.Equal(t, map[string]int{"tunnel": 1, "pending": 1, "blocked": 0, "direct": 0, "error": 0}, s.RouteCounts)

	// The exit check is kept with the tunnel, a failed one in the family's words, and goes with a new profile.
	e.dep.SetCheck(deployclient.TunnelCheck{Error: "curl: (28) timeout via 10.0.0.1"}, nil)
	require.Equal(t, http.StatusOK, e.do(http.MethodPost, "/api/account/tunnel/check", nil, tok).Code)
	s = decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, tok))
	require.NotNil(t, s.Check)
	assert.False(t, s.Check.OK)
	assert.Equal(t, "the check through the tunnel failed", s.Check.Error, "never the deployer's words")
	assert.NotEmpty(t, s.Check.At)
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/account/tunnel/profile",
		map[string]string{"conf": conf("other.example.net:51820")}, tok).Code)
	s = decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, tok))
	assert.Nil(t, s.Check, "a new profile has no check yet")
}

// sessionNames are the names of the sessions of the answer's one row, nil when it lists none.
func sessionNames(t *testing.T, s state) []string {
	t.Helper()
	require.Len(t, s.Modules, 1)
	require.NotNil(t, s.Modules[0].Sessions, "a row lists its sessions")
	var out []string
	for _, x := range *s.Modules[0].Sessions {
		out = append(out, x.Name)
	}
	return out
}

// A family's row lists the sessions its tick would end, ticked or not (J3: a tick on ended two sessions unasked): a
// row that is off lists the family's workers of the module that go another way now (direct, or through the hub's
// tunnel), which a tick on moves into the family's tunnel; another family's never. They are no route of this
// tunnel, so the counts leave them out. Once ticked, the row lists the workers through the tunnel.
func TestSessionsOfAModuleNotTicked(t *testing.T) {
	e := newEnv(t)
	fw := &fakeWorkers{st: e.tst, dep: e.dep}
	e.svc.Workers = fw
	acc, owner := e.account("Family", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	other, stranger := e.account("Other", false)
	tok := e.session(owner, true)
	_, super := e.account("Admins", true)
	e.module("browser", ptr(true), "browser")
	_, err := e.mods.SetVisibility(t.Context(), "browser", core.Visibility{All: true}, super.ID, "")
	require.NoError(t, err)
	require.NoError(t, e.mods.SetEnabled(t.Context(), acc.ID, "browser", true, owner.ID, ""))
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/account/tunnel/profile",
		map[string]string{"conf": conf("home.example.net:51820")}, tok).Code)
	fam := tunnels.WireID(tunnels.AccountKey(acc.ID))
	fw.workers = []tunnels.RouteWorker{
		{ID: "w-aaaaaaaaaaaaaaaa", Module: "browser", Account: acc.ID, Person: owner.ID},
		{ID: "w-bbbbbbbbbbbbbbbb", Module: "browser", Account: acc.ID, Person: member.ID, Tunnel: tunnels.HubKey},
		{ID: "w-dddddddddddddddd", Module: "browser", Account: other.ID, Person: stranger.ID},
	}
	zero := map[string]int{"tunnel": 0, "pending": 0, "blocked": 0, "direct": 0, "error": 0}

	s := decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, tok))
	require.Len(t, s.Modules, 1)
	assert.False(t, s.Modules[0].On)
	require.Equal(t, []string{"Family owner", "Bob"}, sessionNames(t, s),
		"the family's running sessions, which a tick on would end")
	ses := *s.Modules[0].Sessions
	require.NotNil(t, ses[1].Color)
	assert.Equal(t, contract.FamilyColorIndex(1), *ses[1].Color)
	assert.Nil(t, ses[0].Route, "no route through this tunnel")
	assert.Equal(t, zero, s.RouteCounts, "none goes through the tunnel")

	// Ticked on: the row lists the workers through the tunnel; one still on its old way is no longer the row's.
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/account/tunnel/modules/browser",
		map[string]any{"on": true}, tok).Code)
	fw.workers = []tunnels.RouteWorker{
		{ID: "w-bbbbbbbbbbbbbbbb", Module: "browser", Account: acc.ID, Person: member.ID, Tunnel: tunnels.HubKey},
		{ID: "w-eeeeeeeeeeeeeeee", Module: "browser", Account: acc.ID, Person: owner.ID, Tunnel: fam},
	}
	s = decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, tok))
	assert.Equal(t, []string{"Family owner"}, sessionNames(t, s))
	assert.Equal(t, map[string]int{"tunnel": 0, "pending": 1, "blocked": 0, "direct": 0, "error": 0}, s.RouteCounts)
}

// The hub's rows list the sessions their tick would end too: an off row the module's workers that go direct (a tick
// on takes them into the hub's tunnel), an on row the ones through it. A worker through a family's tunnel is that
// family's, never the hub's. Each person has their own family's colour.
func TestHubSessions(t *testing.T) {
	e := newEnv(t)
	fw := &fakeWorkers{st: e.tst, dep: e.dep}
	e.svc.Workers = fw
	alpha, alice := e.account("Alpha", false)
	beta, bob := e.account("Beta", false)
	_, super := e.account("Admins", true)
	tok := e.session(super, true)
	e.module("browser", ptr(true), "browser")
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/admin/tunnel/profile",
		map[string]string{"conf": conf("vpn.example.net:51820")}, tok).Code)
	alphaTunnel := tunnels.WireID(tunnels.AccountKey(alpha.ID))
	fw.workers = []tunnels.RouteWorker{
		{ID: "w-aaaaaaaaaaaaaaaa", Module: "browser", Account: alpha.ID, Person: alice.ID},
		{ID: "w-bbbbbbbbbbbbbbbb", Module: "browser", Account: beta.ID, Person: bob.ID},
		{ID: "w-cccccccccccccccc", Module: "browser", Account: alpha.ID, Person: alice.ID, Tunnel: alphaTunnel},
	}

	s := decode[state](t, e.do(http.MethodGet, "/api/admin/tunnel", nil, tok))
	require.Len(t, s.Modules, 1)
	assert.False(t, s.Modules[0].On)
	assert.Equal(t, []string{"Alpha owner", "Beta owner"}, sessionNames(t, s),
		"the direct sessions, which a tick on would end")
	for _, x := range *s.Modules[0].Sessions {
		require.NotNil(t, x.Color)
		assert.Equal(t, contract.FamilyColorIndex(0), *x.Color, "each first in their own family")
	}

	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/admin/tunnel/modules/browser",
		map[string]any{"on": true}, tok).Code)
	fw.workers = []tunnels.RouteWorker{
		{ID: "w-cccccccccccccccc", Module: "browser", Account: alpha.ID, Person: alice.ID, Tunnel: alphaTunnel},
		{ID: "w-eeeeeeeeeeeeeeee", Module: "browser", Account: beta.ID, Person: bob.ID, Tunnel: tunnels.HubKey},
		{ID: "w-ffffffffffffffff", Module: "browser", Account: alpha.ID, Person: alice.ID},
	}
	s = decode[state](t, e.do(http.MethodGet, "/api/admin/tunnel", nil, tok))
	assert.Equal(t, []string{"Beta owner"}, sessionNames(t, s), "the sessions through the hub's tunnel")
}

// A module's row carries its tab's title per language, as the superadmin's module list does: the apps name the
// service as its tab, in the person's language, like every other screen; a module without a tab has none.
func TestModuleTitle(t *testing.T) {
	e := newEnv(t)
	_, super := e.account("Admins", true)
	tok := e.session(super, true)
	e.moduleWithTab("browser", nil, map[string]string{"en": "Browser", "ru": "Браузер"}, "browser")
	e.module("portal", nil)

	w := e.do(http.MethodGet, "/api/admin/tunnel", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	s := decode[state](t, w)
	require.Len(t, s.Modules, 2)
	assert.Equal(t, "Browser", s.Modules[0].Name, "the manifest's name")
	assert.Equal(t, map[string]string{"en": "Browser", "ru": "Браузер"}, s.Modules[0].Title)
	assert.Nil(t, s.Modules[1].Title)
	assert.NotContains(t, w.Body.String(), `"title":null`)
}
