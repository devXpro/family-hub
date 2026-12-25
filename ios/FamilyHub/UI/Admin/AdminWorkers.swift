import HubKit
import Observation
import SwiftUI

// The sessions admin (UI0 §2.2, FORKS Part W, the owner's picks WA2 and WB1 with a stop glyph): on the superadmin's
// page of a module that declares workers, between «Доступ» and «Управление». One card on the grid (P1, P6): the value
// row «Сессий одновременно · до 3 ›» (text at 58 when the card has people), then a row per session: the person's
// circle (30) in their family's colour, the name at 58, the meta line (the family, since when, the module's hold or
// «останавливается…», never a «·» at a line's start) and a stop glyph at the trailing edge (44 pt). A tap on the glyph or
// the row asks in a popover at the row, then the step-up. The limit opens a checkmark sheet saved with the step-up.

@Observable
@MainActor
final class WorkersModel {
    let moduleID: String
    private let hub: ActiveHub
    private weak var app: AppModel?

    /// Nil before the first answer, and for a module that declares no workers (`declares` is false then).
    private(set) var workers: AdminWorkers?
    /// The module declares no workers (404): the section is not drawn.
    private(set) var declares = true
    var error: (any Error)?
    /// The session whose stop is being asked.
    var asking: String?
    /// The stop waiting for the step-up and the hub.
    private(set) var stopping: String?
    /// The limit's sheet is up.
    var editingLimit = false

    init(moduleID: String, hub: ActiveHub, app: AppModel?) {
        self.moduleID = moduleID
        self.hub = hub
        self.app = app
    }

    func load() async {
        do {
            let fresh = try await hub.call { [moduleID] in try await $0.adminWorkers(moduleID: moduleID) }
            declares = true
            if fresh != workers { workers = fresh }
        } catch is CancellationError {
        } catch let error as HubError where error.code == .notFound {
            declares = false
            workers = nil
        } catch let error as HubError where error.isConnectivity {
            // The connection banner says it; what is on screen stays.
        } catch {
            if workers == nil { declares = false }
        }
    }

    /// «Остановить сессию» of the question: the step-up, then the stop; the hub stops it within its grace.
    func stop(_ worker: AdminWorker) async {
        asking = nil
        stopping = worker.id
        defer { stopping = nil }
        do {
            try await hub.call(stepUp: L.Admin.stepUpStopSession(worker.person)) { [moduleID] in
                try await $0.stopWorker(moduleID: moduleID, id: worker.id)
            }
            app?.showToast(L.Admin.sessionStopToast)
            await load()
        } catch is CancellationError {
        } catch {
            self.error = error
            await load()
        }
    }

    /// The limit's sheet saved a new value: the step-up, then the hub's answer replaces the view. False when it did
    /// not happen (the sheet stays).
    func setLimit(_ limit: Int) async -> Bool {
        do {
            let fresh = try await hub.call(stepUp: L.Admin.stepUpSessionLimit) { [moduleID] in
                try await $0.setWorkerLimit(moduleID: moduleID, limit: limit)
            }
            workers = fresh
            return true
        } catch is CancellationError {
            return false
        } catch {
            self.error = error
            return false
        }
    }
}

struct WorkersSection: View {
    let model: WorkersModel

    var body: some View {
        if model.declares, let workers = model.workers {
            Section {
                LimitRow(workers: workers, column: !workers.workers.isEmpty) { model.editingLimit = true }
                    .id("workers")
                if workers.workers.isEmpty {
                    Text(L.Admin.sessionsEmpty)
                        .foregroundStyle(Color.secondary)
                        .frame(minHeight: 28)
                }
                ForEach(workers.workers) { worker in
                    WorkerRow(worker: worker, model: model)
                        .id("worker.\(worker.id)")
                }
            } header: {
                Text(workers.runningCount == 0 ? L.Admin.sessionsHeader : L.Admin.sessionsHeaderRunning(workers.runningCount))
            } footer: {
                Text(L.Admin.sessionsFooter(workers.max)).noHyphenation()
            }
        }
    }
}

/// «Сессий одновременно» with «до N» and the chevron: the hub's value row. With people in the card its text sits at
/// the text column (58), like «Включён в семьях».
private struct LimitRow: View {
    let workers: AdminWorkers
    let column: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 12) {
                if column { Color.clear.frame(width: 30, height: 1) }
                Text(L.Admin.sessionsLimitRow)
                    .foregroundStyle(Color.primary)
                    .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
                Spacer(minLength: 8)
                Text(L.Admin.sessionsUpTo(workers.limit))
                    .foregroundStyle(Color.secondary)
                    .monospacedDigit()
                Image(systemName: "chevron.right")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(Color.secondary.opacity(0.6))
            }
            .frame(minHeight: 28)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("workers.limit")
    }
}

