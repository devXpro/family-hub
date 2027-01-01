import Foundation
import HubKit
import Observation

/// What the Управление screens say and do: the installed modules, the families, the alerts and the rest, as the hub's data
/// has them (`hub.data`), and every write of the tab. A write shows its result once, with everything that follows from it.
/// The screens read it from the environment; the rules (step-up words, what is read after a write) live in one place.
@Observable
@MainActor
final class AdminStore {
    let hub: ActiveHub
    /// The modules whose watch switch is being written, and where it was put: only the switch moves before the hub answers.
    private(set) var watching: [String: Bool] = [:]

    init(hub: ActiveHub) { self.hub = hub }

    private var data: HubData { hub.data }

    // MARK: What the screens show

    var modules: [AdminModule]? { data[.adminModules] }
    var kept: [KeptModule] { data[.keptModules] ?? [] }
    var alerts: [ModuleAlert]? { data[.alerts] }
    var accounts: [AdminAccount]? { data[.adminAccounts] }
    var allowlist: Allowlist? { data[.allowlist] }
    var telegram: TelegramSettings? { data[.telegram] }
    /// The «Ресурсы» row's numbers; nil for a hub without the page (no row).
    var resources: ResourcesGlance? { data[.resourcesGlance] }

    /// The module with this id, when it is installed.
    func module(_ id: String) -> AdminModule? { modules?.first { $0.id == id } }

    /// A module's name, or its id for one that is not installed.
    func name(of id: String) -> String { module(id)?.name ?? id }

    /// The same as the admin pages show it (its tab's title).
    func shownName(of id: String) -> String { module(id)?.shownName ?? id }

    func alerts(of module: String) -> ModuleAlerts { ModuleAlerts.of(alerts ?? [], module: module) }

    /// The active resource alerts (memory, disk): the red dot on «Ресурсы».
    var resourceAlerts: [ModuleAlert] { (alerts ?? []).filter(\.kind.isResource) }

    /// Reads everything the root shows again, in one change.
    func refresh() async { await data.refresh(.admin, maxAge: .zero) }

    // MARK: The release check

    /// What the deployer said about a module's releases; nil until it did. An answer about another version than the one
    /// that runs (the module was updated since) says nothing.
    func release(_ id: String) -> ModuleRelease? {
        guard let release = data[.release(id)], release.installed.commit == module(id)?.commit else { return nil }
        return release
    }

    /// The deployer is asked for the first time.
    func isAskingRelease(_ id: String) -> Bool { !data.isSettled(.release(id)) }

    /// Asks for the release check, unless that was a moment ago; one that fails just leaves it unknown (the plain
    /// «Обновить»).
    func loadRelease(_ id: String) async {
        guard module(id) != nil else { return }
        if release(id) == nil { data.forget(.release(id)) }
        await data.refresh(.release(id), maxAge: .seconds(600))
    }

    /// «Проверить снова»: the deployer reads the repo again.
    func checkRelease(_ id: String) async throws {
        data.set(.release(id), try await hub.call { try await $0.release(moduleID: id, refresh: true) })
    }

    // MARK: Families

    /// A2: a new family and its owner's invite. Step-up.
    func createFamily(name: String, owner: String) async throws -> AdminAccountCreated {
        let created = try await hub.call(stepUp: L.Admin.stepFamilyCreate) {
            try await $0.createAdminAccount(name: name, ownerName: owner)
        }
        await refresh()
        return created
    }

    /// A3: deletes a family; `typed` must be its name. Step-up. `deleted` runs before the list is read again: the sheet of
    /// a family that is gone closes first.
    func deleteFamily(_ account: AdminAccount, typed: String, deleted: () -> Void = {}) async throws {
        try await hub.call(stepUp: L.Admin.stepFamilyDelete(quoted(account.name))) {
            try await $0.deleteAdminAccount(id: account.id, confirm: typed)
        }
        deleted()
        await refresh()
    }

    /// Withdraws an owner's live recovery link; one that is gone already (`not_found`) counts as done.
    func withdrawRecovery(for owner: AdminOwner) async throws {
        do {
            try await hub.call { try await $0.deleteOwnerRecovery(personID: owner.id) }
        } catch let error as HubError where error.code == .notFound {}
        await refresh()
    }

