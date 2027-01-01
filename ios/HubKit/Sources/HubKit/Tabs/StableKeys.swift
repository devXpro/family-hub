import Foundation

/// An item with a key that stays the same across reads («Screen = one frame»): a refresh that inserts a block or a
/// fact keeps the identity of everything else, so a changed text changes in place and nothing below it is redrawn.
public struct Keyed<Item>: Identifiable {
    /// The item's base key, then `#` and how many items before it had the same base.
    public let id: String
    /// Where the item is in its list.
    public let index: Int
    public let item: Item
}

extension Keyed: Sendable where Item: Sendable {}
extension Keyed: Equatable where Item: Equatable {}

public enum StableKeys {
    /// Keys `items` by `base` and an ordinal among equal bases: never by position alone.
    public static func keyed<Item>(_ items: [Item], by base: (Item) -> String) -> [Keyed<Item>] {
        var seen: [String: Int] = [:]
        return items.enumerated().map { index, item in
            let key = base(item)
            let ordinal = seen[key, default: 0]
            seen[key] = ordinal + 1
            return Keyed(id: "\(key)#\(ordinal)", index: index, item: item)
        }
    }
}

extension TabBlock {
    /// A page's blocks by kind and title (`facts#Login#0`).
    public static func keyed(_ blocks: [TabBlock]) -> [Keyed<TabBlock>] {
        StableKeys.keyed(blocks) { "\($0.type)#\($0.title ?? "")" }
    }

    /// The facts by label.
    public var keyedFacts: [Keyed<TabFact>] { StableKeys.keyed(facts, by: \.label) }
}
