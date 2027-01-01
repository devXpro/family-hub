import HubKit
import Observation
import SwiftUI

/// Whose log: the family's (F11: an owner sees all of it, a member only their own entries) or the hub's (A13, for the
/// superadmin; the Управление tab opens the same view).
enum AuditScope: Sendable {
    case family, hub
}

/// F11's logic: the log, newest first, 50 at a time, paged by the last entry's id. The newest page and the people's names
/// are `Screen.audit` (`hub.data`); the older pages the person asked for are this view's own.
@Observable
@MainActor
final class AuditModel {
    let hub: ActiveHub
    let scope: AuditScope
    /// What was on show when «Show more» brought its last page, and that page. The newest page moves on meanwhile, and what
    /// falls out of it is still here.
    private var older: [AuditEntry] = []
    /// Whether there are more after `older`; nil: nothing was asked for yet.
    private var olderHasMore: Bool?
    private(set) var loadingMore = false
    private(set) var moreError: (any Error)?

    init(hub: ActiveHub, scope: AuditScope) {
        self.hub = hub
        self.scope = scope
    }

    var screen: Screen { .audit(hub: scope == .hub) }

    private var newest: [AuditEntry]? { hub.data[.audit(hub: scope == .hub)] }

    /// The newest page, then the older ones; an entry that both have is there once.
    var entries: [AuditEntry]? {
        guard let newest else { return nil }
        guard isJoined else { return newest }
        let known = Set(newest.map(\.id))
        return newest + older.filter { !known.contains($0.id) }
    }

    var hasMore: Bool {
        (isJoined ? olderHasMore : nil) ?? ((newest?.count ?? 0) >= HubRead<[AuditEntry]>.auditPage)
    }

    /// The older pages follow on the newest one. Not after more than a page of new entries: what lies between is in
    /// neither, so the log goes on from the newest page.
    private var isJoined: Bool {
        let known = Set(older.map(\.id))
        return known.isEmpty || newest?.contains { known.contains($0.id) } == true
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

    func load() async { await hub.data.refresh(screen, maxAge: .zero) }

    /// «Показать ещё»: the entries before the last one.
    func loadMore() async {
        guard let shown = entries, let last = shown.last, !loadingMore else { return }
        loadingMore = true
        moreError = nil
        defer { loadingMore = false }
        let size = HubRead<[AuditEntry]>.auditPage
        do {
            let page = switch scope {
            case .family: try await hub.call { try await $0.accountAudit(before: last.id, limit: size) }
            case .hub: try await hub.call { try await $0.adminAudit(before: last.id, limit: size) }
            }
            older = shown + page
            olderHasMore = page.count >= size
        } catch is CancellationError {
        } catch {
            moreError = error
        }
    }

    // MARK: Words

    /// Who did it: the entry's actor, a person of the family by id, or «Система».
    func who(_ entry: AuditEntry) -> String {
        if let name = entry.actorName, !name.isEmpty { return name }
        if let id = entry.actorID, !id.isEmpty {
            return hub.data[.account]?.members.first { $0.id == id }?.name ?? id
        }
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
        return AppFormat.day(date)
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
        WholeScreen(screen: model.screen) { phase in
            List {
                switch phase {
                case .blank: EmptyView()
                case .bars: Section { BarRows(count: 8, lines: 2) } header: { BarHeader(seed: 1) }
                case .whole: rows
                }
            }
        }
        .navigationTitle(Text(model.title))
        .navigationBarTitleDisplayMode(.inline)
        #if DEBUG
        .task {
            guard FamilyDebug.has("audit-entry") else { return }
            await model.load()
            opened = model.entries?.first
        }
        #endif
        .sheet(item: $opened) { entry in
            AuditEntrySheet(entry: entry, who: model.who(entry))
        }
    }

    @ViewBuilder private var rows: some View {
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
                        if let error = model.moreError { Text(verbatim: ErrorWords.text(for: error)).foregroundStyle(Color.dangerText) }
                    }
                }
            }
        }
    }

    private func row(_ entry: AuditEntry) -> some View {
        let look = AuditModel.look(entry.action)
        return AdaptiveHStack(spacing: 12) {
            IconTile(symbol: look.symbol, color: Color(tile: look.color))
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: AuditModel.words(entry.action))
                Text(verbatim: AppFormat.join([model.who(entry), AppFormat.time(entry.at), entry.target]))
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .readableLineLimit(1)
            }
            Spacer(minLength: 0)
            RowChevron()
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
                    LabeledContent { Text(verbatim: AppFormat.dateTime(entry.at)).monospacedDigit() } label: { Text(L.Family.auditWhen) }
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
