import CryptoKit
import HubKit
import SwiftUI
import UserNotifications

/// DEBUG launch arguments for previews by hand, UI checks and screenshots (UserDefaults' argument domain). Release
/// builds ignore them all: the app never runs on a fake hub there.
///
/// - `-fakeHub <scenario>`: run on FakeHub instead of real hubs, seeded with the web mocks' scenario (`default`,
///   `member`, `signed-out`, `fresh`, `trouble`, ...). A scenario with someone signed in is a saved, signed-in hub.
/// - `-fakeOrigin https://family.example.com`: the fake hub's address (default `https://hub.example.org`).
/// - `-fakeConnect YES`: the fake hub offers app connect (`app_connect` in discovery); its page in the sheet approves
///   at once (`FakeWebSheet`).
/// - `-fakeSecondHub YES`: a second saved hub (`https://demo.example.net`, Bob signed in) for the switcher.
/// - `-fakeSaved signed-out`: the saved hub's session is gone (O7 over the tabs); `signed-out-second`: the second
///   hub's.
/// - `-fakeState offline|unreachable|hub-too-old|app-too-old|not-allowed|no-access`: the hub's global state.
/// - `-fakeBreak offline|unreachable` with `-fakeBreakAfter <s>` (default 4) and `-fakeHealAfter <s>` (default never):
///   the hub breaks after the tabs showed (the banners of G2 and G3), and mends again.
/// - `-fakeLink invite|owner|device|recovery|dead|paste|paste-invite|paste-device|paste-recovery`: the app starts with
///   no saved hub and opens that link (made on the fake hub, which then forgets its session).
/// - `-fakeStep name|family|passkey|done`: the link's flow jumps to that step.
/// - `-fakeLatency <seconds>`: every fake answer waits (loading states).
/// - `-fakePageLatency <seconds>`: a row's page reads (single and batch) wait this long more (a cold page's skeleton).
/// - `-fakeUneven YES`: an uneven hub: every call takes its own time (`FakePace`, 80 to 1100 ms), so the parts of one
///   screen never arrive together; `-fakeUnevenScale <x>` stretches it.
/// - `-fakeFilm base|changed|away`: the film's data (`FakeHub.stageFilm`, with `-fakePeople YES`): a card over the tasks;
///   `changed`: as the hub looks a day later (other tasks, another card, one more service); `away`: it
///   changes each time the app leaves the front. `export`: the diary's
///   header offers to move the saved logins (the checklist). `section`: the diary has a long section whose rows' menus
///   open a form.
/// - `-fakeNoSnapshot YES`: the saved hub is kept and its snapshot is not: the first launch of an update.
/// - `-fakeOldSnapshot YES`: the snapshot is one an app of 1.5.0 wrote (without the fields it did not know).
/// - `-fakeAway <seconds>`: every time the app comes back it counts as away for that much longer.
/// - `-filmCue YES`: what the other arguments open by themselves waits for the walk's word (`FilmLog.cue`).
/// - `-filmLog <path>`, `-filmSync YES`: the film's own record and its flashes (`FilmLog`).
/// - `-fakeFrames off`: an older hub without revs, batch pages and the page in answers (discovery says none).
/// - `-flickerProbe <path>`: the app writes what each screen committed on its way to that file (`FlickerProbe`,
///   `FlickerUITests`).
/// - `-fakeStepUp ask|cancel`: the fake hub asks for a step-up before a sensitive action (it is fresh by default);
///   `cancel` also makes the Face ID step answer "cancelled".
/// - `-fakeAppKeyOnly YES`: Alice holds only this app's own key on the fake hub (no browser passkey), so «Connect in
///   ChatGPT / Claude» first offers the browser-key step; its sheet saves a passkey and ends at once (`FakeWebSheet`).
/// - `-fakeSelfDelete off`: an older hub: no «Delete my account».
/// - `-fakeSelfDeleteRace YES`: «Delete my account» is refused with `409 last_owner` although the account said `allowed`.
/// - `-fakeFresh YES`: the saved hubs of the last `-fakeHub` launch are not kept: the app starts as on its first launch
///   (with `-fakeHub signed-out`, the welcome screen).
/// - `-fakeKnown YES`: O1 lists the fake hub under «Ваши хабы» (this iPhone holds its key).
/// - `-fakeAddress <text>` with `-screen address`: O1a's field holds the text; `-fakeAddressGo YES` presses «Продолжить».
/// - `-screen scan|address|signin|family|hub|admin`: opens the scanner, O1a, O7 of the fake hub, a tab, or S1.
/// - `-fakePush allowed|prompt|notnow|denied|demo`: pushes on the fake hub. `allowed` (the default): the person allowed
///   them before, this iPhone is registered with made-up tokens; `prompt`: never answered, the permission screen shows;
///   `notnow`: «Не сейчас»; `denied`: allowed, and the system's notifications are off. `demo` is `allowed` with the real
///   system permission (granted provisionally, without a prompt) and the device entries in the real shared Keychain group,
///   so the notification extension opens what `xcrun simctl push` delivers: the app writes the next alert of the fake
///   hub to `Documents/fake-alert.apns` (see ios/README.md, "Pushes and calls").
/// - `-fakeTabPins all|empty|none`: the fake hub's tab pins: `all` (the default) pins every module's tab for each person at
///   first, so the tab bar holds them all; `empty` is a hub with pins where nothing is pinned yet (the real hub's start);
///   `none` is an older hub without pins (no `tab_pins`).
/// - `-fakeTabLog <path>`: the tab actions the fake hub received are written to that file, one `section:row:action`
///   line each, and the forms it received as `form:<form>:section:row:action` (the UI tests' record of what was sent);
///   the values of each form as sent go to `<path>.values`, one `<form>:key=value;key=value` line each (sorted by
///   key, a line break written `\n`).
/// - `-fakeTabForm <module>:<action>`: once that module's tab has its document, opens the form of that document action
///   (for example `school:portal_login`), as a tap on its header button would.
/// - `-fakePeople YES`: the school diary's tab is the people-and-pages sample (rows with people and pages, a "+" icon
///   button that opens a form with an emoji, a text area, a date-time, people and choices); `-fakeTabPage
///   school:today:t1` pushes a row's page, and `-fakeTabPageEdit YES` opens its "Edit" form (`ModuleTabDebug`).
/// - `-fakeConfirmKeys YES`: the fake hub says `confirm`, and this iPhone's confirmation keys are made (software keys,
///   a Face ID that says yes) and registered once the tabs show.
///   `-fakeConfirm login|show|plain|mismatch|forged|changed|twin|banner|browser|signup|signup-rules` does that too, then
///   the fake module asks and the confirmation sheet opens as from a tapped push (`banner`: it waits in the pending
///   banner; `changed`: the receiver was trusted before with another key; `twin`: another receiver of the same name is
///   trusted, so the trust step warns; `forged`: the bundle is not one this iPhone signed; `signup`: a mint, a new
///   login whose password this iPhone makes; `signup-rules`: a mint whose password rule no value fits). `pair`, `pair-mismatch` and `pair-scan`: the
///   fake module pairs a receiver (a confirmation with `trust`), with its code kept on this iPhone as after a form, a
///   different code kept, or nothing kept (the sheet asks to scan or type the code); `pair-twin`: as `pair`, with
///   another receiver of the same name trusted already, so the sheet warns.
/// - `-fakePairing YES`: the fake hub says `confirm`, this iPhone's keys are made, and the school diary's second header
///   button is "Pair a Mac", a form whose code field has `scan: qr` and `pins: receiver`; the waiting Mac's code is
///   `FakeHub.pairingCode`. `prefill` and `stripped` serve it as a lying hub would: the code field prefilled with
///   `FakeHub.strangerCode` (`stripped`: without `pins: receiver` too), and any code sent pairs the stranger's key.
/// - `-fakeScan <text>`: a form field's camera button shows everywhere (the simulator too) and puts this text into the
///   field, as a scan would.
/// - `-fakePairing noconfirm`: as `YES`, but the answers name no confirmation (`TabActionResult.confirm`), as an older
///   hub's: the form's sheet waits for the module's confirmation instead.
/// - `-fakeTabElements handoff|running|empty`: the school module's tab is the sample of the generic elements of the UI-0
///   interface («Браузер» with the globe: the attention card, section search, file-type leads, `copy`/`url`/`live`
///   actions, the `qr` and `steps` blocks, facts in mono).
/// - `-fakeTunnel <sample>[,<sample>]`: the fake hub offers tunnels (see `TunnelDebug`).
/// - `-fakeWorkers running|empty`: the school module declares workers, with three sessions of two families or none
///   (the superadmin's sessions admin on `-adminScreen module:school`).
/// - `-fakeResources production|alerts|unavailable`: the fake hub has the «Ресурсы» page (with `-adminScreen
///   resources[:<section>]`): the production numbers, a session at 94 % with both resource alerts, or the deployer down.
/// - `-fakeSavedLogins YES`: the fake hub says `confirm`, and the school diary's second header button is "Save a login",
///   a form whose password is sealed to this iPhone (shown only once confirmations are on); a saved login's "Log in"
///   asks a confirmation that opens it (its answer names it, so its sheet opens at once). `vault`: the same form as a
///   password vault's "Add a login" (the login sealed to the device too, a hint field, help lines).
/// - `-fakePrefill real|mismatch|other|gone|forged|cancel|none`: the sealed prefill. A login this iPhone saved (its
///   bundle sealed by its keys) is a row of the diary's "Logins"; its "Edit" form offers the bundle (`real`), or one
///   whose text differs, another iPhone's, a gone key's, a forged one, or none; `cancel` offers the real one and
///   cancels Face ID. `-fakeTabConfirm school:logins:k1:edit` opens it. `-fakePrefillLock YES` locks the card once
///   filled (as after the background); `-fakePrefillMasks none` leaves no masking record (every value masked).
/// - `-fakeLongForms YES`: the school module's setup and its "Portal login" form get six more text fields each, so
///   the form is taller than the screen with the keyboard up (keyboard-safe layout checks).
/// - `-fakeSetupCode check|auto|fail`: the fake hub offers "Linked device", a personal service whose setup takes a phone
///   number, then shows a pairing code and waits (a step of only a `code` field, docs/CONTRACT.md "Setup codes"):
///   `check` links it on the first read of that step (the services' own read after the phone step does; with
///   `-setupWaitSeconds 600` the sheet shows it only on "Check", a GET), `auto` on the second, and with `fail` every
///   read of it answers 502.
///   `-setupWaitSeconds <n>`: the sheet reads a waiting step every n seconds instead of 3.
///   With `-fakeTabLog <path>`, the keys of every setup PUT go to `<path>.setup`, one `<module>:key,key` line each.
/// - `-fakeNoSetup <module>`: that module's manifest declares no setup (`has_setup: false`, as a password vault's): its
///   page has no Setup row and it never looks "Needs setup".
/// - `-fakeSealedLogin YES`: the school module's "Portal login" form has a login sealed to the module (with the
///   `username` hint) and a text alias, like a password vault's "Add a login" form (field-rendering checks).
/// - `-demo YES`: the app starts straight in the demo (the welcome screen's «Try the demo»), on an empty fake
///   environment, so leaving it shows the welcome and no real hub is read. It composes with the arguments that open a
///   screen of a tab: `-screen hub`, `-servicesOpen <module>`, `-servicesConnect <module>` (the service's page with its
///   "Connect to an assistant" section open), `-servicesScreen <module>`, `-fakeTabPage <module>:<section>:<row>`
///   (the demo family runs `reminders`, `school`, `photos`, `notes`, `bank`, `chats`, `kindergarten`, `car`, `pets`,
///   `weather`, `shopping` and `passwords`; only the first two have a tab in the bar), `-fakeTabPageEdit YES`,
///   `-fakeTabForm <module>:<action>`, `-appearance light|dark`, `-AppleLanguages "(ru)"`.
/// - `-demoOrigin https://long-address.example.net`: with `-demo`, the demo hub's address (long-address wrapping shots).
/// - `-demoTab services|family|admin|<module id>`: with `-demo`, selects that tab once the demo is up. A module id opens
///   that module: its tab in the bar (`reminders`, `school`), else its screen in Services (`bank`, `chats`,
///   `kindergarten`, `car`, `pets`, `weather`, `shopping`, `passwords`: tabs that are not pinned), as «Open» does.
/// - `-fakeBundle <a,b,...>`: the «all in one» card on the fake hub (and the demo's): `older` (a hub without it: no row),
///   `none` (nothing ticked), `new` (the first listed service is new: unticked, with its badge), `nodups` (the person's own
///   separate connections go), `dups` (Chats and the diary are connected separately), `connected` (the person's own
///   Claude and Bob's ChatGPT are connected to the bundle), `slow` (the hub takes 60 s to answer a switch).
/// - `-demoBadge hidden`: the demo runs without its «Demo» badge (store screenshots).
/// - `-demoPin <module>`: with `-demo`, that module's tab takes the diary's place in the bar (for example `passwords`,
///   the vault-like sample: monograms, statuses, previews and pages), so it shows as a tab with its large title.
/// - `-appearance light|dark`.
enum DebugLaunch {
    /// `-appearance`.
    static var appearance: ColorScheme? {
        #if DEBUG
        switch UserDefaults.standard.string(forKey: "appearance") {
        case "light": .light
        case "dark": .dark
        default: nil
        }
        #else
        nil
        #endif
    }

