import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// Pushes in the app (PushCenter with AppModel on fake hubs): the permission screen once, «Разрешить» and «Не сейчас»,
/// the registration on every saved hub, the deletes of signing out and removing, and the taps on alerts.
@MainActor
@Suite("Pushes in the app")
struct PushFlowTests {
    static let oldIphone = "seedOldIphone000000000"

    @MainActor
    struct PushApp {
        let model: AppModel
        let system: FakePushSystem
        let opened: OpenedURLs
        var store: any PushKeyStore { model.push.parts.store }
    }

    /// A model on fake hubs whose saved, signed-in people are the hubs' viewers; `decision` is what the person answered
    /// before this launch.
    static func make(_ hubs: [FakeHub], decision: PushCenter.Decision? = nil, grants: Bool = true) async -> PushApp {
        let system = FakePushSystem(grants: grants)
        let opened = OpenedURLs()
        var env = AppEnvironment.fake(hubs: hubs, suite: "familyhub.tests.\(UUID().uuidString)",
                                      presenter: RecordingPresenter(), pushSystem: system)
        env.connector = TestConnector(fakes: Dictionary(uniqueKeysWithValues: hubs.map { ($0.origin, $0) }),
                                      scripted: [:])
        env.push.openURL = { opened.open($0) }
        if let decision { env.push.defaults.set(decision.rawValue, forKey: PushCenter.decisionKey) }
        let model = AppModel(env: env)
        for (i, hub) in hubs.enumerated().reversed() {
            await model.seedFake(hub, at: Date(timeIntervalSinceNow: -Double(i) * 60))
        }
        model.restartFromSavedHubs()
        await model.start()
        await model.push.registrar.idle()
        return PushApp(model: model, system: system, opened: opened)
    }

    static func hub(_ origin: HubOrigin = TestOrigins.main, scenario: FakeHub.Scenario = .default,
                    pushOff: Bool = false, watchAlerts: Bool = true) -> FakeHub {
        FakeHub(scenario: scenario, conditions: .init(pushOff: pushOff, watchAlerts: watchAlerts), stepUpFresh: true,
                origin: origin)
    }

    /// The viewer's devices on a hub that this app registered (not the seed's old iPhone).
    static func ours(_ hub: FakeHub) async throws -> [PushDevice] {
        try await hub.devices().filter { $0.id != oldIphone }
    }

    // MARK: The screen

