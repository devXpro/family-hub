import HubKit
import SwiftUI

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
/// - `-fakeKnown YES`: O1 lists the fake hub under «Ваши хабы» (this iPhone holds its key).
/// - `-fakeAddress <text>` with `-screen address`: O1a's field holds the text; `-fakeAddressGo YES` presses «Продолжить».
/// - `-screen scan|address|signin|family|hub|admin`: opens the scanner, O1a, O7 of the fake hub, a tab, or S1.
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

    /// The fake hubs of this launch, made once.
    @MainActor private static var hubs: [FakeHub] = []

    /// The model on fake hubs, or nil without `-fakeHub`.
    @MainActor static func makeModel() -> AppModel? {
        guard let name = arg("fakeHub") else { return nil }
        let scenario = FakeHub.Scenario(rawValue: name) ?? .default
        let origin = arg("fakeOrigin").flatMap(HubOrigin.init) ?? HubOrigin("https://hub.example.org")
        guard let origin else { return nil }
        let latency = Duration.seconds(Double(arg("fakeLatency") ?? "") ?? 0)
        hubs = [FakeHub(scenario: scenario, stepUpFresh: true, origin: origin, latency: latency)]
        if arg("fakeSecondHub") == "YES", let second = secondOrigin {
            hubs.append(FakeHub(scenario: .member, origin: second))
        }
        let env = AppEnvironment.fake(hubs: hubs, knownHubs: arg("fakeKnown") == "YES" ? [origin] : [])
        return AppModel(env: env)
    }

    /// Seeds the saved hubs, sets the states, opens the link and the screen the arguments name.
    @MainActor static func stage(_ model: AppModel) async {
        guard let hub = hubs.first else { return }
        let link = arg("fakeLink")
        if let link {
            await openLink(link, on: hub, model: model)
        } else {
            for (i, fake) in hubs.enumerated().reversed() {
                await model.seedFake(fake, at: Date(timeIntervalSinceNow: -Double(i) * 60))
            }
            if arg("fakeSaved") == "signed-out" { await hub.forgetSession() }
            if arg("fakeSaved") == "signed-out-second", hubs.count > 1 { await hubs[1].forgetSession() }
            await setState(hub)
            model.restartFromSavedHubs()
            await model.start()
        }
        breakLater(hub, model)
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
    }

    /// `-fakeBreak`: after a while the hub (or the network) goes, and later comes back.
    @MainActor private static func breakLater(_ hub: FakeHub, _ model: AppModel) {
        guard let kind = arg("fakeBreak") else { return }
        Task {
            try? await Task.sleep(for: .seconds(Double(arg("fakeBreakAfter") ?? "") ?? 4))
            var c = FakeHub.Conditions(appConnect: arg("fakeConnect") == "YES")
            if kind == "offline" { c.offline = true } else { c.unreachable = true }
            await hub.setConditions(c)
            if kind == "offline" { model.env.network.set(online: false) }
            await model.active?.refreshBadges()
            guard let heal = arg("fakeHealAfter").flatMap(Double.init) else { return }
            try? await Task.sleep(for: .seconds(heal))
            await hub.setConditions(FakeHub.Conditions(appConnect: arg("fakeConnect") == "YES"))
            model.env.network.set(online: true)
        }
    }

    @MainActor private static func setState(_ hub: FakeHub) async {
        var c = FakeHub.Conditions(appConnect: arg("fakeConnect") == "YES")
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
