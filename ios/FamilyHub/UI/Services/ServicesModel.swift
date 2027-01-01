import Foundation
import HubKit
import Observation

// The Сервисы tab (C1, C2): the family's services and the ones the person can only leave, the person's connections,
// their own setup of each personal service and why a service is unwell. The rules are the web's (`web/src/lib/setup.ts`, `lib/status.ts`, `features/connect/slots.tsx`, and the gatekeeper UI's
// `ConnectPage.tsx`).

extension ServiceLook {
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

/// The Сервисы tab for the active hub: what the list, a service's page and the «all in one» page say and do. Everything it
/// draws is `Screen.services` (`hub.data`); a write shows its result once, with everything that follows from it.
@Observable
@MainActor
final class ServicesModel {
    let hub: ActiveHub
    private weak var app: AppModel?

    /// The services whose switch is being written, and where it was put: only the switch moves before the hub answers,
    /// and the page follows with the answer.
    private(set) var switching: [String: Bool] = [:]
    /// The services whose tab-bar pin is being written.
    private(set) var pinning: Set<String> = []
    /// The bundle's services whose switch is waiting for the hub: the row shows the old value until it answers.
    private(set) var bundlePending: Set<String> = []
    /// The bundle's writes run one after the other: each sends the complete list on top of the one before.
    private var bundleWrites: Task<Void, Never>?
    /// An action's error, for `errorAlert`.
    var error: (any Error)?

    init(hub: ActiveHub, app: AppModel?) {
        self.hub = hub
        self.app = app
    }

    private var data: HubData { hub.data }
    private var owner: Bool { hub.isOwner }
    private var viewerID: String { hub.me?.person.id ?? "" }

    /// `GET /api/account`; nil before the first answer.
    var account: Account? { data[.account] }
    /// The first read failed (shown in place of the list while there is no account).
    var loadError: (any Error)? { data.failure(of: .services) }
    /// The person's connections; nil while they are not known.
    var connections: [Connection]? { data[.connections] }
    var connectionsError: (any Error)? { data.failure(.connections) }
    /// The person's «all in one» card; nil for a hub that has none.
    var bundle: BundleCard? { data[.bundle] }

    /// The viewer's own setup of a personal service; a failed read makes the service "down".
    func ownSetup(_ id: String) -> HubSnapshot.OwnSetup? {
        data[.ownSetup(id)] ?? (data.failure(.ownSetup(id)) == nil ? nil : .failed)
    }

    /// Reads everything again, unless that was under 10 s ago (IA §1.3) and `force` is off.
    func load(force: Bool = false) async {
        await data.refresh(.services, maxAge: force ? .zero : .seconds(10))
    }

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

    /// How the viewer sees a service; nil for a bare card, and while the viewer's own setup of a personal service is not
    /// known.
    func look(_ card: ServiceCard) -> ServiceLook? {
        guard let m = card.module else { return nil }
        return m.look(own: m.needsOwnSetup ? ownSetup(m.id) : nil)
    }

    /// Why a service is unwell, while it is enabled and not `ok`.
    func detail(_ card: ServiceCard) -> String? {
        guard let look = look(card), look != .ok, look != .off else { return nil }
        return data[.unwell(card.id)].flatMap { $0.isEmpty ? nil : $0 }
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
            switch ownSetup(m.id) {
            case .configured: return (true, false)
            case .notConfigured: return (false, true)
            case .failed, nil: return (nil, false)
            }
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
        // The whole list is sent, so it is made from what the hub has now: an older copy would put a service back that was
        // taken out elsewhere.
        if let error = await data.refresh(.bundle).first {
            self.error = error
            return
        }
        guard let current = bundle, let module = current.modules.first(where: { $0.id == id }),
              module.selected != on else { return }
        var ticked = Set(current.selectedIDs)
        if on { ticked.insert(id) } else { ticked.remove(id) }
        let ids = current.modules.map(\.id).filter(ticked.contains)
        do {
            let action = on ? L.Services.stepUpBundleAdd(ServicesFormat.quote(bundleName(module))) : nil
            data.set(.bundle, try await hub.call(stepUp: action) { try await $0.setBundle(modules: ids) })
        } catch is CancellationError {
            return
        } catch {
            self.error = error
            // A service that left the card, or a card that changed: read it again.
            if (error as? HubError)?.code == .invalid { await load(force: true) }
        }
    }

