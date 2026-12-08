import HubKit
import Observation
import SwiftUI

// A5: install or update a module. Where it comes from → the deployer's plan → deploy (step-up) → the job, step by step.

/// The flow of A5, away from the view so it can be tested.
@Observable
@MainActor
final class DeployModel {
    struct Source: Equatable {
        var repo: String
        var ref: String
    }

    enum Phase {
        /// An update asks the deployer which release is the latest.
        case waiting
        /// «Репозиторий» and «Ветка, тег или коммит».
        case source
        /// The deployer reads the repo; it can take minutes, so there is no timeout.
        case planning
        case plan(PlanResponse)
        case planFailed(any Error)
        case job
    }

    let start: DeployStart
    private(set) var phase: Phase = .waiting
    private(set) var source: Source?
    private(set) var planStartedAt = Date()
    private(set) var busy = false
    var error: (any Error)?

    // The source form.
    var repo = ""
    var ref = "main"
    /// The repo is judged when «Проверить» is pressed, never while it is typed.
    private(set) var repoJudged = false

    /// The secrets typed for the module's manifest names.
    var secrets: [String: String] = [:]

    // The job.
    private(set) var jobModel: JobModel?
    private(set) var jobModuleID = ""
    private(set) var jobModuleName = ""
    private(set) var jobEnd: JobState?

    private let hub: ActiveHub
    private let store: AdminStore
    private var planTask: Task<Void, Never>?

    init(start: DeployStart, hub: ActiveHub, store: AdminStore) {
        self.start = start
        self.hub = hub
        self.store = store
    }

    /// The module this page updates (nil for a new one, or one that is not installed).
    var current: AdminModule? { start.module.flatMap { store.module($0) } }

    /// The module the plan would replace.
    func target(of plan: PlanResponse) -> AdminModule? { store.module(plan.manifest.id) }

    var repoValid: Bool { RepoInput.normalize(repo) != nil }

    /// The repo field's error: only after «Проверить» judged it.
    var repoError: Bool { repoJudged && !repoValid }

    // MARK: Steps

    /// The first step: an update plans the latest release at once, or shows the form at `main` when the deployer
    /// cannot tell; a screenshot or a test may name the source.
    func begin() async {
        if let repo = start.repo {
            self.repo = repo
            ref = start.ref ?? "main"
            if let normalized = RepoInput.normalize(repo) { await plan(Source(repo: normalized, ref: ref)) } else { phase = .source }
            return
        }
        guard let id = start.module else {
            phase = .source
            return
        }
        if store.modules == nil { await store.refreshModules() }
        guard let module = store.module(id) else {
            phase = .source
            return
        }
        phase = .waiting
        await store.loadRelease(id)
        if let ref = updateRef(store.releases[id]) {
            await plan(Source(repo: module.repo, ref: ref))
        } else {
            repo = module.repo
            ref = "main"
            phase = .source
        }
    }

    /// «Проверить».
    func submitSource() async {
        guard !repo.trimmingCharacters(in: .whitespaces).isEmpty else { return }
        repoJudged = true
        guard let normalized = RepoInput.normalize(repo) else { return }
        let trimmed = ref.trimmingCharacters(in: .whitespaces)
        await plan(Source(repo: normalized, ref: trimmed.isEmpty ? "main" : trimmed))
    }

    /// Typing again clears the verdict on the repo.
    func repoEdited() { repoJudged = false }

    func editSource() {
        planTask?.cancel()
        if let source {
            repo = source.repo
            ref = source.ref
        }
        phase = .source
    }

    /// Reads the repo. Leaving the page (cancelling the task) stops waiting for the answer.
    func plan(_ source: Source) async {
        planTask?.cancel()
        self.source = source
        planStartedAt = Date()
        phase = .planning
        let task = Task { [hub] in
            do {
                let plan = try await hub.call { try await $0.plan(PlanRequest(repo: source.repo, ref: source.ref)) }
                if Task.isCancelled { return }
                if let installed = self.store.module(plan.manifest.id) { await self.store.loadRelease(installed.id) }
                self.secrets = [:]
                self.phase = .plan(plan)
            } catch is CancellationError {
            } catch {
                if !Task.isCancelled { self.phase = .planFailed(error) }
            }
        }
        planTask = task
        await task.value
    }

