import HubKit
import SwiftUI
import UIKit

/// C2: one service's page (one card of the web's /connect): its status, the address and «Подключить в ChatGPT /
/// Claude» (C4), the person's connections with «Отключить», the setup (C3), the owner's switch, and «Выйти» of a
/// personal service the person can only leave.
struct ServiceView: View {
    let id: String
    let model: ServicesModel
    /// Back to C1 (G8 «На главную»).
    let home: () -> Void

    @Environment(ActiveHub.self) private var hub
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @State private var connector: AssistantConnector?
    @State private var setupOpen = false
    @State private var asksLeave = false
    @State private var leaving = false

    var body: some View {
        @Bindable var model = model
        Group {
            if let card = model.cards.first(where: { $0.id == id }) {
                page(card)
            } else if model.account != nil {
                ContentUnavailableView {
                    Label { Text(L.Services.notFoundTitle) } icon: { Image(systemName: "questionmark.square.dashed") }
                } description: {
                    Text(L.error(.notFound))
                } actions: {
                    Button(action: home) { Text(L.Services.home) }.buttonStyle(.glass)
                }
            } else {
                LoadingRows()
            }
        }
        .errorAlert($model.error)
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { Task { await connector?.becameActive() } }
        }
        .task {
            if connector == nil {
                connector = AssistantConnector(hub: hub, app: app, refresh: { [model, hub] in
                    await model.load(force: true)
                    await hub.refreshBadges()
                })
                #if DEBUG
                await ServicesDebug.stage(model: model, id: id, connector: connector) { setupOpen = true }
                #endif
            }
        }
    }

    private func page(_ card: ServiceCard) -> some View {
        List {
            ServiceHeader(card: card, model: model)
            if card.enabled {
                addressSection(card)
                if let connector {
                    Section {
                        ConnectButtons(card: card, connector: connector)
                    } footer: {
                        Text(model.hint(card))
                    }
                }
                ConnectionsSection(card: card, model: model)
                setupSection(card)
            }
            if hub.isOwner, !card.isBare {
                switchSection(card)
            }
            if card.canOnlyLeave {
                leaveSection(card)
            }
        }
        .navigationTitle(Text(verbatim: card.name))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable {
            await model.load(force: true)
            await hub.refreshBadges()
        }
        .sheet(isPresented: $setupOpen) {
            SetupSheet(card: card, model: model)
        }
        .closesOnLink($setupOpen)
        .sheet(item: pendingBinding) { _ in
            if let connector { BrowserKeySheet(connector: connector) }
        }
        .errorAlert(connectorError)
    }

    // MARK: Sections

    private func addressSection(_ card: ServiceCard) -> some View {
        Section {
            CopyFieldRow(value: card.mcpURL, label: L.Services.address)
        } header: {
            Text(L.Services.address)
        }
    }

    @ViewBuilder private func setupSection(_ card: ServiceCard) -> some View {
        if card.isPersonal || hub.isOwner {
            let setup = model.setupState(card)
            Section {
                Button {
                    setupOpen = true
                } label: {
                    HStack {
                        Text(card.isPersonal ? L.Services.setupMine(card.name) : L.Services.setup)
                            .foregroundStyle(Color.primary)
                        Spacer()
                        if let configured = setup.configured {
                            Text(configured ? L.Services.setupDone : L.Services.setupNeeded)
                                .foregroundStyle(setup.warns ? Color.orange : Color.secondary)
                        }
                        RowChevron()
                    }
                }
            }
        }
    }

    private func switchSection(_ card: ServiceCard) -> some View {
        Section {
            Toggle(isOn: Binding(get: { card.enabled }, set: { on in Task { await model.setEnabled(card, on) } })) {
                Text(L.Services.enabled)
            }
            .disabled(model.switching.contains(card.id))
        } footer: {
            if !card.enabled { Text(L.Services.enabledOff) }
        }
    }

    private func leaveSection(_ card: ServiceCard) -> some View {
        Section {
            Button(role: .destructive) {
                asksLeave = true
            } label: {
                HStack {
                    Spacer()
                    if leaving { ProgressView() } else { Text(L.Services.signOut) }
                    Spacer()
                }
            }
            .disabled(leaving)
            .confirmationDialog(Text(L.Services.signOutConfirm(ServicesFormat.quote(card.name))),
                                isPresented: $asksLeave, titleVisibility: .visible) {
                Button(role: .destructive) {
                    Task {
                        leaving = true
                        let left = await model.leave(card)
                        leaving = false
                        // A bare card is gone once the person signed out: back to the list.
                        if left, model.cards.first(where: { $0.id == card.id }) == nil { dismiss() }
                    }
                } label: { Text(L.Services.signOut) }
                Button(role: .cancel) {} label: { Text(L.cancel) }
            } message: {
                Text(L.Services.signOutTextOff)
            }
        }
    }

    // MARK: The connector's state

    private var pendingBinding: Binding<AssistantConnector.Pending?> {
        Binding(get: { connector?.pending }, set: { connector?.pending = $0 })
    }

    private var connectorError: Binding<(any Error)?> {
        Binding(get: { connector?.error }, set: { connector?.error = $0 })
    }
}

/// The page's header: the 64 pt tile, the name, the status capsule, the description, and why it is unwell (or why a
/// bare card is there at all).
private struct ServiceHeader: View {
    let card: ServiceCard
    let model: ServicesModel

