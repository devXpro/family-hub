import CoreGraphics
import Foundation
import ImageIO
import Testing
@testable import HubKit

/// A PNG of `width`×`height` in one colour, made with ImageIO.
func makePNG(_ width: Int, _ height: Int) -> Data {
    let ctx = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0,
                        space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
    ctx.setFillColor(CGColor(red: 0.2, green: 0.5, blue: 0.9, alpha: 1))
    ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
    let image = ctx.makeImage()!
    let out = NSMutableData()
    let dest = CGImageDestinationCreateWithData(out as CFMutableData, "public.png" as CFString, 1, nil)!
    CGImageDestinationAddImage(dest, image, nil)
    CGImageDestinationFinalize(dest)
    return out as Data
}

@Suite("Module icons")
struct IconTests {
    let school = Data(base64Encoded: FakeData.icons["school"]!.png)!
    let hello = Data(base64Encoded: FakeData.icons["hello"]!.png)!

    @Test func theMockIconsPassAndHashAsTheHub() throws {
        #expect(try PNGCheck.check(school) == PNGCheck.Size(width: 128, height: 128))
        #expect(PNGCheck.hash(school) == "98f7e2d3ca0c09d2")
        #expect(PNGCheck.hash(hello) == "7f4712f6c774af28")
        #expect(PNGCheck.isValid(makePNG(64, 64)))
        #expect(PNGCheck.isValid(makePNG(512, 512)))
    }

    @Test func refusals() {
        func failure(_ d: Data) -> PNGCheck.Failure? {
            do {
                try PNGCheck.check(d)
                return nil
            } catch {
                return error as? PNGCheck.Failure
            }
        }
        #expect(failure(Data()) == .empty)
        #expect(failure(Data(repeating: 0, count: PNGCheck.maxBytes + 1)) == .tooLarge(PNGCheck.maxBytes + 1))
        #expect(failure(Data("GIF89a and more".utf8)) == .notPNG)
        #expect(failure(makePNG(64, 32)) == .notSquare(width: 64, height: 32))
        #expect(failure(makePNG(32, 32)) == .sideOutOfRange(32))
        #expect(failure(makePNG(513, 513)) == .sideOutOfRange(513))

        var flipped = school
        flipped[40] ^= 0xFF // inside IDAT
        if case .badChunk = failure(flipped) {} else { Issue.record("a bad CRC passed") }

        if case .badChunk = failure(school.prefix(school.count - 20)) {} else { Issue.record("a truncated PNG passed") }

        var trailing = school
        trailing.append(contentsOf: [0, 1, 2])
        if case .badChunk = failure(trailing) {} else { Issue.record("bytes after IEND passed") }
    }

    @Test func aWellFormedChunkStreamThatDoesNotDecodeIsRefused() {
        // Valid CRCs around garbage image data: the chunk walk passes, the decoder does not.
        var b = [UInt8](school.prefix(8 + 25)) // signature + IHDR
        let junk = [UInt8](repeating: 0xAB, count: 32)
        func chunk(_ type: String, _ body: [UInt8]) -> [UInt8] {
            let len = UInt32(body.count)
            let t = Array(type.utf8)
            let crc = PNGCheck.crc32(ArraySlice(t + body))
            return [UInt8(len >> 24), UInt8(len >> 16 & 0xFF), UInt8(len >> 8 & 0xFF), UInt8(len & 0xFF)] + t + body
                + [UInt8(crc >> 24), UInt8(crc >> 16 & 0xFF), UInt8(crc >> 8 & 0xFF), UInt8(crc & 0xFF)]
        }
        b += chunk("IDAT", junk) + chunk("IEND", [])
        #expect(throws: PNGCheck.Failure.doesNotDecode) { try PNGCheck.check(Data(b)) }
    }