    /// Семья's stack at launch (`-screen hub` opens S1).
    static var familyPath: [FamilyRoute] {
        #if DEBUG
        arg("screen") == "hub" ? [.hub] : []
        #else
        []
        #endif
    }

    #if DEBUG
    private static func arg(_ key: String) -> String? { UserDefaults.standard.string(forKey: key) }

    /// The app runs on fake hubs.
    static var isFake: Bool { arg("fakeHub") != nil }

    static let secondOrigin = HubOrigin("https://demo.example.net")

    /// `-fakeTabPins`.
    private static var tabPins: FakeHub.TabPinMode {
        switch arg("fakeTabPins") {
        case "empty": .startsOff
        case "none": .unsupported
        default: .startsOn
        }
    }

    /// `-fakeConfirm` or `-fakeConfirmKeys`: the fake hub takes device keys and sends confirmations.
    private static var confirms: Bool {
        arg("fakeConfirm") != nil || arg("fakeConfirmKeys") == "YES" || pairing || prefill
    }

    /// `-fakePairing YES|prefill|stripped`: the school diary offers "Pair a Mac" (`prefill` and `stripped`: as a
    /// lying hub serves it, see `stage`).
    private static var pairing: Bool { ["YES", "prefill", "stripped", "noconfirm"].contains(arg("fakePairing") ?? "") }

