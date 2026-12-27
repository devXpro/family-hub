import HubKit
import SwiftUI

// “All in one”: the one connector that carries every service the person ticked (`/mcp/all`). It is not a service, so
// the Services list gives it a row of its own at the bottom, under a caption, and the row pushes its page: the switches
// of the services in it, the duplicates notice, and the same collapsed “Connect to an assistant” section as a
// service's page (address, ChatGPT and Claude, connections).

/// The bundle's tile: the web card's stacked layers, white on a token colour no service tile uses.
struct BundleTile: View {
    var size: TileSize = .list
    @ScaledMetric(relativeTo: .body) private var tileScale: CGFloat = 1

    var body: some View {
        let factor = tileScale.tileFactor
        RoundedRectangle(cornerRadius: size.radius * factor, style: .continuous)
            .fill(TileColor.purple.swiftUI)
            .overlay {
                Image(systemName: "square.stack.3d.up.fill")
                    .font(.system(size: size.glyph * 0.8 * factor, weight: .semibold))
                    .foregroundStyle(.white)
            }
            .frame(width: size.side * factor, height: size.side * factor)
            .accessibilityHidden(true)
    }
}

/// The bundle's row at the bottom of the Services list, in its own section under the caption.
struct BundleListSection: View {
    var body: some View {
        Section {
            NavigationLink(value: ServicesRoute.bundle) {
                AdaptiveHStack(spacing: 12) {
                    BundleTile(size: .list)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(L.Services.bundleTitle)
                            .font(.headline)
                            .nameText()
                        Text(L.Services.bundleSubtitle)
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .readableLineLimit(1)
                    }
                    Spacer(minLength: 8)
                }
                .padding(.vertical, 4)
                .accessibilityElement(children: .combine)
            }
            .accessibilityIdentifier("bundle.row")
        } header: {
            Text(L.Services.bundleCaption)
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .textCase(nil)
        }
    }
}

/// The “new” badge: the accent on its own tint.
private struct NewBadge: View {
    var body: some View {
        Text(L.Services.bundleNew)
            .font(.caption2.weight(.bold))
            .foregroundStyle(Color.accentColor)
            .padding(.horizontal, 7)
            .padding(.vertical, 2)
            .background(Color.accentColor.opacity(0.14), in: Capsule())
            .fixedSize()
    }
}

/// One service's switch. While the hub has not answered, the switch keeps its old value, disabled, with a small spinner
/// (adding a service first asks for Face ID, the system's own prompt).
private struct BundleTickRow: View {
    let module: BundleModule
    let model: ServicesModel

    var body: some View {
        let waiting = model.bundlePending.contains(module.id)
        let label = HStack(spacing: 12) {
            ModuleTileView(id: module.id, size: .row)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 8) {
                    Text(verbatim: model.bundleName(module))
                        .nameText()
                    if module.new, !module.selected { NewBadge() }
                }
                if module.needsSetup {
                    Text(L.Services.statusSetup)
                        .font(.footnote)
                        .foregroundStyle(Color.warningText)
                }
            }
            Spacer(minLength: 8)
        }
        if waiting {
            HStack(spacing: 10) {
                label
                ProgressView().controlSize(.small).tint(.secondary)
                Toggle(isOn: .constant(module.selected)) { EmptyView() }
                    .labelsHidden()
                    .disabled(true)
                    .opacity(0.6)
            }
            .accessibilityElement(children: .combine)
            .accessibilityValue(Text(L.Services.bundlePending))
            .accessibilityIdentifier("bundle.tick.\(module.id)")
        } else {
            Toggle(isOn: Binding(get: { module.selected }, set: { on in Task { await model.setBundle(module.id, on: on) } })) {
                label
            }
            .accessibilityIdentifier("bundle.tick.\(module.id)")
        }
    }
}

/// The duplicates notice: the hub's calm callout (the accent tint, an info glyph), once.
private struct BundleDuplicates: View {
    let text: LocalizedStringResource
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: "info.circle.fill")
                .foregroundStyle(Color.accentColor)
                .accessibilityHidden(true)
            UnhyphenatedText(text: String(localized: text))
        }
        .listRowBackground(Color.accentColor.opacity(scheme == .dark ? 0.15 : 0.10))
        .accessibilityIdentifier("bundle.duplicates")
    }
}

