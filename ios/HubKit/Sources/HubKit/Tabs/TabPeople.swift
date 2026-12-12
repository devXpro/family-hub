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

    enum CodingKeys: String, CodingKey { case id, name, initial, me }

    public init(id: String, name: String, initial: String? = nil, me: Bool = false) {
        self.id = id
        self.name = name
        self.initial = initial
        self.me = me
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        initial = try c.decodeIfPresent(String.self, forKey: .initial).flatMap { $0.isEmpty ? nil : $0 }
        me = try c.decodeIfPresent(Bool.self, forKey: .me) ?? false
    }

    /// The letter in the circle: `initial`, else the name's first grapheme upper-cased.
    public var displayInitial: String { PeoplePalette.initial(initial: initial, name: name) }

    /// The palette entry of this person.
    public var colorIndex: Int { PeoplePalette.index(for: id) }
}

/// The people palette and the rule that picks a colour from an id: `PeoplePalette[fnv1a32(utf8(id)) % 8]`. The hex
/// values are the contract's (light / dark); web and iOS keep a copy and test it against the same vectors.
public enum PeoplePalette {
    /// One entry: the light and the dark hex (`RRGGBB`).
    public struct Entry: Sendable, Hashable {
        public let name: String
        public let light: UInt32
        public let dark: UInt32
    }

    public static let entries: [Entry] = [
        Entry(name: "blue", light: 0x007AFF, dark: 0x0A84FF),
        Entry(name: "purple", light: 0xAF52DE, dark: 0xBF5AF2),
        Entry(name: "orange", light: 0xFF9500, dark: 0xFF9F0A),
        Entry(name: "pink", light: 0xFF2D55, dark: 0xFF375F),
        Entry(name: "teal", light: 0x30B0C7, dark: 0x40C8E0),
        Entry(name: "green", light: 0x34C759, dark: 0x30D158),
        Entry(name: "indigo", light: 0x5856D6, dark: 0x5E5CE6),
        Entry(name: "brown", light: 0xA2845E, dark: 0xAC8E68),
    ]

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
