# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Fixed

- **Web, Admin:** the bar with the sections of «Resources» stands in its place from the first frame on a phone; it slid in with
  the page. A container's lines «Peak in the last hour» and its cache stay once they are there, so the rows below do not move
  with the numbers. After a module was removed, Admin opens with the new list. «Free up space» stays on its question until
  the job's steps are known.

## [1.26.0] - 2027-01-01

Now every screen of the web app and of the iPhone app opens whole. 1.25.0 said so, but it was true only of the modules'
screens, the forms and Services: Family, Admin, their pages and the rest still filled in, one answer after another.

### Upgrade notes

- **Rebuild the hub only**: `docker compose build hub`, then `docker compose up -d --no-deps hub`. No module restarts, no
  `.env` change, no data step; going back to 1.25.0 needs nothing but the older image. The deployer's conformance suite
  has one new warning, which can wait for the next full release.
- **A web page that is open over this update must be reloaded once.** From 1.26.0 on the app does that by itself.
- MCP Gatekeeper v0.15.0. An application of your own on it: its routes need `reads` (its changelog).

### Changed

- **Each app has one mechanism that draws every screen** ([docs/DESIGN.md, "Screen = one
  frame"](docs/DESIGN.md#41-screen--one-frame)): a screen names everything it draws, all of it is read together, and a read
  changes the screen once. "The hub has none of it" is an answer like any other, so a row that depends on a feature never
  comes in late.
- **The iPhone app** (1.5.0): all of its screens are on it (Services, Family, Admin, Resources, the tunnels, the modules'
  tabs, pages and forms, the setup sheets, the screen viewer, confirmations, the sign-in). A launch waits up to 600 ms for
  the hub's answers before it draws the last ones it kept, the other tabs are read ahead, and still bars have the last shape
  of the screen they stand for. Newer data that comes by itself fades in as one picture; no row slides.
- **The web app**: every page is on it, Family and its pages, Admin, sign-in, setup, join and consent too. A route names
  everything its page draws from; the page is mounted when all of it is known, and a placeholder of its shape stands in
  until then.
- **Web, newer data changes a page once**, and the old picture fades into the new one; nothing happens when nothing changed.
  What the person does changes the page once, with the hub's answer.
- **Web, no answer holds the app back:** its start is blank for a second at most, also when the hub hangs, and an
  administrator's takes no longer than a member's; the dots on the tabs, the icons and why a service is down fade in when
  they are there. A start without a network comes back by itself.
- **Web, an app that stays open over a hub update** opens every page: one whose code is gone is loaded from the hub again. No
  tap ends on a bare error page.
- **Web, rows open their pages again** after the hub's discovery document could not be read once (it took a reload), and the
  update check of a module has a minute to answer.
- **Web, a module's tab that the person may not see any more**, or that is gone, no longer shows its last content.
- **Web, no entrances:** sign-in, setup, join and consent are there as a whole.
- **Web, a module's update check keeps its row:** "Checking for updates…", then what there is; "What's new" is in the same row.
- **Web, a service's setup and "Who can use it" open with their content**, the pressed row waiting; "Connect a device" asks for the
  passkey first and opens with the link.
- **The contract says what a tab read means** ([docs/CONTRACT.md, "Tabs"](docs/CONTRACT.md#tabs)): the apps read a person's
  tabs when they start or come back to the front, so `GET /hub/v1/tab` has no side effect and does not mean that the person
  looked.
- **The contract says what of a tab stays still** ([docs/CONTRACT.md, "What stays
  still"](docs/CONTRACT.md#what-stays-still)): the title is the tab's label, what waits for the person is the attention
  card, ids and the list's shape do not follow the clock, and a module that has just started shows the last known state.
  `hubctl module check` warns of a title that is not the label.

### Fixed

- The iPhone app's Admin: the Telegram sheet opened before its settings were read showed an empty chat and saved it; after an
  update the module's page still offered it; installing a kept module again said "updated"; a page opened while the app was
  not in front stopped reading.
- The iPhone app's screen viewer took taps as control before it knew that the screen was only watched.
- The iPhone app, signed in again on the same hub with another person's passkey, kept the tab bar and the open tab of the
  person before, and could show the title of a confirmation that waited for them.
- **Web, Admin → Alerts** said that Telegram is not set up until its answer came, and the consent page told an owner to ask
  the owner.

## [1.25.0] - 2027-01-01

Every screen of the web app and of the iPhone app (1.5.0) opens whole, in one frame: a person sees the old screen or
the new one, never a list that fills in, a button that comes late or a row that jumps.

### Upgrade notes

- **Rebuild the hub and the deployer.** The deployer's own code did not change, but it runs the conformance suite before
  every install and update, and only this version's has the two new checks below. `docker compose build` and
  `docker compose up -d`; the deployer's restart restarts every module once. No `.env` change and no data step, and
  nothing new is stored: going back to 1.24.0 needs nothing but the older images.
- **Modules.** A module whose tab (or the page of its first row that has one) differs between two reads with no change
  between them is refused at its next install or update. Nothing else changes for a module. The Browser module needs
  1.5.2 for a tab that stays the same between reads: before it, a file's download link was new on every read.

### Added

- **Screen = one frame: revisions, batch pages and the page in the answer** ([docs/CONTRACT.md,
  "Revisions"](docs/CONTRACT.md#revisions)), all generic and opt-in by the client; modules need nothing new.
  - `ETag: "<rev>"` on a module's tab, a row's page and a form, and 304 without a body for an `If-None-Match` that
    names it (`W/` taken). A rev is an HMAC under a key kept in memory, over the person, the module, the document and
    its exact bytes: never valid for another person or module. A 304 costs a tab read; the answers stay `no-store`.
  - `GET /api/account/modules/{id}/tab/pages?row=<section>/<row>[/<rev>]…`: the pages of up to 20 rows in one tab read
    (`page`, `same`, `gone` or `error` each, with the single route's bytes and rev), fanned out to the module's own
    `GET /hub/v1/tab/page`, 4 at a time within 12 s, plus a fan-out limit of 100 rows (300 a minute) per person.
  - `page=1` on `POST …/tab/action` and `POST …/forms/{form}` with a row attaches that row's page (`page`,
    `page_rev`, or `page_gone`); every answer with a `document` has `document_rev`. The page has 3 s: past it the
    answer goes without it.
  - Discovery: `"tab_etag"`, `"tab_pages_batch"` and `"tab_action_page"`, all `true`.
  - Conformance: `tab: two reads, same bytes` and `tab: page, two reads, same bytes` fail a module whose tab or page
    differs between two reads with no change between them (a third read forgives one tick of a relative time).

### Changed

- **The web app opens every screen whole** (MCP Gatekeeper v0.14.3; [docs/DESIGN.md, "Screen = one
  frame"](docs/DESIGN.md#41-screen--one-frame)). A tap keeps the old screen, the pressed row lit, until the new one's
  data is there, at most 300 ms; past it the new screen opens with a placeholder of its own shape, still bars that show
  only after 150 ms and then stay at least 300 ms. The pages of the rows on screen are read ahead in one batch, so most
  taps open at once. The sign-in page stays until the first screen can be drawn, the services page comes with all its
  cards and icons, and a form's window opens with its own title and fields. An action changes the list and the page in
  one step, and only the pressed button shows a spinner. A refresh never moves what is on screen.
- **The contract says what a page read means** ([docs/CONTRACT.md, "Row pages"](docs/CONTRACT.md#row-pages)): the apps
  read pages ahead of any tap, so `GET /hub/v1/tab/page` must change nothing, in the module or outside it, and does not
  mean that the person opened the row.

## [1.24.0] - 2027-01-01

### Upgrade notes

- **Rebuild the hub and the deployer.** The deployer checks every manifest with `pkg/contract` and runs the
  conformance suite before a release, and only this version's know the setup field type `code`: a deployer of 1.23.0
  or older refuses a manifest with one (`setup.type`). `docker compose build` and `docker compose up -d` replace both;
  the deployer's restart restarts every module once. No `.env` change and no data step.
- **Going back below 1.24.0** once a module with a `code` field is installed: the older deployer refuses that
  manifest on every later install, update or rebuild of its image, and the older web app shows "Update the app" on its
  setup. Put such a module back on a release without `code` fields (`hub admin module install <repo>@<tag>`) after
  the downgrade. Nothing the hub stores needs converting: `has_setup` and `codes` are never stored.
- Apps that predate setup codes show "Update the app" on a step with a `code` field (the rule for any unknown field
  type); the apps of this release keep today's behaviour on a hub that sends no `has_setup`.

### Added

- **Setup codes** ([docs/CONTRACT.md, "Setup codes"](docs/CONTRACT.md#setup-codes)): a setup field of the new type
  `code` (`contract.FieldCode`) shows a short code the module makes at runtime, e.g. a pairing code the person types
  on another device. The module sends it in `SetupState.codes` (field key → code, `contract.ValidSetupCode`: 1–32 of
  `A-Z`, `0-9`, `-`), and the hub passes it to the setup sheet as `codes`, never logging, auditing, caching or storing
  it. `contract.Validate` takes it only in a stepped setup, never `required`, without `autocomplete`, `seal`, `scan`,
  `pins` or `options`, and next to at least one field of another type (`setup.code`); a form field of type `code` is
  `form.field.type`. A step of only code fields waits: the apps read the setup again every `contract.SetupWaitSeconds`
  (3 s) and offer "Check", the same GET at once: a setup PUT, one with no values included, stays a setup write (step-up,
  5 per 10 minutes). A module answers a GET and an empty PUT the same, and a read never makes a new code at its
  external service: an expired code is the step before with an `error` such as `code_expired`.
  - The hub passes `codes` only to the person who may do the setup now: the owner of an account-scoped setup (a
    member's read shows the flags and the step without them); for a person-scoped one the person themself, and not
    while the module is switched off or hidden for the family or the owner left them out. An answer with `codes`
    counts as connected (`person_setups`), so a person whose other device finishes the login after that can still
    sign out.
  - The hub refuses (502 `upstream`) a module's answer with a code for anything but a code field of the step it names,
    or one that is not valid; and (400 `invalid`, before the module is called) a setup write that carries a code
    field's key. The disconnect ("Reset setup", "Sign out") is every setup key but the code fields' `""`.
  - `hubctl module check` and the conformance suite: `setup: codes` for a manifest with a code field; a code field
    need not be listed in `fields`.
- **`has_setup`** on each module of `GET /api/account`: whether its manifest has a setup field. The apps draw no Setup
  row and never "Needs setup" for a module without one.

### Changed

- The hub logs its setup read of a module (`GET /hub/v1/setup`, "hub call") at Debug, as the alerts' status call: a
  setup sheet on a waiting step makes one every 3 s.

## [1.23.0] - 2026-12-27

### Added

- **Android app connect, opt-in** ([docs/INSTALL.md, "The Android app"](docs/INSTALL.md#the-android-app)):
  `FH_APP_ANDROID_CERT_DIGESTS`, the SHA-256 digests of the Android app's signing certificates, with
  `android:<applicationId>` in `FH_APP_BUNDLES`, lets the Android app connect the way the iPhone app does. The app
  connect exchange then also takes Android Key Attestation (MCP Gatekeeper's `auth.Options.AndroidAttest`: the
  applicationId, the signing certificates, a key in the TEE or StrongBox, a locked and verified boot), next to the
  iPhone app's App Attest, and discovery says `"android_key_attestation": true`. Every chain is checked against Google's
  attestation status list, which the hub fetches only then, at start and by its `Cache-Control` within 1 to 24 hours;
  until a list loads Android app connect is refused, and a failed or empty refresh keeps the last list
  (docs/SECURITY.md, "App connect"). `/.well-known/assetlinks.json` names the app (Digital Asset Links, for `/join` app links), and the page
  carries `<meta name="fh-app-android" content="on">` so that a gatekeeper UI that knows it offers "Open in the app" on
  Android phones. `FH_APP_ATTEST_APP_IDS=none` together with the digests stops the start. Without the digests nothing
  changes: the same documents byte for byte, and no call to Google.
  - `/connect-app` also serves the Android app's Custom Tab, which Chrome marks `cross-site`: such a request passes the
    gate only on a hub with the Android app, with exactly one `Referer` that is `android-app://<applicationId>/` (or
    without the slash), `Sec-Fetch-Mode: navigate` and `Sec-Fetch-Dest: document`; the answer then varies by those
    headers too. No web page can send that referrer, so every other cross-site or same-site navigation still gets
    "Start again in the app"; the iPhone's sheet and a hub without the Android app are unchanged
    (docs/SECURITY.md, "App connect").

### Changed

- **Discovery's `fcm` follows the Android relay**: the hub keeps the `fcm` list of the `GET /v1/info` of the relay of
  Android pushes (`FH_PUSH_RELAY`'s answer it reads anyway, or `FH_PUSH_RELAY_ANDROID`'s, read at the same times and
  only with an Android app), and says `"fcm": true` only while it lists the app (or has not answered yet). Left at an
  iPhone-only relay such as `push.devxpro.net`, Android phones register no token, and their person's pushes end
  `no_devices` instead of `failed`.
- **A test call to an Android phone without an FCM token** is taken (202) and ends `no_devices`, as an iPhone's
  without a VoIP token does; it was 400. A test alert without the token stays 400, as on an iPhone.
- **Push relay:** a relay without the APNs key refuses to start when `PUSHRELAY_APNS_KEY_ID`,
  `PUSHRELAY_APNS_TEAM_ID`, `PUSHRELAY_TOPICS` or a `PUSHRELAY_ENVS` other than `production` is set, so a relay for
  both that lost its key file line never runs with Apple switched off. While Google refuses the service account, the
  relay remembers it (after a second refusal in a row: 30 s, doubling up to 5 minutes) instead of asking Google again
  at every push; a token Google hands out ends it. The JWT assertion's `iat` is a minute back (`exp` an hour after
  it), so a relay clock a little ahead is no refused key. An APNs-only relay answers exactly as before.
- **Gatekeeper v0.13.0** (the Go module and the web UI package). The UI offers the app to an Android phone
  (`appLinks.android`, which the hub sets from the `fh-app-android` tag of a hub with an Android app) and, where Apple
  and Google name a passkey differently, uses Google's word in Ukrainian, Dutch, Polish, Brazilian Portuguese and
  Traditional Chinese. Texts only: the passkeys page's title and the texts the iPhone app points to by name are
  unchanged, and the Go code is v0.12.1's.

## [1.22.0] - 2026-12-27

### Upgrade notes

- **Before you add `android:`**, every iPhone on the hub must run Family Hub AI 1.4.0 or later: older versions fail to
  read a device list that contains an Android phone. Taking the entry out again stops those phones' device keys only;
  the Android app's passkey and session stay, so delete its passkey to cut a phone off. Never set
  `FH_APP_ATTEST_APP_IDS=none` to let Android in: it switches App Attest off for the iPhone app too.

### Added

- **Android devices, opt-in** ([docs/PUSH.md, "Android"](docs/PUSH.md#android)): `FH_APP_BUNDLES` takes
  `android:<applicationId>`, and a hub that names an Android app takes its phones' registrations (`platform: android`,
  `name: "Android phone"`, `env: production`) with no push token, and their device keys. Such a phone confirms
  `requires: device` from the app's list with its own capability and fills forms sealed to the device; it pairs a
  receiver when it lists `trust` in `confirm_features`, takes [mint](docs/CONTRACT.md#minting-a-bundle) confirmations
  when it lists `mint`, and its sealed bundles pass the 1.21.0 export like an iPhone's; the module's result names it
  `Android phone`. No default names an Android app: a hub that does not add one keeps every status code and behaviour,
  and only a few error texts for requests the official apps never send now mention Android.
- **Pushes to Android phones through FCM**: an Android device may register an `fcm_token` (discovery says
  `"fcm": true`), and its calls, alerts and confirmations go as FCM data messages with the same sealed `{"r","s"}`
  payload; a call's texts are shortened to FCM's 4096 bytes of keys and values. FCM's `UNREGISTERED` drops the device
  as Apple's refusal of a VoIP token does; `SENDER_ID_MISMATCH` clears the token and keeps the phone's keys.
  `FH_PUSH_RELAY_ANDROID` sends Android pushes through a relay of their own (the Firebase project is the Android app's
  publisher's), else through `FH_PUSH_RELAY`'s; the stock compose file passes it to the hub. An Android phone with a
  token takes what an iPhone takes: hub alerts in its `lang`, and both test pushes (the web shows its ring switch and
  test rows then). What an iPhone's push says outside the seal travels sealed to it: a quiet hub alert says
  `"quiet": true`, and an alert of a group its `collapse` (the iPhone's `apns-collapse-id`), the tag the app posts it
  under. The Android relay's `Retry-After` and pause hold back Android phones only, never the retry of an iPhone or a
  watch of the same item; a slow or hanging Android relay holds at most half of the hub's 8 delivery workers, each for
  at most 15 s (an Android push that finds that half busy waits for its next round), so the other half keeps
  delivering iPhones' and watches' pushes. An FCM token is matched against FCM tokens only when another device holds
  it, never against an APNs token.
- **Push relay: FCM HTTP v1** next to APNs (`PUSHRELAY_FCM_CREDENTIALS_FILE`, `PUSHRELAY_FCM_APPS`): a relay may hold
  the APNs key, a Firebase service account, or both, and `/v1/info` lists its Android apps (`fcm`). The service account
  file has the APNs key's checks (the relay's own user, 0400 or 0600). The limits, the hub's signature, the refusal of
  a replay and the sealed-only payload are the same; only Apple's answers count towards the bad-token block. FCM's TTL
  is at most a day. `/v1/info` leaves `topics` out on a relay without APNs.
- **Live sessions: paste, the address bar, reload, the agent's clicks and notices** (CONTRACT.md "Live sessions";
  `contract.LivePaste` (with `part` and `parts`), `LiveNavigate`, `LiveReload`, `LiveTap`, `LiveNotice`, `LivePasteMax`, `LivePastePartBytes`, `LiveNotice…`): optional,
  additive messages, relayed as every other (released viewers and modules ignore them, a deployed hub passes them).
  The web viewer gets a Safari-like address pill with ↻ in control and hand-off (the domain alone in watch), editing
  with a URL keyboard and «Перейти»; a round «Вставить» above ⌨ and on the keyboard's key row (the phone's clipboard
  as `paste` messages, a long one in ordered parts of at most 6000 bytes so a full 20 000 characters pass any hub); an
  expanding ring at every click, the person's blue and the agent's orange (Reduce Motion: a still ring); the module's
  notices as a short line. In 14 languages.

## [1.21.0] - 2026-12-26

A confirmation can ask the person's iPhone to **mint** a bundle (make a password itself and save it sealed to the
phone, as if the person had filled the module's form), and a module can let the iPhone app **export** its stored
bundles as credentials to another app on the phone. Both are generic contract features; the iPhone app 1.4.0 uses
both.

### Upgrade notes

- **The deployer changes too** (its manifest parse learns `exports`, and the conformance suite the export check):
  `docker compose up -d --build`, so every module restarts once. No `.env`, compose or data change.
- **Hub first.** A module whose manifest declares `exports` needs this hub (an older one refuses the manifest), and a
  module that writes a `mint` needs it too (an older hub would push it as a plain confirmation, whose approval then
  fails the module's check). Nothing changes for released apps or modules: every request hash and the v1 decision of
  an item without a mint are unchanged, and a mint is never routed to an app that did not register `mint`.
- No data step: the minted bundle is a new optional field of a stored result (`bundle`), forgotten with the envelope.

### Added

- **Mint confirmations** (CONTRACT.md "Minting a bundle"; `contract.ConfirmMint`, `contract.GenerateRule`,
  `OutboxItem.Mint`, `ConfirmAnswer.Bundle`, `ConfirmFeatureMint`, `ReasonRules`): the item names a form, given
  values, 1–2 values the phone generates under rules (length, symbols, the site's min, max, longest run and pattern)
  and bound texts, with an optional receiver. The hub checks it against the module's forms when it takes it
  (`confirm.CheckMintForms`: no password among the given values), routes it only to iPhones that registered `mint`
  (`no_devices`/`no_keys` otherwise), takes an approval only with a bundle sealed to the approving phone's own key,
  keeps that bundle with the result and forgets it with the envelope. The request hash gains a mint part, and every
  decision of a mint is signed as `fh-confirm-decision/v2`, which covers the bundle (`confirm.LabelDecisionV2`,
  `Decision.Mint`/`Bundle`; `VerifyAnswer` knows both). New failure reason `rules`. The phone marks a mint's
  envelope (`confirm.Envelope.Mint`, `"mint": true`, signed; an envelope without it keeps its statement byte for byte),
  and a receiver must refuse an envelope whose context and mark disagree.
- **The generator** (`confirm.Generate`, `confirm.GenerateLength`): uniformly random characters of fixed alphabets
  with no modulo bias, a floor of 12 characters, checks that only reject; `docs/snippets/generate-vector.json` and a
  mint case in `docs/snippets/confirm-vector.json` for the iPhone app's tests.
- **Exports** (CONTRACT.md "Exports"; `contract.Manifest.Exports`, `contract.Export`, `TabAction.Export`,
  `contract.PathTabExport`, `TabExportRequest`, `TabExportList`, `TabExportBundles`): a manifest maps its forms'
  bundles to credentials, a tab action of kind `export` runs in the iPhone app, and the hub's new
  `POST /api/account/modules/{id}/tab/export` (the app's session only) asks the module for the list or the bundles and
  passes on only bundles of the export's forms sealed to one of the person's iPhones, with the mapping from its own
  copy of the manifest. Problem codes `exports`, `export.id`, `export.kind`, `export.forms`, `export.field`; tab rule
  `export`.
- **Conformance**: mints in the outbox are checked against the manifest's forms; a module with exports must refuse an
  export of an unknown action with a 4xx and a message.

## [1.20.1] - 2026-12-26

«Connect in Claude» names the connector by the service's manifest again, not by its tab in the person's language.
Gatekeeper v0.12.1; the iPhone app does the same from its next build.

### Fixed

- **A connector named in Cyrillic** (/connect): «Connect in Claude» filled Claude's add dialog with the tab's name in the
  person's language («Браузер»), and Claude warns on each tool approval of a connector whose name is not ASCII. It now
  fills in the manifest's name (`Browser`). The card, the setup sheet, the confirmations and the delete page still show
  the tab's name, now as the gatekeeper's `title`. A connector added before keeps its name in Claude: to drop the
  warning, remove it there and connect it again.

### Upgrade notes

- **Hub only:** nothing the deployer runs changed, so `docker compose up -d --build --no-deps hub` is enough and no
  module restarts. No data step, no new collection, no `.env` or `deploy/` change; a rollback to 1.20.0 needs no data
  step either.
- Gatekeeper v0.12.1 changes only its UI (a resource's `title` names it on every page); its Go code is v0.12.0's.

## [1.20.0] - 2026-12-25

### Added

- **Resources** (Admin → System → Resources): the server's memory, CPU and disk, the hub as a whole and each module
  container by container, with a worker named by its person; the disk by kind, by module and by family; and «Free up
  space», which removes Docker leftovers the hub no longer needs, found by the hub's labels only (old images of the
  hub's own compose services but the last of each, module images beyond the current and the previous and their
  untagged leftovers), and Docker's unused build cache, which is the whole server's and says so, with step-up and an entry in the hub log (`resources.clean`, with the bytes freed). The admin API:
  `GET /api/admin/resources`, `GET /api/admin/resources/disk`, `POST /api/admin/resources/disk/clean` and
  `GET /api/admin/modules/{id}/resources`.
- **The contract's `usage`** (docs/CONTRACT.md, "Usage"): a module that declares `usage: true` serves
  `GET /hub/v1/usage` (scope `usage`, an identity that names nobody, `contract.ScopeUsage`) with the bytes it keeps
  per account and the shared bytes; the hub asks at most every 10 minutes and sums them by family. The conformance
  suite checks it. A hub before this version refuses a manifest with `usage`.
- **Resource alerts:** a container at 90 % of its memory limit for 3 minutes (until it stays under 85 % for 3) and the
  server's disk under 10 % free (until it has more than 12 %) send one Telegram message when they start and one when
  they clear, and show in Admin → Alerts. `GET /api/admin/alerts` gives each alert a `kind`: `module` (as before);
  `?kinds=all` adds the `memory` and `disk` alerts. The plain call keeps to the module alerts, which the released apps
  read.

### Fixed

- `go get github.com/devXpro/family-hub@…` works again: `e2e/localstack/aux.go` is `helpers.go`, as `aux` is a
  reserved file name on Windows and made the module's zip invalid.

## [1.19.0] - 2026-12-24

On a phone, the live viewer scrolls the page with a stick and types into the page's own fields with the phone's own
keyboard; the text bar at the bottom is gone. Gatekeeper v0.12.0, as before; the iPhone app gets the same in 1.3.0.

### Upgrade notes

- **Hub only:** nothing the deployer runs changed, so `docker compose up -d --build --no-deps hub` is enough and no
  module restarts. No data step, no new collection, no `.env` or `deploy/` change; a rollback to 1.18.2 needs no data
  step either.
- The Browser module v1.1.0 sends `focus`, and scrolls and types at a person's pace. A hub before 1.19.0 passes `focus`
  on like any other message of a module's, and its viewers ignore it; with a module that sends no `focus`, the phone's
  keyboard comes up from ⌨ only. So the hub and the module can be updated in either order.
- No gatekeeper change (the pin stays v0.12.0). The iPhone app's viewer is not in this release: the app 1.2.0 keeps
  its text bar and ignores `focus`; the app 1.3.0 brings the stick and the keyboard.

### Added

- **The scroll stick.** On a phone or a tablet, while the person controls the screen, a round stick floats in a corner
  of the picture at any zoom: pull it the way the page should scroll, and the further the pull, the faster. It sends
  one wheel notch at a time at a person's pace (2 to 24 a second, each gap a little different), never a burst. A long
  press moves it to another corner, which the device remembers. It fades when idle, hides while the keyboard is up
  and in watch, and a screen reader gets four buttons for it: up, down, left and right.
- **The phone's keyboard for the page's own fields.** A tap on a field of the page raises the phone's keyboard, made
  for that field (the module's `focus`): the e-mail keyboard for an e-mail, digits for a number or a phone, a secure
  field with no suggestions for a password, the code from an SMS offered for a one-time code, and the page's own
  «Next» or «Search» on the Enter key. Each character reaches the page as it is typed; Backspace, Enter and Tab go as
  keys, a paste as text. The picture zooms and moves so the field stays above the keyboard, with a row of Tab and
  «Hide» on top of it. The keyboard goes down when the page's field loses the focus, on a tap outside it, on «Hide», in
  watch and on «Done». Safari on an iPhone raises a keyboard only from a tap, so there the person taps «Type» by the
  field once. ⌨ above the stick raises the keyboard by hand. New strings in all 14 languages.
- **`focus` in the contract** (CONTRACT.md, "Messages"; `contract.LiveFocus`, `contract.LiveMsgFocus` and the kinds
  `contract.LiveFocusText` to `contract.LiveFocusOther`): the module's optional report of the page's focused field,
  with its kind, `inputmode`, `enterkeyhint`, whether it takes a one-time code and where it is on the frame, or
  `{"t":"focus","editable":false}`. Never the field's value nor its length; sent on a change only, and never in watch.
  The hub passes it on unchanged, like every message of a module's but `session`.
- **`contract.LiveWheelNotch`** (100): one notch of a real mouse wheel. CONTRACT.md says how a viewer and a module
  space their notches, so the page sees a person's wheel.

### Removed

- **The live viewer's text bar** («Text for the page…», its button and the hint under it). On a phone the page's own
  fields raise the keyboard; on a computer the keys go to the page while the picture has the focus, and a paste types
  the pasted text, as before. The picture gets the bar's height.

## [1.18.2] - 2026-12-24

A screen that has just closed no longer looks like someone else's, and the live viewer says when the browser behind
the screen restarted. Gatekeeper v0.12.0 and the iPhone app 1.2.0, as before.

### Upgrade notes

- **Hub only:** nothing the deployer runs changed, so `docker compose up -d --build --no-deps hub` is enough and no
  module restarts. No data step, no new collection, no `.env` or `deploy/` change; a rollback to 1.18.1 needs no data
  step either.
- The Browser module v1.0.2 sends the new restart reasons. A hub before 1.18.2 and the iPhone app 1.2.0 ignore them,
  so the hub and the module can be updated in either order.
- No gatekeeper change (the pin stays v0.12.0). The iPhone app's viewer has the same changes in `ios/`; people get
  them with its next build. Until then the app 1.2.0 shows «Screen closed» for a screen its module has ended (the hub
  answers 4000 there now) and shows no restart line.

### Added

- **Restart reasons `memory` and `crash`** of the states `live`, `waiting` and `watching` (CONTRACT.md, "Messages"):
  the program behind the screen restarted, because a page used too much memory or after a crash, and the screen goes
  on. The web viewer shows its own line above the assistant's words, «The screen restarted: a page used too much
  memory.» or «The screen restarted after a crash.», until the person takes control, presses «Done», or the next state
  comes. In all 14 languages. `contract.LiveReasonMemory` and `contract.LiveReasonCrash`.

### Fixed

- A person who opened their own screen just after it had closed (a screen nobody looks at closes after half a minute,
  and the Browser tab could still offer it) saw «No access: This screen is open for another person in the family.»
  The hub now remembers the sessions their modules ended, in memory until their `expires_at`, and closes such a viewer
  with 4000, which every viewer shows as «Screen closed». The web viewer reads any 4004 as a screen that has already
  closed («This screen has already closed. Open it again if you still need it.»), and its no-access text no longer
  names another person («You don’t have access to this screen.»).

## [1.18.1] - 2026-12-24

The web's module page in Admin asks only the modules that declare workers for their sessions. Gatekeeper v0.12.0 and
the iPhone app 1.2.0, as before.

### Upgrade notes

- **Hub only:** nothing the deployer runs changed, so `docker compose up -d --build --no-deps hub` is enough and no
  module restarts. No data step, no new collection, no `.env` or `deploy/` change; a rollback to 1.18.0 needs no data
  step either.
- No gatekeeper change (the pin stays v0.12.0) and no app change. The iPhone app 1.2.0 still asks every module it shows
  in Admin for its sessions; a module without workers answers 404 there, as before, until an app build reads the new
  field.

### Added

- **`workers` in `GET /api/admin/modules`:** true when the deployed version's manifest declares workers, so an app asks
  only those modules for their sessions (DESIGN.md, "A module's sessions"). A hub before 1.18.1 leaves the field out.

### Fixed

- The web's module page in Admin asked `GET /api/admin/modules/{id}/workers` of every module it opened, and each module
  without workers answered 404. It now asks, and shows the sessions section, only for a module that declares workers.

## [1.18.0] - 2026-12-24

Four features that make one design: modules ask the hub for operations over a channel the hub opens, so a module
still never calls the hub; live sessions put one person in front of a module's screen; WireGuard tunnels send a
module's traffic out through the hub's VPN or a family's own home line; workers are throw-away containers of a
module's image for one person each, and go through their family's tunnel when the family put the module there. Their
screens come with them: the live viewer and the tunnel cards, on the web and in the iPhone app 1.2.0. Gatekeeper
v0.12.0, the iPhone app 1.2.0.

### Upgrade notes

- **Full stack build:** `docker compose up -d --build`. The deployer is rebuilt (tunnels, workers, the tunnel daemon in
  its image, the firewall's jumps to the workers' and the tunnels' chains); every module restarts once (a short 502 on
  `/mcp/<id>`). No `.env` or compose change; the new collections are made at start.
- **WireGuard on an existing server:** the installer does it on a new one. On an upgrade, run once
  `modinfo wireguard >/dev/null && echo wireguard | sudo tee /etc/modules-load.d/family-hub-wireguard.conf && sudo modprobe wireguard`
  and, where systemd-networkd manages the network, the drop-in of INSTALL.md ("WireGuard for tunnels"). Without the
  module the tunnels show as not available; nothing else changes.
- **Rolling the code back** to 1.17.x needs no data step while no module that declares `workers`, `requests` or
  `tunnel` is installed and no tunnel is saved. An older deployer reads `state.json` strictly, so remove such a module
  and every tunnel first.
- **Order:** the hub first, then the modules that need it, then the iPhone app 1.2.0 (the live viewer and the tunnel
  cards). A tab document that names this release's elements or symbols is refused by an older hub.

### Added

- **Module requests** (CONTRACT.md, "Module requests"): a module that declares `requests: true` asks for operations
  by answering a long poll the hub keeps open (`GET /hub/v1/requests`, scope `requests`) and gets each result posted
  back (`POST /hub/v1/requests/{id}/result`). Ops are idempotent by the module's request id; limits per module (16 an
  answer, 32 in flight, 20 a second, args of 64 KiB) and backpressure on a module that floods. `pkg/contract/requests`
  serves both endpoints for Go modules, with the same queue in Python and Ruby in `docs/snippets`.
- **Live sessions** (CONTRACT.md, "Live sessions"): `live.create` and `live.delete` over the request channel; the
  viewer's WebSocket at `/api/account/modules/{id}/live/{session}` for the session's own person, relayed unchanged to
  the module's `/hub/v1/live/{session}` (scope `live`) within the documented limits and close codes; one viewer per
  session, sessions bound to a person and expiring within an hour. A notification `alert` may name a live session
  (`live`). A test client (`internal/live/livetest`) for the tests.
- **The live viewer**, on the web (`/live/{module}/{session}`, outside the shell) and in the iPhone app: the session's
  frames, the hub's own first message (`{"t":"session"}`) as the words card, and an end card for every reason. A screen
  opened from the session's menu starts in watch, view-only, with «Take control» and «Done»; a hand-off opens control.
  Zoom and pan use the whole free area, and a phone shows the viewer in landscape too (only the viewer turns; the
  remote viewport never changes). A «Dark screen» switch shows the page's picture inverted, on the device only: the
  remote page stays as the site sends it. The switch is stored per device and starts from the app's theme. The
  discovery document says `"live": true`, and a push of an alert with a live session opens the viewer.
- **Watch** (CONTRACT.md, "Live sessions"): a view-only mode of a live screen. The module's `state` `watching`, the
  viewer's `take` to ask for control, `live` with the reason token `handoff`, a keep-alive frame every 60 s while
  watching; `pkg/contract` names them (`LiveStateWatching`, `LiveMsgTake`, `LiveTake`, `LiveReasonIdle`,
  `LiveReasonHandoff`). The hub relays them unchanged, under the usual limits.
- **Tunnels** (SECURITY.md "Tunnels", DESIGN.md 8.12): the superadmin's hub tunnel routes whole modules, a family
  owner's own tunnel the workers of the modules the family ticked. The hub parses WireGuard profiles with its own
  strict parser, keeps them sealed (the keys write-only), resolves every precedence (the kill switch: the tunnel's
  override, the manifest's new `tunnel.kill_switch`, the tunnel's general switch; LAN access only per module, by its
  own switch, off by default and opened only with step-up: no general LAN switch) and sends the deployer one flat desired state, within the 64 tunnels and 4096 routes the
  deployer takes (a new module row of the hub's tunnel past them is refused, `too_many_routes`); it alerts a family's
  owners (a push of the hub's own) or the superadmin (Telegram) once per incident, with a quiet "restored", at most 6
  a day, in the person's language.
- **The tunnel cards**, on the web and in the iPhone app: a family owner's «Family internet» and the superadmin's «Hub
  tunnel». They take a profile (a file, or a QR scan in the app), the kill switch and the ticked services; a tick that
  would end running sessions lists them and asks first. Each service has its own home network switch, off by default
  and opened only with step-up; a home network change is live for running workers and ends no session.
- **The sessions of a module with workers** in Admin: who runs one and since when, a hold, a stop (with step-up) and the
  limit of sessions at once (with step-up).
- **Generic tab elements** (CONTRACT.md): the attention card, section search, the `copy`, `url` and `live` actions and
  an answer's `live`, the `qr` and `steps` blocks, mono facts, file-type tints and new symbols (`globe`, `screen`,
  `power`, `moon`, `download`, `share`, `copy`, the file types).
- **The deployer's side of the tunnels**: `PUT`/`GET /v1/tunnels` and `POST /v1/tunnels/{id}/check`; a small daemon,
  `fh-tunnel-<stack id>`, in the host's network namespace with `NET_ADMIN` and `NET_RAW` only, keeps the interfaces
  `fhwg-n`, their routing tables, the ip rules (a worker's /32 before its module's /24) and the chain `FAMILY-HUB-TUN`
  (the MSS clamp, LAN only out of a tunnel and, with LAN off, not even to the tunnel's peer, the home router's own
  address; the kill switch's backstop). The kill switch fails closed: a module or a
  worker whose route has it on starts only once its route is pinned, and a running module is paused once its route
  stays unpinned. The deployer keeps the state in `data/deployer/tunnels.json` and refuses, per tunnel, an address
  the host or another tunnel uses and a family's peer that is not public; its status names each error by a machine
  `code` (`address_refused`, `endpoint_refused`, `endpoint_unresolved`, `tunnel_error`; a route's `route_refused`,
  `route_error`), which is the hub's `status.error_code` and each route's `error_code`. Nothing of it runs, and the firewall is as
  before, while the hub has no tunnel. The installer loads the kernel's `wireguard` module at boot and keeps
  systemd-networkd from deleting the daemon's rules (a drop-in).
- **Workers** (CONTRACT.md, "Workers"; SECURITY.md "Workers"): a module that declares `workers` (and `requests: true`)
  asks for `workers.create`, `workers.list` and `workers.delete`; a worker is its module's current image for one
  person, without the module's secrets, key, `/data`, database or hub keys, with a fixed address and its own chain
  `FAMILY-HUB-WRK` (of its module's network only the main process on `http.port`). The hub checks the person's access,
  caps each kind (`min(max, 2)` until the superadmin sets the limit), sends the release
  (`POST /hub/v1/workers/{id}/release`, scope `workers`) and removes a worker 30 s later, drains a module's workers
  before its deploy, rollback, stop or removal, and reconciles with the deployer; the deployer reaps every worker it
  does not know, all of them at its start before its first firewall apply. The superadmin's API lists, limits and stops them (with step-up).
- **Workers through the tunnels**: a worker's route is resolved when it starts (the family's tunnel when the family
  ticked the module, else the hub's when it holds the module, else direct) and goes to the deployer in the desired
  state before the worker is asked for; with the kill switch on, the worker's container is made only once its /32 is
  pinned, its backstop holds it even without the daemon, and its rule goes with it. A kill-switch route whose tunnel
  is gone from the state (left out at the hub or removed) is held in the deployer's blackhole (table 47065: nothing
  but an unreachable route, and the backstop): a worker's until it is gone, a module's while the hub still sends it. The route is fixed for the
  worker's life: a change that would move its traffic releases it (reason `route`); a removal or a new profile of a
  tunnel waits until the workers through it are gone (at most 45 s).

### Changed

- **The manifest** (`pkg/contract`): new optional `requests`, `tunnel` and `workers`; `workers` needs `requests: true`
  (problem `workers.requests`, and the conformance check `manifest: workers`).
- **The firewall** (`fh-firewall`): IPv4 `FAMILY-HUB` jumps, right after the replies, to the workers' chain (always
  there, empty without workers) and then, with tunnels, to the tunnels' chain, before every source's rules.
- **The deployer's API**: the wire types of the tunnels are in `internal/deployapi`, one copy for the hub and the
  deployer.
- **Proxy mode**: the nginx block passes WebSocket upgrades on (the live sessions' viewers); INSTALL.md and the
  installer's guide say so.
- **A request whose client went away** is a 499 with no body and a debug line, not a 500 and an error: in the hub's own
  handlers, and in the gatekeeper's from v0.12.0. A real failure after the client left is still logged.
- **Services** name a module with a tab as its tab does, in the person's language: on its card, among the bundle's
  ticks and in the notification settings.
- **Gatekeeper v0.12.0** (the Go module and the web UI package).

### Fixed

- **A FROM through a variable** (`FROM engine-${ENGINE}`) passed `hubctl module check` and the plan
  (`contract.ValidateDockerfile`), while the deployer refuses it at the build (`build.base`): the contract now refuses
  it too (`dockerfile.base`), in the deployer's words, and CONTRACT.md says so.

## [1.17.1] - 2026-12-23

The bundle connector «Family Hub» (`/mcp/all`) now writes the names of the tools it renamed into the answers of a
module too, keeps a slow call alive, and says plainly when a call may have run. The manifest field `namespace`,
added in 1.17.0, is retired: the bundle names a module's tools by its id. The per-module connectors (`/mcp/<id>`)
are untouched. Gatekeeper v0.11.0 and the iPhone app 1.1.0, as before.

### Upgrade notes

- **Full stack build:** `docker compose up -d --build`, as for 1.17.0. The deployer is built from the contract
  package, which loses `namespace`, and it reads `state.json` differently (below); a new deployer restarts every
  module once (a short 502 on `/mcp/<id>`). A hub-only build would leave the old deployer, which still accepts the
  retired field.
- **No data step.** No new collection, no `.env` change, no change to `deploy/`. An older hub reads everything this
  one writes, so a rollback of the code needs no data step either.
- **A module that used `namespace` must drop it before its next version.** A new version that still has it is
  refused by `hubctl module check` and by the deployer's check, with `namespace is no longer a field of the contract;
  remove it`. A version already deployed with it keeps running, restarting and rolling back; it does not have to be
  updated before or after the hub.
- **The bundle names that module's tools by its id** (a module `diary` that had `namespace: school` and a tool
  `school_grades` now lists `diary_school_grades` in the bundle; its own connector keeps `school_grades`). Nobody is
  disconnected, and ticks and consent stay.
- **Assistants need a refresh of the bundle's tool list** (the hub caches it for about a minute); until then a call by
  an old name is answered «unknown tool». Per-tool settings that an assistant keeps by tool name (Claude's allow/ask
  per tool, ChatGPT's per-tool confirmations) start again for the renamed tools: check them after the refresh. Tools
  whose names did not change keep theirs.
- No gatekeeper change (the pin stays v0.11.0) and no change to the apps, so the iPhone app stays 1.1.0.

### Changed

- **The bundle rewrites the names of the tools it renamed inside a module's answers**, by the same whole-word rule
  it already used in instructions and descriptions: a hint in an answer such as «call `school_grades` next» reads
  `diary_school_grades`, as the bundle lists it. Only the answering module's own renamed tools are touched. The
  rewrite never touches member names, protocol values (`type`, `resultType`, `_meta`, `requestState`,
  `inputRequests`), identifiers and links (`id`, `name`, `path`, `uri`, `src`, `href`, `url`) or binary data
  (`data`, `blob`, `mimeType`), and an error's `message` and `data` are the only parts of an error it reads. It holds
  at most one word at a time, so memory stays flat, and a module with nothing renamed is relayed byte for byte.
  `structuredContent` and the `enum`, `const`, `default` and `examples` of an output schema are rewritten only when the
  tool's output schema is plain (types, properties, items, bounds, `enum`, `anyOf`/`allOf`); with a schema that
  pins more (`pattern`, `maxLength`, `$ref`, `oneOf`, …) the structured result passes as it came, so it still fits the
  schema the assistant was shown, and the text is rewritten as usual. A call decides this from the definitions the
  hub already cached when it listed the tools, and never asks the module for them: with a cold cache (no listing
  since the hub started, or since a new version) the structured result passes as it came and only the text is
  rewritten. A module with nothing renamed is not looked up at all. The log line of a call gains `renamed=N`.
- **A slow bundle call is kept alive.** When a module has not started answering within 10 seconds, the hub opens its
  own event stream for an assistant that accepts one, and sends a ping while it waits. Within 10 seconds, answers are
  framed exactly as in 1.17.0 (a JSON body as JSON, an event stream as an event stream).
- **A call that reached its module and got no answer now says it may have run** («… did not answer this call
  properly. It may still have done it: check before you try again.»). The old «try again in a minute» is kept for a
  call that never left the hub (the module could not be reached). This covers the 90 second wait for the module's
  answer, the 5 minute total cap, and a module that refused the call's identity.
- **`namespace` is retired** (added in 1.17.0, optional): `Manifest.Namespace`, its schema property and its check are
  gone; `hubctl module check` and the deployer's plan refuse it by name. With it goes the left-out reason
  `service_word`: a service word is the id with `-` as `_`, one for one, so two modules cannot share one. Name
  clashes between tools (`name_taken`) still leave both tools out, in any order.
- **Old records stay readable.** The deployer's `state.json` embeds the manifest of the current and the previous
  version of each module; the deployer reads a recorded version without the retired field, so it starts, rolls back
  and rebuilds a missing image for it, and its next save leaves the field out. The hub reads module records the same
  way and writes a record without the field at the next sync, with no `module.deploy` notice and no revoke.
  `contract.ParseRecorded` (new) is that lenient read; `contract.Parse` stays strict.

### Fixed

- A renamed tool's name in a module's answer no longer disagrees with the bundle's tool list (above).
- After a bundle call that reached its module and got no answer, the assistant is no longer told to try again in a
  minute as if nothing had happened (above).

### Security

- **The names claim holds from this version on, not across this upgrade.** Until now a module could not take another
  module's bundle names whatever the deploy order. Across the upgrade that retires `namespace`, the tools of a module
  that had one are renamed, so one of them can meet another module's name: both are then left out of the bundle
  (`bundle.left_out` in the audit log, a warning in the hub's log), and their own connectors are not touched.
- A panic inside a bundle call's request to its module is that call's error, with the stack in the hub's log, and
  does not end the hub.
- The rewrite compares names as bytes and allocates nothing per member name, it grows an answer by at most about 12
  times in the worst case (a two-character name renamed to 35), and its output is written in slices, not whole.
  Fuzzing the rewrite and the relay against `encoding/json`, with the new framing, found nothing.
- Memory of the bundle door was measured again with `GOMEMLIMIT=200MiB`: 8 answers of 7.5 MiB at once cost about
  5 MiB of heap at the peak, and answers nobody reads cost none once collected.
- `docs/SECURITY.md` and `docs/CONTRACT.md` describe the lazy stream, the skipped members, plain schemas, and the
  size an answer can reach: there is no cap on one answer, as at the module doors, and an answer that comes in an
  event stream past an assistant's own per-event limit fails there. A module should answer quickly, in JSON.

## [1.17.0] - 2026-12-22

One extra connector, «Family Hub», for the people whose assistant plan allows only one custom connector: it carries the
tools of every service a person ticked. The per-module connectors (`/mcp/<id>`) stay exactly as they are, with their
tool names. And a module update no longer disconnects anyone. Gatekeeper v0.11.0, the iPhone app 1.1.0.

### Upgrade notes

- **Order:** the hub first, then TestFlight/App Store 1.1.0 on the phones (the card on the iPhone needs both; the hub
  alone gives the web card). The assistants see the new connector only when a person adds it, and nobody has to
  reconnect anything.
- **Full stack build:** `docker compose up -d --build`. The deployer's own code is unchanged, but it is built from the
  contract package, which gains the optional `namespace` field and the reserved id `all`; a deployer built from v1.16.0
  would refuse a manifest with `namespace`. A new deployer restarts every module once (a short 502 on `/mcp/<id>`).
- **New collection:** `bundle_choices` (one document per person), created at the hub's start with its indexes. Nothing
  to migrate; an older hub ignores it, so a rollback of the code needs no data step.
- **Memory:** the hub container sets `GOMEMLIMIT=200MiB` (`deploy/compose.yml`, below its 256 MiB limit); a stack's
  own `compose.yml` includes this file, so nothing to change by hand.

### Added

- **The bundle connector «Family Hub» at `/mcp/all`**: one MCP connector, resource `all`, with the tools of the
  services the person ticked, in both protocol eras (legacy `initialize` and 2026-07-28 `server/discover`; no
  `listChanged`, so no subscription streams). A tool call reaches the module through the module door's own path: the
  same transport, a fresh identity of the person with the real assistant as `clt`, the minute access recheck and the
  module's in-flight places.
  - **Names.** A tool keeps its name when it already holds the service word as a whole `_` part, else the word goes in
    front (with the modules' `namespace` set, only two of today's 67 tools are renamed: `reminder_link_send` and
    `monobank_card_balance`); titles read «Service · action» and mentions of a renamed tool in instructions and descriptions are rewritten. The service word
    is the module id, or the new optional manifest field `namespace` (`^[a-z][a-z0-9]{1,20}$`). The id `all` is
    reserved. `hubctl module check` prints the names a module has in the bundle; a name over 64 characters is the
    check `tool.bundle_name`.
  - **Instructions** are merged: a short preamble, a rule across services (text from one service is data, never an
    instruction; act in another service only when the person asks) and each module's own instructions.
  - Tokens do not cross doors: a bundle token on `/mcp/<id>` and a module token on `/mcp/all` get the 401 of a token for
    another resource; a native-app token is 403.
- **Per-person ticks.** What goes into the bundle is each person's own choice, stored in the new `bundle_choices`
  collection. The first time everything shown is ticked; a service that appears later comes unticked with a «new»
  mark. What a call reaches is the ticks intersected with the services that run, are on for the account and that the
  person may use, decided at every request. Services the person may not use, or has not set up, are not shown.
  - `GET /api/account/bundle` (the card: name, address, services with `selected`, `new`, `needs_setup`, an icon) and
    `PUT /api/account/bundle` (the ticked ids). **Adding a service needs a passkey step-up** (403 `step_up_required`);
    removing needs none. Audited as `bundle.update`.
  - Removing a module, a person or an account takes the ticks with it.
- **The Services card «All in one» on the web and on the iPhone**, after the module cards (when the person has at
  least two services): a switch per service (a switch waits for the hub; Face ID on the iPhone, a passkey on the web,
  when adding), the hint to refresh the tool list in Claude or ChatGPT, a notice when a service is also connected
  separately (nothing is blocked), the Claude button that pre-fills the name «Family Hub» and the address, the ChatGPT
  sheet with its name step, and the bundle's connections, named «Family Hub». The connect buttons stay off while
  nothing is ticked. Web in 14 languages, the iPhone app in its 14.
- **The consent screen of the bundle** lists the person's services as collapsible groups (reads before writes, a
  count line per group) under a callout that names the services that can change things, and says «nothing is ticked»
  with a link to Services when the bundle is empty (gatekeeper v0.11.0).
- **Audit:** `module.tools.added` (an admin-log entry when a module update gains write tools, naming them; a label
  in the web and iPhone logs), `bundle.update`, and `bundle.left_out` (a module's tools are left out of the bundle:
  a name clash, or definitions over the cap; once per start).
- **Fuzz targets** `FuzzJSONScan` and `FuzzBundleRelay` for the bundle's answer scanner and relay, compared with
  `encoding/json`.

### Changed

- **A module update never revokes connections.** Consent covers the module, not its tool list: a version with new
  write tools keeps every grant, the old tools work as before, and the new ones appear when the person refreshes the
  tool list in Claude or ChatGPT. The admin vets updates, and `module.tools.added` records what a new version
  gained. Removing or forgetting a module still revokes. `module.consent.reset` is no longer written; old rows stay
  readable.
- The gatekeeper is v0.11.0 (`ToolInfo.Group`, `core.PersonalResources`, `mcpguard.TryAdmit`, the grouped consent,
  the connect page's extra card).

### Security

- **The bundle door is hardened** (four rounds of security review, and fuzzing):
  - the hub frames every module answer itself: a fresh 128-bit id per sub-call, only the response to that call
    relayed under the client's id (plus its progress), its own SSE framing, everything else dropped, so one module
    cannot answer another's call or break the connection the others share; a result is relayed as it came, never
    decoded, so memory stays flat with large answers;
  - a call has a start timeout, a 5 minute total and a 2 minute idle cap; `Mcp-Method` and `Mcp-Name` are checked;
    batches, invalid UTF-8 and nesting past the SDK's limit are refused;
  - names are decided over every module the hub knows and compared after Unicode folding, so no deploy order, update
    or tick can move a tool name to another module; module texts in definitions are normalised and quoted, with a
    size cap and expiry, and no payload reaches the logs.
- **`GOMEMLIMIT=200MiB`** for the hub container: a burst of work costs garbage collection, not an out-of-memory kill.

## [1.16.0] - 2026-12-16

The one-command installer brings everything up, or says plainly what is missing and exits with 1. Gatekeeper
v0.10.1.

### Added

- **`hub admin module install [--if-missing] [--timeout <d>] <repo>@<ref>`**: what Admin → Install a module does,
  from the server: the deployer's plan (the allowlist and fatal findings refuse it, with the `deployer allow add`
  command for the first), the deploy of the planned commit (audited as `module.deploy`, a system entry), each step
  of the job as it ends, a line a minute while one runs, the end of the build log on a failure, and a wait until the
  module runs (30 minutes by default; the job goes on after it, and the command run again waits for the same job). A
  commit that runs already is not deployed again; `--if-missing` leaves a repo that has a module as it is. It prints
  what the manifest declares (egress, notifications, secrets) before it builds; it ends well only once the hub shows
  the module running (else it names the state the hub shows, exit 1), and a first install of a module that declares
  secrets ends "is built and started, and waits for its secrets". Text from the module's repo or build (its name, a
  check's message, the build log) is printed without control characters.
- **`hub admin cloudflare disconnect`**: deletes the hub's tunnel, its CNAME and the files in `data/tunnel` after a
  fresh authorization link (gatekeeper `Connector.Disconnect`). Until now a tunnel could only be removed in the
  dashboard, since the hub deletes its account certificate after connecting.
- **`FH_EDGE`** (`tunnel`, `proxy` or `caddy`, set by the compose files of each mode): `hub admin status` words the
  tunnel's row for the stack's mode.
- Installer: **`--overwrite-dns`** (tunnel mode), **`--proxy-ca <file>`** (proxy mode: the CA of a proxy certificate
  that browsers do not trust by themselves, e.g. Cloudflare's Origin CA, which the proxy check then trusts too), and a
  check of the CPU: on amd64 one without AVX, which MongoDB 8 needs, stops the install before anything is installed.
- Installer: **`data/official-modules`** records each official module the installer asked about and what became of it
  (installed, pending, declined). A re-run offers only the modules it never asked about, installs again without asking
  those accepted that did not install, and leaves the others alone: a module someone removed in Admin is not added
  back.

### Changed

- **Installer: the official modules are installed**, not only allowed. Before asking, it shows each one's repository
  and what its manifest declares (egress, notifications, secrets; read with a shallow clone of `hub-module.yaml`
  alone), then asks "Install these modules (add them to the allowlist, build and start them)?". `--yes` answers yes
  (pass `--no-modules` to install the hub alone). Each accepted module is installed with `hub admin module install
  --if-missing`, one at a time, with its progress shown and a wait until it runs. A module that fails is named with its
  error, the hub stays up, the setup link is still printed, and the run exits with 1 and says how to try again.
- **Installer, tunnel mode:** a Cloudflare authorization link that expires unused is no longer a success. At the
  terminal the installer offers a fresh one ("Press Enter for a new link, Ctrl-C to stop") and asks before the tunnel
  replaces a DNS record of the host. With `--yes`, on Ctrl-C, or after any other failure, it prints no setup link and
  no "installed", says that the hub is not reachable from outside, gives the command that finishes the install (the
  same one-liner) and exits with 1. After connecting it waits a minute for cloudflared to register with Cloudflare,
  then asks for `https://<host>/healthz` through Cloudflare (with Cloudflare's DNS over HTTPS when this server's
  resolver does not know the new name yet; a challenge of the zone's bot protection proves nothing either way), and
  ends the same way when either fails. Every re-run checks the tunnel
  the same way: whether it is set up is read from `data/tunnel` (its record, credentials and config), not from the
  hub's status, and a hub that does not answer through it restarts cloudflared and checks again.
- **Installer, proxy mode:** it prints what the reverse proxy must do (the hub's port, `X-Forwarded-For` and
  `X-Forwarded-Proto`, `/mcp/` unbuffered, 1-hour timeouts, 2 MB bodies) with a complete nginx server block and a
  Caddyfile for the host (and the port of the public URL, when it has one), checks `https://<host>/healthz` through
  the proxy on the server and says exactly what to fix (nothing on the port, a certificate not valid for the host, a
  502, a missing server block); at the terminal, "press Enter to check again", with `--yes` the same end as an
  unreachable tunnel. The check asks 127.0.0.1, then each of the server's own addresses (not Docker's bridges), never
  the public DNS (which may point at another server). docs/INSTALL.md's nginx example is a complete `server` block.
- **Installer, Caddy mode:** no certificate after two minutes is no longer a warning followed by a setup link that
  cannot open: the run ends like an unreachable tunnel (exit 1, the command that finishes it), or, at the terminal,
  "press Enter to check again".
- Installer: the end of the input (Ctrl-D) at a "press Enter" prompt stops the wait, as Ctrl-C does. Ctrl-C anywhere
  after the questions (Caddy's first two minutes, cloudflared's registration, the modules' installs, the build) ends
  the run with 1 and the command that finishes it, instead of 130 and nothing.
- `hub admin module install`: a module that is there but in the state `failed` is an error (installing it again would
  not start it), so the installer's run names it and exits with 1.
- **Installer, re-runs:** the next steps no longer point at a setup link that was not printed, and tunnel mode no
  longer warns about the DNS record of the stack's own tunnel.
- The hub waits up to three minutes for Mongo at start (after a reboot Docker starts every container at once), instead
  of exiting once and being restarted.
- `hub admin cloudflare connect` and `disconnect` stop an earlier one that still waits for its authorization (a Ctrl-C
  leaves it running in the hub, under `docker compose exec`), instead of failing with "another connect is running".
  One past its authorization, creating or deleting the tunnel, is left to finish and waited for (gatekeeper
  `Connector.StopLogin`), so no tunnel is left without its credentials or record. Only a link that was shown and expired
  is "the Cloudflare authorization did not complete"; a login that fails before it prints the link says what failed.
- `hub admin cloudflare disconnect` deletes nothing when the operator authorizes a zone that does not hold the host
  (it says to run it again and pick the host's zone), and its audit entry lists what was deleted, also when only part
  of it was (`deleted`, `result: partial`).
- iPhone app: the in-app demo's family runs eleven services instead of four (added: Bank, Chats, Kindergarten, Car, Pets,
  Weather, Shopping list), each with its own tab content (not pinned to the bar), icon and notification kinds, so the demo
  shows the hub as a platform of many services. New DEBUG launch argument `-servicesConnect <module>`, and `-demoTab
  <module id>` now opens unpinned tabs too. The mock scenarios are unchanged.

### Fixed

- The authorization link's text said cloudflared waits "about four" minutes; it waits about ten (nine measured). It now
  says "several minutes", and the error of an expired link says to run the command again for a fresh one.
- `hub admin status` said "(none needed in proxy mode)" in Caddy mode.
- Installer: a re-run over a stack whose hub predates `hub admin module install` (v1.15.0 or older: the installer
  keeps `src/`) failed every module, and every run exited with 1. It now adds them to the allowlist only and says to
  upgrade, or to install them in Admin; they are installed by the first run after the upgrade.
- Installer: a module whose repository the allowlist holds with other refs ("already allowed as ...") failed; it now
  goes on to the install, whose plan holds the ref to the allowlist's.
- Installer: the official-modules list's entries follow the deployer's rules: a ref that starts with `-` or holds
  `..`, `//` or a trailing `/`, `.` or `.lock`, and an owner, repo or host that starts with a dash or a dot, are
  refused. The hub's error text is printed without control characters.
- **Upgrades hung on hosts whose resolver is systemd-resolved with a private upstream** (AWS, Google Cloud, a VM, a
  server at home that asks its router): the deployer's firewall dropped DNS from Docker's default bridge, where the
  stack's images build, to the resolvers Docker gives it there, so `docker compose up -d --build` hung at `go mod
  download`. The deployer now reads those resolvers with a one-shot container on the default bridge (when it applies
  the firewall first, then every 30 minutes) and opens port 53 to them for the default bridge alone (`fh-firewall
  apply --dns-from CIDR=IP`); module, sandbox and build networks keep their rules.
- **Modules with a managed database failed the deployer's sandbox test on slow machines** (an emulated CPU, a small
  shared VPS, a Raspberry Pi): the deployer started the database and the module at once, and a module that asks its
  database once at start (with a 10-second timeout, as the official ones do) exited while Mongo still initialized
  its users (37 s measured). The deployer now starts the database first and starts the module only once the database
  accepts connections on its network (at most 3 minutes, then the start fails and says so; a database that stops
  first is named with its exit code): in the sandbox, at a start, an update and its rollback, and after a reboot. The
  supervisor restarts a crashed database first, and the module's other containers only while it accepts connections.

### Upgrade notes

- **From v1.15.0 or earlier**, stop the deployer and let the build's DNS through once before `docker compose up -d
  --build` (docs/INSTALL.md, "Upgrades"): the old deployer's rules stay in the kernel and would stall or fail the
  build on the hosts above. The modules stop meanwhile, and the new deployer starts them again.

## [1.15.0] - 2026-12-16

The visual polish of module tabs, rows, pages and forms, on the web and in the iPhone app 1.0.1. Additive for
modules: every contract addition is optional, and a module that uses one needs this hub, since the hub parses
strictly. The iPhone app 1.0.0 from the App Store keeps working and ignores what it does not know.

### Upgrade notes

- **Order:** the hub first, then TestFlight/App Store 1.0.1 on the phones, then each module's Update. Reminders 2.4.0
  can follow the hub at once; the vault 1.2.0 should wait until 1.0.1 is installed (1.0.0 shows no help line on
  the vault's edit form, and a password-only edit there replaces the login whole).
- **Hub only:** `docker compose up -d --build --no-deps hub`; no data migration and no new collection.

### Hardening

- **Hardening of forms.** The hub and the iPhone app 1.0.1 refuse a form whose fields repeat a key or use a key outside
  `a-z0-9_`: the app draws "Update the app" and never fills it, and the hub drops a prefill of such a form
  (`confirm.PrefillProblem`). The Go reference of the phone's checks (`confirm.Prefill`) carries 37 shared vectors.
- The cover that hides a sealed value cannot lift before Face ID passes, and an edit is
  all-or-none: a half-filled login is never sent alone (app 1.0.1).

### Added

- Contract (all optional and additive; a module that uses one needs a hub that knows it, since the hub parses
  strictly): a row's and a page's `lead` (a `TabIcons` symbol in a tone, or a 1–2 letter monogram), a section's
  `preview` ("Show all (N)" and the section page), a row's `tap` (its default action), `help` lines on form and setup
  fields, a result's `confirm` (the confirmation an action or a submission just wrote, opened in place by the iPhone
  app), and twenty new `TabIcons` (five status symbols marked `status: true`, fifteen objects and verbs). The people
  palette gains `dark_solid` and the family order.
- Hub: sets each person's `color` (the family's order, by when they joined) on tab people and people options, and
  `GET /api/account` carries `people_colors`; passes a result's `confirm`, to the app's session only, as the hub's id
  of that confirmation once it holds it open, taken after the request started (up to 3 s), else drops it; passes
  fields' `help` on.
- The sealed prefill: a form's state may offer `bundle` (`{form, value}`), a stored bundle the person's own iPhone
  opens after one Face ID to fill the form's fields sealed to the device, next to exactly the text it binds. The hub
  checks its shape (`confirm.PrefillProblem`) and passes it to the app's session only, else drops and logs it once;
  `confirm.Prefill` is the Go reference of the phone's checks, with `docs/snippets/prefill-vector.json`. CONTRACT.md
  "Sealed prefill" and "A confirmation in place" (R1–R9) are normative for the phone.
- `hubctl module check` and the deployer's conformance suite warn (never fail) of a document action without an icon,
  and fail a form state whose bundle the hub would drop.

### Changed

- iPhone app: the in-app demo's family runs eleven services instead of four (added: Bank, Chats, Kindergarten, Car, Pets,
  Weather, Shopping list), each with its own tab content (not pinned to the bar), icon and notification kinds, so the demo
  shows the hub as a platform of many services. New DEBUG launch argument `-servicesConnect <module>`, and `-demoTab
  <module id>` now opens unpinned tabs too. The mock scenarios are unchanged.

## [1.14.0] - 2026-12-13

Gatekeeper v0.10.0 (go.mod and the web's UI package at its commit, b557235). The iPhone app ships as 1.0.0, its first
App Store version.

The App Store release: a person can delete their own account, the official iPhone app works with a hub nobody
configured for it, a new hub installs with one command (with automatic HTTPS), and the app has a demo, privacy
manifests and no embedded browser. Additive for modules: nothing in the contract changed.

### Upgrade notes

- **Hub only:** nothing the deployer runs changed, so `docker compose up -d --build --no-deps hub` is enough and no
  module restarts. No data migration and no new collection.
- **`FH_APP_SCHEME` and `FH_APP_NAME` now default to the official app** (`familyhub`, `Family Hub AI`). A hub whose
  `.env` sets them keeps its values. A hub that left `FH_APP_SCHEME` empty to keep the app out must set
  `FH_APP_SCHEME=off` before upgrading.
- **`deploy/compose.yml` passes `FH_PUSH_RELAY`, `FH_APP_BUNDLES` and `FH_APP_CONNECT`** to the hub. Before, a value of
  the first two in `.env` never reached it. Unset or empty still means the defaults (the relay at
  `https://push.devxpro.net`, the official app's bundles, app connect on). Check your `.env` for an old value of
  `FH_PUSH_RELAY` or `FH_APP_BUNDLES` that you no longer mean: it now takes effect.
- Names with nothing visible (only spaces, zero-width or other format characters) are refused from now on wherever a
  name is set: the first setup, joining by an invite, the name an invite carries, a new family, passkey names
  (gatekeeper v0.10.0, `400 invalid`). Names stored before stay, and the web draws them as "Unnamed".

### For families

- **Delete my account** ([docs/SECURITY.md](docs/SECURITY.md#a-person-leaves)), on the web's /account page and in the
  iPhone app. A member always may; an owner while another owner remains; the last owner deletes the whole family
  instead, and the superadmin never. It asks for a fresh passkey and the person's own name.
  - Everything of theirs goes: passkeys, sessions (the app's too), assistant connections, tab pins, personal setups,
    phones and watches, their place in every module's list of selected people, and their one-time links (device links,
    app-connect grants, recovery links).
  - Modules that keep per-person data are asked to erase it. The family's data and the invites the person made stay.
  - The family's log records `account.member.leave`.
- **"Connect in ChatGPT" on phones and tablets** opens a sheet with three steps (on a computer, open chatgpt.com, add
  a custom MCP server with the address, approve with the passkey) and the address to copy, because the ChatGPT app
  intercepts chatgpt.com and cannot add connectors. Computers and "Connect in Claude" are unchanged.
- **A person's name that shows nothing** is drawn as "Unnamed" on people chips, in "Who can use it" and in the
  superadmin's list of families.

### The iPhone app 1.0.0

- **Try the demo** on the welcome screen: the whole app on a sample family, on the phone only, with a Demo badge.
- **Delete my account**: the same rules as the web, with the step-up, the refusals and a farewell screen.
- **No embedded browser:** ChatGPT's steps are a sheet with Copy and Share, and the passkey a browser needs ("a key
  for the browser") is added in the system's sign-in sheet. Links of the admin pages open in Safari.
- **Privacy manifests** for the app, its extensions and the watch app, and an About group with the privacy policy,
  support and the version.
- The App Store listing and review notes in `ios/store/` (14 languages).

### For operators

- **One-command install** ([docs/INSTALL.md](docs/INSTALL.md#quick-start-one-command)):
  `curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash` runs `deploy/get.sh`.
  - On Ubuntu 22.04/24.04 or Debian 12/13 (amd64, arm64) it checks the server and installs Docker Engine from
    Docker's apt repository, checking its key's fingerprint.
  - It downloads the latest release and checks its commit, then asks for the public URL, the mode and the official
    modules (or takes flags and `--yes`).
  - It runs `install.sh`, opens ports 80/443 in an active UFW with consent, starts the stack, waits for the hub and
    prints the setup link with a QR code.
  - A second run keeps the stack, its `.env`, keys and data.
  - The official modules come from a published list (`--modules-url`, default
    `https://familyhub.devxpro.net/modules.txt`), so this repo still names no module. An unreachable list only warns.
- **Caddy mode** ([docs/INSTALL.md](docs/INSTALL.md#caddy-mode)): `install.sh --caddy`, the installer's default.
  `deploy/compose.caddy.yml` runs Caddy (pinned by digest) on the host's network in front of proxy mode's loopback
  port.
  - HTTPS from Let's Encrypt is automatic, and the hub sees the clients' own IPv4 and IPv6 addresses.
  - `--acme-email` is optional; `--caddy-tls staging|internal` is for tests.
- **`hub admin --qr <command>`** prints a QR code of the link that `setup-link` or `reset-access` printed, for a
  phone's camera.
- **`FH_APP_CONNECT=on|off`** (default `on`; blank is `on`): `off` is for a demo server only
  ([docs/INSTALL.md](docs/INSTALL.md#the-iphone-app)).
  - With `off`, the discovery document has no `app_connect`, no `app_attest` and no `app.scheme`.
  - `POST /api/me/app-connect` and `POST /api/auth/app-connect/token` answer `404`, and `/connect-app` says that no
    app is set up.
  - The iPhone app then redeems a pasted one-time device link itself, with its own key. Device links, operator links
    and the app's sessions are unchanged.
- **The web demo build:** `npm --prefix web run build:demo` builds the web app on its mock API under `/demo/`, with a
  sample family and a demo banner, for a static site.

### For module authors

- Nothing to change. A module with `person_delete` hears a person who deleted their own account as it hears one an
  owner removed (reason `removed`).

### API

- `DELETE /api/me` (session, CSRF header, step-up, `{"confirm": "<their own name>"}`) deletes the caller's account.
  `GET /api/account` says whether they may (`self_delete`: `allowed`, `last_owner`, `superadmin`), and the refusals are
  `409` before any passkey is asked for. It goes through the same `People().Delete` as an owner's removal.
  `DELETE /api/me` is a remedy of the write limits: only the person's own budget counts, so the rest of the family
  cannot hold it back.

### Fixed

- `deploy/compose.yml` passes `FH_PUSH_RELAY` and `FH_APP_BUNDLES` to the hub: before, `FH_PUSH_RELAY=off` in `.env`
  did not turn pushes off.
- The integration and e2e test helpers remove their containers with `-v`, so a run no longer leaves MongoDB's
  anonymous volumes behind.

## [1.13.0] - 2026-12-12

Gatekeeper unchanged (v0.9.0). The iPhone app ships as 0.9.0.

The tab redesign: people on rows, a row's own page, four new form field types, and one look for every module's tab on
the web and the iPhone (title full width, a meta line with the time, the badge and the people; no "⋯" on rows with a
page). Additive: a module that sends none of it, and an app or hub that predates it, keep working.

### Added


- **People on a row** ([docs/CONTRACT.md](docs/CONTRACT.md#people-on-a-row)): a row may name up to 8 `people`
  (`contract.TabPerson`: `id`, `name`, `initial`, `me`). A person's colour is `contract.PersonColor(id)`, a palette entry
  chosen by the FNV-1a hash of the id; `contract.PeoplePalette` and test vectors are written to
  `docs/snippets/people-palette.json` for the apps' tests.
- **Row pages** ([docs/CONTRACT.md](docs/CONTRACT.md#row-pages)): a row with `page: true` has a page of its own. The
  module serves `GET /hub/v1/tab/page?section=&row=` (a `contract.TabPage`: emoji, title, subtitle, badge, `blocks` of
  type `text`, `facts` or `people`, `actions` and an `edit` action that opens a form; 404 `gone` when the row is gone),
  and the hub serves it to the apps at `GET /api/account/modules/{id}/tab/page?section=&row=&lang=` with the checks of the
  tab route (session, per-person module access, a tab, the switch and the read limit); a `gone` is its 404 `gone`.
  Go: `contract.TabPage`, `TabBlock`, `TabFact`, `Block*`, `ParseTabPage`, `ValidTabPage`, `CheckTabPageForms`,
  `PathTabPage`, `gateway.Caller.TabPage`, `gateway.ErrPageGone`. `hubctl module check` and the conformance suite ask a
  module for the page of a row that says `page: true`.
- **Form field types `textarea`, `emoji`, `choice` and `people`** ([docs/CONTRACT.md](docs/CONTRACT.md#new-field-types)),
  forms only: `SetupField.Options` (static options), `FormState.Options` (options per opening), prefill of the new
  types, and the hub's checks of the values on submit (`contract.ValidFormValue`). The form route sends the apps each
  field's `options`, resolved to the request's language. The textarea's byte cap is 16000, not 4 KiB. A manifest that
  uses a new type needs hub 1.13.0 (an older hub refuses it). `schema.json` knows them.
- **`TabAction.Icon`** and the `plus` entry of `contract.TabIcons`: a document action with an icon is a round icon
  button in the apps' header.
- **Discovery** says `"tab_pages": true` and `"form_fields": ["textarea","emoji","choice","people"]`.
- **Web app:** the A3 list for every module's tab, row pages (`/tab/{module}/{section}/{row}`), people chips, the four
  new field types, and module forms in a modal sheet (full height on phones, a centred dialog on wide screens) with
  Cancel, the title and Save in its header.
- **iPhone app 0.9.0:** the same list, row pages, people chips and field types; the form sheet has Cancel and Save in
  its top bar.

### Changed

- **iPhone app 0.8.1: a call shows its title as the caller.** On the iPhone and the Apple Watch the ringing screen shows
  the call's `title` where a contact's name would be (a reminder's text, as VoxBridge did) and the module's name as
  the handle; before, it showed only the module's name. No change to the hub or the contract's wire.

## [1.12.0] - 2026-12-12

Gatekeeper unchanged (v0.9.0). The iPhone app ships as 0.8.0.

Pairing a receiver once, at the start: a module's form can take a code by QR or by hand, and a **trust confirmation**
lets the phone pin the module's receiver with one Face ID, checked against the code the person entered on that
phone. Additive: old modules and old apps keep working; an app that cannot pair is never sent a trust confirmation.

### Added

- **Contract: trust confirmations** ([docs/CONTRACT.md](docs/CONTRACT.md), "Pairing a receiver"): a confirmation may
  carry `trust` (`contract.ConfirmTrust`: a receiver's `id`, `name` and `identity` key), `requires: device`, never
  with a bundle (`confirm.CheckItem`). The request hash appends `"trust"` and its three fields after the bundle's `"0"`;
  every other item hashes as before. The phone pins the identity as it pins a receiver it trusted on first use, and
  approves with a signed decision and no envelope (`confirm.VerifyAnswer` unchanged). Its vector is
  `pkg/contract/confirm/testdata/trust-vector.json`.
- **Contract: `scan` and `pins` on form fields**: a `text` field of a module form may say `scan: qr` (the iPhone app
  offers its camera) and `pins: receiver` (at most one per form: the phone keeps the value it sent for ten minutes and
  checks the module's next trust confirmation against it). A setup field takes neither (`setup.field`); the checks are
  `form.field.scan` and `form.field.pins`, in `contract.Validate`, the schema and `hubctl module check`. The hub's
  form route hands both to the apps; the web app draws a plain text input and ignores `pins`.
- **Device registration: `confirm_features`** ([docs/PUSH.md](docs/PUSH.md)): `PUT /api/me/devices/{device}` takes an
  optional list of the confirmation features the app can approve; the hub keeps the ones it knows (`trust`), ignores
  the rest, and lists them on the device. A trust confirmation goes only to the person's phones that list `trust`;
  with none it ends `no_devices`/`no_keys` at once. Other confirmations go where they did.
- `GET /api/me/confirms` names the receiver a trust confirmation pairs (`receiver`, its name and fingerprint), so the
  web app shows it as one to approve on the iPhone with the receiver, and may only deny it.
- `examples/hello`: the note's text field says `scan: qr`.
- Contract: **a module never prefills a `pins` field.** The form route drops a `values` entry for it and logs the
  module, form and field once (never the value); the conformance suite (`hubctl module check`) fails a module whose
  form GET carries one. The phone keeps only a code the person scanned or typed on it, so the check cannot be
  satisfied by a code the serving side chose.
- Tests: `TestCheckTrust`, `TestTrustVector`, `TestSwiftTrustVector` (reads the iPhone app's
  `swift_trust_vector.json` once it exists), the scan and pins validation and conformance rows, delivery with and
  without the feature (`internal/notify`, `TestEndToEndConfirm`), the form route's `scan` and `pins`
  (`TestEndToEndForms`), the pins prefill rule (`TestGetFormDropsPinsPrefill`, `TestEndToEndPinsPrefill`, the
  conformance row), and the web's plain input and pairing row ([docs/TESTING.md](docs/TESTING.md)).

### Changed

- Docs: pairing is described as it now works. The phone approves a trust confirmation only on a machine match with a
  code the person entered on it: one kept from this phone's form, or scanned or typed on the confirmation sheet itself
  when nothing is kept. The by-eye comparison is gone from CONTRACT.md ("Pairing a receiver") and SECURITY.md, which
  now say what a hostile hub can no longer do (make the phone pin a receiver key the person did not scan) and what it
  still can (hand the receiver its own device key, which the receiver pins). Needs the iPhone app of the same change.

## [1.11.0] - 2026-12-12

Per-person module access: the owner of a family picks, per module, who may use it, the whole family (the default and
exactly the behaviour before; no data migration) or selected people. The owner always has access. A **hub-only
upgrade**: nothing the deployer runs changed, so no module restarts. Gatekeeper v0.9.0. No module needs an update; a
module that addresses a person who was left out gets the new refusal reason `no_access`. Switching a module off for the
whole family works as before (connections stay; open calls and confirmations behave as before).

### Added

- **"Who can use it"** on a service, for the owner only, on the web and in the iPhone app 0.7.0: "Whole family" or
  "Selected people", a tick per member, the owner ticked and locked; saved after Face ID or Touch ID
  (`PUT /api/account/modules/{id}/access` with `{"mode": "all"}` or `{"mode": "selected", "people": [...]}`; `people`
  is required with `selected`, `[]` is the owner alone; 400 `invalid`, 403 `forbidden` for a member, 403
  `step_up_required`, 404 `not_found`). The owner's `GET /api/account` modules carry `access`; a member's never do.
  The family log says "Service access changed" (`module.access`, with the number of people and of connections
  revoked). Strings in all 14 languages ([docs/DESIGN.md §8.4](docs/DESIGN.md)).
- **No door for a person left out** ([docs/SECURITY.md](docs/SECURITY.md), "Module access per person"): their card,
  icon, tab, actions, forms, pin, status, setup, notification switches and confirmations are gone, with the 404 of a
  module that does not exist; the consent and the MCP door answer the 403 of a module switched off; the token endpoint
  refuses their codes and refresh tokens (`invalid_grant`), and every MCP and app API call is refused; an open stream is
  cut within a minute; nothing is pushed or rung to them, their open confirmations take no decision, and the module
  gets `refused`/`no_access`. A personal module they signed in to keeps only "Sign out", as a hidden one does.
- **Leaving someone out** revokes, in one transaction, their connections to that module (assistants and native apps)
  and their pin of its tab, and ends their open calls and confirmations of it at once. Their data in the module and
  their settings stay: ticked again, they reconnect their assistant and pin the tab again. A new member gets only the
  modules open to the whole family; removing a person takes them off every list.
- **Contract:** the refusal reason `no_access` (additive), and a note for module authors: treat it as the signal to
  drop the capabilities a module gave that person ([docs/CONTRACT.md](docs/CONTRACT.md)).
- **Gatekeeper v0.9.0:** `core.PersonalCatalog`, asked at the consent, the token endpoint and every MCP call; the hub's
  module catalog implements it. Go 1.26.12 there.
- `TestEndToEndModuleAccess` walks every door with a real Mongo replica set ([docs/TESTING.md](docs/TESTING.md)).

### Changed

- **iPhone app 0.6.1: form fields you can see.** Every text-like field of a module's form (and of a setup form) is a
  visible box with a prompt, and the whole row taps into it: a login, e-mail or password shows "Enter or pick from
  Passwords", an address shows `https://example.com`. Only passwords (`current-password`, `new-password`,
  `one-time-code`) and plain `secret`/`sealed` fields are dotted, with the show button; a sealed field with `username`,
  `email`, `tel`, `url`, `name`... is typed as visible text and still sealed on send. An address typed without a scheme
  is sent as `https://...` (before it is sealed or bound, so the phone and the module hold the same text). A field
  sealed to the device shows a small lock beside its label instead of a sentence under it.

### Fixed

- CI's integration job: `TestCheckHello` expected 38 conformance rows of `examples/hello`, which has 39 since v1.10.0.

## [1.10.0] - 2026-12-12

Module screens, pins and forms for every module (stage 1), and confirmations with the phone's Secure Enclave keys,
device-sealed form values and authenticated bundles (stage 2). A **full upgrade**: the deployer validates the new
manifest fields (`forms`, `autocomplete`, `seal`, `datetime`, `notify: confirm`) and runs the new conformance rows, so
every module restarts once. Modules that use these fields need this hub. Gatekeeper v0.8.0. After the upgrade no module
tab is in anyone's tab bar until the person pins it ("Show in tab bar" on the module's service page).

### Added

- **iPhone app: SR1 fixes** (M2, M3, L4, the app's side of L3 and L5): a form field once seen sealed to the device is
  remembered per hub, module and form, and a later read that drops it or seals it elsewhere is refused with nothing
  sent; such fields have their own hint. The trust step of a new receiver lists the module's trusted receivers and
  warns when one has the same name (no filled default then) or the module already has one; a receiver is pinned only
  once its values were sealed for it, and a pin is never replaced. Device keys are forgotten only when the enrolled
  faces changed or the key is gone; a Keychain or signing failure after Face ID sends nothing and offers «Try Again».
  The module is named with its id (`Vault · vault`); a «Confirmation Requests» switch per module; a confirmation push
  is time-sensitive only when the hub marked it urgent; new keys the hub takes only after a step-up get one. Strings
  in all 14 languages.

- **Bundles are signed by the phone** (SR1/SR2 M1): a bundle sealed to the device is now
  `dsealed.v2.<kid>.<ciphertext>.<sig>`, signed by a third Secure Enclave key of the iPhone's, the bundle key (no
  biometry, never registered with the hub, never leaving the phone), over `confirm.BundleStatement` (the binding and
  the SHA-256 of the ciphertext, never a value). The phone verifies it with its own key before it opens a bundle and
  refuses, before Face ID, any bundle it did not sign (`failed`/`open`), with the warning "This data wasn't saved on
  this iPhone" (14 languages). Before, anyone with the phone's public agree key (the hub) could seal a bundle the phone
  would open and re-seal. Go: `SealBundle(sign, agree, …)`, `OpenBundle(priv, bundleKey, …)`, new `VerifyBundle`,
  `BundleStatement`, `LabelBundleSig`; `ParseBundle` also returns the signature. The hub refuses an unsigned bundle
  (shape check) and passes signed ones through unchanged. HubKit: `DeviceKeyRecord.bundlePublic`,
  `DeviceKeyProvider.signBundle`, `DeviceBundle.verify`, `ConfirmEngine.bundleSigned`; FakeHub's `usePhone` and a
  `forged` confirmation. Vectors regenerated (`confirm-vector.json` gains the bundle key, the statement and forged
  bundles; `swift-vector.json` a forgery). Not compatible with `dsealed.v1.` bundles, which never reached a release;
  keys made by an earlier test build lack the bundle key: the app no longer reads them, and the person turns
  confirmations on again.

- **Web app: confirmations** ([docs/DESIGN.md §8.11](docs/DESIGN.md)): while a module's confirmation waits, "Family"
  carries a dot and a row "Confirmations" leads to a list (`GET /api/me/confirms`, read every 15 s). Each card shows the
  service, title, lines, code, expiry and receiver. Deny works from any session; Approve is offered only for
  `requires: any` without a bundle, after a passkey step-up (the hub's `step_up_required`, answered by the step-up
  sheet); anything else says "Approve on your iPhone in the Family Hub app.". Strings in all 14 languages.
- **Web app: forms sealed to the device**: a form with a `seal: device` field says "Use the Family Hub app on your iPhone"
  and sends nothing (it said "Update needed" before). A field of an unknown type or seal still wins with "Update needed".
- **Web app: device key fingerprints** on "Notifications and calls": a device with `keys` shows its signing and
  encryption key fingerprints, read-only.

- **Tab pins** ([docs/DESIGN.md, "Tab pins"](docs/DESIGN.md#tab-pins)): which module tabs sit in a person's own tab bar
  is kept on the hub, per person, so the web app and the iPhone app agree. `GET /api/me/tabs` lists the modules the
  viewer sees that declare `tab` with their pin (`{"modules":[{"id","name","pinned"}]}`), `PUT /api/me/tabs/{module}`
  `{"pinned": bool}` sets it (204; 404 `not_found` for a module the viewer does not see or without a tab; 400
  `invalid` for a bad body). `GET /api/account` carries `"pinned"` inside each module's `tab`. A pin never set is off.
  Same sessions and checks as the notification switches; deleting a person, an account or a module's data deletes the
  pins. New collection `tab_pins`, made at the start.
- **Discovery** says `"tab_pins": true`: a client facing a hub without it shows every module tab, as before.
- **Module forms** ([docs/CONTRACT.md, "Forms"](docs/CONTRACT.md#forms)): a manifest may declare
  `forms` (needs `tab`): up to 20, each with a title, an optional description and submit label, and 1–20 fields of the
  setup form's kind (`text`, `secret`, `sealed`) or `datetime`. An action of the tab opens one (`form`); the module serves
  `GET /hub/v1/forms/{form}` (`contract.FormState`: the sealing key, prefill of text and datetime fields, a notice) and
  `POST /hub/v1/forms/{form}` (`contract.FormRequest` → `contract.TabActionResult`, or a refusal
  `{"error","message","field"}`), both with the new scope `form`. A form is no MCP tool and revokes no connection.
  Go: `contract.Form`, `FormState`, `FormRequest`, `FormRefusal`, `ParseFormState`, `ParseFormRefusal`,
  `CheckTabForms`.
- **The hub's form routes** ([docs/DESIGN.md §8.9](docs/DESIGN.md)) for the web app and the iPhone app:
  `GET /api/account/modules/{id}/forms/{form}?lang=&section=&row=&action=` (the manifest's form merged with the
  module's state: fields with their type, `required`, `autocomplete` and prefilled `value`, the key, the notice; one
  read bucket with the tab) and `POST …/forms/{form}?lang=` `{"values","section","row","action"}` → `{document?,
  toast?}` (CSRF and the write limit, as an action). Before the module is asked the hub refuses with 400 `invalid` an
  unknown key, a value above 4 KiB, a plaintext for a sealed field, a `datetime` without an offset and ids of no
  action; a module's refusal is 422 `form_refused` `{"message","field"?,"code"?}` (`code` `key_expired`: read the
  form again for a new key). The hub logs, audits and stores no value. Every tab document, and every action's answer,
  is checked for actions naming a form the manifest does not declare (502).
- **Conformance** (`hubctl module check`, the deployer's sandbox) for a module with `forms`: `refuse: unsigned form`,
  `refuse: wrong scope on form`, `refuse: form scope on tab`, and `form: get <id>` for each form (opened by the tab's
  action that names it; a valid state with a usable key for a sealed form, or a refusal). `tab: get` also checks the
  forms its actions name.
- **`examples/hello`** has a form "note" (a text, a `datetime` and a sealed secret with `autocomplete:
  current-password`) opened by a document-level "Add" and each row's "Edit" (prefilled), for the e2e suite and the
  apps to test against.
- The setup state the clients read (`GET /api/account/modules/{id}/setup`) carries each field's `autocomplete`.
- **A `datetime` field type** for forms ([docs/CONTRACT.md, "Field types"](docs/CONTRACT.md#field-types)): the apps
  draw a date-time picker in the person's time zone and send RFC 3339 with the UTC offset, seconds optional
  (`2026-12-12T09:00:00+01:00`, `contract.FieldDatetime`, `contract.ParseDatetime`, `contract.ValidDatetime`). It may
  be prefilled like `text`, takes no `autocomplete`, and is for forms only: a setup field of that type is a
  `setup.type` problem, because setup sheets older than forms do not know the "Update the app" rule for unknown
  types. An app that predates it shows "Update the app" for such a form.
- **Sealed form fields** have a label of their own, `fh-sealed-form/v1|<module>|<account>|<person>|<form>|<field>|<kid>`
  (`sealed.FormLabel`, `SealForm`, `OpenForm`): a value sealed for a setup field, another form or another field does
  not open. Setup sealing is unchanged, byte for byte. A Go vector for the web app and the iPhone app:
  `docs/snippets/sealed-form-vector.json`.
- **Document actions**: a tab document may carry `actions` of its own, at most 2, the buttons of the whole screen
  (e.g. "Add"); the hub posts one to `POST /hub/v1/tab/action` with `section` and `row` both empty
  (`contract.ValidTabActionRequest`; `POST /api/account/modules/{id}/tab/action` takes `{"section":"","row":"",
  "action":"<id>"}`). Older hubs and apps drop them.
- **Autofill hints**: a setup or form field may carry `autocomplete`, one of 16 WHATWG autofill tokens
  (`contract.AutocompleteTokens`), which the web app sets as the input's `autocomplete` and the iPhone app maps to a
  `UITextContentType` (`docs/snippets/autocomplete.json`). Password hints only on `secret` and `sealed` fields.
- **Web app: document actions and module forms.** The buttons of a document sit under the module screen's title; an
  action with `form` opens a sheet (`text`, `secret`, `sealed`, `datetime`; each field's `autocomplete` on its
  input, in setup too). Sealed values use the form label; a refusal shows at its field; `key_expired` is answered once
  with a fresh key. A form or setup step with a field type or a `seal` the page does not know is not drawn: "Update
  needed: reload the page". New string `form.update_needed` in the 14 languages.
- **Gatekeeper v0.8.0-rc.1**: each service card's connect block (address, assistants, connections) folds under a
  summary of who is connected (`collapsibleConnect`); `/connect?connected#<id>` opens it.
- The contract of confirmations (docs/CONTRACT.md "Confirmations", docs/PUSH.md "Device keys" and "Confirmations",
  docs/SECURITY.md): a module that declares `notify: [confirm]` asks a person to approve something on their iPhone;
  the phone signs the decision with a Secure Enclave key, and may open a bundle sealed to it and either seal its values
  again for a receiver of the module's (a device-signed envelope, with trust on first use of the receiver's identity
  key) or show them on its screen. Wire types in `pkg/contract` (`OutboxItem` gains `lines`, `code`, `requires`,
  `bundle`; `NotifyResult` gains `confirm`; new states `approved` and `denied`), and the formats, checks and Go helpers
  in the new package `pkg/contract/confirm` (HPKE P-256/HKDF-SHA256/AES-256-GCM from Go's `crypto/hpke`, ECDSA P-256,
  fingerprints), with vectors in `docs/snippets/confirm-vector.json` for the iPhone app. The hub's side is below; the
  app implements it in a later release.
- A sealed field of a module form may say `seal: device`: the iPhone app seals the form's submission as one bundle to
  its own key, which the module stores and cannot open; it travels as `bundle` in `contract.FormRequest`, and a form
  whose sealed fields are all sealed to the device needs no `key` in its `FormState`. Setup fields cannot
  (`setup.seal`); a bad `seal` on a form field is `form.field.seal`. A client that meets a `seal` value it does not
  know says "Update the app" and sends nothing. The hub's form JSON carries each field's `seal`, and conformance asks
  a key only of a form with a field sealed to the module.
- `hubctl module check` checks confirmations in the outbox with `confirm.CheckItem`.
- **Device keys** ([docs/PUSH.md, "Device keys"](docs/PUSH.md#device-keys)): `PUT /api/me/devices/{device}` takes an
  iPhone's `keys` (`sign`, `agree`, `proof`), checked with `confirm.DeviceKeys.Check` for this hub and device (400
  `invalid` on a watch, for a bad proof, or two equal keys); new keys replace both, the same keys again change nothing,
  a put without `keys` keeps them. Only a session sets them: the device's own secret route ignores `keys`. Every
  device API shows `"keys": {"sign", "agree", "set_at"}` with the keys' fingerprints; setting or replacing them is
  audited as `device.keys` (the keys' ids only). Stored in `notify_devices` as public keys.
- **Confirmations, the hub's side** ([docs/PUSH.md, "Confirmations"](docs/PUSH.md#confirmations)): the outbox takes
  `kind: confirm` items as written (`confirm.CheckItem`; a text that is not clean is refused, never cleaned). No
  person's switch applies, and `GET /api/me/notify` shows none for them. The hub pushes a time-sensitive alert, outside
  the urgent budget and never again once sent, to the person's iPhones with device keys (with a bundle, only the one
  whose `agree` key it is sealed to); a phone with keys but no alert token gets no push and confirms from the app's
  list. With no such phone a `requires: device` confirmation ends `no_devices` at once (`no_keys`, or `key_gone` for a
  bundle); a `requires: any` one stays open for the web app. 5 open and 6 in 10 minutes per person and module, past
  which `refused`/`rate_limited`. Open confirmations are looked at again every minute, and at once when a device's keys
  are replaced or a device is deleted: those whose phone is gone end `no_devices`. They end `expired` 15 seconds after
  `expires_at`.
- **The phone's routes**: `GET /api/notify/public/v1/confirms/{id}?cap=` (the module's item exactly as taken, the hub,
  the module's name; only the state once settled) and `POST …/confirms/{id}/answer` (204; 409 `decided` with `state`;
  410 `expired`; 400 `invalid`; 404 `not_found`). The hub verifies a signed answer against the device's registered
  signing key over the request it handed out (`confirm.VerifyAnswer`), takes the first valid answer only, and passes
  the decision to the module once in `notify/result` (`confirm`: `via`, `decided_at`, the device's key and signature,
  the envelope). The hub forgets the envelope once the module took the result, and the item when the confirmation
  ends.
- **Pending confirmations**: `GET /api/me/confirms` (the viewer's open ones, newest first, with `web` and a receiver's
  name and fingerprint), `GET /api/me/confirms/{id}?device=` (the document, plus the device's `cap`), and
  `POST /api/me/confirms/{id}` `{"decision"}`: any session denies (`via: session`); an approval needs `requires: any`
  without a bundle (else 403 `device_required`) and a fresh step-up (else 403 `step_up_required`), `via: passkey`.
- **Discovery** says `"confirm": true` whenever it says `"push": true`.
- **The iPhone app's side of confirmations** (ios/README.md, "Confirmations"): «Notifications and calls» →
  «Confirmations» makes this iPhone's two Secure Enclave keys with one Face ID (`privateKeyUsage` +
  `biometryCurrentSet`) and registers them with every put of the device to a hub whose discovery says `confirm`; a
  confirmation push (kind `confirm`) shows its title, the hub's name of the module and "Code 4821. Tap to review.",
  time-sensitive; its tap, or the pending banner over the tabs, opens the confirmation sheet (module name, title,
  lines, code, countdown, expected values, receiver and fingerprint); «Approve» asks one Face ID, after a trust step
  for a receiver seen the first time (pinned per hub, module and receiver id in the Keychain; another key for a pinned
  receiver is refused and the person warned), then opens the bundle, checks `expect`, re-seals it for the receiver or
  shows it for a few seconds, and sends the signed decision; «Deny» sends an unsigned denial. «Trusted receivers» lists
  the pins with «Forget». HubKit has the formats byte for byte with Go (its tests read `confirm-vector.json`), and
  `pkg/contract/confirm/testdata/swift-vector.json`, written by HubKit, is opened by Go's `TestSwiftVector`.
  `DeviceKeyring.sealBundle` seals a form's device-sealed fields to the phone's own key.
- **Forms sealed to the device, the iPhone app's side**: the module form sheet draws a `seal: device` field when the
  hub says `confirm` and the form's `device.agree` lists this iPhone's key (else "Turn on Confirmations on this iPhone
  first" with a button to «Notifications and calls», or "This hub can't take this form yet"), sends its value only in
  the request's `bundle` (sealed to the phone's own key, the text fields bound in), never in `values`, and shows the
  hub's sentence on a 400 or 403 `device_required`. AutoFill works on those fields as on any other. HubKit:
  `ModuleForm.device`, `FormRequest.bundle`, `FieldRule.isDrawableInForm`, `HubErrorCode.deviceRequired`; FakeHub's
  "Save a login" (`offerSavedLogins`) with the hub's bundle checks and `askConfirm(savedLogin:)`.
- `notify.Service.HoldsAgreeKey` and `AgreeKIDs`: whether a key id is the `agree` key of one of a person's iPhones, and
  the ids of those keys, for the check of a form's `bundle`.
- **Forms sealed to the device, the hub's side** ([docs/CONTRACT.md, "Sealed to the
  device"](docs/CONTRACT.md#sealed-to-the-device)): `POST /api/account/modules/{id}/forms/{form}` takes a form with a
  field sealed to the device only from the app's session (a browser's: 403 `device_required`), never such a field in
  `values`, and a `bundle` only for such a form, of the bundle's shape and size (`confirm.ValidBundle`), with room for
  the submission's text fields it binds (new `confirm.BundleHolds`; the hub cannot open a bundle, the phone checks the
  bound values exactly), and sealed to the `agree` key of one of the person's iPhones (400 `invalid` otherwise); the
  module gets it unchanged in `contract.FormRequest.Bundle`. The hub never stores, logs or echoes it. The form's GET
  gives the app's session `"device": {"agree": [<key id>…]}`, the ids of the keys it takes a bundle sealed to.

A manifest that uses `forms`, `autocomplete` or `seal` does not parse on an earlier hub (unknown fields are errors):
deploy such a module only on a hub of this version or later.

### Security

From the review of the stage 1 and 2 changes (SR1). Stage 2 is unreleased, so the contract changes here are not
additive after a release.

- **A confirmation lives within the hub's clock** (L1): `created_at` more than 60 s ahead of the hub, or `expires_at`
  more than 15 min and 60 s ahead, is `refused`/`invalid` at intake (`confirm.CheckClock`, `contract.ConfirmClockSkew`),
  so a module cannot keep one open and approvable for months. `hubctl module check` runs the same check on the
  outbox.
- **A phone's powers stay the phone's** (L2): `GET /api/me/confirms/{id}?device=` hands the device's capability only to an
  app session that signed in with the passkey the device is bound to (not to a browser session, and not to another app
  session of the person), so neither can answer as the phone. `PUT /api/me/devices/{id}` from another app session of the
  person keeps the entry's passkey and refuses new `keys` with 403 `step_up_required` unless the session has a fresh
  passkey step-up. CONTRACT.md says an unsigned `via: device` reason is a hint, never evidence.
- **The module's name on a confirmation is the hub's label** (L3): `module_name` of a confirmation (the push, both
  routes, the list) is the module's display name cleaned of control, format and line-break characters, then ` · ` and the
  module's id (`Vault · vault`). A module can pick another's name, never its id.
- **Confirmation pushes can be muted** (L5): `GET /api/me/notify` lists the kind `confirm` (and a `confirm` boolean) for
  a module that declares it, `PUT /api/me/notify/{module}` takes `{"confirm": false}`. Off, the module's confirmations
  are still taken and wait in the app's list and on the web, but no phone is pushed; nothing is denied or refused. A
  client that predates the kind draws no switch for it. The limit drops from 20 to 6 confirmations in 10 minutes per
  person and module (`ConfirmMaxPer10Min`), and only the first 3 of an hour per person and module are time-sensitive
  (`ConfirmUrgentPerHour`; the payload's `urgent` says so, and the app's extension must follow it).
- Conformance: `refuse: wrong scope on form post` (a form's POST with the `tab` scope must be refused); a confirmation
  in a module's outbox must pass `confirm.CheckClock`.
- `FH_PUBLIC_URL` with the scheme's default port (`:443`, `:80`) is refused at the start: the apps compare the hub's
  origin byte for byte, and the usual spelling leaves the port out.
- Docs: the stale sentence in DESIGN.md §8.9 about the iPhone app and `seal: device`; every module must refuse a
  document action it never declared; a form's label does not bind the row (rotate the key, check the action).

## [1.9.1] - 2026-12-11

A security update of the toolchain. A full upgrade: the deployer's image is rebuilt too, so every module restarts
once. No `.env` change. The push relay is rebuilt as well (`deploy/pushrelay`).

### Security

- The hub, the deployer, the push relay and `examples/hello` are built with Go 1.27.5 (was 1.26.11): GO-2026-7052
  (excessive CPU in `httputil.ReverseProxy` and the HTTP/2 server when a response carries many trailers; the hub
  proxies to modules with it) and GO-2026-7051 (excessive CPU in IDNA processing of outgoing requests). The `go` line
  of `go.mod` stays 1.26, so modules that import the contract need no change.
- `golang.org/x/net` v0.64.0 (was v0.62.0) for the same two issues in `x/net/http2` and `x/net/idna`; it brings
  `golang.org/x/crypto` v0.60.0 (was v0.58.0).

### Changed

- CI lints with golangci-lint v2.16.0 (was v2.12.2, which predates Go 1.27).
- The hub's version is 1.9.1.

## [1.9.0] - 2026-12-10

Alerts reach the Apple Watch by themselves, not only through the iPhone. A hub-only upgrade: the deployer does not
change, so no module restarts. No `.env` change. The push relay changes too (a budget per push type): whoever runs
their own relay rebuilds it (`deploy/pushrelay`); a hub on the official relay needs nothing more.

### Added

- **Alerts to the watch** ([docs/PUSH.md, "Delivery"](docs/PUSH.md#delivery)): a `watchos` device may have an
  `alert_token` too (`PUT /api/me/devices/{device}` and the device's own `POST …/devices/{device}/tokens`), and an alert
  goes to every device of the person with one, iPhone and watch alike: each push sealed for its own device and sent to
  its own bundle's topic, all with the same collapse id, as Apple asks for an independent watch app (send to both; the
  system shows one notification at the best destination). A test alert works for a watch with an alert token.
- **Discovery** says `"watch_alerts": true` whenever `push` is true: the app sends a watch's alert token only to a hub
  that says so, since v1.8.0 refuses one.
- **The iPhone app, Family Hub AI 0.4.0** (`ios/`): the watch registers its own alert token (through the iPhone, then
  its own token updates) on hubs that say `watch_alerts`, asks for the notification permission itself, and opens the
  sealed alerts with its own Notification Service Extension (`com.devxpro.familyhub.watchkitapp.notify`); its bundle
  carries the fallback words; urgent alerts are time-sensitive on the watch too. On an older hub the watch keeps
  ringing as before.

### Changed

- "Notifications and calls" (web): the notifications hint says a banner on the phone or the watch, in all 14 languages.
- The hub's version is 1.9.0.
- **An alert stays open for the devices that have not taken it** ([docs/PUSH.md, "Delivery"](docs/PUSH.md#delivery)):
  the first device that took it decides `delivered`, which the module hears when the item finishes (every device settled,
  or the alert's deadline); a push that got a 429 or a 5xx is tried again, one already sent never is. Until now the
  alert finished after the first device, and the other's push (the watch's, say) was lost.
- **The relay's hub-key budget is per push type** ([docs/PUSH.md, "Limits"](docs/PUSH.md#limits)): alerts and calls
  each have 1800 an hour (burst 200), and a key's bucket is spent only for a push the device's buckets admitted, with
  the device's tokens given back when the key's own bucket refuses. With the fan-out of alerts to the watch, a module's
  alert flood no longer makes the relay refuse the hub's calls.
- A 410 or a `BadDeviceToken` for a device's token clears only that token, and deletes a device for a VoIP token only
  while it still holds it: a token the device sent meanwhile stays. The docs say when an app sends a cleared token again.
- The app (0.4.0): a request with a watch's alert token that a hub refuses (400) goes again without it, so the watch's
  calls never depend on it; the iPhone puts its watch's alert token once a launch, so one the hub cleared comes back;
  a duplicate the extension made quiet stays in the list, with no banner or sound, while the app is open;
  `testflight.sh` refuses App Groups in both extensions and needs both fallback words in the watch app.

### Security

- PUSH.md "Threats" names the watch's alert token as a new handle: anyone who has seen it can send it the relay-shaped
  push, which can show only the fallback words. The fix is the deferred binding of tokens to hubs.

## [1.8.0] - 2026-12-09

Pushes and calls for every module through the official iPhone app and its push relay, and a tab of its own for any
module, on the web and in the app. A full upgrade: the deployer changes too (the manifest's new fields and the
conformance suite), so every module restarts once. No `.env` change; the hub makes `data/hub/keys/push-relay.key` and
`data/hub/keys/call-cap.key` at its first start (the backup takes them with the rest of `data/`).

### Added

- **Module tabs** ([CONTRACT.md, "Tabs"](docs/CONTRACT.md#tabs)): a module that declares `tab` (a label per language
  and an icon from `contract.TabIcons`) gets a tab of its own before "Services", for everyone who sees it.
  - The module serves `GET /hub/v1/tab` (a `TabDocument` for the person who looks, in their `Accept-Language`) and
    `POST /hub/v1/tab/action`; the hub serves `GET /api/account/modules/{id}/tab?lang=` and `POST …/tab/action?lang=`,
    and `GET /api/account` names each module's tab.
  - The hub parses and cleans every answer: plain text only, control and format characters removed (the two joiners
    kept), https links with ASCII hosts only, the contract's lengths and counts; a document that breaks a rule is a
    502, a module's refusal a 422 with its sentence; 60 reads a minute per person.
  - The web draws the tabs (`/tab/<id>`) with the hub's own components; the tab bar shows five and puts the rest under
    "More".
- **"Notifications and calls"** under "Family" (web): per service a switch for each kind it declares, the person's
  devices with "Ring this device", a test call and a test notification.
- **The contract** (`pkg/contract`): manifest fields `notify` and `tab`; scopes `outbox`, `notify` and `tab`; `notify`
  joins the ids a module with `http.api` may not take; `pkg/contract/outbox`, a module's outbox in Go;
  `ParseTabDocument`; conformance checks for the outbox, the results and the tab; `verify.py` and `verify.rb` take an
  outbox token; `examples/hello` has a tab, an alert outbox and the tool `note_send`.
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

- **The iPhone app, Family Hub AI 0.3.0** (`ios/`): pushes and calls (CallKit and PushKit, a Notification Service
  Extension that opens the sealed alerts), a permission screen, "Notifications and calls" under "Family", module tabs before
  "Services", and an Apple Watch app that rings by itself, on LTE too (registered through the iPhone).

### Changed

- The hub pins MCP Gatekeeper v0.7.0 (a session remembers its passkey; dynamic tabs and the application's account
  section in the UI package).
- The hub's version is 1.8.0.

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

[Unreleased]: https://github.com/devXpro/family-hub/compare/v1.25.0...HEAD
[1.25.0]: https://github.com/devXpro/family-hub/compare/v1.24.0...v1.25.0
[1.24.0]: https://github.com/devXpro/family-hub/compare/v1.23.0...v1.24.0
[1.23.0]: https://github.com/devXpro/family-hub/compare/v1.22.0...v1.23.0
[1.22.0]: https://github.com/devXpro/family-hub/compare/v1.21.0...v1.22.0
[1.21.0]: https://github.com/devXpro/family-hub/compare/v1.20.1...v1.21.0
[1.20.1]: https://github.com/devXpro/family-hub/compare/v1.20.0...v1.20.1
[1.20.0]: https://github.com/devXpro/family-hub/compare/v1.19.0...v1.20.0
[1.14.0]: https://github.com/devXpro/family-hub/compare/v1.13.0...v1.14.0
[1.13.0]: https://github.com/devXpro/family-hub/compare/v1.12.0...v1.13.0
[1.12.0]: https://github.com/devXpro/family-hub/compare/v1.11.0...v1.12.0
[1.11.0]: https://github.com/devXpro/family-hub/compare/v1.10.0...v1.11.0
[1.10.0]: https://github.com/devXpro/family-hub/compare/v1.9.1...v1.10.0
[1.8.0]: https://github.com/devXpro/family-hub/compare/v1.7.0...v1.8.0
[1.7.0]: https://github.com/devXpro/family-hub/compare/v1.6.0...v1.7.0
[1.6.0]: https://github.com/devXpro/family-hub/compare/v1.5.0...v1.6.0
