//go:build integration

package e2e

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"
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
	"github.com/devXpro/family-hub/internal/gatekeeper"
	"github.com/devXpro/family-hub/pkg/contract"
)

// appStepUp makes a fresh passkey assertion in the app's session, as the app's confirmation does.
func (h *hub) appStepUp(phone *appClient, d *device) {
	h.t.Helper()
	code, raw := phone.do(http.MethodPost, "/api/auth/stepup/begin", map[string]any{})
	require.Equal(h.t, http.StatusOK, code, "%s", raw)
	var begun struct {
		Options json.RawMessage `json:"options"`
	}
	require.NoError(h.t, json.Unmarshal(raw, &begun))
	opts, err := virtualwebauthn.ParseAssertionOptions(string(begun.Options))
	require.NoError(h.t, err)
	resp := virtualwebauthn.CreateAssertionResponse(d.rp, d.auth, d.cred, *opts)
	code, raw = phone.do(http.MethodPost, "/api/auth/stepup/finish", map[string]any{"credential": json.RawMessage(resp)})
	require.Equal(h.t, http.StatusOK, code, "%s", raw)
}

// selfDeleteOf is the viewer's "self_delete" of GET /api/account ("" when absent).
func (m *accMember) selfDeleteOf() string {
	m.b.h.t.Helper()
	var acc struct {
		SelfDelete string `json:"self_delete"`
	}
	m.b.json(http.MethodGet, "/api/account", nil, http.StatusOK, &acc)
	return acc.SelfDelete
}

// docsNaming returns, per collection of the hub's database, the documents that hold s anywhere (as extended JSON).
func (h *hub) docsNaming(s string) map[string][]bson.M {
	h.t.Helper()
	ctx := h.t.Context()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(h.t, err)
	defer func() { _ = client.Disconnect(ctx) }()
	db := client.Database(h.db)
	names, err := db.ListCollectionNames(ctx, bson.D{})
	require.NoError(h.t, err)
	out := map[string][]bson.M{}
	for _, name := range names {
		cur, err := db.Collection(name).Find(ctx, bson.D{})
		require.NoError(h.t, err)
		for cur.Next(ctx) {
			doc, err := bson.MarshalExtJSON(cur.Current, false, false)
			require.NoError(h.t, err)
			if strings.Contains(string(doc), s) {
				var m bson.M
				require.NoError(h.t, cur.Decode(&m))
				out[name] = append(out[name], m)
			}
		}
		require.NoError(h.t, cur.Err())
		_ = cur.Close(ctx)
	}
	return out
}

// setRole changes a person's role in the gatekeeper's people collection. The hub offers no co-owners (the gatekeeper's
// CoOwners is off), but an account may hold two owners all the same, and that is the case of a co-owner leaving.
func (h *hub) setRole(p core.PersonID, role core.Role) {
	h.t.Helper()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	require.NoError(h.t, err)
	defer func() { _ = client.Disconnect(h.t.Context()) }()
	res, err := client.Database(h.db).Collection("people").UpdateOne(h.t.Context(),
		bson.D{{Key: "_id", Value: string(p)}}, bson.D{{Key: "$set", Value: bson.D{{Key: "role", Value: string(role)}}}})
	require.NoError(h.t, err)
	require.Equal(h.t, int64(1), res.ModifiedCount)
}

// joinToken is the token of a /join link.
func (h *hub) joinToken(url string) string {
	h.t.Helper()
	token, ok := strings.CutPrefix(url, h.url+"/join#t=")
	require.True(h.t, ok, url)
	h.secret(token)
	return token
}

