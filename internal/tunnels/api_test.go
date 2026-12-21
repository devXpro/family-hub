package tunnels_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/devXpro/mcp-gatekeeper/auth"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployclient"
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/internal/slogzap"
	"github.com/devXpro/family-hub/internal/tunnels"
	"github.com/devXpro/family-hub/pkg/contract"
)

const publicURL = "https://hub.test"

func init() { gin.SetMode(gin.TestMode) }

// wgKey is a made-up WireGuard key of the tests.
func wgKey(seed string) string {
	sum := sha256.Sum256([]byte("tunnels api test key " + seed))
	return base64.StdEncoding.EncodeToString(sum[:])
}

var (
	privKey = wgKey("private")
	pskKey  = wgKey("psk")
	peerKey = wgKey("peer")
)

// conf is a profile with endpoint; it has a DNS line and an IPv6 address, which the hub drops.
func conf(endpoint string) string {
	return "[Interface]\nPrivateKey = " + privKey + "\nAddress = 10.66.0.2/32, fd00::2/128\nDNS = 10.66.0.1\n\n" +
		"[Peer]\nPublicKey = " + peerKey + "\nPresharedKey = " + pskKey + "\nEndpoint = " + endpoint +
		"\nAllowedIPs = 0.0.0.0/0, ::/0\nPersistentKeepalive = 25\n"
}

type env struct {
	t      *testing.T
	st     *admintest.Store
	mdep   *admintest.Deployer
	mods   *modules.Service
	tst    *tunnels.MemStore
	dep    *tunnels.FakeDeployer
	svc    *tunnels.Service
	engine *gin.Engine
	logs   *observer.ObservedLogs
	seq    int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	obs, logs := observer.New(zapcore.DebugLevel)
	log := zap.New(obs)
	st := admintest.NewStore()
	site := core.Site{PublicURL: publicURL, ClientIP: core.ClientIPRemote}
	a, err := auth.New(auth.Options{Site: site, Brand: gatekeeper.Brand, Store: st, Logger: slogzap.New(log),
		NativeSessions: true, DeviceLinks: true, AppConnect: true, Apps: gatekeeper.Apps})
	require.NoError(t, err)
	mdep := admintest.NewDeployer()
	mods := modules.New(st, mdep, log, nil, modules.Options{})
	t.Cleanup(func() { _ = mods.OnStop(context.Background()) })
	e := &env{t: t, st: st, mdep: mdep, mods: mods, tst: tunnels.NewMemStore(), dep: tunnels.NewFakeDeployer(),
		logs: logs}
	e.svc = tunnels.New(tunnels.Deps{Store: e.tst, Hub: st, Registry: mods, Deployer: e.dep,
		Notifier: &tunnels.FakeNotifier{}, Admin: &tunnels.FakeAdmin{}, Sessions: a, Site: site, Log: log},
		tunnels.Options{})
	e.engine = gin.New()
	e.svc.RegisterRoutes(e.engine)
	return e
}

func (e *env) at() time.Time {
	e.seq++
	return time.Now().UTC().Add(time.Duration(e.seq) * time.Millisecond)
}

// account makes a family with an owner (the superadmin when superadmin).
func (e *env) account(name string, superadmin bool) (core.Account, core.Person) {
	e.t.Helper()
	acc := core.Account{ID: core.AccountID(core.NewID(core.PrefixAccount)), Name: name, CreatedAt: e.at()}
	require.NoError(e.t, e.st.Accounts().Create(e.t.Context(), acc))
	return acc, e.person(acc, name+" owner", core.RoleOwner, superadmin)
}

func (e *env) person(acc core.Account, name string, role core.Role, superadmin bool) core.Person {
	e.t.Helper()
	p := core.Person{ID: core.PersonID(core.NewID(core.PrefixPerson)), AccountID: acc.ID, Name: name, Role: role,
		Superadmin: superadmin, CreatedAt: e.at()}
	require.NoError(e.t, e.st.People().Create(e.t.Context(), p))
	return p
}

