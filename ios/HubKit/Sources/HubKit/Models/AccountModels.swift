import Foundation

/// A person of the account (`members` of `GET /api/account`).
public struct Member: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    public var role: Role
    public var joinedAt: Date
    /// The viewer.
    public var you: Bool
    /// With a permission catalog only (not in Family Hub): the end of the person's access, nil for none.
    public var accessUntil: Date?
    /// With a permission catalog only: the permission ids ("all": everything).
    public var permissions: [String]?
    /// With a permission catalog only: whether the person may still sign in.
    public var active: Bool?
    /// Whether the viewer may recover this person, and their live recovery link if there is one (the hub sends the key
    /// only to a viewer who may recover them, and only with recovery on).
    public var recovery: RecoveryState

    enum CodingKeys: String, CodingKey {
        case id, name, role, you, permissions, active, recovery
        case joinedAt = "joined_at"
        case accessUntil = "access_until"
    }

    public init(id: String, name: String, role: Role, joinedAt: Date, you: Bool, accessUntil: Date? = nil,
                permissions: [String]? = nil, active: Bool? = nil, recovery: RecoveryState = .notAllowed) {
        self.id = id
        self.name = name
        self.role = role
        self.joinedAt = joinedAt
        self.you = you
        self.accessUntil = accessUntil
        self.permissions = permissions
        self.active = active
        self.recovery = recovery
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        role = try c.decode(Role.self, forKey: .role)
        joinedAt = try c.decode(Date.self, forKey: .joinedAt)
        you = try c.decode(Bool.self, forKey: .you)
        accessUntil = try c.decodeIfPresent(Date.self, forKey: .accessUntil)
        permissions = try c.decodeIfPresent([String].self, forKey: .permissions)
        active = try c.decodeIfPresent(Bool.self, forKey: .active)
        recovery = try RecoveryState.decode(from: c, forKey: .recovery)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(name, forKey: .name)
        try c.encode(role, forKey: .role)
        try c.encode(joinedAt, forKey: .joinedAt)
        try c.encode(you, forKey: .you)
        try c.encodeIfPresent(accessUntil, forKey: .accessUntil)
        try c.encodeIfPresent(permissions, forKey: .permissions)
        try c.encodeIfPresent(active, forKey: .active)
        try recovery.encode(to: &c, forKey: .recovery)
    }
}

/// A pending invite of the account.
public struct InviteRow: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    public var expiresAt: Date
    /// "owner" for a co-owner's invite (co-owners only).
    public var role: Role?
    public var accessUntil: Date?
    public var permissions: [String]?

    enum CodingKeys: String, CodingKey {
        case id, name, role, permissions
        case expiresAt = "expires_at"
        case accessUntil = "access_until"
    }

    public init(id: String, name: String, expiresAt: Date, role: Role? = nil, accessUntil: Date? = nil,
                permissions: [String]? = nil) {
        self.id = id
        self.name = name
        self.expiresAt = expiresAt
        self.role = role
        self.accessUntil = accessUntil
        self.permissions = permissions
    }
}

/// `POST /api/account/invites`. The access fields only with a catalog, `role` only with co-owners; Family Hub sends
/// the name.
public struct InviteRequest: Sendable, Hashable, Codable {
    public var name: String
    public var role: Role?
    public var accessUntil: Date?
    public var permissions: [String]?

    enum CodingKeys: String, CodingKey {
        case name, role, permissions
        case accessUntil = "access_until"
    }

    public init(name: String, role: Role? = nil, accessUntil: Date? = nil, permissions: [String]? = nil) {
        self.name = name
        self.role = role
        self.accessUntil = accessUntil
        self.permissions = permissions
    }
}

/// What the account says about the viewer deleting their own account (`self_delete` of `GET /api/account`, NATIVE.md
/// "Deleting your own account"). The field is absent while the hub does not offer the feature.
public enum SelfDelete: String, Sendable, Hashable, Codable {
    /// The viewer may delete themselves now.
    case allowed
    /// The viewer is the family's last active owner: only deleting the family is left.
    case lastOwner = "last_owner"
    /// The viewer is the hub's superadmin: the operator manages that account on the server.
    case superadmin
}

