import HubKit
import Observation
import SwiftUI

// A row's own page (the tab redesign's screen 2, the polish's SPEC §2.2): a pushed screen opened by a tap on a row that
// has `page`. It draws the header (a 64 pt tile with the lead or the emoji, the title in large bold, the subtitle, a
// badge), the actions as 50 pt glass buttons (the first tinted with the accent when it is a plain action, the others
// neutral), the page's blocks (facts, text, people) as cards, and each destructive action as a card row of its own at
// the bottom. An action posts as a row's action does; while it runs its button spins and the others wait (none
// dims); its answer refreshes the list behind and the page in one commit, or the screen goes back when the row is
// gone (404).
//
// «Screen = one frame»: the screen is one value, `RowPageModel.phase`, and the body and the toolbar are both drawn from
// it. A page in memory (`ModuleTabModel.pages`) opens `ready`, whole, «Edit» included. A cold one opens with the row's
// own header (`preview`), shows the skeleton of the section's last page shape after 150 ms for at least 300 ms
// (`skeleton`), and then the page in one frame. A page read again changes in place; a change of its structure waits
// while the person is busy on it (a question, a form, an action).

/// Where a pushed page is: the row's section and id.
struct RowPageRoute: Hashable {
    let section: String
    let row: String
}

/// What the list's row already says about its page: the header of a cold page.
struct RowPreview: Equatable {
    var title: String
    var emoji: String?
    var lead: TabLead.Drawable?
    var badge: TabScreen.Badge?

    init(_ row: TabScreen.Row) {
        title = row.title
        emoji = row.emoji
        lead = row.lead
        badge = row.badge
    }
}

@Observable
@MainActor
final class RowPageModel {
    /// What the screen shows; the body and the toolbar are drawn from it alone.
    enum Phase: Equatable {
        /// A cold page's first 150 ms: the row's header, nothing else.
        case preview
        /// A cold page still on its way: the header and the skeleton (at least 300 ms).
        case skeleton
        /// The page. A refresh stays here.
        case ready(TabPage)
        /// The first read failed (`loadError`); nothing was ever shown.
        case failed

        var name: String {
            switch self {
            case .preview: "preview"
            case .skeleton: "skeleton"
            case .ready: "ready"
            case .failed: "failed"
            }
        }
    }

    let moduleID: String
    let route: RowPageRoute
    /// The list behind: it takes each answer's document, keeps the pages and makes the forms.
    let list: ModuleTabModel
    private let hub: ActiveHub
    private let language: String
    /// The row's header, for a cold page.
    let preview: RowPreview?
    /// The skeleton's shape: the last page seen in this section.
    let shape: PageShape

    private(set) var phase: Phase {
        didSet {
            guard phase.name != oldValue.name else { return }
            phases.append((phase.name, .now))
            FlickerProbe.phase("rowPage", phase.name)
        }
    }
    /// Every phase the screen went through, with when (tests read it).
    @ObservationIgnored private(set) var phases: [(String, ContinuousClock.Instant)] = []
    /// The page on screen; nil before it.
    var page: TabPage? {
        if case .ready(let page) = phase { return page }
        return nil
    }
    private(set) var loadError: (any Error)?
    /// The row is gone for the person (404): the screen goes back.
    private(set) var gone = false
    var error: (any Error)?
    /// An action waiting for the person's yes.
    var confirming: TabScreen.Action? { didSet { applyHeldIfIdle() } }
    /// The form "Edit" or an action opened.
    var openForm: ModuleFormModel? { didSet { applyHeldIfIdle() } }
    /// The action being sent: its button spins, and the others wait.
    private(set) var running: String? { didSet { applyHeldIfIdle() } }
    /// A page read again whose structure changed while the person was busy: shown once they are not.
    @ObservationIgnored private var held: TabPage?
    /// When the skeleton appeared.
    @ObservationIgnored private var skeletonAt: ContinuousClock.Instant?

    private var key: PageStore.Key { PageStore.Key(section: route.section, row: route.row) }

