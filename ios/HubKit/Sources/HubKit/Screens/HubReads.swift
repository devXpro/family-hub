import Foundation

// The answers the app's screens draw, each named once, with what of it may be on this iPhone's disk (`restore`, `keep`;
// without them: memory only). A new one is added here and named by its screen in `Screens.swift`.

extension HubError {
    /// The hub has none of it (an older hub's route, a feature that is off).
    fileprivate static let isNone: @Sendable (HubError) -> Bool = { $0.code == .notFound }

    /// It says something about the module that was asked, not about the connection, the session or too many reads.
    fileprivate var isModules: Bool {
        switch code {
        case .offline, .unreachable, .noSession, .stepUpRequired, .rateLimited: false
        default: true
        }
    }
}

// MARK: The person and the family

extension HubRead where Value == Me {
    public static var me: Self {
        HubRead("me") { try await $0.me() }.with {
            $0.restore = { $0.me }
            $0.keep = { $0.setMe($1) }
        }
    }
}

extension HubRead where Value == Account {
    public static var account: Self {
        HubRead("account") { try await $0.account() }.with {
            $0.restore = { $0.account }
            $0.keep = { if let account = $1 { $0.setAccount(account) } }
        }
    }
}

extension HubRead where Value == [Passkey] {
    public static var passkeys: Self {
        HubRead("passkeys") { try await $0.passkeys() }.with {
            $0.restore = { $0.passkeys }
            $0.keep = { $0.passkeys = $1 }
        }
    }
}

extension HubRead where Value == [DeviceLink] {
    /// The one-time links that wait (never the links themselves).
    public static var deviceLinks: Self {
        HubRead("device_links") { try await $0.deviceLinks() }.with {
            $0.hasNone = HubError.isNone
            $0.restore = { $0.deviceLinks }
            $0.keep = { $0.deviceLinks = $1 }
        }
    }
}

extension HubRead where Value == [SessionInfo] {
    public static var sessions: Self {
        HubRead("sessions") { try await $0.sessions() }.with {
            $0.restore = { $0.sessions }
            $0.keep = { $0.sessions = $1 }
        }
    }
}

extension HubRead where Value == NotifySettings {
    public static var notify: Self {
        HubRead("notify") { try await $0.notifySettings() }.with {
            $0.restore = { $0.notify }
            $0.keep = { $0.notify = $1 }
        }
    }
}

extension HubRead where Value == [AuditEntry] {
    /// How many entries a page of the log has.
    public static var auditPage: Int { 50 }

    /// The newest entries of the family's log, or of the hub's: in memory only (addresses, people).
    public static func audit(hub: Bool) -> Self {
        HubRead(hub ? "audit.hub" : "audit.family") {
            hub ? try await $0.adminAudit(before: nil, limit: auditPage)
                : try await $0.accountAudit(before: nil, limit: auditPage)
        }
    }
}

// MARK: Services

extension HubRead where Value == [Connection] {
    public static var connections: Self {
        HubRead("connections") { try await $0.connections() }.with {
            $0.restore = { $0.connections }
            $0.keep = { $0.connections = $1 }
        }
    }
}

extension HubRead where Value == BundleCard {
    /// The «all in one» card; none on a hub without it.
    public static var bundle: Self {
        HubRead("bundle") { try await $0.bundle() }.with {
            $0.hasNone = HubError.isNone
            $0.restore = { $0.bundle }
            $0.keep = { $0.bundle = $1 }
        }
    }
}

extension HubRead where Value == HubSnapshot.OwnSetup {
    /// The viewer's own setup of a personal service: whether it is done, never its fields. A service that cannot say is
    /// down.
    public static func ownSetup(_ module: String) -> Self {
        HubRead("own_setup.\(module)") { api in
            do {
                return try await api.setup(moduleID: module).configured ? .configured : .notConfigured
            } catch let error as HubError where error.isModules {
                return .failed
            }
        }.with {
            $0.patience = .milliseconds(2500)
            $0.restore = { $0.ownSetups[module] }
            $0.keep = { $0.ownSetups[module] = $1 }
        }
    }
}

extension HubRead where Value == String {
    /// Why a service is unwell, in the module's words; "" when it does not say.
    public static func unwell(_ module: String) -> Self {
        HubRead("unwell.\(module)") { api in
            do {
                return try await api.moduleStatus(id: module).detail ?? ""
            } catch let error as HubError where error.isModules {
                return ""
            }
        }.with {
            $0.patience = .milliseconds(2500)
            $0.restore = { $0.serviceDetails[module] }
            $0.keep = { $0.serviceDetails[module] = $1 }
        }
    }
}

extension HubRead where Value == [String: String] {
    /// The modules' icons: module id → the icon's hash.
    public static var icons: Self {
        HubRead("icons") { try await $0.moduleIcons().filter { IconCache.isHash($0.value) } }.with {
            $0.hasNone = HubError.isNone
            $0.restore = { $0.icons }
            $0.keep = { $0.icons = $1 }
        }
    }
}

extension HubRead where Value == Data {
    /// A module's icon, checked (`PNGCheck`): from this iPhone's cache, else from the hub; none when it is refused.
    public static func icon(_ module: String, hash: String) -> Self {
        HubRead("icon.\(hash)") { api in
            guard let data = try await ModuleIcons(api: api, cache: .shared).icon(moduleID: module, hash: hash) else {
                throw HubError(code: .notFound, message: "the icon was refused")
            }
            return data
        }.with {
            $0.hasNone = HubError.isNone
            $0.patience = .milliseconds(2500)
            $0.local = { await IconCache.shared.icon(hash: hash) }
        }
    }
}

