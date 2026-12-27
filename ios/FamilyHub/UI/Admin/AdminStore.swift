import Foundation
import HubKit
import Observation

/// What the Управление tab knows about the hub: the installed modules, the families, the alerts and the rest, read
/// through `ActiveHub.call`, and every write of the tab. The screens read it from the environment; the views never
/// call the hub themselves, so the rules (step-up words, what is read again after a write) live in one place.
@Observable
@MainActor
final class AdminStore {
    private(set) var modules: [AdminModule]?
    private(set) var modulesError: (any Error)?
    private(set) var kept: [KeptModule] = []
    private(set) var alerts: [ModuleAlert]?
    private(set) var alertsError: (any Error)?
    private(set) var accounts: [AdminAccount]?
    private(set) var accountsError: (any Error)?
    private(set) var allowlist: Allowlist?
    private(set) var allowlistError: (any Error)?
    private(set) var telegram: TelegramSettings?
    private(set) var telegramError: (any Error)?
    /// The hub's memory and CPU for the «Ресурсы» row: the last answer of the resources route (read with the root, and
    /// told by the page while it polls). Nil until read, or while the deployer is down.
    private(set) var resources: HubResources?
    /// The hub has the «Ресурсы» page: nil until asked, false for a hub without the route (404: no row).
    private(set) var resourcesOffered: Bool?
    /// A module's release check by module id: nil until read.
    private(set) var releases: [String: ModuleRelease] = [:]
    private(set) var releasesLoading: Set<String> = []

    private(set) weak var hub: ActiveHub?

    /// Binds the store to the hub, and starts from the hub's snapshot for the lists it has none of yet.
    func bind(_ hub: ActiveHub) {
        self.hub = hub
        guard let kept = hub.snapshot?.admin else { return }
        if modules == nil { modules = kept.modules }
        if self.kept.isEmpty { self.kept = kept.kept ?? [] }
        if alerts == nil { alerts = kept.alerts }
        if accounts == nil { accounts = kept.accounts }
        if allowlist == nil { allowlist = kept.allowlist }
    }

    /// The lists as they are now, into the hub's snapshot (Telegram's settings stay out: a form).
    private func keep() {
        let (modules, kept, alerts, accounts, allowlist) = (modules, kept, alerts, accounts, allowlist)
        hub?.keep {
            $0.admin.modules = modules
            $0.admin.kept = kept
            $0.admin.alerts = alerts
            $0.admin.accounts = accounts
            $0.admin.allowlist = allowlist
        }
    }

    /// The module with this id, when it is installed.
    func module(_ id: String) -> AdminModule? { modules?.first { $0.id == id } }

    /// A module's name, or its id for one that is not installed.
    func name(of id: String) -> String { module(id)?.name ?? id }

    func alerts(of module: String) -> ModuleAlerts { ModuleAlerts.of(alerts ?? [], module: module) }

    /// The active resource alerts (memory, disk): the red dot on «Ресурсы».
    var resourceAlerts: [ModuleAlert] { (alerts ?? []).filter(\.kind.isResource) }

    // MARK: Reads

    /// Everything the root shows, at once: on appear, on pull to refresh and when the app comes back.
    func refreshAll() async {
        await withTaskGroup(of: Void.self) { group in
            group.addTask { await self.refreshModules() }
            group.addTask { await self.refreshKept() }
            group.addTask { await self.refreshAlerts() }
            group.addTask { await self.refreshAccounts() }
            group.addTask { await self.refreshAllowlist() }
            group.addTask { await self.refreshResources() }
        }
    }

    /// The «Ресурсы» row's numbers. A hub without the page (404) hides the row; the deployer's 503 keeps the row
    /// without numbers.
    func refreshResources() async {
        guard let hub else { return }
        do {
            noteResources(try await hub.call { try await $0.resources(history: false) })
        } catch is CancellationError {
        } catch let error as HubError where error.code == .notFound {
            resourcesOffered = false
            resources = nil
        } catch let error as HubError where error.isConnectivity {
        } catch {
            resourcesOffered = true
            resources = nil
        }
    }