    init(route: RowPageRoute, list: ModuleTabModel, language: String = AppLanguage.tag) {
        self.route = route
        self.list = list
        moduleID = list.moduleID
        hub = list.hub
        self.language = language
        preview = list.screen?.row(section: route.section, row: route.row).map(RowPreview.init)
        shape = list.shapes[route.section] ?? .unknown
        let held = list.pages.entry(PageStore.Key(section: route.section, row: route.row))?.page
        phase = held.map(Phase.ready) ?? .preview
        phases = [(phase.name, .now)]
    }

    /// The first phase was recorded (`start`, once per screen: SwiftUI may make a view's model more than once).
    @ObservationIgnored private var started = false

    /// The screen came up: a cold page shows its skeleton after 150 ms while it is read; a page in memory is read
    /// again only when it is not fresh.
    func start() async {
        if !started {
            started = true
            FlickerProbe.phase("rowPage", phase.name)
            if let page { list.remember(page, section: route.section) }
        }
        guard phase == .preview else {
            if !list.pages.isFresh(key) { await load() }
            return
        }
        async let read: Void = load()
        try? await Task.sleep(for: ScreenTiming.threshold)
        if phase == .preview, !Task.isCancelled {
            skeletonAt = .now
            phase = .skeleton
        }
        await read
    }

    private var isLoading = false
    /// A read was asked for while one ran: it runs once more when that one ends, so the last word is the newest.
    private var rereadRequested = false

    /// Reads the page (with the rev held: an unchanged page costs no bytes and draws nothing). A page that is gone
    /// ends the screen; a failed read keeps what is shown. Reads never overlap.
    func load() async {
        guard !isLoading else {
            rereadRequested = true
            return
        }
        isLoading = true
        defer { isLoading = false }
        repeat {
            rereadRequested = false
            await fetch()
        } while rereadRequested && !Task.isCancelled
    }

    private func fetch() async {
        do {
            switch try await list.pages.load(key, fingerprint: list.fingerprint(key)) {
            case .page(let entry):
                await show(entry.page, quietly: true)
                loadError = nil
            case .gone:
                gone = true
            }
        } catch is CancellationError {
        } catch let error as HubError where error.isConnectivity {
            if page == nil { fail(error) }
        } catch {
            if page == nil { fail(error) } else { self.error = error }
        }
    }

    private func fail(_ error: any Error) {
        loadError = error
        phase = .failed
    }

    /// Shows a page. From the skeleton: once it has been up 300 ms. In place: nothing when it is the same; words at
    /// once, unanimated; a new structure (`quietly`, a refresh) waits while the person is busy on the page.
    private func show(_ fresh: TabPage, quietly: Bool) async {
        if phase == .skeleton, let skeletonAt {
            let hold = ScreenTiming.remainingHold(shownFor: skeletonAt.duration(to: .now))
            if hold > .zero { try? await Task.sleep(for: hold) }
        }
        guard fresh != page else { return }
        if quietly, let page, page.structure != fresh.structure, isBusy {
            held = fresh
            return
        }
        commit(fresh)
    }

    private func commit(_ fresh: TabPage) {
        held = nil
        // A page on screen whose «Edit» arrives only now: the toolbar came after its content.
        if let page, page.edit?.form == nil, fresh.edit?.form != nil { FlickerProbe.toolbarLate("rowPage") }
        list.remember(fresh, section: route.section)
        var still = Transaction()
        still.disablesAnimations = true
        withTransaction(still) { phase = .ready(fresh) }
    }

    /// The toolbar's «Edit»: the page's, in the same commit as the page's body (`mockups/02`); none while cold.
    var editTitle: String? {
        guard case .ready(let page) = phase, page.edit?.form != nil else { return nil }
        return page.edit?.title
    }

    private var isBusy: Bool { confirming != nil || openForm != nil || running != nil }

    private func applyHeldIfIdle() {
        guard let held, !isBusy else { return }
        commit(held)
    }

    /// "Edit" at the top right: the page's `edit` form.
    func edit() {
        guard let edit = page?.edit, let form = edit.form else { return }
        openForm = list.makeForm(form, title: edit.title,
                                 opener: TabActionRequest(section: route.section, row: route.row, action: edit.id))
    }

