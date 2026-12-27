import CoreGraphics
import Foundation
import ImageIO
import Testing
@testable import HubKit

@Suite("Live: frames")
struct LiveFramesTests {
    /// A JPEG (or PNG) of `w` × `h` grey pixels.
    static func image(_ w: Int, _ h: Int, type: String = "public.jpeg") -> Data {
        let ctx = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0,
                            space: CGColorSpace(name: CGColorSpace.sRGB)!,
                            bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
        ctx.setFillColor(CGColor(srgbRed: 0.5, green: 0.5, blue: 0.5, alpha: 1))
        ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
        let out = NSMutableData()
        let dest = CGImageDestinationCreateWithData(out, type as CFString, 1, nil)!
        CGImageDestinationAddImage(dest, ctx.makeImage()!, nil)
        CGImageDestinationFinalize(dest)
        return out as Data
    }

    @Test func aJPEGDecodesAtItsSize() throws {
        let image = try #require(LiveFrameDecoder.decode(FakeLiveFrame.placeholder))
        #expect(image.width == 1280 && image.height == 800)
    }

    @Test func onlyJPEGsDecode() {
        #expect(LiveFrameDecoder.decode(Self.image(64, 40, type: "public.png")) == nil)
        #expect(LiveFrameDecoder.decode(Data("not an image".utf8)) == nil)
        #expect(LiveFrameDecoder.decode(Data()) == nil)
        // A JPEG cut short: its header says the size, its data is gone.
        let jpeg = Self.image(320, 200)
        #expect(LiveFrameDecoder.decode(jpeg.prefix(40)) == nil)
    }

    /// A frame larger than 4096 pixels on a side is refused before it is decoded (bounded memory).
    @Test func anOversizedFrameIsRefused() {
        #expect(LiveFrameDecoder.decode(Self.image(4096, 8)) != nil)
        #expect(LiveFrameDecoder.decode(Self.image(4097, 8)) == nil)
        #expect(LiveFrameDecoder.decode(Self.image(8, 5000)) == nil)
    }

    /// However fast frames come, at most one decodes and one waits; the newest is the one drawn last.
    @Test func theQueueKeepsOnlyTheNewestFrame() async throws {
        let frames = (0..<40).map { Self.image(16 + $0, 10) }
        let seen = LiveRecorder()
        let queue = LiveFrameQueue(decode: { data in
            Thread.sleep(forTimeInterval: 0.02)
            return LiveFrameDecoder.decode(data)
        }, deliver: { image in await seen.add(image.width) })
        for f in frames { await queue.submit(f) }
        var idle = false
        for _ in 0..<200 {
            if await queue.isIdle { idle = true; break }
            try await Task.sleep(for: .milliseconds(10))
        }
        #expect(idle)
        let widths = await seen.values
        #expect(widths.last == 16 + 39)
        #expect(widths.count <= 3)
        let dropped = await queue.dropped
        #expect(dropped >= 37)
        #expect(await queue.delivered == widths.count)
    }

    @Test func aFrameThatDoesNotDecodeIsCounted() async throws {
        let seen = LiveRecorder()
        let queue = LiveFrameQueue(deliver: { image in await seen.add(image.width) })
        await queue.submit(Data("garbage".utf8))
        for _ in 0..<100 where !(await queue.isIdle) { try await Task.sleep(for: .milliseconds(10)) }
        #expect(await queue.refused == 1)
        #expect(await seen.values.isEmpty)
    }
}

actor LiveRecorder {
    private(set) var values: [Int] = []
    func add(_ v: Int) { values.append(v) }
}
