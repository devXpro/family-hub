//go:build integration

package e2e

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/fx"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/check"
	"github.com/devXpro/family-hub/internal/notify"
	"github.com/devXpro/family-hub/internal/pushrelay"
	"github.com/devXpro/family-hub/pkg/contract"
)

// accMember is one person of the family in this walk: a browser, the phone that holds the passkey, and the id.
type accMember struct {
	name string
	b    *browser
	d    *device
	id   core.PersonID
	acc  string // the account's id, as an outbox item names it
}

// accJoin invites a member as the owner and registers them in their own browser.
func (h *hub) accJoin(owner *accMember, name string) *accMember {
	h.t.Helper()
	var invite struct {
		URL string `json:"url"`
	}
	owner.b.json(http.MethodPost, "/api/account/invites", map[string]string{"name": name}, http.StatusOK, &invite)
	token, ok := strings.CutPrefix(invite.URL, h.url+"/join#t=")
	require.True(h.t, ok, invite.URL)
	h.secret(token)
	m := &accMember{name: name, b: h.browser(), d: h.device()}
	me := m.b.register(m.d, token, name, "")
	m.id, m.acc = me.Person.ID, string(me.Account.ID)
	return m
}

// stepUp makes a fresh passkey assertion in the member's session, as the SPA's confirmation sheet does.
func (m *accMember) stepUp() {
	t := m.b.h.t
	t.Helper()
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	m.b.json(http.MethodPost, "/api/auth/stepup/begin", map[string]any{}, http.StatusOK, &begun)
	opts, err := virtualwebauthn.ParseAssertionOptions(string(begun.Options))
	require.NoError(t, err)
	resp := virtualwebauthn.CreateAssertionResponse(m.d.rp, m.d.auth, m.d.cred, *opts)
	m.b.json(http.MethodPost, "/api/auth/stepup/finish", map[string]any{"credential": json.RawMessage(resp)},
		http.StatusOK, nil)
}

// expireStepUp ends the step-up window of every session of the person, as five minutes of waiting would.
func (h *hub) expireStepUp(person core.PersonID) {
	h.t.Helper()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(h.t, err)
	defer func() { _ = client.Disconnect(h.t.Context()) }()
	res, err := client.Database(h.db).Collection("sessions").UpdateMany(h.t.Context(),
		bson.D{{Key: "person_id", Value: string(person)}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "step_up_until", Value: time.Now().Add(-time.Minute)}}}})
	require.NoError(h.t, err)
	require.Positive(h.t, res.ModifiedCount, "the person has a session with a step-up")
}

// appLogin signs the person's passkey in as the iPhone app (the session in the header).
func (h *hub) appLogin(d *device) *appClient {
	h.t.Helper()
	phone := h.appClient()
	code, raw := phone.do(http.MethodPost, "/api/auth/login/begin", map[string]any{})
	require.Equal(h.t, http.StatusOK, code, "%s", raw)
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	require.NoError(h.t, json.Unmarshal(raw, &begun))
	opts, err := virtualwebauthn.ParseAssertionOptions(string(begun.Options))
	require.NoError(h.t, err)
	resp := virtualwebauthn.CreateAssertionResponse(d.rp, d.auth, d.cred, *opts)
	code, raw = phone.do(http.MethodPost, "/api/auth/login/finish",
		map[string]any{"credential": json.RawMessage(resp), "session_transport": "header"})
	require.Equal(h.t, http.StatusOK, code, "%s", raw)
	var signed struct {
		Session struct {
			Token string `json:"token"`
		} `json:"session"`
	}
	require.NoError(h.t, json.Unmarshal(raw, &signed))
	require.NotEmpty(h.t, signed.Session.Token)
	phone.token = signed.Session.Token
	h.secret(phone.token)
	return phone
}

// accAccount is the part of GET /api/account this walk reads.
type accAccount struct {
	Modules []accModule `json:"modules"`
	Leaving []struct {
		ID     string `json:"id"`
		Hidden bool   `json:"hidden"`
	} `json:"leaving"`
}

type accModule struct {
	ID      string     `json:"id"`
	Enabled bool       `json:"enabled"`
	Access  *accAccess `json:"access"`
}

func (a accAccount) has(id string) bool {
	return slices.ContainsFunc(a.Modules, func(m accModule) bool { return m.ID == id })
}