    /// `-fakeSavedLogins YES|vault`: the school diary offers "Save a login", a form sealed to the device (`vault`: as
    /// a password vault's "Add a login", the login sealed to the device too and a hint after the short name).
    private static var savedLogins: Bool { ["YES", "vault"].contains(arg("fakeSavedLogins") ?? "") || prefill }

    /// `-fakePrefill real|mismatch|other|gone|forged|cancel|none`: a saved login whose bundle this iPhone sealed, and
    /// its "Edit" form offering the bundle that way (`cancel`: the real one, with Face ID cancelled).
    private static var prefill: Bool { arg("fakePrefill") != nil }

    /// Says yes once (making the keys), then cancels every Face ID: `-fakePrefill cancel`.
    final class CancelsAfterFirst: UserVerifier, @unchecked Sendable {
        private let lock = NSLock()
        private var asked = 0
        func verifyUser(reason: String) async throws(PasskeyError) {
            let n = lock.withLock { () -> Int in
                asked += 1
                return asked
            }
            if n > 1 { throw .cancelled }
        }
    }

    /// The fake hub says `confirm` (takes device keys): for confirmations, and for forms sealed to the device.
    private static var hubConfirms: Bool { confirms || savedLogins }

    /// `-demo`: the app starts in the demo.
    static var opensDemo: Bool { arg("demo") != nil }

    /// The fake hubs of this launch, made once.
    @MainActor private static var hubs: [FakeHub] = []