/// `GET /api/account`: the gatekeeper's account with the hub's modules.
public struct Account: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    public var members: [Member]
    public var invites: [InviteRow]
    /// The family's modules: every one visible to it for the owner, the enabled ones for a member.
    public var modules: [AccountModule]
    /// Person-scoped modules switched off or hidden while the viewer is still signed in to them.
    public var leaving: [LeavingModule]
    /// Whether the viewer may delete their own account; nil when the hub does not offer it (or says a word this app
    /// does not know).
    public var selfDelete: SelfDelete?
    /// Person id → the palette index the hub gives each of the family's people (`people_colors`), so a member's colour
    /// outside a tab document agrees with their pills; nil from an older hub.
    public var peopleColors: [String: Int]?

    enum CodingKeys: String, CodingKey {
        case id, name, members, invites, modules, leaving
        case selfDelete = "self_delete"
        case peopleColors = "people_colors"
    }

    public init(id: String, name: String, members: [Member], invites: [InviteRow], modules: [AccountModule],
                leaving: [LeavingModule], selfDelete: SelfDelete? = nil, peopleColors: [String: Int]? = nil) {
        self.selfDelete = selfDelete
        self.peopleColors = peopleColors
        self.id = id
        self.name = name
        self.members = members
        self.invites = invites
        self.modules = modules
        self.leaving = leaving
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        members = try c.decodeList([Member].self, forKey: .members)
        invites = try c.decodeList([InviteRow].self, forKey: .invites)
        modules = try c.decodeList([AccountModule].self, forKey: .modules)
        leaving = try c.decodeList([LeavingModule].self, forKey: .leaving)
        // An unknown word is "not offered", never a failed read.
        selfDelete = (try? c.decodeIfPresent(String.self, forKey: .selfDelete)).flatMap(SelfDelete.init(rawValue:))
        peopleColors = (try? c.decodeIfPresent([String: Int].self, forKey: .peopleColors))?
            .filter { PeoplePalette.entries.indices.contains($0.value) }
    }

    /// A family member's palette index: the hub's, else the hash of the id.
    public func colorIndex(of personID: String) -> Int {
        PeoplePalette.index(color: peopleColors?[personID], id: personID)
    }
}

/// A resource (in Family Hub: a module) a connection is for: the hub sends its id, or an object with one.
public struct ResourceRef: Sendable, Hashable, Codable {
    public var id: String
    public var name: String?

    public init(id: String, name: String? = nil) {
        self.id = id
        self.name = name
    }

    enum CodingKeys: String, CodingKey { case id, name }

    public init(from decoder: Decoder) throws {
        if let s = try? decoder.singleValueContainer().decode(String.self) {
            id = s
            name = nil
            return
        }
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name)
    }

    public func encode(to encoder: Encoder) throws {
        if let name {
            var c = encoder.container(keyedBy: CodingKeys.self)
            try c.encode(id, forKey: .id)
            try c.encode(name, forKey: .name)
        } else {
            var c = encoder.singleValueContainer()
            try c.encode(id)
        }
    }
}

/// `GET /api/account/connections`: an AI connection (an OAuth grant) of the account, or an application's standing key.
public struct Connection: Sendable, Hashable, Codable, Identifiable {
    /// The id `DELETE /api/account/connections/{id}` takes (`grant_id`, else a bare `id`).
    public var id: String
    public var resource: ResourceRef
    /// "chatgpt", "claude", ...
    public var assistant: String
    public var clientName: String
    public var label: String?
    public var person: PersonRef
    public var createdAt: Date?
    public var lastUsedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, resource, assistant, label, person
        case grantID = "grant_id"
        case clientName = "client_name"
        case createdAt = "created_at"
        case lastUsedAt = "last_used_at"
    }

    public init(id: String, resource: ResourceRef, assistant: String, clientName: String, label: String? = nil,
                person: PersonRef, createdAt: Date? = nil, lastUsedAt: Date? = nil) {
        self.id = id
        self.resource = resource
        self.assistant = assistant
        self.clientName = clientName
        self.label = label
        self.person = person
        self.createdAt = createdAt
        self.lastUsedAt = lastUsedAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let grant = try c.decodeIfPresent(String.self, forKey: .grantID)
        let bare = try c.decodeIfPresent(String.self, forKey: .id)
        guard let id = (grant?.isEmpty == false ? grant : nil) ?? bare else {
            throw DecodingError.keyNotFound(CodingKeys.grantID, .init(codingPath: c.codingPath,
                                                                      debugDescription: "a connection has no id"))
        }
        self.id = id
        resource = try c.decode(ResourceRef.self, forKey: .resource)
        assistant = try c.decode(String.self, forKey: .assistant)
        clientName = try c.decode(String.self, forKey: .clientName)
        label = try c.decodeIfPresent(String.self, forKey: .label)
        person = try c.decode(PersonRef.self, forKey: .person)
        createdAt = try c.decodeIfPresent(Date.self, forKey: .createdAt)
        lastUsedAt = try c.decodeIfPresent(Date.self, forKey: .lastUsedAt)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .grantID)
        try c.encode(resource, forKey: .resource)
        try c.encode(assistant, forKey: .assistant)
        try c.encode(clientName, forKey: .clientName)
        try c.encodeIfPresent(label, forKey: .label)
        try c.encode(person, forKey: .person)
        try c.encodeIfPresent(createdAt, forKey: .createdAt)
        try c.encodeIfPresent(lastUsedAt, forKey: .lastUsedAt)
    }
}

