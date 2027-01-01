import Foundation

/// The last good answer of every read the app shows, for one hub (origin) and one person: what the screens draw at
/// once at launch and on open, while they read the hub again quietly (stale-while-revalidate).
///
/// Nothing secret is ever part of it: no session, token, device secret, capability, recovery code or password, no
/// setup values and no sealed field. The types it holds are the hub's own answers, which carry none of those (an
/// invite row has no link, a device no secret, Telegram's settings no token); the app's own words about a personal
/// setup are reduced to whether it is configured.
public struct HubSnapshot: Sendable, Hashable, Codable {
    /// A personal service's setup as the viewer's list shows it: never its fields or values.
    public enum OwnSetup: String, Sendable, Hashable, Codable {
        case configured
        case notConfigured = "not_configured"
        /// The read failed: the service shows as down.
        case failed
    }

    /// What the Admin tab lists (the superadmin only).
    public struct Admin: Sendable, Hashable, Codable {
        public var modules: [AdminModule]?
        public var kept: [KeptModule]?
        public var alerts: [ModuleAlert]?
        public var accounts: [AdminAccount]?
        public var allowlist: Allowlist?
        /// The «Resources» row's two numbers.
        public var resources: ResourcesGlance?

        public init() {}
    }

    public var origin: HubOrigin
    public var personID: String
    /// The hub's discovery document. Security checks never trust it: discovery is read again at every launch.
    public var document: DiscoveryDocument?
    /// `GET /api/me`, without its one-time recovery notice.
    public private(set) var me: Me?
    /// `GET /api/account`: the family, its people, invites and modules (the module tabs come from it).
    public private(set) var account: Account?
    /// `GET /api/account/connections`.
    public var connections: [Connection]?
    /// Why a service is unwell, by module id (`GET …/status` `detail`).
    public var serviceDetails: [String: String] = [:]
    /// The viewer's own setup of each switched-on personal service, by module id.
    public var ownSetups: [String: OwnSetup] = [:]
    /// Each module's tab document, by module id, then by language.
    public private(set) var tabs: [String: [String: TabDocument]] = [:]
    /// `GET /api/account/icons`: module id → icon hash.
    public var icons: [String: String]?
    /// `GET /api/me/passkeys`.
    public var passkeys: [Passkey]?
    /// `GET /api/me/device-links`.
    public var deviceLinks: [DeviceLink]?
    /// `GET /api/me/sessions`.
    public var sessions: [SessionInfo]?
    /// «Notifications and calls»: the switches and the person's devices.
    public var notify: NotifySettings?
    /// `GET /api/account/bundle`: the «all in one» card (its name and address, the services and their ticks).
    public var bundle: BundleCard?
    /// The one word each tunnel's row shows, by scope: never the profile, the exit address or an event.
    public var tunnelPhases: [String: TunnelPhase]?
    /// The reads the hub has none of (`HubRead.key`): the first frame is drawn without them, not waiting for them.
    public var none: Set<String>?
    public var admin = Admin()

    public init(origin: HubOrigin, personID: String) {
        self.origin = origin
        self.personID = personID
    }

    /// Keeps the person, without the recovery notice (shown once, from a fresh answer only). A person who is not (or
    /// no longer) the hub's superadmin keeps no admin list.
    public mutating func setMe(_ me: Me?) {
        var kept = me
        kept?.recoveryNotice = nil
        self.me = kept
        if me?.person.superadmin != true { admin = Admin() }
    }

    /// The snapshot must not be shown at `now`: the person's access term (their own member row's `access_until`), the
    /// current session's end as the sessions list says it, or `sessionEnd` (the session's own end) has passed.
    public func hasExpired(at now: Date, sessionEnd: Date? = nil) -> Bool {
        let ends = [account?.members.first { $0.you }?.accessUntil, sessions?.first { $0.current }?.expiresAt,
                    sessionEnd]
        return ends.contains { $0.map { $0 <= now } ?? false }
    }

    /// Keeps the account, and forgets what belongs to modules it no longer has: the tab document of a module that is
    /// gone, switched off or without a tab, and the setups and details of modules it no longer lists.
    public mutating func setAccount(_ account: Account) {
        self.account = account
        let withTab = Set(account.modules.filter { $0.enabled && $0.tab != nil }.map(\.id))
        tabs = tabs.filter { withTab.contains($0.key) }
        let listed = Set(account.modules.map(\.id))
        ownSetups = ownSetups.filter { listed.contains($0.key) }
        serviceDetails = serviceDetails.filter { listed.contains($0.key) }
    }

    /// A module's tab document in a language.
    public func tab(_ moduleID: String, language: String) -> TabDocument? {
        tabs[moduleID]?[language]
    }

    /// Keeps a module's tab document in a language in its shape («Screen = one frame»: the next launch draws it as the
    /// fresh one will be, nothing inserted or moved), never with what a module may put a capability or a secret in: a
    /// row's link is only marked (`linkHeld`), the actions the app handles itself (`copy`, `url`, `live`: a text to
    /// copy, a link, a live session) keep their id, title, icon and style without their payload (`held`), and of the
    /// attention card only its place and tone stay (`TabAttention.placeholder`); all of it comes back with the fresh
    /// document. Nil forgets it.
    public mutating func setTab(_ moduleID: String, language: String, _ document: TabDocument?) {
        var kept = document
        if var doc = kept {
            func hold(_ a: TabAction) -> TabAction {
                guard a.copy != nil || a.url != nil || a.live != nil else { return a }
                return TabAction(id: a.id, title: a.title, style: a.style, icon: a.icon, held: true)
            }
            doc.attention = doc.attention?.placeholder
            doc.actions = doc.actions.map(hold)
            for s in doc.sections.indices {
                for r in doc.sections[s].rows.indices {
                    if doc.sections[s].rows[r].url != nil {
                        doc.sections[s].rows[r].url = nil
                        doc.sections[s].rows[r].linkHeld = true
                    }
                    doc.sections[s].rows[r].actions = doc.sections[s].rows[r].actions.map(hold)
                }
            }
            kept = doc
        }
        tabs[moduleID, default: [:]][language] = kept
        if tabs[moduleID]?.isEmpty == true { tabs[moduleID] = nil }
    }

    /// Forgets every tab document of a module.
    public mutating func forgetTabs(_ moduleID: String) {
        tabs[moduleID] = nil
    }

    /// Drops tab documents, the largest first, until about `excess` bytes are gone: each document is encoded once. False
    /// when there was none to drop.
    mutating func dropTabs(atLeast excess: Int) -> Bool {
        let encoder = HubJSON.encoder()
        let sized = tabs.flatMap { module, languages in
            languages.map { (module: module, language: $0.key, size: (try? encoder.encode($0.value).count) ?? 0) }
        }.sorted { $0.size > $1.size }
        guard !sized.isEmpty else { return false }
        var dropped = 0
        for tab in sized {
            tabs[tab.module]?[tab.language] = nil
            if tabs[tab.module]?.isEmpty == true { tabs[tab.module] = nil }
            dropped += tab.size
            if dropped >= excess { break }
        }
        return true
    }
}
