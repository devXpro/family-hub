package gatekeeper

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/mcp-gatekeeper/auth"

	"github.com/devXpro/family-hub/internal/admin/admintest"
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
		CSRFHeader: "X-Family-Hub", SessionScheme: "Session", NativeSessions: true, DeviceLinks: true, Recovery: true, AppConnect: true},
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
		assert.Equal(t, want, got, env)
	}
	for _, bad := range []string{"1", "true", "ON", "yes"} {
		_, err := parseAuthConfig(map[string]string{"FH_OPERATOR_LINKS": bad})
		require.ErrorContains(t, err, "FH_OPERATOR_LINKS must be on or off", bad)
	}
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
