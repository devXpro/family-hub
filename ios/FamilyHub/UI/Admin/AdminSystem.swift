import HubKit
import Observation
import SwiftUI

// A11 (alerts and Telegram), A12 (the allowlist) and A13 (the hub log).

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
                HStack(spacing: 12) {
                    IconTile("paperplane.fill", tile: .blue)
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
                    watchRow(id: module.id, name: module.name, missing: false, watched: telegram.watched)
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
            HStack(spacing: 12) {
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
            if let alerts = store.alerts {
                if alerts.isEmpty {
                    ContentUnavailableView {
                        Label { Text(L.Admin.alertsEmpty) } icon: { Image(systemName: "checkmark.circle.fill").foregroundStyle(.green) }
                    } description: {
                        Text(L.Admin.alertsEmptyText)
                    }
                    .listRowBackground(Color.clear)
                } else {
                    ForEach(alerts, id: \.self) { alert in
                        NavigationLink(value: AdminRoute.module(alert.module)) {
                            HStack(spacing: 12) {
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
                                        Text(L.Admin.alertsSince(Words.dateTime(alert.since))).font(.subheadline)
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
            if store.alerts?.isEmpty == false { Text(L.Admin.alertsFooter) }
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
                    Section { Text(ErrorWords.text(for: error)).font(.footnote).foregroundStyle(.red) }
                }
            }
            .scrollDismissesKeyboard(.interactively)
            .safeAreaInset(edge: .bottom) {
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
                                    Text(L.Admin.allowlistWildcard).font(.footnote).foregroundStyle(.orange)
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

// MARK: A13

/// The hub's log, newest first, 50 at a time.
@Observable
@MainActor
final class AuditModel {
    private(set) var entries: [AuditEntry]?
    private(set) var error: (any Error)?
    private(set) var loadingMore = false
    private(set) var hasMore = false
    private let pageSize = 50

    func reload(on hub: ActiveHub) async {
        do {
            let page = try await hub.call { try await $0.adminAudit(before: nil, limit: 50) }
            entries = page
            hasMore = page.count >= pageSize
            error = nil
        } catch is CancellationError {
        } catch {
            if entries == nil { self.error = error }
        }
    }

    func more(on hub: ActiveHub) async {
        guard let last = entries?.last, !loadingMore else { return }
        loadingMore = true
        defer { loadingMore = false }
        do {
            let page = try await hub.call { try await $0.adminAudit(before: last.id, limit: 50) }
            entries?.append(contentsOf: page)
            hasMore = page.count >= pageSize
        } catch is CancellationError {
        } catch {
            self.error = error
        }
    }
}

struct AuditView: View {
    @Environment(ActiveHub.self) private var hub
    @State private var model = AuditModel()
    @State private var open: AuditEntry?
    @State private var moreError: (any Error)?

    var body: some View {
        Group {
            if let entries = model.entries {
                if entries.isEmpty {
                    ContentUnavailableView {
                        Label { Text(L.Admin.auditEmptyTitle) } icon: { Image(systemName: "clock.arrow.circlepath") }
                    } description: {
                        Text(L.Admin.auditEmptyAdmin)
                    }
                } else {
                    list(entries)
                }
            } else if let error = model.error {
                ErrorStateView(error: error) { Task { await model.reload(on: hub) } }
            } else {
                List { PlaceholderRows(count: 6) }
            }
        }
        .navigationTitle(Text(L.Admin.auditTitle))
        .navigationBarTitleDisplayMode(.inline)
        .task { await model.reload(on: hub) }
        .sheet(item: $open) { entry in AuditEntrySheet(entry: entry) }
        .errorAlert($moreError)
        .debugOpen("entry") { open = model.entries?.first { !$0.detail.isEmpty } ?? model.entries?.first }
    }

    private func list(_ entries: [AuditEntry]) -> some View {
        List {
            ForEach(AuditDay.group(entries)) { day in
                Section {
                    ForEach(day.entries) { entry in
                        Button { open = entry } label: {
                            let look = AuditLook(action: entry.action)
                            HStack(spacing: 12) {
                                IconTile(look.symbol, tile: look.color)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(words(entry)).foregroundStyle(Color.primary)
                                    Text(verbatim: subtitle(entry)).font(.subheadline).foregroundStyle(Color.secondary).lineLimit(1)
                                }
                            }
                        }
                        .accessibilityElement(children: .combine)
                    }
                } header: {
                    Text(verbatim: Self.dayLabel(day.day))
                }
            }
            if model.hasMore {
                Section {
                    Button {
                        Task {
                            await model.more(on: hub)
                        }
                    } label: {
                        HStack {
                            Spacer()
                            if model.loadingMore { ProgressView() } else { Text(L.Admin.auditMore) }
                            Spacer()
                        }
                    }
                    .disabled(model.loadingMore)
                }
            }
        }
        .refreshable { await model.reload(on: hub) }
    }

    private func words(_ entry: AuditEntry) -> String { AuditWords.text(entry.action) }

    private func subtitle(_ entry: AuditEntry) -> String {
        [AuditWords.who(entry), entry.at.formatted(date: .omitted, time: .shortened), entry.target]
            .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// «Сегодня», «Вчера» or the date.
    static func dayLabel(_ day: Date, now: Date = .now, calendar: Calendar = .current) -> String {
        if calendar.isDate(day, inSameDayAs: now) { return String(localized: L.Admin.auditToday) }
        if let yesterday = calendar.date(byAdding: .day, value: -1, to: now), calendar.isDate(day, inSameDayAs: yesterday) {
            return String(localized: L.Admin.auditYesterday)
        }
        return day.formatted(date: .long, time: .omitted)
    }
}

enum AuditWords {
    /// The action's words; an action the app does not know is shown as it is.
    static func text(_ action: String) -> String {
        L.Admin.auditWords(action).map { String(localized: $0) } ?? action
    }

    static func who(_ entry: AuditEntry) -> String {
        if let name = entry.actorName, !name.isEmpty { return name }
        if let id = entry.actorID, !id.isEmpty { return id }
        return String(localized: L.Admin.auditSystem)
    }
}

private struct AuditEntrySheet: View {
    let entry: AuditEntry

    var body: some View {
        SheetFrame(title: Text(verbatim: AuditWords.text(entry.action)), done: true) {
            List {
                Section {
                    LabeledContent { Text(verbatim: AuditWords.who(entry)) } label: { Text(L.Admin.auditWho) }
                    LabeledContent { Text(verbatim: Words.dateTime(entry.at)).monospacedDigit() } label: { Text(L.Admin.auditWhen) }
                    if let target = entry.target, !target.isEmpty {
                        LabeledContent { Text(verbatim: target).font(.body.monospaced()) } label: { Text(L.Admin.auditTarget) }
                    }
                    if let ip = entry.ip, !ip.isEmpty {
                        LabeledContent { Text(verbatim: ip).font(.body.monospaced()) } label: { Text(L.Admin.auditIP) }
                    }
                    LabeledContent { Text(verbatim: entry.action).font(.body.monospaced()) } label: { Text(L.Admin.auditAction) }
                }
                if !entry.detail.isEmpty {
                    Section {
                        ForEach(entry.detail.sorted { $0.key < $1.key }, id: \.key) { key, value in
                            LabeledContent { Text(verbatim: value) } label: { Text(verbatim: key).font(.body.monospaced()) }
                        }
                    } header: {
                        Text(L.Admin.auditDetail)
                    }
                }
            }
        }
    }
}