    // MARK: Writing

    /// The switch as the person put it, while the hub has not answered yet.
    func isOn(_ card: ServiceCard) -> Bool { switching[card.id] ?? card.enabled }

    /// The owner's switch: it moves at once and goes back on an error or a cancelled step-up; the page changes once, with
    /// everything the hub says then.
    func setEnabled(_ card: ServiceCard, _ on: Bool) async {
        guard account?.modules.contains(where: { $0.id == card.id }) == true else { return }
        switching[card.id] = on
        let name = ServicesFormat.quote(card.name)
        var isStored = false
        do {
            try await hub.call(stepUp: on ? L.Services.stepUpEnable(name) : L.Services.stepUpDisable(name)) {
                try await $0.setModuleEnabled(id: card.id, enabled: on)
            }
            isStored = true
        } catch {
            if !(error is CancellationError) { self.error = error }
        }
        let errors = await data.refresh(.services, maxAge: .zero)
        // The hub took it and could not be read after: the switch stays where it was put.
        if isStored, !errors.isEmpty { change(card.id) { $0.enabled = on } }
        switching[card.id] = nil
    }

    /// The owner's "Who can use it". True when the hub stored it; a cancelled step-up changes nothing and says nothing, an
    /// error goes to `error`.
    @discardableResult
    func setAccess(_ card: ServiceCard, _ access: ModuleAccess) async -> Bool {
        do {
            let stored = try await hub.call(stepUp: L.Services.stepUpAccess(ServicesFormat.quote(card.name))) {
                try await $0.setModuleAccess(id: card.id, access: access)
            }
            change(card.id) { $0.access = stored }
        } catch {
            if !(error is CancellationError) { self.error = error }
            return false
        }
        await load(force: true)
        return true
    }

    /// The person's pin of a service's tab: the switch and the tab bar follow at once, and go back with the hub's words
    /// on an error.
    func setPinned(_ card: ServiceCard, _ on: Bool) async {
        guard !pinning.contains(card.id), account?.modules.first(where: { $0.id == card.id })?.tab != nil else { return }
        let before = isPinned(card)
        pinning.insert(card.id)
        defer { pinning.remove(card.id) }
        change(card.id) { $0.tab?.pinned = on }
        do {
            try await hub.call { try await $0.setTabPin(moduleID: card.id, pinned: on) }
        } catch {
            change(card.id) { $0.tab?.pinned = before }
            if !(error is CancellationError) { self.error = error }
            return
        }
        await load(force: true)
    }

    /// Changes one of the family's services as it is shown: an action's answer, or the person's own change.
    private func change(_ id: String, _ change: (inout AccountModule) -> Void) {
        data.change(.account) { account in
            if let i = account.modules.firstIndex(where: { $0.id == id }) { change(&account.modules[i]) }
        }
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
        data.change(.connections) { $0.removeAll { $0.id == c.id } }
        let name = c.displayName
        app?.showToast(c.isSite ? L.Services.siteRevoked(ServicesFormat.quote(name)) : L.Services.revoked(name), haptic: .warning)
    }

    /// «Выйти» of a service the viewer can only leave (the web's card `SignOutRow`): reads the setup's keys, then
    /// sends every one of them but the code fields' "" with step-up. True when it went through. `left` runs then, before
    /// the services are read again: a page of a card that is gone closes first.
    @discardableResult
    func leave(_ card: ServiceCard, left: () -> Void = {}) async -> Bool {
        let name = ServicesFormat.quote(card.name)
        do {
            let state = try await hub.call { try await $0.setup(moduleID: card.id) }
            // Every key but a code's (a PUT never carries one); with none, a PUT with no values would clear nothing.
            let values = state.clearValues
            guard !values.isEmpty else { return false }
            _ = try await hub.call(stepUp: L.Services.stepUpSignOut(name)) {
                try await $0.putSetup(moduleID: card.id, values: values)
            }
        } catch is CancellationError {
            return false
        } catch {
            self.error = error
            return false
        }
        app?.showToast(L.Services.signOutDone(name), haptic: .warning)
        left()
        await load(force: true)
        return true
    }

    /// A setup sheet's answer: what follows from it (the service's state, its tab, the badges) is read and shown with it
    /// (a personal setup is the viewer's own, not the family's).
    func setupChanged(_ card: ServiceCard, _ state: SetupState) async {
        await load(force: true)
    }
}