    /// The person chose a button: what the app does itself (copy, a link, a live session), else its form, else its
    /// question first when it has one, else it is sent.
    func choose(_ action: TabAction) {
        // While one runs the others wait, without dimming: only the pressed button changes.
        guard running == nil, !action.held else { return }
        let screen = TabScreen.Action(action)
        if let kind = screen.kind {
            list.run(kind, title: screen.title,
                     opener: TabActionRequest(section: route.section, row: route.row, action: action.id))
        } else if let form = screen.form {
            openForm = list.makeForm(form, title: screen.title,
                                     opener: TabActionRequest(section: route.section, row: route.row, action: action.id))
        } else if screen.confirm != nil {
            confirming = screen
        } else {
            Task { await perform(action.id) }
        }
    }

    /// «Yes» of the question.
    func confirm(_ action: TabScreen.Action) async {
        if confirming?.id == action.id { confirming = nil }
        await perform(action.id)
    }

    private func perform(_ id: String) async {
        guard running == nil else { return }
        running = id
        defer { running = nil }
        let request = TabActionRequest(section: route.section, row: route.row, action: id)
        let context = list.confirmContext()
        let withPage = hub.document?.tabActionPage == true
        do {
            let result = try await hub.call { [moduleID, language] in
                try await $0.tabAction(moduleID: moduleID, language: language, request, page: withPage)
            }
            await answered(result, context: context)
        } catch is CancellationError {
        } catch let error as HubError where error.code == .actionRefused {
            self.error = error
            await load()
        } catch {
            self.error = error
        }
    }

    /// An answer: the list's document and the page change in one commit (the page the answer carries; without one,
    /// the page is read as before), then its confirmation, viewer or toast.
    private func answered(_ result: TabActionResult, context: ConfirmCenter.AnswerContext?) async {
        let readList = list.keepAnswer(result)
        if let fresh = result.page {
            list.pages.keep(fresh, rev: result.pageRev, for: key, fingerprint: list.fingerprint(key))
            commit(fresh)
        } else if result.pageGone {
            list.pages.drop(key)
            gone = true
        }
        if readList { await list.load(force: true) }
        if result.page == nil && !result.pageGone { await load() }
        await list.announce(result, context: context)
    }

    /// A form's sheet ended: the module's answer refreshes the list and the page; a row gone meanwhile goes back.
    func finish(_ outcome: ModuleFormModel.Outcome) async {
        switch outcome {
        case .done(let result):
            let context = openForm?.answerContext
            openForm = nil
            await answered(result, context: context)
        case .gone(let error):
            openForm = nil
            self.error = error
            await load()
        case .stays:
            break
        }
    }
}

struct RowPageView: View {
    let list: ModuleTabModel
    @State private var model: RowPageModel
    @Environment(\.dismiss) private var dismiss

    init(route: RowPageRoute, list: ModuleTabModel) {
        self.list = list
        _model = State(initialValue: RowPageModel(route: route, list: list))
    }

    var body: some View {
        @Bindable var model = model
        Group {
            switch model.phase {
            case .ready(let page):
                RowPageContent(page: page, model: model)
            case .preview, .skeleton:
                RowPageSkeleton(preview: model.preview, shape: model.shape, rowID: model.route.row,
                                showsBody: model.phase == .skeleton)
            case .failed:
                ErrorStateView(error: model.loadError ?? HubError.unreachable()) { Task { await model.load() } }
            }
        }
        .background(Color(.systemGroupedBackground))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .toolbar {
            // The page's «Edit», drawn from the same phase as the body: it commits with it, never after.
            if let title = model.editTitle {
                ToolbarItem(placement: .primaryAction) {
                    Button { model.edit() } label: { Text(verbatim: title) }
                        .accessibilityIdentifier("page.edit")
                }
            }
        }
        .task { await model.start() }
        .onHubRefresh { await model.load() }
        .onChange(of: model.gone) { _, gone in if gone { dismiss() } }
        .errorAlert($model.error)
        .sheet(item: $model.openForm) { form in
            ModuleFormSheet(form: form) { outcome in await model.finish(outcome) }
        }
        // A link (R9) and its host's question are the tab's: the list behind presents them.
        #if DEBUG
        .task { await ModuleTabDebug.stagePage(model) }
        #endif
    }
}

