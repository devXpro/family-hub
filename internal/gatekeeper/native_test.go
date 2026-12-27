package gatekeeper

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/adminsock"
	"github.com/devXpro/mcp-gatekeeper/auth"

	"github.com/devXpro/family-hub/internal/admin/admintest"
	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
)

func commandNames(h *hub) []string {
	var names []string
	for _, c := range h.admin.Commands() {
		names = append(names, c.Name)
	}
	return names
}

// TestNativeWiring: the hub turns on the gatekeeper's native features (docs/NATIVE.md, "For Family Hub"): the session
// header, device links, recovery links, the app's name; and the discovery part says so, recovery included.
func TestNativeWiring(t *testing.T) {
	h := newHub(t)
	require.NotNil(t, h.discovery)
	assert.Equal(t, auth.Discovery{NativeLevel: auth.NativeLevel, PublicURL: publicURL, RPID: "hub.example.com",
		CSRFHeader: "X-Family-Hub", SessionScheme: "Session", NativeSessions: true, DeviceLinks: true, Recovery: true, AppConnect: true, AppAttest: true},
		*h.discovery)
	assert.Equal(t, []auth.App{{Name: "Family Hub AI", AAGUID: "ea9ba5e2-db21-4c93-aa9f-5bff64a5b17f",
		Product: "FamilyHub"}}, Apps)

	// Every new route is mounted: without a session each answers the gatekeeper's 401 or 403, never the engine's 404.
	for _, rt := range [][2]string{
		{http.MethodGet, "/api/me/sessions"},
		{http.MethodDelete, "/api/me/sessions/ses_aaaaaaaaaaaaaaaa"},
		{http.MethodDelete, "/api/me/recovery-notice"},
		{http.MethodPost, "/api/me/device-links"},
		{http.MethodGet, "/api/me/device-links"},
		{http.MethodDelete, "/api/me/device-links/inv_aaaaaaaaaaaaaaaa"},
		{http.MethodPost, "/api/account/members/per_aaaaaaaaaaaaaaaa/recovery"},
		{http.MethodDelete, "/api/account/members/per_aaaaaaaaaaaaaaaa/recovery"},
		{http.MethodPost, "/api/admin/owners/per_aaaaaaaaaaaaaaaa/recovery"},
		{http.MethodDelete, "/api/admin/owners/per_aaaaaaaaaaaaaaaa/recovery"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(rt[0], rt[1], nil)
		req.Header.Set(Brand.CSRFHeader, "1")
		h.engine.ServeHTTP(rec, req)
		assert.Contains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, rec.Code, "%s %s: %s", rt[0], rt[1],
			rec.Body)
	}

	// The operator links' admin command is off by default.
	assert.NotContains(t, commandNames(h), "issue-link")
}

func TestOperatorLinks(t *testing.T) {
	t.Setenv("FH_OPERATOR_LINKS", "on")
	h := newHub(t)
	assert.Contains(t, commandNames(h), "issue-link")
}

func TestAuthConfig(t *testing.T) {
	for env, want := range map[string]bool{"": false, "off": false, "on": true} {
		environ := map[string]string{}
		if env != "" {
			environ["FH_OPERATOR_LINKS"] = env
		}
		got, err := parseAuthConfig(environ)
		require.NoError(t, err, env)
		assert.Equal(t, want, got.operatorLinks, env)
	}
	for _, bad := range []string{"1", "true", "ON", "yes"} {
		_, err := parseAuthConfig(map[string]string{"FH_OPERATOR_LINKS": bad})
		require.ErrorContains(t, err, "FH_OPERATOR_LINKS must be on or off", bad)
	}
}

