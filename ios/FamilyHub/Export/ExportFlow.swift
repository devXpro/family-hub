import Foundation
import HubKit
import Observation

// Moving a module's sealed logins to another app (docs/CONTRACT.md "Tabs", the action kind `export`; ios/README.md
// "Export to another app"). A row's or a page's action moves its own login at once; a document's action reads the list
// first and shows a checklist. Then: the hub's bundles call with the ids; the checks before Face ID
// (`ExportPreflight`: this iPhone sealed and signed each one for this hub, module, account and person); one Face ID
// through the batch opener, bound to exactly the bundles that passed; per login its `expect`, its password and its
// website (`ExportMap`); the system's Credential Exchange, where the person picks the app. The plaintexts are dropped
// when it returns or fails. Nothing is reported to the module or the hub.

/// What an export ended with.
struct ExportOutcome: Equatable {
    /// How many logins the other app got.
    var moved = 0
    /// The ones not moved, with their titles, in the order of the hub's answer.
    var skipped: [Skipped] = []
    /// How many the hub left out (`dropped`).
    var dropped = 0

    struct Skipped: Equatable {
        let title: String
        let reason: ExportSkip
    }

    /// What the person reads: a short toast when every login moved, else a message with the reasons.
    var notice: ExportNotice {
        let title = moved > 0 ? String(localized: L.Export.moved(moved)) : String(localized: L.Export.noneTitle)
        if moved > 0, skipped.isEmpty, dropped == 0 { return ExportNotice(title: title, message: nil) }
        var lines: [String] = []
        if moved == 0 { lines.append(String(localized: L.Export.noneText)) }
        if !skipped.isEmpty || dropped > 0 { lines.append(String(localized: L.Export.notMoved)) }
        lines += skipped.map { "\($0.title) — \(String(localized: L.Export.reason($0.reason)))" }
        if dropped > 0 { lines.append(String(localized: L.Export.dropped(dropped))) }
        return ExportNotice(title: title, message: lines.joined(separator: "\n"))
    }
}

/// The end of an export as the tab shows it: a toast (no message) or an alert.
struct ExportNotice: Identifiable, Equatable {
    let id = UUID()
    let title: String
    let message: String?

    static func == (a: ExportNotice, b: ExportNotice) -> Bool { a.title == b.title && a.message == b.message }
}

/// The calls and the checks of one export, for the module's tab on the hub.
@MainActor
struct ExportRun {
    let moduleID: String
    let language: String
    let hub: ActiveHub
    let confirms: ConfirmCenter
    let exporter: any CredentialExporter

    /// The document action's list.
    func list(_ opener: TabActionRequest, export: String) async throws -> TabExportList {
        try await hub.call { [moduleID, language] in
            try await $0.tabExportList(moduleID: moduleID, language: language,
                                       TabExportRequest(opener, export: export))
        }
    }

