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
hub seals every payload with a key the device made and sent only to the hub.

Contents: [configuration](#configuration) · [devices](#devices) · [switches](#switches) ·
[delivery](#delivery) · [the sealed payload](#the-sealed-payload) · [calls](#calls) · [the relay](#the-relay) ·
[lifecycle](#lifecycle) · [threats](#threats).

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `FH_PUSH_RELAY` | `https://push.devxpro.net` | The relay's origin, without a path, query or credentials (a path is refused at the start: requests are signed over the relay's own paths); `off` turns pushes off (every outbox item ends `refused`/`disabled`, registering a device and a test answer 409 `push_off` while listing, switching and deleting devices still work, discovery says `"push": false`). |
| `FH_APP_BUNDLES` | `ios:com.devxpro.familyhub,watchos:com.devxpro.familyhub.watchkitapp` | `platform:bundle` pairs whose devices may register. |

The hub signs its requests to the relay with an Ed25519 key of its own, made at the first start and kept in the data
directory (`data/hub/keys/push-relay.key`, 0600); it is never the key the hub signs module identities with. The relay keeps
no state about hubs, so a new key changes nothing but the hub's rate-limit bucket. The call capabilities are made with
another key, `data/hub/keys/call-cap.key` (32 random bytes, 0600, made at the first start): the key that identifies
the hub to the relay cannot make one. A new `call-cap.key` ends only the calls ringing at that moment.

The hub reads the relay's `GET /v1/info` at the start and every 10 minutes, and keeps the last good answer: the
environments it lists (`envs`) are the ones devices may register for. Until the relay has answered, and for a relay
that lists none, that is `production` alone.

The discovery document (`GET /.well-known/family-hub`) gains `"push": true` when the hub can send; the app offers
notifications and calls only then. It also says `"watch_alerts": true` whenever `push` is true (false otherwise): this
hub takes an `alert_token` from a `watchos` device and sends alerts to it too. A hub older than v1.9.0 has no such key
(read it as false) and answers 400 to a watch's `alert_token`, so the app sends the watch's alert token only to a hub
that says so.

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
  "ring": true
}
```

| Field | Rule |
|---|---|
| `platform` | `ios` or `watchos` |
| `bundle` | the bundle `FH_APP_BUNDLES` names for the platform |
| `env` | `production` (TestFlight and the App Store) or `sandbox` (a development build); only an environment the relay serves (its `/v1/info`), else 409 `env_unsupported` |
| `voip_token` | hex of 16–100 bytes: the PushKit token. Required to ring the device |
| `alert_token` | optional, hex of 16–100 bytes: the notification token, an iPhone's or an Apple Watch's own. Required for alerts. A hub that does not say `watch_alerts` in discovery (older than v1.9.0) refuses it on a `watchos` device. A request that carries a watch's `alert_token` and gets 400 `invalid` is sent once more without it (the VoIP token and a first registration always go); the app sends that hub the watch's alert token again only after a fresh discovery says `watch_alerts` |
| `seal_key` | standard base64 of 32 random bytes the device made: the key of its [sealed payloads](#the-sealed-payload). The hub never returns it |
| `name` | `iPhone` or `Apple Watch`: the kind of device, never the person's own name for it |
| `ring` | optional, default `true` on creation: «Звонить на это устройство» |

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
  passkey.
- A token belongs to one install of the app. When a device registers (or [updates](#the-devices-own-updates)) a
  `voip_token` or `alert_token` that another device of the hub holds: a device of **the same person** is its reinstall
  and is deleted; on **another person's** device only that token is cleared (that device gets no pushes of that kind
  until its app sends the token again: the iPhone's own entry does so at every launch, and a watch's entries are put
  again once per launch too, from the phone), and the hub logs both device ids. A token never deletes a stranger's
  device.

`Device`, as every device API answers it:

```json
{"id": "d7Qx…", "platform": "ios", "name": "iPhone", "ring": true, "alerts": true,
 "created_at": "2026-12-10T09:00:00.000Z", "last_used_at": "2026-12-10T09:30:00.000Z"}
```

`alerts` says whether it has an alert token; `last_used_at` is the last push sent to it or update from it.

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
without an alert token is 400 `invalid`. 5 per person in 10 minutes, then 429.

### The device's own updates

PushKit hands the app a new token in the background, when no session can be opened (that needs Face ID). The device
updates itself with its secret instead:

- `POST /api/notify/public/v1/devices/{device}/tokens` with `Authorization: Device <secret>`, body
  `{"voip_token": "<hex>", "alert_token": "<hex>"}` (each optional; `""` clears the alert token) → 204.
- `DELETE /api/notify/public/v1/devices/{device}` with the same header → 204.
- An unknown device or a wrong secret → 404 `{"error":"not_found"}`, the same for both.

## Switches

### `GET /api/me/notify`

```json
{
  "push": true,
  "modules": [{"id": "notes", "name": "Hello notes", "kinds": ["alert", "call"], "alert": true, "call": true}],
  "devices": [{"id": "d7Qx…", "platform": "ios", "name": "iPhone", "ring": true, "alerts": true, "…": "…"}]
}
```

`modules` holds the modules the viewer sees among the family's services that declare `notify`; `kinds` are the
manifest's, and only a declared kind has its switch (`alert`, `call`). A switch never set is on.

### `PUT /api/me/notify/{module}`

`{"alert": false}`, `{"call": true}` or both → 204. A kind the module does not declare → 400 `invalid`; a module the
viewer does not see, or one without `notify`, → 404 `not_found`. The switch is the person's own: an item of a kind
switched off ends `off` without being sent.

## Delivery

| Kind | Sent to | When there is none |
|---|---|---|
| `call` | a VoIP push to every device of the person with `ring` on and a `voip_token` | `no_devices` |
| `alert` | an alert push to every device of the person with an `alert_token`, `ios` and `watchos` alike: the watch gets its own push, to its own topic, besides the iPhone's | `no_devices` |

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
an unreadable one rings as «Family Hub» and ends at once.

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
- as the sender, always the hub's name of the module (`module_name`, else its id), never the module's own words;
- the body, with a module's own `subtitle` as its first line;
- the thread (the module) and the interruption level.

It writes nothing into `userInfo`. When it cannot open the payload, the app's own strings `PUSH_TITLE` and `PUSH_BODY`
stay («Family Hub», «Новое уведомление»).

A tap opens the payload again and acts only on what it opened, never on another key of the notification. It opens
`url`, else the module's tab, else the app. A link outside the hub's own address opens only after the person has seen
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

Every round that sends again checks the person's switch, the module (switched on for the account and visible to it)
and the person's membership again, as the first did: an alert retried after the person switched alerts off ends
`off`, and so on (unless a device took the alert already: then it ends `delivered`).

**Delivery is at least once.** A push may reach a device twice: the hub sends a round again when it died in the
middle (after a minute), and the relay tries a connection that failed once more. A push sent again carries the same
`id`, `t0`, apns-id and, for an alert, collapse id. Devices deduplicate by `id`: the app shows, rings and opens each
notification once, and drops a call whose `exp` has passed.

**The intake.** The hub takes a module's outbox items at most 100 at once and then 60 a minute (what it does not take
it does not acknowledge: it stays in the module's outbox), and does not ask a module with more than 500 items open in
the hub until they are fewer. Each module's results go back through a loop of its own, and the modules take turns in
the queue of due items: one module's flood or slowness does not hold back another's calls.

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
  "title": "…", "subtitle": "…", "body": "…", "speech": "…", "url": "https://…",
  "urgent": false,
  "t0": 1765357200000,
  "exp": 1765357245000,
  "cap": "<43 characters>",
  "api": "https://hub.example.com/api/notify/public/v1"
}
```

- `kind` is `call`, `alert` or `test` (a [test](#post-apimedevicesdevicetest) call or alert: no module, no title;
  the app shows and says its own words). Empty fields are left out.
- `hub` is the hub's public URL; the app checks that it is the hub of the device `r`, and that `api` is `hub` +
  `/api/notify/public/v1`.
- Calls carry `t0` (when the hub sent the push, Unix milliseconds), `exp` (when it stops ringing, `t0` + `ring_for`),
  the device's own capability `cap` and `api`. The app does not ring a call whose `exp` has passed.
- Alerts carry `t0` too: when the hub took the item, the same in every push of it. An alert has no `exp`, `cap` or
  `api`, so `t0` alone does not make a payload a call (the app tells them apart by `kind` and `exp`).

## Calls

A call is `ringing` until it is `answered` or `declined` on one of the devices, or `missed` once `exp` plus 15 seconds
pass. Each device of the call has its own capability, 32 bytes in base64url without padding (an HMAC of the call and
the device under the hub's `call-cap.key`, so a push sent again carries the same one); the hub keeps its sha256 until
the call ends plus an hour.

All three routes are public (no session: the device may be locked and the session gone). A request with a valid
capability of the call is never limited, so a ringing device always gets through; any other request is under the hub's
public limits per client address (IPv6 per /64; GET 120 a minute, burst 30; POST 30 a minute, burst 10; the hub keeps
the 4096 addresses seen last, and a new one takes the place of the one seen longest ago). An unknown call or a wrong
capability is always 404 `{"error":"not_found"}`.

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

## The relay

`cmd/pushrelay`: a small stateless server that sends pushes to Apple with the team's key on behalf of any hub. It is
the only place the APNs key lives. It knows a hub only by the key that signs its requests, and it sends only the hub's
sealed payloads, whose content it never sees.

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
- **200** is Apple's own answer, whatever it was: `{"status": 410, "reason": "Unregistered", "apns_id": "…"}`.
- Any other status is the relay's refusal and the push never reached Apple: `{"error": "<code>", "words": "<a
  sentence>"}` with `unauthorized` (401: the signature, the time, or a replay), `bad_request` (400: any rule above, a
  topic that does not fit the push type and a payload of another shape included), `topic` (403: a topic the relay
  does not serve), `env` (403: an environment the relay's key does not serve), `too_large` (413), `rate_limited` (429,
  `Retry-After` in seconds), `refused` (502) or `apns_unreachable` (502).
- `env` is also Apple's 403 `BadEnvironmentKeyIdInToken` or `BadCertificateEnvironment`: the key does not serve that
  environment, so only pushes to it fail. Any client can cause it; it says nothing about the key.
- `refused` is Apple's 403 with a reason about the relay's key itself, for every push: `InvalidProviderToken`,
  `MissingProviderToken` or `BadCertificate`, and `ExpiredProviderToken` once a freshly signed token was refused as
  well (the relay's clock is wrong). Any other 403 is an answer (200).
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
- An address or a hub key more than 25 of whose last 50 pushes Apple answered `BadDeviceToken` is refused for an hour
  (429, before anything else): Apple disconnects a provider that sends many bad tokens, and the relay's connection is
  every hub's. The count starts again after an hour without pushes.
- Each table (the buckets, the bad-token counts, the signatures) holds at most 50,000 keys (100,000 signatures).
  Past that, a key it does not hold yet is refused with 429 (the relay is busy, `Retry-After: 60`) while the keys it
  holds go on; it forgets the keys whose buckets are full again once a minute. All tables full are about 55 MiB.

### Also

- `GET /healthz` → 200 `ok`; `GET /v1/info` → `{"version": "…", "topics": […], "envs": ["production"]}`. Neither is
  limited.
- Configuration:

  | Variable | Default | Meaning |
  |---|---|---|
  | `PUSHRELAY_APNS_KEY_FILE` | required | the APNs key (`.p8`): a regular file of the relay's own user, mode 0400 or 0600, an ECDSA P-256 key |
  | `PUSHRELAY_APNS_KEY_ID` | required | the key's id, 10 characters |
  | `PUSHRELAY_APNS_TEAM_ID` | required | the developer team's id, 10 characters |
  | `PUSHRELAY_TOPICS` | the app's four topics: `com.devxpro.familyhub`, `com.devxpro.familyhub.voip`, `com.devxpro.familyhub.watchkitapp`, `com.devxpro.familyhub.watchkitapp.voip` | comma-separated |
  | `PUSHRELAY_ENVS` | `production` | comma-separated environments the key serves, `production` and/or `sandbox`; a topic-specific key serves one |
  | `PUSHRELAY_LISTEN` | `:8080` | the listen address |
  | `PUSHRELAY_TRUSTED_PROXIES` | none | comma-separated CIDRs whose `CF-Connecting-IP` or `X-Forwarded-For` names the client |

- It logs one line per push: the time, `hub` and `token` (the first 8 bytes, in hex, of the SHA-256 of the hub key's
  32 bytes and of the token's bytes), the topic, the push type, the environment, and Apple's status and reason. Never
  a payload, a whole token or a whole key. It writes nothing to disk. Its memory is bounded by its tables
  (`GOMEMLIMIT` in its compose file), so a flood is refused rather than restarting it, which would forget every limit.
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
| The person deletes a device on the web or in the app | it is dropped; while its app still has a session it registers again when it starts |
| Another device registers its token | a device of the same person is replaced; another person's loses that token only |
| «Выйти на других устройствах» | sessions end; devices stay (they are bound to passkeys, not to sessions) |

**A lost or stolen phone.** Delete its passkey on the passkeys page (`DELETE /api/me/passkeys/:id`, with a step-up):
that ends every other session of the person, the phone's too, so it cannot register again, and drops its devices (the
watch's too) within a minute, with their secrets. Deleting only the device is not enough while the phone has a session.
A device registered by a session that named no passkey (before gatekeeper v0.7.0) is bound to none: delete it too.

## Threats

- **The relay, Cloudflare in front of it, and Apple** see device tokens, the topic, the time and sealed bytes; never the
  text, the module or the person's name. The relay and Cloudflare also see the hub's address and key, so they can tell
  which hubs push to one app install (its tokens are the same on every hub it connects to). A relay that lies about
  Apple's answer can make the hub drop a token; a relay that drops pushes stops them. A request seen on the way cannot
  be sent again: the relay refuses a signature it has sent.
- **A stolen device secret** lets its holder change that device's tokens: send its pushes to another device, which
  cannot open them, or stop them. It never reads a payload or answers a call.
- **A token someone has seen** (another hub's operator, a leaked backup) registered on this hub by another person
  clears that token on its device here, which then gets no pushes of that kind until its app sends it again (at the
  next launch of the iPhone app, which puts its own entry and its watch's every time; a watch's own token update goes
  out only when its token changes, so a watch waits for the phone's put); it never deletes the device, and the hub logs
  both device ids. Pushes to it from the other person's device do not open.
- **A capability** answers or declines one call for one device, until the call ends; it is in the sealed payload only.
  The capabilities are made with `call-cap.key`, which nothing else uses: `push-relay.key` cannot forge one.
- **Duplicates**: delivery is at least once; every push names its notification (`id`, `t0`, apns-id, an alert's
  collapse id), and devices deduplicate by `id`.
- **A module** chooses only the person and the text; the hub decides the devices, checks the account and the switches,
  and limits the rate.
- **Anyone who has seen a device token** (the operator of any hub the person ever connected to, a hub's leaked
  database or backup, the relay's operator, Cloudflare) keeps it, and anyone can make a key the relay accepts. With
  both they can push to that device, within the relay's limits, but only the hub's sealed shape: a payload they cannot
  seal for the device does not open, so the app shows its own fallback banner («Family Hub», «Новое уведомление»,
  time-sensitive at worst) or, for a VoIP push, a brief ring it ends at once. They choose no word, link or sound. Their
  key spends at most half of the device's budget, so the device's own hub keeps ringing it; many keys share the
  device's budget among them. Binding tokens to the hubs the app is signed in to would end this.
- **The watch's alert token is a new handle.** The Apple Watch app has an alert token of its own, so a watch can be
  reached on its own: anyone who has seen it (the operator of any hub the person connected the watch to, a leaked
  backup, the relay's operator, Cloudflare) can send it the relay-shaped push, up to the per-device limits. That push
  shows only the fallback words, «Family Hub» and «Новое уведомление», `time-sensitive` at worst; no text of theirs can
  appear, since the relay forwards only the sealed shape's own keys. The fix is the same binding of tokens to hubs as
  above (the review's SR1-03); it is deferred.