    /// An answer of the resources route (the page tells each of its own).
    func noteResources(_ answer: ServerResources) {
        resourcesOffered = true
        if answer.hub != resources { resources = answer.hub }
    }

    func refreshModules() async {
        switch await read({ try await $0.adminModules() }) {
        case .success(let list):
            if list != modules { modules = list }
            modulesError = nil
            keep()
        case .failure(let error): modulesError = error
        case nil: break
        }
    }

    func refreshKept() async {
        // An optional section: a hub without the route shows nothing rather than an error.
        if case .success(let list) = await read({ try await $0.keptModules() }) {
            if list != kept { kept = list }
            keep()
        }
    }

    func refreshAlerts() async {
        switch await read({ try await $0.alerts() }) {
        case .success(let list):
            if list != alerts { alerts = list }
            alertsError = nil
            keep()
        case .failure(let error): alertsError = error
        case nil: break
        }
    }

    func refreshAccounts() async {
        switch await read({ try await $0.adminAccounts() }) {
        case .success(let list):
            if list != accounts { accounts = list }
            accountsError = nil
            keep()
        case .failure(let error): accountsError = error
        case nil: break
        }
    }

    func refreshAllowlist() async {
        switch await read({ try await $0.allowlist() }) {
        case .success(let list):
            if list != allowlist { allowlist = list }
            allowlistError = nil
            keep()
        case .failure(let error): allowlistError = error
        case nil: break
        }
    }

    func refreshTelegram() async {
        switch await read({ try await $0.telegramSettings() }) {
        case .success(let settings):
            telegram = settings
            telegramError = nil
        case .failure(let error): telegramError = error
        case nil: break
        }
    }

    /// A module's release check; `refresh` makes the deployer read the repo again.
    func refreshRelease(_ id: String, refresh: Bool = false) async throws {
        guard let hub else { return }
        releasesLoading.insert(id)
        defer { releasesLoading.remove(id) }
        releases[id] = try await hub.call { try await $0.release(moduleID: id, refresh: refresh) }
    }

    /// The release check, once; an answer the deployer cannot give just leaves it unknown (the plain «Обновить»).
    func loadRelease(_ id: String) async {
        guard releases[id] == nil, !releasesLoading.contains(id) else { return }
        try? await refreshRelease(id)
    }

    /// A read: the helper handles the session; `nil` when the screen's action was dropped.
    private func read<T>(_ body: (any HubAPI) async throws -> T) async -> Result<T, any Error>? {
        guard let hub else { return nil }
        do {
            return .success(try await hub.call(body))
        } catch is CancellationError {
            return nil
        } catch {
            return .failure(error)
        }
    }

    // MARK: Families

    /// A2: a new family and its owner's invite. Step-up.
    func createFamily(name: String, owner: String) async throws -> AdminAccountCreated {
        guard let hub else { throw CancellationError() }
        let created = try await hub.call(stepUp: L.Admin.stepFamilyCreate) {
            try await $0.createAdminAccount(name: name, ownerName: owner)
        }
        await refreshAccounts()
        return created
    }

    /// A3: deletes a family; `typed` must be its name. Step-up.
    func deleteFamily(_ account: AdminAccount, typed: String) async throws {
        guard let hub else { throw CancellationError() }
        try await hub.call(stepUp: L.Admin.stepFamilyDelete(quoted(account.name))) {
            try await $0.deleteAdminAccount(id: account.id, confirm: typed)
        }
        accounts?.removeAll { $0.id == account.id }
        keep()
        await refreshModules()
    }

    /// Withdraws an owner's live recovery link; one that is gone already (`not_found`) counts as done.
    func withdrawRecovery(for owner: AdminOwner) async throws {
        guard let hub else { throw CancellationError() }
        defer { Task { await refreshAccounts() } }
        do {
            try await hub.call { try await $0.deleteOwnerRecovery(personID: owner.id) }
        } catch let error as HubError where error.code == .notFound {
            return
        }
    }