/// A page's header: the 64 pt tile (the lead, else the emoji on the list's neutral tile; none without either), the
/// title in large bold, the subtitle and the badge. A cold page draws it from the row (`subtitle` a placeholder bar).
private struct PageHeader: View {
    let title: String
    let subtitle: String?
    let lead: TabLead.Drawable?
    let emoji: String?
    let badge: TabScreen.Badge?
    let rowID: String
    /// A cold page: the subtitle's line is a placeholder.
    var subtitlePlaceholder = false
    @ScaledMetric(relativeTo: .body) private var tileScale: CGFloat = 1
    @ScaledMetric(relativeTo: .title2) private var titleSize: CGFloat = 24

    var body: some View {
        AdaptiveHStack(alignment: .center, spacing: 16) {
            tile
            VStack(alignment: .leading, spacing: 0) {
                Text(verbatim: title)
                    .font(.system(size: titleSize, weight: .bold))
                    .textSelection(.enabled)
                    .accessibilityAddTraits(.isHeader)
                    .accessibilityIdentifier("page.title")
                if let subtitle {
                    // A page's subtitle wraps in full and never hyphenates (R5).
                    Text(verbatim: subtitle)
                        .font(.subheadline)
                        .foregroundStyle(Color.label2)
                        .noHyphenation()
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.top, 3)
                } else if subtitlePlaceholder {
                    // The page's subtitle may differ from the row's: a bar, never a text that changes.
                    SkeletonBar(width: 132)
                        .frame(height: 20)
                        .padding(.top, 3)
                        .accessibilityHidden(true)
                }
                if let badge {
                    TabBadgeView(badge: badge)
                        .padding(.top, 6)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 20)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var tile: some View {
        let side = 64 * tileScale.tileFactor
        if let lead {
            LeadTile(lead: lead, rowID: rowID, side: side, onCard: false)
                .accessibilityHidden(true)
        } else if let emoji {
            Text(verbatim: emoji)
                .font(.system(size: 38 * tileScale.tileFactor))
                .frame(width: side, height: side)
                .background {
                    let shape = RoundedRectangle(cornerRadius: 16 * tileScale.tileFactor, style: .continuous)
                    ZStack {
                        shape.fill(Color(.secondarySystemGroupedBackground))
                        shape.fill(Color(.tertiarySystemFill))
                    }
                }
                .accessibilityHidden(true)
        }
    }
}

/// A cold page (`mockups/02`, variant A): the row's real header, then (`showsBody`) the section's last page shape as
/// still bars on the page's own shapes: the 50 pt glass capsules, the cards with their 52 pt lines and separators, the
/// destructive rows; so the page replaces it in one frame with nothing moving.
private struct RowPageSkeleton: View {
    let preview: RowPreview?
    let shape: PageShape
    let rowID: String
    let showsBody: Bool

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                PageHeader(title: preview?.title ?? "Placeholder title", subtitle: nil, lead: preview?.lead,
                           emoji: preview?.emoji, badge: preview?.badge, rowID: rowID,
                           subtitlePlaceholder: shape.hasSubtitle)
                    .redacted(reason: preview == nil ? .placeholder : [])
                if showsBody {
                    if shape.plainButtons > 0 {
                        VStack(spacing: 10) {
                            ForEach(0..<shape.plainButtons, id: \.self) { i in
                                SkeletonBar(width: [128, 84, 104][i % 3])
                                    .frame(maxWidth: .infinity, minHeight: 50)
                                    .glassEffect(.regular, in: .capsule)
                            }
                        }
                        .padding(.horizontal, 20)
                        .padding(.top, 24)
                    }
                    ForEach(Array(shape.blocks.enumerated()), id: \.offset) { i, block in
                        SkeletonCard(block: block, index: i)
                            .padding(.top, block.titled ? 27 : 20)
                    }
                    ForEach(0..<shape.destructive, id: \.self) { _ in
                        SkeletonBar(width: 104)
                            .frame(maxWidth: .infinity, minHeight: 52)
                            .background(Color(.secondarySystemGroupedBackground),
                                        in: .rect(cornerRadius: 26, style: .continuous))
                            .padding(.horizontal, 20)
                            .padding(.top, 32)
                    }
                }
            }
            .padding(.top, 18)
            .padding(.bottom, 32)
        }
        .scrollDisabled(true)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(Text(L.loading))
        .accessibilityIdentifier(showsBody ? "page.skeleton" : "page.preview")
    }
}

