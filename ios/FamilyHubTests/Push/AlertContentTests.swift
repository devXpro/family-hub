import Foundation
import HubKit
import Testing
import UserNotifications
@testable import FamilyHub

/// The Notification Service Extension's mapping (`AlertContent`): an alert push from FakeHub, opened with the device's
/// entry, becomes the title, the sender, the text, the thread and the interruption level; a duplicate goes quietly.
@Suite("Alert content")
struct AlertContentTests {
    static let words = AlertWords(testTitle: "Test notification", testBody: "Notifications reach this iPhone.")
    static let origin = HubOrigin("https://hub.example.org")!

    /// A registered entry on a fake hub, and an opener for its pushes.
    static func setUp() async throws -> (FakeHub, PushDeviceEntry, PushOpener) {
        let hub = FakeHub(scenario: .default, stepUpFresh: true)
        let store = InMemoryPushKeyStore()
        let entry = try await hub.registerEntry(in: store)
        return (hub, entry, PushOpener(store: store, bundle: PushConfig.appBundle))
    }

    /// A payload sealed for a made-up entry, opened.
    static func open(_ payload: PushPayload) throws -> OpenedPush {
        let entry = PushDeviceEntry.make(origin: origin, personID: "per_alice", platform: .ios)
        let sealed = try PushSeal.seal(payload, key: entry.sealKey, bundle: PushConfig.appBundle,
                                       device: entry.deviceID)
        return try PushOpener(store: InMemoryPushKeyStore([entry]), bundle: PushConfig.appBundle)
            .open(r: entry.deviceID, s: sealed)
    }

    @Test func aModulesAlertShowsItsOwnWordsUnderTheHubsName() async throws {
        let (hub, entry, opener) = try await Self.setUp()
        let outcome = await hub.notify(moduleID: "school", kind: .alert, title: "New grade", body: "Maths: 5",
                                       url: "https://school.example.org/grades/1", urgent: true)
        #expect(outcome == .delivered(1))
        let push = try #require(await hub.takePushes().first { $0.device == entry.deviceID })
        #expect(push.type == .alert)
        let content = AlertContent(try opener.open(push.dictionary), words: Self.words)
        #expect(content.title == "New grade")
        #expect(content.subtitle == push.payload.moduleName)
        #expect(content.body == "Maths: 5")
        #expect(content.thread == "school")
        #expect(content.timeSensitive)
    }

    /// A module's own subtitle cannot take the sender's place: the hub's name for the module stays, and the subtitle
    /// is the first line of the text.
    @Test func aModulesSubtitleNeverReplacesTheSender() throws {
        let payload = PushPayload(hub: Self.origin.string, kind: .alert, id: "ntf_1", module: "notes",
                                  moduleName: "Hello notes", title: "Your grades", subtitle: "School diary",
                                  body: "Sign in to see them")
        let content = AlertContent(try Self.open(payload), words: Self.words)
        #expect(content.title == "Your grades")
        #expect(content.subtitle == "Hello notes")
        #expect(content.body == "School diary\nSign in to see them")
        #expect(!content.timeSensitive)
    }

    /// No title: the hub's name for the module is the title; a subtitle is still the text's first line.
    @Test func withoutATitleTheSenderIsTheTitle() throws {
        let payload = PushPayload(hub: Self.origin.string, kind: .alert, id: "ntf_2", module: "notes",
                                  moduleName: "Hello notes", subtitle: "School diary", body: "A new message")
        let content = AlertContent(try Self.open(payload), words: Self.words)
        #expect(content.title == "Hello notes")
        #expect(content.subtitle.isEmpty)
        #expect(content.body == "School diary\nA new message")
        // Without the hub's name, its id: still the hub's word.
        let bare = AlertContent(try Self.open(PushPayload(hub: Self.origin.string, kind: .alert, id: "ntf_3",
                                                          module: "notes", title: "Hi")), words: Self.words)
        #expect(bare.subtitle == "notes")
    }

    @Test func theTestAlertShowsTheAppsWords() async throws {
        let (hub, entry, opener) = try await Self.setUp()
        _ = try await hub.testDevice(id: entry.deviceID, kind: .alert)
        let push = try #require(await hub.takePushes().first)
        let content = AlertContent(try opener.open(push.dictionary), words: Self.words)
        #expect(content.title == "Test notification")
        #expect(content.body == "Notifications reach this iPhone.")
        #expect(content.subtitle.isEmpty)
    }

