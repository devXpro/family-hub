import Foundation
import HubKit
import Testing
import UIKit
@testable import FamilyHub

/// The screen viewer's rules (close codes, the module's state, refusals, waits) and its state machine.
@MainActor
@Suite("Screen viewer: the state machine")
struct LiveViewerModelTests {
    // MARK: The rules

    @Test func everyCloseCodeHasItsEnd() {
        func end(_ code: Int, _ reason: String = "", done: Bool = false, live: Bool = true) -> LiveEnd? {
            LiveRules.end(for: LiveClose(code: code, reason: reason), doneSent: done, wasLive: live)
        }
        #expect(end(4000) == .ended)
        #expect(end(4000, done: true) == .done)
        #expect(end(1000) == .ended)
        #expect(end(4001) == .expired)
        #expect(end(4002) == .replaced)
        #expect(end(4003) == .noAccess)
        #expect(end(4004, live: true) == .ended)
        #expect(end(4004, live: false) == .noAccess)
        #expect(end(4008, "idle") == .idle)
        #expect(end(4008, "flood") == .unavailable)
        #expect(end(4009) == .unavailable)
        // The hub stopping, a drop, anything else: a calm try again.
        for code in [1001, 1006, 1011, 1012, 4099] { #expect(end(code) == nil, "\(code)") }
    }

    @Test func theModulesStateEndsOnlyWithDoneOrEnded() {
        #expect(LiveRules.end(forState: LiveModuleState(state: "done")) == .done)
        #expect(LiveRules.end(forState: LiveModuleState(state: "ended")) == .ended)
        #expect(LiveRules.end(forState: LiveModuleState(state: "live")) == nil)
        #expect(LiveRules.end(forState: LiveModuleState(state: "waiting")) == nil)
        #expect(LiveRules.end(forState: LiveModuleState(state: "surprise")) == nil)
    }

    /// The module's `ended` with reason `idle` (the person's own screen closed for nobody using it) has its own card;
    /// any other reason keeps «Ассистент справился сам.» (FIXES-j1 2).
    @Test func theModulesEndedIdleHasItsOwnEnd() {
        #expect(LiveRules.end(forState: LiveModuleState(state: "ended", reason: "idle")) == .endedIdle)
        for reason in ["", "flood", "Idle", "The assistant left"] {
            #expect(LiveRules.end(forState: LiveModuleState(state: "ended", reason: reason)) == .ended, "\(reason)")
        }
        #expect(LiveRules.end(forState: LiveModuleState(state: "done", reason: "idle")) == .done)
        #expect(!LiveEnd.endedIdle.reopens)
        // The grey pause glyph of the hub's own idle card (R7), not the ended card's stop.
        #expect(LiveEnd.endedIdle.symbol == "pause.circle")
        #expect(LiveEnd.idle.symbol == "pause.circle")
        #expect(LiveEnd.ended.symbol == "stop.circle")
    }

    @Test func theModulesEndedIdleStaysAcrossItsClose() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emitMeta()
        #expect(await eventually { model.phase == .live })
        line.emit(.message(.state(LiveModuleState(state: "ended", reason: "idle"))))
        line.close(code: 4000, reason: "over")
        #expect(await eventually { model.phase == .over(.endedIdle) })
    }

    @Test func aRefusedUpgradeIsNoAccessAndTheRestIsTriedAgain() {
        #expect(LiveRules.end(forOpenError: HubError(code: .forbidden, status: 403)) == .noAccess)
        #expect(LiveRules.end(forOpenError: HubError(code: .notFound, status: 404)) == .noAccess)
        #expect(LiveRules.end(forOpenError: HubError.offline) == nil)
        #expect(LiveRules.end(forOpenError: HubError.unreachable()) == nil)
        #expect(LiveRules.end(forOpenError: HubError(code: .rateLimited, status: 429)) == nil)
    }

