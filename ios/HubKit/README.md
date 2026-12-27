# HubKit

The core of the Family Hub iPhone app, as a Swift package with no UI and no third-party dependencies: the hub's API
client, its models, sign-in and the fakes that tests and previews use: the client, models, discovery, module icons and
fakes, the sealed fields, and sign-in and links (below).

It builds for iOS 26, watchOS 26 (the watch app) and macOS 26, so its tests run on the Mac without a simulator:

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
| `Client/` | `HubAPI` (every call the app makes, typed), `HubClient` (it, over HTTPS), `HubError` and `HubErrorText`, `ClientIdentity` (the User-Agent), `HubOrigin` (the one rule for a hub's address, below), the session store and the saved hubs |
| `Models/` | Codable models of every answer and request body, keys spelled out (no key strategy: setup values and secret names pass unchanged) |
| `Discovery/` | `GET /.well-known/family-hub` and the app's verdict on it |
| `Icons/` | `PNGCheck`, `IconCache`, `ModuleIcons` and `TilePalette` |
| `Push/` | Devices, switches, the sealed push payload, the device entries in the Keychain and the public call API ([below](#pushes-calls-and-tabs)) |
| `Tabs/` | A module's tab: `ModuleTab`, `TabIcons`, `TabDocument` |
| `Live/` | A live session's viewer (docs/CONTRACT.md "Live sessions"): `LiveWire` (ids, the hub's `session`, `meta`, `state`, frames, the inputs' JSON), `LiveConnection` (the WebSocket, close codes as events), `LiveFrameDecoder` and `LiveFrameQueue` (JPEG only, bounded, newest wins) |
| `Snapshot/` | `HubSnapshot` (the last good answers of a hub and person, nothing secret) and `SnapshotStore` (an actor: one protected, never backed up, schema-versioned and bounded file each, named with a keyed hash under the install's salt; [Snapshots](../README.md#snapshots)) |
| `Fakes/` | `FakeHub`, a whole hub in memory for previews and tests |

**`HubClient`** is an actor, one per hub, on the `public_url` from discovery. Its URLSession keeps no cookies
(`httpShouldSetCookies = false`, no cookie storage, no cache) and follows no redirect. Every write sends
`<csrf_header>: 1`; an authenticated request sends `Authorization: Session <token>`; every request sends
`FamilyHub/<version> (<model>; iOS <version>)`, which the app builds with `ClientIdentity` (letters, digits, space, `.`, `,`, `_` and `-` only in the model and system parts: any other character becomes `-`; HubKit reads nothing from
the bundle). Times are RFC 3339 (any fraction read, milliseconds written).

**Sessions.** `loginFinish` and `registerFinish` send `"session_transport": "header"` and keep the answer's session;
`revokeOtherSessions` and `deletePasskey` replace it with the rotated one; `logout`, deleting the current session,
deleting the account and any `401 no_session` drop it. The token never leaves the client.

- `KeychainSessionStore`: a generic password per (hub origin, person id), service `com.devxpro.familyhub.session`,
  account `<origin> <person id>`, `kSecAttrAccessibleWhenUnlockedThisDeviceOnly`, `kSecUseDataProtectionKeychain`, never synchronizable. Never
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
`.notAHub` (not a document, no https `public_url`, another session scheme, an `rp_id` that is neither the host of `public_url` nor a parent domain of it at a label boundary), `.originMismatch` (the link's origin is not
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
recovery notice, and `Me.pendingRecovery` in the `pending-recovery` scenario). The `demo` scenario (`FakeHubDemo.swift`) is the English family of the app's «Try the demo»: Alice, Bob, Bella, Riley and Dana, with modules, tabs and an install catalogue of their own (`FakeCatalog`; the other scenarios keep the web mocks').
`FakeHub.Conditions` switches the global states: offline, unreachable, the discovery answer (too old,
app too old, not allowed), access ended, no access, a connection revoke that needs a step-up (`revokeNeedsStepUp`); `endSession()` signs out, `expireStepUp()` / `grantStepUp()` move
the step-up, `latency` slows answers for previews, and `now` drives the jobs' steps. Scenarios of its own: `app-key-only`
(a person whose only way in is the app's key), `recovery-live` (live recovery links for a member and an owner) and
`plan-problems` (a plan with fatal findings, and a plan that fails with `502 upstream`). Like the hub, it shows a member
no pending invites and refuses them to create one, and puts a row's `recovery` only where the viewer may recover the
person.

**`recovery` on a member or owner row** is a `RecoveryState`, because the hub sends the key only when the viewer may
recover that person: absent is `.notAllowed`, `null` is `.allowed(nil)` (no live link), an object is
`.allowed(link)`; `isAllowed` and `link` read it.

## Sign-in and links

The contract is the gatekeeper's `docs/NATIVE.md`: "The app authenticator", "The test vector", "Links, QR codes and
app links". No domain is built into the app: every hub signs in with the app authenticator. `Sources/HubKit/Auth` signs in; `Sources/HubKit/Links` reads links. Neither
does HTTP: a begin's `WebAuthnOptions` (from `HubAPI`) goes in, and the credential JSON for the matching finish comes
out as `Data`.

**`HubLink`** is the app's one link parser, for links the system hands over (`init(url:appScheme:)`), QR codes and pasted text
(`init(parsing:appScheme:)`):

- `https://<host>[:port]/join#…t=<token>` gives `.join(hub:token:)`: `https` only, no userinfo, the path exactly
  `/join`, `t` exactly once in the fragment with 43 base64url characters; a query is ignored.
- `<scheme>://open?hub=<https origin>[&kind=invite|device|recovery|connect]` gives `.open(hub:kind:)` and **never a token**: a
  `t`, any other parameter and the fragment are ignored. `hub` is `https://host[:port]` and nothing more.
- Everything else throws `HubLink.ParseError`. Input must be visible ASCII, and the host follows `HubOrigin`'s rule
  (below). The hub comes back as the canonical `HubOrigin`; `HubLink.origin(_:)` applies the same rule to one origin
  (no path at all, not even `/`). `HubLink.Token` prints redacted.

**`HubOrigin`** is the one rule for a hub's address (a link's, discovery's `public_url`, a saved hub, a key's origin),
read byte by byte: **nothing is decoded**, no percent-escape and no punycode. `https` only; a host of 2 or more ASCII
DNS labels (`[a-z0-9-]`, 1-63 each, no leading or trailing hyphen, at most 253 bytes, the last starting with a letter),
lowercased; no IP address (dotted, hex, a bare number, `[...]`), no `%`, no trailing dot, no user info; an optional
port of 1-65535 without a leading zero (`:443` is dropped); after it nothing, or one `/`. An internationalized host
stays its `xn--` text (the app shows and compares the ASCII form only, so a look-alike can't hide as the letters it
imitates). `url` is built at construction, never force-unwrapped.

**`AppAuthenticator`** is the app as its own WebAuthn authenticator, one per hub:

- `RelyingParty(discovery:)` (or `(id:origin:)`) is the hub: the RP ID and `public_url`, which must be canonical and
  under the RP ID. The authenticator signs only for that RP ID and origin, and never with a key made for another one. A key's identity is (origin, RP ID, user handle): it never replaces, deletes or commits a key of another origin.
- `register(options:reason:)` refuses another `rp.id`, no ES256 (`-7`) and an excluded credential it holds
  ("already connected") before asking anything; then Face ID; then a P-256 key, a 164-byte `authenticatorData`
  (flags `0x45`), the 77-byte COSE key and the 194-byte `attestationObject` (`fmt: none`), byte for byte as NATIVE.md
  says. The new key is kept **pending**: `commit(_:)` once the finish succeeded (the person's other keys for the same origin go
  then), `discard(_:)` when the hub refused it; after a lost answer, neither, and sign-in prefers the newest key.
- `signInCandidates(options:)` lists one key per person; `assert(options:key:reason:)` signs with the only one, or the
  one passed in: a 37-byte `authenticatorData` (flags `0x05`, count 0) and a DER ECDSA signature over
  `authenticatorData || SHA-256(clientDataJSON)`. A step-up signs only with a listed key ("no key of this server").
  When `assertion.key.isPending`, a finish that succeeded means `commit`, one refused with `invalid` means `discard`.
- Face ID (or the passcode) comes before every key is made or used: `DeviceOwnerVerifier`
  (`.deviceOwnerAuthentication`, a fresh `LAContext` each time), behind the `UserVerifier` protocol so tests use a fake.
  UV is set only after it.
- `PasskeyError` says why nothing came out.

**`KeychainAppKeyStore`** keeps one generic password per key in the iCloud Keychain: service
`com.devxpro.familyhub.app-authenticator`, account the credential id (base64url), the raw P-256 scalar as the secret,
`kSecAttrSynchronizable`, `kSecAttrAccessibleWhenUnlocked` (not readable while the phone is locked; it still syncs), and a JSON record of the RP ID, origin, user handle,
names, creation time and pending state in `kSecAttrGeneric`. `InMemoryAppKeyStore` is for tests and previews.

**Every key, and forgetting a hub.** `AppKeyStore.allKeys()` lists the keys of every hub (the welcome screen's "your hubs"
are the distinct origins of `AppAuthenticator.allKeys(in:)`, newest first); `AppKeyStore.deleteKeys(origin:)` and
`AppAuthenticator.forgetKeys()` delete every key of one origin and leave the other hubs' keys alone, even under the same
RP ID.

**Tests.** `swift test` cannot reach the iCloud Keychain on a Mac (the test runner has no Keychain entitlement:
`errSecMissingEntitlement`), so the real store's attributes are checked as data and its queries run against the login
keychain (not synchronizable, a service of the test's own, deleted afterwards); those tests skip where that keychain
takes nothing. The synchronizable store itself needs an app-hosted test with a Keychain entitlement.

**The test vector.** `Tests/Fixtures/app-authenticator.json` is the gatekeeper's `auth/testdata/app-authenticator.json`,
copied verbatim. `AppAuthenticatorVectorTests` builds the same registration and assertion from the same fixed inputs,
checks every byte against the layouts, matches every field but the randomized `signature` against that file, and
verifies the gatekeeper's signature. To hand the gatekeeper ours (same shape, our own signature):

```sh
HUBKIT_APP_AUTH_VECTOR_OUT=/tmp/app-authenticator-ios.json \
  swift test --package-path ios/HubKit --filter writesTheVectorForTheGatekeeper
# then, in the gatekeeper's checkout:
GK_APP_AUTH_VECTOR=/tmp/app-authenticator-ios.json go test ./auth -run TestAppAuthenticatorVector
```

## App connect

The contract is the feature's own (the gatekeeper's `docs/NATIVE.md`, "App connect"): the app opens the hub's page in
an `ASWebAuthenticationSession`, the person signs in there with their own passkey, and a one-time code comes back
through the sheet's callback (OAuth for native apps, RFC 8252, with PKCE). `Sources/HubKit/Auth/AppConnect.swift` holds
the pure parts; none of it opens a sheet.

- **Use it when** discovery says `gatekeeper.app_connect` (`DiscoveryDocument.Gatekeeper.appConnect`; a missing key is
  `false`). The levels and verdicts do not change.
- **`AppConnectPKCE.make()`**: `verifier` (32 random bytes, base64url, 43 characters), `challenge`
  (`base64url(SHA-256(verifier))`, RFC 7636 Appendix B is a test) and `state` (16 random bytes, 22 characters). The
  verifier prints redacted; it goes only to the exchange.
- **`AppConnect.sheetURL(hub:pkce:)`** is `<origin>/connect-app#c=<challenge>&s=<state>`, and
  **`AppConnect.sheetURL(joining:pkce:)`** is `<origin>/join#t=<token>&c=<challenge>&s=<state>` for a parsed one-time
  link (nil for an `open` link, which has no token). The values travel in the fragment.
- **`AppConnectCallback(url:appScheme:expecting:issuer:)`** reads
  `<scheme>://connect?code=<43>&state=<s>&iss=<origin>` and `<scheme>://connect?error=cancelled&state=<s>&iss=<origin>`
  strictly (scheme and host case-insensitive; no path, fragment, user info or port; exactly three parameters, none
  twice; a code of 43 base64url characters; a state of 16-64; an `iss` that is an `https` origin, percent-encoded once,
  read with `HubLink.origin`'s byte rule). It compares the state with the one the attempt made and the issuer with the
  hub the sheet was opened on, in one step, in this order: a mismatch throws `.stateMismatch` or `.issuerMismatch` and
  gives nothing to use. The issuer (RFC 9207) closes the mix-up: the sheet completes on a navigation to the app's
  scheme from any page it shows, so a hostile hub could bounce it to the person's real hub and collect that hub's
  code. A callback without `iss`, with it twice or malformed is refused. `AppConnectCallback.parse(url:appScheme:)`
  leaves both checks to the caller; `callback.issuer` is the issuer it named.
- **`HubAPI.exchangeAppConnect(code:verifier:attestation:)`** (`POST /api/auth/app-connect/token`, no session, the native headers,
  no `Origin`) answers an `AppConnectToken` (a device-link token and its expiry). Every refusal is `notFound` (a wrong
  verifier does not burn the code), `429` is `rateLimited`. Redeem the token as any device link: `registerBegin`, then
  `AppAuthenticator.register(options:grant:)`, then `registerFinish`.
- **`AppConnectToken`** is that answer and the proof for the one registration that skips the device-owner prompt: it has
  no public initializer and is not `Decodable`, so only `HubClient` and `FakeHub` make one. `register(options:grant:)`
  takes it and asks nothing, because the hub issued the grant only after the person used a passkey on its page within
  the step-up window (so, up to that window plus the grant's 5 minutes and the link's 10 before the key is made); the
  UV flag is set on that basis. `register(options:reason:)` is the ordinary registration and asks first, and so does
  every assertion (sign-in, step-up): every later use of the key asks. There is no flag to pass: no other path can
  skip the prompt, and the tests prove both.
- **App Attest** (`Sources/HubKit/Attest/`; the contract is APPATTEST.md, on top of app connect). Use it when discovery
  says `gatekeeper.app_attest` (`appAttest`; a missing key is false). The attestation is bound to the exchange:
  **`AppAttest.clientData(publicURL:code:verifier:)`** is the UTF-8 of
  `"mcp-gatekeeper-app-connect-v1\n" + public_url + "\n" + code + "\n" + verifier` (the `public_url` is discovery's,
  as it states it), and **`clientDataHash`** its SHA-256; a test pins the bytes. **`AppAttester`** is the protocol
  (`isSupported`, `generateKey()` for Apple's base64 key id, `attestKey(_:clientDataHash:)` for the CBOR object);
  **`LiveAppAttester`** is `DCAppAttestService`; **`FakeAppAttester`** is the test double. **`attester.attest(publicURL:code:verifier:)`**
  makes a new key and attests it, and throws `AppAttestError.unsupported` (the device can't; nothing is made) or
  `.failed` (Apple's service failed: a retry may work). **`AppAttestation(keyID:object:)`** is the result;
  `exchangeAppConnect` sends `key_id` (base64url of the key id's 32 bytes) and `attestation` (base64url of the object)
  when given. A refusal is `400 attestation_invalid` (`HubErrorCode.attestationInvalid`); it does not burn the code.
  `FakeHub`'s `Conditions(appAttest: true)` requires and checks a `FakeAppAttester` object (the key, and the binding to
  the hub, the code and the verifier) before any code check, and audits `attested_app`.
- **`FakeHub`**: `Conditions(appConnect: true)` turns it on in discovery. `issueAppConnectGrant(challenge:person:)`
  stands for the page's approval (it answers the code) and `appConnectCallback(scheme:state:code:)` for the page's
  navigation to the app (a code, or nil for «Отмена»), with the hub's origin as `iss`. The exchange accepts a grant once (a wrong verifier, an unknown,
  a used or an expired code, all `notFound`; at most 5 live grants per person), and its token is a device link for the
  `tokenInfo`, `registerBegin` and `registerFinish` calls.

## Pushes, calls and tabs

The contracts are the hub's [docs/PUSH.md](../../docs/PUSH.md) (devices, switches, the sealed payload, the public call
API) and [docs/CONTRACT.md](../../docs/CONTRACT.md#tabs), "Tabs". Discovery's `push` (`DiscoveryDocument.push`, false
when absent) says whether to offer notifications and calls at all; its `watch_alerts` (`DiscoveryDocument.watchAlerts`,
false when absent, hub v1.9.0) whether the hub takes an Apple Watch's own alert token (an older hub refuses it).

- **Session calls** (`HubAPI`, through the app's one call helper): `registerDevice(id:_:)` (`PUT /api/me/devices/{id}`,
  an app session only; a new device answers its `secret` once), `devices()`, `setDeviceRing(id:ring:)`,
  `deleteDevice(id:)`, `testDevice(id:kind:)`, `notifySettings()` and `setNotify(moduleID:alert:call:)`;
  `tab(moduleID:language:)` (`GET /api/account/modules/{id}/tab?lang=`) and `tabAction(moduleID:language:_:)` (`POST …/tab/action?lang=`). The 409s are
  `pushOff`, `deviceTaken` and `tooManyDevices`; a refused tab action is `422 actionRefused`, whose sentence for the
  person is `HubError.refusal` (show it as plain text). A `HubAPI` that does not implement these answers `notFound`.
- **`PushPlatform`** is `ios`, `watchos`, `android` or `other(String)`: a device of a platform this app does not know
  never fails a device list or the settings, and is written back as the hub wrote it.
- **`PushDeviceEntry`**: what the app keeps per (hub origin, person, platform): a random device id
  (`^[A-Za-z0-9_-]{16,64}$`), a random 32-byte seal key, the platform and, once registered, the device's secret.
  `Codable` (snake_case, the key as standard base64) for the watch's hand-over to the phone; `description` never prints
  the key or the secret. `DeviceRegistration(entry:bundle:env:voipToken:alertToken:)` builds the `PUT` body from it.
- **`KeychainPushKeyStore`**: one generic password per entry, service `com.devxpro.familyhub.push`, account the device
  id, `kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly`, never synchronizable, in the access group the app passes
  (`<team>.com.devxpro.familyhub.shared`, shared with its Notification Service Extension; nil in the tests).
  `entry(deviceID:)` finds the entry of a push's `r`; `makeEntry(origin:personID:platform:)` keeps one per platform;
  `deleteEntries(origin:)` forgets a hub. `InMemoryPushKeyStore` is the fake.
- **`PushOpener(store:bundle:)`** opens a push's `r` and `s` (`open(_:)` takes the push's dictionary): ChaCha20-Poly1305
  with the entry's key and `fhpush1|<bundle>|<device>`, trailing zeros stripped, then the checks: `v` 1, `hub` the
  entry's origin (compared as `HubOrigin`s), `url` https, and for a call (`kind` `call`, or a test with a call field)
  `api`, `cap` (43 base64url), `t0` and `exp` after it, `api` the entry's hub + `/api/notify/public/v1`; an alert may
  carry `t0` (the hub stamps alerts too) but is refused with `exp`, `cap` or `api`. Every refusal is a
  `PushOpenError`. A call comes out as a `PushCall` whose base URL is the **entry's** origin, never the payload's text;
  only the opener and `FakeHub` make one. `PushVectorTests` open every case of `docs/snippets/push-vector.json` and
  fail its refusals.
- **`PublicNotifyClient`** (`PushPublicAPI`): no session, its own ephemeral URLSession, 5 s timeouts.
  `updateTokens(_:voipToken:alertToken:)` and `deleteDevice(_:)` send `Authorization: Device <secret>`;
  `callState(_:)`, `answer(_:)`, `decline(_:)` take a `PushCall`. **`CallRetry`** retries an answer or decline on 408,
  429, 5xx and no answer: 1 s doubling, `Retry-After` up to 60 s, until the call's `answerDeadline` (`exp` + 15 s);
  its clock and sleep are injected in tests.
- **Tabs**: `AccountModule.tab` (`ModuleTab`: `label(_:)` per language, `sfSymbol`) and `TabIcons.sfSymbols`, which a
  test keeps equal to `docs/snippets/tab-icons.json`. `TabDocument` decodes leniently where the contract allows (an
  unknown tone is neutral, an unknown style default); `TabRow.httpsURL` is nil for anything but an https URL whose
  host shows in ASCII.
- **`LinkHost`**: the host shown before a module's link opens (tab rows, notifications): `ascii(_:)` is the lowercase
  ASCII host, an internationalized name as punycode, nil for a percent-escaped host, user info or anything outside
  visible ASCII; `isOrigin(_:_:)` says a link goes to the hub itself (no question then).
- **`PushSeen`**: the notifications already handled, so a duplicate is not shown, acted on or rung twice.
  `PushSeenStore.markFirst(_:until:now:)` on a small bounded list (256 keys, expired ones dropped first);
  `OpenedPush.seenKey` is a hash of the hub and the id. `KeychainPushSeenStore(list:accessGroup:)` is one generic
  password per list (service `com.devxpro.familyhub.push.seen`, after first unlock, never synchronized); a Keychain
  that fails answers "first" (a duplicate beats a lost notification). `InMemoryPushSeenStore` is the fake.
- **`WatchLink`**: what the iPhone app and its watch app tell each other over WatchConnectivity's application context
  (ios/README.md, "The watch"). `WatchReport` (the watch's `WatchDevice`: PushKit token, alert token, optional both
  ways, environment, bundle; and its entries' public parts with a state, `new`, `registered` or `rejected` with the
  `WatchLink.tag` of the refused secret) and `PhoneReport` (each hub with the watch's state there, `on`, `waiting`,
  `phone_off` or `watch_off`, the watch entry's id and, while the watch waits for it, its secret, and `watch_alerts`,
  false when absent; and the `dropped` ids). A malformed entry fails the whole report; `description` never prints a key
  or a secret.
- **`FakeHub`** implements all of it, and `PushPublicAPI`: devices with the hub's rules (bundles, hex tokens, 8 per
  person, `device_taken`, a reinstall takes the tokens over), switches on until set (the `default` seed turns the
  photo album's alerts off, and gives Alice an old iPhone that takes no pushes), test calls and alerts (5 in 10
  minutes), and `notify(moduleID:kind:title:...)`, a module's notification sealed with each device's own key: the
  pushes wait in `sentPushes()` / `takePushes()` (`FakePush.dictionary` is what the app's handlers receive), and a
  call's state follows answers, declines and `exp` + 15 s on the hub's clock. An alert goes to every device with an
  alert token, a watch's too. `Conditions(pushOff: true)` is a hub that sends nothing; `Conditions(watchAlerts: false)`
  acts like hub v1.8.0 (no `watch_alerts`, a watch's alert token refused with 400);
  `Conditions(refusesWatchAlertToken: true)` says `watch_alerts` and refuses it all the same. A put keeps the tokens it
  leaves out, as the hub does; `tokens(ofDevice:)` and `clearAlertToken(ofDevice:)` show and clear what the hub keeps
  (after Apple's 410). The `school` module has a sample tab (sections, every badge tone, actions with a confirm, one the
  module refuses, and a link row), kept per person, so actions change it.

## Confirmations

`Sources/HubKit/Confirm` is the phone's side of confirmations (docs/CONTRACT.md "Confirmations", Go's
`pkg/contract/confirm`), byte for byte with Go: P-256 keys as X9.63 in base64url, ECDSA r ‖ s, Tuples, HPKE base mode
DHKEM(P-256)/HKDF-SHA256/AES-256-GCM through CryptoKit's `HPKE`.

- `ConfirmFormat`: strict base64url, Tuple, key ids, fingerprints (RFC 4648 base32), key decoding, verification,
  padding, HPKE seal and open (a Secure Enclave key agreement key opens as a software one).
- `ConfirmCrypto`: the device keys' statement, the receiver key statement and `checkReceiverKey`, the request tuple
  and hash, the decision statement. `DeviceBundle` (seal and sign, parse, `verify` with the bundle key, open only
  after it verifies, `holds(expect)`) and `ConfirmEnvelope` (seal; open for tests and the fake's receiver).
- `ConfirmModels`: the item as the hub hands it (every string kept as written, for the hash), the document, the
  answer, the pending list, the device keys of the registration and of a device.
- `DeviceKeys`: `DeviceKeyProvider` (`SecureEnclaveKeyProvider`; `SoftwareDeviceKeyProvider` only `#if DEBUG`),
  `DeviceKeyProviders.platform` (software only in a DEBUG build on a simulator), the records' stores (Keychain of this
  device only, or memory), `DeviceKeyring` (make and prove, unlock with one Face ID, forget, `sealBundle` for forms,
  signed with the record's bundle key through `DeviceKeyProvider.signBundle`, no Face ID; `openBundles`, an export's
  one Face ID through the batch opener `DeviceBatchOpener`: the key agreement key only, each listed bundle string once,
  ended after the last, after 60 s, on its first error).
- `ReceiverPins`: TOFU pins per hub, module and receiver id (Keychain, or memory).
- `KeptReceiverCodes`: pairing a receiver (docs/CONTRACT.md "Pairing a receiver"): `ReceiverCode` normalises a code as
  the vault does (`NormCode`) and makes one from an identity key; the store keeps the codes a `pins: receiver` form
  sent, per hub and module, for ten minutes, in UserDefaults.
- `ConfirmEngine`: the document checked against its push (`ConfirmRequest.make`), where the receiver stands, the
  approval after Face ID (every refusal after it a signed `failed`; a bundle this phone did not sign is refused
  first, `bundleSigned`), the unsigned denial, and sending with retries. A pairing (`ConfirmItem.trust`, no bundle) is
  checked against the codes the person entered (kept from a form, or entered on the sheet; `trustCheck`: matches,
  mismatch, needsCode); only a match is approved: its approval pins the receiver and is signed with no envelope, a
  mismatch or no code throws `ConfirmTrustError` and sends nothing. `trusted` lists the module's other pinned receivers
  (a bundle's or a pairing's). `KeychainFormSealPinStore.pinsService` remembers forms with a `pins: receiver` field.
- The push's kind `confirm` (`PushConfirmRef`), `PushPublicAPI.confirmation`/`answerConfirmation`, and the session's
  `pendingConfirms`, `confirmDocument`, `denyConfirm`; discovery's `confirm`. FakeHub plays a module with a receiver
  (`askConfirm`, `askPairing`, `confirmResult`; a lying pairing with `servePairingCode` and `pairAnyCode`), keeps each device's `confirm_features` (pairings go only to devices that
  list `trust`) and checks answers as the hub does.

`Sources/HubKit/Export` is the export of sealed logins to another app (docs/CONTRACT.md "Tabs", the action kind
`export`; ios/README.md "Export to another app"): the wire shapes (`ExportMapping`, `TabExportRequest`,
`TabExportList`, `TabExportBundles`; `HubAPI.tabExportList`/`tabExportBundles`), `ExportPreflight` (before Face ID:
form, shape, this iPhone's key, this iPhone's signature for the binding; a repeated bundle opens once; `asked`: one
item per asked id, an id twice refuses the answer), `ExportMap` (after it: a mapping of three different fields,
`expect`, the password, the username, the addresses from the bound `url` text only) and `ConfirmFormat.fingerprint(kid:)`. `TabAction`
carries `export` (`Kind.export`). Tests: `Export/ExportTests`.

Tests: `ConfirmVectorTests` reads Go's `docs/snippets/confirm-vector.json` (every deterministic part recomputed, every
ciphertext opened, every signature and refusal checked); `ConfirmSwiftVectorTests` makes
`pkg/contract/confirm/testdata/swift-vector.json` (`FH_WRITE_SWIFT_VECTOR=1 swift test --package-path ios/HubKit
--filter writeTheSwiftConfirmVector`), which Go's `TestSwiftVector` opens; `ConfirmTrustTests` makes
`pkg/contract/confirm/testdata/swift_trust_vector.json` (a pairing item and its request hash in hex, `--filter
writeTheSwiftTrustVector` with the same variable), which Go's `TestSwiftTrustVector` reads; `ConfirmEngineTests`, `ConfirmFakeHubTests`
and `ConfirmWireTests` cover the steps, the fake hub's round and the clients.