    @Test func theCacheKeepsValidIconsByHashInMemoryAndOnDisk() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("hubkit-icons-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: dir) }
        let cache = IconCache(directory: dir)
        #expect(await cache.store(school))
        #expect(await cache.icon(hash: "98f7e2d3ca0c09d2") == school)
        #expect(FileManager.default.fileExists(atPath: dir.appendingPathComponent("98f7e2d3ca0c09d2.png").path))
        // A new cache on the same folder finds it.
        #expect(await IconCache(directory: dir).icon(hash: "98f7e2d3ca0c09d2") == school)
        // Not an icon: not kept.
        #expect(await cache.store(makePNG(64, 32)) == false)
        // A file that no longer matches its name is dropped.
        try hello.write(to: dir.appendingPathComponent("0000000000000000.png"))
        #expect(await IconCache(directory: dir).icon(hash: "0000000000000000") == nil)
        #expect(!FileManager.default.fileExists(atPath: dir.appendingPathComponent("0000000000000000.png").path))
        #expect(await cache.icon(hash: "../../etc/passwd") == nil)
        await cache.clear()
        #expect(await cache.icon(hash: "98f7e2d3ca0c09d2") == nil)
    }

    @Test func theMemoryCacheIsBounded() async {
        let cache = IconCache(directory: nil, memoryLimit: 1)
        await cache.store(school)
        await cache.store(hello)
        #expect(await cache.icon(hash: "98f7e2d3ca0c09d2") == nil)
        #expect(await cache.icon(hash: "7f4712f6c774af28") == hello)
    }

    @Test func moduleIconsFromAHub() async throws {
        let hub = FakeHub()
        let icons = ModuleIcons(api: hub, cache: IconCache(directory: nil))
        let hashes = try await icons.hashes()
        #expect(hashes == ["school": "98f7e2d3ca0c09d2", "hello": "7f4712f6c774af28"]) // the superadmin sees hello too
        #expect(try await icons.icon(moduleID: "school", hash: "98f7e2d3ca0c09d2") == school)
        // A hash that does not match the bytes: refused, and not asked again.
        #expect(try await icons.icon(moduleID: "school", hash: "0123456789abcdef") == nil)
        #expect(try await icons.icon(moduleID: "photos", hash: "not-a-hash") == nil)
        await #expect(throws: HubError.self) { _ = try await icons.icon(moduleID: "photos", hash: "1111111111111111") }

        let member = ModuleIcons(api: FakeHub(scenario: .member), cache: IconCache(directory: nil))
        #expect(try await member.hashes() == ["school": "98f7e2d3ca0c09d2"])
    }

    /// The web's tileColor (gatekeeper ui/src/lib/tiles.ts) for these ids, computed by its own code in Node.
    @Test(arguments: [
        ("school", 2_672_925_897, TileColor.indigo), ("photos", 3_767_043_248, .blue), ("hello", 1_335_831_723, .pink),
        ("notes", 2_206_293_706, .purple), ("weather", 910_182_291, .pink), ("librus", 4_195_337_642, .purple),
        ("kinder", 3_107_557_088, .blue), ("monobank", 3_193_402_860, .orange), ("reminders", 557_447_092, .orange),
        ("telegram", 3_882_847_574, .green), ("per_alice", 3_381_459_515, .pink), ("per_bob", 1_422_383_936, .blue),
        ("acc_family", 3_566_054_679, .gray), ("acc_kowalscy", 1_040_926_668, .orange),
        ("acc_nowak", 3_196_848_393, .indigo), ("", 2_166_136_261, .teal), ("Ä", 1_091_250_323, .pink),
        ("семья", 2_072_526_700, .orange), ("家族", 111_697_330, .purple), ("👨‍👩‍👧", 4_192_660_920, .blue),
        ("a-very-long-module-id-with-dashes-123", 1_425_963_052, .orange),
    ] as [(String, UInt32, TileColor)])
    func tileColoursMatchTheWeb(id: String, hash: UInt32, color: TileColor) {
        #expect(TilePalette.fnv1a(id) == hash)
        #expect(TilePalette.color(for: id) == color)
    }

    @Test func thePaletteValues() {
        #expect(TilePalette.order.map(\.rawValue) == ["blue", "indigo", "purple", "pink", "orange", "teal", "green", "gray"])
        #expect(TileColor.blue.lightRGB == 0x0A84FF && TileColor.blue.darkRGB == 0x0A84FF)
        #expect(TileColor.gray.lightRGB == 0x8E8E93)
        #expect(Set(TileColor.allCases.map(\.lightRGB)).count == 8)
    }
}
