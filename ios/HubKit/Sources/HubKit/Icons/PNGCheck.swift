import CryptoKit
import Foundation
import ImageIO

/// The check of a module's icon before the app shows it, no looser than the hub's `contract.ValidateIcon`: a PNG of
/// at most 128 KiB, square, 64 to 512 pixels per side, that decodes in full. HubKit is stricter where it costs
/// nothing: every chunk's CRC must hold, the first chunk is `IHDR`, there is image data, and nothing follows `IEND`.
public enum PNGCheck {
    /// The file's size limit.
    public static let maxBytes = 128 << 10
    /// The smallest side, in pixels.
    public static let minSide = 64
    /// The largest side, in pixels.
    public static let maxSide = 512

    /// Why an icon was refused.
    public enum Failure: Error, Sendable, Hashable {
        case empty
        case tooLarge(Int)
        case notPNG
        case badChunk(String)
        case notSquare(width: Int, height: Int)
        case sideOutOfRange(Int)
        case doesNotDecode
    }

    /// The PNG's width and height from its `IHDR`, after the whole check.
    public struct Size: Sendable, Hashable {
        public let width: Int
        public let height: Int
    }

    private static let signature: [UInt8] = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]

    /// Checks `data`; returns its size, or throws `Failure`.
    @discardableResult
    public static func check(_ data: Data) throws -> Size {
        if data.isEmpty { throw Failure.empty }
        if data.count > maxBytes { throw Failure.tooLarge(data.count) }
        let b = [UInt8](data)
        guard b.count >= 8, Array(b[0..<8]) == signature else { throw Failure.notPNG }
        // The header's size first, so that a small file cannot make the decoder allocate a huge image.
        let size = try walkChunks(b)
        guard size.width == size.height else { throw Failure.notSquare(width: size.width, height: size.height) }
        guard (minSide...maxSide).contains(size.width) else { throw Failure.sideOutOfRange(size.width) }
        try decode(data, expect: size)
        return size
    }

    /// True when `check` passes.
    public static func isValid(_ data: Data) -> Bool { (try? check(data)) != nil }

    /// The hub's short content hash of an icon: the first 8 bytes of its SHA-256, in lowercase hex.
    public static func hash(_ data: Data) -> String {
        SHA256.hash(data: data).prefix(8).map { String(format: "%02x", $0) }.joined()
    }

    /// Walks the chunks: lengths in bounds, CRCs right, `IHDR` first (13 bytes), `IDAT` present, `IEND` last.
    private static func walkChunks(_ b: [UInt8]) throws -> Size {
        var i = 8
        var size: Size?
        var sawData = false
        var first = true
        while i < b.count {
            guard i + 12 <= b.count else { throw Failure.badChunk("truncated") }
            let length = Int(be32(b, i))
            guard length <= b.count - i - 12 else { throw Failure.badChunk("length") }
            let typeBytes = Array(b[(i + 4)..<(i + 8)])
            let type = String(decoding: typeBytes, as: UTF8.self)
            let body = (i + 8)..<(i + 8 + length)
            let crc = be32(b, i + 8 + length)
            guard crc32(b[(i + 4)..<(i + 8 + length)]) == crc else { throw Failure.badChunk("crc of \(type)") }
            if first {
                guard type == "IHDR", length == 13 else { throw Failure.badChunk("IHDR is not first") }
                let w = Int(be32(b, body.lowerBound))
                let h = Int(be32(b, body.lowerBound + 4))
                size = Size(width: w, height: h)
                first = false
            } else if type == "IHDR" {
                throw Failure.badChunk("a second IHDR")
            }
            if type == "IDAT" { sawData = true }
            i += 12 + length
            if type == "IEND" {
                guard i == b.count else { throw Failure.badChunk("bytes after IEND") }
                guard let size, sawData else { throw Failure.badChunk("no image data") }
                return size
            }
        }
        throw Failure.badChunk("no IEND")
    }

    /// Decodes the pixels in full with ImageIO.
    private static func decode(_ data: Data, expect: Size) throws {
        guard let src = CGImageSourceCreateWithData(data as CFData, [kCGImageSourceShouldCache: false] as CFDictionary),
              CGImageSourceGetCount(src) == 1,
              CGImageSourceGetStatus(src) == .statusComplete,
              let type = CGImageSourceGetType(src), (type as String) == "public.png",
              let image = CGImageSourceCreateImageAtIndex(src, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary),
              image.width == expect.width, image.height == expect.height,
              let pixels = image.dataProvider?.data, CFDataGetLength(pixels) >= image.bytesPerRow * image.height
        else { throw Failure.doesNotDecode }
    }

    private static func be32(_ b: [UInt8], _ i: Int) -> UInt32 {
        UInt32(b[i]) << 24 | UInt32(b[i + 1]) << 16 | UInt32(b[i + 2]) << 8 | UInt32(b[i + 3])
    }

    private static let crcTable: [UInt32] = (0..<256).map { n -> UInt32 in
        var c = UInt32(n)
        for _ in 0..<8 { c = c & 1 != 0 ? 0xEDB8_8320 ^ (c >> 1) : c >> 1 }
        return c
    }

    static func crc32(_ bytes: ArraySlice<UInt8>) -> UInt32 {
        var c: UInt32 = 0xFFFF_FFFF
        for byte in bytes { c = crcTable[Int((c ^ UInt32(byte)) & 0xFF)] ^ (c >> 8) }
        return c ^ 0xFFFF_FFFF
    }
}