func TestAppAttestConfig(t *testing.T) {
	official := &auth.AppAttest{AppIDs: []string{OfficialAppID}}
	tests := []struct {
		name    string
		environ map[string]string
		want    *auth.AppAttest
	}{
		{"the official app by default", map[string]string{}, official},
		{"empty is the default", map[string]string{"FH_APP_ATTEST_APP_IDS": "  "}, official},
		{"a list, spaces trimmed", map[string]string{"FH_APP_ATTEST_APP_IDS": "ABCDE12345.org.example.app, FGHIJ67890.org.example.app.beta"},
			&auth.AppAttest{AppIDs: []string{"ABCDE12345.org.example.app", "FGHIJ67890.org.example.app.beta"}}},
		{"none switches it off", map[string]string{"FH_APP_ATTEST_APP_IDS": "none"}, nil},
		{"none ignores development", map[string]string{"FH_APP_ATTEST_APP_IDS": "none", "FH_APP_ATTEST_DEVELOPMENT": "on"}, nil},
		{"development on", map[string]string{"FH_APP_ATTEST_DEVELOPMENT": "on"},
			&auth.AppAttest{AppIDs: []string{OfficialAppID}, AllowDevelopment: true}},
		{"development off", map[string]string{"FH_APP_ATTEST_DEVELOPMENT": "off"}, official},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseAuthConfig(tt.environ)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.appAttest)
		})
	}

	for _, bad := range []string{"example.app", "abcde12345.org.example.app", "ABCDE1234.org.example.app",
		"ABCDE12345.", "ABCDE12345.org example", "ABCDE12345.org.example.app,", "none,ABCDE12345.org.example.app",
		"ABCDE12345.org.example.app,ABCDE12345.org.example.app"} {
		_, err := parseAuthConfig(map[string]string{"FH_APP_ATTEST_APP_IDS": bad})
		require.ErrorContains(t, err, "FH_APP_ATTEST_APP_IDS", bad)
	}
	for _, bad := range []string{"1", "true", "ON"} {
		_, err := parseAuthConfig(map[string]string{"FH_APP_ATTEST_DEVELOPMENT": bad})
		require.ErrorContains(t, err, "FH_APP_ATTEST_DEVELOPMENT must be on or off", bad)
	}
}

// TestAppAttestWiring: the hub starts with attestation on by default, off with "none", and refuses a malformed ID.
func TestAppAttestWiring(t *testing.T) {
	t.Setenv("FH_APP_ATTEST_APP_IDS", "none")
	h := newHub(t)
	assert.False(t, h.discovery.AppAttest)
	assert.True(t, h.discovery.AppConnect)
}

// TestAppConnectOff: with FH_APP_CONNECT=off the hub announces no app connect and no App Attest (which guards the app
// connect's exchange, so the auth refuses it without), has no app connect routes, and keeps every other native feature:
// the app then redeems a device link itself.
func TestAppConnectOff(t *testing.T) {
	t.Setenv("FH_OPERATOR_LINKS", "on")
	h := newHubWith(t, fx.Supply(config.AppConnect{Off: true}))
	assert.Equal(t, auth.Discovery{NativeLevel: auth.NativeLevel, PublicURL: publicURL, RPID: "hub.example.com",
		CSRFHeader: "X-Family-Hub", SessionScheme: "Session", NativeSessions: true, DeviceLinks: true, Recovery: true},
		*h.discovery)
	assert.Contains(t, commandNames(h), "issue-link")

	for _, rt := range [][2]string{
		{http.MethodPost, "/api/me/app-connect"},
		{http.MethodPost, "/api/auth/app-connect/token"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(rt[0], rt[1], nil)
		req.Header.Set(Brand.CSRFHeader, "1")
		h.engine.ServeHTTP(rec, req)
		assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, rec.Code, "%s %s: %s", rt[0], rt[1],
			rec.Body)
	}
	// The device-link routes are still there.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/me/device-links", nil)
	h.engine.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "%s", rec.Body)
}

// androidApp is the test's Android app: a made-up applicationId and digest.
var androidApp = core.AndroidApp{Package: "org.example.familyapp",
	CertDigests: []string{"CA:97:81:12:CA:1B:BD:CA:FA:C2:31:B3:9A:23:DC:4D:A7:86:EF:F8:14:7C:4E:72:B9:80:77:85:AF:EE:48:BB"}}

// TestAndroidAttestWiring: a hub that serves an Android app takes its Key Attestation at the app connect exchange, next
// to the iPhone app's App Attest, says so in discovery, and fetches the status list from its source; the rest of the
// document is the iPhone's.
func TestAndroidAttestWiring(t *testing.T) {
	f := newFakeStatus(t, statusList)
	h := newHubWith(t, fx.Supply(androidApp, AndroidStatusSource{URL: f.srv.URL, Client: f.srv.Client()}))
	assert.Equal(t, auth.Discovery{NativeLevel: auth.NativeLevel, PublicURL: publicURL, RPID: "hub.example.com",
		CSRFHeader: "X-Family-Hub", SessionScheme: "Session", NativeSessions: true, DeviceLinks: true, Recovery: true,
		AppConnect: true, AppAttest: true, AndroidKeyAttestation: true}, *h.discovery)
	require.Eventually(t, func() bool { return len(f.seen()) > 0 }, 5*time.Second, 10*time.Millisecond,
		"the list is fetched at start")
}

