# Pushes and calls: devices, delivery and the push relay

How the hub delivers what modules ask for ([CONTRACT.md, "Notifications"](CONTRACT.md#notifications)) to the people's
phones and watches through the official iPhone app: the app's device API, the hub's switches, the sealed payload, the
public call API that a ringing device answers, and the push relay. This file is for the app's authors, for whoever runs
a push relay, and for reviewers. Module authors need only CONTRACT.md.

```
module outbox ◀── hub ──signed request──▶ push relay (holds the APNs key) ──▶ Apple ──▶ the app on iPhone / Apple Watch
                   ▲                                                                        │
                   └──────────── answer / decline (public call API, per-device capability) ─┘
the app ──session──▶ hub: /api/me/devices (register), /api/me/notify (switches)
```

Apple delivers pushes only to an app from the key of the developer team that signs it, so every hub that serves the
official app sends through the relay of that team. The relay sees device tokens and sealed bytes, never the text: the
hub seals every payload with a key the device made and sent only to the hub. An Android app's pushes go the same way
through Firebase Cloud Messaging (FCM), with the service account of the Firebase project that owns that app, on a
relay of whoever ships it ([Android](#android)): the same sealed payload, as a data message.

Contents: [configuration](#configuration) · [devices](#devices) · [device keys](#device-keys) ·
[Android](#android) · [switches](#switches) · [delivery](#delivery) · [hub alerts](#hub-alerts) ·
[the sealed payload](#the-sealed-payload) · [calls](#calls) · [confirmations](#confirmations) · [the relay](#the-relay) ·
[lifecycle](#lifecycle) · [threats](#threats).

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `FH_PUSH_RELAY` | `https://push.devxpro.net` | The relay's origin, without a path, query or credentials (a path is refused at the start: requests are signed over the relay's own paths); `off` turns pushes off (every outbox item ends `refused`/`disabled`, registering a device and a test answer 409 `push_off` while listing, switching and deleting devices still work, discovery says `"push": false`). |
| `FH_APP_BUNDLES` | `ios:com.devxpro.familyhub,watchos:com.devxpro.familyhub.watchkitapp` | `platform:bundle` pairs whose devices may register. `android:<applicationId>` adds an Android app ([Android](#android)); no default names one, so a hub takes no Android device until its operator adds it. |
| `FH_PUSH_RELAY_ANDROID` | empty | The origin of the relay an Android device's pushes go through (FCM), with `FH_PUSH_RELAY`'s rules; empty: `FH_PUSH_RELAY`'s. The Firebase project belongs to whoever ships the Android app, the APNs key to the iPhone app's team, so the two relays are often two operators'. Set while pushes are `off`, it stops the start. |

The hub signs its requests to the relay with an Ed25519 key of its own, made at the first start and kept in the data
directory (`data/hub/keys/push-relay.key`, 0600); it is never the key the hub signs module identities with. The relay keeps
no state about hubs, so a new key changes nothing but the hub's rate-limit bucket. The call capabilities are made with
another key, `data/hub/keys/call-cap.key` (32 random bytes, 0600, made at the first start): the key that identifies
the hub to the relay cannot make one. A new `call-cap.key` ends only the calls ringing at that moment.

The hub reads the relay's `GET /v1/info` at the start and every 10 minutes, and keeps the last good answer: the
environments it lists (`envs`) are the ones devices may register for. Until the relay has answered, and for a relay
that lists none, that is `production` alone. A hub that names an Android app also keeps the Android apps the relay of
its pushes lists (`fcm`): from that same answer, or, with `FH_PUSH_RELAY_ANDROID`, from that relay's own
`GET /v1/info`, read at the same times (a hub without an Android app never reads it).

The discovery document (`GET /.well-known/family-hub`) gains `"push": true` when the hub can send; the app offers
notifications and calls only then. It also says `"watch_alerts": true` whenever `push` is true (false otherwise): this
hub takes an `alert_token` from a `watchos` device and sends alerts to it too. A hub older than v1.9.0 has no such key
(read it as false) and answers 400 to a watch's `alert_token`, so the app sends the watch's alert token only to a hub
that says so. It says `"confirm": true` when the hub takes [device keys](#device-keys) and delivers
[confirmations](#confirmations) (whenever `push` is true); a hub without the key (read it as false) ignores a device's
`keys` without a word, so the app sends them, and offers confirmations, only to a hub that says so. It says
`"live": true` (since v1.18.0, with or without pushes) when it serves modules' [live sessions](CONTRACT.md#live-sessions):
the app opens an alert's `live` in its viewer only then, and the module's tab otherwise. It says `"fcm": true` when it
takes an Android device's `fcm_token` and pushes to it ([Android](#android)): when `push` is true, `FH_APP_BUNDLES`
names an Android app, and the relay of its pushes serves that app, as far as the hub knows: its last good
`GET /v1/info` lists the applicationId in `fcm`, or it has not answered yet. Otherwise the key is left out (read it as
false): a hub without it ignores an `fcm_token` without a word, so the Android app sends one only to a hub that says
so. An operator who names an Android app sets `FH_PUSH_RELAY_ANDROID` to a relay that holds its Firebase project's
account; without it, an iPhone-only relay (`push.devxpro.net` lists no `fcm`) takes `fcm` out of the document within
a moment of the hub's start, so the app registers no token and its person's pushes end `no_devices` rather than
`failed`. A phone that registered a token before keeps it, and its pushes fail at such a relay (403 `topic`, or 400
`bad_request` from a relay older than FCM).

## Devices

A device is one install of the app (or of its watch app) for one person on one hub. The app makes the device id at
random per hub, `^[A-Za-z0-9_-]{16,64}$`, and keeps it on the device (Keychain, this device only).

### `PUT /api/me/devices/{device}`

An app session only (`Authorization: Session`, docs of the gatekeeper's NATIVE.md); a browser session gets 403
`forbidden`. The CSRF header as for every write.

```json
{
  "platform": "ios",
  "bundle": "com.devxpro.familyhub",
  "env": "production",
  "voip_token": "<hex>",
  "alert_token": "<hex>",
  "seal_key": "<base64 of 32 bytes>",
  "name": "iPhone",
  "ring": true,
  "keys": {"sign": "<base64url of 65 bytes>", "agree": "<base64url of 65 bytes>", "proof": "<base64url of 64 bytes>"},
  "confirm_features": ["mint", "trust"],
  "lang": "ru"
}
```

| Field | Rule |
|---|---|
| `platform` | `ios` or `watchos`; `android` only on a hub whose `FH_APP_BUNDLES` names an Android app ([Android](#android)) |
| `bundle` | the bundle `FH_APP_BUNDLES` names for the platform (on Android the applicationId) |
| `env` | `production` (TestFlight and the App Store) or `sandbox` (a development build); only an environment the relay serves (its `/v1/info`), else 409 `env_unsupported`. Always `production` on `android`, which is never checked against the relay |
| `voip_token` | hex of 16–100 bytes: the PushKit token. Required to ring the device, and on `ios` and `watchos` always required. None on `android` |
| `fcm_token` | `android` only, optional: the FCM registration token as the app got it (16–1024 letters, digits, `_`, `-` and `:`; case matters). Required for every push to an Android phone: its calls, alerts and confirmations. `""` clears it |
| `alert_token` | optional, hex of 16–100 bytes: the notification token, an iPhone's or an Apple Watch's own. Required for alerts. None on `android`. A hub that does not say `watch_alerts` in discovery (older than v1.9.0) refuses it on a `watchos` device. A request that carries a watch's `alert_token` and gets 400 `invalid` is sent once more without it (the VoIP token and a first registration always go); the app sends that hub the watch's alert token again only after a fresh discovery says `watch_alerts` |
| `seal_key` | standard base64 of 32 random bytes the device made: the key of its [sealed payloads](#the-sealed-payload). The hub never returns it |
| `name` | `iPhone` or `Apple Watch`, `Android phone` on `android`: the kind of device, never the person's own name for it |
| `ring` | optional, default `true` on creation: "Ring this device" |
| `keys` | optional, `ios` or `android` and only on a hub whose discovery says `confirm`: the public parts of the phone's two hardware keys and their proof, see [device keys](#device-keys). Given, it replaces the stored keys |
| `confirm_features` | optional, a list of strings: the kinds of [confirmation](#confirmations) beyond the basic ones that this app can approve. The hub keeps those it knows, `trust` (`contract.ConfirmFeatureTrust`: a confirmation that pairs a receiver, CONTRACT.md "Pairing a receiver") and, from hub 1.21.0, `mint` (`contract.ConfirmFeatureMint`: a confirmation that makes a bundle, CONTRACT.md "Minting a bundle"; list it only in a build that does the whole of it), and ignores the rest, so an app may list features of a newer hub. Given, it replaces the stored list (`[]` clears it); left out, the stored list stays. The app sends it with every registration that sends `keys`, listing what its version can do. Only a session sets it, never the device's own updates. A hub that predates the field ignores it, as any unknown field |
| `lang` | optional (since v1.18.0): the BCP 47 tag of the language the app shows the hub in, the one it passes as `?lang=` (`ru`, `pt-BR`; `^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8}){0,3}$`, at most 35 characters, else 400 `invalid`). Given, it replaces the stored one (`""` clears it); left out, it stays. The app sends it with every registration and whenever its language changes. The hub's own alerts ([hub alerts](#hub-alerts)) are written in the language of the person's device that takes alerts and was used last. Only a session sets it. A hub that predates the field ignores it |

- **201** `{"device": Device, "secret": "<43 characters>"}` for a new device. `secret` (32 random bytes, base64url
  without padding) is the device's own credential for [its token updates](#the-devices-own-updates); the hub keeps only
  its sha256 and shows it this once.
- **200** `{"device": Device}` for a device of the same person: every field given replaces the stored one, and a field
  left out keeps its value (the app may send a watch's `alert_token` alone).
- **409** `device_taken`: the id belongs to another person. **409** `too_many_devices`: the person has 8 (also when
  registrations race in parallel: each device holds one of its person's 8 places). **409** `env_unsupported`: the
  relay does not serve `env` (a development build on a relay whose key is for production); the message says which
  environments it serves. An update that does not name `env` is never refused for it. **409** `push_off`: the hub
  sends no pushes. **400** `invalid`.
- The device remembers **the passkey the session signed in with**, and lives as long as it does: see
  [lifecycle](#lifecycle). An app registers its watch with its own session: the watch's entry is bound to the phone's
  passkey. An entry **stays its passkey's**: an app session that signed in with another passkey (an old phone, never
  signed out) can still refresh the entry's tokens and name, but the entry keeps its passkey, and **new `keys` are
  refused** with 403 `step_up_required` unless the person has a fresh passkey step-up in that session (which then takes
  the entry over). An entry that remembers no passkey cannot tell, and any app session of its person may set its keys.
- A token belongs to one install of the app. When a device registers (or [updates](#the-devices-own-updates)) a
  `voip_token` or `alert_token` that another device of the hub holds: a device of **the same person** is its reinstall
  and is deleted; on **another person's** device only that token is cleared (that device gets no pushes of that kind
  until its app sends the token again: the iPhone's own entry does so at every launch, and a watch's entries are put
  again once per launch too, from the phone), and the hub logs both device ids. A token never deletes a stranger's
  device. An Android phone's `fcm_token` is the same rule among `fcm_token`s only: an FCM token is never matched
  against a `voip_token` or an `alert_token`, nor an APNs token against an `fcm_token`.

`Device`, as every device API answers it:

```json
{"id": "d7Qx…", "platform": "ios", "name": "iPhone", "ring": true, "alerts": true,
 "created_at": "2026-12-10T09:00:00.000Z", "last_used_at": "2026-12-10T09:30:00.000Z"}
```

`alerts` says whether it has an alert token; `last_used_at` is the last push sent to it or update from it; a device
that registered `confirm_features` the hub knows has them, sorted (`"confirm_features": ["mint", "trust"]`), and one that sent a `lang` has it. A device
with [device keys](#device-keys) also has `"keys": {"sign": "B3DF 6SAX B3X2 OPHT", "agree": "H3CZ ZIXI XBQF BK27",
"set_at": "2026-12-10T09:00:00.000Z"}`: the keys' fingerprints and when they were set; a device without them has no
`keys` and cannot confirm.

### Device keys

An iPhone that can [confirm](#confirmations) holds two P-256 keys in its Secure Enclave, made by the app (CryptoKit's
`SecureEnclave.P256.Signing.PrivateKey` and `SecureEnclave.P256.KeyAgreement.PrivateKey`) with the access control
`privateKeyUsage` + `biometryCurrentSet` and `kSecAttrAccessibleWhenUnlockedThisDeviceOnly`: every use needs Face ID
with the faces enrolled when the key was made, no passcode fallback, and enrolling Face ID again makes the keys
unusable for good. One pair per hub and device entry; the private parts never leave the Secure Enclave.

With them the app makes a third key, the **bundle key** (`SecureEnclave.P256.Signing.PrivateKey`, access control
`privateKeyUsage` only and `kSecAttrAccessibleWhenUnlockedThisDeviceOnly`, no biometry). It signs every bundle the phone
seals (no Face ID at save), and the phone verifies a bundle's signature with it before it opens one. It is **never
registered**: not in `keys`, not on the device record, not in any answer. The hub, the modules and anyone who learns
the `agree` key therefore cannot make a bundle the phone accepts. It is replaced with the other two.

- `sign` signs the phone's decisions on confirmations; the hub verifies them, and hands its public part to the module
  with each signed decision.
- `agree` is the key a form's fields with `seal: device` are sealed to as one bundle (CONTRACT.md, "Sealed to the
  device"), and the one the phone opens a bundle with. The hub uses its id only to pick the phone a confirmation goes to.
- `proof` is `sign`'s signature over `Tuple("fh-device-keys/v1", hub, device, sign, agree)` (`confirm.KeysStatement`;
  the keys as 65 bytes each): the phone holds the signing key and binds the other key, this hub and this device id to
  it. Making it takes Face ID once, when the person turns confirmations on.

The formats are CONTRACT.md's ([formats](CONTRACT.md#formats)); `confirm.DeviceKeys.Check(hub, device)` is the hub's
check. The rules:

- `keys` only from an `ios` or an `android` device (a `watchos` one is 400 `invalid`), and only all three fields: two
  different P-256 points and a proof that verifies (400 `invalid` otherwise).
- **Rotation.** A put with new `keys` replaces both at once; the old ones are forgotten. The app makes new keys when it
  finds its own unusable (Face ID enrolled again) or the person resets them in the app. Open confirmations whose bundles
  are sealed to the old `agree` end `no_devices`/`key_gone` (the hub looks at them again at once); others stay, and
  take only a decision signed with the new key. A put that does not name `keys`, or names the keys already stored,
  keeps them as they are; there is no way to remove keys but deleting the device.
- **Only a session sets keys**, the app's own (`PUT`, after the Face ID of its sign-in), and only the session of the
  entry's own passkey (or after a fresh step-up, above). The device's own updates with its secret ignore a `keys`
  field: a stolen device secret cannot put a signing key of its own on the device. Another app session of the person
  cannot replace the keys either: the app that gets 403 `step_up_required` on its `keys` shows that the keys of this
  device were made under another sign-in, and asks the person to sign in again.
- Setting or replacing keys is audited (`device.keys`, the device id and the keys' ids, and `replaced` for a
  rotation). The app shows its own
  fingerprints under the hub's settings ("This iPhone: B3DF 6SAX B3X2 OPHT"), and the web app those of every device of
  the person, so a key the person did not make stands out.
- **An app without device keys** (older than the version that makes them, or on a hub without `confirm`) keeps
  everything else and cannot confirm: the hub never sends it a confirmation, and one that requires a device ends
  `no_devices`/`no_keys` when the person has no other phone that can.

### Android

A hub serves an Android app only when `FH_APP_BUNDLES` names it, `android:<applicationId>` (two or more segments of
letters, digits and `_`, each starting with a letter). No default does: without it an `android` device is 400
`invalid`, and everything else is as above, with the same status codes and behaviour as a hub that predates Android;
only some error texts differ (they name `android` among the platforms). Registering needs pushes on, as for every
device (`FH_PUSH_RELAY=off` is 409 `push_off`, and discovery says `"confirm": false`).

**Before an operator adds `android:`**, every iPhone on the hub must run Family Hub AI 1.4.0 or later: older versions
fail to read a device list that contains an Android phone, so the person's "Notifications and calls" page in the
iPhone app stops loading.

**Taking the name out again** stops the device keys only. The Android entries stay, but their keys count no more: they
confirm nothing, mint nothing and take or export no bundle, until the name is back (a module's open confirmation that
needs a bundle sealed to them ends `no_devices`/`key_gone`, although the stored bundle is usable again once the
name is back).
The Android app's passkey and session stay: it is still signed in, and a capability it already took still reads that
open confirmation until it ends. To cut a phone off, delete its passkey, which ends its sessions.

The Android app signs in as the iPhone app does, as its own passkey authenticator, through an invite, a device link or
a recovery link, and through app connect on a hub that also has the app's signing digests (`FH_APP_ANDROID_CERT_DIGESTS`,
INSTALL.md, "The Android app"). Never set `FH_APP_ATTEST_APP_IDS=none` to let an Android app in: it switches App Attest
off for the iPhone app too, and a hub with the digests refuses to start with it. Where the app meets the hub, it does
what the iPhone app does:

- **Discovery** (`GET /.well-known/family-hub`): app connect is there when the gatekeeper part says `app_connect`,
  and open to the Android app only when it also says `"android_key_attestation": true`; without that key (a hub with
  `app_attest` alone) the app takes the other ways in. The callback scheme is `app.scheme`, the same as the iPhone
  app's (`familyhub` by default): the Android app registers that scheme.
- **App connect** (MCP Gatekeeper's docs/NATIVE.md, "App connect" and "Android Key Attestation"): the app opens
  `<public_url>/connect-app#c=…&s=…` (or `/join#t=…&c=…&s=…` for a scanned link) in a Custom Tab whose referrer is
  the app, `android-app://<applicationId>` (Chrome's default with a `CustomTabsSession`, or `Intent.EXTRA_REFERRER`;
  never the referrer policy `no-referrer`: without it `/connect-app` answers `403` "Start again in the app"), takes
  `<scheme>://connect?code=…&state=…&iss=…`, checks `state` and that `iss` is the hub's origin, then makes a key in the
  Android Keystore whose attestation challenge is `SHA-256("mcp-gatekeeper-app-connect-v1\n" + public_url + "\n" +
  code + "\n" + verifier)` and sends `POST /api/auth/app-connect/token` with `"attestation_format": "android-key"` and
  `"certificate_chain"` (base64url DER, the key's certificate first). Any refusal is `400 attestation_invalid`: a
  phone with an unlocked bootloader or a user-signed system, a chain Google revoked, an app signed with a certificate
  the hub does not list, and also a hub that has not loaded Google's revocation list yet (right after its start, or
  while it cannot reach Google; its log says so). The app says the phone cannot prove the app is genuine and offers
  the other ways in; a refusal does not use the code up, but the same chain is not worth sending again.
- **Native sessions**: `register/finish` and `login/finish` with `"session_transport": "header"`, then
  `Authorization: Session <token>`, and the User-Agent `FamilyHub/<version> (<model>; Android <version>)`, so that
  "Where you are signed in" names the session "Family Hub AI on <model>". The app's own authenticator writes the AAGUID
  `ea9ba5e2-db21-4c93-aa9f-5bff64a5b17f` (`internal/gatekeeper.Apps`), so its passkeys are named "Family Hub AI" as
  the iPhone app's are.
- **App links**: with the hub's domain built into the app, its intent filter claims `https://<host>/join` with
  `android:autoVerify="true"` and that path only (the iPhone's universal link has the same one path), and the hub's
  `/.well-known/assetlinks.json` names the app. The web offers the app on Android as `<scheme>://open?hub=…&kind=connect`,
  never with a token, as on an iPhone.
- **Devices**: the registration below.

An Android device registers with no `voip_token` and no `alert_token` (either is 400 `invalid`, an empty one is
none), `env` `production` (never checked against the relay's Apple environments) and `name` `Android phone`, with
`seal_key` as every device, and an `fcm_token` when the app has one and discovery says `fcm`. Its one FCM token takes
its calls (with `ring` on), its alerts and its confirmations, so `alerts` says whether it has one. With one it takes
everything an iPhone takes, by the same rules: [hub alerts](#hub-alerts) too (its `lang` counts as an iPhone's for
their language), and both [test pushes](#post-apimedevicesdevicetest), whatever its `ring`. Without one it takes no
push: its `ring` changes nothing, a test alert is 400 `invalid` and a test call is taken (202) and ends `no_devices`,
as an iPhone's without an alert token or a VoIP token, and it confirms from the app's list. Its
own secret ([updates](#the-devices-own-updates)) refuses Apple's tokens too, and deletes it as any device's. An entry
never changes between `android` and Apple's platforms (400 `invalid`).

**Its pushes.** The hub sends them through `FH_PUSH_RELAY_ANDROID`'s relay (else `FH_PUSH_RELAY`'s) as FCM pushes
([the relay](#the-relay)): `service` `fcm`, the applicationId as the topic, `push_type` `voip` for a call and `alert`
for an alert or a confirmation, no `env`, apns-id or collapse id, and the payload `{"r", "s"}` of a VoIP push for both,
[sealed](#the-sealed-payload) as an iPhone's with the applicationId as the bundle. The relay sends it as a
high-priority data message with no notification: the app's messaging service opens `s` and draws the notification
itself, or rings, so that every push ends in something the person sees. FCM counts a data message's keys and values
together, at most 4096 bytes: with a device id of 64 characters that is a sealed plaintext of 11 blocks of 256 bytes
(2816), as an alert's on Apple, where a call holds 14. A call's `body`, then its `speech`, is shortened to fit, as an
alert's body is on Apple; every other field fits whole at the contract's longest, a confirmation's too
(`TestFCMLargestCallFits`).

**What the app reads in it.** The sealed JSON is an iPhone's ([the sealed payload](#the-sealed-payload)), with two more
keys that only an Android phone's push carries: an iPhone's push says them outside the seal, in its `aps` and its
`apns-collapse-id`, and an FCM data message has no such place but the clear text Google and the relay read. Each is
left out when it does not apply, so an app that predates them reads every push as before.

| Key | When | What the app does (what an iPhone does) |
|---|---|---|
| `quiet` | `true` for a quiet [hub alert](#hub-alerts) (a tunnel's "restored") | Shows it without a sound or vibration and without a pop-up of its own (a notification channel of low importance), never as a loud one (an iPhone's comes with no `sound` and `interruption-level` `passive`). |
| `collapse` | a hub alert of a group: 32 hex digits, the same in every alert of the group for that person | Posts the notification under this tag, so a later alert of the group takes the place of the earlier one in the shade (a tunnel's "restored" replaces its "down"); without `collapse`, under the alert's `id`, so a push of an alert sent again replaces its first. On an iPhone this is the `apns-collapse-id`, the same value. |

Every other key means on Android what it means on an iPhone: `kind` (`call` rings, `alert` and `confirm` show a
notification, `test` below), `urgent` (an iPhone's `time-sensitive`: the app's channel of high importance), `id`
(shown loudly once, a repeat quietly, acted on once), `t0`, `exp` (a call or a confirmation past its `exp` is
dropped), `cap`, `api`, `live` and `url`, and an alert without `module` is a hub alert from the hub itself.

**A test call or a test alert.** Both are `kind` `test` ([the test route](#post-apimedevicesdevicetest)), and the
phone never sees the push type (an iPhone tells them apart by VoIP and alert pushes). A test call carries `exp`, `cap`
and `api`, as every call does: the app rings until `exp`, with its own words, and answers or declines it on the public
call API as any call. A test alert carries `t0` and none of them: the app shows a notification with its own words.
So a `test` push with `exp` is a call, one without is an alert.

**FCM's answers** come back as Apple's do, its error code as the reason: 404 `UNREGISTERED` (the app is gone, its
Keystore keys with it) drops the device while it still holds that token, as Apple's refusal of a VoIP token drops an
iPhone, and its person's open confirmations are looked at again; 403 `SENDER_ID_MISMATCH` (a token of another Firebase
project: most likely `FH_PUSH_RELAY_ANDROID` names the wrong relay, for every phone at once) clears that token only, so
the phone keeps its keys and confirms from the list until its app sends a token again; 429 and 5xx are tried again;
anything else (400 `INVALID_ARGUMENT`) fails that device only. The relay's `refused` for an Android push (Google
refuses its service account) pauses Android pushes alone for 10 minutes. The Android relay's `Retry-After`, and that
pause, hold back Android phones only: an item that an iPhone or a watch is still to get is tried again at their own
backoff (or Apple's relay's `Retry-After`), and its Android phone is tried with it (while paused, it is not sent to);
only an item left to Android phones alone waits the Android relay's `Retry-After`. A slow or hanging Android relay (or
Google behind it) holds at most half of the hub's delivery workers (4 of 8), each for at most 15 s (an Apple push may
take 35 s): an Android push that finds that half busy is not sent and waits, pending, for its item's next round. The
other half keeps delivering everything else at once, iPhones' and watches' calls and alerts included; while a relay
hangs, the hub delivers 4 items at a time instead of 8. The relay gives up on FCM after 12 s (`fcm.SendWithin`), so a
push the hub gave up on is not still on its way.

What it is for is the [device keys](#device-keys). The Android app keeps them in the Android Keystore, hardware-backed
(the TEE, or StrongBox where the phone has one): the signing and the key agreement key need a strong biometric for
every use and are invalidated when a new fingerprint or face is enrolled, and the bundle key needs none. The formats,
the proof and every rule are an iPhone's; the hub checks the proof only, as it does an iPhone's, and cannot tell where
the private keys live (see SECURITY.md, "Confirmations, device keys and re-sealing"). With them an Android phone:

- confirms: it is one of the person's [confirmation](#confirmations) devices, pushed through FCM when it has an
  `fcm_token` (the push carries its capability), quiet otherwise; from the list the app finds an open confirmation in
  `GET /api/me/confirms` and takes its own capability from `GET /api/me/confirms/{id}?device=<device>` with its own
  session. It answers on the public route; the module's result names it `"device": "Android phone"`;
- pairs a receiver (a `trust` confirmation) only when its registration lists `trust` in `confirm_features`, as an
  iPhone's does;
- fills [forms sealed to the device](#confirmations): its `agree` key's id is among the form's `device.agree`, and the
  hub takes a bundle sealed to it. A form's stored bundle comes back to its app session for the sealed prefill
  (CONTRACT.md, "Sealed prefill"), under the phone's rules given there;
- takes [mint](CONTRACT.md#minting-a-bundle) confirmations (from hub 1.21.0) only when its registration lists `mint` in
  `confirm_features`, as an iPhone's does. A mint goes to every phone of the person that lists `mint`, and the first to
  approve keeps the new values, sealed to its own key: with an iPhone and an Android phone, either may;
- has its bundles passed on by the [export](CONTRACT.md#exports) (from hub 1.21.0) as an iPhone's are: the hub hands
  the app's session the bundles sealed to any of the person's phones with device keys, and each phone opens only its
  own.

### `GET /api/me/devices` · `PATCH /api/me/devices/{device}` · `DELETE /api/me/devices/{device}`

Any session of the person, the browser's too (the web lists and switches devices but registers none).

- `GET` → `{"devices": [Device, …]}`: the viewer's own devices on this hub.
- `PATCH` `{"ring": false}` → 200 `{"device": Device}`.
- `DELETE` → 204. The app deletes its devices (the watch's too) when it signs out of the hub. A device deleted on the
  web while its app still has a session registers again the next time the app starts: to cut a phone off, delete its
  passkey (see [lifecycle](#lifecycle)).

### `POST /api/me/devices/{device}/test`

`{"kind": "call"}` or `{"kind": "alert"}` → 202 `{"id": "<notification id>"}`: the hub itself sends a test call or
alert to that device at once (`kind` `test` in the payload, no module), whatever its `ring`; an alert to a device
without an alert token is 400 `invalid`, and a call to one without a VoIP token is taken and ends `no_devices`. An
Android phone takes both through its `fcm_token`; without one, as an iPhone without either token. 5 per person in 10
minutes, then 429.

### The device's own updates

PushKit hands the app a new token in the background, when no session can be opened (that needs Face ID). The device
updates itself with its secret instead:

- `POST /api/notify/public/v1/devices/{device}/tokens` with `Authorization: Device <secret>`, body
  `{"voip_token": "<hex>", "alert_token": "<hex>"}` (each optional; `""` clears the alert token) → 204. An Android
  device sends `{"fcm_token": "<token>"}` (`""` clears it) when FCM hands it a new one.
- `DELETE /api/notify/public/v1/devices/{device}` with the same header → 204.
- An unknown device or a wrong secret → 404 `{"error":"not_found"}`, the same for both.

## Switches

### `GET /api/me/notify`

```json
{
  "push": true,
  "modules": [
    {"id": "notes", "name": "Hello notes", "kinds": ["alert", "call"], "alert": true, "call": true},
    {"id": "vault", "name": "Vault", "kinds": ["confirm"], "confirm": true}
  ],
  "devices": [{"id": "d7Qx…", "platform": "ios", "name": "iPhone", "ring": true, "alerts": true, "…": "…"}]
}
```

`modules` holds the modules the viewer may use among the family's services (on for the family, and the owner did not
leave the viewer out of them) that declare `notify`; `kinds` are the manifest's, and only a declared kind has its
switch (`alert`, `call`, `confirm`). A switch never set is on. A client draws a switch for a kind it knows and ignores
the others, so one that predates `confirm` shows a module that declares only `confirm` with no switch, or not at all.

What the `confirm` switch means: **off, the hub sends no push of that module's confirmations to this person's phones.**
They are still taken and wait in the app's list and on the web ([confirmations](#confirmations)) until they expire; the
module is not told, and nothing is denied or refused. It is for a module that asks too often. An app or the web offers
it as "Notify me of confirmations" (any label that says the same), per module, next to the module's other switches.
There is nothing to discover: the switch is there when `kinds` has `confirm` (a hub that predates it never lists the
kind).

### `PUT /api/me/notify/{module}`

`{"alert": false}`, `{"call": true}`, `{"confirm": false}` or several → 204. A kind the module does not declare → 400
`invalid`; a module the viewer does not see or may not use, or one without `notify`, → 404 `not_found`. The switch is
the person's own: an item of a kind switched off ends `off` without being sent. A confirmation is the exception, and
is never `off`: it is taken whatever its switch, and a switch off only silences its push.

## Delivery

| Kind | Sent to | When there is none |
|---|---|---|
| `call` | a VoIP push to every device of the person with `ring` on and a `voip_token` (an Android phone: its `fcm_token`, [Android](#android)) | `no_devices` |
| `alert` | an alert push to every device of the person with an `alert_token` (an Android phone: its `fcm_token`), `ios` and `watchos` alike: the watch gets its own push, to its own topic, besides the iPhone's | `no_devices` |
| `confirm` | an alert push (time-sensitive for the first 3 of an hour per person and module) to every phone (`ios` or `android`) of the person with [device keys](#device-keys) and an `alert_token` (an Android phone: its `fcm_token`); with a bundle only to the one whose `agree` key the bundle is sealed to; with `trust` only to those that list `trust` in `confirm_features`, with `mint` only to those that list `mint`. A phone with keys but no such token, or any phone while the person's `confirm` switch of the module is off, gets no push and confirms from the app's list. Never to a watch | `no_devices` with `no_keys`, or `key_gone` for a bundle (`requires: device`); open for the web app (`requires: any`) |

Every push carries an `apns-id` made of the notification id and the device (a UUID: the same for a push sent again,
another for each device).

**An alert goes to the iPhone and to the watch.** This is Apple's rule for an independent watchOS app that has an iOS
app: send the notification to both, and the system shows the person one notification at the best destination
([Enabling and receiving notifications](https://developer.apple.com/documentation/watchos-apps/enabling-and-receiving-notifications),
"Send notifications directly to Apple Watch"). The app does its part: the watch app registers its own alert token (the
phone registers the watch's device with it, then the watch's own [token updates](#the-devices-own-updates) keep it
current) and opens the sealed payload with its own Notification Service Extension. Each push is sealed for its own
device and sent to its device's bundle as the topic (the watch's is `<watch bundle>`, by default
`com.devxpro.familyhub.watchkitapp`); all of them carry the same collapse id, the notification id.

The app (0.4.0 and later) sends a watch's `alert_token` only to a hub whose discovery says `watch_alerts`, in the
phone's put of the watch's device and in the watch's own token updates; on an older hub the watch registers without it,
so its calls keep working. The watch's extension (`com.devxpro.familyhub.watchkitapp.notify`) opens pushes sealed for
the watch app's bundle, and the watch app's own bundle carries `PUSH_TITLE` and `PUSH_BODY`, so a push the extension
cannot open shows the fallback words there too.

**VoIP push** (calls): topic `<bundle>.voip`, push type `voip`, priority 10, expiration `exp` (the end of the ring, in
seconds), no collapse id, body `{"r": "<device>", "s": "<sealed>"}`, at most 5120 bytes. The app reports a call to
CallKit for every VoIP push, one it cannot open too (Apple stops delivering VoIP pushes to an app that does not):
an unreadable one rings as "Family Hub" and ends at once.

**Alert push**: topic `<bundle>`, push type `alert`, priority 10, expiration the item's `expires_at`, collapse id the
notification id (a second push of the same alert replaces the first on the device), at most 4096 bytes (the hub
shortens `body`, and a call's `speech`, to fit; every other field fits whole at the contract's longest):

```json
{"aps": {"alert": {"title-loc-key": "PUSH_TITLE", "loc-key": "PUSH_BODY"}, "sound": "default",
         "mutable-content": 1, "interruption-level": "active"},
 "r": "<device>", "s": "<sealed>"}
```

`interruption-level` is `time-sensitive` for an `urgent` item, at most 10 per person per module in an hour; past that
an urgent item goes as `active`. The app's Notification Service Extension opens `s` and
replaces the content:
- the title (else the module's name);
- as the sender, always the hub's name of the module (`module_name`, else its id), never the module's own words; for a
  confirmation `module_name` also ends with the module's id (`Vault · vault`, [confirmations](#confirmations));
- the body, with a module's own `subtitle` as its first line;
- the thread (the module) and the interruption level.

It writes nothing into `userInfo`. When it cannot open the payload, the app's own strings `PUSH_TITLE` and `PUSH_BODY`
stay ("Family Hub", "New notification").

A tap opens the payload again and acts only on what it opened, never on another key of the notification. It opens
`live` (the session's viewer), else `url`, else the module's tab, else the app. A link outside the hub's own address opens only after the person has seen
its host, in ASCII, and confirmed. Delivery is at least once, so the app shows each notification `id` loudly once (a
repeat comes quietly) and acts on a tap of it once.

**An alert's result.** An alert stays open for every device that has not taken it yet, whatever the others did, until
its deadline (its `expires_at`, at most a day after the hub took it): a device whose push is answered 429 or 5xx, or
whom the relay could not reach, is tried again with backoff (2 s, doubled each time, at most 5 minutes, or the relay's
`Retry-After` when it is longer). A push already sent is never sent again. The module's result is decided by the first
device that took it, `delivered`, and is reported **once, when the item finishes**: when every device has settled (took
it, was dropped or failed for good), or at the deadline. A module therefore waits for `delivered` at most until the
alert's deadline when one device keeps failing (a day for an alert without `expires_at`), and gets `failed` when no
device took it by then. The texts are kept until the item finishes. A change after the first device took it (the
person switches alerts off, the module is switched off) does not turn the result into `off` or `refused`: it stays
`delivered`.

**Apple's answers** (through the relay): 200 is sent; 410, 400 `BadDeviceToken` and 400 `DeviceTokenNotForTopic` drop
that token, and only that token: the alert token is cleared while the device still holds it, and a device is deleted for
a VoIP token that Apple refused (a device without a `voip_token` is dropped) only while it still holds it, so a token
the device sent while the push was with Apple stays; 429, 5xx, an unreachable relay or a relay's `rate_limited` are
retried with backoff while the item is alive (a call: until its ring would end). The relay's `env` and `topic`
refusals fail that device only. A relay that answers `refused` (Apple refuses its key itself) stops the hub sending
pushes **of that device's environment** for 10 minutes; the other environment goes on, and items fail as they expire.

Every round that sends again checks the person's switch, the module (switched on for the account and visible to it),
the person's membership and their access to the module again, as the first did: an alert retried after the person
switched alerts off ends `off`, and so on (unless a device took the alert already: then it ends `delivered`). A round
that sends nothing (a ringing call, an alert waiting for its deadline) checks only that the owner has not left the
person out of the module; a module switched off for the family lets a ringing call ring to its end and end `missed`, as
before.

**A person left out of a module.** When the account's owner leaves a person out of a module the family has on
(docs/SECURITY.md, "Module access per person"), the hub sends them nothing more of it: a new item ends
`refused`/`no_access` at its first round, and every open one is made due at once, so its next round ends it the same
way (an alert not sent again, a ringing call, an open confirmation). The module gets that result. What the phone sees:

- a ringing call reads `missed` (`GET …/calls/{call}`), as a call past its end, so every device stops ringing; an
  answer or a decline is the 404 of an unknown call and changes nothing ([calls](#calls));
- an open confirmation is gone: the public routes and `GET /api/me/confirms/{id}` answer 404, `GET /api/me/confirms`
  no longer lists it, and no decision is taken ([confirmations](#confirmations));
- the module leaves `GET /api/me/notify` ([switches](#switches)).

Each of these refusals also makes the item due at once. A push already on the phone stays there.

**Delivery is at least once.** A push may reach a device twice: the hub sends a round again when it died in the
middle (after a minute), and the relay tries a connection that failed once more. A push sent again carries the same
`id`, `t0`, apns-id and, for an alert, collapse id. Devices deduplicate by `id`: the app shows, rings and opens each
notification once, and drops a call whose `exp` has passed.

**The intake.** The hub takes a module's outbox items at most 100 at once and then 60 a minute (what it does not take
it does not acknowledge: it stays in the module's outbox), and does not ask a module with more than 500 items open in
the hub until they are fewer. Each module's results go back through a loop of its own, and the modules take turns in
the queue of due items: one module's flood or slowness does not hold back another's calls.

## Hub alerts

Alerts of the hub's own to a family, not a module's: the first is the [tunnel](SECURITY.md#tunnels) alert, when a
family's tunnel is down while traffic should go through it (and, quietly, when it is back). Internally
`notify.Service.SendHubAlert` queues them; the sources pick the people (the tunnels: the family's active owners).

- One item per person, delivered as a module's `alert` is: to every device of the person with an `alert_token` (an
  Android phone: its `fcm_token`), the watch's own included, with the retries and the deadline of an alert; the
  relays, Apple and Google see nothing new.
- The payload is `kind` `alert` with a `title` and a `body` and **no `module`**: the app shows the title, "Family Hub"
  as the sender and the body, and a tap opens the app. No `url`, `subtitle` or `urgent`.
- A quiet one (a "restored") has no `sound` in `aps` and asks for `interruption-level` `passive`; the sealed payload is
  the same as a loud one's. The app's extension sets the level again when it opens the payload, so the banner shows,
  without a sound. An Android phone's push has no `aps`: its sealed payload says `"quiet": true` instead
  ([Android](#android)), and the app shows it without a sound.
- No switch, no module checks, no result: a round that sends checks only that the person is still an active member of
  the family, and still an owner of it for an alert to owners only (the tunnels' are), else the item ends
  `refused`/`person`; nobody hears what became of it.
- Each source names its alert with a key; a key is queued once per person (the item, its id `hub|<key>|<person>`, stays
  for a week), so a source that sends it again after a restart sends nothing twice. With pushes off
  (`FH_PUSH_RELAY=off`) nothing is queued.
- The texts are the hub's, with times and no names, ids or addresses, in the person's language: the `lang` of their
  device that takes alerts and was used last, matched to the hub's languages (the same tag, a shorter one, then the same
  language: `pt` reads `pt-BR`), else English. They are chosen when the alert is queued. The tunnels' are in the web
  app's 14 languages, their times on the Europe/Warsaw clock joined to their word by a no-break space: "The tunnel is
  down" / "Your router hasn't answered since 12:12. Services wait for the tunnel to come back.", "The tunnel works
  again" / "Traffic goes through your router again since 12:31."; «Туннель не работает» / «Роутер не отвечает
  с 12:12. Сервисы ждут, пока туннель вернётся.». Like every item's they are forgotten when it ends.
- **Replaced in place.** The alerts of one group share their pushes' `apns-collapse-id` (32 hex digits of a hash of the
  group and the person: Apple reads nothing of the group and cannot link two people), so a later one takes the place
  of the earlier on the device. A tunnel's incident is a group: its quiet "restored" replaces its "down" on the lock
  screen and in Notification Center, so no stale "down" stays there. An alert without a group keeps the collapse id of
  its own (its id). An Android phone's push has no collapse id: its sealed payload carries the same 32 hex digits as
  `collapse` ([Android](#android)), the tag the app posts the notification under, so the same replacement happens in
  its shade.
- How often is the source's business. The tunnels send one alert per incident, a "restored" only once the tunnel has
  been back for 10 minutes, and at most 6 a day (Europe/Warsaw) per tunnel, the 6th saying that the rest of the day is
  muted ([SECURITY.md](SECURITY.md#tunnels)).

## The sealed payload

- AEAD: ChaCha20-Poly1305 (RFC 8439) with the device's `seal_key`, a random 12-byte nonce, and the associated data
  `fhpush1|<bundle>|<device>` (ASCII), so a payload opens only in the app it was sent to and only for its device entry.
- Plaintext: the UTF-8 JSON below, then zero bytes up to the next multiple of 256 bytes (at least one); the device strips
  trailing zero bytes before it parses.
- `s` is standard base64 (RFC 4648 §4, padded) of `nonce ‖ ciphertext ‖ tag`. `r` is the device id in clear: it tells
  the app which hub and key to use.
- [`docs/snippets/push-vector.json`](snippets/push-vector.json) has vectors (key, nonce, associated data, plaintext,
  `s`) that the Go sealer writes and the app's tests open.

```json
{
  "v": 1,
  "hub": "https://hub.example.com",
  "kind": "call",
  "id": "ntf_k3v7…",
  "module": "notes",
  "module_name": "Hello notes",
  "title": "…", "subtitle": "…", "body": "…", "speech": "…", "url": "https://…", "live": "l-…",
  "urgent": false,
  "t0": 1765357200000,
  "exp": 1765357245000,
  "cap": "<43 characters>",
  "api": "https://hub.example.com/api/notify/public/v1"
}
```

- `kind` is `call`, `alert`, `confirm` or `test` (a [test](#post-apimedevicesdevicetest) call or alert: no module, no
  title; the app shows and says its own words). An `alert` without `module` is a [hub alert](#hub-alerts). Empty
  fields are left out.
- `hub` is the hub's public URL; the app checks that it is the hub of the device `r`, and that `api` is `hub` +
  `/api/notify/public/v1`.
- Calls carry `t0` (when the hub sent the push, Unix milliseconds), `exp` (when it stops ringing, `t0` + `ring_for`),
  the device's own capability `cap` and `api`. The app does not ring a call whose `exp` has passed.
- Alerts carry `t0` too: when the hub took the item, the same in every push of it. An alert has no `exp`, `cap` or
  `api`, so `t0` alone does not make a payload a call (the app tells them apart by `kind` and `exp`).
- An alert may carry `live`, the id of a [live session](CONTRACT.md#live-sessions) of `module` for the same person
  (never with `url`): a tap opens its viewer at `/live/<module>/<live>`, which checks the session when it connects.
  The id is no secret on its own (only the person's own sign-in opens the session), but it travels sealed like
  everything else.
- A [confirmation](#confirmations) (`kind` `confirm`) carries `id`, `module`, `module_name`, `title`, `code`, `t0`,
  `exp` (its `expires_at`, Unix milliseconds), the device's own `cap` and `api`; never its lines, its bundle
  or anything sealed. The app fetches the rest with `cap`.

## Calls

A call is `ringing` until it is `answered` or `declined` on one of the devices, or `missed` once `exp` plus 15 seconds
pass. Each device of the call has its own capability, 32 bytes in base64url without padding (an HMAC of the call and
the device under the hub's `call-cap.key`, so a push sent again carries the same one); the hub keeps its sha256 until
the call ends plus an hour.

All three routes are public (no session: the device may be locked and the session gone). A request with a valid
capability of the call is never limited, so a ringing device always gets through; any other request is under the hub's
public limits per client address (IPv6 per /64; GET 120 a minute, burst 30; POST 30 a minute, burst 10; the hub keeps
the 4096 addresses seen last, and a new one takes the place of the one seen longest ago). An unknown call or a wrong
capability is always 404 `{"error":"not_found"}`. A call whose person the owner left out of its module reads `missed`
to `GET`, and its answer and decline are that 404 (counted against the address's limits like any other) and change
nothing; each of them makes the call due, and its next round ends it `refused`/`no_access`. A module switched off for
the family changes nothing here: its ringing call still answers.

- `GET /api/notify/public/v1/calls/{call}?cap=<cap>` → 200 `{"state": "ringing"}`, or `answered`/`declined` with
  `"device": "iPhone"`, or `missed`. Any capability of the call. While it rings, the app asks every 3 s (± 0.5 s) and
  stops ringing once another device has answered or declined.
- `POST /api/notify/public/v1/calls/{call}/answer` and `…/decline`, body `{"cap": "<cap>", "device": "<device>"}` → 204.
  `device` is optional: with it, only the capability of that device; without it, any capability of the call (it names
  its device anyway, and the result says which kind answered). The app sends it. The first answer or decline while
  the call rings decides; a later one answers
  204 and changes nothing. The app retries on 408, 429, 5xx and network errors (1 s, doubling, `Retry-After` up to
  60 s) until `exp` plus 15 seconds.
- On answer the app reads `speech` (else `title`, then `body`) aloud with the system voice of the text's language,
  then ends the call. The result reaches the module as `answered`, `declined` or `missed`.

## Confirmations

A module's confirmation (CONTRACT.md, "Confirmations") is `open` until a device or the web app decides it, or until its
`expires_at`. What the module sends and gets back is in CONTRACT.md; here is the phone's and the web app's side.

**Its devices.** When the hub takes it, it picks the person's phones with [device keys](#device-keys) (with a bundle,
only the one whose `agree` key it is sealed to; with `trust` or `mint`, only those whose current registration lists
that feature in `confirm_features`) and gives each a capability: these, and only these, may answer it. When none
qualifies, a `requires: device` confirmation ends `no_devices` at once. It looks at them again every minute, and at
once when a device of the person is deleted or replaces its keys: one that is gone, no longer holds the bundle's key or
no longer lists the feature a trust or mint confirmation needs, is dropped, and a `requires: device` confirmation left without any ends
`no_devices` (`key_gone` for a bundle, `no_keys` otherwise). It ends `expired` 15 s after `expires_at`.

**The push.** An alert push like any other (sealed, topic `<bundle>`, collapse id the notification id, expiration the
confirmation's `expires_at`), sent once per device and never again, and to no device at all while the person's
[`confirm` switch](#switches) of the module is off (those phones take it from the app's list, like a phone
without an alert token). `interruption-level` is `time-sensitive` for the first 3 confirmations of an hour per person
and module (`contract.ConfirmUrgentPerHour`; the `urgent` budget of alerts is a separate one) and `active` after that:
a module cannot keep breaking through Focus. The payload says which it is, as for an alert: `"urgent": true` is a
time-sensitive one, and the app's Notification Service Extension must give it the same level (not always
time-sensitive). The Notification Service Extension shows `title` with the module's name and id as the sender, and the
app's own words with the `code` as the body ("Code 4821. Tap to review."). A tap opens the
confirmation sheet. Each device of the confirmation has its own capability `cap`, made as a call's (an HMAC of the
confirmation and the device under `call-cap.key`); the hub keeps its SHA-256 until the confirmation is settled plus an
hour.

**Public routes** (no session: the phone may be locked and its session gone; the limits and the 404 of the call routes):

- `GET /api/notify/public/v1/confirms/{id}?cap=<cap>` → 200, while it is open:

  ```json
  {
    "state": "open",
    "hub": "https://hub.example.com",
    "id": "ntf_k3v7q2m9x4b8c1d5",
    "module": "vault",
    "module_name": "Vault · vault",
    "item": {"id": "vault:lr_7", "acc": "acc_…", "person": "per_…", "kind": "confirm", "title": "…",
             "lines": ["…"], "code": "4821", "requires": "device", "created_at": "…", "expires_at": "…",
             "bundle": {"form": "add", "value": "dsealed.v2.…", "expect": {…}, "receiver": {…}, "context": "…"}}
  }
  ```

  `item` is the module's item exactly as the hub took it, which the phone hashes (`confirm.RequestHash(hub, module,
  item)`) from its decoded strings: the JSON itself may escape characters differently (`<` as `<`). Once settled,
  only `{"state": "approved"}` (or `denied`, `failed`, `expired`, `no_devices`, `refused`); past `expires_at` plus 15 s
  it says `expired` even before the hub has recorded it.
- `POST /api/notify/public/v1/confirms/{id}/answer`, at most 16 KiB:

  ```json
  {"cap": "<cap>", "device": "dAlice-iPhone-000001", "decision": "approved", "reason": "",
   "decided_at": 1800000042123, "device_key": "DsZfSBcO76c880Ox1H834Q", "envelope": "fhenv.v1.…", "sig": "…"}
  ```

  `decision` is `approved`, `denied` or `failed` (with `reason`, CONTRACT.md's: none on an approval, `untrusted` or
  none on a denial, one of the failures' on a failure, `rules` among them for a mint). An approval is always signed
  (`device_key`, `sig` over `confirm.Decision.Statement`, the v2 statement for every decision of a mint); a denial or
  a failure may be (the app signs one when Face ID was done anyway, and sends a plain denial without asking for Face
  ID): a plain one carries no `device_key`, `sig`, `envelope` or `bundle`, and the module gets only `via` and
  `decided_at`. The approval of a mint carries `"bundle": "dsealed.v2.…"`, the bundle the phone made: required there,
  sealed to that device's own `agree` key and with room for the mint's `bound` texts, and refused on any other answer. An unsigned answer is the phone's word and a hint to the module, never
  evidence: its `cap` is the only thing that proves who sent it, and only the phone's own push and the phone's own app
  session are given it. `device` is required: one of the confirmation's devices, with its own `cap`,
  that can still confirm it, holding the signing key `device_key` names; the envelope is there exactly when an
  approval answers a bundle for a receiver, sealed to the receiver's key. `decided_at` is the phone's clock, at most
  `expires_at`.
  **204**: taken. **409** `{"error": "decided", "message": "…", "state": "denied"}`: another device or the web app
  decided first, or the confirmation ended otherwise (`no_devices`, `refused`). **410** `expired`: past `expires_at`
  plus 15 s, decided after `expires_at`, or ended `expired`. **400** `invalid`: the shape, no `device`, a decision or
  reason not of the contract, a signature that does not verify over the request the hub handed out, a key that is not
  that device's (replaced since), a device that can no longer confirm it, an envelope or a bundle where none belongs or
  none where one does, a minted bundle sealed to another key. **404** `not_found`: an unknown confirmation or a wrong `cap` (of that `device`).

**Session routes** (any session of the person; CSRF header on the write):

- `GET /api/me/confirms` → `{"confirms": [{"id", "module", "module_name", "title", "lines", "code", "requires",
  "created_at", "expires_at", "web": true, "receiver": {"name": "Mac (Paseo)", "fingerprint": "YWKM KTLR HZN7 PWC2"}}]}`:
  the viewer's open confirmations, but those of modules the owner left them out of, newest first. `web` says whether
  the web app may approve it (`requires: any` and no bundle); `receiver` only with a bundle or a mint for a receiver,
  or for a trust confirmation the receiver it pairs (never `web`). The app
  shows a banner from it, the web app a list.
- `GET /api/me/confirms/{id}?device=<device>` → the public route's document, plus `"cap"` when `device` is one of the
  confirmation's devices **and the session is that device's own app**: an app session (never a browser's) that signed
  in with the passkey the device is bound to (a device bound to none: any app session of its person). A browser
  session, or another app session of the person, gets the document without `cap`, so it can show the confirmation and
  deny it as the person but cannot answer as the phone. The app opens a confirmation from its banner as from a push,
  also on a phone that takes no alerts or one whose module is muted.
- `POST /api/me/confirms/{id}` with `{"decision": "approved"}` → 204 after a fresh step-up (403 `step_up_required`;
  the web app asks for a passkey right before it sends), only for `requires: any` without a bundle (else
  403 `device_required`, checked first); the result says `via: passkey`. `{"decision": "denied"}` → 204 from any
  session, `via: session`. `decided_at` is the hub's clock. 409 `decided`, 404 `not_found` (another person's, or not
  yet taken by the hub) as above; 410 `expired` once `expires_at` has passed (the grace is for a phone's answer decided
  before it).

A confirmation whose person the owner left out of its module is gone from every route: the public `GET` and answer
are the one 404 (counted against the address's limits), the session `GET` and `POST` are 404 `not_found`, the list
drops it, and nothing is decided. Each of these makes it due, and its next round ends it `refused`/`no_access`. A
module switched off for the family changes nothing here: its open confirmations are listed and decided as before.

**On the phone** (what the app must do; the formats are CONTRACT.md's, the vectors `docs/snippets/confirm-vector.json`):

1. Open the push, fetch the confirmation with `cap`, check that `hub` is the hub of the device `r` and that `id` and
   `module` are the push's, and compute the request hash from `hub`, `module` and `item`.
2. Show the sheet: the hub's `module_name` as the sender, the item's `title` and `lines` as plain text (never a link),
   the `code` large, a countdown to `expires_at`; with a bundle also its `expect` values (as checked once the bundle is
   open), and for a receiver its name, its fingerprint and whether it is pinned (and since when), for `show` how long
   the values will show. Approve and Deny, nothing that approves several at once.
3. With a bundle, verify its signature with this phone's own bundle key (`confirm.VerifyBundle`) before anything
   else: a bundle the phone did not sign (unsigned, or signed by any other key) is refused at once, `failed`/`open`,
   without Face ID and without a trust step, and the person is warned that the data was not saved on this phone.
   On approve, one Face ID (an `LAContext` evaluated once and passed to both Secure Enclave keys). With a bundle:
   - for a receiver, check its short-lived key (`failed`/`receiver_key`) and look up the pin of (hub, module,
     receiver id): none asks "Trust *name*? Fingerprint …" in a step of its own (declined: `denied`/`untrusted`),
     another identity refuses (`failed`/`receiver_changed`, and the person is told);
   - open the bundle with the item's `acc`, `person` and `bundle.form` (`failed`/`open`) and check `expect`
     (`failed`/`mismatch`);
   - for a receiver, build the envelope, sign it with the signing key, seal it (`failed`/`too_large` past 4 KiB);
     for `show`, show the values under their field keys (a confirmation carries no form labels), for `show` seconds
     behind a privacy screen (hidden in the app switcher), then forget them.

   Sign the decision, send it, and overwrite every plaintext.

   With a mint (CONTRACT.md "Minting a bundle"), before Face ID: the item passes the app's copy of `confirm.CheckItem`'s
   mint rules and every generate rule has a length (`failed`/`rules`, unsigned, nothing made); a receiver's key and pin
   as above. The sheet leads, above the module's title, with the facts "To save, sealed to this iPhone": the bound
   site first, then the `bound` and `values` entries in full (joiners written out), named by the form's kept labels
   or plainly ("Website"), and each generated field as "N characters, made on this iPhone". After one Face ID: make
   the values (`confirm.Generate`'s algorithm over `SecRandomCopyBytes`; vectors in
   `docs/snippets/generate-vector.json`), seal the bundle of `mint.form` to this phone's own `agree` key and sign it with its bundle key (`failed`/`too_large` past
   2 KiB), for a receiver seal the same values in the envelope, sign the v2 decision over both and send the bundle with
   it. A new receiver is pinned only then. Never show a generated value; keep nothing; a retry sends the same body.
4. Pins live in the Keychain of this device only, per hub, module and receiver id: the identity key, the name, when.
   The app lists them per module with "Forget"; a forgotten receiver is asked about again.
5. Retry an answer on 408, 429, 5xx and network errors as a call's (1 s, doubling, `Retry-After` up to 60 s) until
   `expires_at` plus 15 s; show a 409's state. Deliveries come at least once: act on each `id` once.
6. **A confirmation named by an answer.** A tab action's or form's answer may carry `confirm`, the hub's id of a
   confirmation (CONTRACT.md "A confirmation in place"); the hub passes it to the app's session only, for an item of
   that module and person it took after the request started. The app fetches it as from its banner and opens it only
   under R1–R9 there: the answering module's, the session's person, with this device's `cap`, fresh against what was
   pending before the tap; in the form's own sheet only a pairing that matches the code this sheet sent; Face ID by
   itself only under R8; no banner suppressed but the one shown. The compact look inside a form's sheet names the
   module by its name alone, without « · id» (R1 and R5 guarantee that the item belongs to the module whose own tab
   opened the sheet); the standard sheet, opened from a push or over another tab, keeps the full label.

**Forms sealed to the device.** The app alone fills a module form with fields that have `seal: device`. For one
submission it seals every such field that has a value, and every text field of the submission, as one bundle
(`confirm.SealBundle`: `{"v": 1, "values": {…}, "bound": {…}}`, info `Tuple("fh-dsealed/v1", hub, module, acc, person,
form, kid)`) to its own `agree` key, with `acc` and `person` from its own session's account and person, and signs it
with its bundle key (`sig` over `Tuple("fh-dsealed-sig/v1", hub, module, acc, person, form, kid, SHA-256(ciphertext))`);
it never seals to a key it was sent. It sends the bundle as the request's `bundle`, the text fields in `values`, and no
key of a device-sealed field. The hub refuses a bundle that is not of the bundle's shape (an unsigned one included),
one whose `kid` is not the `agree` key of one of the person's devices, and one with no room for the text fields it
binds (`confirm.BundleHolds`); it cannot verify the signature. The form the app reads names those key ids
(`"device": {"agree": […]}`, DESIGN.md §8.9): when its own `agree` key's id is not there (no keys put yet, or put
on a hub with push off), the app asks the person to set the phone up before anything is typed.

**The sealed prefill** (CONTRACT.md "Sealed prefill"). A form's read may carry, for the app's session only,
`"bundle": {"form", "value"}`: a bundle the module stores for the row being edited. The app opens it only on the first
read of a sheet the person opened, for a form whose field keys are unique and of the key form (`^[a-z][a-z0-9_]{0,31}$`;
a form that breaks this is not drawn at all), with a `type: sealed`, `seal: device` field and no `pins` field; before
Face ID it
checks that the key id is its own agree key (another of the person's iPhones, or a gone key, falls back without Face
ID) and that the signature verifies with its own bundle key over the binding, with `bundle.form` as the form; then one
Face ID unlocks the agree key alone for this one opening (no signing key; the context is invalidated after), with the
app's reason naming the hub's label of the module. It fills the device-sealed fields only when every sealed value is
for a `type: sealed`, `seal: device` field of the form opened, every bound key is one of its text fields, and every
text field's prefill equals the bound text byte for byte (`confirm.Prefill`, `docs/snippets/prefill-vector.json`). It
decides masking itself (a field ever drawn masked stays masked, trust on first use), covers the values at once when
inactive, in the background or captured (a capture already running included), holds the cover after the background
until a biometrics-only check passes, and wipes them on a device lock it sees, after 60 s in the background while it
runs, on the return after 60 s or after an unlock the system told it about (`protectedDataDidBecomeAvailable`; a quick
lock and unlock it is not told about falls to the biometric gate), and on every dismissal of the sheet (CONTRACT.md,
"Lifetime"); a failed
or cancelled Face ID never deletes the device keys. A save in the prefilled mode seals a fresh bundle, as above.

## The relay

`cmd/pushrelay`: a small stateless server that sends pushes to Apple with the team's key on behalf of any hub, and to
FCM with a Firebase project's service account. It is the only place the APNs key, and the service account, live; a
relay holds either or both (the iPhone app's team runs one with the APNs key, whoever ships an Android app one with
its project's account). It knows a hub only by the key that signs its requests, and it sends only the hub's sealed
payloads, whose content it never sees.

### `POST /v1/send`

```
Authorization: Push <public key>.<unix seconds>.<signature>      (base64url without padding; decimal)
Content-Type: application/json

{"token": "<hex>", "env": "production", "push_type": "voip", "topic": "com.devxpro.familyhub.voip",
 "priority": 10, "expiration": 1765357245, "collapse_id": "", "id": "<uuid>", "payload": {"r": "…", "s": "…"}}
```

- The signature is Ed25519 by the hub's key over
  `"family hub push relay v1\n" + method + "\n" + path + "\n" + unix seconds + "\n" + hex(sha256(body))`; the time must
  be within 60 s of the relay's clock.
- The time and signature must not have come before: the relay remembers the signature of every push it sent to Apple
  for 2 minutes (the 60 s either side a signature is good for) and refuses the same request sent again with 401
  `unauthorized` ("replayed"). A hub seals every push with a new nonce, so its own requests never repeat.
- The request's rules: `token` is hex of 16–100 bytes (taken in either case, sent lowercase); `env` is `production` or
  `sandbox`, and one of the environments the relay serves; `push_type` is `alert` or `voip`; `topic` is one of the
  relay's topics, ending in `.voip` for `voip` and not for `alert`; `priority` is 10 or 5; `expiration` (Unix seconds,
  0: at once or never) is not negative; `collapse_id` is at most 64 bytes; `id`, when set, is a UUID; `payload` is at
  most 4096 bytes (`alert`) or 5120 (`voip`); the request is at most 8 KiB.
- `payload` is exactly the hub's (see "Delivery" and "The sealed payload"), nothing more and nothing else:
  - `voip`: `{"r": "<device id>", "s": "<sealed>"}`;
  - `alert`: `{"aps": {"alert": {"title-loc-key": "PUSH_TITLE", "loc-key": "PUSH_BODY"}, "sound": "default",
    "mutable-content": 1, "interruption-level": "active" | "time-sensitive"}, "r": "<device id>", "s": "<sealed>"}`;
  - `r` matches `^[A-Za-z0-9_-]{16,64}$`; `s` is standard, padded base64 of at most 4816 characters (a nonce, 14
    blocks of 256 bytes and a tag: the largest a VoIP push holds).

  The relay sends it to Apple encoded again in that field order, which for the hub's own payloads is the very bytes
  it sent; any other key, value or type is 400 `bad_request`.
- **An FCM push** (an Android phone's) says `"service": "fcm"`: `token` is the FCM registration token as the app got
  it (16–1024 letters, digits, `_`, `-`, `:`; never lowercased); `env`, `collapse_id` and `id` are empty; `topic` is
  one of the relay's Android apps (its applicationId, else 403 `topic`); `push_type` is `voip` (a call) or `alert`;
  `payload` is `{"r", "s"}` for both, at most 4096 bytes of keys and values as FCM counts them (`"r"`, `r`, `"s"`, `s`;
  413 `too_large` past it). The relay sends FCM HTTP v1 `messages:send`: `message.token`, `message.data` `{"r", "s"}`,
  no notification, and `message.android` with `priority` `high` (`normal` for priority 5), `ttl` from now to
  `expiration` in whole seconds (`0s` without one, at most a day: no item lives longer in the hub, and FCM keeps up to
  100 pushes for an offline install) and `restricted_package_name` the topic. It
  authorizes with an OAuth 2.0 access token for the scope `https://www.googleapis.com/auth/firebase.messaging`, got
  from Google's token endpoint with an RS256 assertion signed by the service account (its `iat` a minute before the
  relay's clock, so a clock a little ahead is no refusal; `exp` an hour after `iat`) and kept until 5 minutes before
  it expires; a 401 gets a new token and the push once more; the whole send has 12 s. While the token endpoint refuses
  the assertion, the relay does not ask it at every push: after a second refusal in a row every FCM push gets
  `refused` at once for 30 s, then 1, 2, 4 and at most 5 minutes between asks; a token Google hands out ends it. A relay without FCM answers an
  FCM push 403 `topic` (a relay older than FCM: 400 `bad_request`), one without APNs an Apple push 403 `env`.
- **200** is Apple's own answer, whatever it was: `{"status": 410, "reason": "Unregistered", "apns_id": "…"}`. For FCM
  it is FCM's status and its error code: `{"status": 404, "reason": "UNREGISTERED"}`.
- Any other status is the relay's refusal and the push never reached Apple: `{"error": "<code>", "words": "<a
  sentence>"}` with `unauthorized` (401: the signature, the time, or a replay), `bad_request` (400: any rule above, a
  topic that does not fit the push type and a payload of another shape included), `topic` (403: a topic the relay
  does not serve), `env` (403: an environment the relay's key does not serve), `too_large` (413), `rate_limited` (429,
  `Retry-After` in seconds), `refused` (502), `apns_unreachable` (502) or `fcm_unreachable` (502: FCM or Google's token
  endpoint could not be reached).
- `env` is also Apple's 403 `BadEnvironmentKeyIdInToken` or `BadCertificateEnvironment`: the key does not serve that
  environment, so only pushes to it fail. Any client can cause it; it says nothing about the key.
- `refused` is Apple's 403 with a reason about the relay's key itself, for every push: `InvalidProviderToken`,
  `MissingProviderToken` or `BadCertificate`, and `ExpiredProviderToken` once a freshly signed token was refused as
  well (the relay's clock is wrong). Any other 403 is an answer (200). For FCM, `refused` is Google refusing the service
  account for every push: its token endpoint refused the assertion (a deleted or disabled key, a wrong clock), FCM
  answered 401 to a fresh access token, or 403 `PERMISSION_DENIED`; FCM's 403 `SENDER_ID_MISMATCH` is about one token,
  an answer.
- To Apple the relay sends `apns-push-type`, `apns-topic`, `apns-priority` and `apns-expiration` always,
  `apns-collapse-id` and `apns-id` when set, with an ES256 provider token that it signs again every 50 minutes. On
  `ExpiredProviderToken` it signs a new one at once and sends the push once more. A request that fails in the
  connection itself within 2 s goes once more on a new connection (so a push may, rarely, reach Apple twice). Each
  request to Apple has 10 s.

### Limits

Token buckets: the hour's count comes back evenly over the hour, the burst is what may go at once. A key new to the
relay starts with its whole burst, except an address (10) and an IPv6 /48 (20), which then grow at the hour's rate.

| Bucket | Per hour | Burst | Counted |
|---|---|---|---|
| per IPv6 /48 | 7200 | 600 | before the signature is checked, so unsigned requests count too |
| per client address | 3600 | 300 | before the signature is checked |
| per hub key, `voip` | 1800 | 200 | after the request's rules, and only for a push the two buckets below admitted |
| per hub key, `alert` | 1800 | 200 | the same, its own bucket |
| per hub key and device token, `voip` | 30 | 10 | after the request's rules |
| per hub key and device token, `alert` | 60 | 20 | after the request's rules |
| per device token, `voip` | 60 | 20 | after the request's rules |
| per device token, `alert` | 120 | 30 | after the request's rules |

- The client address is the TCP peer's, unless the peer is one of the relay's trusted proxies
  (`PUSHRELAY_TRUSTED_PROXIES`): then it is `CF-Connecting-IP`, else the right-most `X-Forwarded-For` hop that is not a
  trusted proxy. An IPv6 client counts by its /64, and by its /48 as well.
- **The hub key has a bucket for each push type**, so a module's flood of alerts can never spend the budget of calls.
  A key's bucket is spent last: a push the per-key-and-device or the per-device bucket refuses costs the key nothing,
  and when the key's own bucket refuses a push, the tokens of the device's two buckets come back.
- **Fan-out.** An alert is one push for every device of the person with an alert token (an iPhone and a watch: two), and
  each one counts against its device's own buckets. The hub lets a module send 30 alerts per person in 10 minutes
  (180 an hour); a hub's share of one device is 60 an hour (burst 20), so what is over it is refused with 429 and
  tried again by the hub until the alert's deadline. At most the sum of its devices' shares reaches the key's `alert`
  bucket: 1800 an hour are 30 devices at their share, and a hub with more alert devices than that reaches the key's
  budget, which slows alerts and never calls.
- A hub spends at most half of a device's budget, so that another hub that knows the device's token cannot keep the
  device's own hub from it. A reminder rings at most 5 times in 10 minutes, 30 an hour: one hub's share holds it.
  Whoever makes many keys still shares the device's budget; only binding tokens to hubs would end that.
- **FCM pushes** count against the same buckets as Apple's of their push type, the token by its own bytes: a hub's
  share of one Android install's calls is that of an iPhone's.
- An address or a hub key more than 25 of whose last 50 pushes to Apple were answered `BadDeviceToken` is refused for
  an hour (429, before anything else), its FCM pushes too: Apple disconnects a provider that sends many bad tokens, and
  the relay's connection is every hub's. FCM's answers are not counted. The count starts again after an hour without
  pushes.
- Each table (the buckets, the bad-token counts, the signatures) holds at most 50,000 keys (100,000 signatures).
  Past that, a key it does not hold yet is refused with 429 (the relay is busy, `Retry-After: 60`) while the keys it
  holds go on; it forgets the keys whose buckets are full again once a minute. All tables full are about 55 MiB.

### Also

- `GET /healthz` → 200 `ok`; `GET /v1/info` → `{"version": "…", "topics": […], "envs": ["production"]}`, with
  `"fcm": ["<applicationId>", …]` on a relay with FCM (and no `topics` or `envs` on one without APNs). Neither is
  limited.
- Configuration:

  | Variable | Default | Meaning |
  |---|---|---|
  | `PUSHRELAY_APNS_KEY_FILE` | none | the APNs key (`.p8`): a regular file of the relay's own user, mode 0400 or 0600, an ECDSA P-256 key; empty: no pushes to Apple |
  | `PUSHRELAY_APNS_KEY_ID` | required with the key | the key's id, 10 characters |
  | `PUSHRELAY_APNS_TEAM_ID` | required with the key | the developer team's id, 10 characters |
  | `PUSHRELAY_FCM_CREDENTIALS_FILE` | none | a Firebase project's service account key (the JSON Google hands out): a regular file of the relay's own user, mode 0400 or 0600, with an RSA key of 2048 bits or more; empty: no pushes to FCM |
  | `PUSHRELAY_FCM_APPS` | required with FCM | comma-separated applicationIds of the Android apps FCM pushes may go to |
  | `PUSHRELAY_TOPICS` | the app's four topics: `com.devxpro.familyhub`, `com.devxpro.familyhub.voip`, `com.devxpro.familyhub.watchkitapp`, `com.devxpro.familyhub.watchkitapp.voip` | comma-separated |
  | `PUSHRELAY_ENVS` | `production` | comma-separated environments the key serves, `production` and/or `sandbox`; a topic-specific key serves one |
  | | | At least one of the APNs key and the FCM service account is required; `PUSHRELAY_TOPICS` and `PUSHRELAY_ENVS` are Apple's only. Without the APNs key, the relay refuses to start when `PUSHRELAY_APNS_KEY_ID`, `PUSHRELAY_APNS_TEAM_ID`, `PUSHRELAY_TOPICS` or `PUSHRELAY_ENVS` (other than its default `production`) is set: a relay for Apple that lost its key file line does not run with Apple switched off. |
  | `PUSHRELAY_LISTEN` | `:8080` | the listen address |
  | `PUSHRELAY_TRUSTED_PROXIES` | none | comma-separated CIDRs whose `CF-Connecting-IP` or `X-Forwarded-For` names the client |

- It logs one line per push: the time, `hub` and `token` (the first 8 bytes, in hex, of the SHA-256 of the hub key's
  32 bytes and of the token's bytes), the topic, the push type, the environment (`"service": "fcm"` for FCM), and
  Apple's or FCM's status and reason. Never a payload, a whole token or a whole key. It writes nothing to disk. Its
  memory is bounded by its tables (`GOMEMLIMIT` in its compose file), so a flood is refused rather than restarting it,
  which would forget every limit.
- [`deploy/pushrelay/`](../deploy/pushrelay/README.md) has its Dockerfile, a compose file (the relay and its own
  Cloudflare tunnel) and how to run it.
- A hub's Go client is `internal/pushrelay.Client`: `Send` returns Apple's answer, or a `*RefusalError` with the
  relay's status, code and `Retry-After`.

## Lifecycle

| Event | What happens to devices |
|---|---|
| The app signs out of the hub | it deletes its devices (`DELETE`) |
| The passkey the device was registered with is deleted | its devices are dropped within a minute (a sweep every minute, and before every delivery); the person's other sessions end with it |
| The person leaves the account, is disabled, reaches the end of their term or is erased | their devices are dropped |
| Apple answers 410, `BadDeviceToken` or `DeviceTokenNotForTopic` | that token is dropped; a device without a VoIP token is dropped |
| FCM answers `UNREGISTERED` | the Android device that still holds that token is dropped |
| FCM answers `SENDER_ID_MISMATCH` | that token is cleared; the Android device and its keys stay |
| The person deletes a device on the web or in the app | it is dropped; while its app still has a session it registers again when it starts |
| Another device registers its token | a device of the same person is replaced; another person's loses that token only |
| "Sign out other devices" | sessions end; devices stay (they are bound to passkeys, not to sessions) |
| The app puts new [device keys](#device-keys) (Face ID enrolled again, or reset in the app) | the old keys are forgotten; bundles sealed to the old `agree` key can never be opened again |
| A device with keys is dropped (any row above) | its keys go with it; its open confirmations end `no_devices` when no other of their devices can take them (at once when the person or the device deletes it, else within a minute); a `requires: any` one stays open for the web app |

**A lost or stolen phone.** Delete its passkey on the passkeys page (`DELETE /api/me/passkeys/:id`, with a step-up):
that ends every other session of the person, the phone's too, so it cannot register again, and drops its devices (the
watch's too) within a minute, with their secrets. Deleting only the device is not enough while the phone has a session.
A device registered by a session that named no passkey (before gatekeeper v0.7.0) is bound to none: delete it too.

## Threats

- **An Android phone's relay and Google** see what the relay and Apple see of an iPhone (the FCM token, the
  applicationId, the time, sealed bytes), and so does Cloudflare in front of that relay. That relay is another
  operator's than the iPhone app's (whoever ships the Android app holds the Firebase project): a hub that serves the
  Android app trusts it as it trusts the iPhone app's relay. Anyone with the service account and an FCM token can send
  that install a data message; one the hub did not seal does not open, and the app draws nothing of it.
- **The relay, Cloudflare in front of it, and Apple** see device tokens, the topic, the time and sealed bytes; never the
  text, the module or the person's name. The relay and Cloudflare also see the hub's address and key, so they can tell
  which hubs push to one app install (its tokens are the same on every hub it connects to). A relay that lies about
  Apple's answer can make the hub drop a token; a relay that drops pushes stops them. A request seen on the way cannot
  be sent again: the relay refuses a signature it has sent.
- **A stolen device secret** lets its holder change that device's tokens: send its pushes to another device, which
  cannot open them, or stop them. It never reads a payload, answers a call or a
  confirmation, or sets the device's keys.
- **A token someone has seen** (another hub's operator, a leaked backup) registered on this hub by another person
  clears that token on its device here, which then gets no pushes of that kind until its app sends it again (at the
  next launch of the iPhone app, which puts its own entry and its watch's every time; a watch's own token update goes
  out only when its token changes, so a watch waits for the phone's put); it never deletes the device, and the hub logs
  both device ids. Pushes to it from the other person's device do not open.
- **A capability** answers or declines one call for one device, until the call ends; it is in the sealed payload only,
  and, for a confirmation, in the session route of the device's own app (not a browser's, not another passkey's app
  session). The capabilities are made with `call-cap.key`, which nothing else uses: `push-relay.key` cannot forge one.
- **Duplicates**: delivery is at least once; every push names its notification (`id`, `t0`, apns-id, an alert's
  collapse id), and devices deduplicate by `id`.
- **Confirmations and device keys**: what a lying module, a lying hub, a stolen receiver key, a replay, approval fatigue
  and a lost phone can do is in [SECURITY.md](SECURITY.md#confirmations-device-keys-and-re-sealing).
- **A module** chooses only the person and the text; the hub decides the devices, checks the account and the switches,
  and limits the rate.
- **Anyone who has seen a device token** (the operator of any hub the person ever connected to, a hub's leaked
  database or backup, the relay's operator, Cloudflare) keeps it, and anyone can make a key the relay accepts. With
  both they can push to that device, within the relay's limits, but only the hub's sealed shape: a payload they cannot
  seal for the device does not open, so the app shows its own fallback banner ("Family Hub", "New notification",
  time-sensitive at worst) or, for a VoIP push, a brief ring it ends at once. They choose no word, link or sound. Their
  key spends at most half of the device's budget, so the device's own hub keeps ringing it; many keys share the
  device's budget among them. Binding tokens to the hubs the app is signed in to would end this.
- **The watch's alert token is a new handle.** The Apple Watch app has an alert token of its own, so a watch can be
  reached on its own: anyone who has seen it (the operator of any hub the person connected the watch to, a leaked
  backup, the relay's operator, Cloudflare) can send it the relay-shaped push, up to the per-device limits. That push
  shows only the fallback words, "Family Hub" and "New notification", `time-sensitive` at worst; no text of theirs can
  appear, since the relay forwards only the sealed shape's own keys. The fix is the same binding of tokens to hubs as
  above (the review's SR1-03); it is deferred.
