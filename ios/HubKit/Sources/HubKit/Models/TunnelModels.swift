import Foundation

// The tunnel card's API (DESIGN.md §8.12): the superadmin's hub tunnel (`/api/admin/tunnel`) and a family owner's own
// (`/api/account/tunnel`). One state shape for both scopes; every write that answers the state answers this. The home
// network has no general switch: each module row has its own `lan`, off by default, opened only with step-up.

/// Whose tunnel: the family's (owner) or the hub's (superadmin).
public enum TunnelScope: String, Sendable, Hashable, CaseIterable {
    case family
    case hub

    /// The routes' prefix.
    public var path: String {
        switch self {
        case .family: "/api/account/tunnel"
        case .hub: "/api/admin/tunnel"
        }
    }
}

/// `GET …/tunnel`: the whole card.
public struct TunnelState: Sendable, Hashable, Decodable {
    public var scope: TunnelScope
    /// Whether this server runs tunnels at all; `reason` is the deployer's word (shown to the superadmin only).
    public var available: Bool
    public var reason: String
    /// Nil until a profile is uploaded; the keys are never in it.
    public var profile: TunnelProfile?
    /// Why the stored profile is left out of what the server runs; nil when it is not.
    public var profileError: TunnelProfileError?
    /// The general kill switch («Блокировать при обрыве» of «Для всех сервисов»).
    public var killSwitch: Bool
    public var modules: [TunnelModule]
    /// The last exit check; nil before any.
    public var check: TunnelCheck?
    public var routeCounts: TunnelRouteCounts
    /// The deployer's view of the tunnel; nil before it reported.
    public var status: TunnelStatus?
    public var statusAt: Date?
    /// False while the deployer has not applied the hub's last change: read again after a few seconds.
    public var applied: Bool
    public var incident: TunnelIncident?
    /// The last 20, newest first.
    public var events: [TunnelEvent]
    /// The superadmin's answer only: the families' tunnels left out (`[]` otherwise).
    public var broken: [TunnelBroken]

    public init(scope: TunnelScope, available: Bool = true, reason: String = "", profile: TunnelProfile? = nil,
                profileError: TunnelProfileError? = nil, killSwitch: Bool = false, modules: [TunnelModule] = [],
                check: TunnelCheck? = nil, routeCounts: TunnelRouteCounts = TunnelRouteCounts(),
                status: TunnelStatus? = nil, statusAt: Date? = nil, applied: Bool = true,
                incident: TunnelIncident? = nil, events: [TunnelEvent] = [], broken: [TunnelBroken] = []) {
        self.scope = scope
        self.available = available
        self.reason = reason
        self.profile = profile
        self.profileError = profileError
        self.killSwitch = killSwitch
        self.modules = modules
        self.check = check
        self.routeCounts = routeCounts
        self.status = status
        self.statusAt = statusAt
        self.applied = applied
        self.incident = incident
        self.events = events
        self.broken = broken
    }

    enum CodingKeys: String, CodingKey {
        case scope, available, reason, profile, modules, check, status, applied, incident, events, broken
        case profileError = "profile_error"
        case killSwitch = "kill_switch"
        case routeCounts = "route_counts"
        case statusAt = "status_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        scope = TunnelScope(rawValue: (try? c.decodeIfPresent(String.self, forKey: .scope)) ?? "") ?? .family
        available = (try? c.decodeIfPresent(Bool.self, forKey: .available)) ?? false
        reason = (try? c.decodeIfPresent(String.self, forKey: .reason)) ?? ""
        profile = try c.decodeIfPresent(TunnelProfile.self, forKey: .profile)
        profileError = ((try? c.decodeIfPresent(String.self, forKey: .profileError)) ?? nil)
            .flatMap { $0.isEmpty ? nil : TunnelProfileError(wire: $0) }
        killSwitch = (try? c.decodeIfPresent(Bool.self, forKey: .killSwitch)) ?? false
        modules = try c.decodeList([TunnelModule].self, forKey: .modules)
        check = try c.decodeIfPresent(TunnelCheck.self, forKey: .check)
        routeCounts = try c.decodeIfPresent(TunnelRouteCounts.self, forKey: .routeCounts) ?? TunnelRouteCounts()
        status = try c.decodeIfPresent(TunnelStatus.self, forKey: .status)
        statusAt = (try? c.decodeIfPresent(Date.self, forKey: .statusAt)) ?? nil
        applied = (try? c.decodeIfPresent(Bool.self, forKey: .applied)) ?? true
        incident = try c.decodeIfPresent(TunnelIncident.self, forKey: .incident)
        events = try c.decodeList([TunnelEvent].self, forKey: .events)
        broken = try c.decodeList([TunnelBroken].self, forKey: .broken)
    }

