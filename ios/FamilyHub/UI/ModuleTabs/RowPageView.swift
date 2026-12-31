import HubKit
import Observation
import SwiftUI

// A row's own page (the tab redesign's screen 2, the polish's SPEC §2.2): a pushed screen opened by a tap on a row that
// has `page`, zooming from the row's tile. It reads `GET …/tab/page` for the row, draws the header (a 64 pt tile with
// the lead or the emoji, the title in large bold, the subtitle, a badge), the actions as 50 pt glass buttons (the first
// tinted with the accent when it is a plain action, the others neutral), the page's blocks (facts, text, people) as cards, and each destructive
// action as a card row of its own at the bottom. An action posts as a row's action does; while it runs its button
// spins and the others wait (none dims); its answer refreshes the list behind, and the page is read again, or the screen goes
// back when the row is gone (404).

/// Where a pushed page is: the row's section and id.
struct RowPageRoute: Hashable {
    let section: String
    let row: String
}

@Observable
@MainActor
final class RowPageModel {
    let moduleID: String
    let route: RowPageRoute
    /// The list behind: it takes each answer's document, and makes the forms.
    let list: ModuleTabModel
    private let hub: ActiveHub
    private let language: String

    private(set) var page: TabPage?
    private(set) var loadError: (any Error)?
    /// The row is gone for the person (404): the screen goes back.
    private(set) var gone = false
    var error: (any Error)?
    /// An action waiting for the person's yes.
    var confirming: TabScreen.Action?
    /// The form "Edit" or an action opened.
    var openForm: ModuleFormModel?
    /// The action being sent: its button spins, and every button waits.
    private(set) var running: String?

    init(route: RowPageRoute, list: ModuleTabModel, language: String = AppLanguage.tag) {
        self.route = route
        self.list = list
        moduleID = list.moduleID
        hub = list.hub
        self.language = language
    }

    private var isLoading = false
    /// A read was asked for while one ran: it runs once more when that one ends, so the last word is the newest.
    private var rereadRequested = false

    /// Reads the page. A page that is gone ends the screen; a failed read keeps what is shown. Reads never overlap: one
    /// asked for meanwhile (the app returns while the first read runs) runs once after it.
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
            let fresh = try await hub.call { [moduleID, route, language] in
                try await $0.tabPage(moduleID: moduleID, language: language, section: route.section, row: route.row)
            }
            show(fresh)
            loadError = nil
        } catch is CancellationError {
        } catch let error as HubError where error.isConnectivity {
            if page == nil { loadError = error }
        } catch let error as HubError where error.isGone {
            gone = true
        } catch {
            if page == nil { loadError = error } else { self.error = error }
        }
    }

    /// A page read again: nothing happens when it is the same; otherwise it changes in place, never animated (the
    /// blocks and facts keep their keys, so only what changed is redrawn).
    private func show(_ fresh: TabPage) {
        guard fresh != page else { return }
        var quiet = Transaction()
        quiet.disablesAnimations = true
        withTransaction(quiet) { page = fresh }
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
        guard running == nil else { return }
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
        do {
            let result = try await hub.call { [moduleID, language] in
                try await $0.tabAction(moduleID: moduleID, language: language, request)
            }
            await list.apply(result, context: context)
            await load()
        } catch is CancellationError {
        } catch let error as HubError where error.code == .actionRefused {
            self.error = error
            await load()
        } catch {
            self.error = error
        }
    }

    /// A form's sheet ended: the module's answer refreshes the list and the page; a row gone meanwhile goes back.
    func finish(_ outcome: ModuleFormModel.Outcome) async {
        switch outcome {
        case .done(let result):
            let context = openForm?.answerContext
            openForm = nil
            await list.apply(result, context: context)
            await load()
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
        LoadingGate(isLoading: model.page == nil && model.loadError == nil) {
            if let page = model.page {
                RowPageContent(page: page, model: model)
            } else if let error = model.loadError {
                ErrorStateView(error: error) { Task { await model.load() } }
            }
        }
        .background(Color(.systemGroupedBackground))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await model.load() }
        .toolbar {
            if let edit = model.page?.edit, edit.form != nil {
                ToolbarItem(placement: .primaryAction) {
                    Button { model.edit() } label: { Text(verbatim: edit.title) }
                        .accessibilityIdentifier("page.edit")
                }
            }
        }
        .task { await model.load() }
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

/// The page's header, its buttons, its blocks and its destructive actions.
private struct RowPageContent: View {
    let page: TabPage
    let model: RowPageModel
    @ScaledMetric(relativeTo: .body) private var tileScale: CGFloat = 1
    @ScaledMetric(relativeTo: .title2) private var titleSize: CGFloat = 24

    private var blocks: [TabBlock] { Array(page.blocks.prefix(TabLimits.maxBlocks)).filter(\.isDrawable) }
    private var plain: [TabAction] { page.actions.filter { $0.style != .destructive } }
    private var destructive: [TabAction] { page.actions.filter { $0.style == .destructive } }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                header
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

    private var header: some View {
        AdaptiveHStack(alignment: .center, spacing: 16) {
            tile
            VStack(alignment: .leading, spacing: 0) {
                Text(verbatim: page.title)
                    .font(.system(size: titleSize, weight: .bold))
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
                }
                if let badge = page.badge {
                    TabBadgeView(badge: TabScreen.Badge(text: badge.text, tone: badge.tone))
                        .padding(.top, 6)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 20)
        .accessibilityElement(children: .combine)
    }

    /// The 64 pt tile: the lead, else the emoji on the list's neutral tile; none without either.
    @ViewBuilder private var tile: some View {
        let side = 64 * tileScale.tileFactor
        if let lead = page.lead?.drawable {
            LeadTile(lead: lead, rowID: model.route.row, side: side, onCard: false)
                .accessibilityHidden(true)
        } else if let emoji = page.emoji {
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
