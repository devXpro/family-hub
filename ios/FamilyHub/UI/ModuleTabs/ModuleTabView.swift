import HubKit
import SwiftUI

/// A module's tab: a native inset grouped list drawn from the module's document, with the tab's label as the large
/// title unless the document has its own.
struct ModuleTabRoot: View {
    let item: ModuleTabItem
    @Environment(ActiveHub.self) private var hub
    @Environment(AppModel.self) private var app

    var body: some View {
        ModuleTabStack(item: item, hub: hub, app: app)
    }
}

/// The tab's stack. Its model is made with the view, so the first frame already draws the snapshot's document.
private struct ModuleTabStack: View {
    let item: ModuleTabItem
    @State private var model: ModuleTabModel

    init(item: ModuleTabItem, hub: ActiveHub, app: AppModel) {
        self.item = item
        _model = State(initialValue: ModuleTabModel(moduleID: item.id, label: item.label, hub: hub, app: app))
    }

    var body: some View {
        NavigationStack {
            ModuleTabScreen(model: model, item: item)
                .navigationTitle(Text(verbatim: model.screen?.title ?? item.label))
                .navigationBarTitleDisplayMode(.large)
        }
        .onChange(of: item.label) { _, label in model.label = label }
    }
}

/// A module's screen pushed onto the Services stack ("Open" on its service's page, or a notification for a module
/// whose tab is not in the bar): the same list its tab shows, in the page's own title.
struct ModuleScreenPage: View {
    let id: String
    @Environment(ActiveHub.self) private var hub
    @Environment(AppModel.self) private var app

    var body: some View {
        if let item = hub.moduleScreens?.first(where: { $0.id == id }) {
            ModuleScreenContent(item: item, hub: hub, app: app)
        } else if hub.moduleScreens == nil {
            LoadingRows()
        } else {
            ContentUnavailableView {
                Label { Text(L.Services.notFoundTitle) } icon: { Image(systemName: "questionmark.square.dashed") }
            } description: {
                Text(L.error(.notFound))
            }
        }
    }
}

private struct ModuleScreenContent: View {
    let item: ModuleTabItem
    @State private var model: ModuleTabModel

    init(item: ModuleTabItem, hub: ActiveHub, app: AppModel) {
        self.item = item
        _model = State(initialValue: ModuleTabModel(moduleID: item.id, label: item.label, hub: hub, app: app))
    }

    var body: some View {
        ModuleTabScreen(model: model, item: item, pushed: true)
            .navigationTitle(Text(verbatim: model.screen?.title ?? item.label))
            .navigationBarTitleDisplayMode(.inline)
            .onChange(of: item.label) { _, label in model.label = label }
    }
}

/// The tab's content: loading, the error state, the empty state or the list; its reads and its actions, the
/// document's own actions in the header and the form an action opens.
private struct ModuleTabScreen: View {
    let model: ModuleTabModel
    let item: ModuleTabItem
    /// Pushed onto the Services stack, not the tab's own root: on screen while the Services tab is.
    var pushed = false
    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL

    private var isSelected: Bool { app.tab == (pushed ? .services : .module(item.id)) }

    /// What the reading task depends on: it restarts when the tab is shown or hidden, or the module asks for another
    /// interval.
    private struct Plan: Equatable {
        var selected: Bool
        var seconds: Int
    }

    var body: some View {
        @Bindable var model = model
        content
            .refreshable { await model.load(force: true) }
            .task(id: Plan(selected: isSelected, seconds: model.refreshAfter)) { await read() }
            // The app came back to the foreground (or the hub answers again): read at once, whatever the last read's age.
            .onHubRefresh { if isSelected { await model.load(force: true) } }
            // A confirmation closed, approved or denied: the module may have learned the decision, so this screen reads
            // again. A screen that is not in front reads again when it is shown next.
            .onChange(of: app.push.confirms.closedCount) {
                model.invalidate()
                if isSelected { model.readAfterEvent() }
            }
            .onChange(of: isSelected) { if !isSelected { model.cancelFollowUps() } }
            .onDisappear { model.cancelFollowUps() }
            .errorAlert($model.error)
            .alert(Text(L.Tabs.linkTitle), isPresented: Binding(get: { model.linking != nil },
                                                               set: { if !$0 { model.linking = nil } }),
                   presenting: model.linking) { link in
                Button { openURL(link.url) } label: { Text(L.Tabs.linkOpen) }
                Button(role: .cancel) {} label: { Text(L.cancel) }
            } message: { link in
                Text(plain: L.Tabs.linkMessage(link.host))
            }
            .toolbar {
                if let actions = model.screen?.actions, !actions.isEmpty {
                    ToolbarItemGroup(placement: .primaryAction) {
                        ForEach(actions) { action in
                            DocumentActionButton(action: action, model: model)
                        }
                    }
                }
            }
            .sheet(item: $model.openForm, onDismiss: {
                // A form closed, sent or not: read the document again, and twice more shortly after (the module may
                // change it a moment later).
                if isSelected { model.readAfterEvent() } else { model.invalidate() }
            }) { form in
                ModuleFormSheet(form: form) { outcome in await model.finish(outcome) }
            }
            #if DEBUG
            .task { await ModuleTabDebug.stage(model) }
            #endif
    }

