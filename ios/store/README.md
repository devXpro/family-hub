# App Store listing

The source of truth for what App Store Connect (ASC) shows for Family Hub AI (app 6844717481, version 1.0.0). It is
laid out like the listing of the owner's approved app Pocket Router.

| Path | What it is |
|---|---|
| `source/<lang>/fields.json`, `description.txt` | The listing per language: name, subtitle, promotional text, keywords, description. `<lang>` is the app's own language code (`en`, `ru`, `uk`, `de`, `pl`, `es`, `fr`, `it`, `pt-BR`, `nl`, `tr`, `ar`, `zh-Hans`, `zh-Hant`). English is the source; the other 13 come later from the translation package, in the app's own words ("Try the demo" and so on) |
| `review-notes.txt` | The notes for App Review (English). Holds two placeholders, `{{DEMO_HUB_URL}}` and `{{REVIEW_LINKS}}`. The coordinator fills them in App Store Connect only; the real values are never committed |
| `screenshots.md` | The plan for the screenshots package |
| `check.py` | Checks every `source/<lang>/`: lengths, keywords, trademarks, required fields; and the public-repo hygiene of this folder |
| `metadata/` | The same texts in the layout `asc metadata` reads. Not committed: rebuild it from `source/` (below) |

## Rebuild `metadata/`

The ASC locale of a source folder is the folder's name, except for six: `en` is `en-US`, `ar` is `ar-SA`, `de` is
`de-DE`, `es` is `es-ES`, `fr` is `fr-FR` and `nl` is `nl-NL`. Pocket Router's `metadata/` uses the same ASC codes.

```sh
cd ios/store && python3 check.py        # in a venv; must say "ok"
rm -rf metadata && mkdir -p metadata/app-info metadata/version/1.0.0
SITE=https://familyhub.devxpro.net
for d in source/*/; do
  src=$(basename "$d")
  case "$src" in
    en) loc=en-US ;; ar) loc=ar-SA ;; de) loc=de-DE ;; es) loc=es-ES ;; fr) loc=fr-FR ;; nl) loc=nl-NL ;;
    *) loc="$src" ;;
  esac
  jq --arg p "$SITE/privacy/" '{name, subtitle, privacyPolicyUrl: $p}' "$d/fields.json" \
    > "metadata/app-info/$loc.json"
  jq --rawfile desc "$d/description.txt" --arg s "$SITE/support/" --arg m "$SITE/" \
    '{description: ($desc | sub("\\s+$"; "")), keywords, promotionalText, supportUrl: $s, marketingUrl: $m}' \
    "$d/fields.json" > "metadata/version/1.0.0/$loc.json"
done
asc metadata validate --dir metadata
asc metadata push --app 6844717481 --version 1.0.0 --platform IOS --dir metadata --dry-run   # then without --dry-run
```

The coordinator runs the `asc` lines; this package never does. The privacy policy and the support page are the same
URL in every language until the site has localized pages (then the loop can pick `$SITE/<lang>/privacy/`).

## Rules for the texts