    var body: some View {
        Section {
            VStack(spacing: 10) {
                ModuleTileView(id: card.id, size: .header, dimmed: !card.enabled)
                Text(verbatim: card.name)
                    .font(.title2.bold())
                    .nameText()
                    .multilineTextAlignment(.center)
                    .accessibilityAddTraits(.isHeader)
                if let look = model.look(card) {
                    StatusCapsule(look: look)
                }
                if card.isBare, let leaving = card.leaving {
                    Text(leaving.hidden ? L.Services.leavingHidden : L.Services.leavingOff)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                } else if !card.description.isEmpty {
                    Text(verbatim: card.description)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                }
                if let detail = model.detail(card) {
                    Text(verbatim: detail)
                        .font(.footnote)
                        .foregroundStyle(Color.warningText)
                        .multilineTextAlignment(.center)
                }
            }
            .frame(maxWidth: .infinity)
            .listRowBackground(Color.clear)
        }
    }
}

/// A value to copy (IA `CopyField`): monospaced, wrapping after each `/`, a copy button and Copy in its context menu; a
/// light haptic and the `common.copied` capsule.
struct CopyFieldRow: View {
    let value: String
    let label: LocalizedStringResource
    @Environment(AppModel.self) private var app
    @State private var copies = 0

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(verbatim: value.replacingOccurrences(of: "/", with: "/\u{200B}"))
                .font(.callout.monospaced())
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityLabel(Text(verbatim: value))
            Button(action: copy) {
                Image(systemName: "doc.on.doc")
            }
            .buttonStyle(.borderless)
            .accessibilityLabel(Text(L.copy))
        }
        .contextMenu {
            Button(action: copy) { Label { Text(L.copy) } icon: { Image(systemName: "doc.on.doc") } }
        }
        .sensoryFeedback(.impact(weight: .light), trigger: copies)
    }

    private func copy() {
        UIPasteboard.general.string = value
        copies += 1
        app.showToast(L.copied, symbol: "doc.on.doc.fill", haptic: nil)
    }
}

/// «Подключения»: the service's connections the person sees, each with its «Отключить» (or a Site key's «Отозвать»).
private struct ConnectionsSection: View {
    let card: ServiceCard
    let model: ServicesModel

    var body: some View {
        Section {
            if let list = model.connections(of: card) {
                if list.isEmpty {
                    Text(L.Services.connectionsNone)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(list) { c in
                        ConnectionRow(connection: c, card: card, model: model)
                    }
                }
            } else if model.connectionsError != nil {
                Button { Task { await model.load(force: true) } } label: {
                    Label { Text(L.retry) } icon: { Image(systemName: "arrow.clockwise") }
                }
            } else {
                Label { Text(verbatim: "Placeholder connection") } icon: { Image(systemName: "square.fill") }
                    .redacted(reason: .placeholder)
            }
        } header: {
            Text(L.Services.connections)
        }
    }
}

/// One connection: the assistant's tile, its name, whose it is (to the owner), since when and when last used, and the
/// revoke button with its confirmation.
private struct ConnectionRow: View {
    let connection: Connection
    let card: ServiceCard
    let model: ServicesModel
    @State private var asks = false
    @State private var busy = false

    var body: some View {
        AdaptiveHStack(spacing: 12) {
            AssistantTile(assistant: connection.assistant)
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: connection.displayName)
                if !subtitle.isEmpty {
                    Text(verbatim: subtitle)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
            }
            .accessibilityElement(children: .combine)
            Spacer(minLength: 8)
            if model.canRevoke(connection) {
                revokeButton
            }
        }
    }

    /// Whose (the owner, someone else's), since when, last used: joined by dots.
    private var subtitle: String {
        var parts: [String] = []
        if model.hub.isOwner, model.isOthers(connection) { parts.append(connection.person.name) }
        if connection.isSite {
            parts.append(String(localized: L.Services.site))
        } else if let created = connection.createdAt {
            parts.append(String(localized: L.Services.connectedOn(ServicesFormat.date(created))))
        }
        if let used = connection.lastUsedAt {
            parts.append(String(localized: L.Services.used(ServicesFormat.relative(used))))
        }
        return parts.joined(separator: " · ")
    }

    private var revokeButton: some View {
        let site = connection.isSite
        let name = connection.displayName
        return Button {
            asks = true
        } label: {
            HStack(spacing: 6) {
                if busy {
                    ProgressView().controlSize(.small)
                } else {
                    Image(systemName: site ? "key.fill" : "powerplug")
                }
                Text(site ? L.Services.siteRevoke : L.Services.revoke)
                    .readableLineLimit(1)
            }
            .fixedSize()
            .font(.subheadline.weight(.semibold))
            .foregroundStyle(Color.dangerText)
            .padding(.horizontal, 12)
            .frame(minHeight: 32)
            .background(Capsule().fill(Color(.tertiarySystemFill)))
        }
        .buttonStyle(.borderless)
        .disabled(busy)
        .accessibilityLabel(site ? Text(L.Services.siteRevokeLabel(name, connection.person.name))
                                 : Text(L.Services.revokeLabel(name, connection.person.name)))
        .confirmationDialog(confirmTitle, isPresented: $asks, titleVisibility: .visible) {
            Button(role: .destructive) {
                Task {
                    busy = true
                    await model.revoke(connection)
                    busy = false
                }
            } label: { Text(site ? L.Services.siteRevoke : L.Services.revoke) }
            Button(role: .cancel) {} label: { Text(L.cancel) }
        } message: {
            if site {
                Text(L.Services.siteRevokeText)
            } else if model.isOthers(connection) {
                Text(L.Services.revokeOther(connection.person.name))
            } else {
                Text(L.Services.revokeText)
            }
        }
    }

    private var confirmTitle: Text {
        connection.isSite
            ? Text(L.Services.siteRevokeConfirm(ServicesFormat.quote(connection.displayName)))
            : Text(L.Services.revokeConfirm(connection.displayName, ServicesFormat.quote(card.name)))
    }
}
