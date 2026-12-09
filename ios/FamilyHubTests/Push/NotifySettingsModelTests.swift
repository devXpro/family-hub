import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// Семья → «Уведомления и звонки» (NotifySettingsModel on FakeHub): the services' switches, the devices, the tests,
/// and this iPhone removed and turned on again.
@MainActor
@Suite("Notifications page")
struct NotifySettingsModelTests {
    @MainActor
    struct Page {
        let app: PushFlowTests.PushApp
        let hub: FakeHub
        let model: NotifySettingsModel
    }

    /// The page of the active hub, after the person allowed pushes (or said «Не сейчас»).
    static func page(allowed: Bool = true, scripted: ScriptedHub? = nil) async throws -> Page {
        let hub = scripted?.base ?? PushFlowTests.hub()
        let system = FakePushSystem()
        var env = AppEnvironment.fake(hubs: [hub], suite: "familyhub.tests.\(UUID().uuidString)",
                                      presenter: RecordingPresenter(), pushSystem: system)
        env.connector = TestConnector(fakes: [hub.origin: hub],
                                      scripted: scripted.map { [hub.origin: $0] } ?? [:])
        env.push.defaults.set((allowed ? PushCenter.Decision.allowed : .notNow).rawValue,
                              forKey: PushCenter.decisionKey)
        let model = AppModel(env: env)
        await model.seedFake(hub)
        model.restartFromSavedHubs()
        await model.start()
        await model.push.registrar.idle()
        let active = try #require(model.active)
        let page = NotifySettingsModel(hub: active, push: model.push)
        await page.load()
        return Page(app: PushFlowTests.PushApp(model: model, system: system, opened: OpenedURLs()), hub: hub,
                    model: page)
    }

    @Test func theServicesAndTheDevicesLoad() async throws {
        let p = try await Self.page()
        let settings = try #require(p.model.settings)
        #expect(settings.push)
        let school = try #require(settings.modules.first { $0.id == "school" })
        #expect(school.kinds == [.alert, .call])
        #expect(settings.modules.first { $0.id == "photos" }?.alert == false) // the seed turned it off
        let devices = p.model.devices
        #expect(devices.count == 2)
        #expect(p.model.isThisDevice(devices[0]))
        #expect(!p.model.isThisDevice(devices[1]))
        #expect(!p.model.offersThisPhone)
        #expect(!p.model.systemOff)
    }

    @Test func aSwitchIsKeptOnTheHub() async throws {
        let p = try await Self.page()
        let school = try #require(p.model.settings?.modules.first { $0.id == "school" })
        await p.model.set(school, .call, on: false)
        #expect(p.model.settings?.modules.first { $0.id == "school" }?.call == false)
        let fresh = try await p.hub.notifySettings()
        #expect(fresh.modules.first { $0.id == "school" }?.call == false)
        #expect(fresh.modules.first { $0.id == "school" }?.alert == true)
        #expect(p.model.error == nil)
    }

    @Test func aRefusedSwitchFlipsBack() async throws {
        let scripted = ScriptedHub(PushFlowTests.hub())
        let p = try await Self.page(scripted: scripted)
        await scripted.fail("setNotify", with: HubError(code: .invalid, status: 400, message: "no"))
        let school = try #require(p.model.settings?.modules.first { $0.id == "school" })
        await p.model.set(school, .alert, on: false)
        #expect(p.model.settings?.modules.first { $0.id == "school" }?.alert == true)
        #expect((p.model.error as? HubError)?.code == .invalid)
    }

    @Test func ringingIsSwitchedPerDevice() async throws {
        let p = try await Self.page()
        let mine = try #require(p.model.devices.first)
        await p.model.setRing(mine, false)
        #expect(p.model.devices.first?.ring == false)
        #expect(try await p.hub.devices().first { $0.id == mine.id }?.ring == false)
    }

    @Test func removingAnotherDeviceLeavesThisOne() async throws {
        let p = try await Self.page()
        let old = try #require(p.model.devices.last)
        try await p.model.remove(old)
        #expect(p.model.devices.count == 1)
        #expect(try await p.hub.devices().map(\.id) == [try #require(p.model.thisDeviceID)])
        #expect(!p.app.model.push.isOff(p.hub.origin))
    }

    @Test func removingThisIPhoneKeepsItOffUntilTurnedOn() async throws {
        let p = try await Self.page()
        let mine = try #require(p.model.devices.first)
        try await p.model.remove(mine)
        #expect(p.app.model.push.isOff(p.hub.origin))
        #expect(try p.app.store.allEntries().isEmpty)
        #expect(p.model.offersThisPhone)
        // A new launch, or the hub's tabs showing again, do not bring it back.
        p.app.model.push.hubReady(p.model.hub)
        await p.app.model.push.registrar.idle()
        #expect(try await p.hub.devices().count == 1)
        await p.model.turnOnThisPhone()
        #expect(!p.app.model.push.isOff(p.hub.origin))
        #expect(!p.model.offersThisPhone)
        #expect(p.model.devices.count == 2)
    }

    @Test func afterNotNowThePageOffersThisIPhone() async throws {
        let p = try await Self.page(allowed: false)
        #expect(p.model.offersThisPhone)
        #expect(p.model.thisDeviceID == nil)
        await p.model.turnOnThisPhone()
        #expect(p.app.model.push.decision == .allowed)
        #expect(p.app.system.prompts == 1)
        #expect(!p.model.offersThisPhone)
    }

    @Test(arguments: [NotifyKind.call, .alert])
    func theTestsReachThisIPhone(kind: NotifyKind) async throws {
        let p = try await Self.page()
        try await p.model.test(kind)
        let push = try #require(await p.hub.sentPushes().last)
        #expect(push.device == p.model.thisDeviceID)
        #expect(push.payload.kind == .test)
        #expect(push.type == (kind == .call ? .voip : .alert))
    }

    @Test func notificationsOffInSettingsAreShown() async throws {
        let p = try await Self.page()
        p.app.system.permissionState = .denied
        await p.model.load()
        #expect(p.model.systemOff)
    }

    @Test func aHubThatSendsNoPushesSaysSo() async throws {
        let hub = FakeHub(scenario: .default, conditions: .init(pushOff: true), stepUpFresh: true)
        let app = await PushFlowTests.make([hub])
        let page = NotifySettingsModel(hub: try #require(app.model.active), push: app.model.push)
        await page.load()
        #expect(!page.hubSends)
    }
}
