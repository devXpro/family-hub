import CoreImage
import HubKit
import SwiftUI
import UIKit

// The page's picture with the iPhone's own zoom (FORKS Part L: no viewport change mid-session, the zoom is local):
// a scroll view over the whole free area between the bars, whose content is the frame fitted into it. Pinch and
// double-tap zoom it, one finger pans it while zoomed, and a zoomed page uses the area's full height and width. In
// control a tap is a click at that point of the page, mapped through the zoom, and one finger at rest zoom scrolls the
// page (the contract's wheel); in watch the zoom and the pan work the same, and nothing goes to the page. While the
// phone's keyboard types into a page's field, the picture zooms and pans to keep that field above the keyboard.

/// The scroll view with the frame. Its bounds are the free area; at zoom 1 the picture is aspect-fit inside them less
/// `fitMargin` and centred with content insets, and any point maps to the page by the image view's own coordinates.
final class LiveFrameScrollView: UIScrollView, UIScrollViewDelegate, UIGestureRecognizerDelegate {
    let imageView = UIImageView()
    /// A tap at a point of the page, 0…1 over the frame.
    var onTap: ((CGPoint) -> Void)?
    /// A scroll of the page at a point (0…1), by page pixels.
    var onScroll: ((CGPoint, CGVector) -> Void)?
    /// A tap outside the picture (the area around it).
    var onMiss: (() -> Void)?
    /// The frame's size in page pixels (its aspect, and a scroll's distance). A new size fits the picture again.
    var pageSize = CGSize(width: 1280, height: 800) {
        didSet { if pageSize != oldValue { relayout() } }
    }
    /// The space kept around the picture at zoom 1.
    var fitMargin: CGFloat = 0 {
        didSet { if fitMargin != oldValue { relayout() } }
    }
    /// Taps and scrolls go to the page (control); off in watch, where only the local zoom and pan work.
    var sendsInput = true
    /// The picture's corner radius on screen, at any zoom.
    static let cornerRadius: CGFloat = 8
    /// The zoom a double tap goes to on its side (upright: `doubleTapScale`).
    static let doubleTapZoom: CGFloat = 2.5

    private let singleTap = UITapGestureRecognizer()
    private let doubleTap = UITapGestureRecognizer()
    private let scrollPan = UIPanGestureRecognizer()
    private var laidOutSize = CGSize.zero
    /// The scroll not sent yet, and when the last one went (at most 30 a second: the hub allows 60 inputs).
    private var pendingScroll = CGVector.zero
    private var lastScrollSent = Date.distantPast
    private var scrollAnchor = CGPoint.zero