    @Test func theScreenShowsOnceForAHubThatSendsPushes() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub])
        #expect(app.model.push.prompt == hub.origin)
        app.model.push.notNow()
        #expect(app.model.push.prompt == nil)
        #expect(app.model.push.decision == .notNow)
        #expect(app.model.env.push.defaults.string(forKey: PushCenter.decisionKey) == "notNow")
        // Connected again: never asked again on its own, and nothing registered.
        app.model.push.hubReady(try #require(app.model.active))
        #expect(app.model.push.prompt == nil)
        #expect(app.system.started == 0)
        #expect(try await Self.ours(hub).isEmpty)
    }

    @Test func aHubThatSendsNoPushesNeverAsks() async {
        let app = await Self.make([Self.hub(pushOff: true)])
        #expect(app.model.push.prompt == nil)
        #expect(app.model.push.decision == nil)
    }

    @Test func allowingRegistersThisIPhoneOnEverySavedHub() async throws {
        let first = Self.hub()
        let second = Self.hub(TestOrigins.second, scenario: .member)
        let app = await Self.make([first, second])
        #expect(app.model.push.prompt == first.origin)
        await app.model.push.allow()
        await app.model.push.registrar.idle()
        #expect(app.model.push.prompt == nil)
        #expect(app.model.push.decision == .allowed)
        #expect(app.system.prompts == 1)
        #expect(app.system.started == 1)
        #expect(app.model.push.permission == .allowed)
        #expect(try await Self.ours(first).count == 1)
        #expect(try await Self.ours(second).count == 1)
        #expect(try app.store.allEntries().count == 2)
        #expect(try app.store.allEntries().allSatisfy(\.isRegistered))
    }

    /// CallKit does not ask: calls ring even when the system says no to notifications, so the registration goes on.
    @Test func callsAreRegisteredWhenTheSystemSaysNo() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], grants: false)
        await app.model.push.allow()
        await app.model.push.registrar.idle()
        #expect(app.model.push.permission == .denied)
        #expect(try await Self.ours(hub).first?.ring == true)
    }

    @Test func aLaunchAfterAllowRegistersWithoutAsking() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        #expect(app.model.push.prompt == nil)
        #expect(app.system.prompts == 0)
        #expect(app.system.started == 1)
        #expect(try await Self.ours(hub).count == 1)
    }

    // MARK: Signing out, removing

    @Test func signingOutDeletesThisIPhoneThere() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        #expect(try await Self.ours(hub).count == 1)
        await app.model.active?.signOut()
        #expect(try app.store.allEntries().isEmpty)
        // Without a session the hub is asked as the module would: nothing of Alice's takes an alert any more.
        #expect(await hub.notify(moduleID: "school", kind: .alert, title: "x", person: "per_alice") == .noDevices)
    }

    @Test func removingAnotherHubDeletesItsDevice() async throws {
        let first = Self.hub()
        let second = Self.hub(TestOrigins.second, scenario: .member)
        let app = await Self.make([first, second], decision: .allowed)
        let saved = try #require(app.model.hubs.first { $0.origin == second.origin })
        #expect(try await Self.ours(second).count == 1)
        await app.model.remove(saved)
        #expect(try app.store.allEntries().map(\.origin) == [first.origin])
        #expect(await second.notify(moduleID: "school", kind: .call, title: "x", person: saved.personID) == .noDevices)
    }

    // MARK: Taps

    /// An alert the hub sealed for this iPhone's entry on `hub`, as its `userInfo` arrives (`r`, `s`, and `aps`).
    static func alert(_ app: PushApp, on hub: FakeHub, id: String = "ntf_\(UUID().uuidString.prefix(8))",
                      module: String? = "school", url: String? = nil,
                      kind: PushPayload.Kind = .alert) throws -> [AnyHashable: Any] {
        let entry = try #require(try app.store.allEntries().first { $0.origin == hub.origin && $0.platform == .ios })
        let payload = PushPayload(hub: hub.origin.string, kind: kind, id: id, module: module,
                                  moduleName: module.map { "The \($0)" }, title: kind == .test ? nil : "Hello",
                                  url: url)
        let sealed = try PushSeal.seal(payload, key: entry.sealKey, bundle: PushConfig.appBundle,
                                       device: entry.deviceID)
        return ["aps": ["alert": ["title-loc-key": "PUSH_TITLE"]], "r": entry.deviceID, "s": sealed]
    }

    /// Only the module's own public sub-path on its hub opens at once (R9, SR3-hub I5).
    @Test func aTapWithALinkUnderItsModulesPublicPathOpensIt() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        let link = "\(hub.origin.string)/api/school/public/f/T0k3n/report.pdf"
        await app.model.push.openNotification(try Self.alert(app, on: hub, url: link))
        #expect(app.opened.urls == [URL(string: link)!])
        #expect(app.model.push.linking == nil)
        #expect(app.model.opensService == nil)
    }

    /// Any other path of the hub's own origin, another module's public path, or an alert without a module asks first.
    @Test func aTapWithAnotherLinkOfItsHubAsksFirst() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        for (module, path) in [("school", "/s/school"), ("school", "/api/photos/public/f/x"),
                               ("school", "/api/school/public/../../api/me"), (nil, "/api/school/public/f/x")] as [(String?, String)] {
            let link = "\(hub.origin.string)\(path)"
            await app.model.push.openNotification(try Self.alert(app, on: hub, module: module, url: link))
            #expect(app.opened.urls.isEmpty, "\(path) opens only after the person saw its host")
            #expect(app.model.push.linking?.url == URL(string: link)!)
            app.model.push.linking = nil
        }
    }

    /// A link outside the hub opens only after the person saw its host (as a tab's links).
    @Test func aTapWithALinkElsewhereAsksFirst() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        await app.model.push.openNotification(try Self.alert(app, on: hub, url: "https://School.Example.com/a"))
        #expect(app.opened.urls.isEmpty)
        let link = try #require(app.model.push.linking)
        #expect(link.host == "school.example.com")
        app.model.push.open(link)
        #expect(app.opened.urls == [URL(string: "https://School.Example.com/a")!])
        #expect(app.model.push.linking == nil)
    }

    /// The host is shown in ASCII: a look-alike name as its punycode, never as the letters it imitates.
    @Test func aLinksHostShowsAsPunycode() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        await app.model.push.openNotification(try Self.alert(app, on: hub, url: "https://ex\u{0430}mple.com/login"))
        let host = try #require(app.model.push.linking?.host)
        #expect(host.hasPrefix("xn--") && host.utf8.allSatisfy { $0 < 0x80 })
        #expect(app.opened.urls.isEmpty)
    }

    @Test func aTapWithoutALinkOpensTheModule() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        app.model.tab = .family
        // The photo album has no tab of its own: its card in Сервисы (`openModule`).
        await app.model.push.openNotification(try Self.alert(app, on: hub, module: "photos"))
        #expect(app.model.tab == .services)
        #expect(app.model.opensService == "photos")
        #expect(app.opened.urls.isEmpty)
    }

    @Test func aTapOfAnotherHubSwitchesToIt() async throws {
        let first = Self.hub()
        let second = Self.hub(TestOrigins.second, scenario: .member)
        let app = await Self.make([first, second], decision: .allowed)
        #expect(app.model.active?.origin == first.origin)
        await app.model.push.openNotification(try Self.alert(app, on: second, module: "photos"))
        #expect(app.model.active?.origin == second.origin)
        #expect(app.model.opensService == "photos")
    }

    @Test func aTestAlertJustOpensTheApp() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        await app.model.push.openNotification(try Self.alert(app, on: hub, module: nil, url: "https://example.com/",
                                                             kind: .test))
        #expect(app.model.opensService == nil)
        #expect(app.opened.urls.isEmpty && app.model.push.linking == nil)
    }

    /// The extension could not open it (the Keychain was locked): the app opens it itself on the tap.
    @Test func aTapOnAnUnopenedAlertIsOpenedInTheApp() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        _ = await hub.notify(moduleID: "school", kind: .alert, title: "New grade")
        let entry = try #require(try app.store.allEntries().first)
        let push = try #require(await hub.takePushes().first { $0.device == entry.deviceID })
        await app.model.push.openNotification(push.dictionary)
        // The school module has a tab: `openModule` selects it once the tabs are known, else its card.
        #expect(app.model.tab == .module("school") || app.model.opensService == "school")
    }

    /// Keys a sender put next to `r`/`s` are never trusted: without `r`/`s` the tap just opens the app.
    @Test func aTopLevelLinkWithoutASealedPayloadIsIgnored() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        app.model.tab = .family
        await app.model.push.openNotification(["hub": hub.origin.string, "module": "photos", "kind": "alert",
                                               "url": "https://evil.example.com/login"])
        #expect(app.opened.urls.isEmpty && app.model.push.linking == nil)
        #expect(app.model.opensService == nil)
        #expect(app.model.tab == .family)
    }

    /// `r`/`s` that do not open (another key, a changed byte) leave the tap nothing: the top-level keys are ignored.
    @Test func aPushWhoseSealDoesNotOpenIsIgnored() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        app.model.tab = .family
        var info = try Self.alert(app, on: hub, module: "photos")
        let sealed = try #require(info["s"] as? String)
        info["s"] = String(sealed.reversed())
        info["url"] = "https://evil.example.com/login"
        info["module"] = "photos"
        info["hub"] = hub.origin.string
        await app.model.push.openNotification(info)
        #expect(app.opened.urls.isEmpty && app.model.push.linking == nil)
        #expect(app.model.opensService == nil)
        #expect(app.model.tab == .family)
    }

    /// A sealed payload with keys added beside it: only the sealed ones count.
    @Test func keysBesideTheSealedPayloadAreIgnored() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        var info = try Self.alert(app, on: hub, module: "photos")
        info["url"] = "https://evil.example.com/login"
        info["module"] = "school"
        await app.model.push.openNotification(info)
        #expect(app.opened.urls.isEmpty && app.model.push.linking == nil)
        #expect(app.model.opensService == "photos")
    }

    /// The same notification tapped twice (a duplicate in the list): acted on once.
    @Test func aTapIsActedOnOnce() async throws {
        let hub = Self.hub()
        let app = await Self.make([hub], decision: .allowed)
        let info = try Self.alert(app, on: hub, id: "ntf_once", url: "\(hub.origin.string)/api/school/public/f/a.pdf")
        await app.model.push.openNotification(info)
        await app.model.push.openNotification(info)
        #expect(app.opened.urls.count == 1)
        // Another notification still acts.
        await app.model.push.openNotification(try Self.alert(app, on: hub, id: "ntf_other",
                                                             url: "\(hub.origin.string)/api/school/public/f/b.pdf"))
        #expect(app.opened.urls.count == 2)
    }

    @Test func openModuleOpensTheServiceCard() async {
        let app = await Self.make([Self.hub()])
        app.model.tab = .family
        app.model.openModule("photos")
        #expect(app.model.tab == .services)
        #expect(app.model.opensService == "photos")
    }
}
