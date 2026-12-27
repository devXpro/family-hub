import Foundation
import HubKit
import Testing
import UIKit
@testable import FamilyHub

/// A tap's point on the page through the local zoom, and a finger's scroll in page pixels.
@MainActor
@Suite("Screen viewer: taps and scrolls under zoom")
struct LiveGeometryTests {
    /// The frame's box on a 402 pt wide phone: 386 × 241.25 (1280 × 800, inset 8 on each side).
    static func view() -> LiveFrameScrollView {
        let v = LiveFrameScrollView(frame: CGRect(x: 0, y: 0, width: 386, height: 241.25))
        v.pageSize = CGSize(width: 1280, height: 800)
        v.layoutIfNeeded()
        return v
    }

    static func close(_ a: CGPoint?, _ b: CGPoint, _ tolerance: CGFloat = 0.002) -> Bool {
        guard let a else { return false }
        return abs(a.x - b.x) < tolerance && abs(a.y - b.y) < tolerance
    }

    @Test func atRestZoomAPointIsItsShareOfTheBox() {
        let v = Self.view()
        #expect(Self.close(v.pagePoint(at: CGPoint(x: 193, y: 120.625)), CGPoint(x: 0.5, y: 0.5)))
        #expect(Self.close(v.pagePoint(at: CGPoint(x: 0, y: 0)), CGPoint(x: 0, y: 0)))
        #expect(Self.close(v.pagePoint(at: CGPoint(x: 386, y: 241.25)), CGPoint(x: 1, y: 1)))
        #expect(Self.close(v.pagePoint(at: CGPoint(x: 96.5, y: 180.9375)), CGPoint(x: 0.25, y: 0.75)))
    }