    /// The card's state, as the screens sort it: what decides the status row and the entry row's words.
    public var phase: TunnelPhase {
        guard available else { return .unavailable }
        guard profile != nil else { return .empty }
        if profileError != nil { return .profileError }
        switch status?.state {
        case .up: return .up
        case .down: return .down
        case .error: return .error
        default: return .applying
        }
    }

    /// The sessions through the tunnel: those of the rows that are on, in module order (a removal ends them).
    public var sessions: [TunnelSession] { modules.filter(\.on).flatMap(\.sessions) }

    /// While down: any switched-on module holds its traffic back (its kill switch is on).
    public var holds: Bool { modules.contains { $0.on && $0.effectiveKillSwitch.value } }
}

/// What the status row shows.
public enum TunnelPhase: String, Sendable, Hashable, Codable {
    /// The server runs no tunnels.
    case unavailable
    /// No profile yet.
    case empty
    /// A profile, not running yet (`applying`, or no word from the deployer yet).
    case applying
    case up
    case down
    /// The server could not set the tunnel up (`status.error_code`).
    case error
    /// The stored profile is left out (`profile_error`).
    case profileError = "profile_error"
}

/// The profile's facts (no keys ever).
public struct TunnelProfile: Sendable, Hashable, Decodable {
    public var address: String
    public var endpointHost: String
    public var endpointPort: Int
    /// The router public key's short fingerprint.
    public var peerFingerprint: String
    public var presharedKey: Bool
    public var warnings: [TunnelProblem]
    public var uploadedAt: Date?

    public init(address: String, endpointHost: String, endpointPort: Int = 51820, peerFingerprint: String = "",
                presharedKey: Bool = false, warnings: [TunnelProblem] = [], uploadedAt: Date? = nil) {
        self.address = address
        self.endpointHost = endpointHost
        self.endpointPort = endpointPort
        self.peerFingerprint = peerFingerprint
        self.presharedKey = presharedKey
        self.warnings = warnings
        self.uploadedAt = uploadedAt
    }

    enum CodingKeys: String, CodingKey {
        case address, warnings
        case endpointHost = "endpoint_host"
        case endpointPort = "endpoint_port"
        case peerFingerprint = "peer_fingerprint"
        case presharedKey = "preshared_key"
        case uploadedAt = "uploaded_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        address = (try? c.decodeIfPresent(String.self, forKey: .address)) ?? ""
        endpointHost = (try? c.decodeIfPresent(String.self, forKey: .endpointHost)) ?? ""
        endpointPort = (try? c.decodeIfPresent(Int.self, forKey: .endpointPort)) ?? 0
        peerFingerprint = (try? c.decodeIfPresent(String.self, forKey: .peerFingerprint)) ?? ""
        presharedKey = (try? c.decodeIfPresent(Bool.self, forKey: .presharedKey)) ?? false
        warnings = try c.decodeList([TunnelProblem].self, forKey: .warnings)
        uploadedAt = (try? c.decodeIfPresent(Date.self, forKey: .uploadedAt)) ?? nil
    }

    /// The tunnel address without its prefix length («10.66.0.2/32» → «10.66.0.2»).
    public var shortAddress: String { address.split(separator: "/").first.map(String.init) ?? address }

    /// «vpn.example.net:51820».
    public var endpoint: String { endpointPort > 0 ? "\(endpointHost):\(endpointPort)" : endpointHost }
}

