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
    /// Rows' pages and sections' pages.
    @State private var path = NavigationPath()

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
        .task { await ModuleTabDebug.openSection(model) { if path.isEmpty { path.append($0) } } }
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
    /// A row's tile zooms into its page.
    @Namespace private var zoom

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
            .navigationDestination(for: RowPageRoute.self) { route in
                RowPageView(route: route, list: model)
                    .navigationTransition(.zoom(sourceID: route.zoomID, in: zoom))
            }
            .navigationDestination(for: SectionPageRoute.self) { route in SectionPageView(route: route, model: model) }
            .environment(\.tabZoom, zoom)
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
                            // The leading column is there when any row of the section has a lead or an emoji, so the
                            // titles align.
                            let column = LeadColumn(section)
                            ForEach(section.shownRows) { row in
                                TabRowView(row: row, model: model, column: column)
                            }
                            if section.foldsRows {
                                ShowAllRow(section: section, column: column)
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
                // The glyph is the label colour on the glass circle; only a sheet's enabled ✓ uses the accent.
                Image(systemName: symbol)
                    .foregroundStyle(Color(.label))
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

extension EnvironmentValues {
    /// The namespace a row's tile zooms from into its page (`ModuleTabScreen`).
    @Entry var tabZoom: Namespace.ID?
}

extension RowPageRoute {
    /// The id a row's tile and its page's zoom share.
    var zoomID: String { "\(section).\(row)" }
}

/// A row (the polish's SPEC §2.1): its lead or emoji tile in the leading column, the title in at most two lines, and a
/// meta line under it: the detail, « · », the subtitle, the badge, and at the trailing edge the people as pills. What
/// a tap does follows `TabScreen.Row.routing`: its page, its link (the host first), its `tap` action, or the menu of
/// its actions, as the «⋯» opens it. The leading swipe holds the first plain action, the trailing one the destructive
/// actions; the context menu has them all. An action's question comes from the row itself, so that on iOS 26 its
/// popover points at the row it acts on.
struct TabRowView: View {
    let row: TabScreen.Row
    let model: ModuleTabModel
    let column: LeadColumn?
    @Environment(\.tabZoom) private var zoom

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

    private var look: some View {
        WholePointHeight { RowContent(row: row, column: column, zoom: row.page ? zoom : nil) }
            .accessibilityIdentifier("row.\(key)")
    }

    /// The row's text as what a tap does: a link to its page, a button for its link or its `tap`, the menu of its
    /// actions, or plain.
    @ViewBuilder private var content: some View {
        switch row.routing {
        case .page:
            NavigationLink(value: RowPageRoute(section: row.section, row: row.id)) { look }
                .navigationLinkIndicatorVisibility(.hidden)
                .accessibilityHint(Text(L.Tabs.rowPageHint))
        case .link:
            Button { model.tap(row) } label: { look }
                .buttonStyle(.plain)
                .accessibilityAddTraits(.isLink)
                .accessibilityHint(Text(L.Tabs.linkHint))
        case .tap(let action):
            Button { model.choose(action, on: row) } label: { look }
                .buttonStyle(.plain)
                .accessibilityAddTraits(.isButton)
        case .menu:
            // A tap anywhere on the row opens the same menu as its «⋯», anchored to the row.
            Menu { RowActionItems(row: row, model: model) } label: { look }
                .menuStyle(.button)
                .buttonStyle(.plain)
                .accessibilityHint(Text(L.Tabs.rowMenuHint))
        case .none:
            look
        }
    }

    /// The «⋯» trails a row that has actions and no page, link or sole tap.
    @ViewBuilder private var withMore: some View {
        if row.showsMore {
            HStack(alignment: .center, spacing: 4) {
                content
                RowMoreMenu(row: row, model: model)
            }
        } else {
            content
        }
    }

    private var rowBody: some View {
        withMore
            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                ForEach(row.trailingActions) { action in swipeButton(action).tint(.red) }
            }
            .swipeActions(edge: .leading, allowsFullSwipe: row.leadingRunsOnFullSwipe) {
                ForEach(row.leadingActions) { action in swipeButton(action).tint(Color.accentColor) }
            }
            .contextMenu {
                if !row.actions.isEmpty { RowActionItems(row: row, model: model) }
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
            ActionLabel(action: action)
        }
    }
}