/// One line of the account's or the system's audit log.
public struct AuditEntry: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var at: Date
    /// "auth.login", "module.deploy", ...
    public var action: String
    /// The person who did it; nil for the system.
    public var actorID: String?
    public var actorName: String?
    public var target: String?
    public var detail: [String: String]
    public var ip: String?

    enum CodingKeys: String, CodingKey {
        case id, at, action, actor, target, detail, ip
        case actorName = "actor_name"
    }

    enum ActorKeys: String, CodingKey { case id, name }

    public init(id: String, at: Date, action: String, actorID: String? = nil, actorName: String? = nil,
                target: String? = nil, detail: [String: String] = [:], ip: String? = nil) {
        self.id = id
        self.at = at
        self.action = action
        self.actorID = actorID
        self.actorName = actorName
        self.target = target
        self.detail = detail
        self.ip = ip
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        at = try c.decode(Date.self, forKey: .at)
        action = try c.decode(String.self, forKey: .action)
        actorName = try c.decodeIfPresent(String.self, forKey: .actorName)
        // actor: a person id, an object {id, name?}, or null.
        if let s = try? c.decodeIfPresent(String.self, forKey: .actor) {
            actorID = s
        } else if let o = try? c.nestedContainer(keyedBy: ActorKeys.self, forKey: .actor) {
            actorID = try o.decode(String.self, forKey: .id)
            actorName = try o.decodeIfPresent(String.self, forKey: .name) ?? actorName
        } else {
            actorID = nil
        }
        target = try c.decodeIfPresent(String.self, forKey: .target)
        detail = try c.decodeIfPresent([String: String].self, forKey: .detail) ?? [:]
        ip = try c.decodeIfPresent(String.self, forKey: .ip)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(at, forKey: .at)
        try c.encode(action, forKey: .action)
        try c.encode(actorID, forKey: .actor)
        try c.encodeIfPresent(actorName, forKey: .actorName)
        try c.encodeIfPresent(target, forKey: .target)
        try c.encode(detail, forKey: .detail)
        try c.encodeIfPresent(ip, forKey: .ip)
    }
}

/// An owner of an account, as the superadmin's account list shows it with recovery on.
public struct AdminOwner: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    /// Whether the viewer may recover this owner, and their live recovery link if there is one.
    public var recovery: RecoveryState

    enum CodingKeys: String, CodingKey {
        case id, name, recovery
    }

    public init(id: String, name: String, recovery: RecoveryState = .notAllowed) {
        self.id = id
        self.name = name
        self.recovery = recovery
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        recovery = try RecoveryState.decode(from: c, forKey: .recovery)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(name, forKey: .name)
        try recovery.encode(to: &c, forKey: .recovery)
    }
}

/// `GET /api/admin/accounts`: an account as the superadmin sees it (counts only, never its data).
public struct AdminAccount: Sendable, Hashable, Codable, Identifiable {
    public var id: String
    public var name: String
    /// How many people.
    public var members: Int
    /// How many modules it has switched on.
    public var modules: Int
    public var createdAt: Date
    /// Its owners who are not superadmins, oldest first; only with recovery on.
    public var owners: [AdminOwner]?

    enum CodingKeys: String, CodingKey {
        case id, name, members, modules, owners
        case createdAt = "created_at"
    }

    public init(id: String, name: String, members: Int, modules: Int, createdAt: Date, owners: [AdminOwner]? = nil) {
        self.id = id
        self.name = name
        self.members = members
        self.modules = modules
        self.createdAt = createdAt
        self.owners = owners
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        members = try c.decodeCount(forKey: .members)
        modules = try c.decodeCount(forKey: .modules)
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        owners = try c.decodeIfPresent([AdminOwner].self, forKey: .owners)
    }
}

/// `POST /api/admin/accounts`: the new account and its owner's invite.
public struct AdminAccountCreated: Sendable, Hashable, Codable {
    public struct Invite: Sendable, Hashable, Codable {
        /// Secret until redeemed. Never log it.
        public var url: String
        public var expiresAt: Date

        enum CodingKeys: String, CodingKey {
            case url
            case expiresAt = "expires_at"
        }

        public init(url: String, expiresAt: Date) {
            self.url = url
            self.expiresAt = expiresAt
        }
    }

    public var account: AccountRef
    public var invite: Invite

    public init(account: AccountRef, invite: Invite) {
        self.account = account
        self.invite = invite
    }
}
