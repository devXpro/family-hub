import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The call flow (docs/PUSH.md, "Calls"): a VoIP push from FakeHub, opened with the device's own entry, rings through a
/// fake call screen; answer, decline, answered or declined elsewhere, missed, unreadable and stale pushes, the test call.
@MainActor
@Suite("Calls")
struct CallCoordinatorTests {
    nonisolated static let words = CallWords(testHandle: "Test call", testSpeech: "This is a test call.")

    /// A hub, this iPhone's registered entry, and a coordinator on a fake screen and speaker, all on one clock.
    @MainActor
    struct Harness {
        let clock: PushClock
        let hub: FakeHub
        let store: InMemoryPushKeyStore
        let entry: PushDeviceEntry
        let system: FakePushSystem
        let speaker: FakeSpeaker
        let coordinator: CallCoordinator

        static func make(seen: any PushSeenStore = InMemoryPushSeenStore()) async throws -> Harness {
            let clock = PushClock()
            let hub = FakeHub(scenario: .default, stepUpFresh: true, now: { clock.now })
            let store = InMemoryPushKeyStore()
            let entry = try await hub.registerEntry(in: store)
            let system = FakePushSystem()
            let speaker = FakeSpeaker()
            var timing = CallCoordinator.Timing()
            timing.poll = .milliseconds(40)
            timing.pollJitter = .zero
            timing.audioWait = .milliseconds(150)
            timing.expiryGrace = .milliseconds(30)
            timing.decline = .seconds(2)
            let coordinator = CallCoordinator(
                system: system, open: { try PushOpener(store: store, bundle: PushConfig.appBundle).open($0) },
                api: FakePublicAPI(hubs: [hub]), speaker: speaker, words: CallCoordinatorTests.words, timing: timing,
                retry: CallRetry(now: { clock.now }, sleep: { _ in }), seen: seen, now: { clock.now })
            system.coordinator = coordinator
            return Harness(clock: clock, hub: hub, store: store, entry: entry, system: system, speaker: speaker,
                           coordinator: coordinator)
        }

        /// A module's call to Alice, delivered to this iPhone; answers its push.
        func ring(title: String = "Pick up Bella", speech: String? = "Time to pick up Bella from school",
                  ringFor: TimeInterval = 45) async throws -> FakeHub.FakePush {
            let outcome = await hub.notify(moduleID: "school", kind: .call, title: title, speech: speech, ringFor: ringFor)
            #expect(outcome == .delivered(1))
            return try #require(await hub.takePushes().first { $0.device == entry.deviceID })
        }

        /// Hands a push to the coordinator; answers the uuid of the call the screen took.
        @discardableResult
        func receive(_ push: [String: String], mustReport: Bool = true) async -> UUID? {
            var completed = false
            coordinator.pushReceived(push, mustReport: mustReport) { completed = true }
            _ = await eventually { completed }
            return system.reported.last?.uuid
        }
    }