- Limits (App Store Connect Help, [platform version information](https://developer.apple.com/help/app-store-connect/reference/app-information/platform-version-information)):
  name 30 characters, subtitle 30, promotional text 170, description 4000, keywords 100 bytes (UTF-8, so Arabic and
  Chinese count by bytes), review notes 4000 bytes (`check.py` counts them with the placeholders filled in: a 40-character
  hub address and 5 one-time links).
- No trademarks in the name, the subtitle or the keywords (guideline 2.3.7: "don't try to pack any of your metadata
  with trademarked terms, popular app names ... or other irrelevant phrases"; [App Review Guidelines](https://developer.apple.com/app-store/review/guidelines/)):
  no ChatGPT, Claude, OpenAI, Anthropic, Apple Watch, iPhone, Telegram. `check.py` holds the list.
- Third-party names appear only in the description, as plain compatibility statements, and the description ends with
  one disclaimer paragraph (trademarks of OpenAI, Anthropic and Apple; not affiliated).
- Keywords never repeat a word of the name or the subtitle in that language, never repeat each other (a plural counts
  as a repeat), and have no spaces after the commas.
- The description says only what the app does today: calls are "if you turn calls on", and the first paragraph says
  that a hub is needed. Never claim VoiceOver or other accessibility support in the text until the labels below are
  claimed in ASC.
- No personal names and no private hosts. Public hosts only: `familyhub.devxpro.net`, `push.devxpro.net`,
  `github.com/devXpro/...`.

## Proposed answers in App Store Connect

Nothing here is set yet. "Coordinator" means the main session sets it (API or web); the steps that only the owner can
do are marked. Apple's pages were read on 2026-12-13.

| Item | Proposed answer | Why | Source |
|---|---|---|---|
| Name, subtitle, promotional text, keywords, description | `source/en/` (and the 13 translations later) | See the rules above | [Platform version information](https://developer.apple.com/help/app-store-connect/reference/app-information/platform-version-information) |
| URLs | Privacy policy `https://familyhub.devxpro.net/privacy/`, support `https://familyhub.devxpro.net/support/`, marketing `https://familyhub.devxpro.net/` | The site is published before submission (guideline 2.1: "fully functional URLs"). The support page must show real contact information, which the site's Support page does through GitHub issues | [Guidelines 2.1](https://developer.apple.com/app-store/review/guidelines/) |
| Primary category | **Productivity** | Apple's definition: "apps that make a specific process or task more organized or efficient" (task management, calendars, notes). The app's core is reminders, lists and forms of a family's services | [Choosing a category](https://developer.apple.com/app-store/categories/) |
| Secondary category | **Lifestyle** | "General-interest subject matter or service", with "parenting" and "home improvement" as examples: it is where a family would also look. Not Social Networking (that category is for apps that connect people by text, voice or photo, which would also suggest messaging to review), not Utilities (Pocket Router's category; this app is not a tool for one task), not Business | Same |
| Age rating | **4+** (see the questionnaire below) | Every content item is None or No | [Age ratings values and definitions](https://developer.apple.com/help/app-store-connect/reference/app-information/age-ratings-values-and-definitions) |
| Content rights | **No third-party content** | The app shows only the family's own data from the hub the person chose, and its own sample data in the demo. ChatGPT and Claude are buttons that hand off to those apps; nothing of theirs is shown | [App and compliance information](https://developer.apple.com/help/app-store-connect/reference/app-information/app-and-compliance-information) |
| Price | **Free**, no in-app purchases, no subscriptions | Open source; the hub is the family's own | Product facts |
| Availability | **Every territory except China mainland**; France per the export answer below | CallKit apps are not approved for China mainland (MIIT; Apple's rejection notice was reported in 2018 and the rule is not on Apple's current guideline page, so the coordinator watches for an ASC warning). China mainland also needs an ICP filing number for most apps | [Apple's note on China](https://developer.apple.com/help/app-store-connect/reference/app-information/app-and-compliance-information), [AppleInsider, 2018](https://appleinsider.com/articles/18/05/21/callkit-iphone-apps-pulled-from-chinese-app-store-amid-new-government-crackdown) |
| Release | **Manually release this version** after approval | The hub must be live and the owner says go | Plan |
| App Privacy | **Data collected: Identifiers, Device ID only.** Purpose: App Functionality. Linked to the user: No. Used for tracking: No. Every other type: Not collected. Privacy Choices URL: none. **The owner publishes it in the ASC web UI (the API cannot)** | See "App Privacy" below | [App privacy details](https://developer.apple.com/app-store/app-privacy-details/) |
| Export compliance | **Decided**: standard algorithms in addition to the OS's, no documentation outside France: `ITSAppUsesNonExemptEncryption = NO`, availability without France | See "Export compliance" below | [Overview of export compliance](https://developer.apple.com/help/app-store-connect/manage-app-information/overview-of-export-compliance) |
| EU Digital Services Act, trader status | The same as the owner's other apps; the coordinator checks what they say | A trader must show an address and contact details in the EU; it is the owner's own legal status, not a product fact. Do not write it in this repo | [App and compliance information](https://developer.apple.com/help/app-store-connect/reference/app-information/app-and-compliance-information) |
| Accessibility Nutrition Labels | Optional (see below); claim only what is checked | Apple says the labels are voluntary now and can become required later | [Overview of accessibility nutrition labels](https://developer.apple.com/help/app-store-connect/manage-app-accessibility/overview-of-accessibility-nutrition-labels) |
| Copyright | Set in ASC by the coordinator | The owner's name is not written in this repo | [Platform version information](https://developer.apple.com/help/app-store-connect/reference/app-information/platform-version-information) |
| EULA | Apple's standard EULA | No custom terms | |
| Sign-in required (App Review Information) | **Off**; the notes carry the demo mode and the demo hub's one-time links | Guideline 2.1 asks for demo account info "if your app includes a login", or a built-in demo mode "with prior approval by Apple"; the app has no username and password. Pocket Router's demo mode was approved the same way. The coordinator asks for the prior approval in the first message to App Review if ASC offers a place for it | [Guidelines 2.1](https://developer.apple.com/app-store/review/guidelines/) |
| App Review contact | The coordinator's | Not in this repo | |
| Notes for App Review | `review-notes.txt` with the placeholders filled | See the file | |
| What's New | Not asked for the first version | | [Platform version information](https://developer.apple.com/help/app-store-connect/reference/app-information/platform-version-information) |
| Made for Kids | Not applicable | The app is not for children | [Set an app age rating](https://developer.apple.com/help/app-store-connect/manage-app-information/set-an-app-age-rating) |
| Screenshots | See `screenshots.md` | | [Screenshot specifications](https://developer.apple.com/help/app-store-connect/reference/app-information/screenshot-specifications) |

### Age rating: the questionnaire, item by item

Apple's definitions page lists the questionnaire's topics and gives each a definition, but not the form's exact
wording, so the coordinator maps each line to the live form. New in 2026: "Shared Location" and "Dating and
Relationships" are asked from 2026-11-16 and must be answered by 2027-01-12 ([Apple news](https://developer.apple.com/news/?id=yxkh08us)); they are in the list.
Result: **4+** worldwide. Brazil's "A" pictograms follow the same answers; none of the items that give A16 or A18
(Shared Location, Dating and Relationships) is Yes.

| Topic | Answer | Why |
|---|---|---|
| In-App Controls: Parental Controls | No | The app has no tools to restrict a child's access |
| In-App Controls: Age Assurance | No | No age check |
| **Unrestricted Web Access** | **No** | Apple's definition: "users can navigate to any webpage within the app or freely browse the web (an embedded browser or browser app)". The app has no web view and no address bar. Sign-in uses the system's authentication sheet (`ASWebAuthenticationSession`), which opens only the page of the hub the person chose, and every other link opens in Safari, outside the app. The app has no embedded browser at all: ChatGPT's Connect button opens a sheet of steps, and the browser-key step uses the same system sheet (package IC) |
| User-Generated Content | No | Definition: "the broad distribution of content created by users". A family's reminders and notes stay inside the family on its own hub; nothing is published to other users |
| Social Media | No | No feed, no likes, no sharing |
| Social Media Disabled for Users Under 13 | Not applicable (No) | The app is not a social media app |
| Messaging and Chat | No | Definition: "users can directly communicate with one another through features within the app". The app has no chat, no direct messages and no person-to-person voice. A reminder "for" a person is a notification, not a conversation. The rating is 4+ either way; if the coordinator prefers to be conservative, Yes is harmless |
| Shared Location | No | The app never reads or shares a location (no location permission) |
| Advertising | No | No ads |
| Profanity or Crude Humor | None | |
| Horror/Fear Themes | None | |
| Alcohol, Tobacco, or Drug Use or References | None | |
| Dating and Relationships | No | |
| Medical or Treatment Information | None | |
| Health or Wellness Topics | None | |
| Mature or Suggestive Themes | None | |
| Sexual Content or Nudity | None | |
| Graphic Sexual Content and Nudity | None | |
| Cartoon or Fantasy Violence | None | |
| Realistic Violence | None | |
| Prolonged Graphic or Sadistic Realistic Violence | None | |
| Guns or Other Weapons | None | |
| Gambling | No | |
| Simulated Gambling | None | |
| Contests | None | |
| Loot Boxes | No | |
| Age Categories and Override | Not applicable; no override | The calculated rating (4+) stands |
| Age suitability URL | None | |

One caveat for the coordinator: the services on a hub are the family's own, so the app can show anything a family's
own services contain (a school diary, a health service). The rating covers the app's own content, as for every client
of a user-chosen server.

### App Privacy

- **Collected: Identifiers, Device ID.** The push relay (`push.devxpro.net`) is the only thing the developer runs. It
  receives the device's push token to deliver a notification and logs one line per push with 8-byte SHA-256 prefixes
  of the hub key and of the device token in rotated logs. Apple's definition of "collect" is transmitting data off the
  device so that you or your partners can access it "for a period longer than what is necessary to service the
  transmitted request in real time", so the log lines count, and the token is a "device-level ID". The privacy
  manifests of the app and the watch app declare the same (Device ID, not linked, no tracking, App Functionality;
  report PM).
- **Purpose: App Functionality** ("to authenticate the user, enable features ... or perform customer support": here,
  delivering a notification or a call to the device).
- **Linked to the user: No.** The developer has no account system; the relay cannot tie a token to a person, and the
  payload is sealed.
- **Tracking: No.** No ATT prompt; no data is combined with third-party data or shared with a data broker.
- **Everything else: Data Not Collected.** What a person does in the app is sent to the hub they chose, which its
  operator runs: the developer cannot access it. No analytics, no crash SDK (Apple's own crash reports are not the
  developer's collection).
- The ASC answers must stay equal to the manifests and the privacy policy (`familyhub.devxpro.net/privacy/`).

### Export compliance (decided)

The app's cryptography is Apple's frameworks (CryptoKit AES-GCM and SHA-256, Security, TLS) plus its own RSA-OAEP
padding (RFC 8017) on Apple's raw RSA primitive for the sealed notifications and fields. Apple's overview says an
app that uses "standard encryption algorithms" or "crypto functionality within Apple's operating system" must
determine its requirements, and that France controls "Secure Storage, Secure Communications, and Security Anti-Virus
applications" (exempt: banking and medical).

| | Option A: keep `ITSAppUsesNonExemptEncryption = NO` | Option B: "standard algorithm in addition to the OS" (recommended by the plan) |
|---|---|---|
| ASC answer | Encryption is only what the OS provides: no documentation | Uses standard encryption algorithms in addition to the OS's |
| France | No declaration; France stays available | The French declaration (ANSSI) is needed for France: launch without France, file, then add France to the availability |
| Cost | None; but the app does ship its own OAEP padding, so "OS only" is the weaker reading and the owner carries the risk of a wrong exemption (Apple: "you are liable for misinterpreting export rules or claiming an exemption incorrectly") | A different `ITSAppUsesNonExemptEncryption` value in `project.yml` (and in `scripts/testflight.sh`, whose `.ipa` check requires `NO` today), the ASC questions at the first upload, and the declaration work for France. A US self-classification report may follow; the owner decides |
| Status | Not taken | **Chosen by the owner (2026-12-13)**, as the decision below |

**Decision (2026-12-14).** The owner chose the honest reading: the app uses standard algorithms in addition to the
OS's. In Apple's terms (read 2026-12-14) that needs no documentation outside France:

- `ITSAppUsesNonExemptEncryption`: "Set the value to NO if your app ... only uses forms of encryption that are exempt
  from export compliance documentation requirements. Otherwise, set it to YES" ([Complying with encryption export
  regulations](https://developer.apple.com/documentation/security/complying-with-encryption-export-regulations)).
- App Store Connect takes documentation only for proprietary algorithms, or for standard algorithms on the French
  store. Its API refuses an encryption declaration in any other case: "Cannot create appEncryptionDeclarations unless
  either containsProprietaryCryptography is True or containsThirdPartyCryptography and availableOnFrenchStore are both
  True".

So `ITSAppUsesNonExemptEncryption = NO` stays (and `scripts/testflight.sh` keeps checking it), the availability leaves
out France (with China mainland), and the owner files the US year-end self-classification report if it applies to him
("If your app uses exempt forms of encryption, you might alternatively be required to submit a year-end
self-classification report to the U.S. government", the same page). France later: the French declaration, then an
encryption declaration with `--available-on-french-store=true` and its document, then `ITSAppUsesNonExemptEncryption =
YES` with the code Apple gives in `ITSEncryptionExportComplianceCode`.

### Accessibility Nutrition Labels (optional)

Apple lets a label be claimed only when "users must be able to complete all common tasks" with the feature (primary
functionality, first launch and onboarding, login, settings), evaluated per device. Nothing is claimed unless it is
checked on the device. What the code supports today (`ios/README.md` "Connection states, refreshing and accessibility";
the code):

| Label | iPhone | Apple Watch | Basis |
|---|---|---|---|
| Dark Interface | Claim | Skip (watchOS is always dark; the coordinator may claim it) | Light and dark follow the system or the person's choice (Family > Language and appearance); colours are the web's tokens in both |
| Reduced Motion | Claim | | `.calmAnimation` turns every animation into a short fade with Reduce Motion; bounce effects are off |
| Larger Text | Claim after one pass at the largest accessibility size | Not claimed | `AdaptiveHStack` stacks rows from the accessibility sizes, tiles scale with the text, bars stop growing at the first accessibility size |
| VoiceOver | Claim only after the owner's pass through the common tasks (welcome, demo, sign-in, a module tab, Family, Notifications and calls) | Not claimed | About 30 explicit labels, decorative dots hidden, each row is one element, toasts are announced; there is no recorded VoiceOver walk-through yet |
| Voice Control | Not claimed | n/a | Standard controls, but unchecked |
| Differentiate Without Color Alone | Claim after a check | Not claimed | Status badges carry words; a person's chip carries the name; the dots sit next to their words |
| Sufficient Contrast | Claim after a contrast check | Not claimed | Status text uses the web's AA-checked `*-text` tokens; an on-device check is not recorded |
| Captions, Audio Descriptions | Not applicable | Not applicable | The app has no video or time-based media; a call's text is on the call screen as well as spoken |

Recommendation: claim the first three now (iPhone), and the rest after the owner's manual pass, in a later version if
it is not done before submission.

### Guideline notes behind the answers

| Guideline | How the app meets it |
|---|---|
| 2.5.4 (background services only for their purposes: "VoIP, audio playback, location, task completion, local notifications") | VoIP push is used to ring a call the person asked for. The review notes explain it. This is the main review risk: an Apple DTS answer said CallKit is "for apps people use to call people". If App Review refuses it, the plan's fallback is AlarmKit |
| 5.1.1(v) ("if your app supports account creation, you must also offer account deletion within the app") | "Delete my account" in the Family tab (packages GD, HD, ID); the review notes name the path. Check the exact label and path on the final build |
| 4.8 (a third-party or social login must come with an equivalent privacy-preserving option) | Not triggered: sign-in is the hub's own passkey, not a third-party or social login |
| 2.3.3 (screenshots show the app in use) | Every shot is a screen of the demo, never the welcome or login page |
| 2.1 (working URLs, demo info) | The site is live first; the notes carry the demo mode and the demo hub |
| 5.1.2 (permission before data use) | Camera, Face ID and notifications each have a purpose string or an explanation screen |

## Decisions that are still open

1. Export compliance: decided (above); France waits for its declaration.
2. Age rating "Messaging and Chat": No (proposed) or the conservative Yes (coordinator).
3. Secondary category: Lifestyle (proposed); anything else is the owner's taste.
4. Which accessibility labels to claim, and whether the owner does a VoiceOver pass before submission.
5. Whether to ask Apple's prior approval for the demo mode in the first message to App Review.
6. The path of "Delete my account" and the exact label of the sign-in row on the first screen, to check on the final
   build (the review notes say "I already have an account" and "Sign in through the hub's website" from the current
   strings).