// session signs p in; stepUp gives the session a fresh step-up.
func (e *env) session(p core.Person, stepUp bool) string {
	e.t.Helper()
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	now := time.Now().UTC()
	s := core.Session{IDHash: sum[:], PersonID: p.ID, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if stepUp {
		s.StepUpUntil = now.Add(5 * time.Minute)
	}
	require.NoError(e.t, e.st.Sessions().Create(e.t.Context(), s))
	return token
}

// module deploys module id (its manifest's kill switch ks, nil: none; workers of the given kinds) and syncs the
// registry.
func (e *env) module(id string, ks *bool, workers ...string) {
	e.t.Helper()
	man := contract.Manifest{Contract: 1, ID: id, Name: strings.ToUpper(id[:1]) + id[1:], Version: "1.0.0",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "read", Title: "Read", Access: "read"}}}
	if ks != nil {
		man.Tunnel = &contract.Tunnel{KillSwitch: ks}
	}
	for _, w := range workers {
		if man.Workers == nil {
			man.Workers, man.Requests = map[string]contract.Worker{}, true
		}
		man.Workers[w] = contract.Worker{Command: []string{"/app/worker"}, Max: 2}
	}
	e.mdep.SetInfo(deployapi.ModuleInfo{ID: id, Repo: "github.com/example/" + id, Commit: strings.Repeat("a", 40),
		State: string(core.ModuleRunning), Upstream: "http://fh-mod-" + id + ":8080", Manifest: man,
		Since: time.Now().UTC()})
	require.NoError(e.t, e.mods.Sync(e.t.Context()))
}

type reqOpt func(*http.Request)

func noCSRF(r *http.Request) { r.Header.Del(gatekeeper.Brand.CSRFHeader) }

func (e *env) do(method, path string, body any, token string, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(e.t, err)
		rd = bytes.NewReader(raw)
	}
	r := httptest.NewRequestWithContext(e.t.Context(), method, path, rd)
	r.RemoteAddr = "198.51.100.7:4242"
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		r.Header.Set(gatekeeper.Brand.CSRFHeader, "1")
		r.Header.Set("Origin", publicURL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if token != "" {
		r.AddCookie(&http.Cookie{Name: gatekeeper.Brand.SessionCookie, Value: token, Secure: true, HttpOnly: true,
			SameSite: http.SameSiteStrictMode})
	}
	for _, o := range opts {
		o(r)
	}
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, r)
	return w
}

func errCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	return body.Error
}

// state is the answer of the tunnel routes, as the apps read it.
type state struct {
	Scope     string `json:"scope"`
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
	Profile   *struct {
		Type            string `json:"type"`
		Address         string `json:"address"`
		EndpointHost    string `json:"endpoint_host"`
		EndpointPort    int    `json:"endpoint_port"`
		PeerFingerprint string `json:"peer_fingerprint"`
		PresharedKey    bool   `json:"preshared_key"`
		Keepalive       int    `json:"keepalive"`
		Warnings        []struct {
			Code string `json:"code"`
			Line int    `json:"line"`
		} `json:"warnings"`
		UploadedAt *string `json:"uploaded_at"`
	} `json:"profile"`
	ProfileError string `json:"profile_error"`
	KillSwitch   bool   `json:"kill_switch"`
	LAN          bool   `json:"lan"`
	Modules      []struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Eligible   bool   `json:"eligible"`
		On         bool   `json:"on"`
		KillSwitch *bool  `json:"kill_switch"`
		LAN        *bool  `json:"lan"`
		Effective  struct {
			KillSwitch struct {
				Value  bool   `json:"value"`
				Source string `json:"source"`
			} `json:"kill_switch"`
			LAN struct {
				Value  bool   `json:"value"`
				Source string `json:"source"`
			} `json:"lan"`
		} `json:"effective"`
		Route *struct {
			State string `json:"state"`
		} `json:"route"`
	} `json:"modules"`
	Status *struct {
		State string `json:"state"`
	} `json:"status"`
	StatusAt *string `json:"status_at"`
	Applied  bool    `json:"applied"`
	Events   []struct {
		Kind string `json:"kind"`
	} `json:"events"`
	UpdatedBy string `json:"updated_by"`
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &v), w.Body.String())
	return v
}

func ptr(v bool) *bool { return &v }

