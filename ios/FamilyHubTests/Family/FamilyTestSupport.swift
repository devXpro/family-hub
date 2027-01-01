import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// What the app asked the Keychain to forget.
@MainActor
final class ForgottenKeys {
    private(set) var origins: [HubOrigin] = []

    func record(_ origin: HubOrigin) { origins.append(origin) }
}

/// A presenter that keeps the recovery notice's connections and lets a test press «Отключить все».
@MainActor
final class NoticePresenter: Presenter {
    private(set) var shown: [String] = []
    private(set) var connections: [NoticeConnection] = []
    private(set) var disconnectAll: (@MainActor () async throws -> Void)?

    func alert(title: String, message: String?, button: String?) async { shown.append(title) }

    func confirm(title: String, message: String?, action: String, destructive: Bool) async -> Bool { true }

    func choose(title: String?, options: [String]) async -> Int? { nil }

    func recoveryNotice(title: String, message: String, button: String, connections: [NoticeConnection],
                        disconnectAll: @escaping @MainActor () async throws -> Void) async {
        shown.append(title)
        self.connections = connections
        self.disconnectAll = disconnectAll
    }
}

/// A model on one fake hub, with the Family tab's seams visible.
@MainActor
struct FamilyApp {
    let model: AppModel
    let hub: ActiveHub
    let fake: FakeHub
    let ceremony: FakeCeremony
    let forgotten: ForgottenKeys

    static func make(_ scenario: FakeHub.Scenario = .default, origin: HubOrigin = TestOrigins.main,
                     stepUpFresh: Bool = false, presenter: (any Presenter)? = nil,
                     seed: Bool = true) async throws -> FamilyApp {
        let fake = FakeHub(scenario: scenario, stepUpFresh: stepUpFresh, origin: origin)
        let ceremony = FakeCeremony()
        let forgotten = ForgottenKeys()
        var env = AppEnvironment.fake(hubs: [fake], suite: "familyhub.tests.\(UUID().uuidString)", ceremony: ceremony,
                                      presenter: presenter ?? RecordingPresenter())
        env.connector = TestConnector(fakes: [origin: fake], scripted: [:])
        env.forgetKeys = { origin, _ in forgotten.record(origin) }
        let model = AppModel(env: env)
        await model.seedFake(fake)
        model.restartFromSavedHubs()
        await model.start()
        let hub = try #require(model.active)
        await hub.ahead?.value
        return FamilyApp(model: model, hub: hub, fake: fake, ceremony: ceremony, forgotten: forgotten)
    }
}
