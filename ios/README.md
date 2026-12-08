# Family Hub for iPhone

The native iPhone app of Family Hub: "Family Hub" under its icon ("AI Family Hub" in the App Store). SwiftUI with
Liquid Glass, light and dark, iOS 26 or later, iPhone only, bundle `com.devxpro.familyhub`. One app works with any
hub; it signs in two ways, picked by the hub's host (see [Built-in domains](#built-in-domains)).

This folder is the entry point for everything iOS. Today it holds the project skeleton: the app shows a placeholder
screen.

## Layout

| Path | What lives there |
|---|---|
| `project.yml` | The XcodeGen spec. `FamilyHub.xcodeproj` is generated from it and ignored by git |
| `FamilyHub/` | The app: `App/` (entry point, placeholder root view, built-in domains), `Resources/` (string catalogues, `AppIcon.icon`, asset catalogue), the generated `Info.plist` and the entitlements |
| `FamilyHubTests/` | App tests, including `LocalizationTests` (the string catalogues) and `AppInfoTests` (the built Info.plist) |
| `HubKit/` | The core as a Swift package with no UI: the API client, models, sign-in, sealed fields and fakes (only the sealed fields so far; [HubKit/README.md](HubKit/README.md)) |
| `scripts/` | `testflight.sh`, the release |
| `signing/` | `AppStore.xcconfig`, `ExportOptions.plist` and the built-in domains' xcconfig files. No secrets |
| `store/` | The App Store listing per language and the review notes (not yet) |
| `design/` | Design documents and `icon/` (the icon's source artwork in `icon/source/`) |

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