func TestGuards(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Family", false)
	member := e.person(acc, "Member", core.RoleMember, false)
	_, super := e.account("Admins", true)
	ownerTok, memberTok, superTok := e.session(owner, false), e.session(member, true), e.session(super, false)
	body := map[string]string{"conf": conf("vpn.example.net:51820")}

	for _, path := range []string{"/api/admin/tunnel", "/api/account/tunnel"} {
		assert.Equal(t, http.StatusUnauthorized, e.do(http.MethodGet, path, nil, "").Code, path)
		w := e.do(http.MethodPut, path+"/profile", body, memberTok)
		assert.Equal(t, http.StatusForbidden, w.Code, path)
		assert.Equal(t, "forbidden", errCode(t, w), "a member is told forbidden, not asked for a passkey")
		assert.Equal(t, http.StatusForbidden, e.do(http.MethodGet, path, nil, memberTok).Code, path)
	}
	w := e.do(http.MethodGet, "/api/admin/tunnel", nil, ownerTok)
	assert.Equal(t, http.StatusForbidden, w.Code, "an owner is not the superadmin")

	for _, tok := range []string{ownerTok, superTok} {
		path := "/api/account/tunnel"
		if tok == superTok {
			path = "/api/admin/tunnel"
		}
		w := e.do(http.MethodPut, path+"/profile", body, tok)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Equal(t, "step_up_required", errCode(t, w), "an upload needs a fresh passkey")
		w = e.do(http.MethodDelete, path, nil, tok)
		assert.Equal(t, "step_up_required", errCode(t, w), "a removal too")
		w = e.do(http.MethodPut, path+"/settings", map[string]bool{"kill_switch": true}, tok, noCSRF)
		assert.Equal(t, http.StatusForbidden, w.Code, "a write without the CSRF header")
		assert.Equal(t, http.StatusOK, e.do(http.MethodPut, path+"/settings", map[string]bool{"kill_switch": true},
			tok).Code, "a switch but LAN needs no passkey")
	}
	assert.Empty(t, e.dep.Checks())
}

// TestLANNeedsStepUp: a write that lets a route reach the home network where it could not before needs a fresh
// passkey (the general switch on, a module's override on, a module turned on under the general switch); one that
// closes it, or changes nothing of it, does not.
func TestLANNeedsStepUp(t *testing.T) {
	e := newEnv(t)
	e.module("portal", nil)
	e.module("school", nil)
	_, super := e.account("Admins", true)
	plain, fresh := e.session(super, false), e.session(super, true)
	put := func(path string, body any, tok string) *httptest.ResponseRecorder {
		return e.do(http.MethodPut, "/api/admin/tunnel"+path, body, tok)
	}
	stepUp := func(w *httptest.ResponseRecorder, msg string) {
		t.Helper()
		assert.Equal(t, http.StatusForbidden, w.Code, msg)
		assert.Equal(t, "step_up_required", errCode(t, w), msg)
	}
	lanOf := func() bool {
		rec, err := e.tst.Tunnel(t.Context(), tunnels.HubKey)
		if err != nil {
			return false
		}
		return rec.LAN
	}
	require.Equal(t, http.StatusOK, put("/profile", map[string]string{"conf": conf("vpn.example.net:51820")}, fresh).Code)

	stepUp(put("/settings", map[string]bool{"lan": true}, plain), "the general switch on")
	assert.False(t, lanOf(), "nothing stored")
	require.Equal(t, http.StatusOK, put("/settings", map[string]bool{"lan": true}, fresh).Code)
	assert.True(t, lanOf())
	assert.Equal(t, http.StatusOK, put("/settings", map[string]bool{"lan": true, "kill_switch": true}, plain).Code,
		"already on: nothing opens")

	// Under the general switch on, a module turned on reaches the home network: a passkey.
	stepUp(put("/modules/portal", map[string]any{"on": true}, plain), "a module on under the general switch")
	assert.Equal(t, http.StatusOK, put("/modules/portal", map[string]any{"on": true, "lan": false}, plain).Code,
		"its override off: nothing opens")
	stepUp(put("/modules/portal", map[string]any{"on": true, "lan": nil}, plain), "back to the general switch")
	require.Equal(t, http.StatusOK, put("/modules/portal", map[string]any{"on": true}, fresh).Code)
	assert.Equal(t, http.StatusOK, put("/settings", map[string]bool{"lan": false}, plain).Code, "closing needs none")

	// With the general switch off, an override on opens it for a module that is on, not for one that is off.
	assert.Equal(t, http.StatusOK, put("/modules/school", map[string]any{"on": false, "lan": true}, plain).Code,
		"a module off reaches nothing")
	stepUp(put("/modules/school", map[string]any{"on": true, "lan": true}, plain), "now it would")
	require.Equal(t, http.StatusOK, put("/modules/school", map[string]any{"on": true, "lan": true}, fresh).Code)
	assert.Equal(t, http.StatusOK, put("/modules/school", map[string]any{"on": true, "lan": true}, plain).Code,
		"the same row again opens nothing new")
	assert.Equal(t, http.StatusOK, put("/modules/school", map[string]any{"on": true, "lan": nil}, plain).Code,
		"closing needs none")
	assert.Equal(t, http.StatusNotFound, put("/modules/nothing", map[string]any{"on": true, "lan": true}, plain).Code,
		"no module: 404 before any passkey")

	last := e.dep.Last()
	require.Len(t, last.Routes, 2)
	for _, r := range last.Routes {
		assert.False(t, r.LAN, "%s: everything closed again", r.Source.Module)
	}
}

