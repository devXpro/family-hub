import Foundation
import HubKit
import SwiftUI
import Testing
@testable import FamilyHub

/// «Screen = one frame» for the screen viewer: what a line says first is shown in one turn, with the first picture; until
/// then nothing is known and nothing goes to the page; a reconnect and the end move nothing.
@MainActor
@Suite("Screen viewer: one frame")
struct LiveOneFrameTests {
    private func connected(defaults: UserDefaults? = nil, limit: Duration = .seconds(30)) async throws
        -> (LiveViewerModel, ManualLiveOpener, ManualLiveConnection) {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener, defaults: defaults)
        model.pictureLimit = limit
        model.start()
        #expect(await eventually { opener.last != nil })
        return (model, opener, try #require(opener.last))
    }

    private static func picture(_ line: ManualLiveConnection) { line.emit(.message(.frame(FakeLiveFrameJPEG.data))) }

    @Test func everythingTheLineSaysShowsWithTheFirstPicture() async throws {
        let (model, _, line) = try await connected()
        line.emit(.message(.session(title: "Solve the captcha")))
        line.emitMeta()
        try await Task.sleep(for: .milliseconds(60))
        #expect(model.phase == .connecting)
        #expect(model.words == nil && model.meta == nil && model.mode == nil && model.frame == nil)
        Self.picture(line)
        // One turn: the first look that finds it live finds everything.
        #expect(await eventually { model.phase == .live })
        #expect(model.words == "Solve the captcha" && model.meta != nil && model.mode == .control && model.frame != nil)
        #expect(model.acceptsInput && model.showsStick)
    }

    /// Between `meta` and `watching` the screen once took taps as control (bug 5 of the audit).
    @Test func nothingGoesToThePageBeforeItsModeIsKnown() async throws {
        let (model, _, line) = try await connected()
        line.emitMeta(state: nil)
        line.emit(.message(.focus(LiveFocus(editable: true, kind: .email))))
        try await Task.sleep(for: .milliseconds(60))
        #expect(!model.acceptsInput && !model.drives && !model.keyboard)
        model.tap(x: 0.5, y: 0.5)
        model.done()
        line.emitState("watching")
        Self.picture(line)
        #expect(await eventually { model.phase == .live })
        #expect(model.watching && !model.keyboard)
        #expect(line.sent.isEmpty)
    }

    /// No state within the limit: shown, with nothing of the person's until the module says who drives.
    @Test func aLateStateLeavesTheModeUnknown() async throws {
        let (model, _, line) = try await connected(limit: .milliseconds(30))
        line.emitMeta(state: nil)
        #expect(await eventually { model.phase == .live })
        #expect(model.mode == nil && !model.acceptsInput && !model.canTake && !LiveBottomBar.shows(model))
        line.emitState("watching")
        #expect(await eventually { model.watching })
    }

    @Test func anEndWaitsForNothing() async throws {
        let (model, _, line) = try await connected()
        line.emitMeta()
        line.close(code: LiveClose.expired)
        #expect(await eventually { model.phase == .over(.expired) })
        // What came before it goes with it: the card sits in the page's shape.
        #expect(model.meta != nil)
    }

    /// The pill, the bar, the stick's place and the picture stay while the line is away, and a changed mode comes with the
    /// new picture, so a screen that is watched again never takes a tap.
    @Test func aReconnectMovesNothing() async throws {
        let (model, opener, first) = try await connected()
        first.emit(.message(.session(title: "Solve the captcha")))
        first.emitMeta()
        Self.picture(first)
        #expect(await eventually { model.acceptsInput })
        let picture = model.frame
        first.close(code: LiveClose.abnormal)
        #expect(await eventually { model.phase == .reconnecting })
        #expect(model.drives && model.showsStick && model.zoomable && LiveBottomBar.shows(model))
        #expect(model.meta != nil && model.frame === picture && model.statusDot == .connecting)
        #expect(!model.acceptsInput)
        #expect(await eventually { opener.attempts == 2 })
        opener.last?.emitMeta(state: "watching")
        try await Task.sleep(for: .milliseconds(60))
        #expect(model.phase == .reconnecting && model.mode == .control && !model.acceptsInput)
        Self.picture(try #require(opener.last))
        #expect(await eventually { model.phase == .live })
        #expect(model.watching && model.statusDot == .live)
    }

    /// The end of a watched screen: the strip keeps its room.
    @Test func theEndOfAWatchedScreenKeepsItsBar() async throws {
        let (model, _, line) = try await connected()
        line.emitMeta(state: "watching")
        Self.picture(line)
        #expect(await eventually { model.watching })
        let host = UIHostingController(rootView: LiveBottomBar(model: model))
        let room = CGSize(width: 393, height: CGFloat.greatestFiniteMagnitude)
        let before = host.sizeThatFits(in: room).height
        line.emitState("ended")
        #expect(await eventually { model.phase.isOver })
        #expect(LiveBottomBar.shows(model))
        #expect(abs(host.sizeThatFits(in: room).height - before) < 0.5)
    }

    /// A page of another size: the picture in hand keeps its shape until the first one of the new.
    @Test func aNewPageSizeComesWithItsPicture() async throws {
        let (model, _, line) = try await connected()
        line.emitMeta(size: LiveSize(width: 390, height: 700))
        line.emit(.message(.frame(FakeLiveFrameJPEG.data)))
        #expect(await eventually { model.phase == .live })
        line.emit(.message(.meta(LiveMeta(size: LiveSize(width: 1280, height: 800), title: "B", url: "https://b.example"))))
        try await Task.sleep(for: .milliseconds(60))
        #expect(model.size == LiveSize(width: 390, height: 700) && model.meta?.title != "B")
        Self.picture(line)
        #expect(await eventually { model.size == LiveSize(width: 1280, height: 800) && model.meta?.title == "B" })
    }

    // MARK: The still bars

    /// The bars take the shape of the module's last screen: its size and its bar, never an address or a word.
    @Test func theLastShapeIsKeptWithoutAWord() async throws {
        let defaults = try #require(UserDefaults(suiteName: "live-shape-\(UUID().uuidString)"))
        let (model, _, line) = try await connected(defaults: defaults)
        #expect(model.last == nil)
        line.emit(.message(.session(title: "Solve the captcha")))
        line.emitMeta(title: "Shop", url: "https://shop.example.net/login", state: "live")
        Self.picture(line)
        #expect(await eventually { model.phase == .live })
        let kept = try #require(defaults.data(forKey: LiveShape.key("browser")))
        let text = String(decoding: kept, as: UTF8.self)
        #expect(!text.contains("shop") && !text.contains("Shop") && !text.contains("captcha"))
        #expect(LiveTests.model(ManualLiveOpener(), defaults: defaults).last
            == LiveShape(width: 1280, height: 800, bar: .words))
    }

