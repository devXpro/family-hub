import Foundation
import HubKit
import Observation

// The data of the Сервисы tab (C1, C2), read through `ActiveHub.call`: the family's services and the ones the person
// can only leave, the person's connections, their own setup of each personal service and why a service is unwell. The
// rules are the web's (`web/src/lib/setup.ts`, `lib/status.ts`, `features/connect/slots.tsx`, and the gatekeeper UI's
// `ConnectPage.tsx`).

/// How the viewer sees one of the family's services (the web's `serviceLook`).
enum ServiceLook: Equatable, Sendable {
    case off, setup, down, ok

    init(enabled: Bool, configured: Bool, healthy: Bool) {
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

    /// The status capsule's words.
    var words: LocalizedStringResource {
        switch self {
        case .off: L.Services.statusOff
        case .setup: L.Services.statusSetup
        case .down: L.Services.statusDown
        case .ok: L.Services.statusOK
        }
    }
}

/// A service of C1 and C2: one of the family's modules (with `leaving` while the viewer is still signed in to its
/// switched-off personal setup), or a bare card: a personal service the account no longer lists that the viewer is
/// still signed in to, which only offers «Выйти» (the web's `serviceCards`).
struct ServiceCard: Identifiable, Hashable, Sendable {
    /// The family's module; nil for a bare card.
    var module: AccountModule?
    var leaving: LeavingModule?

    var id: String { module?.id ?? leaving?.id ?? "" }
    /// The name shown: a module's as its tab shows it, in the app's language (the admin pages' `shownName`).
    var name: String { module?.displayName(AppLanguage.tag) ?? leaving?.name ?? "" }
    var description: String { module?.description ?? "" }
    var isBare: Bool { module == nil }
    var enabled: Bool { module?.enabled ?? false }
    /// Every person has their own setup of it (a bare card is always a personal service).
    var isPersonal: Bool { module?.isPersonal ?? true }
    var mcpURL: String { module?.mcpURL ?? "" }
    /// The bundle's card («Family Hub» at `/mcp/all`), not a service.
    var isBundle: Bool { id == BundleCard.resourceID }
    /// The viewer can only sign out of it: a personal service switched off or hidden that they are still signed in to.
    var canOnlyLeave: Bool { leaving != nil && !enabled }

    /// The cards of an account: its modules, then the bare cards of what it no longer lists.
    static func cards(_ account: Account) -> [ServiceCard] {
        let listed = account.modules.map { m in
            ServiceCard(module: m, leaving: account.leaving.first { $0.id == m.id })
        }
        let bare = account.leaving.filter { l in !account.modules.contains { $0.id == l.id } }
            .map { ServiceCard(module: nil, leaving: $0) }
        return listed + bare
    }

    /// What C1 lists: a member sees what the owner switched on and the bare cards, the owner everything the hub offers
    /// the family; the enabled ones first, then by name (as the web sorts them).
    static func shown(_ cards: [ServiceCard], owner: Bool) -> [ServiceCard] {
        cards.filter { owner || $0.enabled || $0.isBare }
            .sorted { a, b in
                if a.enabled != b.enabled { return a.enabled }
                return a.name.localizedCompare(b.name) == .orderedAscending
            }
    }
}

/// The words of an empty C1 (the gatekeeper's `ConnectPage` with the hub's `connect.empty`).
enum ServicesEmpty: Equatable {
    /// The superadmin: install the first module.
    case admin
    /// The owner, or a family the hub offers nothing.
    case nothingOffered
    /// A member whose owner switched nothing on.
    case member

    init(superadmin: Bool, owner: Bool, offered: Int) {
        if superadmin {
            self = .admin
        } else if owner || offered == 0 {
            self = .nothingOffered
        } else {
            self = .member
        }
    }

    var text: LocalizedStringResource {
        switch self {
        case .admin: L.Services.emptyAdmin
        case .nothingOffered: L.Services.emptyText
        case .member: L.Services.emptyMember
        }
    }
}

extension Connection {
    /// A ChatGPT Site's standing key, listed among the connections and revoked by the owner only.
    var isSite: Bool { assistant == "site" }

