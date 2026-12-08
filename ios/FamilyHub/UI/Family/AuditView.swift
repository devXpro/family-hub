import HubKit
import Observation
import SwiftUI

/// Whose log: the family's (F11: an owner sees all of it, a member only their own entries) or the hub's (A13, for the
/// superadmin; the Управление tab opens the same view).
enum AuditScope: Sendable {
    case family, hub
}

/// F11's logic: the log, newest first, 50 at a time, paged by the last entry's id.
@Observable
@MainActor
final class AuditModel {
    static let pageSize = 50

    let hub: ActiveHub
    let scope: AuditScope
    private(set) var entries: [AuditEntry]?
    private(set) var loadError: (any Error)?
    private(set) var hasMore = false
    private(set) var loadingMore = false
    private(set) var moreError: (any Error)?
    /// The family's people, to name an actor the entry carries only as an id.
    private var names: [String: String] = [:]

    init(hub: ActiveHub, scope: AuditScope) {
        self.hub = hub
        self.scope = scope
    }

    /// A member's own entries (what they did or what concerned them).
    var isMine: Bool { scope == .family && hub.me?.person.role == .member }

    var title: LocalizedStringResource {
        switch scope {
        case .hub: L.Family.auditHubTitle
        case .family: isMine ? L.Family.auditMineTitle : L.Family.auditFamilyTitle
        }
    }

    var emptyText: LocalizedStringResource {
        switch scope {
        case .hub: L.Family.auditEmptyHub
        case .family: isMine ? L.Family.auditEmptyMine : L.Family.auditEmptyFamily
        }
    }

    func load() async {
        do {
            let page = try await fetch(before: nil)
            entries = page
            hasMore = page.count >= Self.pageSize
            loadError = nil
            moreError = nil
        } catch is CancellationError {
        } catch {
            if entries == nil { loadError = error }
        }
        if scope == .family, names.isEmpty, let account = try? await hub.call({ try await $0.account() }) {
            names = Dictionary(account.members.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first })
        }
    }

    /// «Показать ещё»: the entries before the last one.
    func loadMore() async {
        guard let last = entries?.last, !loadingMore else { return }
        loadingMore = true
        moreError = nil
        defer { loadingMore = false }
        do {
            let page = try await fetch(before: last.id)
            entries?.append(contentsOf: page)
            hasMore = page.count >= Self.pageSize
        } catch is CancellationError {
        } catch {
            moreError = error
        }
    }

    private func fetch(before: String?) async throws -> [AuditEntry] {
        let size = Self.pageSize
        switch scope {
        case .family: return try await hub.call { try await $0.accountAudit(before: before, limit: size) }
        case .hub: return try await hub.call { try await $0.adminAudit(before: before, limit: size) }
        }
    }

    // MARK: Words

    /// Who did it: the entry's actor, a person of the family by id, or «Система».
    func who(_ entry: AuditEntry) -> String {
        if let name = entry.actorName, !name.isEmpty { return name }
        if let id = entry.actorID, !id.isEmpty { return names[id] ?? id }
        return String(localized: L.Family.auditSystem)
    }

    /// The action's words; an action this app does not know is shown as it is.
    static func words(_ action: String) -> String {
        L.Family.auditAction(action).map { String(localized: $0) } ?? action
    }

    /// The tile of an action by its prefix (the web's look table).
    static func look(_ action: String) -> (symbol: String, color: TileColor) {
        switch true {
        case action.hasPrefix("auth."): ("key.fill", .gray)
        case action.hasPrefix("oauth."): ("link", .green)
        case action.hasPrefix("module."): ("square.grid.2x2.fill", .blue)
        case action.hasPrefix("account."): ("person.2.fill", .indigo)
        case action.hasPrefix("admin."): ("shield.lefthalf.filled", .orange)
        default: ("clock.arrow.circlepath", .gray)
        }
    }

    /// The day header: «Сегодня», «Вчера» or the date.
    static func day(_ date: Date, now: Date = .now, calendar: Calendar = .current) -> String {
        if calendar.isDate(date, inSameDayAs: now) { return String(localized: L.Family.auditToday) }
        if let yesterday = calendar.date(byAdding: .day, value: -1, to: now), calendar.isDate(date, inSameDayAs: yesterday) {
            return String(localized: L.Family.auditYesterday)
        }
        return FamilyFormat.day(date)
    }

    /// The entries grouped by local day, in order.
    func groups(now: Date = .now) -> [(day: String, entries: [AuditEntry])] {
        var groups: [(day: String, entries: [AuditEntry])] = []
        for entry in entries ?? [] {
            let day = Self.day(entry.at, now: now)
            if groups.last?.day == day {
                groups[groups.count - 1].entries.append(entry)
            } else {
                groups.append((day, [entry]))
            }
        }
        return groups
    }
}

