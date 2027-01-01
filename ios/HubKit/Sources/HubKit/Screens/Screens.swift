import Foundation

// What each screen of the app is made of («Screen = one frame»). A screen names everything it draws and everything that
// decides whether something of it is drawn; the order does not matter. Whatever a screen draws and does not name here
// would come in on its own, so a view reads nothing that its screen does not name (`ScreensTests` walks them all on an
// uneven hub).

extension Screen {
    /// The signed-in person (after a change of name or role).
    public static let person = Screen("person") { _, need in need.main(.me) }

    /// What names the tabs: read first when nothing of the hub is known.
    public static let account = Screen("account") { _, need in need.main(.account) }

    /// The tab bar: the module tabs, and the badges of Services and Admin.
    public static let bar = Screen("bar") { known, need in
        need.main(.me)
        need.main(.account)
        if known[.me]?.person.superadmin == true {
            need(.adminModules)
            need(.alerts)
        }
    }

    /// «Services», a service's page and the «all in one» page: one set of facts, so a card never says one thing in the
    /// list and another on its page.
    public static let services = Screen("services") { known, need in
        need.main(.me)
        need.main(.account)
        need(.connections)
        need(.bundle)
        let modules = known[.account]?.modules ?? []
        needIcons(modules.map(\.id), known, need)
        for module in modules where module.needsOwnSetup { need(.ownSetup(module.id)) }
        for module in modules {
            guard module.enabled, let look = module.look(own: module.needsOwnSetup ? known[.ownSetup(module.id)] : nil),
                  look != .ok else { continue }
            need(.unwell(module.id))
        }
    }

    /// The services of the «all in one» card, before the person changes them.
    public static let bundle = Screen("bundle") { _, need in need(.bundle) }

    /// The person's connections, for the notice after a recovery: it does not wait for the services themselves.
    public static let connections = Screen("connections") { _, need in
        need(.connections)
        need(.account)
    }

    /// «Family». When the people cannot be read the rest of it still shows (the keys, «Sign out»): none of it is the
    /// main need.
    public static let family = Screen("family") { known, need in
        need(.me)
        need(.account)
        need(.passkeys)
        need(.sessions)
        if known[.me]?.person.role == .owner { need(.tunnelPhase(.family)) }
    }

    public static let passkeys = Screen("passkeys") { known, need in
        need(.me)
        need.main(.passkeys)
        if known.document?.gatekeeper.deviceLinks == true { need(.deviceLinks) }
    }

    public static let sessions = Screen("sessions") { _, need in need.main(.sessions) }

    /// «Notifications and calls».
    public static let notify = Screen("notify") { known, need in
        need.main(.notify)
        // A module is named as its tab is.
        need(.account)
        needIcons((known[.notify]?.modules ?? []).map(\.id), known, need)
    }

    /// The family's log (the people's names come from the family) or the hub's.
    public static func audit(hub: Bool) -> Screen {
        Screen(hub ? "audit.hub" : "audit.family") { _, need in
            need.main(.audit(hub: hub))
            if !hub { need(.account) }
        }
    }

    public static func tunnel(_ scope: TunnelScope) -> Screen {
        Screen("tunnel.\(scope.rawValue)") { known, need in
            need.main(.tunnel(scope))
            // The row that leads here says the same.
            need(.tunnelPhase(scope))
            needIcons((known[.tunnel(scope)]?.modules ?? []).map(\.id), known, need)
        }
    }

    /// One module's icon, for a tile on a screen that does not name it.
    public static func tile(_ module: String) -> Screen {
        Screen("tile.\(module)") { known, need in needIcons([module], known, need) }
    }

    // MARK: The superadmin's

    /// The Admin tab. A part that cannot be read says so in its own place, so none of it is the main need.
    public static let admin = Screen("admin") { known, need in
        need(.adminModules)
        need(.keptModules)
        need(.alerts)
        need(.adminAccounts)
        need(.allowlist)
        need(.resourcesGlance)
        need(.tunnelPhase(.hub))
        needIcons((known[.adminModules] ?? []).map(\.id) + (known[.keptModules] ?? []).map(\.id), known, need)
    }