    override init(frame: CGRect) {
        super.init(frame: frame)
        delegate = self
        minimumZoomScale = 1
        maximumZoomScale = 5
        bouncesZoom = true
        bounces = false
        showsHorizontalScrollIndicator = false
        showsVerticalScrollIndicator = false
        contentInsetAdjustmentBehavior = .never
        decelerationRate = .fast
        accessibilityIdentifier = "live.frame"
        imageView.contentMode = .scaleToFill
        imageView.isAccessibilityElement = true
        imageView.accessibilityTraits = [.image, .allowsDirectInteraction]
        imageView.layer.masksToBounds = true
        imageView.layer.cornerRadius = Self.cornerRadius
        imageView.layer.borderWidth = 0.5
        addSubview(imageView)
        #if DEBUG
        _ = probe
        #endif

        doubleTap.numberOfTapsRequired = 2
        doubleTap.addTarget(self, action: #selector(doubleTapped(_:)))
        addGestureRecognizer(doubleTap)
        singleTap.numberOfTapsRequired = 1
        singleTap.require(toFail: doubleTap)
        singleTap.addTarget(self, action: #selector(tapped(_:)))
        addGestureRecognizer(singleTap)
        scrollPan.maximumNumberOfTouches = 1
        scrollPan.delegate = self
        scrollPan.addTarget(self, action: #selector(panned(_:)))
        addGestureRecognizer(scrollPan)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override func layoutSubviews() {
        super.layoutSubviews()
        guard bounds.size != laidOutSize, bounds.width > 0, bounds.height > 0 else { return }
        // A new width (a rotation, a new page size) starts again at zoom 1. A new height only (take, «Готово», a
        // hand-off, the keyboard) re-fits once: zoomed, the scale and the page's point under the centre stay.
        let keep = isZoomed && laidOutSize.width == bounds.width
        let scale = zoomScale
        // The old area's centre: the bounds already have the new size, from the same origin.
        let oldCentre = CGPoint(x: bounds.minX + laidOutSize.width / 2, y: bounds.minY + laidOutSize.height / 2)
        let centrePoint = keep ? pagePoint(at: oldCentre) : nil
        laidOutSize = bounds.size
        zoomScale = 1
        let fitted = Self.fit(pageSize, in: bounds.size, margin: fitMargin)
        imageView.frame = CGRect(origin: .zero, size: fitted)
        contentSize = fitted
        centre()
        guard let centrePoint else {
            contentOffset = CGPoint(x: -contentInset.left, y: -contentInset.top)
            panGestureRecognizer.isEnabled = false
            if let field { show(field: field, animated: false) }
            return
        }
        zoomScale = scale
        let x = centrePoint.x * contentSize.width - bounds.width / 2
        let y = centrePoint.y * contentSize.height - bounds.height / 2
        contentOffset = clampedOffset(x: x, y: y)
        // The keyboard came or went with a field focused: the field goes above it again.
        if let field { show(field: field, animated: false) }
    }

    /// An offset kept within the content and its insets.
    private func clampedOffset(x: CGFloat, y: CGFloat) -> CGPoint {
        let maxX = max(contentSize.width + contentInset.right - bounds.width, -contentInset.left)
        let maxY = max(contentSize.height + contentInset.bottom - bounds.height, -contentInset.top)
        return CGPoint(x: min(max(x, -contentInset.left), maxX), y: min(max(y, -contentInset.top), maxY))
    }

    /// The page's field the keyboard types into (0…1 over the frame): kept in view above the keyboard, as `show(field:)`
    /// puts it, each time the area changes. Nil when the keyboard is down.
    var field: CGRect?
    /// The module's reports of a field seen so far (`LiveViewerModel.focusCount`).
    var fieldCount = 0
    /// The zoom at most that a field is shown at: the page's text reads (×2.6 upright on the mock-ups).
    static let fieldZoom: CGFloat = 2.6
    /// Where the field's centre sits, as a share of the area's height from its top.
    static let fieldHeight: CGFloat = 0.4

    /// Zooms and pans so the field fills about 90 % of the area's width (up to `fieldZoom`, never less than the zoom
    /// now) and sits at 40 % of its height.
    func show(field r: CGRect, animated: Bool) {
        let fitted = imageView.bounds.size
        guard bounds.width > 0, bounds.height > 0, fitted.width > 0, fitted.height > 0 else { return }
        let fill = bounds.width * 0.9 / max(r.width * fitted.width, 1)
        let scale = min(max(zoomScale, min(fill, Self.fieldZoom), minimumZoomScale), maximumZoomScale)
        let place = {
            self.zoomScale = scale
            let size = self.contentSize
            // A field wider than the area keeps its start in view.
            let x = r.width * size.width > self.bounds.width * 0.9 ? r.minX * size.width - self.bounds.width * 0.05
                                                                    : r.midX * size.width - self.bounds.width / 2
            let y = r.midY * size.height - self.bounds.height * Self.fieldHeight
            self.contentOffset = self.clampedOffset(x: x, y: y)
        }
        if animated {
            UIView.animate(withDuration: 0.25, delay: 0, options: [.beginFromCurrentState], animations: place)
        } else {
            place()
        }
    }

    /// The page's point (0…1) at the centre of what shows: the stick's wheel goes there.
    var visibleCentre: CGPoint {
        pagePoint(at: CGPoint(x: bounds.midX, y: bounds.midY)) ?? CGPoint(x: 0.5, y: 0.5)
    }

    /// VoiceOver's three-finger swipe scrolls the remote page in control (three notches); in watch, the zoomed
    /// picture as any scroll view does.
    override func accessibilityScroll(_ direction: UIAccessibilityScrollDirection) -> Bool {
        guard sendsInput, let onScroll else { return super.accessibilityScroll(direction) }
        let n = LiveStick.notch * LiveStick.accessibilityNotches
        let v: CGVector
        switch direction {
        // Three fingers up show what is further down the page, as in any scroll view.
        case .up: v = CGVector(dx: 0, dy: n)
        case .down: v = CGVector(dx: 0, dy: -n)
        case .left: v = CGVector(dx: n, dy: 0)
        case .right: v = CGVector(dx: -n, dy: 0)
        default: return false
        }
        onScroll(visibleCentre, v)
        UIAccessibility.post(notification: .pageScrolled, argument: nil)
        return true
    }

    private func relayout() {
        laidOutSize = .zero
        setNeedsLayout()
    }

    /// The page's size fitted into `box` less `margin` on every side, its aspect kept.
    static func fit(_ page: CGSize, in box: CGSize, margin: CGFloat) -> CGSize {
        let w = max(box.width - 2 * margin, 1), h = max(box.height - 2 * margin, 1)
        guard page.width > 0, page.height > 0 else { return CGSize(width: w, height: h) }
        let scale = min(w / page.width, h / page.height)
        return CGSize(width: page.width * scale, height: page.height * scale)
    }

    /// Content smaller than the area sits in its centre; content larger fills it edge to edge.
    private func centre() {
        let x = max((bounds.width - contentSize.width) / 2, 0)
        let y = max((bounds.height - contentSize.height) / 2, 0)
        contentInset = UIEdgeInsets(top: y, left: x, bottom: y, right: x)
    }

    func viewForZooming(in scrollView: UIScrollView) -> UIView? { imageView }

    /// The picture pans only while zoomed; at rest zoom one finger scrolls the page instead (in control).
    func scrollViewDidZoom(_ scrollView: UIScrollView) {
        panGestureRecognizer.isEnabled = isZoomed
        centre()
        // The corners and the hairline stay the same on screen at any zoom.
        imageView.layer.cornerRadius = Self.cornerRadius / max(zoomScale, 1)
        imageView.layer.borderWidth = 0.5 / max(zoomScale, 1)
    }

    var isZoomed: Bool { zoomScale > minimumZoomScale + 0.01 }

    /// The page's point (0…1 over the frame) under a point of this view, through the zoom; nil outside the picture.
    func pagePoint(at point: CGPoint) -> CGPoint? {
        let p = convert(point, to: imageView)
        let b = imageView.bounds
        // Half a point of slack at the edges for the zoom's rounding; anything further out is no tap.
        guard b.width > 0, b.height > 0, b.insetBy(dx: -0.5, dy: -0.5).contains(p) else { return nil }
        return CGPoint(x: min(max(p.x / b.width, 0), 1), y: min(max(p.y / b.height, 0), 1))
    }

    /// A finger's move of `translation` points on screen, as page pixels the page scrolls by (the other way round: a
    /// finger going up scrolls the page down), at the current zoom.
    func pageScroll(for translation: CGPoint) -> CGVector {
        let shown = imageView.frame.size
        guard shown.width > 0, shown.height > 0 else { return .zero }
        return CGVector(dx: -translation.x * pageSize.width / shown.width,
                        dy: -translation.y * pageSize.height / shown.height)
    }

    @objc private func tapped(_ g: UITapGestureRecognizer) {
        guard g.state == .ended else { return }
        tap(at: g.location(in: self))
    }

    /// A tap at a point of this view: a click at the page's point in control, nothing in watch; outside the picture,
    /// a miss.
    func tap(at point: CGPoint) {
        guard let p = pagePoint(at: point) else {
            onMiss?()
            return
        }
        if sendsInput {
            ripple(at: point, agent: false)
            onTap?(p)
        }
    }

    // MARK: Ripples (LIVE-SPEC)

    /// The last agent click drawn (`LiveAgentTap.id`).
    var agentTapID = 0
    /// Ripples drawn so far, by whom (the debug probe's value).
    private(set) var drawn = (person: 0, agent: 0)

    /// The agent's click at a page point (0…1): its ring, orange, where that point shows now (through the zoom).
    func agentRipple(at page: CGPoint) {
        let b = imageView.bounds
        guard b.width > 0, b.height > 0 else { return }
        ripple(at: imageView.convert(CGPoint(x: page.x * b.width, y: page.y * b.height), to: self), agent: true)
    }

    /// A ring at a point of this view: 2 pt, growing from 0.3× to 1.6× of 44 pt and fading over 350 ms; with Reduce
    /// Motion a still ring fading over 200 ms. It sits over the picture at any zoom and takes no touches.
    func ripple(at point: CGPoint, agent: Bool) {
        let style = LiveRules.ripple(reduceMotion: UIAccessibility.isReduceMotionEnabled)
        let ring = CAShapeLayer()
        ring.fillColor = nil
        ring.lineWidth = LiveRipple.stroke
        let rgb = agent ? LiveRipple.agentRGB : LiveRipple.personRGB
        ring.strokeColor = UIColor(red: CGFloat((rgb >> 16) & 0xFF) / 255, green: CGFloat((rgb >> 8) & 0xFF) / 255,
                                   blue: CGFloat(rgb & 0xFF) / 255, alpha: 1).cgColor
        ring.position = point
        func circle(_ scale: Double) -> CGPath {
            let r = LiveRipple.size / 2 * CGFloat(scale)
            return CGPath(ellipseIn: CGRect(x: -r, y: -r, width: 2 * r, height: 2 * r), transform: nil)
        }
        ring.path = circle(style.toScale)
        ring.opacity = 0
        layer.addSublayer(ring)
        let grow = CABasicAnimation(keyPath: "path")
        grow.fromValue = circle(style.fromScale)
        grow.toValue = circle(style.toScale)
        grow.timingFunction = CAMediaTimingFunction(name: .easeOut)
        let fade = CABasicAnimation(keyPath: "opacity")
        fade.fromValue = 1
        fade.toValue = 0
        let group = CAAnimationGroup()
        group.animations = [grow, fade]
        group.duration = style.duration
        CATransaction.begin()
        CATransaction.setCompletionBlock { ring.removeFromSuperlayer() }
        ring.add(group, forKey: "ripple")
        CATransaction.commit()
        if agent { drawn.agent += 1 } else { drawn.person += 1 }
        #if DEBUG
        probe?.accessibilityValue = "person \(drawn.person), agent \(drawn.agent)"
        #endif
    }

    #if DEBUG
    /// `-fakeLive` launches: a 1 pt element whose value counts the ripples drawn, for the UI tests (a ring lives only
    /// 350 ms).
    private lazy var probe: UIView? = {
        guard LiveDebug.state != nil else { return nil }
        let v = UIView(frame: CGRect(x: 0, y: 0, width: 1, height: 1))
        v.isUserInteractionEnabled = false
        v.isAccessibilityElement = true
        v.accessibilityIdentifier = "live.ripples"
        v.accessibilityValue = "person 0, agent 0"
        self.addSubview(v)
        return v
    }()
    #endif

    /// One finger scrolls the page: in control, at rest zoom.
    var scrollsPage: Bool { sendsInput && !isZoomed && onScroll != nil }

    /// The zoom a double tap goes to: upright, the picture fills the area's height (no bands above and below); on its
    /// side, or when the picture fills the height already, `doubleTapZoom`.
    var doubleTapScale: CGFloat {
        let fitted = imageView.bounds.height
        guard bounds.height > bounds.width, fitted > 0 else { return Self.doubleTapZoom }
        let fill = bounds.height / fitted
        return fill > 1.01 ? min(fill, maximumZoomScale) : Self.doubleTapZoom
    }

    @objc private func doubleTapped(_ g: UITapGestureRecognizer) {
        doubleTap(at: g.location(in: imageView), animated: true)
    }

    /// A double tap at a point of the picture (its own coordinates): zoomed, back to zoom 1; else zoom in around it.
    func doubleTap(at point: CGPoint, animated: Bool) {
        if isZoomed {
            setZoomScale(minimumZoomScale, animated: animated)
            return
        }
        let scale = doubleTapScale
        let size = CGSize(width: bounds.width / scale, height: bounds.height / scale)
        zoom(to: CGRect(x: point.x - size.width / 2, y: point.y - size.height / 2, width: size.width,
                        height: size.height), animated: animated)
    }

    @objc private func panned(_ g: UIPanGestureRecognizer) {
        switch g.state {
        case .began:
            scrollAnchor = pagePoint(at: g.location(in: self)) ?? CGPoint(x: 0.5, y: 0.5)
            pendingScroll = .zero
        case .changed:
            let v = pageScroll(for: g.translation(in: self))
            g.setTranslation(.zero, in: self)
            pendingScroll.dx += v.dx
            pendingScroll.dy += v.dy
            if Date().timeIntervalSince(lastScrollSent) >= 1.0 / 30 { flushScroll() }
        case .ended, .cancelled:
            flushScroll()
        default:
            break
        }
    }

    private func flushScroll() {
        guard pendingScroll.dx.rounded() != 0 || pendingScroll.dy.rounded() != 0 else { return }
        onScroll?(scrollAnchor, pendingScroll)
        pendingScroll = .zero
        lastScrollSent = Date()
    }

    /// One finger scrolls the page only at rest zoom; zoomed, it pans the picture (the scroll view's own pan).
    override func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool {
        if g === scrollPan { return scrollsPage }
        return super.gestureRecognizerShouldBegin(g)
    }

    func gestureRecognizer(_ g: UIGestureRecognizer,
                           shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool {
        g === scrollPan && other === pinchGestureRecognizer
    }

    /// The module's picture shown now, and whether it shows as a dark screen.
    private var source: CGImage?
    private var sourceDark = false

    /// Shows the newest picture, inverted when `dark` («Тёмный экран»). Only the pixels change: the image view's
    /// frame, the zoom and the tap mapping stay as they are.
    func show(_ image: CGImage, dark: Bool) {
        guard image !== source || dark != sourceDark else { return }
        source = image
        sourceDark = dark
        imageView.image = UIImage(cgImage: dark ? (LiveDarkScreen.invert(image) ?? image) : image)
    }
}

/// «Тёмный экран» (DV): the page's picture inverted, so a light site looks dark. The setting lives on this iPhone; until
/// the person taps the switch it follows the app's colour scheme (dark app, dark screen).
enum LiveDarkScreen {
    /// The `UserDefaults` key (`@AppStorage`): "" follows the colour scheme, "on" or "off" is the person's tap.
    static let key = "fh.live.darkScreen"

    /// Whether the picture shows inverted: the stored tap, else the colour scheme.
    static func isOn(stored: String, scheme: ColorScheme) -> Bool {
        switch stored {
        case "on": true
        case "off": false
        default: scheme == .dark
        }
    }

    /// What a tap stores.
    static func stored(_ on: Bool) -> String { on ? "on" : "off" }

    /// The web viewer's `invert(0.9) hue-rotate(180deg)` as one colour matrix over the sRGB values: −0.8 × the CSS
    /// hue-rotate(180°) matrix, plus 0.9 (its rows sum to 1). White becomes 0.1 grey, black 0.9; hues keep their
    /// colour roughly (blue links stay blue), photos look like negatives.
    private static let matrix: [CIVector] = [
        CIVector(x: 0.4592, y: -1.144, z: -0.1152, w: 0),
        CIVector(x: -0.3408, y: -0.344, z: -0.1152, w: 0),
        CIVector(x: -0.3408, y: -1.144, z: 0.6848, w: 0),
    ]

    /// Off the colour management: the matrix works on the values as sent, as the browser's filter does.
    private static let context = CIContext(options: [.workingColorSpace: NSNull()])

    /// The picture inverted, the same size; nil when Core Image fails (the viewer shows it as sent).
    static func invert(_ image: CGImage) -> CGImage? {
        let filter = CIFilter(name: "CIColorMatrix")
        filter?.setValue(CIImage(cgImage: image), forKey: kCIInputImageKey)
        filter?.setValue(matrix[0], forKey: "inputRVector")
        filter?.setValue(matrix[1], forKey: "inputGVector")
        filter?.setValue(matrix[2], forKey: "inputBVector")
        filter?.setValue(CIVector(x: 0.9, y: 0.9, z: 0.9, w: 0), forKey: "inputBiasVector")
        guard let output = filter?.outputImage?.cropped(to: CGRect(x: 0, y: 0, width: image.width,
                                                                    height: image.height)) else { return nil }
        let space = image.colorSpace.flatMap { $0.model == .rgb ? $0 : nil } ?? CGColorSpace(name: CGColorSpace.sRGB)!
        return context.createCGImage(output, from: output.extent, format: .RGBA8, colorSpace: space)
    }
}

/// The frame's scroll view, for the stick beside it: the page's point at the centre of what shows.
@MainActor
final class LiveFrameHandle {
    weak var view: LiveFrameScrollView?

    var centre: CGPoint { view?.visibleCentre ?? CGPoint(x: 0.5, y: 0.5) }
}

/// The frame in SwiftUI: the scroll view, fed the newest picture.
struct LiveFrameView: UIViewRepresentable {
    let image: CGImage?
    let pageSize: LiveSize
    /// The local zoom and pan work (in watch or in control, and on the last picture while the line is away); off, the
    /// picture goes back to zoom 1.
    let zoomable: Bool
    /// Taps and scrolls go to the page (control).
    let sendsInput: Bool
    /// «Тёмный экран»: the picture shows inverted.
    let darkScreen: Bool
    let fitMargin: CGFloat
    let title: String
    /// The page's field the keyboard types into, while it is up; `fieldCount` counts the module's reports of one (each
    /// pans to it again).
    let field: CGRect?
    let fieldCount: Int
    let handle: LiveFrameHandle
    /// The assistant's last click (`tap`): drawn once per id.
    let agentTap: LiveAgentTap?
    let onTap: (CGPoint) -> Void
    let onScroll: (CGPoint, CGVector) -> Void
    let onMiss: () -> Void

    func makeUIView(context: Context) -> LiveFrameScrollView {
        LiveFrameScrollView(frame: .zero)
    }

    func updateUIView(_ view: LiveFrameScrollView, context: Context) {
        handle.view = view
        if let image { view.show(image, dark: darkScreen) }
        view.pageSize = CGSize(width: pageSize.width, height: pageSize.height)
        view.fitMargin = fitMargin
        view.isUserInteractionEnabled = zoomable
        view.sendsInput = sendsInput
        if !zoomable, view.isZoomed { view.setZoomScale(view.minimumZoomScale, animated: true) }
        view.onTap = onTap
        view.onScroll = onScroll
        view.onMiss = onMiss
        if let agentTap, agentTap.id != view.agentTapID {
            view.agentTapID = agentTap.id
            view.agentRipple(at: CGPoint(x: agentTap.x, y: agentTap.y))
        }
        if field != view.field || fieldCount != view.fieldCount {
            view.field = field
            view.fieldCount = fieldCount
            // After SwiftUI's update; the keyboard's own layout change places it again once the area is its size.
            if let field { DispatchQueue.main.async { view.show(field: field, animated: true) } }
        }
        let traits = UITraitCollection(userInterfaceStyle: context.environment.colorScheme == .dark ? .dark : .light)
        view.imageView.layer.borderColor = UIColor.separator.resolvedColor(with: traits).cgColor
        view.imageView.accessibilityLabel = String(localized: L.Live.page)
        view.imageView.accessibilityValue = title
    }
}
