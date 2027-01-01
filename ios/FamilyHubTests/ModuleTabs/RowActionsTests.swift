import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// A module screen that reads again after a confirmation closes, and what the row's visible actions need from the
/// model (the views themselves are covered by `RowActionsUITests`).
@MainActor
@Suite("Module screens: rows with actions, and reading again")
struct RowActionsTests {
    private func ready(_ scripted: ScriptedHub? = nil, fake: FakeHub = FakeHub(scenario: .default, stepUpFresh: true))
        async throws -> (TestApp, ModuleTabModel) {
        let app = await TestApp.make([fake], scripted: scripted.map { [$0] } ?? [])
        let hub = try #require(app.model.active)
        await app.settle(scripted)
        // Another language than the app's: a document of its own, which nobody has read yet.
        return (app, ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: app.model, language: "ru"))
    }

    // MARK: Reading again

    @Test func aReadAskedForWhileOneRunsRunsOnceMoreWhenItEnds() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model) = try await ready(scripted, fake: fake)
        await scripted.hold("tab")
        let first = Task { await model.load(force: true) }
        #expect(await eventually { await scripted.waitingAtGate("tab") == 1 })
        // The confirmation closed while that read was on its way: its answer may be older than the decision.
        let second = Task { await model.load(force: true) }
        try await Task.sleep(for: .milliseconds(50))
        #expect(await scripted.count("tab") == 1, "the second asks wait, they do not pile up")
        await scripted.release("tab")
        await first.value
        await second.value
        #expect(await scripted.count("tab") == 2, "one more read followed")
        #expect(model.document != nil)
    }

    @Test func anUnforcedReadWhileOneRunsDoesNotQueueAnother() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model) = try await ready(scripted, fake: fake)
        await scripted.hold("tab")
        let first = Task { await model.load(force: true) }
        #expect(await eventually { await scripted.waitingAtGate("tab") == 1 })
        let second = Task { await model.load() }
        try await Task.sleep(for: .milliseconds(50))
        await scripted.release("tab")
        await first.value
        await second.value
        #expect(await scripted.count("tab") == 1)
    }

    @Test func invalidatingMakesTheNextPlainReadGoToTheHub() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model) = try await ready(scripted, fake: fake)
        await model.load()
        await model.load()
        #expect(await scripted.count("tab") == 1, "a recent read is not repeated")
        model.invalidate()
        await model.load()
        #expect(await scripted.count("tab") == 2)
    }

    // MARK: The reads after an event

    /// A sleep the test releases by hand, recording how long each wait was asked to be.
    private actor Gate {
        private var waiting: [CheckedContinuation<Void, Never>] = []
        private(set) var asked: [Duration] = []
        func wait(_ duration: Duration) async {
            asked.append(duration)
            await withCheckedContinuation { waiting.append($0) }
        }
        var waitingCount: Int { waiting.count }
        func openAll() {
            waiting.forEach { $0.resume() }
            waiting = []
        }
    }

    /// `reads` reads were made and the follow-ups wait at the gate for the next one.
    private func reached(_ reads: Int, _ scripted: ScriptedHub, _ gate: Gate) async -> Bool {
        await eventually {
            let count = await scripted.count("tab")
            let waiting = await gate.waitingCount
            return count == reads && waiting == 1
        }
    }

    @Test func anEventReadsAtOnceThenAfterOneAndAHalfAndFourSeconds() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model) = try await ready(scripted, fake: fake)
        let gate = Gate()
        model.followUpSleep = { await gate.wait($0) }
        model.readAfterEvent()
        #expect(await reached(1, scripted, gate))
        #expect(await gate.asked == [.milliseconds(1500)], "the second read waits 1.5 s")
        await gate.openAll()
        #expect(await reached(2, scripted, gate))
        #expect(await gate.asked == [.milliseconds(1500), .milliseconds(2500)], "the third is 4 s after the event")
        await gate.openAll()
        await model.followUp?.value
        #expect(await scripted.count("tab") == 3)
        #expect(model.document != nil)
    }

    @Test func aNewerForcedReadSupersedesTheReadsToCome() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model) = try await ready(scripted, fake: fake)
        let gate = Gate()
        model.followUpSleep = { await gate.wait($0) }
        model.readAfterEvent()
        #expect(await reached(1, scripted, gate))
        let pending = model.followUp
        await model.load(force: true)
        #expect(await scripted.count("tab") == 2, "the pull's own read")
        await gate.openAll()
        await pending?.value
        #expect(await scripted.count("tab") == 2, "the follow-ups are gone")
    }

    @Test func aScreenThatGoesAwayCancelsTheReadsToCome() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model) = try await ready(scripted, fake: fake)
        let gate = Gate()
        model.followUpSleep = { await gate.wait($0) }
        model.readAfterEvent()
        #expect(await reached(1, scripted, gate))
        let pending = model.followUp
        model.cancelFollowUps()
        #expect(model.followUp == nil)
        await gate.openAll()
        await pending?.value
        #expect(await scripted.count("tab") == 1)
    }

    @Test func aSecondEventRestartsTheSchedule() async throws {
        let fake = FakeHub(scenario: .default, stepUpFresh: true)
        let scripted = ScriptedHub(fake)
        let (_, model) = try await ready(scripted, fake: fake)
        model.followUpSleep = { _ in }
        model.readAfterEvent()
        await model.followUp?.value
        #expect(await scripted.count("tab") == 3)
        model.readAfterEvent()
        await model.followUp?.value
        #expect(await scripted.count("tab") == 6, "three more reads, not a pile of old ones")
    }

    // MARK: The confirmation's closing

    @Test func closingASheetIsCountedAndClosingNothingIsNot() async throws {
        let app = try await ConfirmSheetModelTests.make()
        #expect(app.center.closedCount == 0)
        app.center.close()
        #expect(app.center.closedCount == 0, "no sheet was open")
        _ = try await app.ask(.plain)
        app.center.close()
        #expect(app.center.closedCount == 1)
        #expect(app.center.sheet == nil)
    }
}