    /// Zoomed 2.5 times and panned: the point under the finger is the one of the zoomed picture, not of the box.
    @Test func zoomedAndPannedAPointMapsThroughTheZoom() {
        let v = Self.view()
        v.setZoomScale(2.5, animated: false)
        #expect(v.isZoomed)
        #expect(abs(v.contentSize.width - 386 * 2.5) < 0.5)
        // Panned to the picture's bottom right quarter.
        v.contentOffset = CGPoint(x: 386 * 2.5 - 386, y: 241.25 * 2.5 - 241.25)
        // The scroll view's own coordinates start at its offset: the box's top left is now 60 % across and down the
        // page, its centre 80 %, its bottom right the page's corner.
        #expect(Self.close(v.pagePoint(at: v.contentOffset), CGPoint(x: 0.6, y: 0.6)))
        #expect(Self.close(v.pagePoint(at: CGPoint(x: v.contentOffset.x + 193, y: v.contentOffset.y + 120.625)),
                           CGPoint(x: 0.8, y: 0.8)))
        #expect(Self.close(v.pagePoint(at: CGPoint(x: v.contentOffset.x + 386, y: v.contentOffset.y + 241.25)),
                           CGPoint(x: 1, y: 1)))
    }

    @Test func zoomedAtTheTopLeft() {
        let v = Self.view()
        v.setZoomScale(4, animated: false)
        v.contentOffset = .zero
        // The finger at the box's centre is an eighth of the page across and down.
        #expect(Self.close(v.pagePoint(at: CGPoint(x: 193, y: 120.625)), CGPoint(x: 0.125, y: 0.125)))
    }

    @Test func aPointOutsideThePictureIsNoTap() {
        let v = Self.view()
        #expect(v.pagePoint(at: CGPoint(x: -1, y: 10)) == nil)
        #expect(v.pagePoint(at: CGPoint(x: 10, y: 242)) == nil)
    }

    /// A finger going up scrolls the page down, by page pixels: 100 pt on a 386 pt wide box of a 1280 px frame.
    @Test func aFingersMoveIsPagePixelsTheOtherWay() {
        let v = Self.view()
        let s = v.pageScroll(for: CGPoint(x: 0, y: -100))
        #expect(abs(s.dy - 100 * 800 / 241.25) < 0.01)
        #expect(s.dx == 0)
        v.setZoomScale(2, animated: false)
        let zoomed = v.pageScroll(for: CGPoint(x: 50, y: 0))
        #expect(abs(zoomed.dx + 50 * 1280 / (386 * 2)) < 0.01)
    }

    /// One finger scrolls the page at rest zoom only; zoomed, it pans the picture.
    @Test func thePictureOnlyPansWhileZoomed() {
        let v = Self.view()
        #expect(!v.panGestureRecognizer.isEnabled)
        v.setZoomScale(2, animated: false)
        #expect(v.panGestureRecognizer.isEnabled)
        v.setZoomScale(1, animated: false)
        #expect(!v.panGestureRecognizer.isEnabled)
    }

    @Test func aNewBoxGoesBackToRestZoom() {
        let v = Self.view()
        v.setZoomScale(3, animated: false)
        v.frame = CGRect(x: 0, y: 0, width: 300, height: 187.5)
        v.layoutIfNeeded()
        #expect(!v.isZoomed)
        #expect(v.imageView.frame.size == CGSize(width: 300, height: 187.5))
    }

    // MARK: The address

    @Test func theAddressSplitsIntoHostAndRest() {
        func split(_ url: String) -> (String, String) {
            let parts = LiveText.address(url)
            return (parts.host, parts.rest)
        }
        #expect(split("https://shop.example.net/login?next=/cart") == ("https://shop.example.net", "/login?next=/cart"))
        #expect(split("https://shop.example.net:8443/a") == ("https://shop.example.net:8443", "/a"))
        #expect(split("https://shop.example.net") == ("https://shop.example.net", ""))
        #expect(split("about:blank") == ("", "about:blank"))
        #expect(split("") == ("", ""))
    }

    /// SR3-hub I3: the address pill draws a look-alike host in its xn-- form, never the letters it imitates; only the
    /// domain (and a port), with the lock for https alone.
    @Test func thePillDrawsTheASCIIDomain() {
        let drawn = LiveAddressPill.domain("https://shop.ex\u{0430}mple.net/login")
        #expect(drawn.hasPrefix("shop.xn--"))
        #expect(!drawn.unicodeScalars.contains("\u{0430}"))
        #expect(!drawn.contains("/login"))
        #expect(LiveAddressPill.domain("https://user:pw@shop.example.net:8443/a?b#c") == "shop.example.net:8443")
        #expect(LiveAddressPill.domain("about:blank") == "about:blank")
        #expect(LiveAddressPill.isSecure("https://shop.example.net/"))
        #expect(!LiveAddressPill.isSecure("http://shop.example.net/"))
        #expect(!LiveAddressPill.isSecure("about:blank"))
    }

    /// The domain's end is never what gets cut: the registrable part is the pill's end run (the label colour), the
    /// subdomains before it go first (head truncation), so a look-alike never reads as the site it imitates.
    @Test func thePillKeepsTheRegistrableEnd() {
        func split(_ d: String) -> [String] { let p = LiveAddressPill.split(d); return [p.head, p.end] }
        #expect(split("paypal.com.evil.ru") == ["paypal.com.", "evil.ru"])
        #expect(split("www.paypal.com") == ["www.", "paypal.com"])
        #expect(split("paypal.com") == ["", "paypal.com"])
        #expect(split("news.bbc.co.uk") == ["news.", "bbc.co.uk"])
        #expect(split("bbc.co.uk") == ["", "bbc.co.uk"])
        #expect(split("shop.example.net:8443") == ["shop.", "example.net:8443"])
        #expect(split("192.168.1.10:8080") == ["", "192.168.1.10:8080"])
        #expect(split("localhost") == ["", "localhost"])
        #expect(split("about:blank") == ["", "about:blank"])
        #expect(split("login.paypal.com.xn--80ak6aa92e.com").last == "xn--80ak6aa92e.com")
    }
}

