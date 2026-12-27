import Foundation
import HubKit
import Testing
import UIKit
@testable import FamilyHub

/// LIVE-SPEC on the phone: «Вставить» sends the clipboard as ordered `paste` parts (at most 20 000 characters, said
/// honestly when cut),
/// the address bar's «Перейти» sends `navigate` with a bare host made https, ↻ sends `reload`, all only while the
/// person drives; the module's `notice` shows as a line that goes by itself, and its `tap` draws the agent's ripple.
@MainActor
@Suite("Screen viewer: paste, address, notices, ripples")
struct LivePasteAddressTests {
    /// A viewer in control: `meta` and `live` came.
    private func control() async throws -> (LiveViewerModel, ManualLiveConnection) {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.noticeTime = .milliseconds(200)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emitMeta()
        line.emitState("live")
        #expect(await eventually { model.acceptsInput })
        return (model, line)
    }

    private func watching() async throws -> (LiveViewerModel, ManualLiveConnection) {
        let (model, line) = try await control()
        line.emitState("watching")
        #expect(await eventually { model.watching })
        return (model, line)
    }

    // MARK: The address

    @Test func aBareHostGetsHTTPSAndASchemeStays() {
        #expect(LiveRules.address("4pda.to") == "https://4pda.to")
        #expect(LiveRules.address("  4pda.to/forum/index.php?showtopic=1 \n") == "https://4pda.to/forum/index.php?showtopic=1")
        #expect(LiveRules.address("localhost:8080/a") == "https://localhost:8080/a")
        #expect(LiveRules.address("https://shop.example.net/login") == "https://shop.example.net/login")
        #expect(LiveRules.address("HTTP://shop.example.net") == "HTTP://shop.example.net")
        #expect(LiveRules.address("about:blank") == "about:blank")
        #expect(LiveRules.address("javascript:alert(1)") == "javascript:alert(1)", "the module's rules refuse it")
        for nothing in ["", "   ", "\n", "two words", "a\tb"] {
            #expect(LiveRules.address(nothing) == nil, "\(nothing.debugDescription)")
        }
    }

    @Test func goSendsNavigateAndReloadSendsReload() async throws {
        let (model, line) = try await control()
        #expect(model.addressEditable)
        model.showKeyboard()
        model.editAddress(true)
        #expect(model.editingAddress)
        #expect(!model.keyboard, "the page's keyboard steps aside")
        #expect(!model.showsStick, "the stick steps aside while the address edits")
        model.navigate(" 4pda.to ")
        #expect(!model.editingAddress)
        model.reload()
        #expect(await eventually { line.sent == [.navigate("https://4pda.to"), .reload] })
        // Nothing for an empty address.
        model.editAddress(true)
        model.navigate("   ")
        #expect(!model.editingAddress)
        try await Task.sleep(for: .milliseconds(100))
        #expect(line.sent == [.navigate("https://4pda.to"), .reload])
    }

    /// A tap on the picture while the address edits cancels the edit and clicks nothing.
    @Test func aTapOnThePictureCancelsTheEdit() async throws {
        let (model, line) = try await control()
        model.editAddress(true)
        model.tap(x: 0.5, y: 0.5)
        #expect(!model.editingAddress)
        try await Task.sleep(for: .milliseconds(100))
        #expect(line.sent.isEmpty)
        model.tap(x: 0.5, y: 0.5)
        #expect(await eventually { line.sent.count == 2 })
    }

    /// Watch: the domain shows read-only; no edit, no ↻, no paste go.
    @Test func watchHasNoEditReloadOrPaste() async throws {
        let (model, line) = try await watching()
        #expect(!model.addressEditable)
        model.editAddress(true)
        #expect(!model.editingAddress)
        model.navigate("4pda.to")
        model.reload()
        model.paste("hello")
        try await Task.sleep(for: .milliseconds(150))
        #expect(line.sent.isEmpty)
        #expect(model.notice == nil)
    }

    /// The module switching to watch closes an open edit.
    @Test func watchClosesAnOpenEdit() async throws {
        let (model, line) = try await control()
        model.editAddress(true)
        line.emitState("watching")
        #expect(await eventually { model.watching })
        #expect(!model.editingAddress)
    }