    /// The model on fake hubs, or nil without `-fakeHub`.
    @MainActor static func makeModel() -> AppModel? {
        // The demo's own launch: an empty fake environment behind it, so nothing real is read, and leaving the demo
        // shows the welcome.
        if arg("fakeHub") == nil, opensDemo { return AppModel(env: .fake(hubs: [])) }
        guard let name = arg("fakeHub") else { return nil }
        let scenario = FakeHub.Scenario(rawValue: name) ?? .default
        let origin = arg("fakeOrigin").flatMap(HubOrigin.init) ?? HubOrigin("https://hub.example.org")
        guard let origin else { return nil }
        let latency = Duration.seconds(Double(arg("fakeLatency") ?? "") ?? 0)
        // `-fakeStepUp ask|cancel`: the hub asks for a step-up before a sensitive action; `cancel` also cancels Face ID.
        let stepUp = arg("fakeStepUp")
        if arg("fakeNoSnapshot") == "YES", let old = fakeSnapshots?.directory {
            try? FileManager.default.removeItem(at: old)
        }
        if arg("fakeOldSnapshot") == "YES", let folder = fakeSnapshots?.directory { ageSnapshots(in: folder) }
        hubs = [FakeHub(scenario: scenario,
                        conditions: .init(tabPins: tabPins, confirm: hubConfirms,
                                          screenFrames: arg("fakeFrames") != "off"), stepUpFresh: stepUp == nil,
                        origin: origin, latency: latency)]
        if arg("fakeSecondHub") == "YES", let second = secondOrigin {
            hubs.append(FakeHub(scenario: .member, origin: second))
        }
        let push = arg("fakePush") ?? "allowed"
        let system = FakePushSystem(permission: push == "denied" ? .denied : .allowed,
                                    usesSystemPermission: push == "demo")
        // The saved hubs and the snapshots outlive a launch (not with a link, which starts with no hub), so a second
        // `-fakeHub` launch starts from the snapshot as the real app does.
        var env = AppEnvironment.fake(hubs: hubs, ceremony: FakeCeremony(failure: stepUp == "cancel" ? .cancelled : nil),
                                      knownHubs: arg("fakeKnown") == "YES" ? [origin] : [],
                                      webSheet: arg("fakeAppKeyOnly") == "YES" ? FakeWebSheet(hubs: hubs, behavior: .savesPasskey) : nil,
                                      pushSystem: system, snapshots: fakeSnapshots,
                                      keepsSavedHubs: arg("fakeLink") == nil && arg("fakeFresh") != "YES")
        switch push {
        case "prompt": break
        case "notnow": env.push.defaults.set(PushCenter.Decision.notNow.rawValue, forKey: PushCenter.decisionKey)
        default: env.push.defaults.set(PushCenter.Decision.allowed.rawValue, forKey: PushCenter.decisionKey)
        }
        if push == "demo" { env.push.store = PushConfig.keyStore() }
        // `-fakePrefill cancel`: the keys are made with Face ID, and every Face ID after that is cancelled.
        if arg("fakePrefill") == "cancel" {
            env.push.keyring = DeviceKeyring(store: InMemoryDeviceKeyStore(),
                                             provider: SoftwareDeviceKeyProvider(verifier: CancelsAfterFirst()))
        }
        return AppModel(env: env)
    }