/// A refusal of an upload (`problems` of `400 invalid_profile`) or a profile's warning: the code the apps translate,
/// the line (0: the profile as a whole) and the hub's English words.
public struct TunnelProblem: Sendable, Hashable, Codable {
    public var code: String
    public var line: Int
    public var message: String
    public var warning: Bool

    public init(code: String, line: Int = 0, message: String = "", warning: Bool = false) {
        self.code = code
        self.line = line
        self.message = message
        self.warning = warning
    }

    enum CodingKeys: String, CodingKey { case code, line, message, warning }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        code = (try? c.decodeIfPresent(String.self, forKey: .code)) ?? ""
        line = (try? c.decodeIfPresent(Int.self, forKey: .line)) ?? 0
        message = (try? c.decodeIfPresent(String.self, forKey: .message)) ?? ""
        warning = (try? c.decodeIfPresent(Bool.self, forKey: .warning)) ?? false
    }

    /// The problems of a refused upload (`400 invalid_profile`); nil for any other error.
    public static func of(_ error: any Error) -> [TunnelProblem]? {
        guard let error = error as? HubError, error.code == .other("invalid_profile"),
              let raw = error.details["problems"] else { return nil }
        guard let data = try? JSONEncoder().encode(raw),
              let list = try? JSONDecoder().decode([TunnelProblem].self, from: data) else { return [] }
        return list
    }
}

/// Why a stored profile is left out of what the server runs.
public enum TunnelProfileError: Sendable, Hashable {
    /// This hub cannot open the profile any more.
    case unreadable
    /// The stored profile breaks a rule.
    case invalid
    /// The server refused it (offered again after 30 minutes or once it changes).
    case refused
    /// Past the 64 tunnels the server takes.
    case tooMany
    case other(String)

    public init(wire: String) {
        switch wire {
        case "unreadable": self = .unreadable
        case "invalid": self = .invalid
        case "refused": self = .refused
        case "too_many": self = .tooMany
        default: self = .other(wire)
        }
    }
}

/// A module's row: the tick, its own kill switch (nil: the default), its own home-network switch, what applies and
/// what «По умолчанию» stands for, the hub tunnel's route and the sessions its tick would end.
public struct TunnelModule: Sendable, Hashable, Decodable, Identifiable {
    public var id: String
    /// The manifest's name: shown only for a module without a tab (`displayName`).
    public var name: String
    /// The tab's title per language («en», «ru», «pt-BR»); empty for a module without a tab.
    public var title: [String: String]
    /// False for a row kept from before (the module went): it can be turned off, not on.
    public var eligible: Bool
    public var on: Bool
    /// The row's own kill switch; nil: the default (`defaults`).
    public var killSwitch: Bool?
    /// The module's own home-network switch, off by default (no general one exists).
    public var lan: Bool
    public var effectiveKillSwitch: TunnelSetting
    public var defaultKillSwitch: TunnelSetting
    /// The hub tunnel's route of an `on` module; nil for a family's rows and before the deployer reported.
    public var route: TunnelRoute?
    /// The workers the row's tick would move, and so end, the oldest first: of an `on` row those through the tunnel,
    /// of one that is off those the tunnel would take (their `route` nil).
    public var sessions: [TunnelSession]

    public init(id: String, name: String, title: [String: String] = [:], eligible: Bool = true, on: Bool = false,
                killSwitch: Bool? = nil, lan: Bool = false,
                effectiveKillSwitch: TunnelSetting = TunnelSetting(value: false, source: .tunnel),
                defaultKillSwitch: TunnelSetting? = nil, route: TunnelRoute? = nil, sessions: [TunnelSession] = []) {
        self.id = id
        self.name = name
        self.title = title
        self.eligible = eligible
        self.on = on
        self.killSwitch = killSwitch
        self.lan = lan
        self.effectiveKillSwitch = effectiveKillSwitch
        self.defaultKillSwitch = defaultKillSwitch ?? effectiveKillSwitch
        self.route = route
        self.sessions = sessions
    }

    enum CodingKeys: String, CodingKey {
        case id, name, title, eligible, on, lan, effective, defaults, route, sessions
        case killSwitch = "kill_switch"
    }