    /// The title is the caller (a reminder's text where the contact's name would be, as in VoxBridge); the module's
    /// name is the handle.
    @Test func aCallRingsWithTheTitleAsTheCaller() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        let uuid = try #require(await h.receive(push.dictionary))
        #expect(h.system.reported.count == 1)
        #expect(h.system.reported[0].caller == "Pick up Bella")
        #expect(h.system.reported[0].handle == push.payload.moduleName)
        #expect(h.system.ended[uuid] == nil)
        #expect(h.coordinator.hasCall)
    }

    @Test func withoutATitleTheModuleIsTheCaller() {
        let payload = PushPayload(hub: "https://hub.example", kind: .call, id: "c1", module: "school", moduleName: "School")
        let names = CallCoordinator.names(of: payload, words: Self.words)
        #expect(names.caller == "School")
        #expect(names.handle == "School")
    }

    @Test func answeringTellsTheHubReadsTheTextAndEnds() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        let uuid = try #require(await h.receive(push.dictionary))
        #expect(h.coordinator.answer(uuid))
        h.coordinator.audioActivated()
        #expect(await eventually { h.system.ended[uuid] == .remoteEnded })
        #expect(h.speaker.spoken == ["Time to pick up Bella from school"])
        #expect(h.speaker.prepared == 1)
        for task in h.coordinator.telling { await task.value }
        #expect(await h.hub.callPhase(id: push.payload.id)?.state == .answered)
        #expect(!h.coordinator.hasCall)
    }

    @Test func withoutSpeechTheTitleIsRead() async throws {
        let h = try await Harness.make()
        let push = try await h.ring(title: "Dinner is ready", speech: nil)
        let uuid = try #require(await h.receive(push.dictionary))
        #expect(h.coordinator.answer(uuid))
        // No audio from the system: spoken anyway after the wait.
        #expect(await eventually { h.system.ended[uuid] == .remoteEnded })
        #expect(h.speaker.spoken == ["Dinner is ready"])
    }

    @Test func endingARingingCallDeclinesIt() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        let uuid = try #require(await h.receive(push.dictionary))
        await h.coordinator.end(uuid)
        for task in h.coordinator.telling { await task.value }
        #expect(await h.hub.callPhase(id: push.payload.id)?.state == .declined)
        #expect(h.speaker.spoken.isEmpty)
        // The system ended the call itself: it is not told again.
        #expect(h.system.ended[uuid] == nil)
        #expect(!h.coordinator.hasCall)
    }

    @Test func endingWhileSpeakingStopsTheVoice() async throws {
        let h = try await Harness.make()
        h.speaker.speaking = .seconds(1)
        let push = try await h.ring()
        let uuid = try #require(await h.receive(push.dictionary))
        #expect(h.coordinator.answer(uuid))
        h.coordinator.audioActivated()
        #expect(await eventually { !h.speaker.spoken.isEmpty })
        await h.coordinator.end(uuid)
        #expect(h.speaker.stopped >= 1)
        try await Task.sleep(for: .milliseconds(1200))
        #expect(h.system.ended[uuid] == nil) // the person ended it: the system is not told again
    }

    /// A second device of the person answers or declines: the ring here ends as such.
    @Test(arguments: [true, false])
    func answeredOrDeclinedElsewhereEndsTheRing(answered: Bool) async throws {
        let h = try await Harness.make()
        let otherStore = InMemoryPushKeyStore()
        let other = try await h.hub.registerEntry(in: otherStore, fresh: true)
        _ = await h.hub.notify(moduleID: "school", kind: .call, title: "Pick up Bella")
        let pushes = await h.hub.takePushes()
        #expect(pushes.count == 2)
        let mine = try #require(pushes.first { $0.device == h.entry.deviceID })
        let theirs = try #require(pushes.first { $0.device == other.deviceID })
        let uuid = try #require(await h.receive(mine.dictionary))
        let otherCall = try #require(try PushOpener(store: otherStore, bundle: PushConfig.appBundle)
            .open(theirs.dictionary).call)
        if answered { try await h.hub.answer(otherCall) } else { try await h.hub.decline(otherCall) }
        #expect(await eventually { h.system.ended[uuid] != nil })
        #expect(h.system.ended[uuid] == (answered ? .answeredElsewhere : .declinedElsewhere))
        #expect(h.speaker.spoken.isEmpty)
    }

    @Test func aCallNobodyAnswersEndsAtItsExpiry() async throws {
        let h = try await Harness.make()
        let push = try await h.ring(ringFor: 15)
        h.clock.advance(14.85) // 150 ms of the ring are left
        let uuid = try #require(await h.receive(push.dictionary))
        #expect(h.system.ended[uuid] == nil)
        #expect(await eventually { h.system.ended[uuid] == .remoteEnded })
        #expect(await h.hub.callPhase(id: push.payload.id)?.state == .ringing) // the hub decides missed itself
    }

    @Test func aStalePushIsReportedAsFamilyHubAndEndedAtOnce() async throws {
        let h = try await Harness.make()
        let push = try await h.ring(ringFor: 15)
        h.clock.advance(16)
        let uuid = try #require(await h.receive(push.dictionary))
        #expect(h.system.reported[0].caller == "Family Hub")
        #expect(h.system.ended[uuid] == .remoteEnded)
        #expect(!h.coordinator.hasCall)
    }

    @Test(arguments: ["garbage", "unknown-device", "no-fields"])
    func anUnreadablePushIsReportedAsFamilyHubAndEndedAtOnce(kind: String) async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        var dictionary = push.dictionary
        switch kind {
        case "garbage": dictionary["s"] = Data(repeating: 9, count: 300).base64EncodedString()
        case "unknown-device": dictionary["r"] = "Zz0123456789abcdefghij"
        default: dictionary = [:]
        }
        let uuid = try #require(await h.receive(dictionary))
        #expect(h.system.reported.map { $0.caller } == ["Family Hub"])
        #expect(h.system.reported[0].handle == "Family Hub")
        #expect(h.system.ended[uuid] == .failed)
        #expect(!h.coordinator.hasCall)
    }

    @Test func anUnreadablePushTheSystemNeedNotSeeIsNotReported() async throws {
        let h = try await Harness.make()
        var completed = false
        h.coordinator.pushReceived(["r": "x", "s": "y"], mustReport: false) { completed = true }
        #expect(completed)
        #expect(h.system.reported.isEmpty)
    }

    @Test func aSecondPushOfARingingCallIsEndedAtOnce() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        let first = try #require(await h.receive(push.dictionary))
        let second = try #require(await h.receive(push.dictionary))
        #expect(first != second)
        #expect(h.system.ended[second] == .remoteEnded)
        #expect(h.system.ended[first] == nil)
    }

    /// A replayed or re-sent push of a call that rang and is over is reported (as Apple wants) and ended at once.
    @Test func aCallThatRangAndEndedIsNeverRungAgain() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        let first = try #require(await h.receive(push.dictionary))
        await h.coordinator.end(first) // declined
        #expect(!h.coordinator.hasCall)
        let again = try #require(await h.receive(push.dictionary))
        #expect(again != first)
        #expect(h.system.reported.last?.caller == CallCoordinatorTests.words.generic)
        #expect(h.system.ended[again] == .remoteEnded)
        #expect(!h.coordinator.hasCall)
    }

    /// The list outlives the app: after a relaunch (a new coordinator on the same list) the call still does not ring.
    @Test func aCallThatRangBeforeARelaunchIsNotRungAgain() async throws {
        let seen = InMemoryPushSeenStore()
        let h = try await Harness.make(seen: seen)
        let push = try await h.ring()
        _ = try #require(await h.receive(push.dictionary))
        let system = FakePushSystem()
        let store = h.store
        let relaunched = CallCoordinator(
            system: system, open: { try PushOpener(store: store, bundle: PushConfig.appBundle).open($0) },
            api: FakePublicAPI(hubs: [h.hub]), speaker: FakeSpeaker(), words: CallCoordinatorTests.words,
            seen: seen, now: { h.clock.now })
        var completed = false
        relaunched.pushReceived(push.dictionary) { completed = true }
        #expect(await eventually { completed })
        let uuid = try #require(system.reported.last?.uuid)
        #expect(system.ended[uuid] == .remoteEnded)
        #expect(!relaunched.hasCall)
    }

    /// Another call (another id) still rings after one was ended.
    @Test func anotherCallStillRings() async throws {
        let h = try await Harness.make()
        let first = try await h.ring()
        let uuid = try #require(await h.receive(first.dictionary))
        await h.coordinator.end(uuid)
        let second = try await h.ring(title: "Dinner is ready")
        let ringing = try #require(await h.receive(second.dictionary))
        #expect(h.system.ended[ringing] == nil)
        #expect(h.coordinator.hasCall)
    }

    @Test func theTestCallSaysTheAppsOwnWords() async throws {
        let h = try await Harness.make()
        _ = try await h.hub.testDevice(id: h.entry.deviceID, kind: .call)
        let push = try #require(await h.hub.takePushes().first)
        #expect(push.payload.kind == .test)
        let uuid = try #require(await h.receive(push.dictionary))
        #expect(h.system.reported[0].caller == "Family Hub")
        #expect(h.system.reported[0].handle == "Test call")
        #expect(h.coordinator.answer(uuid))
        h.coordinator.audioActivated()
        #expect(await eventually { h.system.ended[uuid] == .remoteEnded })
        #expect(h.speaker.spoken == ["This is a test call."])
        for task in h.coordinator.telling { await task.value }
        #expect(await h.hub.callPhase(id: push.payload.id)?.state == .answered)
    }

    @Test func aCallTheSystemRefusesIsDropped() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        h.system.refuseNext = CocoaError(.userCancelled)
        let uuid = try #require(await h.receive(push.dictionary))
        #expect(!h.coordinator.hasCall)
        #expect(!h.coordinator.answer(uuid))
    }

    @Test func aResetDropsEveryCall() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        let uuid = try #require(await h.receive(push.dictionary))
        h.coordinator.reset()
        #expect(!h.coordinator.hasCall)
        #expect(!h.coordinator.answer(uuid))
    }
}

/// The voice's language: the text's own, among the voices; else the app's; else en-US.
@Suite("Speech language")
struct SpeechLanguageTests {
    let voices = ["en-US", "en-GB", "ru-RU", "pl-PL", "uk-UA"]

    @Test func theTextsLanguageWins() {
        #expect(SpeechLanguage.guess("Пора забрать Беллу из школы", available: voices, preferred: ["en-US"],
                                     app: "en") == "ru-RU")
        #expect(SpeechLanguage.guess("Czas odebrać Bellę ze szkoły, nie zapomnij", available: voices,
                                     preferred: [], app: "en") == "pl-PL")
    }

    @Test func aRegionOfThePersonWins() {
        #expect(SpeechLanguage.guess("Time to pick up Bella from school", available: voices,
                                     preferred: ["en-GB"], app: "en") == "en-GB")
    }

    @Test func anUndeterminedTextUsesTheAppsLanguage() {
        #expect(SpeechLanguage.guess("12:30", available: voices, preferred: [], app: "ru") == "ru-RU")
    }

    @Test func noVoiceAtAllIsEnglish() {
        #expect(SpeechLanguage.guess("Bonjour à tous, c'est l'heure", available: [], preferred: [], app: "fr")
                == "en-US")
    }
}
