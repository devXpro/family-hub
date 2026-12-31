import Foundation

// «Screen = one frame», the hub's side (hub v1.24.0, discovery `tab_etag`, `tab_pages_batch`, `tab_action_page`): a
// document's revision (`ETag` / `If-None-Match` → 304), the pages of up to 20 rows in one read, and the row's page in
// an action's or a form's answer. A rev is opaque: compared only for equality, kept in memory only, next to the copy
// it names.

/// A document read with the rev the client holds: the document as it is now, or `same` (304) when the client's copy
/// is still it.
public enum Revised<Value: Sendable>: Sendable {
    /// The document and its rev (nil from a hub without `tab_etag`).
    case fresh(Value, rev: String?)
    /// The copy the client holds is the module's answer right now.
    case same(rev: String)
}

extension Revised: Equatable where Value: Equatable {}

public enum Revision {
    /// The rev in an `ETag` header: an optional `W/` (Cloudflare weakens a strong tag when it compresses) and the
    /// quotes stripped. Nil for a missing or empty header.
    public static func from(etag: String?) -> String? {
        guard var tag = etag?.trimmingCharacters(in: .whitespaces) else { return nil }
        if tag.hasPrefix("W/") { tag.removeFirst(2) }
        if tag.count >= 2, tag.hasPrefix("\""), tag.hasSuffix("\"") { tag = String(tag.dropFirst().dropLast()) }
        return tag.isEmpty || tag.contains("\"") ? nil : tag
    }

    /// The `If-None-Match` value for a rev.
    public static func header(_ rev: String) -> String { "\"\(rev)\"" }

    /// A rev's own shape on the batch route (`^[A-Za-z0-9_-]{1,64}$`): another one is never sent.
    public static func isWellFormed(_ rev: String) -> Bool {
        (1...64).contains(rev.count) && rev.unicodeScalars.allSatisfy {
            CharacterSet.alphanumerics.contains($0) && $0.isASCII || $0 == "_" || $0 == "-"
        }
    }
}

/// A row whose page a batch read asks for, with the rev of the copy the client holds.
public struct PageRequest: Sendable, Hashable {
    public var section: String
    public var row: String
    public var rev: String?

    public init(section: String, row: String, rev: String? = nil) {
        self.section = section
        self.row = row
        self.rev = rev
    }

    /// The `row` query value: `<section>/<row>[/<rev>]`.
    public var query: String {
        if let rev, Revision.isWellFormed(rev) { return "\(section)/\(row)/\(rev)" }
        return "\(section)/\(row)"
    }
}

/// One entry of a batch read, in the request's order.
public struct PageEntry: Sendable, Hashable, Decodable {
    public enum Status: Sendable, Hashable {
        /// The page, as `GET …/tab/page` answers it.
        case page(TabPage)
        /// The rev the request gave is still the page.
        case same
        /// The row is gone for the person.
        case gone
        /// This entry failed (`upstream`, `internal`): the client keeps what it has and does not retry at once.
        case error(String)
    }

    public var section: String
    public var row: String
    public var rev: String?
    public var status: Status

    public init(section: String, row: String, rev: String? = nil, status: Status) {
        self.section = section
        self.row = row
        self.rev = rev
        self.status = status
    }

    enum CodingKeys: String, CodingKey { case section, row, rev, status, page, error }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        section = try c.decode(String.self, forKey: .section)
        row = try c.decode(String.self, forKey: .row)
        rev = (try? c.decodeIfPresent(String.self, forKey: .rev))?.flatMap { $0.isEmpty ? nil : $0 }
        switch try c.decode(String.self, forKey: .status) {
        case "page": status = .page(try c.decode(TabPage.self, forKey: .page))
        case "same": status = rev == nil ? .error("internal") : .same
        case "gone": status = .gone
        case "error": status = .error((try? c.decodeIfPresent(String.self, forKey: .error)) ?? nil ?? "internal")
        default: status = .error("internal")
        }
    }
}

/// The batch answer.
struct PageBatch: Decodable {
    let pages: [PageEntry]
}