    @Test func waitsGrowToFifteenSecondsAndHonourRetryAfter() {
        #expect((1...7).map { LiveRules.retryDelay(attempt: $0) } == [1, 2, 4, 8, 15, 15, 15].map { .seconds($0) })
        #expect(LiveRules.retryDelay(attempt: 1, after: HubError(code: .rateLimited, status: 429, retryAfter: 9))
            == .seconds(9))
        #expect(LiveRules.retryDelay(attempt: 1, after: HubError(code: .rateLimited, status: 429, retryAfter: 600))
            == .seconds(60))
    }

    // MARK: The machine

    @Test func metaMakesItLiveAndAFrameShows() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.hello = .hello(width: 402, height: 874, scale: 3)
        model.start()
        #expect(model.phase == .connecting)
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emitMeta()
        #expect(await eventually { model.phase == .live })
        #expect(model.meta?.title == "Sklep Przykład — logowanie")
        line.emit(.message(.frame(FakeLiveFrameJPEG.data)))
        #expect(await eventually { model.frame?.width == 1280 })
        #expect(await eventually { line.sent == [.hello(width: 402, height: 874, scale: 3)] })
        model.stop()
        #expect(line.closed)
    }

    /// The words card is the hub's first `session` message, as it came; later ones change nothing (UI0 §7.7).
    @Test func theWordsAreTheFirstSessionTitle() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let first = try #require(opener.last)
        #expect(model.words == nil)
        first.emit(.message(.session(title: "Ваш ассистент говорит: «Решите капчу»")))
        first.emitMeta()
        #expect(await eventually { model.phase == .live })
        #expect(model.words == "Ваш ассистент говорит: «Решите капчу»")
        first.emit(.message(.session(title: "Something else")))
        // A reconnect gets the hub's session again: the words stay.
        first.close(code: LiveClose.abnormal)
        #expect(await eventually { opener.attempts == 2 })
        opener.last?.emit(.message(.session(title: "Another title")))
        opener.last?.emitMeta()
        #expect(await eventually { model.phase == .live })
        #expect(model.words == "Ваш ассистент говорит: «Решите капчу»")
    }

    @Test func anEmptySessionTitleShowsNoWords() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        opener.last?.emit(.message(.session(title: "")))
        opener.last?.emit(.message(.session(title: "late")))
        opener.last?.emitMeta()
        #expect(await eventually { model.phase == .live })
        #expect(model.words == nil)
    }

    @Test func endsByCloseCode() async throws {
        let cases: [(Int, String, LiveEnd)] = [(4000, "", .ended), (4001, "", .expired), (4002, "", .replaced),
                                               (4003, "", .noAccess), (4008, "idle", .idle), (4009, "", .unavailable),
                                               (4004, "", .ended)]
        for (code, reason, end) in cases {
            let opener = ManualLiveOpener()
            let model = LiveTests.model(opener)
            model.start()
            #expect(await eventually { opener.last != nil })
            let line = try #require(opener.last)
            line.emitMeta()
            #expect(await eventually { model.phase == .live })
            line.close(code: code, reason: reason)
            #expect(await eventually { model.phase == .over(end) }, "\(code)")
            // An end never reconnects by itself.
            try await Task.sleep(for: .milliseconds(80))
            #expect(opener.attempts == 1, "\(code)")
        }
    }

    @Test func anUnknownSessionBeforeAnyMetaIsNoAccess() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        opener.last?.close(code: 4004)
        #expect(await eventually { model.phase == .over(.noAccess) })
    }

    @Test func theModulesDoneStateEndsIt() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emitMeta()
        line.emit(.message(.state(LiveModuleState(state: "done"))))
        #expect(await eventually { model.phase == .over(.done) })
        #expect(await eventually { line.closed })
    }

    /// «Готово»: done goes to the module, the card shows at once, and the module's close keeps it done.
    @Test func doneSendsDoneAndShowsTheCardAtOnce() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emitMeta()
        #expect(await eventually { model.acceptsInput })
        model.done()
        #expect(model.phase == .over(.done))
        #expect(await eventually { line.sent.contains(.done) })
        line.close(code: 4000, reason: "over")
        try await Task.sleep(for: .milliseconds(50))
        #expect(model.phase == .over(.done))
        #expect(opener.attempts == 1)
    }

    /// The module never closes after «Готово»: the viewer lets the line go after the grace.
    @Test func doneLetsTheLineGoAfterTheGrace() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emitMeta()
        #expect(await eventually { model.acceptsInput })
        model.done()
        #expect(await eventually { line.closed })
    }

    @Test func aDropReconnectsCalmlyAndKeepsThePicture() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let first = try #require(opener.last)
        first.emitMeta()
        first.emit(.message(.frame(FakeLiveFrameJPEG.data)))
        #expect(await eventually { model.frame != nil && model.phase == .live })
        first.close(code: LiveClose.abnormal)
        #expect(await eventually { model.phase == .reconnecting })
        #expect(model.frame != nil)
        #expect(!model.acceptsInput)
        #expect(await eventually { opener.attempts == 2 })
        opener.last?.emitMeta()
        #expect(await eventually { model.phase == .live })
    }

    @Test func theHubStoppingIsADropToo() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        opener.last?.emitMeta()
        #expect(await eventually { model.phase == .live })
        opener.last?.close(code: LiveClose.goingAway)
        #expect(await eventually { opener.attempts == 2 })
    }

    @Test func failedUpgradesAreTriedAgainUntilOneOpens() async throws {
        let opener = ManualLiveOpener()
        opener.results = [.failure(HubError.offline), .failure(HubError.unreachable())]
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.attempts == 3 })
        #expect(model.phase == .connecting)
        opener.last?.emitMeta()
        #expect(await eventually { model.phase == .live })
    }

    @Test func aForbiddenUpgradeIsNoAccess() async throws {
        let opener = ManualLiveOpener()
        opener.results = [.failure(HubError(code: .forbidden, status: 403))]
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { model.phase == .over(.noAccess) })
        #expect(opener.attempts == 1)
    }

    /// Signing in again did not happen: the viewer closes (the root shows the sign-in).
    @Test func aCancelledSignInClosesTheViewer() async throws {
        let opener = ManualLiveOpener()
        opener.results = [.failure(CancellationError())]
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { model.closes })
    }

    @Test func theBackgroundClosesTheLineAndTheForegroundOpensItAgain() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let first = try #require(opener.last)
        first.emitMeta()
        #expect(await eventually { model.phase == .live })
        model.enterBackground()
        #expect(first.closed)
        #expect(model.phase == .reconnecting)
        try await Task.sleep(for: .milliseconds(80))
        #expect(opener.attempts == 1)
        model.enterForeground()
        #expect(await eventually { opener.attempts == 2 })
        opener.last?.emitMeta()
        #expect(await eventually { model.phase == .live })
    }

    @Test func anEndStaysOverAcrossTheBackground() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        opener.last?.close(code: 4001)
        #expect(await eventually { model.phase == .over(.expired) })
        model.enterBackground()
        model.enterForeground()
        try await Task.sleep(for: .milliseconds(80))
        #expect(model.phase == .over(.expired))
        #expect(opener.attempts == 1)
    }

    /// «Открыть здесь»: the card goes and the viewer opens the session again (the other device is replaced).
    @Test func openHereReconnects() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        opener.last?.emitMeta()
        opener.last?.close(code: 4002)
        #expect(await eventually { model.phase == .over(.replaced) })
        model.reopen()
        #expect(model.phase == .connecting || model.phase == .reconnecting)
        #expect(await eventually { opener.attempts == 2 })
        opener.last?.emitMeta()
        #expect(await eventually { model.phase == .live })
    }

    @Test func onlyTheReopeningEndsReopen() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        opener.last?.close(code: 4001)
        #expect(await eventually { model.phase == .over(.expired) })
        model.reopen()
        try await Task.sleep(for: .milliseconds(50))
        #expect(model.phase == .over(.expired))
        #expect(opener.attempts == 1)
    }

    // MARK: The input

    @Test func inputGoesInOrderOnlyWhileLive() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        model.tap(x: 0.1, y: 0.1)
        model.text = "early"
        model.sendText()
        line.emitMeta()
        #expect(await eventually { model.acceptsInput })
        model.tap(x: 0.53, y: 0.21)
        model.scroll(x: 0.5, y: 0.5, dx: 0, dy: 120)
        model.scroll(x: 0.5, y: 0.5, dx: 0, dy: 0)
        model.text = "4821 09"
        model.sendText()
        #expect(model.text.isEmpty)
        #expect(await eventually { line.sent.count >= 4 })
        try await Task.sleep(for: .milliseconds(50))
        // Nothing from before the screen was live: the early tap and text went nowhere.
        #expect(line.sent == [.pointer(.down, x: 0.53, y: 0.21), .pointer(.up, x: 0.53, y: 0.21),
                              .wheel(x: 0.5, y: 0.5, dx: 0, dy: 120), .text("4821 09")])
    }

    @Test func textOverTheLimitCannotBeSent() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        opener.last?.emitMeta()
        #expect(await eventually { model.acceptsInput })
        model.text = String(repeating: "ж", count: LiveWire.maxTextInput)
        #expect(!model.canSendText)
        model.sendText()
        #expect(!model.text.isEmpty)
        model.text = ""
        #expect(!model.canSendText)
    }
}

/// A JPEG of the fake hub's page (HubKit's own frame), for the frame tests.
enum FakeLiveFrameJPEG {
    static let data: Data = {
        let size = CGSize(width: 1280, height: 800)
        let image = UIGraphicsImageRenderer(size: size, format: {
            let f = UIGraphicsImageRendererFormat()
            f.scale = 1
            return f
        }()).image { ctx in
            UIColor.systemGray5.setFill()
            ctx.fill(CGRect(origin: .zero, size: size))
        }
        return image.jpegData(compressionQuality: 0.6)!
    }()
}