    /// `-fakeOldSnapshot`: the snapshots lose what an app of 1.5.0 did not write.
    private static func ageSnapshots(in folder: URL) {
        let new = ["bundle", "tunnelPhases", "tunnel_phases", "none", "tabShapes", "tab_shapes", "pageShapes", "page_shapes"]
        for file in (try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)) ?? [] {
            guard let data = try? Data(contentsOf: file),
                  var all = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any],
                  var snapshot = all["snapshot"] as? [String: Any] else { continue }
            for key in new { snapshot[key] = nil }
            all["snapshot"] = snapshot
            try? JSONSerialization.data(withJSONObject: all).write(to: file)
        }
    }

    /// The fake hubs' snapshots: a folder of their own next to the real ones.
    private static var fakeSnapshots: SnapshotStore? {
        // Its own salt, kept in the defaults (the fake launch never touches the Keychain).
        let key = "fakeSnapshotSalt"
        let salt = UserDefaults.standard.data(forKey: key) ?? SnapshotStore.makeSalt()
        UserDefaults.standard.set(salt, forKey: key)
        return SnapshotStore.defaultDirectory().map {
            SnapshotStore(directory: $0.deletingLastPathComponent().appendingPathComponent("snapshots-fake", isDirectory: true),
                          salt: salt)
        }
    }

    /// `-demo`: enters the demo and selects the tab `-demoTab` names, once the demo's tabs are known. With a
    /// confirmation switch (`-fakeConfirmKeys YES`, `-fakePrefill`, `-fakePairing YES`) the demo's hub takes device keys:
    /// this iPhone's are made and registered (`demoConfirms`), so the passwords module's forms and pairing run.
    @MainActor static func stageDemo(_ model: AppModel) async {
        let demoHub = await model.enterDemo(confirms: hubConfirms)
        if let demoHub { await stageBundle(demoHub) }
        if hubConfirms, let demoHub, let demo = model.demo {
            Task { await demoConfirms(demoHub, demo) }
        }
        guard let demo = model.demo, let name = arg("demoTab") else { return }
        for _ in 0..<200 where demo.active?.moduleTabs == nil { try? await Task.sleep(for: .milliseconds(50)) }
        if let pin = arg("demoPin"), let hub = demo.active {
            try? await hub.call { try await $0.setTabPin(moduleID: "school", pinned: false) }
            try? await hub.call { try await $0.setTabPin(moduleID: pin, pinned: true) }
            await hub.refreshBadges()
            for _ in 0..<100 where hub.moduleTabs?.contains(where: { $0.id == pin }) != true {
                try? await Task.sleep(for: .milliseconds(50))
            }
        }
        switch name {
        case "services": demo.tab = .services
        case "family": demo.tab = .family
        case "admin": demo.tab = .admin
        default: demo.openModule(name)
        }
    }

    /// `-fakeFilm`, `-fakeUneven` and `-filmLog`, just before the app first calls the hub: staging it took no time.
    static func film(_ hub: FakeHub) async {
        if arg("fakeFilm") == "export" { await hub.offerExport() }
        if arg("fakeFilm") == "section" { await hub.offerSectionForms() }
        if let data = arg("fakeFilm"), data != "export", data != "section" { await hub.stageFilm(changed: data == "changed") }
        if arg("fakeFilm") == "away" {
            // Each time the app leaves the front, the family's data becomes the other day's.
            Task { @MainActor in
                var changed = false
                for await _ in NotificationCenter.default.notifications(named: UIApplication.didEnterBackgroundNotification).map({ _ in () }) {
                    changed.toggle()
                    await hub.stageFilm(changed: changed)
                }
            }
        }
        if arg("fakeUneven") == "YES" { await hub.setPace(FakePace(scale: Double(arg("fakeUnevenScale") ?? "") ?? 1)) }
        await FilmLog.listen(to: hub)
    }

    /// Seeds the saved hubs, sets the states, opens the link and the screen the arguments name.
    @MainActor static func stage(_ model: AppModel) async {
        guard let hub = hubs.first else { return }
        if arg("fakePeople") == "YES" { await hub.offerPeoplePages() }
        if let seconds = arg("fakePageLatency").flatMap(Double.init) { await hub.setPageLatency(.seconds(seconds)) }
        if let sample = arg("fakeTabElements").flatMap(FakeHub.ElementsSample.init(rawValue:)) {
            await hub.offerTabElements(sample)
        }
        if let workers = arg("fakeWorkers") { await hub.offerWorkers(running: workers == "running") }
        if let sample = arg("fakeResources").flatMap(FakeResourcesSample.init(rawValue:)) { await hub.offerResources(sample) }
        for sample in TunnelDebug.samples { await hub.offerTunnel(sample) }
        if arg("fakeAppKeyOnly") == "YES" {
            // Alice keeps only the app's own key.
            try? await hub.deletePasskey(id: "pk_iphone")
            try? await hub.deletePasskey(id: "pk_mac")
        }
        if savedLogins { await hub.offerSavedLogins() }
        if arg("fakeSavedLogins") == "vault" || prefill { await addVaultLogin(hub) }
        if let offer = arg("fakePrefill").flatMap(FakeHub.PrefillOffer.init(rawValue:)) { await hub.offerPrefill(offer) }
        if pairing { await hub.offerPairing() }
        // `-fakePairing noconfirm`: the answers name no confirmation, as an older hub's (the form's sheet waits).
        if arg("fakePairing") == "noconfirm" { await hub.withholdConfirmIDs() }
        // A lying hub (SR3 H1): the code field prefilled with a stranger's code, with or without `pins: receiver`, and
        // whatever code is sent, the stranger's key is what the iPhone is asked to pin.
        if arg("fakePairing") == "prefill" || arg("fakePairing") == "stripped" {
            await hub.servePairingCode(value: FakeHub.strangerCode, pins: arg("fakePairing") == "prefill")
            await hub.pairAnyCode()
        }
        let link = arg("fakeLink")
        if let link {
            await openLink(link, on: hub, model: model)
        } else {
            // A hub kept from the last launch that this one does not run is forgotten.
            for saved in model.hubs where !hubs.contains(where: { $0.origin == saved.origin }) {
                model.env.savedHubs.remove(saved.origin)
            }
            for (i, fake) in hubs.enumerated().reversed() {
                await model.seedFake(fake, at: Date(timeIntervalSinceNow: -Double(i) * 60))
            }
            if arg("fakeSaved") == "signed-out" { await hub.forgetSession() }
            if arg("fakeSaved") == "signed-out-second", hubs.count > 1 { await hubs[1].forgetSession() }
            await setState(hub)
            await stageBundle(hub)
            if arg("fakeLongForms") == "YES" { await addLongForms(hub) }
            if arg("fakeSealedLogin") == "YES" { await addSealedLogin(hub) }
            switch arg("fakeSetupCode") {
            case "check": await hub.offerSetupCode(.afterReads(1))
            case "auto": await hub.offerSetupCode(.afterReads(2))
            case "fail":
                await hub.offerSetupCode(.never)
                await hub.failCodeStepReads(true)
            default: break
            }
            if let module = arg("fakeNoSetup") { await hub.dropSetup(module: module) }
            await LiveDebug.prepare(hub)
            await film(hub)
            model.restartFromSavedHubs()
            await model.start()
        }
        breakLater(hub, model)
        logTabActions(hub)
        if arg("fakePush") == "demo" { await pushDemo(hub, model) }
        if confirms { await confirmDemo(hub, model) }
        switch arg("screen") {
        case "scan": model.currentOnboarding?.showsScanner = true
        case "address":
            model.currentOnboarding?.enterAddress(arg("fakeAddress") ?? "")
            if arg("fakeAddressGo") == "YES", case .address(let flow)? = model.currentOnboarding?.path.last {
                flow.goOn()
            }
        case "signin":
            model.currentOnboarding?.signIn(to: hub.origin)
        case "family", "hub": model.tab = .family
        case "admin": model.tab = .admin
        default: break
        }
        // `-fakeLive …` (UI/Live/LiveDebug.swift): the screen viewer on the fake hub's live session.
        if LiveDebug.state != nil { await FilmLog.cue() }
        await LiveDebug.open(model, hub: hub)
    }

    /// `-fakePush demo`: the system's permission asked provisionally (no prompt), this iPhone registered with the fake
    /// hub (its entry in the real shared Keychain group), then an alert of the school module sealed to it and written as
    /// an `xcrun simctl push` payload to `Documents/fake-alert.apns`.
    @MainActor private static func pushDemo(_ hub: FakeHub, _ model: AppModel) async {
        _ = try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .provisional])
        await model.push.registrar.idle()
        _ = await hub.notify(moduleID: "school", kind: .alert, title: "New grade in Maths",
                             body: "Bella got a 5 for the test.", urgent: true)
        guard let push = await hub.takePushes().first(where: { $0.type == .alert }),
              let documents = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask).first
        else { return }
        let apns: [String: Any] = [
            "Simulator Target Bundle": PushConfig.appBundle,
            "aps": ["alert": ["title-loc-key": "PUSH_TITLE", "loc-key": "PUSH_BODY"], "sound": "default",
                    "mutable-content": 1, "interruption-level": "time-sensitive"],
            "r": push.device, "s": push.sealed,
        ]
        if let data = try? JSONSerialization.data(withJSONObject: apns, options: [.prettyPrinted, .sortedKeys]) {
            try? data.write(to: documents.appending(path: "fake-alert.apns"))
        }
    }

    /// The demo with a confirmation switch: this iPhone's keys made and registered with the demo's hub; with
    /// `-fakePrefill`, the passwords module's first login (`l1`) is one this iPhone saved (its bundle sealed by these
    /// keys), and its "Edit" form offers it as the switch says.
    @MainActor private static func demoConfirms(_ hub: FakeHub, _ model: AppModel) async {
        if let offer = arg("fakePrefill").flatMap(FakeHub.PrefillOffer.init(rawValue:)) { await hub.offerPrefill(offer) }
        let text = ["site": "shop.greenmarket.example", "alias": "greenmarket.example"]
        _ = await enableConfirms(hub, model, module: "passwords", text: text, keep: { bundle in
            await hub.keepSavedLogin(moduleID: "passwords", row: "l1", site: "https://shop.greenmarket.example",
                                     text: text, bundle: bundle)
        })
    }

    /// Makes this iPhone's confirmation keys and registers them with `hub`, once its account is ready. With
    /// `-fakePrefill`, a login this iPhone saved earlier (`text` bound in, sealed and signed by these keys for
    /// `module`'s `add` form) goes to `keep`, and the masking record says the login was drawn in clear and the
    /// password masked. Then `ModuleTabDebug.confirmsStaged` lets the staged screens go on.
    @MainActor private static func enableConfirms(_ hub: FakeHub, _ model: AppModel, module: String,
                                                  text: [String: String],
                                                  keep: (String) async -> Void) async -> ActiveHub? {
        defer { ModuleTabDebug.confirmsStaged = true }
        var active: ActiveHub?
        for _ in 0..<200 {
            if let a = model.active, a.state == .ready, a.me != nil, model.push.confirms.entry(for: a) != nil {
                active = a
                break
            }
            try? await Task.sleep(for: .milliseconds(50))
        }
        await model.push.registrar.idle()
        guard let active, let target = model.push.target(active) else { return nil }
        try? await model.push.confirms.enable(active, registrar: model.push.registrar, target: target)
        // The fake module's logins stand for ones the person saved on this iPhone: sealed and signed by its keys.
        if let entry = model.push.confirms.entry(for: active) {
            await hub.usePhone(model.push.parts.keyring, entry: entry)
            if prefill, let me = active.me {
                if let bundle = try? model.push.parts.keyring.sealBundle(
                    values: ["login": "alice@example.com", "password": "correct horse battery staple"], bound: text,
                    entry: entry, hub: hub.origin.string, module: module, account: me.account.id,
                    person: me.person.id, form: "add") {
                    await keep(bundle)
                    // As the add form's read on this iPhone left them: the login drawn in clear, the password masked
                    // (`-fakePrefillMasks none`: no record, so both are masked).
                    let masks = arg("fakePrefillMasks") == "none" ? InMemoryFormSealPinStore() : model.push.parts.formMasks
                    try? masks.add(origin: hub.origin, module: module, form: ModuleFormModel.seenForm,
                                   fields: ["login", "password"])
                    try? masks.add(origin: hub.origin, module: module, form: ModuleFormModel.maskedForm,
                                   fields: ["password"])
                }
            }
        }
        return active
    }

    /// `-fakeConfirmKeys YES`: once the tabs show, this iPhone's confirmation keys are made (software keys behind a
    /// Face ID that says yes) and registered. `-fakeConfirm login|show|plain|mismatch|forged|changed|twin|banner` does
    /// that too, then the fake module asks: the sheet opens as from a tapped push (`banner`: it waits in the banner
    /// instead; `changed`: the receiver was trusted before with another key; `twin`: another receiver of the same name
    /// is trusted, so the trust step warns; `forged`: the bundle is not one this iPhone signed).
    @MainActor private static func confirmDemo(_ hub: FakeHub, _ model: AppModel) async {
        let text = ["site": "https://login.example.com", "alias": "example"]
        guard let active = await enableConfirms(hub, model, module: "school", text: text, keep: { bundle in
            await hub.seedSavedLogin(site: "https://login.example.com", text: text, bundle: bundle)
        }) else { return }
        guard let name = arg("fakeConfirm") else { return }
        await FilmLog.cue()
        if name.hasPrefix("pair") {
            // As after the "Pair a Mac" form on this iPhone: the Mac's code kept, another code, or nothing.
            switch name {
            case "pair", "pair-twin": model.push.confirms.kept.keep(FakeHub.pairingCode, origin: hub.origin,
                                                                    module: "school", now: Date())
            case "pair-mismatch": model.push.confirms.kept.keep("AAAA BBBB CCCC DDDD", origin: hub.origin,
                                                                module: "school", now: Date())
            default: break
            }
            if name == "pair-twin" {
                // Another Mac of the same name, trusted three days ago.
                let other = P256.Signing.PrivateKey().publicKey.x963Representation
                try? model.push.parts.pins.save(ReceiverPin(origin: hub.origin, module: "school", receiver: "rcv_mac_0",
                                                            identity: ConfirmFormat.encode(other),
                                                            name: FakeHub.pairingName,
                                                            pinnedAt: Date(timeIntervalSinceNow: -86400 * 3)))
            }
            guard await hub.askPairing() != nil,
                  let push = await hub.sentPushes().last(where: { $0.payload.kind == .confirm })
            else { return }
            await model.push.openNotification(push.dictionary)
            return
        }
        if name == "changed" || name == "twin" {
            // `changed`: the same receiver id with another key; `twin`: another receiver id of the same name.
            let stranger = P256.Signing.PrivateKey().publicKey.x963Representation
            try? model.push.parts.pins.save(ReceiverPin(origin: hub.origin, module: "school",
                                                        receiver: name == "twin" ? "rcv_mac_0" : "rcv_mac_1",
                                                        identity: ConfirmFormat.encode(stranger), name: "Mac (Paseo)",
                                                        pinnedAt: Date(timeIntervalSinceNow: -86400 * 3)))
        }
        let kind: FakeHub.FakeConfirmKind = switch name {
        case "show": .show
        case "plain", "banner": .plain
        case "mismatch": .mismatch
        case "forged": .forged
        case "browser": .browserLogin
        case "signup": .signup
        case "signup-rules": .signupRules
        default: .login
        }
        // `browser`: this iPhone read the vault's form before (as when the login was saved on it), so the checked value
        // shows the field's label.
        if kind == .browserLogin {
            FormLabels.keep(["site": "Сайт", "alias": "Короткое имя"], origin: hub.origin.string, module: "school",
                            form: "add")
        }
        guard await hub.askConfirm(kind) != nil else { return }
        guard name != "banner",
              let push = await hub.sentPushes().last(where: { $0.payload.kind == .confirm })
        else {
            await model.push.confirms.refreshPending(active)
            return
        }
        await model.push.openNotification(push.dictionary)
    }

    /// `-fakeTabLog <path>`: the tab actions the fake hub received, one `section:row:action` line each, then its forms,
    /// `form:<form>:section:row:action`, then its access changes, `access:<module>:<mode>:<person,person>`, then its writes of the «all in one» card, `bundle:<id,id>`, kept
    /// written to that file (the UI tests read it from the simulator's file system).
    @MainActor private static func logTabActions(_ hub: FakeHub) {
        guard let path = arg("fakeTabLog") else { return }
        let url = URL(filePath: path)
        Task {
            var written = -1
            while !Task.isCancelled {
                let actions = await hub.receivedTabActions()
                let forms = await hub.receivedForms()
                let accesses = await hub.receivedAccessChanges()
                let bundles = await hub.receivedBundleWrites()
                let setups = await hub.receivedSetupPuts()
                if actions.count + forms.count + accesses.count + bundles.count + setups.count != written {
                    let lines = actions.map { "\($0.section):\($0.row):\($0.action)\n" }.joined()
                        + forms.map { "form:\($0.form):\($0.request.section):\($0.request.row):\($0.request.action)\n" }.joined()
                        + accesses.map { "access:\($0)\n" }.joined() + bundles.map { "bundle:\($0)\n" }.joined()
                    try? Data(lines.utf8).write(to: url, options: .atomic)
                    let values = forms.map { "\($0.form):\($0.valuesLine)\n" }.joined()
                    try? Data(values.utf8).write(to: URL(filePath: path + ".values"), options: .atomic)
                    let keys = setups.map { "\($0)\n" }.joined()
                    try? Data(keys.utf8).write(to: URL(filePath: path + ".setup"), options: .atomic)
                    written = actions.count + forms.count + accesses.count + bundles.count + setups.count
                }
                try? await Task.sleep(for: .milliseconds(100))
            }
        }
    }

    /// `-fakeBundle`: the «all in one» card's states (see the list at the top).
    @MainActor private static func stageBundle(_ hub: FakeHub) async {
        let flags = Set((arg("fakeBundle") ?? "").split(separator: ",").map(String.init))
        guard !flags.isEmpty else { return }
        if flags.contains("older") { await hub.stageBundleRoutes(offered: false) }
        if flags.contains("slow") { await hub.stageBundleDelay(.seconds(60)) }
        var connections: [(module: String, assistant: String, person: String?, ago: TimeInterval)] = []
        if flags.contains("dups") {
            connections += [("chats", "claude", nil, 86400), ("school", "chatgpt", nil, 86400)]
        }
        if flags.contains("connected") {
            connections += [(BundleCard.resourceID, "claude", nil, 6 * 86400),
                            (BundleCard.resourceID, "chatgpt", "per_bob", 2 * 86400)]
        }
        if flags.contains("nodups") || flags.contains("dups") || !connections.isEmpty {
            await hub.stageConnections(connections, replacingSeparate: flags.contains("nodups") || flags.contains("dups"))
        }
        let all = ((try? await hub.bundle())?.modules ?? [])
        if flags.contains("none") { await hub.stageBundle(ticked: []) }
        if flags.contains("new"), let first = all.last(where: { $0.id == "weather" }) ?? all.last {
            await hub.stageBundle(ticked: all.filter { $0.selected && $0.id != first.id }.map(\.id), new: [first.id])
        }
    }

    /// `-fakeBreak`: after a while the hub (or the network) goes, and later comes back.
    @MainActor private static func breakLater(_ hub: FakeHub, _ model: AppModel) {
        guard let kind = arg("fakeBreak") else { return }
        Task {
            try? await Task.sleep(for: .seconds(Double(arg("fakeBreakAfter") ?? "") ?? 4))
            var c = FakeHub.Conditions(appConnect: arg("fakeConnect") == "YES", tabPins: tabPins, confirm: hubConfirms,
                                   selfDelete: arg("fakeSelfDelete") != "off",
                                   selfDeleteRefusal: arg("fakeSelfDeleteRace") == "YES" ? .lastOwner : nil)
            c.screenFrames = arg("fakeFrames") != "off"
            if kind == "offline" { c.offline = true } else { c.unreachable = true }
            await hub.setConditions(c)
            if kind == "offline" { model.env.network.set(online: false) }
            await model.active?.refreshBadges()
            guard let heal = arg("fakeHealAfter").flatMap(Double.init) else { return }
            try? await Task.sleep(for: .seconds(heal))
            await hub.setConditions(FakeHub.Conditions(appConnect: arg("fakeConnect") == "YES", tabPins: tabPins, confirm: hubConfirms,
                                                       screenFrames: arg("fakeFrames") != "off"))
            model.env.network.set(online: true)
        }
    }

    /// `-fakeLongForms`: six more text fields on the school module's setup and "Portal login" form.
    @MainActor private static func addLongForms(_ hub: FakeHub) async {
        for n in 1...6 {
            let label = LocalizedText(["en": "Extra \(n)"])
            await hub.addSetupField(ManifestSetupField(key: "extra\(n)", label: label, type: .text), module: "school")
            await hub.addFormField(FormField(key: "extra\(n)", label: label, type: .text), module: "school",
                                   form: "portal_login")
        }
    }

    /// `-fakeSavedLogins vault`: "Save a login" as a password vault's "Add a login": the login sealed to the device
    /// with the `username` hint, and a hint field after the short name (both with help lines).
    @MainActor private static func addVaultLogin(_ hub: FakeHub) async {
        for form in ["add", "edit"] { await addVaultLogin(hub, form: form) }
    }

    @MainActor private static func addVaultLogin(_ hub: FakeHub, form: String) async {
        await hub.addFormField(FormField(key: "login", label: LocalizedText(["en": "Username", "ru": "Имя пользователя"]),
                                         type: .sealed, required: form == "add", autocomplete: "username",
                                         seal: FieldRule.deviceSeal),
                               module: "school", form: form)
        await hub.addFormField(FormField(key: "password", label: LocalizedText(["en": "Password", "ru": "Пароль"]),
                                         type: .sealed, required: form == "add", autocomplete: "current-password",
                                         seal: FieldRule.deviceSeal),
                               module: "school", form: form)
        await hub.addFormField(FormField(key: "site", label: LocalizedText(["en": "Site", "ru": "Сайт"]), type: .text,
                                         required: true, autocomplete: "url"),
                               module: "school", form: form)
        await hub.addFormField(FormField(key: "alias", label: LocalizedText(["en": "Short name", "ru": "Короткое имя"]),
                                         type: .text,
                                         help: LocalizedText(["en": "What assistants call this login. Empty: the site's name.",
                                                              "ru": "Так ассистенты называют этот логин. Если пусто — имя сайта."])),
                               module: "school", form: form)
        await hub.addFormField(FormField(key: "hint", label: LocalizedText(["en": "Hint", "ru": "Подсказка"]), type: .text,
                                         help: LocalizedText(["en": "Only you see it when approving, e.g. \"work\".",
                                                              "ru": "Видна только вам при подтверждении, например «рабочий»."])),
                               module: "school", form: form)
    }

    /// `-fakeSealedLogin`: the "Portal login" form's login becomes a sealed field with the `username` hint, and an alias
    /// text field follows the password.
    @MainActor private static func addSealedLogin(_ hub: FakeHub) async {
        await hub.addFormField(FormField(key: "login", label: LocalizedText(["en": "Login"]), type: .sealed,
                                         required: true, autocomplete: "username"),
                               module: "school", form: "portal_login")
        await hub.addFormField(FormField(key: "alias", label: LocalizedText(["en": "Name"]), type: .text),
                               module: "school", form: "portal_login")
    }

    @MainActor private static func setState(_ hub: FakeHub) async {
        var c = FakeHub.Conditions(appConnect: arg("fakeConnect") == "YES", tabPins: tabPins, confirm: hubConfirms,
                                   selfDelete: arg("fakeSelfDelete") != "off",
                                   selfDeleteRefusal: arg("fakeSelfDeleteRace") == "YES" ? .lastOwner : nil)
        c.screenFrames = arg("fakeFrames") != "off"
        switch arg("fakeState") {
        case "offline": c.offline = true
        case "unreachable": c.unreachable = true
        case "hub-too-old": c.discovery = .missing
        case "app-too-old": c.discovery = .apiLevel(2)
        case "not-allowed": c.discovery = .nativeSessionsOff
        case "no-access": c.noAccess = true
        default: break
        }
        await hub.setConditions(c)
    }

    /// Makes a link of the kind named on the fake hub (as its owner), signs the hub out and opens the link.
    @MainActor private static func openLink(_ kind: String, on hub: FakeHub, model: AppModel) async {
        var url: String?
        switch kind {
        case "invite": url = try? await hub.createInvite(InviteRequest(name: "Carlos")).url
        case "owner": url = try? await hub.createAdminAccount(name: "Rivera", ownerName: "Dana").invite.url
        case "device": url = try? await hub.createDeviceLink().url
        case "recovery": url = try? await hub.createMemberRecovery(personID: "per_bob").url
        case "dead": url = "\(hub.origin.string)/join#t=\(String(repeating: "A", count: 43))"
        default: break
        }
        await hub.forgetSession()
        await setState(hub)
        await film(hub)
        if kind.hasPrefix("paste") {
            let hint = kind.split(separator: "-").dropFirst().first.flatMap { HubLink.Kind(rawValue: String($0)) }
            model.open(.open(hub: hub.origin, kind: hint), pastedChangeCount: nil)
            return
        }
        guard let url, let link = try? HubLink(parsing: url, appScheme: model.env.appScheme) else { return }
        model.open(link, pastedChangeCount: nil)
        guard let step = arg("fakeStep").flatMap(stepNamed) else { return }
        for _ in 0..<100 {
            if let flow = model.currentOnboarding?.steps.compactMap(\.linkFlow).last, flow.phase == .redeem {
                await flow.debugShow(step)
                return
            }
            try? await Task.sleep(for: .milliseconds(50))
        }
    }

    private static func stepNamed(_ name: String) -> LinkFlow.Step? {
        switch name {
        case "name": .name
        case "family": .family
        case "passkey": .passkey
        case "done": .done
        default: nil
        }
    }
    #endif
}
