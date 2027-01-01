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
// «Screen = one frame»: the header, the body and «Edit» hang on the one `ScreenPhase` of a `Gate`. A page in memory
// (`ModuleTabModel.pages`) opens whole. A cold one opens with the row's own title over the still bars of the last page of
// its section (`TabPage.shape`, drawn by the views that draw a page), and then the page is there in one frame. A page read
// again is one picture that fades into the next; a change of its structure waits while the person is busy on it (a
// question, a form, an action).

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
final class RowPageModel: FormHost {
    let moduleID: String
    let route: RowPageRoute
    /// The list behind: it takes each answer's document, keeps the pages and makes the forms.
    let list: ModuleTabModel
    private let hub: ActiveHub
    private let language: String
    /// The row's header, for a cold page.
    let preview: RowPreview?
    /// The still bars of a cold page: the last page seen in this section, without its words.
    let shape: TabPage
    /// When the tap began to wait for a page that is not here yet.
    let waitingSince: ContinuousClock.Instant?

    /// The page on screen; nil before its first read.
    private(set) var page: TabPage?
    /// The first read failed; nothing was ever shown.
    private(set) var loadError: (any Error)?
    /// The row is gone for the person (404): the screen goes back.
    private(set) var gone = false
    var error: (any Error)?
    /// An action waiting for the person's yes.
    var confirming: TabScreen.Action? { didSet { applyHeldIfIdle() } }
    /// The form "Edit" or an action opened.
    var openForm: ModuleFormModel? { didSet { applyHeldIfIdle() } }
    var formWait: FormWait?
    /// The action being sent: its button spins, and the others wait.
    private(set) var running: String? { didSet { applyHeldIfIdle() } }
    /// A page read again whose structure changed while the person was busy: shown once they are not.
    @ObservationIgnored private var held: TabPage?

    private var key: PageStore.Key { PageStore.Key(section: route.section, row: route.row) }

    init(route: RowPageRoute, list: ModuleTabModel, language: String = AppLanguage.tag) {
        self.route = route
        self.list = list
        moduleID = list.moduleID
        hub = list.hub
        self.language = language
        preview = list.screen?.row(section: route.section, row: route.row).map(RowPreview.init)
        shape = list.pageShape(route.section)
        let key = PageStore.Key(section: route.section, row: route.row)
        page = list.pages.entry(key)?.page
        waitingSince = list.waitingSince(key)
    }