func TestHubTunnelFlow(t *testing.T) {
	e := newEnv(t)
	e.module("portal", ptr(true))
	e.module("school", nil)
	_, super := e.account("Admins", true)
	tok := e.session(super, true)

	s := decode[state](t, e.do(http.MethodGet, "/api/admin/tunnel", nil, tok))
	assert.Equal(t, "hub", s.Scope)
	assert.Nil(t, s.Profile)
	assert.Nil(t, s.Status)
	assert.False(t, s.Available)
	assert.Equal(t, "the deployer was not asked yet", s.Reason)
	require.Len(t, s.Modules, 2, "every deployed module")
	assert.Equal(t, "portal", s.Modules[0].ID)
	assert.True(t, s.Modules[0].Eligible)
	assert.Equal(t, "module", s.Modules[0].Effective.KillSwitch.Source)
	assert.True(t, s.Modules[0].Effective.KillSwitch.Value)
	assert.Equal(t, "tunnel", s.Modules[1].Effective.KillSwitch.Source)
	assert.Equal(t, "tunnel", s.Modules[1].Effective.LAN.Source)

	// A refused profile: every problem with its line, nothing stored, nothing sent.
	bad := strings.Replace(conf("vpn.example.net:51820"), "PersistentKeepalive = 25", "PostUp = iptables -F", 1)
	bad = strings.Replace(bad, "AllowedIPs = 0.0.0.0/0, ::/0", "AllowedIPs = 10.0.0.0/8", 1)
	w := e.do(http.MethodPut, "/api/admin/tunnel/profile", map[string]string{"conf": bad}, tok)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	refusal := decode[struct {
		Error    string            `json:"error"`
		Problems []tunnels.Problem `json:"problems"`
	}](t, w)
	assert.Equal(t, "invalid_profile", refusal.Error)
	var got []string
	for _, p := range refusal.Problems {
		got = append(got, fmt.Sprintf("%s@%d", p.Code, p.Line))
	}
	assert.Subset(t, got, []string{"conf_unknown_key@11", "conf_not_full_tunnel@10"})
	assert.Empty(t, e.dep.Puts())
	w = e.do(http.MethodPut, "/api/admin/tunnel/profile", map[string]string{}, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	// A good one, from a hub that may point at its own private network.
	w = e.do(http.MethodPut, "/api/admin/tunnel/profile", map[string]string{"conf": conf("10.0.0.5:51820")}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), privKey)
	assert.NotContains(t, w.Body.String(), pskKey)
	s = decode[state](t, w)
	require.NotNil(t, s.Profile)
	assert.Equal(t, "wireguard", s.Profile.Type)
	assert.Equal(t, "10.66.0.2/32", s.Profile.Address)
	assert.Equal(t, "10.0.0.5", s.Profile.EndpointHost)
	assert.Equal(t, 51820, s.Profile.EndpointPort)
	assert.Equal(t, peerKey[:8], s.Profile.PeerFingerprint)
	assert.True(t, s.Profile.PresharedKey)
	assert.Len(t, s.Profile.Warnings, 3, "IPv6 twice and DNS")
	assert.Equal(t, string(super.ID), s.UpdatedBy)
	require.NotEmpty(t, s.Events)
	assert.Equal(t, tunnels.EventProfile, s.Events[0].Kind)
	last := e.dep.Last()
	require.Len(t, last.Tunnels, 1)
	assert.Equal(t, privKey, last.Tunnels[0].WireGuard.PrivateKey, "the deployer gets the key")
	assert.Equal(t, "10.0.0.5:51820", last.Tunnels[0].WireGuard.Peer.Endpoint)
	assert.Empty(t, last.Routes)

	// Switches and rows.
	w = e.do(http.MethodPut, "/api/admin/tunnel/settings", map[string]bool{"kill_switch": true}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	s = decode[state](t, w)
	assert.True(t, s.KillSwitch)
	assert.False(t, s.LAN)
	w = e.do(http.MethodPut, "/api/admin/tunnel/settings", map[string]string{}, tok)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	w = e.do(http.MethodPut, "/api/admin/tunnel/modules/school", map[string]any{"on": true, "lan": true}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	s = decode[state](t, w)
	assert.True(t, s.Modules[1].On)
	assert.Nil(t, s.Modules[1].KillSwitch)
	assert.True(t, s.Modules[1].Effective.KillSwitch.Value, "the tunnel's general switch")
	assert.Equal(t, "override", s.Modules[1].Effective.LAN.Source)
	w = e.do(http.MethodPut, "/api/admin/tunnel/modules/portal", map[string]any{"on": true, "kill_switch": nil}, tok)
	require.Equal(t, http.StatusOK, w.Code)
	last = e.dep.Last()
	assert.Equal(t, []deployclient.TunnelRoute{
		{Source: deployclient.RouteSource{Module: "portal"}, Tunnel: "hub", KillSwitch: true},
		{Source: deployclient.RouteSource{Module: "school"}, Tunnel: "hub", KillSwitch: true, LAN: true},
	}, last.Routes)

	assert.Equal(t, http.StatusNotFound, e.do(http.MethodPut, "/api/admin/tunnel/modules/nothing",
		map[string]any{"on": true}, tok).Code, "a module that is not deployed")
	assert.Equal(t, http.StatusNotFound, e.do(http.MethodPut, "/api/admin/tunnel/modules/BAD!",
		map[string]any{"on": true}, tok).Code)
	assert.Equal(t, http.StatusBadRequest, e.do(http.MethodPut, "/api/admin/tunnel/modules/portal",
		map[string]any{"kill_switch": true}, tok).Code, "on is required")

	// The deployer's view.
	e.svc.Round(t.Context())
	e.dep.Apply(time.Now().UTC())
	e.svc.Round(t.Context())
	s = decode[state](t, e.do(http.MethodGet, "/api/admin/tunnel", nil, tok))
	assert.True(t, s.Available)
	assert.True(t, s.Applied)
	require.NotNil(t, s.Status)
	assert.Equal(t, "up", s.Status.State)
	require.NotNil(t, s.Modules[0].Route)
	assert.Equal(t, "tunnel", s.Modules[0].Route.State)
	assert.NotNil(t, s.StatusAt)

	// The exit check, at most six a minute.
	e.dep.SetCheck(deployclient.TunnelCheck{OK: true, ExitIP: "203.0.113.7", Country: "PL", Colo: "WAW"}, nil)
	w = e.do(http.MethodPost, "/api/admin/tunnel/check", nil, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"ok":true,"exit_ip":"203.0.113.7","country":"PL","colo":"WAW","error":""}`, w.Body.String())
	assert.Equal(t, []string{"hub"}, e.dep.Checks())
	for range 5 {
		require.Equal(t, http.StatusOK, e.do(http.MethodPost, "/api/admin/tunnel/check", nil, tok).Code)
	}
	w = e.do(http.MethodPost, "/api/admin/tunnel/check", nil, tok)
	assert.Equal(t, http.StatusTooManyRequests, w.Code)
	assert.NotEmpty(t, w.Header().Get("Retry-After"))

	// The audit: system entries, names of what changed, never a key.
	var actions []string
	for _, en := range e.st.AuditEntries() {
		assert.Empty(t, en.AccountID, "the hub's tunnel is a system entry")
		assert.Equal(t, "hub", en.Target)
		actions = append(actions, en.Action)
		raw, _ := json.Marshal(en)
		assert.NotContains(t, string(raw), privKey)
	}
	assert.Equal(t, []string{tunnels.ActionProfile, tunnels.ActionSettings, tunnels.ActionModule, tunnels.ActionModule},
		actions)

	// Removed: everything goes, the deployer gets an empty state.
	w = e.do(http.MethodDelete, "/api/admin/tunnel", nil, tok)
	require.Equal(t, http.StatusNoContent, w.Code)
	assert.Empty(t, e.dep.Last().Tunnels)
	assert.Empty(t, e.dep.Last().Routes)
	s = decode[state](t, e.do(http.MethodGet, "/api/admin/tunnel", nil, tok))
	assert.Nil(t, s.Profile)
	assert.False(t, s.KillSwitch)
	w = e.do(http.MethodPost, "/api/admin/tunnel/check", nil, e.session(super, false))
	assert.Equal(t, "no_profile", errCode(t, w))

	for _, l := range e.logs.All() {
		line := l.Message
		for k, v := range l.ContextMap() {
			line += " " + k + "=" + fmt.Sprint(v)
		}
		assert.NotContains(t, line, privKey)
		assert.NotContains(t, line, pskKey)
	}
}

func TestFamilyTunnel(t *testing.T) {
	e := newEnv(t)
	e.module("portal", ptr(true))
	acc, owner := e.account("Family", false)
	tok := e.session(owner, true)
	_, super := e.account("Admins", true)
	superTok := e.session(super, true)

	s := decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, tok))
	assert.Equal(t, "family", s.Scope)
	assert.Empty(t, s.Modules, "a shared module is no family's to put through its tunnel")

	w := e.do(http.MethodPut, "/api/account/tunnel/profile", map[string]string{"conf": conf("192.168.1.1:51820")}, tok)
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "conf_bad_endpoint", "a family may not point the server at a private network")

	w = e.do(http.MethodPut, "/api/account/tunnel/profile", map[string]string{"conf": conf("home.example.net:51820")},
		tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	key := tunnels.AccountKey(acc.ID)
	last := e.dep.Last()
	require.Len(t, last.Tunnels, 1)
	assert.Equal(t, tunnels.WireID(key), last.Tunnels[0].ID)
	assert.NotContains(t, last.Tunnels[0].ID, string(acc.ID))
	assert.Empty(t, last.Routes, "brought up, routing nothing yet")

	w = e.do(http.MethodPut, "/api/account/tunnel/modules/portal", map[string]any{"on": true}, tok)
	assert.Equal(t, http.StatusNotFound, w.Code, "a shared module goes through the hub's tunnel only")

	// A module with workers, on for the family: the family may tick it, and its workers will go through the family's
	// tunnel (its module's processes never do: the state has no route of the module).
	e.module("browser", ptr(true), "browser")
	w = e.do(http.MethodPut, "/api/account/tunnel/modules/browser", map[string]any{"on": true}, tok)
	assert.Equal(t, http.StatusNotFound, w.Code, "not while the family has it off")
	_, err := e.mods.SetVisibility(t.Context(), "browser", core.Visibility{All: true}, super.ID, "")
	require.NoError(t, err)
	require.NoError(t, e.mods.SetEnabled(t.Context(), acc.ID, "browser", true, owner.ID, ""))
	s = decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, tok))
	require.Len(t, s.Modules, 1)
	assert.Equal(t, "browser", s.Modules[0].ID)
	assert.True(t, s.Modules[0].Eligible)
	w = e.do(http.MethodPut, "/api/account/tunnel/modules/browser", map[string]any{"on": true}, tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	r, err := e.svc.RouteForWorker(t.Context(), acc.ID, "browser")
	require.NoError(t, err)
	assert.Equal(t, tunnels.WorkerRoute{Tunnel: tunnels.WireID(key), KillSwitch: true}, r, "the manifest's default")
	assert.Empty(t, e.dep.Last().Routes, "no route of the module itself")

	e.dep.SetCheck(deployclient.TunnelCheck{OK: true, ExitIP: "198.51.100.9", Country: "PL", Colo: "WAW"}, nil)
	require.Equal(t, http.StatusOK, e.do(http.MethodPost, "/api/account/tunnel/check", nil, tok).Code)
	assert.Equal(t, []string{tunnels.WireID(key)}, e.dep.Checks())

	// The superadmin sees the hub's own tunnel, never the family's.
	s = decode[state](t, e.do(http.MethodGet, "/api/admin/tunnel", nil, superTok))
	assert.Nil(t, s.Profile)
	s = decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, superTok))
	assert.Nil(t, s.Profile, "the superadmin's own family has no tunnel")
	// Another family too.
	_, other := e.account("Other", false)
	s = decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, e.session(other, false)))
	assert.Nil(t, s.Profile)

	var mine int
	for _, en := range e.st.AuditEntries() {
		if en.Action == tunnels.ActionProfile {
			assert.Equal(t, acc.ID, en.AccountID, "the family's own audit")
			assert.Equal(t, "family", en.Target)
			mine++
		}
	}
	assert.Equal(t, 1, mine)

	// A profile this hub cannot open shows as such, with its facts.
	e.tst.MarkUnreadable(key)
	s = decode[state](t, e.do(http.MethodGet, "/api/account/tunnel", nil, tok))
	assert.Equal(t, "unreadable", s.ProfileError)
	assert.NotNil(t, s.Profile)
}

func TestCheckFailures(t *testing.T) {
	e := newEnv(t)
	_, super := e.account("Admins", true)
	tok := e.session(super, true)
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/admin/tunnel/profile",
		map[string]string{"conf": conf("vpn.example.net:51820")}, tok).Code)

	e.dep.SetCheck(deployclient.TunnelCheck{}, &deployclient.Error{Status: http.StatusNotFound, Code: "not_found"})
	w := e.do(http.MethodPost, "/api/admin/tunnel/check", nil, tok)
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Equal(t, "not_applied", errCode(t, w))

	e.dep.SetCheck(deployclient.TunnelCheck{}, fmt.Errorf("deployer: %w", io.ErrUnexpectedEOF))
	w = e.do(http.MethodPost, "/api/admin/tunnel/check", nil, tok)
	assert.Equal(t, http.StatusBadGateway, w.Code)

	// What the deployer says is passed on only in its shapes.
	e.dep.SetCheck(deployclient.TunnelCheck{OK: false, ExitIP: "not an ip", Country: "Poland", Colo: "<b>",
		Error: strings.Repeat("x", 300)}, nil)
	w = e.do(http.MethodPost, "/api/admin/tunnel/check", nil, tok)
	require.Equal(t, http.StatusOK, w.Code)
	c := decode[map[string]any](t, w)
	assert.Empty(t, c["exit_ip"])
	assert.Empty(t, c["country"])
	assert.Empty(t, c["colo"])
	assert.Len(t, c["error"], 200)
}

func TestWithoutTunnelSupport(t *testing.T) {
	e := newEnv(t)
	_, super := e.account("Admins", true)
	tok := e.session(super, true)
	svc := tunnels.New(tunnels.Deps{Store: tunnels.NewMemStore(), Hub: e.st, Registry: e.mods,
		Sessions: e.svcSessions(), Site: core.Site{PublicURL: publicURL}}, tunnels.Options{})
	engine := gin.New()
	svc.RegisterRoutes(engine)
	e.engine = engine
	s := decode[state](t, e.do(http.MethodGet, "/api/admin/tunnel", nil, tok))
	assert.False(t, s.Available)
	assert.Equal(t, "this hub's deployer does not manage tunnels", s.Reason)
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/admin/tunnel/profile",
		map[string]string{"conf": conf("vpn.example.net:51820")}, tok).Code, "kept for when it is")
	w := e.do(http.MethodPost, "/api/admin/tunnel/check", nil, tok)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

// svcSessions is the env's session checker.
func (e *env) svcSessions() core.Sessions {
	a, err := auth.New(auth.Options{Site: core.Site{PublicURL: publicURL, ClientIP: core.ClientIPRemote},
		Brand: gatekeeper.Brand, Store: e.st, NativeSessions: true, DeviceLinks: true, AppConnect: true,
		Apps: gatekeeper.Apps})
	require.NoError(e.t, err)
	return a
}

// TestTooManyTunnels: the server runs at most MaxTunnels; a full one refuses a new family's upload, never a
// replacement.
func TestTooManyTunnels(t *testing.T) {
	e := newEnv(t)
	_, owner := e.account("Family", false)
	tok := e.session(owner, true)
	body := map[string]string{"conf": conf("home.example.net:51820")}
	require.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/account/tunnel/profile", body, tok).Code)
	p, problems := tunnels.ParseProfile(conf("home.example.net:51820"), tunnels.ParseOptions{})
	require.False(t, tunnels.Refused(problems))
	for i := range tunnels.MaxTunnels - 1 {
		a := core.AccountID(fmt.Sprintf("acc_%016d", i))
		require.NoError(t, e.tst.SetProfile(t.Context(), tunnels.AccountKey(a), a, p, tunnels.FactsOf(p, nil),
			tunnels.Change{At: time.Now()}))
	}
	assert.Equal(t, http.StatusOK, e.do(http.MethodPut, "/api/account/tunnel/profile", body, tok).Code,
		"replacing a profile is always fine")
	_, newcomer := e.account("Newcomer", false)
	w := e.do(http.MethodPut, "/api/account/tunnel/profile", body, e.session(newcomer, true))
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Equal(t, "too_many_tunnels", errCode(t, w))
}

// slowDeployer holds every send until release is closed.
type slowDeployer struct {
	*tunnels.FakeDeployer
	entered chan struct{}
	release chan struct{}
}

func (d *slowDeployer) PutTunnels(ctx context.Context, st deployclient.TunnelState) (int64, error) {
	select {
	case d.entered <- struct{}{}:
	default:
	}
	<-d.release
	return d.FakeDeployer.PutTunnels(ctx, st)
}

// TestReadsDoNotWaitForASend: a GET answers while a change's send to a slow deployer is still in flight.
func TestReadsDoNotWaitForASend(t *testing.T) {
	e := newEnv(t)
	_, super := e.account("Admins", true)
	tok := e.session(super, true)
	slow := &slowDeployer{FakeDeployer: e.dep, entered: make(chan struct{}, 1), release: make(chan struct{})}
	e.svc.Deployer = slow
	done := make(chan int, 1)
	go func() {
		done <- e.do(http.MethodPut, "/api/admin/tunnel/settings", map[string]bool{"lan": true}, tok).Code
	}()
	select {
	case <-slow.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the change never reached the deployer")
	}
	got := make(chan int, 1)
	go func() { got <- e.do(http.MethodGet, "/api/admin/tunnel", nil, tok).Code }()
	select {
	case code := <-got:
		assert.Equal(t, http.StatusOK, code)
	case <-time.After(5 * time.Second):
		t.Fatal("a read waited for the send")
	}
	close(slow.release)
	assert.Equal(t, http.StatusOK, <-done)
}

// TestOlderDeployer: a deployer without the tunnels' endpoints (404) makes them not available, with a word why.
func TestOlderDeployer(t *testing.T) {
	e := newEnv(t)
	_, super := e.account("Admins", true)
	tok := e.session(super, false)
	e.dep.ReadErr = &deployclient.Error{Status: http.StatusNotFound, Code: "not_found", Message: "no such endpoint"}
	e.svc.Round(t.Context())
	s := decode[state](t, e.do(http.MethodGet, "/api/admin/tunnel", nil, tok))
	assert.False(t, s.Available)
	assert.Equal(t, "this server's deployer does not run tunnels", s.Reason)
	assert.NotNil(t, s.StatusAt)
}
