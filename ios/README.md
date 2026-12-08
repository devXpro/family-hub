# Family Hub for iPhone

The native iPhone app of Family Hub: "Family Hub" under its icon ("Family Hub AI" in the App Store). SwiftUI with
Liquid Glass, light and dark, iOS 26 or later, iPhone only, bundle `com.devxpro.familyhub`. One app works with any
hub; it signs in two ways, picked by the hub's host (see [Built-in domains](#built-in-domains)).

This folder is the entry point for everything iOS. Today the app has its foundation: onboarding and sign-in on both
paths, links, the tab shell with placeholder tab roots, and the hub's settings. The screens of the three tabs come
next.

## Layout

| Path | What lives there |
|---|---|
| `project.yml` | The XcodeGen spec. `FamilyHub.xcodeproj` is generated from it and ignored by git |
| `FamilyHub/` | The app (see [The app's code](#the-apps-code)), `Resources/` (string catalogues, `AppIcon.icon`, asset catalogue), the generated `Info.plist` and the entitlements |
| `FamilyHubTests/` | App tests, including `LocalizationTests` (the string catalogues) and `AppInfoTests` (the built Info.plist) |
| `HubKit/` | The core as a Swift package with no UI: the API client, models, sign-in, sealed fields and fakes ([HubKit/README.md](HubKit/README.md)) |
| `scripts/` | `testflight.sh`, the release |
| `signing/` | `AppStore.xcconfig`, `ExportOptions.plist` and the built-in domains' xcconfig files. No secrets |
| `store/` | The App Store listing per language and the review notes (not yet) |
| `design/` | Design documents and `icon/` (the icon's source artwork in `icon/source/`) |

## The app's code

| Folder | What lives there |
|---|---|
| `App/` | The entry point (`onOpenURL`, universal links), `RootView` (O1, the active hub's state, the onboardings over the tabs), `BuiltInDomains`, `DebugLaunch` (the fake launch arguments) |
| `Model/` | `AppModel` (saved hubs, the active hub, onboardings, links), `ActiveHub` (the hub in use and **the call helper**), `SignInCoordinator` (the sign-in glue), `Ceremonies` (the two Face ID paths behind one protocol), `Onboarding` (O2b–O7 flows), `LinkInput` (scanned and pasted text), `AppEnvironment` (live) and `FakeEnvironment` (Debug) |
| `UI/Common/` | Shared pieces: `errorAlert`, `ErrorStateView`, `LoadingRows`, the success capsule, `closesOnLink`, the onboarding layout parts; `L` (the strings) |
| `UI/Onboarding/` | O1 welcome, O2 scanner, O2b paste, O3–O6 link flows, O7 sign in, the problem states (G3, G4–G4c) |
| `UI/Shell/` | The tabs and their badges; `TabPlaceholder` |
| `UI/Services/`, `UI/Family/`, `UI/Admin/` | One folder per tab. `ServicesTab`, `FamilyTab` and `AdminTab` are the tab roots; today placeholders that packages A2, A3 and A4 replace (keep the type names: the shell uses them) |
| `UI/Hubs/` | S1 «Хаб» (the hub's info and the switcher) and S3 (remove a hub) |

### Calling the hub: the one helper

Every screen calls the hub through `ActiveHub.call`, never through a client of its own. The active hub is in the
environment while the tabs show (`@Environment(ActiveHub.self) private var hub`).

```swift
// A read: re-signs in (one system prompt) on 401 no_session, then repeats once.
let account = try await hub.call { try await $0.account() }

// A write that may need a step-up: Face ID with `stepup.text` filled with the action's words, then repeats once.
let link = try await hub.call(stepUp: L.stepUpActionInvite) { try await $0.createInvite(request) }
```

- `403 step_up_required` → the step-up ceremony (the system passkey sheet on a built-in domain, Face ID with the
  app's key elsewhere), then the call once more. Concurrent calls share one ceremony.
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

### Sign-in paths

`AppModel.signInPath(origin:document:)` (HubKit's `SignInPath`, from the origin discovery verified and its `rp_id`)
gives the platform's passkeys only for the exact pair of an origin `https://<built-in domain>` (default port) and an
`rp_id` equal to that host; every other hub uses the app's own key, whatever its `rp_id` names. Discovery whose
`rp_id` is neither the origin's host nor a parent domain of it is "not a hub" (HubKit's verdict). The app key's pending state follows the finish (NATIVE.md "Registration"): kept on success, deleted on a
4xx refusal, left pending without an answer.

A token link enters the app only from the app's own scanner, the system paste control (after
`familyhub://open?hub=X`, only a link of X), or a universal link of a built-in domain; the pasted clipboard item is
cleared once the link is used.

### Running on a fake hub

Debug builds take launch arguments that run the app on `FakeHub` (HubKit) instead of real hubs; Release builds ignore
them. The full list is in `App/DebugLaunch.swift`; the main ones:

```sh
xcrun simctl launch <udid> com.devxpro.familyhub -fakeHub default            # Alice, owner and superadmin, signed in
xcrun simctl launch <udid> com.devxpro.familyhub -fakeHub signed-out         # O1, no saved hub
xcrun simctl launch <udid> com.devxpro.familyhub -fakeHub default -fakeLink invite -fakeStep passkey
xcrun simctl launch <udid> com.devxpro.familyhub -fakeHub default -fakeState hub-too-old
xcrun simctl launch <udid> com.devxpro.familyhub -fakeHub default -fakeOrigin https://family.example.com   # app-key path
```

`-fakeHub <scenario>` takes the web mocks' scenarios (`default`, `member`, `signed-out`, `fresh`, `trouble`, ...);
`-fakeLink invite|owner|device|recovery|dead|paste-invite|...`, `-fakeStep name|family|passkey|done`,
`-fakeState offline|unreachable|hub-too-old|app-too-old|not-allowed`, `-fakeSaved signed-out`, `-fakeSecondHub YES`,
`-fakeKnown YES`, `-fakeLatency <s>`, `-fakeBreak offline|unreachable` (with `-fakeBreakAfter <s>` and `-fakeHealAfter <s>`: the hub
or the network goes after the tabs showed, and comes back), `-screen scan|builtin|family|hub|admin`, `-appearance light|dark`. Add
`-AppleLanguages "(ru)"` for Russian. The fake hubs keep their saved hubs in a defaults suite of their own and never
touch the Keychain.

The unit tests build their own models on FakeHub (`FamilyHubTests/Support/AppTestSupport.swift`; `ScriptedHub`
scripts a failure of any call).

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

iOS builds and tests run on a Mac only, never in GitHub Actions: the hub's CI has no macOS runners and stays as it is.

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

## Built-in domains

Apple lets an app use the passkeys of the Passwords app only for the domains built into it: Associated Domains
`webcredentials:` (and `applinks:` for universal links), fixed at build time, plus an `apple-app-site-association`
file on each domain that names the app. A hub on a built-in domain signs in with the person's own passkey, as on the
website; every other hub uses a key the app keeps for that hub.

The real domains belong to whoever builds the app, so they are in no committed file:

- `signing/Domains.example.xcconfig` (committed) sets `FH_BUILTIN_DOMAIN_1 = hub.example.org` and
  `FH_BUILTIN_DOMAIN_2 = demo.example.net`. A build without a local file uses them.
- `signing/Domains.xcconfig` (gitignored, local) overrides them. Copy the example there and put the real hosts in:
  hosts only, lowercase, no scheme, port or path. Set both variables; leave `FH_BUILTIN_DOMAIN_2` empty for one
  domain.
- `signing/BuiltInDomains.xcconfig` (committed, the app target's xcconfig in `project.yml`) includes the two files
  above and picks the entitlements file by the number of domains: `FamilyHub/FamilyHub-1.entitlements` or
  `FamilyHub/FamilyHub-2.entitlements` (`CODE_SIGN_ENTITLEMENTS`). So an empty second slot leaves no
  `webcredentials:` entry without a host.
- The same hosts reach the app at runtime through the Info.plist key `FHBuiltInDomains` (an array; the empty second
  slot arrives as `""` and `BuiltInDomains.hosts` drops it).

`scripts/testflight.sh` prints the domains it builds with, checks them in the signed `.ipa` (the entitlement and
`FHBuiltInDomains`), and refuses the example ones (`*.example.*`) for a real upload; `--dry-run` takes them and says
so. A third domain needs a `FamilyHub-3.entitlements`, a third slot in the xcconfig files and in `project.yml`.

## Languages

The app comes in 14 languages: en, ru, uk, de, pl, es, fr, it, pt-BR, nl, tr, ar (right to left), zh-Hans and
zh-Hant.

- `FamilyHub/Resources/Localizable.xcstrings` holds the app's strings, with a comment for the translator on each.
- `FamilyHub/Resources/InfoPlist.xcstrings` holds the permission texts and `CFBundleDisplayName`, which is
  "Family Hub" in every language (its 14 entries are also what gives the app its 14 `.lproj` folders).
- English is the source. Russian is written together with it. Until the translation round, the other 12 languages
  may be empty: `LocalizationTests.untranslatedLanguagesAllowed` is the one flag that allows that, and the
  translation round deletes it.
- `LocalizationTests` fails on a missing (where required), unfinished or stale translation, on plural forms that do
  not match a language's CLDR categories, and on placeholders that differ from the source.
- To add a string: write it where it is shown (`Text("…", comment: "…")`, `String(localized: "…", comment: "…")`),
  build, and sync the catalogue (Xcode does it when the project is open; otherwise
  `xcrun xcstringstool sync FamilyHub/Resources/Localizable.xcstrings --stringsdata <the build's *.stringsdata>`).
  Then write its Russian and run the tests.

## Release (TestFlight)

```sh
scripts/testflight.sh --dry-run                     # build, sign and check an .ipa; nothing is uploaded
scripts/testflight.sh --notes "What to test"        # the same, then upload to the internal TestFlight group
```

- Signing is manual for the archive: the Apple Distribution identity of team V79UBK43S9 in the login keychain and
  the App Store profile "FamilyHub AppStore", which the script creates through `asc` when it is missing or no
  longer fits.
- The build number is the highest App Store Connect has seen + 1, written into `project.yml` (never committed by the
  script). The archive is refused if it has any warning.
- The `.ipa` is checked before an upload: the distribution signature, the associated domains, no push or app groups,
  the `familyhub` URL scheme, iPhone only, the display name, `ITSAppUsesNonExemptEncryption = NO`, the icon, the usage
  strings and the 14 languages.
- `APP_ID` (the App Store Connect app) and `TF_GROUP`/`TF_GROUP_ID` (the internal TestFlight group) are set at the
  top of the script. While they are empty, only `--dry-run` works (the build number then comes from `project.yml`),
  and a real run stops with "NEEDS A HUMAN". External testing is not in the script yet.
- The script adds the Associated Domains capability to the bundle id only when it is missing: Apple takes every add as
  a change of the bundle id and invalidates all of its profiles.

## The app icon

`FamilyHub/Resources/AppIcon.icon` is an Icon Composer document with one full-bleed layer, `Assets/icon.png`
(1024×1024, no alpha). Its source and how to replace it: [design/icon/source/README.md](design/icon/source/README.md).
