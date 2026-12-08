import Foundation

/// A person's role in their account.
public enum Role: String, Sendable, Hashable, Codable {
    case owner
    case member
}

/// The signed-in person (`person` of `GET /api/me` and of a sign-in).
public struct MePerson: Sendable, Hashable, Codable {
    public var id: String
    public var name: String
    public var role: Role
    public var superadmin: Bool

    public init(id: String, name: String, role: Role, superadmin: Bool) {
        self.id = id
        self.name = name
        self.role = role
        self.superadmin = superadmin
    }
}

/// An account's id and name.
public struct AccountRef: Sendable, Hashable, Codable {
    public var id: String
    public var name: String

    public init(id: String, name: String) {
        self.id = id
        self.name = name
    }
}

/// A person's id and name.
public struct PersonRef: Sendable, Hashable, Codable {
    public var id: String
    public var name: String

    public init(id: String, name: String) {
        self.id = id
        self.name = name
    }
}

/// The once-shown notice after a recovery link of the person was redeemed (NATIVE.md "The notice").
public struct RecoveryNotice: Sendable, Hashable, Codable {
    /// When the access was restored.
    public var at: Date
    /// Who restored it.
    public var by: PersonRef

    public init(at: Date, by: PersonRef) {
        self.at = at
        self.by = by
    }
}

/// A recovery link someone made for the signed-in person that is still live: the person is told, so a link they did
/// not expect can be reported (`pending_recovery` of `GET /api/me`).
public struct PendingRecovery: Sendable, Hashable, Codable {
    /// Who made the link.
    public var createdBy: PersonRef
    /// When the link stops working.
    public var expiresAt: Date

    enum CodingKeys: String, CodingKey {
        case createdBy = "created_by"
        case expiresAt = "expires_at"
    }

    public init(createdBy: PersonRef, expiresAt: Date) {
        self.createdBy = createdBy
        self.expiresAt = expiresAt
    }
}

/// `GET /api/me`.
public struct Me: Sendable, Hashable, Codable {
    public var person: MePerson
    public var account: AccountRef
    /// Until when the session's step-up holds; nil when it does not.
    public var stepUpUntil: Date?
    /// Present after a recovery, until acknowledged (`DELETE /api/me/recovery-notice`).
    public var recoveryNotice: RecoveryNotice?
    /// Present while a recovery link made for this person is live; omitted by the hub when there is none.
    public var pendingRecovery: PendingRecovery?

    enum CodingKeys: String, CodingKey {
        case person, account
        case stepUpUntil = "step_up_until"
        case recoveryNotice = "recovery_notice"
        case pendingRecovery = "pending_recovery"
    }

    public init(person: MePerson, account: AccountRef, stepUpUntil: Date? = nil, recoveryNotice: RecoveryNotice? = nil,
                pendingRecovery: PendingRecovery? = nil) {
        self.person = person
        self.account = account
        self.stepUpUntil = stepUpUntil
        self.recoveryNotice = recoveryNotice
        self.pendingRecovery = pendingRecovery
    }
}

/// The kind of a one-time link.
public enum InviteKind: Sendable, Hashable, Codable {
    case setup, owner, member, device, recovery
    case other(String)

    public init(from decoder: Decoder) throws {
        let s = try decoder.singleValueContainer().decode(String.self)
        switch s {
        case "setup": self = .setup
        case "owner": self = .owner
        case "member": self = .member
        case "device": self = .device
        case "recovery": self = .recovery
        default: self = .other(s)
        }
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(wire)
    }

    /// The kind as the hub writes it.
    public var wire: String {
        switch self {
        case .setup: "setup"
        case .owner: "owner"
        case .member: "member"
        case .device: "device"
        case .recovery: "recovery"
        case .other(let s): s
        }
    }
}

/// `POST /api/auth/token`: what a link is, before anything is redeemed.
public struct TokenInfo: Sendable, Hashable, Codable {
    public var kind: InviteKind
    /// The invitee's name; for `device` and `recovery`, the person the link belongs to.
    public var name: String
    public var accountName: String?
    /// An owner invite into an account that has an owner already.
    public var coOwner: Bool
    /// For `recovery`: who made the link.
    public var issuedBy: String?

    enum CodingKeys: String, CodingKey {
        case kind, name
        case accountName = "account_name"
        case coOwner = "co_owner"
        case issuedBy = "issued_by"
    }

