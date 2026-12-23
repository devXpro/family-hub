import CoreGraphics
import Foundation
import ImageIO

/// Decodes the module's JPEG frames, off the main thread and fully (no lazy decode on the first draw), and only what is
/// a JPEG of a bounded size: a frame is untrusted bytes.
public enum LiveFrameDecoder {
    /// The largest side a frame may have, in pixels: a 4096 × 4096 frame is 64 MiB decoded, the worst the viewer holds.
    public static let maxSide = 4096

    /// The frame as an image, nil for anything that is not a JPEG within `maxSide`.
    public static func decode(_ jpeg: Data) -> CGImage? {
        let options = [kCGImageSourceShouldCache: false] as CFDictionary
        guard let source = CGImageSourceCreateWithData(jpeg as CFData, options),
              let type = CGImageSourceGetType(source) as String?, type == "public.jpeg",
              CGImageSourceGetCount(source) == 1,
              let props = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              let w = (props[kCGImagePropertyPixelWidth] as? NSNumber)?.intValue,
              let h = (props[kCGImagePropertyPixelHeight] as? NSNumber)?.intValue,
              (1...maxSide).contains(w), (1...maxSide).contains(h)
        else { return nil }
        let decode = [kCGImageSourceShouldCacheImmediately: true, kCGImageSourceShouldCache: true] as CFDictionary
        return CGImageSourceCreateImageAtIndex(source, 0, decode)
    }
}

/// The frames on their way to the screen, newest wins: at most one frame decodes at a time and at most one waits, so
/// however fast the module sends, the viewer holds two compressed frames and one decoded image at most. A frame that
/// arrives while another waits replaces it (the older one is never drawn).
public actor LiveFrameQueue {
    public typealias Deliver = @Sendable (CGImage) async -> Void

    private let deliver: Deliver
    private let decode: @Sendable (Data) -> CGImage?
    private var waiting: Data?
    private var running = false
    /// Frames that were not decoded because a newer one came first.
    public private(set) var dropped = 0
    /// Frames decoded and handed over.
    public private(set) var delivered = 0
    /// Frames that did not decode (not a JPEG, too large).
    public private(set) var refused = 0

    /// - Parameters:
    ///   - decode: the decoder (`LiveFrameDecoder.decode`; tests count or slow it).
    ///   - deliver: takes each decoded frame (the viewer hops to the main actor in it).
    public init(decode: @escaping @Sendable (Data) -> CGImage? = LiveFrameDecoder.decode, deliver: @escaping Deliver) {
        self.decode = decode
        self.deliver = deliver
    }

    /// A frame came: it waits for its turn, replacing one that waits already.
    public func submit(_ jpeg: Data) {
        if waiting != nil { dropped += 1 }
        waiting = jpeg
        guard !running else { return }
        running = true
        Task { await self.drain() }
    }

    /// Nothing waits and nothing decodes.
    public var isIdle: Bool { waiting == nil && !running }

    private func drain() async {
        while let next = waiting {
            waiting = nil
            let decode = self.decode
            let image = await Task.detached(priority: .userInitiated) { decode(next) }.value
            if let image {
                delivered += 1
                await deliver(image)
            } else {
                refused += 1
            }
        }
        running = false
    }
}
