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
    /// This stack, for `OpenScreen`.
    @State private var stack = UUID()

    init(item: ModuleTabItem, hub: ActiveHub, app: AppModel) {
        self.item = item
        _model = State(initialValue: ModuleTabModel(moduleID: item.id, label: item.label, hub: hub, app: app))
    }

    var body: some View {
        NavigationStack(path: $path) {
            ModuleTabScreen(model: model, item: item)
                .toolbar { DemoBadgeItem() }
        }
        .environment(\.openScreen, OpenScreen(stack: stack) { path.append($0) })
        #if DEBUG
        .task { await ModuleTabDebug.openPage(model) { if path.isEmpty { path.append($0) } } }
        .task { await ModuleTabDebug.openSection(model) { if path.isEmpty { path.append($0) } } }
        #endif
    }
}

/// A module's screen pushed onto the Services stack ("Open" on its service's page, or a notification for a module
/// whose tab is not in the bar): the same `ModuleTabScreen` its tab shows (title, actions, rows, pages, refresh); only
/// the stack around it differs.
struct ModuleScreenPage: View {
    let id: String
    @Environment(ActiveHub.self) private var hub
    @Environment(AppModel.self) private var app

    var body: some View {
        // The tabs are known since the launch; a link that came before them waits with the tab bar's own read.
        if let item = hub.moduleScreens?.first(where: { $0.id == id }) {
            ModuleScreenContent(item: item, hub: hub, app: app)
        } else {
            WholeScreen(screen: .bar) { phase in
                List {
                    switch phase {
                    case .blank: EmptyView()
                    case .bars: TabBars(shape: hub.document(of: id).shape)
                    case .whole:
                        ContentUnavailableView {
                            Label { Text(L.Services.notFoundTitle) } icon: { Image(systemName: "questionmark.square.dashed") }
                        } description: {
                            Text(L.error(.notFound))
                        }
                        .padding(.top, 48)
                        .listRowBackground(Color.clear)
                    }
                }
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
    }
}

/// The tab's content: loading, the error state, the empty state or the list; its large title, its reads and its
/// actions, the document's own actions in the header and the form an action opens. The module's tab and its screen
/// pushed from Services both draw this one view.
private struct ModuleTabScreen: View {
    let model: ModuleTabModel
    let item: ModuleTabItem
    /// Pushed onto the Services stack, not the tab's own root: on screen while the Services tab is.
    var pushed = false
    @Environment(AppModel.self) private var app

    private var isSelected: Bool { app.tab == (pushed ? .services : .module(item.id)) }

    /// What the reading task depends on: it restarts when the tab is shown or hidden, or the module asks for another
    /// interval.
    private struct Plan: Equatable {
        var selected: Bool
        var seconds: Int
    }

    var body: some View {
        @Bindable var model = model
        // The title, the buttons and the rows come together (`ScreenPhase`).
        Gate(isWhole: model.screen != nil || model.loadError != nil, waitingSince: model.source.waitingSince) { phase in
            let isWhole = phase == .whole
            let screen = isWhole ? model.screen : nil
            let buttons = isWhole ? screen?.actions ?? [] : TabScreen(model.source.shape, label: "").actions
            content(phase)
                .navigationTitle(Text(verbatim: screen?.title ?? item.label))
                .toolbar {
                    // The buttons have their places from the first frame on, each keeps its own (a button that comes into
                    // the bar later is animated by the system whatever the screen does).
                    if !buttons.isEmpty {
                        ToolbarItemGroup(placement: .primaryAction) {
                            ForEach(Array(buttons.enumerated()), id: \.offset) { _, action in
                                DocumentActionButton(action: action, model: model, isBar: !isWhole)
                            }
                        }
                    }
                }
                .onChange(of: isSelected && isWhole, initial: true) { _, shows in model.source.shows(model, shows) }
        }
            .navigationBarTitleDisplayMode(.large)
            .onChange(of: item.label) { _, label in model.label = label }
            .refreshable { await model.reload() }
            .task(id: Plan(selected: isSelected, seconds: model.refreshAfter)) { await read() }
            // The app came back to the foreground (or the hub answers again): read at once, whatever the last read's age.
            .onHubRefresh { if isSelected { await model.load(force: true) } }
            // A confirmation closed, approved or denied: the module may have learned the decision, so this screen reads
            // again. A screen that is not in front reads again when it is shown next.
            .onChange(of: app.push.confirms.closedCount) {
                model.invalidate()
                if isSelected { model.readAfterEvent() }
            }
            .onChange(of: isSelected) {
                guard !isSelected else { return }
                model.cancelFollowUps()
                model.leaveForm()
            }
            .onDisappear { model.cancelFollowUps() }
            .errorAlert($model.error)
            .alert(Text(L.Tabs.linkTitle), isPresented: Binding(get: { model.linking != nil },
                                                               set: { if !$0 { model.linking = nil } }),
                   presenting: model.linking) { link in
                Button { model.show(link.url) } label: { Text(L.Tabs.linkOpen) }
                Button(role: .cancel) {} label: { Text(L.cancel) }
            } message: { link in
                Text(plain: L.Tabs.linkMessage(link.host))
            }
            .navigationDestination(for: RowPageRoute.self) { route in RowPageView(route: route, list: model) }
            .navigationDestination(for: SectionPageRoute.self) { route in SectionPageView(route: route, model: model) }
            .moduleForms(model)
            // A document export action's checklist; how an export ended, when it is more than a toast (a row's page
            // shows it from here too, as the link's question).
            .sheet(item: $model.exportList, onDismiss: { model.exportSheetClosed() }) { list in
                ExportChecklistSheet(model: list) { ids in await model.moveTicked(ids) }
            }
            .alert(Text(verbatim: model.exportNotice?.title ?? ""),
                   isPresented: Binding(get: { model.exportNotice != nil },
                                        set: { if !$0 { model.exportNotice = nil } }),
                   presenting: model.exportNotice) { _ in
                Button(role: .cancel) {} label: { Text(L.ok) }
            } message: { notice in
                Text(verbatim: notice.message ?? "")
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
        if seconds > 0 { await pace(every: .seconds(seconds)) { await model.load(force: true) } }
    }

    /// One list in every phase: what is in it changes, the list stays.
    private func content(_ phase: ScreenPhase) -> some View {
        ScrollViewReader { proxy in
            List {
                switch phase {
                case .blank: EmptyView()
                case .bars: TabBars(shape: model.source.shape)
                case .whole: loaded
                }
            }
            .listStyle(.insetGrouped)
            .accessibilityIdentifier(phase == .bars ? "tab.skeleton" : "tab.list")
            #if DEBUG
            .task { await ModuleTabDebug.scroll(model) { proxy.scrollTo("section.\($0)", anchor: .top) } }
            #endif
        }
    }

    @ViewBuilder private var loaded: some View {
        if let screen = model.screen {
            // What waits for the person: the module's card under the hub's own header, on the tab's list only.
            if let attention = screen.attention {
                Section {
                    AttentionCard(attention: attention, model: model)
                } header: {
                    Text(L.Tabs.attentionHeader)
                }
            }
            if screen.isEmpty {
                Section {
                    TabEmptyView(empty: screen.empty, symbol: item.symbol)
                        .padding(.top, screen.attention == nil ? 48 : 0)
                        .listRowBackground(Color.clear)
                }
            } else {
                ForEach(screen.sections) { section in
                    Section {
                        // The leading column is there when any row of the section has a lead or an emoji, so the titles
                        // align.
                        let column = LeadColumn(section)
                        ForEach(section.shownRows) { row in
                            TabRowView(row: row, model: model, column: column)
                        }
                        if section.foldsRows {
                            ShowAllRow(section: section, column: column)
                        }
                    } header: {
                        SectionHeader(section: section)
                    } footer: {
                        // A footer explains a state: it wraps in full and never hyphenates (R5).
                        if let footer = section.footer { Text(verbatim: footer).noHyphenation() }
                    }
                    .id("section.\(section.id)")
                }
            }
        } else if let error = model.loadError {
            Section {
                ErrorStateView(error: error) { Task { await model.reload() } }
                    .padding(.top, 48)
                    .listRowBackground(Color.clear)
            }
        }
    }
}

extension TabAction.Kind {
    /// The live session of a tap on its way to the viewer (`AppModel.openingLive`): the tapped control spins in place.
    func opens(_ target: LiveTarget?) -> Bool {
        if case .live(let session) = self { session == target?.session } else { false }
    }
}

extension View {
    /// The sheet of the forms that the rows and the buttons of a tab's page open. Each page that draws them has it: a form
    /// comes up over the page it was tapped on.
    func moduleForms(_ model: ModuleTabModel) -> some View {
        formSheet(model, closed: { wasSent in
            // A form was sent: read the document again, and twice more shortly after (the module may change it a moment
            // later). A form closed unsent changed nothing.
            if wasSent { model.readAfterEvent() }
        }, finish: { await model.finish($0) })
    }
}

/// One of the document's own actions, a button in the header: its form, or its question first, or sent at once. The
/// question comes from the button itself, so that its popover points at it.
private struct DocumentActionButton: View {
    let action: TabScreen.Action
    let model: ModuleTabModel
    /// The button's place, before the document.
    var isBar = false
    @Environment(AppModel.self) private var app

    private var spins: Bool { action.kind?.opens(app.openingLive) == true || model.spins(.document(action.id)) }
    private var asks: Bool { !isBar && model.confirmingDocument?.id == action.id }

    var body: some View {
        Button(role: action.isDestructive ? .destructive : nil) {
            model.chooseDocument(action)
        } label: {
            // An action with an icon is a round icon button (its title is what VoiceOver says); without, its title.
            if isBar {
                SkeletonBar(width: action.symbol == nil ? 52 : 18, height: action.symbol == nil ? 12 : 18)
            } else if let symbol = action.symbol {
                // The glyph is the label colour on the glass circle; only a sheet's enabled ✓ uses the accent.
                Image(systemName: symbol)
                    .foregroundStyle(Color(.label))
                    .spins(spins)
                    .accessibilityLabel(Text(verbatim: action.title))
            } else {
                Text(verbatim: action.title).spins(spins)
            }
        }
        .disabled(action.isHeld)
        .accessibilityHidden(isBar)
        .accessibilityIdentifier("docAction.\(action.id)")
        .question(isPresented: Binding(get: { asks }, set: { if !$0, asks { model.confirmingDocument = nil } })) {
            Question(message: action.confirm ?? "", action: action.title, destructive: action.isDestructive) {
                Task { await model.confirmDocument(action) }
            } cancel: {
                model.confirmingDocument = nil
            }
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
    @Environment(\.openScreen) private var openScreen
    @Environment(AppModel.self) private var app

    /// The live session or the form of one of its actions is on its way: its «⋯» spins, without one its tile (without that,
    /// its title).
    private var spins: Bool {
        guard app.openingLive != nil || model.formWait?.spins == true else { return false }
        return row.actions.contains {
            $0.kind?.opens(app.openingLive) == true
                || model.spins(TabActionRequest(section: row.section, row: row.id, action: $0.id))
        }
    }

    /// The question up is about this row.
    private var asks: Bool {
        guard let pending = model.confirming else { return false }
        return pending.row.section == row.section && pending.row.id == row.id
    }

    var body: some View {
        // The question is a 300 pt popover at the row it is about, which stays in sight (iD5).
        rowBody
            .question(isPresented: Binding(get: { asks }, set: { if !$0, asks { model.confirming = nil } })) {
                let pending = model.confirming
                return Question(message: pending?.action.confirm ?? "", action: pending?.action.title ?? "",
                                destructive: pending?.action.isDestructive ?? false) {
                    if let pending { Task { await model.confirm(pending) } }
                } cancel: {
                    model.confirming = nil
                }
            }
            // The pages of the rows on screen are read ahead, so a tap opens one whole.
            .onAppear { model.rowShown(row, true) }
            .onDisappear { model.rowShown(row, false) }
    }

    private var key: String { "\(row.section).\(row.id)" }

    private var look: some View {
        RowLook(row: row, column: column, spins: spins && !row.showsMore)
            // The list may move around it (an action's answer): its own words change at once, never through an ellipsis.
            .transaction(value: row) { $0.animation = nil }
            .accessibilityIdentifier("row.\(key)")
    }

    @ScaledMetric(relativeTo: .body) private var threeLines: CGFloat = RowGrid.threeLines
    @ScaledMetric(relativeTo: .body) private var titleLine: CGFloat = RowGrid.titleLine

    /// The row's text as what a tap does: a link to its page, a button for its link or its `tap`, the menu of its
    /// actions, or plain.
    @ViewBuilder private var content: some View {
        switch row.routing {
        case .page:
            if let openScreen {
                // The push waits a moment for the page (in memory: not at all), so it opens whole.
                Button { Task { await model.openPage(row) { openScreen.push($0) } } } label: { look }
                    .accessibilityHint(Text(L.Tabs.rowPageHint))
            } else {
                NavigationLink(value: RowPageRoute(section: row.section, row: row.id)) { look }
                    .navigationLinkIndicatorVisibility(.hidden)
                    .accessibilityHint(Text(L.Tabs.rowPageHint))
            }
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
            Menu { TitledRowActions(row: row, model: model) } label: { look }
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
            // Centred on a text block of up to three lines; from four on, on the title line: decided in the layout
            // pass that measures the text, so the «⋯» never moves in a second one.
            RowWithMore(threeLines: threeLines, titleLine: titleLine) {
                content
                RowMoreMenu(row: row, model: model, spins: spins)
            }
            // The separator runs to the list's trailing inset, as on rows without «⋯».
            .alignmentGuide(.listRowSeparatorTrailing) { $0[.trailing] }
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
        .disabled(action.isHeld)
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
        .disabled(action.isHeld)
    }
}

/// A row's menu with the row's title on top (iD7), so the row it acts on is named even where the menu covers it.
struct TitledRowActions: View {
    let row: TabScreen.Row
    let model: ModuleTabModel

    var body: some View {
        Section {
            RowActionItems(row: row, model: model)
        } header: {
            Text(verbatim: row.title)
        }
    }
}

/// The «⋯» of a row that has actions and no page, link or sole tap: one menu with all of them (a tap on the row, the
/// swipe and the long press stay; this is the way a person sees there is more). It asks the row's question the same
/// way (`ModuleTabModel.choose`).
private struct RowMoreMenu: View {
    let row: TabScreen.Row
    let model: ModuleTabModel
    let spins: Bool

    private var key: String { "\(row.section).\(row.id)" }

    var body: some View {
        Menu {
            TitledRowActions(row: row, model: model)
        } label: {
            Image(systemName: "ellipsis")
                .font(.system(size: 17, weight: .medium))
                .foregroundStyle(Color.label2)
                .spins(spins)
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

/// A row's place before it is known (`TabBars`), with the room of its «⋯».
struct TabRowBars: View {
    /// A row of stand-ins.
    let row: TabScreen.Row
    let column: LeadColumn?
    @ScaledMetric(relativeTo: .body) private var threeLines: CGFloat = RowGrid.threeLines
    @ScaledMetric(relativeTo: .body) private var titleLine: CGFloat = RowGrid.titleLine

    var body: some View {
        if row.showsMore {
            RowWithMore(threeLines: threeLines, titleLine: titleLine) {
                RowLook(row: row, column: column)
                Color.clear.frame(width: 44, height: 44).padding(.trailing, -12)
            }
        } else {
            RowLook(row: row, column: column)
        }
    }
}

/// «Show all (N)» under a folded section's first rows: the body label lined up with the titles, the grey chevron, and
/// the section's own page behind it.
struct ShowAllRow: View {
    let section: TabScreen.Section
    let column: LeadColumn?
    @Environment(\.dynamicTypeSize) private var typeSize
    @ScaledMetric(relativeTo: .body) private var scale: CGFloat = 1
    @Environment(\.drawsBars) private var drawsBars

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
        .navigationLinkIndicatorVisibility(drawsBars ? .hidden : .automatic)
        .accessibilityIdentifier("showAll.\(section.id)")
    }
}

/// What a row draws: its content at a whole point's height.
private struct RowLook: View {
    let row: TabScreen.Row
    let column: LeadColumn?
    var spins = false

    var body: some View { WholePointHeight { RowContent(row: row, column: column, spins: spins) } }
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

/// A row's text and its «⋯» (44 pt), 4 pt apart: the «⋯» is centred on a text block of up to three lines and sits on
/// the title line (its middle at `titleLine`) from four lines on (R1). One pass: the text is measured, then both are
/// placed. The text's separator guide passes through.
struct RowWithMore: Layout {
    let threeLines: CGFloat
    let titleLine: CGFloat
    private let spacing: CGFloat = 4

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let (text, more) = sizes(proposal, subviews)
        return CGSize(width: text.width + spacing + more.width, height: height(text, more))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard subviews.count == 2 else { return }
        let (text, more) = sizes(ProposedViewSize(bounds.size), subviews)
        let height = height(text, more)
        let pins = text.height > threeLines
        let textY = pins ? 0 : (height - text.height) / 2
        subviews[0].place(at: CGPoint(x: bounds.minX, y: bounds.minY + textY), anchor: .topLeading,
                          proposal: ProposedViewSize(text))
        let moreY = pins ? titleLine - more.height / 2 : (height - more.height) / 2
        subviews[1].place(at: CGPoint(x: bounds.minX + text.width + spacing, y: bounds.minY + moreY),
                          anchor: .topLeading, proposal: ProposedViewSize(more))
    }

    func explicitAlignment(of guide: HorizontalAlignment, in bounds: CGRect, proposal: ProposedViewSize,
                           subviews: Subviews, cache: inout ()) -> CGFloat? {
        guard guide == .listRowSeparatorLeading, let text = subviews.first else { return nil }
        let size = sizes(ProposedViewSize(bounds.size), subviews).text
        return bounds.minX + text.dimensions(in: ProposedViewSize(size))[guide]
    }

    private func sizes(_ proposal: ProposedViewSize, _ subviews: Subviews) -> (text: CGSize, more: CGSize) {
        guard subviews.count == 2 else { return (.zero, .zero) }
        let more = subviews[1].sizeThatFits(.unspecified)
        let width = proposal.width.map { max(0, $0 - more.width - spacing) }
        let text = subviews[0].sizeThatFits(ProposedViewSize(width: width, height: nil))
        return (CGSize(width: width ?? text.width, height: text.height), more)
    }

    /// Centred: the taller of the two. On the title line: the «⋯» may reach above the text's top by up to half its
    /// height less the title line, as the old stack's negative padding did, so only what is below counts.
    private func height(_ text: CGSize, _ more: CGSize) -> CGFloat {
        text.height > threeLines ? max(text.height, titleLine + more.height / 2) : max(text.height, more.height)
    }
}

/// Where a row's leading and trailing elements sit (R1): centred on a text block of up to three lines, on the title
/// line from four lines on.
enum RowGrid {
    /// Between the tallest text block of three lines at the default size (a two-line title and the people's 24 pt line
    /// 12 pt under it: 80) and the shortest of four (a title and three meta lines: 92).
    static let threeLines: CGFloat = 86
    /// The middle of the title's first line at the default size.
    static let titleLine: CGFloat = 11
}

extension VerticalAlignment {
    private enum RowLeadAlignment: AlignmentID {
        static func defaultValue(in d: ViewDimensions) -> CGFloat { d[VerticalAlignment.center] }
    }

    /// The row's lead: the text block's middle, or its title line (`RowGrid`).
    static let rowLead = VerticalAlignment(RowLeadAlignment.self)
}

/// The row's look; VoiceOver reads it as one element: title, detail, subtitle, badge and the people.
struct RowContent: View {
    let row: TabScreen.Row
    let column: LeadColumn?
    /// A spinner in the tile's place, or the title's in a row without one.
    var spins = false
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.drawsBars) private var drawsBars
    @ScaledMetric(relativeTo: .body) private var threeLines: CGFloat = RowGrid.threeLines
    @ScaledMetric(relativeTo: .body) private var scale: CGFloat = 1

    /// Half the leading tile as drawn (its frame is 4 pt shorter above and below, `RowLead`).
    private var tileHalf: CGFloat { (column?.side ?? 30) / 2 * scale.tileFactor }

    private var hasFacts: Bool { row.detail != nil || row.subtitle != nil || row.badge != nil }

    private var titleColor: Color {
        if row.isCallToAction { return Color.accentColor }
        if row.isDangerAction { return Color.dangerText }
        return Color(.label)
    }

    var body: some View {
        AdaptiveHStack(alignment: .rowLead, spacing: 12) {
            if let column, row.lead != nil || row.emoji != nil || !typeSize.isAccessibilitySize {
                RowLead(lead: row.lead, emoji: row.emoji, rowID: row.id, column: column)
                    .spins(spins)
                    // Stacked above the title (accessibility sizes), the tile gets 8 pt more room under the card's top
                    // edge.
                    .padding(.top, typeSize.isAccessibilitySize ? 8 : 0)
            }
            VStack(alignment: .leading, spacing: 0) {
                Text(verbatim: row.title)
                    .font(.body)
                    .foregroundStyle(titleColor)
                    .readableLineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
                    .spins(spins && (column == nil || row.lead == nil && row.emoji == nil))
                if hasFacts || !row.people.isEmpty { meta }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            // The list's separator starts where the text starts.
            .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
            // Up to three lines the tile centres on the text; from four its top is the title's top (its middle half a
            // tile under it), with no inset of its own.
            .alignmentGuide(.rowLead) { [threeLines, tileHalf] in
                $0.height > threeLines ? tileHalf : $0[VerticalAlignment.center]
            }
            // A row with a link ends with the open glyph, never «⋯» (R7).
            if row.hasLink, !row.page, !typeSize.isAccessibilitySize {
                Image(systemName: "arrow.up.forward")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(.tertiary)
                    .opacity(drawsBars ? 0 : 1)
                    .alignmentGuide(.rowLead) { $0[VerticalAlignment.center] }
                    .accessibilityHidden(true)
            }
        }
        .contentShape(.rect)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: spoken))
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
                    facts.fixedSize()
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

    /// The meta line (R3, R4): it breaks only before a «·» and never starts a line with one; the badge wraps whole
    /// before anything is cut. An ordinary line takes at most three lines; a status or error line wraps in full and
    /// never hyphenates (R5).
    @ViewBuilder private var facts: some View {
        if hasFacts {
            let line = MetaLine(parts: MetaPart.of(detail: row.detail, subtitle: row.subtitle, badge: row.badge),
                                maxLines: row.isStatusLine || typeSize.isAccessibilitySize ? nil : 3)
                .font(.subheadline)
                .foregroundStyle(Color.label2)
            if row.isStatusLine { line.noHyphenation() } else { line }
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

/// A badge (UI0 §1.8, P2): 12 pt semibold words in the tone's text colour on the tone's tint, a capsule 17 pt tall with
/// 7 pt at its sides; one line, never cut and never shrunk (it wraps as a whole, R4).
struct TabBadgeView: View {
    let badge: TabScreen.Badge
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.drawsBars) private var drawsBars

    var body: some View {
        Text(verbatim: badge.text)
            .font(.caption.weight(.semibold))
            .foregroundStyle(badge.tone.textColor)
            .lineLimit(typeSize.isAccessibilitySize ? nil : 1)
            .padding(.horizontal, 7)
            .padding(.vertical, 1.5)
            .background(drawsBars ? Color.clear : badge.tone.fill, in: typeSize.isAccessibilitySize ? AnyShape(.rect(cornerRadius: 9)) : AnyShape(Capsule()))
            .fixedSize(horizontal: !typeSize.isAccessibilitySize, vertical: true)
    }
}

extension TabTone {
    /// The words' colour (UI0 §1.8): `--label-2` for neutral, `--accent-tinted`, and the status colours for words.
    var textColor: Color {
        switch self {
        case .neutral: Color.label2
        case .accent: Color.accentTinted
        case .success: Color.successText
        case .warning: Color.warningText
        case .danger: Color.dangerText
        }
    }

    /// The tint behind the words: `--fill`, the accent tint (12 % light, 18 % dark), the status colours at 15 %.
    var fill: Color {
        switch self {
        case .neutral: Color(.tertiarySystemFill)
        case .accent: Color.accentTint
        case .success: Color.hub(light: 0x34C759, dark: 0x30D158, lightAlpha: 0.15, darkAlpha: 0.15)
        case .warning: Color.hub(light: 0xFF9500, dark: 0xFF9F0A, lightAlpha: 0.15, darkAlpha: 0.15)
        case .danger: Color.hub(light: 0xFF3B30, dark: 0xFF453A, lightAlpha: 0.15, darkAlpha: 0.15)
        }
    }
}