    // MARK: Modules

    /// A4: erases the kept data of a module that is not installed; a job, or nil when nothing was left. Step-up.
    func wipeKept(_ id: String, typed: String) async throws -> Job? {
        guard let hub else { throw CancellationError() }
        return try await hub.call(stepUp: L.Admin.stepWipe(quoted(id))) {
            try await $0.removeModule(id: id, data: .wipe, confirm: typed)
        }
    }

    enum Action {
        case start, stop, rollback
    }

    /// A6: start, stop or roll back; a job. Step-up.
    func run(_ action: Action, on module: AdminModule) async throws -> Job {
        guard let hub else { throw CancellationError() }
        let name = quoted(module.shownName)
        switch action {
        case .start: return try await hub.call(stepUp: L.Admin.stepStart(name)) { try await $0.start(moduleID: module.id) }
        case .stop: return try await hub.call(stepUp: L.Admin.stepStop(name)) { try await $0.stop(moduleID: module.id) }
        case .rollback: return try await hub.call(stepUp: L.Admin.stepRollback(name)) { try await $0.rollback(moduleID: module.id) }
        }
    }

    /// A9: removes a module, keeping or erasing its data; a job, or nil when nothing was left to do. Step-up.
    func remove(_ module: AdminModule, wipe: Bool) async throws -> Job? {
        guard let hub else { throw CancellationError() }
        return try await hub.call(stepUp: L.Admin.stepRemove(quoted(module.shownName))) {
            try await $0.removeModule(id: module.id, data: wipe ? .wipe : .keep, confirm: nil)
        }
    }

    /// A7: who may use a module. Step-up.
    func setVisibility(_ module: AdminModule, _ visibility: Visibility) async throws {
        guard let hub else { throw CancellationError() }
        let updated = try await hub.call(stepUp: L.Admin.stepVisibility(quoted(module.shownName))) {
            try await $0.setVisibility(moduleID: module.id, visibility)
        }
        if let i = modules?.firstIndex(where: { $0.id == module.id }) { modules?[i] = updated }
        keep()
    }

    /// A8: sets or replaces secrets (only the filled ones are sent). Step-up.
    func saveSecrets(_ module: AdminModule, values: [String: String]) async throws {
        guard let hub else { throw CancellationError() }
        try await hub.call(stepUp: L.Admin.stepSecrets(quoted(module.shownName))) {
            try await $0.setSecrets(moduleID: module.id, values: values)
        }
    }

    /// After a job ended: what it changed is read again, and the tab's badge with it.
    func jobEnded() async {
        await refreshModules()
        await refreshKept()
        await refreshAlerts()
        await hub?.refreshBadges()
    }

    // MARK: Alerts

    /// A11: the chat id and, when typed, the bot token. Step-up.
    func saveTelegram(chatID: String, token: String) async throws {
        guard let hub else { throw CancellationError() }
        let update = TelegramUpdate(chatID: chatID, token: token.isEmpty ? nil : token)
        telegram = try await hub.call(stepUp: L.Admin.stepTelegram) { try await $0.updateTelegramSettings(update) }
    }

    /// A11: watches or stops watching a module. Optimistic: the switch moves at once, and goes back on an error or a
    /// cancelled step-up (which is rethrown, so the caller knows to stay quiet). Step-up.
    func setWatched(_ id: String, on: Bool) async throws {
        guard let hub, let before = telegram else { throw CancellationError() }
        var next = before.watched.filter { $0 != id }
        if on { next.append(id) }
        telegram?.watched = next.sorted()
        let name = quoted(self.name(of: id))
        do {
            telegram = try await hub.call(stepUp: on ? L.Admin.stepWatch(name) : L.Admin.stepUnwatch(name)) {
                try await $0.updateTelegramSettings(TelegramUpdate(watched: next))
            }
        } catch {
            telegram = before
            throw error
        }
    }

    func sendTelegramTest() async throws {
        guard let hub else { throw CancellationError() }
        try await hub.call { try await $0.testTelegram() }
    }
}
