# Family Hub AI for iOS: information architecture and screen specs

What the native iPhone app ("Family Hub" under the icon) shows, screen by screen: every page of the hub's web app
mapped to a native screen, with who sees it, its form, its states, the API calls behind it and its copy keys; the
screens the app adds (link-first onboarding, the hub switcher, sessions, device linking, recovery); the native
patterns; the global states; and a coverage table at the end.

The rule for scope: **the app does exactly what the web does, for a member, an owner and the superadmin; no more, no
less.** Two pages stay on the web: `/setup` (a new hub's first run) and `/consent` (the assistants' connector window).
Three features are new for the web and the app together: «Подключить устройство», «Где выполнен вход» and
«Восстановить доступ».

Sources, read as of hub v1.4.0 and gatekeeper v0.4.3:

- `docs/DESIGN.md` (the web's design brief: routes §2.2, screens §8, global states §8.8, glossary §9, copy §10);
- the web: `web/src` (the router in `App.tsx`, `features/`, `lib/queries.ts`, `lib/types.ts`, `i18n/`);
- the shared screens of the gatekeeper's UI package `@devxpro/mcp-gatekeeper-ui` (`ui/src/features`, `lib/api.ts`,
  `lib/queries.ts`, `i18n/en.json`, `i18n/ru.json`, `docs/UI.md`);
- the hub's routes (`internal/admin/admin.go`, `internal/web/web.go`) and the gatekeeper's (`auth/auth.go`,
  `people/account.go`, `oauth/oauth.go`);
- the gatekeeper's `docs/NATIVE.md` (v0.5.0: the native session transport, sessions, device links, recovery links,
  the recovery notice, the app authenticator, discovery, links); its "Decisions on the open points" are binding here.

## 0. How to read this file

- **Screen IDs:** `O` onboarding and sign-in, `C` Сервисы, `F` Семья, `S` the hub's settings (inside Семья), `A`
  Управление, `G` global states. Every screen has: **Web** (the page or component it replaces), **Who**, **Form**,
  **Refresh**, a table of its parts, its **States**, and notes.
- **Who:** `M` a family member, `O` the family's owner, `CO` a co-owner (an owner invited into a family that already
  has one; the gatekeeper's `coOwners` option, **off in Family Hub**), `SA` the hub's superadmin (in Family Hub always
  also the owner of their own family). "everyone" = `M O SA`.
- **Form:** `tab root`, `pushed` (a page pushed on the tab's stack, «‹ Back» with the parent's title), `sheet` (a
  focused task; its own navigation bar with Cancel/Done), `full screen` (outside the tabs), `dialog` (a confirmation
  dialog attached to the tapped control), `alert` (errors and events the person did not start), `in-app browser`
  (an early idea, dropped: the app has no embedded browser; see §1.6).
- **Calls:** method and path as the hub answers them, `/api` included. `{id}` is a path segment. The calls new in
  gatekeeper v0.5.0 are as the gatekeeper's `docs/NATIVE.md` gives them; **N "<section>"** points to the section of
  NATIVE.md with the full JSON and rules.
- **Copy keys:** the web's i18n keys, reused wherever the native text is the same: the gatekeeper's
  (`ui/src/i18n/{en,ru}.json`) and the hub's (`web/src/i18n/{en,ru}.json`). The app's `Localizable.xcstrings` uses the
  same key names, the same `{{placeholders}}` (as `%@` / named arguments in the catalogue) and the same plural forms.
  New native-only text is `ios.*` (§9.1). Keys of the three new features come from package G2; this file proposes
  names and wording (§9.2), and **G2's final names win**.
- RU is quoted where a screen's look depends on it (RU is the design's default language); EN is in the key files.
- Made-up people and places only: Alice (owner), Bella and Carlos (members), Dana (superadmin), the Rivera family,
  `hub.example.org`, `demo.example.net`, `family.example.com` (hubs; none is built into the app).

## 1. Native patterns

### 1.1 The web's parts, in native form

| Web (`DESIGN.md` §6) | Native |
|---|---|
| `Page` (nav bar + large title) | `NavigationStack` page with a large title that collapses on scroll |
| `Section`, `Row`, `RowValue` | `List` in `.insetGrouped` style; a row's value on the right in secondary colour; a footer is the section's footer |
| `Sheet` (bottom drawer) | `.sheet` with its own `NavigationStack`: inline title, «Отмена» (`common.cancel`) on the left, the one primary action on the right or as a filled button at the bottom |
| `ActionSheet` | `.confirmationDialog` attached to the control that was tapped (iOS 26 grows it out of the control); the destructive action in red; `common.cancel` |
| small alert | `.alert`, only for errors and for events the person did not start |
| toast (success) | a short transient capsule above the tab bar (2 s), announced to VoiceOver; same copy key |
| toast (`warning`, an error) | `.alert` titled `error.title` with the error's words |
| `TextField` | an inline field in the list; `secret` = `SecureField` with a show toggle; mono = monospaced |
| `Switch`, `SwitchRow` | `Toggle` row |
| `CheckList` | rows with a checkmark (single or multiple choice) |
| `SegmentedControl` | `Picker(.segmented)` (only the co-owner role picker uses one) |
| `Disclosure` | `DisclosureGroup` |
| `Skeleton(Rows)` | `.redacted(reason: .placeholder)` rows, shown only after 150 ms of loading |
| `EmptyState`, `ErrorState` | `ContentUnavailableView` with the same title, text and action |
| `StepList` | rows with a state glyph: done ✓ (green), running (spinner), failed ✗ (red), pending ○ (gray) |
| `SuccessCheck` | an animated checkmark (`checkmark.circle.fill`, symbol effect), haptic `.success` |
| `StatusPill`, `StatusDot` | a capsule label in the status colour; a dot hidden from VoiceOver next to its words |
| `CopyField` | a row with the value in monospace, wrapping after each `/`, a copy button, and Copy in its context menu; copying gives a light haptic and the `common.copied` capsule |
| `InviteLink` | the QR code (Core Image), the link as a `CopyField`, a `ShareLink` (`invite.share`), and the expiry footnote |
| `ButtonAnchor` (an external link as a button) | a tinted button that opens the in-app browser (§1.6) |
| `PasskeyButton`, `PasskeyGlyph` | a filled button with `faceid` (`touchid` on a Touch ID iPhone, `key.fill` without biometrics) |
| `Avatar` | initials in a circle on a colour hashed from the person's id (same hash and palette as the web) |
| `AssistantTile` | ChatGPT: a bot glyph on green; Claude: sparkles on orange; neutral glyphs, no brand artwork |
| `ModuleTile` | the module's own `icon.png` from `GET /api/account/icons/{id}?v=<hash>`, rounded to the tile's radius with a hairline edge; a module without one (or whose picture fails) shows blocks on a colour hashed from its id; while `GET /api/account/icons` loads, a plain fill tile of the same size. Sizes: 30 pt in rows, 44 pt in lists, 64 pt in headers |
| `IconTile` | an SF Symbol on a coloured rounded square, the iOS Settings way |
| `Halo`, `Rise` | the onboarding hero: the icon springs in over a soft glow, then the title, text and button rise in a 60 ms cascade; Reduce Motion turns it into a fade |

### 1.2 Tabs and badges

| # | Tab | RU / EN (key) | SF Symbol | Root | Who |
|---|---|---|---|---|---|
| 1 | Сервисы | `tab.connect` | `square.grid.2x2` | C1 | everyone |
| 2 | Семья | `tab.account` | `person.2` | F1 | everyone |
| 3 | Управление | `tab.admin` | `shield.lefthalf.filled` | A1 | `SA` only |

- Each tab keeps its own stack; tapping the current tab pops to its root, a second tap scrolls to the top.
- **Badges** (the web's red dots, `App.tsx useBadges`), as iOS tab badges:
  - Сервисы: the number of enabled services that need attention: a personal service (`setup_scope: person`) that is
    not healthy; any other that is configured and not healthy, or (for the owner) not configured.
  - Управление: the number of failed modules (`state: failed`) plus active alerts (`GET /api/admin/alerts`).
  - The web shows a dot; iOS has no dot badge, so the app shows the count. Same condition, same moments.
- The badges read the same data as the screens (`GET /api/account`, `GET /api/admin/modules`, `GET /api/admin/alerts`
  every 60 s while the app is in the foreground and the viewer is `SA`).

### 1.3 Data behaviour (the web's §7, natively)

- One HubKit client per hub. GETs are cached for 10 s and read again when the app comes to the foreground, on pull to
  refresh, and after a write that changes them. Errors that the hub words (`{"error","message"}`) are not retried.
- **Pull to refresh** on every list the web refetches: C1, C2, F1, F5, F8, F11, A1, A6, A11, A12, A13.
- **The native session transport** (N "Native session transport"):
  - every request carries `Authorization: Session <token>` and the User-Agent `FamilyHub/<version> (iPhone; iOS
    <version>)`; the client keeps no cookies;
  - every write also sends the CSRF header named by discovery (`gatekeeper.csrf_header`, `X-Family-Hub` in Family
    Hub) with the value `1`, and JSON;
  - the token comes from `POST /api/auth/login/finish` or `POST /api/auth/register/finish` sent with
    `"session_transport": "header"`, whose `200` answer adds `"session": {"id", "token", "kind": "app", "expires_at",
    "idle_timeout_seconds"}` to `{"person", "account"}`; it is kept in the Keychain, this device only;
  - **rotations:** `POST /api/me/sessions/revoke` and `DELETE /api/me/passkeys/{id}` answer a header request with
    `200 {"session": {…}}`; the app replaces its token at once (the old one stops working). Losing that answer means
    signing in again;
  - lifetimes as the web's: 12 hours idle, 7 days in all (`expires_at`); `POST /api/auth/stepup/finish` hands over no
    new token.
- Optimistic only for switches (a service on/off, a watched module); everything else waits with its button in a
  loading state.
- Errors: the table of §8.1 (N "What a native client must handle"). In short: `401 no_session` → G5 (sign in again,
  then repeat once); `403 step_up_required` → G7 (then repeat once); a network error or a non-JSON answer (a proxy's
  502/503/504/520–524/530 page) → G3.
- Times: relative ("через 20 ч", "2 мин назад") and dates through the system formatters in the app's language.

### 1.4 Step-up (Face ID before a sensitive action)

The web shows a sheet («Подтвердите, что это вы», «Подтвердить», «Отмена») and then the browser's passkey prompt. The
app goes straight to the system prompt: a custom sheet in front of Face ID is not an iOS pattern.

1. The call answers `403 step_up_required`.
2. `POST /api/auth/stepup/begin` → the options.
3. The ceremony (O8): Face ID with the app's key, with `stepup.text` (filled with the action's `stepup.action.*` words)
   as the reason shown with the passcode fallback.
4. `POST /api/auth/stepup/finish {credential}` → the original call once more.

Cancel drops the action silently (a switch flips back). A failed ceremony shows `stepup.failed` as an alert. On the
app-held path, when `allowCredentials` does not list the app's key for this hub, the app signs nothing and says
`ios.login.no_key` (the key was removed on the web). Where the
web asks "are you sure" before the step-up (an action sheet), the app asks with its dialog first, then Face ID.

### 1.5 The hub's people options

The web is built with `configure({...})` defaults: **no permission catalog** (so no access pickers, terms or
`MemberSheet` in Family Hub today), **co-owners off**, «Удалить всё» on, several families. Discovery carries no flags
for these, so the app keeps the same fixed values. Rows that only exist with co-owners are specified below and marked
`{coOwners}`; they stay hidden.

Discovery does carry three switches of the gatekeeper (`gatekeeper.*` of `GET /.well-known/family-hub`):

| Flag | When `false` |
|---|---|
| `native_sessions` | the app cannot work with this hub at all: G4c "not allowed here" |
| `device_links` | no «Подключить устройство» and no pending device links (F5, F7) |
| `recovery` | no «Восстановить доступ», no recovery rows (F1, F3, F4, A3) |

### 1.6 Where the assistants open (ChatGPT, Claude)

The app has no embedded browser (no SFSafariViewController, no WKWebView).

- **«Подключить в ChatGPT»** opens a sheet and no link. ChatGPT adds custom connectors only on its website, and a link
  to chatgpt.com would open the ChatGPT app, which cannot. The sheet has the title, one lead sentence, three numbered
  steps (on a computer open chatgpt.com, add a custom MCP server and paste the address, approve with the passkey), the
  address in a monospaced, selectable box with Copy and Share, and Done; the same words as the web's
  `connect.chatgpt.sheet.*`. Nothing is copied by the tap that opens it. The demo shows it with its sample address.
- **«Подключить в Claude»** copies the address silently and hands Claude's add-connector link
  (`claudeConnectorLink(name, mcp_url)`, the address filled in) to the system. iOS opens the Claude app (the link is its
  universal link) on its "Add custom connector" dialog, already signed in; without the app it opens in Safari. When the
  app becomes active again after the hand-off, the service's connections are read once, so a connection made in Claude
  shows without pull-to-refresh.
- The browser-key step (C4) runs first where it applies, in the system's authentication sheet
  (`ASWebAuthenticationSession`): a passkey added there lives in the iCloud Keychain and serves the assistants' sign-in
  too. When the sheet closes (Cancel, or «Open in the app» on the /join done screen), the connect section opens.

### 1.7 Several hubs

The app keeps a list of hubs (address, name, the sign-in path, the session), one active. Each hub has its own session,
caches, tab stacks and badges; switching (S1) swaps all of them. One person per hub on this iPhone. The hub's address
arrives with a link (O3) or is typed once (O1a).

## 2. The tree

