import HubKit
import Observation
import SwiftUI

// A11 (alerts and Telegram) and A12 (the allowlist). A13, the hub log, is the Family tab's `AuditView(scope: .hub)`.

// MARK: A11

struct AlertsView: View {
    @Environment(AdminStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var editing = false
    @State private var sending = false
    @State private var error: (any Error)?

    private var ready: Bool { store.telegram.map { $0.tokenSet && !$0.chatID.isEmpty } ?? false }

    var body: some View {
        List {
            telegramSection
            watchedSection
            activeSection
        }
        .navigationTitle(Text(L.Admin.alertsTitle))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable {
            await store.refreshAlerts()
            await store.refreshTelegram()
            await store.refreshModules()
        }
        .task {
            await store.refreshTelegram()
            await store.refreshAlerts()
        }
        .task {
            // The hub checks the modules every minute, so this page asks again as often.
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                await store.refreshAlerts()
            }
        }
        .sheet(isPresented: $editing) { TelegramSheet() }
        .errorAlert($error)
        .debugOpen("telegram") { editing = true }
    }

    private var telegramSection: some View {
        Section {
            Button { editing = true } label: {
                AdaptiveHStack(spacing: 12) {
                    IconTile(symbol: "paperplane.fill", color: Color(tile: .blue))
                    Text(L.Admin.telegramTitle).foregroundStyle(Color.primary)
                    Spacer()
                    if ready, let chat = store.telegram?.chatID {
                        Text(verbatim: chat).font(.body.monospaced()).foregroundStyle(Color.secondary)
                    } else {
                        Text(L.Admin.alertsTelegramOff).foregroundStyle(Color.secondary)
                    }
                    Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(Color.secondary.opacity(0.6))
                }
            }
            Button { Task { await sendTest() } } label: {
                HStack(spacing: 12) {
                    Color.clear.frame(width: 30, height: 1)
                    Text(L.Admin.alertsTelegramTest)
                    if sending { Spacer(); ProgressView() }
                }
            }
            .disabled(!ready || sending)
        } header: {
            Text(L.Admin.telegramTitle)
        } footer: {
            Text(L.Admin.alertsTelegramFooter)
        }
    }

    private var watchedSection: some View {
        Section {
            if let telegram = store.telegram, let modules = store.modules {
                let missing = telegram.watched.filter { id in !modules.contains { $0.id == id } }
                if modules.isEmpty && missing.isEmpty {
                    Text(L.Admin.modulesEmptyTitle).foregroundStyle(Color.secondary)
                }
                ForEach(modules) { module in
                    watchRow(id: module.id, name: module.shownName, missing: false, watched: telegram.watched)
                }
                ForEach(missing, id: \.self) { id in
                    watchRow(id: id, name: id, missing: true, watched: telegram.watched)
                }
            } else if let error = store.telegramError ?? store.modulesError, store.telegram == nil || store.modules == nil {
                CompactError(error: error) {
                    Task {
                        await store.refreshTelegram()
                        await store.refreshModules()
                    }
                }
            } else {
                PlaceholderRows()
            }
        } header: {
            Text(L.Admin.alertsWatched)
        } footer: {
            Text(L.Admin.alertsWatchedFooter)
        }
    }