    /// The screen came up: a page in memory is read again only when it is not fresh.
    func start() async {
        if let page { list.remember(page, section: route.section) }
        if page == nil || !list.pages.isFresh(key) { await load() }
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
                show(entry.page)
                loadError = nil
            case .gone:
                gone = true
            }
        } catch is CancellationError {
        } catch let error as HubError where error.isConnectivity {
            if page == nil { loadError = error }
        } catch {
            if page == nil { loadError = error } else { self.error = error }
        }
    }

    /// Shows a page that was read. In place: nothing when it is the same, and a new structure waits while the person is
    /// busy on the page.
    private func show(_ fresh: TabPage) {
        guard fresh != page else { return }
        if let page, page.structure != fresh.structure, isBusy {
            held = fresh
        } else {
            commit(fresh)
        }
    }

    /// The first page as it is; the answer to what the person did (`isAnswer`) as one calm move when the page gets other
    /// parts, its words at once; a newer page that came by itself as one picture that fades into it.
    private func commit(_ fresh: TabPage, isAnswer: Bool = false) {
        held = nil
        list.remember(fresh, section: route.section)
        guard let old = page else {
            page = fresh
            return
        }
        guard fresh != old else { return }
        if !isAnswer {
            Dissolve.run { page = fresh }
        } else if fresh.structure != old.structure {
            withAnimation(.calmChange) { page = fresh }
        } else {
            page = fresh
        }
    }

    /// The toolbar's «Edit», of the page on screen; nil without one.
    var editTitle: String? { page?.edit?.form == nil ? nil : page?.edit?.title }

    private var isBusy: Bool { confirming != nil || openForm != nil || running != nil }

    private func applyHeldIfIdle() {
        guard let held, !isBusy else { return }
        commit(held)
    }

    /// "Edit" at the top right: the page's `edit` form.
    func edit() {
        guard let edit = page?.edit, let form = edit.form else { return }
        open(form, title: edit.title, opener: opener(edit.id))
    }

    private func opener(_ action: String) -> TabActionRequest {
        TabActionRequest(section: route.section, row: route.row, action: action)
    }

    private func open(_ form: String, title: String, opener: TabActionRequest) {
        guard takesTap(opener), openForm == nil else { return }
        openForm = list.makeForm(form, title: title, opener: opener)
    }

    /// The button waits: its action runs, or its form takes longer than a moment.
    func waits(_ action: String) -> Bool { running == action || spins(opener(action)) }

    /// The person chose a button: what the app does itself (copy, a link, a live session), else its form, else its
    /// question first when it has one, else it is sent.
    func choose(_ action: TabAction) {
        // While one runs the others wait, without dimming: only the pressed button changes.
        guard running == nil, !action.held, takesTap(opener(action.id)) else { return }
        let screen = TabScreen.Action(action)
        if let kind = screen.kind {
            list.run(kind, title: screen.title, opener: opener(action.id))
        } else if let form = screen.form {
            open(form, title: screen.title, opener: opener(action.id))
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
            commit(fresh, isAnswer: true)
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
        Gate(isWhole: model.page != nil || model.loadError != nil, waitingSince: model.waitingSince) { phase in
            let isWhole = phase == .whole
            let edit = isWhole ? model.editTitle : model.shape.edit?.title
            let name = switch phase {
            case .blank: "preview"
            case .bars: "skeleton"
            case .whole: "ready"
            }
            ScrollView {
                if isWhole, model.page == nil, let error = model.loadError {
                    ErrorStateView(error: error) { Task { await model.load() } }
                        .padding(.top, 48)
                } else {
                    RowPageContent(page: isWhole ? model.page ?? model.shape : model.shape, phase: phase, model: model)
                }
            }
            .scrollDisabled(!isWhole)
            .accessibilityIdentifier(isWhole ? "page.scroll" : "page.\(name)")
            .toolbar {
                // «Edit» has its place from the first frame on when the section's pages have one.
                if let edit {
                    ToolbarItem(placement: .primaryAction) {
                        Button { model.edit() } label: {
                            if isWhole { Text(verbatim: edit).spins(model.page?.edit.map { model.waits($0.id) } ?? false) } else { SkeletonBar(width: 36) }
                        }
                        .disabled(!isWhole)
                        .accessibilityHidden(!isWhole)
                        .accessibilityIdentifier("page.edit")
                    }
                }
            }
            .onChange(of: name, initial: true) { _, name in FlickerProbe.phase("rowPage", name) }
        }
        .background(Color(.systemGroupedBackground))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .task { await model.start() }
        .onHubRefresh { await model.load() }
        .onChange(of: model.gone) { _, gone in if gone { dismiss() } }
        .errorAlert($model.error)
        .formSheet(model, finish: { await model.finish($0) })
        // A link (R9) and its host's question are the tab's: the list behind presents them.
        #if DEBUG
        .task { await ModuleTabDebug.stagePage(model) }
        #endif
    }
}

/// A page's header: the 64 pt tile (the lead, else the emoji on the list's neutral tile; none without either), the
/// title in large bold, the subtitle and the badge. A cold page draws what its row says already (`preview`) and the rest as
/// still bars.
private struct PageHeader: View {
    let page: TabPage
    let rowID: String
    /// `page` is a shape.
    let isShape: Bool
    let preview: RowPreview?

