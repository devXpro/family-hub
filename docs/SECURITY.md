# Security

One document for the whole hub, organised by area. Every area says what is protected, how, and which risks are
accepted or still open.

Rules that hold everywhere: the superadmin has no product path to another account's data; no secret, token, cookie,
link, challenge, setup value or message text ever reaches a log or an audit entry (tests capture the logs of full flows
and search them); every dangerous action needs a fresh passkey (step-up); the hub never stores module data; root on the
server can read everything (accepted: the host is trusted).

To report a vulnerability, see [SECURITY.md](../SECURITY.md) in the repository root.

## 1. Login and sessions

Login, sessions and the admin socket are MCP Gatekeeper's `auth` and `adminsock`, wired by `internal/gatekeeper`. The
hub passes its
brand (`__Host-fh_session`, `X-Family-Hub`, "Family Hub").

### Secrets and what they unlock

| Secret | Where it lives | What it unlocks |
|---|---|---|
| A passkey | the person's devices; the public key in `passkeys` | signing in, and a fresh assertion (step-up) for dangerous actions |
| The session cookie `__Host-fh_session` | the browser; only its sha256 in `sessions` | the hub as that person for 12 h idle / 7 days, step-up for its first 5 minutes |
| A setup link `<hub>/setup#t=...` | printed once on the admin socket; only its sha256 in `invites` | the superadmin: the first account, or a new passkey after `reset-access`. One use, 15 minutes |
| An invite `<hub>/join#t=...` | shown once to whoever made it; only its sha256 in `invites` | a new person in one account, as owner or member. One use, 24 hours |
| An app session token (`Authorization: Session ...`) | the iPhone app's Keychain, this device only; only its sha256 in `sessions` (kind `app`) | the same as the cookie, for an app; never works as a cookie, and the cookie never works as a token |
| A device link `<hub>/join#t=...` | shown once to the person who made it (step-up) | a new passkey for that person. One use, 24 hours, at most 5 pending |
| A recovery link `<hub>/join#t=...` | shown once to the owner or superadmin who made it (step-up) | becoming the person it names: their passkeys and sessions are replaced. One use, 24 hours, one live per person |
| The admin socket `data/hub/admin.sock` | the hub's data dir (0600, peer uid checked) | setup links, `reset-access` and the other `hub admin` commands, without a passkey |

### Passkeys

- go-webauthn v0.18.2. The relying party ID and the only accepted origin come from `core.Site` (the public URL).
  Every ceremony needs a discoverable credential and user verification, asks for no attestation, accepts no
  cross-origin use, and checks user presence on every assertion.
- The WebAuthn user handle is the person id (`per_...`, 80 random bits): no name, no email.
- A ceremony lives in memory for 5 minutes and finishes once; the finish is matched by the challenge in the signed
  client data and only by the endpoint of its own kind (step-up and new-passkey ceremonies also only by the session
  that began them). A refused attempt does not burn it.
- A signature counter that does not move forward is refused (a cloned key); synced passkeys report 0 and never trip
  it. A change of the backup-eligible flag is refused. A known credential id, anyone's, is refused at registration.
- Passkeys of another relying party (after a domain change) cannot sign in, never count as the last passkey, can
  always be deleted, and do not block a setup link.

### Sessions

- `__Host-fh_session`: 32 random bytes, `Path=/; Secure; HttpOnly; SameSite=Strict`, `Max-Age` 7 days; only the
  sha256 is stored and compared again in constant time after the lookup.
- A session ends 12 hours after its last request or 7 days after sign-in, and when its person is deleted or disabled
  or its account is gone; an hourly sweep removes the rest. `last_seen_at` is written at most once a minute.
- Signing in and registering count as step-up for 5 minutes, so a stolen cookie is as good as a fresh assertion for
  those 5 minutes. A step-up assertion must come from the session's own person's passkeys.
- Step-up guards in auth: adding and deleting a passkey, and "sign out on other devices". Other step-up actions use
  `RequireStepUp` in their own packages (accounts, OAuth, deployer).
- **Deleting a passkey ends every session of its person**, in one transaction; the browser that
  deleted it gets a new session with a new cookie. A stolen phone is signed out at once instead of living 7 days.
- **`POST /api/me/sessions/revoke`** ("sign out on other devices"): session, CSRF checks and a fresh step-up; audited
  `auth.sessions.revoke`. The new session keeps the old one's sign-in time, absolute end, step-up and User-Agent, so
  rotating never extends a life or grants a step-up; the old cookie is dead. A session that another device ended
  meanwhile answers 401 and is never revived.