    // MARK: Paste

    @Test func aShortPasteIsOnePart() async throws {
        let (model, line) = try await control()
        model.paste("Добрый день!")
        #expect(await eventually { line.sent == [.paste("Добрый день!", part: 1, parts: 1)] })
        #expect(model.notice == nil, "all of it went: the module's notice will say so")
        model.paste("")
        try await Task.sleep(for: .milliseconds(100))
        #expect(line.sent.count == 1)
    }

    /// A long post goes in ordered parts, each under the hub's 8 KiB, which together are the whole text.
    @Test func aLongPasteGoesInOrderedParts() async throws {
        let (model, line) = try await control()
        let post = String(repeating: "Текст поста на форуме. ", count: 600)
        model.paste(post)
        let parts = LiveInput.pasteParts(post).parts
        #expect(parts.count > 1)
        #expect(await eventually { line.sent == parts })
        #expect(parts.allSatisfy { ($0.json?.utf8.count ?? .max) < LiveWire.maxText })
        #expect(model.notice == nil)
    }

    /// Past 20 000 characters the rest is not sent, and the line says «n of m» at once.
    @Test func aPastePastTheCapSaysHowMuchWent() async throws {
        let (model, line) = try await control()
        model.paste(String(repeating: "ж", count: 25000))
        #expect(await eventually { !line.sent.isEmpty })
        #expect(model.notice?.notice == .pastePartial(n: 20000, of: 25000))
        // The module's answer to the last part counts what it got: still said of the whole clipboard.
        line.emit(.message(.notice(.pasteDone(n: 20000, of: 20000))))
        #expect(await eventually { model.notice?.notice == .pastePartial(n: 20000, of: 25000) && model.notice?.id == 2 })
        // The next, uncut paste is said as the module says it.
        model.paste("ok")
        line.emit(.message(.notice(.pasteDone(n: 2, of: 2))))
        #expect(await eventually { model.notice?.notice == .pasteDone(n: 2, of: 2) })
    }

    // MARK: Notices

    @Test func noticesShowAndGoByThemselves() async throws {
        let (model, line) = try await control()
        line.emit(.message(.notice(.addressRefused)))
        #expect(await eventually { model.notice?.notice == .addressRefused })
        let first = try #require(model.notice?.id)
        #expect(await eventually { model.notice == nil }, "gone after noticeTime")
        line.emit(.message(.notice(.nothingFocused)))
        #expect(await eventually { model.notice?.notice == .nothingFocused })
        #expect(try #require(model.notice?.id) > first)
        line.emit(.message(.notice(.navigateFailed)))
        #expect(await eventually { model.notice?.notice == .navigateFailed })
        line.emit(.message(.notice(.pastePartial(n: 150, of: 3000))))
        #expect(await eventually { model.notice?.notice == .pastePartial(n: 150, of: 3000) })
    }

    /// `paste_done` shows what it says («n of m»); one without its counts stays silent.
    @Test func pasteDoneShowsItsCounts() async throws {
        let (model, line) = try await control()
        line.emit(.message(.notice(.pasteDone(n: 0, of: 0))))
        line.emit(.message(.focus(.blur)))
        try await Task.sleep(for: .milliseconds(100))
        #expect(model.notice == nil)
        line.emit(.message(.notice(.pasteDone(n: 3000, of: 3000))))
        #expect(await eventually { model.notice?.notice == .pasteDone(n: 3000, of: 3000) })
    }

    @Test func theLinesWords() throws {
        #expect(LiveNoticeView.text(.pasteDone(n: 0, of: 0)) == nil)
        var done = try #require(LiveNoticeView.text(.pasteDone(n: 12, of: 12)))
        done.locale = Locale(identifier: "en_US")
        #expect(String(localized: done) == "Pasted 12 of 12 characters")
        var refused = try #require(LiveNoticeView.text(.addressRefused))
        refused.locale = Locale(identifier: "ru_RU")
        #expect(String(localized: refused) == "Этот адрес закрыт для браузера")
        var failed = try #require(LiveNoticeView.text(.navigateFailed))
        failed.locale = Locale(identifier: "ru_RU")
        #expect(String(localized: failed) == "Страница не открылась")
        failed.locale = Locale(identifier: "en_US")
        #expect(String(localized: failed) == "The page didn’t open")
        var empty = try #require(LiveNoticeView.text(.nothingFocused))
        empty.locale = Locale(identifier: "ru_RU")
        #expect(String(localized: empty) == "Нет поля для вставки — нажмите на поле")
        var partial = try #require(LiveNoticeView.text(.pastePartial(n: 15, of: 300)))
        partial.locale = Locale(identifier: "en_US")
        #expect(String(localized: partial) == "Pasted 15 of 300 characters")
        partial.locale = Locale(identifier: "ru_RU")
        #expect(String(localized: partial) == "Вставлено символов: 15 из 300")
    }

