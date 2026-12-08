# HubKit

The core of the Family Hub iPhone app, as a Swift package with no UI and no third-party dependencies: the hub's API
client, its models, sign-in and the fakes that tests and previews use. Today it holds the client, models, discovery,
module icons and fakes, and the sealed fields (below); sign-in and links arrive with their own work package.

It builds for iOS 26 and macOS 26, so its tests run on the Mac without a simulator:

```sh
swift test --package-path ios/HubKit
```

## Sealed fields

`Sources/HubKit/Sealed` seals the values of a module's sealed setup fields as the web app does
(`web/src/lib/sealed.ts`; [docs/CONTRACT.md](../../docs/CONTRACT.md#sealed-fields)).
`Sealed.seal(value, to: key, for: target)` takes the module's `SealKey` from its setup state and a `SealTarget` (module,
account, person, field) and gives `sealed.v1.<kid>.<base64url>`, the only form the hub passes on. It throws
`SealError.key` (no key, or one the app must not encrypt to: send nothing) or `.tooLong` (over `Sealed.maxSealedBytes`,
318 bytes of UTF-8).

- A key passes the hub's checks (`sealed.CheckKey`) or none: `RSA-OAEP-256`, a kid of 1-64 `[A-Za-z0-9_-]`, and an
  SPKI of RSA 3072 with e = 65537, whose DER is read strictly.
- Apple's frameworks have no RSA-OAEP that takes a label, so `OAEP.swift` writes out the EME-OAEP encoding (RFC 8017
  §7.1.1, SHA-256 and MGF1-SHA-256) with CryptoKit's SHA-256 and a seed from `SecRandomCopyBytes`; only raw RSA comes
  from Security.framework. The buffers that hold the plaintext are wiped after use. HubKit never decrypts.
- The tests decrypt with the TEST-ONLY key of `pkg/contract/sealed/testdata` (raw RSA and an OAEP decoder of their
  own) and check round trips, the refused keys, the WebCrypto vector, Security.framework's own OAEP (with an empty
  label) and known answers from Go's `rsa.EncryptOAEP` (`Tests/HubKitTests/Sealed/Fixtures`; `OAEPTests.swift` says
  how they were made).
- `pkg/contract/sealed/testdata/swift-vector.json` is sealed by HubKit and opened by Go's `TestSwiftVector`. To make it
  again: `FH_WRITE_SWIFT_VECTOR=1 swift test --package-path ios/HubKit --filter writeTheSwiftVector`
  ([docs/TESTING.md](../../docs/TESTING.md)).

## The client, models, discovery, icons and fakes

The contracts are the gatekeeper's `docs/NATIVE.md` (transport, sessions, links, recovery, discovery, errors) and the
web's code for the rest (`web/src/lib`, the gatekeeper UI's `ui/src/lib`).

| Folder | What lives there |
|---|---|
| `Client/` | `HubAPI` (every call the app makes, typed), `HubClient` (it, over HTTPS), `HubError` and `HubErrorText`, `ClientIdentity` (the User-Agent), `HubOrigin`, the session store and the saved hubs |
| `Models/` | Codable models of every answer and request body, keys spelled out (no key strategy: setup values and secret names pass unchanged) |
| `Discovery/` | `GET /.well-known/family-hub` and the app's verdict on it |
| `Icons/` | `PNGCheck`, `IconCache`, `ModuleIcons` and `TilePalette` |
| `Fakes/` | `FakeHub`, a whole hub in memory for previews and tests |

**`HubClient`** is an actor, one per hub, on the `public_url` from discovery. Its URLSession keeps no cookies
(`httpShouldSetCookies = false`, no cookie storage, no cache) and follows no redirect. Every write sends
`<csrf_header>: 1`; an authenticated request sends `Authorization: Session <token>`; every request sends
`FamilyHub/<version> (<model>; iOS <version>)`, which the app builds with `ClientIdentity` (HubKit reads nothing from
the bundle). Times are RFC 3339 (any fraction read, milliseconds written).

**Sessions.** `loginFinish` and `registerFinish` send `"session_transport": "header"` and keep the answer's session;
`revokeOtherSessions` and `deletePasskey` replace it with the rotated one; `logout`, deleting the current session,
deleting the account and any `401 no_session` drop it. The token never leaves the client.

- `KeychainSessionStore`: a generic password per (hub origin, person id), service `com.devxpro.familyhub.session`,
  account `<origin> <person id>`, `kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly`, never synchronizable. Never
  logged: `StoredSession` and `SessionToken` print without the token.
- `SavedHubs`: the hub switcher's records (origin, name, person, last used), nothing secret, as one JSON value in
  `UserDefaults` under `fh.savedHubs`.

**Errors.** `HubError.code` is the hub's `error` (`no_session`, `step_up_required`, `forbidden`, `access_ended`,
`recovery_refused`, `module_off`, `not_found`, `conflict`, `invalid`, `rate_limited` with `retryAfter`, `upstream`
with `module` and `reason`, `internal`, any other as `.other`), or HubKit's own: `offline` (no network),
`unreachable` (no answer, or not the hub's JSON: a proxy's page, a captive portal, a redirect) and `bad_answer` (JSON
of the wrong shape). The caller handles `no_session` (sign in again) and `step_up_required` (step up), then repeats
the request once. `HubErrorText` maps a code to the web's string key and its English and Russian words.

**Discovery.** `Discovery.check(linkOrigin:identity:)` fetches the document and decides, in this order:
`.notAHub` (not a document, no https `public_url`, another session scheme), `.originMismatch` (the link's origin is not
`public_url`), `.hubTooOld` (`404`, or `api_level` / `native_level` below the app's minimum), `.appTooOld` (a level
above the highest the app knows: the hub broke compatibility with this app), `.notAllowed` (`native_sessions` false),
`.ok`. The levels the app knows are `DiscoveryRequirements` (1 and 1 today).

**Icons.** `ModuleIcons` reads `GET /api/account/icons`, fetches `/api/account/icons/{id}?v=<hash>`, checks the bytes
against the hash (the first 8 bytes of SHA-256) and against `PNGCheck` (at most 128 KiB, square, 64 to 512 pixels,
every chunk's CRC, nothing after `IEND`, decodes in full), and caches them by hash in memory and on disk. A module
without an icon, or with a refused one, gets the colour tile: `TilePalette.color(for: id)` is the web's FNV-1a over the
id's UTF-16 units into the same 8 colours (`TileColor.lightRGB`/`darkRGB`, the same in both).

**FakeHub** implements `HubAPI` in memory with the web mocks' data (`web/src/mocks`: the same scenarios by name, the
same made-up families, modules, jobs and alerts) and the native additions (sessions, device and recovery links, the
recovery notice). `FakeHub.Conditions` switches the global states: offline, unreachable, the discovery answer (too old,
app too old, not allowed), access ended, no access; `endSession()` signs out, `expireStepUp()` / `grantStepUp()` move
the step-up, `latency` slows answers for previews, and `now` drives the jobs' steps.
