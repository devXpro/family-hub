import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The watch mode of the screen viewer (docs/CONTRACT.md "Live"; W0): the module's `watching` makes the screen
/// view-only, «Взять управление» sends `take` and switches to control on `live`, «Готово» on a screen that started in
/// watch goes back to watch on `watching`, and `live` with `handoff` is control plus the hub's line.
@MainActor
@Suite("Screen viewer: the watch mode")
struct LiveWatchModelTests {
    /// A viewer whose line got `meta` and the module's `watching`.
    private func watching() async throws -> (LiveViewerModel, ManualLiveOpener, ManualLiveConnection) {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emit(.message(.session(title: "")))
        line.emitMeta(state: "watching")
        #expect(await eventually { model.watching })
        return (model, opener, line)
    }

    @Test func theModulesStateSaysTheMode() {
        #expect(LiveRules.mode(forState: LiveModuleState(state: "watching")) == .watching)
        #expect(LiveRules.mode(forState: LiveModuleState(state: "live")) == .control)
        #expect(LiveRules.mode(forState: LiveModuleState(state: "live", reason: "handoff")) == .control)
        for word in ["waiting", "surprise", "Watching", "done", "ended"] {
            #expect(LiveRules.mode(forState: LiveModuleState(state: word)) == nil, "\(word)")
        }
        // `watching` is no end.
        #expect(LiveRules.end(forState: LiveModuleState(state: "watching")) == nil)
    }

    /// While watching nothing of the person's goes: no tap, scroll, text or «Готово».
    @Test func watchingSendsNoInput() async throws {
        let (model, _, line) = try await watching()
        #expect(model.phase == .live)
        #expect(model.mode == .watching)
        #expect(!model.acceptsInput)
        #expect(model.canTake)
        #expect(model.words == nil)
        #expect(model.controlLine == nil)
        model.tap(x: 0.5, y: 0.5)
        model.scroll(x: 0.5, y: 0.5, dx: 0, dy: 120)
        model.type("4821 09")
        model.press(.enter)
        // Never the keyboard in watch: not by the module's focus, not by hand.
        line.emit(.message(.focus(LiveFocus(editable: true, kind: .email, rect: CGRect(x: 0.2, y: 0.2, width: 0.3,
                                                                                         height: 0.05)))))
        model.showKeyboard()
        model.done()
        try await Task.sleep(for: .milliseconds(150))
        #expect(line.sent.isEmpty)
        #expect(!model.keyboard && model.focus == nil && !model.showsStick)
        #expect(model.phase == .live)
        #expect(!line.closed)
    }

    /// Watch → «Взять управление» → control on `live` → «Готово» → watch on `watching`, all on one line.
    @Test func takeThenDoneReturnsToWatch() async throws {
        let (model, opener, line) = try await watching()
        model.take()
        #expect(model.taking)
        #expect(!model.canTake)
        model.take()
        #expect(await eventually { line.sent == [.take] })
        // Still view-only until the module answers.
        #expect(!model.acceptsInput)
        line.emitState("live")
        #expect(await eventually { model.mode == .control })
        #expect(!model.watching)
        #expect(!model.taking)
        #expect(!model.handoff)
        #expect(model.acceptsInput)
        // The hub's line with the «i»: the person drives, the assistant waits for «Готово».
        #expect(model.controlLine == .youControl)
        model.tap(x: 0.25, y: 0.75)
        model.done()
        // No card: the viewer stays and input stops until the module hands the page back.
        #expect(model.phase == .live)
        #expect(model.handingBack)
        #expect(!model.acceptsInput)
        model.tap(x: 0.1, y: 0.1)
        #expect(await eventually { line.sent.count == 4 })
        line.emitState("watching")
        #expect(await eventually { model.watching })
        #expect(!model.handingBack)
        #expect(model.canTake)
        #expect(model.controlLine == nil)
        // The grace of a control screen's «Готово» does not close a watch screen's line.
        try await Task.sleep(for: .milliseconds(200))
        #expect(!line.closed)
        #expect(model.phase == .live)
        #expect(opener.attempts == 1)
        #expect(line.sent == [.take, .pointer(.down, x: 0.25, y: 0.75), .pointer(.up, x: 0.25, y: 0.75), .done])
        // And again.
        model.take()
        line.emitState("live")
        #expect(await eventually { model.acceptsInput })
    }

