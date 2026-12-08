import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// `ActiveHub.call`: the one helper A2–A4 call the hub through.
@Suite("Step-up and re-sign-in helper")
@MainActor
struct StepUpHelperTests {
    let fake = FakeHub(stepUpFresh: true, origin: TestOrigins.builtIn)

    private func ready(scripted: ScriptedHub? = nil) async throws -> (TestApp, ActiveHub) {
        let app = await TestApp.make([fake], scripted: scripted.map { [$0] } ?? [])
        let hub = try #require(app.model.active)
        #expect(hub.state == .ready)
        return (app, hub)
    }

    @Test func aStepUpRunsTheCeremonyAndRepeatsOnce() async throws {
        let (app, hub) = try await ready()
        await fake.expireStepUp()
        let link = try await hub.call(stepUp: "connect a device") { try await $0.createDeviceLink() }
        #expect(link.url.hasPrefix("https://hub.example.org/join#t="))
        #expect(app.ceremony.count == 1)
        #expect(app.ceremony.reasons.first?.contains("connect a device") == true)
    }

    @Test func noStepUpNeededMeansNoCeremony() async throws {
        let (app, hub) = try await ready()
        _ = try await hub.call(stepUp: "connect a device") { try await $0.createDeviceLink() }
        #expect(app.ceremony.count == 0)
    }

    @Test func concurrentCallsShareOneStepUp() async throws {
        let (app, hub) = try await ready()
        await fake.expireStepUp()
        async let first = hub.call(stepUp: "connect a device") { try await $0.createDeviceLink() }
        async let second = hub.call(stepUp: "connect a device") { try await $0.createDeviceLink() }
        _ = try await (first, second)
        #expect(app.ceremony.count == 1)
    }

    @Test func aCancelledStepUpDropsTheActionSilently() async throws {
        let (app, hub) = try await ready()
        await fake.expireStepUp()
        app.ceremony.failure = .cancelled
        await #expect(throws: CancellationError.self) {
            _ = try await hub.call(stepUp: "connect a device") { try await $0.createDeviceLink() }
        }
        #expect(app.presenter.shown.isEmpty)
        #expect(try await fake.deviceLinks().isEmpty)
    }

    @Test(arguments: [(PasskeyError.userVerificationFailed, String(localized: L.stepUpFailed)),
                      (PasskeyError.noKeyForThisServer, String(localized: L.noKey))])
    func aFailedStepUpSaysSoAndDropsTheAction(error: PasskeyError, words: String) async throws {
        let (app, hub) = try await ready()
        await fake.expireStepUp()
        app.ceremony.failure = error
        await #expect(throws: CancellationError.self) {
            _ = try await hub.call(stepUp: "connect a device") { try await $0.createDeviceLink() }
        }
        #expect(app.presenter.shown == [String(localized: L.errorTitle)])
        #expect(app.presenter.messages == [words])
    }

    @Test func aSecondStepUpRequiredGoesToTheCaller() async throws {
        let scripted = ScriptedHub(fake)
        let (app, hub) = try await ready(scripted: scripted)
        await scripted.fail("createDeviceLink", with: HubError(code: .stepUpRequired, status: 403), times: 2)
        await #expect(throws: HubError(code: .stepUpRequired, status: 403)) {
            _ = try await hub.call(stepUp: "connect a device") { try await $0.createDeviceLink() }
        }
        #expect(app.ceremony.count == 1)
        #expect(await scripted.count("createDeviceLink") == 2)
    }

    @Test func anEndedSessionSignsInAgainWithOnePromptAndRepeats() async throws {
        let (app, hub) = try await ready()
        await fake.endSession()
        let me = try await hub.call { try await $0.me() }
        #expect(me.person.name == "Алиса")
        #expect(app.ceremony.count == 1)
        #expect(hub.state == .ready)
    }

    @Test func aCancelledSignInShowsTheSignInScreen() async throws {
        let (app, hub) = try await ready()
        await fake.endSession()
        app.ceremony.failure = .cancelled
        await #expect(throws: CancellationError.self) {
            _ = try await hub.call { try await $0.account() }
        }
        #expect(hub.state == .signedOut(expired: true))
        #expect(app.model.toast?.text == String(localized: L.sessionExpired))
        #expect(app.model.hubs.count == 1, "the hub stays saved")
    }

    @Test func otherErrorsGoToTheCaller() async throws {
        let (app, hub) = try await ready()
        await #expect(throws: HubError.self) {
            try await hub.call(stepUp: "remove") { try await $0.removeMember(id: "per_nobody") }
        }
        #expect(app.ceremony.count == 0)
        let words = ErrorWords.text(for: HubError(code: .notFound, status: 404))
        #expect(words == String(localized: L.error(.notFound)))
    }

    @Test func badgesFollowTheWebsRule() {
        func module(_ id: String, enabled: Bool = true, configured: Bool, healthy: Bool,
                    personal: Bool = false) -> AccountModule {
            AccountModule(id: id, name: id, description: "", enabled: enabled, configured: configured,
                          healthy: healthy, mcpURL: "https://hub.example.org/\(id)/mcp",
                          setupScope: personal ? .person : .account)
        }
        let modules = [
            module("ok", configured: true, healthy: true),
            module("unconfigured", configured: false, healthy: true),
            module("down", configured: true, healthy: false),
            module("off", enabled: false, configured: false, healthy: false),
            module("personal-down", configured: false, healthy: false, personal: true),
            module("personal-ok", configured: false, healthy: true, personal: true),
        ]
        #expect(ActiveHub.Badges.services(modules, owner: true) == 3)
        #expect(ActiveHub.Badges.services(modules, owner: false) == 2)
    }

    @Test func theSuperadminsBadgesCountFailedModulesAndAlerts() async throws {
        let trouble = FakeHub(scenario: .trouble, stepUpFresh: true, origin: TestOrigins.builtIn)
        let app = await TestApp.make([trouble])
        let hub = try #require(app.model.active)
        await hub.refreshBadges()
        let modules = try await trouble.adminModules()
        let alerts = try await trouble.alerts()
        #expect(hub.badges.admin == ActiveHub.Badges.admin(modules, alerts: alerts))
        #expect(hub.badges.admin > 0)
    }
}
