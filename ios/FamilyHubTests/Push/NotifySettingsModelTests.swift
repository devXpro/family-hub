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

    @Test func anIPhoneOnlyHubShowsTheCardsAsBefore() async throws {
        let p = try await Self.page()
        let devices = p.model.devices
        #expect(devices.map(\.platform) == [.ios, .ios])
        // This iPhone: ring, a test call and a test notification; the old iPhone: ring only.
        #expect(devices.map { p.model.showsRing($0) } == [true, true])
        #expect(devices.map { p.model.testKinds($0) } == [[.call, .alert], []])
        #expect(devices.map { NotifySettingsModel.symbol($0.platform) } == ["iphone", "iphone"])
    }

    @Test func anAndroidPhoneAndAnUnknownDeviceAreListedTestedAndRemovable() async throws {
        let p = try await Self.page()
        let android = await p.hub.addOtherAppDevice(platform: .android, name: "Android phone", alerts: true)
        let future = await p.hub.addOtherAppDevice(platform: .other("harmonyos"), name: "Future phone", alerts: false)
        await p.model.load()
        #expect(p.model.hub.data.failure(.notify) == nil)
        let devices = p.model.devices
        #expect(devices.count == 4)
        #expect(p.model.isThisDevice(devices[0]), "this iPhone stays first")
        let a = try #require(devices.first { $0.id == android })
        let f = try #require(devices.first { $0.id == future })
        #expect(a.name == "Android phone" && f.name == "Future phone")
        #expect(NotifySettingsModel.symbol(a.platform) == "smartphone")
        #expect(NotifySettingsModel.symbol(f.platform) == "smartphone")
        // As on the web: with its push token it rings and takes both tests; without one, neither.
        #expect(p.model.showsRing(a) && p.model.testKinds(a) == [.call, .alert])
        #expect(!p.model.showsRing(f) && p.model.testKinds(f).isEmpty)
        // The iPhones' cards are as they were.
        #expect(p.model.testKinds(devices[0]) == [.call, .alert])
        #expect(!p.model.offersThisPhone)

        try await p.model.test(.alert, on: a)
        let push = try #require(await p.hub.sentPushes().last)
        #expect(push.device == android && push.payload.kind == .test && push.type == .alert)

        await p.model.setRing(a, false)
        #expect(p.model.devices.first { $0.id == android }?.ring == false)

        let mine = p.model.thisDeviceID
        try await p.model.remove(a)
        try await p.model.remove(f)
        #expect(p.model.devices.map(\.id).allSatisfy { $0 != android && $0 != future })
        #expect(try await p.hub.devices().allSatisfy { $0.id != android && $0.id != future })
        #expect(p.model.thisDeviceID == mine && mine != nil, "removing another app's device keeps this iPhone")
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
