import Foundation

// People on a row and the colour of each (docs/CONTRACT.md "Tabs"; the tab-redesign SPEC §1): a person is drawn as a
// circle in a colour that follows only their id, so everyone has one colour everywhere, on every screen and in the web.

/// A person a row (or a page) is about, e.g. whom a reminder is for.
public struct TabPerson: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    /// 1...40 characters, e.g. "Alice" or the viewer's own word "You".
    public var name: String
    /// One grapheme; nil: the first grapheme of `name`, upper-cased (`displayInitial`).
    public var initial: String?
    /// The viewer: the apps may order it first.
    public var me: Bool
    /// The person's palette index (0...7) in the family's order, set by the hub; nil: the hash of the id
    /// (`colorIndex`). A person outside the family has none.
    public var color: Int?

    enum CodingKeys: String, CodingKey { case id, name, initial, me, color }

    public init(id: String, name: String, initial: String? = nil, me: Bool = false, color: Int? = nil) {
        self.id = id
        self.name = name
        self.initial = initial
        self.me = me
        self.color = color
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        initial = try c.decodeIfPresent(String.self, forKey: .initial).flatMap { $0.isEmpty ? nil : $0 }
        me = try c.decodeIfPresent(Bool.self, forKey: .me) ?? false
        color = try? c.decodeIfPresent(Int.self, forKey: .color)
    }

    /// The letter in the circle: `initial`, else the name's first grapheme upper-cased.
    public var displayInitial: String { PeoplePalette.initial(initial: initial, name: name) }

    /// The palette entry of this person: the hub's `color`, else the hash of the id.
    public var colorIndex: Int { PeoplePalette.index(color: color, id: id) }
}

/// The people palette and the rule that picks a colour from an id: `PeoplePalette[fnv1a32(utf8(id)) % 8]`. The hex
/// values are the contract's (light / dark); web and iOS keep a copy and test it against the same vectors.
public enum PeoplePalette {
    /// One entry: the light and the dark hex (`RRGGBB`), and the muted solid of a person's circle in dark mode.
    public struct Entry: Sendable, Hashable {
        public let name: String
        public let light: UInt32
        public let dark: UInt32
        /// `dark_solid`: a person's circle in dark mode (a monogram keeps `light` / `dark`, tinted).
        public let darkSolid: UInt32
    }

    public static let entries: [Entry] = [
        Entry(name: "blue", light: 0x007AFF, dark: 0x0A84FF, darkSolid: 0x2F6FC4),
        Entry(name: "purple", light: 0xAF52DE, dark: 0xBF5AF2, darkSolid: 0x7F57AD),
        Entry(name: "orange", light: 0xFF9500, dark: 0xFF9F0A, darkSolid: 0xC7862E),
        Entry(name: "pink", light: 0xFF2D55, dark: 0xFF375F, darkSolid: 0xC24E68),
        Entry(name: "teal", light: 0x30B0C7, dark: 0x40C8E0, darkSolid: 0x2A8698),
        Entry(name: "green", light: 0x34C759, dark: 0x30D158, darkSolid: 0x3E9E5C),
        Entry(name: "indigo", light: 0x5856D6, dark: 0x5E5CE6, darkSolid: 0x5B5AB8),
        Entry(name: "brown", light: 0xA2845E, dark: 0xAC8E68, darkSolid: 0x8C7458),
    ]

    /// The order the hub gives the family's people their colours in (`contract.PeopleOrder`): the i-th person by
    /// joining gets `familyOrder[i % 8]`.
    public static let familyOrder = [1, 4, 2, 3, 5, 0, 6, 7]

    /// A colour the hub set (0...7), else the hash of `id`.
    public static func index(color: Int?, id: String) -> Int {
        if let color, entries.indices.contains(color) { return color }
        return index(for: id)
    }

    /// FNV-1a, 32 bits, over the UTF-8 bytes (offset 0x811c9dc5, prime 0x01000193).
    public static func fnv1a32(_ text: String) -> UInt32 {
        var hash: UInt32 = 0x811c_9dc5
        for byte in text.utf8 {
            hash ^= UInt32(byte)
            hash = hash &* 0x0100_0193
        }
        return hash
    }

    /// The index of a person's colour in `entries`.
    public static func index(for id: String) -> Int { Int(fnv1a32(id) % UInt32(entries.count)) }

    /// The entry of a person's colour.
    public static func entry(for id: String) -> Entry { entries[index(for: id)] }

    /// `initial` when it is given, else the first grapheme of `name`, upper-cased; "?" for neither.
    public static func initial(initial: String?, name: String) -> String {
        if let initial, let first = initial.first { return String(first) }
        guard let first = name.first else { return "?" }
        return String(first).uppercased()
    }
}