    // MARK: Modules

    /// A4: erases the kept data of a module that is not installed; a job, or nil when nothing was left. Step-up.
    func wipeKept(_ id: String, typed: String) async throws -> Job? {
        try await hub.call(stepUp: L.Admin.stepWipe(quoted(id))) {
            try await $0.removeModule(id: id, data: .wipe, confirm: typed)
        }
    }

    enum Action {
        case start, stop, rollback
    }

    /// A6: start, stop or roll back; a job. Step-up.
    func run(_ action: Action, on module: AdminModule) async throws -> Job {
        let name = quoted(module.shownName)
        switch action {
        case .start: return try await hub.call(stepUp: L.Admin.stepStart(name)) { try await $0.start(moduleID: module.id) }
        case .stop: return try await hub.call(stepUp: L.Admin.stepStop(name)) { try await $0.stop(moduleID: module.id) }
        case .rollback: return try await hub.call(stepUp: L.Admin.stepRollback(name)) { try await $0.rollback(moduleID: module.id) }
        }
    }

    /// A9: removes a module, keeping or erasing its data; a job, or nil when nothing was left to do. Step-up.
    func remove(_ module: AdminModule, wipe: Bool) async throws -> Job? {
        try await hub.call(stepUp: L.Admin.stepRemove(quoted(module.shownName))) {
            try await $0.removeModule(id: module.id, data: wipe ? .wipe : .keep, confirm: nil)
        }
    }

    /// A7: who may use a module. Step-up.
    func setVisibility(_ module: AdminModule, _ visibility: Visibility) async throws {
        let updated = try await hub.call(stepUp: L.Admin.stepVisibility(quoted(module.shownName))) {
            try await $0.setVisibility(moduleID: module.id, visibility)
        }
        data.change(.adminModules) { modules in
            if let i = modules.firstIndex(where: { $0.id == module.id }) { modules[i] = updated }
        }
    }

    /// A8: sets or replaces secrets (only the filled ones are sent). Step-up.
    func saveSecrets(_ module: AdminModule, values: [String: String]) async throws {
        try await hub.call(stepUp: L.Admin.stepSecrets(quoted(module.shownName))) {
            try await $0.setSecrets(moduleID: module.id, values: values)
        }
    }

    /// A job on a module ended: everything it may have changed is read again, in one change (the tabs and the badges too).
    func jobEnded(on id: String) async {
        // The hub had none of these for a module that was not installed.
        data.forget(.workers(id))
        data.forget(.moduleResources(id))
        await data.refresh(.afterJob(on: id), maxAge: .zero)
    }

    // MARK: Alerts

    /// A11: the chat id and, when typed, the bot token. Step-up.
    func saveTelegram(chatID: String, token: String) async throws {
        let update = TelegramUpdate(chatID: chatID, token: token.isEmpty ? nil : token)
        data.set(.telegram, try await hub.call(stepUp: L.Admin.stepTelegram) { try await $0.updateTelegramSettings(update) })
    }

    /// The module's watch switch as the superadmin put it, while the hub has not answered yet.
    func isWatched(_ id: String) -> Bool { watching[id] ?? telegram?.watched.contains(id) ?? false }

    /// A11: watches or stops watching a module. The switch moves at once, and goes back on an error or a cancelled step-up
    /// (which is rethrown, so the caller knows to stay quiet). Step-up.
    func setWatched(_ id: String, on: Bool) async throws {
        guard let telegram else { throw CancellationError() }
        watching[id] = on
        defer { watching[id] = nil }
        // The hub takes the whole list: with the switches still on their way.
        let next = Set(telegram.watched + watching.keys).filter(isWatched).sorted()
        let name = quoted(self.name(of: id))
        data.set(.telegram, try await hub.call(stepUp: on ? L.Admin.stepWatch(name) : L.Admin.stepUnwatch(name)) {
            try await $0.updateTelegramSettings(TelegramUpdate(watched: next))
        })
    }

    func sendTelegramTest() async throws {
        try await hub.call { try await $0.testTelegram() }
    }
}