    private struct Settings: Decodable {
        var killSwitch: TunnelSetting?
        enum CodingKeys: String, CodingKey { case killSwitch = "kill_switch" }
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = (try? c.decodeIfPresent(String.self, forKey: .name)) ?? ""
        title = ((try? c.decodeIfPresent([String: String].self, forKey: .title)) ?? nil) ?? [:]
        eligible = (try? c.decodeIfPresent(Bool.self, forKey: .eligible)) ?? false
        on = (try? c.decodeIfPresent(Bool.self, forKey: .on)) ?? false
        killSwitch = (try? c.decodeIfPresent(Bool.self, forKey: .killSwitch)) ?? nil
        lan = (try? c.decodeIfPresent(Bool.self, forKey: .lan)) ?? false
        effectiveKillSwitch = (try? c.decodeIfPresent(Settings.self, forKey: .effective))??.killSwitch
            ?? TunnelSetting(value: false, source: .tunnel)
        defaultKillSwitch = (try? c.decodeIfPresent(Settings.self, forKey: .defaults))??.killSwitch
            ?? effectiveKillSwitch
        route = try c.decodeIfPresent(TunnelRoute.self, forKey: .route)
        sessions = try c.decodeList([TunnelSession].self, forKey: .sessions)
    }

    /// The row has settings of its own (the «свой режим» badge).
    public var hasOwnSettings: Bool { killSwitch != nil || lan }

    /// Its name as its tab shows it in `language` (`ModuleTab.label`), else the manifest's name.
    public func displayName(_ language: String) -> String {
        let label = title.isEmpty ? "" : ModuleTab(title: title, icon: "").label(language)
        return label.isEmpty ? name : label
    }

    /// The sessions the general kill switch set to `on` ends: those of a row that is on, follows it, and would change.
    public func endedByGeneralKillSwitch(_ on: Bool) -> [TunnelSession] {
        self.on && effectiveKillSwitch.source == .tunnel && effectiveKillSwitch.value != on ? sessions : []
    }
}

/// A switch's value and where it comes from.
public struct TunnelSetting: Sendable, Hashable, Decodable {
    public enum Source: String, Sendable, Hashable {
        /// The row's own.
        case override
        /// The module's manifest default (`tunnel.kill_switch`).
        case module
        /// The tunnel's general switch.
        case tunnel
    }

    public var value: Bool
    public var source: Source

    public init(value: Bool, source: Source) {
        self.value = value
        self.source = source
    }

    enum CodingKeys: String, CodingKey { case value, source }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        value = (try? c.decodeIfPresent(Bool.self, forKey: .value)) ?? false
        source = Source(rawValue: (try? c.decodeIfPresent(String.self, forKey: .source)) ?? "") ?? .tunnel
    }
}

/// A route as the deployer sees it.
public struct TunnelRoute: Sendable, Hashable, Decodable {
    public enum State: String, Sendable, Hashable {
        /// Not running yet.
        case pending
        case tunnel
        /// The tunnel is down and the kill switch off.
        case direct
        /// The tunnel is down and the kill switch on.
        case blocked
        case error
    }

    /// An unknown state of a newer hub reads as `pending`.
    public var state: State
    public var since: Date?
    /// The deployer's words (the superadmin's) or a fixed text (a family's).
    public var error: String
    public var errorCode: String

    public init(state: State, since: Date? = nil, error: String = "", errorCode: String = "") {
        self.state = state
        self.since = since
        self.error = error
        self.errorCode = errorCode
    }

    enum CodingKeys: String, CodingKey {
        case state, since, error
        case errorCode = "error_code"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        state = State(rawValue: (try? c.decodeIfPresent(String.self, forKey: .state)) ?? "") ?? .pending
        since = (try? c.decodeIfPresent(Date.self, forKey: .since)) ?? nil
        error = (try? c.decodeIfPresent(String.self, forKey: .error)) ?? ""
        errorCode = (try? c.decodeIfPresent(String.self, forKey: .errorCode)) ?? ""
    }
}