    /// A hand-off while watching: control plus the hub's line; «Готово» goes back to watch, and the line goes.
    @Test func aHandOffWhileWatchingIsControlWithTheLine() async throws {
        let (model, _, line) = try await watching()
        line.emitState("live", reason: "handoff")
        #expect(await eventually { model.mode == .control })
        #expect(model.handoff)
        #expect(model.acceptsInput)
        #expect(model.controlLine == .handoff)
        // The module's string is never shown: only the known token turns the line on.
        line.emitState("live", reason: "Please solve the captcha")
        try await Task.sleep(for: .milliseconds(50))
        #expect(model.handoff)
        model.done()
        line.emitState("watching")
        #expect(await eventually { model.watching })
        #expect(!model.handoff)
        #expect(model.controlLine == nil)
    }

    /// Only `handoff` is the known reason: another one is plain control, with no line.
    @Test func anUnknownReasonOfLiveShowsNoLine() async throws {
        let (model, _, line) = try await watching()
        line.emitState("live", reason: "assistant needs you")
        #expect(await eventually { model.mode == .control })
        #expect(!model.handoff)
        #expect(model.controlLine == .youControl)
    }

    /// Words the app does not know keep the mode (today's behaviour for unknown states).
    @Test func unknownStatesKeepWatching() async throws {
        let (model, _, line) = try await watching()
        line.emitState("waiting")
        line.emitState("surprise", reason: "handoff")
        try await Task.sleep(for: .milliseconds(50))
        #expect(model.watching)
        #expect(!model.acceptsInput)
        #expect(model.phase == .live)
    }

    /// A screen that started as control (a hand-off) keeps today's «Готово»: the done card at once.
    @Test func aControlScreensDoneEndsAsToday() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emitMeta(state: nil)
        line.emitState("live", reason: "handoff")
        #expect(await eventually { model.acceptsInput })
        #expect(model.controlLine == .handoff)
        model.done()
        #expect(model.phase == .over(.done))
        // The bar keeps what it said, drawn empty: the end moves nothing.
        #expect(model.controlLine == .handoff && LiveBottomBar.shows(model))
        #expect(await eventually { line.closed })
    }

    /// Today's control screen has no hub line: its words card is the session's title.
    @Test func aPlainControlScreenHasNoLine() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emitMeta()
        #expect(await eventually { model.acceptsInput })
        #expect(model.controlLine == nil)
        #expect(!model.watchScreen)
    }

    /// The module closing the session after a watch screen's «Готово» is the done card.
    @Test func aCloseAfterAWatchDoneIsDone() async throws {
        let (model, _, line) = try await watching()
        model.take()
        line.emitState("live")
        #expect(await eventually { model.acceptsInput })
        model.done()
        line.close(code: LiveClose.ended, reason: "over")
        #expect(await eventually { model.phase == .over(.done) })
    }

    /// Back in watch, a later close is what it says, not a done.
    @Test func aCloseWhileWatchingAgainIsEnded() async throws {
        let (model, _, line) = try await watching()
        model.take()
        line.emitState("live")
        #expect(await eventually { model.acceptsInput })
        model.done()
        line.emitState("watching")
        #expect(await eventually { model.watching })
        line.close(code: LiveClose.ended, reason: "over")
        #expect(await eventually { model.phase == .over(.ended) })
    }

    /// A drop while watching keeps watch through the reconnect: no input, and «Взять управление» waits for the line.
    @Test func aDropKeepsWatchAndTakeWaitsForTheLine() async throws {
        let (model, opener, first) = try await watching()
        model.take()
        first.close(code: LiveClose.abnormal)
        #expect(await eventually { model.phase == .reconnecting })
        #expect(model.watching)
        #expect(!model.canTake)
        #expect(await eventually { opener.attempts == 2 })
        let second = try #require(opener.last)
        second.emitMeta(state: "watching")
        #expect(await eventually { model.phase == .live })
        // The new line: the old request may be lost, so the button is usable again; still view-only.
        #expect(model.watching)
        #expect(!model.taking)
        #expect(model.canTake)
        #expect(!model.acceptsInput)
        model.tap(x: 0.5, y: 0.5)
        try await Task.sleep(for: .milliseconds(50))
        #expect(second.sent.isEmpty)
    }
}
