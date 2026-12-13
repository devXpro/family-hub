package gatekeeper

// The hub's route table of each gatekeeper package, in Gin's syntax: what httpx.Mount
// registers on the engine. A route here must be one of the package's own; httpx.Mount refuses one that is not.
var (
	// AuthRoutes are auth's: setup links, invites, passkeys, sessions (the list and one session's sign-out), the recovery
	// notice, device links, app connect and step-up.
	AuthRoutes = []string{
		"POST /api/auth/token",
		"POST /api/auth/register/begin",
		"POST /api/auth/register/finish",
		"POST /api/auth/login/begin",
		"POST /api/auth/login/finish",
		"POST /api/auth/stepup/begin",
		"POST /api/auth/stepup/finish",
		"POST /api/auth/logout",
		"GET /api/me",
		"GET /api/me/passkeys",
		"POST /api/me/passkeys/begin",
		"POST /api/me/passkeys/finish",
		"PATCH /api/me/passkeys/:id",
		"DELETE /api/me/passkeys/:id",
		"POST /api/me/sessions/revoke",
		"GET /api/me/sessions",
		"DELETE /api/me/sessions/:id",
		"DELETE /api/me/recovery-notice",
		"POST /api/me/device-links",
		"GET /api/me/device-links",
		"DELETE /api/me/device-links/:id",
		"POST /api/me/app-connect",
		"POST /api/auth/app-connect/token",
	}

	// appConnectRoutes are the two of AuthRoutes that exist only with app connect: a hub with FH_APP_CONNECT=off mounts
	// the rest.
	appConnectRoutes = []string{"POST /api/me/app-connect", "POST /api/auth/app-connect/token"}

	// OAuthRoutes are oauth's: the metadata, registration, authorize, token and revoke for the assistants, and the
	// consent API for the SPA.
	OAuthRoutes = []string{
		"GET /.well-known/oauth-authorization-server",
		"GET /.well-known/openid-configuration",
		"GET /.well-known/oauth-protected-resource",
		"GET /.well-known/oauth-protected-resource/*rest",
		"POST /oauth/register",
		"GET /oauth/authorize",
		"POST /oauth/token",
		"POST /oauth/revoke",
		"GET /api/oauth/txn/:txn",
		"POST /api/oauth/txn/:txn/approve",
		"POST /api/oauth/txn/:txn/deny",
	}

	// PeopleRoutes are people's: the account, its invites, members, connections and audit, and the superadmin's
	// accounts and system audit, the recovery links of members and owners, and deleting your own account. The module
	// routes of /api/account and /api/admin are internal/admin's.
	PeopleRoutes = []string{
		"DELETE /api/me",
		"GET /api/account",
		"DELETE /api/account",
		"POST /api/account/invites",
		"DELETE /api/account/invites/:id",
		"DELETE /api/account/members/:id",
		"POST /api/account/members/:id/recovery",
		"DELETE /api/account/members/:id/recovery",
		"GET /api/account/connections",
		"DELETE /api/account/connections/:id",
		"GET /api/account/audit",
		"GET /api/admin/accounts",
		"POST /api/admin/accounts",
		"DELETE /api/admin/accounts/:id",
		"POST /api/admin/owners/:id/recovery",
		"DELETE /api/admin/owners/:id/recovery",
		"GET /api/admin/audit",
	}
)