// TestEndToEndSelfDelete: a member deletes their own account from the iPhone app, through the real hub on MongoDB.
// Bob has everything a person can leave behind: a browser session and the app's, an iPhone and an Apple Watch
// registered for notifications with a switch of his own, a call ringing on them, hello's tab pinned, his place in the
// list of people picked for hello, an assistant connected to hello, a device link he made and a recovery link his
// owner made for him. After DELETE /api/me every session of his is dead, his tokens too, his links are gone and
// cannot be redeemed, he is off hello's list, the call ends refused/person, ring (which declares person_delete) is
// asked to forget him with the hub's erase reason "removed", and the only documents of the hub's database that still
// name him are the family's log and the ended notification (until its TTL). A
// co-owner leaves the same way from the browser, whose cookie is cleared; the last owner and the superadmin are
// refused.
func TestEndToEndSelfDelete(t *testing.T) {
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
		ringMan.PersonDelete = true
		require.Empty(t, contract.Validate(ringMan))
		dep.SetInfo(deployapi.ModuleInfo{ID: ringModule, Repo: "github.com/example/ring", Path: "app",
			Commit: strings.Repeat("ef", 20), State: string(core.ModuleRunning), Upstream: upstream,
			Manifest: ringMan, Since: time.Now().UTC()})
	})

	// The family: Alice (the superadmin, owner of her account) with Bob and Carol; hello and ring on.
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
	bob, carol := h.accJoin(alice, "Bob"), h.accJoin(alice, "Carol")

	// 1. Everything of Bob's. hello is kept to Bob and Carol; Bob connects an assistant and pins its tab.
	alice.stepUp()
	alice.setAccess("hello", map[string]any{"mode": "selected", "people": ids(bob, carol)})
	conn := bob.b.connect("hello", chatgptReturn, "ChatGPT")
	assert.Contains(t, callText(t, h.mcpSession("hello", conn), "note_add", map[string]any{"text": "Bob was here"}),
		"notes")
	bob.b.json(http.MethodPut, "/api/me/tabs/hello", map[string]any{"pinned": true}, http.StatusNoContent, nil)
	var recovery struct {
		URL string `json:"url"`
	}
	alice.stepUp()
	alice.b.json(http.MethodPost, "/api/account/members/"+string(bob.id)+"/recovery", map[string]any{},
		http.StatusCreated, &recovery)
	recoveryToken := h.joinToken(recovery.URL)

	// His phone: the app signs in with his passkey, makes a device link, registers the iPhone and the watch and turns
	// ring's alerts off for himself.
	phone := h.appLogin(bob.d)
	code, raw := phone.do(http.MethodPost, "/api/me/device-links", nil)
	require.Equal(t, http.StatusCreated, code, "%s", raw)
	var dl struct {
		URL string `json:"url"`
	}
	require.NoError(t, json.Unmarshal(raw, &dl))
	deviceToken := h.joinToken(dl.URL)
	const iPhone, watch = "dBob-iPhone-e2e-0001", "dBob-Watch-e2e-00001"
	for _, d := range []struct {
		id   string
		body map[string]any
	}{
		{iPhone, map[string]any{"platform": "ios", "bundle": ringBundle, "env": "production",
			"voip_token": strings.Repeat("c3", 32), "alert_token": strings.Repeat("d4", 32), "name": "iPhone"}},
		{watch, map[string]any{"platform": "watchos", "bundle": ringBundle + ".watchkitapp", "env": "production",
			"voip_token": strings.Repeat("e5", 32), "name": "Apple Watch"}},
	} {
		key := make([]byte, 32)
		_, _ = rand.Read(key)
		h.secret(base64.StdEncoding.EncodeToString(key))
		h.secret(d.body["voip_token"].(string))
		d.body["seal_key"] = base64.StdEncoding.EncodeToString(key)
		code, raw = phone.do(http.MethodPut, "/api/me/devices/"+d.id, d.body)
		require.Equal(t, http.StatusCreated, code, "%s: %s", d.id, raw)
		var reg struct {
			Secret string `json:"secret"`
		}
		require.NoError(t, json.Unmarshal(raw, &reg))
		h.secret(reg.Secret)
	}
	code, raw = phone.do(http.MethodPut, "/api/me/notify/"+ringModule, map[string]any{"alert": false})
	require.Equal(t, http.StatusNoContent, code, "%s", raw)
	code, raw = phone.do(http.MethodGet, "/api/me/notify", nil)
	require.Equal(t, http.StatusOK, code, "%s", raw)
	assert.Contains(t, string(raw), iPhone)
	assert.Contains(t, string(raw), watch)

	// A call of ring rings him and stays open.
	require.NoError(t, ring.box.Add(contract.OutboxItem{ID: "bob:1", Account: alice.acc, Person: string(bob.id),
		Kind: contract.NotifyCall, Title: "Pills", CreatedAt: time.Now().UTC().Format(time.RFC3339)}))
	require.Eventually(t, func() bool { return len(relay.pushes()) > 0 }, 30*time.Second, 50*time.Millisecond,
		"the call never reached the relay")
	before := h.docsNaming(string(bob.id))
	for _, col := range []string{"people", "passkeys", "sessions", "oauth_grants", "invites", "tab_pins",
		"account_modules", "notify_devices", "notify_switches", "notify_items"} {
		assert.NotEmpty(t, before[col], "before: %s names Bob", col)
	}

	// 2. What each person is offered, and the refusals: the superadmin, and Bob without a fresh passkey or with a
	// wrong name.
	assert.Equal(t, "allowed", bob.selfDeleteOf())
	assert.Equal(t, "superadmin", alice.selfDeleteOf())
	status, _, raw := alice.b.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Alice"})
	require.Equal(t, http.StatusConflict, status, "%s", raw)
	assert.Equal(t, "superadmin", errorCode(t, raw))
	h.expireStepUp(bob.id)
	code, raw = phone.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Bob"})
	require.Equal(t, http.StatusForbidden, code, "%s", raw)
	assert.Equal(t, "step_up_required", errorCode(t, raw))
	h.appStepUp(phone, bob.d)
	code, raw = phone.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "bob"})
	require.Equal(t, http.StatusBadRequest, code, "%s", raw)

	// 3. Bob deletes his account from the app.
	code, raw = phone.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Bob"})
	require.Equal(t, http.StatusNoContent, code, "%s", raw)

	t.Run("his sessions, tokens and links are dead", func(t *testing.T) {
		code, _ := phone.do(http.MethodGet, "/api/me", nil)
		assert.Equal(t, http.StatusUnauthorized, code, "the app's session")
		status, _, _ := bob.b.do(http.MethodGet, "/api/me", nil)
		assert.Equal(t, http.StatusUnauthorized, status, "the browser's session")
		assert.Equal(t, http.StatusUnauthorized, h.bearerStatus(conn.access, "hello"), "the assistant's token")
		_, errCode := h.refresh(conn)
		assert.Equal(t, "invalid_grant", errCode, "the assistant's refresh token")
		for name, token := range map[string]string{"recovery": recoveryToken, "device": deviceToken} {
			status, _, raw := h.browser().do(http.MethodPost, "/api/auth/register/begin",
				map[string]string{"token": token, "name": "Bob", "account_name": ""})
			assert.GreaterOrEqual(t, status, http.StatusBadRequest, "the %s link: %s", name, raw)
			assert.Less(t, status, http.StatusInternalServerError, "the %s link: %s", name, raw)
		}
	})

	t.Run("the family keeps going without him", func(t *testing.T) {
		assert.Equal(t, ids(carol), alice.account().access("hello").People, "he is off hello's list")
		var acc struct {
			Members []struct {
				ID string `json:"id"`
			} `json:"members"`
		}
		alice.b.json(http.MethodGet, "/api/account", nil, http.StatusOK, &acc)
		require.Len(t, acc.Members, 2)
		for _, m := range acc.Members {
			assert.NotEqual(t, string(bob.id), m.ID)
		}
		assert.Contains(t, callText(t, h.mcpSession("hello", carol.b.connect("hello", claudeReturn, "Claude")),
			"note_list", nil), "Bob was here", "the family's data in the module stays")
	})

	t.Run("the hub erases him everywhere", func(t *testing.T) {
		require.Eventually(t, func() bool { return len(ring.forgotten()) > 0 }, 40*time.Second, 200*time.Millisecond,
			"the hub never asked ring to forget Bob")
		assert.Equal(t, []string{string(bob.id)}, ring.forgotten())
		require.Eventually(t, func() bool { _, ok := ring.resultOf("bob:1"); return ok }, 30*time.Second,
			50*time.Millisecond, "the module never heard what became of the call")
		res, _ := ring.resultOf("bob:1")
		assert.Equal(t, contract.ResultRefused, res.State)
		assert.Equal(t, contract.RefusedPerson, res.Reason)

		var audit []struct {
			Action string            `json:"action"`
			Actor  string            `json:"actor"`
			Target string            `json:"target"`
			Detail map[string]string `json:"detail"`
		}
		require.Eventually(t, func() bool {
			alice.b.json(http.MethodGet, "/api/account/audit", nil, http.StatusOK, &audit)
			for _, e := range audit {
				if e.Action == "person.erase" && e.Target == string(bob.id) {
					return true
				}
			}
			return false
		}, 40*time.Second, 200*time.Millisecond, "the erase was never recorded")
		var left, erased bool
		for _, e := range audit {
			switch {
			case e.Action == "account.member.leave" && e.Target == string(bob.id):
				left = true
				assert.Equal(t, map[string]string{"role": "member"}, e.Detail)
			case e.Action == "person.erase" && e.Target == string(bob.id):
				erased = true
				assert.Equal(t, core.EraseRemoved, e.Detail["reason"], "the reason of an owner's removal")
				assert.Contains(t, e.Detail["modules"], ringModule)
			}
		}
		assert.True(t, left, "the family's log says he left")
		assert.True(t, erased)

		// The only documents that still name him: the family's log and the ended call (dropped by its TTL index at
		// forget_at). His links went with him (the gatekeeper's PersonStore.Delete, v0.10.0-rc.2).
		after := h.docsNaming(string(bob.id))
		for col, docs := range after {
			t.Logf("%s: %d document(s) still name him", col, len(docs))
			switch col {
			case "audit":
			case "notify_items":
				for _, d := range docs {
					assert.Equal(t, "done", d["state"], "an ended notification")
					assert.NotNil(t, d["forget_at"], "with its TTL")
				}
			default:
				assert.Failf(t, "a record of Bob survived", "%s: %v", col, docs)
			}
		}
		assert.Empty(t, after["invites"], "his device link and the recovery link made for him went with him")
		assert.Len(t, after["notify_items"], 1, "the one ended call")
	})

	// 4. A co-owner leaves from the browser while Alice remains: 204 and the session cookie cleared.
	h.setRole(carol.id, core.RoleOwner)
	assert.Equal(t, "allowed", carol.selfDeleteOf())
	carol.stepUp()
	status, hdr, raw := carol.b.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Carol"})
	require.Equal(t, http.StatusNoContent, status, "%s", raw)
	cleared := false
	for _, c := range (&http.Response{Header: hdr}).Cookies() {
		cleared = cleared || c.Name == gatekeeper.Brand.SessionCookie && c.Value == "" && c.MaxAge < 0
	}
	assert.True(t, cleared, "the session cookie is cleared: %v", hdr.Values("Set-Cookie"))
	status, _, _ = carol.b.do(http.MethodGet, "/api/me", nil)
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.Empty(t, alice.account().access("hello").People, "the list is empty now")

	// 5. The last owner of another family is refused, with and without a fresh passkey, and stays.
	var created struct {
		Invite struct {
			URL string `json:"url"`
		} `json:"invite"`
	}
	alice.b.json(http.MethodPost, "/api/admin/accounts", map[string]string{"name": "Friends", "owner_name": "Riley"},
		http.StatusOK, &created)
	riley := &accMember{name: "Riley", b: h.browser(), d: h.device()}
	riley.id = riley.b.register(riley.d, h.joinToken(created.Invite.URL), "Riley", "").Person.ID
	assert.Equal(t, "last_owner", riley.selfDeleteOf())
	for _, fresh := range []bool{false, true} {
		if fresh {
			riley.stepUp()
		} else {
			h.expireStepUp(riley.id)
		}
		status, _, raw = riley.b.do(http.MethodDelete, "/api/me", map[string]string{"confirm": "Riley"})
		require.Equal(t, http.StatusConflict, status, "%s", raw)
		assert.Equal(t, "last_owner", errorCode(t, raw))
	}
	riley.b.json(http.MethodGet, "/api/me", nil, http.StatusOK, nil)
	assert.Equal(t, "superadmin", alice.selfDeleteOf(), "the superadmin is still refused")

	// 6. No secret, token, code or capability reached a log line.
	logs := h.allLogs()
	for _, s := range h.secrets {
		assert.NotContains(t, logs, s, "a secret reached the logs")
	}
}