/// A card of the skeleton: its header's bar, and its lines as a label bar and a value bar on a 52 pt row each.
private struct SkeletonCard: View {
    let block: PageShape.Block
    let index: Int

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if block.titled {
                SkeletonBar(width: SkeletonWidths.header(index))
                    .padding(.horizontal, 40)
                    .padding(.bottom, 12)
            }
            VStack(spacing: 0) {
                ForEach(0..<block.lines, id: \.self) { line in
                    if line > 0 { Divider().padding(.horizontal, 20) }
                    HStack(spacing: 12) {
                        SkeletonBar(width: block.kind == "facts" ? [96, 168, 120][line % 3] : [240, 180, 210][line % 3])
                        Spacer(minLength: 0)
                        if block.kind == "facts" { SkeletonBar(width: [150, 34, 72][line % 3]) }
                    }
                    .frame(minHeight: 52)
                    .padding(.horizontal, 20)
                }
            }
            .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 26, style: .continuous))
            .padding(.horizontal, 20)
        }
        .accessibilityHidden(true)
    }
}

/// The page's header, its buttons, its blocks and its destructive actions.
private struct RowPageContent: View {
    let page: TabPage
    let model: RowPageModel

    private var blocks: [TabBlock] { Array(page.blocks.prefix(TabLimits.maxBlocks)).filter(\.isDrawable) }
    private var plain: [TabAction] { page.actions.filter { $0.style != .destructive } }
    private var destructive: [TabAction] { page.actions.filter { $0.style == .destructive } }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                PageHeader(title: page.title, subtitle: page.subtitle, lead: page.lead?.drawable, emoji: page.emoji,
                           badge: page.badge.map { TabScreen.Badge(text: $0.text, tone: $0.tone) },
                           rowID: model.route.row)
                if !plain.isEmpty {
                    VStack(spacing: 10) {
                        ForEach(Array(plain.enumerated()), id: \.element.id) { index, action in
                            PageButton(action: action, tinted: index == 0 && page.tintsFirstAction, model: model)
                                .modifier(PageQuestion(action: action, model: model))
                        }
                    }
                    .padding(.horizontal, 20)
                    .padding(.top, 24)
                }
                // Keyed by kind and title, never by position: an inserted block keeps the others as they are.
                ForEach(TabBlock.keyed(blocks)) { keyed in
                    BlockCard(block: keyed.item)
                        .padding(.top, keyed.item.title == nil ? 20 : 27)
                }
                ForEach(destructive) { action in
                    PageDangerRow(action: action, model: model)
                        .padding(.top, 32)
                        .modifier(PageQuestion(action: action, model: model))
                }
            }
            .padding(.top, 18)
            .padding(.bottom, 32)
        }
        .accessibilityIdentifier("page.scroll")
    }
}

