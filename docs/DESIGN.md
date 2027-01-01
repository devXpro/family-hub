# Family Hub — design brief

What the hub's web app looks like, how it moves and what it says: a design system (tokens, components, motion, copy
rules) applied to the hub's pages: sign-in, the first run, invites, consent, the family's services, the family, and the
superadmin's admin. The code is `web/`; the API behind it is described in SECURITY.md (consent, accounts, superadmin)
and CONTRACT.md. Copy is quoted in English; `web/src/i18n/en.json` has the text of every string, and `ru.json`, the
default language of the design, its Russian.

The bar: everything is clear and uncluttered, in the manner of iOS Settings, with real dark and light themes. The pages
the family sees most — `/consent`, `/connect`, `/login`, `/join`, `/setup` — get the most care.

## 1. Principles

1. **It feels like iOS Settings, not like a dashboard.** Grouped lists on a dark canvas, large titles, sheets.
2. **One primary action per screen.** At most one filled button is visible at a time; the rest are rows, tinted or
   plain buttons.
3. **Human words.** No "MCP", "OAuth", "token", "grant", "step-up" in the UI. A module is a "service" to the family and
   a "module" only in the superadmin's admin. Technical detail (codes, commits, logs) sits behind a disclosure or in
   monospace footnotes.
4. **Few sections.** Two tabs for a family member, three for the superadmin. Nothing is more than two taps away.
5. **Calm by default.** Status is green and quiet when all is well; colour and motion appear when something needs the
   person.
6. **Every screen has all its states:** loading (skeletons after 150 ms), empty, error with retry, hub offline.
7. **Dark first.** Dark is the default; light and "match system" are equals.
8. **Russian first.** RU is the default for Russian, Ukrainian and Belarusian browsers, EN is complete. Copy is short.
9. **Alive, not busy.** A screen is there as a whole (§4.1), with no entrance of its own; answers land with a check;
   nothing loops except spinners.

## 2. Information architecture

### 2.1 Tabs

| # | RU | EN | Icon (lucide) | Route | Who |
|---|---|---|---|---|---|
| 1 | Services | `Blocks` | `/connect` | everyone |
| 2 | Family | `Users` | `/account` | everyone |
| 3 | Admin | `ShieldHalf` | `/admin` | the superadmin |

Phones and tablets get a bottom tab bar; from 1024 px a sidebar with the family's name on top and the person with
"Sign out" at the bottom. A module that declares a `tab` adds a tab of its own before "Services" (§8.9); which of them sit in the person's bar is their pin (§8.9, "Tab pins"). A red dot marks "Services" when an enabled service is down (or, for the owner, not set up) and
"Admin" when a module failed.

### 2.2 Routes

These are the SPA routes; `internal/web` answers index.html for each.

| Route | Screen | Shell | Section |
|---|---|---|---|
| `/login?next=` | Sign in | none | §8.1 |
| `/setup#t=` | First run | none | §8.2 |
| `/join#t=` | Invite (member, or owner of a new family) | none | §8.2 |
| `/consent?txn=` | Consent, sign-in in place when needed | none | §8.3 |
| `/` | → `/connect` | tabs | |
| `/connect` | Services | tabs | §8.4 |
| `/account` | Family | tabs | §8.5 |
| `/account/passkeys` · `/language` · `/appearance` · `/audit` · `/delete` | Family sub-pages | tabs | §8.5 |
| `/account/notifications` | Notifications and calls | tabs | §8.10 |
| `/tab/:id` | A module's own tab (a pinned one; an unpinned one moves to `/module/:id`) | tabs | §8.9 |
| `/module/:id` | A module's screen without a tab, from its service card | tabs (Services) | §8.9 |
| `/account/deleted` | Farewell after "Delete everything" | none | §8.5 |
| `/admin` | Admin | tabs | §8.7 |
| `/admin/deploy?module=` | Install or update a module | tabs | §8.7 |
| `/admin/modules/:id` | A module | tabs | §8.7 |
| `/admin/allowlist` · `/admin/audit` | Allowlist, hub log | tabs | §8.7 |
| `/admin/resources?tab=` | Resources: overview, modules, disk, families | tabs | §8.7 |

The admin pages load lazily (family members never download them) and show "No access" to anyone but the superadmin.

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

**People palette** (`contract.PeoplePalette`, [`docs/snippets/people-palette.json`](snippets/people-palette.json)):
eight colours, each with `light`, `dark` and `dark_solid`. A person's circle (a row's pill, a page's chip, a people
option) is filled with `light` in the light theme and the muted `dark_solid` in the dark one, under a white initial; a
monogram lead is tinted with `light` / `dark`. Which colour a person gets is the hub's `color` (the family's order:
purple, teal, orange, pink, green, blue, indigo, brown, by when each joined, the creator first; on tab people, people
options and `GET /api/account`'s `people_colors`), else the hash of their id (CONTRACT.md "People on a row").

| | blue | purple | orange | pink | teal | green | indigo | brown |
|---|---|---|---|---|---|---|---|---|
| `dark_solid` | #2F6FC4 | #7F57AD | #C7862E | #C24E68 | #2A8698 | #3E9E5C | #5B5AB8 | #8C7458 |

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
| `spring.success` | spring 0.5 s, bounce 0.35 | checkmarks, the consent badge |
| `fade.fast` | 0.15 s ease-out | tab switches, scrims, banners |

Hub specifics:
- **Halo.** The icon of a hero screen (sign-in, setup, join, consent) stands in a still glow. Nothing of the screen comes in
  after it: no cascade, no spring.
- **Consent hero.** The assistant and the module side by side, a dotted link and a link badge between them. Allow turns the
  badge into a green check and the glow green; Deny into a gray cross.
- **Setup and join.** A step slides in 24 px (forward or back) in the frame the last one leaves; the progress dots stretch
  the current one.
- **Never `AnimatePresence mode="popLayout"`:** motion injects a `<style>` element for it, which the CSP refuses.

### 4.1 Screen = one frame

A person sees the old screen or the new one, whole. Nothing of a screen comes in on its own: no row, no count, no badge, no
icon, no button, no line of a header. It holds for every screen of the web app and of the iPhone app, and a screen does not
see to it by itself: each app has one mechanism that draws them all.

**A screen names what it needs**, in one list: everything it draws and everything that decides whether something of it is
drawn. "The hub has none of it" (a 404 of an older hub, a feature that is off) is an answer like any other. The screen is
drawn when all of it is known, and a read of a screen changes it once, with all of it together.

- **The start of the web app** is blank for a second at most. What only decorates the frame (the dots on the tabs, the icons)
  comes later then. Without the account the frame stands there without its tabs, around the page's placeholder.
- **A tap** keeps the old screen, the pressed row lit, until the new screen can be drawn: at most 300 ms on the web, 150 ms
  in the app, where the page then slides in. Past that the new screen comes with a placeholder of its own shape.
- **A placeholder** is still bars in the screen's own shape (its sections, rows and tiles). It shows after 150 ms, at once
  when the old screen was held already, and then stays at least 300 ms. No spinner stands in the place of a screen.
- **Title, buttons and rows** hang on one value: they come together, also out of the placeholder.
- **Ahead of the tap:** the app reads what the other tabs draw, and the pages right behind them, once the first screen is
  there and when it comes back to the front; the pages of the rows on screen come in one batch. Nothing it reads ahead asks
  the person to sign in again.
- **The launch of the app** draws the last answers it kept, which hold the whole shape of a screen. It waits up to 600 ms
  for the hub's answers first, so that yesterday's list is not shown for a moment and then replaced: a second when a card
  waits for the person, whose words are not kept.
- **Sign-in:** its page stays, the button waiting, until the first screen can be drawn. "/" is never drawn.
- **Forms:** the sheet opens with its own title and fields. When they take over 150 ms, the pressed control spins and the
  screen stays; going on, back or to another control, ends the wait, and no sheet comes. Only a form whose shape the app
  knows from an earlier opening rises then with its still bars, its title and its ✓ waiting too. A form that cannot be read
  opens as the reason and "Retry".
- **Newer data** that came by itself (a poll, the window in front again) changes a screen on show once, and as one picture:
  the old one fades into the new one, no row slides. Nothing happens when nothing changed.
- **A failed read** takes nothing away that is on show, except when the hub says that it is
  gone, or that the person may not see it any more.
- **An answer that hangs** holds nobody up: what only explains or decorates (why a service is down, whether the person set it
  up, an icon, a dot) is waited for 2.5 s at most. Then the screen comes without it, and it fades in when it is there. "There
  is none" is only what the hub says, never a slow answer. What a screen is made of is waited for; in a refresh it has 10 s,
  then the others go on without it and what is on show stays.
- **What the person does** changes the screen once: the control moves at once, and everything that follows from it comes with
  the hub's answer. A page or a sheet closes before the thing it shows is gone. Only the pressed button spins; the others
  wait without dimming, and the spinner takes no room that was not there.

