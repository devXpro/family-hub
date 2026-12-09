import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The watch's calls (ios/README.md, "The watch"): the iPhone's flow on the watch's own entry and bundle, the end of a
/// ring that is over early held until its push is `earliestEnd` old, and the last call the status screen shows.
@MainActor
@Suite("The watch's calls")
struct WatchCallTests {
    nonisolated static let words = CallWords(testHandle: "Test call", testSpeech: "This is a test call.")

    /// A hub with this iPhone's and its watch's devices registered, and the watch's coordinator on a fake screen.
    @MainActor
    struct Harness {
        let hub: FakeHub
        let phone: PushDeviceEntry
        let watch: PushDeviceEntry
        let system: FakePushSystem
        let speaker: FakeSpeaker
        let coordinator: CallCoordinator
        let outcomes: Outcomes

        @MainActor
        final class Outcomes {
            var all: [(caller: String, outcome: CallOutcome)] = []
        }

        static func make(earliestEnd: Duration = .milliseconds(400)) async throws -> Harness {
            let hub = FakeHub(scenario: .default, stepUpFresh: true)
            let phoneStore = InMemoryPushKeyStore()
            let phone = try await hub.registerEntry(in: phoneStore)
            let store = InMemoryPushKeyStore()
            var watch = PushDeviceEntry.make(origin: hub.origin, personID: "per_alice", platform: .watchos)
            let answer = try await hub.registerDevice(id: watch.deviceID, DeviceRegistration(
                entry: watch, bundle: PushConfig.watchBundle, env: .sandbox, voipToken: randomToken(),
                alertToken: nil, ring: true))
            watch.secret = answer.secret
            try store.save(watch)
            let system = FakePushSystem()
            let speaker = FakeSpeaker()
            var timing = WatchCalls.timing
            timing.poll = .milliseconds(40)
            timing.pollJitter = .zero
            timing.audioWait = .milliseconds(100)
            timing.decline = .seconds(2)
            timing.earliestEnd = earliestEnd
            let coordinator = CallCoordinator(
                system: system, open: { try PushOpener(store: store, bundle: PushConfig.watchBundle).open($0) },
                api: FakePublicAPI(hubs: [hub]), speaker: speaker, words: WatchCallTests.words, timing: timing,
                retry: CallRetry(sleep: { _ in }))
            system.coordinator = coordinator
            let outcomes = Outcomes()
            coordinator.onOutcome = { caller, _, outcome in outcomes.all.append((caller, outcome)) }
            return Harness(hub: hub, phone: phone, watch: watch, system: system, speaker: speaker,
                           coordinator: coordinator, outcomes: outcomes)
        }

        /// A module's call: the pushes to the iPhone and to the watch.
        func ring() async throws -> (phone: FakeHub.FakePush, watch: FakeHub.FakePush) {
            let outcome = await hub.notify(moduleID: "school", kind: .call, title: "Pick up Bella",
                                           speech: "Time to pick up Bella", ringFor: 45)
            #expect(outcome == .delivered(2))
            let pushes = await hub.takePushes()
            return (try #require(pushes.first { $0.device == phone.deviceID }),
                    try #require(pushes.first { $0.device == watch.deviceID }))
        }

        @discardableResult
        func receive(_ push: [String: String]) async -> UUID? {
            var completed = false
            coordinator.pushReceived(push) { completed = true }
            _ = await eventually { completed }
            return system.reported.last?.uuid
        }
    }

    @Test func theWatchTimingHoldsEarlyEndsForEightSeconds() {
        var expected = CallCoordinator.Timing()
        expected.earliestEnd = .seconds(8)
        #expect(WatchCalls.timing == expected)
        #expect(CallCoordinator.Timing().earliestEnd == .zero) // the iPhone's stays as it was
    }