/// F11 «Журнал семьи» / «Мой журнал» (and A13 «Журнал хаба»).
struct AuditView: View {
    @State private var model: AuditModel
    @State private var opened: AuditEntry?

    init(hub: ActiveHub, scope: AuditScope) {
        _model = State(initialValue: AuditModel(hub: hub, scope: scope))
    }

    var body: some View {
        List {
            if model.isMine {
                Section {} header: {
                    Text(L.Family.auditMineIntro)
                        .font(.subheadline)
                        .textCase(nil)
                        .foregroundStyle(.secondary)
                }
            }
            if let entries = model.entries {
                if entries.isEmpty {
                    Section {
                        ContentUnavailableView {
                            Label { Text(L.Family.auditEmptyTitle) } icon: { Image(systemName: "clock.arrow.circlepath") }
                        } description: {
                            Text(model.emptyText)
                        }
                        .listRowBackground(Color.clear)
                    }
                } else {
                    ForEach(model.groups(), id: \.day) { group in
                        Section {
                            ForEach(group.entries) { entry in
                                Button { opened = entry } label: { row(entry) }
                                    .foregroundStyle(.primary)
                            }
                        } header: {
                            Text(verbatim: group.day)
                        }
                    }
                    if model.hasMore {
                        Section {
                            Button { Task { await model.loadMore() } } label: {
                                HStack {
                                    Spacer()
                                    if model.loadingMore { ProgressView() } else { Text(L.Family.auditMore) }
                                    Spacer()
                                }
                            }
                            .disabled(model.loadingMore)
                        } footer: {
                            if let error = model.moreError { Text(verbatim: ErrorWords.text(for: error)).foregroundStyle(.red) }
                        }
                    }
                }
            } else if let error = model.loadError {
                Section { CompactError(error: error) { Task { await model.load() } } }
            } else {
                Section { DelayedPlaceholderRows(count: 6) }
            }
        }
        .navigationTitle(Text(model.title))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .onHubRefresh { await model.load() }
        .task {
            await model.load()
            if FamilyDebug.has("audit-entry") { opened = model.entries?.first }
        }
        .sheet(item: $opened) { entry in
            AuditEntrySheet(entry: entry, who: model.who(entry))
        }
    }

    private func row(_ entry: AuditEntry) -> some View {
        let look = AuditModel.look(entry.action)
        return HStack(spacing: 12) {
            IconTile(symbol: look.symbol, color: Color(tile: look.color))
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: AuditModel.words(entry.action))
                Text(verbatim: FamilyFormat.join([model.who(entry), FamilyFormat.time(entry.at), entry.target]))
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 0)
            Image(systemName: "chevron.forward")
                .font(.footnote.weight(.semibold))
                .foregroundStyle(.tertiary)
                .accessibilityHidden(true)
        }
        .contentShape(.rect)
    }
}

/// An entry in full (a sheet): who, when, target, address, the event's name and its details.
struct AuditEntrySheet: View {
    let entry: AuditEntry
    let who: String
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List {
                Section {
                    LabeledContent { Text(verbatim: who) } label: { Text(L.Family.auditWho) }
                    LabeledContent { Text(verbatim: FamilyFormat.dateTime(entry.at)).monospacedDigit() } label: { Text(L.Family.auditWhen) }
                    if let target = entry.target, !target.isEmpty {
                        LabeledContent { mono(target) } label: { Text(L.Family.auditTarget) }
                    }
                    if let ip = entry.ip, !ip.isEmpty {
                        LabeledContent { mono(ip) } label: { Text(L.Family.auditIP) }
                    }
                    LabeledContent { mono(entry.action) } label: { Text(L.Family.auditEvent) }
                }
                if !entry.detail.isEmpty {
                    Section {
                        ForEach(entry.detail.sorted { $0.key < $1.key }, id: \.key) { key, value in
                            LabeledContent { Text(verbatim: value) } label: { Text(verbatim: key).font(.body.monospaced()) }
                        }
                    } header: {
                        Text(L.Family.auditDetails)
                    }
                }
            }
            .navigationTitle(Text(verbatim: AuditModel.words(entry.action)))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Text(L.close) }
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private func mono(_ text: String) -> some View {
        Text(verbatim: text).font(.body.monospaced()).textSelection(.enabled)
    }
}
