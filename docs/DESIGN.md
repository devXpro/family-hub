# Family Hub — design brief

What the hub's web app looks like, how it moves and what it says: a design system (tokens, components, motion, copy
rules) applied to the hub's pages: sign-in, the first run, invites, consent, the family's services, the family, and the
superadmin's admin. The code is `web/`; the API behind it is described in SECURITY.md (consent, accounts, superadmin)
and CONTRACT.md. Copy is quoted in Russian, the default language of the design; `web/src/i18n/en.json` has the English
text of every string.

The bar: everything is clear and uncluttered, in the manner of iOS Settings, with real dark and light themes. The pages
the family sees most — `/consent`, `/connect`, `/login`, `/join`, `/setup` — get the most care.

## 1. Principles

1. **It feels like iOS Settings, not like a dashboard.** Grouped lists on a dark canvas, large titles, sheets.
2. **One primary action per screen.** At most one filled button is visible at a time; the rest are rows, tinted or
   plain buttons.
3. **Human words.** No "MCP", "OAuth", "token", "grant", "step-up" in the UI. A module is a «сервис» to the family and
   a «модуль» only in the superadmin's admin. Technical detail (codes, commits, logs) sits behind a disclosure or in
   monospace footnotes.
4. **Few sections.** Two tabs for a family member, three for the superadmin. Nothing is more than two taps away.
5. **Calm by default.** Status is green and quiet when all is well; colour and motion appear when something needs the
   person.
6. **Every screen has all its states:** loading (skeletons after 150 ms), empty, error with retry, hub offline.
7. **Dark first.** Dark is the default; light and "match system" are equals.
8. **Russian first.** RU is the default for Russian, Ukrainian and Belarusian browsers, EN is complete. Copy is short.
9. **Alive, not busy.** Entrances spring in once (the hero icon, then the title, then the content); answers land with a
   check; nothing loops except spinners.

## 2. Information architecture

### 2.1 Tabs

| # | RU | EN | Icon (lucide) | Route | Who |
|---|---|---|---|---|---|
| 1 | Сервисы | Services | `Blocks` | `/connect` | everyone |
| 2 | Семья | Family | `Users` | `/account` | everyone |
| 3 | Управление | Admin | `ShieldHalf` | `/admin` | the superadmin |

Phones and tablets get a bottom tab bar; from 1024 px a sidebar with the family's name on top and the person with
«Выйти» at the bottom. A module that declares a `tab` adds a tab of its own before «Сервисы» (§8.9). A red dot marks «Сервисы» when an enabled service is down (or, for the owner, not set up) and
«Управление» when a module failed.

### 2.2 Routes

These are the SPA routes; `internal/web` answers index.html for each.

| Route | Screen | Shell | Section |
|---|---|---|---|
| `/login?next=` | Sign in | none | §8.1 |
| `/setup#t=` | First run | none | §8.2 |
| `/join#t=` | Invite (member, or owner of a new family) | none | §8.2 |
| `/consent?txn=` | Consent, sign-in in place when needed | none | §8.3 |
| `/` | → `/connect` | tabs | |
| `/connect` | Сервисы | tabs | §8.4 |
| `/account` | Семья | tabs | §8.5 |
| `/account/passkeys` · `/language` · `/appearance` · `/audit` · `/delete` | Family sub-pages | tabs | §8.5 |
| `/account/notifications` | Уведомления и звонки | tabs | §8.10 |
| `/tab/:id` | A module's own tab | tabs | §8.9 |
| `/account/deleted` | Farewell after «Удалить всё» | none | §8.5 |
| `/admin` | Управление | tabs | §8.7 |
| `/admin/deploy?module=` | Install or update a module | tabs | §8.7 |
| `/admin/modules/:id` | A module | tabs | §8.7 |
| `/admin/allowlist` · `/admin/audit` | Allowlist, hub log | tabs | §8.7 |

The admin pages load lazily (family members never download them) and show «Нет доступа» to anyone but the superadmin.

### 2.3 Navigation model

