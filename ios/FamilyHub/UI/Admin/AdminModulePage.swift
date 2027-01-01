import HubKit
import SwiftUI

// A6: one module for the superadmin, with A7 (who can use it), A8 (secrets) and A9 (remove it). Its web pages (the
// repository, "What's new") open in Safari through `SystemURLOpener`, never in an in-app browser.

struct ModuleView: View {
    @Environment(AdminStore.self) private var store
    @Environment(AdminNav.self) private var nav
    let id: String
    @State private var workers: WorkersModel

    @State private var confirming: Confirming?
    @State private var error: (any Error)?
    @State private var checking = false
    /// The container rows keep what they showed once.
    @State private var keeper = RowKeeper()

    /// The action a question asks about, with its own copy of the module.
    private struct Confirming {
        let action: AdminStore.Action
        let module: AdminModule
    }

    init(id: String, hub: ActiveHub, app: AppModel?) {
        self.id = id
        _workers = State(initialValue: WorkersModel(moduleID: id, hub: hub, app: app))
    }

    var body: some View {
        WholeScreen(screen: .adminModule(id), live: LiveRead(screen: .moduleNow(id), every: .seconds(10))) { phase in
            ScrollViewReader { proxy in
                List {
                    switch phase {
                    case .blank: EmptyView()
                    case .bars: bars
                    case .whole: if let module = store.module(id) { rows(module) } else { notFound }
                    }
                }
                .debugOpen("workers-scroll") { proxy.scrollTo("workers", anchor: .top) }
                .debugOpen("workers-limit") {
                    if let state = workers.workers { nav.sheet = .sessionLimit(id, state) }
                }
                .debugOpen("workers-stop") {
                    Task { @MainActor in
                        guard let first = workers.workers?.workers.first else { return }
                        proxy.scrollTo("workers", anchor: .top)
                        try? await Task.sleep(for: .milliseconds(700))
                        workers.asking = first.id
                    }
                }
            }
        }
        .navigationTitle(Text(verbatim: store.module(id)?.name ?? ""))
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog(confirming.map { Text(confirmTitle($0.action, quoted($0.module.shownName))) } ?? Text(verbatim: ""),
                            isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }),
                            titleVisibility: .visible, presenting: confirming) { asked in
            Button(role: asked.action == .start ? nil : .destructive) {
                Task { await nav.run(asked.action, asked.module) }
            } label: {
                Text(actionWords(asked.action))
            }
        } message: { asked in
            Text(confirmText(asked.action))
        }
        .errorAlert($error)
        .errorAlert($workers.error)
        // Asked again when another version runs; the row only changes its words.
        .task(id: store.module(id)?.commit) { await store.loadRelease(id) }
        .debugOpen("secrets") { nav.sheet = store.module(id).map { .secrets($0) } }
        .debugOpen("visibility") { nav.sheet = store.module(id).map { .visibility($0) } }
        .debugOpen("remove") { nav.sheet = store.module(id).map { .remove($0) } }
        .debugOpen("stop") { confirm(.stop) }
        .debugOpen("job") { if let m = store.module(id) { Task { await nav.run(.stop, m) } } }
    }

    private func confirm(_ action: AdminStore.Action) {
        guard nav.starting == nil else { return }
        confirming = store.module(id).map { Confirming(action: action, module: $0) }
    }

    private var notFound: some View {
        ContentUnavailableView {
            Label { Text(L.Admin.moduleNotFound) } icon: { Image(systemName: "questionmark.square.dashed") }
        } actions: {
            Button { nav.popToRoot() } label: { Text(L.tabAdmin) }.buttonStyle(.glass)
        }
        .frame(maxWidth: .infinity)
        .listRowBackground(Color.clear)
    }

    /// The page's shape: the tile with its name, the source, who uses it, and the actions.
    @ViewBuilder private var bars: some View {
        Section {
            VStack(spacing: 10) {
                RoundedRectangle(cornerRadius: TileSize.header.radius, style: .continuous).fill(Color(.systemFill))
                    .frame(width: TileSize.header.side, height: TileSize.header.side)
                SkeletonBar(width: 140, height: 16)
                SkeletonBar(width: 84, height: 22)
                SkeletonBar(width: 190, height: 10)
            }
            .frame(maxWidth: .infinity)
        }
        .listRowBackground(Color.clear)
        .listRowSeparator(.hidden)
        Section { BarRows(count: 1, tile: nil, lines: 2); BarRows(count: 2, tile: nil, ends: true, seed: 1) } header: { BarHeader() }
        Section { BarRows(count: 2, ends: true, seed: 2) } header: { BarHeader(seed: 1) }
        Section { BarRows(count: 4, seed: 3) } header: { BarHeader(seed: 2) }
    }

    @ViewBuilder private func rows(_ module: AdminModule) -> some View {
        let alerts = store.alerts(of: module.id)
        Section { header(module) }
            .listRowBackground(Color.clear)
            .listRowSeparator(.hidden)
        if module.state == .failed { Section { failedCard(module, name: quoted(module.shownName)) } }
        if !alerts.isEmpty { alertsSection(alerts) }
        sourceSection(module)
        accessSection(module)
        WorkersSection(model: workers)
        if store.resources != nil { ModuleResourcesSection(moduleID: module.id, keeper: keeper) }
        manageSection(module)
        Section {
            Button(role: .destructive) { if nav.starting == nil { nav.sheet = .remove(module) } } label: {
                AdaptiveHStack(spacing: 12) {
                    IconTile(symbol: "trash.fill", color: .red).spins(nav.starts(.remove, on: id))
                    Text(L.Admin.moduleRemove(module.shownName))
                }
            }
        } footer: {
            Text(L.Admin.moduleRemoveFooter)
        }
    }

    // MARK: Parts

    private func header(_ module: AdminModule) -> some View {
        VStack(spacing: 8) {
            ModuleTileView(id: module.id, size: .header)
            Text(verbatim: module.shownName).font(.title2.bold()).nameText()
            AdminStatusCapsule(words: module.state.words, color: module.state.tone, textColor: module.state.toneText)
            Text(verbatim: String(localized: L.Admin.moduleVersion(module.version)) + " · "
                 + String(localized: L.Admin.moduleSince(AppFormat.day(module.deployedAt))))
                .font(.footnote).foregroundStyle(Color.secondary)
        }
        .frame(maxWidth: .infinity)
        .accessibilityElement(children: .combine)
    }

    private func failedCard(_ module: AdminModule, name: String) -> some View {
        HStack(alignment: .top, spacing: 12) {
            Image(systemName: "exclamationmark.triangle.fill").font(.title2).foregroundStyle(.red).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 6) {
                Text(L.Admin.moduleFailedTitle(name)).font(.headline)
                Text(L.Admin.moduleFailedText).font(.subheadline).foregroundStyle(Color.secondary)
                Button { confirm(.start) } label: { Text(L.Admin.moduleStart).spins(nav.starts(.start, on: id)) }
                    .buttonStyle(.glass).tint(.accentColor).controlSize(.small).padding(.top, 4)
            }
        }
        .accessibilityElement(children: .contain)
    }

    private func alertsSection(_ alerts: ModuleAlerts) -> some View {
        Section {
            if let whole = alerts.whole {
                alertRow(title: Text(L.Admin.moduleAlertsDown), since: whole.since)
            }
            ForEach(alerts.accounts, id: \.account) { alert in
                alertRow(title: Text(verbatim: alert.account ?? "").font(.body.monospaced()), since: alert.since)
            }
        } header: {
            Text(L.Admin.moduleAlertsHeader)
        } footer: {
            Text(L.Admin.alertsFooter)
        }
    }

    private func alertRow(title: Text, since: Date) -> some View {
        AdaptiveHStack(spacing: 12) {
            IconTile(symbol: "exclamationmark.triangle.fill", color: .red)
            VStack(alignment: .leading, spacing: 2) {
                title
                Text(L.Admin.alertsSince(AppFormat.dateTime(since))).font(.subheadline).foregroundStyle(Color.secondary)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func sourceSection(_ module: AdminModule) -> some View {
        Section {
            if let url = RepoInput.githubURL(module.repo) {
                Button { Task { await SystemURLOpener().open(url) } } label: {
                    LabeledContent {
                        Image(systemName: "arrow.up.right").font(.footnote).foregroundStyle(Color.secondary)
                    } label: {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(L.Admin.moduleRepo).foregroundStyle(Color.primary)
                            Text(verbatim: module.repo).font(.subheadline.monospaced()).foregroundStyle(Color.accentColor)
                        }
                    }
                }
            } else {
                LabeledContent {
                    Text(verbatim: module.repo).font(.subheadline.monospaced())
                } label: { Text(L.Admin.moduleRepo) }
            }
            if !module.path.isEmpty {
                LabeledContent { Text(verbatim: module.path).font(.body.monospaced()) } label: { Text(L.Admin.modulePath) }
            }
            LabeledContent { Text(verbatim: shortCommit(module.commit)).font(.body.monospaced()) } label: { Text(L.Admin.moduleCommit) }
            LabeledContent { Text(verbatim: AppFormat.relativeLong(module.deployedAt)) } label: { Text(L.Admin.moduleDeployed) }
        } header: {
            Text(L.Admin.moduleSource)
        }
    }

    private func accessSection(_ module: AdminModule) -> some View {
        Section {
            Button { nav.sheet = .visibility(module) } label: {
                AdaptiveHStack(spacing: 12) {
                    IconTile(symbol: "eye.fill", color: Color(tile: .indigo))
                    Text(L.Admin.moduleVisibility).foregroundStyle(Color.primary)
                    Spacer()
                    Text(module.visibility.all ? L.Admin.moduleVisibilityAll : L.Admin.moduleVisibilitySome(module.visibility.accounts.count))
                        .foregroundStyle(Color.secondary)
                    Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(Color.secondary.opacity(0.6))
                }
            }
            LabeledContent { Text(verbatim: module.enabledIn.formatted()).monospacedDigit() } label: {
                HStack(spacing: 12) {
                    Color.clear.frame(width: 30, height: 1)
                    Text(L.Admin.moduleEnabledInRow)
                }
            }
        } header: {
            Text(L.Admin.moduleAccess)
        }
    }

    private func manageSection(_ module: AdminModule) -> some View {
        Section {
            updateRows(module)
            Button { nav.sheet = .secrets(module) } label: {
                AdaptiveHStack(spacing: 12) {
                    IconTile(symbol: "key.fill", color: Color(tile: .orange))
                    Text(L.Admin.moduleSecrets).foregroundStyle(Color.primary)
                    Spacer()
                    Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(Color.secondary.opacity(0.6))
                }
            }
            if module.state.isRunning {
                Button { confirm(.stop) } label: {
                    HStack(spacing: 12) {
                        IconTile(symbol: "stop.fill", color: Color(tile: .gray)).spins(nav.starts(.stop, on: id))
                        Text(L.Admin.moduleStop).foregroundStyle(Color.primary)
                    }
                }
            } else {
                Button { confirm(.start) } label: {
                    HStack(spacing: 12) {
                        IconTile(symbol: "play.fill", color: Color(tile: .green)).spins(nav.starts(.start, on: id))
                        Text(L.Admin.moduleStart).foregroundStyle(Color.primary)
                    }
                }
            }
            Button { confirm(.rollback) } label: {
                AdaptiveHStack(spacing: 12) {
                    IconTile(symbol: "arrow.counterclockwise", color: Color(tile: .purple)).spins(nav.starts(.rollback, on: id))
                    Text(L.Admin.moduleRollback).foregroundStyle(Color.primary)
                }
            }
        } header: {
            Text(L.Admin.moduleManage)
        }
    }

    /// The update row: «Обновить: v1.0.0 → v1.1.0», or that the latest version runs with «Проверить снова», or the plain
    /// «Обновить» while the deployer is asked and when it cannot tell. A module that runs a release has "What's new"
    /// under it from the first frame: the link works once the release's page is known.
    @ViewBuilder private func updateRows(_ module: AdminModule) -> some View {
        let release = store.release(module.id)
        switch UpdateLook(release) {
        case .update(let from, let to):
            updateLink(module, L.Admin.moduleUpdateTo(from, to))
        case .latest(let tag, let commit):
            AdaptiveHStack(spacing: 12) {
                IconTile(symbol: "checkmark.circle.fill", color: Color(tile: .green))
                Text(tag.map { L.Admin.moduleUpdateLatest($0) } ?? L.Admin.moduleUpdateLatestCommit(commit))
                Spacer(minLength: 8)
                Button { Task { await checkAgain(module) } } label: {
                    Text(L.Admin.moduleUpdateCheck).opacity(checking ? 0 : 1)
                        .overlay { if checking { ProgressView() } }
                }
                .buttonStyle(.borderless)
                .font(.subheadline)
                .disabled(checking)
            }
        case .plain:
            updateLink(module, L.Admin.moduleUpdate, asking: store.isAskingRelease(module.id))
        }
        if module.tag?.isEmpty == false {
            let url = release?.latest?.url.flatMap(webURL)
            Button { if let url { Task { await SystemURLOpener().open(url) } } } label: {
                HStack(spacing: 12) {
                    Color.clear.frame(width: 30, height: 1)
                    Text(L.Admin.moduleUpdateNews)
                    Image(systemName: "arrow.up.right").font(.footnote)
                }
            }
            .disabled(url == nil)
        }
    }

    private func updateLink(_ module: AdminModule, _ title: LocalizedStringResource, asking: Bool = false) -> some View {
        ScreenLink(AdminRoute.deploy(DeployStart(module: module.id)), screen: nil) {
            AdaptiveHStack(spacing: 12) {
                IconTile(symbol: "arrow.up.circle.fill", color: Color(tile: .blue))
                Text(title)
                if asking {
                    Spacer()
                    ProgressView()
                }
            }
        }
    }

    // MARK: Words

    private func confirmTitle(_ action: AdminStore.Action, _ name: String) -> LocalizedStringResource {
        switch action {
        case .start: L.Admin.moduleStartConfirm(name)
        case .stop: L.Admin.moduleStopConfirm(name)
        case .rollback: L.Admin.moduleRollbackConfirm(name)
        }
    }

    private func confirmText(_ action: AdminStore.Action) -> LocalizedStringResource {
        switch action {
        case .start: L.Admin.moduleStartText
        case .stop: L.Admin.moduleStopText
        case .rollback: L.Admin.moduleRollbackText
        }
    }

    private func actionWords(_ action: AdminStore.Action) -> LocalizedStringResource {
        switch action {
        case .start: L.Admin.moduleStart
        case .stop: L.Admin.moduleStop
        case .rollback: L.Admin.moduleRollback
        }
    }

    // MARK: Actions

    private func checkAgain(_ module: AdminModule) async {
        checking = true
        defer { checking = false }
        do {
            try await store.checkRelease(module.id)
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}

// MARK: A9

struct RemoveSheet: View {
    @Environment(\.dismiss) private var dismiss
    let module: AdminModule
    let onRemove: (Bool) -> Void
    /// Nothing is picked until the superadmin picks it: the deployer needs an explicit choice.
    @State private var wipe: Bool?

    var body: some View {
        SheetFrame(title: Text(L.Admin.moduleRemove(module.shownName))) {
            List {
                Section {
                    Text(L.Admin.moduleRemoveText(quoted(module.shownName))).font(.subheadline)
                }
                .listRowBackground(Color.clear)
                Section {
                    choice(false, L.Admin.moduleRemoveKeep, L.Admin.moduleRemoveKeepText)
                    choice(true, L.Admin.moduleRemoveWipe, L.Admin.moduleRemoveWipeText)
                } header: {
                    Text(L.Admin.moduleRemoveData)
                }
            }
            .pinnedBottomBar {
                BottomBar {
                    DestructiveFilledButton(title: wipe == true ? L.Admin.moduleRemoveButtonWipe : L.Admin.moduleRemoveButton,
                                            disabled: wipe == nil) {
                        guard let wipe else { return }
                        dismiss()
                        onRemove(wipe)
                    }
                }
            }
        }
    }

    private func choice(_ value: Bool, _ title: LocalizedStringResource, _ text: LocalizedStringResource) -> some View {
        Button { wipe = value } label: {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                Image(systemName: wipe == value ? "checkmark.circle.fill" : "circle")
                    .foregroundStyle(wipe == value ? Color.accentColor : Color.secondary)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).foregroundStyle(Color.primary)
                    Text(text).font(.footnote).foregroundStyle(Color.secondary)
                }
                Spacer(minLength: 0)
            }
        }
        .accessibilityAddTraits(wipe == value ? .isSelected : [])
    }
}