    @Test func theWatchRingsOnItsOwnEntryAndAnswers() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        let uuid = try #require(await h.receive(push.watch.dictionary))
        #expect(h.system.reported.map(\.caller) == [push.watch.payload.moduleName])
        #expect(h.system.reported.map(\.handle) == ["Pick up Bella"])
        #expect(h.coordinator.answer(uuid))
        h.coordinator.audioActivated()
        #expect(await eventually { h.system.ended[uuid] == .remoteEnded })
        #expect(h.speaker.spoken == ["Time to pick up Bella"])
        for task in h.coordinator.telling { await task.value }
        #expect(await h.hub.callPhase(id: push.watch.payload.id)?.state == .answered)
        #expect(h.outcomes.all.map(\.outcome) == [.answered])
    }

    /// The watch's push does not open with the iPhone's bundle, nor the iPhone's with the watch's: each is sealed for
    /// its own app.
    @Test func aPushSealedForTheIPhoneRingsOnTheWatchAsFamilyHubAndEnds() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        let uuid = try #require(await h.receive(push.phone.dictionary))
        #expect(h.system.reported.map(\.caller) == ["Family Hub"])
        // Held as a call that rang: the system ends a watch app whose VoIP call is over too soon (0xBAADCA11).
        #expect(h.system.ended[uuid] == nil)
        #expect(await eventually { h.system.ended[uuid] == .failed })
        #expect(h.outcomes.all.isEmpty)
    }

    /// Answered on the iPhone at once: the watch's ring is over, but the system is told only once its push is
    /// `earliestEnd` old.
    @Test func aRingOverEarlyIsHeldUntilItsPushIsOldEnough() async throws {
        let h = try await Harness.make(earliestEnd: .milliseconds(600))
        let push = try await h.ring()
        let clock = ContinuousClock()
        let start = clock.now
        let uuid = try #require(await h.receive(push.watch.dictionary))
        let phoneCall = try #require(try PushOpener(store: InMemoryPushKeyStore([h.phone]), bundle: PushConfig.appBundle)
            .open(push.phone.dictionary).call)
        try await h.hub.answer(phoneCall)
        #expect(await eventually { h.outcomes.all.map(\.outcome) == [.answeredElsewhere] })
        #expect(h.system.ended[uuid] == nil) // still on the screen
        #expect(await eventually { h.system.ended[uuid] == .answeredElsewhere })
        #expect(clock.now - start >= .milliseconds(550))
    }

    @Test func aDeclineOnTheWatchIsToldAndKept() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        let uuid = try #require(await h.receive(push.watch.dictionary))
        await h.coordinator.end(uuid)
        #expect(await h.hub.callPhase(id: push.watch.payload.id)?.state == .declined)
        #expect(h.outcomes.all.map(\.outcome) == [.declined])
        #expect(h.outcomes.all.map(\.caller) == [push.watch.payload.moduleName ?? ""])
    }

    /// A replayed push of a call the watch declined is reported and ended once its push is `earliestEnd` old; the last
    /// call stays the decline.
    @Test func aCallThatRangOnTheWatchIsNeverRungAgain() async throws {
        let h = try await Harness.make()
        let push = try await h.ring()
        let first = try #require(await h.receive(push.watch.dictionary))
        await h.coordinator.end(first)
        let again = try #require(await h.receive(push.watch.dictionary))
        #expect(again != first)
        #expect(h.system.reported.map(\.caller) == [push.watch.payload.moduleName ?? "", "Family Hub"])
        #expect(await eventually { h.system.ended[again] == .remoteEnded })
        #expect(h.outcomes.all.map(\.outcome) == [.declined])
        #expect(!h.coordinator.hasCall)
    }

    @Test func theLastCallIsKept() {
        let defaults = UserDefaults(suiteName: "familyhub.tests.\(UUID().uuidString)")!
        #expect(WatchCalls.lastCall(in: defaults) == nil)
        let call = WatchCalls.LastCall(caller: "School", at: Date(timeIntervalSince1970: 1_765_357_200),
                                       outcome: .missed)
        WatchCalls.save(call, in: defaults)
        #expect(WatchCalls.lastCall(in: defaults) == call)
    }
}
