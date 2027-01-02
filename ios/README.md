# Family Hub for iPhone

The native iPhone app of Family Hub: "Family Hub" under its icon ("Family Hub AI" in the App Store). SwiftUI with
Liquid Glass, light and dark, iOS 26 or later, iPhone only, bundle `com.devxpro.familyhub`. One app works with any
hub: nothing is built into it, and every hub signs in with a key the app keeps for it (see
[Connecting a hub](#connecting-a-hub)).

This folder is the entry point for everything iOS. Today the app has its foundation: onboarding and sign-in on both
paths, links, the tab shell with placeholder tab roots, and the hub's settings. The screens of the three tabs come
next.

## Layout

| Path | What lives there |
|---|---|
| `project.yml` | The XcodeGen spec. `FamilyHub.xcodeproj` is generated from it and ignored by git |
| `FamilyHub/` | The app (see [The app's code](#the-apps-code)), `Resources/` (string catalogues, `AppIcon.icon`, asset catalogue), the generated `Info.plist` and the entitlements |
| `FamilyHubNotifications/` | The Notification Service Extension (`com.devxpro.familyhub.notify`): opens an alert's sealed payload and shows its words (see [Pushes and calls](#pushes-and-calls)); its code is also the watch's extension |
| `FamilyHubWatch/` | The watch app (`com.devxpro.familyhub.watchkitapp`): the hub's calls and alerts on the wrist (see [The watch](#the-watch)); its own `Localizable.xcstrings` holds only the alerts' fallback words |
| `FamilyHubWatchNotifications/` | The watch's Notification Service Extension (`com.devxpro.familyhub.watchkitapp.notify`, embedded in the watch app): the generated Info.plist and entitlements; its code is `FamilyHubNotifications/NotificationService.swift` and `AlertContent` |
| `FamilyHubCredentials/` | The credential provider extension (`com.devxpro.familyhub.credentials`) that Apple's Credential Exchange needs to export logins (see [Export to another app](#export-to-another-app)): no logins, no network, no Keychain group |
| `Shared/` | Code compiled into the app and the watch app: the call core (`CallCoordinator`, `CallKitSystem`, `CallSpeaker`), `PushRegistrar`, `PushConfig` (also in the extension), the watch line (`WatchChannel`), the watch's registration (`WatchRegistration`) and its calls (`WatchCalls`) |
| `FamilyHubTests/` | App tests, including `LocalizationTests` (the string catalogues) and `AppInfoTests` (the built Info.plist) |
| `FamilyHubUITests/` | UI tests (XCUITest) of the app on FakeHub, in English: what only the real UI shows, such as a swipe action's question staying up |
| `HubKit/` | The core as a Swift package with no UI: the API client, models, sign-in, sealed fields and fakes ([HubKit/README.md](HubKit/README.md)) |
| `scripts/` | `testflight.sh`, the release |
| `signing/` | `AppStore.xcconfig` and `ExportOptions.plist`. No secrets |
| `store/` | The App Store listing per language (`source/<lang>/`), the review notes, the proposed App Store Connect answers, the screenshot plan and `check.py` ([store/README.md](store/README.md)) |
| `design/` | Design documents and `icon/` (the icon's source artwork in `icon/source/`) |

## The app's code

| Folder | What lives there |
|---|---|
| `App/` | The entry point (`onOpenURL`: `familyhub://` only), `RootView` (O1, the active hub's state, the onboardings over the tabs), `DebugLaunch` (the fake launch arguments) |
| `Model/` | `AppModel` (saved hubs, the active hub, onboardings, links), `ActiveHub` (the hub in use and **the call helper**), `SignInCoordinator` (the sign-in glue), `Ceremonies` (the Face ID step behind one protocol), `Onboarding` (O2b–O7 flows), `AppConnectFlow` (the hub's page in the system sheet), `HubAddress` (O1a), `LinkInput` (scanned and pasted text), `AppEnvironment` (live), `FakeEnvironment` (the fakes; `AppEnvironment.fake` is Debug only) and `Demo` (the demo's environment and model) |
| `Confirm/` | Confirmations ([Confirmations](#confirmations)): `ConfirmCenter` (the sheet, the banner's list, the device keys, the trusted receivers), `ConfirmSheetModel` and `ConfirmSheet`, `ConfirmViews` (the banner, the settings section, «Trusted receivers»); its words are the `Confirm` table |
| `Push/` | Pushes and calls ([Pushes and calls](#pushes-and-calls)): `PushCenter` (the permission, the registration, the taps), `WatchBridge` (the watch's registration, the iPhone's side), `AppDelegate` (the alert token, the notification centre's delegate), `AlertContent` (shared with the extension); the call core and `PushRegistrar` are in `Shared/` |
| `UI/Common/` | Shared pieces: `errorAlert`, `ErrorStateView`, `WholeScreen` and `Gate`, the still bars, the success capsule, `closesOnLink`, the onboarding layout parts; `L` (the strings) |
| `UI/Onboarding/` | O1 welcome, O1a the hub's address, O2 scanner, O2b paste, O3–O6 link flows, O7 sign in, the problem states (G3, G4–G4c) |
| `UI/Shell/` | The tabs and their badges; `TabPlaceholder` |
| `UI/Services/`, `UI/Family/`, `UI/Admin/` | One folder per tab. `ServicesTab`, `FamilyTab` and `AdminTab` are the tab roots; today placeholders that packages A2, A3 and A4 replace (keep the type names: the shell uses them) |
| `UI/ModuleTabs/` | The module tabs: `ModuleTabItem` (the bar's entries from `GET /api/account`), `TabScreen` (the document mapped to what is drawn), `ModuleTabModel` (reads and actions), `ModuleTabRoot` (the screen); its words are the `ModuleTabs` table |
| `UI/Hubs/` | S1 «Хаб» (the hub's info and the switcher) and S3 (remove a hub) |
| `UI/Live/` | The screen viewer of a module's live session ([The screen viewer](#the-screen-viewer)): `LiveViewer`, `LiveViewerModel`, the zoomable frame, `AppModel.openLive`; its words are the `Live` table |
| `UI/Demo/` | The demo's screens: `AppRoot`, the «Demo» badge, its words (table `Demo`); see [The demo](#the-demo) |

### Module tabs

A module whose manifest declares `tab` (docs/CONTRACT.md "Tabs") and that is switched on gets a tab of its own, before
Services, in the account's module order (`ActiveHub.moduleTabs`, read with the account in `refreshBadges`; the label is
`tab.title` in the app's language, else English, the icon the SF Symbol of `tab.icon`). The app opens on the leftmost
tab (`AppModel.landsOnLeftmost`: at launch and when a hub is switched to, once its tabs are known; any selection drops
the rule); a tab whose module goes away disappears, and a selected one gives way to the leftmost. `AppModel.openModule(id)`
selects a module's tab, else asks Services to push its card (`opensService`). The screen is a native inset grouped list
(`ModuleTabRoot`): read on show, on pull, when the app returns (at once, whatever the last read's age) and every
`refresh_after` seconds while visible; and again right after a confirmation sheet closes, approved or denied
(`ConfirmCenter.closedCount`), and right after one of the screen's forms closes, sent or not: at once, about 1.5 s
and about 4 s later (`ModuleTabModel.readAfterEvent`: the module may learn the decision a moment later; only while the
screen is shown, cancelled when it goes away, superseded by any newer forced read such as a pull). A read asked for
while another runs is not lost: it runs once more when that one ends. A row is the A3 look (`TabRowView`): an emoji
column (when any row of the section has an emoji), the title in at most two lines, and a meta line under it: the
`detail` first (semibold), the `subtitle`, the badge and, at the trailing edge, the row's people (`PeopleChips`); from
the accessibility sizes on everything stacks. A row with a page shows no chevron and no "⋯"; a row with actions and no
page keeps a quiet grey "⋯" menu (`RowMoreMenu`, VoiceOver: "More actions", then the row's title); swipe actions
(destructive on the trailing edge) and a context menu stay as they were; each row is one VoiceOver element (title,
detail, subtitle, badge, "For <names>"); `confirm` first; a
refusal (422) shows the module's own sentence; a row with a link shows its host first. Every text is drawn with `Text(verbatim:)`. DEBUG:
`-fakeTabConfirm school:messages:m1:delete` asks that action's question on FakeHub's sample tab (its message `m1` has
two actions, `m2` three, and `m1` one once read: `RowActionsUITests`).

**The polished rows** (the hub UX polish: `lead`, `preview`, `tap`, the people's `color`). A row's leading slot is
its `lead` (`TabLeadViews.swift`: a monogram on a tile tinted in its palette colour, an object symbol on the neutral
30 pt tile, a status symbol bare), else its emoji on a 42 pt tile; the meta line is the detail (medium, tabular digits),
« · » and the subtitle in `Label2`, then the badge; people are pills in the colour the hub gives them (`TabPerson.color`,
else the hash; `dark_solid` in dark mode), and the Family tab's avatars take `people_colors` of the account the same
way. What a tap does is `TabScreen.Row.routing`: the page, the link, the row's `tap` action, or the menu of its actions
(the «⋯» shows only on rows with actions and no page, link or sole tap). Menus and swipes carry the actions' icons,
destructive ones after a divider; the leading swipe holds the first plain action (a full swipe runs it when it asks
nothing and opens no form). A section with `preview` shows its first rows and «Show all (N)», which pushes
`SectionPageView` (the section's rows from the same document, a local search over title, subtitle and detail, the
footer). The row page (`RowPageView`) has a 64 pt tile, a large bold title, 50 pt glass buttons (the first tinted with
the accent, the others neutral; the running one spins and the others wait, none dimmed), the facts in a card, each destructive action as
a card row of its own, and pull to refresh; it opens with the standard push and the edge swipe goes back. DEBUG:
`-fakeTabSection <module>:<section>` pushes a section's page and `-fakeTabSearch <text>` fills its search (`TabPolishUITests`).

**People and pages** (hub 1.13, discovery `tab_pages` and `form_fields`). A row's `people` are drawn with the palette of
HubKit's `PeoplePalette` (a person's colour is `palette[fnv1a32(utf8(id)) % 8]`, light and dark hex, tested against the
contract's vectors): up to two named chips, three and more as overlapped circles with the count and a localized
"people" word. A row with `page` (and a hub that says `tab_pages`) pushes `RowPageView` (`GET …/tab/page?section=&row=`,
read again when the app returns, kept in memory only, never in the snapshot): a 64 pt emoji tile, the title, the
badge and subtitle, the blocks (`text` selectable, `facts`, `people`; an unknown block type is skipped) as titled cards,
the actions as buttons (the first filled, the others plain, destructive ones as red text, `confirm` asked as for a row's
action) and "Edit" at the top right, which opens the page's `edit` form in a sheet of the page. An action's answer
refreshes the list behind and the page in one commit; a 404 `gone` takes the screen back. A document action with an `icon` is a round
icon button in the header (its title is the accessibility label). A form sheet has Cancel, the title and Save in its
top bar; its new fields: `textarea`, `emoji` (a 60 pt tile that opens the emoji keyboard and keeps one emoji; drawn beside
the title when the form starts with an emoji field and a text field), `choice` (segmented up to three options, else a
menu) and `people` (toggle chips with a check mark; the value is the ids joined by "," in the options' order). The
options come with the field (`FormField.options`, labels already in the app's language). DEBUG: `-fakePeople YES` turns
FakeHub's school diary into a people-and-pages sample (a "+" icon button opens a form with all four new field types;
"Edit" on a page opens it prefilled), `-fakeTabPage school:today:t1` pushes a row's page and `-fakeTabPageEdit YES` opens
its "Edit" form; `-fakeTabLog <path>` also writes each form's values as sent to `<path>.values`
(`PeoplePagesUITests`).

**A screen in one frame** (docs/DESIGN.md §4.1). The person sees the old screen or the new one, whole, and no screen sees to
that by itself:

- `HubRead` (HubKit, `Screens/HubReads.swift`) names an answer of the hub once: how it is asked, what "the hub has none" is,
  how long a first draw waits for it, and what of it may be on disk (nothing, unless it says so).
- `Screen` (`Screens/Screens.swift`) names everything a screen draws and everything that decides whether something of it is
  drawn. A need may come out of another one's answer.
- `HubData` (`ActiveHub.data`) is the only one that reads: all needs of a screen together, shown in one change. Two screens
  that need the same answer share it. An answer asked for before the person changed something never undoes that. A failure
  takes nothing away. `ScreenRuleTests` reads the app's sources and fails on a screen that asks the hub past it.
- `WholeScreen` (`UI/Common/ScreenView.swift`) reads a screen when it is shown, when the app comes back and every `poll`, and
  hands its content one value, `ScreenPhase`: nothing for 150 ms, still bars in the screen's shape for at least 300 ms, then
  everything. Title, toolbar and rows all hang on it, in one `List` that stays. `Gate` is the same for a model of its own (a
  module's tab, a form). `ScreenLink` opens a page: the push waits for it up to 150 ms.
- Newer data that came by itself is one picture that fades into the next (`Dissolve`); what the person does moves calmly
  (`.calmChange`); numbers that move by themselves change in place (`HubRead.inPlace`).
- The launch draws the snapshot, whose shape is whole, after waiting up to 600 ms for the hub's answers (`ActiveHub.open`);
  then the other tabs and the pages right behind them are read ahead (`readAhead`), quietly.

A module's tab is one `ModuleDocument` per module, for its tab and for its screen in Services: the document with its rev
(304: nothing redraws), its rows' pages read ahead in one batch (`PageStore`: memory only), and the shapes its bars are
drawn in. An action or a form asks the hub for the row's page (`page=1`): the list and the page change together. The
snapshot keeps a tab's shape: a row's link and the actions the app runs itself are kept as markers (`linkHeld`, `held`)
without their payloads, and do nothing until the fresh document.

The bars of a tab, a page and a form are in the screen's own last shape. `TabDocument.shape` and `TabPage.shape` are the
document with stand-in letters for its words; the app draws them with the very views of the real one (`asBars`), so what
replaces them moves nothing (`StillBarsTests` compares the two in a window). A shape outlives its document: after a module's
error, and when the snapshot's file is of another version, of which only the shapes are taken over.

A new screen: name its reads, name the screen, add it to `ScreensTests` (every screen goes from nothing to whole in one
change on a hub whose answers come at different times), draw it in a `WholeScreen`, add it to the walk of `FilmUITests`.
DEBUG: `-fakePageLatency <s>` slows page reads, `-fakeFrames off` is an older hub, `-flickerProbe <path>` writes what each
screen committed (`FlickerProbe`, read by `FlickerUITests`).

**Document actions and forms.** The document's own `actions` (at most two) are the screen's header buttons, sent with
an empty `section` and `row` (`TabActionRequest.document`). An action with `form` (a row's or the document's) opens
that form of the module in a sheet instead (`ModuleFormModel`, `ModuleFormSheet`): `GET …/forms/{form}` with the
opener, the fields drawn by the setup sheet's own `FieldRow` (text, secret, sealed, and `datetime` as a `DatePicker`
in the person's time zone, sent as RFC 3339 with that zone's offset, `FormDatetime`), each field's `autocomplete` as
its `UITextContentType` (`AutofillHint`, `docs/snippets/autocomplete.json`: a `username` and a `current-password`
field let a password manager fill both with one tap; a sealed field without a hint keeps `.oneTimeCode`), and a
sealed value sealed with the form label (`SealTarget.form`). Every field is sent; the submit waits for the required
ones; a refusal (`form_refused`) shows at the field it names, else above the fields; `key_expired` reads the form
again for the new key and sends once more; the answer replaces the document and shows the toast. A form or a setup
step with a field `type` or a `seal` the app does not know says "Update the app" and sends nothing (`FieldRule`).
A form's `sealed` field with `seal: device` (a setup field never) is drawn only when the hub's discovery says `confirm`
and the form's `device.agree` lists this iPhone's key agreement key id (`ModuleFormModel.DeviceGate`); without such
keys the sheet says "Turn on Confirmations on this iPhone first" with a button that opens «Notifications and calls»
in the sheet (the form is read again on the way back), and a hub without `confirm` or without `device` "can't take
this form yet". Its value goes only into the request's `bundle` (`DeviceKeyring.sealBundle`, the text fields bound
in), never in `values`; a 400 or 403 `device_required` shows the hub's own sentence above the fields and reads the
form again. DEBUG: `-fakeTabForm school:portal_login` opens that document action's form on FakeHub's sample tab, whose
"Add a note" and "Portal login" forms are the samples; `-fakeSavedLogins YES` makes the second one "Save a login"
(a password sealed to the device; a saved login's "Log in" asks a confirmation that opens it), `DeviceFormUITests`.

**Scan and pins.** A form's `text` field with `scan: qr` among other fields has a camera button in its row (`FieldScanButton`,
`UI/Services/FieldScan.swift`): VisionKit's QR scanner in a sheet, whose first code goes into the field unchanged. The
button shows only where VisionKit can scan and the camera is not restricted (never on the simulator); a denied camera
is explained in the sheet with «Open Settings». A field with `pins: receiver` carries a receiver's code (its key's
fingerprint): once the form is taken, the app keeps the code it sent (see [Confirmations](#confirmations), "Pairing").
Only what was entered while the field was shown as `pins` counts: a field that becomes one when the form is read again
starts empty, and nothing is sent by itself.
DEBUG: `-fakePairing YES` makes the school diary's second header button "Pair a Mac" (a code field with both), whose
waiting Mac's code is `FakeHub.pairingCode`; `-fakeScan <text>` shows the camera button everywhere and fills the field
with the text, as a scan would (`PairingUITests`); a form with only that field has the scan layout (below).

**Form sheets (the UX polish, DESIGN.md §8.9).** A module's form and the setup sheet share one anatomy: ✕
(`Button(role: .close)`) and ✓ (`Button(role: .confirm)`, the module's submit word as its VoiceOver label; while it
can't be pressed it is drawn by hand in the accent at 32 % with the glyph at 45 %, `SheetConfirmItem`, as SwiftUI
greys a disabled toolbar button; a spinner while sending, the list disabled, no swipe away). The description is the
first card's header (two lines). Fields are stacked inside their cards with no box of their own (`FieldRow`: the
label 15 pt secondary, 2 pt, the input 17 pt; under it the problem and the module's `help` line, which is also the
VoiceOver hint); a date-time and a choice of more than three are Settings rows, a choice of up to three a segmented
control under its label. The input is a `UITextField` (`FormTextInput`) with a keyboard memory per field
(`textInputContextIdentifier` `form.<module>.<form>.<key>`, `setup.<module>.<key>`), the eye that keeps focus, and a
return key that moves on in the form's order. Prompts: «Обязательно», «Необязательно», «example.com» for an address.
Fields sealed to this iPhone have a card of their own whose footer says where they stay (`L.Forms.sealedFooter`).
A refusal at a field focuses it (or scrolls to it), plays the error haptic and is announced. ✕ with changes asks
«Отменить изменения?»; an edit form (opened for a row, with the module's prefill) keeps ✓ off until something changed.
The seam of the sealed prefill (wave 2) is `ModuleFormModel.fillDeviceSealed`; `wipeDeviceSealed` runs on every
dismissal, and `restoringSealed` brings prefilled values back only after a module's refusal (422, never on a re-read).
The lists scroll the focused field into view (`scrollsFocusIntoView`) and dismiss the keyboard interactively.
`KeyboardSafeFormUITests`, `FormSheetUITests` and `FormPolishAppTests` check them; `-fakeSavedLogins vault` stages a
vault's "Add a login".

**Setup codes** (docs/CONTRACT.md "Setup codes"). A setup step's `code` field (`SetupFieldType.code`, setup only:
in a module's form it is "Update the app") is drawn read-only by `SetupCodeRow`: its label, then the module's code of
the step (`SetupState.codes`, only values of `SetupCode.isValid` are kept) large and monospaced, with a Copy button
(a green check for 2 s, a light haptic and «Copied» for VoiceOver, as the app's capsule shows under the sheet) and Copy
in its context menu, the only ways to copy it: the text is not selectable, and the clipboard keeps the code on this
iPhone (`localOnly`, no Universal Clipboard) and lets it go after 10 minutes. VoiceOver reads the code one character
at a time; while the module has not given it, a spinner and «Waiting for the code». A code is never sent: `payload`
skips it, and every clear (reset, sign out, start over, a bare card's sign out) sends `SetupState.clearValues`, every
key but the code fields' (none at all: nothing is sent). A step that is not the last says «The service checks them on
the next step» under its fields. A step of only code fields waits (`SetupForm.isWaiting`): no ✓ and no intro line,
the step's note, the footer «This screen checks again by itself every few seconds», and «Check» (`SetupForm.check`, a
GET of the setup like any re-read, so no passkey). While the sheet shows such a step in the foreground it reads the
setup again every `SetupCode.waitSeconds` (3 s, `SetupForm.reread`, a `.task` keyed by the step, the scene phase and
whether the reads stopped: it stops in the background, on another step and when the sheet closes, and reads at once
when the step shows again after a while). Both ways end the same: an answer that finds the setup done shows the done
card in place (no «Settings saved») and updates the services. A failed read says nothing; five in a row
(`SetupForm.maxFailedReads`, a 429 is none) stop the reads with «Couldn't refresh. The code may be out of date.» and
«Retry» (the same read as «Check»); the code stays, since only an answer naming another step takes it away. The hub
limits setup reads (30 a minute with the status reads; «Check» takes one): a 429 `rate_limited` is still waiting,
never an error, and no read goes out and «Check» is off until its `Retry-After` has passed, held within 3 to 60 s
(else 10 s; `SetupForm.pausedUntil`, `pauseSeconds`). A field with the `tel` hint gets the phone pad and
`.telephoneNumber`. A module whose account entry says `has_setup: false`
has no Setup row (`ServicesModel.hasSetupRow`), never looks «Needs setup» and adds nothing to the Services badge
(`AccountModule.isSetUp`), and a personal one's own setup is not read; a hub that sends no `has_setup` keeps today's
behaviour. DEBUG: `-fakeSetupCode check|auto|fail` offers FakeHub's «Linked device» (a phone number, then a pairing
code; `check` links on the first read of the code step, `auto` on the second, `fail` answers every read of it with
502), `-setupWaitSeconds <n>` reads a waiting step every n seconds, `-fakeNoSetup <module>` drops a module's setup
fields (`SetupCodeUITests`; with `-fakeTabLog <path>` the keys of each setup PUT go to `<path>.setup`).

**The scan layout.** A form whose only field is a required `text` field with `scan: qr` (`ModuleForm.scanLayoutField`)
opens at 560 pt on a live viewfinder (`QRScannerView`, 300 pt, corner brackets) with no keyboard, under it «Наведите
камеру на QR-код», the form's description and «Ввести код вручную». A recognised code is sent at once. For a
receiver's code (`pins: receiver`) a QR that is not 16 base32 characters is ignored with a 1.5 s hint, and the code
typed by hand is grouped in fours, takes only A–Z and 2–7, has a paste button and is sent at its 16th character. A
refusal shows the module's sentence over the camera for 2 s. No camera to use (the simulator without `-fakeScan`,
a denied camera) or VoiceOver on: the sheet opens on the code entry.

**Confirmations opened by an answer** (`TabActionResult.confirm`, the hub's `ntf_…` id; SR1's phone rules R1–R9).
The phone opens a named confirmation only for the module that answered (passed as `PushConfirmRef.module`), this
account and person, open with this device's capability, and fresh: not among the module's pending ids read before the
tap or the submit, and written at most 60 s before it (`ConfirmCenter.passesAnswerRules`). Over the tab, after a
row's or the document's action, it opens as the standard sheet (never while another is being decided); otherwise the
toast and the banner say it. In a form's sheet only a pairing form keeps its sheet, and only for a `trust` item with
no bundle whose key's code is the code this sheet sent (`ConfirmCenter.inPlace`); anything else closes the form's
sheet first (wiping its sealed values), then the tab's rules apply. Without a named id (an older hub), or with one
that is not open yet, a pairing form waits up to 10 s for this sheet's own pairing in the pending list, takes nothing
else and hides no banner, then closes with the toast. The compact look (`ConfirmInPlaceView`) shows the hub's label
of the module, «Подключить «<name>»?» with the module's title under it, «Совпадает с отсканированным кодом»,
`pairReceives` and the module's lines; Face ID starts by itself only when every condition of R8 holds
(`ConfirmSheetModel.startsFaceID`: a pure pairing, this sheet's code from this sheet's camera, at most 10 s since the
scan with the app in front all along, a new or same-key receiver, no warning, VoiceOver and Switch Control off, once
per sheet). Paired: «<name> подключён», and the sheet closes after 1.5 s («Готово» with VoiceOver on). Only the id
shown in place or in the sheet loses its push banner (`PushCenter.hidesBanner`). DEBUG: `-fakePairing noconfirm`
(answers without the id), `-fakeNoAutoFaceID YES` (screenshots).

**Pins.** A hub whose discovery says `tab_pins` keeps a per-person pin for each module tab (`tab.pinned` in the account,
`GET /api/me/tabs`, `PUT /api/me/tabs/{module}`; default off): the tab bar holds only the pinned ones
(`ActiveHub.moduleTabs`), while `ActiveHub.moduleScreens` lists every module with a tab. An older hub has no pins and
every tab is in the bar. A service's page has «Open» (pushes `ModuleScreenPage`, the same `ModuleTabScreen` the tab
shows, onto the Services stack, `ServicesRoute.screen`; the stack's path is a `NavigationPath`, so the screen's «Show
all», row pages and section search push as in the tab) and, on a hub with pins, the «Show in tab bar» switch (optimistic,
`ServicesModel.setPinned`). A tapped notification opens the module's tab, else (a tab that is not pinned) its screen in
Services (`opensScreen`), else its service page (`opensService`); a link in it still shows its host first. The page's
address, the ChatGPT/Claude buttons and the connections are one section, collapsed by default, whose header says «Connected:
Claude» or «Not connected» (`ConnectSummary`) and which opens by itself while the browser-key step is pending or when the
person comes back from an assistant (`AssistantConnector.returns`: Claude's hand-off ended, or ChatGPT's sheet closed).

**Who can use it.** On a hub that has per-person access, the owner's account carries `access` on each module
(`ModuleAccess`: `all`, or `selected` with the people's ids, never the owner's; a member's modules have none, and an
`access` the app cannot read is nil). The owner's service page then has a «Who can use it» row after the switch, whose
value says «Whole family», «Only you», «You, Bob» or «You and 3 more» (`AccessSummary`), and opens `AccessSheet`: a
segmented «Whole family» / «Selected people», the owner's row ticked and locked, a checkmark row per member, and Save
(`ServicesModel.setAccess`: `PUT /api/account/modules/{id}/access` through `hub.call(stepUp:)`, then the account is read
again). A member sees nothing new; a module they are left out of is gone from their next account read. On FakeHub the
school module is `all` and photos is `selected` with Bob; `-servicesSheet access` opens the sheet, and `-fakeTabLog`
also writes the changes the fake hub received, `access:<module>:<mode>:<person,person>`.

**The generic elements of hub 1.18 (UI-0, `UI/TabElements/`).** A document's `attention` is a card above the
sections under the app's own header «Ждёт вас» (`AttentionCard`: the tone's glyph, the module's title in at most three
lines, the subtitle in full, a full-width tinted button with the action of any kind). An action with `copy` copies to
this iPhone's clipboard only and shows «Скопировано» (`CopyFeedback`); one with `url` opens through the system's `URLOpener`
(Safari or the app that claims it, never an in-app browser): a link under the hub's own `/api/<module>/public/` opens
at once, any other shows its host first (`TabLinks`, R9); one with `live`, and an answer's `TabActionResult.live`, go through `AppModel.openLive`, the one
entry of the native viewer (`LiveEntry.present`, registered by the viewer; without it, or on a hub whose discovery does
not say `live`, the module's tab opens). A section with `search` has a 44 pt magnifier in its header that pushes its page
with the search focused («Найдено N из M» stands in for the footer while a filter is on); the app is a phone, so a
section's `phone.footer` and a steps block's `phone.steps` replace their own. Pages draw `qr` blocks (`QRBlockView`: the
code first, «Скопировать» and «Показать QR-код», the QR on a white plate with a quiet zone of four modules), `steps`
(`StepListView`) and `mono` facts under their labels. File-type symbols take their tint (`TabIcons.tints`); a status lead
is a tile on a page. Meta lines are a flow (`MetaLine`, R3/R4): they break only before a «·» and never start a line with
one, a badge wraps whole, an ordinary line stops at three lines and a status or error line (a status lead, a warning or
danger tone) wraps in full. The «⋯» and the lead centre on up to three lines and sit on the title line from four. Row,
page and header questions are 300 pt popovers at their anchor (`QuestionPopover`), never off screen or over the tab bar;
footers, statuses and questions never hyphenate (`noHyphenation`); row menus carry the row's title; a danger tap row is
red. The snapshot keeps the attention card's place and tone, never its words (still bars until the fresh document) or its
action, and no payload of a `copy`, `url` or `live` action. DEBUG: `-fakeTabElements handoff|running|empty` turns FakeHub's school tab into the sample of every element (`FakeHubElements.swift`),
`-fakeTabSectionFocus YES` opens `-fakeTabSection`'s page focused, `-fakeTabScroll <section>` scrolls the tab. Tests:
HubKit's `TabElementsTests`, the app's `TabElementsAppTests`.

**The sessions admin.** A module that declares workers gets «Сессии · идут N» on its superadmin page between «Доступ» and
«Управление» (`UI/Admin/AdminWorkers.swift`, `GET`/`PUT /api/admin/modules/{id}/workers`, `POST …/{wid}/stop`): the
value row «Сессий одновременно · до N» opens a checkmark sheet saved with the step-up, each session is a row (the person's
circle in their family's colour, the meta line with the hold «не закроется до …», a stop glyph with a 44 pt target) whose
stop asks in a popover, then the step-up. DEBUG: `-fakeWorkers running|empty` with `-adminScreen module:school` and
`-adminOpen workers-scroll|workers-stop|workers-limit`.

**“All in one” (the bundle).** A hub that offers the one-connector bundle (`GET /api/account/bundle`; a 404 means it has
none, and the app draws nothing and does not ask again) gives each person a card of the services they can tick into
`<hub>/mcp/all`. HubKit: `BundleCard` (`name`, `mcpURL`, `saved`, `modules`) with `BundleModule` (`id`, `name`, `selected`,
`new`, `needsSetup`), `HubAPI.bundle()` and `setBundle(modules:)` (`PUT`, the complete list of ticked ids; the answer is the
card). `ServicesModel` reads it with the account and keeps it in memory only (not in the snapshot):
- **Shown** when the card has at least two services (`bundleCard`). The Services list then ends with a section of its own:
  the caption “If your assistant takes only one connector” and one row (`BundleListSection`, the purple stacked-layers
  `BundleTile`), and the list's intro gets the second clause (`L.Services.bundleIntro`, the name's spaces non-breaking).
  The row pushes `ServicesRoute.bundle` (`BundleView`).
- **The page** (`UI/Services/BundleView.swift`): the 64 pt tile, the name and “One connector instead of many”; the duplicates
  notice (only when a service that is ticked is also connected on its own by the viewer: `bundleDuplicates`, one calm callout,
  the accent at 10 %); a section with a switch per service in the Services list's order (`bundleModules`), a “new” badge on a service
  that appeared after the last save, “Needs setup” in the warning colour on a ticked one whose setup broke, and the hint as the
  footer; then the same collapsed connect section as a service's page, whose address, ChatGPT and Claude buttons
  (`AssistantLinks.claude(name: "Family Hub", …)`) and connections work on a `ServiceCard` made from the card
  (`bundleServiceCard`, id `all`, `isBundle`). With nothing ticked both buttons are dimmed and one grey sentence says why.
- **A switch never changes before the hub answers.** `ServicesModel.setBundle(_:on:)` shows the row with its old value,
  disabled, with a small spinner (`bundlePending`) until the `PUT` returns. Adding a service goes through
  `hub.call(stepUp: L.Services.stepUpBundleAdd(name))` (the hub's `403 step_up_required` → Face ID → the same write once more);
  removing asks nothing. A cancelled Face ID changes nothing and says nothing; any other error is the alert, and `400 invalid`
  reads the card again. Writes run one after the other (each sends the complete list on top of the one before).
- **ChatGPT's sheet** for the bundle (`ChatGPTSheetModel.name`) asks to enter the name «Family Hub» in step 2 and shows it in
  a box of its own with its own copy button above the address.
- **Addresses** (the bundle's and every service's, and the sheet's) are footnote-sized monospace and may wrap after any `/`
  except the last (`breakableAddress`), so `all` or a service id never hangs alone.
- **Connections** with `resource: "all"` are the bundle's: they show on its page (never on a service's), and a list that names
  them without the card (the access-restored notice) says «Family Hub» (`BundleCard.fallbackName`).
- **The audit** has labels for `bundle.update`, `bundle.left_out` and `module.tools.added` (the Family tab's log, 14 languages).
- DEBUG: `-servicesBundle page|connect|sheet` pushes the page (opens its connect section, and ChatGPT's sheet);
  `-fakeBundle <a,b,…>` stages the fake hub (and the demo's): `older`, `none`, `new`, `nodups`, `dups`, `connected`, `slow`
  (see `App/DebugLaunch.swift`); `-fakeTabLog` also records `bundle:<id,id>` for each saved write. Tests:
  `BundleModelTests`, HubKit's `BundleTests`, `BundleUITests`, and `BundleShotsUITests` (the screenshots of the mock-ups,
  skipped without `TEST_RUNNER_FH_SHOTS_DIR`).

### Calling the hub: the one helper

Every screen calls the hub through `ActiveHub.call`, never through a client of its own. The active hub is in the
environment while the tabs show (`@Environment(ActiveHub.self) private var hub`).

```swift
// A read: re-signs in (one system prompt) on 401 no_session, then repeats once.
let account = try await hub.call { try await $0.account() }

// A write that may need a step-up: Face ID with `stepup.text` filled with the action's words, then repeats once.
let link = try await hub.call(stepUp: L.stepUpActionInvite) { try await $0.createInvite(request) }
```

- `403 step_up_required` → the step-up ceremony (Face ID with the app's key), then the call once more. Concurrent calls share one ceremony.
- `401 no_session` → sign in again with one prompt, then the call once more. When that is cancelled or fails, the
  hub's sign-in screen (O7) replaces the tabs with the capsule «Сеанс истёк — войдите снова».
- Any other `HubError` is thrown to the caller: show it with `.errorAlert($error)` (the web's words, IA §8.1).
- `CancellationError` means the action was dropped: the person cancelled Face ID, or the helper already said why
  (`stepup.failed`, `ios.login.no_key`), or signing in again did not happen. Say nothing; undo what the screen showed
  (a switch flips back).

```swift
do {
    try await hub.call(stepUp: L.stepUpActionRemoveMember(name)) { try await $0.removeMember(id: id) }
    model.showToast(L.memberRemoved(name))          // the success capsule
    await hub.refreshBadges()                       // after a write that changes the badges
} catch is CancellationError {
} catch {
    self.error = error                              // `.errorAlert($error)` shows it
}
```

The `stepup.action.*` words are each package's own strings (`L` extensions in its folder). Also on the active hub:
`me`, `isOwner`, `isSuperadmin`, `document` (discovery: `name`, `version`, `gatekeeper.device_links`,
`gatekeeper.recovery`), `refreshMe()`, `refreshBadges()`, `signOut()`. On the model (`@Environment(AppModel.self)`):
`showToast(_:symbol:)`, `tab`, `addHub()`.

A sheet closes when a link arrives: put `.closesOnLink($isPresented)` on the view that presents it.

### Connecting a hub

Every hub signs in with the app's own key (HubKit's `AppAuthenticator`, Face ID before each use); no domain is built
into the app, and it has no associated domains or universal links. The app key's pending state follows the finish
(NATIVE.md "Registration"): kept on success, deleted on a 4xx refusal, left pending without an answer.

A hub whose discovery says `gatekeeper.app_connect` is connected through its own page (`Model/AppConnectFlow.swift`;
the contract is the gatekeeper's NATIVE.md "App connect" and IA §3.1): `ASWebAuthenticationSession` (behind the
`WebSheet` protocol in `AppEnvironment`, not ephemeral, from the key window) opens `/connect-app#c=…&s=…` (O7's
«Войти через сайт хаба», when this iPhone holds no key for the hub) or `/join#t=…&c=…&s=…` (a scanned or pasted
one-time link). The callback `familyhub://connect?…&iss=<origin>` is parsed strictly and its state and its issuer (the
origin the sheet was opened on) checked first, so a code that another hub's page issued never reaches the exchange; the
code is exchanged with the PKCE verifier for a device link, which is redeemed with a new key registered without a
prompt of its own (`SignInCoordinator.register(…grant:)`, which takes the exchange's `AppConnectToken`; every other
registration asks for Face ID), then the hub is adopted as after a device link. A hub without `app_connect` keeps the
earlier paths (QR, paste after an app link, O4–O6).

When discovery also says `gatekeeper.app_attest`, the exchange carries Apple's App Attest proof of the app (the contract
is APPATTEST.md; HubKit's `Attest/`): once the page has approved, the flow makes a new key, attests it bound to the hub's
`public_url`, the code and the verifier, and sends `key_id` and `attestation` with them. An iPhone that can't attest
(`AppAttester.isSupported` is false) says so before the sheet opens; a failure of Apple's service keeps the approved
code and offers «Повторить» with a new key; a hub that refuses the proof (`400 attestation_invalid`) stops it. The tests
use `FakeAppAttester`; only a real iPhone can produce a real attestation.

**No entitlement.** The app has no App Attest entitlement (its entitlements file is for pushes only): an app distributed
through TestFlight or the App Store attests in the production environment without one. A device build run from Xcode attests in the
**development** environment, which the hub refuses unless it runs with `FH_APP_ATTEST_DEVELOPMENT=on`; the simulator
can't attest at all, so an App-Attest hub can't be connected from it (the tests and `-fakeHub` use the fake attester).

Before the sheet opens on a hub that is not saved on this iPhone, the person confirms its address: a scanned or pasted
`/join` link shows the hub's name and address first (`LinkFlow`'s `confirmHub` phase); `familyhub://open?hub=X&kind=connect`
opens O1a with X prominent and asks the same; a typed address is its own confirmation (O7 then shows the hub before
«Войти через сайт хаба»). A hub already saved skips the step.

**Connecting an assistant (C4).** The app has no embedded browser: no `SFSafariViewController`, no `WKWebView` (the
sign-in sheet above is the system's `ASWebAuthenticationSession`, and every other link opens in Safari or the app that
claims it). A service page's connect section holds the address and two buttons (`AssistantConnector`,
`UI/Services/AssistantConnect.swift`):

- **Connect in Claude** hands Claude's add-connector link to the system (`URLOpener`): the Claude app opens on its "Add
  custom connector" dialog with the address filled in, or Safari without the app. When the app is active again, the
  service's connections are read once.
- **Connect in ChatGPT** opens `ChatGPTSheet` and no link at all. ChatGPT adds custom connectors only on its website, and
  a link to chatgpt.com would open the ChatGPT app, which cannot. The sheet (the web's `connect.chatgpt.sheet.*`, same
  words in 14 languages) has the title, one lead sentence, three numbered steps, the service's address in a monospaced,
  selectable box under step 2 with Copy ("Copied" feedback, `UIPasteboard`) and Share (`ShareLink`, the address as
  plain text), and Done. "chatgpt.com" is plain text; the sheet has no links. Nothing is copied by the tap that opens it.
  When it closes, the connect section opens and the connections are read (and once more when the app is next active: the
  person adds the connector on a computer, then comes back). The step-2 wording (ChatGPT's own menu names, kept in
  English) lives in one string, `connect.chatgpt.sheet.step2` in `Services.xcstrings` (and in the gatekeeper's
  `ui/src/i18n/*.json` for the web), so a rename on ChatGPT's side is one edit.
- **The browser-key step** (`BrowserKeyStep`) comes first when the person holds only the app's own key on a hub that
  offers device links, because ChatGPT and Claude sign in to the hub in a browser, which needs a passkey it can use.
  «Add a key for the browser» issues a device link (Face ID step-up) and opens it in the system's authentication sheet
  (`WebSheet`, `ASWebAuthenticationSession`, not ephemeral: the passkey lands in the person's Passwords and the sign-in is
  shared with Safari; iOS asks once to allow the sign-in). The sheet ends on Cancel (`WebSheetError.closed`) or when the
  /join page's done screen sends the person back with «Open in the app» (`familyhub://open?hub=…`, which carries nothing
  the app uses): both are the same to the app, which reads the passkeys again and goes on if the browser now has one, and
  withdraws an unused link otherwise. A sheet that could not be shown is an error, and the link is withdrawn too.
- **The demo** shows ChatGPT's sheet with the demo's sample address (nothing leaves the device) and explains Claude's
  button in a sentence.

DEBUG: `-servicesOpen <module> -servicesSheet chatgpt|browser-key` stages the sheet; `-fakeAppKeyOnly YES` leaves Alice
with only the app's key (the browser-key step first; the fake sheet saves a passkey and ends). Tests:
`AssistantConnectTests` (the model, with fakes: the sheet, Copy and Share, the key step through `FakeWebSheet`, that ChatGPT
never calls a URL opener), `ChatGPTSheetUITests` (the sheet and its steps, Copy, Done, close, the key step first) and
`DemoUITests`.

A token link enters the app only from the app's own scanner or the system paste control (after
`familyhub://open?hub=X`, only a link of X; also a link typed into O1a); the pasted clipboard item is cleared once the
link is used. `familyhub://open?hub=X&kind=connect` opens O1a prefilled with X.

### Running on a fake hub

Debug builds take launch arguments that run the app on `FakeHub` (HubKit) instead of real hubs; Release builds ignore
them. The full list is in `App/DebugLaunch.swift`; the main ones:

```sh
xcrun simctl launch <udid> com.devxpro.familyhub -fakeHub default            # Alice, owner and superadmin, signed in
xcrun simctl launch <udid> com.devxpro.familyhub -fakeHub signed-out         # O1, no saved hub
xcrun simctl launch <udid> com.devxpro.familyhub -fakeHub default -fakeLink invite -fakeStep passkey
xcrun simctl launch <udid> com.devxpro.familyhub -fakeHub default -fakeState hub-too-old
xcrun simctl launch <udid> com.devxpro.familyhub -fakeHub signed-out -fakeConnect YES -screen signin   # «Войти через сайт хаба»
```

`-fakeHub <scenario>` takes the web mocks' scenarios (`default`, `member`, `signed-out`, `fresh`, `trouble`, ...);
`-fakeLink invite|owner|device|recovery|dead|paste-invite|...`, `-fakeStep name|family|passkey|done`,
`-fakeState offline|unreachable|hub-too-old|app-too-old|not-allowed`, `-fakeSaved signed-out`, `-fakeSecondHub YES`,
`-fakeKnown YES`, `-fakeFresh YES` (the last launch's saved hubs are not kept), `-fakeLatency <s>`, `-fakePush allowed|prompt|notnow|denied|demo` (pushes: `prompt` shows the
permission screen; `-screen family -familyScreen notify` opens «Уведомления и звонки»), `-fakeBreak offline|unreachable` (with `-fakeBreakAfter <s>` and `-fakeHealAfter <s>`: the hub
or the network goes after the tabs showed, and comes back), `-fakeConnect YES` (app connect; the fake page approves), `-screen scan|address|signin|family|hub|admin` (with
`-fakeAddress <text>` and `-fakeAddressGo YES` for O1a), `-fakeTabPins all|empty|none` (tab pins: every tab pinned at first, nothing pinned yet, or an older hub without pins), `-servicesOpen <module>` / `-servicesScreen <module>` (a service's page, a module's screen pushed in Services), `-fakePeople YES` / `-fakeTabPage <module>:<section>:<row>` / `-fakeTabPageEdit YES` (the people-and-pages sample, see "Module tabs"), `-fakeTabLog <path>` (the tab actions and forms the fake hub received,
written to that file: the UI tests' record of what was sent), `-fakeTabForm <module>:<action>` (opens a document
action's form), `-fakeLongForms YES` (six more text fields on the school module's setup and its "Portal login" form, for
keyboard layout checks), `-fakeSealedLogin YES` (the "Portal login" form's login is a sealed field with the
`username` hint, plus a text alias: a vault's "Add a login" form), `-fakeSetupCode check|auto` and `-fakeNoSetup
<module>` (setup codes, see "Setup codes"), `-appearance light|dark`. Add
`-AppleLanguages "(ru)"` for Russian. The fake hubs keep their saved hubs in a defaults suite of their own and never
touch the Keychain.

The unit tests build their own models on FakeHub (`FamilyHubTests/Support/AppTestSupport.swift`; `ScriptedHub`
scripts a failure of any call).

### The demo

«Try the demo» on the welcome screen (O1, under the real ways in, only when the app has no hub) opens the whole app on a
sample family, in Release too, so anyone who finds the app without a hub, and App Review, can see every feature
(`Model/Demo.swift`, `UI/Demo/`, table `Demo`).

- **What runs.** A second `AppModel` on `AppEnvironment.demo(hub:)`: a `FakeHub` of `FakeHub.Scenario.demo` (HubKit
  `FakeHubDemo.swift`), the fake connector, push system, call system, public notify API and ceremonies, the manual
  network monitor, no snapshots. The app's own model only holds it (`AppModel.demo`); `AppRoot` draws the demo's model in
  place of the app's screens (`RootView` on the demo's model, `DemoRoot`). The demo therefore holds none of the real
  saved hubs, sessions, keys or snapshots, and cannot reach them. Its saved hub lives in the defaults suite
  `familyhub.demo`, emptied when the demo starts and when it ends.
- **The family** (written in English, shown in the app's language: see **Its language**): "Our Family", with Alice
  (the viewer: owner and superadmin), Sam, Bella, Riley and Dana, and two other families for the Admin list. It runs
  twelve services, all deployed, healthy and on for the family, each with its own icon (a white Lucide glyph on a
  rounded square in one iOS system colour, `FakeHubDemoIcons.swift`; made by a script, not by hand) and notification
  kinds:
  - Reminders (a tab: people chips, row pages, the "+" form, the people and pages sample; alerts and calls), School Diary
    (a tab: lessons, grades, messages, a note form, a portal-login form), Photo Album (access for selected people) and
    Notebook (a personal two-step setup: any code and any password work);
  - Bank (the family card's balance, `$1,284.50`, and the latest payments), Chats (four new messages from a grandparent,
    a class parents' group, Sam and Dana), Kindergarten (today's menu, a note from the teacher, an absence), Car
    (insurance renews in 12 days, the next service, the parking; alerts and calls), Pets (Max the dog and Luna the cat: a
    vet visit, a vaccination due, feeding times), Weather (today and four days), Shopping list (five items with a
    "Done" action) and Passwords (a vault's tab, words and forms: «Add a login» in the header, a computer with its page,
    a «Connect a computer» call to action that opens the pairing form, eight logins with monograms folded to four and
    «Show all», each with «Edit» at the top right of its page, and the sign-in activity with status symbols). The
    diary's header buttons have icons. A reminder only for the viewer carries no people pills, as the real module
    sends it.

  Only Reminders and the diary are pinned to the tab bar; the other tabs open from Services. The allowlist also holds
  Recipes and School Portal (known, not deployed: «Add a module» can install them), and School Diary has an update to
  install. Times are relative to the clock. Names are Alice, Sam, Bella, Riley, Dana (pets Max and Luna); addresses are
  `example.com`.
- **Its language.** The demo's words are written in English in HubKit and go through `FakeHub.demoTranslate`, which
  `AppModel.enterDemo()` sets before it makes the demo's hub: the table `DemoContent` (`Resources/DemoContent.xcstrings`,
  keyed by the English text; a word without a translation stays English). The dates the demo writes into its rows
  (weekdays, months) follow `FakeHub.demoLocale`, the app's language. Unset (the tests), both leave the English as it
  is. The table is translated into every language of the app like the other tables (`scripts/l10n/`; keep each `%@`
  and the names). Names, devices, "Family Hub", example addresses and commits are never translated.
- **Nothing leaves the device.** No network, no push or device registration with a real service, no Keychain key, no App
  Attest, no CallKit. Every link is explained instead of opened (`\.openURL` is overridden), as are the assistants'
  Connect buttons, the test notification and call, and «Add a hub» (`AppModel.explainDemo`: one sentence in the
  capsule). Signing out, removing the hub and deleting the family leave the demo. A link handed to the app while the demo
  runs is dropped. Confirmations (device keys) are not offered: the demo hub does not say `confirm`, so the passwords
  module's forms (sealed to the iPhone) and its pairing answer «This action is not in the demo.».
- **The badge.** «Demo» in the top bar (leading) of the first screen of every tab (`DemoBadgeItem`, in the module tabs,
  Services, Family and Admin roots). It opens a menu: "Sample data. Nothing leaves this iPhone." and «Leave the demo»,
  which drops the demo and shows the welcome again.
- **DEBUG launch arguments** (ignored by Release): `-demo YES` starts straight in the demo (on an empty fake environment,
  so leaving shows the welcome and nothing real is read); `-demoTab services|family|admin|<module id>` selects a tab
  once the demo is up (a module id opens that module: its tab in the bar for `reminders` and `school`, else its screen in
  Services, as «Open» does: `bank`, `chats`, `kindergarten`, `car`, `pets`, `weather`, `shopping`, `passwords`;
  `-demoPin passwords` puts that tab in the diary's place in the bar); `-demoBadge hidden`
  hides the badge (store screenshots). To open a deeper screen, add the existing arguments, which work in the demo:
  `-screen hub`, `-servicesOpen <module>`, `-servicesConnect <module>` (the service's page with its «Connect to an
  assistant» section open), `-servicesScreen <module>`,
  `-fakeTabPage reminders:today:t1`, `-fakeTabPageEdit YES`, `-fakeTabForm <module>:<action>`,
  `-fakeTabConfirm <module>:<section>:<row>:<action>`, `-appearance light|dark`, `-AppleLanguages "(ru)"`. With
  `-fakeConfirmKeys YES`, `-fakePrefill <offer>` or `-fakePairing YES` the demo's hub says `confirm` and this iPhone's
  keys are made (software keys behind a Face ID that says yes), so the passwords module's forms and pairing run for
  screenshots; `-fakePrefill real` also makes its first login one this iPhone saved, so its «Edit» opens filled. For
  example:

```sh
xcrun simctl launch <udid> com.devxpro.familyhub -demo YES -demoTab reminders -fakeTabPage reminders:today:t1 -appearance dark
xcrun simctl launch <udid> com.devxpro.familyhub -demo YES -demoTab services -servicesOpen school -demoBadge hidden
xcrun simctl launch <udid> com.devxpro.familyhub -demo YES -demoTab bank -demoBadge hidden          # an unpinned tab
xcrun simctl launch <udid> com.devxpro.familyhub -demo YES -demoTab services -servicesConnect pets   # Connect section open
xcrun simctl launch <udid> com.devxpro.familyhub -demo YES -demoTab passwords -demoPin passwords -demoBadge hidden \
  -fakePrefill real -fakeTabConfirm passwords:logins:l1:edit -AppleLanguages "(ru)"       # the edit sheet, prefilled
```

- **Screenshots.** `FinalShotsUITests` takes the polished tabs, pages and forms of the demo, in Russian, when the runner
  has `TEST_RUNNER_FH_SHOTS_DIR=<folder>` (with `TEST_RUNNER_FH_SHOTS_APPEARANCE=dark|light` and
  `TEST_RUNNER_FH_SHOTS_SIZE=default|ax3`); it is skipped otherwise. An XCTest screenshot leaves a secure field blank, so
  the prefilled edit sheet is taken with `xcrun simctl io <udid> screenshot` after the launch above.

- **Release.** A Release build has none of the DEBUG arguments (`-fakeHub`, `-demo`, `-demoBadge` are not in its binary).
  `ReleaseDemoUITests` drives a Release app on a simulator: build with `xcodebuild build -configuration Release -destination
  "platform=iOS Simulator,id=<udid>" -derivedDataPath build/DerivedRelease CODE_SIGNING_ALLOWED=NO`, copy the Debug
  `.xctestrun` (from `build-for-testing`), set its `UITargetAppPath` and the app in `DependentProductPaths` to the Release
  `FamilyHub.app`, and run `TEST_RUNNER_FH_RELEASE_APP=1 xcodebuild test-without-building -xctestrun <file> -destination ...
  -only-testing:FamilyHubUITests/ReleaseDemoUITests`. It launches with `-fakeHub default -demo YES`, expects the real
  welcome, enters the demo, visits every tab and a row's page, and leaves. `TEST_RUNNER_FH_SHOTS_DIR=<folder>` and
  `TEST_RUNNER_FH_SHOTS_SUFFIX=light|dark` (with `xcrun simctl ui <udid> appearance light|dark`) save a screenshot of each
  step. (The unit tests do not build in Release: they use DEBUG-only test doubles.)
- **Tests.** `FamilyHubTests/Demo/DemoTests.swift` (the model, the separation from the real hubs, leaving) and
  `FamilyHubUITests/DemoUITests.swift` (enter, every tab and its badge, a row's page, a form, an explained button,
  leave: the welcome shows and no hub was added). HubKit: `FakeHubDemoTests`.

### Connection states, refreshing and accessibility

- **The connection (IA §8, G2 and G3).** `ActiveHub.call` reports every answer and every network failure to
  `ActiveHub.connection` (`Model/HubConnection.swift`). While the tabs show, a failure raises the bottom accessory of the
  tab bar (`ConnectionBanner`): «Нет подключения» (the iPhone has no network: the content dims and takes no taps) or
  «Хаб не отвечает» with «Повторить». Retries run at 2, 5 and 10 s, then every 30 s, at once when the network returns
  (`NetworkMonitor`, an `NWPathMonitor`) and when the app comes back; nothing is probed without a network. The full
  screens before the tabs (first launch, O3, O7) use the same schedule through `HubProblemView` and quiet retries
  (`connect(quiet:)`, `start(quiet:)`: the screen stays until there is an answer). An error alert is never shown for a
  failure the banner already says.
- **Reading again.** `ActiveHub.refreshEpoch` grows when the app returns from the background and when the hub answers
  again after a problem; a screen that loads data adds `.onHubRefresh { await model.load() }`. After more than five
  minutes away, discovery is read again (`sceneBecameActive`); a hub that became too old, too new or not allowed shows
  its full screen.
- **Dynamic Type.** Rows that have a picture, texts and a trailing part are an `AdaptiveHStack`: side by side, stacked
  from the accessibility sizes on. Tiles and avatars scale with the text (`tileFactor`, at most 1.8×). A name that may be
  one long word takes `.nameText()`, a subtitle that may be cut takes `.readableLineLimit(n)`, a bar pinned above the
  safe area is `.pinnedBottomBar { }` (its words stop growing at the first accessibility size). Never add a fixed height
  or a one-line limit without one of these.
- **Colour.** Words in a status colour use `Color.successText`, `.warningText` and `.dangerText` (the web's `--*-text`
  tokens, AA on both backgrounds); the plain system colours stay for dots, glyphs and tiles.
- **Motion.** `.calmAnimation(value:)` turns an animation into a short fade with Reduce Motion; bounce effects are off
  then.
- **Haptics.** `showToast` plays success by default, a warning for a revoke or a removal (`haptic: .warning`) and nothing
  for a copy (`haptic: nil`); an error alert and the connection banner play error and warning.

### Snapshots

The app draws the last answers it had and reads the hub again quietly (stale-while-revalidate), so nothing jumps at
launch or on refresh. The store is HubKit's `SnapshotStore` (an actor); the app's side is `ActiveHub.snapshot` and
`ActiveHub.keep`.

- **What is kept**, per hub (origin) and person: discovery and `me` (without the one-time recovery notice); the account
  (people, invites, modules, so the module tabs and the badges), connections, why a service is unwell, whether each
  personal setup is configured (never its fields or values); each module's tab document per language, without its rows'
  links; the icon hashes; passkeys, device links (without links), sessions; «Notifications and calls» (switches and
  devices); the superadmin's modules, kept data, alerts, families and allowlist (dropped once `me` says the person is
  no longer the superadmin). Never kept: tokens, session data, device secrets, capabilities, recovery codes, passwords,
  setup forms and their values, sealed fields, Telegram's alert settings (a form), and the live views (deploy jobs and
  their logs, the audit logs, release checks). HubKit's `SnapshotKeysTests` pins the JSON keys a file may hold and a
  list of banned ones.
- **Where**: `Application Support/HubKit/snapshots/<keyed hash of the origin>-<keyed hash of the person>.json`, keyed
  with the install's random salt (`SnapshotSalt`: the app's own Keychain group, this device only), in the app's own
  container (no app group: the notification extensions cannot read it). Written atomically, with
  `FileProtectionType.complete` everywhere but the simulator and macOS (whose file system has no class to keep); the
  folder and every file are excluded from backups on each write. A schema version leads the file; a file that does not
  decode, of another version, or naming another hub or person is deleted and ignored. At most 4 MiB a file (tab
  documents go first, the largest first) and 16 files. At each start, files of no saved hub and person and of another
  schema version are deleted.
- **The launch**: with a snapshot and a session in the Keychain the hub is `ready` at once (the `starting` state is the
  background for the moment of reading the file), with no connecting screen and no placeholders. A snapshot past the
  person's access term or the session's end (by the device's clock) is deleted and not shown; a launch without a
  session deletes it. Discovery and `me` run in the background, and **no call leaves before discovery's verdict**: every
  `call` waits for that one discovery read (the screens keep drawing). A blocking verdict blocks the hub, a session that
  is gone goes to sign-in, `access_ended` and `forbidden` show their screen and delete the snapshot, no answer raises
  the banner (and the hub's next answer tries again). Step-up, signing in again, adding a passkey and the sign-in screen
  use discovery read in this run, never the snapshot's. A file that can't be read (a locked device) is never written
  over: the snapshot waits for the data to become readable.
- **The screens** make their models with the view and seed them from the snapshot; still bars show only without one
  (the first visit of a screen on that hub). A read sets a value only when it changed and keeps it with `keep`. A
  failed read keeps the content: the banner for connectivity, the actions' alert once (until a read succeeds) on
  Services and «Notifications and calls», silence elsewhere. A module tab keeps its document only through connectivity
  problems; any other refusal clears it, on screen and on disk. Writes always go to the hub.
- **Deleted** on signing out, when the session ends (before the session is forgotten), when another person signs in on
  the hub, on removing the hub and on deleting the family; a module's tab documents go when the account no longer has
  the module's tab. A hub instance that stops being the active one is retired: an answer that lands after a switch, a
  sign-out or another person is dropped and never written.
- **`-fakeHub`** keeps its saved hubs and its snapshots (`snapshots-fake`, salt in the defaults) between launches (not
  with `-fakeLink`), so a second launch starts from the snapshot as the real app does.

## Pushes and calls

The hub's alerts and calls (docs/PUSH.md) reach the app for every hub it is connected to whose discovery says `push`.

- **Entitlements** (`FamilyHub/FamilyHub.entitlements`, written by XcodeGen from project.yml): `aps-environment` (Xcode
  writes `production` into an App Store build), time-sensitive notifications, and two Keychain groups: the app's own
  (first, so it stays the default group of the sessions and the app's keys) and `<team>.com.devxpro.familyhub.shared`,
  which it shares with the Notification Service Extension. `UIBackgroundModes: [voip]`. The Info.plists of both name
  the shared group (`FamilyHubSharedKeychainGroup`).
- **The permission** is asked once, on «Уведомления и звонки» after the app first connects to such a hub (never at
  launch): «Разрешить» asks the system, starts PushKit and the alert token, and registers this iPhone everywhere (calls
  are registered even when the system says no: CallKit does not ask); «Не сейчас» registers nothing, and Семья →
  «Уведомления и звонки» offers «Получать на этом iPhone». The answer is kept (`push.decision`).
- **Registration** (`PushRegistrar`): a device entry per hub and person (HubKit's `PushDeviceEntry` in
  `KeychainPushKeyStore`), `PUT /api/me/devices/{id}` with the session, a new token with the device's own secret (no
  session, in the background), one loop per device where the latest word wins, retries at 5, 20 and 60 s. Signing out
  of a hub or removing it deletes its devices there first. Removing this iPhone on the page keeps it off for that hub.
  Every put of the iPhone's own entry carries `lang`, the language the app shows the hub in (the tag of `?lang=`): the
  hub writes its own alerts (the tunnel's) in it. iOS starts the app again when its language changes, so the next put
  carries the new one.
- **Other apps' devices.** The page lists every device the hub lists, an Android phone's (`android`) and a platform
  this app does not know too, by the hub's name for it with a plain phone icon, and removes it like any other. Ring and
  tests follow the web: such a device has «Звонить на это устройство» and both tests only with its push token
  (`alerts`). The iPhones' and watches' cards are as before (the tests on this iPhone and its watch only).
- **Calls** (`CallCoordinator`, ported from VoxBridge's hub branch): every VoIP push is reported to CallKit at once
  (one that cannot be opened rings as «Family Hub» and ends at once); the screen shows the call's `title` as the
  caller, where a contact's name would be (a reminder's text, as in VoxBridge), and the module's name as the handle; the ring follows the hub's call state every 3 s;
  answering tells the hub and reads `speech` (else `title`, then `body`) aloud in the text's language; declining tells
  the hub; no answer ends at `exp` + 1 s. A call that rang here (the same hub and id) is never rung again until `exp`
  + 15 min: a replayed or re-sent push of it is reported and ended at once (HubKit's `PushSeen`, list `calls`).
- **Alerts**: the extension replaces `PUSH_TITLE`/`PUSH_BODY` («Family Hub», «Новое уведомление», in `Localizable`)
  with the opened title, the sender (always the hub's `module_name`, else the module's id; never the module's own
  `subtitle`, which becomes the text's first line), text and thread. It writes nothing into `userInfo`. A notification
  it showed in the last 24 h (the same hub and id, list `alerts`) goes to the list quietly (passive, no sound): hiding
  it altogether needs Apple's filtering entitlement. In front they show as banners, but a quiet one only goes to the
  list (`ForegroundPresentation`, in `Shared/`: both `willPresent` handlers answer `[.list]` for a passive one). An
  alert the hub sent quiet (no sound, `interruption-level` `passive`: the tunnel's «restored», which replaces the «down»
  of the same drop through their shared collapse id) stays passive; the extension never raises its level.
- **A tap** opens `r`/`s` again and uses only the opened `live`, `url`, `module`, `hub` and `kind`; no other `userInfo`
  key is trusted, and a push that does not open, a test alert or a tap already acted on in the last 24 h (list `taps`)
  just opens the app. An alert with `live` opens the module's screen viewer ([The screen viewer](#the-screen-viewer));
  else a link under the module's own public path on its hub (`/api/<module>/public/`, `TabLinks`) opens at once;
  any other, the hub's other paths included, asks first and shows its host in ASCII
  (HubKit's `LinkHost`: punycode, as tab links); else the module opens (`AppModel.openModule`), switching to its hub
  first. The lists are small, bounded Keychain items in the shared group (`com.devxpro.familyhub.push.seen`).
- **Checking on a simulator.** Pushes from Apple never reach a simulator. `-fakeHub default -fakePush demo` registers
  with the fake hub, keeps the entry in the real shared Keychain group, and writes the fake hub's next alert to
  `Documents/fake-alert.apns` for `xcrun simctl push <udid> com.devxpro.familyhub <file>`. A simulator build without a
  development profile has no `aps-environment`, so the system shows the fallback words without running the extension:
  the extension's opening is covered by the unit tests (`AlertContentTests`), and the rest waits for a device.

## The screen viewer

A module's live session (docs/CONTRACT.md "Live sessions"), e.g. the browser a person takes over to solve a captcha,
opens in a native full-screen viewer (`FamilyHub/UI/Live/`, its words in the `Live` table).

- **One entry:** `AppModel.openLive(module:session:moduleName:)`. A push with `live`, a tab's `live` action and
  `TabActionResult.live` call it. It waits until the hub is in use (a push may launch the app), then opens the viewer
  on a hub whose discovery says `live`; on an older hub, and for an id that is not `l-` and 16 hex digits, the module's
  tab opens instead. `RootView` presents it over the app (`model.live`, the viewer's model).
- **One frame:** the line opens at the tap, never before it (a new viewer closes the session's old one), and the screen
  under it stays for the first picture, at most 300 ms (`model.openingLive`: the tapped control's spinner). The hub's
  `session`, the module's `meta` and `state` and the first picture are one `Arrival`, shown in one turn, without a picture
  1 s after `meta`; until then the mode is unknown and nothing goes to the page. Meanwhile still bars in the shape of
  the module's last screen (`LiveShape` in `UserDefaults`: the page's size and the kind of bar, no address). A reconnect
  keeps the pill, the bars, the zoom and the picture until the new line's arrival; the end keeps the bar's room; a notice
  lies over the picture; a page of another size comes with its own first picture.
- **The line:** HubKit's `HubClient.openLive`, a WebSocket to `/api/account/modules/{id}/live/{session}` with the app's
  session (no `Origin`, no cookies, no redirects); `no_session` signs in again through the call helper. The hub's
  first message, `session`, is the words card (plain text, the module's own attribution); `meta` gives the page's
  title and address, drawn strictly as text.
- **The frame:** JPEGs only, at most 4096 px a side, decoded off the main thread; the newest wins (`LiveFrameQueue`).
  The zoomable picture spans the whole free area between the bars: at zoom 1 aspect-fit and centred (content insets),
  zoomed it fills the area. Pinch and double-tap zoom are local (upright, a double tap fills the area's height; on its
  side 2.5×); in control a tap is a click at that point of the page through the zoom, and one finger at rest zoom
  scrolls the page (`wheel`); zoomed it pans the picture. In watch the zoom and pan work the same and nothing goes to
  the page. «Тёмный экран» (the moon after «Готово», `@AppStorage`, by default the colour scheme's) shows the picture
  inverted like the web's `invert(0.9) hue-rotate(180deg)`; only its pixels change.
- **The scroll stick** (JOY, option A; `LiveStick.swift`): in control only, a 64 pt ball 14 pt in from a corner of the
  free area (bottom right by default), over the picture at any zoom. The knob's pull scrolls the page that way: dead
  zone 6 pt, then 2 + 22 u² notches a second (u = (d − 6) / 26), split by the pull's direction (an axis under 35 % of
  it stays still); each notch is one `wheel` of 100 at the centre of what shows, fixed for the drag, its interval
  jittered ±15 %. A selection tick on the grab, a light tap at top speed. A long press (0.5 s) moves it to the
  nearest corner (`@AppStorage` `fh.live.stickCorner`); untouched for 2 s it fades to 60 %; it hides while the keyboard
  is up. VoiceOver: one element «Прокрутка страницы» with the actions up, down, left, right (three notches), and the
  three-finger swipe on the picture scrolls the page the same way.
- **The keyboard** (JOY part 2, T1; `LiveKeys.swift`): no text bar. The module's `focus` raises the phone's keyboard
  on a hidden, always empty text field with the field's traits (`LiveKeyTraits`: `inputmode` first, then the kind;
  `enterkeyhint` as the return key; secure entry for a password; `oneTimeCode` for `otp`; no autocorrect, capitals or
  spellcheck). Each character goes as `text` (a paste in pieces within 4 KiB), Backspace, return and the row's «⇥ Tab»
  as `key` down and up; «Скрыть» lowers it. A tap outside the field lowers it 400 ms later unless another field is
  reported, a tap on the focused field raises it again, a blur, watch, «Готово» or a drop lower it. The picture zooms
  (up to 2.6×) and pans so the field sits at 40 % of the area above the keyboard. ⌨ above the stick raises it by hand.
  Never in watch. The fake module reports its drawn page's three fields (e-mail, password, one-time code) on a click.
- **Landscape:** only the viewer turns (`OrientationLock` + the app delegate's mask; Info.plist lists landscape); the
  app is portrait again when it closes. The chrome compacts to one row a bar; a rotation resets the zoom to 1 at the
  new size; the remote page's viewport never changes. Each mode's bottom bar is as tall as its own content, and none
  shows while the keyboard is up (T1: no field); when it changes (take, «Готово», a hand-off, the keyboard) the picture
  re-fits in one move, a zoomed one keeping its scale and the page's point under the centre.
- **States:** by the hub's close codes (`LiveRules`): 4002 opened elsewhere («Открыть здесь»), 4001 expired, 4000
  ended (done after «Готово»), 4008 `idle` («Открыть снова»), 4003/4004 no access, 4009 unavailable («Попробовать
  снова»). A drop, the hub stopping or the background is a calm reconnect that keeps the last picture.
- **Watch mode** (`LiveMode`): the module's `state` `watching` makes the screen view-only. The words card's place
  holds the hub's strip «Ассистент работает — вы смотрите» and the filled «Взять управление»; «Готово», the stick, the keyboard and
  taps on the page are off, and nothing of the person's is sent. «Взять управление» sends `take` and the screen is the
  person's when `live` comes, with the hub's line «Вы управляете: …» (an «i»). On a screen that started in watch,
  «Готово» stops input and the viewer stays until the module's `watching`; a screen that started as control ends as
  before. `live` with the reason `handoff` is control with «Ассистент просит вас вмешаться»; other reasons and
  unknown states keep the mode.
- **On a fake hub:** `-fakeHub default -fakeLive live|connecting|typing|replaced|done|expired|ended|idle|noaccess|gone|`
  `unavailable|reconnecting|old-hub|watch|handoff` (with `-fakeLiveFrame <jpeg>`, `-fakeLiveWords person`, `-fakeLiveLog <path>`,
  `-fakeLiveApns <path>`); see `UI/Live/LiveDebug.swift`.

## Confirmations

A module that declares `notify: [confirm]` asks the person to approve something on this iPhone (docs/CONTRACT.md
"Confirmations", docs/PUSH.md "Device keys" and "Confirmations"). The app's code is in `FamilyHub/Confirm/`; the
formats, the keys and the phone's steps are HubKit's `Confirm/` (no UI, tested on the Mac).

- **Device keys** (`DeviceKeyring`): per hub and device entry, a P-256 signing key and a P-256 key agreement key in the
  Secure Enclave, made with `privateKeyUsage` + `biometryCurrentSet` and `WhenUnlockedThisDeviceOnly`, and with them a
  third, the **bundle key** (P-256 signing, `privateKeyUsage` only, no biometry), which signs every bundle this iPhone
  seals and is never registered with the hub; their wrapped blobs and public parts are a record in the Keychain of this device only (`KeychainDeviceKeyStore`, service
  `com.devxpro.familyhub.device-keys`). «Notifications and calls» → «Confirmations» → «Confirm on This iPhone» makes
  them and their proof with one Face ID; `PushRegistrar` then sends them as `keys` with every put of this iPhone's
  entry to a hub whose discovery says `confirm` (an older hub would ignore them). The section shows the signing key's
  fingerprint and «Make New Keys» (rotation: new keys replace both; bundles sealed to the old ones are lost). A hub that
  takes new keys for this device only after a passkey step-up (403 `step_up_required`: the app signed in with another
  passkey than the device's) gets one, then the put again. Keys are forgotten only when they are gone for sure: the
  enrolled faces' hash (`LAContext.domainState.biometry`, saved with the record) changed, or the key no longer loads;
  then the sheet says how to turn them on again. Any other failure after Face ID (a pin the Keychain cannot read or
  save, a signature that fails) sends nothing, keeps the keys and offers «Try Again». Signing out of a hub or removing
  this iPhone there forgets its keys, its pins and its remembered device-sealed form fields.
- **Simulators have no Secure Enclave.** `DeviceKeyProviders.platform` is the one place that picks the provider: the
  Secure Enclave, except in a DEBUG build on a simulator, where `SoftwareDeviceKeyProvider` stands in. That type is
  compiled only `#if DEBUG`, so a release build cannot make or use a software key, and a record names the kind that
  made it (`se` or `software`), so the Secure Enclave provider never uses a software record. Fake hubs and the tests
  use software keys behind a Face ID that says yes. The Secure Enclave and Face ID need a real iPhone.
- **The push** (kind `confirm`): the Notification Service Extension shows its title, the module's label as the sender
  (`ConfirmRequest.moduleLabel`: the hub's `module_name`, which ends with the module's id, `Vault · vault`; the app adds
  the id only for a hub that does not) and "Code 4821. Tap to review." (`push.confirm.body`), time-sensitive only when
  the hub marked it `urgent` (the first 3 an hour per person and module). A tap (`PushCenter.openNotification`)
  opens the sheet on whichever saved hub it came from: the public routes need no session.
- **The sheet** (`ConfirmSheetModel`, `ConfirmSheet`): fetched with the device's capability and checked against the
  push (hub, id, module); the hub's name of the module, the module's title and lines as plain text, the code large, a
  countdown; `expect` values; the receiver with its fingerprint and whether it is trusted. «Approve» asks one Face ID
  (`LAContext` evaluated once for both keys); a receiver seen for the first time first gets the step «Trust X?» with
  its fingerprint (declined: `denied`/`untrusted`). That step lists the receivers this iPhone already trusts for the
  module and warns when the module already has one, loudest when one has the same name (no filled default button
  then), and explains that a receiver set up again needs trusting again. A new receiver is pinned only after its
  bundle verified, opened, held `expect` and was sealed for it; a pin is added, never replaced. A bundle this iPhone's
  bundle key did not sign (sealed by someone else from the public agree key: «This data wasn't saved on this iPhone»,
  `failed`/`open`), a receiver pinned with another identity key, or one whose short-lived key fails, is refused at
  once, before Face ID and before any trust step, unsigned, and the sheet warns. After Face ID `ConfirmEngine` verifies
  the bundle's signature again, opens the bundle, checks
  `expect`, seals the signed envelope for the receiver (or, for `show`, shows the values for the item's seconds behind
  `privacySensitive`, hidden as soon as the app leaves the screen, and sends nothing but the decision), signs the
  decision and sends it, retried on 408, 429, 5xx and network errors until `expires_at` + 15 s; a 409 shows what was
  decided elsewhere. «Deny» sends an unsigned denial, no Face ID. An undecided sheet that is closed sends nothing.
- **Pending banner** (`ConfirmBanner`, over the tabs): the active hub's `GET /api/me/confirms`, read when the tabs
  show, every 20 s in front, when the hub answers again and after a sheet closes; a tap opens the newest through
  `GET /api/me/confirms/{id}?device=` (with this iPhone's capability). A request not sent to this iPhone can only be
  denied there, through the session.
- **Pairing** (docs/CONTRACT.md "Pairing a receiver"): a confirmation with `trust` and no bundle asks this iPhone to
  pin a receiver's identity key. It is approved only on a machine match, never by comparing a code by eye (SR3 H1).
  - **The form.** A `pins: receiver` field always starts empty: a `value` the form brings is ignored, and the field
    gets no AutoFill hint, so only what the person scans or types here is sent. After such a form is taken, the app
    keeps the code it sent, normalised (spaces, dashes and line breaks dropped, upper case), per hub and module for
    ten minutes (`KeptReceiverCodes` in the push defaults: a fingerprint is public), and reads the pending list again.
    The first read of a form with a `pins: receiver` field remembers the field per hub, module and form
    (`KeychainFormSealPinStore` under its own service, `com.devxpro.familyhub.form-pins`); a later read of that form
    without it is refused whole ("This form changed …", `ModuleFormModel.pinsDropped`), and nothing is sent.
  - **The sheet** checks the key's fingerprint (`ConfirmEngine.trustCheck`) against the codes the person entered here:
    a kept one that matches → «Matches the code you entered» with a check mark; codes kept but none matches → «This is
    not the code you entered», Approve disabled, no scanner on the sheet, only Deny; nothing kept (the form was sent
    from the web or another phone, or a hub stripped `pins`) → «Scan the Code» (the form fields' VisionKit scanner;
    `-fakeScan` in DEBUG) and a field «Or type it», and Approve stays disabled until what was scanned or typed is the
    key's fingerprint (a whole code that is not says so). The engine refuses any approval without a match too
    (`ConfirmTrustError`), sending nothing.
  - **The trust step's protections.** The sheet says "<name> will receive the data you approve in <module>", lists
    the receivers this iPhone already trusts for the module, and warns as the trust step does: loudest for one of the
    same name (a number the module adds to a taken name, `macbook-pro-2`, counts as the same name), and then «Deny»
    comes first and «Approve» is not the filled default.
  - «Approve» asks one Face ID, with no trust step of its own, pins the receiver in the trusted receivers (so its later
    logins need no trust step), uses a kept code up and sends a signed decision with no envelope. A pairing's sheet has
    no large code card; its countdown sits under the «Pair with» section. A receiver id pinned with another key is
    refused (`receiver_changed`), a key that does not decode too (`receiver_key`). The iPhone registers
    `confirm_features: ["trust"]` with its device keys: the hub sends pairings only to devices that list it. Signing
    out of a hub forgets its kept codes and its remembered `pins` fields.
- **The sealed prefill** (docs/CONTRACT.md "Sealed prefill"; SR1 §2.2). An edit form whose read carries `bundle`
  (the module's stored bundle of the row) is filled after one Face ID, on its first read only (`ModuleFormModel.prefill`):
  - before Face ID, with the phone's own state only (`SealedPrefill.preflight`): the form takes a prefill (field keys
    unique and of the key form, a `sealed` field with `seal: device` and no other field naming it, no `pins`), the
    bundle parses, is sealed to this iPhone's key agreement key (another of the
    person's iPhones: «saved on another iPhone»; a key no device holds: «can no longer be opened») and is signed by this
    iPhone's bundle key for this hub, module, account, person and form (else «couldn't be opened»). None of these asks
    for Face ID;
  - the Face ID (reason «Open saved data · <the hub's module label>») unlocks only the key agreement key
    (`DeviceKeyring.openBundle` through a `DeviceBundleOpener`, which has no `sign` and ends at once); a cancel shows
    «The data wasn't opened» and «Open with Face ID», which retries the first read's bundle only. Keys that are gone are
    never deleted here;
  - after it (`SealedPrefill.fill`): every sealed value is for a field sealed to the device, every bound key is a text
    field, and every text field is byte for byte the text the bundle was sealed with (else «doesn't match this entry»).
    Then the sealed fields are filled, the footer says «Opened with Face ID», ✓ waits for a change and is off while
    every sealed field is empty, and every save seals a fresh bundle for the form opened;
  - a filled value is drawn in clear only when the form draws it in clear and no read on this iPhone ever drew that key
    masked (a monotonic record per hub, module and key, `KeychainFormSealPinStore.masksService`; no record: masked;
    "masked" is written before "seen", and a key whose "masked" write failed is not "seen"). Trust on first use: the
    first reads after an install or sign-in trust the form. Sealed inputs have Writing Tools off. The eye turns an
    opened password into a plain input (a full-access keyboard, VoiceOver and the clipboard can then read it, as for
    the username drawn in clear); a module's refusal never focuses a field holding an opened value, only scrolls to
    it;
  - the card is covered at once (synchronously in `onChange`) on `.inactive` and `.background`, and while the screen is
    captured, a capture already running when the sheet, the values or `show` appear included (the confirmation's shown
    values too). `ModuleFormModel.coverGate`: `.background` with opened values (or values that land while the app is
    there, or a background seen while the bundle was opening) sets `needsBiometric`; the next `.active` runs the
    biometrics-only check (`checking`), and only a pass clears it; a nested `.active` (the prompt's own) and the end of
    a capture never uncover meanwhile; a cancel wipes and locks it with «Open with Face ID». The values are wiped on
    `protectedDataWillBecomeUnavailable`, after 60 s in the background while the app runs, on `.active` when 60 s or
    more passed (no check), on `protectedDataDidBecomeAvailable` while gated, and on every dismissal (`initialValues`
    too, by the keys of the form they were opened into; a swipe cannot close a filled sheet; a dismissal by the app's
    own state wipes in `onDisappear`); a Face ID that ends after the sheet closed fills nothing. A suspended app keeps
    them in memory, covered, until it runs again. Text edits survive;
  - a later read of a filled form whose schema differs, or that is weakened, wipes and falls back; the opened values
    come back only after a module's refusal (422, never on the 400 branch or a re-read);
  - in a fallback the sealed fields say «No changes» (empty ones keep the stored values), all of them or none; an edit
    form with two or more of them sends them all or none in every mode (with no bundle offered too, and in prefilled
    mode an opened value may not be emptied alone), as a bundle replaces the stored one whole;
  - a form (or setup step) whose field keys are not unique and of the key form is «Update the app»
    (`ModuleForm.hasValidKeys`, `FieldRule.validKeys`), and `payload` / `bundleParts` never send or bind a key a
    device-sealed field uses (SR2 H-1);
  - every form's submit reads the pending confirmations afresh first (R4); tab and row actions use the cached list (up
    to about 20 s old, see docs/SECURITY.md);
  - changing an address in a filled form shows «The login and password will be entered on this site».
  DEBUG: `-fakePrefill real|mismatch|other|gone|forged|cancel|none` with `-fakeTabConfirm school:logins:k1:edit`,
  `-fakePrefillLock YES`, `-fakePrefillMasks none`. Tests: `SealedPrefillVectorTests` (the shared vector),
  `DeviceBundleOpenerTests`, `DeviceFormTests` (the key rule), `SealedPrefillAppTests` (with SR2's cases: a shared
  key, the gate's races, all-or-none, the wipes). FakeHub's `appendFormField` serves a form as a lying hub would.
- **Trusted receivers** (TOFU, `KeychainReceiverPinStore`, service `com.devxpro.familyhub.receiver-pins`): per hub,
  module and receiver id, the identity key, its name and since when. «Confirmations» → «Trusted receivers» lists them
  per service with «Forget».
- **Per-module switch**: on a hub whose `GET /api/me/notify` lists `confirm` among a module's kinds, «Notifications and
  calls» shows «Confirmation Requests» next to its other switches (`PUT /api/me/notify/{module}` `{"confirm": bool}`):
  off, the hub sends no push for them, and they still wait in the banner.
- **Forms sealed to the device**: `DeviceKeyring.sealBundle` seals a submission's device-sealed fields, with its text
  fields bound in, to this iPhone's own key agreement key (never to a key it was sent) and signs it with the bundle key
  (no Face ID); the module form sheet calls it (see "Document actions and forms"). Such fields have a card of
  their own, whose footer says the data stays on this iPhone (no lock beside a label). The first time a form shows one, the field is remembered
  per hub, module and form (`KeychainFormSealPinStore`, service `com.devxpro.familyhub.form-seals`); a later read of
  that form where the field is gone, not `sealed` or sealed elsewhere is refused whole ("This form changed …"), and
  nothing is sent.
- **On a fake hub**: `-fakeConfirm login|show|plain|mismatch|forged|changed|twin|banner` (keys made, the fake module
  asks, the sheet opens; `banner` waits in the banner; `twin`: another receiver of the same name is trusted; `forged`
  names a bundle the fake module sealed itself, which is refused; the others name bundles this iPhone signed,
  `FakeHub.usePhone`), `-fakeConfirm pair|pair-mismatch|pair-scan|pair-twin` (a pairing with the waiting Mac's code
  kept, another code kept, nothing kept, the code kept with a same-name receiver trusted already), `-fakePairing
  YES|prefill|stripped` (the "Pair a Mac" form; `prefill` and `stripped` serve it as a lying hub would, prefilled with
  a stranger's code and, for `stripped`, without `pins`, and pair the stranger's key whatever code is sent),
  `-fakeConfirmKeys YES` (keys only). `ConfirmSheetUITests` and `PairingUITests` drive them.

## Export to another app

A module's tab action with `export` (docs/CONTRACT.md "Tabs", the action kind `export`; Vault's «Move to 1Password»)
moves sealed logins this iPhone saved into another app through the system's Credential Exchange (iOS 26,
AuthenticationServices). Nothing is posted as a tab action, and nothing is reported to the module or the hub.

- **Which logins.** A row's or a page's action moves its own login at once (`ids: [row]`). A document's action reads
  the list (`POST /api/account/modules/{id}/tab/export` without `ids`, the app's session only) and shows a checklist
  (`Export/ExportChecklist.swift`: titles and subtitles, «Select all», at most 50 ticked), then asks for the ticked
  ids' bundles. The field mapping (`url`, `username`, `password`) is the hub's copy of the manifest's export; the app
  runs it only when it names three different fields (`isUsable`; otherwise every login is «Not made by this iPhone»).
  Items of ids not asked are left out and counted with `dropped`; an asked id answered more than once refuses the
  whole answer (`ExportPreflight.asked`, a `badAnswer` error, nothing opened): one bundle per ticked id.
- **Before Face ID** (HubKit's `ExportPreflight`): each bundle is of a form the export takes, parses, is sealed to this
  iPhone's key agreement key (another of the person's iPhones, named from `GET /api/me/devices`' agree fingerprints,
  is «On another iPhone»; any other key «Not on this iPhone») and is signed by this iPhone's bundle key for this hub,
  module, account, person and form («Not made by this iPhone»). A bundle string seen twice opens once. Nothing left: a
  message, no Face ID.
- **One Face ID** (`DeviceKeyring.openBundles`, the batch opener `DeviceBatchOpener`): the key agreement key only, no
  signing key; it opens only the bundle strings that passed (whole-string equality), each once, and ends itself
  (key dropped, `LAContext` invalidated) after the last one, after 60 s, on its first error, or when `openBundles`
  returns. The one-shot `unlockOpener` of the sealed prefill is unchanged.
- **Per login** (`ExportMap`): `holds(expect)` («Does not match its entry»), the password (`values`, required: «No
  password»), the username (`values` or `bound`, or none), the addresses (`bound` of the `url` field only; a bundle
  that seals the `url` field is «Not made by this iPhone», so a sealed value never becomes a website; split
  on spaces and commas, `https://` added where there is no scheme, only https or http on a loopback host, no
  credentials, no repeats, at most 5: «No website»), the item's title and note.
- **The system's export** (`Export/CredentialExchange.swift`): `ASCredentialExportManager(presentationAnchor:)` on the
  key window, `requestExport(for:)` naming the extension (`<app bundle id>.credentials`), then `exportCredentials` with
  one `ASImportableAccount` (the person's name) holding an `ASImportableItem` per login: scope = its addresses, a
  `basicAuthentication` credential and a `note`. The person picks the app (1Password, Bitwarden, Passwords…) in the
  system's sheet. The plaintexts are dropped when it returns or fails (best effort, as the show screen's).
- **Result**: every login moved: a toast «Moved N logins»; otherwise an alert with the reasons per login and how many
  the hub left out (`dropped`). A cancelled Face ID or system sheet changes nothing (the checklist stays).
- **The extension** `FamilyHubCredentials` (`type: app-extension`, `NSExtensionPointIdentifier`
  `com.apple.authentication-services-credential-provider-ui`, `ASCredentialProviderExtensionCapabilities` →
  `SupportsCredentialExchange` YES, `SupportedCredentialExchangeVersions` ["1.0"]): Apple exports only for an app with
  one. Should the person pick Family Hub for AutoFill, it shows «Open Family Hub to use your logins.» and cancels
  (`ASExtensionError.userCanceled`). The AutoFill Credential Provider entitlement is on the extension and on the app
  (Apple's entitlement page: both); the portal needs the capability on both App IDs (`scripts/testflight.sh` stops with
  NEEDS A HUMAN until it is on).
- **Unverified until a build is on a phone** (the live check): whether the export works while Family Hub is not
  switched on as an AutoFill provider in Settings, what `requestExport` throws on a cancel (the app treats
  `ASAuthorizationError.canceled` and `CancellationError` as one), how importers read the exporter's identifier (the
  app's bundle id) and an account with no e-mail, and whether App Review accepts an extension that only exports.
- Tests: HubKit's `Export/ExportTests` (wire shapes, the preflight, the batch opener, the mapping and addresses);
  `AppInfoTests.theCredentialsExtensionIsInside`. The system's sheet itself is checked live.

## The watch

`FamilyHubWatch` (watchOS 26, `com.devxpro.familyhub.watchkitapp`, embedded in the app's `Watch` folder) rings for the
hub's calls with CallKit on its own PushKit token, and shows the hub's alerts on its own alert token, so both reach the
wrist also when the iPhone is far away and the watch is on LTE or Wi-Fi (`WKRunsIndependentlyOfCompanionApp`). Its one
screen lists each hub of the iPhone with «Звонки на часы включены» or what is missing (the iPhone app), one line when
the hubs' notifications are not allowed on the watch, and the last call; «Звонить на это устройство» for «Apple Watch»
is on the iPhone's «Уведомления и звонки», as the hub lists it.

- **Entitlements and Info.plist**: `aps-environment`, time-sensitive notifications, the Keychain group
  `<team>.com.devxpro.familyhub.shared` (its own Keychain on the watch: the device entries, shared with its extension),
  `UIBackgroundModes: [audio, voip]` as VoxBridge's watch, proven on devices (VoxBridge's `mindfulness` runtime session
  is not needed here).
- **Alerts on the watch** (hub v1.9.0 and later). Apple's rule for an independent watch app with an iOS app: "always
  send the notification to both iPhone and Apple Watch. The system ensures that the user only receives one
  notification at the best destination"
  ([Enabling and receiving notifications](https://developer.apple.com/documentation/watchos-apps/enabling-and-receiving-notifications)).
  So the hub sends each alert to the iPhone and to the watch, each sealed for its own bundle and device, with the same
  `collapse_id`:
  - the watch registers for remote notifications at launch (`WKApplication.registerForRemoteNotifications()`;
    `WatchAppDelegate` through `@WKApplicationDelegateAdaptor`), and its token feeds `CallKitSystem.alertToken` and the
    registration: it is in the watch's report (`WatchDevice.alertToken`), the iPhone's put of the watch's entry carries
    it, and so do the watch's own token updates;
  - **only to a hub whose discovery says `watch_alerts`.** Hub v1.8.0 answers 400 to any `watchos` `alert_token` (in
    the put and in the token route), so the iPhone puts the watch's alert token only when
    `PushRegistrar.Target.watchAlerts` (the hub's discovery when the iPhone registered there, kept in
    `push.watchAlerts`), and tells the watch per hub (`PhoneReport.Hub.watchAlerts`); the watch's own updates carry it
    only to those hubs. Everywhere else the watch's calls work exactly as in 0.3.0, and the iPhone's notifications reach
    the wrist as before (forwarded while the iPhone is locked);
  - **a refused alert token never takes the calls down.** A request that carried the watch's alert token and got
    `400 invalid` (a hub that went back to v1.8.0 while `push.watchAlerts` still says otherwise, or one whose word is
    wrong) goes once more without it: the iPhone's put drops that hub's `push.watchAlerts` until its next discovery
    (the watch hears it in the report), and the watch's own update marks the hub (`push.alertRefused`) until the
    iPhone's report says the hub does not take it, then that it does. No loop: the alert token is tried again only
    after such a fresh word;
  - **a lost alert token comes back.** The hub clears a watch's alert token on its own (Apple's 410, another device
    registering with it), and the watch sends its tokens only when they change. So the iPhone puts each watch entry
    once a launch, as its own (`register` forgets what it last sent): an entry the watch has its secret for gets only
    its alert token, on a hub that takes it (the watch keeps its VoIP token current itself, and the iPhone's copy may
    be older);
  - the permission: the watch app asks for itself (Apple's page: "your watchOS app or iOS app must request
    authorization"; the iPhone's answer belongs to the iPhone app), once a hub sends its alerts to this watch and the app
    is on screen (`WatchAppModel.checkNotifications`). A no shows «Notifications are off on this watch…» with where to
    allow them (the Watch app on the iPhone, Notifications, Family Hub). Calls need no permission;
  - `WatchNotificationRouter`, the notification centre's delegate set at launch: `willPresent` shows the banner while
    the app is open (without it watchOS silences the notification), a quiet duplicate only in the list; a tap just
    opens the app (no links on the watch);
  - **`FamilyHubWatchNotifications`**, the watch's Notification Service Extension
    (`com.devxpro.familyhub.watchkitapp.notify`, in the watch app's `PlugIns`), is the iPhone's `NotificationService`
    and `AlertContent` compiled for watchOS: it opens `r`/`s` with the watch's own entry (`PushOpener` with
    `PushConfig.watchBundle`, the watch's Keychain), keeps the list `alerts`, shows the test alert in the watch's words
    ("this Apple Watch", table `Watch`, `AlertWords.fromWatch()`), and keeps the fallback words when its time runs out;
  - the fallback words: an alert's `aps` names `PUSH_TITLE` and `PUSH_BODY`, which the system looks up in the watch
    app's bundle, so the watch app has its own `Localizable.xcstrings` with those two keys, the same texts as the
    iPhone's in all 14 languages (`LocalizationTests` compares them).
- **Calls**: the iPhone's `CallCoordinator` and `CallKitSystem` (in `Shared/`), with the watch's timing
  (`WatchCalls.timing`): a ring that is over within 8 s of its push stays on the screen until then
  (`earliestEnd`; watchOS ended VoxBridge's watch app with 0xBAADCA11 when a reported call ended sooner). The watch
  opens its pushes with its own bundle and talks to the hub's public call API over its own network.
- **Registration through the iPhone** (HubKit's `WatchLink`, over WatchConnectivity's application context: each side
  sends its whole state, the latest wins):
  - the iPhone reports each saved hub and where the watch stands there (`on`, `waiting`, `phone_off`, `watch_off`);
  - the watch keeps one entry per hub it is wanted on (a random id and seal key, `WatchRegistration`) and reports its
    PushKit token and its entries (`new`, `registered`, `rejected`);
  - the iPhone (`WatchBridge`) keeps the watch's entries of the hubs where it is registered itself and puts them with
    its session (`PUT /api/me/devices/{id}`, platform `watchos`, the watch's bundle, «Apple Watch», ring on), then
    hands each secret back;
  - the watch sends its later token changes itself, with each secret, through the public token route; without a secret
    its token reaches the hub through the iPhone's put;
  - a secret the hub refuses (the device was removed on the web) is reported as `rejected`, and the iPhone registers
    the entry again;
  - signing out of a hub, or removing it, deletes the watch's device there with the iPhone's own, and the watch
    forgets its entry; the deleted ids are reported (`dropped`) and never registered again;
  - removing «Apple Watch» on «Уведомления и звонки» keeps the watch off that hub until «Получать звонки на Apple
    Watch».
- **One loop per device**: `PushRegistrar` sends every word of a device, its delete included, one at a time, and the
  latest wins; a delete waits for a put already on its way, so it never lands first.
- **Checking it**: a watch simulator cannot be created on the build Mac, so the watch target (with its extension) is
  built for `generic/platform=watchOS Simulator` and in the Release archive, and its logic runs in the iPhone app's
  tests (`WatchHandshakeTests`, `WatchCallTests`, `WatchAlertTests`, `WatchAlertRefusalTests`: both sides over a
  loopback line, on FakeHub, also one acting like v1.8.0 with `Conditions.watchAlerts` off and one that says
  `watch_alerts` but refuses the token, `Conditions.refusesWatchAlertToken`; `WatchAlertContentTests` for the
  extension). The real watch is tested through TestFlight.
- **Screenshot** (DEBUG builds only, `WatchDemo`): `-watchDemo YES` shows the demo family's hub ("Our Family", calls
  on) and yesterday's answered call from the reminders instead of the real ones; Release builds ignore it. The watch
  simulator cannot show the others: CallKit refuses a call there ("a CXXPCCallSource couldn't be created") and
  notifications need the permission prompt answered by hand.

## Colours

The app's colours are the web's design tokens (`docs/DESIGN.md` §3.1), nothing invented: `AccentColor` is `--accent`
(`#0066CC` light, `#0A84FF` dark), `AccentFill` is `--accent-fill` (`#0066CC` light, `#0071E3` dark) under white words
on every filled button (`accentFilledButton()` and `onAccent()` in `UI/Common/CommonViews.swift`), `LaunchBackground` is
`--bg` (`#F2F2F7` light, `#000000` dark), and `HaloIcon`'s glow is the accent at the web's `--halo-mix` (22 % light,
34 % dark). Success, warning and error tints are the iOS system colours (`.green`, `.orange`, `.red`), which are the
web's `--success`, `--warning` and `--danger`. The tile palette is HubKit's `TilePalette`. Never invent a palette: a new
colour comes from a web token or from the system.

## Requirements

A Mac with Xcode 26 or later (the iOS 26 SDK), [XcodeGen](https://github.com/yonaskolb/XcodeGen), and for releases
the [`asc`](https://asccli.sh) CLI and `jq`.

The test suites run in GitHub Actions (`.github/workflows/ios.yml`, the standard `xcode-27` runner, free for this
public repo) on every push to `browser/**` that changes `ios/` or the workflow, and by hand once the file is on main.
They are HubKit, the app's unit and UI tests, and the watch build, in five parallel jobs (`unit`, `ui-1` to `ui-4`; a
new UI test class lands in `ui-4`). A run takes about 30 minutes. Releases are still
built on a Mac.

## Build and test

From this folder:

```sh
xcodegen generate                                   # after every change to project.yml or to the file tree
xcrun simctl bootstatus <udid> -b                   # boot the simulator FIRST, or the tests may fail to launch
xcodebuild test -project FamilyHub.xcodeproj -scheme FamilyHub \
  -destination "platform=iOS Simulator,id=<udid>" -derivedDataPath build/DerivedData CODE_SIGNING_ALLOWED=NO
swift test --package-path HubKit                    # HubKit's tests, on the Mac, no simulator
```

The tests run on any iPhone simulator with iOS 26 or later; `xcrun simctl list devices` shows the UDIDs. Use a
simulator of its own for this project, so that test runs never disturb another one.

The scheme runs the unit tests and the UI tests (`FamilyHubUITests`) together; `-only-testing:FamilyHubUITests` runs
just the UI tests (about 25 minutes on an Apple-silicon Mac, about 45 on the CI runner). They launch the app with `-fakeHub` in English (the app's own words
are read in English), take a fake module's words from FakeHub itself through HubKit, and check what the fake hub
received through `-fakeTabLog`.

### The film

`.github/workflows/ios-film.yml` films every screen and says which ones are drawn in pieces («Screen = one frame»,
docs/DESIGN.md §4.1). It runs on a push to `oneframe/**` that changes `ios/`, and by hand.

- The hub is uneven: `-fakeUneven YES` gives every call its own delay from 80 to 1100 ms (`FakePace`;
  `-fakeUnevenScale <x>` stretches them), so the parts of one screen never arrive together. `-fakeFilm base|changed` is
  the family's data and the same a day later, `-fakeNoSnapshot YES` an update's first launch.
- `FilmUITests` walks: each step's name and time go to the film's log (`-filmLog <path>`) just before the tap; the app
  adds the fingers, the hub's calls and the skeletons (`FilmLog`). A new screen needs a step there. Without `FILM_LOG`
  the class is skipped.
- `simctl io recordVideo` records beside the app; three magenta flashes (`-filmSync YES`) set its clock.
- `scripts/film/film.swift` reads the recording and prints a verdict per step: `whole`, `skeleton` (one still skeleton of
  300 ms or more), or `PIECES` with what came when and after which answer. Each step has a sheet of its states.

The sheets and the table are in the run's log; cut them out from this folder:

```sh
scripts/film/sheets.sh <run id> <folder>
```

## No built-in domains

The app has no Associated Domains (`webcredentials:`, `applinks:`), no `FHBuiltInDomains`, and nothing to configure per
build; its entitlements are those of pushes and the AutoFill Credential Provider (exporting logins, above). `AppInfoTests` checks the Info.plist, and `scripts/testflight.sh` refuses an `.ipa`
whose entitlements hold `com.apple.developer.associated-domains`. The bundle id in the developer portal keeps whatever
capabilities it has: changing them invalidates every profile, and an unused capability does no harm.

## Privacy manifests

Each of the five bundles carries its own `PrivacyInfo.xcprivacy` in its root (the file sits in the target's folder; the
watch extension's is listed in `project.yml` by name). None tracks (`NSPrivacyTracking` false, no domains, no empty
arrays). The required-reason APIs were audited on a Release build of each binary: the app declares UserDefaults
(`CA92.1`, its own defaults: no App Group is shared), file timestamps (`C617.1`, the snapshot store's
`contentModificationDate` on files in its own container) and active keyboards (`54BD.1`, the emoji field's input mode);
the watch app declares UserDefaults and file timestamps; both Notification Service Extensions declare file timestamps
only (HubKit's snapshot code is linked into them, though they never run it); the credential provider extension
declares none (it links no HubKit and keeps nothing). The app and the watch app also declare
the collected data type Device ID (the APNs token kept by the push relay): not linked to identity, not tracking,
purpose App Functionality; the extensions collect nothing. Everything else goes to the hub the person chose. Re-audit
(`nm -u` on a Release build) when a target gains code that touches one of these APIs.

## About

The bottom of the Family tab has an "About" group: Privacy Policy and Support (`AboutLink`, the only place the
addresses are written; they open in Safari through `SystemURLOpener`, never an in-app browser) and the version with the
build, read from the bundle.

## Delete my account

App Review's guideline 5.1.1(v): a person can delete their account from inside the app. The Family tab has a «Delete
my account» row in its own section after Sign out, only while `GET /api/account` carries `self_delete` (HubKit's
`Account.selfDelete`: `allowed`, `last_owner` or `superadmin`; absent means the hub does not offer it, and a word the
app does not know counts as absent). Its sheet is `UI/Family/LeaveView.swift` (`LeaveModel`, `LeaveSheet`; IA §5 F14):

- `allowed`: what goes (passkeys, sign-ins on every device, ChatGPT and Claude connections) and what stays (the family
  and its data); the person types their own name (`GET /api/me`'s `person.name`, trimmed, case sensitive); the step-up
  runs through `hub.call(stepUp:)`; then `DELETE /api/me {"confirm": <name>}` (HubKit `deleteMe(confirm:)`, 204).
- `last_owner`: an explanation, and for an owner «Delete everything» (the sheet closes and the family's deletion page,
  F12, is pushed). `superadmin`: an explanation; the operator manages that account on the server.
- A `409 last_owner` or `409 superadmin` in answer to the DELETE (another owner left meanwhile) switches the open sheet
  to the explanation and reads the account again. The hub answers it before any step-up. Face ID cancelled changes
  nothing: the sheet and what was typed stay.
- After `204`, `AppModel.personLeft()` forgets the hub as `accountDeleted()` does (session, the app's own key, the
  snapshot cache, the push registration, the saved hub; other saved hubs are untouched) and shows the farewell
  (`FarewellView`, the words `leave.done.*`); «Close» goes to the next saved hub, else the welcome. In the demo it is a
  fake deletion on the in-memory hub, then the demo ends (the demo's fake hub always says `allowed`).
- FakeHub: `Conditions.selfDelete` (off = an older hub: no field, the route is 404) and `selfDeleteRefusal` (a 409 whatever
  the account said), and the scenarios `leave-member` (Bella), `leave-owner` (Sam, with Alice another owner),
  `leave-last-owner` (Morgan) and `leave-superadmin` (Alice) on the demo's English data. Launch arguments (DEBUG):
  `-fakeStepUp ask|cancel` (the hub asks for a step-up; `cancel` also cancels Face ID), `-fakeSelfDelete off`,
  `-fakeSelfDeleteRace YES`, `-familyScreen leave|leave-typed`.
- Its words are the web's (`leave.*`, `error.last_owner`, `error.superadmin`, `stepup.action.leave`,
  `audit.action.account.member.leave` of the gatekeeper's `ui/src/i18n/*.json`), in `Family.xcstrings` and
  `Localizable.xcstrings`; the family's name carries its language's quotes inside the translation.
- Tests: `FamilyHubTests/Family/LeaveTests.swift`, `FamilyHubUITests/LeaveUITests.swift`, HubKit's
  `Models/SelfDeleteTests.swift`.

The admin module page's links (the repository, «What's new») open in Safari through `SystemURLOpener`, like About's.

## Languages

The app comes in 14 languages: en, ru, uk, de, pl, es, fr, it, pt-BR, nl, tr, ar (right to left), zh-Hans and
zh-Hant.

- `FamilyHub/Resources/Localizable.xcstrings` holds the app's strings, with a comment for the translator on each.
- `FamilyHub/Resources/InfoPlist.xcstrings` holds the permission texts and `CFBundleDisplayName`, which is
  "Family Hub" in every language (its 14 entries are also what gives the app its 14 `.lproj` folders).
- English is the source. Russian is written together with it; the other 12 languages came from the translation
  round (`scripts/l10n/`). All 14 are required to be complete: a new string needs all of them before it passes.
- `Resources/Watch.xcstrings` holds the watch app's words; it is compiled into the watch app only, and checked with
  the app's tables.
- `Resources/DemoContent.xcstrings` holds the demo family's words, keyed by their English (see [The demo](#the-demo)),
  in all 14 languages like the other tables; `scripts/l10n/` covers it like any other table.
- `LocalizationTests` fails on a missing (where required), unfinished or stale translation, on plural forms that do
  not match a language's CLDR categories, and on placeholders that differ from the source.
- To add a string: write it where it is shown (`Text("…", comment: "…")`, `String(localized: "…", comment: "…")`),
  build, and sync the catalogue (Xcode does it when the project is open; otherwise
  `xcrun xcstringstool sync FamilyHub/Resources/Localizable.xcstrings --stringsdata <the build's *.stringsdata>`).
  Then write its Russian and run the tests.
- Translating into the other 12 languages: `scripts/l10n/` (`python3 scripts/l10n/l10n.py prep | check <code> | merge`,
  from a venv; `prep` covers every table in Resources, so a new table needs no change). The translators' rules are in
  `scripts/l10n/translator-instructions.md`; the work files live in `build/l10n-work/` (gitignored).

## Release (TestFlight)

```sh
scripts/testflight.sh --dry-run                     # build, sign and check an .ipa; nothing is uploaded
scripts/testflight.sh --notes "What to test"        # the same, then upload: the internal group Owner, then the
                                                    # external group Public (Beta App Review); --internal-only skips it
```

- Signing is manual for the archive: the Apple Distribution identity of team V79UBK43S9 in the login keychain and
  the App Store profile "FamilyHub AppStore", which the script creates through `asc` when it is missing or no
  longer fits.
- The build number is the highest App Store Connect has seen + 1, written into `project.yml` (never committed by the
  script). The archive is refused if it has any warning.
- Five targets are signed: the app (profile "FamilyHub AppStore"), its extension (profile "FamilyHubNotifications
  AppStore"), the credential provider extension (profile "FamilyHubCredentials AppStore"), the watch app (profile
  "FamilyHubWatch AppStore") and the watch's extension (profile "FamilyHubWatchNotifications AppStore");
  `signing/AppStore.xcconfig` and `ExportOptions.plist` name all five. A profile that lacks the target's entitlements
  (the app's and the watch app's: push and time-sensitive; the app's and the credential provider extension's: AutoFill
  Credential Provider) is made again; one made again that still lacks them stops the script (NEEDS A HUMAN: switch the
  capability on for that App ID in the portal). The credential provider extension's `.appex` is checked too: its
  signature, bundle id, application-identifier, the AutoFill entitlement, Credential Exchange 1.0, no app groups, no
  Keychain group, the app's version.
- The `.ipa` is checked before an upload: the distribution signature of the app and of the extension, no associated
  domains or app groups, push in production, time-sensitive alerts, the two Keychain groups (the extension: the shared
  one only), the VoIP background mode, the `familyhub` URL scheme, iPhone only, the display name,
  `ITSAppUsesNonExemptEncryption = NO`, the icon, the usage strings and the 14 languages; and the watch app inside it
  (`Watch/FamilyHubWatch.app`): its distribution signature, push in production, time-sensitive alerts, the shared group
  only, standalone, `[audio, voip]`, the app's version and build, its icon, its 13 translated tables and the fallback
  words (`PUSH_TITLE` and `PUSH_BODY`) in all 14 languages; and the watch's extension inside it
  (`PlugIns/FamilyHubWatchNotifications.appex`): its distribution signature, bundle id, application-identifier, no app
  groups, the shared group only, the app's version and build. The iPhone's extension has no app groups either.
- `APP_ID` (the App Store Connect app) and `TF_GROUP`/`TF_GROUP_ID` (the internal TestFlight group) are set at the
  top of the script. While they are empty, only `--dry-run` works (the build number then comes from `project.yml`),
  and a real run stops with "NEEDS A HUMAN".
- Every build also goes to the external group `EXT_GROUP` (`Public`, the public link
  https://testflight.apple.com/join/fbMzXFw8, at most 100 testers) and is submitted for Beta App Review; the first
  build of a version waits for Apple, later ones usually pass at once. `--internal-only` skips it. The testers'
  description and the review notes and contacts live in App Store Connect (`asc testflight app-localizations`,
  `asc testflight review view/edit`): no demo account, the notes say the app is a client for a self-hosted hub that
  shows its welcome screen without one.
- The script never changes the bundle ids' capabilities: Apple takes every change as a change of the bundle id and
  invalidates all of its profiles. Push and time-sensitive notifications are switched on in the portal, for the app and
  for the watch app. The watch's extension's bundle id is registered by the script when missing.

## The app icon

`FamilyHub/Resources/AppIcon.icon` is an Icon Composer document with one full-bleed layer, `Assets/icon.png`
(1024×1024, no alpha). Its source and how to replace it: [design/icon/source/README.md](design/icon/source/README.md).