/// An action's title with its icon when it has one (menus, swipes, page buttons).
struct ActionLabel: View {
    let action: TabScreen.Action

    var body: some View {
        if let symbol = action.symbol {
            Label { Text(verbatim: action.title) } icon: { Image(systemName: symbol) }
        } else {
            Text(verbatim: action.title)
        }
    }
}

/// A row's actions as menu items: the plain ones, a divider, then the destructive ones.
struct RowActionItems: View {
    let row: TabScreen.Row
    let model: ModuleTabModel

    var body: some View {
        let groups = row.menuActions
        ForEach(groups.plain) { action in item(action) }
        if !groups.plain.isEmpty && !groups.destructive.isEmpty { Divider() }
        ForEach(groups.destructive) { action in item(action) }
    }

    private func item(_ action: TabScreen.Action) -> some View {
        Button(role: action.isDestructive ? .destructive : nil) {
            model.choose(action, on: row)
        } label: {
            ActionLabel(action: action)
        }
    }
}

/// The «⋯» of a row that has actions and no page, link or sole tap: one menu with all of them (a tap on the row, the
/// swipe and the long press stay; this is the way a person sees there is more). It asks the row's question the same
/// way (`ModuleTabModel.choose`).
private struct RowMoreMenu: View {
    let row: TabScreen.Row
    let model: ModuleTabModel

    private var key: String { "\(row.section).\(row.id)" }

    var body: some View {
        Menu {
            RowActionItems(row: row, model: model)
        } label: {
            Image(systemName: "ellipsis")
                .font(.system(size: 17, weight: .medium))
                .foregroundStyle(Color.label2)
                // The glyph stops growing at the first accessibility size: the 44 pt target is enough there.
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                .frame(minWidth: 44, minHeight: 44)
                .contentShape(.rect)
        }
        .buttonStyle(.borderless)
        .padding(.trailing, -12)
        .accessibilityLabel(Text(L.Tabs.rowMore))
        .accessibilityValue(Text(verbatim: row.title))
        .accessibilityIdentifier("rowActions.\(key)")
    }
}

/// «Show all (N)» under a folded section's first rows: the body label lined up with the titles, the grey chevron, and
/// the section's own page behind it.
struct ShowAllRow: View {
    let section: TabScreen.Section
    let column: LeadColumn?
    @Environment(\.dynamicTypeSize) private var typeSize
    @ScaledMetric(relativeTo: .body) private var scale: CGFloat = 1

    var body: some View {
        NavigationLink(value: SectionPageRoute(section: section.id)) {
            HStack(spacing: 12) {
                if let column, !typeSize.isAccessibilitySize {
                    Color.clear.frame(width: column.side * scale.tileFactor, height: 1)
                }
                Text(L.Tabs.showAll(section.rows.count))
                    .font(.body)
                    .foregroundStyle(Color(.label))
                    .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
                    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
            }
        }
        .accessibilityIdentifier("showAll.\(section.id)")
    }
}

/// Its content, with the height rounded up to a whole point. A row of two text lines has a fractional height, and the
/// list then puts the next row's top between two pixels: a thin line of the list's own background shows between the
/// rows' fills, on top of the inset separator. The content's alignment guides (the separator's start) pass through.
private struct WholePointHeight: Layout {
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let content = subviews.first else { return .zero }
        let size = content.sizeThatFits(proposal)
        return CGSize(width: size.width, height: size.height.rounded(.up))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, anchor: .topLeading, proposal: ProposedViewSize(bounds.size))
    }

    func explicitAlignment(of guide: HorizontalAlignment, in bounds: CGRect, proposal: ProposedViewSize,
                           subviews: Subviews, cache: inout ()) -> CGFloat? {
        guard let content = subviews.first else { return nil }
        return bounds.minX + content.dimensions(in: ProposedViewSize(bounds.size))[guide]
    }
}