    /// The name shown: the assistant's ("ChatGPT", "Claude"), a Site key's label.
    var displayName: String {
        if isSite {
            if let label, !label.isEmpty { return label }
            return clientName.isEmpty ? String(localized: L.Services.siteFallback) : clientName
        }
        return Assistant.name(assistant, fallback: clientName)
    }

    /// The viewer may revoke it: their own grant, or any as the owner; a Site's key, the owner only.
    func canRevoke(viewer: String, owner: Bool) -> Bool {
        isSite ? owner : person.id == viewer || owner
    }
}

/// The assistants a connection can be.
enum Assistant {
    static func name(_ assistant: String, fallback: String = "") -> String {
        switch assistant {
        case "chatgpt": "ChatGPT"
        case "claude": "Claude"
        default: fallback.isEmpty ? assistant : fallback
        }
    }
}

/// What the collapsed connect section of a service's page says: which assistants the viewer connected it to.
enum ConnectSummary: Equatable {
    /// The connections are not read yet (or could not be).
    case unknown
    case none
    /// The assistants' names: ChatGPT, then Claude, then any other by name.
    case some([String])

    /// - Parameters:
    ///   - connections: the service's connections the viewer sees; nil while unknown.
    ///   - viewer: the viewer's person id: only their own connections count (the owner sees everyone's).
    init(_ connections: [Connection]?, viewer: String) {
        guard let connections else {
            self = .unknown
            return
        }
        let own = connections.filter { !$0.isSite && $0.person.id == viewer }
        let names = Set(own.map(\.displayName))
        let order = ["ChatGPT", "Claude"]
        let sorted = order.filter(names.contains) + names.subtracting(order).sorted()
        self = sorted.isEmpty ? .none : .some(sorted)
    }

    /// The header's second line; nil while unknown.
    var text: LocalizedStringResource? {
        switch self {
        case .unknown: nil
        case .none: L.Services.connectNone
        case .some(let names): L.Services.connectSome(names.joined(separator: ", "))
        }
    }
}

/// The Сервисы tab's data for the active hub.
@Observable
@MainActor
final class ServicesModel {
    let hub: ActiveHub
    private weak var app: AppModel?

    /// `GET /api/account`; nil before the first answer.
    private(set) var account: Account?
    /// The first read failed (shown in place of the list while there is no account).
    private(set) var loadError: (any Error)?
    /// `GET /api/account/connections`; nil while it loads.
    private(set) var connections: [Connection]?
    private(set) var connectionsError: (any Error)?
    /// The viewer's own setup of each switched-on personal service; a failed read makes the service "down".
    private(set) var ownSetup: [String: OwnSetup] = [:]
    /// Why a service is unwell (`GET …/status` `detail`), for the services that are not `ok`.
    private(set) var details: [String: String] = [:]
    /// The services whose switch is being written.
    private(set) var switching: Set<String> = []
    /// The services whose tab-bar pin is being written.
    private(set) var pinning: Set<String> = []
    /// The person's «all in one» card (`GET /api/account/bundle`); nil while it loads, and for a hub that has none.
    private(set) var bundle: BundleCard?
    /// The bundle's services whose switch is waiting for the hub: the row shows the old value until it answers.
    private(set) var bundlePending: Set<String> = []
    /// The hub answered 404: it has no bundle, and is not asked again.
    private var bundleMissing = false
    /// The bundle's writes run one after the other: each sends the complete list on top of the one before.
    private var bundleWrites: Task<Void, Never>?
    /// An action's error, for `errorAlert`.
    var error: (any Error)?

    private var loadedAt: Date?
    /// A read again failed while the screen showed what it had: said once, until a read succeeds.
    private var toldRevalidation = false

    /// The viewer's own setup of a personal service.
    enum OwnSetup: Equatable {
        case state(SetupState)
        case failed

        /// What the snapshot keeps of it: whether it is configured, never its fields.
        var kept: HubSnapshot.OwnSetup {
            switch self {
            case .state(let s): s.configured ? .configured : .notConfigured
            case .failed: .failed
            }
        }

        init(_ kept: HubSnapshot.OwnSetup) {
            switch kept {
            case .configured: self = .state(SetupState(fields: [], configured: true))
            case .notConfigured: self = .state(SetupState(fields: [], configured: false))
            case .failed: self = .failed
            }
        }
    }

