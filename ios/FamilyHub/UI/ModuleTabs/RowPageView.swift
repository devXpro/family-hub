import HubKit
import Observation
import SwiftUI

// A row's own page (the tab redesign's screen 2): a pushed screen opened by a tap on a row that has `page`. It reads
// `GET …/tab/page` for the row, draws the header (a 64 pt emoji tile, the title, a badge and a subtitle), the page's
// blocks (text, facts, people) as titled cards, and the actions as buttons (the first filled, the destructive ones as
// red text). An action posts as a row's action does; its answer refreshes the list behind, and the page is read again,
// or the screen goes back when the row is gone (404).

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
    private var isActing = false

    init(route: RowPageRoute, list: ModuleTabModel, language: String = AppLanguage.tag) {
        self.route = route
        self.list = list
        moduleID = list.moduleID
        hub = list.hub
        self.language = language
    }

    /// Reads the page. A page that is gone ends the screen; a failed read keeps what is shown.
    func load() async {
        do {
            let fresh = try await hub.call { [moduleID, route, language] in
                try await $0.tabPage(moduleID: moduleID, language: language, section: route.section, row: route.row)
            }
            if fresh != page { page = fresh }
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

    /// "Edit" at the top right: the page's `edit` form.
    func edit() {
        guard let edit = page?.edit, let form = edit.form else { return }
        openForm = list.makeForm(form, title: edit.title,
                                 opener: TabActionRequest(section: route.section, row: route.row, action: edit.id))
    }

    /// The person chose a button: its form, else its question first when it has one, else it is sent.
    func choose(_ action: TabAction) {
        let screen = TabScreen.Action(action)
        if let form = screen.form {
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
        guard !isActing else { return }
        isActing = true
        defer { isActing = false }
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
        Group {
            if let page = model.page {
                RowPageContent(page: page, model: model)
            } else if let error = model.loadError {
                ErrorStateView(error: error) { Task { await model.load() } }
            } else {
                LoadingRows()
            }
        }
        .background(Color(.systemGroupedBackground))
        .navigationBarTitleDisplayMode(.inline)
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
        .confirmationDialog(
            Text(verbatim: model.confirming?.confirm ?? ""),
            isPresented: Binding(get: { model.confirming != nil }, set: { if !$0 { model.confirming = nil } }),
            titleVisibility: .visible, presenting: model.confirming
        ) { action in
            Button(role: action.isDestructive ? .destructive : nil) {
                Task { await model.confirm(action) }
            } label: { Text(verbatim: action.title) }
            Button { model.confirming = nil } label: { Text(L.cancel) }
        }
        #if DEBUG
        .task { await ModuleTabDebug.stagePage(model) }
        #endif
    }
}

/// The page's header, its blocks and its buttons.
private struct RowPageContent: View {
    let page: TabPage
    let model: RowPageModel
    @ScaledMetric(relativeTo: .body) private var tileScale: CGFloat = 1

    private var blocks: [TabBlock] { Array(page.blocks.prefix(TabLimits.maxBlocks)).filter(\.isDrawable) }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                header
                ForEach(Array(blocks.enumerated()), id: \.offset) { _, block in
                    BlockCard(block: block)
                }
                RowPageActions(actions: page.actions, model: model)
            }
            .padding(.bottom, 32)
        }
        .accessibilityIdentifier("page.scroll")
    }

    private var header: some View {
        AdaptiveHStack(alignment: .center, spacing: 16) {
            if let emoji = page.emoji {
                Text(verbatim: emoji)
                    .font(.system(size: 32 * tileScale.tileFactor))
                    .frame(width: 64 * tileScale.tileFactor, height: 64 * tileScale.tileFactor)
                    .background(Color(.tertiarySystemGroupedBackground), in: .rect(cornerRadius: 16, style: .continuous))
                    .accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: 4) {
                Text(verbatim: page.title)
                    .font(.title3.weight(.semibold))
                    .textSelection(.enabled)
                    .accessibilityAddTraits(.isHeader)
                    .accessibilityIdentifier("page.title")
                if page.badge != nil || page.subtitle != nil {
                    HStack(spacing: 6) {
                        if let badge = page.badge {
                            TabBadgeView(badge: TabScreen.Badge(text: badge.text, tone: badge.tone))
                        }
                        if let subtitle = page.subtitle {
                            Text(verbatim: subtitle)
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 20)
        .padding(.top, 10)
        .padding(.bottom, 4)
        .accessibilityElement(children: .combine)
    }
}

/// One titled card of a page.
private struct BlockCard: View {
    let block: TabBlock
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let title = block.title {
                Text(verbatim: title)
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 32)
                    .padding(.top, 20)
                    .padding(.bottom, 7)
                    .accessibilityAddTraits(.isHeader)
            } else {
                Spacer().frame(height: 12)
            }
            card
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color(.secondarySystemGroupedBackground), in: .rect(cornerRadius: 16, style: .continuous))
                .padding(.horizontal, 16)
        }
    }

    @ViewBuilder private var card: some View {
        switch block.kind {
        case .text:
            Text(verbatim: block.text ?? "")
                .font(.body)
                .lineSpacing(3)
                .textSelection(.enabled)
                .padding(.horizontal, 16)
                .padding(.vertical, 13)
        case .facts:
            VStack(spacing: 0) {
                ForEach(Array(block.facts.enumerated()), id: \.offset) { index, fact in
                    if index > 0 { Divider().padding(.leading, 16) }
                    AdaptiveHStack(alignment: .firstTextBaseline, spacing: 12) {
                        Text(verbatim: fact.label)
                        if !typeSize.isAccessibilitySize { Spacer(minLength: 8) }
                        Text(verbatim: fact.value)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(typeSize.isAccessibilitySize ? .leading : .trailing)
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 12)
                    .accessibilityElement(children: .combine)
                }
            }
        case .people:
            FlowLayout(spacing: 8) {
                ForEach(block.people.prefix(TabLimits.maxPeople)) { person in LargePersonChip(person: person) }
            }
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
        case nil:
            EmptyView()
        }
    }
}