// TestAndroidAttestOptIn: nothing of it without the app (or with its applicationId alone, which core.AndroidApp then
// does not carry), nor with app connect off: the discovery part is the iPhone's and the status list is never fetched.
func TestAndroidAttestOptIn(t *testing.T) {
	f := newFakeStatus(t, statusList)
	src := AndroidStatusSource{URL: f.srv.URL, Client: f.srv.Client()}
	iphone := auth.Discovery{NativeLevel: auth.NativeLevel, PublicURL: publicURL, RPID: "hub.example.com",
		CSRFHeader: "X-Family-Hub", SessionScheme: "Session", NativeSessions: true, DeviceLinks: true, Recovery: true,
		AppConnect: true, AppAttest: true}

	h := newHubWith(t, fx.Supply(src))
	assert.Equal(t, iphone, *h.discovery, "no Android app")
	h = newHubWith(t, fx.Supply(src, core.AndroidApp{}))
	assert.Equal(t, iphone, *h.discovery, "the zero app")
	h = newHubWith(t, fx.Supply(src, androidApp, config.AppConnect{Off: true}))
	iphone.AppConnect, iphone.AppAttest = false, false
	assert.Equal(t, iphone, *h.discovery, "app connect off")
	time.Sleep(100 * time.Millisecond) // a fetch would have started by now
	assert.Empty(t, f.seen(), "never fetched")
}

// TestAndroidAttestNeedsAppAttest: FH_APP_ATTEST_APP_IDS=none with an Android app stops the start: with Android Key
// Attestation on every exchange needs an attestation, so the iPhone app, which none tells not to attest, would be
// locked out.
func TestAndroidAttestNeedsAppAttest(t *testing.T) {
	t.Setenv("FH_APP_ATTEST_APP_IDS", "none")
	_, err := newAuth(authParams{Lifecycle: fxtest.NewLifecycle(t), Site: core.Site{PublicURL: publicURL,
		RPID: "hub.example.com", ClientIP: core.ClientIPRemote}, Store: admintest.NewStore(),
		Admin: adminsock.NewRegistry(), Log: zap.NewNop(), Android: androidApp})
	require.ErrorIs(t, err, errNoAppleWithAndroid)
	assert.ErrorContains(t, err, "FH_APP_ATTEST_APP_IDS=none cannot go with an Android app")

	// Without the app, none is as before.
	_, err = newAuth(authParams{Lifecycle: fxtest.NewLifecycle(t), Site: core.Site{PublicURL: publicURL,
		RPID: "hub.example.com", ClientIP: core.ClientIPRemote}, Store: admintest.NewStore(),
		Admin: adminsock.NewRegistry(), Log: zap.NewNop()})
	require.NoError(t, err)
}

// TestRecoveryIssuer: the adapter makes recovery links along the chain (an owner restores a member of their account)
// and refuses what the chain refuses.
func TestRecoveryIssuer(t *testing.T) {
	st := admintest.NewStore()
	ctx := t.Context()
	now := time.Now().UTC()
	require.NoError(t, st.Accounts().Create(ctx, core.Account{ID: "acc_a", Name: "Example Family", CreatedAt: now}))
	owner := core.Person{ID: "per_alice", AccountID: "acc_a", Name: "Alice", Role: core.RoleOwner, CreatedAt: now}
	member := core.Person{ID: "per_bob", AccountID: "acc_a", Name: "Bob", Role: core.RoleMember, CreatedAt: now}
	require.NoError(t, st.People().Create(ctx, owner))
	require.NoError(t, st.People().Create(ctx, member))

	a, err := auth.New(auth.Options{Site: core.Site{PublicURL: publicURL, RPID: "hub.example.com",
		ClientIP: core.ClientIPRemote}, Brand: Brand, Store: st, Recovery: true})
	require.NoError(t, err)
	inv, err := Recovery(a).IssueRecovery(ctx, member.ID, owner.ID)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(inv.URL, publicURL+"/join#t="), inv.URL)
	_, err = Recovery(a).IssueRecovery(ctx, owner.ID, member.ID)
	require.ErrorIs(t, err, auth.ErrRecoveryRefused, "a member recovers nobody")
}
