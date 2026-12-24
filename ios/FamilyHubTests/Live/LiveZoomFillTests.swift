import Foundation
import HubKit
import SwiftUI
import Testing
import UIKit
@testable import FamilyHub

/// The picture over the whole free area (W0 follow-up): at zoom 1 aspect-fit and centred with content insets, zoomed it
/// fills the area; taps map exactly through the zoom and the pan in control and go nowhere in watch; a new area (a
/// rotation) fits it again at zoom 1. Both modes in both orientations.
@MainActor
@Suite("Screen viewer: the picture fills the free area")
struct LiveZoomFillTests {
    /// The free area of a phone in portrait (402 wide) and in landscape (750 × 270 between the safe areas and bars).
    /// Nonisolated: `@Test(arguments:)` reads them outside the main actor.
    nonisolated static let portrait = CGSize(width: 402, height: 520)
    nonisolated static let landscape = CGSize(width: 750, height: 270)

    /// A scroll view over `area`, a 1280 × 800 page, the viewer's 8 pt margin; `control` sends taps and scrolls.
    static func view(_ area: CGSize, control: Bool) -> (LiveFrameScrollView, Recorder) {
        let v = LiveFrameScrollView(frame: CGRect(origin: .zero, size: area))
        v.pageSize = CGSize(width: 1280, height: 800)
        v.fitMargin = 8
        v.sendsInput = control
        let r = Recorder()
        v.onTap = { r.taps.append($0) }
        v.onScroll = { _, _ in r.scrolls += 1 }
        v.onMiss = { r.misses += 1 }
        v.layoutIfNeeded()
        return (v, r)
    }

    final class Recorder {
        var taps: [CGPoint] = []
        var scrolls = 0
        var misses = 0
    }

    static func close(_ a: CGPoint?, _ b: CGPoint, _ tolerance: CGFloat = 0.002) -> Bool {
        guard let a else { return false }
        return abs(a.x - b.x) < tolerance && abs(a.y - b.y) < tolerance
    }

    static func close(_ a: CGFloat, _ b: CGFloat) -> Bool { abs(a - b) < 0.01 }

    @Test func atZoomOneThePictureIsFittedAndCentred() {
        // Portrait: as wide as the area less the margins, centred in the height.
        let (p, _) = Self.view(Self.portrait, control: true)
        #expect(Self.close(p.imageView.frame.width, 386))
        #expect(Self.close(p.imageView.frame.height, 241.25))
        #expect(Self.close(p.contentInset.left, 8))
        #expect(Self.close(p.contentInset.top, (520 - 241.25) / 2))
        // Landscape: as tall as the area less the margins, centred in the width.
        let (l, _) = Self.view(Self.landscape, control: true)
        #expect(Self.close(l.imageView.frame.height, 254))
        #expect(Self.close(l.imageView.frame.width, 406.4))
        #expect(Self.close(l.contentInset.top, 8))
        #expect(Self.close(l.contentInset.left, (750 - 406.4) / 2))
        // The landscape picture is taller than the portrait one.
        #expect(l.imageView.frame.height > p.imageView.frame.height)
    }