/// The row's look; VoiceOver reads it as one element: title, detail, subtitle, badge and the people.
struct RowContent: View {
    let row: TabScreen.Row
    let column: LeadColumn?
    /// The namespace the row's tile zooms from into its page; nil: no zoom.
    var zoom: Namespace.ID?
    @Environment(\.dynamicTypeSize) private var typeSize

    private var hasFacts: Bool { row.detail != nil || row.subtitle != nil || row.badge != nil }

    var body: some View {
        AdaptiveHStack(alignment: .center, spacing: 12) {
            if let column, row.lead != nil || row.emoji != nil || !typeSize.isAccessibilitySize {
                tile(column)
                    // Stacked above the title (accessibility sizes), the tile gets 8 pt more room under the card's top
                    // edge.
                    .padding(.top, typeSize.isAccessibilitySize ? 8 : 0)
            }
            VStack(alignment: .leading, spacing: 0) {
                Text(verbatim: row.title)
                    .font(.body)
                    .foregroundStyle(row.isCallToAction ? Color.accentColor : Color(.label))
                    .readableLineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
                if hasFacts || !row.people.isEmpty { meta }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            // The list's separator starts where the text starts.
            .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
        }
        .contentShape(.rect)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: spoken))
    }

    @ViewBuilder private func tile(_ column: LeadColumn) -> some View {
        let lead = RowLead(lead: row.lead, emoji: row.emoji, rowID: row.id, column: column)
        if let zoom {
            lead.matchedTransitionSource(id: RowPageRoute(section: row.section, row: row.id).zoomID, in: zoom)
        } else {
            lead
        }
    }

    /// The detail, the subtitle and the badge, the people at the trailing edge: 10 pt under the title, or a 24 pt line
    /// 12 pt under it when the row has people. Stacked when they do not fit on a line (always from the accessibility
    /// sizes on).
    @ViewBuilder private var meta: some View {
        if row.people.isEmpty {
            facts.padding(.top, 10)
        } else if typeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: 6) {
                facts
                PeopleChips(people: row.people)
            }
            .padding(.top, 10)
        } else {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 0) {
                    facts
                    Spacer(minLength: 8)
                    PeopleChips(people: row.people)
                }
                .frame(minHeight: 24)
                VStack(alignment: .leading, spacing: 8) {
                    facts
                    PeopleChips(people: row.people)
                }
            }
            .padding(.top, 12)
        }
    }

    @ViewBuilder private var facts: some View {
        if hasFacts {
            HStack(spacing: 6) {
                if row.detail != nil || row.subtitle != nil {
                    metaText
                        .font(.subheadline)
                        .foregroundStyle(Color.label2)
                        .readableLineLimit(1)
                        .truncationMode(.tail)
                }
                if let badge = row.badge { TabBadgeView(badge: badge) }
            }
        }
    }

    /// The detail (medium, tabular digits), « · » in the tertiary colour, the subtitle.
    private var metaText: Text {
        var joined = AttributedString()
        if let detail = row.detail {
            var d = AttributedString(detail)
            d.font = .subheadline.weight(.medium).monospacedDigit()
            joined.append(d)
        }
        if row.detail != nil, row.subtitle != nil {
            var dot = AttributedString(" · ")
            dot.foregroundColor = Color(.tertiaryLabel)
            joined.append(dot)
        }
        if let subtitle = row.subtitle { joined.append(AttributedString(subtitle)) }
        return Text(joined)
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

/// A badge: 12 pt semibold words in the tone's text colour on the tone's soft fill, a 17.3 pt capsule.
struct TabBadgeView: View {
    let badge: TabScreen.Badge
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        Text(verbatim: badge.text)
            .font(.caption.weight(.semibold))
            .foregroundStyle(badge.tone.textColor)
            .padding(.horizontal, 7)
            .padding(.vertical, 1.5)
            .background(badge.tone.fill, in: typeSize.isAccessibilitySize ? AnyShape(.rect(cornerRadius: 9)) : AnyShape(Capsule()))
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