    /// The still bar of a watched screen is as tall as the strip that replaces it.
    @Test(arguments: [false, true])
    func theStillStripIsAsTallAsTheRealOne(compact: Bool) async throws {
        let (model, _, line) = try await connected()
        line.emitMeta(state: "watching")
        Self.picture(line)
        #expect(await eventually { model.watching })
        func height(_ view: some View) -> CGFloat {
            let host = UIHostingController(rootView: view.environment(\.verticalSizeClass, compact ? .compact : .regular))
            return host.sizeThatFits(in: CGSize(width: compact ? 750 : 393, height: CGFloat.greatestFiniteMagnitude)).height
        }
        #expect(abs(height(LiveBottomBars(bar: .watching, compact: compact)) - height(LiveBottomBar(model: model))) < 1)
    }

    // MARK: The entry

    /// The tap opens the line, the old screen waits for the picture, and the viewer comes whole.
    @Test func theViewerComesWithItsFirstPicture() async throws {
        let hub = await LiveEntryTests.hub()
        let app = await TestApp.make([hub])
        await app.model.openLive(module: "browser", session: LiveEntryTests.session)
        let viewer = try #require(app.model.live)
        #expect(app.model.openingLive == nil)
        #expect(await eventually { viewer.phase == .live && viewer.frame != nil })
        #expect(await hub.liveOpens() == 1)
        // A second tap for the screen that shows opens no second line (it would close the first).
        await app.model.openLive(module: "browser", session: LiveEntryTests.session)
        #expect(app.model.live === viewer)
        #expect(await hub.liveOpens() == 1)
        app.model.live = nil
    }

    // MARK: Another person signs in meanwhile

    private func scripted() async throws -> (TestApp, ActiveHub, ScriptedHub, ManualLiveConnection) {
        let scripted = ScriptedHub(await LiveEntryTests.hub())
        let line = ManualLiveConnection()
        await scripted.answerLive(with: line)
        let app = await TestApp.make([scripted.base], scripted: [scripted])
        return (app, try #require(app.model.active), scripted, line)
    }

    /// The session ends while the old screen waits for the first picture: no viewer, no module, and the line is closed.
    @Test func aViewerThatOpensGoesWithItsPerson() async throws {
        let (app, hub, scripted, line) = try await scripted()
        let opening = Task {
            await app.model.openLive(module: "browser", session: LiveEntryTests.session, hold: .seconds(2))
        }
        #expect(await eventually { await scripted.count("openLive") == 1 })
        line.emitMeta()
        await hub.endSession(expired: true)
        await opening.value
        #expect(app.model.live == nil && app.model.openingLive == nil && app.model.opensService == nil)
        #expect(line.closed)
    }

    /// The line opens only after the person went: nobody takes it, so it is closed.
    @Test func aLineThatOpensTooLateIsClosed() async throws {
        let (_, hub, scripted, line) = try await scripted()
        await scripted.hold("openLive")
        let target = LiveTarget(origin: hub.origin, module: "browser", session: LiveEntryTests.session)
        let opening = Task { _ = try await ActiveHubLiveOpener(hub: hub).open(target) }
        #expect(await eventually { await scripted.waitingAtGate("openLive") == 1 })
        await hub.endSession(expired: true)
        await scripted.release("openLive")
        await #expect(throws: CancellationError.self) { try await opening.value }
        #expect(line.closed)
    }

    /// A module that says nothing: the cover comes after the hold, with its bars.
    @Test func aSilentScreenOpensAfterTheHold() async throws {
        let hub = await LiveEntryTests.hub()
        await hub.setLiveScript(.silent)
        let app = await TestApp.make([hub])
        let before = ContinuousClock.now
        await app.model.openLive(module: "browser", session: LiveEntryTests.session)
        #expect(app.model.live?.phase == .connecting)
        #expect(before.duration(to: .now) >= .milliseconds(250))
        app.model.live = nil
    }
}