/// The page's buttons: the first filled, the other plain ones beside it (under it from the accessibility sizes on), the
/// destructive ones as red text.
private struct RowPageActions: View {
    let actions: [TabAction]
    let model: RowPageModel
    @Environment(\.dynamicTypeSize) private var typeSize

    private var plain: [TabAction] { actions.filter { $0.style != .destructive } }
    private var destructive: [TabAction] { actions.filter { $0.style == .destructive } }

    var body: some View {
        VStack(spacing: 14) {
            if !plain.isEmpty {
                if typeSize.isAccessibilitySize {
                    VStack(spacing: 8) { buttons(lines: nil) }
                } else {
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 8) { buttons(lines: 1) }
                        VStack(spacing: 8) { buttons(lines: nil) }
                    }
                }
            }
            ForEach(destructive) { action in
                Button(role: .destructive) { model.choose(action) } label: {
                    Text(verbatim: action.title)
                        .font(.callout.weight(.medium))
                        .foregroundStyle(Color.dangerText)
                        .multilineTextAlignment(.center)
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("pageAction.\(action.id)")
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 14)
    }

    private func buttons(lines: Int?) -> some View {
        ForEach(Array(plain.enumerated()), id: \.element.id) { index, action in
            Button { model.choose(action) } label: {
                Text(verbatim: action.title)
                    .lineLimit(lines)
                    .multilineTextAlignment(.center)
            }
            .buttonStyle(PageButtonStyle(filled: index == 0))
            .accessibilityIdentifier("pageAction.\(action.id)")
        }
    }
}

/// A page's button: a filled accent one, or the card colour with accent words.
private struct PageButtonStyle: ButtonStyle {
    let filled: Bool

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.subheadline.weight(.semibold))
            .foregroundStyle(filled ? Color.white : Color.accentColor)
            .frame(maxWidth: .infinity, minHeight: 44)
            .padding(.horizontal, 8)
            .background(filled ? Color("AccentFill") : Color(.secondarySystemGroupedBackground),
                        in: .rect(cornerRadius: 12, style: .continuous))
            .opacity(configuration.isPressed ? 0.7 : 1)
            .contentShape(.rect)
    }
}
