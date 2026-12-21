package httpx

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/httpsec"

	"github.com/devXpro/family-hub/internal/core"
)

// fakeSessions is a core.Sessions whose cookie "fh" names the person and the account ("per_alice@acc_a"). Its CSRF
// check wants the header X-Test-Csrf: 1.
type fakeSessions struct{}

func (fakeSessions) Viewer(r *http.Request) (core.Viewer, error) {
	ck, err := r.Cookie("fh")
	if err != nil {
		return core.Viewer{}, core.ErrNoSession
	}
	p, a, _ := strings.Cut(ck.Value, "@")
	return core.Viewer{Person: core.Person{ID: core.PersonID(p), AccountID: core.AccountID(a)},
		Account: core.Account{ID: core.AccountID(a)}}, nil
}

func (s fakeSessions) RequireViewer(next http.Handler) http.Handler { return s.SameOrigin(next) }

func (fakeSessions) RequireStepUp(next http.Handler) http.Handler { return next }

func (fakeSessions) SameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Header.Get("X-Test-Csrf") != "1" {
			httpsec.WriteError(w, http.StatusForbidden, httpsec.CodeForbidden, "cross-site request")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// writeRoutes has a route of every kind of write the hub serves. Each answers 200 with "viewer" when the request
// context holds a Viewer, "anonymous" otherwise. The owner-only ones answer 403 to anyone whose person id does not
// start with "per_owner", and the step-up one always answers 401.
type writeRoutes struct{}

// remedyRoutes are the writes that take only from the person's own budget; all but the ones of /api/me are owner-only
// here.
var remedyRoutes = []string{
	"DELETE /api/account/members/per_bob",
	"DELETE /api/account/connections/grant_1",
	"POST /api/me/sessions/revoke",
	"POST /api/admin/modules/notes/stop",
	"POST /api/admin/modules/notes/rollback",
	"DELETE /api/account/members/per_bob/recovery",
	"DELETE /api/admin/owners/per_carol/recovery",
	"DELETE /api/me/sessions/ses_other",
	"DELETE /api/me/device-links/inv_device",
	"DELETE /api/me/recovery-notice",
	"DELETE /api/me/passkeys/pk_1",
	"DELETE /api/me",
}

// limitedRoutes and freeRoutes are the writes the limits count and the ones they never count.
var (
	limitedRoutes = []string{
		"PATCH /api/me/passkeys/pk_1",
		"POST /api/account/modules/notes/enable",
		"PUT /api/account/modules/notes/setup",
		"DELETE /api/account",
		"POST /api/account/invites",
		"POST /api/admin/accounts",
		"PUT /api/admin/alerts/telegram",
		"POST /api/me/device-links",
		"POST /api/me/app-connect",
		"POST /api/account/members/per_bob/recovery",
		"POST /api/admin/owners/per_carol/recovery",
	}
	freeRoutes = []string{
		"POST /mcp/notes",
		"POST /api/notes/items",
		"POST /oauth/token",
		"POST /oauth/register",
		"POST /api/oauth/txn/txn_1/approve",
		"POST /api/auth/login/finish",
		"POST /api/auth/stepup/finish",
		"POST /api/auth/app-connect/token",
		"GET /api/account",
	}
)

func (writeRoutes) RegisterRoutes(r *gin.Engine) {
	who := func(c *gin.Context) {
		if _, ok := core.ViewerFrom(c.Request.Context()); ok {
			c.String(http.StatusOK, "viewer")
			return
		}
		c.String(http.StatusOK, "anonymous")
	}
	for _, rt := range []string{
		"PATCH /api/me/passkeys/:id", "POST /api/account/modules/:id/enable", "PUT /api/account/modules/:id/setup",
		"DELETE /api/account", "POST /api/account/invites", "POST /api/admin/accounts",
		"PUT /api/admin/alerts/telegram", "POST /mcp/:id", "POST /api/:id/*rest", "POST /oauth/token",
		"POST /oauth/register", "POST /api/oauth/txn/:txn/approve", "POST /api/auth/login/finish",
		"POST /api/auth/stepup/finish", "GET /api/account", "POST /api/me/sessions/revoke",
		"DELETE /api/me/sessions/:id", "DELETE /api/me/device-links/:id", "DELETE /api/me/recovery-notice",
		"DELETE /api/me/passkeys/:id", "DELETE /api/me",
		"POST /api/me/device-links", "POST /api/account/members/:id/recovery", "POST /api/admin/owners/:id/recovery",
		"POST /api/me/app-connect", "POST /api/auth/app-connect/token",
	} {
		method, path, _ := strings.Cut(rt, " ")
		r.Handle(method, path, who)
	}
	owner := func(c *gin.Context) {
		if v, ok := core.ViewerFrom(c.Request.Context()); !ok || !strings.HasPrefix(string(v.Person.ID), "per_owner") {
			httpsec.WriteError(c.Writer, http.StatusForbidden, httpsec.CodeForbidden, "owner only")
			c.Abort()
		}
	}
	for _, rt := range []string{
		"POST /api/account/modules/:id/disable", "DELETE /api/account/members/:id",
		"DELETE /api/account/connections/:id", "POST /api/admin/modules/:id/stop",
		"POST /api/admin/modules/:id/rollback", "DELETE /api/account/members/:id/recovery",
		"DELETE /api/admin/owners/:id/recovery",
	} {
		method, path, _ := strings.Cut(rt, " ")
		r.Handle(method, path, owner, who)
	}
	r.PUT("/api/admin/modules/:id/secrets", func(c *gin.Context) {
		httpsec.WriteError(c.Writer, http.StatusUnauthorized, "step_up_required", "confirm with your passkey")
	})
}

func newWriteEngine() *gin.Engine {
	return NewEngine([]core.RouteRegistrar{writeRoutes{}}, site, Config{TrustedProxies: edge}, fakeSessions{},
		zap.NewNop())
}

// write sends route ("METHOD /path") as person ("" for no session) with the CSRF header.
func write(e http.Handler, route, person string) *httptest.ResponseRecorder {
	method, path, _ := strings.Cut(route, " ")
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Csrf", "1")
	if person != "" {
		req.AddCookie(&http.Cookie{Name: "fh", Value: person, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

// TestWritesArePerPerson: a person's writes of the account, admin and me APIs pass 60 a minute; the next is
// 429 rate_limited with Retry-After. MCP calls, the app API, the OAuth endpoints, consent, the ceremonies and reads
// are never counted, and another person of the family has their own budget.
func TestWritesArePerPerson(t *testing.T) {
	e := newWriteEngine()
	const alice = "per_alice@acc_a"
	for i := range 60 {
		rec := write(e, limitedRoutes[i%len(limitedRoutes)], alice)
		require.Equal(t, http.StatusOK, rec.Code, "write %d: %s", i, rec.Body)
		assert.Equal(t, "viewer", rec.Body.String(), "the limit leaves the Viewer for RequireViewer")
	}
	rec := write(e, "PATCH /api/me/passkeys/pk_1", alice)
	require.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.JSONEq(t, `{"error":"rate_limited","message":"too many changes; try again later"}`, rec.Body.String())
	assert.Equal(t, "1", rec.Header().Get("Retry-After"))

	for _, rt := range freeRoutes {
		for i := range 100 {
			require.Equal(t, http.StatusOK, write(e, rt, alice).Code, "%s %d", rt, i)
		}
	}
	assert.Equal(t, http.StatusOK, write(e, "POST /api/account/invites", "per_bob@acc_a").Code)
}

// TestWritesArePerAccount: the people of one family share 120 writes a minute; another family is not touched.
func TestWritesArePerAccount(t *testing.T) {
	e := newWriteEngine()
	for i := range 120 {
		p := fmt.Sprintf("per_%d@acc_b", i%3)
		require.Equal(t, http.StatusOK, write(e, limitedRoutes[i%len(limitedRoutes)], p).Code, "write %d", i)
	}
	assert.Equal(t, http.StatusTooManyRequests, write(e, "POST /api/admin/accounts", "per_new@acc_b").Code)
	assert.Equal(t, http.StatusOK, write(e, "POST /api/admin/accounts", "per_carol@acc_c").Code)
}

// TestRefusedWritesTakeNothing: a write that fails the CSRF checks is refused as before (403) and takes no token; a
// write without a session goes on to the route, which refuses it, and is never counted; a write the route refuses
// with 403 (owner only) or 401 (step-up) gets its tokens back, the person's and the account's.
func TestRefusedWritesTakeNothing(t *testing.T) {
	e := newWriteEngine()
	for i := range 100 {
		req := httptest.NewRequest(http.MethodPatch, "/api/me/passkeys/pk_1", strings.NewReader("{}"))
		req.AddCookie(&http.Cookie{Name: "fh", Value: "per_alice@acc_a", Secure: true, HttpOnly: true,
			SameSite: http.SameSiteStrictMode})
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		require.Equal(t, http.StatusForbidden, rec.Code, "forged write %d", i)
		assert.JSONEq(t, `{"error":"forbidden","message":"cross-site request"}`, rec.Body.String())

		rec = write(e, "POST /api/account/invites", "")
		require.Equal(t, http.StatusOK, rec.Code, "anonymous write %d", i)
		assert.Equal(t, "anonymous", rec.Body.String())

		require.Equal(t, http.StatusForbidden, write(e, "POST /api/account/modules/notes/disable", "per_alice@acc_a").Code,
			"owner-only write %d", i)
		require.Equal(t, http.StatusForbidden, write(e, "DELETE /api/account/members/per_carol", "per_alice@acc_a").Code,
			"owner-only remedy %d", i)
		require.Equal(t, http.StatusUnauthorized, write(e, "PUT /api/admin/modules/notes/secrets", "per_alice@acc_a").Code,
			"step-up write %d", i)
	}
	for i := range 60 {
		p := fmt.Sprintf("per_%d@acc_a", i%3)
		require.Equal(t, http.StatusOK, write(e, "POST /api/account/invites", p).Code, "account write %d", i)
	}
	for i := range 60 {
		require.Equal(t, http.StatusOK, write(e, "PATCH /api/me/passkeys/pk_1", "per_alice@acc_a").Code, "write %d", i)
	}
}

// TestRemediesIgnoreTheAccountBudget: when the members have used up the family's minute budget, the owner's and the
// superadmin's remedies (removing a member, revoking sessions, device links, recovery links and connections,
// removing a passkey, acknowledging the recovery notice, stopping or rolling back a module, deleting your own account)
// still pass; they take from the person's own budget only, and that one still stops them.
func TestRemediesIgnoreTheAccountBudget(t *testing.T) {
	e := newWriteEngine()
	for i := range 120 {
		p := fmt.Sprintf("per_%d@acc_a", i%3)
		require.Equal(t, http.StatusOK, write(e, limitedRoutes[i%len(limitedRoutes)], p).Code, "member write %d", i)
	}
	const owner = "per_owner@acc_a"
	require.Equal(t, http.StatusTooManyRequests, write(e, "POST /api/account/invites", owner).Code,
		"the family's budget is used up")

	for i := range 60 {
		rt := remedyRoutes[i%len(remedyRoutes)]
		rec := write(e, rt, owner)
		require.Equal(t, http.StatusOK, rec.Code, "%s (%d): %s", rt, i, rec.Body)
	}
	assert.Equal(t, http.StatusTooManyRequests, write(e, "DELETE /api/account/members/per_bob", owner).Code,
		"the owner's own budget still counts")
	assert.Equal(t, http.StatusTooManyRequests, write(e, "POST /api/account/invites", "per_3@acc_a").Code,
		"the remedies gave the family nothing back")
}

// TestWriteLimitRefills: the minute budget comes back at one write a second; the day budget stops a steady stream
// that never runs out of the minute one at about a thousand writes a day per person.
func TestWriteLimitRefills(t *testing.T) {
	l := newWriteLimit(fakeSessions{})
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for range 60 {
		ok, _ := l.take("per_alice", "acc_a", true, t0)
		require.True(t, ok)
	}
	ok, wait := l.take("per_alice", "acc_a", true, t0)
	require.False(t, ok)
	assert.Equal(t, time.Second, wait)
	ok, _ = l.take("per_alice", "acc_a", true, t0.Add(time.Second))
	assert.True(t, ok)

	l = newWriteLimit(fakeSessions{})
	at, n := t0, 0
	for ; n < 1100; n++ {
		at = at.Add(2 * time.Second) // never more than the minute budget
		if ok, wait = l.take("per_alice", "acc_a", true, at); !ok {
			break
		}
	}
	assert.InDelta(t, 1020, n, 10, "a steady stream stops at about a thousand writes")
	assert.LessOrEqual(t, wait, 87*time.Second, "a day's budget comes back at a write every 86.4 seconds")
	ok, _ = l.take("per_alice", "acc_a", true, at.Add(wait))
	assert.True(t, ok)
}

// TestWriteLimitPrunes: past maxWriteBuckets buckets, the ones that are full again are dropped.
func TestWriteLimitPrunes(t *testing.T) {
	l := newWriteLimit(fakeSessions{})
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i := range maxWriteBuckets / len(writeRules) {
		ok, _ := l.take(core.PersonID("per_"+strconv.Itoa(i)), core.AccountID("acc_"+strconv.Itoa(i)), true, t0)
		require.True(t, ok)
	}
	require.GreaterOrEqual(t, len(l.buckets), maxWriteBuckets)
	ok, _ := l.take("per_late", "acc_b", true, t0.Add(25*time.Hour))
	require.True(t, ok)
	assert.Len(t, l.buckets, len(writeRules), "only the new person's and account's buckets are left")
}

// TestLimitedWrite pins the routes the limits count.
func TestLimitedWrite(t *testing.T) {
	for _, tt := range []struct {
		method, route string
		want          bool
	}{
		{http.MethodPatch, "/api/me/passkeys/:id", true},
		{http.MethodDelete, "/api/me", true},
		{http.MethodGet, "/api/me", false},
		{http.MethodDelete, "/api/meet", false},
		{http.MethodPost, "/api/me/sessions/revoke", true},
		{http.MethodDelete, "/api/account", true},
		{http.MethodPost, "/api/account/modules/:id/enable", true},
		{http.MethodPut, "/api/admin/modules/:id/visibility", true},
		{http.MethodDelete, "/api/account/members/:id", true},
		{http.MethodPost, "/api/admin/modules/:id/stop", true},
		{http.MethodGet, "/api/account/audit", false},
		{http.MethodHead, "/api/account", false},
		{http.MethodPost, "/api/accounts", false},
		{http.MethodPost, "/api/:id/*rest", false},
		{http.MethodPost, "/mcp/:id", false},
		{http.MethodPost, "/oauth/token", false},
		{http.MethodPost, "/api/oauth/txn/:txn/approve", false},
		{http.MethodPost, "/api/auth/login/finish", false},
		{http.MethodPost, "", false},
	} {
		assert.Equal(t, tt.want, limitedWrite(tt.method, tt.route), "%s %s", tt.method, tt.route)
	}
}
