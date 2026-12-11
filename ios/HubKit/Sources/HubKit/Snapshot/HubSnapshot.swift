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
    public var admin = Admin()

    public init(origin: HubOrigin, personID: String) {
        self.origin = origin
        self.personID = personID
    }

    /// Keeps the person, without the recovery notice (shown once, from a fresh answer only).
    public mutating func setMe(_ me: Me?) {
        var kept = me
        kept?.recoveryNotice = nil
        self.me = kept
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

    /// Keeps a module's tab document in a language; nil forgets it.
    public mutating func setTab(_ moduleID: String, language: String, _ document: TabDocument?) {
        tabs[moduleID, default: [:]][language] = document
        if tabs[moduleID]?.isEmpty == true { tabs[moduleID] = nil }
    }

    /// Forgets every tab document of a module.
    public mutating func forgetTabs(_ moduleID: String) {
        tabs[moduleID] = nil
    }

    /// Drops one tab document (the largest first), to bring the snapshot under its size cap. False when none is left.
    mutating func dropLargestTab() -> Bool {
        let encoder = HubJSON.encoder()
        var largest: (module: String, language: String, size: Int)?
        for (module, languages) in tabs {
            for (language, document) in languages {
                let size = (try? encoder.encode(document).count) ?? 0
                if size >= largest?.size ?? -1 { largest = (module, language, size) }
            }
        }
        guard let largest else { return false }
        setTab(largest.module, language: largest.language, nil)
        return true
    }
}