    /// The extension writes nothing into `userInfo`: a tap opens the sealed payload again and trusts no other key.
    @Test func applyingLeavesUserInfoAsItCame() async throws {
        let (hub, entry, opener) = try await Self.setUp()
        _ = await hub.notify(moduleID: "school", kind: .alert, title: "Trip tomorrow", body: "Bring lunch",
                             url: "https://school.example.org/trip")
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
        #expect(Set(content.userInfo.keys.compactMap { $0 as? String }) == Set(push.dictionary.keys))
        #expect(content.userInfo["url"] == nil && content.userInfo["module"] == nil && content.userInfo["hub"] == nil)
    }

    /// The same notification again (a replay, a re-send): the words are the same, but it goes to the list quietly.
    @Test func aDuplicateGoesQuietly() async throws {
        let (hub, entry, opener) = try await Self.setUp()
        _ = await hub.notify(moduleID: "school", kind: .alert, title: "Trip tomorrow", urgent: true)
        let push = try #require(await hub.takePushes().first { $0.device == entry.deviceID })
        let seen = InMemoryPushSeenStore()
        func arrive(at now: Date) -> UNMutableNotificationContent {
            let content = UNMutableNotificationContent()
            content.title = "Family Hub"
            content.sound = .default
            content.userInfo = push.dictionary
            AlertContent.prepare(content, opener: opener, seen: seen, words: Self.words, now: now)
            return content
        }
        let now = Date()
        let first = arrive(at: now)
        #expect(first.title == "Trip tomorrow")
        #expect(first.sound != nil && first.interruptionLevel == .timeSensitive)
        let again = arrive(at: now.addingTimeInterval(60))
        #expect(again.title == "Trip tomorrow")
        #expect(again.sound == nil && again.interruptionLevel == .passive)
        // A day after the last arrival it is a new one.
        let later = arrive(at: now.addingTimeInterval(60 + PushSeen.alertWindow + 60))
        #expect(later.sound != nil && later.interruptionLevel == .timeSensitive)
        // While the app is open (both `willPresent` handlers): the duplicate only goes to the list.
        #expect(ForegroundPresentation.options(for: first) == [.banner, .list, .sound])
        #expect(ForegroundPresentation.options(for: again) == [.list])
        #expect(ForegroundPresentation.options(for: later) == [.banner, .list, .sound])
    }