    /// An installed module. Whether it has a newer release is asked beside it (`release`): its row is always there and
    /// only its words change.
    public static func adminModule(_ id: String) -> Screen {
        Screen("admin.module.\(id)") { known, need in
            need.main(.adminModules)
            need(.alerts)
            // «Who can use it» lists the families.
            need(.adminAccounts)
            need(.resourcesGlance)
            need(.workers(id))
            need(.moduleResources(id))
            needIcons([id], known, need)
        }
    }

    /// A module's numbers on its page: the part that is read again every few seconds.
    public static func moduleNow(_ id: String) -> Screen {
        Screen("admin.module.now.\(id)") { _, need in need(.moduleResources(id)) }
    }

    /// The words of a module's update row.
    public static func release(_ id: String) -> Screen {
        Screen("admin.release.\(id)") { _, need in need(.release(id)) }
    }

    /// Everything a job on a module may have changed: read before its end is shown, so that the outcome, the lists and
    /// the badges come together.
    public static func afterJob(on id: String) -> Screen {
        Screen("admin.job.\(id)") { known, need in
            need(.account)
            need(.adminModules)
            need(.keptModules)
            need(.alerts)
            need(.adminAccounts)
            if known[.adminModules]?.contains(where: { $0.id == id }) == true {
                need(.workers(id))
                need(.moduleResources(id))
            }
            needIcons([id], known, need)
        }
    }

    public static let alerts = Screen("admin.alerts") { known, need in
        need(.telegram)
        need(.alerts)
        need(.adminModules)
        needIcons((known[.adminModules] ?? []).map(\.id), known, need)
    }

    public static let allowlist = Screen("admin.allowlist") { _, need in need.main(.allowlist) }

    /// «Resources», all four sections: switching between them waits for nothing.
    public static let resources = Screen("admin.resources") { known, need in
        need(.resources(history: false))
        need(.resources(history: true))
        need(.disk)
        // The modules' names and tiles.
        need(.adminModules)
        needIcons((known[.adminModules] ?? []).map(\.id), known, need)
    }

    /// The server's numbers, read again every 2 s: with the last hour for the section that draws it.
    public static func resourcesNow(history: Bool) -> Screen {
        Screen("admin.resources.now.\(history)") { _, need in need(.resources(history: history)) }
    }

    // MARK: The root screens

    /// What a person's tabs are made of besides their modules' documents: read ahead after the launch, so that a tab is
    /// whole when it is opened the first time.
    public static func roots(superadmin: Bool) -> [Screen] { superadmin ? [.services, .family, .admin] : [.services, .family] }
}

/// The icons of `modules`: the list of hashes, then each icon it names, so that the tiles of a screen come together.
@MainActor
private func needIcons(_ modules: [String], _ known: HubData.Known, _ need: HubData.Needs) {
    need(.icons)
    for id in Set(modules) {
        if let hash = known[.icons]?[id] { need(.icon(id, hash: hash)) }
    }
}

/// How the viewer sees one of the family's services (the web's `serviceLook`).
public enum ServiceLook: Equatable, Sendable {
    case off, setup, down, ok

    public init(enabled: Bool, configured: Bool, healthy: Bool) {
        if !enabled {
            self = .off
        } else if !configured {
            self = .setup
        } else if !healthy {
            self = .down
        } else {
            self = .ok
        }
    }
}

extension AccountModule {
    /// Whether it is set up is each person's own answer: a personal service that is on and has something to set up.
    public var needsOwnSetup: Bool { isPersonal && enabled && !hasNoSetup }

    /// How the viewer sees it; nil while their own setup of a personal service is not known. A module with nothing to set
    /// up (`has_setup: false`) never looks "Needs setup".
    public func look(own: HubSnapshot.OwnSetup?) -> ServiceLook? {
        guard needsOwnSetup else { return ServiceLook(enabled: enabled, configured: isSetUp, healthy: healthy) }
        switch own {
        case .failed: return .down
        case .configured: return ServiceLook(enabled: true, configured: true, healthy: healthy)
        case .notConfigured: return .setup
        case nil: return nil
        }
    }
}