// access is the owner's view of the module's access.
func (a accAccount) access(id string) accAccess {
	for _, m := range a.Modules {
		if m.ID == id && m.Access != nil {
			return *m.Access
		}
	}
	return accAccess{}
}

func (m *accMember) account() accAccount {
	var a accAccount
	m.b.json(http.MethodGet, "/api/account", nil, http.StatusOK, &a)
	return a
}

// errorCode is the hub's "error" of an answer body.
func errorCode(t *testing.T, raw []byte) string {
	t.Helper()
	var e struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(raw, &e), "%s", raw)
	return e.Error
}

// accAccess is the answer of PUT .../access.
type accAccess struct {
	Mode   string   `json:"mode"`
	People []string `json:"people"`
}

// setAccess sends the owner's change of a module's access (the step-up is the caller's) and requires 200.
func (m *accMember) setAccess(module string, body map[string]any) accAccess {
	m.b.h.t.Helper()
	var out accAccess
	m.b.json(http.MethodPut, "/api/account/modules/"+module+"/access", body, http.StatusOK, &out)
	return out
}

func ids(people ...*accMember) []string {
	out := make([]string, 0, len(people))
	for _, p := range people {
		out = append(out, string(p.id))
	}
	slices.Sort(out)
	return out
}

// bearerStatus is the status the MCP door gives a bearer token for the module.
func (h *hub) bearerStatus(token, module string) int {
	h.t.Helper()
	b := &browser{h: h, hc: &http.Client{Transport: bearer{base: h.transport(), token: token},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	status, _, _ := b.do(http.MethodPost, "/mcp/"+module, map[string]any{})
	return status
}

// refresh trades a refresh token the way an assistant's backend does and returns the status and the error code.
func (h *hub) refresh(c connector) (int, string) {
	h.t.Helper()
	backend := &browser{h: h, hc: &http.Client{Transport: h.transport(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	status, _, raw := backend.do(http.MethodPost, "/oauth/token", url.Values{"grant_type": {"refresh_token"},
		"refresh_token": {c.refresh}, "client_id": {c.clientID}})
	if status == http.StatusOK {
		return status, ""
	}
	var e struct {
		Error string `json:"error"`
	}
	require.NoError(h.t, json.Unmarshal(raw, &e), "%s", raw)
	return status, e.Error
}

// consentAnswers starts a new connector for the module as b and returns what the consent page's two calls answer:
// the transaction's view and the approval.
func (b *browser) consentAnswers(module, redirect string) (view, approve int) {
	t := b.h.t
	t.Helper()
	backend := &browser{h: b.h, hc: &http.Client{Transport: b.h.transport(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	var reg struct {
		ClientID string `json:"client_id"`
	}
	backend.json(http.MethodPost, "/oauth/register", map[string]any{
		"redirect_uris": []string{redirect}, "token_endpoint_auth_method": "none", "client_name": "Claude",
	}, http.StatusCreated, &reg)
	verifier, challenge := pkce()
	b.h.secret(verifier)
	q := url.Values{"response_type": {"code"}, "client_id": {reg.ClientID}, "redirect_uri": {redirect},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "state": {"st-" + randHex(4)},
		"resource": {b.h.url + "/mcp/" + module}, "scope": {"mcp"}}
	status, hdr, raw := b.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	require.Equal(t, http.StatusFound, status, "%s", raw)
	txn, ok := strings.CutPrefix(hdr.Get("Location"), "/consent?txn=")
	require.True(t, ok, hdr.Get("Location"))
	b.h.secret(txn)
	view, _, raw = b.do(http.MethodGet, "/api/oauth/txn/"+txn, nil)
	if view != http.StatusOK {
		assert.Equal(t, "forbidden", errorCode(t, raw))
	}
	approve, _, raw = b.do(http.MethodPost, "/api/oauth/txn/"+txn+"/approve", nil)
	if approve != http.StatusOK {
		assert.Equal(t, "forbidden", errorCode(t, raw))
	}
	return view, approve
}

// accPush opens a push the relay got, with the device's seal key.
func accPush(t *testing.T, p pushrelay.SendRequest, key []byte, device string) notify.Plain {
	t.Helper()
	var outer struct {
		R string `json:"r"`
		S string `json:"s"`
	}
	require.NoError(t, json.Unmarshal(p.Payload, &outer))
	require.Equal(t, device, outer.R)
	padded, err := notify.Open(key, notify.AAD(ringBundle, device), outer.S)
	require.NoError(t, err)
	var plain notify.Plain
	require.NoError(t, json.Unmarshal(bytes.TrimRight(padded, "\x00"), &plain))
	return plain
}

// resultOf finds the result the module got for the item.
func (f *ringFixture) resultOf(id string) (contract.NotifyResult, bool) {
	results, _ := f.got()
	for _, r := range results {
		if r.ID == id {
			return r, true
		}
	}
	return contract.NotifyResult{}, false
}

// TestEndToEndModuleAccess walks every door of the per-person module access through the real stack: Alice (the
// owner), Bob and Carol (members) and Dana (a member who is on the list for a while), each with a passkey and an
// assistant connected to hello. hello is the module behind the MCP door, the tab, the form, the status and the setup;
// ring, a fixture served in the test process, is the module of the notifications: it rings Carol's phone and reports
// what became of every item.
//
// The owner picks Bob alone. From that moment Carol's assistant is out (the token, the refresh token and a new
// connector), her account lists, pins, tab, action, form, status, setup, icon and notification switches know no
// such module, her pin is gone, and a call that rang her phone reads as missed and ends refused/no_access, as does
// an item the module leaves for her afterwards. Bob and Alice are untouched. Putting Carol back lets her connect
// again with a new consent, and the module is never told to forget her. Removing Dana takes her off the list. A module
// switched off for the whole family keeps its ringing call answerable, as before access existed.
func TestEndToEndModuleAccess(t *testing.T) {
	relay := &fakeRelay{t: t}
	relaySrv := httptest.NewServer(relay)
	t.Cleanup(relaySrv.Close)

	dep := admintest.NewDeployer()
	var ring *ringFixture
	h := startHubWith(t, map[string]string{
		"FH_PUSH_RELAY":  relaySrv.URL,
		"FH_APP_BUNDLES": "ios:" + ringBundle + ",watchos:" + ringBundle + ".watchkitapp",
	}, fx.Decorate(func(core.Deployer) core.Deployer { return dep }), func(h *hub, cfg config.Config) {
		jwks := filepath.Join(cfg.Identity().KeysDir(), "identity.jwks")
		man, problems := check.Inspect(filepath.Join(repoRoot(), "examples", "hello"), "")
		require.Empty(t, problems)
		dep.SetInfo(deployapi.ModuleInfo{ID: "hello", Repo: "github.com/example/hello", Path: "examples/hello",
			Commit: strings.Repeat("ab", 20), State: string(core.ModuleRunning), Upstream: runHello(t, jwks, h.url),
			Manifest: man, Since: time.Now().UTC()})
		var upstream string
		ring, upstream = runRingFixture(t, jwks, h.url)
		ringMan := ringManifest(t)
		ringMan.PersonDelete = true // so that the removal of a member reaches the fixture, and its record means something
		require.Empty(t, contract.Validate(ringMan))
		dep.SetInfo(deployapi.ModuleInfo{ID: ringModule, Repo: "github.com/example/ring", Path: "app",
			Commit: strings.Repeat("ef", 20), State: string(core.ModuleRunning), Upstream: upstream,
			Manifest: ringMan, Since: time.Now().UTC()})
	})

	// The family: Alice signs up with the setup link and invites Bob, Carol and Dana. Both modules are shown to her
	// account by the superadmin (she is it) and switched on.
	link := h.adminRun("setup-link")
	i := strings.Index(link, h.url+"/setup#t=")
	require.GreaterOrEqual(t, i, 0, link)
	setup := strings.Fields(link[i+len(h.url+"/setup#t="):])[0]
	h.secret(setup)
	alice := &accMember{name: "Alice", b: h.browser(), d: h.device()}
	me := alice.b.register(alice.d, setup, "Alice", "Example Family")
	alice.id, alice.acc = me.Person.ID, string(me.Account.ID)
	for _, m := range []string{"hello", ringModule} {
		alice.b.json(http.MethodPut, "/api/admin/modules/"+m+"/visibility",
			map[string]any{"all": true, "accounts": []string{}}, http.StatusOK, nil)
		alice.b.json(http.MethodPost, "/api/account/modules/"+m+"/enable", nil, http.StatusNoContent, nil)
	}
	bob, carol, dana := h.accJoin(alice, "Bob"), h.accJoin(alice, "Carol"), h.accJoin(alice, "Dana")
	family := []*accMember{alice, bob, carol}

	// 1. The whole family, the default: everyone sees hello, connects an assistant and pins its tab. Only the owner's
	// payload carries the access.
	conns := map[core.PersonID]connector{}
	sessions := map[core.PersonID]*mcp.ClientSession{}
	for _, m := range family {
		acc := m.account()
		require.True(t, acc.has("hello"), m.name)
		require.True(t, acc.has(ringModule), m.name)
		for _, mod := range acc.Modules {
			if m == alice {
				require.NotNil(t, mod.Access, "the owner reads the access of %s", mod.ID)
				assert.Equal(t, "all", mod.Access.Mode)
			} else {
				assert.Nil(t, mod.Access, "%s must not learn the access lists", m.name)
			}
		}
		conns[m.id] = m.b.connect("hello", chatgptReturn, "ChatGPT")
		s := h.mcpSession("hello", conns[m.id])
		sessions[m.id] = s
		assert.Contains(t, callText(t, s, "note_add", map[string]any{"text": m.name + " was here"}), "notes")
		m.b.json(http.MethodPut, "/api/me/tabs/hello", map[string]any{"pinned": true}, http.StatusNoContent, nil)
	}
	for _, m := range family {
		assert.Contains(t, callText(t, h.mcpSession("hello", conns[m.id]), "note_list", nil), "Carol was here", m.name)
	}

	// Carol's phone: her passkey signs the app in, and the app registers an iPhone for the ring module's calls.
	carolPhone := h.appLogin(carol.d)
	sealKey := make([]byte, 32)
	_, _ = rand.Read(sealKey)
	h.secret(base64.StdEncoding.EncodeToString(sealKey))
	const carolDevice = "dCarol-iPhone-e2e-0001"
	voip, alert := strings.Repeat("a1", 32), strings.Repeat("b2", 32)
	h.secret(voip)
	h.secret(alert)
	code, raw := carolPhone.do(http.MethodPut, "/api/me/devices/"+carolDevice, map[string]any{"platform": "ios",
		"bundle": ringBundle, "env": "production", "voip_token": voip, "alert_token": alert,
		"seal_key": base64.StdEncoding.EncodeToString(sealKey), "name": "iPhone"})
	require.Equal(t, http.StatusCreated, code, "%s", raw)
	var reg struct {
		Secret string `json:"secret"`
	}
	require.NoError(t, json.Unmarshal(raw, &reg))
	h.secret(reg.Secret)
	code, raw = carolPhone.do(http.MethodGet, "/api/me/notify", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), `"id":"hello"`)
	assert.Contains(t, string(raw), `"id":"ring"`)

	// A call of ring rings Carol's phone: the relay gets the VoIP push, whose capability reads the call as ringing.
	require.NoError(t, ring.box.Add(contract.OutboxItem{ID: "carol:1", Account: alice.acc, Person: string(carol.id),
		Kind: contract.NotifyCall, Title: "Pills", Speech: "Time for the pills",
		CreatedAt: time.Now().UTC().Format(time.RFC3339)}))
	voipPush := func(n int) notify.Plain {
		var plain notify.Plain
		require.Eventually(t, func() bool {
			var got []pushrelay.SendRequest
			for _, p := range relay.pushes() {
				if p.Token == voip {
					got = append(got, p)
				}
			}
			if len(got) < n {
				return false
			}
			plain = accPush(t, got[n-1], sealKey, carolDevice)
			return true
		}, 30*time.Second, 50*time.Millisecond, "the call never reached the relay")
		h.secret(plain.Cap)
		return plain
	}
	call1 := voipPush(1)
	anon := h.appClient()
	callPath := func(c notify.Plain) string { return "/api/notify/public/v1/calls/" + c.ID }
	code, raw = anon.do(http.MethodGet, callPath(call1)+"?cap="+call1.Cap, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.JSONEq(t, `{"state":"ringing"}`, string(raw))

	// 2. The owner without a fresh passkey is asked for one; a member is not the owner at all.
	h.expireStepUp(alice.id)
	status, _, raw := alice.b.do(http.MethodPut, "/api/account/modules/hello/access",
		map[string]any{"mode": "selected", "people": ids(bob)})
	require.Equal(t, http.StatusForbidden, status, "%s", raw)
	assert.Equal(t, "step_up_required", errorCode(t, raw))
	status, _, raw = bob.b.do(http.MethodPut, "/api/account/modules/hello/access",
		map[string]any{"mode": "selected", "people": ids(bob)})
	require.Equal(t, http.StatusForbidden, status, "%s", raw)
	assert.Equal(t, "forbidden", errorCode(t, raw))
	assert.Equal(t, "all", alice.account().access("hello").Mode, "nothing changed")

	// 3. Alice confirms with her passkey and picks Bob alone for both modules; the answer is the stored list, the
	// owner's id never in it, and the family's log says so.
	alice.stepUp()
	got := alice.setAccess("hello", map[string]any{"mode": "selected", "people": []string{string(bob.id), string(alice.id), string(bob.id)}})
	assert.Equal(t, accAccess{Mode: "selected", People: ids(bob)}, got)
	alice.setAccess(ringModule, map[string]any{"mode": "selected", "people": ids(bob)})
	acc := alice.account()
	for _, m := range acc.Modules {
		require.NotNil(t, m.Access, m.ID)
		assert.Equal(t, "selected", m.Access.Mode, m.ID)
		assert.Equal(t, ids(bob), m.Access.People, m.ID)
	}
	var audit []struct {
		Action string          `json:"action"`
		Target string          `json:"target"`
		Detail json.RawMessage `json:"detail"`
	}
	alice.b.json(http.MethodGet, "/api/account/audit", nil, http.StatusOK, &audit)
	var changes int
	for _, e := range audit {
		if e.Action == "module.access" && e.Target == "hello" {
			changes++
			assert.JSONEq(t, `{"mode":"selected","people":"1","revoked":"1"}`, string(e.Detail),
				"one person is left out (Carol, with one connection), and the detail names no one")
		}
	}
	assert.Equal(t, 1, changes, "the family log holds module.access for hello once")

	// 4. Carol is out of hello, through every door.
	t.Run("carol is left out", func(t *testing.T) {
		assert.Equal(t, http.StatusUnauthorized, h.bearerStatus(conns[carol.id].access, "hello"),
			"her access token was revoked with her connection")
		status, errCode := h.refresh(conns[carol.id])
		assert.Equal(t, http.StatusBadRequest, status)
		assert.Equal(t, "invalid_grant", errCode)
		view, approve := carol.b.consentAnswers("hello", claudeReturn)
		assert.Equal(t, http.StatusForbidden, view, "a new connector stops at the consent")
		assert.Equal(t, http.StatusForbidden, approve)

		acc := carol.account()
		assert.False(t, acc.has("hello"), "the account lists no such module")
		assert.False(t, acc.has(ringModule), "and ring, which the owner picked Bob for too")
		assert.Empty(t, acc.Leaving, "she holds no personal setup of hello")

		notFound := func(method, path string, body any) {
			t.Helper()
			status, _, raw := carol.b.do(method, path, body)
			assert.Equal(t, http.StatusNotFound, status, "%s %s: %s", method, path, raw)
			assert.Equal(t, "not_found", errorCode(t, raw), "%s %s", method, path)
		}
		var tabs struct {
			Modules []struct {
				ID string `json:"id"`
			} `json:"modules"`
		}
		carol.b.json(http.MethodGet, "/api/me/tabs", nil, http.StatusOK, &tabs)
		for _, m := range tabs.Modules {
			assert.NotEqual(t, "hello", m.ID, "the tab is not listed")
		}
		notFound(http.MethodPut, "/api/me/tabs/hello", map[string]any{"pinned": true})
		notFound(http.MethodGet, "/api/account/modules/hello/tab", nil)
		notFound(http.MethodPost, "/api/account/modules/hello/tab/action",
			map[string]string{"section": "s", "row": "r", "action": "delete"})
		const form = "/api/account/modules/hello/forms/note"
		notFound(http.MethodGet, form+"?lang=en&section=&row=&action=add", nil)
		notFound(http.MethodPost, form, map[string]any{"action": "add", "values": map[string]string{"text": "x"}})
		notFound(http.MethodGet, "/api/account/modules/hello/status", nil)
		notFound(http.MethodGet, "/api/account/modules/hello/setup", nil)
		notFound(http.MethodGet, "/api/account/icons/hello", nil)
		notFound(http.MethodPut, "/api/me/notify/hello", map[string]any{"alert": false})
		var icons map[string]string
		carol.b.json(http.MethodGet, "/api/account/icons", nil, http.StatusOK, &icons)
		assert.NotContains(t, icons, "hello")
		_, _, raw = carol.b.do(http.MethodGet, "/api/me/notify", nil)
		assert.NotContains(t, string(raw), `"id":"hello"`, "the notification switches skip it")
		assert.NotContains(t, string(raw), `"id":"ring"`, "and ring's too, as she is out of it")
		status, _, _ = bob.b.do(http.MethodGet, "/api/account/modules/hello/tab", nil)
		assert.Equal(t, http.StatusOK, status, "Bob reaches the same door")
	})

	// 5. Bob and Alice: unchanged. The tokens they already hold work; the pins stay.
	for _, m := range []*accMember{alice, bob} {
		assert.Contains(t, callText(t, sessions[m.id], "note_list", nil), m.name+" was here", m.name)
		var pins struct {
			Modules []struct {
				ID     string `json:"id"`
				Pinned bool   `json:"pinned"`
			} `json:"modules"`
		}
		m.b.json(http.MethodGet, "/api/me/tabs", nil, http.StatusOK, &pins)
		pinned := false
		for _, p := range pins.Modules {
			pinned = pinned || (p.ID == "hello" && p.Pinned)
		}
		assert.True(t, pinned, "%s keeps the pin", m.name)
		_, errCode := h.refresh(conns[m.id])
		assert.Empty(t, errCode, "%s's refresh token still works", m.name)
	}

	// 6. ring: Carol's ringing call reads missed, can no longer be answered, and ends refused/no_access, which the
	// module hears. An item the module leaves for her now ends the same, and nothing more reaches her phone; Bob's
	// item passes the check (he has no phone, so it ends there, not at the access).
	t.Run("notify follows access", func(t *testing.T) {
		code, raw := anon.do(http.MethodGet, callPath(call1)+"?cap="+call1.Cap, nil)
		require.Equal(t, http.StatusOK, code, "%s", raw)
		assert.JSONEq(t, `{"state":"missed"}`, string(raw), "a call of a person left out reads as missed")
		code, _ = anon.do(http.MethodPost, callPath(call1)+"/answer", map[string]string{"cap": call1.Cap, "device": carolDevice})
		assert.Equal(t, http.StatusNotFound, code, "she cannot answer it")
		require.Eventually(t, func() bool { _, ok := ring.resultOf("carol:1"); return ok }, 30*time.Second,
			50*time.Millisecond, "the module never heard what became of the call")
		res, _ := ring.resultOf("carol:1")
		assert.Equal(t, contract.ResultRefused, res.State)
		assert.Equal(t, contract.RefusedNoAccess, res.Reason)

		pushesBefore := len(relay.pushes())
		accountID := alice.acc
		require.NoError(t, ring.box.Add(contract.OutboxItem{ID: "carol:2", Account: accountID, Person: string(carol.id),
			Kind: contract.NotifyAlert, Title: "Walk", CreatedAt: time.Now().UTC().Format(time.RFC3339)}))
		require.NoError(t, ring.box.Add(contract.OutboxItem{ID: "bob:1", Account: accountID, Person: string(bob.id),
			Kind: contract.NotifyAlert, Title: "Walk", CreatedAt: time.Now().UTC().Format(time.RFC3339)}))
		require.Eventually(t, func() bool {
			_, a := ring.resultOf("carol:2")
			_, b := ring.resultOf("bob:1")
			return a && b
		}, 30*time.Second, 50*time.Millisecond, "the module never heard what became of its items")
		res, _ = ring.resultOf("carol:2")
		assert.Equal(t, contract.ResultRefused, res.State)
		assert.Equal(t, contract.RefusedNoAccess, res.Reason)
		res, _ = ring.resultOf("bob:1")
		assert.Equal(t, contract.ResultNoDevices, res.State, "Bob passes the access check")
		assert.Len(t, relay.pushes(), pushesBefore, "nothing more was sent to Carol's phone")
	})

	// 7. Alice puts Carol back, with Dana beside her. Carol sees hello again, her pin is gone (she pins it anew), her
	// old assistant stays out, a new consent connects a new one, and the module never was told to forget her.
	alice.stepUp()
	got = alice.setAccess("hello", map[string]any{"mode": "selected", "people": ids(bob, carol, dana)})
	assert.Equal(t, accAccess{Mode: "selected", People: ids(bob, carol, dana)}, got)
	assert.True(t, carol.account().has("hello"), "Carol sees the module again")
	var tabs struct {
		Modules []struct {
			ID     string `json:"id"`
			Pinned bool   `json:"pinned"`
		} `json:"modules"`
	}
	carol.b.json(http.MethodGet, "/api/me/tabs", nil, http.StatusOK, &tabs)
	var found bool
	for _, m := range tabs.Modules {
		if m.ID == "hello" {
			found = true
			assert.False(t, m.Pinned, "her pin went with the exclusion")
		}
	}
	require.True(t, found, "the tab is listed for her again")
	assert.Equal(t, http.StatusUnauthorized, h.bearerStatus(conns[carol.id].access, "hello"), "the old token stays dead")
	_, errCode := h.refresh(conns[carol.id])
	assert.Equal(t, "invalid_grant", errCode, "and so does the old refresh token")
	carol.b.json(http.MethodPut, "/api/me/tabs/hello", map[string]any{"pinned": true}, http.StatusNoContent, nil)
	again := carol.b.connect("hello", claudeReturn, "Claude")
	assert.Contains(t, callText(t, h.mcpSession("hello", again), "note_list", nil), "Carol was here",
		"the data she left in the module stayed")
	assert.Empty(t, ring.forgotten(), "no person delete reached a module for her")

	// 8. Alice removes Dana from the family: the list no longer holds her id.
	require.Equal(t, ids(bob, carol, dana), alice.account().access("hello").People)
	alice.stepUp()
	alice.b.json(http.MethodDelete, "/api/account/members/"+string(dana.id), nil, http.StatusNoContent, nil)
	for _, m := range alice.account().Modules {
		require.NotNil(t, m.Access, m.ID)
		assert.NotContains(t, m.Access.People, string(dana.id), "%s: Dana is off the list", m.ID)
	}
	assert.Equal(t, ids(bob, carol), alice.account().access("hello").People)
	// The hub erases Dana from the modules that ask for it (ring does): the fixture's record works, and it holds her
	// and nobody else, Carol never.
	require.Eventually(t, func() bool { return len(ring.forgotten()) > 0 }, 40*time.Second, 200*time.Millisecond,
		"the hub never asked ring to forget Dana")
	assert.Equal(t, []string{string(dana.id)}, ring.forgotten())

	// A module switched off for the whole family keeps today's notify behaviour: a call that rings Carol after ring
	// is open to everybody again is still answerable once the owner switches it off.
	alice.stepUp()
	alice.setAccess(ringModule, map[string]any{"mode": "all"})
	require.NoError(t, ring.box.Add(contract.OutboxItem{ID: "carol:3", Account: alice.acc, Person: string(carol.id),
		Kind: contract.NotifyCall, Title: "Pills", CreatedAt: time.Now().UTC().Format(time.RFC3339)}))
	call2 := voipPush(2)
	alice.b.json(http.MethodPost, "/api/account/modules/"+ringModule+"/disable", nil, http.StatusNoContent, nil)
	code, raw = anon.do(http.MethodGet, callPath(call2)+"?cap="+call2.Cap, nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.JSONEq(t, `{"state":"ringing"}`, string(raw), "switching a module off ends no call early")
	code, raw = anon.do(http.MethodPost, callPath(call2)+"/answer", map[string]string{"cap": call2.Cap, "device": carolDevice})
	require.Equal(t, http.StatusNoContent, code, "%s", raw)
	require.Eventually(t, func() bool { _, ok := ring.resultOf("carol:3"); return ok }, 30*time.Second,
		50*time.Millisecond, "the module never heard the answer")
	res, _ := ring.resultOf("carol:3")
	assert.Equal(t, contract.ResultAnswered, res.State)

	// 9. No secret, token, code or capability reached a log line.
	logs := h.allLogs()
	for _, s := range h.secrets {
		assert.NotContains(t, logs, s, "a secret reached the logs")
	}
	assert.NotEmpty(t, h.logs.FilterMessage("request").All(), "the request log runs")
}