/// The bundle's page.
struct BundleView: View {
    let model: ServicesModel

    @Environment(ActiveHub.self) private var hub
    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase
    @State private var connector: AssistantConnector?
    @State private var connectOpen = false

    var body: some View {
        @Bindable var model = model
        Group {
            if let bundle = model.bundle, let card = model.bundleServiceCard {
                page(bundle, card)
            } else {
                // The card went away (a read found the hub without it): nothing to show.
                ContentUnavailableView {
                    Label { Text(L.Services.bundleTitle) } icon: { Image(systemName: "square.stack.3d.up") }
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
        .task {
            if connector == nil {
                connector = AssistantConnector(hub: hub, app: app, refresh: { [model, hub] in
                    await model.load(force: true)
                    await hub.refreshBadges()
                })
                #if DEBUG
                if ServicesDebug.opensBundleConnect { connectOpen = true }
                if ServicesDebug.opensBundleSheet {
                    for _ in 0..<100 where model.bundleServiceCard == nil { try? await Task.sleep(for: .milliseconds(50)) }
                    try? await Task.sleep(for: .milliseconds(500))
                    if let card = model.bundleServiceCard { connector?.showChatGPT(card) }
                }
                #endif
            }
        }
    }

    private func page(_ bundle: BundleCard, _ card: ServiceCard) -> some View {
        let duplicates = model.bundleDuplicates
        return ScrollViewReader { reader in
        List {
            Section {
                VStack(spacing: 10) {
                    BundleTile(size: .header)
                    Text(L.Services.bundleTitle)
                        .font(.title2.bold())
                        .nameText()
                        .multilineTextAlignment(.center)
                        .accessibilityAddTraits(.isHeader)
                    Text(L.Services.bundleSubtitle)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity)
                .listRowBackground(Color.clear)
            }
            if !duplicates.isEmpty {
                Section {
                    BundleDuplicates(text: L.Services.bundleDuplicates(duplicates.joined(separator: ", "),
                                                                       ServicesFormat.quote(String(localized: L.Services.bundleTitle))))
                }
            }
            Section {
                ForEach(model.bundleModules) { module in
                    BundleTickRow(module: module, model: model)
                }
            } header: {
                Text(L.Services.bundleHeader(ServicesFormat.quote(bundle.name)))
            } footer: {
                Text(L.Services.bundleHint)
            }
            connectSection(bundle, card)
            if app.toast != nil {
                // While the “Copied” toast shows at the bottom, the page leaves room under its last row and scrolls to it:
                // the toast covers no text.
                Section {
                    Color.clear
                        .frame(height: 70)
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                        .accessibilityHidden(true)
                        .id("toast-room")
                }
            }
        }
        .onChange(of: app.toast != nil) { _, shown in
            guard shown else { return }
            withAnimation(.smooth(duration: 0.3)) { reader.scrollTo("toast-room", anchor: .bottom) }
        }
        .navigationTitle(Text(L.Services.bundleTitle))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable {
            await model.load(force: true)
            await hub.refreshBadges()
        }
        .sheet(item: pendingBinding) { _ in
            if let connector { BrowserKeySheet(connector: connector) }
        }
        .sheet(item: chatGPTBinding, onDismiss: { Task { await connector?.chatGPTSheetClosed() } }) { sheet in
            ChatGPTSheet(model: sheet)
        }
        .errorAlert(connectorError)
        }
    }

    /// The address, the name it carries, the Connect buttons and the connections: collapsed, as on a service's page.
    private func connectSection(_ bundle: BundleCard, _ card: ServiceCard) -> some View {
        let none = bundle.selectedIDs.isEmpty
        return Section {
            DisclosureGroup(isExpanded: $connectOpen) {
                VStack(alignment: .leading, spacing: 6) {
                    Text(L.Services.bundleNameLine(ServicesFormat.quote(bundle.name)))
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                    Text(L.Services.address)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                    CopyFieldRow(value: card.mcpURL, label: L.Services.address)
                }
                if let connector {
                    ConnectButtons(card: card, connector: connector)
                        .disabled(none)
                    Text(none ? L.Services.bundleNoneTicked : L.Services.hint)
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
                .accessibilityIdentifier("bundle.connect")
            }
        }
    }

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
