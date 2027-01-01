import HubKit
import Observation
import SwiftUI

// A10: a deployer job, shown in a sheet (a module's action), inside A4's sheet and in place on A5.

/// A running deployer job, read every second until it ends (the web's `useJob`).
@Observable
@MainActor
final class JobModel {
    let id: String
    private(set) var job: Job?
    private(set) var error: (any Error)?

    /// Called once when the job ended, well or not, before its end is shown: what the job changed is read here, so that the
    /// outcome, the bar under it and the lists behind it come together.
    var onEnd: ((Job) async -> Void)?

    /// How long to wait between reads.
    private let interval: Duration

    init(id: String, initial: Job? = nil, interval: Duration = .seconds(1)) {
        self.id = id
        // One that ended before it was shown is read once more: its end goes the same way.
        job = initial.flatMap { $0.isDone ? nil : $0 }
        self.interval = interval
    }

    convenience init(_ job: Job, interval: Duration = .seconds(1)) {
        self.init(id: job.id, initial: job, interval: interval)
    }

    /// How the job ended; nil while it runs.
    var outcome: JobState? { job.flatMap { $0.isDone ? $0.state : nil } }

    /// Reads the job until it ends; stops on an error (the screen offers «Повторить») and when its task is cancelled.
    func run(on hub: ActiveHub) async {
        while outcome == nil, !Task.isCancelled {
            guard await read(on: hub) else { return }
            try? await Task.sleep(for: interval)
        }
    }

    /// Reads the job once; false when there is nothing to wait for: it ended, or the read failed. What is shown stays until
    /// the answer.
    @discardableResult
    func read(on hub: ActiveHub) async -> Bool {
        do {
            let fresh = try await hub.call { try await $0.job(id: id) }
            if fresh.isDone { await onEnd?(fresh) }
            error = nil
            if fresh.isDone {
                withAnimation(.calmChange) { job = fresh }
            } else if fresh != job {
                job = fresh
            }
            return !fresh.isDone
        } catch is CancellationError {
            return false
        } catch {
            self.error = error
            return false
        }
    }
}

/// The steps, the outcome and the build log of a job.
struct JobProgressView: View {
    @Environment(ActiveHub.self) private var hub
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let model: JobModel
    let kind: JobKind
    /// The module's name in quotes, for the success words.
    let moduleName: String
    /// The words of success when they differ from the kind's (an install says «установлен»).
    var doneText: LocalizedStringResource?
    @State private var logOpen: Bool?

    var body: some View {
        Gate(isWhole: model.job != nil || model.error != nil) { phase in
            List {
                switch phase {
                case .blank: EmptyView()
                case .bars: Section { BarRows(count: 4, tile: 24) }
                case .whole:
                    if let job = model.job {
                        content(job)
                    } else if let error = model.error {
                        Section { CompactError(error: error) { retry() } }
                    }
                }
            }
        }
        .task(id: model.id) { await model.run(on: hub) }
        .listSectionSpacing(.compact)
    }

    private func retry() {
        Task { await model.run(on: hub) }
    }

    @ViewBuilder private func content(_ job: Job) -> some View {
        if job.state == .succeeded {
            Section {
                VStack(spacing: 12) {
                    Image(systemName: "checkmark.circle.fill")
                        .font(.system(size: 56))
                        .foregroundStyle(.green)
                        .symbolEffect(.bounce, value: reduceMotion ? nil : job.state)
                        .accessibilityHidden(true)
                    Text(doneText ?? kind.done(moduleName))
                        .font(.title3.weight(.semibold))
                        .multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
            }
            .listRowBackground(Color.clear)
        }
        let rows = job.stepRows
        if rows.isEmpty {
            if job.state != .succeeded {
                Section {
                    Text(job.state == .queued ? L.Admin.jobQueued : L.Admin.jobWaiting).foregroundStyle(Color.secondary)
                }
            }
        } else {
            Section {
                ForEach(rows) { row in
                    StepRowView(row: row, failedJob: job.state == .failed)
                }
            }
        }
        if job.state == .failed {
            Section {
                let failed = rows.first { $0.look == .failed }
                Label {
                    Text(verbatim: failedWords(failed))
                } icon: {
                    Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange)
                }
            }
        }
        if !job.logTail.isEmpty {
            Section {
                DisclosureGroup(isExpanded: Binding(get: { logOpen ?? (job.state == .failed) }, set: { logOpen = $0 })) {
                    ScrollView {
                        Text(verbatim: job.logTail)
                            .font(.caption.monospaced())
                            .foregroundStyle(Color.secondary)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: 260)
                } label: {
                    Text(L.Admin.jobLog)
                }
            }
        }
    }