    public init(kind: InviteKind, name: String, accountName: String? = nil, coOwner: Bool = false,
                issuedBy: String? = nil) {
        self.kind = kind
        self.name = name
        self.accountName = accountName
        self.coOwner = coOwner
        self.issuedBy = issuedBy
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = try c.decode(InviteKind.self, forKey: .kind)
        name = try c.decode(String.self, forKey: .name)
        accountName = try c.decodeIfPresent(String.self, forKey: .accountName)
        coOwner = try c.decodeIfPresent(Bool.self, forKey: .coOwner) ?? false
        issuedBy = try c.decodeIfPresent(String.self, forKey: .issuedBy)
    }
}

/// The WebAuthn options of a ceremony's begin, exactly as the hub sent them (the JSON of `options`). HubKit does not
/// read them: the platform passkey API or the app authenticator (package K2) does.
public struct WebAuthnOptions: Sendable, Hashable {
    /// The JSON object of `options`.
    public let json: Data

    public init(json: Data) { self.json = json }
}

/// How a session's token travels (NATIVE.md "Kind and label").
public enum SessionKind: String, Sendable, Hashable, Codable {
    /// The session cookie.
    case browser
    /// `Authorization: Session <token>`.
    case app
}

/// A session's secret, handed to a native client by a sign-in or a rotation (NATIVE.md `SessionToken`).
public struct SessionToken: Sendable, Hashable, Codable, CustomStringConvertible {
    /// The public session id (`ses_…`).
    public var id: String
    /// The 43-character token. Never log it.
    public var token: String
    public var kind: SessionKind
    /// The absolute end (7 days after sign-in).
    public var expiresAt: Date
    /// The session also ends after this long without a request.
    public var idleTimeoutSeconds: Int

    enum CodingKeys: String, CodingKey {
        case id, token, kind
        case expiresAt = "expires_at"
        case idleTimeoutSeconds = "idle_timeout_seconds"
    }

    public init(id: String, token: String, kind: SessionKind = .app, expiresAt: Date, idleTimeoutSeconds: Int) {
        self.id = id
        self.token = token
        self.kind = kind
        self.expiresAt = expiresAt
        self.idleTimeoutSeconds = idleTimeoutSeconds
    }

    /// True for a well-formed token: 43 characters of base64url.
    public static func isWellFormed(_ token: String) -> Bool {
        token.utf8.count == 43 && token.utf8.allSatisfy { b in
            (b >= 65 && b <= 90) || (b >= 97 && b <= 122) || (b >= 48 && b <= 57) || b == 45 || b == 95
        }
    }

    /// Never prints the token.
    public var description: String { "SessionToken(\(id), \(kind.rawValue), expires \(HubJSON.formatTime(expiresAt)))" }
}

/// The answer of `login/finish` and `register/finish`: who signed in. With the header transport the hub also hands
/// over the session (`session`); the client keeps it and does not pass the token on.
public struct SignedIn: Sendable, Hashable, Codable {
    public var person: MePerson
    public var account: AccountRef
    /// The session, with `"session_transport": "header"`.
    public var session: SessionToken?

    public init(person: MePerson, account: AccountRef, session: SessionToken? = nil) {
        self.person = person
        self.account = account
        self.session = session
    }
}

/// The answer of `stepup/finish`.
public struct StepUp: Sendable, Hashable, Codable {
    /// Until when the step-up holds (5 minutes).
    public var stepUpUntil: Date

    enum CodingKeys: String, CodingKey {
        case stepUpUntil = "step_up_until"
    }

    public init(stepUpUntil: Date) { self.stepUpUntil = stepUpUntil }
}

/// The answer of a rotation (`POST /api/me/sessions/revoke`, `DELETE /api/me/passkeys/{id}`) to a native client.
struct RotatedSession: Sendable, Hashable, Codable {
    var session: SessionToken
}

/// `GET /api/me/passkeys`: one of the person's passkeys.
public struct Passkey: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    public var createdAt: Date
    public var lastUsedAt: Date?
    /// The app's name when the passkey's AAGUID is a known app's ("Family Hub AI"); nil otherwise.
    public var app: String?

    enum CodingKeys: String, CodingKey {
        case id, name, app
        case createdAt = "created_at"
        case lastUsedAt = "last_used_at"
    }

    public init(id: String, name: String, createdAt: Date, lastUsedAt: Date? = nil, app: String? = nil) {
        self.id = id
        self.name = name
        self.createdAt = createdAt
        self.lastUsedAt = lastUsedAt
        self.app = app
    }
}