    /// Moves the logins `ids` (1 to `TabExportRequest.maxIDs`) that `opener` names. Throws `ExportProblem.noKeys`
    /// before any call when this iPhone has no keys for the hub, `CancellationError` when Face ID or the system's sheet
    /// was cancelled, `ExportProblem.failed` when the system's export failed, or the hub's error.
    func move(_ ids: [String], opener: TabActionRequest, export: String) async throws -> ExportOutcome {
        guard let me = hub.me, let record = confirms.record(for: hub) else { throw ExportProblem.noKeys }
        let answer = try await hub.call { [moduleID, language] in
            try await $0.tabExportBundles(moduleID: moduleID, language: language,
                                          TabExportRequest(opener, export: export, ids: ids))
        }
        // Only items the person asked for, one per id: a hub that adds others gets none of them opened, and one that
        // answers an id twice gets nothing opened at all.
        guard let asked = ExportPreflight.asked(answer.items, ids: ids) else {
            throw HubError.badAnswer(status: nil, "an export answer with an id twice")
        }
        let items = asked.items
        var outcome = ExportOutcome(dropped: answer.dropped + asked.extra)
        // The person's other devices only name a reason; without the list every foreign key is "not on this iPhone".
        let devices = (try? await hub.call { try await $0.devices() }) ?? []
        let others = devices.filter { $0.platform == .ios }
            .compactMap { $0.keys?.agree }.filter { $0 != record.agreeFingerprint }
        let otherDevices = devices.filter { !$0.platform.isApple }.compactMap { $0.keys?.agree }
        let binding = SealedPrefill.Binding(hub: hub.origin.string, module: moduleID, account: me.account.id,
                                            person: me.person.id)
        let (open, skipped) = ExportPreflight.split(items, export: answer.export, own: record.agreeKID,
                                                    others: others, otherDevices: otherDevices,
                                                    bundleKey: record.bundlePublic, binding: binding)
        outcome.skipped = skipped.map { .init(title: $0.item.title, reason: $0.reason) }
        guard !open.isEmpty else { return outcome }

        let results: [Result<DeviceBundle, any Error>]
        do {
            results = try await confirms.parts.keyring.openBundles(
                open.map { ($0.bundle.value, $0.bundle.form) }, record: record, hub: binding.hub,
                module: binding.module, account: binding.account, person: binding.person,
                reason: String(localized: L.Export.faceID(open.count)))
        } catch DeviceKeyError.cancelled {
            throw CancellationError()
        } catch DeviceKeyError.invalidated, DeviceKeyError.unavailable {
            throw ExportProblem.noKeys
        }
        var credentials: [ExportCredential] = []
        // Best effort, as the show screen's: the plaintexts go when this scope ends, whatever happens.
        defer { credentials.removeAll() }
        for (item, result) in zip(open, results) {
            switch result.map({ ExportMap.credential(item, export: answer.export, opened: $0) }) {
            case .success(.success(let credential)): credentials.append(credential)
            case .success(.failure(let skip)): outcome.skipped.append(.init(title: item.title, reason: skip.reason))
            case .failure: outcome.skipped.append(.init(title: item.title, reason: .failed))
            }
        }
        guard !credentials.isEmpty else { return outcome }
        do {
            try await exporter.export(credentials, account: me.person.name)
        } catch is CancellationError {
            throw CancellationError()
        } catch {
            throw ExportProblem.failed
        }
        outcome.moved = credentials.count
        return outcome
    }
}

/// The checklist of a document action: the list, what is ticked, and the move.
@Observable
@MainActor
final class ExportChecklistModel: Identifiable {
    enum Phase: Equatable {
        case loading
        case ready
        case moving
    }

    let id = UUID()
    /// The module's action title ("Move to 1Password…").
    let title: String
    let opener: TabActionRequest
    let export: String
    private(set) var phase: Phase = .loading
    private(set) var items: [TabExportListItem] = []
    private(set) var ticked: Set<String> = []

    init(title: String, opener: TabActionRequest, export: String) {
        self.title = title
        self.opener = opener
        self.export = export
    }

    func loaded(_ list: TabExportList) {
        var seen = Set<String>()
        items = list.items.filter { seen.insert($0.id).inserted }
        phase = .ready
    }

    var allTicked: Bool { !items.isEmpty && ticked.count == min(items.count, TabExportRequest.maxIDs) }

    /// Ticks or unticks a login; never more than `TabExportRequest.maxIDs`.
    func toggle(_ id: String) {
        if ticked.contains(id) {
            ticked.remove(id)
        } else if ticked.count < TabExportRequest.maxIDs {
            ticked.insert(id)
        }
    }

    func isTicked(_ id: String) -> Bool { ticked.contains(id) }

    /// "Select all" (the first `maxIDs`), or "Deselect all" once they are.
    func toggleAll() {
        ticked = allTicked ? [] : Set(items.prefix(TabExportRequest.maxIDs).map(\.id))
    }

    /// The ticked ids in the list's order.
    var tickedIDs: [String] { items.map(\.id).filter(ticked.contains) }

    func setMoving(_ moving: Bool) { phase = moving ? .moving : .ready }
}
