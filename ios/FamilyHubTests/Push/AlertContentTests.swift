import Foundation
import HubKit
import Testing
import UserNotifications
@testable import FamilyHub

/// The Notification Service Extension's mapping (`AlertContent`): an alert push from FakeHub, opened with the device's
/// entry, becomes the title, subtitle, text, thread, interruption level and what a tap needs.
@Suite("Alert content")
struct AlertContentTests {
    static let words = AlertWords(testTitle: "Test notification", testBody: "Notifications reach this iPhone.")

    /// A registered entry on a fake hub, and an opener for its pushes.
    static func setUp() async throws -> (FakeHub, PushDeviceEntry, PushOpener) {
        let hub = FakeHub(scenario: .default, stepUpFresh: true)
        let store = InMemoryPushKeyStore()
        let entry = try await hub.registerEntry(in: store)
        return (hub, entry, PushOpener(store: store, bundle: PushConfig.appBundle))
    }

    @Test func aModulesAlertShowsItsOwnWords() async throws {
        let (hub, entry, opener) = try await Self.setUp()
        let outcome = await hub.notify(moduleID: "school", kind: .alert, title: "New grade", body: "Maths: 5",
                                       url: "https://school.example.org/grades/1", urgent: true)
        #expect(outcome == .delivered(1))
        let push = try #require(await hub.takePushes().first { $0.device == entry.deviceID })
        #expect(push.type == .alert)
        let content = AlertContent(try opener.open(push.dictionary), words: Self.words)
        #expect(content.title == "New grade")
        #expect(content.subtitle == push.payload.moduleName) // no subtitle: the module's name
        #expect(content.body == "Maths: 5")
        #expect(content.thread == "school")
        #expect(content.timeSensitive)
        #expect(content.info == ["hub": hub.origin.string, "module": "school", "kind": "alert",
                                 "url": "https://school.example.org/grades/1"])
    }

    @Test func aSubtitleIsKeptAndALinklessAlertHasNoURL() throws {
        let origin = HubOrigin("https://hub.example.org")!
        let entry = PushDeviceEntry.make(origin: origin, personID: "per_alice", platform: .ios)
        let payload = PushPayload(hub: origin.string, kind: .alert, id: "ntf_1", module: "notes",
                                  moduleName: "Hello notes", title: "A link from Dana", subtitle: "Dana",
                                  body: "The recipe")
        let sealed = try PushSeal.seal(payload, key: entry.sealKey, bundle: PushConfig.appBundle,
                                       device: entry.deviceID)
        let opener = PushOpener(store: InMemoryPushKeyStore([entry]), bundle: PushConfig.appBundle)
        let content = AlertContent(try opener.open(r: entry.deviceID, s: sealed), words: Self.words)
        #expect(content.title == "A link from Dana")
        #expect(content.subtitle == "Dana")
        #expect(!content.timeSensitive)
        #expect(content.info[AlertContent.Key.url] == nil)
        #expect(content.info[AlertContent.Key.module] == "notes")
    }

    @Test func theTestAlertShowsTheAppsWords() async throws {
        let (hub, entry, opener) = try await Self.setUp()
        _ = try await hub.testDevice(id: entry.deviceID, kind: .alert)
        let push = try #require(await hub.takePushes().first)
        let content = AlertContent(try opener.open(push.dictionary), words: Self.words)
        #expect(content.title == "Test notification")
        #expect(content.body == "Notifications reach this iPhone.")
        #expect(content.subtitle.isEmpty)
        #expect(content.info[AlertContent.Key.kind] == "test")
        #expect(content.info[AlertContent.Key.module] == nil)
    }

    @Test func applyingKeepsThePushsOwnKeys() async throws {
        let (hub, entry, opener) = try await Self.setUp()
        _ = await hub.notify(moduleID: "school", kind: .alert, title: "Trip tomorrow", body: "Bring lunch")
        let push = try #require(await hub.takePushes().first { $0.device == entry.deviceID })
        let content = UNMutableNotificationContent()
        content.title = "Family Hub"
        content.body = "New notification"
        content.userInfo = push.dictionary
        AlertContent(try opener.open(push.dictionary), words: Self.words).apply(to: content)
        #expect(content.title == "Trip tomorrow")
        #expect(content.body == "Bring lunch")
        #expect(content.threadIdentifier == "school")
        #expect(content.interruptionLevel == .active)
        #expect(content.userInfo["r"] as? String == entry.deviceID)
        #expect(content.userInfo["module"] as? String == "school")
        #expect(content.userInfo["hub"] as? String == hub.origin.string)
    }

    /// A push the entry cannot open leaves the extension nothing to apply: the fallback words stay.
    @Test func anotherDevicesPushDoesNotOpen() async throws {
        let (hub, _, _) = try await Self.setUp()
        let otherStore = InMemoryPushKeyStore()
        let other = try await hub.registerEntry(in: otherStore, fresh: true)
        _ = await hub.notify(moduleID: "school", kind: .alert, title: "Secret")
        let push = try #require(await hub.takePushes().first { $0.device == other.deviceID })
        let opener = PushOpener(store: InMemoryPushKeyStore(), bundle: PushConfig.appBundle)
        #expect(throws: PushOpenError.unknownDevice) { try opener.open(push.dictionary) }
    }

    @Test func theAppsWordsComeFromItsBundle() {
        let words = AlertWords.fromApp()
        #expect(!words.testTitle.isEmpty && !words.testBody.isEmpty)
        #expect(AlertWords.appBundle() == Bundle.main)
    }

    @Test func theFallbackKeysAreInTheAppsTable() {
        #expect(Bundle.main.localizedString(forKey: "PUSH_TITLE", value: "?", table: nil) == "Family Hub")
        #expect(Bundle.main.localizedString(forKey: "PUSH_BODY", value: "?", table: nil) != "?")
    }
}

/// The APNs environment of the build, from its embedded profile.
@Suite("Push environment")
struct PushEnvironmentTests {
    static func profile(_ aps: String?) -> Data {
        var entitlements: [String: Any] = ["application-identifier": "TEAMID.com.example.app"]
        if let aps { entitlements["aps-environment"] = aps }
        let plist = try! PropertyListSerialization.data(fromPropertyList: ["Entitlements": entitlements],
                                                        format: .xml, options: 0)
        return Data("CMS-envelope-bytes".utf8) + plist + Data([0, 1, 2])
    }

    @Test func aDevelopmentProfileIsTheSandbox() {
        #expect(PushEnvironment.detect(profile: Self.profile("development")) == .sandbox)
    }

    @Test func everythingElseIsProduction() {
        #expect(PushEnvironment.detect(profile: Self.profile("production")) == .production)
        #expect(PushEnvironment.detect(profile: Self.profile(nil)) == .production)
        #expect(PushEnvironment.detect(profile: nil) == .production)
        #expect(PushEnvironment.detect(profile: Data("not a profile".utf8)) == .production)
    }
}
