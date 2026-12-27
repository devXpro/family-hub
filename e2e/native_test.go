//go:build integration

package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/descope/virtualwebauthn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/devXpro/mcp-gatekeeper/adminsock"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
)

// appUserAgent is the iPhone app's User-Agent (MCP Gatekeeper's docs/NATIVE.md, "Kind and label").
const appUserAgent = "FamilyHub/1.0.0 (iPhone; iOS 26.1)"

// appClient is the iPhone app: no cookie jar, its own User-Agent, the session token in the Authorization header.
type appClient struct {
	h     *hub
	hc    *http.Client
	token string
}

func (h *hub) appClient() *appClient {
	return &appClient{h: h, hc: &http.Client{Transport: h.transport(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// do sends a request as the app: JSON, the CSRF header on writes, the session header when it has a token. extra
// headers come last and may override them ("" removes one).
func (a *appClient) do(method, path string, body any, extra ...string) (int, []byte) {
	t := a.h.t
	t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, a.h.url+path, rd)
	require.NoError(t, err)
	req.Header.Set("User-Agent", appUserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("X-Family-Hub", "1")
	}
	if a.token != "" {
		req.Header.Set("Authorization", "Session "+a.token)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		if extra[i+1] == "" {
			req.Header.Del(extra[i])
			continue
		}
		req.Header.Set(extra[i], extra[i+1])
	}
	resp, err := a.hc.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Empty(t, resp.Header.Values("Set-Cookie"), "%s %s: the app never gets a cookie", method, path)
	return resp.StatusCode, raw
}

// TestEndToEndNativeSession: the iPhone app signs in through the real hub with the session header transport, and
// the hub's own routes (modules, visibility, switches, icons) take its Authorization: Session as they take a cookie;
// the token never works as a cookie or at the MCP door, writes still need the CSRF header, and logout ends it.
func TestEndToEndNativeSession(t *testing.T) {
	h := startHub(t)
	phone := h.appClient()

	// The superadmin's first passkey, made by the app from the setup link, with the session in the answer.
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	code, raw := phone.do(http.MethodPost, "/api/auth/register/begin",
		map[string]string{"token": setup, "name": "Alice", "account_name": "Example Family"})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	require.NoError(t, json.Unmarshal(raw, &begun))
	d := h.device()
	opts, err := virtualwebauthn.ParseAttestationOptions(string(begun.Options))
	require.NoError(t, err)
	d.auth.Options.UserHandle = []byte(opts.UserID)
	cred := virtualwebauthn.CreateAttestationResponse(d.rp, d.auth, d.cred, *opts)
	code, raw = phone.do(http.MethodPost, "/api/auth/register/finish",
		map[string]any{"credential": json.RawMessage(cred), "session_transport": "header"})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var signed struct {
		Session struct {
			ID    string `json:"id"`
			Token string `json:"token"`
			Kind  string `json:"kind"`
		} `json:"session"`
	}
	require.NoError(t, json.Unmarshal(raw, &signed))
	require.Len(t, signed.Session.Token, 43)
	assert.Equal(t, "app", signed.Session.Kind)
	phone.token = signed.Session.Token
	h.secret(phone.token)

	// The gatekeeper's routes and the hub's own, reads and step-up writes, all with the header alone.
	code, raw = phone.do(http.MethodGet, "/api/me", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"name":"Alice"`)
	code, raw = phone.do(http.MethodGet, "/api/admin/modules", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"hello"`)
	code, raw = phone.do(http.MethodPut, "/api/admin/modules/hello/visibility",
		map[string]any{"all": true, "accounts": []string{}})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	code, raw = phone.do(http.MethodPost, "/api/account/modules/hello/enable", nil)
	require.Equal(t, http.StatusNoContent, code, "%s", raw)
	code, raw = phone.do(http.MethodGet, "/api/account", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"enabled":true`)
	code, raw = phone.do(http.MethodGet, "/api/account/icons", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"hello"`)

	// Where you are signed in: the app's own session, named after the app.
	code, raw = phone.do(http.MethodGet, "/api/me/sessions", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var sessions []struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		Label   string `json:"label"`
		Current bool   `json:"current"`
	}
	require.NoError(t, json.Unmarshal(raw, &sessions))
	require.Len(t, sessions, 1)
	assert.Equal(t, signed.Session.ID, sessions[0].ID)
	assert.Equal(t, "app", sessions[0].Kind)
	assert.Equal(t, "Family Hub AI on iPhone", sessions[0].Label)
	assert.True(t, sessions[0].Current)
	assert.NotContains(t, string(raw), phone.token)

	// Device links are on: the app makes one for another device (still within the sign-in's step-up).
	code, raw = phone.do(http.MethodPost, "/api/me/device-links", nil)
	require.Equal(t, http.StatusCreated, code, "%s", raw)
	var dl struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	require.NoError(t, json.Unmarshal(raw, &dl))
	assert.True(t, strings.HasPrefix(dl.URL, h.url+"/join#t="), dl.URL)
	h.secret(strings.TrimPrefix(dl.URL, h.url+"/join#t="))
	code, raw = phone.do(http.MethodDelete, "/api/me/device-links/"+dl.ID, nil)
	require.Equal(t, http.StatusNoContent, code, "%s", raw)

	// A write without the CSRF header is refused, header-authenticated or not.
	code, _ = phone.do(http.MethodPost, "/api/account/modules/hello/disable", nil, "X-Family-Hub", "")
	assert.Equal(t, http.StatusForbidden, code)

	// The token is bound to its transport, and to the account API: never a cookie, never an MCP bearer.
	token := phone.token
	phone.token = ""
	code, _ = phone.do(http.MethodGet, "/api/me", nil)
	assert.Equal(t, http.StatusUnauthorized, code, "no header, no session")
	code, _ = phone.do(http.MethodGet, "/api/me", nil, "Cookie", "__Host-fh_session="+token)
	assert.Equal(t, http.StatusUnauthorized, code, "an app token is no cookie")
	code, _ = phone.do(http.MethodPost, "/mcp/hello", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"},
		"Authorization", "Session "+token, "Accept", "application/json, text/event-stream")
	assert.Equal(t, http.StatusUnauthorized, code, "the MCP door reads only Bearer")
	code, _ = phone.do(http.MethodPost, "/mcp/hello", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "ping"},
		"Authorization", "Bearer "+token, "Accept", "application/json, text/event-stream")
	assert.Equal(t, http.StatusUnauthorized, code, "a session token is no access token")
	phone.token = token

	// Logout with the header ends the session.
	code, _ = phone.do(http.MethodPost, "/api/auth/logout", nil)
	assert.Equal(t, http.StatusNoContent, code)
	code, _ = phone.do(http.MethodGet, "/api/me", nil)
	assert.Equal(t, http.StatusUnauthorized, code)

	// No token, link or setup value reached a log line.
	var seen strings.Builder
	for _, e := range h.logs.All() {
		seen.WriteString(e.Message)
		for k, v := range e.ContextMap() {
			seen.WriteString(" " + k + "=")
			if s, ok := v.(string); ok {
				seen.WriteString(s)
			}
		}
		seen.WriteString("\n")
	}
	for _, sec := range h.secrets {
		assert.NotContains(t, seen.String(), sec)
	}
}

// TestEndToEndAppConnect: the app connects through the real hub with no domain built in: the person approves a PKCE
// challenge on the web page (a browser session, within the step-up of the sign-in), and the app, which holds the
// verifier, exchanges the one-time code for a device link token. A wrong verifier gets the one 404 and leaves the code
// alive, a native session cannot approve, and no code or token reaches a log line.
func TestEndToEndAppConnect(t *testing.T) {
	t.Setenv("FH_APP_ATTEST_APP_IDS", "none") // App Attest has its own test below; a real attestation needs an iPhone
	h := startHub(t)
	alice := h.browser()
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	alice.register(h.device(), setup, "Alice", "Example Family")

	verifier, challenge := pkce()
	h.secret(verifier)
	var approved struct {
		Code string `json:"code"`
	}
	alice.json(http.MethodPost, "/api/me/app-connect", map[string]string{"challenge": challenge}, http.StatusCreated, &approved)
	require.Len(t, approved.Code, 43)
	h.secret(approved.Code)
	code, _, raw := alice.do(http.MethodPost, "/api/me/app-connect", map[string]string{"challenge": "short"})
	assert.Equal(t, http.StatusBadRequest, code, "%s", raw)

	phone := h.appClient()
	other, _ := pkce()
	code, raw = phone.do(http.MethodPost, "/api/auth/app-connect/token", map[string]string{"code": approved.Code, "verifier": other})
	assert.Equal(t, http.StatusNotFound, code, "a wrong verifier: %s", raw)
	code, raw = phone.do(http.MethodPost, "/api/auth/app-connect/token", map[string]string{"code": approved.Code, "verifier": verifier})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var linked struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(raw, &linked))
	require.Len(t, linked.Token, 43)
	h.secret(linked.Token)
	code, raw = phone.do(http.MethodPost, "/api/auth/app-connect/token", map[string]string{"code": approved.Code, "verifier": verifier})
	assert.Equal(t, http.StatusNotFound, code, "a code is used once: %s", raw)

	// The token is a device link: the join page's lookup knows it, as a device link of Alice's.
	code, raw = phone.do(http.MethodPost, "/api/auth/token", map[string]string{"token": linked.Token})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"device"`)

	// A request from a browser is no app: the exchange refuses it.
	code, _, raw = alice.do(http.MethodPost, "/api/auth/app-connect/token", map[string]string{"code": approved.Code, "verifier": verifier})
	assert.Equal(t, http.StatusBadRequest, code, "%s", raw)

	assert.NotContains(t, h.allLogs(), approved.Code)
	assert.NotContains(t, h.allLogs(), linked.Token)
}

// TestEndToEndAppAttest: with attestation on (the default), the exchange needs an App Attest attestation: a request
// with none, or with garbage, gets 400 attestation_invalid, whatever the code and verifier. That the refusal leaves the
// grant alive is the gatekeeper's own test's (the checks run before the code is looked at). A real attestation needs an iPhone, so the verification is the gatekeeper's own tests'; here is the hub's
// wiring. With "none" (TestEndToEndAppConnect) the exchange works without one.
func TestEndToEndAppAttest(t *testing.T) {
	h := startHub(t)
	alice := h.browser()
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	alice.register(h.device(), setup, "Alice", "Example Family")

	verifier, challenge := pkce()
	h.secret(verifier)
	var approved struct {
		Code string `json:"code"`
	}
	alice.json(http.MethodPost, "/api/me/app-connect", map[string]string{"challenge": challenge}, http.StatusCreated, &approved)
	h.secret(approved.Code)

	phone := h.appClient()
	for name, body := range map[string]map[string]string{
		"no attestation":  {"code": approved.Code, "verifier": verifier},
		"garbage":         {"code": approved.Code, "verifier": verifier, "key_id": "AAAA", "attestation": "AAAA"},
		"empty fields":    {"code": approved.Code, "verifier": verifier, "key_id": "", "attestation": ""},
		"wrong verifier":  {"code": approved.Code, "verifier": "short"},
		"no code at all":  {"verifier": verifier},
		"only the key id": {"code": approved.Code, "verifier": verifier, "key_id": "AAAA"},
	} {
		code, raw := phone.do(http.MethodPost, "/api/auth/app-connect/token", body)
		assert.Equal(t, http.StatusBadRequest, code, "%s: %s", name, raw)
		assert.Contains(t, string(raw), "attestation_invalid", "%s: %s", name, raw)
	}

	assert.NotContains(t, h.allLogs(), approved.Code)
}

// TestEndToEndAppConnectOff: a demo hub (FH_APP_CONNECT=off, FH_OPERATOR_LINKS=on) announces no app connect and no App
// Attest, has no app connect routes and says on /connect-app that no app is set up; the iPhone app then redeems an
// operator's device link itself, with its own key and the session header (the native path), and never gets a cookie.
func TestEndToEndAppConnectOff(t *testing.T) {
	t.Setenv("FH_OPERATOR_LINKS", "on")
	dep := admintest.NewDeployer()
	h := startHubWith(t, map[string]string{"FH_APP_CONNECT": "off"},
		fx.Decorate(func(core.Deployer) core.Deployer { return dep }), func(*hub, config.Config) {})

	// Discovery: the native features are on, app connect and App Attest are not there, nor is the app's scheme.
	alice := h.browser()
	var doc struct {
		Gatekeeper map[string]json.RawMessage `json:"gatekeeper"`
		App        json.RawMessage            `json:"app"`
	}
	alice.json(http.MethodGet, "/.well-known/family-hub", nil, http.StatusOK, &doc)
	assert.NotContains(t, doc.Gatekeeper, "app_connect")
	assert.NotContains(t, doc.Gatekeeper, "app_attest")
	assert.JSONEq(t, "true", string(doc.Gatekeeper["native_sessions"]))
	assert.JSONEq(t, "true", string(doc.Gatekeeper["device_links"]))
	assert.JSONEq(t, "null", string(doc.App))

	// /connect-app: the page carries no app scheme (it says that no app is set up), and the routes behind it are gone.
	code, _, body := alice.do(http.MethodGet, "/connect-app", nil)
	require.Equal(t, http.StatusOK, code, "the SPA is built (make web) before the e2e tests")
	assert.NotContains(t, string(body), `<meta name="fh-app-scheme"`)
	verifier, challenge := pkce()
	h.secret(verifier)
	code, _, raw := alice.do(http.MethodPost, "/api/me/app-connect", map[string]string{"challenge": challenge})
	assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, code, "%s", raw)
	phone := h.appClient()
	code, raw = phone.do(http.MethodPost, "/api/auth/app-connect/token", map[string]string{"code": challenge, "verifier": verifier})
	assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, code, "%s", raw)

	// The superadmin, made on the web as always.
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	admin := alice.register(h.device(), setup, "Alice", "Example Family")

	// The operator hands out a device link with a token of their own (the nightly reset re-issues the same one).
	token, _ := pkce()
	h.secret(token)
	var out bytes.Buffer
	require.NoError(t, adminsock.NewClient(h.sock).Run(t.Context(), "issue-link",
		[]string{"device", string(admin.Person.ID)}, []byte(token+"\n"), &out))
	assert.Contains(t, out.String(), h.url+"/join#t="+token)

	// The app's native path: the link's kind, then the app's own key (a new device here) and the session header.
	code, raw = phone.do(http.MethodPost, "/api/auth/token", map[string]string{"token": token})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"device"`)
	code, raw = phone.do(http.MethodPost, "/api/auth/register/begin", map[string]string{"token": token})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	require.NoError(t, json.Unmarshal(raw, &begun))
	d := h.device()
	opts, err := virtualwebauthn.ParseAttestationOptions(string(begun.Options))
	require.NoError(t, err)
	d.auth.Options.UserHandle = []byte(opts.UserID)
	cred := virtualwebauthn.CreateAttestationResponse(d.rp, d.auth, d.cred, *opts)
	code, raw = phone.do(http.MethodPost, "/api/auth/register/finish",
		map[string]any{"credential": json.RawMessage(cred), "session_transport": "header"})
	require.Equal(t, http.StatusOK, code, "%s", raw)
	var signed struct {
		Person struct {
			Name string `json:"name"`
		} `json:"person"`
		Session struct {
			Token string `json:"token"`
			Kind  string `json:"kind"`
		} `json:"session"`
	}
	require.NoError(t, json.Unmarshal(raw, &signed))
	require.Len(t, signed.Session.Token, 43)
	assert.Equal(t, "app", signed.Session.Kind)
	assert.Equal(t, "Alice", signed.Person.Name)
	phone.token = signed.Session.Token
	h.secret(phone.token)
	code, raw = phone.do(http.MethodGet, "/api/me", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"name":"Alice"`)

	// A link works once.
	other := h.appClient()
	code, raw = other.do(http.MethodPost, "/api/auth/token", map[string]string{"token": token})
	assert.Equal(t, http.StatusNotFound, code, "%s", raw)

	assert.NotContains(t, h.allLogs(), token)
	assert.NotContains(t, h.allLogs(), signed.Session.Token)
}