- Logout deletes the session and clears the cookie; it answers 204 also without a session.
- **Native sessions** (the iPhone app, MCP Gatekeeper's docs/NATIVE.md): `login/finish` and `register/finish` with
  `"session_transport": "header"` answer the token in JSON instead of a cookie; the app sends it as
  `Authorization: Session <token>`. Such a session is of kind `app`: a Session header decides alone (the cookie is not
  read), the token never works as a cookie and a browser session's cookie value never works as a token. Lifetimes,
  step-up, CSRF checks (the app sends `X-Family-Hub: 1` too) and the write limits are the browser's. Every hub route
  behind `RequireViewer` takes it unchanged. The MCP door reads only `Bearer`, and OAuth access tokens are not
  sessions, so neither kind of token works on the other side.
- **Where you are signed in** (`GET /api/me/sessions`, `DELETE /api/me/sessions/:id`): a person's own sessions with
  their public ids (derived from the stored hash, never the hash), kind, device and times. Ending another session
  needs a step-up (`auth.session.revoke`), so a stolen session cannot sign the real person out.
- The hub names its app (`Family Hub AI`) by the AAGUID its passkeys carry and the product of its User-Agent: labels
  only, never a check.

### Requests

- Every mutating call (auth's and everything behind `RequireViewer`) needs `X-Family-Hub: 1`; an `Origin`, when
  sent, must equal the public URL exactly (`null` refused) and a `Sec-Fetch-Site`, when sent, `same-origin`; else
  403 `forbidden`. With the Strict cookie and a custom header that needs a CORS preflight the hub never grants,
  this stops cross-site writes and login CSRF.
- Bodies are JSON objects of at most 64 KiB (413), `application/json` (415). Answers carry `Cache-Control: no-store`
  and `X-Content-Type-Options: nosniff`.
- A passkey or ceremony that does not verify is 400 `invalid` with one message for every cause; a token that is
  unknown, used, withdrawn or expired is 404 `not_found` for every cause; a hub failure is 500 `internal` without
  detail. The log names the failed check, never expected or received values.

### Rate limits

Each class has its own buckets, so spending one never locks another. IPv6 counts per /64; the client address is
`core.ClientIP` under `FH_CLIENT_IP`.

| Endpoints | Limit |
|---|---|
| `auth/token`, `auth/register/begin`, `auth/register/finish` | 20 a minute per client address; **no shared total** |
| `auth/login/begin`, `auth/login/finish` | per address: 30 begins and 10 failed finishes a minute |
| `auth/stepup/*`; `me/passkeys/begin`, `me/passkeys/finish` | per session, each class its own: 30 begins and 10 failed finishes a minute |
| every write (not GET) of `/api/account*`, `/api/admin/*`, `/api/me` and `/api/me/*` | per person: 60 a minute and 1000 a day; per account: 120 a minute and 3000 a day; all four must have room (httpx `writeLimit`), except that the remedies (removing a member, revoking a connection, a session, a device link or a recovery link, removing a passkey, signing out other devices, acknowledging the recovery notice, deleting your own account, the superadmin's module stop and rollback) take only from the person's two. Not counted: MCP, the app API `/api/<id>`, `/oauth/*`, consent, `/api/auth/*` and reads |

A failed finish is one whose passkey or ceremony did not verify; successes cost nothing. While a key's failures are
spent its begins and finishes answer 429 with `Retry-After`. The write limits are far above what a person does by
hand: they bound the audit rows (kept 400 days) one person or family can make, since every family shares the disk.
They run after the CSRF checks, so a request refused there costs nothing, and a write the route then refuses with
401 or 403 (role or step-up) gets its tokens back; they answer 429 `rate_limited` with `Retry-After`. The remedies
(`DELETE /api/account/members/:id`, `DELETE /api/account/connections/:id`, `POST /api/me/sessions/revoke`,
`DELETE /api/me/sessions/:id`, `DELETE /api/me/device-links/:id`, `DELETE /api/me/passkeys/:id`,
`DELETE /api/me/recovery-notice`, `DELETE /api/me`, the `DELETE`s of
`/api/account/members/:id/recovery` and `/api/admin/owners/:id/recovery`,
`POST /api/admin/modules/:id/stop` and `/rollback`) skip the account's buckets, so the rest of a family using them
up cannot keep the owner from removing a member or revoking access, nor a person from deleting their own account
(only their own buckets count: one write a second, at worst one in 87 s after a thousand of their own in a day).
Their buckets live in memory; a restart refills them. At most 1000 public pending ceremonies (the oldest is
replaced) and 1000 of sessions (then 429). The bucket map is capped at 4096 keys; pruning can only hand fresh buckets
to some addresses, never lock one out.

### Setup links, invites, `reset-access` and the admin socket

- Tokens are 32 random bytes in base64url, carried in the URL fragment (no proxy log or `Referer` holds them); only
  the sha256 is stored. The CLI prints a link to the operator's terminal only; the admin socket never logs a
  command's arguments, input or output.
- `hub admin setup-link` works only while no enabled superadmin has a passkey of this hub. With no superadmin it
  creates the first account and its owner with the superadmin flag; after `reset-access` it adds a passkey to the
  same superadmin. A new link revokes the older ones; whoever opens a link first becomes the superadmin, so open it
  on the device that should hold the passkey. A disabled superadmin stays the superadmin; `reset-access` refuses.
- `hub admin reset-access`, in one transaction: deletes every passkey and session of the superadmin, **revokes their
  OAuth grants with the tokens, revokes the open invites they made in any account**,
  and makes a new setup link. It prints and audits counts only. Other people's grants and keys are
  untouched; people who already joined through the superadmin's invites stay (the owner or superadmin decides after
  reading the audit). A failure anywhere rolls the whole reset back.
- Owner and member invites (`auth.IssueInvite`) belong to one account, live 24 hours and work once.
- **Device links** (`/api/me/device-links`, "Connect a device"): a signed-in person, after a step-up, makes a
  link that adds a passkey of another device (the app or a browser) to themselves; at most 5 pending, withdrawable.
  Redeeming it checks again that the person exists, is active and is still in the account.
- **Recovery links** (`/api/account/members/:id/recovery`, `/api/admin/owners/:id/recovery`, "Restore access"):
  an owner restores a member or a co-owner of their account, the superadmin an owner of any account; never the
  superadmin (only `reset-access` does that) and never oneself (`core.MayRecover`, `403 recovery_refused`). Making one
  needs a step-up; one live link per person. Redeeming it re-checks the chain with today's roles and, in one
  transaction, deletes the person's passkeys and sessions and withdraws their pending links, then adds the new passkey;
  account, role, term, permissions and AI connections stay, so the notice the person sees once (who restored them and
  when) lists their AI connections with "Disconnect all": a connection that someone else made while holding the person's
  identity survives the recovery, and the person ends it there. While a link for them is pending, a person who can still
  sign in sees a read-only banner on the account and passkeys pages (`pending_recovery` on their own `GET /api/me`: who
  made it and until when); they cannot withdraw it, because the holder of a stolen key could otherwise cancel the
  recovery meant to evict them. The cost
  of turning it on, accepted for a family: an owner can become a member, the superadmin an owner of another family
  (`auth.recover` in that family's audit names who did it).
- **Operator links** (`FH_OPERATOR_LINKS=on`, off by default, for a demo server only): `hub admin issue-link device
  <person-id>` makes a device link from a token the operator pipes in, so a nightly-reset demo can hand app reviewers
  the same links again. Socket only; the token never reaches a log or the audit. A token holder joins as that person,
  and the person on a demo is the superadmin, so the link gives the superadmin's full role: a demo server must hold
  nothing else (no real family, no real module data).
- **App connect off** (`FH_APP_CONNECT=off`, on by default, for a demo server only): the hub then has neither app connect
  nor App Attest (which guards its exchange), nor the Android app's Key Attestation (so it fetches no revocation list),
  so the app signs in only by a device link it redeems itself; nothing else
  in the sign-in changes, and the link, the person's key and the session header are as before.
- The socket file is 0600 (directory 0700 if the hub creates it); the server checks the peer's uid (`SO_PEERCRED` /
  `LOCAL_PEERCRED`): only the hub's user and root get in. A socket that still answers is never replaced (a second hub
  on the data dir refuses to start); a path that is not a socket is never removed. Whoever can use the socket is the
  server operator.

### Audit

`auth.register`, `auth.join`, `auth.login`, `auth.stepup(.fail)`, `auth.logout`, `auth.passkey.add|rename|delete`,
`auth.sessions.revoke`, `auth.session.revoke`, `auth.device-link.create|revoke`, `auth.device`,
`account.recovery.create|revoke`, `auth.recover` (the person's account); `auth.login.fail`, `admin.setup-link`,
`admin.reset-access`, `admin.issue-link` (system entries, never naming a person or a link). `auth.login.fail` is **coalesced**: one entry per
address group (IPv4 or IPv6 /64) a minute with a `count`; the first failure of a quiet group is written at once; past
4096 groups in a minute the rest share one entry without an address. The hub caps those entries on top: 30 at
once and 60 an hour after that get their own row; the failures of the rest are added up into one entry without an
address a minute (and at stop), so a flood from many /64s writes about two rows a minute. Retention is a 400-day TTL on `audit.at`. Every entry carries the client address; none holds a token, cookie, link, challenge or credential.

### Accepted or open

- A stolen session cookie is a full step-up for 5 minutes after sign-in (by design).
- A stolen app session token works like a stolen cookie (12 h idle, 7 days at most) but without a step-up, so it adds
  no passkey, device link or recovery link; "Where you are signed in", "sign out on other devices" and deleting the
  app's passkey end it.
- A hub behind something other than its `FH_CLIENT_IP` mode sees every client as that proxy, and they share one
  bucket.
- `reset-access` does not remove people who joined through the superadmin's invites; after a compromise, check
  accounts, invites and connections in the admin.
- The admin socket is the operator's power: anyone with the host's Docker rights owns the hub.

## 2. OAuth and consent

The OAuth server is MCP Gatekeeper's `oauth`, wired by `internal/gatekeeper` over the module registry (`modules.Catalog`), with
the switches of the FH_* environment. The catalog is a `core.PersonalCatalog`: besides whether a module is on for an
account (`Available`, the registry's `Enabled`) it answers whether a person may use it (`AllowedFor`, the registry's
`Allowed`, section 4, "Module access per person"). The gatekeeper finds that out by a type assertion on the very value
it is given, so `oauth.Options.Catalog` and mcpguard's `Options.Resources` are that value, never a wrapper; a test
proves both wirings refuse a person left out. One
OAuth 2.1 authorization server with its issuer at the hub's root, for every module. A token is bound to one module.

### Secrets and what they unlock

| Secret | Where it lives | What it unlocks |
|---|---|---|
| A client secret (DCR clients with `client_secret_post` or `client_secret_basic`) | the assistant; sha256 in `oauth_clients` | the token and revoke endpoints as that client |
| An authorization code | the redirect to the assistant's callback; sha256 in `oauth_codes` | one token exchange within 5 minutes, with the PKCE verifier and the same `redirect_uri` |
| An access token | the assistant; sha256 in `oauth_tokens` | MCP calls to the one module of its grant, 1 hour |
| A refresh token | the assistant; sha256 | one rotation within 30 days |
| A transaction id `txn_...` (80 bits) | the browser's `/consent?txn=...` URL; the hub's memory | showing and answering one consent, 10 minutes, once |
| The binding cookie `__Host-fh_txn` | the browser that started the authorize; only its sha256 in the transaction | answering that transaction |

Secrets, codes and tokens are 32 random bytes in base64url; secrets and the PKCE challenge are compared in constant
time.

### Clients and callbacks

- **Callbacks.** An https URL in canonical form, no port, user, query or fragment, on an exact host:
  `chatgpt.com` or `chat.openai.com` with `/connector_platform_oauth_redirect` or `/connector/oauth/<id>`;
  `claude.ai` or `claude.com` with `/api/mcp/auth_callback`. A client has 1 to 10 callbacks, all of one assistant.
  Hosts are added only by a change to the code. With `FH_OAUTH_CONNECTOR_CALLBACK=refuse`, the default, the
  `/connector/oauth/<id>` form fails everywhere the rules apply (registration, CIMD documents, and authorize for
  stored clients), which closes the per-connector mix-up. ChatGPT's and Claude's
  connectors use the generic callbacks. `allow` is an opt-in that reopens that mix-up.
- **DCR** (`POST /oauth/register`) is open, as the assistants need it. What limits it: the callback rule (a code
  only goes to ChatGPT or Claude), the rate limit, and deletion of clients without a grant **after 1 hour**, on the next registration. `client_name` loses control, format and separator characters and is
  cut to 64.
- **CIMD.** A `client_id` that is an https URL on `chatgpt.com`, `claude.ai` or `claude.com` is fetched once: 5 s,
  64 KiB, no redirects, only a 200; its `client_id` must equal the URL, callbacks must pass the rules, the auth
  method must be `none`, no `client_secret`. Stored and reused 24 hours; a failed refetch does not fall back to the
  stale copy. A failed or refused document is not fetched again for 5 minutes; one address group fetches at most 5
  documents a minute. The fixed host list keeps the fetch from reaching anything else (no SSRF).

### Authorize

- Order: rate limit; one `client_id` and `redirect_uri`; the client; the redirect URI exactly one of the client's.
  Up to there an error is a page and never redirected (RFC 6749 §4.1.2.1).
- `response_type=code`, PKCE `S256` only, `state` at most 1024 bytes, no repeated parameter. `resource` must be
  exactly `<public URL>/mcp/<id>` of a running module (`invalid_target`); a scope `mcp:<id>` may name it when there
  is none. The grant's scope is `mcp`, plus `offline_access` when asked.
- Transactions live in memory 10 minutes. At most 1000 in all, **20 per address group and 100 per DCR client** (none
  per CIMD client: ChatGPT's id is shared by all its users). A new transaction always gets in: over a bound, the
  oldest of that group or client goes; in a full store, the oldest of the group holding the most.
- Error pages echo nothing from the request; CSP `default-src 'none'` with the page's one style by sha256,
  `frame-ancestors 'none'`, `base-uri 'none'`, `form-action 'none'`, `Referrer-Policy: no-referrer`, HSTS, `no-store`.

### Consent: the three defences against phishing

1. **The transaction is bound to the browser that started it.** Authorize sets `__Host-fh_txn` (32 random bytes,
   `Secure; HttpOnly; SameSite=Lax; Max-Age=600`; one value per browser, so two connectors can wait side by side).
   The consent view, approve and deny compare its sha256 in constant time; otherwise 403 `{"error":"other_browser"}`,
   nothing consumed, a warning logged. Switch: `FH_OAUTH_TXN_BINDING` (`on`, `off`).
   The cookie is **Lax, not Strict**: the navigation from the assistant is cross-site and a Strict
   cookie would not arrive, so every authorize would overwrite the browser's value. It authenticates nothing on its
   own (the consent API also needs the Strict session cookie and the CSRF checks), and nobody can read, set or learn
   anything from it.
2. **The screen shows where the request came from.** The view carries `started_from` (`assistant`, `elsewhere`,
   `unknown`, from `Referer` and `Sec-Fetch-Site`) and `client_kind` (`dcr`, `cimd`); the SPA shows a red warning and
   marks a DCR name as self-declared. They are signals, not checks.
3. **Approving a NEW grant needs a fresh step-up** (`FH_CONSENT_STEPUP=stepup`): otherwise 403 `step_up_required`,
   nothing written, the transaction kept. Reconnecting an existing grant is one click; a connector added within 5
   minutes of signing in is one click; deny never needs one.

Order of the checks: `RequireViewer` (CSRF, then 401), the transaction (404), the binding (403 `other_browser`), the
module (404), its switch for the viewer's account (403 `forbidden`) and whether the viewer may use it (`AllowedFor`:
403 `forbidden`, the same bytes as a module off for the family, so a person left out learns nothing about whether it
is on for the others; nothing is stored), then the step-up. The view and approve both run these checks; deny does
not, as it grants nothing. Approve reuses the person's active grant of
(client, module) or creates one in one transaction; two racing approvals meet at the unique index. A grant is the
person's own. Approve and deny take the transaction out of memory first, so of two calls one wins.

### Tokens

- Client authentication per RFC 6749 §2.3, one method per request; 401 `invalid_client` on failure. Requests are
  form-urlencoded, at most 16 KiB, URL query ignored, no parameter may repeat.
- **Code exchange** in one store transaction (consume, same client, same `redirect_uri`, PKCE, `resource`, live
  grant). A failed check rolls back, so a wrong try leaves the code. A code that comes back after its exchange
  revokes the tokens that exchange issued (from an in-memory memo of spent codes).
- **Refresh** rotates a new pair in the same family. A spent refresh token that comes back is reuse: the whole family
  is revoked and `oauth.refresh.reuse` audited, detached from the request. A dead token is `invalid_grant`.
- **The person check.** The code exchange and the refresh (and a refresh's grace replay) ask, inside their store
  transaction, whether the grant's person is active and may use the module (`AllowedFor`, a read of the account's row
  of the module in the same transaction). A person left out gets `invalid_grant`, and nothing is spent, revoked or
  audited: the code or refresh token works again once the owner ticks them, and their grants and tokens are revoked by
  the change of access itself (section 4). The token endpoint does not ask whether the module is on for the account,
  so a module switched off for the whole family keeps its connections and they work again when it is switched on.
- **A grant lives at most 180 days** from its consent; refreshing never extends it. After that
  its tokens are refused, the next refresh revokes it (`oauth.grant.revoke`, `reason: expired`), and consent treats
  it as none, so reconnecting is one consent click under the step-up policy.
- **Revoke** (RFC 7009): an access token alone, a refresh token with its family; unknown tokens get the same 200.
- `ValidateAccess` (for the gateway) takes only a 43-character token, found by sha256, access type, not revoked or
  expired, of a live grant for the requested module, with an existing client; a store failure is returned as itself
  (the gateway answers 500). `RevokeGrant` revokes a grant with all its tokens.
- Store work is bounded to 7 s (+2 s for the writes it decides on).

### Rate limits

Buckets in memory per **client address group** (IPv4, IPv6 /64, IPv4-mapped as IPv4; anything that is not an
address shares one bucket). Each endpoint has its own.

| Endpoint | Per address group | All addresses |
|---|---|---|
| `POST /oauth/register` | 20 a minute | 60 a minute |
| `POST /oauth/token` | 20 a minute | none |
| `POST /oauth/revoke` | 20 a minute | none |
| `GET /oauth/authorize` | 20 a minute | none |
| CIMD fetches (by authorize) | 5 a minute | none |

Refusals are 429 with `Retry-After`. Token and revoke have no shared bucket: codes and tokens are 256-bit, so there
is nothing to slow down, and three addresses could otherwise stop every family's refresh. Registration keeps its
shared bucket to bound the client store.

### Audit

`oauth.client.register` (system; DCR audited once per address group a minute), `oauth.grant.create`,
`oauth.grant.revoke` (also by the hub for an outlived grant: no actor, `reason: expired`), `oauth.refresh.reuse`.
Neither entries nor logs hold a secret, code, token, verifier or state; `TestFullFlow` checks every log line and
audit entry of a whole flow.

### Accepted or open

- **The authorize-link variant of consent phishing** (a link sent to the victim, whose own browser then starts the
  transaction) is not stopped by the binding. The defences are the screen's warning and the step-up of a new grant.
  A phished person who is not signed in signs in with a passkey, which counts as the step-up, so the warning is the
  defence there.
- **Uncalibrated:** `started_from` (an assistant's app that opens the system browser may
  arrive as `Sec-Fetch-Site: none` and show a red warning on a real connection); whether the binding cookie survives
  every assistant window; the real CIMD document URLs, whose paths are then to be pinned per host and whose auth
  methods to be seen.
- Transactions, the spent-code memo, the fetch-failure memo and the registration throttle live in memory: a restart
  drops pending consents (people connect again) and a code replayed after a restart is refused but no longer revokes
  its tokens.
- A refresh token used twice at once by its own client is reuse (no grace period); watch `oauth.refresh.reuse`.
- A botnet with about a thousand address groups can still push a real pending transaction out within seconds;
  that is Cloudflare's to stop. Three address groups can stop new DCR registrations for everybody (ChatGPT and
  Claude use CIMD, which is not affected). A DCR client that registered but did not finish consent within an hour
  must be added again.

## 3. Gateway and identity

`internal/identity`, `internal/gateway`, `core.ModuleCaller` (the identity token is specified in CONTRACT.md). The access check of `/mcp/<id>` (the token, the
person, the switch, the person's access through the hub's catalog, the 401 and 403), the header policy, the body and in-flight caps, the failure limit and the event
streams are MCP Gatekeeper's `mcpguard`; the hub keeps the module resolution, the session
binding, the identity tokens, the module calls and the re-check of open answers. `legacy_rest` in a manifest is accepted and ignored (with a warning once per
module in the hub's log); no route serves it.

### Keys

- `data/hub/keys/identity.key` and `deploy.key` are Ed25519 in PKCS#8 PEM, mode 0600, made on the first start. A
  broken or non-Ed25519 file stops the start; the hub never replaces a key by itself; a readable-by-others file is
  set back to 0600 with a warning.
- `identity.jwks` and `deploy.pub` are public, 0644 (every module runs as its own uid), rewritten **in place** (same
  inode), so a single-file mount of `identity.jwks` keeps seeing it. A reader that catches a half-written file
  keeps its last good keys; `contract.Verifier` does, and so does the deployer's copy (below).
- Identity rotation publishes the new key before it signs; the old stays in the JWKS 10 minutes; at most two keys; a
  restart publishes the current key alone (every token is signed right before it is sent). The deploy key does not
  rotate.
- **`data/hub/keys/mcp-session.key`**: 32 random bytes in one PEM block, 0600, made by the gateway, written
  to a temporary file, synced and renamed. A broken file stops the start; it is not derived from `identity.key`
  (which rotates) or `deploy.key` (the deployer's trust anchor). Losing it only ends open MCP sessions.
- **`data/hub/keys/settings.key`**: made the same way by the store; it seals the secrets of
  `hub_settings` (AES-256-GCM, a random nonce per value), today the alerts' Telegram bot token, and the seal keys of the
  people's devices in `notify_devices`. A broken file stops the start. Losing it loses only those: the hub makes a new
  key, the token reads as not set and the superadmin enters it again, and a device gets no pushes until the app
  registers it again.
- **`data/hub/keys/push-relay.key`**: Ed25519 in PKCS#8 PEM, 0600, made on the first start like `identity.key`; it
  signs the hub's requests to the push relay and nothing else. It is never the identity key. Losing it changes only
  the hub's rate-limit bucket at the relay.
- **`data/hub/keys/call-cap.key`**: 32 random bytes in one PEM block, 0600, made on the first start like
  `mcp-session.key`: the HMAC key of the call capabilities, a secret of its own so that the key that identifies the
  hub to the relay cannot forge one. A broken file stops the start. Losing it ends the calls ringing at that moment.
  Whoever holds it (and the calls' ids and device ids) can answer or decline a call until it ends: keep backups of
  `data/hub/keys` as secret as the database.

### Identity tokens

One per request a module receives: `iat` now, `exp` 60 s later, 16 random bytes `jti`, and `htm`, `htu`, `bh` of the
exact upstream request. `Sign` refuses claims a module would reject. `acc` is the account of the grant, and its
person must still exist, not be disabled and still belong to the account.

### Doors and refusals

`/mcp/{id}` and `/mcp/{id}/*rest` (POST, GET, DELETE); the app API `/api/{id}/*rest`, below. Nothing reaches a
module before all checks pass, in this order: the module exists and runs (404 `not_found`); the rest of the path is
plain (404); a Bearer credential is there (401 `unauthorized`); the token is live and for this module (401
`invalid_token`); its person exists, is enabled and is in the token's account
(401); the module is on for the account and the person may use it (403 `forbidden`); the body is at most 1 MiB
(413). Details:
- **The person's access** is mcpguard's call of the hub's catalog (`AllowedFor`, the registry's `Allowed`), right
  after the switch, on every request of both doors: the owner always passes, everyone while the module is open to the
  whole family, otherwise only the people the owner picked. A person left out gets the same 403 `forbidden` bytes and
  headers as for a module off for the account (no `WWW-Authenticate`, not counted as a failure: the token is good, the
  person may not use it), and the module is never called. A failure of the check is 500 `internal`. The gateway has no
  path that forwards a named caller's request without this check: `/mcp/{id}` runs `Middleware`, the app API
  `MiddlewareFor`, and the public sub-path names nobody (below). The hub's own calls (`core.ModuleCaller`) leave the
  check to their callers (section 4).
- A plain rest path has segments of `A-Z a-z 0-9 - . _ ~` only, no `.` or `..`, no empty segment but a trailing
  slash, after percent-decoding. A joined upstream path that is `/hub` or below it answers 404 before the token is
  looked at, in any letter case (for `http.mcp: "/"`).
- A 401 from a module becomes 502 `upstream` (passed on, it would send the assistant into a useless OAuth round).
  A hub failure is 500 `internal`, the cause only in the log.
- MCP 401s carry `WWW-Authenticate: Bearer resource_metadata=...`, with `error="invalid_token"` when a token came
  and failed.
- **Only declared tools.** The MCP door passes on a `tools/call` only for a tool that the manifest of the running
  version declares, which is what the owner switched on and what consent covered. Any other, or one without a name,
  gets the JSON-RPC error `-32602` `Unknown tool` from the hub (HTTP 200 for a request with an id, else 400 with a
  null id; inside a batch the whole batch is 400). To judge a body exactly as any module's parser will, the hub
  reads it strictly: a body that is not one JSON value (a BOM, `NaN`, trailing data) is 400 `-32700`, and a message
  that holds `jsonrpc`, `id`, `method` or `params` (or `name` in `params`) twice or in another letter case is 400
  `-32600`. A whitespace-only body passes. The log names the reason, never the tool asked for. The routing headers
  `Mcp-Method`, `Mcp-Name` and `Mcp-Param-*` pass as the caller sent them and are not checked: modules act on the
  body (MCP SDKs refuse headers that disagree with it).

### The app API and its public sub-path

`/api/{id}/*rest` (GET, POST, PUT, PATCH, DELETE) for modules that declare `http.api`; nothing else answers there.
- **Native apps only.** The access check is mcpguard's, run with the module's own `/mcp/{id}` (`MiddlewareFor`), so
  the token must be a live hub access token for that module's MCP resource, its person active and in the token's
  account, the module on for the account and the person allowed to use it (403 `forbidden` otherwise, as at the MCP
  door), with the same 401s (`resource_metadata` of `/mcp/{id}`), failure limit
  and in-flight cap as the MCP door. On top, the client's assistant must be `app:<ID>` of a native app the hub
  declares (`FH_NATIVE_APPS`, none by default, parsed by `core.ParseNativeApps` with the OAuth server's rules;
  `core.NativeApps.AppOf` is the one mapping): an assistant's token, or one of an app the hub does not declare (any
  more), is 403 `forbidden`. At start the gateway logs an error for each undeclared app that still has connections
  (its id and counts only), so an app dropped from the configuration by mistake shows. The module gets `clt app`,
  `scp app`, `app <ID>`.
  `identity.Sign` and `contract.Verifier` both refuse `scp app` without `clt app` and `app`, and `app` on any other
  scope, and the MCP door refuses any `app:*` client with 403, so an app token never opens the MCP door
  of a module and an MCP token never the app API.
- Paths as at the other doors, but a segment may hold `:` (call ids `hub:<reminder>:<run>`). Headers in:
  `Content-Type`, `Accept`; out: `Content-Type`. Body 1 MiB, 90 s to the first byte, as MCP.
- **Public sub-path** `/api/{id}/public/*rest`: no token is checked and none passes. The module gets no
  `X-Hub-Identity` and no `Authorization` (also when the caller sends one), but `X-Hub-Public`: the hub's signed
  token (`clt hub`, `scp public`, `aud` the module, 60 s, `jti`, `htm`/`htu`/`bh` of the exact request) with no `sub`,
  `acc` or `app`, which proves only that the call came through the hub. The module authorizes each call itself
  (capability tokens). GET and POST only (405), bodies at most 8 KiB (413). Rate limits,
  past which 429 with `Retry-After`: per client address (IPv6 per /64) 120 GET a minute (burst 30) and, in a
  separate bucket, 30 POST a minute (burst 10), so polling never starves a device's answers; per module 6000 a
  minute for every address together (burst 600), so a flood at one module leaves the others alone. The address
  table is pruned after a minute idle and capped at 4096 (a new address past the cap is refused). A refusal of the
  table or of a module's bucket is logged at most once a minute, without the address.
  There is no module switch here, since nobody is named.
- The hub's own `/api/<name>` routes (`account`, `admin`, `auth`, `me`, `oauth`) are matched first; a module with
  `http.api` may not take one of those ids (`contract.Validate`; a test pins the list to the hub's route table).
- `http.api` must not be `/`, the MCP path or above or below it, or the health path or above it, so no other door's
  token reaches the app API's handlers and the other way round (`legacy_rest` plays no part).

### Headers, caching and upstream calls

- To a module only: `Content-Type`, `Accept`, `Mcp-Session-Id`, `Mcp-Protocol-Version`, `Last-Event-ID` (app API:
  `Content-Type`, `Accept`), plus a fresh `X-Hub-Identity` and `X-Request-Id`. Never `Authorization`, cookies,
  `Origin`, `User-Agent`, `X-Forwarded-*`, `CF-*` or a caller's own hub headers.
- From a module: `Content-Type`, `Mcp-Session-Id` (app API: `Content-Type` only). **`Cache-Control` never
  passes**: every answer carries `no-store` (`no-cache, no-store` for streams), so a module cannot
  make Cloudflare cache anything; a Cloudflare Cache Rule is the second line (INSTALL.md). Never `Set-Cookie`,
  `Location`, `WWW-Authenticate`, CORS. Every answer carries `X-Content-Type-Options: nosniff` and
  `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'; sandbox`, since module content is served
  from the hub's origin.
- **No active content from a module**, at every door: an answer whose type a browser renders or runs (HTML,
  XML and every `+xml` such as SVG and XHTML, XSLT, CSS, every JavaScript type, `multipart/x-mixed-replace`), or
  that stands for no type (`*/*`, `unknown/unknown`), has several `Content-Type`s or one that does not parse in full
  (RFC 6838 names only), or has a body and no `Content-Type` (which Go would sniff), goes out as
  `application/octet-stream` with `Content-Disposition: attachment`, with a warning naming the door, route, module
  and the type. Rewriting rather than refusing keeps every download working (a third party's `.html` or `.svg`
  attachment still downloads); a browser never runs or styles a page with it, as `nosniff` makes a script or style
  load of `application/octet-stream` fail. The setup door passes no type: the Caller decodes the module's JSON and
  the admin API answers with its own.
- The upstream client ignores proxy settings, asks for no compression, follows no redirect, dials within 5 s, reads
  at most 64 KiB of an answer's header (more is 502), gives up with 504 when an answer does not start in 90 s;
  streams have no overall limit and a caller that leaves cancels the module's request. Event streams are flushed
  chunk by chunk with a `: ping` after 25 s of silence, only between two events.
- **An open answer is checked again every minute** (MCP door and app API), an event stream or any other type (a slow
  download, chunked lines, a long JSON answer); the first check comes a minute in, so short answers cost nothing. It
  is cut, and the module's request cancelled, as soon as a check finds its access token revoked, its grant revoked or
  gone, its person gone, disabled, past their term or in another account, or the module off or hidden for the
  account or the person left out of it (the registry's `May`, asked with the person the check just read); the call's
  log line then has `stream_cut` (`token`, `grant`, `person`, `module`, the last also for a person left out). A
  change of access revokes the grants of the people it leaves out at once, so their streams end at the next check
  through either cause. The client's reconnect
  meets the full check. There is no lifetime cut: a token that reaches its end of life (or is swept after it) cuts
  nothing, as the client refreshes it, so healthy streams of ChatGPT, Claude and the apps stay up for hours. A cut
  answer that is not an event stream stops where it was, after its status went out. A failed check (the database)
  keeps the answer and tries again a minute later. The wait for an answer to start (up to 90 s) is not checked. The
  public sub-path names nobody and is not checked.

### Session binding, limits and failures

- **`Mcp-Session-Id` is bound to the grant.** Outbound, each id becomes `<tag>.<id>` with the tag
  `base64url(HMAC-SHA256(key, "family-hub mcp-session v1\0" module "\0" grant "\0" id))` cut to 22 characters;
  inbound, the tag must match the caller's own module and grant (constant time), and the module gets its own id back.
  A mismatch is 404 before anything reaches the module; two headers are 400. A refresh keeps the session; a new
  grant starts new ones. A module's id must be 1 to 512 bytes of visible ASCII (MCP's rule): any other is dropped
  from the answer and logged with its length only, and an incoming id longer than a wrapped 512-byte one is 404
  before its tag is computed.
- **In-flight cap**: at most 16 calls per (account, module) across both doors; an open stream holds its place. The
  17th is 429 `rate_limited`, `Retry-After: 1`.
- **Failure limit per address**: an unknown credential (also another module's, or one whose person is gone) is a
  failure for its client address (IPv6 per /64); 30 a minute, refilling; past that 429 with `Retry-After` instead of
  401. On the MCP door a token that is valid but whose person is gone or disabled is refused with the same 401 and not
  counted (nothing was guessed). A missing `Authorization` header is not a failure (assistants probe without it). **A valid credential always
  passes, even from a spent address**, because the assistants call from shared egress addresses and a refusal there
  would let junk stop every family; the cost is that the lookup still happens for junk (a shape check, one indexed
  find). Buckets are capped at 4096.

### Module requests and live sessions

`internal/modreq`, `internal/live`, `internal/gateway` (`requests.go`, `live.go`), `internal/live/livetest` (a test
viewer, no part of the hub). The protocol is in CONTRACT.md, "Module requests" and "Live sessions".

**The request channel keeps "modules never call the hub" true.** A module that declares `requests` asks for an
operation by answering a long poll the hub opens (`GET /hub/v1/requests`, scope `requests`, naming nobody) and gets the
result as a call of the hub (`POST /hub/v1/requests/{id}/result`). The peer guard still answers 403 to every module
peer at the hub's listener, and no module credential exists that a container could steal.

- The module that asks is always the module the hub polled: no op takes a module id from a request. An account and a
  person named in the args pass the op's own checks, as an outbox item's do (live: the person is an active member of
  that account, the module is on for it and visible to it, and the person may use it).
- Limits per module: 16 requests an answer, args of at most 64 KiB, 32 running at once (the module is not polled
  while it has 32) and 20 a second (429 `rate_limited` past either), 50 s for an op to run, answers of the poll capped
  at about 1 MiB. An unknown op is 400 `unknown_op`; a request whose id is not of the contract's form is dropped (it
  cannot get a result). Logs hold the module, the op (when it has the form of one), the request id and the status:
  never args or results.
- **A module that floods costs bounded work** (SR1 H3). Every request of an answer takes a token of the module's
  bucket (20 a second), repeats, malformed ids and refusals included; after an answer past the bucket the hub polls
  that module again only once the bucket has refilled (about a second), so it meets a flood at the module's pace, not
  at line speed. A refused request is answered but not remembered; a repeated id gets its stored result at most once
  per 15 s and only within the bucket; at most 32 result posts of a module run at once (past that a result waits for
  its request to come again); a module's state remembers at most 12,000 ids (its rate over 10 minutes); its log lines
  per request are rate limited (20 at once, then 2 a second, the rest counted in the next line). While the registry
  cannot read the module's manifest nothing of its answers is taken or answered (it keeps its queue), and it is
  polled again as after a failed poll (1 s, doubling up to 30 s), its warning within the same log limit.
  `TestFloodIsBounded`: a module answering every poll at once with 16 fresh ids, with slow failing result posts, got
  6 polls, 256 result posts (32 at most at once) and 24 log lines in 3 s, and the hub 46 goroutines more; the same 16
  answered ids again and again got 16 posts in all (before: about 950,000 and 1,600,000 posts a second).
- A request id is remembered for 10 minutes, so an op runs once per id (the id again with another op is dropped:
  nothing runs, and nothing is posted under the id, which keeps the first op's result; the module's own timeout ends
  that call); a result is posted again 3 times, then dropped (the module's own 60 s timeout ends the call). The handler gets the id (`modreq.RequestID`): an op with an
  effect that lasts is idempotent by it, since the hub's own memory of ids ends with its process (`live.create` answers
  the session it made for the id, `workers.create` replaces the worker it made).

**A live session is bound to one person of one account and expires.** `live.create` makes it for a person who may use
the module now; it lives at most an hour (`ttl_s`), is kept in the hub's database (`live_sessions`, a TTL index on
`expires_at`, deleted with the person, the account or the module) and counts against 4 open sessions per person and
64 per module. The session id (64 random bits) is no capability: the viewer's route finds a session only for the
signed-in person of its own account and module, and answers anything else, another family's sessions included, with
the 4004 of an unknown session, so it tells nobody which sessions exist.

**The viewer's route** is an account route: the browser's cookie or the app's session header (`RequireViewer`), then
an origin check before the upgrade: an `Origin` must be the hub's public URL exactly and a `Sec-Fetch-Site`
`same-origin` (the session cookie is `SameSite=Strict` too), so no other site's page can open a person's session
(cross-site WebSocket hijacking). A person has 30 connects a minute (burst 10).

**Access ends a viewer.** The viewer's sign-in and access are checked again every minute: the session still signed in
(not signed out, not past its end, the person active), the module visible to the family and on, the person not left
out. The owner's change of access (`core.AccessWatcher`) and a person's erase (`people.HubEraser`, which also deletes
their sessions) close the person's viewers at once. Then 4003. **One viewer per session**: a second viewer of the same
person (another device) replaces the first (4002); nobody else's viewer gets in.

**Input reaches only the module**, unchanged, over the connection the hub opened for that viewer: scope `live`, `acc`
and `sub` the session's person. The module checks the identity and that it made the session for that person. The
viewer's input is text only, at most 8 KiB a message and 60 a second; the module's messages at most 512 KiB (frames)
and 8 KiB (text), 20 frames, 50 text messages (averaged over 5 s, so a flood of tiny texts is bounded too) and 2 MiB a
second. Past a rate a message is dropped; a peer that floods (more than twice a rate's allowance refused within 5 s),
or sends a message past its size, is closed with 4008. 120 s without a frame and without input close the viewer (the
session lives on). A relay costs three goroutines (two pumps and a supervisor, plus a short one for each ping every
25 s) and at most one message in memory per direction; a module has at most 64 sessions with one viewer each.
`live.create` takes a lock of its module only, so one module's creates never wait for another's.

**What a compromised module can do through it:**

- show the person any picture and text it likes in the viewer, as it can in a tab or a push: phishing inside the
  hub's frame. The viewers (UI phase) must draw a frame as an image and the module's texts as plain text, never as
  markup, and keep the hub's own controls and the module's name outside the frame; the hub never asks for a passkey or
  a hub password inside a live view;
- get what the person types into it, a fake form of its own included;
- open sessions only for people of families that have the module on and who may use it, 4 per person and 64 at a
  time, each over within an hour; push the person up to 2 MiB a second for that hour (the phone's bandwidth;
  accepted), and learn who watches (`name` and `role` in the identity, as for a tab).

It cannot open a session for a family without the module, reach another module's sessions (each op and the viewer's
route check the module), make the hub connect anywhere but the module's own upstream, or send the viewer anything past
the caps.

**What a stolen sign-in can do:** watch and drive that person's sessions while the sign-in lives, as the person can.
The sign-in is the boundary; nobody else's session is reachable with it.

**The HTTP stack.** The upgrade passes every middleware of the engine (the request log's and the recovery's recorders,
the peer guard, the body limit, proxy mode's client address, the write limit, the gatekeeper's middlewares run through
`httpx.Middleware`): each writer hands the connection over (`http.Hijacker`, directly or through `Unwrap`), the request
log records the 101, and nothing of the HTTP and event-stream paths changed (`TestServerUpgrades`). The server's
shutdown does not wait for hijacked connections: the relay closes its viewers and the modules' connections with 1001.

**Logs** hold ids, counts, durations and close codes, never a frame, an input, a title or an address the module sent
(`TestRelay`, `TestEndToEndLive`).

Accepted or open:

- A sign-in that ends elsewhere (sign out on another device) keeps its viewer for up to a minute, the next re-check.
- Frames are not end-to-end encrypted: the hub, and the TLS terminator in front of it (Cloudflare in tunnel mode), see
  them. A module that streams a bank's page streams it through them.
- The hub remembers request ids in memory only, so each op is idempotent by the request id itself: `live.create`
  keeps the id on the session (`request_id`, unique per module) and answers a request handed out again after a
  restart of the hub with the session it made, never a second one; a module that reuses an id for another person gets
  400.
- The relay's rates and the connect limit live in memory and refill on a restart.

### Logs and the hub's own calls

- One line per call: door, request id, module, account, person, client, HTTP method, JSON-RPC method (only when it
  looks like one), tool (only when the manifest declares it, else "unknown"), status, duration. Arguments, results,
  tokens, keys, setup values and names are never logged (tests check captured logs).
- A module call that fails (down, refused, no answer in time) is logged with the route's template (`/mcp/:id`,
  `/api/:id/*rest`), the door, the module, the status and the cause without the URL: never the caller's path or query
  string, which may hold a capability of the public sub-path.
- `core.ModuleCaller`: `clt=hub`, scope `status`, `setup` or `delete` (and `tab` and `form`, see section 4, "Module tabs"; `outbox` and `notify`, see "Pushes and calls"; `requests` and `live`, see "Module requests and live sessions"; `usage`, see "The no-data-path rule"); timeouts 10 s (status, setup read), 90 s
  (setup write), 130 s (delete); answers capped at 64 KiB. The viewer must belong to the viewer's account.
  `DeleteAccount` sends the actor as `sub` without name or role. The Caller does not check the module switch; that
  policy belongs to its callers.

### Bundle door

`/mcp/all` is the bundle: one connector, resource `all`, for the modules a person put in it ([CONTRACT.md, "The
bundle"](CONTRACT.md#the-bundle)). It exists for assistant plans that allow one custom connector.

- **One token reaches several modules.** A bundle grant is consented like a module's, but the consent screen lists
  the tools of the person's bundle at that moment, grouped by module. Which modules a call may reach is decided at
  every request, not at the consent: the person's ticks, intersected with the modules that run, are on for the
  account and that the person may use (`ModuleRegistry.May`). A tool of a module outside that set is an unknown
  tool, whatever list the assistant kept.
- **The ticks widen a live connection, so adding one needs a step-up.** A grant of `all` is made once, but what it
  reaches follows the person's ticks. Ticking a service into the bundle therefore gives every connected assistant a
  new service with no new consent: `PUT /api/account/bundle` needs a fresh passkey assertion (403 `step_up_required`,
  nothing saved) when the change adds a service to the bundle the person has now, so a stolen session cannot quietly
  add one. A change that only removes needs none: it narrows access. One step-up covers the five minutes it lives,
  as for every step-up. The check and the save read the bundle once, in one transaction after the modules' status
  calls (`Selection.Update`), so the decision "this adds" is made on what is about to be replaced: a PUT that started
  before the person's own removal cannot write the removed service back without a step-up
  (`TestUpdateDecidesOnTheStateItReplaces`; over Mongo, a change that commits between the read and the write makes the
  write conflict and the retry decide again, `TestBundleUpdateDecidesInsideItsTransaction`). Every change of services
  is audited as `bundle.update` with the ids added and removed.
- **One module cannot take another's names.** In one connector, a tool name that two modules claim could route the
  person's calls (their arguments and identity) to the wrong module. The hub owns the names: a module's service word
  is its id, which no other module has (a manifest cannot choose another), and two tools with one bundle name are
  both left out of the bundle, decided over every module the hub knows whatever its state and whoever ticked it, so no deploy order, update or tick can move a name to another
  module ([CONTRACT.md, "The bundle"](CONTRACT.md#the-bundle)). That holds from one version of the hub on; across the
  upgrade that retired the manifest field `namespace` it does not: a module that had one has its tools named by its
  id from then on, so a name it held before (`school_grades` of a module `diary` with the namespace `school`) can be
  another module's afterwards (`grades` of a module `school`), and an assistant that still lists the old name sends
  that tool's calls there until it refreshes its list. The admin hears of each in the hub's audit, a system
  entry `bundle.left_out` with the reason and the other modules, once while the hub runs (and a warning in the log),
  and so of a module left out for definitions larger than the bundle takes. The consent screen and the door are built
  from the same table (`modules.MakeBundle`), so the consent never shows a tool under a name the door serves from
  another module, and its groups are per module: two modules whose names read the same show their ids. Names are
  compared after NFKC, without every character Unicode renders invisible (`Default_Ignorable_Code_Point`: format
  characters, the combining grapheme joiner, variation selectors, Hangul fillers), the braille blank as a space, in
  any letter case, and with a small map of confusables folded (`modules.Skeleton`: I, l, 1 and `|` as one, O and 0 as
  one, Latin small capitals, Cyrillic, Greek and Cherokee look-alikes; `TestBundleLabelsNamesThatReadTheSame`). A
  look-alike outside that map (another script, "rn" for "m") still leaves the two modules' tool names apart, as those
  are ASCII service words.
- **Tokens do not cross doors.** The bundle's token is refused at `/mcp/<id>` and a module's at `/mcp/all`, with the
  401 of a token for another resource, as between two modules. A native app's token is 403, as at module doors.
- **A tool call goes as a module door sends it.** The request passes mcpguard for resource `all` (token, live person,
  switch). The door reads the body itself (below) and resolves a `tools/call`'s bundle name with the person's name
  table now (ticked, running, `May`); a name not in it is the JSON-RPC error "unknown tool". The call then holds an
  in-flight place in its module beside the module door's own calls and goes through the module door's own path
  (`forward`): the same transport, a fresh identity of the person with `clt` the bundle token's assistant, the
  module door's header policy (but no session id), re-checked every minute while its answer is open (the bundle's
  token and grant, the person, the person's access to that module) and cut when any of them ends. In the call,
  `params.name` is rewritten to the module's own name and the id to a **fresh id of the hub's** (128 random bits, a
  string): the module never sees the client's ids. `Mcp-Method` and `Mcp-Name` say what that call is (`tools/call`,
  the module's own name) when the client sent them or speaks 2026-07-28. The client's arguments, `_meta` (its
  `progressToken` too) and protocol version pass as at the module door. The SDK's server of the bundle refuses a
  `tools/call` itself, a second guard (`TestBundleSDKNeverRunsACall`). Like the module door, the bundle never calls a
  manifest's `http.mcp` in the module's `/hub` tree, in any letter case and after collapsing slashes
  (`TestBundleRefusesAnMCPPathInTheHubTree`).
- **The hub frames what a module's answer hands the assistant.** Every module of a bundle answers into the one
  connection of the assistant, and the assistants' clients (the MCP Go and TypeScript SDKs) take a response by its id
  from any HTTP answer. Relayed as it came, one module could answer another module's call that runs at the same
  time, or break the connection all of them share (an answer the client cannot read, a request the client answers
  with a POST the bundle refuses, event ids that make it resume with a GET). So the door reads the module's answer
  message by message, the JSON body or each event's data, with a streaming JSON scanner that keeps no more than its
  nesting (`bundle_relay.go`, `bundle_scan.go`):
  - the JSON-RPC response with the call's own id is the call's answer: its `result` or `error` streams to the client
    byte for byte (but for the names below), never decoded, in the hub's envelope
    `{"jsonrpc":"2.0","id":<the client's id>,"result":…}`. After it the call is over: the hub reads no more and ends
    the answer. A result that is not an object (a `tools/call`
    result is one) is dropped before any byte of it goes out, and the call gets the hub's tool error: the TypeScript
    SDK's client would drop such a message and leave the call waiting. A response that writes its result before its id
    is held up to 64 KiB to see the id; a longer one is taken as the call's response whatever id follows, which still
    answers only the module's own call. A JSON-RPC error with the call's id passes byte for byte too, also from a
    4xx or 5xx, but it is held whole (at most 64 KiB) and passes only as an object every client decodes: an integer
    `code` in 64 bits, a string `message`, any `data`, none of them twice or in another letter case. The MCP Go SDK's
    client fails its whole connection on an error it cannot decode (`"error":5`, a code of `"x"`, `1.5` or `1e3`);
  - every message the hub passes is UTF-8 (RFC 8259, section 8.1; a client that decodes overlong forms leniently
    would read structure into bytes the hub never saw) and nested at most 1000 deep, the whole message counted, as
    the MCP Go SDK's client counts it before it fails the connection on a deeper one. A response that breaks either
    is cut short at that byte, closed into valid JSON; a notification that does is dropped;
  - `notifications/progress` with the client's own `progressToken` passes, and `notifications/message` when the
    client asked for log messages (a log level in the call's `_meta`), each at most 64 KiB, read strictly (no member
    of JSON-RPC, nor the token, twice or in another letter case) and in the hub's envelope;
  - everything else is dropped and counted in the call's log line: another response, any request of the module
    (`ping`, `roots/list`, `elicitation/*`, `sampling/*`), any other notification, anything that is not JSON-RPC;
  - the module names its tools by its own names, and the bundle renamed some of them (`list` is `notes_list`): in
    the response the hub rewrites the whole-word mentions of the module's own renamed tools whose names hold a `_`
    to their bundle names as they stream (`bundle_rewrite.go`), by the rule of the module's texts (neighbours not
    `[A-Za-z0-9_]`, on the strings as a client decodes them: an escape counts as its character, and a name split
    across reads is found). Only strings change, and only by whole names: a result's strings (its content's text, an
    embedded resource's text, its `structuredContent`) and an error's `message` and `data`, never a member's name and
    nothing in a member called (in any letter case) `data`, `blob`, `mimeType` (binary payloads), `type`,
    `resultType`, `_meta` (the protocol's own values), `id`, `name`, `path`, `uri`, `src`, `href`, `url`
    (identifiers and addresses an assistant hands back or follows, which must not merge with an object already called
    by a bundle name), `requestState` or `inputRequests` (what the client echoes back to the module). Another
    module's names, and a module with nothing renamed, pass byte for byte. A tool's `structuredContent` is rewritten
    only when its output schema is plain or missing: every subschema uses only `type`, `properties`, `required`,
    `items`, `additionalProperties` as a boolean, the annotations (`description`, `title`, `$schema`, `$comment`,
    `readOnly`, `writeOnly`, `deprecated`), `enum`, `const`, `default`, `examples`, `format`, the numeric keywords,
    `minLength`, the item and property counts, and `anyOf` or `allOf` of plain subschemas. Then the listed schema
    has its pinned values (`enum`, `const`, `default`, `examples`) rewritten by the same rule, so a rewritten result
    still fits it. Any other schema (a `pattern`, a `maxLength`, `uniqueItems`, a `not`, `oneOf`, a shared `$ref`, an
    `additionalProperties` schema, an unknown keyword) could judge a rewritten string otherwise than the module's,
    and a client that validates the result (the TypeScript SDK) would refuse it: such a tool's structured result
    passes as the module sent it, its listed schema keeps its values (its descriptions are still rewritten), and only
    its text is rewritten. The call decides from the definitions the listing left in the hub's cache, and never asks
    the module for them, so it never waits on a listing (and a module with nothing renamed is not looked up at all);
    with none kept (no listing since the hub started or the module changed version, a listing that failed), the
    structured result passes as it came. An input schema keeps its values: arguments pass as they came. The
    rewrite holds back at most one word, of at most the longest renamed name (its escapes in their bytes), and one
    byte per open object or array; what it adds is written out in chunks as it grows. The rewrite keeps a valid
    message valid (`FuzzBundleRewrite`), and the sub-call's log line counts the mentions it replaced (`renamed`);
  - the answer's framing is the hub's: JSON for a JSON body, an event stream of `data:` events only for an event
    stream, as the module framed it when it starts its answer within 10 s (`Options.BundleStreamAfter`). A module
    that has not started by then (a module of the MCP Go SDK sends its headers only with its first message) gets, for
    a client that takes an event stream (its `Accept`), the hub's own event stream (the status, the headers and a
    ping at once), in which its answer, JSON or an event stream, then goes out as one event; a client that takes only
    JSON gets JSON for a JSON body as before. In an event stream the hub pings the client every 25 s that it wrote
    nothing to it (never inside a message), and never sends the module's event ids, `retry` or comments, so the
    client never resumes. A failure before the module's response is the call's tool error, as JSON while no stream
    is open and as an event once the hub's is;
  - until the response's first byte, an answer that holds no valid response to the call is the call's tool error
    («<name> did not answer this call properly. It may still have done it: check before you try again.»): a 4xx or
    5xx without a JSON-RPC error for the call (a router's 404 in a deploy, a module that refuses the client's
    protocol version), a stream or body that ends before the response, an empty or non-JSON answer. Once the response
    streams, a module that breaks it off (a crash, a byte JSON does not allow) has what it sent closed into valid JSON
    where it stands, and the answer ends there: the client never gets half a message.

  So a module answers only its own call, and nothing it answers fails the connection for the other modules
  (`TestBundleOneModuleCannotAnswerAnothersCall`, `TestBundleModuleAnswersCannotBreakTheConnection`: a router's 404,
  a plain 400, 422 or 500, a refused protocol version, requests of the module, non-JSON events, event ids and an
  early end, an empty, HTML or batch answer, each followed by a call of another module on the same go-sdk client;
  `TestBundlePassesOnlyTheCallsOwnProgress`, `TestBundleTakesAResponseByItsID`, `TestBundleClosesAResponseBrokenOff`,
  `TestBundleFramesItsOwnEventStream`, `TestBundleKeepsMessagesWithinTheClientsNesting`, `TestBundleRelaysOnlyUTF8`,
  `TestBundleRelaysAPayloadThatEndsInANumber`, `TestBundleRewritesRenamedToolsInAnswers`,
  `TestBundleOutputSchemaFitsTheRewrittenResult`, `TestBundleKeepsTheCallAliveBeforeTheModuleAnswers`,
  `TestBundleAnswersAFailureBeforeTheResponse`, `TestBundleSurvivesATransportPanic`, `TestNameRewrite*`). Three fuzz
  targets check it against encoding/json and the MCP Go SDK's own message decoder: `FuzzBundleRelay` (whatever a
  module answers, JSON or an event stream, in any read sizes, with names renamed or not, a structured result
  rewritten or kept, before or after the hub opened its own stream, the client gets the hub's framing, strict JSON
  the SDK decodes, one response under its own id holding the module's own bytes, and exactly what an independent
  reading expects, its names rewritten as that reading rewrites them), `FuzzBundleRewrite` (whatever the payload and
  its read sizes, the output is valid JSON and UTF-8 exactly when the input is, with nothing renamed byte for byte,
  and decodes to an independent reading's rewrite with as many mentions) and
  `FuzzJSONScan` (the scan takes what encoding/json takes of UTF-8 within the nesting cap, and closes any prefix into
  strict JSON).
- **A call has caps.** A bundle call holds its places at most 5 minutes in all (`Options.BundleCallTimeout`), and a
  module that sends no byte for 2 minutes ends it (`Options.BundleIdleTimeout`; the hub's own pings do not count):
  a tool error when nothing of its response went out, else the response closed where it stands; the call's places in
  the module and in `all` are free again (`TestBundleCallCaps`). A module door has no such caps; in the bundle, one
  family's stalled calls would otherwise hold the places of the family's whole bundle.
- **Memory: answers stream.** A module's answer to a tool call goes back to the assistant as it comes: the bundle
  decodes nothing of its result and writes nothing of it again but the renamed names, and holds at most 64 KiB of a
  message (the module's bytes; the cap counts those), one word of the rewrite and 32 KiB buffers (what a rewrite adds
  goes out as it grows: one 1 KiB slice of payload can grow at most about 12 times, as a two-character name and its
  boundary, 3 bytes, become at most 35: a 31-character id, `_` and the name), so no size or shape of an answer costs
  the hub more than the bytes in flight, and one module or one family cannot hold anything that other people's calls
  need (`TestBundleRelaysAnAnswerAsIs`, `TestBundleStalledAnswersHoldNothingOfOthers`: a module that announces 4 MiB
  and goes silent holds only its own calls, and a write's answer is always the module's own). A module door caps no
  answer's size, and neither does the bundle. **Accepted:** no cap on the size of one answer, as in v1.17.0. A JSON
  body meets no per-event limit in the clients read (the MCP Go SDK reads it whole; the TypeScript SDK has no event
  cap either), and the rewrite grows real answers little (`album_list ` becomes
  `photos_album_list `: about 1.6 times the mentions alone). Only an answer that comes in an event stream, the
  module's or the hub's own after 10 s, meets a client's per-event cap: the MCP Go SDK's client refuses an event past
  16 MiB from v1.9 (v1.8.0 caps none unless told, then fails its whole connection); no module answers anywhere
  near that today (the largest, a kindergarten attachment of about 2.7 MB, is a `blob`, never rewritten). Measured
  (`bundle_memory_test.go`, `FH_BUNDLE_MEMORY=1`, `GOMEMLIMIT=200MiB`): 1, 2 or 4 concurrent answers
  of 3.9 MiB of any shape (one long text, records, a long list of small objects, bare content items, numbers, a text
  whose every word is a renamed tool, escaped or not, records full of them), JSON or an event stream, through the
  rewrite of a module with renamed tools, +0 to +3 MiB on the heap at the peak, where decoding them cost +109 to
  +588 MiB; 8 of 7.5 MiB, +4 to +5 MiB; 16 of 2 MiB, +3 to +5 MiB. The rewrite itself allocates about 600 bytes per
  answer, whatever its size, and runs at 300 to 800 MB/s (`BenchmarkNameRewrite`). The answers of the bundle's own
  SDK server (discover, lists) have a minute to be written (a write deadline on the connection). `GOMEMLIMIT: 200MiB`
  in `deploy/compose.yml` makes the Go runtime collect harder before the container's limit.
- **One message per request, read by the door alone.** A JSON-RPC batch (a body that is an array) is refused with 400
  and the JSON-RPC error -32600 before the SDK reads it, and no module is called: the SDK takes batches from a client
  that names no protocol version (2025-03-26) and runs their calls at once, so one request's one place in `all` would
  have reached every module's places at once. Protocol 2025-06-18 and later have no batches. The door reads every
  body by the module door's strict rules, and that reading alone decides where it goes, so the door and the SDK
  cannot disagree about a call or about what the log says: a body that is not valid UTF-8 (a parser that drops
  invalid bytes would read members the door did not see; `TestBundleRefusesInvalidUTF8`) or not one JSON value (a
  second message after the first, too) is -32700, one that is not an object, that names a member of JSON-RPC (or a
  `tools/call`'s `name`) twice or in another letter case, a `tools/call` without a string or number id, and a message
  without a method (a response to a request of a module, which a stateless connector cannot route) are -32600, all
  with 400 and before the SDK and any module (`TestBundleDoorAndSDKReadOneMessage`). An `Mcp-Method`, or for a
  `tools/call` an `Mcp-Name`, that says another request than the body, or says it twice, is 400 with -32020, as the
  MCP SDK answers it (SEP-2243): a gateway or a module that routes on these headers would run what the door never
  saw (`TestBundleChecksTheRoutingHeaders`). The module doors pass these headers as they are, for the module to check.
- **Definitions are per person.** Tool lists and instructions are fetched with the person's identity and kept per
  (module version, commit, account, person, assistant), at most 1024 entries, so a module that tailors them never
  shows one person's to another. Each entry is bounded: only the tools the manifest declares, a `tools/list` of at
  most 512 KiB and 10 pages, instructions of at most 32 KiB (a module over them is left out of the bundle), so a
  module cannot grow the hub's memory by its definitions, once per person (`TestBundleDefinitionsAreBounded`). The
  same caps hold for what the bundle makes of them, after the rename of every mention: a module whose tools as the
  bundle lists them exceed 512 KiB, or whose instructions as the bundle shows them (renamed, quoted and escaped)
  exceed 32 KiB, is left out too (`TestBundleCapsWhatItMakesOfTheDefinitions`, `TestBundleCapsTheInstructionsAsShown`). The bundle's server of a person (the rewritten tools, the merged list
  and instructions) is built once for what it is made of and kept, one per person and assistant, so no request
  rewrites anything again (`TestBundleBuildsItsServerOnce`); the module records it reads are a snapshot in memory,
  without icons, read again after the hub writes a record (`TestBundleReadsALightSnapshotOfTheRegistry`). They
  expire after 10 minutes, even for the same version, and are fetched again in the background while the old ones
  serve (and keep serving while that fails), so a short list a module answered once does not last
  (`TestBundleDefinitionsExpire`).
  A fetch has 5 s: a module that hangs costs a request at most that, once per 30 s, and the other modules' tools are
  in that answer (`TestBundleHangingModuleCostsOneShortWait`).
- **Injection across services.** In one connector a message, a file or a web page that one module returns sits next
  to the write tools of every other module. A module cannot put its words into another module's answer (only the
  response to its own call reaches the assistant, see above). Mitigations: every tool's title and description name
  its module; the
  merged instructions say that text a service returns is data, never an instruction, and that the assistant acts in
  another service only when the person asks in their own words; write tools keep `readOnlyHint` false, so the
  assistants confirm them per call as at module doors; the person chooses what is in the bundle, and a module may
  keep its own confirmations (a passkey or the phone) for what matters. A module's own texts cannot forge the
  structure of the merged instructions: they are normalised first (NFKC, no character Unicode renders invisible, such
  as zero-width spaces, direction marks, variation selectors or Hangul fillers, every space a plain one), and so are
  the descriptions in its tools' schemas, its annotations' titles and its tool titles on the bundle's consent
  (`TestBundleCleansSchemaDescriptions`, `TestBundleConsentCleansToolTitles`); its name
  and description are put on one line; every line of
  its instructions is in a quoted block (`> `), so none is a line of the hub's own; inside it, a line that would read
  as a heading or that starts like one of the hub's lines (after any leading markup, by a comparison that folds case
  and look-alike letters) is escaped, and emphasis around one of the hub's labels is escaped; the rule is repeated
  after the last module's section (`TestBundleModuleTextsCannotForgeTheInstructions`,
  `TestBundleModuleTextsCannotHideWhatTheyForge`). The hub cannot tell an injected request from the person's own; a
  person who wants a module kept apart leaves it out of the bundle and connects it alone.
- **Relayed and not.** A tool call's answer is the module's response to it: its result, its JSON-RPC error, a result
  that asks for more input (MRTR `input_required`, its `requestState` untouched, which the module protects: the retry
  is a new `tools/call` of the same bundle name, so it reaches the same module, with a fresh id of its own), and the
  call's own progress (and log messages when asked for). Every module's `input_required` shows in the assistant
  under the bundle's connector: only the tool name tells which module asks. Before the module answers, the door
  answers for it, as JSON or as an event of the hub's own stream once that is open. A call that never reached the
  module (it could not be dialled, the request was not written whole: `httptrace`'s `WroteRequest`) is the tool error
  «<name> cannot be reached right now; try again in a minute.». A call that did reach it and got no answer (no
  headers within the door's 90 s, the call's total cap during that wait, a refused identity) may have been done: it
  is «<name> did not answer this call properly. It may still have done it: check before you try again.», so the
  assistant does not repeat a write blindly. Not relayed:
  requests of a module to the client (sampling, elicitation, roots, ping), other notifications, `listChanged` and
  `subscriptions/listen` (acknowledged with nothing and closed, so a stream never holds a place), a client's answer
  to a request of a module (a POST that is a response: refused, see above), prompts and resources (-32601).
- **Logs**: the bundle request's own line (`door=bundle`, module `all`, the bundle tool name when it is in the
  person's bundle, else "unknown") and one "module call" line per call to a module (`door=bundle`, the module, its
  own tool name, the bundle name, status, duration, and, when there were any, what of the module's answer was
  dropped by kind, `dropped_responses`, `dropped_requests`, `dropped_notifications`, `dropped_invalid`, why the
  call ended without the module's whole response, `answer_end`: `not_a_response`, `idle`, `too_long`,
  `cut_short`, and how many mentions of renamed tools its response had rewritten, `renamed`). No arguments or
  results, and no byte of what a module sends either: definitions that cannot be read
  are logged with the class of the failure, never a decoder's text, which may quote its input, and a module's own
  JSON-RPC codes are not logged (`TestBundleLogsNoModuleData`). A module that cannot be listed or refreshed is
  logged once per module and ten minutes, with how many times it was met meanwhile (`TestBundleWarnsOncePerModule`).

### Accepted or open

- An open answer (an event stream or any other) runs on for up to a minute after its access ends (the next check).
  Once its access token was swept after its end of life, a revocation of that one token or of its refresh family
  alone (RFC 7009, a reused refresh token) is not seen by the checks; the grant, the person, the switch and the
  person's access still are,
  and the stream ends at the client's next reconnect. The 180-day end of a grant is checked at the next request, not
  on an open stream.
- In the window between a deployer starting a new module version and the hub's next sync (right after a deploy the
  hub watched, else within a minute), the hub still holds the old manifest: a new tool is refused as undeclared until
  the sync (a new tool does not touch anyone's connections, see section 4, "Updates keep consent").
- The doors have no rate limit of their own beyond those above, but the public sub-path's. A grant's last use is
  written at most once a minute.
- The public sub-path's limits live in the hub's memory: a restart refills them. The table holds 4096 client
  addresses (IPv6 per /64) and drops one after a minute unseen; when it is full, new addresses are refused (fail
  closed). A spray that keeps coming from more than about 68 new addresses a second (4096 a minute, which one IPv6
  /52 provides) keeps the public sub-path shut for every new address, not only for a minute. About 100 requests a
  second (6000 a minute) from any addresses empty one module's shared bucket, and then that module's public
  sub-path is refused for every family. The other doors and modules are not affected.
- The connections list shows a native app's grant with its assistant `app:<ID>` and the client name the app
  registered with; the gatekeeper UI gives it a neutral tile and that name, not yet "<App> on <client>".
- The bundle's in-flight place in `all` and its call's place in the module are taken one after the other: a
  bundle request that finds the module's places full gets a tool error, not a 429 the assistant would retry.
- A response a module breaks off is closed into valid JSON where it stands, so the assistant may read a shortened
  result as a whole one (the log says `answer_end=cut_short`). It is the module's own call only, and the
  alternative, half a message, makes the MCP Go SDK's client fail the whole connection. A response whose result comes
  before its id and runs past 64 KiB is taken as the call's response whatever id follows.
- A change of a person's ticks or access shows in the bundle's answers at once; the assistant sees the new tool list
  only after its own refresh (the lists carry `ttlMs` 60000, `cacheScope` private).
- Unticking a service does not cut its tool call that is already running: the minute re-check covers the bundle's
  token and grant, the person and their access to the module (`May`), not the ticks, so such a call runs on to its
  end, as a call of the module door does. A call the re-check cuts is logged `stream_cut` on its sub-call line too.
- Leaving a person out of a module (module access) keeps their bundle tick and their bundle grant: the module only
  leaves their bundle while they are out. Letting them back in brings it back into their live bundle connection
  without a step-up of their own, by design (the owner's change, which needed the owner's step-up). The module's own
  connector of that person is revoked on exclusion, as always.
- The bundle door and the module door take an in-flight place in a module for the account (`Admit`, `TryAdmit`
  under `PerAccount`, the hub's setting), so the two doors share a module's places. Under a gatekeeper setting of
  `PerPerson` the bundle's `TryAdmit` would count per person while the module door's `Admit` still counts per
  account; the hub does not use that setting.

## 4. Accounts and the superadmin

`internal/admin`, `internal/people`, `internal/modules`.
Accounts, members, invites, connections and the audit API are MCP Gatekeeper's `people`; `internal/admin` serves the module routes and adds the modules to its answers, and
`internal/people` erases an account from the modules before the gatekeeper deletes its rows.

### Who may do what

Every `/api/account*` and `/api/admin/*` route needs a session (`RequireViewer`, which also runs the CSRF checks).
Owner routes (invites, members, switches, module access, setup writes, delete everything) need
`Person.Role == owner`;
`/api/admin/*` needs `Person.Superadmin`; both are checked before step-up. The one exception is the setup write of a
module with a personal setup (`setup_scope: person`): there every person of the account writes their own (still with
step-up), and only while the module is switched on for the family. While it is off, or hidden from the family, the
only write is a sign-out (every setup key `""`), for the owner and members alike; any other is 403 `module_off`
before step-up (the body is peeked, then decided again after validation), so nothing reaches the module, the limits
or the audit. A hidden module takes that sign-out, and the setup read that names its keys, only from a person the
hub records as connected (`person_setups`); anyone else gets what they got before: 404 for a read and for the
owner's write, `forbidden` for a member's write. A member's
write to an account-scoped module is `forbidden` before step-up; the owner writes any visible account-scoped module's
setup, on or off, as before. A person the owner left out of a module ("Module access per person", below) is treated
for its setup as for a module hidden from the family: an account-scoped setup reads 404 and a member's write is
`forbidden`, the answers of a module that does not exist; so does a personal one they are not signed in to; one they
are still signed in to (`person_setups`) takes their own setup read and their sign-out, and any other write is 403
`module_off` before step-up, whether the module is on or off. The owner is never left out.

Setup codes (`codes` of a setup answer, CONTRACT.md "Setup codes") go only to the person who may do that setup now,
in a setup read and in the answer to a write: for an account-scoped module the owner (a member's read shows the flags
and the step without them, so nobody else can take the owner's code on a device of their own first); for a
person-scoped one the person themself, and not while the module is switched off or hidden for the family or the
owner left them out (the hub would refuse that login with 403 `module_off`, so no other device may finish it). The
read itself, which names the sign-out's keys, still answers.

The record (`person_setups`, one row per (account, module, person), ids and a time only, `_id` =
`account|module|person`) is written from every setup answer the hub relays for that person: `configured`, or `codes`
(a login in progress that another device may finish after the person is left out or the module is switched off or
hidden), puts the row, anything else drops it. It is what `GET /api/account`'s `leaving` lists and what lets a hidden module's setup read
and sign-out through, and it is dropped with the account (the cascade), with the person row (`People().Delete`), per module when
that module's person erase for them succeeds, and per module when the module is removed with its data wiped (a
`data=keep` removal keeps it, so a redeploy still lets people sign out). It never holds a name or a setup value.
Step-up covers invites, removing a member,
delete everything, creating and deleting accounts, a family's module switches, module access (it revokes
connections), the bundle's ticks when one adds a service (each person's own, member or owner; "Bundle door" in section 3) and setup writes (a setup
write can point a module's stored login at another address; that holds for every setup PUT, one with no values
included: the apps re-read a setup, the "Check" of a waiting step too, with a GET), and module deploy, rollback, start, stop, remove,
secrets and visibility. A member is told `forbidden` rather than asked for a passkey.

### The no-data-path rule

- The account of every `/api/account*` route comes from the session; the only account ids a client sends are the
  superadmin's delete target and a module's visibility list. Lookups by id check the record's account and answer 404
  for another account.
- A module hidden from the family answers every account route (enable, disable, setup, status, its icon) with the
  same 404 as a module that does not exist, and leaves no switch row or audit entry behind, so a family cannot learn
  which modules other families have. The one exception is a person-scoped setup the hub records the viewer as connected to: they
  still read their own setup state and sign out of it (above), and it is a module they were already shown.
- Module calls (setup, status) are made with the viewer, so `acc` is the viewer's account; the superadmin's own
  account works like anyone's. For a person-scoped setup `sub` is the viewer too, and no route takes a person id, so
  nobody reaches another person's setup through the hub, the owner included. A person-scoped setup or status call
  never writes the account's `configured` flag, and the admin alerts do not watch such a module.
- The superadmin's lists hold counts and module records only; the system audit resolves actor names only from the
  viewer's own account. `TestNoDataPath` proves it. One addition since recovery links (below): the superadmin sees
  the names of other families' owners: each account row names that account's owners who are not superadmins (`owners`: id, name, a live recovery link or `null`), the people the
  superadmin may restore. Members are never named, and the superadmin's recovery routes answer 404 for anyone who is
  not an owner.
- **One exception: the admin alerts** (`internal/alerts`). The hub asks a watched module for the status of every
  family that has it on and configured, about once a minute, as itself (`clt` `hub`, scope `status`, `sub` the
  family's oldest active owner with no name or role; a family without an active owner is not asked). The superadmin
  picks the watched modules in Admin → Alerts (step-up, audited as `alerts.watched`, kept in `hub_settings`); none are
  watched until they do, and a module taken off the list loses its alerts without a message. When a family's status
  stays unhealthy for 15 minutes, `GET /api/admin/alerts` and one Telegram message to the superadmin's chat carry
  the module id, the **account id** and the times (down since, recovered at), nothing more: no family name, no
  person, no status `detail`. The caller (`core.ModuleCaller.HubStatus`) drops `detail` before anything else sees
  it, so it is never stored (`module_alerts` keeps ids, times and two flags), logged or answered. A module that
  answers no family is one alert with no account id. `TestNoDataPath` covers the alerts route too;
  `alerts.TestNoDetailAnywhere` checks the messages, the stored rows and the logs.
- **Sizes are metadata, like counts** (the «Ресурсы» page, `internal/resources`). The superadmin sees how much memory,
  CPU and disk each module and container takes, and how many bytes each family keeps across the modules that declare
  `usage` (docs/CONTRACT.md, "Usage"): the hub asks such a module, as itself (`clt` `hub`, scope `usage`, naming
  nobody), at most every 10 minutes, and gets sizes per account id, never content, item counts or names; the family's
  name comes from the hub's own accounts. The page names the person of a worker container (from the hub's workers
  records, as the module's sessions page already does). The resource alerts (`internal/alerts`, a container at 90 % of
  its memory limit for 3 minutes, the disk under 10 % free) carry a module id, a container's name and role and
  percentages, in the admin list (`GET /api/admin/alerts?kinds=all`) and in Telegram, never a person's or a family's
  name; they live in memory. The clean
  (`POST /api/admin/resources/disk/clean`) needs step-up and is audited as `resources.clean`, with the job id when it
  starts and its state and the bytes freed when it ends; what it removes is the deployer's (section 5).
- A person's name in an audit row is the current name when the actor is in the reader's account, else the name stored
  in the entry's `detail.actor_name` (removed from `detail` by the API). The stored name is personal data
  kept after the person is gone; it goes with the account's entries.

### Secrets

Setup values go to the module only and are never stored, logged, audited or echoed (the audit keeps field names;
values at most 4 KiB, keys must be the manifest's). A setup answer passes only the module's flags, an `error` code, a
`step` the manifest declares and a usable sealing `key` (else 502); every text the browser shows comes from the
manifest. The alerts' Telegram bot token is kept in `hub_settings` (Mongo,
like the rest of the hub's state), sealed with `settings.key` (see Keys; a plain token that an earlier hub stored is
sealed at the first start), and is never logged, audited (`alerts.telegram` keeps the key names) or answered:
`GET /api/admin/alerts/telegram` says `token_set` only, and changing it needs step-up. The token sits in the Bot API's
URL, and Go's `*url.Error` quotes that URL, so the Telegram client cuts the token out of every error before it is
logged or answered (`alerts.TestTelegramErrorsHideTheToken`). Module secrets go to the deployer only (names per CONTRACT.md;
`HUB_KEK` and `HUB_DB_URL` are refused). Invite URLs carry the token in the fragment and are never logged. A module's
setup `error` passes only as a short code and a status `detail` is cut to 200 bytes. Deployer refusals pass on the
deployer's message (it never holds a secret value); 5xx and transport errors become 502 `upstream`. `GET
/api/admin/modules` shows secret names only.

### Sealed setup fields

A setup field of `type: sealed` (CONTRACT.md, "Sealed fields") is encrypted in the person's browser with WebCrypto
(RSA-OAEP, SHA-256, RSA 3072) to a key the module publishes in its setup state and holds in memory only. The OAEP
label binds the ciphertext to the module, the account, the person, the field and the key id.

- **What it protects against**: everything between the browser and the module that is not the module. The tunnel
  and any CDN or proxy in front of the hub, the hub's request and error logs, its database and audit, its backups,
  and an operator who reads them, see only ciphertext. The hub refuses (400 `invalid`) any value of a sealed field
  that is neither `""` nor of the sealed form (`sealed.Valid`) before the module, the store or the audit sees it, so
  a plaintext cannot pass by mistake (an old web app, a script, a typo in a client). A sealed value replayed for
  another module, account, person or field, or after the module dropped its key, does not open.
- **What it does not protect against**: whoever serves the web app's code. The browser runs the JavaScript the hub
  serves, so an attacker who controls the hub's static files (or the hub's host, or the tunnel's edge, where TLS ends
  and could rewrite the app) can ship code that reads the value before it is sealed, or can swap the module's key in
  the setup answer for their own. Sealing narrows the exposure from every log and store on the path to that one
  supply point, which the CSP, the embedded hashed assets and the deploy process guard; it is not end-to-end
  encryption against the hub's operator. Nor does it protect against the module itself, which opens the value by
  design, or against the person's own device.
- The module's key lives in memory only, so a restart or a key change makes earlier ciphertext useless (the module
  answers `key_expired` and the browser seals again); nothing sealed is kept anywhere to be opened later.
- `e2e.TestEndToEndPersonSetup` seals a unique marker and checks that it reaches the module and appears in no log
  line, no document of the hub's database (the audit included) and no answer; `sealed.TestWebCryptoVector` opens a
  value WebCrypto sealed.
- A field of a module form with `seal: device` is sealed to the person's phone instead, and nobody but that phone
  opens it: see the next section.

### Confirmations, device keys and re-sealing

A module asks a person to approve something on their iPhone; the phone signs the decision with a Secure Enclave key,
and may open a bundle that only it can open, to seal its values again for a receiver of the module's or to show them
on its own screen (CONTRACT.md "Confirmations", PUSH.md "Device keys" and "Confirmations", package
`pkg/contract/confirm`). The keys: per device entry, a signing key and a key agreement key, both P-256 in the Secure
Enclave with `biometryCurrentSet` (Face ID of the faces enrolled when they were made, no passcode fallback), and a
bundle key, P-256 in the Secure Enclave without biometry, which signs every bundle the phone seals and is never
registered with the hub; a receiver's long-term identity key and its short-lived keys, one per use. Encryption is HPKE (DHKEM P-256,
HKDF-SHA256, AES-256-GCM); every signed or bound message is a length-prefixed tuple whose first field names its format,
so no message of one kind reads as another.

**What each part sees.**

| Part | Sees | Cannot |
|---|---|---|
| The module | its own items; each result: the decision, the device's public signing key, the signature, the envelope and a minted bundle as ciphertext; the bundles as ciphertext, with the text fields of each submission in the clear | open a bundle or an envelope; make a bundle the phone accepts; learn devices or tokens; make a device's signature |
| The hub, its database, backups, logs and operator | the items (title, lines, code, expected values, context, receiver ids, names and keys, bundles as ciphertext); the devices' public keys; the answers (signatures, envelopes as ciphertext) | open a bundle or an envelope (it holds no private key of either); make a bundle the phone accepts (it holds the public agree keys, never the bundle key); make a signature that verifies against a device key the module or the receiver pinned; swap the key of a receiver a phone has pinned |
| The push relay, Cloudflare, Apple (Google's FCM for an Android phone) | a sealed push with the id, the title and the code inside | anything inside it |
| The phone, after Face ID | the whole confirmation; the opened values for the moment of the re-seal, the seconds of `show`, or while a form it prefilled is open (best effort) | bundles sealed to another device |
| The receiver | the envelope sealed to its short-lived key: the approved values, the bound text fields, the context | values of another request, another module or another person |
| The assistant | the code and what the module tells it | the values: they never pass through it |

**Threats.**

- **A lying module** writes any title and lines, but the sheet names it by the hub's label of the module: its display
  name, which the module chooses (the hub cleans it of control, format and line-break characters), and its id, which it
  does not and which comes last (`Vault · vault`). A module can therefore call itself "Vault", but the sheet then reads
  "Vault · evil": it cannot pose as another module to anyone who reads the id. That the action is what the text says
  rests on the module, as for any of its tools. It
  cannot pair one submission's secret with another's text (a password with another site): a bundle holds one
  submission's values with its text fields bound in, `expect` makes the phone check the bound values the sheet shows,
  and the receiver gets the bound values from the envelope, not from the module. It cannot hand the phone values of
  its own: the phone opens only bundles its own bundle key signed. It can ask to send a bundle to a
  receiver it controls: a receiver id the phone has not seen asks the person to trust it, with its fingerprint to
  compare with what the real receiver shows, and a known id with another identity key is refused. So it gets values
  only if the person trusts a receiver they did not set up. It cannot reach another module's bundles, or another
  person's or account's: the phone opens a bundle with the module, account, person and form the hub names, which the
  HPKE info binds. It cannot flood: 5 open confirmations per person and module, 6 in 10 minutes, no re-push, only the
  first 3 of an hour break through Focus, and the person can mute a module's confirmation pushes (the confirmation
  then waits in the app's list). Its confirmations live within the hub's clock: a `created_at` or `expires_at`
  further ahead than the contract allows is refused, so none stays open for months.
- **A lying hub** (its operator, a compromised host or tunnel edge) can change what the sheet shows, drop or delay a
  confirmation, and decide a `requires: any` one itself (a passkey approval is the hub's word): modules use
  `requires: device` for anything that matters. A changed text changes the request hash, which a module that checks
  the answer (`confirm.VerifyAnswer`) refuses. It can register a signing key of its own for the person's device entry,
  so that its own signatures pass the hub's check: a module that pins `device_pub` per person sees a new key, a
  receiver that pinned the phone's key refuses envelopes signed by another, and the person sees new fingerprints among
  their devices. It never gets the values of a bundle the phone sealed: the app seals to its own key, never to one it
  was sent, and only that phone's Secure Enclave opens it, after Face ID. It holds every phone's public agree key, so
  it can seal a bundle of its own to a phone, but it cannot sign one: the bundle key never leaves the phone, and the
  phone refuses any bundle its bundle key did not sign before Face ID and before anything opens (`failed`/`open`, the
  person is warned). So it cannot make the phone re-seal or show values it chose (e.g. to log the agent into an
  account of the attacker's). It knows the receiver's public short-lived key, so it can seal an envelope of its own:
  the envelope's signature by the device key, which the receiver pins, refuses it. What it still can do:
  - offer a receiver id the phone has not seen, with a key of its own, at any time and not only at first use (a pinned
    id's key it cannot swap): the trust step, where the person compares the fingerprint with the one the receiver
    itself shows, is the only barrier, and it looks like a re-pair (the step lists the receivers the phone already
    trusts for the module and warns loudest when one has the same name);
  - swap two authentic bundles of the same person and form between the records a module keeps (a module puts what
    tells its records apart, not only the site, into `expect`);
  - while the person fills a form, serve it with its device seal weakened, so that the app sends the typed value in the
    clear or sealed to a key the hub chose. The app remembers a form's device-sealed fields per hub, module and form
    the first time it shows them and refuses a later read that weakens one, sending nothing; so this works only on the
    first read of that form on this phone (a new phone, or after signing out of the hub). Device sealing protects
    stored bundles and resists a passive hub.
- **Pairing a receiver** (a trust confirmation, CONTRACT.md "Pairing a receiver") moves the trust step to the pairing:
  the person scans or types the receiver's fingerprint into a form field marked `pins: receiver`, and the phone that
  sent it checks the identity key of the module's next trust confirmation against that value, so the person compares
  nothing by eye. The phone approves a trust confirmation **only on a machine match** with a code the person entered on
  it: one kept from this phone's form (for 10 minutes), or, when nothing is kept (a form sent from the web or another
  phone, a later moment, a form served without `pins`), one scanned or typed on the confirmation sheet itself. A kept
  code that does not match gives "This is not the code you entered" with only Deny. There is no by-eye fallback, and a
  `pins` field starts empty on the phone whatever the form carries: the hub drops a module's prefill of it (logged
  once per module, form and field) and the app ignores one, so no code the serving side chose is ever "the code you
  entered". The kept value is a public fingerprint, stored on the phone only (not in the Keychain) and never sent
  anywhere. The app also remembers per hub, module and form that a form had `pins`, and refuses a later read without
  it.
  What a lying hub (or module, or edge) can **no longer** do: make the phone pin a receiver key the person did not scan
  or type, by serving the form without `pins`, failing the form's POST, prefilling the code, or sending the
  confirmation at another time. So it cannot put its own key where the Mac's is and relay the person's approved
  values through itself. What it **still can** do: the Mac pins the device key the hub hands it (`device_pub` in
  `approved`, the key of the "approving phone"), and the phone's check says nothing about that key. A hub that lies
  during the pairing, and answers the module's trust confirmation with a decision signed by a device key it registered
  for the person, makes the Mac pin the hub's key. From then on the hub can fill accounts it controls into any target
  an agent binds on that Mac, with no phone prompt, and the real phone's later envelopes are refused by that Mac
  ("pair again"), visibly only when the hub lets a real approval through. No value of the person's is exposed by this;
  the sealed values still go only to the key the phone pinned. Where the receiver shows the fingerprint of the phone
  key it pinned, the person can compare it once with the app's device list. A stolen web session binding a pending
  pairing of its own, or a lying module without the hub, gets no key pinned: the phone approves only on a code the
  person entered. The hub sends a trust confirmation only to phones that registered `confirm_features: ["trust"]`, so
  an app too old to pin a receiver never approves one blind; a hub that ignored this would only cause such an app's
  signature to fail (it hashes the item without the trust).
  With Face ID started by itself (CONTRACT.md "A confirmation in place", R8), a **first** pairing has no tap left after
  the scan: the scan of the code in that very sheet, the sheet's own sentence with the receiver's name and what pairing
  grants, and Face ID are the consent. A QR code that a stranger shows ("scan this to re-pair") therefore pairs a
  stranger's receiver for the person who scans it and passes Face ID; the name shown is the defence. The compact view
  shows the module by its name alone (no « · id»), as R1 and R5 make the item that of the module whose own tab opened
  the sheet; the standard sheet, opened from a push or over another tab, keeps the full label.
- **A confirmation opened by an answer** (CONTRACT.md "A confirmation in place"). A lying hub or module can name any
  confirmation in an answer, or time one to arrive while a sheet waits. The hub passes `confirm` only to the app's
  session and only for an item of that module and person it took after the request started; an honest hub then never
  names an older one (an assistant's pending request). Against a lying hub that is no check, so the phone opens it
  only under R1–R9: the answering module's own, the session's person, a capability of this device, fresh against what
  was pending before the tap; inside a form's sheet only the pairing that matches the code this sheet sent; anything
  else as the standard sheet with its code, or as a banner; no other banner suppressed.
- **The sealed prefill** (CONTRACT.md "Sealed prefill"). A module offers a stored bundle with an edit form; the hub
  checks its shape and passes it to the app's session only; the phone verifies its own signature before Face ID, opens
  it after one Face ID (the agree key only, for one opening), and fills only when every text field the form prefills
  is byte-equal to the text the bundle binds. So neither the hub nor the module can show a stored secret next to a
  text it was not sealed with, nor have it re-sealed with another site unless the person types that site. A form whose
  field keys are not unique and of the key form is not drawn and takes no prefill, and no other field's value is ever
  sent under a device-sealed field's key, so a lying hub cannot add a plain field under the password's key to have the
  opened (or typed) password sent in the clear. Masking is the phone's: a field it ever drew masked stays masked,
  whatever a later form says, so a form served with a password turned into a plain field shows dots. The opened values
  are covered at once when the app goes inactive or to the background and while the screen is captured (one already
  running included); after the background a gate holds the cover until a biometrics-only check passes (never the
  passcode), and nothing else lifts it meanwhile. They are wiped on a device lock the app sees, after 60 s in the
  background while it runs, on the return after 60 s or after an unlock the system told the app about
  (`protectedDataDidBecomeAvailable`; a quick lock and unlock it is not told about falls to the biometric gate, which
  still holds the cover), and on every dismissal of the sheet. What stays
  open:
  - a rollback to an older authentic bundle of the same row, and a swap of two rows whose bound text is equal
    (the module avoids the second by offering no bundle where two rows look alike): integrity of the person's own
    data on their own screen, no secret moved to another site;
  - a field the phone draws in the clear (a username), once the person taps into it, is readable by a third-party
    keyboard with full access, as a typed one is today; secure fields keep custom keyboards out. The same holds for an
    opened password once the person taps its eye: the field becomes a plain input, so a full-access keyboard (on
    focus), VoiceOver and the clipboard can then read it. A module's refusal never focuses such a field by itself;
  - masking is trust on first use: the first reads after an install or a sign-in trust the form, so a hub that lies
    from the very first read can keep a field "seen, never masked" (drawn in the clear);
  - the plaintext stays in the memory of a suspended app until it runs again (never on screen: the cover stays), as a
    suspended process runs no timer;
  - for a tab or row action (not a form), the list of what waited before the tap is the app's cached one, up to about
    20 s old. An honest hub's own filter covers that; a lying hub's list is its word anyway, and an older
    confirmation still opens only as the standard sheet with its code;
  - one edit of a site field carries the stored secrets with it (the phone says so under the field; every later use
    still shows the new site);
  - the wipe is best effort (the platform's strings, an input's undo history).
- **Minting** (CONTRACT.md "Minting a bundle"). A mint asks the phone to make values (a new password) and seal them as
  a new bundle of a module form; every such record is still made by the phone after Face ID, with its own keys, so the
  phone later opens it as one of its own, and the rule that the phone opens only bundles its own bundle key signed holds.
  - *A lying module* can mint a record for any site and login: the sheet shows every given value and bound text in
    full ("To save, sealed to this iPhone", first on the sheet with the bound site leading, above the module's own
    title; a zero-width joiner or non-joiner written out). The hub refuses a given value for a field the manifest marks
    as a password (`autocomplete` `current-password` or `new-password`); that check rests on the module's own manifest
    (a module that ships its password field without the token passes it, and a lying hub shows the phone what it
    likes), so the real barrier is that, whatever the item says, the phone shows every given value in clear. The
    generated value goes only into the bundle and to a receiver the phone trusts (the same key and pin checks as a
    login). The harm is clutter. It cannot choose or weaken the value beyond the floor: every candidate is uniformly
    random over the alphabet, `pattern`, `max_consecutive` and the class check only reject (at most 1000 candidates),
    and the length is at least 12 (the site's maximum when it caps lower, never under 8). It cannot get the phone to
    mint twice for one item: a retry sends the same answer.
  - *A lying hub* can swap the returned bundle for another authentic bundle of the person: the v2 decision signs the
    SHA-256 of the bundle string, and the request hash binds the hub, the module, the account, the person and the form,
    so a module that checks the answer (`confirm.VerifyAnswer`) refuses the swap; the phone binds the same values into
    the bundle itself and refuses it later if anything differs. An honest hub refuses a bundle sealed to another key
    than the approving phone's. It cannot read the bundle (no private key) nor the envelope.
  - *A lying module or hub* cannot pass a stored bundle's values off as a mint's, nor the other way round: the phone
    marks a mint's envelope (`mint`) under its own signature, and only there, while `context` is the module's text. A
    receiver that puts a mint's fresh values where it would never put stored ones (a sign-up form in a tab an agent
    controls) must refuse an envelope whose `context` and mark disagree (CONTRACT.md "Receivers and the envelope");
    without that check the module's `context` alone would send a stored password there, behind a sheet that looks like
    an ordinary login.
  - *An old app* never gets a mint: the hub routes it only to phones that registered `mint`. A lying hub that delivers
    one to an old app gets a plain v1 approval over a hash without the mint, which the honest hub's own check and any
    module's `VerifyAnswer` refuse; nothing is saved or sent.
  - *Residual*: the given values and bound texts (a login, a site) are in clear at the hub, in the item, as a login's
    expected values are.
- **Exports** (CONTRACT.md "Exports"). The hub hands a module's stored bundles to the app's session only (403
  `device_required` for a browser), with the mapping from its own copy of the manifest, after checking each bundle's
  form, shape and key; it never stores, logs, audits or echoes one. The plaintext exists only on the phone that sealed
  the bundles, after one Face ID for exactly the bundles the person ticked (one per ticked id: the app refuses an answer
  that repeats an id; a batch opener bound to those strings, each opened once, within 60 s), and leaves it only
  through the system's export to an app the person picks in the system sheet. No MCP tool and no web page can start
  it. A lying hub or module can withhold, reorder or substitute bundles: only bundles this phone signed open; another
  of the person's own bundles carries its own bound address (so a credential keeps its own site); `expect` catches a
  swap where it matters; a wrong title is the residual. The mapping names three different fields (the hub's
  validation and the app both check), and the app reads the website only from the bundle's bound text, so a sealed
  value never leaves as a username's or a website's field by the mapping's word.
- **A stolen receiver identity key** lets the thief sign short-lived keys for that receiver id. It gets values only if
  the module also puts its key into a confirmation and the person approves it; each use is a confirmation on the phone.
  The module's own defences decide the rest (a tripwire on two keys for one receiver, revoking it); the person forgets
  the receiver on the phone and the module pairs it again under a new id.
- **Replay.** A decision signs the request hash (the item id, its times, the bundle, the expected values, the
  receiver's short-lived key and its nonce, the context), the device key and the time; the hub takes one answer per
  confirmation, before it expires, and a module acts once per item id. An envelope is bound to the hub, the module,
  the receiver id, its short-lived key and the confirmation id, and a receiver uses each short-lived key once and
  checks the context. A bundle replayed for another module, account, person or form does not open, and a device's keys
  are bound by their proof to the hub and the device id.
- **Approval fatigue.** The code is shown in the chat and on the phone, so a request the person did not make stands
  out; nothing approves several at once; denying is one tap, without Face ID; the limits above; the trust step is
  separate and rare; a confirmation expires within 15 minutes (a module may ask less). A person who approves without
  reading still approves what the module wrote.
- **`show`** puts values on the phone's screen for at most 30 seconds, behind the app's privacy screen in the app
  switcher; whoever looks at the screen then sees them. Nothing leaves the phone.
- **A lost or stolen phone.** The keys need Face ID of the enrolled faces, so the passcode alone does not use them, and
  enrolling new faces makes them unusable rather than open. Deleting the phone's passkey on the web drops its devices
  within a minute, and their keys with them (PUSH.md, "Lifecycle"): its open confirmations end `no_devices`, and the
  bundles sealed to it can never be opened again, by anyone; the person fills the forms again on the new phone.
- **A stolen device secret** (the credential of a device's own token updates) cannot set or replace the device's keys:
  only the app's session does, and every change is audited (`device.keys`) and shows as new fingerprints. Nor does it
  answer a confirmation: that needs the device's capability, which only the sealed push and the device's own app
  session hand out (not a browser session, and not another app session of the person that signed in with another
  passkey), and a signature by the registered key. For the same reason another app session of the person, such as a
  phone never signed out, cannot replace a device entry's keys or take its passkey over without a fresh passkey
  step-up. An unsigned denial or failure from a device is a hint to the module, not evidence.
- **An Android phone's keys** (PUSH.md, "Android"; only on a hub whose `FH_APP_BUNDLES` names an Android app) are
  taken as an iPhone's, by the same proof, and the hub can no more tell where their private parts live than it can for
  an iPhone's Secure Enclave: it verifies no Android Key Attestation chain. That the signing key needs a strong
  biometric for every use, is invalidated by a new enrolment and never leaves the Keystore rests on the Android app, as
  the same for an iPhone rests on the iPhone app. A hub that names an Android app trusts that app's publisher with its
  people's confirmations, mints, exports and device-sealed forms as it trusts the iPhone app's; one that names none
  takes no Android device. Taking the name out stops the device keys only: the keys of the Android phones already
  registered leave every form and every decision made with device keys at once, and an open confirmation's devices at
  its next round, within a minute (their entries stay until deleted). The Android app's passkey and session stay, and
  a capability it already took still reads that open confirmation until it ends; to cut a phone off, delete its
  passkey. Never set `FH_APP_ATTEST_APP_IDS=none` to let an Android app in: it switches App Attest off for the iPhone
  app too; the Android app's own way through app connect is `FH_APP_ANDROID_CERT_DIGESTS` ("App connect" below).
- **A person left out of the module** ("Module access per person" below) decides nothing more of it, even with a
  capability their phone already holds. Every round of a confirmation (and of an alert or a call) checks that the
  owner has not left the person out of the module (`core.ModuleRegistry.Allowed`) and ends it `refused`/`no_access`
  otherwise; every decision checks it too, on the phone's routes (`GET` and answer, keyed by the capability: the item's
  person) and on the web's (the viewer): a refusal is the route's 404, decides nothing and makes the item due, so its
  next round ends it. It is the person check alone that closes these routes: a module switched off for the whole
  family keeps its open calls and confirmations answerable, and their rounds end them as before. A change of access makes every open
  item of the people without access due at once (`AccessLost`), so a pending confirmation ends and a ringing call
  stops (its `GET` reads `missed`) without waiting for the minute's look. A decision taken in the moment between the
  check and the store's write still counts, as one taken just before the change would.
- **What the hub keeps.** A confirmation's item (texts, bundle, mint, receiver) until it ends; the decision's envelope
  and minted bundle until the module has taken the result (at most the result's day of retries); the devices' public
  keys. Its logs and audit name ids, states and key ids only: never a text, a code, a key, a signature, a capability,
  an envelope or a bundle.

**Accepted or open.**

- An approval of `requires: any` on the web rests on the session's step-up: a sign-in in the last five minutes counts
  as a fresh passkey (section 1).
- A bundle lives on one phone: lost with it, or with a new Face ID enrolment.
- The bundle key has no biometry, so that saving a form needs no Face ID: whatever runs as the app on the unlocked
  phone can sign a bundle. Such a bundle still opens only on that phone, after Face ID: for a confirmation, or to
  prefill a form of that module the person opened (next to exactly the text it binds).
- Trust on first use protects only as well as the person compares the fingerprint the first time; the same holds for
  a receiver's pin of the phone's signing key: a forged first envelope after pairing is caught only at the next real
  one.
- The hub sees `context`, the expected values, the receivers' names and keys, the text fields of every submission and
  the lengths of bundles and envelopes in steps of 256 bytes: keep personal data out of `context`.
- An Apple Watch cannot confirm; only a phone with device keys can: an iPhone, or an Android phone on a hub that names
  the Android app.
- The platform and the bundle a device registers with are the app's word: any app session of the person can register
  an entry as `ios` or `android`. A device entry holds nothing but its own keys and tokens, so a false platform only
  changes how the entry is named and which rules its fields follow. An entry never changes between Apple and
  Android once registered.

### Delete everything

1. The owner (step-up, `confirm` = the account name) or the superadmin (step-up, another account only).
2. Every module switched on is switched off first.
3. Every module the account has a switch row for (on, off or only configured) gets `DELETE /hub/v1/account`, in
   parallel, on a context the client cannot cancel.
4. Only when all succeed are the hub's rows deleted in one transaction. Otherwise 502 `upstream` with the module,
   the account is kept, `account.delete.fail` is audited, and deleting again retries.
5. **It fails closed for a module the registry lost**: a module removed with `data=keep` stays
   a `*people.ModuleError` (`not_deployed`); the family stays and the others are still asked to erase. The owner
   sees that the superadmin can erase that module's data or deploy it again. `account.delete` is a system entry;
   an owner's own deletion holds no actor name and no IP.

### A person leaves

- **Removed**: the gatekeeper deletes the person with their passkeys, sessions, grants and tokens, and their
  one-time links (since v0.10.0-rc.2: device links and app-connect grants, recovery links made for them and recovery
  links they made for someone else; member and owner invites they made stay and keep working); the hub's
  `People().Delete` queues a `person_erases` row (reason `removed`) in that same transaction, so a removal is never
  lost and never queued without happening.
- **Deleted their own account** (`DELETE /api/me`, MCP Gatekeeper v0.10.0's `people.Options.SelfDelete`; the
  gatekeeper's docs/NATIVE.md, "Deleting your own account"): the web's "Delete my account" on /account and the app's.
  - Who: a member always; an owner while another active owner of the account remains; the last active owner never
    (they delete the whole family instead, "Delete everything" above); the superadmin never (the operator manages that
    person on the server). `GET /api/account` tells the viewer which (`self_delete`: `allowed`, `last_owner`,
    `superadmin`), and the refusals are `409` `last_owner` or `superadmin` before any passkey is asked for.
  - How: a session (the browser's cookie or the app's `Authorization: Session`), the CSRF header, a fresh step-up and
    `{"confirm": "<their own name>"}`; only the viewer goes, the route takes no id. `204`; a browser's session cookie
    is cleared. The transaction locks the other owners first, so two co-owners leaving at once leave one owner.
  - What goes, in that transaction, through the same `People().Delete` as a removal: the person, their passkeys,
    every session (the app's too), their grants with their tokens and codes (every assistant is cut off), their
    one-time links (device links, app-connect grants, recovery links for them or made by them), and the
    hub's rows of them (the cascade: personal setups, tab pins, bundle choice, the notification service's devices and switches, their
    place in every module's list of selected people). The same `person_erases` row (reason `removed`) is queued, so the
    modules that declare `person_delete` get `DELETE /hub/v1/person/{person}` as for a removal and cannot tell the two
    apart; their open notifications end `refused`/`person` at its first round.
  - What stays: the account and everyone else; the family's log, with `account.member.leave` (actor and target the
    person, their name stamped before the delete, detail `role`, the address) and then `person.erase`, for its 400
    days; their ended notifications until the store forgets them (7 days after the hub took them); the data of
    modules without `person_delete` until the account goes; and the member and owner invites they made, which keep
    working until they are used or expire.
- **Disabled or past `access_until`**: the gatekeeper refuses their session, tokens and refreshes at once
  (`Person.Active`); `people.PersonEraser.Sweep` (every minute) queues a row (reason `inactive`). Access given back
  drops the row, so a later end erases again; data erased in between stays erased.
- `PersonEraser` works due rows every 10 s: each module the account has a switch row for (on, off or only
  configured) whose manifest declares `person_delete` gets `DELETE /hub/v1/person/{person}` (`clt hub`, `scp
  delete`, `sub` = the person, `acc` = the account), in parallel. A 2xx marks the module done and it is not asked
  again. A failure, a stopped module or one the registry lost (`not_deployed`, it may still hold the data) leaves the
  row with the next round 30 s later, doubling to at most 1 h, forever; it is logged every round and audited as
  `person.erase.fail` (module, attempt, `cause`) at attempts 1, 2, 4, 8… Once every module answered,
  `person.erase` is audited (reason, modules) and the row is dropped (`removed`) or kept finished (`inactive`).
- Modules without `person_delete` are not called: they keep a removed person's data until the account is deleted.
  Deleting the account drops its rows (the cascade; the modules erased the whole account).
- The queue lives in Mongo and survives restarts; one hub process works it.

### Module access per person

- **The rule.** For each module the family has, the owner picks who may use it: the whole family (the default, and
  what every row written before this existed reads as) or selected people. The owner always has access to every
  module, and no request can leave them out: an owner's id in a list is dropped. A new member gets only the modules
  open to the whole family; the owner adds them to a `selected` module by hand. Whether the module is on for the
  family (`Enabled`) stays a separate switch: `core.ModuleRegistry.Allowed` is the list alone, `May` is both and is
  the check the doors call; `modules.AllowedBy` is the same rule on a row already read. A person of another account
  than the row's is never allowed.
- **The record.** Two fields of the `account_modules` row of (account, module): `access_selected` (true for selected)
  and `access_people` (person ids, sorted, never an owner, only people of the account, at most 100). Both are omitted
  for the whole family, so an old row reads as the whole family and nothing migrates. Every writer of the row (the
  switch, the setup flag, `Touch`, the change of access) reads, changes and writes the whole row inside a store
  transaction, so a concurrent write is never undone: Mongo's write conflict makes the losing transaction re-run on the
  new row, which carries the list (a writer outside one could put the old access back). Removing a person pulls
  them from every list in the delete's transaction (the cascade, `$pull`); deleting the account deletes its rows;
  removing a module with its data deletes the rows, and a `data=keep` removal keeps them, so a redeploy finds the
  lists as they were.
- **The route.** `PUT /api/account/modules/{id}/access` with `{"mode": "all"}` or
  `{"mode": "selected", "people": ["per_…"]}`: owner (a member gets 403 `forbidden` before step-up), step-up, the CSRF
  checks and the per-person write limits of every `/api/account` write. 200 is the access as stored, `{"mode": "all"}`
  or `{"mode": "selected", "people": [...]}` (the owner's id and duplicates dropped, sorted, an array even when
  empty: the owner alone). 400 `invalid`: another mode, `people` sent with `all`, `selected` with `people` missing or
  `null` (the owner alone is `"people": []`, so a truncated request never leaves the whole family out), an id that is
  not a person of the family (the answer does not echo it), more than 100 ids. 404 `not_found`: a module the family
  cannot see, the same answer as every module route, with no row or audit entry left behind. It works while the
  module is switched off, so the owner can prepare the list before switching it on. `GET /api/account` names each
  module's `access` the same way for the owner only; a member's modules carry no `access` key, so a member learns
  nothing of who else has what.
- **What a change does**, in one store transaction: it writes the row (an off row when the family has none and the
  change selects people; the whole family on a module the family has no row of writes no row, as the absent row
  already reads so and a row would put the module in the family's erase set), then,
  for **every** person of the family without access after the change (not only the newly left out, so leftovers are
  swept too), revokes their live grants of that module with the grants' tokens, of every client (assistants and the
  native apps), and deletes their pin of the module's tab; then it audits `module.access` in the family's log (target
  the module, `detail` `mode`, `people` the count of the list and `revoked` the count of grants revoked, with the
  actor's name). A failure anywhere leaves all of it as it was. After the commit the notification service hears who
  lost the module (`core.AccessWatcher`) and ends their open alerts, calls and confirmations of it
  (`refused`/`no_access`), in the background, so the owner's request never waits for it ("Confirmations, device keys
  and re-sealing" above). A consent approved in the same moment can still make a grant after the sweep; the next
  change of access sweeps it.
- **What it leaves alone.** Nothing is erased and no module is asked anything: the person's data in the module, their
  personal setup and their notification switches stay. Ticking them again, or opening the module to the whole family,
  only lets them in: nothing comes back by itself, they pin the tab again and reconnect their assistant. Switching a
  module off for the family stays as before and keeps the connections.
- **The account's doors.** A person left out is answered as for a module that does not exist, checked before
  anything else that could tell them more: `GET /api/account` lists no card of the module to them; the icons
  (`/api/account/icons`, `/icons/{id}`) skip it and answer 404; `GET .../status` is 404 with no call to the module;
  the setup routes are those of a module hidden from the family ("Who may do what"); the tab, its actions and its
  forms are 404 before `module_off`, before a body is read and before the module is asked; `GET /api/me/tabs` does not
  list it and `PUT /api/me/tabs/{module}` is 404. The one thing they keep (as for a hidden module) is a personal
  module they are still signed in to: `GET /api/account`'s `leaving` lists it with `hidden: true`, its icon shows on
  that card, and they may read their own setup and sign out, so a disconnect stays possible. The superadmin sees
  every icon, as before.
- **What stays out.** The check covers every door where the hub knows the person; these do not pass through one:
  - **The public sub-path** (`/api/{id}/public/*`, "The app API and its public sub-path" in section 3) names nobody,
    by design, so the hub cannot ask who calls. Whatever a module serves there it authorizes itself, with its own
    capabilities.
  - **A capability the module handed out** before the change (a token of its public sub-path, a receiver pairing, a
    capability link in a tab row) keeps working until the module drops it. The hub ends its own items (alerts, calls,
    confirmations, `refused`/`no_access`); the module learns of the change only from such a result, if it sends that
    person anything, and should then drop what it gave them (CONTRACT.md "Notifications" and "App API").
  - **Pushes already shown on a phone** stay there.
  - **The iPhone app's cached tab documents** of the module stay on the device until its next account read
    (`GET /api/account`), which prunes them; until then the app may show the last copy at launch.
  - **An open answer** (an event stream or any other) runs on for up to one access re-check (`AccessRecheck`, a
    minute) after the change, then it is cut (section 3).
  - **Module data about other people.** Access is about who uses a module, not whose data it keeps: the person's
    data stays in the module, and people who still use it may see what the module keeps about them.
  - **The consent race.** A consent approved in the same moment as the change can leave a live grant after the sweep.
    It is useless while the person is left out (the token endpoint refuses its code and refresh, every MCP and app
    call is refused) and the next change of access of the module sweeps it; only if the owner lets the person in
    again before that does it work again.

### Modules

- The registry is the deployer's view; the hub adds visibility and per-account switches (`Enabled` needs both).
- Removing a module revokes its grants once the deployer accepted the job; one that vanishes from the deployer's list
  is dropped at the next sync with its grants revoked (`module.vanished`).
- **A wipe drops the switch rows (and the `person_setups` records) only when it succeeded**: the
  job's watcher deletes the rows on `succeeded` (`module.remove.done`) and keeps them on `failed`
  (`module.remove.fail`), so families can still reach the module that holds their data. It survives a restart
  (`resumeWipes` reads the system audit back 30 days) and fails closed: an unknown job, a timeout or a failed row
  deletion leaves the rows.
- **Updates keep consent**: a person's consent covers the module, not a list of tools, and the admin who installs
  modules on their own hub vets every update (the plan and the deploy show the manifest and the new commit). A sync
  that stores a new version, with new write tools, a read tool turned write or anything else, revokes no grant
  (`TestSyncUpdateKeepsGrants`, `TestSyncIconChangeKeepsGrants`). When the version has write tools the previous one
  did not have as write tools (new ones, or read tools turned write), the sync appends one informational system entry,
  `module.tools.added`, with the module as target and the tool names only (sorted, comma-joined) as detail, so the
  admin log shows the gain. It is written after the version is stored and, like the other system entries of the sync,
  a failed append only logs a warning and never fails the sync. A first install, read-only additions and an unchanged
  tool set write none. Tools the assistant already knows keep working; new ones show when the person refreshes the tool
  list. Only the module going away
  revokes its grants: a removal (data kept or wiped) and a module the deployer forgot (above). Both also take it out
  of every person's bundle choice (`BundleStore.DeleteModule`), so a module deployed again under the same id, which
  may be other code, is in nobody's bundle until they tick it again (with a step-up); it comes back unticked and
  "new" (`TestRemovalPullsTheModuleFromEveryBundle`). A stop, a switch-off or a person left out keep the tick: the
  module comes back with the same code. Old `module.consent.reset` entries (written
  by hubs before this rule) stay readable in the log.
- **Module icons** (CONTRACT.md "Icon"). The deployer keeps a module's `icon.png` only when `contract.ValidateIcon`
  passes (a PNG decoded in full, square, 64 to 512 px, at most 128 KiB, the header's size checked before the pixels
  are decoded) and passes it to the hub in the version's manifest (`Manifest.Icon`, never read from the YAML). Any
  signed-in person gets `GET /api/account/icons`, `{"<module id>": "<hash>"}` (the first 8 bytes of the icon's
  sha256, in hex), for the modules visible to their family, and the superadmin for every installed module, whose
  tiles the admin pages show; `GET /api/account/icons/{id}` is the PNG under the same rule, and the same 404 for a
  module that is hidden, unknown or has no icon. The hub checks the bytes again before it lists or serves them (the
  result is kept per hash) and serves them as `image/png` with `nosniff` and no other type, so a module cannot get
  markup or a script rendered from the hub's origin. `?v=<hash>` equal to the current hash makes the answer
  `private, max-age=31536000, immutable`; any other is `no-store`, like the rest of the account API.
- **Families see when the code holding their data changes**: a new commit, repo or path, or a
  return after vanishing, appends an account entry `module.deploy` to every account with a switch row, with no actor
  and no address; the owner reads it, a member's view leaves it out. It names the release tag too.
- **The release check** (`GET /api/admin/modules/{id}/release`) is the superadmin's, without step-up: it
  returns the module's versions and commits, never a family's data, and the hub never calls GitHub itself (the
  deployer reads the repo with its token). A refresh reads the repo again unless the last read is seconds old.
- **Kept data.** `DELETE /api/admin/modules/{id}?data=wipe` for an id the registry lacks needs step-up and the typed
  body `{"confirm": "<id>"}`; it wipes the module's data of every family (a per-family erase without the module's
  code is not possible). `GET /api/admin/modules/kept` lists such ids with counts only. A 404 from the deployer is
  read as "nothing kept" only because the deployer answers 404 to a wipe solely then: ship the hub side with
  or after it.

- **Module tabs** (CONTRACT.md "Tabs"). A module with `tab` in its manifest gets two routes under the account API:
  `GET /api/account/modules/{id}/tab?lang=<tag>` and `POST /api/account/modules/{id}/tab/action?lang=<tag>`
  (`{"section","row","action"}`).
  - *Who.* Any signed-in person of an account the module is visible to and switched on for, whom the owner did not
    leave out of it: a module that does not exist, is hidden from the account or has no tab is the same 404, and so is
    one the person is left out of, checked before the switch, before a body is read and before the module is asked
    (left out and switched off at once is that 404, not `module_off`); one switched off is 403 `module_off`. The
    account and the person are the session's; no parameter names either. The POST runs the CSRF checks of the account
    API (the `X-Family-Hub` header, the same-origin checks), needs `application/json`, and takes from the person's
    write limits like every write under `/api/account`; the action id must match `^[A-Za-z0-9._:-]{1,128}$`, and the
    section and the row both match it (an action of a row) or are both empty (an action of the whole document). The GET
    has a limit of its own, per person: 60 a minute with a burst of 20, then 429 `rate_limited` with `Retry-After`
    (the module is not asked); the apps' timer is at least 15 s, so a person using the app never meets it.
  - *The call.* `clt=hub`, scope `tab`, with the viewer's `acc`, `sub`, `name` and `role`; the module is told the
    language in `Accept-Language`, only when it is a BCP 47 shaped tag of at most 35 characters (else `en`), so a
    query parameter cannot put anything else in a header. 10 s; the answer is read up to 256 KiB; a 4xx without a
    usable message, a 401 and anything else but the 200 are a 502 `upstream`.
  - *What comes back is data.* Every answer goes through `contract.ParseTabDocument` or `ParseTabActionResult`
    before it reaches a browser or the app: the version, the counts, the ids, the lengths in characters, the tones and
    styles, https-only URLs without credentials whose host is ASCII (an internationalized name must come as punycode,
    so a look-alike host is never shown as Unicode), emoji without ASCII or bidirectional controls, and the control
    (Cc) and format (Cf: bidirectional controls, invisible operators, soft hyphens, tags, the BOM) characters other
    than a line break removed from every text. The two joiners stay (ZWJ U+200D, ZWNJ U+200C): they join emoji
    sequences and Persian and Indic letters, and reorder or hide nothing. A module's text is plain text: the hub never
    renders module markup, and the web and the app draw it with
    their own components (as text, never as HTML). A refusal of an action is shown as the module's sentence (cleaned
    and cut to 200 characters) in a `422 action_refused`; a document that breaks a rule is a 502, and the log names
    the rule and the module, never the content or the sentence. The label and the icon of the tab come from the
    manifest, never from an answer.
    Every document's actions name only forms the manifest declares (`contract.CheckTabForms`), or it is a 502 too.
  - *Revisions and batch pages* (CONTRACT.md "Revisions", since v1.25.0). The `ETag` of a tab, a page or a form is
    an HMAC-SHA256 (16 bytes, base64url) under a 32-byte key drawn from `crypto/rand` at start, kept in memory only
    and never logged, over the account, the person, the module, the kind of document, its ids, the language and the
    exact bytes sent: a rev never matches for another person or module (so a 304 tells nobody anything about someone
    else's documents), cannot be checked offline against a guess of a document holding a code, and dies with the
    process. `If-None-Match` is compared in constant time. A 304 comes only after every check a 200 passes and after
    the module answered, costs a tab read, and stays `no-store`. `GET …/tab/pages` runs the single route's checks once
    (session, visibility, a tab, per-person access, the switch) and asks the module for each row with the viewer's own
    identity, so a row hidden from the person is `gone` there as on the single route; the ids and revs are checked
    before anything is asked (1–20 rows, no row twice); 4 calls at a time, 12 s for the whole batch. It takes one tab
    read and one token per row of a fan-out bucket per person (100, refilled 300 a minute; both or neither, the read
    given back on a refusal), so a stolen session cannot turn the 60 reads a minute into 20 times as many module
    calls. The page attached to an action's or a form's answer (`page=1`) is read with the same identity after the
    module's 200 and takes no tab read: the write limit bounds it. The log of a failed entry names the module and the
    error, never a page or a rev. A panic in one of a batch's calls is that entry's `internal`, not the end of the hub.
  - *Not audited.* A tab action leaves no audit entry (the module owns what the action means), and nothing about the
    person's tab content is stored by the hub (only the person's pins, next).
  - *Forms* (CONTRACT.md "Forms"). `GET /api/account/modules/{id}/forms/{form}?lang=&section=&row=&action=` and
    `POST /api/account/modules/{id}/forms/{form}?lang=` (`{"values","section","row","action"}`), with the same who,
    the same 404 and 403, and a form the manifest does not declare as one more 404. The GET takes from the person's
    tab reads (one bucket for the tab and its forms); the POST runs the CSRF checks and the write limits, as an action
    does, and takes a body of at most 256 KiB. The ids have the shape of an action's. Before the module is asked, the
    hub checks every value: a key of the form, at most 4 KiB of text, a `sealed` field's value `""` or of the sealed
    form (`sealed.Valid`, so a plaintext of a sealed field never leaves the hub), a `datetime` field's value `""` or
    RFC 3339 with an offset (`contract.ValidDatetime`); a refusal names the key at most, never a value. The call has
    scope `form` (a module takes it on `/hub/v1/forms/*` only, so a token for a tab is never taken by a form, nor the
    reverse; conformance checks both), the viewer's identity, `Accept-Language`, 10 s. The module's state goes through
    `contract.ParseFormState` (prefill only of `text` and `datetime` fields, never of a secret or sealed one) and its
    key through `sealed.CheckKey`; its answer to a POST through `ParseTabActionResult` and `CheckTabForms`; a refusal
    through `ParseFormRefusal` (a sentence cut to 200 characters, a code, a field the form has) to a `422
    form_refused`; anything else is a 502. The form's texts come from the manifest. The hub stores, logs and audits
    none of the values (the e2e test seals a marker and finds it in no log line, no document of the database and no
    answer); a sealed value is sealed under the form's own label (`fh-sealed-form/v1|…`), so a value sealed for a
    setup field, another form or another field does not open. Forms are bound to an action of the tab no more than
    actions are (below): the module checks that the action exists for the person and opens that form. A form with a
    field sealed to the device takes nothing but the app's session (a browser's is 403 `device_required`), never that
    field in `values`, and a `bundle` only of the bundle's shape and size, sealed to the agree key of one of the
    person's own phones (`HoldsAgreeKey`: another person's phone, or a key nobody registered, is 400) and with room
    for the text fields it binds (`confirm.BundleHolds`); the module gets it unchanged, and it is in no log line, no
    document of the database and no answer (`e2e.TestEndToEndDeviceForms`). The hub cannot open a bundle, so whether
    its bound values are the ones in `values` is the phone's check, at the confirmation (`expect`, `failed`/`mismatch`).
    The form's GET gives the app only the ids of those keys, never a key. That is not what keeps others from feeding
    the phone a bundle: the hub itself holds the agree keys. The phone accepts only bundles signed by its own bundle
    key, which nobody else holds; the hub checks the signature's shape only (`confirm.ValidBundle`).
  - *Pins.* `GET /api/me/tabs` and `PUT /api/me/tabs/{module}` `{"pinned": bool}` keep which tabs a person has in their
    tab bar. They are `/api/me` routes like the notification switches: any session of the person (cookie or app header),
    the CSRF checks and the per-person write limits on the `PUT`, a body of at most 2 KiB. The account and the person
    are the session's, so a pin is the person's own and no parameter names another. A module that does not exist, is
    hidden from the account, is switched off, has no tab or is one the person is left out of (`May`) is the same 404,
    so a family learns nothing of the modules of others and a person left out nothing of that module. A pin is a module
    id with the account and the person, nothing else; it is not audited, and the rows go with the person, the account
    or the module's data; leaving a person out of the module deletes theirs.

- **Pushes and calls** (CONTRACT.md "Notifications", PUSH.md). The hub pulls the outbox of every running module that
  declares `notify` and delivers its items to the people's phones and watches through the push relay.
  - *The module's side.* `GET /hub/v1/outbox?wait=25` and `POST /hub/v1/outbox/ack` carry an identity of `clt=hub`,
    scope `outbox`, naming nobody (no `acc`, `sub`, `name`, `role` or `app`; the signer refuses one that does); one
    request at a time per module, the answer read up to 1 MiB and at most 100 items. The intake is bounded per module:
    a token bucket (burst 100, then 60 a minute) of which the hub takes only the allowed prefix of an answer and
    acknowledges only that; no polling while the module has more than 500 items open in the hub; 5 s before the next
    poll after an acknowledgement the module did not take. So a flooding, compromised or broken module fills neither
    the database nor the queue: what the hub does not take stays in the module's own storage. Every item's texts are
    cleaned of control and format characters (bidi overrides, zero-width marks; not ZWJ and ZWNJ), and a URL holding
    one, or `"` or `\`, is invalid. Every item is checked against
    `contract.OutboxItem` before anything else; an item whose id, `acc` or `person` is not of the forms the hub makes is
    acknowledged and dropped with a warning, because no identity could carry its result. Items are kept by
    (module, id) for 7 days (a unique index; a TTL index removes them), so an item written twice is taken once. The
    result goes back with `clt=hub`, scope `notify` and the item's own `acc` and `sub`, retried with backoff for a day,
    5 s each, by a loop of the module's own; the modules take turns in the queue of due items, so one module's flood
    or slowness never holds back another's calls or results.
  - *What the hub checks before it sends* (a module chooses only the person and the text): the kind is declared; the
    module is visible to the account and switched on there; the person is an active member of that account (an item for
    another family's person is refused `person`); the person's own switch; 12 calls and 30 alerts per person per module
    and 600 items per module in 10 minutes. Every later round that sends checks the module, the person and the switch
    again, so a retry stops once the person switched it off or left. At most 10 urgent (time-sensitive, through Focus)
    alerts per person per module an hour; past that they go as ordinary ones. The devices are the hub's to choose: the
    person's own, with `ring` on for a call, with an alert token for an alert.
  - *Devices.* `PUT /api/me/devices/{device}` only from an app session (`Session.Kind` `app`; a browser session gets
    403), with the CSRF header and the per-person write limits of every `/api/me` write; `GET`, `PATCH`, `DELETE` and
    `POST …/test` from any session of the person, each on the person's own devices only (another person's device is
    the same 404). At most 8 devices per person, also under parallel registrations (each device holds one of its
    person's 8 slots under a unique index); an id of another person is 409 `device_taken`. A token another device holds
    replaces that device only when it is the same person's (a reinstall); on another person's device, in any account,
    only that token is cleared and both device ids are logged, so a token someone has seen elsewhere never deletes a
    stranger's device. A device may register only for an environment the relay lists in its `/v1/info` (production
    alone until it says), else 409 `env_unsupported`: a development build cannot make the relay refuse the hub's key.
    The device's `seal_key` is stored sealed with `settings.key` (AES-256-GCM, bound to the
    device id) and never answered; its secret (32 random bytes) is shown once and stored as SHA-256 only. A device
    remembers the passkey of the session that registered it (`core.Session.CredentialID`) and is dropped once that
    passkey is gone or no longer the person's: by a sweep every minute and before every delivery. A session older than
    gatekeeper v0.7.0 names none, and then the check is skipped. **A lost phone** is cut off by deleting its passkey,
    which also ends the person's other sessions (so the app cannot register again) and drops its devices and their
    secrets within a minute; deleting the device alone is not enough while the app has a session. Test pushes: 5 per
    person in 10 minutes.
  - *Public routes* (`/api/notify/public/v1/…`, no session): the call API (`GET calls/{call}?cap=`, `POST …/answer`,
    `…/decline`) and the device's own token update and delete (`Authorization: Device <secret>`, compared in constant
    time). An unknown call, device, wrong capability or wrong secret is the same 404; per client address (IPv6 per /64)
    120 GETs a minute (burst 30) and 30 writes a minute (burst 10), apart from a module's public sub-path. A call
    request with a valid capability is not charged (it costs one indexed read), so an address flood cannot keep a
    ringing device from answering; the table of 4096 addresses evicts the one seen longest ago when full. A capability
    is per device and per call: 32 bytes, an HMAC under `call-cap.key`, so a push sent again carries
    the same one; only its SHA-256 is stored, until the call ends plus an hour. It is in the sealed payload only. The
    first answer or decline decides; a later one is a 204 that changes nothing.
  - *What leaves the hub.* The relay and Apple get the device token, the topic, the times and the payload sealed for
    the device (ChaCha20-Poly1305 with the device's key, bound to the bundle and the device id): never a text, the
    module or the person. Requests to the relay are signed with `push-relay.key`. A relay's `refused` (Apple refuses its
    key itself) stops sending pushes of that environment for 10 minutes; its `env` and `topic` refusals fail that
    device only. An Android phone's pushes (PUSH.md, "Android") are the same sealed payload as an FCM data message:
    the relay that holds the Android app's Firebase service account (`FH_PUSH_RELAY_ANDROID`, else `FH_PUSH_RELAY`'s)
    and Google see what the relay and Apple see of an iPhone's, the FCM token in place of Apple's, and the app's
    applicationId as the topic; Google refusing that account pauses Android pushes alone. The Android relay is another
    operator's (whoever ships the Android app): it learns which hubs push to which Android installs, and can drop or
    delay their pushes, or have an Android phone's entry dropped (FCM's `UNREGISTERED`, as Apple's relay can an
    iPhone's with a refused VoIP token), but cannot open one or make one the app accepts. Its `Retry-After` and its
    pause hold back Android phones only, never an iPhone's or a watch's retry. Hanging, it holds at most half of the
    hub's delivery workers, each for at most 15 s (an Android push that finds that half busy waits for its next round
    without being sent), so the other half keeps delivering iPhones' and watches' pushes, calls included, at 4 items
    at a time instead of 8. Delivery is at least once: every push carries the notification `id` and `t0` inside the
    seal, an apns-id made of the notification and the device, and an alert the notification id as its collapse id (an
    FCM push has neither: an Android phone's carries a hub alert's group, and its quiet, sealed); devices deduplicate
    by `id`.
  - *Data and its end.* The texts of an item are kept until its result, then cleared; the item (ids, times, the
    result) is forgotten after 7 days. A person who is removed, disabled or past their term loses their devices and
    switches, and their open items end `refused`/`person` with their capabilities forgotten (the person's erase, at
    every round); deleting an account deletes all of its notification data in the same transaction; a module the
    registry no longer has loses its items and switches within a minute.
  - *Logs* carry ids, kinds, states and statuses only: never a title, text, URL, token, key, secret or capability.

### Tunnels

`internal/tunnels`, its collection `tunnels` (`internal/store`) and the calls of `internal/deployclient`; the host side
(interfaces, routing, the kill switch, the LAN rules) is the deployer's, §5. Two levels, both off until someone uploads
a profile: the **hub tunnel** (one WireGuard profile, the superadmin's) routes whole shared modules; a **family tunnel**
(one per family, its own home router) routes only work that serves that family alone: the workers (§5, "Workers") of
the modules the family ticked. A family tunnel with nothing ticked is brought up, shown and checkable all the same.

- **Who may do what.** The same routes twice: `/api/admin/tunnel` for the superadmin, `/api/account/tunnel` for the
  family's owner (a member gets `forbidden`): `GET`, `PUT …/profile` and `DELETE` (both with step-up), `PUT …/settings`,
  `PUT …/modules/{id}`, `POST …/check`. `RequireViewer` (with the CSRF checks on writes), then the role, then step-up;
  the write limits of the account and admin API count them. **Opening the home network needs step-up too**, and it opens
  for one module at a time: a `PUT …/modules/{id}` after which that module's route reaches the home network where it did
  not before (its own `lan` turned on while it is on, or turned on with `lan` on) is 403 `step_up_required` without a
  fresh passkey, checked after the module's 404; closing it, and every other switch, needs none. The tunnel's general
  settings hold only the kill switch: a LAN switch for every module would also give the home to each module put through
  the tunnel later, unasked. No route takes an account id but one: a family's tunnel is
  reached only from its own owner's session, and **the superadmin has no read of any family's tunnel** (their own
  family's, like anyone's, through their own `/api/account/tunnel`). Their one write is a removal: the superadmin's
  `GET` lists the families' tunnels the hub leaves out of the desired state (`broken`: the account id and why, nothing
  of the tunnel, below), and `DELETE /api/admin/tunnel/families/{account}` (step-up) removes one of them unread; a
  tunnel that goes, none and an id that is no account's are the same 404. A deployer's refusal counts for the very
  profile it was about: one uploaded since is not removable until a compile judges it. The hub tunnel may route every
  deployed module; a family tunnel only a module the family has on that serves one family at a time
  (`tunnels.EligibleForFamily`: a module that declares workers), and of it only the workers, never its own processes, so
  a shared module goes through the hub tunnel only. A module a tunnel may not route answers 404, as one that does not
  exist. The audit says `tunnel.profile` (with the first 8 characters of the peer's public key), `tunnel.remove`,
  `tunnel.settings` and `tunnel.module` (the names and values of the switches): system entries for the hub tunnel, the
  family's own entries for theirs; never a key or an address. The superadmin's removal of a family's tunnel is two
  entries, with ids and the reason only: `tunnel.remove` in the family's own (`by: superadmin`, `why`) and a system
  entry whose target is the account id.
- **The profile** is read by the hub's own strict parser, never wg-quick: one `[Interface]` (`PrivateKey`, `Address`,
  optional `MTU`, `DNS` and `ListenPort` ignored with a warning) and one `[Peer]` (`PublicKey`, optional
  `PresharedKey`, `Endpoint`, `AllowedIPs` that must hold `0.0.0.0/0`, optional `PersistentKeepalive`). Every other key
  is refused with a problem code and its line: `PostUp`, `PreUp`, `PostDown` and `PreDown` (commands), `Table` and
  `FwMark` (the host's routing), `SaveConfig` and the rest. IPv6 entries are dropped with a warning (once per key,
  however many lines repeat it). One refusal refuses the profile: the answer lists at most 20 refusals, but every one
  counts, listed or not. The profile is then checked as a whole (`Profile.Check`: the keys 32 non-zero bytes in
  canonical base64, one IPv4 /32, an endpoint host and a port from 1 to 65535, the MTU 1280–1500, the keepalive up to
  65535); the store keeps no profile that fails it, and one that fails it when it is opened is left out (below), so
  nothing malformed reaches the facts, Mongo or the deployer. **The address** of every tunnel, the hub's own too, is a
  private one (10/8, 172.16/12, 192.168/16 or 100.64/10, never a cloud's metadata service: 100.100.100.200, which the
  deployer refuses too), outside the module pool and the edge network
  (`TRUSTED_PROXIES`), and no other tunnel's (`conf_address_taken`): the host takes an interface's address for its
  own, before every routing rule, so a public one would take every packet to it (a resolver, Cloudflare's edge, a push
  service) from the whole server, and two tunnels with one address would mix their replies. The host's own networks
  are the deployer's to check (§5): it puts a tunnel whose address the host uses in error, alone. A family's
  `Endpoint` given as an address must be a public one (not 10/8, 100.64/10, 172.16/12, 192.168/16, loopback or
  link-local), so a family cannot make the server send to the networks around it; a name is resolved on the host, and
  its answer is the deployer's to check the same way (§5). A profile is at most 8 KiB; an uploaded file and a scanned QR
  code are the same text.
- **Sealing.** A taken profile is kept in `tunnels` sealed with `settings.key` (AES-256-GCM, bound to the tunnel's id,
  so a sealed profile copied into another tunnel does not open). The private and preshared keys are **write-only**:
  never answered, logged or audited; `GET` shows the public facts only (address, endpoint, peer fingerprint, whether a
  preshared key is set, keepalive, MTU, the upload's warnings). They leave the hub only in the body of the signed
  `PUT /v1/tunnels` to the deployer over its socket. The deployer knows a tunnel as `hub` or `f-<16 hex>`, a hash of
  the family's key, never by an account id. Deleting a family deletes its tunnel (the cascade); a module whose data is
  wiped leaves every tunnel.
- **A tunnel that cannot go is left out, alone.** The desired state is compiled tunnel by tunnel: one whose profile
  does not open (the settings key was lost and made again: `profile_error: unreadable`, with its facts), fails the
  check (`invalid`), was refused by the deployer (`refused`: a 400 that names it; the rest goes again at once without
  it, and it is offered again after 30 minutes or once it changes) or is past 64 (`too_many`) is left out, and every
  other tunnel goes on. Its routes stay in the state, so the deployer holds a kill-switch route (the module does not
  run: it never falls to the server's line because the hub forgot a key) and lets one without a kill switch go direct,
  as for a tunnel that is down. It ends once its profile is uploaded again or removed (a family's also by the
  superadmin, above). A refusal that names no tunnel holds the state back, retried every round; so the hub never
  sends more routes than the deployer takes (4096): past them the newest workers' routes are left out (logged), and
  those workers do not start, since the deployer refuses a worker whose route its state does not hold; and a new
  module row of the hub's tunnel at the cap is refused (409 `too_many_routes`), so it never takes a running worker's
  route.
- **What the deployer says** (its `reason`, a tunnel's or a route's `error`, a check's `error`) reaches the superadmin
  cut to 200 bytes; a family gets fixed texts instead, since the deployer's words may name the server's internals
  (a resolver, an interface, a network of the host). The deployer accepts a state with a tunnel it may not build
  (an address the host or Docker uses, a family's peer with no public address) and puts that tunnel alone in
  `error`, with a machine `code` next to its words (`address_refused`, `endpoint_refused`, `endpoint_unresolved`,
  else `tunnel_error`); the hub takes that code as its `error_code` (sorting the words only for a deployer that says
  no code) and a family gets only the code's text. So a family learns, by trying
  (one upload with step-up at a time), that an address is the server's or another tunnel's (`conf_address_taken`),
  never which network or which family has it.
- **Precedence**, resolved by the hub alone: a route's kill switch is the tunnel's override for the module, else the
  module's manifest default (`tunnel.kill_switch`), else the tunnel's general switch (off by default); its LAN access is
  the module's own row alone, on only when its `lan` is `true` (else the home network is dropped, and with it the home
  router's own public address, §5 "LAN"); no default or general switch opens it. A
  worker's route is resolved once, when it starts (`tunnels.Service.RouteForWorker`): the family's tunnel when the family ticked the
  module, with that tunnel's switches, else the hub tunnel when it holds the module, with the hub tunnel's, else direct.
  It goes to the deployer as a route of the worker's own (source `{"worker": id}`) in the desired state, sent before the
  worker is asked for and again once its record goes (§5, "Workers"). On the host a worker's /32 comes before its
  module's /24, so the family's tunnel beats the hub's for that worker alone and the module's processes stay in the
  hub's.
- **A worker's way out is fixed for its life.** A change that would move a running worker's traffic another way (its
  tunnel or its kill switch) releases the worker instead (reason `route`: the module saves what it must and ends the
  session with that reason), and its route stays in the desired state until it goes; its next worker takes the new way.
  A removal or a new profile of a tunnel (the family's, the hub's, the superadmin's removal of a family's broken one)
  first releases the workers through it and waits until they are gone (their 30 s grace and the forced removal, at most
  45 s), while the old profile still runs, so none of their packets takes another way, and no new worker starts through
  it meanwhile (503). After any other change (a family's tick, a switch, the hub tunnel's rows) the hub releases the
  workers whose way out it resolves otherwise now, and its reconcile does so every 30 s for a change that came another
  way. A tunnel the compile leaves out (its profile does not open, is invalid or refused, or is past the cap) has its
  workers released too. A module's LAN switch alone moves no traffic: the hub stores it in the records of the module's
  workers, released ones too, and sends the desired state at once, and the deployer's daemon puts the route's rules in
  `FAMILY-HUB-TUN` in place within its round (the private destinations change, the interface and the ip rule do not), so
  the workers run on.
- **Alerts.** A route of a tunnel that goes `blocked` (kill switch) or `direct` because the tunnel is down is one
  incident: one alert, and a quiet one ("restored") once the routes have been back for 10 minutes without a break. A
  tunnel down again within those 10 minutes goes on with the same incident: no new alert and no "restored", so a
  flapping line is one alert. Once a "restored" went out, the next incident alerts at once. A tunnel sends at most 6
  alerts a calendar day of Europe/Warsaw, "restored" included; the 6th says that interruptions are frequent and the
  rest of the day is muted, and an incident past them sends nothing, its end neither. A family tunnel's go to the
  family's active owners as a push of the hub's own (docs/PUSH.md, "Hub alerts"), checked again at every delivery
  round: a person who is no longer an active owner of the family then gets nothing. The hub tunnel's go to the
  superadmin's Telegram chat (the admin alerts' settings), with the module ids and the times only. The incident, its
  wait and the day's count are kept in the tunnel's record, so a restart of the hub sends nothing twice and forgets
  nothing; an alert is decided and recorded under the tunnels' write lock but sent without it, so a slow Telegram or
  push holds back no other write. Nothing about a family's tunnel ever reaches the superadmin, but the `broken` list
  above.

Accepted or open:
- A family tunnel's traffic leaves through the family's own home line: what the routed work does is seen as coming
  from that home (the family chose it), and the family's router sees its destinations.
- LAN access on lets the module's routed traffic reach every private address behind the tunnel (the family's home
  network) and the home router's own public address, not only chosen ones; it is opened per module, and the step-up
  above is the guard against a session alone opening it. With LAN off the drop of the peer's address follows its roaming
  only at the daemon's next round (up to 15 s), and it covers the endpoint, not another exit of the home (a relay, a
  second line, a forward upstream), which a route without LAN still reaches as any public address.
- A family's DDNS host name is a public fact kept in clear. The hub checks only an `Endpoint` given as an address; a
  name's answers are checked by the deployer when it resolves it (§5), not by the hub.
- After the settings key is lost every profile must be uploaded again; until one is, its tunnel is left out (its
  kill-switch modules held). The superadmin may remove a family's for it (above), never read it.
- A module removed with its data kept keeps its rows, so a deploy brings it up in its tunnel again; until the hub has
  its manifest again (the next sync, about a minute) its route takes the tunnel's own kill switch.

### Limits on calls into modules and on the views

- Per (account, module): 5 setup writes per 10 minutes, 30 setup or status reads a minute (members together); every
  setup PUT is a write, one with no values included, and the apps' re-reads of a waiting step (every
  `contract.SetupWaitSeconds`, and "Check") are GETs, so they take reads; 429
  `rate_limited` with `Retry-After`. For a person-scoped module the same limits hold per (account, module, person):
  each person's setup is their own, and one person's tries must not lock out the family. Taken after the hub's own checks, right before the module call. Resets on a
  restart.
- Audit: the owner sees every entry of the account with addresses; a member sees only entries where they are actor
  or target (a target-only entry without `ip`). The superadmin's `auth.login.fail` entries are shown without `ip`.
- **The connections are the OAuth grants only**; any other id is an unknown connection (404).

### Accepted or open

- A tab's GET is limited per person (60 a minute, burst 20), but a person can still make a module work at that rate
  by reloading a tab; the module's own limits are its defence, as for the status and the MCP door.
- **Tab actions are not bound to the document the person was shown** (SR1-16). The hub passes `{section, row, action}`
  to the module as the person's own choice, after checking only the shapes of the three ids. A module must authorize
  each action for the person named in the identity (`acc`, `sub`): check that the row and the action exist for that
  person, and that the person may do it, exactly as for a tool call. A module that trusts the ids alone has an IDOR:
  one family's person could name another family's row. The hub could hand out signed action tokens (person, module,
  section, row, action, expiry) and pass only those; it does not yet. CONTRACT.md "Tabs" tells module authors to do
  the check.
- A module removed with `data=keep` and dropped from the registry blocks its families' deletion until the superadmin
  deploys it again (and lets the retry erase there) or wipes it; the data stays on disk meanwhile. By design.
- A wipe job that fails half way marks the module `failed` in the deployer; the rows stay, so a retry still reaches it.
- Between a successful wipe and the watcher's next poll (2 s) a family deleting once gets `not_deployed`; retry works.
  The restart scan trusts the audit log: an operator who deletes audit entries can hide a pending wipe (rows then
  stay, which fails closed).
- `POST /api/admin/modules/plan` waits for the deployer (up to 6 minutes); behind Cloudflare a plan over 100 s is cut
  (524).
- The owner invite of a new account is answered to the superadmin, who could open it and become that
  account's owner with a second passkey. It cannot be silent (the members list and `auth.join` show it), but moving
  that invite to the CLI is the operator's choice.
- Members of an account see its other members' addresses only in entries they are part of; entries naming a member
  only inside `detail` (e.g. `oauth.grant.revoke`) are not shown to that member (accepted).
- Accounts see a deploy after the fact (the audit entry). A step-up bound to one exact deploy plan is not built.
- Display names are free text and not unique.
- **Module access per person stops at the hub's doors** ("What stays out" in "Module access per person"), accepted:
  the public sub-path names nobody; a capability a module handed out (a public sub-path token, a receiver pairing, a
  capability link in a tab row) keeps working until the module drops it, which it learns to do only from a
  `refused`/`no_access` result; pushes already on a phone stay; the iPhone app keeps a left-out module's tab
  documents until its next account read; an open answer runs on for up to one access re-check (a minute); module data
  about other people is not filtered (access is about who uses a module, not whose data it keeps); a consent racing
  the change leaves a grant that is useless while the person is left out and is swept by the next change.

## 5. The deployer: builds, source, jobs, runtime, firewall

`cmd/deployer`, `cmd/fh-tunnel`, `internal/deployer/{api,allow,source,build,check,jobs,runtime,sandbox,tunnel,tunneld}`,
`deploy/firewall`, the hub's `internal/deployclient`.
The deployer holds the Docker socket, so it is root on the host; everything here keeps
what reaches it narrow: who may command it, which code it fetches, how it builds and what a module may do.

| Secret | Where it lives | What it unlocks |
|---|---|---|
| The hub's deploy key `data/hub/keys/deploy.key` | the hub, 0600; the deployer reads only `deploy.pub` | every deployer endpoint |
| The GitHub token `data/deployer/github-token` | the deployer only (root, 0600) | reading the allowlisted private repos |
| Module secrets | the deploy request or `PUT .../secrets`, then files in `/run/secrets` | whatever the module uses them for; never returned by the API |
| A tunnel's private and preshared key | `PUT /v1/tunnels`, then `data/deployer/tunnel/keys/<id>.json` (root, 0600), read by the tunnel daemon | being that end of the tunnel; never returned, logged or kept in the state's record (`tunnels.json`) |
| `state.json`, `jobs/*.json` | the deployer, 0600 | the modules' records and job logs; no secret values |

### Who may command it

- No network listener. The API is HTTP/1.1 on `run/deployer.sock`, mode 0660, optionally a group shared with the hub
  (`FD_SOCKET_GID`). The socket is made in a fresh directory only the deployer can enter, given its mode and group
  there, and renamed into place, so no chmod or chown acts on a path someone turned into a link.
  A live socket at start means another deployer runs; the new one refuses. A plain file is never deleted.
- Every request carries `X-Hub-Deploy`, an EdDSA JWT. Checks in order: signature against `deploy.pub` (only EdDSA),
  `aud` exactly `["deployer"]`, `iat`/`exp` at most 60 s apart and current within 5 s, `jti` present, `htm`, `htu`
  (raw request target) and `bh` (sha256 of the body, constant time); only then is the `jti` recorded. Without a valid
  token every path is 401, unknown ones included. Routing uses the raw path. `deploy.pub` is re-read when its size or
  mtime changes.
- Bodies are strict JSON (1 MiB). The hub can only ask for the operations of its API (`internal/deployapi`): it cannot change the allowlist,
  pass build flags, run arbitrary containers, or read secret values or runtime logs.

### The allowlist and the source

- `data/deployer/allowlist.yaml`, changed only by `deployer allow add|remove|list` on the server and re-read on every
  check. An entry is `host/owner/name@ref,ref` (e.g. `github.com/example/notes-module@main,release`); owner literal,
  `*`/`?` only in the name; a damaged file allows nothing. **A name wildcard without refs is refused**; one
  with refs is accepted with a warning.
- **Commits come from allowed refs**. The old fetch by commit id pulled objects of the whole fork
  network, so code written by anyone could be deployed under a pinned commit. Now a branch or tag request must be an
  allowed ref and a commit must be reachable from one (`git merge-base --is-ancestor` over the allowed tips); the
  fetch-by-id fallback is gone; every git command except the checkout runs with `GIT_NO_LAZY_FETCH=1`.
- **Release tags are names, not grants**; the reachability rule is unchanged. A plan or a deploy may name a
  release tag `vX.Y.Z` that is no allowed ref: the deployer resolves it in its clone of the bound repo (the repo's own
  `refs/tags`, never a fork's), peels it to a commit and then requires that commit to be reachable from an allowed
  ref, exactly as for a commit id, so a tag never brings in code a commit id could not. A deploy names the commit it
  planned and stops if the tag names another one by then, and the manifest's version must be the tag's. Any other
  unlisted tag stays refused. The release check lists the release tags an allowed ref reaches from the same kind of
  clone (blobless, no checkout, no lazy fetches, the size watchdog, 45 s), at most two at once, cached per module for
  a minute; a failure answers `unknown` with git's scrubbed message, and nothing logs a token or a URL with
  credentials (the token travels as a header, the URL has none).
- Repos are parsed strictly (`host/owner/name`, always `https://<repo>.git`); git runs with hooks off, only https
  allowed, no redirects, no submodules, `fsckObjects`, no inherited config or environment but `PATH`, a partial
  clone then a detached checkout of the exact commit, a watchdog that stops it over 200 MB or 20000 files (links and
  directories count as files), and `.git` deleted afterwards. The GitHub token is sent only to `github.com` as an
  environment-passed header, scrubbed from every output.
- **A module id is bound to its repo**: a deploy from another repo is 409 before anything is
  fetched, checked again at the swap; a removal with `data=keep` leaves a tombstone that keeps the binding. The only
  way to move an id to another repo is to remove it with its data first.
- **New deploys build the repo's root**: a plan or a deploy that names a directory is 400, at the hub and
  again at the deployer, so no request picks which part of a repo runs under an id. The directory is no longer part
  of the binding: a module deployed from a directory before (from a subdirectory such as `app`) moves to the root
  of the same repo with its next deploy, and its start, rebuild and rollback keep using the directory its recorded
  versions came from. This widens nothing the repo binding closes: the code still comes from the bound repo, at a commit of an
  allowed ref, and anyone who can push there could change the directory's code as well; the families are told of the
  new code (`module.deploy` with `prev_path`) as for any deploy.
- `start` (also at boot) and `rollback` check the allowlist again; a repo removed from it can no longer start its
  modules (running containers are not stopped; the supervisor still restarts a crashed one). They also check, in a
  blobless clone without checkout (45 s), that an allowed ref still reaches the commit they would run, even when its
  image exists, so dropping a ref from an entry stops its versions from starting or coming back by a rollback. Only a definite answer refuses: when the repo cannot be read, the job logs a warning and the existing
  image starts, so an outage of the git host never keeps the modules down. At most two plans run at once (409
  otherwise).

### The module's files and the Dockerfile checks

- A recorded module path (only versions deployed before the repo-root layout) is plain directory names, every segment a real
  directory (no symlinks); `hub-module.yaml` and
  `Dockerfile` are regular files of at most 64 KiB and 1 MiB. The plan runs `contract.Parse`, `Validate` and
  `ValidateDockerfile`, the build restrictions, and a backstop for ids, ports and names (ids ending in `-db` are
  refused). A deploy repeats them at the exact commit.
- The Dockerfile is parsed as BuildKit parses it and refused for: a `# syntax=` other than `docker/dockerfile:1`;
  `RUN --mount=type=secret|ssh`; `--network=host`; `--security` other than `sandbox`; any `--device`; a variable in
  `--network` or a mount type; **remote `ADD` sources** (`http(s)://`, `git://`, `ssh://`, `git@`, `*.git`) and
  `--keep-git-dir`. The two parsers (`build.CheckDockerfile` and
  `contract.ValidateDockerfile`) are tested against each other; both also refuse an ADD source containing
  `$`, a quote or a backslash (shell and JSON form), closing a variable bypass (a fuzz run of 9.25 million inputs found no
  disagreement). The Dockerfile frontend is pinned by digest (`BUILDKIT_SYNTAX`), so a module cannot pick its own.
- Base images (every `FROM` that is not `scratch` or an earlier stage) are read from the registry, every platform of
  an index, and an image with `ONBUILD` triggers is refused. The deployer reads raw configs itself
  (https only, public addresses only, digests verified, size caps). A `FROM` through a variable is refused.

### Building: a builder of its own

- Module builds run on their own BuildKit, a container `fh-modules` (`moby/buildkit`, pinned by digest) on the
  network `fh-build`, reached by buildx's remote driver, never on the BuildKit inside dockerd. This keeps a
  module build from writing into cache mounts that `docker compose build` of the hub and the deployer later read,
  where planted code could end up in the deployer image (root on the host).
- buildkitd runs with `--oci-worker-net=host` (its own network namespace on `fh-build`), `--cdi-disabled`, no
  insecure entitlements (network.host, security.insecure, devices are never granted). The container itself is
  privileged (accepted: a step that escapes BuildKit is root on the host, as it was inside dockerd),
  with 2 GiB memory without swap, 2 CPUs, 1024 pids for all steps together, no ports or binds, and its state in a
  volume. It is compared with that spec before every build and remade on any drift; the builder never runs without
  its limits.
- `fh-build` is accepted only where the firewall filters it: a bridge without IPv6 whose subnets lie in the module
  pool. BuildKit's own fetches (ADD, git sources, image pulls) therefore leave from a pool address and fall under the
  firewall, and the builder's loopback is its own.
- **Cache mounts**: builds run one at a time, cache mounts are pruned before and after, and cache mount ids are
  namespaced per module and commit. Because a step's layer-cache key leaves out its cache mounts, **a Dockerfile with
  a cache mount is built with `--no-cache`** (a build could otherwise poison a victim's cached step); Dockerfiles
  without cache mounts keep the layer cache.
- The command is fixed and never carries `--secret`, `--ssh`, `--allow`, `--network`, `--build-context`,
  `--add-host`, `--cache-to`, `--output` or `--push`; a build has 15 minutes.
- After the build the image is checked: a numeric non-zero `Config.User`, at most 4 GB, `http.port/tcp` exposed;
  the `family-hub.module` and `family-hub.commit` labels are the deployer's (the `--label` flags override the
  Dockerfile's) and other `family-hub.*`, `com.docker.compose.*` and `com.docker.stack.*` labels are refused (a
  module dressed as the compose service `hub` would otherwise receive `docker compose exec hub ...`); a `VOLUME`
  other than `/data` and `/tmp` is refused. An existing image counts only when its labels name the module and the
  whole commit.

### Jobs, rebuilds and supervision of jobs

- A deploy of the version that runs (the same commit from the same directory) is refused with 409, at the
  request and again under the swap's lock: it would only rebuild and restart the module.
- One job per module at a time (409). A job's log keeps only build and check output (never a container's own) and its
  last 64 KiB, with secret values redacted whole-line (values under 4 characters are not). `state.json` and job
  records are written atomically at 0600; a damaged `state.json` stops the deployer.
- **Rebuilt images pass the sandbox**: a missing image at `start` or `rollback` is rebuilt, checked
  and run through the sandbox, and a failure leaves the module `failed`.
- **Only a checked image takes the module's tag**: a deploy or a rebuild builds under a tag of its own job
  (`fh-mod-<id>:<commit12>-<job id>`), the image checks and the sandbox run on that image, and only then does
  `fh-mod-<id>:<commit12>` move to it. A failed redeploy of the previous commit therefore leaves the image a rollback
  uses as it was, and a failed rebuild leaves no image that a later start could run unchecked. The job's tag is
  removed when it ends.
- On start the runtime is reconciled before anything runs; a failed reconcile is retried and nothing starts until it
  succeeds. On SIGTERM jobs are canceled and modules stopped within 90 s.
- A module that crash-loops is shown `failed` (the jobs runner reads `Runtime.Crashing`: 3 restarts in 10 minutes).

### The runtime profile: what a module gets and nothing else

Every container of a module (main, each process, the sandbox) runs with: the image's numeric non-zero user; a
read-only root and a tmpfs `/tmp` (`rw,noexec,nosuid,size=256m`); `cap_drop: ALL`, `no-new-privileges`, Docker's
default seccomp and AppArmor, a private IPC namespace, no privileged mode, no devices or host namespaces; the
manifest's limits within caps (memory 512m default and 2g cap, CPUs 1/2, PIDs 256/1024); `restart: no`; no published
ports and no Docker socket; and exactly three mounts: `/data` (with `storage.volume`), the module's secrets at
`/run/secrets` read-only, and `/run/hub` read-only, a directory that holds `identity.jwks`. The image's
`HEALTHCHECK` is disabled; the process runs exactly the manifest's argv with the image's `ENTRYPOINT` cleared.
Integration tests read all of it from inside a running module (`/proc/self/status`).

- Every container and network carries `family-hub.module`, `family-hub.commit`, `family-hub.role` and
  `family-hub.stack` (a random id in `data/deployer/runtime.json`). The runtime only removes or reuses what carries
  its own stack id; a network with the right name but not this stack's is an error, never reused. Before a container
  is made the image's module and commit labels must be the spec's.
- **Networks.** `fh-mod-<id>`: a bridge with egress, IPv4 only, holding the module and the hub (the hub joins with
  `GwPriority -1`, never to a database network). `fh-mod-<id>-db`: internal, holding the module and its database as
  `db`. Each is a /24 of `FD_SUBNET_POOL` (10.231.0.0/16), recorded so a move recreates them. A network of this stack
  outside the pool is refused at adoption with instructions. Recreating the hub container drops its
  module networks; the runtime joins it again on Docker's start event and every 10 s. The deployer joins a module's
  network only for the health wait, and has no network listener.
- **Files.** `data/modules/<id>` is root's, 0755, so no process of the module's uid can swap its children for
  symlinks; `data` (the image's user) and `db` (the database's user) below it are 0700. Secrets are
  `data/deployer/secrets/<id>` 0700, files 0400, written by rename, names checked again. A new version running as
  another user is given `/data` through an `os.Root`, so a symlink planted by the old version (which still runs during
  a swap) never leads out. On Linux a deployer that is not root refuses to start anything.
- **The hub's keys reach a module as the deployer's copy**. `data/hub` belongs to the hub's uid, and Docker
  resolves a bind mount's source on the host at every container start, so no module mount has its source there. The
  deployer reads `data/hub/keys/identity.jwks` through an `os.Root` of `data/hub` (nothing outside it), takes only a
  regular file (no symlink, FIFO or directory; the opened file must be the one it checked) of at most 64 KiB that
  parses as a key set with an Ed25519 key, and keeps its copy in `data/deployer/jwks/identity.jwks` (root's, 0444;
  the directory 0755), which every module container mounts read-only as `/run/hub`. The path inside is
  `/run/hub/identity.jwks`. The copy is renamed into place, so a running module sees each set whole, and it
  is refreshed at every module start, deploy and rollback and in every supervisor round (10 s), so a rotation needs
  no restart; a hub file that is refused keeps the last copy and is logged. The sandbox mounts its own signer's set the same way (0444).
- **The KEK.** `HUB_KEK` (32 random bytes) is made once; a missing one next to existing data is an error, never a
  new key (a silent rotation would make the data unreadable). Secret values never reach a log, error or step; a swap
  hands every stored value, the KEK and the database URL to `Log.Redact`.
- **Managed databases.** `mongo:8.0` and `postgres:17-alpine` by digest, on the internal database network only, with
  their own numeric user, read-only root, `cap_drop: ALL`, `no-new-privileges`, 1 GB, 512 PIDs. The administrator's
  password goes only into the database; the module gets its own user (Mongo `hub` with `readWriteAnyDatabase` and
  `dbAdminAnyDatabase`, never users or cluster settings; Postgres role `hub`, `LOGIN CREATEDB`, no superuser).
  The module starts only once its database accepts connections on the database network (the deployer joins it for
  that wait and leaves again): a first start initializes the database on a server that listens on no network address,
  which takes a minute or more on a slow CPU. After 3 minutes, or when the database stops first, the start fails and
  says so. The sandbox's throwaway database is waited for the same way.
- **The sandbox.** A new version runs before the swap on an internal network of its own (no egress), with a fresh
  tmpfs `/data`, a throwaway KEK and signer, a throwaway database and the stored values of its declared secrets,
  never the real KEK or database. Only the conformance report reaches the job log. Everything is removed afterwards.
- **Supervision.** Crashed containers restart with a backoff of 1 s up to 5 minutes; stopped and busy modules are
  left alone; stop gives each container 30 s, the database last. A crashed database restarts first: the module's
  other containers restart only while it accepts connections.

### The firewall

`deploy/firewall/fh-firewall.sh`, run by a one-shot helper container (host network, `NET_ADMIN` and `NET_RAW` only)
from the deployer's image. A failure stops Reconcile and no module starts (fail closed).

- Two chains of its own, `FAMILY-HUB` (first rule of `DOCKER-USER`, FORWARD) and `FAMILY-HUB-INPUT` (first rule of
  `INPUT`), replaced in one `iptables-restore --noflush` transaction. Sources: the module pool, Docker's default
  bridge (where `docker compose build` of the stack runs) and any stack network outside the pool.
- New connections from those sources are dropped to the host itself and, routed, to 10/8, 172.16/12, 192.168/16,
  169.254/16, 168.63.129.16 (Azure's host agent endpoint) and 100.64/10. Open stay: replies (`--ctdir REPLY`
  only, so a connection a module opened while the firewall was gone ends at once), traffic bridged inside one
  network, DNS to the resolvers Docker forwards to and to 168.63.129.16 (an Azure VM's resolver, which build steps on
  the default bridge ask directly), DNS from the default bridge alone to the resolvers its containers get (below), and
  the public internet.
- **The default bridge's resolvers**: where the host's resolver is systemd-resolved's stub (127.0.0.53), Docker gives
  the default bridge the stub's upstream servers, often a private address (a cloud's VPC resolver, 169.254.169.254 on
  Google Cloud, a router at home), while the deployer's own DNS goes through the stub. A one-shot container on the
  default bridge (the deployer's image, user 65534, no capabilities, a read-only root, `cat /etc/resolv.conf`) reads
  them when the firewall is applied first and then at most every 30 minutes, and port 53 to them opens for the default
  bridge's subnets only. Module, sandbox and build networks keep exactly their rules. A probe that fails keeps what the
  last one read and is logged once. Before this the firewall dropped that DNS, and a build of the stack's images hung.
- **It stays applied**: the supervisor re-applies it every 60 s; the helper writes only what is not
  in place and reports `missing`, `changed` or `note`; a rule put in front of a jump is undone; if `iptables -F`
  removed Docker's FORWARD jump the helper hooks `FAMILY-HUB` into FORWARD itself until Docker's returns.
- **A re-apply that fails, fails closed**: the deployer pauses every running main and process container of
  the stack and every container on the build network (Docker freezes their processes: they send nothing, and keep
  their memory, files and networks), and pauses again whatever runs on each failed minute. Databases and sandboxes
  keep running: their networks are internal. Until an apply succeeds the supervisor restarts nothing, no deploy,
  rollback or start begins (409), and running modules show as failed, which the hub's module list and its
  module-down alert see; a module stopped meanwhile is killed at once, since a stop's grace would unpause it. The
  first apply that works, or the deployer's next start, unpauses them. The log says "the firewall is down" and,
  after, "in place again".
- **IPv6**: the default bridge's IPv6 subnets are sources with ip6tables rules (ULA, link-local,
  NAT64 and the host are dropped, neighbour discovery passes); if a source has IPv6 and Docker's IPv6 `DOCKER-USER`
  is absent the helper fails. Module, sandbox and build networks stay IPv4 only.
- **Forged sources**: a packet that comes in on a stack bridge or docker0 with a source outside
  its subnet is dropped first, so a `NET_RAW` build step on the default bridge cannot reach the host or the metadata
  endpoint with a forged address.
- **Docker 28.0.2 or later**: the rules match sources only. From 28.0.2 Docker itself drops a packet for a
  container's address that does not come in through that container's bridge; install.sh refuses an older engine.
- The backend is the one whose filter table holds Docker's `DOCKER-USER`; Docker's opt-in nftables backend has none
  and the helper then fails. Integration tests prove every rule with positive controls (every blocked target is first
  reached with the firewall removed).
- With the hub's tunnels (below), `--tun` adds one rule to the IPv4 `FAMILY-HUB`, right after the replies and the
  jump to the workers' chain `FAMILY-HUB-WRK` (Workers, below): a jump to `FAMILY-HUB-TUN`, the tunnel daemon's chain.
  The workers' chain comes first, so no accept of the tunnels' (LAN out of a tunnel) passes over a worker's limits
  inside its /24. The helper makes the tunnels' chain, empty, when it is missing and never empties it; without `--tun`
  there is no jump and it deletes the chain, so without tunnels the rules are exactly the ones above.

### Tunnels

`internal/deployer/tunnel`, `internal/deployer/tunneld`, `cmd/fh-tunnel`, `internal/deployer/runtime/tunnels*.go`. The
hub decides which module's traffic leaves through which WireGuard tunnel (a family's home line, or the hub's own) and
sends the deployer a flat desired state; the deployer only applies it and reports.

- **The API.** `PUT /v1/tunnels` (a full replace), `GET /v1/tunnels` and `POST /v1/tunnels/{id}/check`, signed and
  strict like every request. A state is refused whole (400) for a bad tunnel: an id other than `hub` or
  `f-<16 hex>`, a type other than `wireguard`, a key that is not 32 bytes, an address that is not an IPv4 CIDR, an
  endpoint that is not `host:port` with a hostname or an IPv4 literal. A tunnel whose address or peer this host may
  not take is in error alone (below), and a route the deployer cannot use (an unknown source kind, an unknown tunnel,
  a second route for one source) fails alone.
  The generation only grows: an older one, or another state under the same generation, is 409. The keys are write-only:
  0600 files, never in a response, a log line, an error or the record of the state. That record is
  `data/deployer/tunnels.json` (root, 0600, written by a rename under one lock, so a PUT and a round never write over
  each other): the state without its keys, a sha256 of the whole state to know a repeat, the tunnels' numbers and the
  generations. It is not `runtime.json`, so a deployer from before tunnels reads its own files as it did. A damaged
  `tunnels.json` fails closed: it might hold a kill-switch route for any module, so no module starts, none is revived
  or unpaused, the firewall keeps its jump and the status says the tunnels are not available, until the hub's next
  state replaces it.
- **The daemon, and why a daemon.** The status every 15 s and the kill switch's fallback would cost a one-shot
  container every 15 s, so the deployer runs one small long-running container, `fh-tunnel-<stack id>`, from its own
  image, and only while the hub has tunnels: the host's network namespace (it must create interfaces and routes
  there), `cap_drop: ALL` plus `NET_ADMIN` and `NET_RAW` (iptables' legacy backend opens raw sockets), no new
  privileges, Docker's default seccomp and AppArmor, a read-only root with tmpfs `/run` and `/tmp`, 128 MiB, 128 pids,
  half a CPU, no restart policy (the deployer restarts it, with the supervisor's backoff) and exactly one mount,
  `data/deployer/tunnel`. No Docker socket, no stack folder, no listener. It speaks netlink (rtnetlink and WireGuard's
  generic netlink, through `wgctrl`), runs the iptables of the backend that holds `DOCKER-USER`, reads its config and
  the keys from the mount, writes its status there, and runs the exit checks the deployer asks for there. It parses no
  profile and resolves no name. Stopping it changes nothing on the host; only an empty config makes it remove
  everything of its own.
- **What it keeps on the host**, for tunnel n: the interface `fhwg-n` (WireGuard; the address as a /32 without a
  route to its prefix, so nothing enters the main table; AllowedIPs 0.0.0.0/0; a keepalive, 25 s by default; a random
  listen port); routing table 47000+n with `default dev fhwg-n` and an unreachable default route behind it; ip rules
  of protocol 70: at priority 9000 the exclusions, from the module pool to the pool, every Docker network, the private
  resolvers and the main table's private routes (the host's own networks), and from the hub's own addresses on module
  networks, all to the main table; at 9100 a worker's /32 and at 9200 a module's /24 (main, process containers; not
  its database), each to its tunnel's table. The netfilter chains `FAMILY-HUB-TUN`: in mangle (from `PREROUTING`)
  only replies come in from `fhwg-+` (a peer may send any source address, since AllowedIPs is 0.0.0.0/0, so nothing it
  starts reaches the host or a container), and from `fhwg-n` only to its own address (below); in nat (from
  `POSTROUTING`) a masquerade out of `fhwg-+`; in filter (from
  `FAMILY-HUB`, above) the TCP MSS of a connection out of `fhwg-+` clamped to the path MTU, the LAN rules and the kill
  switch's backstop. Every round it puts back what is missing or changed and logs it as a warning.
- **The hub's and the deployer's own traffic never enter a tunnel.** The rules match module sources only. The hub
  and the deployer route through their own networks (they join module networks with `GwPriority` -1), the hub's
  addresses on module networks are excluded besides, and WireGuard's own packets leave from the host's address. Module
  ↔ hub traffic is bridged and never routed.
- **Kill switch on: pinned.** The rule names the tunnel's table; with the interface gone the unreachable route
  fails the traffic instead of letting it fall through to the main table, and the backstop drops what would leave a
  pinned source another way (not out of its own interface and not to a private destination, which `FAMILY-HUB`
  judges), so a flushed rule alone leaks nothing either. A route counts as pinned only in a report of the daemon that
  runs, with no error of the route's own (the daemon makes a failure that concerns every route, its filter chain not in
  place or its rules unreadable, each route's error), for a config in which the route is as it is now: the deployer
  keeps, per
  source, the config in which the route's own spec last changed (its source and owner, tunnel, kill switch and LAN,
  and its tunnel's number, address and whether it can be built), so a change of another route, another tunnel's peer
  or the exclusions never takes it out of place, and a name that answers something new each time stalls no other
  family's starts. Its rule must be the first of its source and priority (one that names another table is the
  route's error). Such a module starts only once its route is pinned (the start waits up to 30 s and fails otherwise,
  and so does the start after a reboot or a deployer restart: the persisted state is applied before the modules
  start); the supervisor restarts none of its crashed
  containers meanwhile; one that runs is paused after 30 s unpinned (a new route the daemon cannot apply, the daemon
  gone) and unpaused once pinned, and the firewall's own resume (`fwdown.go`) leaves it paused. That pause is what the
  kill switch means: it fails closed, as the firewall-down pause does, and the hub sees the route `blocked` or in
  `error`. A status of another daemon process (an older container, one from before a reboot: the deployer moves the
  last status aside before it starts one) never counts.
- **Kill switch on, its tunnel gone: the blackhole.** A kill-switch route never leaks when its tunnel is gone from
  the state, whatever the reason (the hub left it out: its profile does not open, is invalid or refused, or is past
  the cap; or it was removed). The deployer holds such a route in its blackhole: a pseudo-tunnel of its own, number
  65, always in error, so it has no interface and its table (47065) holds nothing but the unreachable route; the
  route's rule names that table and its backstop stays, so the source reaches nothing outside but what the exclusions
  keep on the main table (its own module's network: a worker still reaches its main process, to save what it must).
  A module's route is held as long as the hub sends it (it goes when the hub takes the module out of the tunnel, or
  removes the tunnel with its rows); the module is paused meanwhile, as above. A worker started with a kill-switch
  route is held until it is gone, also once the hub no longer sends its route (the hub releases it, reason `route`).
  A route without the kill switch goes its module's way instead. With nothing held, the blackhole is gone too.
- **Kill switch off.** After 180 s without a handshake, or none within 60 s of building the tunnel, the route's rule
  moves to the main table, and back only after a fresh handshake; the connections of a route that moved are forgotten
  (conntrack), so none keeps the translation of the old way, and so are those of a route that goes to another tunnel,
  to another owner (a worker on the address of one that went) or goes, so a reused address takes no late reply of the
  old one; the daemon forgets a round's sources in one pass over the table, and a daemon after a restart takes up
  each route's tunnel and owner from the status of the process before, so a route that moved while none ran is
  forgotten at its first round. Keepalives keep trying meanwhile, and the
  deployer resolves a hostname endpoint again while its tunnel is down (a home's dynamic address), and at once when the
  hub sends another endpoint, but each endpoint at most once a round interval (15 s) whatever it answers, so a name
  that answers something new each time drives nothing. Each lookup runs in the background, one per endpoint at a time
  and 5 s at most; a round waits for the lookups it started 1 s at most in all, and only an endpoint's first address
  starts another round, so a family's resolver that does not answer delays no one's starts; after a lookup that
  failed or was refused the next waits 5 s, doubling up to a minute, when that is longer. The daemon never undoes WireGuard's own roaming otherwise (but a family's peer's to
  an address it may not have, below).
- **Addresses and peers the host may not take.** Linux takes every address of an interface for the host's own, in
  the `local` routing table that comes before every rule, so a tunnel's address takes every packet to it, from the
  host and from every container: a public one would cut the server off its resolvers, Cloudflare's edge or a push
  service. A tunnel is therefore in error, alone (the state is accepted and every other tunnel is built), when its
  address is not a private one (10/8, 172.16/12, 192.168/16 or 100.64/10; never a network's or a broadcast address,
  nor a cloud's metadata service), lies in the module pool or a Docker network, is a resolver of the host's, or is
  another tunnel's already (the tunnel numbered first keeps it): the deployer's checks. The daemon, which sees the
  host, checks them again and adds its own, every round: an address the host has or reaches by itself (an address of
  any other interface, the destination of a route in any table but the tunnels' own that reaches something, a
  gateway). A host network that comes to hold a tunnel's address takes that tunnel down at the next round: its
  interface goes, a pinned route stays pinned, a kill-switch-off one goes direct; and a round that cannot read the
  host's networks goes on with the last list it read, or builds nothing before the first. A family's peer (`f-…`)
  must be a public address: a literal, or a name whose answer holds no public address (only private, loopback,
  link-local, shared, metadata, multicast or reserved ones), is refused; a name is checked on every resolution, and an
  answer without one keeps the address before it. Nor may it be one of the host's own addresses (of any link but the
  tunnels'), which the daemon checks every round: the family would aim the server's handshakes at a port of the
  server's own (a public address a cloud gives the host only through its NAT is on no link, and not seen). The daemon also puts
  the endpoint back if such a peer roams to an address it may not have. That repair only cleans up what the device
  shows: WireGuard takes the source of any authenticated packet as the peer's endpoint, so a family that can spoof a
  private source address would roam it again right after each repair, and the server's WireGuard socket would send its
  UDP there. What holds is an egress guard that does not depend on roaming: a family's WireGuard device carries the
  firewall mark `0xfa000000` on every packet its socket sends, and the daemon's chain `FAMILY-HUB-TUN` in the `raw`
  table, jumped to from `OUTPUT`, drops what carries it towards 10/8, 172.16/12, 192.168/16, 169.254/16,
  168.63.129.16, 100.64/10, 0/8, 127/8, 224/3 and each of the host's own addresses. The chain and its jump are in
  place before any interface is built (or none is), and put back every round. A family's peer is IPv4 only, but its
  device may be roamed to an IPv6 source as well, so on a host with IPv6 the same chain is in ip6tables' `raw` table,
  jumped to from `OUTPUT` (the same backend, nft or legacy), dropping what carries the mark towards ::/128, ::1/128,
  ::ffff:0:0/96, 64:ff9b::/96, 64:ff9b:1::/48, fc00::/7, fe80::/10, ff00::/8, 100::/64, 2001:db8::/32 and each of
  the host's own IPv6 addresses: in place before any interface is built (or none is, as for IPv4), put back every
  round, following the host's addresses, and gone with the tunnels. A host whose kernel has no IPv6 (an IPv6 socket
  does not open) can send no packet of IPv6, and the daemon keeps no IPv6 chain there; it logs that once. The hub's own tunnel may have a private peer (a VPN server on the same network), and its device has no mark. The
  status says each refusal's `code` next to its words: `address_refused` for an address, `endpoint_refused` for a
  family's peer, `endpoint_unresolved` for a peer's name that does not resolve, `tunnel_error` for everything else
  (the kernel, the daemon, the host); of several, the first of that order. A route's error has its own:
  `route_refused` (a route of the state the deployer cannot use) or `route_error`.
- **Replies stay with their tunnel.** Conntrack matches a reply by its addresses and ports alone, whatever interface
  it comes in by, so the router of one tunnel could otherwise send replies into another tunnel's connections. Every
  connection out of `fhwg-n` is masqueraded to its address, which no other tunnel has (above), and the mangle chain,
  which comes before the nat that turns a reply's destination back, takes in from `fhwg-n` only what goes to that
  address; anything else in from a tunnel is dropped. So what one tunnel's peer sends reaches only that tunnel's own
  connections. An ICMP error relates to a connection only when its outer destination is that connection's own (the
  kernel checks it since Linux 5.2), so the same holds for it. A conntrack zone per tunnel would not do: a module's
  connection is made in `PREROUTING`, before its route is known, and with the kill switch off its route moves between
  the tunnel and the main table, so a zone by source would break the replies of the direct way.
- **LAN.** Off (the default): private destinations through a tunnel are dropped by `FAMILY-HUB`, as for every
  module, and so is the tunnel's peer itself, out of its interface: the home's own public address counts as the
  home, since its router serves its web interface, its DNS and what it forwards to the LAN to its WireGuard peer (for
  the hub's tunnel: the VPN server). Dropped are the address the deployer resolved the endpoint to, which follows
  every new resolution, and the one the kernel sends to after the peer roamed. On: 10/8, 172.16/12 and 192.168/16
  are accepted only out of that tunnel's own interface, never towards the server's own networks, which the
  exclusions keep on the main table, where `FAMILY-HUB` drops them, and the peer's own address is reached like any
  public one; 169.254/16, 100.64/10 and 168.63.129.16 stay dropped always.
- **DNS.** Containers keep the server's resolvers: a query to a public resolver follows its source's route into the
  tunnel, one to a private resolver (excluded) goes directly. A resolver Docker reaches from the host's own namespace
  (`host(...)` in the embedded DNS) is never asked through a tunnel.
- **The exit check.** One GET of `https://1.1.1.1/cdn-cgi/trace` from a socket bound to the tunnel's interface
  (`SO_BINDTODEVICE`), 10 s, no proxy, no redirect, at most 4 KiB read, only when a person asks and one at a time per
  tunnel.
- **Availability.** The deployer looks for `/sys/module/wireguard` (sysfs is the host's in its container); without it
  no daemon starts and the status says `available: false` with the reason. The daemon checks WireGuard's netlink
  family as well and changes nothing without it. The installer loads the module at boot (INSTALL.md).
- **No tunnels, no trace.** Without a tunnel no daemon runs and no file, rule, route or chain exists. When the last
  tunnel goes, the daemon removes its interfaces, rules, routes and chains and reports the host clean; then the
  firewall loses its jump and the chain, and the daemon's container and `data/deployer/tunnel` go. `tunnels.json`
  keeps only the generation.
- **systemd-networkd.** By default it deletes, when it starts, the rules and routes its `.network` files do not name
  (`ManageForeignRoutingPolicyRules=`, `ManageForeignRoutes=`). Where networkd manages the server's network, the
  installer writes `/etc/systemd/networkd.conf.d/family-hub.conf` turning both off (only the keys the installed systemd
  knows: 249 and later both, 246 to 248 the routes only); networkd reads it at its next start, which is when it would
  delete them (a `networkctl reload` reads no `networkd.conf`, and the installer never restarts networkd under a remote
  session). The daemon's 15 s repairs stay the backstop.

### Workers

A worker (CONTRACT.md, "Workers") is a throw-away container of a module's image for one person of one family: what
runs in it handles one person's untrusted input (a browser on any site), so it gets less than its module.

- **The box.** The runtime profile above, with the kind's limits (memory at most 4g, CPUs 2, PIDs 2048), and none of
  the module's mounts: no `/run/secrets` (so no `HUB_KEK` or `HUB_DB_URL`), no `/run/hub`, no `/data` (an image's
  `VOLUME /data` gets an empty read-only tmpfs, never an anonymous volume), no database network. It writes only a
  tmpfs `/work` (the manifest's size, 0700, the image's user), `/tmp` (64m) and a private `/dev/shm`, all `noexec`.
  Its environment is `HUB_MODULE_ID`, `HUB_WORKER_NAME`, `HUB_WORKER_ID`, `HUB_WORKER_TOKEN` and `HUB_MODULE_URL`,
  nothing else. No restart policy; it always runs the module's current image, and is removed when it ends.
- **Its network.** The module's bridge alone, with a fixed address from `.128`–`.254` of the module's /24, picked by
  the deployer (never one an endpoint holds) and given to Docker as a static address. Its own chain `FAMILY-HUB-WRK`,
  which `FAMILY-HUB` jumps to once (after the replies, before the tunnels' chain and the sources' rules), holds per
  worker `RETURN` to the main container's address on `http.port` and `DROP` to the rest of the /24: the hub's address
  there, the processes, the other workers (other families). Without workers the chain is empty and the jump stays.
  The rest of its traffic meets the module pool's rules (DNS to the resolvers, the private ranges and the host
  dropped, the internet open) or its tunnel route. Traffic inside one bridge meets iptables only through the kernel's
  bridge netfilter: the helper reports `bridged: on|off` (from `net.bridge.bridge-nf-call-iptables`, which
  `xt_physdev`'s use loads with `br_netfilter`), and **the deployer starts no worker while it is off** (409, the hub
  answers 503). A main container that moves (a restart) gets its rule within a supervisor round (10 s); until then
  the worker reaches nothing of its /24.
- **The order**, so that a worker never sends a packet outside its rules: its address, the firewall applied with its
  rules, its route, then the container is created and started. Anything that fails on the way is undone, and so is a
  start the hub deletes meanwhile: the record, the rules and the route stay until the start has removed its container. On the hub's
  side a worker through a tunnel has its route (source `{"worker": id}`) in the desired tunnel state, sent to the
  deployer, before the start is asked for, and inline in the start; a state that cannot be sent is no start (503).
- **Through a tunnel.** The route is the tunnels' (above): before the container exists, the start waits for the
  tunnel daemon to report the worker's /32 in place, as a module's start does. With the kill switch on the container
  is made only once the /32 is pinned, so not one packet of the worker leaves another way, and not at all when it is
  not pinned within 30 s (409; the hub tells the module why); with it off the worker starts without its rule after
  that time. A worker the hub sent through a tunnel whose route the deployer's state does not hold is refused, as
  nothing would keep its traffic there. A worker without a route of its own goes as its module does (the hub tunnel,
  when it holds the module, or direct); it waits, when the daemon still routes its address for a worker that went
  (an address is free again at once, its rule only after the daemon's next round), until that rule is gone, so it
  never leaves through another family's tunnel. It is judged by its address alone: a rule of it the daemon could not
  delete (reported as a leftover) or rules the daemon cannot read hold it up; an error of the daemon's that is not
  its address's does not. Once a worker is gone the tunnels drop its /32 at their next round.
- **The backstop holds without the daemon.** A worker's kill-switch route is enforced on the host by its backstop in
  `FAMILY-HUB-TUN` (whatever does not leave out of its tunnel's interface and is no private destination is dropped)
  besides its ip rule, so a daemon that is gone, or a rule deleted by something else, sends nothing of it another way:
  `TestIntegrationWorkerTunnels` pauses the daemon and deletes the worker's ip rule, and the worker reaches nothing,
  neither through its module's tunnel nor direct; with the backstop deleted too it would leave by its module's way;
  the daemon, back, puts both again. The kill switch's guard therefore pauses only a module's main and process
  containers, never a worker.
- **The hub's part.** A worker is asked for over the requests channel the hub opens to the module, so a module still
  never calls the hub; the module is the one polled, never a value of the args. The hub checks that the person is of
  the account, active, and may use the module (switch and access list) at the start and again every 30 s, and
  releases the workers of a person who lost the module. The limit per module and kind (min(max, 2) until the
  superadmin sets 1..max, step-up, audited; it goes when the module is removed with its data) is counted under the
  module's lock, which a drain of the module takes too; no lock spans the tunnels: once a new worker's record is in,
  the hub resolves its route again and checks its tunnel's closing again, so a change or a tunnel's drain that began
  meanwhile either lists the record or is seen, and the record goes again (the create tries once more with the route
  as it is now, or answers 503). The token (32 random bytes) goes to the
  module in the answer and to the deployer for the container's environment over its socket; the hub stores only its
  sha256, and neither logs it. The deployer labels a worker with 16 hex characters of the account id's sha256, never
  the id.
- **Release.** The superadmin's stop (step-up, audited), a job that replaces or stops the module, and a person losing
  the module send `POST /hub/v1/workers/{id}/release` (scope `workers`); 30 s later the hub removes the worker
  whatever the module did. A deploy, rollback, stop or removal of the module waits for that before the deployer
  gets the job, and no worker of the module starts until the job has ended.
- **Reaping.** The deployer keeps a record of the workers it started, in its memory: their rules, their addresses in
  the tunnels' config and their kill switch's hold live there too, so a deployer that starts kills and removes every
  worker container before its first firewall apply and its first tunnels' round, applies no firewall before that
  (not even for a worker's delete), and the firewall's resume never unpauses a worker it does not know. Before it
  unpauses anything it writes the tunnels' config again as it is, so the daemon reads a new file and puts back within
  a second what flushed the firewall may have flushed of its chains. Its supervisor removes every worker container
  that is not in the record, whose module does not run or runs another version, or that ended. A module's stop
  removes its workers first (10 s of `SIGTERM` grace while the main process still runs). The hub reconciles its records
  with the deployer's list every 30 s: a container it does not know goes, a record without a container is dropped. While the firewall is down the workers are paused with the modules, and none starts.

### Resources and freeing disk space

- **Reading.** `GET /v1/resources` and `GET /v1/resources/disk` only read: Docker's stats, `info` and `system df`,
  the host's `/proc/meminfo` and `/proc/stat`, `statfs` and a walk of the stack folder that sums sizes and never opens
  a file or follows a link. The answers hold container names, roles, module ids, worker ids and sizes, never a
  person's or family's name or any module data; nothing is stored, the history (an hour) lives in memory.
- **The clean job** (`POST /v1/disk/clean`, a job like a deploy; the hub asks for step-up and audits it) removes
  exactly:
  - images of the hub's own compose project (labelled `com.docker.compose.project` = the project of
    `FD_HUB_CONTAINER`) that no container uses, but the newest of each service (`com.docker.compose.service`), tagged
    or not (its rollback);
  - module images (labelled `family-hub.module`) of the modules in the deployer's state that are neither the module's
    current nor its previous version and that no container uses, untagged ones among them;
  - Docker's build cache that no build uses (`docker builder prune --all`).

  **The build cache is the one host-wide item:** Docker keeps one build cache for the whole server, so the prune
  also drops the cache of builds that are not the hub's (the next builds on the server take longer); the page says
  so. Everything else is the hub's by its labels: other compose projects, images pulled or built by hand, untagged
  images without those labels and the images of a module the deployer has no record of are never touched.
  It never removes with force, so Docker refuses an image any container (running or not) was created from. It never
  touches volumes (the module builder's state among them), the stack folder, data or databases, the managed
  databases' and the module builder's images, the deployer's own image or its firewall and tunnel images. It is
  refused (409 `busy`) while a deploy or another clean runs, and a deploy is refused while it runs, so it never meets
  a module image that is not yet current. `TestCleanKeepsEveryRollback` and `TestCleanNeverTouchesWhatIsNotTheHubs`
  hold that list.

### Accepted or open

Accepted:
- buildkitd is privileged; its escape is root on the host. Disk of a single build is not bounded
  (cache GC keeps it under 10 GB between builds).
- A module's `/data` and its database have no disk cap, and nothing limits the size of what a module writes
  there. Put `data/` on a filesystem of its own, or watch its free space.
- A build or a deployed image is checked for size only after it is loaded (at most 4 GB). The tag of a build that
  fails its checks or the sandbox is removed afterwards, but when that removal fails the space stays until the
  module's next successful deploy prunes it. After a refused deploy, run `docker image prune` on the host.
- A module image may run as any numeric non-zero uid, including 10001 (the hub's and cloudflared's uid), 999 or
  70 (the uids of the database images): the image check does not forbid them. Allowlist only modules you trust as
  much as the hub itself.
- A module's egress is the whole public internet: the manifest's `egress` list is not enforced, and there is no
  per-module egress filter.
- `deploy.pub` is the root of trust: whoever can write `data/hub/keys/deploy.pub` can command the deployer; keep
  `data/hub/keys` hub-owned and mounted read-only.
- The deployer's own registry requests (ONBUILD check) leave from `fh-deploy`, which the firewall does not filter; the
  public-address rule is their guard. For a `FROM` by tag a malicious registry could answer the deployer and
  BuildKit differently; pin base images by digest (CONTRACT.md recommends it).
- A step whose output depends on an unauthenticated download could in theory be poisoned by a parallel stage of
  another module's build (NET_RAW in the builder's shared namespace); HTTPS and checksummed downloads are not
  affected.
- The static ADD rule is closed: both Dockerfile checks refuse an ADD source containing `$`, a quote or a
  backslash, in shell and JSON form, so a source written through a variable no longer slips past. The real
  protection stays the builder's network isolation; the static rule is the first line.
- Tunnels: the daemon is root with `NET_ADMIN` and `NET_RAW` in the host's network namespace, so a bug or an exploit
  in it can rewrite the host's networking (not its files: one mount, no other capability, no listener; its only input
  is the config the deployer writes). A tunnel's far end (a family's router, the hub's VPN) sees what its routes send,
  as an ISP would (TLS protects the contents), and may answer anything, but nothing it starts gets in. With the kill
  switch off a down tunnel fails the traffic for up to 180 s and a round before the fallback, and then sites see the
  server's address. On a host with iptables' legacy backend the daemon's writes and Docker's share no lock (as the
  firewall helper's). The numbers on the host are fixed (interfaces `fhwg-1` to `fhwg-64`, tables 47001 to 47065, rule
  priorities 9000, 9100 and 9200, protocol 70): another VPN that uses them conflicts. A tunnel's address is in the
  host's `local` table (a VRF per tunnel would keep it out of it): the checks above keep it off everything the host
  uses, but a network the host gains takes a tunnel's address back only at the daemon's next round (15 s), and a
  family owner learns by trying whether an address is taken on the host (the error names a Docker network and the
  module pool, never one of the host's own networks).
- **Workers**: code that takes over a worker (a renderer exploit in a browser) holds that one person's session and
  what the main process handed it, and reaches the internet (through its tunnel, when its route has one) and the main
  process's port; not the KEK, the module's secrets or data, its database, the hub, its processes or another family's
  worker. What crosses between a worker and its main process is the module's to check (the worker's token). A
  worker's traffic in its /24 is filtered only with the kernel's bridge netfilter on, which the deployer requires
  before it starts one. The upper half of a module's /24 is a convention, not reserved in Docker's IPAM: a dynamic
  endpoint could take an address there, which the deployer then skips; the rules are per address.

Open:
- **Refs must be protected on GitHub**: the deployer trusts the history of the listed refs, so
  anyone who can push to a listed ref can get code deployed. Protect every listed ref as owner-only (INSTALL.md). Tags move; the default branch of an entry without refs is whoever
  controls it. A history rewrite that drops a deployed commit from every allowed ref makes a rebuild, a start and a
  rollback of it fail closed.
- **Release tags should be protected too**: whoever can create or move a `v*` tag picks which reachable
  commit the hub offers as the update and under which version (never an unreachable one: the reachability rule
  holds). Protect `v*` with a tag ruleset that lets only the owner create, move or delete tags (INSTALL.md, "Updating
  modules").
- A firewall flush leaves up to 60 s without it; a table of its own in nftables would not be
  touched by `iptables -F`. On a host with the legacy iptables backend a helper write could race with Docker's; a
  rule put in front of Docker's FORWARD jump is not seen; IPv6 neighbours with global addresses and ARP on the
  bridges are not filtered; the default bridge stays open inside itself (Docker's ICC).
- DNS stays open to whichever resolvers Docker forwards to, even private ones, and from the default bridge to the ones
  its containers get (systemd-resolved's upstream servers).
- A deleted module container is not restarted by the supervisor (only stopped ones are); the deployer's next start
  makes it again. A second stack on one daemon must set `FD_BUILD_NETWORK`.
- `RUN --mount=type=cache` is a build-time warning only (not refused).
- Tunnels: until systemd-networkd starts again after the installer wrote its drop-in (above), and on a host installed
  by hand without it, a networkd start may still delete the daemon's rules and routes; the daemon puts them back within
  a round, and meanwhile a pinned source stays closed (its netfilter backstop) while a kill-switch-off one goes
  direct. Another network manager that deletes foreign rules has no such drop-in. A module's /24 also holds the
  deployer's own address there during a health wait, which is not excluded (the deployer's default route is
  `fh-deploy`, so it never sends from it).
- **Workers**: a stop of the deployer itself sends no release (the hub cannot tell it is coming): the workers get
  `SIGTERM` and 10 s while the main process still runs. A drain holds the superadmin's deploy, rollback, stop or
  removal request for at most the 30 s of grace and the forced removal. A worker whose `workers.create` answer the
  module never got holds a place of the limit until the module lists and deletes it, or the module's next update.
  The kill switch's guard pauses a module's main and process containers, not its workers: a running worker whose
  kill-switch route the daemon stops reporting pinned keeps running, its traffic held by the backstop and the
  unreachable route behind its tunnel, which stay on the host (above, "The backstop holds without the daemon"), or
  by the blackhole once its tunnel is gone from the state ("Kill switch on, its tunnel gone").

## 6. The stack and install

`cmd/hub`, `internal/httpx`, `internal/config`, `deploy/`.
The request log, recovery, peer guard, body limit, server and SPA handler are MCP Gatekeeper's `httpsec`
and `webui`, run by the hub's Gin engine; the Cloudflare connect flow is its
`tunnel/cloudflare`.

### The HTTP front

- Gin in release mode with recovery (a panic answers 500 and logs the stack, never the request). The request log
  holds the method, the **route pattern**, status, size, duration and client address, never the raw path or query
  (codes, states, transaction ids, invite tokens), headers, cookies or bodies. Bodies are capped at 2 MiB globally
  (the gateway's 1 MiB stays the effective cap); no compression, no buffering, no `WriteTimeout` (SSE),
  `ReadHeaderTimeout` 10 s. Gin's trusted proxies are off.
- **The peer decides what a request may claim**: `httpx.peerGuard` runs first on every route. A
  peer outside `FH_TRUSTED_PROXIES` (default `10.230.0.0/24`, the `fh-edge` subnet) loses `CF-Connecting-IP` and
  `X-Forwarded-For`, so the client address is the TCP peer; a peer inside `FH_MODULE_POOL` (default `10.231.0.0/16`)
  gets 403, since modules never call the hub (what a module asks for, it answers to the hub's own long poll: section 3,
  "Module requests and live sessions"). Config refuses a trusted range that overlaps the pool and values that
  are not CIDRs. Residual: a module reaching the hub from an address outside the pool is not refused but is a
  stranger (headers deleted); a wrong `FH_MODULE_POOL` loses the refusal.
- **Proxy mode** (`FH_CLIENT_IP=x-forwarded-for`): after the peer guard, `httpx.forwardedFor` keeps only the
  right-most hop of the last `X-Forwarded-For` line, the one the trusted proxy appended, so a proxy that adds its own
  line (HAProxy) or appends to the client's (nginx's `$proxy_add_x_forwarded_for`) cannot be fooled by what the
  client sent first. A hop that is not an IP address is dropped (the request counts as the proxy); a request from the
  proxy without the header is logged once. A proxy that passes the client's header through without adding its own
  hop still lets the client choose: INSTALL.md shows configs that set it. Tunnel and remote modes are unchanged.
- **Caddy mode** (`compose.caddy.yml` over `compose.proxy.yml`) is proxy mode with the stack's own Caddy on the host's
  network: it trusts no proxy in front of it, so it sets `X-Forwarded-For` to the TCP peer and drops the client's
  value, `CF-Connecting-IP` and `X-Real-IP`; the hub's side is proxy mode's. The host network (not a bridge with
  published ports) keeps IPv6 clients' own addresses: Docker's userland proxy would hand them over from the bridge's
  gateway, one shared address for the rate limits. Caddy's admin endpoint is off (it would listen on the host's
  loopback).
- No global COOP or CSP here: `internal/web` sets page headers (COOP `same-origin` except on `/consent`). Its CSP has
  `worker-src 'none'`: the SPA registers no worker, so injected script could not register one. Only the mock preview of
  `web/` (development) allows its own origin, for MSW. Every answer of the hub, JSON errors and refusals included,
  carries `X-Content-Type-Options: nosniff`.
- `FH_PUBLIC_URL` must be an https origin (http only for localhost) with a host name, since passkeys bind to it. The
  Mongo connection string lives only in a file (`FH_MONGO_URI_FILE`).
- The `store` is decorated so every audit entry carries its actor's name as it was (also inside transactions).

### Public documents for the iPhone and Android apps

`internal/wellknown`, `internal/web`, `internal/core/applinks.go`, `internal/core/android.go`. Settings in INSTALL.md,
"The iPhone app" and "The Android app".

| Endpoint or page | Reveals | Notes |
|---|---|---|
| `GET /.well-known/apple-app-site-association` (only with `FH_APPLE_APP_IDS`) | the app ids (`<TEAMID>.<bundle id>`) the operator chose, and that `/join` opens the app | public by design (Apple's CDN fetches it); no session, no cookie, nothing per person; `404` when unset; the exact path answers `200` without a redirect, `Cache-Control: public, max-age=300` |
| `GET /.well-known/assetlinks.json` (only with an Android app: `android:` in `FH_APP_BUNDLES` and `FH_APP_ANDROID_CERT_DIGESTS`) | the Android app's applicationId and signing certificate digests, which its APK shows anyway | Digital Asset Links, one statement, `delegate_permission/common.handle_all_urls` (verified app links; the app's own intent filters claim `/join` only); no `get_login_creds`, since the gatekeeper accepts no `android:apk-key-hash:` origin; by the AASA's rules otherwise: `404` when unset, `200` at the exact path without a redirect, `GET` and `HEAD`, the same `Cache-Control` |
| `GET /.well-known/family-hub` (discovery) | the product name, the release, the app API level, the app-link settings, and the gatekeeper's public sign-in facts (public URL, RP ID, CSRF header name, which native features are on) | everything in it is already visible to any visitor of the web app; `no-store`, `GET` only; served only together with the gatekeeper's part, never as half a document |
| `<meta name="fh-app-scheme">`, `<meta name="fh-app-store-url">`, `<meta name="fh-app-name">`, `<meta name="apple-itunes-app">`, `<meta name="fh-app-android">` in the SPA's page | the app's scheme, App Store page and name, and (`on`) that the app also runs on Android | added to `index.html` at start only when set (`fh-app-android` only with an Android app and a scheme); HTML-escaped; without them the page is the build's, byte for byte |
| `GET /connect-app` (SPA page; `/connect-app#c=<challenge>&s=<state>`) | nothing: the same `index.html` as every client route | the challenge and the state are in the fragment, which no request, proxy log or `Referer` carries; the page reads them, removes them from the address bar and keeps them in the tab only |

- Every value is checked at start: app ids are `[A-Z0-9]{10}.` and a bundle id; the scheme is an RFC 3986 scheme in
  lower case and never one a browser or the system handles (`http`, `https`, `javascript`, `data`, `file`, `mailto`,
  `tel`, …), so "Open in the app" can never run script or leave for a web page; the App Store URL is `https` on
  `apps.apple.com` exactly, with no credentials, port or fragment, and its path ends in `id<number>`; the app's name
  is 1 to 40 characters with none of `/ : @ < >`, so it cannot pass for an address or a tag in the sentence of the
  `/connect-app` consent that names the app.
- **Custom-scheme hijacking.** Any app may claim the same scheme. The hub never puts a token into a custom-scheme link
  (MCP Gatekeeper's docs/NATIVE.md, "Custom-scheme hijacking"): "Open in the app" and the passkeys page's QR code
  carry only the hub's public address and a hint (`<scheme>://open?hub=<origin>&kind=connect`), and nothing is copied
  to the clipboard. A one-time link (invite, device or recovery) stays an `https` link, opened on the web or scanned
  by the app. Recovery links, the most valuable, are not offered to the app at all. A passkey that only claims the app
  by its AAGUID shows the app's name with the generic key icon: the AAGUID is a hint, not proof.
- **App connect** (MCP Gatekeeper v0.6.0, `AppConnect: true`; docs/NATIVE.md there, "App connect"). Every hub connects the
  app through its own page, so no domain is built into the app and `FH_APPLE_APP_IDS` is not needed.
  - `POST /api/me/app-connect` `{"challenge"}`: a browser's session (a native token is `400`), a fresh step-up (the
    passkey, or a sign-in less than 5 minutes old) and the CSRF rules of every `/api/me` write. It counts against the
    per-person write limit of the hub like any `/api/me` write (30 a minute per session on top, the gatekeeper's own).
    It answers a one-time code: 2 minutes, single use, at most 5 live per person. The code is never stored (only its
    sha256), logged or audited.
  - `POST /api/auth/app-connect/token` `{"code", "verifier"}`: native clients only (a request with `Origin`,
    `Sec-Fetch-Site` or `Sec-Fetch-Mode` is `400`), no session, 20 a minute per client address (the gatekeeper's own
    limit; it is no `/api/me` route, so the hub's write limit does not count it). It answers a device link token valid
    10 minutes, which the app redeems like any device link. Every refusal is one `404`, and a wrong verifier does not
    use the code up.
  - `/connect-app` is offered for the scheme of `FH_APP_SCHEME`, which is the official app's `familyhub` unless the
    operator sets another or `off` (docs/INSTALL.md, "The iPhone app"); `off` leaves a page that says the hub has no
    app. The two routes above do not depend on it.
  - **The PKCE callback.** The page hands the code back through `<FH_APP_SCHEME>://connect?code=…&state=…` (or
    `error=cancelled`). The code is worthless without the verifier, which never leaves the app, so a code read from the
    callback URL, a log or a screen recording gets nothing; the app checks `state`. The callback is a custom scheme and
    any app may claim it, which is why the code, unlike a token, is only half of a credential (see the hijacking
    bullet above).
  - **Residual risk.** A hostile app that claims the same scheme on the person's phone can start the flow with its own
    verifier and send the person a `/connect-app#c=…` link to open in Safari instead of a sheet; if the person signs in
    and approves, Safari may route the callback to that app. The page cannot tell a sheet from Safari. What stands in
    the way: the person must use their passkey and approve a consent that names the app and warns to continue only if
    they started this in the app on this device; the grant lives 2 minutes; and the new passkey and session show under
    Passkeys and "Where you are signed in", where the person removes them (which also withdraws every pending grant and
    link).
  - **Audit names:** `auth.app-connect.approve` (actor and target the person, detail the grant id),
    `auth.app-connect.exchange` (detail the grant and the device link ids) and `auth.device` when the app redeems the
    link. A refused exchange logs the name of the failed check (`malformed`, `code`, `verifier` or `person`) and the
    client address, never a value.
  - **Only the app's own navigations get `/connect-app`.** The hub serves the document only when the request's
    `Sec-Fetch-Site` is `none` (the sheet's first load, a link from Messages or Mail), `same-origin` or absent (an old
    client); a navigation that another site started (`cross-site`, `same-site`) gets a small static page, "Start again
    in the app", `403`, no script, `no-store`, `Vary: Sec-Fetch-Site`. A hostile hub, or any page, that bounces a
    person's sheet to their real hub therefore cannot show them the consent (defense in depth for the mix-up: the app
    must also check that the callback comes from the hub it opened). `/join` has no such gate: its fragment never
    reaches the server and ordinary invites are opened from anywhere; there the consent is for the person the link's
    token registers.
    - **The Android app's Custom Tab** (only on a hub that serves the Android app: `android:<applicationId>` in
      `FH_APP_BUNDLES` and `FH_APP_ANDROID_CERT_DIGESTS`, the settings without which there is no Android app connect).
      Chrome marks the first load of a Custom Tab `cross-site`, so the rule above would refuse the app's own sheet.
      Such a hub also serves the document to a `cross-site` request when all of these hold: exactly one `Referer`, and
      it is `android-app://<applicationId>/` or `android-app://<applicationId>` (the applicationId compared without
      case; nothing before or after it: no port, path, query, user, longer or shorter id, and no other scheme);
      `Sec-Fetch-Mode: navigate`; `Sec-Fetch-Dest: document`. `Sec-Fetch-User` is not looked at. The answer of a
      hub with the Android app varies by all four headers (`Vary: Sec-Fetch-Site, Sec-Fetch-Mode, Sec-Fetch-Dest,
      Referer`); a hub without one answers exactly as before, `Vary: Sec-Fetch-Site` included, whatever the `Referer`.
      `same-site` stays refused (Chrome never sends it for a Custom Tab's first load). An interstitial "continue" page
      for every cross-site request was not taken: it would end the gate for every sheet, the iPhone's included.
    - **What Chrome sends, and why** (Chromium source, `main` at the end of 2026; `cross-site` and the
      `android-app://` referrer observed with Chrome 159 on Android 16). `CustomTabActivityNavigationController.navigate()` loads the Custom Tab's URL from an opaque
      initiator origin ("the sender of an intent can't be trusted", crbug.com/40061291), so
      `services/network/sec_header_helpers.cc` makes it `Sec-Fetch-Site: cross-site`; it is a navigation
      (`Sec-Fetch-Mode: navigate`) of the top-level frame (`Sec-Fetch-Dest: document`), with no user activation, so
      most likely no `Sec-Fetch-User`. The referrer comes from `IntentHandler.addReferrerAndHeaders`: the intent's
      `Intent.EXTRA_REFERRER` (or `EXTRA_REFERRER_NAME`) when it is an `android-app://` URI with a host, any host, and
      otherwise the package of the app's `CustomTabsSession`, which `ClientManager` takes from the Binder caller's
      UID (`IntentHandler.constructValidReferrerForAuthority` builds `android-app://<package>`). With neither there is
      no `Referer`, and the app's sheet gets the static page. `android-app` is a standard scheme in Chrome for
      Android (`chrome/common/chrome_content_client.cc`), so the URL is canonicalised (host in lower case, path `/`)
      and the default `strict-origin-when-cross-origin` keeps its origin: the header is `android-app://<package>/`.
      The app must not set the Custom Tab's referrer policy to `no-referrer`.
    - **What it still stops:** every web page. A page's referrer is its own `http(s)` URL (or nothing, with its
      referrer policy), so a page that navigates, redirects by script or meta refresh, or frames a sheet to
      `/connect-app` sends no `android-app://` value. An `intent://` link that targets Chrome is loaded as a plain
      navigation in the same tab, without the link's extras (`ExternalNavigationHandler.isNavigationToSelf`), so a
      page cannot launch a Custom Tab with a referrer of its choosing either.
    - **What it does not stop:** an app on the phone can name any package in `Intent.EXTRA_REFERRER` (Chrome does not
      check it against the sender); such an app can start the flow itself anyway, as an app on an iPhone can open a
      sheet, so the gate never stood against local apps, and App Attest or Key Attestation does. A program other than
      a browser sends any header it likes, but it has no person's session to approve with. And Chrome keeps the
      `Referer` and `cross-site` across an HTTP redirect of the Custom Tab's first load, so a hostile hub that the
      person added to the app can answer its own `/connect-app` with a redirect to the person's real hub (the
      fragment, the app's challenge and state, comes along) and pass this gate. What stands then: the consent says to
      continue only if the person started this in the app; the app checks that the callback's `iss` is the hub it
      opened, and drops the code; and even an app that did not check would send the code to the hostile hub with a
      Key Attestation made over the hostile hub's address, which the real hub refuses.
  - **App Attest at the exchange** (`FH_APP_ATTEST_APP_IDS`, on by default for the official app; docs/INSTALL.md, "App
    Attest"). The exchange takes a code only with an attestation, `key_id` and `attestation`, that Apple's App Attest
    made on the phone over a hash of this hub's address, the code and the verifier. The hub checks it offline, before
    the code: the certificate chain to Apple's App Attestation Root CA, the nonce, the key, the app ID (it must be one
    of the allowed), a counter of 0 and the environment (production, unless `FH_APP_ATTEST_DEVELOPMENT=on`). Any failure
    is one `400 attestation_invalid`, logged with only the name of the failed check, and it does not use the code up.
    The audit detail of a good exchange adds `attested_app`.
    - **What it stops:** an app posing as ours. A hostile app that claims the same URL scheme, a script or a copy of
      the app built under another team cannot get an attestation for an allowed app ID, so it cannot exchange a code,
      even one it was handed. It also stops a stolen code and verifier used from anywhere but the genuine app, because
      the attestation is bound to them and to this hub's address.
    - **What it does not stop:** a genuine copy of the app on a compromised or jailbroken phone, which can attest for
      an attacker (an attestation relayed from it works once for its own code); a person who approves a consent they
      should not have (the passkey and the consent's wording stay the defence); and an operator who lists an app ID
      they do not control, or switches it off with `none`. App Attest also gives no identity of the person: it proves
      the app, not who holds the phone. Apple's service rate-limits new keys per device, so a phone that keeps trying
      starts again from the app after a wait.
    - With `none` the exchange is the plain app connect above, protected by PKCE alone (a hub with an Android app
      refuses to start with `none`, below).
  - **Android Key Attestation at the exchange** (`FH_APP_ANDROID_CERT_DIGESTS` with `android:<applicationId>` in
    `FH_APP_BUNDLES`, off by default; docs/INSTALL.md, "The Android app"; MCP Gatekeeper's docs/NATIVE.md, "Android Key
    Attestation"). The Android app's counterpart of App Attest, next to it: the exchange then takes either proof, told
    apart by `attestation_format`, and refuses a body with neither. The app makes a key in the Android Keystore with
    the hash of this hub's address, the code and the verifier as its attestation challenge, and sends the key's
    certificate chain. The hub checks it offline, before the code: the chain up to one of Google's hardware attestation
    roots (built into the gatekeeper), no certificate of it in Google's revocation list (below), the challenge, a key
    in the TEE or StrongBox (a software key is refused), a locked bootloader with a verified system, and the app:
    exactly the configured applicationId, signed only with listed certificates. Any failure is App Attest's single
    `400 attestation_invalid`, logged with the failed check and `format=android-key`, and it does not use the code up.
    The audit detail of a good exchange adds `attested_app` (the applicationId) and `attestation_format: android-key`.
    - **What it stops:** what App Attest stops on the iPhone: another app that claims the scheme, a script, a copy
      re-signed or rebuilt by anyone else (its chain names its own signing certificate), a stolen code and verifier.
      It also refuses phones with an unlocked bootloader or a system signed with the user's own key, whose system could
      name any app; they connect with a device link, an invite or a recovery link.
    - **What it does not stop:** a phone whose TEE or verified system is compromised; a leaked attestation key that is
      not in Google's list yet; a person who approves a consent they should not have; an operator who lists the
      digests of an app they do not control. Like App Attest it proves the app and the phone, not the person, and the
      device keys the app registers afterwards stay the app's word (above).
    - **Revocation** (`internal/gatekeeper/androidstatus.go`). Leaked factory attestation keys ("keyboxes") forge any
      chain, a locked and verified boot included, so the hub checks every certificate of a chain against Google's
      attestation status list, `https://android.googleapis.com/attestation/status`. Only a hub with the Android app and
      app connect on fetches it, and it is the hub's only call to Google: at start (the start does not wait for it),
      then by the answer's `Cache-Control` (max-age less `Age`), never sooner than 1 hour and never later than 24 hours,
      6 hours without a max-age; once a list is in, conditionally (`If-None-Match`, `If-Modified-Since`; a `304` keeps
      it). Why these numbers: Google says the header tells how often to fetch, and that it revokes a leaked key within
      several days of finding it, so at most a day of delay adds little to that; the hour keeps a short or missing
      max-age from making the hub fetch a list of megabytes over and over.
    - **It fails closed.** Until a list has loaded, every certificate counts as revoked: Android app connect is
      refused (`400 attestation_invalid`, the gatekeeper's one answer), and the hub logs, at most once a minute,
      `android app connect refused: Google's attestation status list has not loaded yet` with the last fetch error. A
      failed fetch is retried after 30 seconds, doubling up to 15 minutes (longer when the answer's `Retry-After` asks,
      up to an hour), each failure logged as a warning.
    - **The last list stays.** A failed refresh (the network, an answer other than `200`, a body that is no list, more
      than 32 MiB, a redirect to `http` or to another host, more than 3 redirects) keeps the last list and logs a
      warning with its age; past 48 hours (two ceilings) the line is an error, "stale": revocations Google published
      since are not applied. A stale list still refuses everything it names. Failing closed then would lock every
      Android phone out for an outage of Google's or of the hub's network, which the operator should see in the log and
      fix instead.
    - **An empty list never replaces one with entries.** Google's list has named leaked keys for years; an empty one is
      a glitch on the way, and taking it would drop every revocation until the next refresh. The hub keeps the last
      list, logs an error ("came back empty") and tries again as after any failure. An empty first list is taken:
      there is nothing to keep.
    - `REVOKED` and `SUSPENDED` both refuse. The gatekeeper parses the list (`auth.ParseAndroidStatusList`); the hub
      keeps it in memory only and swaps it atomically, and stores nothing of it.
    - **Never set `FH_APP_ATTEST_APP_IDS=none` to let Android in.** It switches App Attest off for the iPhone app, and
      the Android app does not need it: its digests turn its own proof on. With an Android app the hub refuses to start
      with `none`: every exchange then needs an attestation, which the iPhone app, told by discovery not to attest,
      would not send.
    - The discovery document's gatekeeper part says `"android_key_attestation": true` only while it is on; a hub
      without the Android app serves the iPhone's document byte for byte, and fetches nothing.
  - The discovery document says `"app_connect": true` in its gatekeeper part.
- **A wrong `FH_APPLE_APP_IDS`** names someone else's app for universal links and passkeys of this domain: that app
  could then open `/join` links and use the domain's passkeys on its users' devices. Only the operator sets it, in
  `.env`; leave it empty unless you build the app yourself with this hub's domain in its Associated Domains. The
  published app has none, so the file reaches nothing of it.

### Admin commands

All run over the admin socket (so whoever runs them is the operator). `rotate-identity` publishes before
signing. `status` prints no secret. `admin.cloudflare.connect` and `admin.cloudflare.disconnect` are system entries.
`module install` is the superadmin's Admin → Install a module without the passkey (the socket is the operator's
anyway): the same plan, the same allowlist and checks in the deployer, the same `module.deploy` audit entry with no
person; it sends no secret (a module's secrets are set in the admin afterwards) and prints only the deployer's job, whose
log has secret values redacted.

### Cloudflare Tunnel

Only the cloudflared CLI, no API token of the operator's. The account certificate (`cert.pem`) exists only in a
temporary HOME under the hub's `/tmp` tmpfs and is removed on every way out; only the tunnel's own credentials stay, in
`data/tunnel` (0700, files 0600). cloudflared gets three environment variables, never the hub's; the host name must
match a strict pattern and `FH_PUBLIC_URL`; an existing DNS record is never replaced without `--overwrite-dns`. The
login link goes to the operator's terminal only. `cloudflare disconnect` reads the token inside a fresh certificate
once and sends it only to Cloudflare's API, in an `Authorization` header, to delete the host's CNAME to the tunnel;
it never prints or logs it, and deletes the certificate as connect does. **Edge rules** (INSTALL.md): a Cache Rule that bypasses the cache for
`/api/*`, `/oauth/*`, `/mcp/*` and `/.well-known/*`, with a `curl -I` check; the gateway's `no-store` is
the first line, the rule the second. A manual dashboard step.

### The stack (`deploy/`)

- No published ports in tunnel mode; proxy and Caddy mode publish `127.0.0.1:${FH_PORT}` only (Caddy listens on the
  host itself). `fh-core` (hub and Mongo) is
  `internal: true`; modules never join `fh-edge` or `fh-core`; the deployer sits on `fh-deploy` (git egress) with no
  listener. The three OAuth switches are passed to the hub from `.env`.
- hub: uid 10001, read-only root, tmpfs `/tmp` (noexec, nosuid), `cap_drop: ALL`, `no-new-privileges`, distroless
  image. cloudflared: hub's uid, read-only root, no capabilities, `data/tunnel` read-only.
- Memory and pids limits: hub 256 MiB and 256 pids, Mongo 2 GiB and 512, deployer 1 GiB and 256, cloudflared 256 MiB
  and 128, so a runaway service is stopped by its own limit, not by the host's OOM killer. Live use is a fraction of
  these (hub about 16 MiB, Mongo about 330 MiB).
- Mongo: read-only root with a tmpfs `/tmp`, `cap_drop: ALL` and `no-new-privileges`. Its entrypoint starts as root, so
  it keeps `CHOWN`, `DAC_OVERRIDE` and `FOWNER` (the ownership of `/data/db`) and `SETUID` and `SETGID` (the switch to
  the mongodb user); mongod itself runs with no capabilities. `--auth` with a replica-set keyfile (0400); the root user
  is used only by the health check, whose script (`rs-health.js`) signs in with the password from the container's
  environment, so it is never on a command line; the hub has its own `readWrite` user on `familyhub`; its
  connection string is `data/hub/mongo.uri` (0600).
- deployer: root (it holds the Docker socket), read-only root, `no-new-privileges`, tmpfs HOME. It mounts the whole
  stack, `.env` included, to find its own host path; that is why the stack folder must stay root-only.
- `install.sh`: `umask 077`; `.env` 0600; passwords from `/dev/urandom`; `.env.example` ships the Mongo passwords
  empty, so a `.env` copied from it does not start (compose refuses them). The GitHub token enters git through
  `GIT_CONFIG_*` environment variables as an HTTP header (never a URL, argument or `.git/config`), is kept only in
  `data/deployer/github-token` (root, 0600) and later read by a credential helper; it is optional (only private
  module repos need it), and INSTALL.md asks for a fine-grained one, Contents read-only on those repos, with an expiry. `run/` is `root:10001` 0750.
  It checks out the hub's latest release tag `vX.Y.Z`, not the tip of `main`, unless `--ref` names another.
  Files inside a folder a container's user owns (`data/hub/mongo.uri`, the Mongo keyfile) are written and chmodded
  as that user through `setpriv`, never by root, and a symlink there stops the script.
  Images are pinned by tag and digest; build contexts exclude `.git`, `node_modules`, `run`, and env files and `data`
  directories at any depth. The web build runs `npm ci --ignore-scripts`.
  The hub and deployer Dockerfiles carry no BuildKit cache mounts.
- Caddy mode: `fh-caddy` (image pinned by digest) runs as root with `cap_drop: ALL` plus `NET_BIND_SERVICE`, a
  read-only root, `no-new-privileges`, 256 MiB and 128 pids; `data/caddy` (certificates, ACME account) is root 0700.
  The Caddyfile reads `FH_PUBLIC_URL` and `FH_ACME_EMAIL` as tokens, so install.sh accepts only a bare
  `https://<host>` and a plain address for them.
- `get.sh` (the one-command installer) runs install.sh with its answers. It downloads over https only: Docker's apt
  key, accepted only with Docker's published fingerprint; the release tag, whose commit must equal the one
  `git ls-remote` names for it (and src/ must be at that commit before anything starts); the official-modules list,
  whose lines must be exact allowlist entries with refs by the deployer's own rules (no ref git would read as an
  option or a range) and whose names are cut to printable ASCII before they reach the terminal; each offered module's
  `hub-module.yaml` alone (a shallow `git clone` with no prompt for credentials), whose declarations are shown with
  control characters dropped. It never pipes a remote script, prints no secret (only the setup link, to the terminal)
  and sends no telemetry; what the hub's commands print from a module's repo or build (a name, a check's message, the
  build log) reaches the terminal without control characters. Installing the official modules is the operator's
  choice ([Y/n] after their declarations, `--no-modules`; `--yes` means yes): it trusts the list's publisher with the
  allowlist, and builds and starts the modules. `data/official-modules` keeps the answer, so a re-run never re-adds a
  module someone removed. The proxy-mode check pins the host to this server's own addresses (`curl --resolve`), so
  another server's answer through the public DNS cannot pass for the hub's.
- Moving or backing up the folder copies every secret: the archive is made under `umask 077` (root's alone), every
  copy that leaves the host is encrypted, the move keeps it in `/root` on both servers and deletes it there, and
  `tar --numeric-owner` keeps the owners (INSTALL.md). The install clone goes into a new `mktemp -d` folder.

### CI and dependencies

- The workflow has `contents: read` only. Every action is pinned by full commit SHA (the version in a comment), and
  checkout keeps no token (`persist-credentials: false`). Dependabot proposes weekly updates for Go (the root and
  `examples/hello`), npm (`web`) and the actions; each is reviewed like code.
- CI installs the web dependencies with `npm ci --ignore-scripts`, runs `npm audit --omit=dev`, and runs govulncheck
  on the root module and on both nested modules.
- `.github/scripts/check-gatekeeper-pin.sh` fails the build when the commit of `@devxpro/mcp-gatekeeper-ui` in
  `web/package-lock.json` is not the commit of the mcp-gatekeeper tag in `go.mod` (resolved on the public repo): the
  SPA's sign-in and consent screens must come from the release the hub embeds. `go.mod` must name mcp-gatekeeper by a
  release tag `vX.Y.Z` (a pseudo-version fails) and must not `replace` it: a commit of a fork can carry the
  upstream's name, a tag only exists on the upstream repo.

### Open

- `docker compose up` that recreates the hub container drops its `fh-mod-<id>` networks until the supervisor joins it
  again (Docker's start event, or at most 10 s).
- The cloudflared container retries until `config.yml` exists (Docker's back-off, up to a minute).
- The hub's release tags are not signed and nothing verifies them: whoever can create or move a `v*` tag in its repo
  picks what install.sh and an upgrade run. Protect `v*` there as for the modules.

## 7. Modules

Modules are third-party code the superadmin chooses to run. The hub and the deployer constrain them (sections 3 and 5:
the identity token, the gateway, the sandbox profile, the firewall); what a module does inside its own container is its
author's responsibility. [CONTRACT.md](CONTRACT.md) lists what a module must do: verify the hub-signed identity token on
every request but `GET /healthz`, keep each family's data apart by the token's account claim, keep secrets and setup
values out of logs (and, as recommended, encrypt them at rest under a per-account key), delete a family's data on `DELETE /hub/v1/account`, and declare the hosts they
talk to (`egress`, documentation only: the hub does not enforce it).

### Accepted or open

- **Isolation between families inside one module rests on that module's code and keys**, not on the hub: a module that
  serves several families holds the data of all of them (the host's root reads everything, as everywhere).
- A module that runs a browser or parses untrusted files can be attacked through them; the sandbox profile and the
  firewall (private ranges, the host and other modules are blocked; the public internet is not) limit what a
  compromised module can reach, not what it can read of its own data.
- `docs/snippets/verify.py` and `verify.rb` check the same things as the Go verifier, including the app rules (`clt` and
  `app` with `scp` `app`) and the public sub-path's `X-Hub-Public`; a module written without them knows neither.

## 8. What to read next

- The module contract: [CONTRACT.md](CONTRACT.md). Installing and operating the stack: [INSTALL.md](INSTALL.md).
- How the suites are run: [TESTING.md](TESTING.md). The web app's design: [DESIGN.md](DESIGN.md).