    private func watchRow(id: String, name: String, missing: Bool, watched: [String]) -> some View {
        Toggle(isOn: Binding(get: { watched.contains(id) }, set: { on in Task { await watch(id, on: on) } })) {
            AdaptiveHStack(spacing: 12) {
                ModuleTileView(id: id, size: .row)
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: name)
                    if missing { Text(L.Admin.alertsWatchedMissing).font(.footnote).foregroundStyle(Color.secondary) }
                }
            }
        }
    }

    private var activeSection: some View {
        Section {
            if let all = store.alerts {
                // A kind of a newer hub is not drawn.
                let alerts = all.filter { $0.kind == .module || $0.kind.isResource }
                if alerts.isEmpty {
                    ContentUnavailableView {
                        Label { Text(L.Admin.alertsEmpty) } icon: { Image(systemName: "checkmark.circle.fill").foregroundStyle(.green) }
                    } description: {
                        Text(L.Admin.alertsEmptyText)
                    }
                    .listRowBackground(Color.clear)
                } else {
                    ForEach(alerts.filter(\.kind.isResource), id: \.self) { alert in
                        ResourceAlertRow(alert: alert)
                    }
                    ForEach(alerts.filter { $0.kind == .module }, id: \.self) { alert in
                        NavigationLink(value: AdminRoute.module(alert.module)) {
                            AdaptiveHStack(spacing: 12) {
                                ModuleTileView(id: alert.module, size: .row)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(verbatim: store.name(of: alert.module))
                                    HStack(spacing: 6) {
                                        Circle().fill(Color.red).frame(width: 8, height: 8).accessibilityHidden(true)
                                        if let account = alert.account {
                                            Text(verbatim: account).font(.subheadline.monospaced())
                                        } else {
                                            Text(L.Admin.alertsDown).font(.subheadline)
                                        }
                                        Text(verbatim: "·").accessibilityHidden(true)
                                        Text(L.Admin.alertsSince(AppFormat.dateTime(alert.since))).font(.subheadline)
                                    }
                                    .foregroundStyle(Color.secondary)
                                }
                            }
                        }
                        .accessibilityElement(children: .combine)
                    }
                }
            } else if let error = store.alertsError {
                CompactError(error: error) { Task { await store.refreshAlerts() } }
            } else {
                PlaceholderRows()
            }
        } header: {
            Text(L.Admin.alertsActive)
        } footer: {
            if store.alerts?.contains(where: { $0.kind == .module }) == true { Text(L.Admin.alertsFooter) }
        }
    }

    private func watch(_ id: String, on: Bool) async {
        do {
            try await store.setWatched(id, on: on)
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }

    private func sendTest() async {
        sending = true
        defer { sending = false }
        do {
            try await store.sendTelegramTest()
            app.showToast(L.Admin.alertsTelegramTestSent)
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}

/// A resource alert: a container near its memory limit (its module, the container's role, the share; never a person)
/// or the server's disk running out. It opens «Ресурсы» on the section that shows it.
struct ResourceAlertRow: View {
    @Environment(AdminStore.self) private var store
    let alert: ModuleAlert

    var body: some View {
        NavigationLink(value: AdminRoute.resources(alert.kind == .disk ? .disk : .modules)) {
            AdaptiveHStack(spacing: 12) {
                if alert.kind == .disk {
                    IconTile(symbol: "internaldrive.fill", color: .red)
                } else {
                    ModuleTileView(id: alert.module, size: .row)
                }
                VStack(alignment: .leading, spacing: 2) {
                    if alert.kind == .disk {
                        Text(L.Res.alertDiskTitle)
                    } else {
                        Text(verbatim: [store.name(of: alert.module), alert.containerLabel].compactMap { $0 }.joined(separator: " · "))
                    }
                    HStack(spacing: 6) {
                        Circle().fill(Color.red).frame(width: 8, height: 8).accessibilityHidden(true)
                        if alert.kind == .disk {
                            Text(L.Res.alertDisk(ResFormat.percent(alert.freePercent ?? 0)))
                        } else {
                            Text(L.Res.alertMemory(ResFormat.percent(alert.percent ?? 0)))
                        }
                        Text(verbatim: "·").accessibilityHidden(true)
                        Text(L.Admin.alertsSince(AppFormat.dateTime(alert.since)))
                    }
                    .font(.subheadline)
                    .foregroundStyle(Color.secondary)
                }
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("alerts.resource.\(alert.kind.wire)")
    }
}

struct TelegramSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(AdminStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var chat = ""
    @State private var token = ""
    @State private var busy = false
    /// Errors stay in the sheet.
    @State private var error: (any Error)?
    @State private var loaded = false

    var body: some View {
        SheetFrame(title: Text(L.Admin.telegramTitle)) {
            List {
                Section {
                    Text(L.Admin.telegramText).font(.subheadline)
                }
                .listRowBackground(Color.clear)
                Section {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(L.Admin.telegramChat).font(.footnote).foregroundStyle(Color.secondary)
                        TextField(text: $chat, prompt: Text(verbatim: "-1001234567890")) { Text(L.Admin.telegramChat) }
                            .font(.body.monospaced())
                            .keyboardType(.numbersAndPunctuation)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        Text(L.Admin.telegramToken).font(.footnote).foregroundStyle(Color.secondary)
                        SecureField(text: $token, prompt: store.telegram?.tokenSet == true ? Text(L.Admin.secretsKeep) : Text(verbatim: "123456:AA…")) {
                            Text(L.Admin.telegramToken)
                        }
                        .font(.body.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .textContentType(.newPassword)
                    }
                }
                if let error {
                    Section { Text(ErrorWords.text(for: error)).font(.footnote).foregroundStyle(Color.dangerText) }
                }
            }
            .scrollDismissesKeyboard(.interactively)
            .pinnedBottomBar {
                BottomBar { PrimaryButton(title: L.Admin.save, busy: busy) { Task { await save() } } }
            }
        }
        .onAppear {
            guard !loaded else { return }
            loaded = true
            chat = store.telegram?.chatID ?? ""
        }
    }

    private func save() async {
        busy = true
        error = nil
        defer { busy = false }
        do {
            try await store.saveTelegram(chatID: chat.trimmingCharacters(in: .whitespaces),
                                         token: token.trimmingCharacters(in: .whitespaces))
            app.showToast(L.Admin.telegramSaved)
            dismiss()
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}

// MARK: A12

struct AllowlistView: View {
    @Environment(AdminStore.self) private var store

    var body: some View {
        List {
            if let allowlist = store.allowlist {
                if allowlist.patterns.isEmpty {
                    ContentUnavailableView {
                        Label { Text(L.Admin.allowlistEmpty) } icon: { Image(systemName: "checklist") }
                    } description: {
                        footer
                    }
                    .listRowBackground(Color.clear)
                } else {
                    Section {
                        ForEach(allowlist.patterns.map(AllowEntry.init)) { entry in
                            VStack(alignment: .leading, spacing: 6) {
                                Text(verbatim: entry.repo).font(.body.monospaced())
                                if entry.refs.isEmpty {
                                    Text(L.Admin.allowlistDefaultRef).font(.subheadline).foregroundStyle(Color.secondary)
                                } else {
                                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                                        Text(L.Admin.allowlistRefs).font(.subheadline).foregroundStyle(Color.secondary)
                                        ForEach(entry.refs, id: \.self) { ref in
                                            Text(verbatim: ref)
                                                .font(.footnote.monospaced())
                                                .padding(.horizontal, 6)
                                                .background(Color.primary.opacity(0.08), in: .rect(cornerRadius: 5, style: .continuous))
                                        }
                                    }
                                }
                                if entry.wildcard {
                                    Text(L.Admin.allowlistWildcard).font(.footnote).foregroundStyle(Color.warningText)
                                }
                            }
                            .accessibilityElement(children: .combine)
                        }
                    } footer: {
                        footer
                    }
                }
            } else if let error = store.allowlistError {
                Section { CompactError(error: error) { Task { await store.refreshAllowlist() } } }
            } else {
                Section { PlaceholderRows() }
            }
        }
        .navigationTitle(Text(L.Admin.allowlistTitle))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await store.refreshAllowlist() }
        .task { if store.allowlist == nil { await store.refreshAllowlist() } }
    }

    private var footer: some View {
        richText(String(localized: L.Admin.allowlistFooter))
    }
}
