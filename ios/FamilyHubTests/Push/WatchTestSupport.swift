import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// One end of a WatchConnectivity stand-in: what it sends becomes the other end's received context, delivered on a
/// later turn of the main actor, as the system's would be. A cut line keeps only the latest context and delivers it
/// when joined again.
@MainActor
final class LoopbackChannel: WatchChannel {
    weak var peer: LoopbackChannel?
    var counterpartInstalled = true
    private(set) var receivedContext: [String: Any] = [:]
    var onContext: (@MainActor ([String: Any]) -> Void)?
    var onState: (@MainActor () -> Void)?
    /// What this end sends gets through.
    var connected = true {
        didSet { if connected { flush() } }
    }
    /// Which contexts get through while connected (nil: all); the others wait like a cut line's.
    var passes: (([String: Any]) -> Bool)? {
        didSet { flush() }
    }
    private var held: [String: Any]?
    /// How many contexts this end sent.
    private(set) var sent = 0

    /// An iPhone end and a watch end, joined.
    static func pair() -> (phone: LoopbackChannel, watch: LoopbackChannel) {
        let phone = LoopbackChannel()
        let watch = LoopbackChannel()
        phone.peer = watch
        watch.peer = phone
        return (phone, watch)
    }

    func activate() {}

    func send(_ context: [String: Any]) {
        sent += 1
        if connected, passes?(context) ?? true {
            held = nil
            deliver(context)
        } else {
            held = context
        }
    }

    /// The latest context held back goes, if it may now.
    private func flush() {
        guard connected, let held, passes?(held) ?? true else { return }
        self.held = nil
        deliver(held)
    }

    /// Hands the other end a context as if this end had sent it (a stale one the system delivers late).
    func deliverToPeer(_ context: [String: Any]) {
        deliver(context)
    }

    private func deliver(_ context: [String: Any]) {
        guard let peer else { return }
        Task { @MainActor in
            peer.receivedContext = context
            peer.onContext?(context)
        }
    }
}

/// A token the tests change by hand.
@MainActor
final class TokenBox {
    var token: Data?
    init(_ token: Data? = randomToken()) { self.token = token }
}

/// The iPhone app on a fake hub, with the person's pushes allowed, and its watch: the watch's registration on its own
/// store, public API and token, joined to the iPhone by a loopback line.
@MainActor
struct WatchHarness {
    let hub: FakeHub
    let scripted: ScriptedHub
    let model: AppModel
    let phoneLine: LoopbackChannel
    let watchLine: LoopbackChannel
    let watchStore: InMemoryPushKeyStore
    let watchAPI: RecordingPublicAPI
    let watchToken: TokenBox
    /// The watch's own alert token (none unless the test gives one).
    let watchAlertToken: TokenBox
    let watch: WatchRegistration

    var bridge: WatchBridge { model.push.watch! }

    /// - Parameters:
    ///   - phonePasses: which of the iPhone's contexts reach the watch (nil: all).
    ///   - watchAlerts: the hub takes a watch's alert token (v1.9.0); false behaves like v1.8.0.
    ///   - alertToken: the watch's own alert token.
    ///   - refusesWatchAlertToken: the hub says `watch_alerts` yet refuses a watch's alert token with 400.
    static func make(decision: PushCenter.Decision = .allowed, phonePasses: (([String: Any]) -> Bool)? = nil,
                     watchAlerts: Bool = true, alertToken: Data? = nil,
                     refusesWatchAlertToken: Bool = false) async -> WatchHarness {
        let hub = PushFlowTests.hub(watchAlerts: watchAlerts)
        if refusesWatchAlertToken {
            var conditions = await hub.conditions
            conditions.refusesWatchAlertToken = true
            await hub.setConditions(conditions)
        }
        let scripted = ScriptedHub(hub)
        let (phoneLine, watchLine) = LoopbackChannel.pair()
        phoneLine.passes = phonePasses
        var env = AppEnvironment.fake(hubs: [hub], suite: "familyhub.tests.\(UUID().uuidString)",
                                      presenter: RecordingPresenter(), pushSystem: FakePushSystem())
        env.connector = TestConnector(fakes: [hub.origin: hub], scripted: [hub.origin: scripted])
        env.push.defaults.set(decision.rawValue, forKey: PushCenter.decisionKey)
        env.push.retryDelays = [.milliseconds(10), .milliseconds(10), .milliseconds(10)]
        env.push.watchChannel = phoneLine
        let watchStore = InMemoryPushKeyStore()
        let watchAPI = RecordingPublicAPI(hubs: [hub])
        let watchToken = TokenBox()
        let watchAlertToken = TokenBox(alertToken)
        let watch = WatchRegistration(store: watchStore, publicAPI: watchAPI, channel: watchLine,
                                      environment: .sandbox, token: { watchToken.token },
                                      alertToken: { watchAlertToken.token },
                                      retryDelays: [.milliseconds(10), .milliseconds(10), .milliseconds(10)],
                                      defaults: UserDefaults(suiteName: "familyhub.tests.watch.\(UUID().uuidString)")!)
        watch.start()
        let model = AppModel(env: env)
        await model.seedFake(hub)
        model.restartFromSavedHubs()
        await model.start()
        await model.push.registrar.idle()
        return WatchHarness(hub: hub, scripted: scripted, model: model, phoneLine: phoneLine, watchLine: watchLine,
                            watchStore: watchStore, watchAPI: watchAPI, watchToken: watchToken,
                            watchAlertToken: watchAlertToken, watch: watch)
    }

    /// The watch's one entry, if any.
    var watchEntry: PushDeviceEntry? { try? watchStore.allEntries().first }

    /// The watch devices the hub has for its viewer.
    func hubWatches() async throws -> [PushDevice] {
        try await hub.devices().filter { $0.platform == .watchos }
    }

    /// Waits until the watch's entry is registered (has the secret the iPhone handed back).
    func registered() async -> Bool {
        await eventually { watchEntry?.isRegistered == true && watch.hubs.first?.state == .on }
    }

    /// Waits until both sides are quiet.
    func settle() async {
        try? await Task.sleep(for: .milliseconds(100))
        await model.push.registrar.idle()
        await watch.registrar.idle()
        try? await Task.sleep(for: .milliseconds(50))
    }
}

extension WatchHarness {
    /// The iPhone's registration at its next launch: a new registrar on the same entries and memory, with the same watch
    /// (what `PushCenter` makes at launch).
    func nextLaunch() -> PushRegistrar {
        let parts = model.push.parts
        let system = parts.system
        let registrar = PushRegistrar(store: parts.store, publicAPI: parts.publicAPI, environment: parts.environment,
                                      tokens: { (system.voipToken, system.alertToken) },
                                      retryDelays: parts.retryDelays, defaults: parts.defaults)
        registrar.watch = bridge
        return registrar
    }

    /// The person's target on the hub, as a discovery saying `watchAlerts` makes it (`PushCenter.target`).
    func target(watchAlerts: Bool) throws -> PushRegistrar.Target {
        let person = try #require(model.active?.me?.person.id)
        return .init(origin: hub.origin, personID: person, api: scripted, watchAlerts: watchAlerts)
    }

    /// Changes the hub's switches.
    func setHub(_ change: (inout FakeHub.Conditions) -> Void) async {
        var conditions = await hub.conditions
        change(&conditions)
        await hub.setConditions(conditions)
    }

    /// Whether the hub still knows a device: its own update (no change) is taken.
    func hubKnows(_ entry: PushDeviceEntry) async -> Bool {
        (try? await hub.updateTokens(entry, voipToken: nil, alertToken: nil)) != nil
    }
}
