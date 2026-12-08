import Foundation

/// `GET /api/me/sessions`: one of the person's live sessions, browser or app.
public struct SessionInfo: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var kind: SessionKind
    /// English, for logs: "AI Family Hub on iPhone". A localized UI builds its own text from `client`, `platform`
    /// and `kind`.
    public var label: String
    /// The browser or the app ("Chrome", "AI Family Hub"); nil when unknown.
    public var client: String?
    /// "iPhone", "Mac", ...; nil when unknown.
    public var platform: String?
    public var createdAt: Date
    public var lastSeenAt: Date
    public var expiresAt: Date
    /// The session of this request.
    public var current: Bool

    enum CodingKeys: String, CodingKey {
        case id, kind, label, client, platform, current
        case createdAt = "created_at"
        case lastSeenAt = "last_seen_at"
        case expiresAt = "expires_at"
    }

    public init(id: String, kind: SessionKind, label: String, client: String?, platform: String?, createdAt: Date,
                lastSeenAt: Date, expiresAt: Date, current: Bool) {
        self.id = id
        self.kind = kind
        self.label = label
        self.client = client
        self.platform = platform
        self.createdAt = createdAt
        self.lastSeenAt = lastSeenAt
        self.expiresAt = expiresAt
        self.current = current
    }
}

/// A link just made: a member invite, a device link. The URL is answered once and never again.
public struct CreatedLink: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    /// `<public URL>/join#t=<token>`: secret until redeemed. Never log it.
    public var url: String
    public var expiresAt: Date

    enum CodingKeys: String, CodingKey {
        case id, url
        case expiresAt = "expires_at"
    }

    public init(id: String, url: String, expiresAt: Date) {
        self.id = id
        self.url = url
        self.expiresAt = expiresAt
    }
}

/// `GET /api/me/device-links`: a pending device link of the person.
public struct DeviceLink: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var createdAt: Date
    public var expiresAt: Date

    enum CodingKeys: String, CodingKey {
        case id
        case createdAt = "created_at"
        case expiresAt = "expires_at"
    }

    public init(id: String, createdAt: Date, expiresAt: Date) {
        self.id = id
        self.createdAt = createdAt
        self.expiresAt = expiresAt
    }
}

/// A recovery link just made (`POST …/recovery`).
public struct CreatedRecoveryLink: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    /// Secret until redeemed. Never log it.
    public var url: String
    public var expiresAt: Date
    /// Whose access it restores.
    public var person: PersonRef

    enum CodingKeys: String, CodingKey {
        case id, url, person
        case expiresAt = "expires_at"
    }

    public init(id: String, url: String, expiresAt: Date, person: PersonRef) {
        self.id = id
        self.url = url
        self.expiresAt = expiresAt
        self.person = person
    }
}

/// A live recovery link as a member row (`GET /api/account`) or an owner row (`GET /api/admin/accounts`) shows it.
public struct RecoveryLinkInfo: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var createdAt: Date
    public var expiresAt: Date
    public var createdBy: PersonRef

    enum CodingKeys: String, CodingKey {
        case id
        case createdAt = "created_at"
        case expiresAt = "expires_at"
        case createdBy = "created_by"
    }

    public init(id: String, createdAt: Date, expiresAt: Date, createdBy: PersonRef) {
        self.id = id
        self.createdAt = createdAt
        self.expiresAt = expiresAt
        self.createdBy = createdBy
    }
}

/// What a member or owner row says about recovering that person. The hub sends the `recovery` key only when the viewer
/// may recover them (its value is the live link, or `null` when there is none); the key is absent otherwise. A plain
/// optional could not tell the two apart, so rows decode it with `RecoveryState.decode(from:forKey:)`.
public enum RecoveryState: Sendable, Hashable {
    /// The key is absent: the viewer may not recover this person.
    case notAllowed
    /// The viewer may recover this person: with a live link, or `nil` when there is none (`null`).
    case allowed(RecoveryLinkInfo?)

    /// May the viewer recover this person?
    public var isAllowed: Bool {
        if case .allowed = self { return true }
        return false
    }

    /// The live link, when there is one.
    public var link: RecoveryLinkInfo? {
        if case .allowed(let link) = self { return link }
        return nil
    }

    /// Reads a row's `recovery` key: absent is `.notAllowed`, `null` is `.allowed(nil)`, an object is
    /// `.allowed(link)`.
    static func decode<Key: CodingKey>(from container: KeyedDecodingContainer<Key>, forKey key: Key) throws -> Self {
        guard container.contains(key) else { return .notAllowed }
        return .allowed(try container.decodeIfPresent(RecoveryLinkInfo.self, forKey: key))
    }

    /// Writes it the way the hub does: nothing, `null` or the link.
    func encode<Key: CodingKey>(to container: inout KeyedEncodingContainer<Key>, forKey key: Key) throws {
        switch self {
        case .notAllowed: break
        case .allowed(let link?): try container.encode(link, forKey: key)
        case .allowed(nil): try container.encodeNil(forKey: key)
        }
    }
}