// MARK: A7

struct VisibilitySheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(AdminStore.self) private var store
    @Environment(AppModel.self) private var app
    let module: AdminModule
    @State private var all: Bool
    @State private var chosen: Set<String>
    @State private var busy = false
    @State private var error: (any Error)?

    init(module: AdminModule) {
        self.module = module
        _all = State(initialValue: module.visibility.all)
        _chosen = State(initialValue: Set(module.visibility.accounts))
    }

    var body: some View {
        SheetFrame(title: Text(L.Admin.moduleVisibility)) {
            List {
                Section {
                    Toggle(isOn: $all.animation()) { Text(L.Admin.moduleVisibilityAll) }
                } footer: {
                    Text(L.Admin.moduleVisibilityFooter)
                }
                if !all {
                    Section {
                        if let accounts = store.accounts {
                            ForEach(accounts) { account in
                                Button { toggle(account.id) } label: {
                                    HStack {
                                        Text(verbatim: account.name).foregroundStyle(Color.primary)
                                        Spacer()
                                        if chosen.contains(account.id) { Image(systemName: "checkmark").foregroundStyle(Color.accentColor) }
                                    }
                                }
                                .accessibilityAddTraits(chosen.contains(account.id) ? .isSelected : [])
                            }
                        } else if let error = store.hub.data.failure(.adminAccounts) {
                            CompactError(error: error) { Task { await store.refresh() } }
                        }
                    } header: {
                        Text(L.Admin.moduleVisibilityFamilies)
                    }
                }
            }
            .pinnedBottomBar {
                BottomBar { PrimaryButton(title: L.Admin.save, busy: busy) { Task { await save() } } }
            }
        }
        .errorAlert($error)
    }

    private func toggle(_ id: String) {
        if chosen.contains(id) { chosen.remove(id) } else { chosen.insert(id) }
    }

    private func save() async {
        busy = true
        defer { busy = false }
        do {
            let accounts = all ? [] : (store.accounts ?? []).map(\.id).filter { chosen.contains($0) }
            try await store.setVisibility(module, Visibility(all: all, accounts: accounts))
            app.showToast(L.Admin.saved)
            dismiss()
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}

// MARK: A8

/// Secret names as the web checks them: capital letters, digits and `_`, never the hub's own two.
enum SecretName {
    static func isValid(_ name: String) -> Bool {
        name.wholeMatch(of: /[A-Z][A-Z0-9_]{0,63}/) != nil && name != "HUB_KEK" && name != "HUB_DB_URL"
    }
}

struct SecretsSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(AdminStore.self) private var store
    @Environment(AppModel.self) private var app
    let module: AdminModule
    @State private var values: [String: String] = [:]
    @State private var extra: [Extra] = [Extra()]
    @State private var formError: LocalizedStringResource?
    @State private var busy = false
    @State private var error: (any Error)?

    struct Extra: Identifiable {
        let id = UUID()
        var name = ""
        var value = ""
    }

    private var free: Bool { module.secrets.isEmpty }

    var body: some View {
        SheetFrame(title: Text(L.Admin.secretsTitle)) {
            List {
                Section {
                    Text(L.Admin.secretsText(quoted(module.shownName))).font(.subheadline)
                }
                .listRowBackground(Color.clear)
                if !free {
                    Section {
                        ForEach(module.secrets, id: \.self) { name in
                            field(name, binding: Binding(get: { values[name] ?? "" }, set: { values[name] = $0 }))
                        }
                    }
                } else {
                    Section {
                        Text(L.Admin.secretsNone).font(.footnote).foregroundStyle(Color.secondary)
                        ForEach($extra) { $row in
                            VStack(alignment: .leading, spacing: 8) {
                                TextField(text: $row.name, prompt: Text(verbatim: "API_TOKEN")) { Text(L.Admin.secretsName) }
                                    .font(.body.monospaced())
                                    .textInputAutocapitalization(.characters)
                                    .autocorrectionDisabled()
                                    .onChange(of: row.name) { _, new in row.name = new.uppercased() }
                                SecureField(text: $row.value) { Text(L.Admin.secretsValue) }
                                    .font(.body.monospaced())
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                    .textContentType(.newPassword)
                            }
                        }
                        Button { extra.append(Extra()) } label: {
                            Label { Text(L.Admin.secretsAdd) } icon: { Image(systemName: "plus") }
                        }
                    }
                }
                if let formError {
                    Section { Text(formError).font(.footnote).foregroundStyle(Color.dangerText) }
                }
            }
            .scrollDismissesKeyboard(.interactively)
            .pinnedBottomBar {
                BottomBar { PrimaryButton(title: L.Admin.save, busy: busy) { Task { await save() } } }
            }
        }
        .errorAlert($error)
    }

    private func field(_ name: String, binding: Binding<String>) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(verbatim: name).font(.footnote.monospaced()).foregroundStyle(Color.secondary)
            SecureField(text: binding, prompt: Text(L.Admin.secretsKeep)) { Text(verbatim: name) }
                .font(.body.monospaced())
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .textContentType(.newPassword)
        }
    }

    private func save() async {
        formError = nil
        var all = values.filter { !$0.value.isEmpty }
        if free {
            for row in extra where !(row.name.isEmpty && row.value.isEmpty) {
                guard SecretName.isValid(row.name) else {
                    formError = L.Admin.secretsNameInvalid
                    return
                }
                if !row.value.isEmpty { all[row.name] = row.value }
            }
        }
        if all.isEmpty {
            dismiss()
            return
        }
        busy = true
        defer { busy = false }
        do {
            try await store.saveSecrets(module, values: all)
            app.showToast(L.Admin.secretsSaved)
            dismiss()
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}
