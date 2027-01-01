import HubKit
import SwiftUI
import UIKit

/// C2: one service's page (one card of the web's /connect): its status, "Open" (the service's own screen) and the
/// "Show in tab bar" switch, a collapsible section (collapsed by default) with the address, the ChatGPT and Claude
/// buttons (C4) and the person's connections with their revoke buttons, the setup (C3), the owner's switch and "Who
/// can use it" (a sheet), and the sign-out of a personal service the person can only leave.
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
    @State private var accessOpen = false
    @State private var asksLeave = false
    @State private var leaving = false
    /// The connect section is open. It starts closed and opens by itself when a connection is pending or the person
    /// comes back from an assistant.
    @State private var connectOpen = false

    var body: some View {
        @Bindable var model = model
        WholeScreen(screen: .services) { phase in
            if phase != .whole {
                List { if phase == .bars { bars } }
            } else if let card = model.cards.first(where: { $0.id == id }) {
                page(card)
            } else {
                ContentUnavailableView {
                    Label { Text(L.Services.notFoundTitle) } icon: { Image(systemName: "questionmark.square.dashed") }
                } description: {
                    Text(L.error(.notFound))
                } actions: {
                    Button(action: home) { Text(L.Services.home) }.buttonStyle(.glass)
                }
            }
        }
        .errorAlert($model.error)
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { Task { await connector?.becameActive() } }
        }
        .onChange(of: connector?.pending) { _, pending in
            if pending != nil { connectOpen = true }
        }
        .onChange(of: connector?.returns) { old, new in
            if let old, let new, new > old { connectOpen = true }
        }
        // «Open» comes whole: the service's screen is read while its page shows (a pinned one was read with the tabs).
        .task(id: model.card(id).map(model.hasScreen)) {
            if let card = model.card(id), model.hasScreen(card) { await hub.document(of: id).read(asks: false) }
        }
        .task {
            if connector == nil {
                connector = AssistantConnector(hub: hub, app: app, refresh: { [model] in await model.load(force: true) })
                #if DEBUG
                if ServicesDebug.opensConnect(id) { connectOpen = true }
                await ServicesDebug.stage(model: model, id: id, connector: connector, openSetup: { setupOpen = true },
                                          openAccess: { accessOpen = true })
                #endif
            }
        }
    }

    private func page(_ card: ServiceCard) -> some View {
        List {
            ServiceHeader(card: card, model: model)
            if card.enabled {
                if model.hasScreen(card) {
                    screenSection(card)
                }
                connectSection(card)
                setupSection(card)
            }
            if hub.isOwner, !card.isBare {
                switchSection(card)
                if let access = card.module?.access { accessSection(card, access) }
            }
            if card.canOnlyLeave {
                leaveSection(card)
            }
        }
        .navigationTitle(Text(verbatim: card.name))
        .navigationBarTitleDisplayMode(.inline)
        .sheet(isPresented: $setupOpen) {
            SetupSheet(card: card, model: model)
        }
        .closesOnLink($setupOpen)
        .sheet(isPresented: $accessOpen) {
            AccessSheet(card: card, model: model)
        }
        .closesOnLink($accessOpen)
        .sheet(item: pendingBinding) { _ in
            if let connector { BrowserKeySheet(connector: connector) }
        }
        .sheet(item: chatGPTBinding, onDismiss: { Task { await connector?.chatGPTSheetClosed() } }) { sheet in
            ChatGPTSheet(model: sheet)
        }
        .errorAlert(connectorError)
    }

    /// The page's shape: its tile and name, then its first sections.
    @ViewBuilder private var bars: some View {
        Section {
            VStack(spacing: 14) {
                RoundedRectangle(cornerRadius: TileSize.header.radius, style: .continuous).fill(Color(.systemFill))
                    .frame(width: TileSize.header.side, height: TileSize.header.side)
                SkeletonBar(width: 140, height: 16)
                SkeletonBar(width: 210)
            }
            .frame(maxWidth: .infinity)
            .listRowBackground(Color.clear)
        }
        Section { BarRows(count: 2, tile: nil) }
        Section { BarRows(count: 1, tile: nil, lines: 2, seed: 2) }
    }

    // MARK: Sections

    /// «Open» pushes the service's own screen (what its tab shows); «Show in tab bar» pins it, on hubs that keep pins.
    private func screenSection(_ card: ServiceCard) -> some View {
        Section {
            NavigationLink(value: ServicesRoute.screen(card.id)) {
                Label { Text(L.Services.open) } icon: {
                    Image(systemName: card.module?.tab?.sfSymbol ?? ModuleTabItem.unknownSymbol)
                }
            }
            .accessibilityIdentifier("service.open")
            if hub.hasTabPins {
                Toggle(isOn: Binding(get: { model.isPinned(card) }, set: { on in Task { await model.setPinned(card, on) } })) {
                    Text(L.Services.pin)
                }
                .disabled(model.pinning.contains(card.id))
                .accessibilityIdentifier("service.pin")
            }
        } footer: {
            if hub.hasTabPins { Text(L.Services.pinFooter) }
        }
    }

    /// The address, the Connect buttons and the connections: one collapsible section, closed by default, whose header
    /// says who the service is connected to.
    private func connectSection(_ card: ServiceCard) -> some View {
        Section {
            DisclosureGroup(isExpanded: $connectOpen) {
                VStack(alignment: .leading, spacing: 6) {
                    Text(L.Services.address)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                    CopyFieldRow(value: card.mcpURL, label: L.Services.address)
                }
                if let connector {
                    ConnectButtons(card: card, connector: connector)
                    Text(model.hint(card))
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                ConnectionsRows(card: card, model: model)
            } label: {
                VStack(alignment: .leading, spacing: 2) {
                    Text(L.Services.connectTitle)
                    if let summary = model.connectSummary(card).text {
                        Text(summary)
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                    }
                }
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("service.connect")
            }
        }
    }

    @ViewBuilder private func setupSection(_ card: ServiceCard) -> some View {
        if model.hasSetupRow(card) {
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
                .accessibilityIdentifier("service.setup")
            }
        }
    }

    private func switchSection(_ card: ServiceCard) -> some View {
        Section {
            Toggle(isOn: Binding(get: { model.isOn(card) }, set: { on in Task { await model.setEnabled(card, on) } })) {
                Text(L.Services.enabled)
            }
            .disabled(model.switching[card.id] != nil)
        } footer: {
            if !card.enabled { Text(L.Services.enabledOff) }
        }
    }

    /// The owner's "Who can use it": the row says who, and opens the sheet that changes it.
    private func accessSection(_ card: ServiceCard, _ access: ModuleAccess) -> some View {
        Section {
            Button {
                accessOpen = true
            } label: {
                HStack {
                    Text(L.Services.access)
                        .foregroundStyle(Color.primary)
                    Spacer()
                    Text(verbatim: AccessSummary.text(access, members: model.account?.members ?? []))
                        .foregroundStyle(Color.secondary)
                    RowChevron()
                }
            }
            .accessibilityIdentifier("service.access")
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
                        // A bare card is gone once the person signed out: back to the list before it is.
                        await model.leave(card) { if card.isBare { dismiss() } }
                        leaving = false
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

    private var chatGPTBinding: Binding<ChatGPTSheetModel?> {
        Binding(get: { connector?.chatGPTSheet }, set: { connector?.chatGPTSheet = $0 })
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
            Text(verbatim: breakableAddress(value))
                .font(.footnote.monospaced())
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityLabel(Text(verbatim: value))
            Button(action: copy) {
                Image(systemName: "doc.on.doc")
            }
            .buttonStyle(.borderless)
            .accessibilityLabel(Text(L.copy))
            .accessibilityIdentifier("copy.address")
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

/// The service's connections the person sees, each with its revoke button (or a Site key's); the rows of the connect
/// section.
struct ConnectionsRows: View {
    let card: ServiceCard
    let model: ServicesModel

    var body: some View {
        Group {
            Text(L.Services.connections)
                .font(.footnote)
                .foregroundStyle(.secondary)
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
        }
    }
}

/// One connection: the assistant's tile, its name, whose it is (to the owner), since when and when last used, and the
/// revoke button with its confirmation.
struct ConnectionRow: View {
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
        Self.subtitle(connection, showsOwner: model.hub.isOwner && model.isOthers(connection))
    }

    /// The joined parts; an empty owner name leaves no stray separator.
    static func subtitle(_ connection: Connection, showsOwner: Bool) -> String {
        var parts: [String] = []
        if showsOwner { parts.append(connection.person.name) }
        if connection.isSite {
            parts.append(String(localized: L.Services.site))
        } else if let created = connection.createdAt {
            parts.append(String(localized: L.Services.connectedOn(ServicesFormat.date(created))))
        }
        if let used = connection.lastUsedAt {
            parts.append(String(localized: L.Services.used(ServicesFormat.relative(used))))
        }
        return parts.filter { !$0.isEmpty }.joined(separator: " · ")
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
