# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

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
