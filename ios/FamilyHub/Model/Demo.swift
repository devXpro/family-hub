import Foundation
import HubKit
import SwiftUI

// The demo: «Try the demo» on the welcome screen runs the whole app on a FakeHub with a made-up family
// (`FakeHub.Scenario.demo`, written in English and shown in the app's language), in Release too, so anyone without a
// hub (and App Review) can see every feature.
//
// It is a second `AppModel` on an environment that lives in memory (`AppEnvironment.demo`), and the app's own model only
// holds it (`AppModel.demo`): `AppRoot` draws the demo's model in place of the app's screens, so nothing the demo does
// can reach the real saved hubs, their sessions, their keys or their snapshots, because it holds none of them. Leaving
// drops the model, and the demo's defaults suite is emptied.
//
// Nothing leaves the device: the connector is FakeHub, the push system, the call system and the public notify API are
// fakes, the ceremonies answer at once with no key (so no Keychain key, no App Attest, no Face ID), there are no
// snapshots, the network monitor is the manual one, and every link and every assistant is explained instead of opened
// (`explainDemo`, `DemoRoot`). The few places a demo cannot do what the real app does (connecting ChatGPT or Claude, a
// test notification or call, adding a hub) say so in one sentence.

extension AppEnvironment {
    /// The demo's own defaults suite: the saved hub and the pushes' notes of the demo, emptied when the demo starts and
    /// ends. Never the app's standard defaults.
    static let demoSuite = "familyhub.demo"

    /// The environment of the demo on `hub` (a `FakeHub` of the demo scenario): everything in memory.
    static func demo(hub: FakeHub) -> AppEnvironment {
        // A suite name that is neither the bundle id nor the global domain always opens.
        let defaults = UserDefaults(suiteName: demoSuite)!
        defaults.removePersistentDomain(forName: demoSuite)
        // «Allow» was answered: the permission screen never shows in the demo.
        defaults.set(PushCenter.Decision.allowed.rawValue, forKey: PushCenter.decisionKey)
        let saved = SavedHubs(defaults: defaults)
        saved.save(SavedHub(origin: hub.origin, name: FakeHub.demoViewer.family, personID: FakeHub.demoViewer.id,
                            personName: FakeHub.demoViewer.name, lastUsedAt: Date()))
        return AppEnvironment(
            identity: ClientIdentity(version: "0.0.0", model: "iPhone", systemVersion: "26.0"),
            savedHubs: saved,
            connector: FakeConnector(hubs: [hub.origin: hub]),
            ceremony: { _, _, _ in FakeCeremony() },
            webSheet: FakeWebSheet(hubs: [hub]),
            attester: FakeAppAttester(),
            knownHubs: { [] },
            pasteboard: FakePasteboard(),
            presenter: UIKitPresenter(),
            biometry: .current,
            push: PushParts(system: FakePushSystem(permission: .allowed), store: InMemoryPushKeyStore(),
                            publicAPI: FakePublicAPI(hubs: [hub]), speaker: FakeSpeaker(), environment: .sandbox,
                            defaults: defaults, openURL: { _ in }),
            snapshots: nil)
    }
}

extension AppModel {
    /// «Try the demo»: makes the demo's model on a new fake hub and shows it in place of this model's screens.
    /// `confirms` (DEBUG screenshots only, `DebugLaunch.stageDemo`): the demo's hub takes device keys and sends
    /// confirmations, so its forms sealed to the iPhone and its pairing run. Returns the demo's hub.
    @discardableResult
    func enterDemo(confirms: Bool = false) async -> FakeHub? {
        guard demo == nil, !isDemo, !startsDemo else { return nil }
        startsDemo = true
        defer { startsDemo = false }
        // The demo's family speaks the app's language: its English words are the keys of DemoContent.xcstrings (a word
        // that has no translation stays English), its dates are written in the app's language. Set before the hub is
        // made, which builds the demo's data.
        FakeHub.demoTranslate = { Bundle.main.localizedString(forKey: $0, value: $0, table: "DemoContent") }
        FakeHub.demoLocale = Locale(identifier: Bundle.main.preferredLocalizations.first ?? "en")
        var origin = FakeHub.demoOrigin
        #if DEBUG
        // `-demoOrigin https://...`: a longer address for the wrapping checks (screenshots only).
        if let long = UserDefaults.standard.string(forKey: "demoOrigin").flatMap(HubOrigin.init) { origin = long }
        #endif
        let hub = FakeHub(scenario: .demo, conditions: FakeHub.Conditions(confirm: confirms), stepUpFresh: true,
                          origin: origin)
        var env = AppEnvironment.demo(hub: hub)
        #if DEBUG
        await DebugLaunch.film(hub)
        // Software keys behind a Face ID that always says yes, as the fake launch's: nothing in the Keychain.
        if confirms {
            env.push.keyring = DeviceKeyring(store: InMemoryDeviceKeyStore(),
                                             provider: SoftwareDeviceKeyProvider(verifier: ApprovingVerifier()))
        }
        #endif
        let model = AppModel(env: env)
        model.leavesDemo = { [weak self] in self?.leaveDemo() }
        // The welcome stays, its button spinning, until the demo's first screen can be drawn.
        await model.start()
        demo = model
        return hub
    }

    /// «Leave the demo»: the demo's model goes with everything it held, and the welcome shows again.
    func leaveDemo() {
        guard let model = demo else { return }
        model.active?.retire()
        model.leavesDemo = nil
        demo = nil
        UserDefaults(suiteName: AppEnvironment.demoSuite)?.removePersistentDomain(forName: AppEnvironment.demoSuite)
    }

    /// One short sentence for what the demo cannot do, in the capsule.
    func explainDemo(_ text: LocalizedStringResource) {
        showToast(text, symbol: "info.circle.fill", haptic: nil, seconds: 4)
    }
}