/// A family's worker through its tunnel: the person (name and colour) and its route.
public struct TunnelSession: Sendable, Hashable, Decodable {
    public var person: String
    /// `""` for a person who is gone.
    public var name: String
    /// The person's `PeoplePalette` index in the family order; nil when gone.
    public var color: Int?
    public var route: TunnelRoute?

    public init(person: String, name: String, color: Int? = nil, route: TunnelRoute? = nil) {
        self.person = person
        self.name = name
        self.color = color
        self.route = route
    }

    enum CodingKeys: String, CodingKey { case person, name, color, route }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        person = (try? c.decodeIfPresent(String.self, forKey: .person)) ?? ""
        name = (try? c.decodeIfPresent(String.self, forKey: .name)) ?? ""
        color = (try? c.decodeIfPresent(Int.self, forKey: .color)).flatMap { $0 }
            .flatMap { PeoplePalette.entries.indices.contains($0) ? $0 : nil }
        route = try c.decodeIfPresent(TunnelRoute.self, forKey: .route)
    }
}

/// The last exit check through the tunnel.
public struct TunnelCheck: Sendable, Hashable, Decodable {
    public var ok: Bool
    public var exitIP: String
    /// ISO 3166 alpha-2 («PL»).
    public var country: String
    public var colo: String
    public var error: String
    public var at: Date?

    public init(ok: Bool, exitIP: String = "", country: String = "", colo: String = "", error: String = "",
                at: Date? = nil) {
        self.ok = ok
        self.exitIP = exitIP
        self.country = country
        self.colo = colo
        self.error = error
        self.at = at
    }

    enum CodingKeys: String, CodingKey {
        case ok, country, colo, error, at
        case exitIP = "exit_ip"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ok = (try? c.decodeIfPresent(Bool.self, forKey: .ok)) ?? false
        exitIP = (try? c.decodeIfPresent(String.self, forKey: .exitIP)) ?? ""
        country = (try? c.decodeIfPresent(String.self, forKey: .country)) ?? ""
        colo = (try? c.decodeIfPresent(String.self, forKey: .colo)) ?? ""
        error = (try? c.decodeIfPresent(String.self, forKey: .error)) ?? ""
        at = (try? c.decodeIfPresent(Date.self, forKey: .at)) ?? nil
    }
}

/// The routes the answer shows, by state (a shown route that is `null` counts as `pending`).
public struct TunnelRouteCounts: Sendable, Hashable, Decodable {
    public var tunnel: Int
    public var pending: Int
    public var blocked: Int
    public var direct: Int
    public var error: Int

    public init(tunnel: Int = 0, pending: Int = 0, blocked: Int = 0, direct: Int = 0, error: Int = 0) {
        self.tunnel = tunnel
        self.pending = pending
        self.blocked = blocked
        self.direct = direct
        self.error = error
    }

    enum CodingKeys: String, CodingKey { case tunnel, pending, blocked, direct, error }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func n(_ k: CodingKeys) -> Int { max(0, (try? c.decodeIfPresent(Int.self, forKey: k)) ?? 0) }
        tunnel = n(.tunnel)
        pending = n(.pending)
        blocked = n(.blocked)
        direct = n(.direct)
        error = n(.error)
    }
}

/// The deployer's view of the tunnel.
public struct TunnelStatus: Sendable, Hashable, Decodable {
    public enum State: String, Sendable, Hashable {
        case applying, up, down, error
    }

    /// An unknown state of a newer hub reads as `applying`.
    public var state: State
    public var latestHandshake: Date?
    public var downSince: Date?
    /// The deployer's words (the superadmin's) or a fixed text (a family's).
    public var error: String
    /// `address_refused`, `endpoint_refused`, `endpoint_unresolved` or `tunnel_error`.
    public var errorCode: String

    public init(state: State, latestHandshake: Date? = nil, downSince: Date? = nil, error: String = "",
                errorCode: String = "") {
        self.state = state
        self.latestHandshake = latestHandshake
        self.downSince = downSince
        self.error = error
        self.errorCode = errorCode
    }