    /// The pill's dot: green live, orange after a hand-off, grey while «Взять управление» waits.
    @Test func theStatusDotFollowsTheScreen() async throws {
        let (model, line) = try await watching()
        #expect(model.statusDot == .live)
        model.take()
        #expect(model.statusDot == .waiting)
        line.emitState("live", reason: "handoff")
        #expect(await eventually { model.statusDot == .handoff })
    }

    // MARK: Ripples

    /// The agent's clicks: each `tap` is a new ripple (two at one point draw twice), in watch as in control; none
    /// once the screen is over.
    @Test func agentTapsCountUp() async throws {
        let (model, line) = try await watching()
        line.emit(.message(.tap(x: 0.42, y: 0.31)))
        #expect(await eventually { model.agentTap == LiveAgentTap(id: 1, x: 0.42, y: 0.31) })
        line.emit(.message(.tap(x: 0.42, y: 0.31)))
        #expect(await eventually { model.agentTap?.id == 2 })
        line.emitState("done")
        #expect(await eventually { model.phase.isOver })
        line.emit(.message(.tap(x: 0.1, y: 0.1)))
        try await Task.sleep(for: .milliseconds(100))
        #expect(model.agentTap?.id == 2)
    }

    /// A 2 pt ring, 0.3× → 1.6× of 44 pt over 350 ms; Reduce Motion: a still ring over 200 ms. Person blue, agent
    /// orange.
    @Test func rippleTiming() {
        let moving = LiveRules.ripple(reduceMotion: false)
        #expect(moving == LiveRipple.Style(fromScale: 0.3, toScale: 1.6, duration: 0.35))
        let still = LiveRules.ripple(reduceMotion: true)
        #expect(still == LiveRipple.Style(fromScale: 1, toScale: 1, duration: 0.2))
        #expect(LiveRipple.size == 44 && LiveRipple.stroke == 2)
        #expect(LiveRipple.personRGB == 0x0A84FF && LiveRipple.agentRGB == 0xFF9F0A)
    }

    /// The scroll view draws the person's ring at a tap in control only, and the agent's where the page point shows.
    @Test func theFrameDrawsRings() {
        let view = LiveFrameScrollView(frame: CGRect(x: 0, y: 0, width: 400, height: 300))
        view.setNeedsLayout()
        view.layoutIfNeeded()
        var taps = 0
        view.onTap = { _ in taps += 1 }
        view.sendsInput = false
        view.tap(at: CGPoint(x: 200, y: 150))
        #expect(view.drawn.person == 0 && taps == 0, "watch: no ring, no click")
        view.sendsInput = true
        view.tap(at: CGPoint(x: 200, y: 150))
        #expect(view.drawn.person == 1 && taps == 1)
        view.agentRipple(at: CGPoint(x: 0.5, y: 0.5))
        #expect(view.drawn.agent == 1)
        let rings = view.layer.sublayers?.compactMap { $0 as? CAShapeLayer } ?? []
        #expect(rings.count == 2)
        #expect(rings.allSatisfy { $0.lineWidth == 2 && $0.fillColor == nil })
        // The agent's ring sits at the page's centre on screen.
        let centre = view.imageView.convert(CGPoint(x: view.imageView.bounds.midX, y: view.imageView.bounds.midY),
                                            to: view)
        #expect(abs((rings.last?.position.x ?? 0) - centre.x) < 0.5)
        #expect(abs((rings.last?.position.y ?? 0) - centre.y) < 0.5)
    }
}