/// One card of a page, under its header when it has one (the list's section header look).
private struct BlockCard: View {
    let block: TabBlock
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let title = block.title {
                Text(verbatim: title)
                    .font(.headline)
                    .foregroundStyle(Color.label2)
                    .padding(.horizontal, 40)
                    .padding(.bottom, 9)
                    .accessibilityAddTraits(.isHeader)
            }
            card
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 26, style: .continuous))
                .padding(.horizontal, 20)
        }
    }

    @ViewBuilder private var card: some View {
        switch block.kind {
        case .text:
            Text(verbatim: block.text ?? "")
                .font(.body)
                .lineSpacing(3)
                .textSelection(.enabled)
                .padding(.horizontal, 20)
                .padding(.vertical, 15)
        case .facts:
            VStack(spacing: 0) {
                ForEach(block.keyedFacts) { keyed in
                    let fact = keyed.item
                    if keyed.index > 0 { Divider().padding(.horizontal, 20) }
                    // On one line when both fit, else the value under the label (never a word broken in two). A mono
                    // value always sits under its label on a phone.
                    if fact.mono {
                        MonoFactView(fact: fact)
                            .font(.body)
                            .padding(.horizontal, 20)
                            .padding(.vertical, 15)
                            .frame(minHeight: 52)
                            .accessibilityElement(children: .combine)
                    } else {
                    ViewThatFits(in: .horizontal) {
                        if !typeSize.isAccessibilitySize {
                            HStack(alignment: .firstTextBaseline, spacing: 0) {
                                Text(verbatim: fact.label)
                                    .foregroundStyle(Color(.label))
                                    .fixedSize()
                                Spacer(minLength: 12)
                                Text(verbatim: fact.value)
                                    .foregroundStyle(Color.label2)
                                    .fixedSize()
                            }
                        }
                        VStack(alignment: .leading, spacing: 2) {
                            Text(verbatim: fact.label)
                                .foregroundStyle(Color(.label))
                            Text(verbatim: fact.value)
                                .foregroundStyle(Color.label2)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .font(.body)
                    .padding(.horizontal, 20)
                    .padding(.vertical, 15)
                    .frame(minHeight: 52)
                    .accessibilityElement(children: .combine)
                    }
                }
            }
        case .people:
            FlowLayout(spacing: 8) {
                ForEach(block.people.prefix(TabLimits.maxPeople)) { person in LargePersonChip(person: person) }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 14)
            .frame(maxWidth: .infinity, alignment: .leading)
        case .qr:
            QRBlockView(text: block.text ?? "", caption: block.caption)
                .padding(.horizontal, 20)
                .padding(.vertical, 20)
        case .steps:
            StepListView(steps: block.phoneSteps)
                .padding(.horizontal, 20)
                .padding(.vertical, 15)
        case nil:
            EmptyView()
        }
    }
}

/// A page action's question (iD5): the popover at its button.
private struct PageQuestion: ViewModifier {
    let action: TabAction
    let model: RowPageModel

    private var asks: Bool { model.confirming?.id == action.id }

    func body(content: Content) -> some View {
        content.question(isPresented: Binding(get: { asks }, set: { if !$0, asks { model.confirming = nil } })) {
            let screen = TabScreen.Action(action)
            return Question(message: screen.confirm ?? "", action: screen.title, destructive: screen.isDestructive) {
                Task { await model.confirm(screen) }
            } cancel: {
                model.confirming = nil
            }
        }
    }
}

/// A page's button: 50 pt of glass, full width, the icon before the title. The first is tinted with the accent (an
/// accent title and glyph) when `TabPage.tintsFirstAction`, the others neutral (the label colour). While one runs, it
/// spins and the others wait, none dimmed.
private struct PageButton: View {
    let action: TabAction
    let tinted: Bool
    let model: RowPageModel

    private var screen: TabScreen.Action { TabScreen.Action(action) }

    var body: some View {
        Button { model.choose(action) } label: {
            HStack(spacing: 8) {
                if model.running == action.id {
                    ProgressView().tint(tinted ? Color.accentColor : Color(.label))
                } else if let symbol = screen.symbol {
                    Image(systemName: symbol)
                }
                Text(verbatim: action.title)
                    .multilineTextAlignment(.center)
            }
            .font(.body.weight(.semibold))
            .foregroundStyle(tinted ? Color.accentColor : Color(.label))
            .frame(maxWidth: .infinity, minHeight: 50)
            .padding(.horizontal, 16)
            .contentShape(.capsule)
            .glassEffect(tinted ? .regular.tint(Color.accentColor.opacity(0.22)).interactive() : .regular.interactive(),
                         in: .capsule)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("pageAction.\(action.id)")
    }
}

/// A destructive action of a page: a card row of its own, 52 pt, its title centred in red.
private struct PageDangerRow: View {
    let action: TabAction
    let model: RowPageModel

    var body: some View {
        Button(role: .destructive) { model.choose(action) } label: {
            ZStack {
                if model.running == action.id {
                    ProgressView()
                } else {
                    Text(verbatim: action.title)
                        .font(.body)
                        .foregroundStyle(Color(.systemRed))
                        .multilineTextAlignment(.center)
                }
            }
            .frame(maxWidth: .infinity, minHeight: 52)
            .padding(.horizontal, 20)
            .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 26, style: .continuous))
            .contentShape(.rect(cornerRadius: 26))
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 20)
        .accessibilityIdentifier("pageAction.\(action.id)")
    }
}

extension TabPage {
    /// SPEC §2.2: the first button is tinted only when the page's first action is a plain one, not destructive and
    /// with no `confirm` question; when it is a careful one, every button is neutral (a reset never looks primary).
    var tintsFirstAction: Bool {
        guard let first = actions.first else { return false }
        return first.style != .destructive && first.confirm == nil
    }
}