    private var title: String { preview?.title ?? page.title }
    private var lead: TabLead.Drawable? { preview?.lead ?? (preview?.emoji == nil ? page.lead?.drawable : nil) }
    private var emoji: String? { preview?.emoji ?? page.emoji }
    private var badge: TabScreen.Badge? {
        preview?.badge ?? page.badge.map { TabScreen.Badge(text: $0.text, tone: $0.tone) }
    }
    @ScaledMetric(relativeTo: .body) private var tileScale: CGFloat = 1
    @ScaledMetric(relativeTo: .title2) private var titleSize: CGFloat = 24

    var body: some View {
        AdaptiveHStack(alignment: .center, spacing: 16) {
            tile
            VStack(alignment: .leading, spacing: 0) {
                Text(verbatim: title)
                    .font(.system(size: titleSize, weight: .bold))
                    .asBars(isShape && preview == nil)
                    .textSelection(.enabled)
                    .accessibilityAddTraits(.isHeader)
                    .accessibilityIdentifier("page.title")
                if let subtitle = page.subtitle {
                    // A page's subtitle wraps in full and never hyphenates (R5).
                    Text(verbatim: subtitle)
                        .font(.subheadline)
                        .foregroundStyle(Color.label2)
                        .noHyphenation()
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.top, 3)
                        .asBars(isShape)
                }
                if let badge {
                    TabBadgeView(badge: badge)
                        .padding(.top, 6)
                        .asBars(isShape && preview?.badge == nil)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 20)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private var tile: some View {
        let side = 64 * tileScale.tileFactor
        if isShape, preview?.lead == nil, preview?.emoji == nil {
            if lead != nil || emoji != nil {
                RoundedRectangle(cornerRadius: side / 4, style: .continuous).fill(Color(.systemFill))
                    .frame(width: side, height: side)
                    .accessibilityHidden(true)
            }
        } else if let lead {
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

/// The page's header, its buttons, its blocks and its destructive actions; of a cold page the same views with stand-ins
/// (`page` is a shape then), nothing under the header for the first moment.
private struct RowPageContent: View {
    let page: TabPage
    let phase: ScreenPhase
    let model: RowPageModel

    private var isShape: Bool { phase != .whole }
    private var blocks: [TabBlock] { Array(page.blocks.prefix(TabLimits.maxBlocks)).filter(\.isDrawable) }
    private var plain: [TabAction] { page.actions.filter { $0.style != .destructive } }
    private var destructive: [TabAction] { page.actions.filter { $0.style == .destructive } }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            PageHeader(page: page, rowID: model.route.row, isShape: isShape, preview: isShape ? model.preview : nil)
                // The parts around them may move (an action's answer); the words change at once.
                .transaction(value: page) { $0.animation = nil }
            if phase != .blank { parts.asBars(isShape) }
        }
        .padding(.top, 18)
        .padding(.bottom, 32)
    }

    @ViewBuilder private var parts: some View {
        if !plain.isEmpty {
            VStack(spacing: 10) {
                ForEach(Array(plain.enumerated()), id: \.element.id) { index, action in
                    PageButton(action: action, tinted: !isShape && index == 0 && page.tintsFirstAction, model: model)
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
/// accent title and glyph) when `TabPage.tintsFirstAction`, the others neutral (the label colour). While one runs, its
/// icon (without one, its title) spins and the others wait, none dimmed.
private struct PageButton: View {
    let action: TabAction
    let tinted: Bool
    let model: RowPageModel

    @Environment(AppModel.self) private var app

    private var screen: TabScreen.Action { TabScreen.Action(action) }
    private var spins: Bool { model.waits(action.id) || action.kind?.opens(app.openingLive) == true }

    var body: some View {
        Button { model.choose(action) } label: {
            HStack(spacing: 8) {
                if let symbol = screen.symbol { Image(systemName: symbol).spins(spins) }
                Text(verbatim: action.title)
                    .multilineTextAlignment(.center)
                    .spins(spins && screen.symbol == nil)
            }
            .tint(tinted ? Color.accentColor : Color(.label))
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
            Text(verbatim: action.title)
                .font(.body)
                .foregroundStyle(Color(.systemRed))
                .multilineTextAlignment(.center)
                .spins(model.waits(action.id))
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
