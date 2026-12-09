# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added

- **The push relay** (`cmd/pushrelay`, [docs/PUSH.md, "The relay"](docs/PUSH.md#the-relay)): a small stateless server
  that sends Apple's alert and VoIP pushes to the official app with the developer team's APNs key, on behalf of any hub
  that signs its requests with its own Ed25519 key.
  - `POST /v1/send` answers Apple's own status, or the relay's refusal (`unauthorized`, `bad_request`, `topic`, `env`,
    `too_large`, `rate_limited`, `refused`, `apns_unreachable`); `GET /v1/info` (version, topics, environments) and
    `GET /healthz`.
  - It sends only the hub's own sealed payload shapes (VoIP: `r` and `s`; alert: the hub's `aps` with `r` and `s`), so a
    stranger's key can make no words, link or sound of its own; only the environments its key serves (`env` refusal,
    Apple's environment errors included); and a signature once.
  - Limits per client address (new addresses start with 10; IPv6 per /64 and per /48), per hub key, per device token
    and per hub key and device token (one hub spends at most half of a device's budget); an address or a key whose
    pushes are mostly `BadDeviceToken` is refused for an hour; every table is capped. Only the configured topics; logs
    carry hashes of the hub key and the token, never a payload or a whole token; nothing is written to disk.
  - Settings: `PUSHRELAY_APNS_KEY_FILE`, `PUSHRELAY_APNS_KEY_ID`, `PUSHRELAY_APNS_TEAM_ID`, `PUSHRELAY_TOPICS`,
    `PUSHRELAY_ENVS`, `PUSHRELAY_LISTEN`, `PUSHRELAY_TRUSTED_PROXIES`.
  - `deploy/pushrelay/`: its image, a compose project with its own Cloudflare tunnel (cloudflared as a user of its own,
    apart from the APNs key's), `GOMEMLIMIT`, and how to run it.
- `internal/pushrelay.Client`, the hub's client of a relay, which the hub's notification service sends through.
- **Pushes and calls for every module** (the hub's notification service, [docs/PUSH.md](docs/PUSH.md),
  [CONTRACT.md, "Notifications"](docs/CONTRACT.md#notifications)): a module that declares `notify` writes alerts and
  calls into its outbox, and the hub delivers them to the people's iPhones and Apple Watches through the official app.
  - The hub polls the outbox of every running module with `notify` (`GET /hub/v1/outbox?wait=25`, scope `outbox`, one
    request at a time), stores each item once by (module, id) for 7 days and acknowledges it, checks it (the kind, the
    rules of an item, the module switched on and visible, an active person of the account, the person's switch, 12
    calls and 30 alerts per person per module and 600 items per module in 10 minutes), seals it for each device of the
    person (ChaCha20-Poly1305 with the device's key) and sends it through the push relay, signed with the hub's own
    `data/hub/keys/push-relay.key`. Every item gets a result (`POST /hub/v1/notify/result`, scope `notify`), retried
    for a day.
  - The app's device API: `PUT/GET/PATCH/DELETE /api/me/devices[/{device}]` (registering only from the app's own
    session; 8 devices per person; the seal key stored sealed with `settings.key`, the device's secret as SHA-256),
    `POST /api/me/devices/{device}/test`, and the device's own token update and delete with its secret.
  - The person's switches per module and kind: `GET /api/me/notify`, `PUT /api/me/notify/{module}`.
  - The public call API: `GET /api/notify/public/v1/calls/{call}?cap=`, `POST …/answer`, `POST …/decline`, with a
    capability per device and call; ringing, then answered, declined or missed.
  - A device is bound to the passkey of the session that registered it and dropped once that passkey is gone; a person
    who leaves loses their devices and switches, and their open items end `refused`.
  - Settings `FH_PUSH_RELAY` (default `https://push.devxpro.net`, or `off`) and `FH_APP_BUNDLES`; the discovery
    document says `"push": true|false`.
  - New collections `notify_devices`, `notify_switches` and `notify_items`, made at the start.
  - Hardened after a security review: the intake is bounded per module (at most 100 items at once, then 60 a minute,
    only those acknowledged; no polling past 500 open items); each module's results go through a loop of its own
    (5 s each) and the modules take turns in the due queue; texts are cleaned of control and format characters; the
    payload is encoded without HTML escaping, so every item within the contract fits the push; devices register only
    for an environment the relay serves (`GET /v1/info`, 409 `env_unsupported`), and the relay's `refused` pauses only
    that environment; a token registered by another person's device only clears that token on the older device; the
    8-device limit holds under parallel registrations (a slot per device); alerts carry a collapse id and `t0`, every
    push an apns-id per notification and device (delivery is at least once, devices deduplicate by `id`); the call
    capabilities have a key of their own, `data/hub/keys/call-cap.key`; devices of a deleted passkey are dropped
    within a minute; the switches, the module and the membership are checked at every round; at most 10 urgent alerts
    per person per module an hour; a call request with a valid capability is never rate-limited, and the address
    table makes room instead of refusing; `FH_PUSH_RELAY` with a path is refused at the start.

## [1.7.0] - 2026-12-09

### Changed

- **The web app speaks all 14 languages** (English, Russian, Ukrainian, German, Polish, Spanish, French, Italian,
  Brazilian Portuguese, Dutch, Turkish, Arabic, Simplified and Traditional Chinese), not only Russian and English.
  - The detection is as before: the choice saved on the device (Family → Language) wins, else the first browser language
    that is one of the 14, else English. An iPhone home-screen app that reports only English still gets Russian.
  - The hub's own texts are complete in every language; a module's texts come from its manifest.
- The hub's version is 1.7.0.

## [1.6.0] - 2026-12-09

The iPhone app connects to any hub through the hub's own web page, with no domain built into the app (MCP Gatekeeper
v0.6.0, [app connect](https://github.com/devXpro/mcp-gatekeeper/blob/main/docs/NATIVE.md#app-connect)), and the hub
accepts the connection only from a genuine copy of an allowed app (App Attest).

### Added

- **App connect** switched on (`AppConnect: true`).
  - `POST /api/me/app-connect` and `POST /api/auth/app-connect/token` are mounted. The first counts against the
    per-person write limit, like every `/api/me` write.
  - The discovery document says `"app_connect": true` in its gatekeeper part.
- **`/connect-app`**, the page the app opens in a system browser sheet (`/connect-app#c=<challenge>&s=<state>`).
  - The hub's client routes answer it, and the gatekeeper's UI package renders it.
  - It needs `FH_APP_SCHEME`.
  - The page is served only for the app's own navigations: when `Sec-Fetch-Site` is `none`, `same-origin` or absent.
    Any other navigation gets a small, script-free "Start again in the app" page (`403`, `Vary: Sec-Fetch-Site`),
    styled by a `<style>` element its own CSP allows by hash. `/join` is not gated.
- **App Attest at the app connect exchange:** the hub accepts the exchange only from a genuine copy of an allowed iOS
  app. Discovery says `"app_attest": true`.
  - `FH_APP_ATTEST_APP_IDS`: the default is the official app; `none` switches the check off.
  - `FH_APP_ATTEST_DEVELOPMENT`: `on` or `off`, default `off`.
  - Both are in `deploy/compose.yml` and `deploy/.env.example`.
- **Docs:** docs/INSTALL.md and docs/SECURITY.md describe app connect, the PKCE callback with its issuer, App Attest,
  the residual risks and the audit names (`auth.app-connect.approve`, `auth.app-connect.exchange`).
- **Tests:**
  - Go: the discovery document, the routes and the gate, and the settings.
  - The real hub end to end: `TestEndToEndAppConnect` with App Attest off, and `TestEndToEndAppAttest` (an exchange
    without an attestation gets `400 attestation_invalid`).
  - The Playwright smoke: approve on `/connect-app`; the navigation to `<scheme>://connect?code=…&state=…&iss=…`; the
    exchange with the verifier (`200`) and with a wrong one (`404`); the app buttons' new rules.

### Changed

- `go.mod` and the web app's gatekeeper UI package move to `mcp-gatekeeper` v0.6.0 (2ea5036).
- The app buttons follow the UI package's new rules:
  - none on the first screen of `/join`, in the device-link sheet or for recovery;
  - "Open in the app" on the done screen and "Connect the app" on the Passkeys page, on iPhone and iPad only;
  - a QR code of the app link on a desktop.
- `FH_APPLE_APP_IDS` (the apple-app-site-association) is optional and only for apps an operator builds with this hub's
  domain built in. The published app does not need it; the feature stays.
- docs/INSTALL.md no longer describes the retired "paste" hint or the device-link sheet's app buttons.
- The hub's version is 1.6.0.

[Unreleased]: https://github.com/devXpro/family-hub/compare/v1.7.0...HEAD
[1.7.0]: https://github.com/devXpro/family-hub/compare/v1.6.0...v1.7.0
[1.6.0]: https://github.com/devXpro/family-hub/compare/v1.5.0...v1.6.0
