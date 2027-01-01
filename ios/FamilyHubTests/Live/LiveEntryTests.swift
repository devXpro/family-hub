import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The ways into the screen viewer: `openLive` (the tab's `live` action and `TabActionResult.live` call it), and a
/// tapped push with `live`, also from a cold start; a hub without the viewer opens the module's tab.
@MainActor
@Suite("Screen viewer: the entries")
struct LiveEntryTests {
    static let session = "l-0123456789abcdef"

    static func hub(_ origin: HubOrigin = TestOrigins.main, live: Bool = true) async -> FakeHub {
        let hub = FakeHub(scenario: .default, conditions: .init(live: live), stepUpFresh: true, origin: origin)
        await hub.installLiveModule()
        return hub
    }

    /// A live alert sealed for this iPhone's entry on `hub`, as its `userInfo` arrives.
    static func liveAlert(_ app: PushFlowTests.PushApp, on hub: FakeHub, live: String = session,
                          url: String? = nil) throws -> [AnyHashable: Any] {
        let entry = try #require(try app.store.allEntries().first { $0.origin == hub.origin && $0.platform == .ios })
        let payload = PushPayload(hub: hub.origin.string, kind: .alert, id: "ntf_\(UUID().uuidString.prefix(8))",
                                  module: "browser", moduleName: "Браузер", title: "Браузер ждёт вас",
                                  body: "Ваш ассистент говорит: «Решите капчу на shop.example.net и нажмите „Готово“»",
                                  url: url, live: live, urgent: true)
        let sealed = try PushSeal.seal(payload, key: entry.sealKey, bundle: PushConfig.appBundle,
                                       device: entry.deviceID)
        return ["aps": ["alert": ["title-loc-key": "PUSH_TITLE"]], "r": entry.deviceID, "s": sealed]
    }

    // MARK: openLive

    @Test func aHubWithTheViewerOpensIt() async throws {
        let hub = await Self.hub()
        let app = await TestApp.make([hub])
        await app.model.openLive(module: "browser", session: Self.session, moduleName: "Браузер")
        let target = try #require(app.model.live).target
        #expect(target.origin == hub.origin && target.module == "browser" && target.session == Self.session)
        #expect(target.moduleName == "Браузер")
    }

    @Test func aHubWithoutTheViewerOpensTheModulesTab() async throws {
        let hub = await Self.hub(live: false)
        let app = await TestApp.make([hub])
        app.model.tab = .family
        await app.model.openLive(module: "browser", session: Self.session)
        #expect(app.model.live == nil)
        #expect(app.model.tab == .services)
        #expect(app.model.opensService == "browser")
    }

    @Test func anIDThatIsNoSessionOpensTheModulesTab() async throws {
        let hub = await Self.hub()
        let app = await TestApp.make([hub])
        for bad in ["l-1", "../../admin", "L-0123456789ABCDEF", ""] {
            app.model.opensService = nil
            await app.model.openLive(module: "browser", session: bad)
            #expect(app.model.live == nil, "\(bad)")
            #expect(app.model.opensService == "browser", "\(bad)")
        }
    }

    /// The viewer opens the session through the active hub's call helper, on the fake hub's module.
    @Test func theViewerConnectsThroughTheHub() async throws {
        let hub = await Self.hub()
        let app = await TestApp.make([hub])
        let active = try #require(app.model.active)
        let model = LiveViewerModel(target: LiveTarget(origin: hub.origin, module: "browser", session: Self.session),
                                    opener: ActiveHubLiveOpener(hub: active))
        model.start()
        #expect(await eventually { model.phase == .live })
        #expect(model.meta?.url == "https://shop.example.net/login?next=/cart")
        // The words card: the hub's session title, as the module wrote it.
        #expect(model.words == "Ваш ассистент говорит: «Решите капчу на shop.example.net и нажмите „Готово“»")
        #expect(await eventually { model.frame != nil })
        // A tap into the fake page's e-mail field: the module reports it, and the keyboard rises for it.
        let email = try #require(FakeHub.liveFields.first?.rect)
        model.tap(x: email.midX, y: email.midY)
        #expect(await eventually { model.keyboard && model.focus?.kind == .email })
        model.type("4821 09")
        model.press(.backspace)
        model.done()
        #expect(model.phase == .over(.done))
        #expect(!model.keyboard)
        #expect(await eventually { await hub.liveInputs().contains(.done) })
        #expect(await hub.liveInputs() == [.pointer(.down, x: email.midX, y: email.midY),
                                           .pointer(.up, x: email.midX, y: email.midY), .text("4821 09"),
                                           .key(.down, .backspace), .key(.up, .backspace), .done])
    }

    // MARK: The push

    @Test func aTappedLivePushOpensTheViewer() async throws {
        let hub = await Self.hub()
        let app = await PushFlowTests.make([hub], decision: .allowed)
        await app.model.push.openNotification(try Self.liveAlert(app, on: hub))
        let target = try #require(app.model.live).target
        #expect(target.session == Self.session && target.module == "browser" && target.origin == hub.origin)
        #expect(target.moduleName == "Браузер")
        #expect(app.opened.urls.isEmpty)
    }

    /// `live` wins over `url` (docs/PUSH.md), though a hub never sends both.
    @Test func liveComesBeforeALink() async throws {
        let hub = await Self.hub()
        let app = await PushFlowTests.make([hub], decision: .allowed)
        await app.model.push.openNotification(try Self.liveAlert(app, on: hub, url: "\(hub.origin.string)/s/browser"))
        #expect(app.model.live != nil)
        #expect(app.opened.urls.isEmpty)
    }

    @Test func aLivePushOfAnotherHubSwitchesToItFirst() async throws {
        let first = await Self.hub()
        let second = await Self.hub(TestOrigins.second)
        let app = await PushFlowTests.make([first, second], decision: .allowed)
        #expect(app.model.active?.origin == first.origin)
        await app.model.push.openNotification(try Self.liveAlert(app, on: second))
        #expect(app.model.active?.origin == second.origin)
        #expect(app.model.live?.target.origin == second.origin)
    }

    @Test func aLivePushOnAnOlderHubOpensTheModulesTab() async throws {
        let hub = await Self.hub(live: false)
        let app = await PushFlowTests.make([hub], decision: .allowed)
        app.model.tab = .family
        await app.model.push.openNotification(try Self.liveAlert(app, on: hub))
        #expect(app.model.live == nil)
        #expect(app.model.opensService == "browser")
    }

    @Test func aMalformedLiveSessionIsNotOpened() async throws {
        let hub = await Self.hub()
        let app = await PushFlowTests.make([hub], decision: .allowed)
        await app.model.push.openNotification(try Self.liveAlert(app, on: hub, live: "l-../../x"))
        #expect(app.model.live == nil)
        // The payload drops it, and the alert opens the module as any alert does.
        #expect(app.model.opensService == "browser")
    }

    /// The tap that launched the app comes before the hub is ready: the viewer opens once it is.
    @Test func aColdStartTapOpensTheViewerOnceTheHubIsReady() async throws {
        let hub = await Self.hub()
        // A first run registers this iPhone, as the launch before the push did.
        let first = await PushFlowTests.make([hub], decision: .allowed)
        let userInfo = try Self.liveAlert(first, on: hub)
        // The launch: a new model on the same saved hubs and push entries, the tap before `start`.
        let model = AppModel(env: first.model.env)
        model.restartFromSavedHubs()
        #expect(model.active?.state != .ready)
        let box = UserInfoBox(userInfo: userInfo)
        let tap = Task { await model.push.openNotification(box.userInfo) }
        await model.start()
        await tap.value
        #expect(model.live?.target.session == Self.session)
    }

    @Test func theVectorsLiveCaseOpensTheViewer() async throws {
        // The hub's push vector (docs/snippets/push-vector.json, UI0 §2.3) carries a live case from hub v1.18.0.
        struct Vectors: Decodable {
            struct Case: Decodable {
                let name: String
                let key: String
                let bundle: String
                let device: String
                let s: String
                let plain: [String: JSONValue]
            }
            let cases: [Case]
        }
        let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().deletingLastPathComponent().appending(path: "docs/snippets/push-vector.json")
        let vectors = try JSONDecoder().decode(Vectors.self, from: Data(contentsOf: url))
        for c in vectors.cases where c.plain["live"] != nil && c.bundle == PushConfig.appBundle {
            let key = try #require(Data(base64Encoded: c.key))
            let entry = try #require(PushDeviceEntry(deviceID: c.device, origin: HubOrigin("https://hub.example.com")!,
                                                     personID: "per_alice", platform: .ios, sealKey: key))
            let opened = try PushOpener(store: InMemoryPushKeyStore([entry]), bundle: c.bundle)
                .open(["r": c.device, "s": c.s])
            #expect(opened.payload.live == c.plain["live"]?.stringValue, "\(c.name)")
            #expect(opened.payload.live.map(LiveWire.isSessionID) == true, "\(c.name)")
        }
    }
}
