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
    @State private var path: [RowPageRoute] = []

    init(item: ModuleTabItem, hub: ActiveHub, app: AppModel) {
        self.item = item
        _model = State(initialValue: ModuleTabModel(moduleID: item.id, label: item.label, hub: hub, app: app))
    }

    var body: some View {
        NavigationStack(path: $path) {
            ModuleTabScreen(model: model, item: item)
                .navigationTitle(Text(verbatim: model.screen?.title ?? item.label))
                .navigationBarTitleDisplayMode(.large)
                .toolbar { DemoBadgeItem() }
        }
        .onChange(of: item.label) { _, label in model.label = label }
        #if DEBUG
        .task { await ModuleTabDebug.openPage(model) { if path.isEmpty { path.append($0) } } }
        #endif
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
            .navigationDestination(for: RowPageRoute.self) { route in RowPageView(route: route, list: model) }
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
                            // The emoji column is there when any row of the section has an emoji, so the titles align.
                            let emojiColumn = section.rows.contains { $0.emoji != nil }
                            ForEach(section.rows) { row in
                                TabRowView(row: row, model: model, emojiColumn: emojiColumn)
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
            // An action with an icon is a round icon button (its title is what VoiceOver says); without, its title.
            if let symbol = action.symbol {
                Image(systemName: symbol)
                    .accessibilityLabel(Text(verbatim: action.title))
            } else {
                Text(verbatim: action.title)
            }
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

/// A row (the A3 look): an emoji column, the title in at most two lines, and a meta line under it: the detail first,
/// the subtitle, the badge, and at the trailing edge the people. A row with a page opens it with a tap and shows no
/// chevron nor "⋯"; a row with a link shows its host first; a row with actions and no page keeps a quiet "⋯". Swipe
/// actions and a context menu stay. An action's question comes from the row itself, so that on iOS 26 its popover
/// points at the row it acts on.
private struct TabRowView: View {
    let row: TabScreen.Row
    let model: ModuleTabModel
    let emojiColumn: Bool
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

    private var key: String { "\(row.section).\(row.id)" }

    /// The row's text: a link to its page, a button of its own when it has a link, else plain.
    @ViewBuilder private var content: some View {
        let look = RowContent(row: row, emojiColumn: emojiColumn)
            .accessibilityIdentifier("row.\(key)")
        if row.page {
            NavigationLink(value: RowPageRoute(section: row.section, row: row.id)) { look }
                .navigationLinkIndicatorVisibility(.hidden)
                .accessibilityHint(Text(L.Tabs.rowPageHint))
        } else if row.url != nil {
            Button { model.tap(row) } label: { look }
                .buttonStyle(.plain)
                .accessibilityAddTraits(.isLink)
                .accessibilityHint(Text(L.Tabs.linkHint))
        } else {
            look
        }
    }

    /// A quiet "⋯" trails the row that has actions and no page.
    @ViewBuilder private var withActions: some View {
        if row.actions.isEmpty || row.page {
            content
        } else {
            HStack(alignment: .top, spacing: 4) {
                content
                RowMoreMenu(row: row, model: model)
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

/// The quiet "⋯" of a row that has actions and no page: one menu with all of them (the swipe and the long press stay
/// as they are; this is the way a person finds them without knowing about either). It asks the row's question the same
/// way (`ModuleTabModel.choose`).
private struct RowMoreMenu: View {
    let row: TabScreen.Row
    let model: ModuleTabModel

    private var key: String { "\(row.section).\(row.id)" }

    var body: some View {
        Menu {
            ForEach(row.actions) { action in
                Button(role: action.isDestructive ? .destructive : nil) {
                    model.choose(action, on: row)
                } label: {
                    Text(verbatim: action.title)
                }
            }
        } label: {
            Image(systemName: "ellipsis")
                .font(.body)
                .foregroundStyle(.tertiary)
                // The glyph stops growing at the first accessibility size: the 44 pt target is enough there.
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                .frame(minWidth: 44, minHeight: 44)
                .contentShape(.rect)
        }
        .buttonStyle(.borderless)
        .tint(Color(.tertiaryLabel))
        .padding(.trailing, -10)
        .accessibilityLabel(Text(L.Tabs.rowMore))
        .accessibilityValue(Text(verbatim: row.title))
        .accessibilityIdentifier("rowActions.\(key)")
    }
}

/// The row's look; VoiceOver reads it as one element: title, detail, subtitle, badge and the people.
private struct RowContent: View {
    let row: TabScreen.Row
    let emojiColumn: Bool
    @Environment(\.dynamicTypeSize) private var typeSize
    @ScaledMetric(relativeTo: .title2) private var emojiScale: CGFloat = 1
    private var emojiWidth: CGFloat { 28 * emojiScale.tileFactor }

    private var hasMeta: Bool {
        row.detail != nil || row.subtitle != nil || row.badge != nil || !row.people.isEmpty
    }

    var body: some View {
        AdaptiveHStack(alignment: .top, spacing: 12) {
            if let emoji = row.emoji {
                Text(verbatim: emoji)
                    .font(.title2)
                    .frame(width: typeSize.isAccessibilitySize ? nil : emojiWidth)
                    .accessibilityHidden(true)
            } else if emojiColumn && !typeSize.isAccessibilitySize {
                Color.clear.frame(width: emojiWidth, height: 1)
            }
            VStack(alignment: .leading, spacing: 5) {
                Text(verbatim: row.title)
                    .font(.body)
                    .readableLineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
                if hasMeta { meta }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, 3)
        .contentShape(.rect)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: spoken))
    }

    /// The detail, the subtitle and the badge, the people at the trailing edge; stacked when they do not fit on a line
    /// (always from the accessibility sizes on).
    @ViewBuilder private var meta: some View {
        if typeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: 6) {
                facts
                if !row.people.isEmpty { PeopleChips(people: row.people) }
            }
        } else {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 6) {
                    facts
                    Spacer(minLength: 8)
                    if !row.people.isEmpty { PeopleChips(people: row.people) }
                }
                VStack(alignment: .leading, spacing: 6) {
                    facts
                    if !row.people.isEmpty { PeopleChips(people: row.people) }
                }
            }
        }
    }

    @ViewBuilder private var facts: some View {
        if row.detail != nil || row.subtitle != nil || row.badge != nil {
            HStack(spacing: 6) {
                if let detail = row.detail {
                    Text(verbatim: detail)
                        .font(.subheadline.weight(.semibold))
                        .monospacedDigit()
                }
                if let subtitle = row.subtitle {
                    Text(verbatim: subtitle)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .readableLineLimit(1)
                }
                if let badge = row.badge { TabBadgeView(badge: badge) }
            }
        }
    }

    /// What VoiceOver says: title, detail, subtitle, badge, then "For" and the people's names.
    private var spoken: String {
        var parts = [row.title]
        parts.append(contentsOf: [row.detail, row.subtitle, row.badge?.text].compactMap { $0 })
        if !row.people.isEmpty {
            parts.append(String(localized: L.Tabs.rowFor(row.people.map(\.name).formatted(.list(type: .and)))))
        }
        return parts.joined(separator: ", ")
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