    /// On show, then every `refresh_after` seconds while the tab is on screen.
    private func read() async {
        guard isSelected else { return }
        await model.load()
        let seconds = model.refreshAfter
        guard seconds > 0 else { return }
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(seconds))
            guard !Task.isCancelled, scenePhase == .active else { continue }
            await model.load(force: true)
        }
    }

    @ViewBuilder private var content: some View {
        if let screen = model.screen {
            if screen.isEmpty {
                ScrollView {
                    TabEmptyView(empty: screen.empty, symbol: item.symbol)
                        .padding(.top, 80)
                }
            } else {
                List {
                    ForEach(screen.sections) { section in
                        Section {
                            ForEach(section.rows) { row in
                                TabRowView(row: row, model: model)
                            }
                        } header: {
                            if let header = section.header { Text(verbatim: header) }
                        } footer: {
                            if let footer = section.footer { Text(verbatim: footer) }
                        }
                    }
                }
                .listStyle(.insetGrouped)
            }
        } else if let error = model.loadError {
            ErrorStateView(error: error) { Task { await model.load(force: true) } }
        } else {
            LoadingRows()
        }
    }
}

/// One of the document's own actions, a button in the header: its form, or its question first, or sent at once. The
/// question comes from the button itself, so that its popover points at it.
private struct DocumentActionButton: View {
    let action: TabScreen.Action
    let model: ModuleTabModel

    private var asks: Bool { model.confirmingDocument?.id == action.id }

    var body: some View {
        Button(role: action.isDestructive ? .destructive : nil) {
            model.chooseDocument(action)
        } label: {
            Text(verbatim: action.title)
        }
        .accessibilityIdentifier("docAction.\(action.id)")
        .confirmationDialog(
            Text(verbatim: action.confirm ?? ""),
            isPresented: Binding(get: { asks }, set: { if !$0, asks { model.confirmingDocument = nil } }),
            titleVisibility: .visible
        ) {
            Button(role: action.isDestructive ? .destructive : nil) {
                Task { await model.confirmDocument(action) }
            } label: { Text(verbatim: action.title) }
            Button { model.confirmingDocument = nil } label: { Text(L.cancel) }
        }
    }
}

/// The empty state: the module's words, else the app's.
private struct TabEmptyView: View {
    let empty: TabScreen.Empty?
    let symbol: String

    var body: some View {
        ContentUnavailableView {
            Label {
                if let empty { Text(verbatim: empty.title) } else { Text(L.Tabs.emptyTitle) }
            } icon: {
                Image(systemName: symbol)
            }
        } description: {
            if let empty {
                if let text = empty.text { Text(verbatim: text) }
            } else {
                Text(L.Tabs.emptyText)
            }
        }
    }
}

/// A row: an emoji, the title with its badge, a subtitle, a trailing detail; a button when it has a link; swipe actions
/// and a context menu for its actions. An action's question comes from the row itself, so that on iOS 26 its popover
/// points at the row it acts on.
private struct TabRowView: View {
    let row: TabScreen.Row
    let model: ModuleTabModel
    @Environment(\.dynamicTypeSize) private var typeSize

    /// The question up is about this row.
    private var asks: Bool {
        guard let pending = model.confirming else { return false }
        return pending.row.section == row.section && pending.row.id == row.id
    }

    var body: some View {
        rowBody
            .confirmationDialog(
                Text(verbatim: model.confirming?.action.confirm ?? ""),
                isPresented: Binding(get: { asks }, set: { if !$0, asks { model.confirming = nil } }),
                titleVisibility: .visible, presenting: model.confirming
            ) { pending in
                Button(role: pending.action.isDestructive ? .destructive : nil) {
                    Task { await model.confirm(pending) }
                } label: { Text(verbatim: pending.action.title) }
                // No cancel role: a popover hides that button, and the person should see a way out.
                Button { model.confirming = nil } label: { Text(L.cancel) }
            }
    }

    /// The row's text, a button of its own when it has a link.
    @ViewBuilder private var content: some View {
        if row.url != nil {
            Button { model.tap(row) } label: { RowContent(row: row) }
                .buttonStyle(.plain)
                .accessibilityAddTraits(.isLink)
                .accessibilityHint(Text(L.Tabs.linkHint))
        } else {
            RowContent(row: row)
        }
    }