    func retryPlan() async {
        if let source { await plan(source) }
    }

    func cancel() {
        planTask?.cancel()
    }

    // MARK: The plan

    /// Whether the plan is the version that runs.
    func isInstalled(_ plan: PlanResponse) -> Bool {
        planIsInstalled(commit: plan.commit, module: target(of: plan))
    }

    /// A finding marked red, or a repo that is not allowed, blocks the install.
    func isBlocked(_ plan: PlanResponse) -> Bool {
        !plan.allowed || plan.problems.contains { $0.fatal }
    }

    /// The secrets the manifest names, when there is something to deploy.
    func secretNames(_ plan: PlanResponse) -> [String] { isInstalled(plan) ? [] : plan.manifest.secrets }

    /// «Установить» / «Обновить»: step-up, then the job.
    func deploy(_ plan: PlanResponse) async {
        guard let source, !busy else { return }
        busy = true
        error = nil
        defer { busy = false }
        let manifest = plan.manifest
        let name = quoted(manifest.name.isEmpty ? manifest.id : manifest.name)
        let exists = target(of: plan) != nil
        let values = secrets.filter { !$0.value.isEmpty }
        let request = DeployRequest(repo: source.repo, commit: plan.commit,
                                    tag: plan.tag.flatMap { $0.isEmpty ? nil : $0 },
                                    secrets: values.isEmpty ? nil : values)
        do {
            let job = try await hub.call(stepUp: exists ? L.Admin.stepUpdate(name) : L.Admin.stepInstall(name)) {
                try await $0.deploy(moduleID: manifest.id, request)
            }
            let model = JobModel(job)
            model.onEnd = { [weak self] ended in
                guard let self else { return }
                await self.store.jobEnded()
                await self.hub.refreshBadges()
                self.jobEnd = ended.state
            }
            jobModel = model
            jobModuleID = manifest.id
            jobModuleName = manifest.name.isEmpty ? manifest.id : manifest.name
            jobEnd = nil
            phase = .job
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }

    /// «Повторить» after a failed job: back to the plan, read again.
    func retryAfterFailure() async {
        jobModel = nil
        await retryPlan()
    }
}

// MARK: The view

struct DeployView: View {
    @Environment(ActiveHub.self) private var hub
    @Environment(AdminStore.self) private var store
    @Environment(AdminNav.self) private var nav
    let start: DeployStart
    @State private var model: DeployModel?