The web: a route names what its page draws from (`reads` in `web/src/routes.tsx`; the gatekeeper's own pages in its
`ui/src/app/routes.tsx`), and the gatekeeper's gate does the rest (its `ui/README.md`, "Screens"). The type of a route asks for
the list, and the mock build tells of a read a page starts without naming it. `web/tests/oneframe.spec.ts` films every page,
its errors and its refreshes, on a hub whose answers each take their own time; `flicker.spec.ts` the module screens in detail.
Two things keep their place instead of being waited for: the update check of a module (it asks GitHub; only the words of its
row change) and numbers that are live (resources, a job, a tunnel that applies). The app:
`ios/HubKit/Sources/HubKit/Screens` and `ios/FamilyHub/UI/Common/ScreenView.swift`, checked for every screen by
`ScreensTests` and filmed by the `ios-film` workflow. A new screen is added to those lists first.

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
| `StatusDot`, `StatusPill`, `Spinner`, `Toaster` | shared | on a phone the hub's stylesheet moves toasts over the tab bar (as the app's capsule), never over a large title |
| `IconTile`, `ModuleTile`, `AppIcon` | shared | ModuleTile: the module's own icon.png or blocks (§3.1); AppIcon: blue → indigo squircle with a house and a heart |
| `Avatar` | new | initials on a tile colour hashed from the person's id |
| `AssistantTile` | new | ChatGPT / Claude glyph tiles |
| `CopyField` | shared | offers line breaks after each `/`, so an address wraps between its parts |
| `InviteLink` | new | QR code (lazy `qrcode` chunk), the link with copy, the share sheet, the expiry |
| `PasskeyButton`, `PasskeyGlyph` | shared | Face ID on iPhone and iPad, Touch ID on a Mac, a key elsewhere |
| `Halo` | new | the hero glow (§4) |
| `Page` (nav bar + large title) | shared | the inline title fades in as the large title scrolls away |

## 7. Data behaviour

- TanStack Query for every GET: `staleTime` 10 s, refetch on focus, previous data kept; API errors are not retried.
- Every write sends `X-Family-Hub: 1` and JSON (`Origin` and `Sec-Fetch-Site` come from the browser).
- Errors are `{"error":"<code>","message":"…"}`; codes map to words through `error.<code>` (§10). A network error or a
  proxy's HTML 502–504/52x/530 means the hub is unreachable: the offline banner (§8.8) appears and the app retries.
- `401 no_session` inside the shell → `/login?next=<path>` with the toast "Session expired — please sign in again". Pages outside
  the shell handle it in place (consent signs in on the spot).
- `403 step_up_required` → the step-up sheet, then the action runs once more; cancel drops it silently.
- Passkey ceremonies: every `begin` answers `{options}` (the publicKey options; a whole `{publicKey}` object is also
  accepted), every `finish` takes `{credential}` only.
- Only the control itself moves at once (a switch); everything that follows from it comes with the hub's answer, in one
  change (`useRefresh`). Everything else waits with the button in its loading state.

## 8. Screens

### 8.1 Sign in — `/login`

The app icon in its halo, "Family Hub", "Sign in with Face ID" (Touch ID or a passkey, by platform), one filled button,
a footnote. States: waiting (`login.waiting`), cancelled (gray footnote), refused (`400 invalid`: red footnote "This passkey doesn't open the hub…"), rate-limited (disabled for `Retry-After`), no WebAuthn in this browser. After it: `next`, or the first tab; the page
stays until that screen is ready (§4.1).


### 8.2 First run and invites — `/setup`, `/join`

The token is read from `#t=` once, kept in memory, and removed from the address bar. `POST /api/auth/token` says what it
is (`setup`, `owner`, `member`); both routes take any kind. Steps, one per screen, with progress dots and a back
chevron:

| Kind | Steps |
|---|---|
| `setup` (the server's first link) | welcome → your name → your family's name → passkey → done → `/admin` |
| `owner` (a family the superadmin created) | welcome "The “X” family is waiting for you" → name → family name (prefilled) → passkey → done → `/connect` |
| `member` (an owner's invite) | welcome "You're invited to the “X” family" → name (prefilled) → passkey → done → `/connect` |

Names are 1–40 characters. The family step previews "Invitees will see: “X”". Passkey: `register/begin {token, name,
account_name?}` → the browser → `register/finish {credential}`. A dead link (404) shows "This link doesn't work" with what to
do (`hub admin setup-link` on the server, or ask the inviter).


### 8.3 Consent — `/consent?txn=`

The assistant's connector window lands here from `/oauth/authorize`. No session (401) → the sign-in panel in place,
titled "Connecting to Family Hub"; then the transaction loads. The screen:

1. **Hero**: the assistant's tile and the module's tile, the drawn link between them (§4).
2. **Title** "ChatGPT wants access to “School diary”", subtitle "Family “X” · Alice", the module's description.
3. **"ChatGPT will be able to see"**: the read tools, each marked "Reads".
4. **"ChatGPT will be able to act for you"**: the write tools, marked "Changes" in orange, with a footnote.
   The lists are the module's tools as of this moment. The consent covers the module, not these lists: a later version
   that adds tools does not ask again and disconnects nobody (SECURITY.md §4, "Updates keep consent").
5. **Facts**: the app (client name), the family, "Returns to" the redirect host in monospace; the footer says
   "You can revoke access at any time…" or, when `already_granted`, "You've allowed this before…".
6. **Allow** (filled) and **Deny** (plain) in a solid bottom bar, under one line that is always there: "Allow only if you just pressed Connect in ChatGPT or Claude yourself. If someone sent you this link, press Deny."
   (Allow is described by it for screen readers).

Against consent phishing:
- `started_from: "elsewhere"` (the request was not opened from the assistant's own page) puts a red card under the
  title: a shield on a red tile, "This request wasn't opened from ChatGPT", and what to do (press "Deny" unless you started it).
  The reminder line above the buttons turns red too. Nothing is blocked: the signal is not perfect, and a real
  assistant window may also read as "elsewhere".
- `client_kind: "dcr"` (a client that registered itself) marks its name in the facts as "Named by the app itself", in orange.
- Approving a **new** connection may answer 403 `step_up_required` (policy `FH_CONSENT_STEPUP`, default on): the page
  mounts its own step-up sheet ("To connect Claude to “School diary”, confirm with Face ID or Touch ID."), then Allow runs once
  more. Cancel leaves the request and both buttons as they were. Reconnecting (`already_granted`) and a connection made
  within 5 minutes of signing in (sign-in in place included) stay one tap.
- A request this browser did not start (403 `forbidden` with "start connecting from the assistant again", the
  `__Host-fh_txn` binding) → "Start connecting again": open the assistant here, or close a link someone sent.

Allow or Deny → `{redirect_url}` (https only, checked) → the hero turns into "Access granted" with a check (or "Access denied"), the buttons fade out, "Returning to ChatGPT…", and after 450 ms `location.assign` sends the window back.
Refusals: 404 → "This request has expired — start connecting again"; 403 from the browser binding → "Start connecting again" (on load or on an answer); any other 403 on load → "This service is off for your family" (the owner gets a link to
"Services"); another 403 on an answer is said in place (it is the CSRF or Origin check); 401 on an answer → sign
in again. The page is served without Cross-Origin-Opener-Policy so the connector window keeps its opener.



### 8.4 Services — `/connect`

Large title, one line of intro, then a card per service (a member sees the enabled ones the owner did not leave them
out of; the owner all the hub offers the family):

- header: module tile, name, description, a status pill — "Working" (green), "Needs setup" (orange), "Not responding"
  (red), "Off" (gray);
- "Connection address": the MCP URL in a `CopyField`;
- the address, the two buttons below and the connections sit in one block that is folded by default (gatekeeper's
  `collapsibleConnect`, v0.8.0): its header is a button with the summary "Connected: Claude" / "Not connected"; it opens
  by itself when the person comes back from an assistant's connect flow, and `/connect?connected#<id>` opens the card
  and its block (`/connect#<id>` opens the card only). The hub builds no such link itself;
- "Connect in ChatGPT" and "Connect in Claude": tinted buttons that are real links (`https://chatgpt.com/plugins`,
  `https://claude.ai/customize/connectors`, a new tab without opener); the click copies the address first and a toast
  says "Address copied — paste it into ChatGPT";
- "Connections": the person's connections (the owner sees everyone's, with names), each with "Disconnect" → an action
  sheet → `DELETE /api/account/connections/{grant}`;
- owner only: "Setup" → the setup sheet, and the switch "On for the family" (optimistic). A module whose
  `GET /api/account` entry says `has_setup: false` (its manifest has no setup field) gets no "Setup" row, no personal
  setup row and never the "Needs setup" pill (its card reads "Working" while it runs); a hub that sends no `has_setup`
  (one that predates it) keeps today's rows;
- owner only, under the switch and also while the service is off: "Who can use it" (shown only when the owner's
  `GET /api/account` module carries `access`, so an older hub has no row), with its value at the end and a chevron: "Whole
  family", "Only you", "You, Bob" / "You, Bob, Dana" (names in the family's order; an id the account no longer lists is
  skipped) or "You and 3 more". A member's payload has no `access`, so a member never sees the row; a person left out
  simply has no card (the hub stops listing the service for them). The row opens the **access sheet**:
  - a single-choice list, "Whole family" / "Selected people";
  - with "Selected people" (folded in with the same motion as the superadmin's families list), the section "People": the
    owner first, ticked and locked (a row of the hub's own: the owner's name, "Owner · always has access", a lock glyph
    and the tick; `role="checkbox"` with `aria-checked="true"` and `aria-disabled="true"`, not a button, so it takes no
    focus), then a checkmark list of the other members. The section's footer: "People you leave out lose their
    connections to this service at once. Their data in it stays.";
  - "Save" (the one primary action) asks for step-up ("change who can use “<name>”"), then
    `PUT /api/account/modules/{id}/access` with `{"mode": "all"}` or `{"mode": "selected", "people": [...]}` (members only,
    never an owner). The answer is put into the cached account, the sheet closes with the toast "Saved". A cancelled
    step-up sends nothing more and keeps the sheet; an error is a toast in the hub's words. The family log reads
    "Service access changed" (`module.access`);
- a module with a personal setup (`setup_scope: person` in `GET /api/account`'s module) switched on for the family:
  everyone, members included, gets their own setup row (the hub refuses a login to one that is not on, the owner's
  too, with 403 `module_off`), titled "My <name>", which opens the setup sheet on their own setup;
- leaving (`GET /api/account`'s `leaving`: `[{id, name, hidden}]`, always present): a personal module the person is
  still signed in to but that is switched off for the family, or hidden from it or one the owner left the person out
  of (both `hidden: true`), gets a row with only
  "Sign out" (the reset below, a PUT with every setup key but the `code` fields' `""`, the keys from the setup GET, which answers
  for such a module too), no form. Once they are out it is gone for
  them; they cannot log in again until it is on (and visible, and open to them) again.
- a member the owner left out of a service sees nothing of it: no card, no tile or icon, no tab; a personal one they
  are still signed in to is only the bare "Sign out" card of a hidden one (below). Every other route answers them as
  for a service that does not exist (404 `not_found`).

**Setup sheet** (`GET/PUT /api/account/modules/{id}/setup`): the module's fields (labels from its `{ru, en}` map), secret
fields with a show toggle. Values never come back: a saved field says "Saved — leave empty to keep", and only
filled fields are sent. A module error (e.g. `invalid_credentials`) shows above the fields; the password is cleared for
a new try. Empty states: no services (the superadmin gets "Install a module"), none switched on yet.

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
- **Setup codes** (`type: code`, CONTRACT.md "Setup codes"): the field shows the answer's `codes[key]` read-only in the
  mono face (the `CopyField` look), with a "Copy" button; its label and `help` as for any field, the step's `note`
  above. A screen reader gets the label and the code spelled out character by character. Without a code in the answer
  the field says it is waiting for one. The sheet never sends a code field's key.
  - **A waiting step** (every field of the step is a `code` field): no "Save"; instead "Check" (a GET of the setup at
    once, the one primary action; it asks for no passkey) and, while the sheet is open and the page visible, a GET of the setup every
    `contract.SetupWaitSeconds` (3 s; none while hidden, one at once when the page shows again). A new code replaces the
    old in place (announced politely); the next step, `configured: true` (the done line) or an `error` follow as for any
    answer, whichever read brought it: a finished wait shows the done line in place, never a toast. A 429
    `rate_limited` during the wait is not an error: the next read waits for `Retry-After`, at most 60 s. After 5 other
    failed reads in a row the reads stop and the sheet says "Couldn't refresh — the code may be out of date." with
    "Try again"; the code stays until an answer says the step changed. The code cannot be selected: "Copy" is the
    only way to copy it. "Start over" stays, as on any step past the first.
- **Footer**: under the last step (or a setup without steps) "The service checks them by itself once you save"; under
  a step before the last "The service checks them on the next step"; under a waiting step what the wait does.
- **Autofill hints** (a field's `autocomplete`, CONTRACT.md "Autofill hints"; each field of the answer carries it when
  the manifest has one): the input gets that token as its `autocomplete`, in place of the `off` and the opt-outs
  above, so a password manager offers the person's saved login for the module's service; `tel` also gets the phone's
  dial pad (`type=tel`, `inputmode=tel`). A field without one stays
  as described.
- **Reset** ("Reset setup" for a family's setup, "Sign out" for a personal one), for
  a configured module: after a confirmation sheet, a PUT with every setup key `""` but the `code` fields', which a PUT
  never carries (the hub refuses one with 400). A personal setup forgets only the
  viewer. The words differ from the card's "Disconnect", which disconnects an assistant.
- **Finished and half-done steps**: a configured stepped setup shows no form, only a done line and the reset; to change
  it the person resets and sets it up again. A stepped setup past its first step and not finished offers "Start over": the same PUT of `""`, without a confirmation, since nothing finished is lost.

**Leaving** (`GET /api/account`'s `leaving`: the personal modules switched off for the family, or hidden from it, or
that the owner left the viewer out of, while the viewer is still signed in to them). The owner's card of a switched-off
one keeps its switch, with "Sign out" / "Sign out" under it. What the account does not list (a member's switched-off
module, a hidden one, one the member is left out of, which comes as `hidden: true`) gets a bare card: the
tile dimmed, the name, a footnote "This service is switched off" ("This service is no longer available" /
"This service is no longer available" when hidden) and "Sign out" only: no pill, address, assistant buttons, switch or
setup row. "Sign out" is the reset's sheet and step-up, with its own text: signing in again waits until the service is on.
The card has no form, so the app reads the setup for its keys first, then sends every one but the `code` fields' `""`; the account is read
again and the card goes. A login while the service is off (403 `module_off`) reads "This service is switched off: you can't sign in to it now.". A member sees a bare card through the gatekeeper page's `Resource.listed`.



### 8.5 Family — `/account`

Large title = the family's name. Sections: you (avatar, name, role, "Hub administrator" for the superadmin); "People" —
members ("(you)" marks you) and open invites ("Invite · expires in 20 h"); the owner taps a person to remove them
(step-up) or an invite to revoke it, and "Invite to the family" opens the invite sheet; "Sign-in" → passkeys; "Language and appearance"; "Family log"; "Sign out"; for the owner "Delete everything".

- **Invite sheet**: their name → "Create invite" (step-up) → the QR code, the link with copy, the share sheet, and
  "Single-use link, valid until …".
- **Passkeys**: rename, remove (step-up; never the last one; the sheet warns and the toast says that the other devices
  were signed out, the hub ends their sessions), add one more (step-up). Below, "Sign out other devices" (a red
  centred row with a footnote: a lost phone, someone else's computer) → an action sheet → step-up →
  `POST /api/me/sessions/revoke` → "Other devices are signed out".
- **Language** (this browser only) and **Appearance** (dark, light, match system): checkmarked lists that apply at once.
- **Family log**: grouped by day, a sheet with the whole entry; "Show more" pages by `before`. A member gets only
  their own entries from the hub, so for them the row and the page are "My activity", with one line saying
  that the owner sees the whole log.
- **Delete everything**: what goes (the people, passkeys, connections, every service's data, listed per service), the family's
  name typed to unlock the red button, step-up. A module that fails (502 `upstream`) is named and the button becomes
  "Try again"; success ends on `/account/deleted`, a farewell outside the shell.


### 8.6 Appearance and language

Dark by default; the choice is in `localStorage` (`fh.theme`), applied before the first paint. The language is the
person's choice in this browser (`fh.lang`, Family → Language), else the first browser language that is one of the 14, else English; it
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

### 8.7 Admin — `/admin` (superadmin)

- **Families**: name, people, services on, since when — names and counts only ("the administrator never sees families' data").
  "Create a family" → name and owner → step-up → the owner's invite link (QR, copy, share). A family's sheet deletes it
  after its name is typed (step-up; never your own).
- **Modules**: tile, name, state dot, version, "in 2 families"; "Install a module".
- **System**: "Allowed repositories" (read-only, with the server command to change it), "Hub log", "Alerts" and
  "Resources" (a red dot with the count of resource alerts).

**Resources** (`/admin/resources`, look A «Хранилище»): four sections, «Обзор · Модули · Диск · Семьи», as a sub-tab
bar right above the main tab bar on a phone and a segmented control under the title from 1024 px; `?tab=` keeps the
section. Обзор: the server's memory, CPU and disk as bars and the hub as a whole; Модули: an accordion per module (core
first) with its containers against their own limits, a worker named by its person in the person's colour, the hour's
sparkline only where it moves; Диск: the disk by kind, «Можно освободить» and «Освободить место» (a sheet → step-up →
the job → what it freed), the modules on disk (image, database, files) and the hub's core; Семьи: each family's bytes
by module from the modules' usage reports, the shared bytes, and the modules that do not report. The live sections
poll every 2 s while visible, the disk on open and every 60 s. A container's memory is what it holds without the file cache the kernel
can drop, cgroup `memory.current − (file − shmem)`: tmpfs and `/dev/shm` count. The deployer samples every 10 s, and
every 2 s for 30 s after a read that watches (`GET /v1/resources?watch=1`, which the hub sends only for the page's live
poll, `GET /api/admin/resources?watch=1`; the admin row, the alert checks and a module's block do not). Memory and disk: under 10 МБ with one decimal, then
whole МБ, from 1 ГБ ГБ with one decimal; CPU one decimal, «< 0,1 %» below; ≥ 75 % of a limit amber «близко к лимиту»,
≥ 90 % red «у лимита». The API: `GET /api/admin/resources[?history=1]`, `GET /api/admin/resources/disk`,
`POST /api/admin/resources/disk/clean` (step-up, 202 with the job, 409 `busy`), `GET /api/admin/modules/{id}/resources`
for the «Ресурсы» block of a module's page; 503 `deployer_unavailable` while the deployer cannot answer. The resource
alerts come from `GET /api/admin/alerts?kinds=all` (`kind` `memory` or `disk`; the plain call keeps to the module
alerts, which the released apps read).

**Install or update** (`/admin/deploy`, `?module=<id>` prefills an update): the repository (`owner/name`, the
`github.com/…` form or a link; a module is always the repo's root), the branch, tag or commit → "Check" →
the deployer's plan. The placeholder is a neutral `owner/repo`; "Check" is off while the repository is empty, and
the repository is judged only when it is pressed (typing clears the verdict); "Change the source" comes back with
what was typed. Each step starts scrolled to its top, no field takes the focus on a phone, and a field's blur nudges
the viewport back where iOS left it after its keyboard (WebKit bug 300523: the nav bar and the large title end up
under the status bar). While it runs
the page shows the elapsed time (a plan fetches the repo and can take minutes; there is no client timeout). The plan
shows the module (tile, name, id, version, description), the findings (fatal in red, warnings in orange), "What's inside"
(the commit, tools read/change, data, background processes, internet access, setup fields) and password
fields for the manifest's secrets. Not allowed → the `deployer allow add` command. "Install “X”" (step-up) → the
job: a `StepList` of its steps in words, the build log under "Build log", steps after a failure marked "not run". Success → "Open the module"; failure → "Try again" or "Close" (a failed first deploy leaves no module).

**An update** (`?module=<id>`) skips the form: it plans the latest release tag at once (the allowed branch of
a repo without release tags; the form at `main` when the deployer cannot tell, after a skeleton while it is asked).
Under the module's name the plan shows "v1.0.0 → v1.1.0" and the commits below it (`0655544 → 5a664dc`, 7 characters,
as git abbreviates). A plan of the commit that runs shows "The latest version is already installed" with a green check and the
running tag and commit, no install button and no secret fields; "Change the source" (tinted then) stays for a branch,
tag or commit by hand, with the same rule.

**A module** (`/admin/modules/:id`): header (tile, name, state pill, version); "Source" (repo link, commit, when;
the folder only for a module still deployed from one by an earlier hub); "Access" ("Who can use it" → all families or a
checklist of families, step-up; "On in families"); "Admin" ("Update", "Secrets" — the names the deployed
version's manifest declares (`secrets` of `GET /api/admin/modules`), write-only; "Stop"/"Start",
"Roll back to the previous version", each confirmed and with step-up); "Delete" — the sheet makes the superadmin choose
"Keep the data" or "Erase the data" explicitly. Every action shows its job in a sheet.

The update row comes from the deployer's release check (`GET /api/admin/modules/{id}/release`): an update is
"Update: v1.0.0 → v1.1.0" (blue tile, chevron, to the update) with a second row "What's new" ↗ to the release on
GitHub; the latest version is "The latest version, v1.1.0, is installed" (green check, no link, the title wraps) with a small
plain "Check again" that reads the repo again; a repo without release tags names commits ("Update: 0655544 → 5a664dc", "The latest version is installed (commit abcdef0)"). While the deployer is asked the row is the plain "Update"
with a small spinner, and when it cannot tell, the plain "Update" of before.

**A module's sessions** (a module that declares workers, `workers: true` of `GET /api/admin/modules`; the page asks no
other module, which would answer 404): `GET /api/admin/modules/{id}/workers` answers
`{"limit": 3, "max": 4, "workers": [{"id": "w-…", "worker": "browser", "family": "Our family", "person": "Alice",
"color": 1, "since": "…", "state": "running", "hold_until": "2026-12-22T12:00:00Z"}], "kinds": […]}`: names, never
ids; `color` is the person's `contract.PeoplePalette` index in their own family's order (`null` for a person who is
gone); `hold_until` is the module's hold (`workers.hold`) while it is ahead, else `null` ("stays open until 13:00"). `PUT`
`{"limit": N}` and `POST …/{wid}/stop` take step-up; a stop answers 202 and the worker goes within 30 s.



### 8.8 Global states

- **Hub offline**: a banner under the nav bar ("The hub is offline"), cached content dimmed and inert, retries at 2, 5,
  10 s and then every 30 s, and at once on `online` or when the tab comes back.
- **Session expired**: §7.
- **Step-up sheet**: the platform glyph, "Confirm it's you", "To {{action}}, confirm with Face ID or Touch ID.",
  "Confirm", "Cancel".
- **Not found**, **no access** (a member on `/admin`): an error state with "Go home".


### 8.9 A module's tab — `/tab/:id`

A module that declares `tab` in its manifest (CONTRACT.md "Tabs") and is on for the family has a screen for everyone who sees
the service. The tab sits before "Services" only for a person who pinned it: each person's own "Show in tab bar" switch on
the service's card (`PUT /api/me/tabs/{module}`, off until set; `pinned` on the account payload's `tab`). A hub payload
without `pinned` (no tab pins) puts every tab in the bar, as before. The tab's own look: the manifest's icon (`web/src/lib/tabs.ts` maps the names of `docs/snippets/tab-icons.json`
to lucide icons, and a test checks the map against that file) and its label in the language the person reads, else
English (added to i18next at runtime as `moduletab.<id>`). With such tabs `/` opens the first of them. The tab bar of a
phone shows four and "More", the sidebar all.

The page asks `GET /api/account/modules/{id}/tab?lang=<UI language>` and draws the document the module wrote:

- `title` as the large title (else the tab's label); the title wraps instead of ending in an ellipsis;
- each section a grouped list with its `title` as the header and its `footer`; a section without rows is not drawn;
- each row the design's own `Row`: the emoji in front, the title with its badge after it (tones `neutral`, `accent`,
  `success`, `warning`, `danger` in the status colours, with the `--*-text` variants for the words), the subtitle under
  it, the detail at the end;
- **every string is a React text node.** Markup in a module's words is shown as it is; nothing is parsed or set as HTML;
- a row with a `url` is a button with an "open" glyph: a tap opens an action sheet "Open this link?" that names the host
  ("example.com opens in a new tab."), and "Open" opens it once in a new tab (`noopener,noreferrer`). Only
  `https` with a host is ever offered;
- a row with `actions` has a "…" button: it opens a sheet that lists the actions (the destructive ones red). An action
  with `confirm` asks its question first, in an action sheet (red for the destructive style), then runs;
- an action is `POST …/tab/action?lang=` with `{section, row, action}`. 200: the document of the answer replaces the old
  one (without one, the page reads the tab again) and `toast` is shown; 422 `action_refused`: the module's own sentence
  as a warning toast; any other error: the hub's words (`error.<code>`), and a 403 or 404 reads the tab again.
- the document's own `actions` (at most 2) are buttons in the page's header, right under the large title; one is posted
  like a row's with `{"section":"","row":"","action":"<id>"}` (its `confirm` question is asked first, as for a row);
- an action with `form` (CONTRACT.md "Forms") opens that form in a sheet instead of being posted (below).

**Forms** (the routes the web app and the iPhone app call; the app with its `Authorization: Session` header):

- `GET /api/account/modules/{id}/forms/{form}?lang=<tag>&section=<id>&row=<id>&action=<id>` (the action that opened
  the form; `section` and `row` empty for a document action) asks the module (`GET /hub/v1/forms/{form}`) and answers
  the manifest's form merged with the module's state, every text per language as in the manifest:
  `{"id","title":{…},"description":{…}?,"submit":{…}?,"fields":[{"key","label":{…},"type","required","seal"?,"autocomplete"?,
  "options"?,"value"?,"help"?}],"key":{…}?,"notice"?,"device":{"agree":[…]}?,"bundle":{"form","value"}?}`. `bundle` (the app's session only) is a stored bundle the
  module offers for the sealed prefill (CONTRACT.md "Sealed prefill"), passed when its shape is right, else dropped.
  `help` is the manifest's help line per
  language; a people field's `options` carry the hub's `color` (CONTRACT.md "People on a row"). `value` is the module's prefill of a `text` or
  `datetime` field; `seal` is the manifest's, when set; `key` is there while the form has a field sealed to the
  module. `device` comes only to the app's session and only for a form with a field sealed to the device: `agree` is
  the key ids (`confirm.KID`) of the agree keys of the person's iPhones, sorted, `[]` for none; the hub takes a bundle
  sealed to one of them. The app seals to its own key, never to one it is sent (these are ids, not keys); when its own
  key's id is missing it asks the person to set the phone up for confirmations, before anything is typed. It shares
  the tab's read limit (60 a minute, burst 20): one bucket for the tab and its forms. A query without `section` and
  `row` is a document action's (they are empty).
- `POST /api/account/modules/{id}/forms/{form}?lang=<tag>` with `{"values":{…},"section","row","action","bundle"?}`: sealed
  values sealed in the page with the form label (`seal(key, value, {module, account, person, form, field})`), never
  a plaintext; a `datetime` value as RFC 3339 with the device's UTC offset (`2026-12-12T09:00:00+01:00`, seconds
  optional). A field left out is not sent; `""` is an empty value. The body is at most 256 KiB. The iPhone app adds
  `"bundle"` for a form with fields sealed to the device (CONTRACT.md "Sealed to the device"): the hub takes such a
  form only from the app's session (a browser's: 403 `device_required`, before the body is read), never a value of a
  field sealed to the device in `values`, and a bundle only for such a form, of the bundle's shape and size, a 64-byte
  signature included (`confirm.ValidBundle`; only the phone can verify it), with room for the submission's non-empty
  `text` fields it binds (`confirm.BundleHolds`),
  and sealed to the agree key of one of the person's iPhones (`notify.Service.HoldsAgreeKey`); then it passes the
  bundle to the module unchanged. It cannot open a bundle: the phone compares the bound values exactly, with the
  confirmation's `expect`. 200: `{document?, toast?, confirm?}`, handled like an action's answer; the sheet closes
  (the iPhone app: or turns into the confirmation `confirm` names, below).
- Errors: 400 `invalid` (an unknown key, a value above 4 KiB, a sealed field not sealed, a `datetime` that is not RFC
  3339 with an offset, bad ids, a value of a field sealed to the device, a bundle the hub does not take), 403
  `module_off`, 403 `device_required` (a form with a field sealed to the device, from a browser), 404 `not_found` (no
  such module for the family, no tab, no such form, or a person the owner left out of the module: for them the 404
  comes before `module_off`, before the body is read and before the module is asked), 422 `form_refused`
  `{"error":"form_refused","message","field"?,"code"?}` (the module's sentence at `field`, or above the fields;
  `code` `key_expired`: the web app reads the form again for the new key and sends once more, without asking for the
  sealed values again; refused a second time, the module's sentence shows at the field and the sealed ones are empty), 429
  `rate_limited`, 502 `upstream`. A 422 can come on the GET too (the module will not open the form now): the sheet shows its
  `message` and no form. The POST runs the CSRF checks and the per-person write limit, as an action does.
  The hub logs and audits no value.
- The sheet: the form's title, its description, the fields as the setup form draws them (the same input: `text`, `secret`,
  `sealed` and `datetime`, a date-time picker in the browser's time zone that shows the prefill in local time and sends
  RFC 3339 with the offset, e.g. `2026-12-12T09:00:00+01:00`) with their `autocomplete`
  (an input's `autocomplete` attribute; on the iPhone its `UITextContentType`), the `notice` above them, and the
  submit button (`submit`, else "Save"), disabled while a required field is empty. A `datetime` field is a date-time
  picker (the web's `datetime-local` input, the iPhone's `DatePicker` with date and hour and minute) in the person's
  own time zone: a prefill is shown converted to it, and the value sent carries that zone's offset for the picked
  moment. A field of an unknown `type`, or with a `seal` other than `module` or `device`, makes the sheet say "Update
  the app" (the web: "Update needed: reload the page") and send nothing; a field with `seal: device` makes the web
  sheet say "Use the Family Hub app on your iPhone" and send nothing, not even the form's other fields (the iPhone app
  fills such a form and seals its fields to its own key, docs/PUSH.md "Forms sealed to the device"). An unknown type or seal anywhere in the form
  wins over it: "Update needed". A setup step never takes `seal: device`, so there it stays "Update needed". The setup sheet follows the same rule for the fields of its step, and takes a
  `datetime` there as unknown (forms only).
  A sealed value is bound to its form: the form label `fh-sealed-form/v1|…` (`web/src/lib/sealed.ts` `sealForm`, checked
  against `docs/snippets/sealed-form-vector.json`), never the setup label. On a form's `autocomplete` token the
  sealed field drops its password-manager opt-outs; without one it keeps them.

The tab loads again on focus and every `refresh_after` seconds while the page is visible (TanStack Query, no polling in
the background). States: skeleton after 150 ms; the module's `empty` state, else "Nothing here yet", when no section has
a row; an error with "Try again" (502 `upstream` reads "The service didn't answer"); the offline banner of §8.8. A module that is
gone or has no tab is the not-found page, a module switched off for the family (403 `module_off`) says "Service switched off",
and the tab leaves the bar with the account's next load. The tab, its actions and its forms answer a person the owner left
out of the module 404 `not_found`, as for one that does not exist, switched off or not: their open page is the not-found
page.

#### The row, the page, the section page and the form sheet

Every element below is generic: any module's document gets it from the contract's fields (CONTRACT.md "Tabs" and
"Forms"), and nothing in the hub or the apps names a module. The iPhone app follows these numbers (1 pt = 1 CSS px of
the 440 pt mockups); the web mirrors them with its own tokens. Light mode uses the system's light equivalents of the
dark values.

- **The row.** System insets (14.5 pt vertical, 20 pt horizontal), at least 52 pt tall; the leading slot is centred on
  the text, 12 pt before it: an `emoji` on a 42 pt tile (radius 10.5, the emoji at 26 pt, `tertiarySystemFill`) or a
  `lead` on a 30 pt tile (continuous radius 7.5). A monogram fills the tile with its palette colour (`light` / `dark`)
  at 16% (light) / 22% (dark) and draws the letters in 15 pt semibold rounded in that colour; an object symbol sits in
  its tone on the neutral tile (`tertiarySystemFill`; neutral is the secondary label colour, accent the accent); a
  status symbol is drawn bare and filled, in its tone. A section with any emoji or lead gives every row the leading
  column. The separator starts where the text starts. Title: 17 regular, at most 2 lines, line height 22. Meta line,
  10 pt under the title, one line with an ellipsis: the detail 15 medium with tabular digits, " · " in tertiary, the
  subtitle 15 regular, both in `Label2` (the web's `--label-2`: rgba(60,60,67,0.75) light, the system secondary dark).
  The badge: 12 semibold, a 17.3 pt capsule, padding 0/7, 6 pt after the text. People: the meta row grows to 24 pt,
  12 pt under the title, the pills at its trailing end at least 8 pt from the text; a pill is 24 pt tall, padding
  2/8/2/2, radius 12, filled #2C2C2E on the dark card (`tertiarySystemGroupedBackground` in light), a 20 pt circle in
  the person's colour (`light` in light mode, `dark_solid` in dark, from the hub's `color`, else the id's) with an
  11 pt bold white initial, 5 pt, the name 13 medium; 6 pt between pills. Three or more people: the overlapped
  circles and "N people"; pills that do not fit move to their own line. A row with a `tap` whose lead has
  tone `accent` draws its title in the accent colour (an action row).
- **The "⋯".** Only on rows with actions and no `page`, `url` or sole `tap`: `ellipsis` 17 medium in the secondary
  label colour, centred, a 44 pt target; a tap anywhere on such a row opens the same menu, anchored to the row. Menus
  and context menus carry each action's `icon`, with a divider before the destructive ones. The leading swipe is the
  first non-destructive action (icon and title, accent; a full swipe runs it when it has no `confirm` and no `form`);
  the trailing swipe holds the destructive ones in red.
- **Header actions** with an icon are 44 pt glass circles with a label-coloured glyph; section headers keep the
  system's default.
- **Preview and the section page.** A section with `preview` > 0 and more than `preview + 1` rows draws its first
  `preview` rows, then a row "Show all (N)" (a `body` label with a grey chevron, the leading slot empty, at least
  44 pt). It opens the section page: the section's title inline, the back button, a search field on top that filters
  the rows on the device by title, subtitle and detail, every row with the same look, actions and pages, and the
  section's footer; it reads the same document, so refreshes and actions apply. On the web it is
  `/tab/:id/section/:section` (and `/module/:id/section/:section`).
- **The row page.** A 64 pt header tile (the emoji tile, or the lead: a monogram at 30 pt, a symbol at about 30 pt;
  radius 16), the title in large bold, a secondary subtitle and the optional badge. The first action is a full-width
  50 pt tinted-glass button (the accent at about 22% over the glass, accent label and glyph), the others neutral
  glass with a label-coloured title, each with its icon before the label; while one runs, it shows a spinner and every
  button is disabled. Facts are a card of label (17 regular) and value (17, secondary); the destructive action is a
  52 pt card row of its own at the bottom with centred red text. "Edit" is a glass capsule at the top right, back a
  glass circle; the page refreshes by pulling.
- **The form sheet.** ✕ closes (asking "Discard changes?" when something changed); ✓ submits, icon only, the form's
  `submit` word as its accessibility label, accent when enabled, dimmed when not (an edit form keeps it disabled until
  something changes), a spinner while saving with the list disabled. The description is the first section's header
  (at most 2 lines). Fields are stacked rows (the label 15 secondary, 2 pt, the input 17), 64 pt, the list's
  separators; date-time and choices of more than 3 are settings rows, 3 or fewer a segmented control in the row.
  Placeholders: "Required" / "Optional"; a `url` field "example.com". A field's `help` is a 13 pt tertiary line under
  its input and its accessibility hint (web: `aria-describedby`). Fields sealed to the device get a card of their own
  whose footer says the data stays on this iPhone and each use takes Face ID. Errors focus and scroll to the field,
  with a haptic, an announcement and a danger-coloured label. A form whose only field is a required `text` field with
  `scan: qr` opens on the camera (code entry: grouped 4×4, A–Z and 2–7, submits at 16 characters); camera denied or
  VoiceOver on, it opens on code entry.
- **A confirmation in place.** When the answer of a form or an action carries `confirm` (the hub's id of an open
  confirmation, passed to the app's session only, CONTRACT.md "A confirmation in place"), the iPhone app opens it at
  once under R1–R9 and shows no toast: in the form's own sheet only a pairing that matches the code this sheet sent
  (compact: the hub's label of the module, the app's sentence with the receiver's name, what pairing grants), anything
  else as the standard sheet after closing the form. Face ID starts by itself only under R8. Without `confirm` the
  sheet waits up to 10 s only for an item that passes R1, R4 and R5, else closes with the toast. The web never gets
  `confirm`.
- **The sealed prefill.** A form read that carries `bundle` (the app's session only, CONTRACT.md "Sealed prefill")
  opens, after one Face ID, with its device-sealed fields filled, under "Opened with Face ID. Stored only on this
  iPhone."; masking, the background rule and the fallbacks (an "unchanged" placeholder and one reason line) are the
  contract's.

#### Tab pins

Which module tabs sit in the person's own tab bar is the person's choice, kept on the hub so the web app and the
iPhone app agree. A pin never set is off.

- `GET /api/me/tabs` → `{"modules": [{"id": "notes", "name": "Hello notes", "pinned": false}]}`: the modules the viewer
  sees among the family's services (visible to the account, switched on, and not one the owner left the viewer out of)
  that declare `tab`, sorted by id, each with the viewer's own pin. An empty list is `{"modules": []}`.
- `PUT /api/me/tabs/{module}` with `{"pinned": true}` (or `false`) → 204. A module the viewer does not see (hidden from
  the account, switched off, left out of, gone) or one without `tab` is 404 `not_found`, the same answer for all; a body that is not a
  JSON object with a boolean `pinned` is 400 `invalid`. Unknown fields are ignored.
- `GET /api/account` gains `"pinned": <bool>` inside each module's `tab` object (the viewer's own pin; false when never
  set), for every module that declares a tab, switched on or not, so a client that already reads the tabs from the
  account payload needs no second request.
- Discovery (`GET /.well-known/family-hub`) says `"tab_pins": true`. A client facing a hub without the key shows every
  module tab, as before.
- Discovery also says `"tab_pages": true` (the hub serves `GET /api/account/modules/{id}/tab/page`, a row's own page)
  and `"form_fields": ["textarea","emoji","choice","people"]` (the form field types it validates), both since v1.13.0
  ([docs/CONTRACT.md](CONTRACT.md#row-pages)). A client facing a hub without them opens no row's page and draws no form
  with those types.
- Since v1.25.0 discovery says `"tab_etag": true`, `"tab_pages_batch": true` and `"tab_action_page": true`
  ([docs/CONTRACT.md](CONTRACT.md#revisions)): the tab, a row's page and a form carry `ETag: "<rev>"` and answer 304 to
  an `If-None-Match` that names it (`W/` taken); `GET /api/account/modules/{id}/tab/pages?row=<section>/<row>[/<rev>]`
  answers the pages of up to 20 rows in one tab read; `page=1` on an action or a form submission with a row attaches
  that row's page (`page`, `page_rev` or `page_gone`), and every answer with a `document` has its `document_rev`. The
  apps keep the revs in memory only, next to their copy of the document; the answers stay `no-store`. A client facing
  a hub without a key keeps today's flow for that part.

Like the notification switches, these are `/api/me` routes: any session of the person (the browser's cookie or the
app's `Authorization: Session`), the CSRF checks and the per-person write limit on the `PUT`. Pins are not audited. The
pins of a module the family switches off stay and come back when it is switched on again; deleting the person, the
account or the module (with its data) deletes them. Leaving a person out of a module drops their pin of it at once;
picked again, they see the tab unpinned and pin it again.

The service's card (inside its collapsible card, for everyone who sees the service) has "Open" and the "Show in tab bar" switch.
"Open" goes to `/tab/:id` while the person pins the module, else to `/module/:id`: the same page and document without a tab, under
"Services" with "Back". The switch is optimistic and goes back with a toast when the hub refuses. `/tab/:id` of a module the person
does not pin moves (replace) to `/module/:id`, so an old link keeps working.

#### Bundle choices

The bundle is one connector that carries the tools of several services. Which services go into it is the person's
choice, kept on the hub per (account, person) in `bundle_choices` (`core.BundleStore`, `internal/bundle`): `modules`, the ticked ids, and `seen`, the ids the card showed when the person
last saved, both sorted, with `updated_at`. A person who never chose has no document.

- **Candidates** are the modules that are running and that `ModuleRegistry.May` allows the person: visible to their
  account, switched on, and not one the owner left them out of.
- **Set up** is what the module's status answers for the person (`configured`, the call of
  `GET /api/account/modules/{id}/status`, with the status timeout of the hub's module caller). A module whose call
  fails or times out is *unknown*: it is never counted as set up, but it is not known to be broken either. A failed
  probe is kept for at most 5 s and never as set up.
- **Shown** on the card are the candidates that are set up, and the candidates the person ticked even when their setup
  broke later. A ticked service is flagged `needs_setup` only when the module answered `configured=false`; a ticked one
  whose probe failed or timed out is shown as usual, unflagged. Flagged services stay on the card to be unticked, and
  stay in the bundle. An unticked service that is not known to be set up (not set up, or unknown) is not shown.
- **Selected:** after a save, the ticks. Before the person ever saved, every shown service (the default: everything
  ticked). **New:** the person saved before, the service is shown, and it is not in `seen`; it comes unticked.
- **The bundle now** (`Selection.Effective`): for a person who saved, the ticks that are candidates, with no call to any
  module, as it is read on every MCP request. For a person who never saved, the default is worked out once (the
  candidates that are set up) and stored at once, with `modules` and `seen` both equal to it; of two calls racing for the
  first time the first stored choice wins, and a save is never overwritten by a default.
- **Save** (`Selection.Save`, and `Selection.Update`, which the API calls) replaces the ticks: an id that is not shown is refused (`bundle.ErrNotShown`) and nothing
  changes; `seen` becomes the ids shown. It returns the services added to the bundle (ticked now, not in the bundle
  before) and the ones removed, and with `mayAdd` false it refuses a list that adds any (`bundle.ErrAdds`, nothing
  saved): the API asks for a step-up that way. The modules' status calls come first; the choice is then read again,
  decided on and saved in one transaction, so the refusal is measured against the choice the save replaces. Ticks of
  services that are not candidates now (stopped for an update, switched off, the person left out) are not on the
  card; a save keeps them, so they come back with the service.

Deleting the account or the person deletes their choice, in the same transaction; removing a service (its data kept
or wiped) and a service the deployer forgot pull it from every choice (`BundleStore.DeleteModule`), so a service that
comes back under the same id comes unticked and new. A wipe also pulls its tab pins.

**The account API of the card.** Any signed-in person of the family, a member as much as the owner, reads and writes
only their own ticks; the routes take no person or account id. Both are `/api/account` routes, so a session (the
browser's cookie or the app's `Authorization: Session`), the CSRF checks and the per-person and per-account write limits
apply as to every other account write.

- `GET /api/account/bundle` is the card. It is a route of its own and not part of `GET /api/account`: the card asks
  the modules whether they are set up for the person, and the payload every screen loads must never wait for a module
  (`GET /api/account` carries no `bundle` and makes no module call). A client facing a hub without the route gets a 404
  and draws no card. The answer:

  ```json
  {
    "name": "Family Hub",
    "mcp_url": "https://hub.example.com/mcp/all",
    "saved": true,
    "modules": [
      {"id": "notes", "name": "Notes", "icon": "3f9a1c2b7d4e5f60", "selected": true, "new": false, "needs_setup": false}
    ]
  }
  ```

  `name` is the connector's name in the assistant («Family Hub»); `mcp_url` is the hub's public URL and `/mcp/all`;
  `saved` is `Card.Saved`. `modules` are the shown services (above), sorted by id, and `[]`, never `null`, when nothing is
  shown: the card's own rules (at least two services, nothing ticked) are the UI's. Each row is `selected`, `new` and
  `needs_setup` as defined above, with the module's `name`; `icon` is the content hash of its icon, the one
  `GET /api/account/icons` gives, and is left out for a module without a valid icon (the picture is
  `/api/account/icons/{id}?v=<icon>`, which a person who sees the row may fetch). A store failure is a 500 `internal`
  (the client tries again); the answer is never cached (`no-store`).
- **Status answers are kept** (`internal/bundle`, in memory): per (account, person, module), 30 s for what a module
  answered, at most 5 s for a probe that failed or ran out (kept as "not set up", so a module that is down is not hammered
  and a failure is never read as set up), at most 4096 entries. The card and the default of a person's first bundle call
  read it; `Selection.Update` never does (what a save stores rests on fresh answers) and drops what is kept for the
  person afterwards. Each probe of the card is bounded by 5 s (`Deps.CardProbeTimeout`; the caller's own 10 s status
  timeout stays for everything that stores): a module that does not answer in time is unknown for that read (never set up, never flagged `needs_setup`).
  So a person who sets a service up sees it on the card within 30 s, or at once after their own save.
- `PUT /api/account/bundle` with `{"modules": ["notes", "photos"]}` replaces the person's ticks (`Selection.Update`) and
  answers 200 with the new card, the same object as the GET. `modules` is required: `[]` unticks everything, a missing or
  `null` list is 400 `invalid`, as is a malformed id, more than 100 ids, or an id that is not on the person's card:
  unknown, stopped, off or hidden for the family, not one the person may use (the owner left them out), or not set up
  and never ticked. The answer then is the hub's usual `{"error": "invalid", "message": ...}`, and nothing is saved. A
  change that **adds** a service to the bundle they have now (`Selection.Effective`, which for a person who never saved
  is the default, everything set up) needs a fresh step-up: without one it is 403 `step_up_required`, nothing is saved
  and the client steps up and sends it again. A change that only removes, or changes nothing, needs none. Order does
  not matter and duplicates are dropped. A person who never saved can save the default as it is with no step-up.
- Every change of services is audited as `bundle.update` in the family's log: the actor and the target are the person,
  and `detail` has `added` and/or `removed`, the module ids, comma-separated, sorted, and nothing else (and the actor's
  name the audit stamps on every entry). A save that changes no service appends nothing.
- A person's connections are the same as any other's: `GET /api/account/connections` lists a grant of the bundle with
  `"resource": "all"`, and `DELETE /api/account/connections/{id}` revokes it. The server never names the resource: the
  client shows «Family Hub» for `all`, as it shows a module's name for a module's id. A grant of `all` is never a missing
  module: nothing in the hub joins grants to the module list. Removing a module, or leaving a person out of one, revokes
  grants of that module only; the bundle's grant stays, and the door narrows what it reaches on the next request.

### 8.10 Notifications and calls — `/account/notifications`

On "Family", between "Sign-in" and "Language and appearance", the gatekeeper's `AccountSection` slot shows one row, "Notifications and calls", only when `GET /api/me/notify` says `push: true` or the person has devices (docs/PUSH.md): a hub without a push
relay shows nothing. The page:

- an intro line: calls ring the phone and the watch, notifications arrive as ordinary banners (a different line when the
  hub sends nothing);
- one card per service of `modules` (the services the person may use: one the owner left them out of is not there, and
  leaves the page on its next read), named after it, with only the switches of the kinds it declared: "Notifications" for
  `alert`, "Calls" for `call`. They are optimistic like the services' switch: `PUT /api/me/notify/{module}` with the one
  kind that changed, and a refusal puts the switch back and says the hub's words. A switch never set reads on. A
  service that declares `confirm` also has a switch for it, which only mutes the push of its confirmations (they stay in
  "Confirmations", §8.11): a client that knows the kind draws it ("Confirmation requests", hint "Off: no notification;
  they wait under Confirmations"), one that predates it draws a service with only `confirm` not at all;
- "My devices": one card per device (`iPhone`, `Apple Watch`, with "Last used …" and when it was added), with
  "Ring this device" (`PATCH /api/me/devices/{id}`), "Test call" and, for a device with an alert token,
  "Test notification" (`POST …/test`; the hub allows 5 in 10 minutes, then 429 reads "Too many tries"), and
  "Delete" (an action sheet, then `DELETE`). The web registers no device: only the iPhone app does. A device that has
  [device keys](PUSH.md#device-keys) (`keys` in its JSON) also shows two read-only rows, "Signing key" and "Encryption
  key", with their fingerprints (four groups of four characters, in a fixed-width face and always left to right); a
  device without keys shows none;
- empty states: no device ("Install the Family Hub AI app on your iPhone to get notifications and calls."), and
  no service that notifies. The large title wraps, as the title is long for a phone.

### 8.11 Confirmations — `/account/confirmations`

A module's confirmation (CONTRACT.md "Confirmations") is a question that a person answers with a decision. The web app
shows the viewer's open ones (`GET /api/me/confirms`, docs/PUSH.md "Session routes"), newest first. The list
follows the person's access: a confirmation of a service the owner left them out of is not in it, leaves the screen
on the next read, and Approve or Deny on a card still shown reads "This request is gone." (404):

- **Where it shows.** While at least one is open, "Family" carries a dot in the tab bar and a row "Confirmations" (an
  orange tile, "Waiting for your answer", the number of open ones) between "Sign-in" and "Notifications and calls". With
  none open, or on a hub that has no such route (404), there is neither. The list is read again every 15 s while the
  page is open; a confirmation past its `expires_at` is dropped from the screen at once (the hub drops it a little later).
- **The page** has an intro line and one card per confirmation, headed by the hub's label of the service (`module_name`: its name, then its id, "Vault · vault"): the
  title, its lines (up to six), a "Code" row (the short code the requesting side shows too; the person compares the
  two), "Receiver: <name>" with "Fingerprint: <groups>" when it names a receiver, "Expires in …" under the card, and the
  buttons. No confirmation: "Nothing to confirm". A failed read: the error state with "Try again".
- **Deny** is on every card and works from any session: `POST /api/me/confirms/{id}` `{"decision":"denied"}`, no passkey.
- **Approve** is drawn only for a confirmation the hub marks `web` (`requires: any`, no bundle). It sends
  `{"decision":"approved"}`; the hub answers 403 `step_up_required` unless the passkey is fresh, and the step-up sheet
  ("To approve a request from <service>, confirm with Face ID or Touch ID.") asks once and the same request is sent again.
  Cancelling the sheet sends nothing more and keeps the card. A confirmation that is not `web` has no Approve button and
  says "Approve on your iPhone in the Family Hub app."; the web never offers it, whatever else the document says.
- **Refusals** read as toasts and the list is read again: 409 `decided` "This was already answered.", 410 `expired`
  "This request has expired.", 404 "This request is gone.", 403 `device_required` "Approve on your iPhone in the Family
  Hub app.". Anything else shows the hub's words for its code.
- On success the card leaves the list and a toast says "Approved" or "Denied".

### 8.12 Tunnels — the API of the tunnel card (no screen yet)

The tunnel card is one component for the superadmin's hub tunnel (Admin) and a family owner's own (Family); its screens
wait for approved mockups. Both call the same routes under their prefix, `/api/admin/tunnel` (superadmin) and
`/api/account/tunnel` (owner; a member gets 403 `forbidden`). What the hub checks and keeps is in SECURITY.md
"Tunnels".

| Route | Body | Answer |
|---|---|---|
| `GET …` | | 200 the state below |
| `PUT …/profile` (step-up) | `{"conf": "<the .conf text, from a file or a QR code>"}` | 200 the state; 400 `invalid_profile` with `problems`. A new profile in place of another waits until the workers through the tunnel are gone (at most 45 s) |
| `DELETE …` (step-up) | | 204: the profile, switches, rows and events go, once the workers through the tunnel are gone (at most 45 s) |
| `PUT …/settings` | `{"kill_switch": true}`: the general settings hold only the kill switch | 200 the state; 400 `invalid` without `kill_switch` |
| `PUT …/modules/{id}` | `{"on": true, "kill_switch": null, "lan": true}`: the row, whole; `on` is required; `kill_switch` `null` or absent is the default; `lan` `true` opens the home network for this module, `false` or absent keep it closed | 200 the state; 404 for a module the tunnel may not route; 403 `step_up_required` when the module's route would reach the home network where it did not before; 409 `too_many_routes` for a new row of the hub's tunnel when the server routes as much as the deployer takes |
| `POST …/check` | | 200 `{"ok": true, "exit_ip": "203.0.113.7", "country": "PL", "colo": "WAW", "error": "", "at": "2026-12-21T20:15:02.000Z"}`, kept as the state's `check`; 409 `no_profile`, `not_applied`; 429 `rate_limited` (6 a minute); 502 `upstream`; 503 `unavailable` |
| `DELETE /api/admin/tunnel/families/{account}` (superadmin only, step-up) | | 204: a family's tunnel listed in `broken` goes, unread; 404 `not_found` for one that works, none, or an id that is no account's |

The state (a family's has `"scope": "family"` and no `broken`; times are RFC 3339 UTC with milliseconds; `null` where
there is none):

```json
{
  "scope": "hub",
  "available": true,
  "reason": "",
  "profile": {
    "type": "wireguard",
    "address": "10.66.0.2/32",
    "endpoint_host": "vpn.example.net",
    "endpoint_port": 51820,
    "peer_fingerprint": "xTIBA5rb",
    "preshared_key": true,
    "keepalive": 25,
    "mtu": 0,
    "warnings": [
      {"code": "conf_ipv6_dropped", "line": 3, "message": "the IPv6 address is left out: the services reach the tunnel over IPv4 only", "warning": true},
      {"code": "conf_dns_ignored", "line": 4, "message": "DNS is not used: the services keep the server's resolvers; a query to a public one goes through the tunnel, one to the server's own network directly", "warning": true}
    ],
    "uploaded_at": "2026-12-21T20:00:00.000Z"
  },
  "kill_switch": false,
  "modules": [
    {
      "id": "portal", "name": "Portal", "title": {"en": "Portal", "ru": "Портал"}, "eligible": true, "on": true,
      "kill_switch": null, "lan": false,
      "effective": {"kill_switch": {"value": true, "source": "module"}},
      "defaults": {"kill_switch": {"value": true, "source": "module"}},
      "route": {"state": "tunnel", "since": "2026-12-21T20:10:00.000Z", "error": "", "error_code": ""},
      "sessions": []
    },
    {
      "id": "school", "name": "School", "eligible": true, "on": false, "kill_switch": null, "lan": true,
      "effective": {"kill_switch": {"value": false, "source": "tunnel"}},
      "defaults": {"kill_switch": {"value": false, "source": "tunnel"}},
      "route": null,
      "sessions": []
    }
  ],
  "check": {"ok": true, "exit_ip": "198.51.100.24", "country": "PL", "colo": "WAW", "error": "", "at": "2026-12-21T20:15:02.000Z"},
  "route_counts": {"tunnel": 1, "pending": 0, "blocked": 0, "direct": 0, "error": 0},
  "status": {"state": "up", "latest_handshake": "2026-12-21T20:15:02.000Z", "down_since": null, "rx_bytes": 123456,
    "tx_bytes": 65432, "error": "", "error_code": ""},
  "status_at": "2026-12-21T20:15:20.000Z",
  "applied": true,
  "incident": null,
  "events": [{"kind": "restored", "at": "2026-12-21T20:31:00.000Z"}, {"kind": "down_blocked", "at": "2026-12-21T20:12:00.000Z"}, {"kind": "profile", "at": "2026-12-21T20:00:00.000Z"}],
  "updated_at": "2026-12-21T20:10:00.000Z",
  "updated_by": "per_...",
  "broken": [{"account": "acc_...", "error": "unreadable"}]
}
```

- **`available`/`reason`**: whether this server can run tunnels at all (the deployer's word, e.g. the kernel has no
  WireGuard); also false before the hub has read the deployer, or when this hub's deployer does not manage tunnels. A
  card that is not available says so in one line and offers nothing else. What the deployer says (`reason`, the
  `error` of `status`, of a `route` and of a check) reaches the superadmin in its own words; a family gets fixed texts
  instead ("this server cannot run tunnels", "the server could not set up this tunnel", "the server could not set up
  this route", "the check through the tunnel failed").
- **`profile`** is `null` until one is uploaded; the keys are never in it. `profile_error` (absent otherwise) says
  why the tunnel is left out of what the server runs, while every other tunnel goes on: `unreadable` (this hub cannot
  open the profile any more), `invalid` (the stored profile breaks a rule), `refused` (the server refused it; offered
  again after 30 minutes or once it changes) or `too_many` (past 64 tunnels). Its modules with the kill switch are
  held meanwhile. Show the facts and ask for the profile again (or its removal).
- **`broken`** (the superadmin's answer only, `[]` when none): the families' tunnels left out that way, by account id
  and `error` as above, nothing else of them. The superadmin may remove one (`DELETE …/families/{account}`, step-up)
  and never read it; the family's own audit and the system audit say so.
- **`modules`**: the hub tunnel lists every deployed module, a family's only the ones it may route: those the family has
  on that declare workers (their workers go through the family's tunnel, and win over the hub tunnel's route of the
  module). `eligible: false` is a row kept from before (the module was removed; for a family, also turned off or without
  workers now): it can be turned off, not on. `effective.kill_switch.source` says where the kill switch comes from:
  `override` (this row), `module` (the module's default) or `tunnel` (the general switch). `lan` is the module's own
  home-network switch and nothing else decides it: `true` lets the module's route (for a family, its workers' routes)
  reach the home network behind the tunnel, `false` keeps it closed, the default; there is no general home-network
  switch, so a module put through the tunnel later never gets the home by itself. `route` is the deployer's view of an
  `on` module of the hub tunnel: `pending` (not running), `tunnel`, `direct` (the tunnel is down, the kill switch off),
  `blocked` (down, kill switch on) or `error`, with `error_code` `route_refused` (the server cannot use the route) or
  `route_error`, the deployer's own codes; a family would get a fixed `error`. A family's rows have `route: null`: its
  tunnel routes the module's workers, each by a route of its own, never the module. A change that would move a running
  worker's traffic (a new or removed profile, a tick, the kill switch) ends that worker's session (the module is told
  `route`). A module's `lan` moves no traffic and ends no session: the running workers get it at once, only the private
  destinations they may reach change. `defaults` is the kill switch as it would be without the row's override, what "by
  default" stands for: the value and `module` or `tunnel`, never `override`. `name` is the manifest's name and
  `title` (absent for a module without a tab) its tab's title per language, as in the superadmin's module list: the
  apps name the module by `title` in the person's language, else English, else `name`, as every other screen does.
- **`sessions`** (every row, both tunnels; `[]` when none): the workers of that module that the row's tick would move,
  and so end, the oldest first: of an `on` row, the ones whose route goes through the tunnel; of a row that is off, the
  ones the tunnel would take, which go another way now (a family's tunnel: the family's workers not through it; the
  hub's: the direct ones, every family's, since a worker through a family's tunnel is that family's). The apps ask
  before a tick, a kill switch or a removal ends any («End 2 sessions?»), and draw a family's `on` rows' sessions. Each
  is `{"person": "per_…", "name": "Alice", "color": 1, "route": {…}}`. `color` is the person's
  `contract.PeoplePalette` index in their family's order (as `people_colors`), `null` with `name` `""` for a person who
  is gone; `route` is that worker's route through the tunnel in the scope's words, `null` before the deployer
  reported it and for a worker that goes another way.
- **`route_counts`**: the routes the answer shows, by state, all five keys always: the `on` rows' routes of the hub
  tunnel, the sessions' of a family's `on` rows; a shown route that is `null` counts as `pending`. The hub card's down line
  ("2 modules wait, 1 goes direct") and its warning line ("1 module not connected", with `broken`'s length) read them.
- **`check`**: the last exit check, as `POST …/check` answered it, with `at`; `null` before any, and after a new
  profile or a removal. One that ran across an upload is not kept.
- **`status`** is the deployer's view of the tunnel: `applying`, `up` (a handshake within 3 minutes), `down` or `error`.
  `applied` is false while the deployer has not applied the hub's last change yet; read again after a few seconds.
  The server puts one tunnel in `error` alone, the others going on, for what only it can check; `error_code` says
  why: `address_refused` (it may not take the tunnel's address, e.g. one of its own networks uses it: give the
  tunnel another private address on the router), `endpoint_refused` (a family's router is no public address),
  `endpoint_unresolved` (the router's host name does not resolve) or `tunnel_error`. The code is the deployer's own
  (its status's `code`); only from a deployer before the codes does the hub sort the server's words into one. A
  family's `error` is a fixed text of the code, never the server's words.
- **`incident`** (`{"since": …, "blocked": true}`) is a down tunnel while traffic should go through it; the owners got
  one alert of it (at most 6 alerts a day, Europe/Warsaw), and get a quiet "restored" once it has been back for 10
  minutes. `events` are the last 20: `profile`, `down_blocked`, `down_direct`, `restored`, newest first.
- **The step-up of LAN**: a `PUT …/modules/{id}` after which the module's route reaches the home network where it did
  not before (its `lan` turned on while it is `on`, or a module with `lan` on turned `on`) answers 403
  `step_up_required`; ask for the passkey and send the same request again, as for an upload. Closing it never asks.
- **`problems`** of a refused upload, and `profile.warnings`: `{code, line, message, warning}` (`line` 0 or absent: the
  profile as a whole). Codes: `conf_parse`, `conf_unknown_key` (PostUp and every key the hub does not take),
  `conf_duplicate_key`, `conf_missing_section`, `conf_missing_key`, `conf_multiple_interfaces`, `conf_multiple_peers`,
  `conf_not_full_tunnel`, `conf_bad_endpoint`, `conf_bad_address` (also an address that is not a private one: 10/8,
  172.16/12, 192.168/16 or 100.64/10, or is a cloud's metadata service), `conf_address_taken` (another tunnel's on
  this server), `conf_bad_key`, `conf_bad_value`; warnings `conf_ipv6_dropped`, `conf_dns_ignored`,
  `conf_listen_port_ignored`, each once however many lines repeat it. At most 20 refusals are listed; a profile with
  more is refused all the same. Messages are English for now; the codes are what the apps translate.

## 9. Glossary: states → words

| Thing | Value → RU / EN |
|---|---|
| A family's service | off → Off · not configured → Needs setup · unhealthy → Not responding · ok → Working |
| A module (admin) | deploying → Deploying · running → Running · stopped → Stopped · failed → Failed |
| Job steps | resolve, fetch, check, build, sandbox, swap, health, start, stop, remove, rollback, wipe → "Finding the commit", "Fetching the code", …; unknown names are shown humanized |
| Step states | succeeded/done/ok/skipped → done ✓ · running → spinner · failed → ✗ · queued (anything else) → pending ○ |
| Tool access | read → "Reads" · write → "Changes" |
| Audit actions | `audit.action.<action>` (auth.*, oauth.*, module.*, account.*, admin.*); unknown actions show as they are |
| API errors | `error.<code>`: no_session, step_up_required, forbidden, not_found, conflict, invalid, rate_limited, upstream, internal, offline, generic |

## 10. Copy

Keys are flat i18next keys: the shared screens' in the gatekeeper's UI package (`ui/src/i18n/{ru,en}.json`), the
hub's own on top of them in `web/src/i18n/<code>.json`, one file per language of the package (14). `ru.json` and `en.json`
are written by hand; the other 12 are translated and hold every key of `en.json`, and
`npm --prefix web run i18n:sync` keeps them in line after a key is added to `en.json` and `ru.json`. Plurals use `_one/_few/_many/_other`
(RU) and `_one/_other` (EN), with `_zero` where zero reads differently, and each file carries its own language's forms. A unit
test checks every file (keys, plural forms, placeholders), bans straight double quotes and allows no empty value. RU uses guillemets (« ») and the dotted letter yo; names in sentences are quoted; exclamation marks
only in "All set, {{name}}!". Backticks in copy mark a command (`hub admin setup-link`) and render as code.

## 11. Quality bars

- CSP-compatible: no inline scripts or styles, no `eval`, nothing that injects a `<style>` element (§6). The Playwright
  tests run the mock build under the production CSP (`internal/web/csp.txt`) and fail on any violation.
- Accessibility: no serious or critical axe violations (WCAG 2.1 A and AA) on the main screens in both themes; visible
  focus rings; sheets trap focus and give it back; status dots are hidden next to their words.
- No web fonts, no CDN, everything bundled; the admin and the QR code are lazy chunks.
- Modern-but-safe JavaScript: no regex lookbehind (iOS before 16.4 cannot parse it).