    private func failedWords(_ failed: StepRow?) -> String {
        guard let failed else { return String(localized: L.Admin.jobFailed) }
        let base = String(localized: L.Admin.jobFailedStep(humanStepName(failed.step.name)))
        guard let detail = failed.step.detail, !detail.isEmpty else { return base }
        return base + " " + detail
    }
}

private struct StepRowView: View {
    let row: StepRow
    let failedJob: Bool

    var body: some View {
        HStack(alignment: .center, spacing: 12) {
            glyph.frame(width: 24)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: humanStepName(row.step.name))
                    .foregroundStyle(row.look == .pending ? Color.secondary : Color.primary)
                if failedJob && row.look == .pending {
                    Text(L.Admin.jobNotRun).font(.footnote).foregroundStyle(Color.secondary.opacity(0.6))
                } else if let detail = row.step.detail, !detail.isEmpty, row.look != .pending {
                    Text(verbatim: detail).font(.footnote).foregroundStyle(Color.secondary)
                }
            }
            // The name keeps its line: the words beside it give way.
            .layoutPriority(1)
            if row.waitsInLine {
                Spacer(minLength: 8)
                Text(L.Admin.jobQueued).font(.footnote).foregroundStyle(Color.secondary)
                    .lineLimit(1).minimumScaleFactor(0.7)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityValue(Text(stateWords))
    }

    /// What the glyph says, for VoiceOver.
    private var stateWords: LocalizedStringResource {
        switch row.look {
        case .done: L.Admin.stepDone
        case .failed: L.Admin.stepFailed
        case .running: L.Admin.stepRunning
        case .pending: failedJob ? L.Admin.jobNotRun : L.Admin.stepPending
        }
    }

    @ViewBuilder private var glyph: some View {
        switch row.look {
        case .done: Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
        case .failed: Image(systemName: "xmark.circle.fill").foregroundStyle(.red)
        case .running: ProgressView()
        case .pending: Image(systemName: "circle").foregroundStyle(Color.secondary.opacity(0.6))
        }
    }
}

/// A job a module's action started, with the module as it was.
struct JobRun: Hashable {
    let job: Job
    let kind: JobKind
    let moduleID: String
    let moduleName: String
}

/// A10 as a sheet: the title names the kind, closing never stops the job, and «Готово» comes with its good end.
struct JobSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(AdminStore.self) private var store
    @Environment(AdminNav.self) private var nav
    @Environment(AppModel.self) private var app
    let run: JobRun
    @State private var model: JobModel

    init(run: JobRun) {
        self.run = run
        _model = State(initialValue: JobModel(run.job))
    }

    var body: some View {
        SheetFrame(title: Text(run.kind.title(quoted(run.moduleName))), cancel: false) {
            JobProgressView(model: model, kind: run.kind, moduleName: quoted(run.moduleName))
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button { dismiss() } label: { Image(systemName: "xmark") }
                            .accessibilityLabel(Text(L.close))
                    }
                }
                .pinnedBottomBar {
                    if model.outcome == .succeeded {
                        BottomBar {
                            PrimaryButton(title: L.Admin.done) { dismiss() }
                        }
                    }
                }
        }
        .onAppear {
            model.onEnd = { job in
                guard run.kind == .remove, job.state == .succeeded else { return await store.jobEnded(on: run.moduleID) }
                await nav.removed(run.moduleID)
                app.showToast(L.Admin.moduleRemoved(quoted(run.moduleName)), haptic: .warning)
            }
        }
    }
}
