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
        return (app, ModuleTabModel(moduleID: "school", label: "Diary", hub: hub, app: app.model, language: "en"))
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
        await model.load(force: true)
        #expect(await scripted.count("tab") == 1, "the second asks wait, they do not pile up")
        await scripted.release("tab")
        await first.value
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
        await model.load()
        await scripted.release("tab")
        await first.value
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
