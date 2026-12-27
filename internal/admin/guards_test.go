package admin_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/devXpro/family-hub/internal/core"
)

// route is one route of §5.9 with the marks it carries.
type route struct {
	method, path string
	owner        bool // (owner)
	superadmin   bool // (superadmin)
	stepUp       bool // (step-up)
}

func routes() []route {
	return []route{
		{http.MethodGet, "/api/account", false, false, false},
		{http.MethodPost, "/api/account/invites", true, false, true},
		{http.MethodDelete, "/api/account/invites/inv_x", true, false, false},
		{http.MethodDelete, "/api/account/members/per_x", true, false, true},
		{http.MethodPost, "/api/account/modules/school/enable", true, false, true},
		{http.MethodPost, "/api/account/modules/school/disable", true, false, true},
		{http.MethodPut, "/api/account/modules/school/access", true, false, true},
		{http.MethodGet, "/api/account/modules/school/setup", false, false, false},
		{http.MethodPut, "/api/account/modules/school/setup", true, false, true},
		{http.MethodGet, "/api/account/modules/school/status", false, false, false},
		{http.MethodGet, "/api/account/bundle", false, false, false},
		{http.MethodPut, "/api/account/bundle", false, false, false}, // step-up only when it adds: bundle_test.go
		{http.MethodGet, "/api/account/connections", false, false, false},
		{http.MethodDelete, "/api/account/connections/grt_x", false, false, false},
		{http.MethodDelete, "/api/account", true, false, true},
		{http.MethodGet, "/api/account/audit", false, false, false},

		{http.MethodGet, "/api/admin/accounts", false, true, false},
		{http.MethodPost, "/api/admin/accounts", false, true, true},
		{http.MethodDelete, "/api/admin/accounts/acc_x", false, true, true},
		{http.MethodGet, "/api/admin/modules", false, true, false},
		{http.MethodGet, "/api/admin/modules/school/release", false, true, false},
		{http.MethodPost, "/api/admin/modules/plan", false, true, false},
		{http.MethodPost, "/api/admin/modules/school/deploy", false, true, true},
		{http.MethodGet, "/api/admin/jobs/job_1", false, true, false},
		{http.MethodPost, "/api/admin/modules/school/rollback", false, true, true},
		{http.MethodPost, "/api/admin/modules/school/start", false, true, true},
		{http.MethodPost, "/api/admin/modules/school/stop", false, true, true},
		{http.MethodDelete, "/api/admin/modules/school?data=keep", false, true, true},
		{http.MethodPut, "/api/admin/modules/school/secrets", false, true, true},
		{http.MethodPut, "/api/admin/modules/school/visibility", false, true, true},
		{http.MethodGet, "/api/admin/allowlist", false, true, false},
		{http.MethodGet, "/api/admin/audit", false, true, false},
		{http.MethodGet, "/api/admin/alerts", false, true, false},
		{http.MethodGet, "/api/admin/alerts/telegram", false, true, false},
		{http.MethodPut, "/api/admin/alerts/telegram", false, true, true},
		{http.MethodPost, "/api/admin/alerts/telegram/test", false, true, false},
	}
}

// TestGuards walks every route of §5.9 "Account" and "Superadmin" through the refusals: no session, no CSRF header
// on a write, the role marks, and step-up. None of the refused requests may reach the deployer or a module.
func TestGuards(t *testing.T) {
	e := newEnv(t)
	acc, owner := e.account("Kowalscy", "Alice", false)
	member := e.person(acc, "Bob", core.RoleMember, false)
	ownerStep, ownerNoStep := e.session(owner, true), e.session(owner, false)
	memberStep := e.session(member, true)
	_, root := e.account("Admins", "Root", true)
	rootNoStep := e.session(root, false)

	for _, rt := range routes() {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			w := e.do(rt.method, rt.path, nil, "")
			assert.Equal(t, http.StatusUnauthorized, w.Code)
			assert.Equal(t, "no_session", errCode(t, w))
			if rt.method != http.MethodGet {
				// The CSRF checks of §5.2 come first, even with a valid session.
				w = e.do(rt.method, rt.path, nil, ownerStep, noCSRF)
				assert.Equal(t, http.StatusForbidden, w.Code)
				assert.Equal(t, "forbidden", errCode(t, w))
			}
			if rt.owner {
				w = e.do(rt.method, rt.path, nil, memberStep)
				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				assert.Equal(t, "forbidden", errCode(t, w))
			}
			if rt.superadmin {
				w = e.do(rt.method, rt.path, nil, ownerStep)
				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				assert.Equal(t, "forbidden", errCode(t, w))
			}
			if rt.stepUp {
				tok := ownerNoStep
				if rt.superadmin {
					tok = rootNoStep
				}
				w = e.do(rt.method, rt.path, nil, tok)
				assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
				assert.Equal(t, "step_up_required", errCode(t, w))
			}
		})
	}
	assert.Empty(t, e.caller.Calls(), "no refused request reaches a module")
	for _, c := range e.dep.Calls() {
		assert.Equal(t, "Modules", c, "no refused request reaches the deployer")
	}
}