```
ONBOARDING (no hub, or a link opened)                          full screen
├─ O1 Welcome ─ «Сканировать QR» (O2) · «У меня уже есть вход» (O1a) · «Ваши хабы» (keys found in the iCloud Keychain)
├─ O1a Hub address ─ typed → discovery → O7 (Face ID with this iPhone's key, or «Войти через сайт хаба»)
├─ O2b Paste the link ─ after `familyhub://open?hub=…` (no token in it): a paste control → O3
├─ O3 Link check ─ any /join link (QR, paste) → discovery → the hub's page in the sheet (app connect) or O4 / O5 / O6
├─ O4 Join (invite: member, owner, co-owner) ─ welcome → name → family → passkey → done
├─ O5 Device link ─ welcome → passkey → done
├─ O6 Recovery ─ welcome (consequences) → passkey → done → O10
├─ O7 Sign in (the hub's sign-in page)
└─ O9 Web only: /setup, /consent → Safari

СЕРВИСЫ (C1)                                                   tab root
├─ service rows [status]                                       → C2 Service
│   C2 ─ address · Подключить в ChatGPT / Claude (C4) · Подключения [Отключить]
│        Настройка / «Мой X» → C3 Setup (sheet) · Включён для семьи (O)
│        a service you can only leave: «Выйти»
└─ empty: «Установить модуль» (SA)                             → A5

СЕМЬЯ (F1)                                                     tab root, large title = the family's name
├─ you [role] · Хаб [hub name, address]                        → S1 Хаб (switcher)
├─ Люди: members · invites · «Пригласить в семью» (O)          → F2 Invite (sheet) · F3 Person (sheet) → F4 Recovery
├─ Вход: Ключи входа [n]                                       → F5 → F6 Passkey (sheet)
│                                                                    · F7 Подключить устройство (sheet)
│                                                                    · pending device links [Отозвать]
│        Где выполнен вход [n]                                 → F8 [Выйти · Выйти на других устройствах]
├─ Язык и оформление: Язык [Русский] (F9) · Оформление [Как в системе] (F10)
├─ Журнал семьи / Мой журнал                                   → F11 → entry (sheet)
├─ Выйти
├─ Delete my account (when `self_delete` is on the account)    → F14 (sheet) → F13 Farewell (full screen)
└─ Удалить всё (O)                                             → F12 → F13 Farewell (full screen)

УПРАВЛЕНИЕ (A1, SA)                                            tab root
├─ Семьи: rows · «Создать семью»                               → A2 (sheet) · A3 Family (sheet) → F4 Recovery (owners)
├─ Модули: rows [state · version · in n families] · «Установить модуль»  → A6 Module · A5 Install
├─ Не установлены, данные сохранены (when any)                 → A4 Erase (sheet)
└─ Система: Оповещения [n] (A11) · Разрешённые репозитории [n] (A12) · Журнал хаба (A13)
    A6 ─ Источник · Доступ (A7) · Управление: Обновить (A5) · Секреты (A8) · Остановить/Запустить · Откатить
         Удалить (A9) · every action's job (A10, sheet)
```

Depth: the deepest page is three levels below a tab root (Семья › Ключи входа › a passkey sheet; Управление › a module
› its job sheet). Nothing a family member needs is more than two taps away, as on the web.

## 3. Onboarding and sign-in

### 3.1 Entry points

The app learns a hub's address from a link or from the address the person types (O1a); no domain is built into the
app, and it has no universal links. Every one-time link (an invite, a device link, a recovery link) is
the same web link, `https://<hub>/join#t=<token>`; the kind comes from `POST /api/auth/token` (N "One-time links").
One parser (K2, N "One parser in the app") turns every entry point into a `HubLink`:

| Entry point | Shape | Gives | Where it comes from |
|---|---|---|---|
| QR code (O2) | exactly the web link, byte mode | origin + token | the invite sheet, «Подключить устройство», «Восстановить доступ» |
| Paste (O2b) | the web link, from the clipboard through a paste control | origin + token | «Открыть в приложении» on a hub's page copied it |
| `familyhub://` link | `familyhub://open?hub=<percent-encoded origin>[&kind=invite\|device\|recovery\|connect]` | origin + a kind hint, **never a token** (a `t` parameter is ignored) | `kind=connect`: «Открыть в приложении» on a hub's `/join` done screen and «Подключить приложение» on its Passkeys page (app connect) → O1a prefilled; the other kinds: older hubs' pages, which copied the web link first → O2b |
| The typed address | `family.example.com` | origin | O1 «У меня уже есть вход» → O1a |
| Hubs found in the iCloud Keychain | the app-held keys of other hubs, synced from another iPhone with the same Apple ID (K2: each key item keeps its RP ID and origin) | origin | O1 «Ваши хабы» |

The parser accepts only these: `https`, no userinfo, path exactly `/join`, a fragment whose `&`-separated pairs hold `t`
with 43 base64url characters; or the app's own scheme with `open`, an `https` origin in `hub`, and `kind` absent or one
of the three. Anything else is refused (`ios.scan.not_hub` in the scanner, `ios.paste.not_link` after a paste). A
`/setup#t=` link is never handled by the app (O9).

**App connect** (`gatekeeper.app_connect` in discovery; APPCONNECT.md). Every way in for such a hub goes through the
hub's own page in the system sheet (`ASWebAuthenticationSession`, not ephemeral, so Safari's sign-in is reused): the
person signs in there with their own passkey, confirms, and a one-time code comes back through
`familyhub://connect?code=…&state=…`, worthless without the app run's PKCE verifier. The app exchanges it for a device
link and redeems it with a new key of its own, without a Face ID prompt of its own for that one registration (the page
just checked the person's passkey); every later use of the key asks for Face ID. A scanned or pasted `/join` link opens
the sheet on `/join#t=…&c=…&s=…` instead of O4–O6; O7 for a hub whose key is not on this iPhone opens it on
`/connect-app#c=…&s=…` («Войти через сайт хаба»). Cancel on the page or closing the sheet goes back quietly; an expired
or used code (or a callback that is not this attempt's) says `ios.connect.start_again`. A hub that says
`gatekeeper.app_attest` also needs Apple's App Attest at the exchange (APPATTEST.md): an iPhone that can't attest stops
before the sheet opens («Этот iPhone не может подтвердить подлинность приложения», `ios.attest.unsupported.text`), and a
failure of Apple's service keeps the approved code and offers «Повторить» (`ios.attest.failed.text`).

A hub without `app_connect` (an older server) keeps the earlier paths: QR codes, paste after
`familyhub://open?…&kind=…` (O2b), the native screens O4–O6.

A link opened while the app runs is handled at once:

- **A hub the app does not know** → O3. It is saved only after the flow's passkey step succeeds; until then its
  address is shown on every step (the person's confirmation is the flow's first button).
- **A hub the app knows and is signed in to:**
  - an invite or a recovery link → a dialog `ios.link.replace.title` / `ios.link.replace.text`: continuing signs out of
    this hub on this iPhone first (one person per hub on an iPhone);
  - a device link for the person already signed in → `ios.link.same_person`, nothing else happens (the app's key is
    in `excludeCredentials` of `register/begin`, so the hub would refuse it anyway).
- **A link while another onboarding flow is open** → the same dialog; continuing drops the open flow.
- **A link inside an open sheet or the in-app browser** → the sheet or browser closes first.
- **`familyhub://open?hub=…` without `kind`** for a saved hub → switch to it; for an unknown hub → O2b with the general
  wording.

### O1 Welcome

- **Web:** none (the web starts on the hub's own page). **Who:** anyone with no hub on this iPhone, or after
  «Добавить хаб». **Form:** full screen, centred column, the primary button in a bottom bar above the safe area.

| Part | Native | Copy keys |
|---|---|---|
| App icon in its halo | `Halo` + the app icon, 88 pt | |
| Title | large title | `app.name` |
| Text | callout, secondary | `ios.welcome.text` |
| «Сканировать QR» | filled button → O2 | `ios.scan.title` |
| «Вставить» | the system paste control (`PasteButton`, its own label, no paste prompt), for a link copied on a hub's page → O3 with the pasted link; a wrong paste says `ios.paste.not_link` | (system label), `ios.paste.not_link` |
| «У меня уже есть вход» | plain button → O1a (the typed address) | `ios.welcome.signin` |
| «Try the demo» | accent plain button under the real ways in, only on the root welcome (not in «Добавить хаб»): opens the app on a sample family (FakeHub in memory, nothing leaves the device); a «Demo» badge in the top bar of every tab offers «Leave the demo», which returns here | `demo.start`, `demo.badge`, `demo.leave` (table `Demo`) |
| «Ваши хабы» | a section, only when the iCloud Keychain holds app-held keys: one row per hub (name, address) → O7 for it | `ios.welcome.found` |
| Footnote | "a link someone sent you? Just tap it" | `ios.welcome.footnote` |

States: none of its own (it calls nothing until a hub is picked). After «Добавить хаб» (S2) it shows a close button.

### O1a Hub address

- **Web:** none. **Who:** a person who already uses a hub (on the web, or on another iPhone) and has no link at hand;
  also `familyhub://open?hub=…&kind=connect`, which opens it prefilled with that hub. **Form:** a pushed step of O1.

| Part | Native | Copy keys |
|---|---|---|
| Globe in its halo | `Halo`, 72 pt | |
| Title, text | «Адрес хаба»; «Адрес, по которому вы открываете хаб в браузере.» | `ios.address.title`, `ios.address.text` |
| Field | placeholder `family.example.com` (not translated), URL keyboard, no capitalisation or autocorrection, return key «Go», focused on appear | `ios.address.field` (its label) |
| «Продолжить» | filled button, off while the field is blank; the return key does the same | `ios.address.continue` |
| Refused | red text under the field | `ios.address.refused` |

The field is read by `HubAddress.read`: trimmed; a `/join` link is handled as O1's paste control handles it; otherwise
`https://` is prepended when no scheme is given, only `https` is taken (`http://`, `familyhub://` and any other scheme
are refused), path, query and fragment are dropped, and the rest must pass `HubOrigin` (lowercase, `:443` dropped,
another port kept, no IP, no single label, no user info). A non-ASCII host is taken in the punycode Foundation gives it.
A valid address → O7 for that origin (discovery and its states as always). Nothing is saved until a sign-in succeeds.

### O2 Scan QR

- **Web:** none (the web shows QR codes; the app reads them). **Who:** anyone. **Form:** sheet, full height, the live
  camera (VisionKit data scanner, QR only) with a viewfinder, the hint under it, «Отмена».

| Part | Native | Copy keys |
|---|---|---|
| Title | inline | `ios.scan.title` |
| Hint | under the viewfinder | `ios.scan.hint` |
| Not a hub link | inline note, the scanner keeps running | `ios.scan.not_hub` |
| A setup link (`/setup#t=`) | inline note with «Открыть в Safari»: the URL goes to Safari unchanged; the app neither parses nor keeps it | `ios.link.setup.text`, `ios.link.open_safari` |
| Recognised | haptic `.success`, the sheet closes → O3 | |

States: **camera denied or restricted** → `ios.scan.camera_denied.title`, `ios.scan.camera_denied.text`, button
`ios.scan.open_settings` (the app's page in iOS Settings). **No camera** (the simulator) → the same text without the
button. Usage string: `NSCameraUsageDescription` = `ios.permission.camera`.

### O2b Paste the link

- **Web:** the other half of an older hub's «Открыть в приложении» (G2's `appLinks`, before app connect): the page
  copied `https://<hub>/join#t=<token>` and opened `familyhub://open?hub=<hub>&kind=<kind>`. **Who:** anyone linking
  on the same iPhone to a hub without `app_connect`. **Form:** full screen (a step of the onboarding flow; a close button back to where the person was).

| Part | Native | Calls | Copy keys |
|---|---|---|---|
| App icon in its halo | `Halo`, 72 pt | | |
| Title, by `kind` | invite: «Вставьте приглашение»; device: «Вставьте ссылку для входа»; recovery: «Вставьте ссылку восстановления»; none: «Вставьте ссылку» | | `ios.paste.title.invite`, `ios.paste.title.device`, `ios.paste.title.recovery`, `ios.paste.title` |
| Text | the hub page copied the link; paste it here | | `ios.paste.text` |
| Hub address | footnote, monospace: the `hub` of the link | | `ios.link.hub` |
| «Вставить» | the system `PasteButton` (no "allow paste" prompt) → O3 with the pasted text | | (system label) |
| Wrong paste | inline red note: not a `/join` link → `ios.paste.not_link`; a link of another hub than `hub` → `ios.paste.other_hub` | | |

After the link is used, the app clears the clipboard item it pasted (only if the clipboard still holds it). Nothing is
called before the paste: discovery runs in O3.

### O3 Link check

- **Web:** the `checking` and `problem` steps of `Onboarding.tsx`. **Who:** anyone with a link. **Form:** full screen
  (a step of the onboarding flow; a back chevron returns to O1).

1. **Discovery** `GET /.well-known/family-hub` on the link's origin (N "Discovery"; the fields and rules in §8.2): a
   `404` → G4; a level too low → G4, too high → G4b; `native_sessions: false` → G4c; the link's origin must equal
   `gatekeeper.public_url`, else refused (`ios.link.mismatch`).
2. **Token info** `POST /api/auth/token {"token"}` (20 a minute per address):

   | `kind` | Answer | Goes to |
   |---|---|---|
   | `member` | `{"kind", "name", "account_name"}` | O4 |
   | `owner` | `{"kind", "name", "account_name"?, "co_owner"?}` | O4 |
   | `device` | `{"kind": "device", "name", "account_name"}`: `name` is the person the link belongs to | O5 |
   | `recovery` | `{"kind": "recovery", "name", "account_name", "issued_by"}`: `issued_by` is who made the link | O6 |
   | `setup` | (a `/setup` link reaching this call by mistake) | O9 |

| State | Native | Copy keys |
|---|---|---|
| Checking | spinner + text | `onboarding.checking` |
| Not a Family Hub (discovery answers something that is not the document: an HTML page, a redirect, another JSON) | `ContentUnavailableView`, «Закрыть» | `ios.link.not_hub.title`, `ios.link.not_hub.text`, `common.close` |
| Origin mismatch | the same layout | `ios.link.not_hub.title`, `ios.link.mismatch` |
| Hub unreachable | G3 full screen, «Повторить» re-runs O3 | `offline.title`, `offline.text`, `offline.retry` |
| Hub too old / app too old / not allowed | G4, G4b, G4c | `ios.hub.too_old.*`, `ios.app.too_old.*`, `ios.hub.not_allowed.*` |
| Dead link: `404 not_found` (unknown, used, withdrawn, expired, or its rules no longer hold) | `link.slash` glyph in warning colour | `onboarding.invalid`, `onboarding.invalid.join` |
| Rate-limited (`429`) | the same layout, «Повторить» after `Retry-After` | `error.rate_limited` |
| Other error (5xx) | the same layout | `error.generic`, `onboarding.invalid.join` |

The hub's name and address are shown small under every later title of the flow (`ios.link.hub`), so the person sees
where they are joining.

### O4 Join (an invite)

- **Web:** `/join#t=` (`Onboarding.tsx`, route `join`). **Who:** a new member (`member`), the owner of a family the
  superadmin created (`owner`), a co-owner (`owner` with `co_owner: true`) `{coOwners}`. **Form:** full screen, one step
  per screen, progress dots, a back chevron on the name, family and passkey steps; steps slide 24 pt.

| Kind | Steps |
|---|---|
| `member` | welcome «Вас зовут в семью «X»» → name (prefilled from the invite) → passkey → done |
| `owner` | welcome «Семья «X» ждёт вас» → name → family name (prefilled) → passkey → done |
| `owner` + `co_owner` `{coOwners}` | welcome → name → passkey → done |

| Step | Parts | Calls | Copy keys |
|---|---|---|---|
| welcome | `Halo` + app icon; title; text; «Начать» | | `onboarding.welcome.{member,owner,co_owner}.title`, `….text`, `onboarding.start` |
| name | title, text, one field (1–40 characters, `.givenName` content type), «Далее» | | `onboarding.name.title`, `onboarding.name.text`, `onboarding.name.label`, `onboarding.name.placeholder`, `common.next`, `form.required`, `form.maxLength` |
| family | title, text, one field, the preview line under it | | `onboarding.family.title`, `onboarding.family.text`, `onboarding.family.label`, `onboarding.family.placeholder`, `onboarding.family.preview` |
| passkey | the Face ID glyph in its halo, title, text, the passkey button | `POST /api/auth/register/begin {"token", "name", "account_name"?}` → `{"options"}` → the ceremony (O8) → `POST /api/auth/register/finish {"credential", "session_transport": "header"}` → `200 {"person", "account", "session"}` | `onboarding.passkey.title.{faceid,touchid,passkey}`, `ios.onboarding.passkey.text.app`, `onboarding.passkey.button` |
| done | `SuccessCheck` in a green halo, title, text, «Открыть сервисы» → C1 | | `onboarding.done.title`, `onboarding.done.{member,owner,co_owner}`, `onboarding.done.button` |

Passkey step notes (as the web, and N "What a native client must handle"): cancelled → `onboarding.passkey.cancelled`;
already has one (`409 conflict`, or the authenticator finds its key in `excludeCredentials`) →
`onboarding.passkey.exists`; `400 invalid` (the ceremony expired or did not verify) → `onboarding.passkey.failed` in
red, the button starts the ceremony again from `begin`; `404 not_found` → the dead-link state; `429` → wait
`Retry-After`; anything else → its `error.<code>` words in red; unreachable → G3.

After done, the hub is saved and becomes the active one. The name field never takes the focus by itself (the keyboard
would cover the step); the family field does the same.

### O5 Device link (redeeming «Подключить устройство»)

- **Web:** `/join#t=` with kind `device` (G2 adds its texts). **Who:** a person who has an account and opens a device
  link made on another of their devices. **Form:** full screen, steps with dots.

| Step | Parts | Calls | Copy keys |
|---|---|---|---|
| welcome | app icon in its halo; title «Войти как {{name}}» (`name` from token info); text: this iPhone gets a sign-in key for {{name}} in the family {{family}} (`account_name`), the link is single-use; «Начать» | (token info from O3) | `onboarding.welcome.device.title`, `onboarding.welcome.device.text` (G2) |
| passkey | as O4's passkey step; nothing is renamed | `POST /api/auth/register/begin {"token"}` (`excludeCredentials` = the person's passkeys) → the ceremony (O8) → `POST /api/auth/register/finish {"credential", "session_transport": "header"}` → `200 {"person", "account", "session"}` | as O4 |
| done | check, title, text, «Открыть сервисы» | | `onboarding.done.title`, `onboarding.done.device` (G2), `onboarding.done.button` |

States as O3 and O4. `404` at finish: the link was used meanwhile, withdrawn, or the person left the family → the
dead-link state. The new key is named «Family Hub AI» (its AAGUID). On a hub with `app_connect`, O3–O6 are the
hub's own pages in the sheet instead (§3.1).

### O6 Recovery (redeeming «Восстановить доступ»)

- **Web:** `/join#t=` with kind `recovery` (G2 adds its texts). **Who:** a person whose access someone restored (a
  member by their owner; an owner by another owner of the family `{coOwners}` or by the superadmin). **Form:** full
  screen, steps with dots.

| Step | Parts | Calls | Copy keys |
|---|---|---|---|
| welcome | `key.fill` glyph in a warning halo; title «{{issued_by}} восстанавливает доступ {{name}} к семье «X»» (`name`, `issued_by`, `account_name` from token info); the consequences spelled out: every old sign-in key and session of {{name}} is deleted, on every device; the account, the role and the ChatGPT/Claude connections stay; the recovery is written in the family's log; «Продолжить» | (token info from O3) | `onboarding.welcome.recovery.title`, `onboarding.welcome.recovery.text` (G2), `common.next` |
| passkey | as O4's passkey step | `POST /api/auth/register/begin {"token"}` (empty `excludeCredentials`) → the ceremony (O8) → `POST /api/auth/register/finish {"credential", "session_transport": "header"}` → `200 {"person", "account", "session"}`; the hub wipes the old passkeys, sessions and pending links in the same step | as O4 |
| done | check, title, text, «Открыть сервисы» → C1, then O10 | `GET /api/me` (`recovery_notice`) | `onboarding.done.title`, `onboarding.done.recovery` (G2), `onboarding.done.button` |

`404` at begin or finish: the link was used, withdrawn or expired, or the chain no longer allows it (a role changed) →
the dead-link state. On the app-held path, when the app already holds a key for this hub and person (an old one), it
makes a new key and deletes the old one only after the finish succeeded (N "Registration").

### O7 Sign in

- **Web:** `/login?next=` (`LoginPage.tsx`, `SignIn.tsx`). **Who:** a person with the app's key for the hub on this
  iPhone; or, on a hub with `app_connect`, a person whose key is not on this iPhone (from O1a, «Добавить хаб», or the
  signed-out active hub, G5). **Form:** full screen, centred column (360 pt wide on the web).

| Part | Native | Calls | Copy keys |
|---|---|---|---|
| App icon in its halo | `Halo`, 72 pt | | |
| Title | the hub's `name` from discovery, else the app's name | `GET /.well-known/family-hub` | `app.name` |
| Hub address | footnote, monospace | | `ios.link.hub` |
| Subtitle | by the device's biometry | | `login.subtitle.{faceid,touchid,passkey}` |
| «Войти» | the passkey button | `POST /api/auth/login/begin {}` → `{"options"}` (no `allowCredentials`: discoverable) → the ceremony (O8) → `POST /api/auth/login/finish {"credential", "session_transport": "header"}` → `200 {"person", "account", "session"}` → `GET /api/me` | `login.button`, `login.waiting` (while waiting) |
| Footnote | grey; replaced by the state's words | | `login.footnote` |
| «Войти через сайт хаба» | instead of «Войти» and the footnote when the hub offers `app_connect` and this iPhone holds no key for it (`knownHubs`); the subtitle becomes `ios.login.site.text` | the sheet on `/connect-app` (§3.1) → `POST /api/auth/app-connect/token {"code", "verifier"}` → `{"token"}` → `POST /api/auth/token` → `register/begin` → the app's key (no prompt) → `register/finish` (header transport) | `ios.login.site`, `ios.login.site.text` |
| «Другой хаб» | plain button, only when other hubs are saved → S1's list as a dialog | | `ios.login.other_hub` |

| State | Footnote | Copy keys |
|---|---|---|
| cancelled | grey | `login.cancelled` |
| refused (`invalid`, `forbidden`, `not_found`, `no_session`) | red | `login.failed` |
| access ended (`403 access_ended`) | red | `login.ended` |
| rate-limited (`429`) | red; the button off for `Retry-After` (60 s without one) | `error.rate_limited` |
| no key for this hub on this iPhone (the key item is gone; a hub without `app_connect`) | red; no ceremony | `ios.login.no_key` |
| app connect did not finish (the code expired or was used, a foreign callback) | red | `ios.connect.start_again` |
| the hub asks for App Attest and this iPhone can't prove the app is genuine (or the hub refuses the proof) | red | `ios.attest.unsupported.text` |
| Apple's App Attest service failed | red; the button becomes «Повторить» (same code, a new key) | `ios.attest.failed.text` |
| other error | red, its words | `error.<code>` |
| hub unreachable | G3 | |

After sign-in: back to where the person was (the web's `next`), else C1. When `GET /api/me` carries
`recovery_notice`, O10 follows.

### O8 The Face ID step

Every hub signs in with the app's own key (no domain is built into the app, so the Passwords app's passkeys are never
asked for). Discovery refuses (not a hub) a document whose `rp_id` is neither the host of `public_url` nor a parent
domain of it at a label boundary. Only the system's own UI shows; the credential JSON goes to the hub's endpoints with
`"session_transport": "header"` (N "The app authenticator").

| | The app's key |
|---|---|
| Authenticator | a P-256 key per (RP ID, person), made and kept by the app in the iCloud Keychain (synchronizable), acting as a WebAuthn authenticator with "none" attestation, BE = BS = 0, sign count 0, the app's AAGUID (K2, N "The app authenticator") |
| What the person sees | Face ID (device-owner authentication, passcode fallback) before every signature; the reason string is the screen's own text |
| Registration (O4, O5, O6, F5 «Добавить ключ входа») | Face ID, then the app makes the key and answers the registration options itself; it refuses when `excludeCredentials` lists its key ("already connected"). The one exception: the device link app connect made registers without a prompt of its own (§3.1) |
| Login (O7) | Face ID, then the app signs the challenge for this hub's origin only; with keys of several people for one hub it asks which person |
| Step-up (G7) | Face ID, then the app signs if `allowCredentials` lists its key |
| Name in Ключи входа | «Family Hub AI» (the passkey row's `app` field) |
| Leaves this iPhone | stays in the iCloud Keychain when the hub is removed from the app (S3); deleted after «Удалить всё» (F13), after the app's passkey is deleted on the hub (F6), and replaced at a recovery (O6) |

Errors of the ceremony map as the web's `ceremonyError`: the person cancelled → "cancelled"; a key already exists →
"exists"; anything else → "failed".

### O9 Web-only pages

| Page | When the app meets it | What it does |
|---|---|---|
| `/setup#t=` (a setup link) | the scanner reads one; the parser never accepts it (N: "web only; never handled by an app") | O2's note: `ios.link.setup.text`, «Открыть в Safari» (`ios.link.open_safari`) hands the URL to Safari unchanged; afterwards the new superadmin connects the app with a device link (F7 on the web) |
| `/consent?txn=` | never in the app's own navigation: it opens in the person's browser (on a computer) as part of an assistant's connector flow (C4), and the AASA does not claim it | nothing; the page runs in the browser |

### O10 «Доступ восстановлен: кем и когда»

- **Web:** the notice G2 adds after sign-in. **Who:** a person after a recovery. **Form:** alert (an event the person
  did not start on this screen).
- Source: `GET /api/me` answers `"recovery_notice": {"at", "by": {"id", "name"}}` while the person has one (absent
  otherwise).
- Title `recovery.notice.title` «Доступ восстановлен»; text `recovery.notice.text` «{{who}} восстановил(а) ваш доступ
  {{when}}. Старые ключи входа и сеансы удалены.» (`who` = `by.name`, `when` = `at`, formatted); «ОК».
- «ОК» → `DELETE /api/me/recovery-notice` (`204`, also when there is none). Until then every session of the person sees
  it, so it shows once per person, on whichever device comes first; a failed acknowledgement shows it again next time.
- Checked after every sign-in and after O6's done step, over whatever screen is open.

## 4. Сервисы

### C1 Сервисы (tab root)

- **Web:** `/connect` (`ConnectPage.tsx` + the hub's slots in `features/connect/slots.tsx`). **Who:** everyone; a
  member sees the enabled services and the ones they can only leave; the owner sees all the hub offers the family.
  **Form:** tab root, large title, a list of services. **Refresh:** pull, foreground.
- The web's collapsible cards become rows that push C2 (the iOS Settings way); `/connect#<id>` (the web's deep link to
  one card) pushes that service's C2.

| Part | Native | Calls | Copy keys | Who |
|---|---|---|---|---|
| Intro | one line under the large title | | `connect.intro` | everyone |
| Service row | 44 pt module tile (dimmed when off), name, description (one line), status capsule on the right; chevron → C2 | `GET /api/account` (`modules`, `leaving`), `GET /api/account/icons`, `GET /api/account/icons/{id}?v=`, for a personal service `GET /api/account/modules/{id}/setup` | `service.{ok,setup,down,off}` | everyone |
| Why it is unwell | a second line in warning colour under the name | `GET /api/account/modules/{id}/status` (`detail`), only for a service not `ok` | | everyone |
| A service you can only leave (bare card) | dimmed tile, name, footnote, no status; → C2 in its "leaving" form | (from `leaving`) | `connect.leaving.off`, `connect.leaving.hidden` | everyone |

Order: enabled first, then by name (as the web).

| State | Native | Copy keys |
|---|---|---|
| loading | redacted rows (3) | |
| error | `ContentUnavailableView` + «Повторить» | `error.<code>`, `common.retry` |
| empty, member | `square.grid.2x2` | `connect.empty.title`, `connect.empty.member` |
| empty, owner or none offered | | `connect.empty.title`, `connect.empty.text` |
| empty, superadmin | + filled «Установить модуль» → switches to Управление and pushes A5 | `connect.empty.title`, `connect.empty.admin`, `connect.empty.install` |
| offline, unreachable | G2, G3 | |

Status words (glossary): off → «Выключен»; enabled and not configured → «Нужна настройка»; configured and not healthy →
«Не отвечает»; else «Работает». A personal service uses the viewer's own `configured` from its setup GET.

### C2 Service

- **Web:** one card of `/connect`. **Who:** everyone (parts by role below). **Form:** pushed page; header with the 64 pt
  tile, the name (title), the status capsule and the description. **Refresh:** pull.

| Part | Native | Calls | Copy keys | Who, when |
|---|---|---|---|---|
| Why it is unwell | footnote under the header, warning colour | `GET /api/account/modules/{id}/status` | | not `ok` |
| Адрес для подключения | section header + `CopyField` with `mcp_url` | | `connect.address`, `common.copied` | enabled |
| «Подключить в ChatGPT» | tinted button with the ChatGPT tile → C4 | | `connect.chatgpt`, `connect.copied` | enabled |
| «Подключить в Claude» | tinted button with the Claude tile → C4 | | `connect.claude` | enabled |
| Hint | footnote under the buttons | | `connect.hint`; a member and a family service that needs setup: `connect.not_configured.member` | enabled |
| Подключения | section; each row: assistant tile, name (`client_name`, «ChatGPT»/«Claude»), subtitle: the person's name (owner, someone else's), «с {{date}}», «использовался {{time}}»; trailing «Отключить» | `GET /api/account/connections` (filtered by the service) | `connect.connections`, `connect.connections.none`, `connect.connected_on`, `connect.used` | enabled; a member sees their own, the owner everyone's |
| «Отключить» | dialog → `DELETE /api/account/connections/{grant_id}` | | `connect.revoke`, `connect.revoke.confirm`, `connect.revoke.text`, `connect.revoke.other`, `connect.revoke.label` (VoiceOver), `connect.revoked` | own connection, or any as `O` |
| A Site's legacy key | row with subtitle «Старый ChatGPT Site», trailing «Отозвать» (`key.fill`) → dialog → step-up if asked → `DELETE /api/account/connections/{id}` | | `connect.site`, `connect.site.fallback`, `connect.site.revoke`, `connect.site.revoke.confirm`, `connect.site.revoke.text`, `connect.site.revoke.label`, `connect.site.revoked`, `stepup.action.site_revoke` | `O` only |
| Настройка | row, value «Готово» / «Нужна настройка» (warning colour) → C3 | (setup state) | `connect.setup`, `connect.setup.done`, `connect.setup.needed` | `O`, a family service, enabled |
| «Мой {{module}}» | the same row on the viewer's own setup → C3 | `GET /api/account/modules/{id}/setup` | `connect.setup.mine` | everyone, a personal service, enabled |
| «Включён для семьи» | `Toggle`, optimistic; subtitle when off → step-up → `POST /api/account/modules/{id}/enable` or `/disable` | | `connect.enabled`, `connect.enabled.off`, `stepup.action.enable`, `stepup.action.disable` | `O`, not a bare card |
| «Выйти» (leaving) | red centred row → dialog → reads the setup keys, then step-up → `PUT /api/account/modules/{id}/setup` with every key `""` → the account is read again and the page pops | `GET` then `PUT /api/account/modules/{id}/setup` | `setup.signout`, `setup.signout.confirm`, `setup.signout.text.off`, `setup.signout.done`, `stepup.action.signout` | a personal service switched off or hidden while the viewer is still signed in to it |

A bare card's page (the service is no longer listed for the viewer) shows only the header (dimmed tile, name),
`connect.leaving.off` or `connect.leaving.hidden`, and «Выйти». A login to a switched-off service answers `403
module_off` → `error.module_off`.

States: loading (the header from C1's data, the rest redacted), error per section (`ErrorState` compact + «Повторить»),
offline.

### C3 Setup (sheet)

- **Web:** `SetupSheet.tsx`. **Who:** `O` for a family's setup; everyone for their own personal setup. **Form:**
  sheet, title `setup.title`; fields inline; the primary button «Сохранить» (`common.save`) or «Далее» (`common.next`)
  at the bottom. **Refresh:** read fresh each time it opens.

| Part | Native | Calls | Copy keys |
|---|---|---|---|
| Intro | secondary text | | `setup.text` |
| Step line + note | «Шаг n из m» and the manifest's step note, only for a stepped setup | | `setup.step` |
| Problem | a card with a warning glyph above the fields: the manifest's text for the error code (`error_text`, else `setup_errors[code]`, in the app's language), else the hub's own words | | `setup.error.<code>`, `setup.error.generic`, `setup.error.key_expired`, `setup.sealed.bad_key` |
| Fields | the module's fields (labels from its language map; the app's language, falling back as the web's `label()` does): `text` → text field; `secret` → `SecureField` with show toggle; `sealed` → `SecureField` with no AutoFill and no password-manager offer, and the hint; an optional field has the «необязательно» badge; a saved field's placeholder says it is kept | `GET /api/account/modules/{id}/setup` | `common.optional`, `setup.placeholder.set`, `setup.sealed.hint`, `form.required`, `setup.sealed.long` |
| Footer | under the fields | | `setup.footer` |
| Save / Next | step-up → `PUT /api/account/modules/{id}/setup {values}` (only this step's filled fields; a sealed value is sealed on the phone first, K3) | `PUT …/setup` | `common.save`, `common.next`, `setup.saved`, `stepup.action.setup` |
| Finished stepped setup | no form: a done card and the reset | | `setup.done`, `setup.done.person` |
| «Сбросить настройку» / «Выйти» | red centred row → dialog → step-up → `PUT …/setup` with every key `""` | `PUT …/setup` | family: `setup.reset`, `setup.reset.confirm`, `setup.reset.text`, `setup.reset.done`, `stepup.action.reset`; personal: `setup.signout`, `setup.signout.confirm`, `setup.signout.text`, `setup.signout.done`, `stepup.action.signout` |
| «Начать заново» | accent centred row, no confirmation → step-up → `PUT …/setup` with every key `""` | `PUT …/setup` | `setup.start_over`, `stepup.action.start_over` |

Sealed fields (K3): check the answer's `key` (RSA-OAEP-256, RSA 3072, e = 65537), seal with the label of CONTRACT.md
"Sealed fields" (module, account, person, field, key id), send only the sealed form; the plaintext leaves the form's
state as it is sent, whatever the outcome. A bad key → nothing is sent, `setup.sealed.bad_key`, the setup is read
again. `key_expired` in the answer → the setup is read again and the person is asked to send the form once more.

States: loading (two redacted fields), error (compact `ErrorState` + «Повторить»), offline.

### C4 Connect in ChatGPT or Claude

- **Web:** the two `ButtonAnchor`s of a card. **Who:** everyone, an enabled service. **Form:** ChatGPT in the in-app
  browser, Claude in the Claude app (§1.6).
- ChatGPT: copy `mcp_url` (capsule `connect.copied` with «ChatGPT»), then open `https://chatgpt.com/plugins`. Claude:
  copy `mcp_url` (no capsule: the link fills it in), then hand Claude's add-connector link with the service's name and
  address to the system (the Claude app).
- ChatGPT's connector window then reaches the hub's `/consent` inside the same browser (O9), which signs in
  there with a passkey the browser can use (Claude's own app or Safari signs in with the iCloud Keychain's). Open question Q1 (§11): a person whose only key is the app's own has none.
  The recommended answer, if the owner picks it: before the first connection on a hub that is not built in, C2 offers
  «Подготовить браузер» once; it issues a device link (`POST /api/me/device-links`, step-up) and opens its `url` in the
  the system's authentication sheet, where `/join` registers a Passwords passkey for this person (O5's flow, in the web). From then
  on `/consent` signs in with that passkey, in Safari and on the person's Mac.

## 5. Семья

### F1 Семья (tab root)

- **Web:** `/account` (`AccountPage.tsx`). **Who:** everyone (parts by role). **Form:** tab root, large title = the
  family's name. **Refresh:** pull, foreground.

| Section | Row | Native | Calls | Copy keys | Who |
|---|---|---|---|---|---|
| (top) | You | 44 pt avatar, name (headline), subtitle: role, plus «Администратор хаба» | `GET /api/me` | `role.member`, `role.owner`, `role.superadmin` | everyone |
| (top) | Хаб | app-icon tile, the hub's name, address (monospace, one line) → S1 | `GET /.well-known/family-hub` (`name`) | `ios.hub.title` | everyone |
| Люди | a member | 30 pt avatar, «Алиса (вы)» for you, subtitle «Владелец семьи · с {{date}}»; tap → F3 | `GET /api/account` (`members`) | `account.people`, `account.member.you`, `account.member.since`, `role.*` | everyone sees the list; `O` taps someone else |
| Люди | a member's live recovery link | the member's subtitle gains «Ссылка восстановления · истекает {{time}}» (from the row's `recovery`: `{"id", "created_at", "expires_at", "created_by": {"id", "name"}}`, sent to an owner only, `null` without one); withdrawn in F3/F4 | `GET /api/account` (`members[].recovery`) | `recovery.pending` (G2) | `O`, with discovery's `recovery` |
| Люди | an open invite | `envelope.fill` gray tile, the name, subtitle «Приглашение · истекает {{time}}» (and «Совладелец» for a co-owner's `{coOwners}`); tap → dialog «Отозвать» | `GET /api/account` (`invites`) | `account.invite.until`, `invite.role.owner` | everyone sees; `O` revokes |
| Люди | «Пригласить в семью» | accent row with `person.badge.plus` tile → F2 | | `account.invite` | `O` |
| Люди | footer | | | `account.people.footer` (§9.3: G2 changes it now that a tap opens the person) | `O` |
| Вход | Ключи входа | `key.fill` tile, value = count → F5 | `GET /api/me/passkeys` | `account.security`, `passkeys.title` | everyone |
| Вход | Где выполнен вход | `iphone.and.arrow.forward` tile, value = count → F8 | `GET /api/me/sessions` | `sessions.list.title` (G2) | everyone |
| Язык и оформление | Язык | `globe` indigo tile, value = the app's language in its own name → F9 | | `account.appearance`, `language.title` | everyone |
| Язык и оформление | Оформление | `paintpalette.fill` purple tile, value → F10 | | `appearance.title`, `appearance.{dark,light,system}` | everyone |
| (log) | Журнал семьи / Мой журнал | `clock.arrow.circlepath` teal tile → F11 | | `audit.account.title` (`O`), `audit.mine.title` (`M`) | everyone |
| | Выйти | red centred row → `POST /api/auth/logout`, forget the session and the caches → O7 for this hub | `POST /api/auth/logout` | `account.logout` | everyone |
| | Delete my account | own section after «Выйти»: `person.crop.circle.badge.minus` red tile, red title → F14 (sheet); footer (only for `allowed`) | `GET /api/account` (`self_delete`: absent = no row) | `leave.row`, `leave.footer` | everyone, while the hub offers it |
| | Удалить всё | `trash.fill` red tile, red title → F12; footer | | `account.delete`, `account.delete.footer` | `O` |

Revoke an invite: dialog `account.invite.revoke.confirm` / `account.invite.revoke.text` / `account.invite.revoke` →
step-up if asked → `DELETE /api/account/invites/{id}` → capsule `account.invite.revoked`
(`stepup.action.invite_revoke`).

States: loading (redacted rows), error (compact `ErrorState` in the Люди section; the rest still works), offline.

### F2 Invite (sheet)

- **Web:** `InviteSheet.tsx`. **Who:** `O`. **Form:** sheet, title `invite.title`.

| Step | Parts | Calls | Copy keys |
|---|---|---|---|
| name | field «Их имя» (1–40, focus on open), hint; `{coOwners}` and the viewer is `SA`: role picker «Участник / Совладелец» with its hint; «Создать приглашение» | step-up → `POST /api/account/invites {name, role?}` | `invite.name`, `invite.name.hint`, `invite.role`, `invite.role.member`, `invite.role.owner`, `invite.role.owner.hint`, `invite.create`, `stepup.action.invite`, `form.required` |
| link | text «Отправьте ссылку…»; `InviteLink`: QR, the link (`CopyField`), «Отправить» (share sheet with `invite.share_text`), footnote «Ссылка одноразовая и работает до …»; «Готово» | (`{id, url, expires_at}`) | `invite.ready`, `invite.qr` (VoiceOver), `invite.link`, `invite.share`, `invite.share_text`, `invite.footnote`, `common.done` |

An error stays under the name field (as the web without a catalog). After «Готово» the people list is read again.

### F3 Person (sheet)

- **Web:** today, without a permission catalog, a tap on a person opens only the removal action sheet; G2 adds
  «Восстановить доступ» to the person's sheet. The app shows the person's sheet in both cases. **Who:** `O` for anyone
  but themselves; with co-owners, another owner only for `SA`. **Form:** sheet, title = the person's name.

| Part | Native | Calls | Copy keys | When |
|---|---|---|---|---|
| Header | avatar, name, role, «с {{date}}» | (from `GET /api/account`) | `role.*`, `account.member.since` | |
| «Восстановить доступ» | accent row with `key.fill` → F4; with a live link the row's value says «ссылка до {{time}}» | | `recovery.title` (G2) | discovery's `recovery` is on, and the chain allows it (N "Who may recover whom"): `O` (the superadmin included, in their own family) for a member; `O` for another owner of the family `{coOwners}`; never yourself, never the superadmin, never an inactive person. Members carry no superadmin flag, so a refusal arrives as `403 recovery_refused` (F4) |
| «Удалить из семьи» | red row → dialog → step-up → `DELETE /api/account/members/{id}` → capsule; connections are read again | `DELETE /api/account/members/{id}` | `account.member.remove`, `account.member.remove.confirm`, `account.member.remove.text`, `account.member.removed`, `stepup.action.remove_member` | |
| With a catalog only | what they may use, the term, their connections, «Изменить доступ», «Закрыть доступ», «Продлить» | `PATCH /api/account/members/{id}`, `GET /api/account/permissions`, `GET /api/account/connections`, `DELETE /api/account/connections/{id}` | `access.*` | not in Family Hub (§1.5); listed for completeness |

**Assigned to G2:** the web's `MemberSheet` renders only with a permission catalog, which Family Hub does not have, so
G2 gives the no-catalog case a person sheet too (Q2, §11). The app's F3 mirrors what G2 builds.

### F4 «Восстановить доступ» (sheet)

- **Web:** new in G2 (from the person's sheet; and from the superadmin's family sheet for its owners). **Who:** `O`
  for a member or `{coOwners}` another owner (from F3), `SA` for an owner of any family (from A3). **Form:** sheet,
  title `recovery.title`. Only with discovery's `recovery`.

The two routes (N "Recovery links"); both take an empty body:

| From | Issue (session, step-up) | Withdraw (session) |
|---|---|---|
| F3 (the family's people) | `POST /api/account/members/{id}/recovery` | `DELETE /api/account/members/{id}/recovery` |
| A3 (the superadmin, an owner) | `POST /api/admin/owners/{id}/recovery` | `DELETE /api/admin/owners/{id}/recovery` |

| Step | Parts | Calls | Copy keys |
|---|---|---|---|
| pending (a live link exists: the row's `recovery` is not `null`) | «Ссылка создана {{created_by.name}} · истекает {{expires_at}}»; its URL is never shown again; red «Отозвать ссылку» → dialog → the withdraw route → `204` (`404 not_found`: gone already, refresh); tinted «Создать новую» → explain | withdraw route | `recovery.pending`, `recovery.withdraw`, `recovery.withdraw.confirm`, `recovery.withdrawn`, `recovery.new` (G2) |
| explain | a warning card: «{{name}} получит новую ссылку для входа»; the consequences, spelled out: when the link is opened, every old sign-in key and session of {{name}} stops working, on every device, and their pending links go; the account, the role and the ChatGPT/Claude connections stay; the recovery is written in the family's log; {{name}} will see who restored it and when; a new link replaces any older one; filled «Создать ссылку восстановления» | step-up → issue route → `201 {"id", "url", "expires_at", "person": {"id", "name"}}` | `recovery.text`, `recovery.consequences.*`, `recovery.create`, `stepup.action.recovery` (G2) |
| link | `InviteLink` with `url`: QR, the link, «Отправить» (share text), the expiry (`expires_at`, 24 h); footnote: pass it to {{name}} in person, whoever opens it signs in as them; the URL is shown this once; «Готово» | | `recovery.ready`, `recovery.share_text`, `recovery.footnote` (G2), `invite.qr`, `invite.link`, `invite.share`, `common.done` |

Errors (N "What a native client must handle"): `403 recovery_refused` (yourself, a superadmin, an inactive person, a
role the chain does not allow) → `error.recovery_refused` under the button, no retry; `404 not_found` (the person left
the family, or is not an owner on the admin route) → `error.not_found`, the sheet closes and the list is read again;
`403 step_up_required` → G7; others → their words. After any change, `GET /api/account` (or `GET
/api/admin/accounts`) is read again.

### F5 Ключи входа

- **Web:** `/account/passkeys` (`PasskeysPage.tsx`) + G2's «Подключить устройство». **Who:** everyone (their own).
  **Form:** pushed. **Refresh:** pull.

| Part | Native | Calls | Copy keys |
|---|---|---|---|
| A passkey | gray tile: the app's tile when the row's `app` is set (its name, «Family Hub AI»), else `faceid` for a name with iPhone/iPad, `touchid` for Mac, `key.fill`; name; subtitle «Создан {{date}} · использовался {{time}}» or «Создан {{date}}»; → F6 | `GET /api/me/passkeys` (rows `{"id", "name", "created_at", "last_used_at", "app"}`) | `passkeys.meta`, `passkeys.meta_new` |
| Footer | | | `passkeys.footer` |
| «Добавить ключ входа» | tinted button → step-up → `POST /api/me/passkeys/begin` → the ceremony (O8) → `POST /api/me/passkeys/finish {credential}` (step-up again if the window ran out) → capsule | `POST /api/me/passkeys/begin`, `…/finish` | `passkeys.add`, `passkeys.added`, `passkeys.exists`, `stepup.action.passkey_add`, `stepup.failed` |
| «Подключить устройство» | tinted button with `qrcode` → F7 | | `device.link.title` (G2) |
| Ожидают подключения | a section, only while the person has live device links: one row per link, «Ссылка от {{created_at}} · истекает {{expires_at}}»; trailing «Отозвать» (and swipe) → `DELETE /api/me/device-links/{id}` → `204`, the row goes (`404 not_found`: used or expired meanwhile, the list is read again) | `GET /api/me/device-links` (`[{"id", "created_at", "expires_at"}]`), `DELETE /api/me/device-links/{id}` | `device.link.pending`, `device.link.pending.row`, `device.link.withdraw`, `device.link.withdrawn` (G2) |

«Подключить устройство» and Ожидают подключения appear only with discovery's `device_links`. «Выйти на других
устройствах» is not here any more: it lives in F8 (G2 moves it there on the web too).

«Добавить ключ входа» on this iPhone answers `passkeys.exists` (the app holds one key per hub); the web uses it for
other devices.

States: loading (2 redacted rows), error (`ErrorState` + «Повторить»), offline.

### F6 A passkey (sheet)

- **Web:** `PasskeySheet`. **Form:** sheet, title = the passkey's name.

| Part | Native | Calls | Copy keys |
|---|---|---|---|
| Name | text field (40), «Сохранить» in the nav bar, on when changed and not empty | `PATCH /api/me/passkeys/{id} {name}` | `passkeys.name`, `common.save`, `common.saved` |
| «Удалить» | red button, off for the only passkey (with the footnote) → dialog → step-up → `DELETE /api/me/passkeys/{id}` → capsule | `DELETE /api/me/passkeys/{id}` | `common.delete`, `passkeys.last`, `passkeys.remove.confirm`, `passkeys.remove.text`, `passkeys.removed`, `stepup.action.passkey_remove` |

`DELETE /api/me/passkeys/{id}` rotates the session: every other session of the person ends (the app on other iPhones
included), and the answer `200 {"session": {…}}` carries this iPhone's new token, which the app stores at once.

Removing the app's own key (the row whose `app` is set) needs its own words in the dialog: `ios.passkey.remove.app`
(every iPhone of the person loses this sign-in key; this one stays signed in until the session ends; a device link
connects them again). After it, the app deletes its local key for this hub; the next sign-in or step-up shows
`ios.login.no_key`.

### F7 «Подключить устройство» (sheet)

- **Web:** new in G2 (Семья → Ключи входа). **Who:** everyone, for themselves. **Form:** sheet, title
  `device.link.title`.

| Step | Parts | Calls | Copy keys |
|---|---|---|---|
| (opening) | the sheet opens and issues the link at once; the hub always asks for a step-up first | `POST /api/me/device-links` (`403 step_up_required` → G7) → `201 {"id", "url", "expires_at"}` | `stepup.action.device_link` (G2) |
| link | text: open the code with the other device's camera, or send the link to it; the QR (`url`, `https://<hub>/join#t=…`); the link (`CopyField`); «Отправить» (share sheet); the time left until `expires_at` (24 h), counting down («Действует ещё 23 ч 59 мин»); footnote: single-use, adds a sign-in key for {{name}}; the URL is shown this once; «Готово» | | `device.link.text`, `device.link.left`, `device.link.footnote` (G2), `invite.qr`, `invite.link`, `invite.share`, `common.done` |
| expired | the QR dims; «Ссылка истекла»; tinted «Создать новую» → issue again | `POST /api/me/device-links` | `device.link.expired`, `device.link.new` (G2) |
| too many | `409 conflict`: five links are pending already; text and a button back to F5's Ожидают подключения to withdraw one | | `device.link.too_many` (G2) |

Closing the sheet keeps the link: it stays in F5's Ожидают подключения until used, withdrawn or expired. Cancelling
the step-up closes the sheet.

### F8 «Где выполнен вход»

- **Web:** new in G2 (Семья). **Who:** everyone, their own sessions. **Form:** pushed. **Refresh:** pull, foreground.

| Part | Native | Calls | Copy keys |
|---|---|---|---|
| A session | tile by `kind` and `platform`: `iphone`/`ipad` for an app or a phone, `laptopcomputer` for Mac, Windows, Linux, ChromeOS, `globe` without a platform; the title built by the app from `client` and `platform` («Family Hub AI на iPhone», «Chrome на Mac»; without `client`: «Браузер на Mac» / «Приложение на iPhone»; `label` is the English fallback); subtitle «Это устройство» (bold, accent) for `current`, else «активность {{last_seen_at}}» · «с {{created_at}}» | `GET /api/me/sessions` → `[{"id", "kind": "app"\|"browser", "label", "client", "platform", "created_at", "last_seen_at", "expires_at", "current"}]`, current first, then the most recent | `sessions.list.this`, `sessions.list.seen`, `sessions.list.since`, `sessions.list.on`, `sessions.kind.app`, `sessions.kind.browser` (G2) |
| «Выйти» | trailing capsule button on every row but the current one → dialog «Выйти на «{{title}}»?» → step-up (always, for another session) → `204`, the row goes, capsule; `404 not_found`: ended meanwhile, the list is read again | `DELETE /api/me/sessions/{id}` | `sessions.list.signout`, `sessions.list.signout.confirm`, `sessions.list.signout.text`, `sessions.list.signout.done`, `stepup.action.session_revoke` (G2) |
| «Выйти на других устройствах» | red centred row under the list, with the footer → dialog → step-up → `200 {"session": {…}}`: this iPhone's new token, stored at once; every other session ends; the list is read again; capsule | `POST /api/me/sessions/revoke` | `sessions.revoke`, `sessions.footer`, `sessions.confirm`, `sessions.confirm.text`, `sessions.confirm.action`, `sessions.done`, `stepup.action.sessions_revoke` |
| Footer | what a session is, and that a lost phone is cut off here | | `sessions.list.footer` (G2) |

The current session is the app's own; it has no «Выйти» here (F1's «Выйти» ends it: `POST /api/auth/logout`, or
`DELETE /api/me/sessions/{id}` of the current one, both `204`). `last_seen_at` moves at most once a minute. States:
loading (redacted), error (`ErrorState` + «Повторить»), offline. There is no empty state: the current session is
always listed.

### F9 Язык

- **Web:** `/account/language` (`LanguagePage`, ru/en, stored per browser). **Who:** everyone. **Form:** the row in F1
  opens the app's page in iOS Settings, where iOS keeps the per-app language; no page of its own.
- The app speaks the 14 languages; the row's value is the current language in its own name; F1's section footer under
  Язык и оформление: `ios.language.footer`.
- Why not the web's checkmark list: iOS owns the per-app language (Settings › Apps › Family Hub › Language), and an
  in-app list would fight it.

### F10 Оформление

- **Web:** `/account/appearance` (`AppearancePage`). **Who:** everyone. **Form:** pushed, one checkmark list that
  applies at once (the app's colour scheme override), kept on this iPhone.
- Rows: «Тёмное», «Светлое», «Как в системе» (`appearance.dark`, `appearance.light`, `appearance.system`); title
  `appearance.title`.
- Default «Как в системе» (the iOS convention; the web defaults to dark).

### F11 Журнал семьи / Мой журнал (and A13 Журнал хаба)

- **Web:** `/account/audit` and `/admin/audit` (`AuditPage.tsx`). **Who:** F11: `O` the family's log, `M` their own
  entries; A13: `SA`. **Form:** pushed. **Refresh:** pull.

| Part | Native | Calls | Copy keys |
|---|---|---|---|
| Intro (member) | one line under the title | | `audit.mine.intro` |
| Day sections | header «Сегодня», «Вчера» or the date | | `audit.today`, `audit.yesterday` |
| An entry | tile by the action's prefix (`auth.` gray key, `oauth.` green link, `module.` blue blocks, `account.` indigo people, `admin.` orange shield, else gray clock); title = the action's words; subtitle: who · time · target; → entry sheet | `GET /api/account/audit?before=&limit=50` (A13: `GET /api/admin/audit?…`) | `audit.action.<action>` (unknown actions as they are), `audit.system` |
| «Показать ещё» | tinted button at the end while a page came back full (50) | the same call with `before` = the last id | `audit.more` |
| Entry sheet | title = the action's words; Кто, Когда, Цель, IP-адрес, Событие (monospace); Подробности: key/value rows | | `audit.who`, `audit.when`, `audit.target`, `audit.ip`, `audit.action`, `audit.detail` |

Titles: `audit.account.title` (`O`), `audit.mine.title` (`M`), `audit.admin.title` (A13). Empty:
`audit.empty.title` + `audit.empty.account` / `audit.empty.mine` / `audit.empty.admin`. New audit actions of G1 (device
link, recovery, session end) get `audit.action.*` keys from G2.

### F12 Удалить всё

- **Web:** `/account/delete` (`DeletePage.tsx`). **Who:** `O` (a member reaching it gets `error.forbidden`). **Form:**
  pushed.

| Part | Native | Calls | Copy keys |
|---|---|---|---|
| Warning card | red triangle, title «Семья «X» исчезнет полностью», text; for `SA` a warning line with the server command | | `delete.title`, `delete.text`, `delete.superadmin` |
| What goes | section: each enabled service (tile, name, «Все данные семьи в этом сервисе») | `GET /api/account` | `delete.modules`, `delete.module_data` |
| Type the name | text field, placeholder = the family's name, no autocorrection | | `delete.type` |
| «Удалить всё» | destructive filled button, on only when the name matches → step-up → `DELETE /api/account {confirm}` → F13 | `DELETE /api/account` | `delete.button`, `delete.footnote`, `stepup.action.delete_all` |
| A service fails | `502 upstream` naming the module: a card with its words, the button becomes «Повторить» | | `delete.upstream`, `delete.not_deployed`, `common.retry` |

### F14 Delete my account

- **Web:** `LeaveSheet` on `/account` (gatekeeper v0.10). **Who:** everyone, while `GET /api/account` carries `self_delete`
  (the hub's word for the viewer: `allowed`, `last_owner`, `superadmin`; absent means the hub does not offer it: no
  row). **Form:** sheet over F1.

| State | Native | Calls | Copy keys |
|---|---|---|---|
| `allowed` | warning card (what goes: passkeys, sign-ins on every device, ChatGPT and Claude connections; what stays: the family and its data), a field for the person's own name, destructive filled button on only when it matches (trimmed, case sensitive) → step-up (`hub.call(stepUp:)`) → `DELETE /api/me {confirm}` → F13 in its own words | `DELETE /api/me` | `leave.headline`, `leave.text`, `leave.type`, `leave.button`, `delete.footnote`, `stepup.action.leave` |
| `last_owner` | the explanation, «Удалить всё» (an owner) → the sheet closes and F12 is pushed, «Закрыть» | | `leave.last_owner`, `delete.button` |
| `superadmin` | the explanation (the operator manages it on the server), «Закрыть» | | `leave.superadmin` |
| a 409 in answer | `409 last_owner` / `409 superadmin` (they come before any step-up) switch the open sheet to the right explanation; the account is read again | | `error.last_owner`, `error.superadmin` |
| Face ID cancelled | nothing: the sheet and what was typed stay | | |

After `204` the app forgets the hub as after F12 (its session and app key, the snapshot cache, the push registration,
the saved hub); other saved hubs are untouched. In the demo it is a fake deletion on the in-memory hub, then the demo
ends.

### F13 Farewell

- **Web:** `/account/deleted` (`Farewell.tsx`), outside the shell. **Form:** full screen.
- `heart.slash` glyph, `delete.done.title`, `delete.done.text`, tinted «Закрыть» (`common.close`). After F14 the words
  are `leave.done.title` and `leave.done.text`.
- The app forgets every cached answer, removes the hub from its list, and deletes its own key for that hub from the
  iCloud Keychain (it opens nothing any more). «Закрыть» → the next saved hub's O7, else O1.

## 6. The hub's settings (inside Семья)

### S1 Хаб

- **Web:** none (the browser's address bar). **Who:** everyone. **Form:** pushed from F1's top section.

| Section | Row | Native | Calls | Copy keys |
|---|---|---|---|---|
| This hub | Название | value | `GET /.well-known/family-hub` (`name`) | `ios.hub.name` |
| This hub | Адрес | value in monospace (`gatekeeper.public_url`, as saved); context menu Copy | (saved with the hub) | `ios.hub.address`, `common.copy`, `common.copied` |
| This hub | Версия | value («1.5.0»: `version`, shown, never compared) | `GET /.well-known/family-hub` (`version`) | `ios.hub.version` |
| This hub | «Открыть сайт хаба» | accent row → Safari at the hub's address | | `ios.hub.open_web` |
| Хабы на этом iPhone | one row per saved hub: app-icon tile, name, address; a checkmark on the active one; a hub without a session says «Вход не выполнен» | | `ios.hub.hubs`, `ios.hub.signed_out` |
| Хабы на этом iPhone | tap another hub | switch: the tabs, stacks, caches and badges of that hub; its O7 if it has no session | | |
| Хабы на этом iPhone | swipe left → «Убрать» | → S3 | | `ios.hub.remove` |
| Хабы на этом iPhone | «Добавить хаб» | accent row → O1 as a sheet (scan, the typed address, keys found) | | `ios.hub.add` |
| footer | | | | `ios.hub.footer` |

Sign out of the active hub is F1's «Выйти» (one home per function).

### S3 Remove a hub (dialog)

- From S1's swipe. `ios.hub.remove.confirm` (title), `ios.hub.remove.text`, action `ios.hub.remove`.
- It signs out (`POST /api/auth/logout` on that hub, ignoring errors), forgets the session, the caches and the address.
  The app-held key stays in the iCloud Keychain (other iPhones of the person use it); revoking it is F6 on the hub.
- Removing the active hub switches to the next saved one, else O1.

## 7. Управление (the superadmin)

### A1 Управление (tab root)

- **Web:** `/admin` (`AdminPage.tsx` with the gatekeeper's `FamiliesSection` and `KeptModules`). **Who:** `SA`.
  **Form:** tab root, large title `admin.title`. **Refresh:** pull, foreground; alerts every 60 s.

| Section | Row | Native | Calls | Copy keys |
|---|---|---|---|---|
| Семьи | a family | tile `person.2.fill` on a colour hashed from its id; name; subtitle «n человек · n сервисов · с {{date}}» → A3 | `GET /api/admin/accounts` (with recovery on, each row adds `"owners": [{"id", "name", "recovery"}]`: the non-superadmin owners, oldest first) | `admin.families`, `admin.family.people`, `admin.family.services`, `admin.family.since` |
| Семьи | «Создать семью» | accent row with `plus` tile → A2 | | `admin.family.create` |
| Семьи | footer | | | `admin.families.footer` |
| Модули | a module | 44 pt module tile; name; subtitle with a dot: alert words or the state, «v{{version}}», «в n семьях» → A6 | `GET /api/admin/modules`, `GET /api/admin/alerts` | `admin.modules`, `module.state.*`, `admin.module.down`, `admin.module.alerts`, `admin.module.enabled_in` |
| Модули | «Установить модуль» | accent row with `plus` → A5 | | `admin.modules.install` |
| Модули | empty | compact `ContentUnavailableView` with the filled «Установить модуль» | | `admin.modules.empty.title`, `admin.modules.empty.text` |
| Не установлены, данные сохранены | a kept module (only when the list is not empty) | module tile, id in monospace, subtitle with a warning dot «данные n семей сохранены» → A4 | `GET /api/admin/modules/kept` | `admin.kept`, `admin.kept.row`, `admin.kept.footer` |
| Система | Оповещения | `bell.fill` red tile, value: a red dot and the count when any → A11 | `GET /api/admin/alerts` | `admin.system`, `admin.alerts` |
| Система | Разрешённые репозитории | `checklist` green tile, value = count → A12 | `GET /api/admin/allowlist` | `allowlist.title` |
| Система | Журнал хаба | `clock.arrow.circlepath` teal tile → A13 (F11's page, admin scope) | | `audit.admin.title` |

States: per section (a compact `ErrorState` with «Повторить»; redacted rows after 150 ms); offline. A non-superadmin
never sees the tab; a deep link into it → G6.

### A2 Создать семью (sheet)

- **Web:** `CreateFamilySheet`. **Who:** `SA`.

| Step | Parts | Calls | Copy keys |
|---|---|---|---|
| form | «Название семьи» (40, focus on open, placeholder), «Владелец» (40, hint); «Создать и получить ссылку» | step-up → `POST /api/admin/accounts {name, owner_name}` | `admin.family.name`, `onboarding.family.placeholder`, `admin.family.owner`, `admin.family.owner.hint`, `admin.family.create.button`, `stepup.action.family_create`, `form.required` |
| link | text; `InviteLink` (share text); «Готово» | (`{account, invite: {url, expires_at}}`) | `admin.family.created`, `admin.family.share_text`, `invite.*`, `common.done` |

### A3 A family (sheet)

- **Web:** `FamilySheet` + G2's owner recovery. **Who:** `SA`. Title = the family's name.

| Part | Native | Calls | Copy keys | When |
|---|---|---|---|---|
| Facts | Люди [n], Сервисов включено [n], Создана [date] | (from the list) | `admin.family.people.title`, `admin.family.services.title`, `admin.family.created_at` | |
| Privacy line | footnote | | `admin.family.private` | |
| Владельцы | one row per entry of the row's `owners`: avatar, name, and with a live link («Ссылка восстановления · истекает {{time}}», from its `recovery`); accent «Восстановить доступ» → F4 for that owner | `POST` / `DELETE /api/admin/owners/{id}/recovery` (F4) | `recovery.owners`, `recovery.owner`, `recovery.pending` (G2) | discovery's `recovery` on; `owners` not empty (your own family lists only co-owners, since the superadmin is not listed; your own members are recovered from F3) |
| Own family | footnote instead of the delete | | `admin.family.own` | your own family |
| Delete | type the name, then destructive «Удалить семью и все её данные» → step-up → `DELETE /api/admin/accounts/{id} {confirm}` → capsule | `DELETE /api/admin/accounts/{id}` | `admin.family.delete.type`, `admin.family.delete`, `admin.family.deleted`, `stepup.action.family_delete` | not your own family |

### A4 Erase a kept module's data (sheet)

- **Web:** `KeptModules.tsx WipeSheet`. **Who:** `SA`. Title `admin.kept.wipe.title`.
- Text `admin.kept.wipe.text`; field «To erase, type the module's id» (monospace) `admin.kept.wipe.type`; destructive
  filled `admin.kept.wipe.button` (on when the id matches) → step-up → `DELETE /api/admin/modules/{id}?data=wipe
  {confirm}` → a job (A10 inside this sheet) or 204 → capsule `admin.kept.wiped`; plain «Установить снова»
  `admin.kept.install` → A5 with the module prefilled. `stepup.action.wipe`, `job.done.wipe`, `common.done`.

### A5 Установить или обновить модуль

- **Web:** `/admin/deploy?module=` (`DeployPage.tsx`, `JobView.tsx`). **Who:** `SA`. **Form:** pushed; title
  `deploy.title` or `deploy.update.title`; back to Управление, or to the module for an update. Three steps in place,
  each starting at the top.

| Step | Parts | Calls | Copy keys |
|---|---|---|---|
| waiting (an update, while the release is asked) | redacted block | `GET /api/admin/modules`, `GET /api/admin/modules/{id}/release` | |
| source | intro; «Репозиторий» (monospace, placeholder `owner/repo`, no focus on open, no autocapitalisation); «Ветка, тег или коммит» (default `main`, hint); filled «Проверить», off while the repo is empty; the repo is judged on «Проверить» only | | `deploy.intro`, `deploy.repo`, `deploy.repo.invalid`, `deploy.ref`, `deploy.ref.hint`, `deploy.check` |
| planning | spinner, «Читаем манифест…», `repo@ref`, the elapsed time (and the slow note from 10 s); no client timeout | `POST /api/admin/modules/plan {repo, ref}` | `deploy.planning`, `deploy.planning.slow` |
| not allowed | `shield.slash` glyph, title, text with the server command (monospace), tinted «Изменить источник» | | `deploy.not_allowed.title`, `deploy.not_allowed.text`, `deploy.edit` |
| plan | 64 pt tile, name, `id · v1.2.0`, description; an update: «v1.0.0 → v1.1.0» and the commits, or «Уже стоит последняя версия» with a check; Замечания (fatal red, warning orange, code monospace); Что внутри (commit, tools read/change, data, processes, internet access, setup fields); Секреты модуля (secure fields, the manifest's names); the other-id warning; filled «Установить «X»» / «Обновить «X»» (off with a fatal finding, plus `deploy.blocked`; absent when the version runs); plain or tinted «Изменить источник» | (plan), `GET /api/admin/modules/{id}/release` | `deploy.installed`, `deploy.problems`, `deploy.inside`, `deploy.commit`, `deploy.tools`, `deploy.tools.split`, `deploy.storage`, `deploy.storage.volume`, `deploy.storage.db`, `deploy.processes`, `deploy.egress`, `deploy.setup`, `deploy.none`, `deploy.secrets`, `deploy.secrets.new`, `deploy.secrets.update`, `deploy.other_id`, `deploy.install.button`, `deploy.update.button`, `deploy.blocked`, `deploy.edit` |
| deploy | step-up → `POST /api/admin/modules/{id}/deploy {repo, commit, tag?, secrets?}` → the job | | `stepup.action.install`, `stepup.action.update` |
| job | text «Устанавливаем «X»…» / «Обновляем…»; A10's job view; success: filled «Открыть модуль» → A6 (replacing this page) and `deploy.job.next`; failure: filled «Повторить» (back to the plan), plain «Закрыть» → A1 | `GET /api/admin/jobs/{id}` every second until it ends | `deploy.job.installing`, `deploy.job.updating`, `deploy.job.installed`, `deploy.job.updated`, `deploy.job.open`, `deploy.job.next`, `common.retry`, `common.close` |

An update (`?module=`) skips the source step: it plans the latest release tag at once (or the allowed branch of a repo
without tags; the source step at `main` when the deployer cannot tell). Plan errors: `ErrorState` with «Повторить» and
«Изменить источник».

### A6 A module

- **Web:** `/admin/modules/:id` (`ModulePage.tsx`). **Who:** `SA`. **Form:** pushed, inline title = the module's name.
  **Refresh:** pull.

| Section | Row | Native | Calls | Copy keys |
|---|---|---|---|---|
| header | | 64 pt tile, name, state capsule, «Версия {{version}} · с {{date}}» | `GET /api/admin/modules` | `module.state.*`, `module.version`, `module.since` |
| (failed) | crash card | red triangle, title, text, tinted «Запустить» → the start dialog | | `module.failed.title`, `module.failed.text`, `module.start` |
| Не работает в семьях | rows (only with alerts): «Модуль не отвечает ни одной семье» or a family's account id (monospace), «с {{time}}»; footer | `GET /api/admin/alerts` | `module.alerts`, `module.alerts.down`, `alerts.since`, `alerts.footer` |
| Источник | Репозиторий | the repo in monospace; a GitHub repo opens in the in-app browser | | `module.source`, `module.repo` |
| Источник | Папка | only for a module still deployed from a folder | | `module.path` |
| Источник | Коммит, Установлен | short commit (monospace); relative time | | `module.commit`, `module.deployed` |
| Доступ | Кому доступен | `eye.fill` indigo tile, value «Все семьи» / «n семей» → A7 | | `module.access`, `module.visibility`, `module.visibility.all`, `module.visibility.some` |
| Доступ | Включён в семьях | value = count | | `module.enabled_in` |
| Управление | update row | «Обновить: v1.0.0 → v1.1.0» (`arrow.up.circle.fill` blue tile) → A5 for this module, and «Что нового» ↗ (the release page in the in-app browser); or «Установлена последняя версия v1.1.0» (green check, wraps) with a small plain «Проверить снова»; or the plain «Обновить» with a small spinner while asked / when unknown | `GET /api/admin/modules/{id}/release` (`?refresh=1` for «Проверить снова») | `module.manage`, `module.update`, `module.update.to`, `module.update.news`, `module.update.latest`, `module.update.latest_commit`, `module.update.check` |
| Управление | Секреты | `key.fill` orange tile → A8 | | `module.secrets` |
| Управление | Остановить / Запустить | `stop.fill` gray / `play.fill` green tile → dialog → step-up → `POST /api/admin/modules/{id}/stop` or `/start` → A10 | | `module.stop`, `module.start`, `module.{stop,start}.confirm`, `module.{stop,start}.text`, `stepup.action.{stop,start}` |
| Управление | Откатить на прошлую версию | `arrow.counterclockwise` purple tile → dialog → step-up → `POST /api/admin/modules/{id}/rollback` → A10 | | `module.rollback`, `module.rollback.confirm`, `module.rollback.text`, `stepup.action.rollback` |
| (last) | Удалить «X» | `trash.fill` red tile, red title, footer → A9 | | `module.remove`, `module.remove.footer` |

States: loading (redacted header and 4 rows), error (`ErrorState` + «Повторить»), not found (`module.not_found` with a
tinted button back to Управление), offline.

### A7 Кому доступен (sheet)

- **Web:** `VisibilitySheet.tsx`. Title `module.visibility`.
- «Все семьи» toggle with footer `module.visibility.footer`; when off, Семьи: a multiple checkmark list of the families
  (`GET /api/admin/accounts`), `module.visibility.families`; «Сохранить» → step-up → `PUT
  /api/admin/modules/{id}/visibility {all, accounts}` → capsule `common.saved`. `stepup.action.visibility`.

### A8 Секреты (sheet)

- **Web:** `SecretsSheet.tsx`. Title `secrets.title`.
- Text `secrets.text`; one secure monospace field per declared name, placeholder `secrets.keep`; a module that declares
  none: `secrets.none`, rows of name (capitals, digits, `_`) + value, «Добавить ещё» `secrets.add`; name check
  `secrets.name.invalid` (and never `HUB_KEK`, `HUB_DB_URL`); «Сохранить» → step-up → `PUT
  /api/admin/modules/{id}/secrets {values}` (only filled ones) → capsule `secrets.saved`. `secrets.name`,
  `secrets.value`, `stepup.action.secrets`.

### A9 Удалить модуль (sheet)

- **Web:** `RemoveSheet`. Title `module.remove`.
- Text `module.remove.text`; Данные модуля: a single checkmark list with nothing picked: «Оставить данные»
  (`module.remove.keep`, `module.remove.keep.text`) / «Стереть данные» (`module.remove.wipe`,
  `module.remove.wipe.text`); destructive filled `module.remove.button` / `module.remove.button.wipe`, off until a
  choice → step-up → `DELETE /api/admin/modules/{id}?data=keep|wipe` → A10; success → capsule `module.removed`, back
  to A1.
  `module.remove.data`, `stepup.action.remove`.

### A10 A job (sheet, or in place on A4 and A5)

- **Web:** `JobView.tsx` and `JobSheet`. Title `job.title.<kind>` (`deploy`, `remove`, `rollback`, `start`, `stop`).
- Polls `GET /api/admin/jobs/{id}` every second until `succeeded` or `failed`.
- Parts: `job.queued` while queued; the steps as a `StepList` with words `job.step.<name>` (unknown names humanised), a
  step's detail under it, steps never run after a failure marked `job.not_run`; success: the check and
  `job.done.<kind>`; failure: a card `job.failed.step` / `job.failed` with the step's detail; the build log in a
  `DisclosureGroup` «Журнал сборки» (`job.log`), open after a failure, monospace, scrollable; `job.waiting` before the
  first step.
- Closing never stops the job; «Готово» (`common.done`) after success. After the job, the module list is read again.

### A11 Оповещения

- **Web:** `/admin/alerts` (`AlertsPage.tsx`). **Not in DESIGN.md §2.2.** **Who:** `SA`. **Form:** pushed. **Refresh:**
  pull; alerts every 60 s.

| Section | Row | Native | Calls | Copy keys |
|---|---|---|---|---|
| Telegram | Telegram | `paperplane.fill` blue tile, value = the chat id (monospace) or «Не настроено» → the Telegram sheet | `GET /api/admin/alerts/telegram` | `telegram.title`, `alerts.telegram.off`, `alerts.telegram.footer` |
| Telegram | «Отправить пробное сообщение» | accent row, off until a token and a chat are set | `POST /api/admin/alerts/telegram/test` | `alerts.telegram.test`, `alerts.telegram.test.sent` |
| Какие модули проверять | one toggle per installed module (tile, name), and per watched module no longer installed («Не установлен»); optimistic, step-up | `GET /api/admin/modules`, `PUT /api/admin/alerts/telegram {watched}` | `alerts.watched`, `alerts.watched.footer`, `alerts.watched.missing`, `stepup.action.watch`, `stepup.action.unwatch` |
| Не работает сейчас | rows: module tile, name, a red dot, the account id (monospace) or «Модуль не отвечает», «с {{time}}» → A6; footer | `GET /api/admin/alerts` | `alerts.active`, `alerts.down`, `alerts.since`, `alerts.footer` |
| (empty) | compact `ContentUnavailableView` with a green check | | `alerts.empty`, `alerts.empty.text` |

**Telegram sheet** (title `telegram.title`): text `telegram.text`; «Chat ID» (monospace, placeholder
`-1001234567890`) `telegram.chat`; «Токен бота» (secure, monospace; placeholder `secrets.keep` when one is set)
`telegram.token`; «Сохранить» → step-up → `PUT /api/admin/alerts/telegram {chat_id, token?}` → capsule
`telegram.saved`. `stepup.action.telegram`. Errors stay in the sheet.

### A12 Разрешённые репозитории

- **Web:** `/admin/allowlist` (`AllowlistPage.tsx`). **Who:** `SA`. **Form:** pushed, read only.
- One row per pattern: the repo in monospace; subtitle «Ветки:» with each ref as a small monospace chip, or «Только
  ветка по умолчанию»; a wildcard repo adds the warning line. Footer: the server command (monospace, wraps).
- Calls: `GET /api/admin/allowlist`. Keys: `allowlist.title`, `allowlist.refs`, `allowlist.default_ref`,
  `allowlist.wildcard`, `allowlist.footer.refs`, `allowlist.empty`.

### A13 Журнал хаба

F11's page with the admin scope: `GET /api/admin/audit`, title `audit.admin.title`, empty `audit.empty.admin`.

## 8. Global states

| ID | State | When | Where it shows | What it offers | Copy keys |
|---|---|---|---|---|---|
| G1 | Loading | a screen's first read | redacted rows after 150 ms; nothing before | | |
| G2 | Device offline | the system reports no network | a banner under the nav bar on every tab; the content dims and stops taking taps; onboarding and O7 show it full screen | waits; retries the moment the network is back | `ios.offline.device.title`, `ios.offline.device.text` |
| G3 | Hub unreachable | the network is there but the hub does not answer (network error, or a proxy's HTML 502–504/52x/530) | the same banner (or full screen before anything is cached: O3, O7, the first launch) | «Повторить»; retries at 2, 5, 10 s, then every 30 s, at once on a network change and when the app comes back to the foreground; when back, everything on screen is read again | `offline.title`, `offline.text`, `offline.retry` |
| G4 | Hub too old | §8.2: discovery answers `404`, or `api_level` or `gatekeeper.native_level` is below the app's minimum | full screen for that hub (O3 for a new link; instead of the tabs for a saved hub) | the hub's address and `version`; «Повторить»; «Другой хаб» when others are saved | `ios.hub.too_old.title`, `ios.hub.too_old.text`, `offline.retry`, `ios.login.other_hub` |
| G4b | App too old | §8.2: `api_level` or `gatekeeper.native_level` is above the highest level this app knows | the same place | «Открыть App Store»; «Другой хаб» | `ios.app.too_old.title`, `ios.app.too_old.text`, `ios.app.update` |
| G4c | App not allowed here | §8.2: `gatekeeper.native_sessions` is `false` (the operator has not switched native sessions on) | the same place | the hub's website in Safari; «Другой хаб» | `ios.hub.not_allowed.title`, `ios.hub.not_allowed.text`, `ios.hub.open_web` |
| G5 | Signed out | no session for the active hub: after «Выйти», after the session's 12 h idle or 7 days, after the person's sessions were ended elsewhere, or `401 no_session` from any call | with a session before: the sign-in ceremony starts at once (one system prompt: the passkey sheet or Face ID), then the failed request runs once more; cancelled or failed → O7 for that hub, full screen over the tabs, with the capsule «Сеанс истёк — войдите снова». Without a session: O7 | sign in; then back to the same screen (the web's `next`) | `session.expired`, `error.no_session`, O7's keys |
| G6 | No access | a superadmin-only screen reached by someone else (a lost role while it is open); a family-owner screen reached by a member (F12); `403 forbidden` on a screen's first read | the screen's place: `ContentUnavailableView` | «На главную» → C1 | `noaccess.title`, `noaccess.text`, `error.forbidden`, `common.home` |
| G6b | Access ended | `403 access_ended` (only with a permission catalog) | O7's footnote | ask the owner | `login.ended`, `error.access_ended` |
| G7 | Step-up | `403 step_up_required` | the system prompt (§1.4) | the action runs once more; cancel drops it | `stepup.text`, `stepup.action.*`, `stepup.failed`, `error.step_up_required` |
| G8 | Not found | the destination is gone (a module, a service, a person removed while its page was open) | `ContentUnavailableView` | «На главную» | `notfound.title`, `common.home` |
| G9 | Errors | any other API error | §8.1 | | `error.<code>`; title `error.title` |

Order when several apply: G2 → G3 → G4/G4b/G4c → G5 → the screen's own states.

### 8.1 Errors (N "What a native client must handle")

| Code | Status | The app does | Where | Copy keys |
|---|---|---|---|---|
| `no_session` | 401 | G5: sign in again (one system prompt), then repeat the request once | everywhere | `session.expired` |
| `step_up_required` | 403 | G7: `stepup/begin`, the prompt, `stepup/finish`, then repeat the request once | every step-up write | `stepup.*` |
| `forbidden` | 403 | stop; on a first read G6, on an action an alert. (A missing CSRF header also answers it: a client bug, logged) | everywhere | `error.forbidden` |
| `access_ended` | 403 | at sign-in: the term has ended; ask the owner | O7 | `login.ended` |
| `recovery_refused` | 403 | explain under the button; no retry | F4 | `error.recovery_refused` (G2) |
| `module_off` | 403 | a sign-in to a switched-off service | C2 | `error.module_off` |
| `not_found` | 404 | for a one-time link: the dead-link state, «this link is not valid any more»; for a device or recovery link withdrawn meanwhile, a session ended meanwhile: refresh the list; otherwise refresh the screen, G8 if the thing is gone | O3–O6, F4, F5, F8, A3, A6 | `onboarding.invalid`, `onboarding.invalid.join`, `error.not_found` |
| `conflict` | 409 | the hub's message says what: a passkey already registered (`onboarding.passkey.exists`, `passkeys.exists`), the last passkey, five device links pending (`device.link.too_many`) | O4–O6, F5, F6, F7 | `error.conflict` and those |
| `invalid` | 400 | for a ceremony: start it again from `begin`; otherwise the message names the field | O4–O7, F5, forms | `onboarding.passkey.failed`, `login.failed`, `error.invalid` |
| `rate_limited` | 429 | wait `Retry-After` seconds (the button stays off, 60 s without the header) | O3, O7, step-ups, ceremonies | `error.rate_limited` |
| `last_owner` | 409 | `DELETE /api/me` by the family's last active owner: the sheet explains and offers «Удалить всё» | F14 | `error.last_owner`, `leave.last_owner` |
| `superadmin` | 409 | `DELETE /api/me` by the hub's superadmin: the sheet explains | F14 | `error.superadmin`, `leave.superadmin` |
| `upstream` | 502 | a module failed; the body may name `module` and `reason` (F12's `delete.upstream`, `delete.not_deployed`) | C2, C3, F12, A5–A10 | `error.upstream` |
| `internal` | 500 | "something went wrong" | everywhere | `error.internal` |
| not JSON, or no answer | any | the hub is unreachable (a proxy's error page counts): G3 | everywhere | `offline.*` |

### 8.2 Discovery and the level rules

`GET /.well-known/family-hub` (no session, `GET` only, `Cache-Control: no-store`), read in O3 for every new link, in O7,
and when a saved hub becomes active or the app comes to the foreground after a while:

```json
{"name": "Family Hub", "version": "1.5.0", "api_level": 1,
 "gatekeeper": {"native_level": 1, "public_url": "https://hub.example.org", "rp_id": "hub.example.org",
   "csrf_header": "X-Family-Hub", "session_scheme": "Session", "native_sessions": true, "device_links": true,
   "recovery": true},
 "app": {"scheme": "familyhub", "app_store_url": "https://apps.apple.com/app/id0000000000"}}
```

| Field | The app uses it for |
|---|---|
| `name` | O7's title, S1, F1's Хаб row |
| `version` | S1, G4's text; shown, never compared |
| `api_level`, `gatekeeper.native_level` | the level rules below; the app has a minimum and a maximum for each (`1` and `1` in the first release) |
| `gatekeeper.public_url` | the origin: a link's origin must equal it (O3); the app authenticator's `clientDataJSON` origin; the saved address |
| `gatekeeper.rp_id` | the WebAuthn RP ID: must be the `public_url` host or a parent domain of it (else not a hub); the app's key is made and used for it (O8) |
| `gatekeeper.csrf_header` | the header sent with `1` on every write |
| `gatekeeper.session_scheme` | `Session` in `Authorization` |
| `gatekeeper.native_sessions` | `false` → G4c |
| `gatekeeper.device_links`, `gatekeeper.recovery` | show or hide those features (§1.5) |
| `app` | not used by the app (it is for the web's «Открыть в приложении») |

Rules, in order: `404` → G4 "too old" (a hub from before v0.5.0); any other answer that is not this document (an HTML
page, a redirect, another JSON) → `ios.link.not_hub`; a level below the app's minimum → G4; a level above the app's
maximum → G4b; `native_sessions: false` → G4c; the link's origin is not `public_url` → refused (`ios.link.mismatch`).

## 9. Copy

### 9.1 New native-only keys (`ios.*`)

The app's own words, where it has no web text to reuse. EN and RU are filled by the A packages; the other 12 languages
come in L2.

| Key | EN | RU |
|---|---|---|
| `ios.welcome.text` | Open the invite link someone sent you, or scan the QR code on your hub's page. | Откройте ссылку-приглашение, которую вам прислали, или отсканируйте QR-код на странице вашего хаба. |
| `ios.welcome.signin` | I already have an account | У меня уже есть вход |
| `ios.welcome.found` | Your hubs | Ваши хабы |
| `ios.welcome.footnote` | Got a link in a message? Just tap it. | Ссылку прислали в сообщении? Просто нажмите на неё. |
| `ios.address.title` | Your hub's address | Адрес хаба |
| `ios.address.text` | The address you open your hub at in a browser. | Адрес, по которому вы открываете хаб в браузере. |
| `ios.address.field` | Hub address | Адрес хаба |
| `ios.address.continue` | Continue | Продолжить |
| `ios.address.refused` | That doesn't look like a hub address. Type it the way you open it in a browser, for example family.example.com. | Это не похоже на адрес хаба. Введите его так, как открываете в браузере, например family.example.com. |
| `ios.login.site` | Sign in through the hub's website | Войти через сайт хаба |
| `ios.login.site.text` | The hub's website opens here. Sign in there with your passkey and confirm, and this iPhone gets its own key for the hub. | Здесь откроется сайт хаба. Войдите там своим ключом входа и подтвердите подключение, и этот iPhone получит собственный ключ для хаба. |
| `ios.connect.failed.title` | Not connected | Не подключено |
| `ios.connect.start_again` | The connection didn't finish in time. Start again. | Подключение не завершилось вовремя. Начните заново. |
| `ios.scan.title` | Scan QR Code | Сканировать QR |
| `ios.scan.hint` | Point the camera at the QR code on the hub's page. | Наведите камеру на QR-код на странице хаба. |
| `ios.scan.not_hub` | This QR code isn't a Family Hub link. | Этот QR-код — не ссылка Family Hub. |
| `ios.scan.camera_denied.title` | No access to the camera | Нет доступа к камере |
| `ios.scan.camera_denied.text` | Allow the camera in Settings to scan the code. Or just tap the link if someone sent it to you. | Разрешите доступ к камере в Настройках, чтобы сканировать код. Или просто нажмите на ссылку, если вам её прислали. |
| `ios.scan.open_settings` | Open Settings | Открыть Настройки |
| `ios.permission.camera` | The camera reads the QR code of an invite or a device link. | Камера читает QR-код приглашения или ссылки для входа. |
| `ios.permission.faceid` | Face ID confirms it's you before the app signs you in to your hub. | Face ID подтверждает, что это вы, прежде чем приложение войдёт в хаб. |
| `ios.link.hub` | Hub {{hub}} | Хаб {{hub}} |
| `ios.link.not_hub.title` | This isn't a Family Hub | Это не Family Hub |
| `ios.link.not_hub.text` | The link leads to {{address}}, which doesn't answer as a Family Hub. | Ссылка ведёт на {{address}}, но там нет Family Hub. |
| `ios.link.mismatch` | The link's address doesn't match the hub it leads to, so the app won't open it. | Адрес ссылки не совпадает с адресом хаба, поэтому приложение её не откроет. |
| `ios.paste.title` | Paste the Link | Вставьте ссылку |
| `ios.paste.title.invite` | Paste the Invite | Вставьте приглашение |
| `ios.paste.title.device` | Paste the Sign-In Link | Вставьте ссылку для входа |
| `ios.paste.title.recovery` | Paste the Recovery Link | Вставьте ссылку восстановления |
| `ios.paste.text` | The hub's page copied the link for you. Tap Paste. | Страница хаба уже скопировала ссылку. Нажмите «Вставить». |
| `ios.paste.not_link` | That isn't a Family Hub link. Copy the link on the hub's page again. | Это не ссылка Family Hub. Скопируйте ссылку на странице хаба ещё раз. |
| `ios.paste.other_hub` | That link is for another hub, {{hub}}. | Эта ссылка от другого хаба: {{hub}}. |
| `ios.link.setup.title` | Set up the hub in Safari | Настройте хаб в Safari |
| `ios.link.setup.text` | A new hub's first run happens on its website. When you're done, connect this iPhone under Family → Passkeys. | Первый запуск нового хаба проходит на его сайте. Потом подключите этот iPhone: Семья → Ключи входа. |
| `ios.link.open_safari` | Open in Safari | Открыть в Safari |
| `ios.link.replace.title` | You're signed in to {{hub}} as {{name}} | Вы вошли в {{hub}} как {{name}} |
| `ios.link.replace.text` | Continue with this link? You'll be signed out of this hub on this iPhone first. | Продолжить с этой ссылкой? Сначала вы выйдете из этого хаба на этом iPhone. |
| `ios.link.replace.action` | Continue | Продолжить |
| `ios.link.same_person` | This iPhone is already connected as {{name}}. | Этот iPhone уже подключён как {{name}}. |
| `ios.onboarding.passkey.text.app` | There's no password. The key is kept by this app in your iCloud Keychain, so it's on every iPhone with your Apple ID. | Пароля нет. Ключ хранит это приложение в связке ключей iCloud — он будет на всех ваших iPhone с этим Apple ID. |
| `ios.login.no_key` | This iPhone has no key for this hub. On the hub's website open Family → Passkeys → Connect a device, and scan the code. | На этом iPhone нет ключа для этого хаба. На сайте хаба откройте Семья → Ключи входа → Подключить устройство и отсканируйте код. |
| `ios.login.other_hub` | Another hub | Другой хаб |
| `ios.hub.title` | Hub | Хаб |
| `ios.hub.name` | Name | Название |
| `ios.hub.address` | Address | Адрес |
| `ios.hub.version` | Version | Версия |
| `ios.hub.open_web` | Open the hub's website | Открыть сайт хаба |
| `ios.hub.hubs` | Hubs on this iPhone | Хабы на этом iPhone |
| `ios.hub.signed_out` | Not signed in | Вход не выполнен |
| `ios.hub.add` | Add a hub | Добавить хаб |
| `ios.hub.footer` | A hub's address comes with the link you joined by. | Адрес хаба приходит вместе со ссылкой, по которой вы вошли. |
| `ios.hub.remove` | Remove | Убрать |
| `ios.hub.remove.confirm` | Remove {{hub}} from this iPhone? | Убрать {{hub}} с этого iPhone? |
| `ios.hub.remove.text` | You'll be signed out of it here. Your account on the hub stays; a device link brings it back. | Вы выйдете из него на этом iPhone. Ваш аккаунт в хабе останется; вернуть его поможет ссылка для входа. |
| `ios.hub.too_old.title` | The hub needs an update | Хаб нужно обновить |
| `ios.hub.too_old.text` | {{hub}} runs Family Hub {{version}}. This app needs a newer one: ask the hub's administrator to update it. | На {{hub}} стоит Family Hub {{version}}. Приложению нужна версия новее: попросите администратора хаба обновить его. |
| `ios.app.too_old.title` | Update the app | Обновите приложение |
| `ios.app.too_old.text` | This hub is newer than the app. Update Family Hub in the App Store. | Хаб новее приложения. Обновите Family Hub в App Store. |
| `ios.app.update` | Open the App Store | Открыть App Store |
| `ios.hub.not_allowed.title` | This hub doesn't allow the app | Этот хаб не принимает приложение |
| `ios.hub.not_allowed.text` | Its administrator hasn't switched on sign-in from apps. Use the hub's website, or ask them to switch it on. | Администратор не включил вход из приложений. Пользуйтесь сайтом хаба или попросите его включить вход. |
| `ios.passkey.remove.app` | Every iPhone of yours loses this key. This one stays signed in until the session ends; a device link connects them again. | Этот ключ пропадёт на всех ваших iPhone. Здесь вход сохранится до конца сеанса; снова подключить их поможет ссылка для входа. |
| `ios.offline.device.title` | No internet connection | Нет подключения к интернету |
| `ios.offline.device.text` | Connect to Wi-Fi or mobile data. The app reconnects by itself. | Подключитесь к Wi-Fi или мобильной сети. Приложение переподключится само. |
| `ios.language.footer` | The app's language is chosen in the iPhone's Settings. | Язык приложения выбирается в Настройках iPhone. |

### 9.2 Keys of the new features (proposed for G2; G2's names and wording win)

These texts are the same on the web and in the app, so they belong to the gatekeeper's UI package (en and ru in G2).

| Key | RU (meaning) |
|---|---|
| `sessions.list.title` | Где выполнен вход |
| `sessions.list.this` | Это устройство |
| `sessions.list.seen` | активность {{time}} |
| `sessions.list.since` | с {{date}} |
| `sessions.kind.app`, `sessions.kind.browser` | Приложение · Браузер |
| `sessions.list.signout` | Выйти |
| `sessions.list.signout.confirm` | Выйти на «{{label}}»? |
| `sessions.list.signout.text` | Там понадобится снова войти ключом входа. |
| `sessions.list.signout.done` | Вход на «{{label}}» завершён |
| `sessions.list.footer` | Потерялся телефон или входили на чужом компьютере — выйдите там. |
| `device.link.title` | Подключить устройство |
| `device.link.text` | Отсканируйте код камерой другого устройства или откройте там ссылку. |
| `device.link.left` | Действует ещё {{time}} |
| `device.link.footnote` | Ссылка одноразовая: она добавит ключ входа для {{name}}. |
| `device.link.expired` · `device.link.new` | Ссылка истекла · Создать новую |
| `recovery.title` | Восстановить доступ |
| `recovery.owner` | Восстановить доступ владельцу |
| `recovery.text`, `recovery.consequences.*` | {{name}} получит новую ссылку для входа. Когда её откроют: все старые ключи входа и сеансы {{name}} перестанут работать; аккаунт, роль и подключения ChatGPT и Claude останутся; восстановление попадёт в журнал; {{name}} увидит, кто и когда восстановил доступ. |
| `recovery.create` | Создать ссылку восстановления |
| `recovery.ready`, `recovery.share_text`, `recovery.footnote` | Передайте ссылку {{name}} лично: кто её откроет, тот войдёт как {{name}}. |
| `recovery.notice.title`, `recovery.notice.text` | Доступ восстановлен · {{who}} восстановил(а) ваш доступ {{when}}. Старые ключи входа и сеансы удалены. |
| `onboarding.welcome.device.title` / `.text` | Войти как {{name}} · Этот iPhone получит ключ входа в семью {{family}}. Ссылка одноразовая. |
| `onboarding.welcome.recovery.title` / `.text` | Восстановление доступа к семье {{family}} · the consequences, as `recovery.text` |
| `onboarding.done.device`, `onboarding.done.recovery` | Готово: это устройство подключено · Доступ восстановлен |
| `stepup.action.device_link`, `stepup.action.recovery`, `stepup.action.session_revoke` | подключить устройство · восстановить доступ {{name}} · завершить вход на другом устройстве |
| `sessions.list.on` | {{client}} на {{platform}} (and the "Браузер/Приложение на {{platform}}" forms) |
| `device.link.pending`, `device.link.pending.row` | Ожидают подключения · Ссылка от {{date}} · истекает {{time}} |
| `device.link.withdraw`, `device.link.withdrawn` | Отозвать · Ссылка отозвана |
| `device.link.too_many` | Уже есть пять неиспользованных ссылок. Отзовите одну из них. |
| `recovery.pending` | Ссылка восстановления · истекает {{time}} (with «создал(а) {{name}}» in F4) |
| `recovery.withdraw`, `recovery.withdraw.confirm`, `recovery.withdrawn`, `recovery.new` | Отозвать ссылку · Отозвать ссылку восстановления для {{name}}? · Ссылка отозвана · Создать новую |
| `recovery.owners` | Владельцы (A3's section) |
| `error.recovery_refused` | Восстановить доступ этому человеку нельзя: себе, администратору хаба и тому, чей доступ закрыт, — нельзя никогда, а владельцу — только администратору хаба или другому владельцу. |
| `audit.action.*` of v0.5.0 | `auth.device-link.create`, `auth.device-link.revoke`, `auth.device`, `auth.session.revoke`, `account.recovery.create`, `account.recovery.revoke`, `auth.recover`, `admin.issue-link` |

### 9.3 Web keys whose meaning shifts

- `account.people.footer` («Нажмите на человека или приглашение, чтобы удалить его.») stops being true once a tap opens
  the person's sheet (F3). G2 rewords it for the web; the app uses G2's text.
- `language.footer` («Только в этом браузере.») is not used: the app uses `ios.language.footer`.
- `login.footnote` and `stepup.text` name "Face ID or Touch ID" — true on an iPhone too; kept as they are.
- `onboarding.passkey.text` (the passkey in the iCloud Keychain) is not used: the app's key has
  `ios.onboarding.passkey.text.app`.

## 10. Coverage

### 10.1 Routes

Every route of `DESIGN.md` §2.2 and every route the web's router has (`gatekeeperRoutes` in the gatekeeper's
`ui/src/app/routes.tsx` plus the hub's `App.tsx`).

| Route | In §2.2 | In the router | Who | Native | Section |
|---|---|---|---|---|---|
| `/login?next=` | yes | yes | anyone | O7 (full screen); `next` = return to the same screen | §3 O7, G5 |
| `/setup#t=` | yes | yes | the first superadmin | **web only**: Safari | §3 O9 |
| `/join#t=` | yes | yes | invitees (member, owner, co-owner); device and recovery links (G2: the same path for every one-time link) | O3 → the hub's page in the sheet (app connect) or O4 / O5 / O6, reached by the QR scanner or a paste (O2b, O1a) | §3 |
| `/consent?txn=` | yes | yes | anyone connecting an assistant | **web only**: runs in the assistant's own browser page (C4) | §3 O9, §4 C4 |
| `/` | yes | yes (→ `/connect`) | everyone | C1 | §4 |
| `/connect` | yes | yes | everyone | C1 | §4 C1 |
| `/connect#<id>` (a hash, not a route) | no | yes (opens one card) | everyone | C2 of that service | §4 C1 |
| `/account` | yes | yes | everyone | F1 | §5 F1 |
| `/account/passkeys` | yes | yes | everyone | F5 | §5 F5 |
| `/account/language` | yes | yes | everyone | F9 (iOS Settings) | §5 F9 |
| `/account/appearance` | yes | yes | everyone | F10 | §5 F10 |
| `/account/audit` | yes | yes | everyone | F11 | §5 F11 |
| `/account/delete` | yes | yes | `O` | F12 | §5 F12 |
| `/account/deleted` | yes | yes | `O` after deleting | F13 | §5 F13 |
| `/admin` | yes | yes | `SA` | A1 | §7 A1 |
| `/admin/deploy?module=` | yes | yes | `SA` | A5 | §7 A5 |
| `/admin/modules/:id` | yes | yes | `SA` | A6 | §7 A6 |
| `/admin/allowlist` | yes | yes | `SA` | A12 | §7 A12 |
| `/admin/audit` | yes | yes | `SA` | A13 | §7 A13 |
| `/admin/alerts` | **no** | yes | `SA` | A11 | §7 A11 |
| `*` (unknown) | no (`DESIGN.md` §8.8 "Not found") | yes (`NotFoundPage`) | everyone | G8 | §8 |

The families "page" is not a route: it is the Семьи section of `/admin` with two sheets (A1, A2, A3).

### 10.2 Web features

| Feature (web) | Where on the web | Native | Section |
|---|---|---|---|
| Sign in with a passkey; cancelled, refused, ended, rate-limited states | `/login` | O7 + O8 | §3 |
| Invite: member, owner, co-owner; steps, names, passkey, done; dead link | `/join` | O3, O4 | §3 |
| First run | `/setup` | web only | §3 O9 |
| Consent, consent step-up, phishing signals | `/consent` | web only | §3 O9 |
| Services list, status words, why unwell, empty states, install CTA | `/connect` | C1 | §4 |
| Address copy, Connect in ChatGPT / Claude | `/connect` card | C2, C4 | §4 |
| Connections, revoke; Site legacy keys | `/connect` card | C2 | §4 |
| Family setup, personal setup («Мой X»), steps, sealed fields, reset, start over | `/connect` setup sheet | C3 | §4 |
| Service on/off switch (optimistic, step-up) | `/connect` card | C2 | §4 |
| Leaving a personal service (owner's card, bare card), `module_off` | `/connect` | C1, C2 | §4 |
| Module icons (`icon.png`, fallback tile) | everywhere | §1.1 `ModuleTile` | §1 |
| You, people, invites, invite sheet with QR/share, revoke invite, remove member | `/account` | F1, F2, F3 | §5 |
| Co-owner invites `{coOwners}` | `/account` invite sheet | F2 | §5 |
| Permission catalog: access, term, extend, end (`MemberSheet`) | `/account` | F3 (not in Family Hub) | §5, §1.5 |
| Passkeys: list, rename, remove, add; sign out other devices | `/account/passkeys` | F5, F6; sign out other devices: F8 | §5 |
| Language | `/account/language` | F9 | §5 |
| Appearance | `/account/appearance` | F10 | §5 |
| Family log / my log, entry detail, paging | `/account/audit` | F11 | §5 |
| Sign out | `/account` | F1 «Выйти» | §5 |
| Delete everything, upstream failures, farewell | `/account/delete`, `/account/deleted` | F12, F13 | §5 |
| Families: list, create (owner invite), delete | `/admin` | A1, A2, A3 | §7 |
| Modules list with state, alerts, version, enabled-in | `/admin` | A1 | §7 |
| Kept modules (data kept), erase, install again | `/admin` | A1, A4 | §7 |
| Install / update: source, plan, findings, inside, secrets, job, release check | `/admin/deploy` | A5, A10 | §7 |
| Module: source, access/visibility, update row, secrets, stop/start, rollback, remove, jobs, alerts | `/admin/modules/:id` | A6–A10 | §7 |
| Alerts: Telegram settings, test, watched modules, active alerts | `/admin/alerts` | A11 | §7 |
| Allowlist | `/admin/allowlist` | A12 | §7 |
| Hub log | `/admin/audit` | A13 | §7 |
| Tab badges (red dots) | shell | §1.2 | §1 |
| Offline banner, retries | shell | G2, G3 | §8 |
| Session expired → sign in with toast | shell | G5 | §8 |
| Step-up sheet | shell | G7 (§1.4) | §8 |
| No access, not found | shell | G6, G8 | §8 |
| **New:** «Подключить устройство» | (G2) | F7, O5 | §5, §3 |
| **New:** «Где выполнен вход» | (G2) | F8 | §5 |
| **New:** «Восстановить доступ», the notice | (G2) | F3, F4, A3, O6, O10 | §5, §3, §7 |
| **New, app only:** link-first onboarding, QR scanner, pasting a copied link, the hub switcher, hub info, discovery states | — | O1–O3 (O2b), S1, S3, G4–G4c | §3, §6, §8 |

**Left to the web on purpose:** `/setup` and `/consent`. Nothing else.

### 10.3 API calls

Every call the web makes, and the native screens that make it.

| Call | Screens |
|---|---|
| `POST /api/auth/token` | O3 |
| `POST /api/auth/register/begin`, `…/finish` (`"session_transport": "header"`) | O4, O5, O6 |
| `POST /api/auth/login/begin`, `…/finish` | O7 |
| `POST /api/auth/stepup/begin`, `…/finish` | G7 (every step-up) |
| `POST /api/auth/logout` | F1 «Выйти», S3 |
| `GET /api/me` | everywhere (who, role, superadmin, family) |
| `GET /api/me/passkeys` | F1 (count), F5 |
| `POST /api/me/passkeys/begin`, `…/finish` | F5 |
| `PATCH /api/me/passkeys/{id}` | F6 |
| `DELETE /api/me/passkeys/{id}` | F6 |
| `POST /api/me/sessions/revoke` (answers a new token) | F8 |
| `GET /api/account` | C1, C2, F1, F3, F12, badges |
| `DELETE /api/account` | F12 |
| `DELETE /api/me` | F14 |
| `POST /api/account/invites` | F2 |
| `DELETE /api/account/invites/{id}` | F1 |
| `DELETE /api/account/members/{id}` | F3 |
| `PATCH /api/account/members/{id}`, `GET /api/account/permissions` | F3 with a catalog only (not in Family Hub) |
| `GET /api/account/connections` | C2 |
| `DELETE /api/account/connections/{id}` | C2 |
| `GET /api/account/audit` | F11 |
| `POST /api/account/modules/{id}/enable`, `…/disable` | C2 |
| `GET /api/account/modules/{id}/setup` | C1, C2, C3 |
| `PUT /api/account/modules/{id}/setup` | C2 («Выйти»), C3 |
| `GET /api/account/modules/{id}/status` | C1, C2 |
| `GET /api/account/icons`, `GET /api/account/icons/{id}?v=` | every module tile |
| `GET /api/admin/accounts` | A1, A7 |
| `POST /api/admin/accounts` | A2 |
| `DELETE /api/admin/accounts/{id}` | A3 |
| `GET /api/admin/audit` | A13 |
| `GET /api/admin/modules` | A1, A5, A6, A11, badges |
| `GET /api/admin/modules/kept` | A1 |
| `GET /api/admin/modules/{id}/release` | A5, A6 |
| `POST /api/admin/modules/plan` | A5 |
| `POST /api/admin/modules/{id}/deploy` | A5 |
| `POST /api/admin/modules/{id}/rollback`, `…/start`, `…/stop` | A6 |
| `DELETE /api/admin/modules/{id}?data=keep\|wipe` | A9, A4 |
| `PUT /api/admin/modules/{id}/secrets` | A8 |
| `PUT /api/admin/modules/{id}/visibility` | A7 |
| `GET /api/admin/jobs/{id}` | A10 |
| `GET /api/admin/allowlist` | A1, A12 |
| `GET /api/admin/alerts` | A1, A6, A11, badges |
| `GET /api/admin/alerts/telegram`, `PUT …` | A11 |
| `POST /api/admin/alerts/telegram/test` | A11 |
| `GET /api/oauth/txn/{txn}`, `POST …/approve`, `…/deny` | none (consent: web only) |
| `/oauth/*`, `/.well-known/oauth-*`, `/mcp/{id}` | none (the assistants' endpoints) |
| **New in v0.5.0 (N):** | |
| `GET /.well-known/family-hub` (discovery) | O3, O7, S1, F1, G4–G4c, §1.5 |
| `Authorization: Session <token>`; `"session_transport": "header"` on `login/finish` and `register/finish`; the `session` object | every call; O4–O7 |
| `POST /api/auth/token` answers for `device` (`name`, `account_name`) and `recovery` (+ `issued_by`) | O3, O5, O6 |
| `GET /api/me/sessions`; `DELETE /api/me/sessions/{id}` | F1 (count), F8 |
| `POST /api/me/device-links`; `GET /api/me/device-links`; `DELETE /api/me/device-links/{id}` | F7; F5 |
| `POST` / `DELETE /api/account/members/{id}/recovery`; `members[].recovery` of `GET /api/account` | F4 (from F3); F1, F3 |
| `POST` / `DELETE /api/admin/owners/{id}/recovery`; `owners[]` of `GET /api/admin/accounts` | F4 (from A3); A1, A3 |
| `recovery_notice` of `GET /api/me`; `DELETE /api/me/recovery-notice` | O10 |
| the `app` field of `GET /api/me/passkeys` rows | F5, F6 |
| rotations: `POST /api/me/sessions/revoke` and `DELETE /api/me/passkeys/{id}` answer `{"session"}` | F8, F6 |

## 11. Decisions made here, and open questions

Decisions this file makes that the plan did not (each small; the coordinator may overrule):

1. **Сервисы cards become rows that push a service page** (C1 → C2) instead of the web's collapsible cards; the
   `/connect#<id>` deep link pushes that page.
2. **Step-up goes straight to the system prompt** (§1.4); the web's «Подтвердить» sheet has no native twin.
3. **Tab badges show counts** where the web shows dots (§1.2): same conditions.
4. **Toasts:** success = a transient capsule; errors = an alert (§1.1).
5. **Language** opens the app's page in iOS Settings (F9); **Appearance** defaults to «Как в системе» (F10).
6. **The hub's settings live in Семья** (top section → S1), not in a fourth tab; sign out stays F1's «Выйти».
7. **One person per hub on an iPhone:** an invite or recovery link for a hub the app is signed in to asks first, then
   signs out (§3.1).
8. **Removing a hub keeps the app-held key** in the iCloud Keychain; **«Удалить всё» deletes it** (S3, F13).
9. **A person sheet exists in the app without a permission catalog** (F3), to host «Восстановить доступ».
10. **An "app too old" state** (G4b) besides "hub too old": a discovery level above the highest the app knows. Discovery
    has no field for it; NATIVE.md's levels grow only on a breaking change, so a higher level means this app may break.
11. **O1 offers the typed address and hubs found in the iCloud Keychain** («У меня уже есть вход» → O1a, «Ваши хабы»),
    so a person who uses the hub on the web, or a person on a new iPhone, signs in without a link; and a paste control
    for a link copied by hand. (Built-in hubs were dropped: see 14.)
12. **A setup link read by the scanner is handed to Safari unchanged** (O2, O9): the app never parses or keeps it.
13. **On `401 no_session` the app signs in again at once** (one system prompt) and repeats the request (G5), and shows
    O7 only when that is cancelled or fails.
14. **2026-12-09, owner: app connect through the hub's page for every hub; no built-in domain.** The app never lists or
    knows a hub's address in advance (O1a, the typed address); a hub with `app_connect` connects the app through its
    own page in the system sheet with the person's own passkey (§3.1, APPCONNECT.md); the associated domains,
    universal links and the Passwords-passkey sign-in path are gone, and every hub signs in with the app's key (O8).

Open:

- **Q1 (with the owner, undecided; loud):** `/consent` runs in the in-app browser, which has no hub session, so the
  person must sign in there with a passkey the browser can use. A person who joined through the app on an older hub
  (without app connect) may have only the app's own key, which Safari and
  SFSafariViewController cannot use, so they cannot finish connecting ChatGPT or Claude (on the phone or on a
  computer). Options:
  - **recommended:** a one-time browser passkey through a device link opened in the system's authentication sheet (C4's
    «Подготовить браузер»: `POST /api/me/device-links` with step-up, then the link's `url` in that sheet,
    where `/join` saves a Passwords passkey for the same person). It needs nothing new on the hub, works whichever
    browser S0 picks, and the passkey then also serves Safari and the person's Mac;
  - make the app a passkey provider (a Credential Provider Extension, as password managers are), so Safari and nearby
    devices can use its keys (large; a new extension and its review);
  - a handoff from the app's session to a browser session: nothing in v0.5.0 provides it, and it would need WKWebView.

Settled by `docs/NATIVE.md` and the coordinator (kept for the record):

- **Q2 → G2:** `MemberSheet` renders only with a permission catalog; G2 gives Family Hub's web a no-catalog person
  sheet for «Восстановить доступ», and F3 mirrors it.
- **Q3 → fixed values:** discovery carries `device_links`, `recovery` and `native_sessions` (§1.5), but no co-owner,
  catalog or «Удалить всё» flags, so the app keeps Family Hub's fixed values. Whether a person is the superadmin is not
  sent either: a refused recovery answers `403 recovery_refused`.
- **Q4 → listed and withdrawable:** device links via `GET` / `DELETE /api/me/device-links` (at most 5 pending; F5);
  recovery links on the member rows (`recovery`) and the admin's `owners` rows, withdrawn with `DELETE …/recovery`
  (F4); closing F7 keeps the link.
- **Q5 → PNG icons:** module icons are PNGs (`GET /api/account/icons`, `GET /api/account/icons/{id}?v=<hash>`); K4 is
  folded into K1 (the icons API and its cache) and A2 (the tile view).
- **Q6 → F8:** «Выйти на других устройствах» lives in «Где выполнен вход» (G2 moves it on the web too).
- **Q7 → none any more:** the app has no associated domains (decision 14), so no AASA path opens it; a module's
  "connect it in the Family Hub" link opens the website. Inside the app, `/connect#<id>` still maps to C2.
- **Links:** every one-time link is `/join#t=`; `familyhub://open?hub=<origin>[&kind=…]` never carries a token (§3.1,
  O2b).

Things `DESIGN.md` does not describe that the web has (for the coordinator):

- the route `/admin/alerts` (§2.2 does not list it; §8.7 does not describe the page, the Telegram settings or the
  watched modules);
- the "Не установлены, данные сохранены" section of `/admin` and its erase sheet (kept modules);
- the alert lines on `/admin`'s module rows and on a module page, and the Управление dot for an active alert (§2.1
  names only a failed module);
- the `co_owner` invite path (gatekeeper option, off in Family Hub) and its welcome and done texts (§8.2);
- the `access_ended` refusal on sign-in (§8.1);
- ChatGPT Sites' legacy keys among the connections (`connect.site.*`);
- the `/connect#<id>` deep link and the collapsible cards (§8.4 describes always-open cards);
- the permission catalog's member sheet (not used by Family Hub).