    /// Starts from the hub's snapshot: the last list and its states, drawn at once and read again by `load`.
    init(hub: ActiveHub, app: AppModel?) {
        self.hub = hub
        self.app = app
        if let snapshot = hub.snapshot {
            account = snapshot.account
            connections = snapshot.connections
            ownSetup = snapshot.ownSetups.mapValues(OwnSetup.init)
            details = snapshot.serviceDetails
        }
    }

    private var owner: Bool { hub.isOwner }
    private var viewerID: String { hub.me?.person.id ?? "" }

    // MARK: What the screens show

    /// Every card of the account, in the account's order.
    var allCards: [ServiceCard] { account.map(ServiceCard.cards) ?? [] }

    /// C1's rows.
    var cards: [ServiceCard] { ServiceCard.shown(allCards, owner: owner) }

    /// The card of a service, nil when the account no longer has it.
    func card(_ id: String) -> ServiceCard? { allCards.first { $0.id == id } }

    /// What an empty C1 says.
    var empty: ServicesEmpty {
        ServicesEmpty(superadmin: hub.isSuperadmin, owner: owner, offered: allCards.count)
    }

    /// How the viewer sees a service; nil for a bare card, and while the viewer's own setup of a personal service loads.
    /// A module with nothing to set up (`has_setup: false`) never looks "Needs setup".
    func look(_ card: ServiceCard) -> ServiceLook? {
        guard let m = card.module else { return nil }
        guard m.isPersonal, m.enabled, !m.hasNoSetup else {
            return ServiceLook(enabled: m.enabled, configured: m.isSetUp, healthy: m.healthy)
        }
        switch ownSetup[m.id] {
        case .failed: return .down
        case .state(let state): return ServiceLook(enabled: true, configured: state.configured, healthy: m.healthy)
        case nil: return nil
        }
    }

    /// Why a service is unwell, while it is enabled and not `ok`.
    func detail(_ card: ServiceCard) -> String? {
        guard let look = look(card), look != .ok, look != .off else { return nil }
        return details[card.id]
    }

    /// The service's page has a Setup row: the owner's of a family's setup, everyone's of a personal one; never for a
    /// module that has nothing to set up (`has_setup: false`; a hub that does not say keeps the row).
    func hasSetupRow(_ card: ServiceCard) -> Bool {
        guard let m = card.module, m.enabled, !m.hasNoSetup else { return false }
        return m.isPersonal || owner
    }

    /// The Setup row's state: whether it is set up (nil while unknown), and whether that wants attention.
    func setupState(_ card: ServiceCard) -> (configured: Bool?, warns: Bool) {
        guard let m = card.module else { return (nil, false) }
        if m.isPersonal {
            if case .state(let s) = ownSetup[m.id] { return (s.configured, !s.configured) }
            return (nil, false)
        }
        return (m.configured, look(card) == .setup)
    }

    /// The service has a screen of its own (a tab in its manifest): "Open", and a pin when the hub keeps them.
    func hasScreen(_ card: ServiceCard) -> Bool { card.enabled && card.module?.tab != nil }

    /// The person's pin of the service's tab: in their tab bar.
    func isPinned(_ card: ServiceCard) -> Bool { card.module?.tab?.pinned == true }

    /// The service's connections the viewer sees.
    func connections(of card: ServiceCard) -> [Connection]? {
        connections?.filter { $0.resource.id == card.id }
    }

    /// What the connect section's header says: who the viewer connected this service to.
    func connectSummary(_ card: ServiceCard) -> ConnectSummary {
        ConnectSummary(connections(of: card), viewer: viewerID)
    }

    /// The footnote under the Connect buttons: a member whose family's service is not set up hears so.
    func hint(_ card: ServiceCard) -> LocalizedStringResource {
        Self.hint(personal: card.isPersonal, look: look(card), owner: owner)
    }

    static func hint(personal: Bool, look: ServiceLook?, owner: Bool) -> LocalizedStringResource {
        !personal && look == .setup && !owner ? L.Services.notConfiguredMember : L.Services.hint
    }

    /// Whether the viewer may revoke a connection.
    func canRevoke(_ c: Connection) -> Bool { c.canRevoke(viewer: viewerID, owner: owner) }

