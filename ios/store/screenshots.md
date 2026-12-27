# Screenshot plan (for package SS)

Every shot is a screen of the in-app demo ("Our Family": Alice, Sam, Bella, Riley, Dana; `ios/README.md` "The demo"), so
no real name or hub ever appears. Guideline 2.3.3 asks that screenshots "show the app in use, and not merely the title
art, login page, or splash screen", so the welcome screen is not one of them.

## Sizes (Apple's page, read 2026-12-13)

Source: [Screenshot specifications](https://developer.apple.com/help/app-store-connect/reference/app-information/screenshot-specifications).

- The page says: "At least one screenshot for iPhone with Dynamic Island (medium display)" is required, and the
  large Dynamic Island size falls back as follows: a missing medium set is filled from the Face ID large set, and the
  Face ID large set is "required if app runs on iPhone and screenshots for iPhone with Dynamic Island (large display)
  aren't provided". So **one set of 1320 x 2868 px (the large Dynamic Island display, iPhone 17 Pro Max and 16 Pro
  Max) covers the iPhone**: ASC scales it for the other sizes ("you only need to provide screenshots for the highest
  required resolution"). A separate 6.3-inch set (1206 x 2622) is optional. Recommendation: upload only the 1320 x
  2868 set, and let the coordinator confirm in the ASC screenshot tab that no slot stays marked as missing; if one does,
  render the same shots at 1206 x 2622 (the iPhone 17 Pro simulator's native size).
- No alpha channel and no transparency ("Images can't include alpha channels or transparencies"). PNG or JPEG, up to
  10 per size. A framed or captioned image must be exported without alpha too (render onto an opaque background, or
  save as JPEG); check with `sips` (below).
- **Apple Watch screenshots are required** for an app with a watch app, one size for all languages. Sizes by model:
  Ultra 3 and 4 422 x 514, Ultra 1 and 2 410 x 502, Series 10 to 12 416 x 496, Series 7 to 9 396 x 484. Use the size
  the owner's own watch produces (his Ultra); the page accepts any one size, used for every language.
- iPad: not applicable (iPhone only).

## iPhone: six shots, 1320 x 2868, from the demo

Run on a Debug build, on the simulator of the SS package (DEBUG launch arguments are ignored by Release). Hide the
"Demo" badge in every shot (`-demoBadge hidden`). Set the status bar with
`xcrun simctl status_bar <udid> override --time 9:41 --batteryState charged --batteryLevel 100 --cellularBars 4 --wifiBars 3`.
The caption is overlaid by SS as a headline above the screen (the same font and place in every shot).

| # | Screen | Launch arguments | Look | Caption |
|---|---|---|---|---|
| 1 | The Reminders tab: today, soon and later, with people chips | `-demo YES -demoTab reminders -demoBadge hidden -appearance light` | Light | Your family's reminders in one place |
| 2 | A reminder's page: the text, who it is for, and Done, Snooze and Pause | `-demo YES -demoTab reminders -fakeTabPage reminders:today:t1 -demoBadge hidden -appearance light` | Light | Reminders that ring like a call |
| 3 | The Diary tab: lessons, new grades, messages | `-demo YES -demoTab school -demoBadge hidden -appearance dark` | Dark | Every service brings its own tab |
| 4 | A service's page with its "Who can use it" row: the Photo Album, whose access is "Selected people" | `-demo YES -demoTab services -servicesOpen photos -demoBadge hidden -appearance light` | Light | You choose who can use what |
| 5 | Family > Notifications and calls: this iPhone, the Apple Watch, each service's switches, "Test notification" and "Test call" | `-demo YES -demoTab family -familyScreen notify -demoBadge hidden -appearance dark` | Dark | Calls and alerts, on your terms |
| 6 | The Family tab: people, the invite row, Passkeys, About | `-demo YES -demoTab family -demoBadge hidden -appearance light` | Light | Your family, your hub, your passkeys |

Notes for SS:

- The first reminder of the demo (`t1`) is the one the site's hero image uses: a call reminder for Bella in the evening.
  Times in the demo are relative to the clock; take all six shots in one session so that "today" reads the same.
- Shot 5 depends on whether the demo's fake push system shows devices and the test buttons. If `-familyScreen notify`
  in the demo shows "This hub doesn't send notifications or calls", use the demo scenario's `-fakePush allowed` or drop
  this shot for the Admin tab (`-demoTab admin`, caption "Run several families, or just yours") and say so in the
  report. Do not use `-fakeHub default` for any shot: its sample words are Russian.
- Shot 4: if the page is too short to fill the screen, take the Services list (`-demoTab services`) instead and keep
  the caption.
- The alternation of light and dark (four light, two dark) shows that the app has both; the order tells the story:
  reminders, a reminder, a service tab, access, calls, the family.
- Each caption is 6 words or fewer, so that it fits a line in every language; the captions are translated by package
  TR, which stores them as `source/<lang>/captions.json`, a list of six strings in this order. `check.py` ignores that
  file.
- Re-take everything in the 14 languages: `-AppleLanguages "(de)"` and so on. The demo's family data is English in
  every language by design (the screens' own words are translated, the sample data is not).
- Check each file with `sips -g pixelWidth -g pixelHeight -g hasAlpha <file>`: the size is exact and `hasAlpha` is no.

## Apple Watch: three shots, from the owner's watch

A watch simulator cannot be created on the build Mac, so these come from the owner's own Ultra, with the review demo
hub connected on the iPhone (never his family's hub: its name would show). No launch arguments; the watch app shows
what the iPhone reports. Capture on the watch (side button + Digital Crown), then crop or scale to the one chosen size
without changing the aspect ratio, and flatten.

| # | Screen | How | Look | Caption |
|---|---|---|---|---|
| W1 | The app's one screen: the demo hub with "Calls on this watch are on" and the last call | Open Family Hub on the watch after a test call | Always dark | Your watch rings too |
| W2 | An incoming call: the reminder's title as the caller | Family > Notifications and calls > "Test call" on the iPhone, with the watch on the wrist | Always dark | A reminder rings like a call |
| W3 | A notification: "Test notification", "Notifications from your family's services reach this Apple Watch." | The watch's "Test notification" or the iPhone's with the iPhone locked | Always dark | Alerts on your wrist |

The watch captions are optional: use them only if SS overlays text on the watch shots as on the iPhone ones.

## What is not a screenshot

- No welcome or sign-in screen (guideline 2.3.3).
- No ChatGPT or Claude interface: only this app's own screens, and the words "ChatGPT" and "Claude" only if they are
  on the app's own buttons (in the Services page, "Connect in ChatGPT", "Connect in Claude").
- No app preview video.