    var body: some View {
        Group {
            if let model {
                DeployContent(model: model)
            } else {
                Color.clear
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .navigationTitle(title)
        .task {
            guard model == nil else { return }
            let model = DeployModel(start: start, hub: hub, store: store)
            self.model = model
            await model.begin()
        }
        .onDisappear { model?.cancel() }
    }

    private var title: Text {
        if let current = model?.current ?? start.module.flatMap({ store.module($0) }) {
            return Text(L.Admin.deployUpdateTitle(quoted(current.name)))
        }
        return Text(L.Admin.deployTitle)
    }
}

private struct DeployContent: View {
    @Environment(AdminStore.self) private var store
    @Environment(AdminNav.self) private var nav
    @Bindable var model: DeployModel

    var body: some View {
        Group {
            switch model.phase {
            case .waiting: List { PlaceholderRows(count: 3) }
            case .source: SourceForm(model: model)
            case .planning: PlanningView(source: model.source, since: model.planStartedAt)
            case .planFailed(let error):
                ErrorStateView(error: error) { Task { await model.retryPlan() } }
                    .safeAreaInset(edge: .bottom) {
                        BottomBar {
                            Button { model.editSource() } label: { Text(L.Admin.deployEdit).frame(maxWidth: .infinity, minHeight: 30) }
                                .buttonStyle(.plain).foregroundStyle(Color.accentColor)
                        }
                    }
            case .plan(let plan):
                if plan.allowed { PlanView(model: model, plan: plan) } else { NotAllowedView(model: model) }
            case .job: JobStepView(model: model)
            }
        }
        .errorAlert($model.error)
    }
}

// MARK: Source

private struct SourceForm: View {
    @Bindable var model: DeployModel
    @FocusState private var focus: Bool

    var body: some View {
        List {
            Section {
                Text(L.Admin.deployIntro).font(.subheadline).foregroundStyle(Color.secondary)
            }
            .listRowBackground(Color.clear)
            Section {
                VStack(alignment: .leading, spacing: 6) {
                    Text(L.Admin.deployRepo).font(.footnote).foregroundStyle(Color.secondary)
                    TextField(text: $model.repo, prompt: Text(verbatim: "owner/repo")) { Text(L.Admin.deployRepo) }
                        .font(.body.monospaced())
                        .focused($focus)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(.URL)
                        .submitLabel(.next)
                        .onChange(of: model.repo) { model.repoEdited() }
                    if model.repoError { Text(L.Admin.deployRepoInvalid).font(.footnote).foregroundStyle(.red) }
                }
                VStack(alignment: .leading, spacing: 6) {
                    Text(L.Admin.deployRef).font(.footnote).foregroundStyle(Color.secondary)
                    TextField(text: $model.ref) { Text(L.Admin.deployRef) }
                        .font(.body.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.go)
                        .onSubmit { Task { await model.submitSource() } }
                }
            } footer: {
                Text(L.Admin.deployRefHint)
            }
        }
        .scrollDismissesKeyboard(.interactively)
        .safeAreaInset(edge: .bottom) {
            BottomBar {
                PrimaryButton(title: L.Admin.deployCheck) { Task { await model.submitSource() } }
                    .disabled(model.repo.trimmingCharacters(in: .whitespaces).isEmpty)
            }
        }
    }
}

// MARK: Planning

private struct PlanningView: View {
    let source: DeployModel.Source?
    let since: Date

    var body: some View {
        VStack(spacing: 16) {
            ProgressView().controlSize(.large)
            Text(L.Admin.deployPlanning).font(.headline).multilineTextAlignment(.center)
            if let source {
                Text(verbatim: "\(source.repo)@\(source.ref)").font(.footnote.monospaced()).foregroundStyle(Color.secondary)
            }
            TimelineView(.periodic(from: since, by: 1)) { context in
                let seconds = max(0, Int(context.date.timeIntervalSince(since)))
                Text(verbatim: Self.clock(seconds) + (seconds >= 10 ? " · " + String(localized: L.Admin.deployPlanningSlow) : ""))
                    .font(.footnote.monospacedDigit())
                    .foregroundStyle(Color.secondary)
                    .multilineTextAlignment(.center)
            }
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    static func clock(_ seconds: Int) -> String {
        "\(seconds / 60):" + String(format: "%02d", seconds % 60)
    }
}

private struct NotAllowedView: View {
    let model: DeployModel

    var body: some View {
        let pattern = (model.source?.repo ?? "") + "@" + (model.source?.ref ?? "")
        ContentUnavailableView {
            Label { Text(L.Admin.deployNotAllowedTitle) } icon: { Image(systemName: "shield.slash").foregroundStyle(.orange) }
        } description: {
            richText(String(localized: L.Admin.deployNotAllowedText(pattern)), base: .subheadline)
        } actions: {
            Button { model.editSource() } label: { Text(L.Admin.deployEdit) }.buttonStyle(.glass)
        }
    }
}

// MARK: The plan

private struct PlanView: View {
    @Environment(AdminStore.self) private var store
    @Bindable var model: DeployModel
    let plan: PlanResponse

    var body: some View {
        let manifest = plan.manifest
        let target = model.target(of: plan)
        let installed = model.isInstalled(plan)
        let blocked = model.isBlocked(plan)
        let names = model.secretNames(plan)
        let language = Locale.current.language.languageCode?.identifier ?? "en"
        List {
            Section { header(target: target, installed: installed) }
                .listRowBackground(Color.clear)
                .listRowSeparator(.hidden)
            if !plan.problems.isEmpty {
                Section { ForEach(Array(plan.problems.enumerated()), id: \.offset) { _, problem in problemRow(problem) } } header: {
                    Text(L.Admin.deployProblems)
                }
            }
            Section {
                LabeledContent { Text(verbatim: shortCommit(plan.commit)).font(.body.monospaced()) } label: { Text(L.Admin.deployCommit) }
                let reads = manifest.tools.filter { $0.access != "write" }.count
                let writes = manifest.tools.count - reads
                fact(L.Admin.deployTools, subtitle: String(localized: L.Admin.deployToolsSplit(reads, writes)), value: "\(manifest.tools.count)")
                fact(L.Admin.deployStorage, value: storage(manifest))
                fact(L.Admin.deployProcesses, value: list(manifest.processes.keys.sorted()))
                fact(L.Admin.deployEgress, value: list(manifest.egress))
                fact(L.Admin.deploySetup, value: list(manifest.setup.map { $0.label.text(language).isEmpty ? $0.key : $0.label.text(language) }))
            } header: {
                Text(L.Admin.deployInside)
            }
            if !names.isEmpty {
                Section {
                    ForEach(names, id: \.self) { name in
                        VStack(alignment: .leading, spacing: 6) {
                            Text(verbatim: name).font(.footnote.monospaced()).foregroundStyle(Color.secondary)
                            SecureField(text: Binding(get: { model.secrets[name] ?? "" }, set: { model.secrets[name] = $0 })) {
                                Text(verbatim: name)
                            }
                            .font(.body.monospaced())
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .textContentType(.newPassword)
                        }
                    }
                } header: {
                    Text(L.Admin.deploySecrets)
                } footer: {
                    Text(target != nil ? L.Admin.deploySecretsUpdate : L.Admin.deploySecretsNew)
                }
            }
            if let updating = model.start.module, manifest.id != updating, model.current != nil {
                Section { Text(L.Admin.deployOtherID(manifest.id)).font(.footnote).foregroundStyle(.orange) }
            }
        }
        .scrollDismissesKeyboard(.interactively)
        .debugOpen("install") { Task { await model.deploy(plan) } }
        .safeAreaInset(edge: .bottom) {
            BottomBar {
                if !installed {
                    PrimaryButton(title: target != nil ? L.Admin.deployUpdateButton(quoted(manifest.name.isEmpty ? manifest.id : manifest.name))
                                  : L.Admin.deployInstallButton(quoted(manifest.name.isEmpty ? manifest.id : manifest.name)),
                                  busy: model.busy) { Task { await model.deploy(plan) } }
                        .disabled(blocked)
                    if blocked { Text(L.Admin.deployBlocked).font(.footnote).foregroundStyle(Color.secondary) }
                }
                if installed {
                    Button { model.editSource() } label: { Text(L.Admin.deployEdit).frame(maxWidth: .infinity, minHeight: 30) }
                        .buttonStyle(.glass)
                        .controlSize(.large)
                } else {
                    Button { model.editSource() } label: { Text(L.Admin.deployEdit).frame(maxWidth: .infinity, minHeight: 30) }
                        .buttonStyle(.plain)
                        .foregroundStyle(Color.accentColor)
                }
            }
        }
    }

    @ViewBuilder private func header(target: AdminModule?, installed: Bool) -> some View {
        let manifest = plan.manifest
        VStack(spacing: 6) {
            ModuleTileView(id: manifest.id, size: .header)
            Text(verbatim: manifest.name.isEmpty ? manifest.id : manifest.name).font(.title2.bold())
            Text(verbatim: "\(manifest.id) · v\(manifest.version)").font(.footnote.monospaced()).foregroundStyle(Color.secondary)
            if !manifest.description.isEmpty {
                Text(verbatim: manifest.description).font(.subheadline).foregroundStyle(Color.secondary).multilineTextAlignment(.center)
            }
            if let target, !plan.commit.isEmpty {
                let from = [store.releases[target.id]?.installed.tag, target.tag].compactMap { $0 }.first { !$0.isEmpty }
                    ?? abbrevCommit(target.commit)
                let to = plan.tag.flatMap { $0.isEmpty ? nil : $0 } ?? abbrevCommit(plan.commit)
                if installed {
                    VStack(spacing: 2) {
                        Label { Text(L.Admin.deployInstalled).font(.headline) } icon: {
                            Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
                        }
                        Text(verbatim: from == abbrevCommit(plan.commit) ? from : "\(from) · \(abbrevCommit(plan.commit))")
                            .font(.footnote.monospaced()).foregroundStyle(Color.secondary)
                    }
                    .padding(.top, 6)
                } else {
                    VStack(spacing: 2) {
                        Text(verbatim: "\(from) → \(to)").font(.headline)
                        if from != abbrevCommit(target.commit) || to != abbrevCommit(plan.commit) {
                            Text(verbatim: "\(abbrevCommit(target.commit)) → \(abbrevCommit(plan.commit))")
                                .font(.footnote.monospaced()).foregroundStyle(Color.secondary)
                        }
                    }
                    .padding(.top, 6)
                }
            }
        }
        .frame(maxWidth: .infinity)
        .accessibilityElement(children: .combine)
    }

    private func problemRow(_ problem: Problem) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Image(systemName: problem.fatal ? "xmark.circle.fill" : "exclamationmark.triangle.fill")
                .foregroundStyle(problem.fatal ? Color.red : Color.orange)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: problem.message)
                Text(verbatim: problem.code).font(.caption.monospaced()).foregroundStyle(Color.secondary)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func fact(_ title: LocalizedStringResource, subtitle: String? = nil, value: String) -> some View {
        LabeledContent {
            Text(verbatim: value).multilineTextAlignment(.trailing)
        } label: {
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                if let subtitle { Text(verbatim: subtitle).font(.footnote).foregroundStyle(Color.secondary) }
            }
        }
    }

    private func storage(_ manifest: Manifest) -> String {
        var parts: [String] = []
        if manifest.storage.volume { parts.append(String(localized: L.Admin.deployStorageVolume)) }
        if let db = manifest.storage.database, !db.isEmpty { parts.append(String(localized: L.Admin.deployStorageDB(db))) }
        return parts.isEmpty ? String(localized: L.Admin.deployNone) : parts.joined(separator: " · ")
    }

    private func list(_ items: [String]) -> String {
        items.isEmpty ? String(localized: L.Admin.deployNone) : items.joined(separator: ", ")
    }
}

// MARK: The job

private struct JobStepView: View {
    @Environment(AdminNav.self) private var nav
    let model: DeployModel

    var body: some View {
        if let jobModel = model.jobModel {
            let name = quoted(model.jobModuleName)
            let updating = model.start.module != nil && model.current != nil
            JobProgressView(model: jobModel, kind: .deploy, moduleName: name,
                            doneText: updating ? L.Admin.deployJobUpdated(name) : L.Admin.deployJobInstalled(name))
                .safeAreaInset(edge: .top, spacing: 0) {
                    if model.jobEnd != .succeeded {
                        Text(updating ? L.Admin.deployJobUpdating(name) : L.Admin.deployJobInstalling(name))
                            .font(.subheadline).foregroundStyle(Color.secondary)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal, 20).padding(.vertical, 8)
                    }
                }
                .safeAreaInset(edge: .bottom) {
                    if let end = model.jobEnd {
                        BottomBar {
                            if end == .succeeded {
                                PrimaryButton(title: L.Admin.deployJobOpen) { nav.replaceTop(with: .module(model.jobModuleID)) }
                                Text(L.Admin.deployJobNext).font(.footnote).foregroundStyle(Color.secondary)
                            } else {
                                PrimaryButton(title: L.retry) { Task { await model.retryAfterFailure() } }
                                Button { nav.popToRoot() } label: { Text(L.close).frame(maxWidth: .infinity, minHeight: 30) }
                                    .buttonStyle(.plain).foregroundStyle(Color.accentColor)
                            }
                        }
                    }
                }
        }
    }
}