    enum CodingKeys: String, CodingKey {
        case state, error
        case latestHandshake = "latest_handshake"
        case downSince = "down_since"
        case errorCode = "error_code"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        state = State(rawValue: (try? c.decodeIfPresent(String.self, forKey: .state)) ?? "") ?? .applying
        latestHandshake = (try? c.decodeIfPresent(Date.self, forKey: .latestHandshake)) ?? nil
        downSince = (try? c.decodeIfPresent(Date.self, forKey: .downSince)) ?? nil
        error = (try? c.decodeIfPresent(String.self, forKey: .error)) ?? ""
        errorCode = (try? c.decodeIfPresent(String.self, forKey: .errorCode)) ?? ""
    }
}

/// A down tunnel while traffic should go through it.
public struct TunnelIncident: Sendable, Hashable, Decodable {
    public var since: Date?
    public var blocked: Bool

    public init(since: Date?, blocked: Bool) {
        self.since = since
        self.blocked = blocked
    }

    enum CodingKeys: String, CodingKey { case since, blocked }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        since = (try? c.decodeIfPresent(Date.self, forKey: .since)) ?? nil
        blocked = (try? c.decodeIfPresent(Bool.self, forKey: .blocked)) ?? false
    }
}

/// An event of the tunnel's log.
public struct TunnelEvent: Sendable, Hashable, Decodable {
    public enum Kind: String, Sendable, Hashable {
        case profile
        case downBlocked = "down_blocked"
        case downDirect = "down_direct"
        case restored
    }

    /// Nil for a kind of a newer hub (not drawn).
    public var kind: Kind?
    public var at: Date?

    public init(kind: Kind, at: Date?) {
        self.kind = kind
        self.at = at
    }

    enum CodingKeys: String, CodingKey { case kind, at }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = Kind(rawValue: (try? c.decodeIfPresent(String.self, forKey: .kind)) ?? "")
        at = (try? c.decodeIfPresent(Date.self, forKey: .at)) ?? nil
    }
}

/// A family's tunnel left out, as the superadmin sees it: the account id and the error, nothing else.
public struct TunnelBroken: Sendable, Hashable, Decodable, Identifiable {
    public var account: String
    public var error: TunnelProfileError

    public var id: String { account }

    public init(account: String, error: TunnelProfileError) {
        self.account = account
        self.error = error
    }

    enum CodingKeys: String, CodingKey { case account, error }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        account = try c.decode(String.self, forKey: .account)
        error = TunnelProfileError(wire: (try? c.decodeIfPresent(String.self, forKey: .error)) ?? "")
    }
}

/// `PUT …/modules/{id}`: the row, whole. `kill_switch` null is the default; `lan` true opens the home network for
/// this module alone (step-up), false keeps it closed.
public struct TunnelModuleUpdate: Sendable, Hashable, Encodable {
    public var on: Bool
    public var killSwitch: Bool?
    public var lan: Bool

    public init(on: Bool, killSwitch: Bool?, lan: Bool) {
        self.on = on
        self.killSwitch = killSwitch
        self.lan = lan
    }

    /// The row as it is now.
    public init(_ row: TunnelModule) {
        self.init(on: row.on, killSwitch: row.killSwitch, lan: row.lan)
    }

    enum CodingKeys: String, CodingKey {
        case on, lan
        case killSwitch = "kill_switch"
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(on, forKey: .on)
        // The default is sent as an explicit null: the row is sent whole.
        if let killSwitch { try c.encode(killSwitch, forKey: .killSwitch) } else { try c.encodeNil(forKey: .killSwitch) }
        try c.encode(lan, forKey: .lan)
    }

    /// The change reaches the home network where the row did not before (the hub asks for step-up then).
    public func opensHome(from row: TunnelModule) -> Bool {
        on && lan && !(row.on && row.lan)
    }

    /// The change moves the traffic of the row's sessions: a tick on or off (an off row's sessions are those the tunnel
    /// would take), or, on a row that is on, a kill switch whose value in effect changes. The home network keeps the
    /// exit address, so it ends no session.
    public func endsSessions(of row: TunnelModule) -> Bool {
        guard !row.sessions.isEmpty else { return false }
        if on != row.on { return true }
        return row.on && (killSwitch ?? row.defaultKillSwitch.value) != row.effectiveKillSwitch.value
    }
}