    /// The actions trail the row when its text still fits on one line beside them; else they go under the text (at the
    /// end, or at the start from the accessibility sizes on), so that the text is never squeezed for them.
    @ViewBuilder private var withActions: some View {
        if row.actions.isEmpty {
            content
        } else {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 12) {
                    content
                    RowActionsControl(row: row, model: model)
                }
                VStack(alignment: typeSize.isAccessibilitySize ? .leading : .trailing, spacing: 4) {
                    content
                    RowActionsControl(row: row, model: model)
                }
            }
        }
    }

    private var rowBody: some View {
        withActions
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            ForEach(row.trailingActions) { action in swipeButton(action).tint(.red) }
        }
        .swipeActions(edge: .leading, allowsFullSwipe: false) {
            ForEach(row.leadingActions) { action in swipeButton(action).tint(Color.accentColor) }
        }
        .contextMenu {
            if !row.actions.isEmpty {
                ForEach(row.actions) { action in actionButton(action) }
            }
        }
    }

    /// A swipe action never has the destructive role, only its red: with that role SwiftUI deletes the row from the
    /// list at once while the document still has it, which closes the question's popover with its anchor and makes
    /// UIKit abort on the list's next update (`Invalid number of items in section`). The row goes when the module's
    /// new document drops it.
    private func swipeButton(_ action: TabScreen.Action) -> some View {
        Button {
            model.choose(action, on: row)
        } label: {
            Text(verbatim: action.title)
        }
    }

    private func actionButton(_ action: TabScreen.Action) -> some View {
        Button(role: action.isDestructive ? .destructive : nil) {
            model.choose(action, on: row)
        } label: {
            Text(verbatim: action.title)
        }
    }
}

/// A row's actions, in plain sight: one action is a small button with its title, two or more are one "…" menu with all
/// of them. The swipe and the long press stay as they are; this is the way a person finds them without knowing about
/// either. It asks the row's question the same way (`ModuleTabModel.choose`).
private struct RowActionsControl: View {
    let row: TabScreen.Row
    let model: ModuleTabModel

    private var key: String { "\(row.section).\(row.id)" }

    var body: some View {
        if row.actions.count == 1, let action = row.actions.first {
            Button(role: action.isDestructive ? .destructive : nil) {
                model.choose(action, on: row)
            } label: {
                Text(verbatim: action.title)
                    .lineLimit(2)
                    .multilineTextAlignment(.center)
            }
            .buttonStyle(.bordered)
            .buttonBorderShape(.capsule)
            .controlSize(.small)
            .fixedSize(horizontal: false, vertical: true)
            // The row's title after the action's, so that a list of "Delete" buttons is told apart.
            .accessibilityValue(Text(verbatim: row.title))
            .accessibilityIdentifier("rowAction.\(key).\(action.id)")
        } else {
            Menu {
                ForEach(row.actions) { action in
                    Button(role: action.isDestructive ? .destructive : nil) {
                        model.choose(action, on: row)
                    } label: {
                        Text(verbatim: action.title)
                    }
                }
            } label: {
                Image(systemName: "ellipsis.circle")
                    .font(.title3)
                    // The glyph stops growing at the first accessibility size: the 44 pt target is enough there.
                    .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                    .frame(minWidth: 44, minHeight: 44)
                    .contentShape(.rect)
            }
            .buttonStyle(.borderless)
            .accessibilityLabel(Text(L.Tabs.rowMore))
            .accessibilityValue(Text(verbatim: row.title))
            .accessibilityIdentifier("rowActions.\(key)")
        }
    }
}

/// The row's look; VoiceOver reads it as one element: title, subtitle, detail, badge.
private struct RowContent: View {
    let row: TabScreen.Row
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        AdaptiveHStack(alignment: .firstTextBaseline, spacing: 12) {
            if let emoji = row.emoji {
                Text(verbatim: emoji)
                    .font(.title2)
                    .accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: 2) {
                AdaptiveHStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(verbatim: row.title)
                        .font(.body)
                        .nameText()
                        .layoutPriority(1)
                    if let badge = row.badge {
                        TabBadgeView(badge: badge)
                    }
                }
                if let subtitle = row.subtitle {
                    Text(verbatim: subtitle)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if let detail = row.detail {
                Text(verbatim: detail)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(typeSize.isAccessibilitySize ? .leading : .trailing)
            }
        }
        .padding(.vertical, 2)
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
    }
}

/// A badge: its words in the tone's text colour on the tone's soft fill (the web's `--*-text` tokens).
struct TabBadgeView: View {
    let badge: TabScreen.Badge
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        Text(verbatim: badge.text)
            .font(.caption.weight(.semibold))
            .foregroundStyle(badge.tone.textColor)
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .background(badge.tone.fill, in: typeSize.isAccessibilitySize ? AnyShape(.rect(cornerRadius: 10)) : AnyShape(Capsule()))
            .fixedSize(horizontal: !typeSize.isAccessibilitySize, vertical: true)
    }
}

extension TabTone {
    /// The words' colour: the app's status colours for words, the accent, or secondary grey.
    var textColor: Color {
        switch self {
        case .neutral: Color(.secondaryLabel)
        case .accent: Color.accentColor
        case .success: Color.successText
        case .warning: Color.warningText
        case .danger: Color.dangerText
        }
    }

    /// The soft fill behind the words: the system colour of the tone, faint.
    var fill: Color {
        switch self {
        case .neutral: Color(.tertiarySystemFill)
        case .accent: Color.accentColor.opacity(0.14)
        case .success: Color.green.opacity(0.16)
        case .warning: Color.orange.opacity(0.18)
        case .danger: Color.red.opacity(0.14)
        }
    }
}