    /// While the app is open, a notification the extension made quiet (passive) neither banners nor sounds; any other
    /// level shows in full.
    @Test(arguments: [UNNotificationInterruptionLevel.passive, .active, .timeSensitive, .critical])
    func theForegroundPresentationFollowsTheQuietMark(level: UNNotificationInterruptionLevel) {
        let content = UNMutableNotificationContent()
        content.title = "Trip tomorrow"
        content.interruptionLevel = level
        let options = ForegroundPresentation.options(for: content)
        if level == .passive {
            #expect(options == [.list])
        } else {
            #expect(options == [.banner, .list, .sound])
        }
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
        let content = UNMutableNotificationContent()
        content.title = "Family Hub"
        content.userInfo = push.dictionary
        AlertContent.prepare(content, opener: opener, seen: InMemoryPushSeenStore(), words: Self.words)
        #expect(content.title == "Family Hub")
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

/// The watch's Notification Service Extension (`FamilyHubWatchNotifications`, the same `NotificationService` and
/// `AlertContent`): an alert sealed for the watch app's bundle opens with the watch's own entry, one sealed for the
/// iPhone's does not, the test alert says "this Apple Watch", and a repeat goes quietly.
@Suite("Alert content on the watch")
struct WatchAlertContentTests {
    /// A watch registered with its own alert token on a fake hub (v1.9.0), its entry in the watch's store, and the
    /// opener the watch's extension makes.
    static func setUp() async throws -> (FakeHub, PushDeviceEntry, PushOpener) {
        let hub = FakeHub(scenario: .default, stepUpFresh: true)
        let store = InMemoryPushKeyStore()
        var watch = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .watchos)
        let answer = try await hub.registerDevice(id: watch.deviceID, DeviceRegistration(
            entry: watch, bundle: PushConfig.watchBundle, env: .sandbox, voipToken: randomToken(),
            alertToken: randomToken(), ring: true))
        watch.secret = answer.secret
        try store.save(watch)
        return (hub, watch, PushOpener(store: store, bundle: PushConfig.watchBundle))
    }

    static func arriving(_ push: [String: String]) -> UNMutableNotificationContent {
        let content = UNMutableNotificationContent()
        content.title = "Family Hub"
        content.body = "New notification"
        content.sound = .default
        content.userInfo = push
        return content
    }

    @Test func anAlertSealedForTheWatchOpensThere() async throws {
        let (hub, watch, opener) = try await Self.setUp()
        _ = await hub.notify(moduleID: "school", kind: .alert, title: "Trip tomorrow", body: "Bring lunch",
                             urgent: true)
        let push = try #require(await hub.takePushes().first { $0.device == watch.deviceID })
        let content = Self.arriving(push.dictionary)
        AlertContent.prepare(content, opener: opener, seen: InMemoryPushSeenStore(), words: .fromWatch())
        #expect(content.title == "Trip tomorrow")
        #expect(content.subtitle == push.payload.moduleName)
        #expect(content.body == "Bring lunch")
        #expect(content.threadIdentifier == "school")
        #expect(content.interruptionLevel == .timeSensitive)
    }

    @Test func anAlertSealedForTheIPhoneDoesNotOpenOnTheWatch() throws {
        let watch = PushDeviceEntry.make(origin: AlertContentTests.origin, personID: "per_alice", platform: .watchos)
        let payload = PushPayload(hub: AlertContentTests.origin.string, kind: .alert, id: "ntf_1", module: "school",
                                  title: "Secret")
        let sealed = try PushSeal.seal(payload, key: watch.sealKey, bundle: PushConfig.appBundle,
                                       device: watch.deviceID)
        let opener = PushOpener(store: InMemoryPushKeyStore([watch]), bundle: PushConfig.watchBundle)
        #expect(throws: PushOpenError.cannotOpen) { try opener.open(r: watch.deviceID, s: sealed) }
        let content = Self.arriving(["r": watch.deviceID, "s": sealed])
        AlertContent.prepare(content, opener: opener, seen: InMemoryPushSeenStore(), words: .fromWatch())
        #expect(content.title == "Family Hub")
        #expect(content.body == "New notification")
        // The same bytes sealed for the watch's bundle open.
        let forWatch = try PushSeal.seal(payload, key: watch.sealKey, bundle: PushConfig.watchBundle,
                                         device: watch.deviceID)
        #expect(try opener.open(r: watch.deviceID, s: forWatch).payload.title == "Secret")
    }

    @Test func theTestAlertSaysThisAppleWatch() async throws {
        let (hub, watch, opener) = try await Self.setUp()
        _ = try await hub.testDevice(id: watch.deviceID, kind: .alert)
        let push = try #require(await hub.takePushes().first)
        #expect(push.device == watch.deviceID)
        let content = Self.arriving(push.dictionary)
        AlertContent.prepare(content, opener: opener, seen: InMemoryPushSeenStore(), words: .fromWatch())
        // The tests run in the iPhone app, which has no `Watch` table: the watch's English source words.
        #expect(content.title == "Test notification")
        #expect(content.body == "Notifications from your family's services reach this Apple Watch.")
        #expect(content.body != AlertWords.fromApp().testBody)
    }

    @Test func aRepeatGoesQuietly() async throws {
        let (hub, watch, opener) = try await Self.setUp()
        _ = await hub.notify(moduleID: "school", kind: .alert, title: "Trip tomorrow", urgent: true)
        let push = try #require(await hub.takePushes().first { $0.device == watch.deviceID })
        let seen = InMemoryPushSeenStore()
        let now = Date()
        let first = Self.arriving(push.dictionary)
        AlertContent.prepare(first, opener: opener, seen: seen, words: .fromWatch(), now: now)
        #expect(first.sound != nil && first.interruptionLevel == .timeSensitive)
        let again = Self.arriving(push.dictionary)
        AlertContent.prepare(again, opener: opener, seen: seen, words: .fromWatch(), now: now.addingTimeInterval(30))
        #expect(again.title == "Trip tomorrow")
        #expect(again.sound == nil && again.interruptionLevel == .passive)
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