    @Test(arguments: [LiveZoomFillTests.portrait, LiveZoomFillTests.landscape])
    func atZoomOneAPointMapsToThePageAndTheMarginsAreNoPage(area: CGSize) {
        let (v, _) = Self.view(area, control: true)
        let f = v.convert(v.imageView.bounds, from: v.imageView)
        #expect(Self.close(v.pagePoint(at: CGPoint(x: f.midX, y: f.midY)), CGPoint(x: 0.5, y: 0.5)))
        #expect(Self.close(v.pagePoint(at: CGPoint(x: f.minX + f.width * 0.25, y: f.minY + f.height * 0.75)),
                           CGPoint(x: 0.25, y: 0.75)))
        #expect(v.pagePoint(at: CGPoint(x: f.minX - 4, y: f.midY)) == nil)
        #expect(v.pagePoint(at: CGPoint(x: f.midX, y: f.minY - 4)) == nil)
    }

    /// Zoomed, the picture fills the whole area (no insets left), and a point maps through the zoom and the pan.
    @Test(arguments: [LiveZoomFillTests.portrait, LiveZoomFillTests.landscape])
    func zoomedThePictureFillsTheAreaAndTapsMapThroughIt(area: CGSize) {
        let (v, _) = Self.view(area, control: true)
        v.setZoomScale(2.5, animated: false)
        #expect(v.isZoomed)
        #expect(v.contentSize.height >= area.height)
        #expect(v.contentSize.width >= area.width)
        #expect(v.contentInset == .zero)
        v.contentOffset = CGPoint(x: 120, y: 40)
        // The view's own coordinates start at its offset.
        let at = CGPoint(x: 120 + area.width / 2, y: 40 + area.height / 2)
        let expected = CGPoint(x: at.x / v.contentSize.width, y: at.y / v.contentSize.height)
        #expect(Self.close(v.pagePoint(at: at), expected))
    }

    /// Control: a tap clicks the page's point, zoomed or not; at rest zoom one finger scrolls the page.
    @Test(arguments: [LiveZoomFillTests.portrait, LiveZoomFillTests.landscape])
    func inControlTapsClickAndOneFingerScrolls(area: CGSize) {
        let (v, r) = Self.view(area, control: true)
        let f = v.convert(v.imageView.bounds, from: v.imageView)
        v.tap(at: CGPoint(x: f.midX, y: f.midY))
        #expect(r.taps.count == 1)
        #expect(Self.close(r.taps.first, CGPoint(x: 0.5, y: 0.5)))
        #expect(v.scrollsPage)
        v.setZoomScale(2.5, animated: false)
        let at = CGPoint(x: v.contentOffset.x + 10, y: v.contentOffset.y + 10)
        v.tap(at: at)
        #expect(r.taps.count == 2)
        #expect(Self.close(r.taps.last, CGPoint(x: at.x / v.contentSize.width, y: at.y / v.contentSize.height)))
        // Zoomed, one finger pans the picture instead.
        #expect(!v.scrollsPage)
    }

    /// Watch: the zoom and the pan work the same, and nothing goes to the page.
    @Test(arguments: [LiveZoomFillTests.portrait, LiveZoomFillTests.landscape])
    func inWatchZoomWorksAndNothingGoesToThePage(area: CGSize) {
        let (v, r) = Self.view(area, control: false)
        let f = v.convert(v.imageView.bounds, from: v.imageView)
        v.tap(at: CGPoint(x: f.midX, y: f.midY))
        #expect(!v.scrollsPage)
        v.setZoomScale(2.5, animated: false)
        #expect(v.isZoomed)
        #expect(v.contentInset == .zero)
        #expect(v.panGestureRecognizer.isEnabled, "a zoomed picture pans")
        v.tap(at: CGPoint(x: v.contentOffset.x + 10, y: v.contentOffset.y + 10))
        #expect(!v.scrollsPage)
        #expect(r.taps.isEmpty)
        #expect(r.scrolls == 0)
        // A tap beside the picture is a miss in both modes (it drops the keyboard).
        v.setZoomScale(1, animated: false)
        let g = v.convert(v.imageView.bounds, from: v.imageView)
        v.tap(at: CGPoint(x: g.minX - 4, y: g.midY))
        #expect(r.misses == 1)
    }

    /// A rotation is a new area: back to zoom 1, the picture fitted to it.
    @Test func aRotationFitsThePictureAgainAtZoomOne() {
        let (v, _) = Self.view(Self.portrait, control: false)
        v.setZoomScale(2.5, animated: false)
        v.frame = CGRect(origin: .zero, size: Self.landscape)
        v.layoutIfNeeded()
        #expect(!v.isZoomed)
        #expect(Self.close(v.imageView.frame.height, 254))
        #expect(Self.close(v.contentInset.left, (750 - 406.4) / 2))
        // A new page size (the module's `meta`) fits it again too.
        v.pageSize = CGSize(width: 800, height: 800)
        v.layoutIfNeeded()
        #expect(Self.close(v.imageView.frame.width, 254))
    }

    /// Only the viewer turns: the app is portrait otherwise.
    @Test func landscapeOnlyWhileTheViewerIsUp() {
        #expect(OrientationLock.mask == .portrait)
        OrientationLock.allowLandscape(true)
        #expect(OrientationLock.mask.contains(.landscapeLeft))
        #expect(OrientationLock.mask.contains(.landscapeRight))
        #expect(OrientationLock.mask.contains(.portrait))
        OrientationLock.allowLandscape(false)
        #expect(OrientationLock.mask == .portrait)
    }
}

/// The bottom bar keeps one height in watch and in control, so the frame does not jump when the person takes control,
/// hands it back, or the assistant hands off; in portrait and in landscape.
@MainActor
@Suite("Screen viewer: the words slot keeps its height")
struct LiveSlotHeightTests {
    private struct Host: View {
        let model: LiveViewerModel
        @FocusState var typing: Bool
        var body: some View { LiveBottomBar(model: model, typing: $typing) }
    }

    private func height(_ model: LiveViewerModel, compact: Bool) -> CGFloat {
        let host = UIHostingController(rootView: Host(model: model)
            .environment(\.verticalSizeClass, compact ? .compact : .regular))
        let width: CGFloat = compact ? 750 : 402
        return host.sizeThatFits(in: CGSize(width: width, height: .greatestFiniteMagnitude)).height
    }

    @Test(arguments: [false, true])
    func watchTakeHandoffAndBackKeepOneHeight(compact: Bool) async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emit(.message(.session(title: "")))
        line.emitMeta()
        line.emitState("watching")
        #expect(await eventually { model.watching })
        let watching = height(model, compact: compact)
        #expect(watching > 40)

        model.take()
        line.emitState("live")
        #expect(await eventually { model.controlLine == .youControl })
        #expect(abs(height(model, compact: compact) - watching) < 0.5, "take")

        model.done()
        line.emitState("watching")
        #expect(await eventually { model.watching })
        #expect(abs(height(model, compact: compact) - watching) < 0.5, "back to watch")

        line.emitState("live", reason: "handoff")
        #expect(await eventually { model.controlLine == .handoff })
        #expect(abs(height(model, compact: compact) - watching) < 0.5, "hand-off")
    }

    @Test func theZoomWorksInWatchAndInControl() async throws {
        let opener = ManualLiveOpener()
        let model = LiveTests.model(opener)
        model.start()
        #expect(await eventually { opener.last != nil })
        let line = try #require(opener.last)
        line.emitMeta()
        line.emitState("watching")
        #expect(await eventually { model.watching })
        #expect(model.zoomable)
        #expect(!model.acceptsInput)
        model.take()
        line.emitState("live")
        #expect(await eventually { model.acceptsInput })
        #expect(model.zoomable)
        line.close(code: LiveClose.expired)
        #expect(await eventually { model.phase.isOver })
        #expect(!model.zoomable)
    }
}