// MARK: The tunnels

extension HubRead where Value == TunnelState {
    /// The family's tunnel, or the hub's: in memory only (the profile's facts, the exit address, the events).
    public static func tunnel(_ scope: TunnelScope) -> Self {
        HubRead("tunnel.\(scope.rawValue)") { try await $0.tunnel(scope) }.with { $0.hasNone = HubError.isNone }
    }
}

extension HubRead where Value == TunnelPhase {
    /// The one word of the tunnel its row shows; none: a hub without tunnels, no row.
    public static func tunnelPhase(_ scope: TunnelScope) -> Self {
        HubRead<TunnelState>.tunnel(scope).reduced("tunnel_phase.\(scope.rawValue)", \.phase).with {
            $0.restore = { $0.tunnelPhases?[scope.rawValue] }
            $0.keep = {
                var phases = $0.tunnelPhases ?? [:]
                phases[scope.rawValue] = $1
                $0.tunnelPhases = phases
            }
        }
    }
}

// MARK: The superadmin's

extension HubRead where Value == [AdminModule] {
    public static var adminModules: Self {
        HubRead("admin.modules") { try await $0.adminModules() }.with {
            $0.restore = { $0.admin.modules }
            $0.keep = { $0.admin.modules = $1 }
        }
    }
}

extension HubRead where Value == [KeptModule] {
    /// The modules that are not installed and whose data is kept; none on a hub without the route.
    public static var keptModules: Self {
        HubRead("admin.kept") { try await $0.keptModules() }.with {
            $0.hasNone = HubError.isNone
            $0.restore = { $0.admin.kept }
            $0.keep = { $0.admin.kept = $1 }
        }
    }
}

extension HubRead where Value == [ModuleAlert] {
    public static var alerts: Self {
        HubRead("admin.alerts") { try await $0.alerts() }.with {
            $0.restore = { $0.admin.alerts }
            $0.keep = { $0.admin.alerts = $1 }
        }
    }
}

extension HubRead where Value == [AdminAccount] {
    public static var adminAccounts: Self {
        HubRead("admin.accounts") { try await $0.adminAccounts() }.with {
            $0.restore = { $0.admin.accounts }
            $0.keep = { $0.admin.accounts = $1 }
        }
    }
}

extension HubRead where Value == Allowlist {
    public static var allowlist: Self {
        HubRead("admin.allowlist") { try await $0.allowlist() }.with {
            $0.restore = { $0.admin.allowlist }
            $0.keep = { $0.admin.allowlist = $1 }
        }
    }
}

extension HubRead where Value == TelegramSettings {
    /// Where the hub's alerts go: in memory only (the chat's id).
    public static var telegram: Self { HubRead("admin.telegram") { try await $0.telegramSettings() } }
}

extension HubRead where Value == ServerResources {
    /// The server's memory and processors, and the containers': in memory only. `history`: with the last hour.
    public static func resources(history: Bool) -> Self {
        HubRead(history ? "admin.resources.history" : "admin.resources") { try await $0.resources(history: history) }
            .with {
                $0.hasNone = HubError.isNone
                $0.inPlace = true
            }
    }
}

extension HubRead where Value == ResourcesGlance {
    /// What the «Resources» row says; none: a hub without the page, no row.
    public static var resourcesGlance: Self {
        HubRead("admin.resources_glance") { api in
            do {
                return ResourcesGlance(try await api.resources(history: false).hub)
            } catch let error as HubError where error.code != .notFound && error.isModules {
                // The deployer is down: the row stays, without numbers.
                return ResourcesGlance(nil)
            }
        }.with {
            $0.hasNone = HubError.isNone
            $0.inPlace = true
            $0.restore = { $0.admin.resources }
            $0.keep = { $0.admin.resources = $1 }
        }
    }
}

extension HubRead where Value == DiskUsage {
    public static var disk: Self {
        HubRead("admin.disk") { try await $0.resourcesDisk() }.with {
            $0.hasNone = HubError.isNone
            $0.inPlace = true
        }
    }
}

extension HubRead where Value == ModuleResources {
    /// A module's memory, processor and disk; none when the deployer does not know it.
    public static func moduleResources(_ module: String) -> Self {
        HubRead("admin.module_resources.\(module)") { try await $0.moduleResources(moduleID: module) }.with {
            $0.hasNone = HubError.isNone
            $0.inPlace = true
            $0.patience = .milliseconds(2500)
        }
    }
}

extension HubRead where Value == AdminWorkers {
    /// A module's sessions; none for a module without workers.
    public static func workers(_ module: String) -> Self {
        HubRead("admin.workers.\(module)") { try await $0.adminWorkers(moduleID: module) }
            .with { $0.hasNone = HubError.isNone }
    }
}

extension HubRead where Value == ModuleRelease {
    /// A module's release check, as the deployer knows it: in memory only. It may ask the repository, so no screen waits
    /// for it: its row is there from the first frame and only its words change.
    public static func release(_ module: String) -> Self {
        HubRead("admin.release.\(module)") { try await $0.release(moduleID: module, refresh: false) }
    }
}

/// The hub's memory and processor on the «Resources» row; nil while the deployer is down.
public struct ResourcesGlance: Sendable, Hashable, Codable {
    public var mem: Int?
    public var cpu: Double?

    public init(_ hub: HubResources?) {
        mem = hub?.mem
        cpu = hub?.cpu
    }
}