    /// The connection is someone else's (the owner sees everyone's).
    func isOthers(_ c: Connection) -> Bool { c.person.id != viewerID }

    // MARK: The bundle

    /// The card the Services list and its page draw: only for a person who has at least two services on it.
    var bundleCard: BundleCard? {
        guard let bundle, bundle.modules.count >= 2 else { return nil }
        return bundle
    }

    /// The bundle's services in the order of the Services list (a service that list does not have comes last).
    var bundleModules: [BundleModule] {
        let order = Dictionary(cards.enumerated().map { ($1.id, $0) }, uniquingKeysWith: { first, _ in first })
        return (bundle?.modules ?? []).sorted { (order[$0.id] ?? .max, $0.name) < (order[$1.id] ?? .max, $1.name) }
    }

    /// A service of the bundle named as its card is (by its tab), else by the name the bundle sent.
    func bundleName(_ module: BundleModule) -> String {
        cards.first { $0.id == module.id && !$0.isBare }?.name ?? module.name
    }

    /// The bundle as a card the connect section draws (its address, its name).
    var bundleServiceCard: ServiceCard? {
        guard let bundle else { return nil }
        return ServiceCard(module: AccountModule(id: BundleCard.resourceID, name: bundle.name, description: "",
                                                 enabled: true, configured: true, healthy: true, mcpURL: bundle.mcpURL))
    }

    /// The services that are in the bundle and that the viewer also connected on their own: in one chat both would
    /// bring the same tools, so the page says so once. Named in the order of the list.
    var bundleDuplicates: [String] {
        guard let bundle else { return [] }
        let separate = Set((connections ?? []).filter { !$0.isSite && $0.person.id == viewerID && !$0.resource.isBundle }
            .map(\.resource.id))
        let ticked = Set(bundle.selectedIDs)
        return cards.filter { ticked.contains($0.id) && separate.contains($0.id) }.map(\.name)
    }

    /// The row's switch. It changes only when the hub has answered: adding a service asks for Face ID first (the
    /// step-up, then the same write again), removing one asks nothing. A cancelled step-up changes nothing and says
    /// nothing.
    func setBundle(_ id: String, on: Bool) async {
        guard bundle != nil, !bundlePending.contains(id) else { return }
        bundlePending.insert(id)
        let before = bundleWrites
        let write = Task { [weak self] in
            await before?.value
            await self?.writeBundle(id, on: on)
        }
        bundleWrites = write
        await write.value
        if bundleWrites == write { bundleWrites = nil }
    }

    private func writeBundle(_ id: String, on: Bool) async {
        defer { bundlePending.remove(id) }
        guard let current = bundle, let module = current.modules.first(where: { $0.id == id }),
              module.selected != on else { return }
        var ticked = Set(current.selectedIDs)
        if on { ticked.insert(id) } else { ticked.remove(id) }
        let ids = current.modules.map(\.id).filter(ticked.contains)
        do {
            let action = on ? L.Services.stepUpBundleAdd(ServicesFormat.quote(bundleName(module))) : nil
            let fresh = try await hub.call(stepUp: action) { try await $0.setBundle(modules: ids) }
            bundle = fresh
        } catch is CancellationError {
            return
        } catch {
            self.error = error
            // A service that left the card, or a card that changed: read it again.
            if (error as? HubError)?.code == .invalid, let fresh = try? await hub.call({ try await $0.bundle() }) {
                bundle = fresh
            }
        }
    }

    // MARK: Reading

    /// Reads everything again, unless the last read is under 10 s old (IA §1.3) and `force` is off.
    func load(force: Bool = false) async {
        if !force, let loadedAt, Date().timeIntervalSince(loadedAt) < 10, account != nil { return }
        async let readAccount: Void = loadAccount()
        async let readConnections: Void = loadConnections()
        async let readBundle: Void = loadBundle()
        _ = await (readAccount, readConnections, readBundle)
    }

    /// The bundle's card. It is an extra: a hub without it (404) shows none, and any other failure leaves what is
    /// drawn (the banner says a connectivity problem).
    private func loadBundle() async {
        guard !bundleMissing else { return }
        do {
            let fresh = try await hub.call { try await $0.bundle() }
            guard bundleWrites == nil else { return }
            if fresh != bundle { bundle = fresh }
        } catch let error as HubError where error.code == .notFound {
            bundleMissing = true
            bundle = nil
        } catch {
            return
        }
    }

