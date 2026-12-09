# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## 1.6.0 (unreleased)

### Added

- **App Attest at the app connect exchange:** the hub accepts the exchange only from a genuine copy of an allowed iOS
  app (`mcp-gatekeeper` v0.6.0). `FH_APP_ATTEST_APP_IDS` (default the official app; `none` switches it off) and
  `FH_APP_ATTEST_DEVELOPMENT` (`on` or `off`, default `off`) are described in docs/INSTALL.md and docs/SECURITY.md.
  Discovery says `"app_attest": true`.

### Changed

- The web app's gatekeeper UI package and `go.mod` move to `mcp-gatekeeper` v0.6.0 (2ea5036): the
  `/connect-app` page's callbacks carry `iss`, the grant lives 2 minutes, and the other fixes of the security review.
- The static "Start again in the app" page of `/connect-app` styles itself with a `<style>` element that its own CSP
  allows by hash; it was styled by inline attributes that the CSP blocked. It stays script-free.
- docs/INSTALL.md: the `FH_APP_NAME` row no longer mentions the retired "paste" hint, and says that app connect needs
  `FH_APP_SCHEME`.
- The hub's version is 1.6.0.

## [Unreleased]

Planned as v1.6.0: the iPhone app connects to any hub through the hub's own web page, with no domain built into the
app (MCP Gatekeeper v0.6.0, [app connect](https://github.com/devXpro/mcp-gatekeeper/blob/main/docs/NATIVE.md#app-connect)).

### Added

- **App connect** switched on (`AppConnect: true`): `POST /api/me/app-connect` and `POST /api/auth/app-connect/token`
  are mounted (the first counts against the per-person write limit like every `/api/me` write), and the discovery
  document says `"app_connect": true` in its gatekeeper part.
- **`/connect-app`**, the page the app opens in a system browser sheet (`/connect-app#c=<challenge>&s=<state>`): the
  hub's client routes answer it, and the gatekeeper's UI package renders it. It needs `FH_APP_SCHEME`.
- docs/INSTALL.md and docs/SECURITY.md describe app connect, the PKCE callback, its residual risk and its audit names
  (`auth.app-connect.approve`, `auth.app-connect.exchange`).
- Tests: the discovery document and the routes (Go), the real hub end to end (`TestEndToEndAppConnect`), and the
  Playwright smoke: approve on `/connect-app`, the navigation to `<scheme>://connect?code=…&state=…`, the exchange with
  the verifier (`200`) and with a wrong one (`404`).

- **`/connect-app` only for the app's own navigations:** served when `Sec-Fetch-Site` is `none`, `same-origin` or
  absent; any other navigation gets a small static "Start again in the app" page (`403`, `Vary: Sec-Fetch-Site`).
  `/join` is not gated.

### Changed

- The web app uses the gatekeeper's UI package at the app-connect revision and `mcp-gatekeeper` v0.6.0-rc.2.
- `FH_APPLE_APP_IDS` (the apple-app-site-association) is optional and only for apps an operator builds with this hub's
  domain built in. The published app does not need it; the feature stays. INSTALL.md no longer describes the
  retired "paste" hint and the device-link sheet's app buttons.
