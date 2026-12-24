import CoreGraphics
import SwiftUI
import Testing
import UIKit
@testable import FamilyHub

/// «Тёмный экран» (DV): the setting follows the colour scheme until the person taps, and the tap wins; on, the picture's
/// pixels invert like the web's `invert(0.9) hue-rotate(180deg)`, and nothing about its geometry changes.
@MainActor
@Suite("Screen viewer: the dark screen")
struct LiveDarkScreenTests {
    @Test func theDefaultFollowsTheColourSchemeAndATapWins() {
        // Never tapped: the app's colour scheme decides.
        #expect(LiveDarkScreen.isOn(stored: "", scheme: .dark))
        #expect(!LiveDarkScreen.isOn(stored: "", scheme: .light))
        // A tap is stored and wins over the scheme, both ways.
        #expect(LiveDarkScreen.stored(true) == "on")
        #expect(LiveDarkScreen.stored(false) == "off")
        #expect(LiveDarkScreen.isOn(stored: LiveDarkScreen.stored(true), scheme: .light))
        #expect(!LiveDarkScreen.isOn(stored: LiveDarkScreen.stored(false), scheme: .dark))
    }

    /// A 3 × 1 picture: white, black, blue.
    static func picture() -> CGImage {
        let ctx = CGContext(data: nil, width: 3, height: 1, bitsPerComponent: 8, bytesPerRow: 12,
                            space: CGColorSpace(name: CGColorSpace.sRGB)!,
                            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
        for (x, c) in [(0, (1.0, 1.0, 1.0)), (1, (0.0, 0.0, 0.0)), (2, (0.0, 0.0, 1.0))] {
            ctx.setFillColor(red: c.0, green: c.1, blue: c.2, alpha: 1)
            ctx.fill(CGRect(x: x, y: 0, width: 1, height: 1))
        }
        return ctx.makeImage()!
    }

    /// The RGB bytes of each pixel of a one-row picture.
    static func pixels(_ image: CGImage) -> [[Int]] {
        let w = image.width
        var bytes = [UInt8](repeating: 0, count: w * 4)
        let ctx = CGContext(data: &bytes, width: w, height: 1, bitsPerComponent: 8, bytesPerRow: w * 4,
                            space: CGColorSpace(name: CGColorSpace.sRGB)!,
                            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
        ctx.draw(image, in: CGRect(x: 0, y: 0, width: w, height: 1))
        return (0..<w).map { i in (0..<3).map { Int(bytes[i * 4 + $0]) } }
    }

    @Test func onTheLightPageGoesDarkLikeTheWebs() throws {
        let out = try #require(LiveDarkScreen.invert(Self.picture()))
        #expect(out.width == 3 && out.height == 1)
        let p = Self.pixels(out)
        // White → 0.1 grey, black → 0.9 grey (invert 0.9).
        for c in p[0] { #expect(abs(c - 26) <= 3) }
        for c in p[1] { #expect(abs(c - 230) <= 3) }
        // Blue stays blue, light: a link reads on the dark page.
        #expect(p[2][2] > 250)
        #expect(abs(p[2][0] - 200) <= 4 && abs(p[2][1] - 200) <= 4)
    }

    @Test(arguments: [false, true])
    func theSwitchChangesThePixelsNeverTheGeometry(zoomed: Bool) throws {
        let (v, r) = LiveZoomFillTests.view(LiveZoomFillTests.portrait, control: true)
        let image = Self.picture()
        v.show(image, dark: false)
        #expect(v.imageView.image?.cgImage === image)
        if zoomed { v.setZoomScale(2.5, animated: false) }
        let frame = v.imageView.frame
        let at = CGPoint(x: frame.minX + frame.width * 0.25, y: frame.minY + frame.height * 0.75)
        let before = try #require(v.pagePoint(at: at))

        v.show(image, dark: true)
        let shown = try #require(v.imageView.image?.cgImage)
        #expect(shown !== image, "the inverted picture shows")
        #expect(Self.pixels(shown)[0][0] < 60)
        #expect(v.imageView.frame == frame)
        #expect(v.zoomScale == (zoomed ? 2.5 : 1))
        #expect(v.pagePoint(at: at) == before)
        v.tap(at: at)
        #expect(r.taps == [before], "a tap clicks the same page point")

        // A new frame comes inverted too; off shows the module's picture as sent.
        let next = Self.picture()
        v.show(next, dark: true)
        #expect(v.imageView.image?.cgImage !== next)
        v.show(next, dark: false)
        #expect(v.imageView.image?.cgImage === next)
    }
}