    private func loadAccount() async {
        do {
            let fresh = try await hub.call { try await $0.account() }
            if fresh != account { account = fresh }
            hub.accountRead(fresh)
            loadError = nil
            loadedAt = Date()
            toldRevalidation = false
            hub.keep { $0.setAccount(fresh) }
        } catch is CancellationError {
            return
        } catch {
            if account == nil { loadError = error } else { tell(error) }
            return
        }
        await loadOwnSetups()
        await loadDetails()
    }

    private func loadConnections() async {
        do {
            let fresh = try await hub.call { try await $0.connections() }
            if fresh != connections { connections = fresh }
            connectionsError = nil
            hub.keep { $0.connections = fresh }
        } catch is CancellationError {
        } catch {
            if connections == nil { connectionsError = error } else { tell(error) }
        }
    }

    /// A read again failed while the list shows: the banner says a connectivity problem; another error is said once
    /// with the actions' alert, and the list stays.
    private func tell(_ error: any Error) {
        guard !((error as? HubError)?.isConnectivity ?? false), !toldRevalidation else { return }
        toldRevalidation = true
        self.error = error
    }

    /// The viewer's own setup of every switched-on personal service (the web's `useOwnSetup`), read side by side.
    private func loadOwnSetups() async {
        let personal = (account?.modules ?? []).filter { $0.isPersonal && $0.enabled && !$0.hasNoSetup }.map(\.id)
        let reads = personal.map { id in (id, Task { try await hub.call { try await $0.setup(moduleID: id) } }) }
        for (id, read) in reads {
            do {
                let fresh = OwnSetup.state(try await read.value)
                if ownSetup[id]?.kept != fresh.kept { ownSetup[id] = fresh }
            } catch is CancellationError {
            } catch let error as HubError where error.isConnectivity && ownSetup[id] != nil {
                // The banner says it; the last known state stays.
            } catch {
                ownSetup[id] = .failed
            }
        }
        let kept = ownSetup.filter { personal.contains($0.key) }.mapValues(\.kept)
        hub.keep { $0.ownSetups = kept }
    }

    /// Why each unwell service is unwell (the web's `Detail`: only an enabled service that is not `ok`).
    private func loadDetails() async {
        let unwell = cards.filter { card in
            guard card.enabled, let look = look(card) else { return false }
            return look != .ok
        }.map(\.id)
        let reads = unwell.map { id in
            (id, Task { () -> Result<ModuleStatus, any Error> in
                do { return .success(try await hub.call { try await $0.moduleStatus(id: id) }) } catch { return .failure(error) }
            })
        }
        for (id, read) in reads {
            let detail: String?
            switch await read.value {
            case .success(let status): detail = status.detail.flatMap { $0.isEmpty ? nil : $0 }
            case .failure(let error as HubError) where error.isConnectivity: continue // the banner; the words stay
            case .failure: detail = nil
            }
            if details[id] != detail { details[id] = detail }
        }
        let kept = details
        hub.keep { $0.serviceDetails = kept }
    }

    // MARK: Writing

    /// The owner's switch (optimistic, as the web's): flips at once, rolls back on an error or a cancelled step-up.
    func setEnabled(_ card: ServiceCard, _ on: Bool) async {
        guard let index = account?.modules.firstIndex(where: { $0.id == card.id }) else { return }
        let before = account?.modules[index].enabled ?? !on
        account?.modules[index].enabled = on
        switching.insert(card.id)
        defer { switching.remove(card.id) }
        let name = ServicesFormat.quote(card.name)
        do {
            try await hub.call(stepUp: on ? L.Services.stepUpEnable(name) : L.Services.stepUpDisable(name)) {
                try await $0.setModuleEnabled(id: card.id, enabled: on)
            }
        } catch {
            if let i = account?.modules.firstIndex(where: { $0.id == card.id }) { account?.modules[i].enabled = before }
            if !(error is CancellationError) { self.error = error }
        }
        await load(force: true)
        await hub.refreshBadges()
    }

