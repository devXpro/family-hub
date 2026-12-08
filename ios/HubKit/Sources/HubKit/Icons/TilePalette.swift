import Foundation

/// A tile colour: the iOS Settings palette the web uses for modules without an icon, people and families
/// (the gatekeeper UI's `ui/src/lib/tiles.ts`, `ui/src/styles/tokens.css`).
public enum TileColor: String, Sendable, Hashable, CaseIterable {
    case blue, indigo, purple, pink, orange, teal, green, gray

    /// The colour as `0xRRGGBB` in light appearance.
    public var lightRGB: UInt32 { Self.values[self]!.light }
    /// The colour as `0xRRGGBB` in dark appearance (the web uses the same values in both).
    public var darkRGB: UInt32 { Self.values[self]!.dark }

    private static let values: [TileColor: (light: UInt32, dark: UInt32)] = [
        .blue: (0x0A84FF, 0x0A84FF),
        .indigo: (0x5E5CE6, 0x5E5CE6),
        .purple: (0xBF5AF2, 0xBF5AF2),
        .pink: (0xFF375F, 0xFF375F),
        .orange: (0xFF9F0A, 0xFF9F0A),
        .teal: (0x40C8E0, 0x40C8E0),
        .green: (0x30D158, 0x30D158),
        .gray: (0x8E8E93, 0x8E8E93),
    ]
}

/// The web's stable pick of a tile colour for any id.
public enum TilePalette {
    /// The palette in the web's order: the hash picks by index.
    public static let order: [TileColor] = [.blue, .indigo, .purple, .pink, .orange, .teal, .green, .gray]

    /// FNV-1a (32 bit) over the id's UTF-16 code units, as the web's `charCodeAt` loop computes it.
    public static func fnv1a(_ id: String) -> UInt32 {
        var h: UInt32 = 0x811C_9DC5
        for unit in id.utf16 {
            h ^= UInt32(unit)
            h = h &* 0x0100_0193
        }
        return h
    }

    /// The index into `order` for `id`.
    public static func index(for id: String) -> Int { Int(fnv1a(id) % UInt32(order.count)) }

    /// The tile colour for `id` (a module without an icon, a person, a family).
    public static func color(for id: String) -> TileColor { order[index(for: id)] }
}
