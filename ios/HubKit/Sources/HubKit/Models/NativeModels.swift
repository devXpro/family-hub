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
