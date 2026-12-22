import HubKit
import SwiftUI
import UIKit

// The page's picture with the iPhone's own zoom (FORKS Part L: no viewport change mid-session, the zoom is local):
// a scroll view whose content is the frame at the box's size. Pinch and double-tap zoom it, one finger pans it while
// zoomed; a tap is a click at that point of the page, mapped through the zoom; one finger at rest zoom scrolls the
// page (the contract's wheel).

/// The scroll view with the frame. Its bounds have the frame's aspect (the SwiftUI box makes sure), so at zoom 1 the
/// picture fills them, and any point maps to the page by the image view's own coordinates.
final class LiveFrameScrollView: UIScrollView, UIScrollViewDelegate, UIGestureRecognizerDelegate {
    let imageView = UIImageView()
    /// A tap at a point of the page, 0…1 over the frame.
    var onTap: ((CGPoint) -> Void)?
    /// A scroll of the page at a point (0…1), by page pixels.
    var onScroll: ((CGPoint, CGVector) -> Void)?
    /// The frame's size in page pixels (for a scroll's distance).
    var pageSize = CGSize(width: 1280, height: 800)
    /// The zoom a double tap goes to.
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
        addSubview(imageView)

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
        // A new box (rotation, the keyboard): back to zoom 1 at the new size.
        guard bounds.size != laidOutSize, bounds.width > 0, bounds.height > 0 else { return }
        laidOutSize = bounds.size
        zoomScale = 1
        imageView.frame = CGRect(origin: .zero, size: bounds.size)
        contentSize = bounds.size
        contentOffset = .zero
        panGestureRecognizer.isEnabled = false
    }

    func viewForZooming(in scrollView: UIScrollView) -> UIView? { imageView }

    /// The picture pans only while zoomed; at rest zoom one finger scrolls the page instead.
    func scrollViewDidZoom(_ scrollView: UIScrollView) {
        panGestureRecognizer.isEnabled = isZoomed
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
        guard g.state == .ended, let p = pagePoint(at: g.location(in: self)) else { return }
        onTap?(p)
    }

    @objc private func doubleTapped(_ g: UITapGestureRecognizer) {
        if isZoomed {
            setZoomScale(minimumZoomScale, animated: true)
            return
        }
        let at = g.location(in: imageView)
        let size = CGSize(width: bounds.width / Self.doubleTapZoom, height: bounds.height / Self.doubleTapZoom)
        zoom(to: CGRect(x: at.x - size.width / 2, y: at.y - size.height / 2, width: size.width, height: size.height),
             animated: true)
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
        if g === scrollPan { return !isZoomed && onScroll != nil }
        return super.gestureRecognizerShouldBegin(g)
    }

    func gestureRecognizer(_ g: UIGestureRecognizer,
                           shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool {
        g === scrollPan && other === pinchGestureRecognizer
    }
}

/// The frame in SwiftUI: the scroll view, fed the newest picture.
struct LiveFrameView: UIViewRepresentable {
    let image: CGImage?
    let pageSize: LiveSize
    let interactive: Bool
    let title: String
    let onTap: (CGPoint) -> Void
    let onScroll: (CGPoint, CGVector) -> Void

    func makeUIView(context: Context) -> LiveFrameScrollView {
        LiveFrameScrollView(frame: .zero)
    }

    func updateUIView(_ view: LiveFrameScrollView, context: Context) {
        if let image, view.imageView.image?.cgImage !== image {
            view.imageView.image = UIImage(cgImage: image)
        }
        view.pageSize = CGSize(width: pageSize.width, height: pageSize.height)
        view.isUserInteractionEnabled = interactive
        if !interactive, view.isZoomed { view.setZoomScale(view.minimumZoomScale, animated: true) }
        view.onTap = onTap
        view.onScroll = onScroll
        view.imageView.accessibilityLabel = String(localized: L.Live.page)
        view.imageView.accessibilityValue = title
    }
}