    /// The owner's "Who can use it": the hub's answer is kept at once and the account read again. True when the hub
    /// stored it; a cancelled step-up changes nothing and says nothing, an error goes to `error`.
    @discardableResult
    func setAccess(_ card: ServiceCard, _ access: ModuleAccess) async -> Bool {
        let stored: ModuleAccess
        do {
            stored = try await hub.call(stepUp: L.Services.stepUpAccess(ServicesFormat.quote(card.name))) {
                try await $0.setModuleAccess(id: card.id, access: access)
            }
        } catch {
            if !(error is CancellationError) { self.error = error }
            return false
        }
        if let i = account?.modules.firstIndex(where: { $0.id == card.id }) { account?.modules[i].access = stored }
        await load(force: true)
        return true
    }

    /// The person's pin of a service's tab (optimistic, as the owner's switch): the switch and the tab bar flip at
    /// once, and roll back with the hub's words on an error.
    func setPinned(_ card: ServiceCard, _ on: Bool) async {
        guard !pinning.contains(card.id), let index = account?.modules.firstIndex(where: { $0.id == card.id }),
              account?.modules[index].tab != nil else { return }
        let before = isPinned(card)
        pinning.insert(card.id)
        defer { pinning.remove(card.id) }
        apply(pin: on, to: card.id)
        do {
            try await hub.call { try await $0.setTabPin(moduleID: card.id, pinned: on) }
        } catch {
            apply(pin: before, to: card.id)
            if !(error is CancellationError) { self.error = error }
            return
        }
        await load(force: true)
    }

    /// The pin in the account the screens draw, in the tab bar and in the snapshot.
    private func apply(pin: Bool, to id: String) {
        guard let i = account?.modules.firstIndex(where: { $0.id == id }) else { return }
        account?.modules[i].tab?.pinned = pin
        hub.setLocalPin(id, pin)
        if let account { hub.keep { $0.setAccount(account) } }
    }

    /// Revokes a connection: a grant at once; a Site's key with step-up when the hub asks.
    func revoke(_ c: Connection) async {
        do {
            if c.isSite {
                try await hub.call(stepUp: L.Services.stepUpSiteRevoke) { try await $0.revokeConnection(id: c.id) }
            } else {
                try await hub.call { try await $0.revokeConnection(id: c.id) }
            }
        } catch is CancellationError {
            return
        } catch {
            self.error = error
            return
        }
        connections?.removeAll { $0.id == c.id }
        let left = connections
        hub.keep { $0.connections = left }
        let name = c.displayName
        app?.showToast(c.isSite ? L.Services.siteRevoked(ServicesFormat.quote(name)) : L.Services.revoked(name), haptic: .warning)
    }

    /// «Выйти» of a service the viewer can only leave (the web's card `SignOutRow`): reads the setup's keys, then
    /// sends every one of them but the code fields' "" with step-up. True when it went through.
    @discardableResult
    func leave(_ card: ServiceCard) async -> Bool {
        let name = ServicesFormat.quote(card.name)
        do {
            let state = try await hub.call { try await $0.setup(moduleID: card.id) }
            // Every key but a code's (a PUT never carries one); with none, a PUT with no values would clear nothing.
            let values = state.clearValues
            guard !values.isEmpty else { return false }
            let after = try await hub.call(stepUp: L.Services.stepUpSignOut(name)) {
                try await $0.putSetup(moduleID: card.id, values: values)
            }
            ownSetup[card.id] = .state(after)
        } catch is CancellationError {
            return false
        } catch {
            self.error = error
            return false
        }
        app?.showToast(L.Services.signOutDone(name), haptic: .warning)
        await load(force: true)
        await hub.refreshBadges()
        return true
    }

    /// A setup sheet's answer: the caches follow it (a personal setup is the viewer's own, not the family's), then the
    /// account is read again.
    func setupChanged(_ card: ServiceCard, _ state: SetupState) async {
        if card.isPersonal {
            ownSetup[card.id] = .state(state)
        } else if let i = account?.modules.firstIndex(where: { $0.id == card.id }) {
            account?.modules[i].configured = state.configured
        }
        await load(force: true)
        await hub.refreshBadges()
    }
}