/// One session: the circle, the name, the meta line and the stop glyph; a spinner while its stop waits, nothing while
/// it stops already.
struct WorkerRow: View {
    let worker: AdminWorker
    let model: WorkersModel

    private var asks: Bool { model.asking == worker.id }
    private var canStop: Bool { worker.state != .stopping }

    var body: some View {
        HStack(alignment: .center, spacing: 12) {
            AvatarView(id: worker.id, name: worker.person, colorIndex: worker.color)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: worker.person.isEmpty ? "—" : worker.person)
                    .foregroundStyle(Color.primary)
                MetaLine(parts: meta.map { .text($0) }, maxLines: nil)
                    .font(.subheadline)
                    .foregroundStyle(Color.label2)
                    .noHyphenation()
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            // The separator starts at the name (58), not at the circle.
            .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
            if model.stopping == worker.id {
                ProgressView().controlSize(.small).frame(width: 22, height: 44)
            } else if canStop {
                Button { model.asking = worker.id } label: {
                    Image(systemName: "stop.circle")
                        .font(.system(size: 20))
                        .foregroundStyle(Color.label2)
                        .frame(width: 22, height: 44)
                        .contentShape(Rectangle().inset(by: -11))
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(Text(L.Admin.sessionStopLabel(worker.person)))
                .accessibilityIdentifier("workers.stop.\(worker.id)")
            }
        }
        .contentShape(.rect)
        .onTapGesture { if canStop, model.stopping == nil { model.asking = worker.id } }
        .accessibilityElement(children: .contain)
        .question(isPresented: Binding(get: { asks }, set: { if !$0, asks { model.asking = nil } })) {
            Question(title: String(localized: L.Admin.sessionStopTitle(worker.person)),
                     message: String(localized: L.Admin.sessionStopText),
                     action: String(localized: L.Admin.sessionStopButton)) {
                Task { await model.stop(worker) }
            } cancel: {
                model.asking = nil
            }
        }
    }

    /// A clock time as the hub writes it: 24-hour HH:mm in the hub's zone (Europe/Warsaw), whatever the iPhone's
    /// settings.
    static func clock(_ date: Date) -> String { clockFormat.string(from: date) }

    private static let clockFormat: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = TimeZone(identifier: "Europe/Warsaw")
        f.dateFormat = "HH:mm"
        return f
    }()

    /// «Наша семья», «с 12:10», then «не закроется до 13:00» or «останавливается…» / «запускается…».
    private var meta: [String] {
        var parts: [String] = []
        if !worker.family.isEmpty { parts.append(worker.family) }
        if let since = worker.since { parts.append(String(localized: L.Admin.sessionSince(Self.clock(since)))) }
        switch worker.state {
        case .stopping: parts.append(String(localized: L.Admin.sessionStopping))
        case .starting: parts.append(String(localized: L.Admin.sessionStarting))
        default:
            if let hold = worker.holdUntil, hold > .now {
                parts.append(String(localized: L.Admin.sessionHold(Self.clock(hold))))
            }
        }
        return parts
    }
}

/// WA2: «Сессий одновременно» as a checkmark list «1 сессия … 4 сессии»; ✕ closes, ✓ saves with the step-up and stays
/// off until another value is ticked. Opaque.
struct WorkersLimitSheet: View {
    let current: Int
    let max: Int
    let save: (Int) async -> Bool
    @State private var picked: Int
    @State private var saving = false
    @Environment(\.dismiss) private var dismiss

    init(current: Int, max: Int, save: @escaping (Int) async -> Bool) {
        self.current = current
        self.max = max
        self.save = save
        _picked = State(initialValue: current)
    }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    ForEach(1...Swift.max(max, 1), id: \.self) { n in
                        Button { picked = n } label: {
                            HStack {
                                Text(L.Admin.sessionsCount(n)).foregroundStyle(Color.primary)
                                Spacer()
                                if picked == n {
                                    Image(systemName: "checkmark")
                                        .fontWeight(.semibold)
                                        .foregroundStyle(Color.accentColor)
                                        .accessibilityHidden(true)
                                }
                            }
                            .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(picked == n ? .isSelected : [])
                        .accessibilityIdentifier("workers.limit.\(n)")
                    }
                } footer: {
                    Text(L.Admin.sessionsSheetFooter(max)).noHyphenation()
                }
            }
            .disabled(saving)
            .navigationTitle(Text(L.Admin.sessionsLimitRow))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(role: .close) { dismiss() }
                        .accessibilityIdentifier("workers.limit.close")
                }
                SheetConfirmItem(enabled: picked != current, busy: saving, label: String(localized: L.Services.save),
                                 id: "workers.limit.save") {
                    Task {
                        saving = true
                        let done = await save(picked)
                        saving = false
                        if done { dismiss() }
                    }
                }
            }
        }
        .presentationDetents([.medium, .large])
        .presentationBackground(Color(.systemGroupedBackground))
        .interactiveDismissDisabled(saving)
    }
}