Tabs keep their own stacks; inside a tab, pages push (`‹ Back` with the parent's title). Focused tasks are sheets:
bottom drawers on phones, centred dialogs from 768 px. Destructive confirmations are action sheets on phones and small
alerts on desktop.

## 3. Tokens

All tokens live in the gatekeeper's UI package, `ui/src/styles/tokens.css` of `@devxpro/mcp-gatekeeper-ui` (the
design system's values), and reach Tailwind 4 through `@theme inline` in its `styles.css`, which `web/src/styles/index.css`
imports; Tailwind's own palette is removed, so only these colours exist. `data-theme="dark|light"` on `<html>` is
set before the first paint by `public/theme.js`, which sets `lang` and `dir` as well (§8.6).

### 3.1 Colour

| Token | Dark | Light | Use |
|---|---|---|---|
| `--bg` | `#000000` | `#F2F2F7` | app background |
| `--surface-1` | `#1C1C1E` | `#FFFFFF` | grouped cards |
| `--surface-2` | `#2C2C2E` | `#FFFFFF` | sheets, dialogs |
| `--fill` | `rgba(118,118,128,.24)` | `rgba(118,118,128,.12)` | fields, chips, tracks |
| `--label` / `--label-2` / `--label-3` | white / 60 % / 30 % | black / 75 % / 30 % | text levels |
| `--accent` / `--accent-fill` / `--accent-tint` | `#0A84FF` / `#0071E3` / 18 % | `#0066CC` / `#0066CC` / 12 % | links, filled and tinted buttons |
| `--success` · `--warning` · `--danger` | `#30D158` · `#FF9F0A` · `#FF453A` | `#34C759` · `#FF9500` · `#FF3B30` | dots, tiles, glows |
| `--*-text` | high-contrast variants | darker variants | words in a status colour (WCAG AA) |
| `--material` | `rgba(22,22,24,.72)` | `rgba(249,249,249,.8)` | tab bar, nav bar, sidebar (blur) |

Tile palette (white glyph on a squircle): blue, indigo, purple, pink, orange, teal, green, gray — the same in both
themes. Assistants: ChatGPT a bot on green, Claude sparkles on orange — neutral glyphs, no brand artwork.

**Module tiles** (`ModuleTile`, the gatekeeper UI's `ResourceTile` slot) are 30 px in rows (radius `rounded-sm`), 44 px
in lists (`rounded-md`) and 64 px in headers (`rounded-lg`). A module that ships an `icon.png` (CONTRACT.md "Icon")
shows it there: the picture fills the tile, the corners are rounded by the hub, and a hairline edge (black 10 % in
light, white 15 % in dark, drawn inside the edge) keeps a white icon from melting into a white card. A module without
one, or whose icon does not load, shows blocks on a colour hashed from its id. The hub has no per-module looks of its
own: an example module that wants a look ships it (`examples/hello` has a notebook on orange). While the list of icons
(`GET /api/account/icons`, one request for every tile) loads, a plain `--fill` tile of the same size stands in, so the
blocks never flash before an icon.

Added for the hub: `--halo-mix` (34 % dark, 22 % light), the soft radial glow behind a hero icon (`.fh-halo-*`), and
`.fh-status-accent` for the hero glow in the accent colour.

### 3.2 Typography, spacing, radii

The system font stack (no web fonts). Type scale `type-large-title` … `type-caption-2` as iOS (phone values, smaller
from 1024 px). Gutter 16 / 20 / 32 px; content column 720 px; rows 44 px (60 with a subtitle); radii 6 / 8 / 12 / 16 /
20 px and pills. Inputs are at least 16 px on phones.

## 4. Motion

`motion/react` inside `<MotionConfig reducedMotion="user">`; reduced motion turns every transform into a short fade.

| Name | Spec | Use |
|---|---|---|
| `spring.snappy` | spring 0.22 s, bounce 0.12 | presses, switches, segmented thumb, toasts, progress dots |
| `spring.smooth` | spring 0.32 s | push navigation, lists, disclosures, step changes |
| `spring.sheet` | spring 0.38 s, bounce 0.1 | sheets and dialogs |
| `spring.success` | spring 0.5 s, bounce 0.35 | checkmarks, hero icons, the consent badge |
| `fade.fast` | 0.15 s ease-out | tab switches, scrims, banners |

Hub specifics:
- **Halo + Rise.** Hero screens (sign-in, setup, join, consent) spring the icon in over a growing glow, then rise the
  title, the text and the button in a 60 ms cascade.
- **Consent hero.** The assistant and the module slide in from the sides while a dotted link draws between them; a
  link badge pops in. Allow turns the badge into a green check and the glow green; Deny into a gray cross.
- **Setup and join.** Steps slide 24 px (forward or back); the progress dots stretch the current one.
- **Never `AnimatePresence mode="popLayout"`:** motion injects a `<style>` element for it, which the CSP refuses.

## 5. Layout

| Width | Shell |
|---|---|
| < 768 px | bottom tab bar; sheets are bottom drawers |
| 768–1023 px | bottom tab bar; sheets are centred dialogs |
| ≥ 1024 px | sidebar; dialogs; content 720 px centred |

The pages outside the shell (sign-in, setup, join, consent, farewell) are a centred column: 360 px for sign-in, 420 px
for the wizards, 480 px for consent, with the primary buttons in a solid bottom bar above the safe area.

## 6. Components

The components follow shadcn/ui's conventions (cva variants, `cn`, small composable parts) but are built on native
elements, as in the design system's origin: sheets use `<dialog>.showModal()` (top layer, focus trap, Escape) because Radix Dialog and
vaul inject `<style>` elements the CSP refuses.

| Component | From | Notes |
|---|---|---|
| `Button`, `ButtonLink`, `IconButton` | shared | filled · tinted · plain · destructive · destructive-filled; lg 50 px capsule, md 44, sm 32 |
| `ButtonAnchor` | new | an external link styled as a button (`target=_blank`, `noopener noreferrer`) |
| `Section`, `Row`, `RowValue` | shared | `Section label` names a card without a header; `Row wrap` lets long titles wrap |
| `Sheet`, `SheetFooter`, `ActionSheet` | shared | close works without `<dialog>` support too |
| `TextField`, `Switch`, `SwitchRow`, `SegmentedControl`, `CheckList`, `Disclosure`, `Badge` | shared | |
| `Skeleton(Rows)`, `EmptyState`, `ErrorState`, `StepList`, `SuccessCheck`, `ProgressBar` | shared | |
| `StatusDot`, `StatusPill`, `Spinner`, `Toaster` | shared | |
| `IconTile`, `ModuleTile`, `AppIcon` | shared | ModuleTile: the module's own icon.png or blocks (§3.1); AppIcon: blue → indigo squircle with a house and a heart |
| `Avatar` | new | initials on a tile colour hashed from the person's id |
| `AssistantTile` | new | ChatGPT / Claude glyph tiles |
| `CopyField` | shared | offers line breaks after each `/`, so an address wraps between its parts |
| `InviteLink` | new | QR code (lazy `qrcode` chunk), the link with copy, the share sheet, the expiry |
| `PasskeyButton`, `PasskeyGlyph` | shared | Face ID on iPhone and iPad, Touch ID on a Mac, a key elsewhere |
| `Halo`, `Rise` | new | the hero glow and the entrance cascade (§4) |
| `Page` (nav bar + large title) | shared | the inline title fades in as the large title scrolls away |

## 7. Data behaviour

- TanStack Query for every GET: `staleTime` 10 s, refetch on focus, previous data kept; API errors are not retried.
- Every write sends `X-Family-Hub: 1` and JSON (`Origin` and `Sec-Fetch-Site` come from the browser).
- Errors are `{"error":"<code>","message":"…"}`; codes map to words through `error.<code>` (§10). A network error or a
  proxy's HTML 502–504/52x/530 means the hub is unreachable: the offline banner (§8.8) appears and the app retries.
- `401 no_session` inside the shell → `/login?next=<path>` with the toast «Сеанс истёк — войдите снова». Pages outside
  the shell handle it in place (consent signs in on the spot).
- `403 step_up_required` → the step-up sheet, then the action runs once more; cancel drops it silently.
- Passkey ceremonies: every `begin` answers `{options}` (the publicKey options; a whole `{publicKey}` object is also
  accepted), every `finish` takes `{credential}` only.
- Optimistic only for switches (a service on/off); everything else waits with the button in its loading state.

## 8. Screens

### 8.1 Sign in — `/login`

The app icon in its halo, «Family Hub», «Войдите с Face ID» (Touch ID / ключ входа by platform), one filled button,
a footnote. States: waiting (`login.waiting`), cancelled (gray footnote), refused (`400 invalid`: red footnote «Этот ключ
не подходит…»), rate-limited (disabled for `Retry-After`), no WebAuthn in this browser. After it: `next` or `/connect`.


### 8.2 First run and invites — `/setup`, `/join`

The token is read from `#t=` once, kept in memory, and removed from the address bar. `POST /api/auth/token` says what it
is (`setup`, `owner`, `member`); both routes take any kind. Steps, one per screen, with progress dots and a back
chevron:

| Kind | Steps |
|---|---|
| `setup` (the server's first link) | welcome → your name → your family's name → passkey → done → `/admin` |
| `owner` (a family the superadmin created) | welcome «Семья «X» ждёт вас» → name → family name (prefilled) → passkey → done → `/connect` |
| `member` (an owner's invite) | welcome «Вас зовут в семью «X»» → name (prefilled) → passkey → done → `/connect` |

Names are 1–40 characters. The family step previews «Приглашённые увидят: «X»». Passkey: `register/begin {token, name,
account_name?}` → the browser → `register/finish {credential}`. A dead link (404) shows «Ссылка не работает» with what to
do (`hub admin setup-link` on the server, or ask the inviter).


### 8.3 Consent — `/consent?txn=`

The assistant's connector window lands here from `/oauth/authorize`. No session (401) → the sign-in panel in place,
titled «Подключение к Family Hub»; then the transaction loads. The screen:

1. **Hero**: the assistant's tile and the module's tile, the drawn link between them (§4).
2. **Title** «ChatGPT просит доступ к «Школьный дневник»», subtitle «Семья «X» · Алиса», the module's description.
3. **«ChatGPT сможет смотреть»**: the read tools, each marked «Смотрит».
4. **«ChatGPT сможет действовать за вас»**: the write tools, marked «Меняет» in orange, with a footnote.
5. **Facts**: the app (client name), the family, «Вернём на» the redirect host in monospace; the footer says
   «Отозвать доступ можно…» or, when `already_granted`, «Вы уже разрешали это раньше…».
6. **Allow** (filled) and **Deny** (plain) in a solid bottom bar, under one line that is always there: «Разрешайте,
   только если вы сами только что нажали «Подключить» в ChatGPT или Claude. Ссылку прислали — нажмите «Отказать».»
   (Allow is described by it for screen readers).

Against consent phishing:
- `started_from: "elsewhere"` (the request was not opened from the assistant's own page) puts a red card under the
  title: a shield on a red tile, «Запрос открыт не из ChatGPT», and what to do (press «Отказать» unless you started it).
  The reminder line above the buttons turns red too. Nothing is blocked: the signal is not perfect, and a real
  assistant window may also read as "elsewhere".
- `client_kind: "dcr"` (a client that registered itself) marks its name in the facts as «Название указало само
  приложение», in orange.
- Approving a **new** connection may answer 403 `step_up_required` (policy `FH_CONSENT_STEPUP`, default on): the page
  mounts its own step-up sheet («Чтобы подключить Claude к «Школьный дневник», нужен Face ID или Touch ID.»), then Allow runs once
  more. Cancel leaves the request and both buttons as they were. Reconnecting (`already_granted`) and a connection made
  within 5 minutes of signing in (sign-in in place included) stay one tap.
- A request this browser did not start (403 `forbidden` with "start connecting from the assistant again", the
  `__Host-fh_txn` binding) → «Начните подключение заново»: open the assistant here, or close a link someone sent.

Allow or Deny → `{redirect_url}` (https only, checked) → the hero turns into «Доступ выдан» with a check (or «Доступ не
выдан»), the buttons fade out, «Возвращаемся в ChatGPT…», and after 450 ms `location.assign` sends the window back.
Refusals: 404 → «Запрос устарел — начните подключение заново»; 403 from the browser binding → «Начните подключение
заново» (on load or on an answer); any other 403 on load → «Сервис выключен в вашей семье» (the owner gets a link to
«Сервисы»); another 403 on an answer is said in place (it is the CSRF or Origin check); 401 on an answer → sign
in again. The page is served without Cross-Origin-Opener-Policy so the connector window keeps its opener.



### 8.4 Сервисы — `/connect`

Large title, one line of intro, then a card per service (a member sees the enabled ones; the owner all the hub offers
the family):

- header: module tile, name, description, a status pill — «Работает» (green), «Нужна настройка» (orange), «Не отвечает»
  (red), «Выключен» (gray);
- «Адрес для подключения»: the MCP URL in a `CopyField`;
- «Подключить в ChatGPT» and «Подключить в Claude»: tinted buttons that are real links (`https://chatgpt.com/plugins`,
  `https://claude.ai/customize/connectors`, a new tab without opener); the click copies the address first and a toast
  says «Адрес скопирован — вставьте его в ChatGPT»;
- «Подключения»: the person's connections (the owner sees everyone's, with names), each with «Отключить» → an action
  sheet → `DELETE /api/account/connections/{grant}`;
- owner only: «Настройка» → the setup sheet, and the switch «Включён для семьи» (optimistic);
- a module with a personal setup (`setup_scope: person` in `GET /api/account`'s module) switched on for the family:
  everyone, members included, gets their own setup row (the hub refuses a login to one that is not on, the owner's
  too, with 403 `module_off`), titled «Мой <name>» / "My <name>", which opens the setup sheet on their own setup;
- leaving (`GET /api/account`'s `leaving`: `[{id, name, hidden}]`, always present): a personal module the person is
  still signed in to but that is switched off for the family, or hidden from it (`hidden: true`), gets a row with only
  «Выйти» / "Sign out" (the reset below, a PUT with every setup key `""`, the keys from the setup GET, which answers
  for such a module too), no form. Once they are out it is gone for
  them; they cannot log in again until it is on (and visible) again.

**Setup sheet** (`GET/PUT /api/account/modules/{id}/setup`): the module's fields (labels from its `{ru, en}` map), secret
fields with a show toggle. Values never come back: a saved field says «Сохранено — пусто значит не менять», and only
filled fields are sent. A module error (e.g. `invalid_credentials`) shows above the fields; the password is cleared for
a new try. Empty states: no services (the superadmin gets «Установить модуль»), none switched on yet.

- **Steps** (`setup_steps`): the answer's `step` names the step to show (the hub fills in the first when the module
  names none); the sheet shows only that step's fields, with the step's `note` above them, and sends only those keys.
  The next answer moves it on, or stays with an `error`.
- **Error texts**: an `error` code shows the manifest's text (`setup_errors[code]`, also in the answer as
  `error_text`) in the person's language, else the generic one. Every text on the sheet comes from the manifest or the
  app's own strings, never from a module's runtime answer.
- **Sealed fields** (`type: sealed`): a password input (`autocomplete="off"` and the password managers' opt-outs, so
  none fills in or saves the hub's own credentials there). Right before the PUT the app checks the answer's `key`
  (RSA-OAEP-256, RSA 3072, e = 65537; a bad key: nothing is sent), encrypts the value with WebCrypto to it with the
  label of CONTRACT.md "Sealed fields" (module, account, person, field, key id) and sends only the sealed form; the
  plaintext leaves the React state as the form is sent, whatever the outcome. On `key_expired` the app reads the setup
  again and asks the person to send the form once more.
- **Reset** («Сбросить настройку» / "Reset setup" for a family's setup, «Выйти» / "Sign out" for a personal one), for
  a configured module: after a confirmation sheet, a PUT with every setup key `""`. A personal setup forgets only the
  viewer. The words differ from the card's «Отключить», which disconnects an assistant.
- **Finished and half-done steps**: a configured stepped setup shows no form, only a done line and the reset; to change
  it the person resets and sets it up again. A stepped setup past its first step and not finished offers «Начать
  заново» / "Start over": the same PUT of `""`, without a confirmation, since nothing finished is lost.

**Leaving** (`GET /api/account`'s `leaving`: the personal modules switched off for the family, or hidden from it, while
the viewer is still signed in to them). The owner's card of a switched-off one keeps its switch, with «Выйти» / "Sign
out" under it. What the account does not list (a member's switched-off module, a hidden one) gets a bare card: the
tile dimmed, the name, a footnote «Сервис выключен» / "This service is switched off" («Сервис больше недоступен» /
"This service is no longer available" when hidden) and «Выйти» only: no pill, address, assistant buttons, switch or
setup row. «Выйти» is the reset's sheet and step-up, with its own text: signing in again waits until the service is on.
The card has no form, so the app reads the setup for its keys first, then sends every one `""`; the account is read
again and the card goes. A login while the service is off (403 `module_off`) reads «Сервис выключен: войти в него
сейчас нельзя.». A member sees a bare card through the gatekeeper page's `Resource.listed`.



### 8.5 Семья — `/account`

Large title = the family's name. Sections: you (avatar, name, role, «Администратор хаба» for the superadmin); «Люди» —
members («(вы)» marks you) and open invites («Приглашение · истекает через 20 ч»); the owner taps a person to remove them
(step-up) or an invite to revoke it, and «Пригласить в семью» opens the invite sheet; «Вход» → passkeys; «Язык и
оформление»; «Журнал семьи»; «Выйти»; for the owner «Удалить всё».

- **Invite sheet**: their name → «Создать приглашение» (step-up) → the QR code, the link with copy, the share sheet, and
  «Ссылка одноразовая и работает до …».
- **Ключи входа**: rename, remove (step-up; never the last one; the sheet warns and the toast says that the other devices
  were signed out, the hub ends their sessions), add one more (step-up). Below, «Выйти на других устройствах» (a red
  centred row with a footnote: a lost phone, someone else's computer) → an action sheet → step-up →
  `POST /api/me/sessions/revoke` → «Другие устройства вышли из хаба».
- **Язык** (this browser only) and **Оформление** (dark, light, match system): checkmarked lists that apply at once.
- **Журнал семьи**: grouped by day, a sheet with the whole entry; «Показать ещё» pages by `before`. A member gets only
  their own entries from the hub, so for them the row and the page are «Мой журнал», with one line saying
  that the owner sees the whole log.
- **Удалить всё**: what goes (the people, passkeys, connections, every service's data, listed per service), the family's
  name typed to unlock the red button, step-up. A module that fails (502 `upstream`) is named and the button becomes
  «Повторить»; success ends on `/account/deleted`, a farewell outside the shell.


### 8.6 Appearance and language

Dark by default; the choice is in `localStorage` (`fh.theme`), applied before the first paint. The language is the
person's choice in this browser (`fh.lang`, Семья → Язык), else the first browser language that is one of the 14, else English; it
switches without a reload and keeps `<html lang>` and `<html dir>` in step. One exception: an iPhone home-screen app
(`navigator.standalone`) that reports only English gets Russian, the hub's own language. WebKit reports English there
whatever the phone speaks (a Russian iPhone showed the English UI), and the home-screen app keeps its own storage, so
a choice made in Safari does not carry over. `web/src/lib/lang.ts` decides at start (after the gatekeeper's i18n) and
`public/theme.js` applies the same rule to `<html lang>` and `<html dir>`; a test runs one against the other.

The gatekeeper's UI package knows 14 languages and offers only the ones the application names. The hub names them in one
place, `ENABLED_LANGUAGES` in `web/src/lib/languages.ts`: all 14 (it was Russian and English until their texts existed).
`vite.config.ts` writes that list into `index.html` (`<meta name="fh-languages">`) for `public/theme.js`, so the bundle and
the pre-paint script cannot disagree. With the rule above, a saved choice counts only if it is on offer; otherwise the
package's rule picks among the offered languages (the first of `navigator.languages` that matches).

Arabic sets `dir="rtl"`; the hub's own pages use logical Tailwind classes only (`ms-`, `pe-`, `start-`,
`text-start`, never `ml-`, `pr-`, `left-`, `text-left`), keep addresses, ids, commits and logs left to right
(`dir="ltr"`) and take the sign of a horizontal motion from `inlineSign()`.

### 8.7 Управление — `/admin` (superadmin)

- **Семьи**: name, people, services on, since when — names and counts only («данных семей администратор не видит»).
  «Создать семью» → name and owner → step-up → the owner's invite link (QR, copy, share). A family's sheet deletes it
  after its name is typed (step-up; never your own).
- **Модули**: tile, name, state dot, version, «в 2 семьях»; «Установить модуль».
- **Система**: «Разрешённые репозитории» (read-only, with the server command to change it) and «Журнал хаба».

**Install or update** (`/admin/deploy`, `?module=<id>` prefills an update): the repository (`owner/name`, the
`github.com/…` form or a link; a module is always the repo's root), the branch, tag or commit → «Проверить» →
the deployer's plan. The placeholder is a neutral `owner/repo`; «Проверить» is off while the repository is empty, and
the repository is judged only when it is pressed (typing clears the verdict); «Изменить источник» comes back with
what was typed. Each step starts scrolled to its top, no field takes the focus on a phone, and a field's blur nudges
the viewport back where iOS left it after its keyboard (WebKit bug 300523: the nav bar and the large title end up
under the status bar). While it runs
the page shows the elapsed time (a plan fetches the repo and can take minutes; there is no client timeout). The plan
shows the module (tile, name, id, version, description), the findings (fatal in red, warnings in orange), «Что внутри»
(the commit, tools read/change, data, background processes, internet access, setup fields) and password
fields for the manifest's secrets. Not allowed → the `deployer allow add` command. «Установить «X»» (step-up) → the
job: a `StepList` of its steps in words, the build log under «Журнал сборки», steps after a failure marked «не
выполнялся». Success → «Открыть модуль»; failure → «Повторить» or «Закрыть» (a failed first deploy leaves no module).

**An update** (`?module=<id>`) skips the form: it plans the latest release tag at once (the allowed branch of
a repo without release tags; the form at `main` when the deployer cannot tell, after a skeleton while it is asked).
Under the module's name the plan shows «v1.0.0 → v1.1.0» and the commits below it (`0655544 → 5a664dc`, 7 characters,
as git abbreviates). A plan of the commit that runs shows «Уже стоит последняя версия» with a green check and the
running tag and commit, no install button and no secret fields; «Изменить источник» (tinted then) stays for a branch,
tag or commit by hand, with the same rule.

**A module** (`/admin/modules/:id`): header (tile, name, state pill, version); «Источник» (repo link, commit, when;
the folder only for a module still deployed from one by an earlier hub); «Доступ» («Кому доступен» → all families or a
checklist of families, step-up; «Включён в семьях»); «Управление» («Обновить», «Секреты» — the names the deployed
version's manifest declares (`secrets` of `GET /api/admin/modules`), write-only; «Остановить»/«Запустить»,
«Откатить на прошлую версию», each confirmed and with step-up); «Удалить» — the sheet makes the superadmin choose
«Оставить данные» or «Стереть данные» explicitly. Every action shows its job in a sheet.

The update row comes from the deployer's release check (`GET /api/admin/modules/{id}/release`): an update is
«Обновить: v1.0.0 → v1.1.0» (blue tile, chevron, to the update) with a second row «Что нового» ↗ to the release on
GitHub; the latest version is «Установлена последняя версия v1.1.0» (green check, no link, the title wraps) with a small
plain «Проверить снова» that reads the repo again; a repo without release tags names commits («Обновить: 0655544 →
5a664dc», «Установлена последняя версия (коммит abcdef0)»). While the deployer is asked the row is the plain «Обновить»
with a small spinner, and when it cannot tell, the plain «Обновить» of before.



### 8.8 Global states

- **Hub offline**: a banner under the nav bar («Хаб не на связи»), cached content dimmed and inert, retries at 2, 5,
  10 s and then every 30 s, and at once on `online` or when the tab comes back.
- **Session expired**: §7.
- **Step-up sheet**: the platform glyph, «Подтвердите, что это вы», «Чтобы {{action}}, нужен Face ID или Touch ID.»,
  «Подтвердить», «Отмена».
- **Not found**, **no access** (a member on `/admin`): an error state with «На главную».


### 8.9 A module's tab — `/tab/:id`

A module that declares `tab` in its manifest (CONTRACT.md "Tabs") and is on for the family gets a tab before «Сервисы», for
everyone who sees the service: the manifest's icon (`web/src/lib/tabs.ts` maps the names of `docs/snippets/tab-icons.json`
to lucide icons, and a test checks the map against that file) and its label in the language the person reads, else
English (added to i18next at runtime as `moduletab.<id>`). With such tabs `/` opens the first of them. The tab bar of a
phone shows four and «Ещё», the sidebar all.

The page asks `GET /api/account/modules/{id}/tab?lang=<UI language>` and draws the document the module wrote:

- `title` as the large title (else the tab's label); the title wraps instead of ending in an ellipsis;
- each section a grouped list with its `title` as the header and its `footer`; a section without rows is not drawn;
- each row the design's own `Row`: the emoji in front, the title with its badge after it (tones `neutral`, `accent`,
  `success`, `warning`, `danger` in the status colours, with the `--*-text` variants for the words), the subtitle under
  it, the detail at the end;
- **every string is a React text node.** Markup in a module's words is shown as it is; nothing is parsed or set as HTML;
- a row with a `url` is a button with an «open» glyph: a tap opens an action sheet «Открыть ссылку?» that names the host
  («example.com откроется в новой вкладке.»), and «Открыть» opens it once in a new tab (`noopener,noreferrer`). Only
  `https` with a host is ever offered;
- a row with `actions` has a «…» button: it opens a sheet that lists the actions (the destructive ones red). An action
  with `confirm` asks its question first, in an action sheet (red for the destructive style), then runs;
- an action is `POST …/tab/action?lang=` with `{section, row, action}`. 200: the document of the answer replaces the old
  one (without one, the page reads the tab again) and `toast` is shown; 422 `action_refused`: the module's own sentence
  as a warning toast; any other error: the hub's words (`error.<code>`), and a 403 or 404 reads the tab again.

The tab loads again on focus and every `refresh_after` seconds while the page is visible (TanStack Query, no polling in
the background). States: skeleton after 150 ms; the module's `empty` state, else «Пока ничего нет», when no section has
a row; an error with «Повторить» (502 `upstream` reads «Сервис не ответил»); the offline banner of §8.8. A module that is
gone or has no tab is the not-found page, a module switched off for the family (403 `module_off`) says «Сервис выключен»,
and the tab leaves the bar with the account's next load.

### 8.10 Уведомления и звонки — `/account/notifications`

On «Семья», between «Вход» and «Язык и оформление», the gatekeeper's `AccountSection` slot shows one row, «Уведомления и
звонки», only when `GET /api/me/notify` says `push: true` or the person has devices (docs/PUSH.md): a hub without a push
relay shows nothing. The page:

- an intro line: calls ring the phone and the watch, notifications arrive as ordinary banners (a different line when the
  hub sends nothing);
- one card per service of `modules`, named after it, with only the switches of the kinds it declared: «Уведомления» for
  `alert`, «Звонки» for `call`. They are optimistic like the services' switch: `PUT /api/me/notify/{module}` with the one
  kind that changed, and a refusal puts the switch back and says the hub's words. A switch never set reads on;
- «Мои устройства»: one card per device (`iPhone`, `Apple Watch`, with «Последний раз …» and when it was added), with
  «Звонить на это устройство» (`PATCH /api/me/devices/{id}`), «Тестовый звонок» and, for a device with an alert token,
  «Тестовое уведомление» (`POST …/test`; the hub allows 5 in 10 minutes, then 429 reads «Слишком много попыток»), and
  «Удалить» (an action sheet, then `DELETE`). The web registers no device: only the iPhone app does;
- empty states: no device («Установите приложение Family Hub AI на iPhone, чтобы получать уведомления и звонки.»), and
  no service that notifies. The large title wraps, as the title is long for a phone.

## 9. Glossary: states → words

| Thing | Value → RU / EN |
|---|---|
| A family's service | off → Выключен / Off · not configured → Нужна настройка / Needs setup · unhealthy → Не отвечает / Not responding · ok → Работает / Working |
| A module (admin) | deploying → Устанавливается · running → Работает · stopped → Остановлен · failed → Сбой |
| Job steps | resolve, fetch, check, build, sandbox, swap, health, start, stop, remove, rollback, wipe → «Находим коммит», «Скачиваем код», …; unknown names are shown humanized |
| Step states | succeeded/done/ok/skipped → done ✓ · running → spinner · failed → ✗ · queued (anything else) → pending ○ |
| Tool access | read → «Смотрит» · write → «Меняет» |
| Audit actions | `audit.action.<action>` (auth.*, oauth.*, module.*, account.*, admin.*); unknown actions show as they are |
| API errors | `error.<code>`: no_session, step_up_required, forbidden, not_found, conflict, invalid, rate_limited, upstream, internal, offline, generic |

## 10. Copy

Keys are flat i18next keys: the shared screens' in the gatekeeper's UI package (`ui/src/i18n/{ru,en}.json`), the
hub's own on top of them in `web/src/i18n/<code>.json`, one file per language of the package (14). `ru.json` and `en.json`
are written by hand; the other 12 are translated and hold every key of `en.json`, and
`npm --prefix web run i18n:sync` keeps them in line after a key is added to `en.json` and `ru.json`. Plurals use `_one/_few/_many/_other`
(RU) and `_one/_other` (EN), with `_zero` where zero reads differently, and each file carries its own language's forms. A unit
test checks every file (keys, plural forms, placeholders), bans straight double quotes and allows no empty value. RU uses «ёлочки» and «ё»; names in sentences are quoted; exclamation marks
only in «Готово, {{name}}!». Backticks in copy mark a command (`hub admin setup-link`) and render as code.

## 11. Quality bars

- CSP-compatible: no inline scripts or styles, no `eval`, nothing that injects a `<style>` element (§6). The Playwright
  tests run the mock build under the production CSP (`internal/web/csp.txt`) and fail on any violation.
- Accessibility: no serious or critical axe violations (WCAG 2.1 A and AA) on the main screens in both themes; visible
  focus rings; sheets trap focus and give it back; status dots are hidden next to their words.
- No web fonts, no CDN, everything bundled; the admin and the QR code are lazy chunks.
- Modern-but-safe JavaScript: no regex lookbehind (iOS before 16.4 cannot parse it).
