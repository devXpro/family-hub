import Foundation
import HubKit

/// What a tab's screen draws, mapped from a module's `TabDocument` (CONTRACT.md "Tabs"). Every text is plain text and
/// is shown with `Text(verbatim:)`: nothing here is ever markup.
struct TabScreen: Equatable {
    /// The large title: the document's, else the tab's label.
    var title: String
    var sections: [Section]
    /// Shown when no section has a row; nil: the app's own words.
    var empty: Empty?
    /// The document's own actions, buttons in the screen's header (at most `TabDocument.maxActions`).
    var actions: [Action] = []
    /// What waits for the person: a card above the sections under the hub's «Ждёт вас» (UI0 §1.1); nil: none.
    var attention: Attention?

    /// The attention card: the module's words (never the hub's voice), the tone's glyph and one action.
    struct Attention: Equatable {
        var title: String
        var subtitle: String?
        /// `warning` or `danger`.
        var tone: TabTone
        var action: Action
        /// The snapshot's: its place only, the words still bars, the button without an action.
        var isPlaceholder = false
    }

    struct Empty: Equatable {
        var title: String
        var text: String?
    }

    struct Section: Identifiable, Equatable {
        var id: String
        var header: String?
        var footer: String?
        var rows: [Row]
        /// The first rows the tab shows before «Show all (N)»; 0: every row.
        var preview = 0
        /// A magnifier in the header opens the section's page with its search focused; nil: none.
        var search: TabSearch?

        /// The rows the tab shows: the first `preview` when that saves more than one row, else all of them.
        var shownRows: [Row] { foldsRows ? Array(rows.prefix(preview)) : rows }
        /// The tab shows «Show all (N)» under `shownRows`, which opens the section's own page.
        var foldsRows: Bool { preview > 0 && rows.count > preview + 1 }
        /// Any row has a lead or an emoji: every row gets the leading column, so the titles align.
        var hasLeadingColumn: Bool { rows.contains { $0.lead != nil || $0.emoji != nil } }

        /// The rows whose title, subtitle or detail holds `query` (case- and diacritic-insensitive); all for "".
        func rows(matching query: String) -> [Row] {
            let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !q.isEmpty else { return rows }
            return rows.filter { row in
                [row.title, row.subtitle, row.detail].compactMap { $0 }.contains {
                    $0.range(of: q, options: [.caseInsensitive, .diacriticInsensitive]) != nil
                }
            }
        }
    }

    struct Row: Identifiable, Equatable {
        /// The row's id, unique within its section.
        var id: String
        var section: String
        var emoji: String?
        var title: String
        var subtitle: String?
        var detail: String?
        var badge: Badge?
        /// The https address a tap opens once the person has seen its host; nil for a row without one.
        var url: URL?
        var actions: [Action]
        /// Who the row is for (at most `TabLimits.maxPeople`).
        var people: [TabPerson] = []
        /// The row has a page and the hub serves it: a tap opens the page (the page wins over `url`).
        var page = false
        /// What the leading slot draws in place of the emoji; nil: the emoji, if any.
        var lead: TabLead.Drawable?
        /// The action a tap on the row runs (`tap`, one of `actions`); nil with a page or a link.
        var tap: Action?
        /// The snapshot's row had a link it does not keep: drawn as a link, it opens nothing until the fresh document.
        var linkHeld = false

        /// The row is a link (its own, or one the snapshot holds back).
        var hasLink: Bool { url != nil || linkHeld }

        /// What a tap on the row does.
        enum Routing: Equatable {
            /// Pushes the row's page.
            case page
            /// Shows the link's host, then opens it.
            case link
            /// Runs the row's default action (its form, its question, or sends it).
            case tap(Action)
            /// Opens the menu of the row's actions, as the «⋯» does.
            case menu
            /// Nothing.
            case none
        }

        var routing: Routing {
            if page { return .page }
            if hasLink { return .link }
            if let tap { return .tap(tap) }
            return actions.isEmpty ? .none : .menu
        }

        /// The row shows the «⋯»: it has actions, no page or link, and more than its tap.
        var showsMore: Bool {
            !page && !hasLink && !actions.isEmpty && !(actions.count == 1 && tap != nil)
        }

        /// The red twin of the call-to-action row (R6): a tap row whose lead has the danger tone draws its title red.
        var isDangerAction: Bool {
            guard tap != nil, case .symbol(_, .danger, _) = lead else { return false }
            return true
        }

        /// The meta line is a status or error line (R5): it wraps in full and never hyphenates. A row whose lead is a
        /// status symbol, or whose lead or badge is in the warning or danger tone.
        var isStatusLine: Bool {
            if let badge, badge.tone == .warning || badge.tone == .danger { return true }
            if case let .symbol(_, tone, status) = lead, status || tone == .warning || tone == .danger { return true }
            return false
        }

        /// A call-to-action row: its tap's lead is in the accent, so its title is too (Settings' «Add…» rows).
        var isCallToAction: Bool {
            guard tap != nil, case .symbol(_, .accent, _) = lead else { return false }
            return true
        }

        /// The host the confirmation shows, in ASCII (punycode for an internationalized name).
        var host: String? { url.flatMap(LinkHost.ascii) }
        /// The actions the trailing swipe shows (destructive ones), in order.
        var trailingActions: [Action] { actions.filter(\.isDestructive) }
        /// The leading swipe: the first non-destructive action only.
        var leadingActions: [Action] { actions.first { !$0.isDestructive }.map { [$0] } ?? [] }
        /// A full leading swipe runs its action when it asks nothing and opens no form.
        var leadingRunsOnFullSwipe: Bool { leadingActions.first.map { $0.confirm == nil && $0.form == nil } ?? false }
        /// The menu's actions: the others first, then the destructive ones after a divider.
        var menuActions: (plain: [Action], destructive: [Action]) {
            (actions.filter { !$0.isDestructive }, actions.filter(\.isDestructive))
        }
    }

    struct Badge: Equatable {
        var text: String
        var tone: TabTone
    }

    struct Action: Identifiable, Equatable {
        var id: String
        var title: String
        var isDestructive: Bool
        /// The question asked first; nil: the action runs at once.
        var confirm: String?
        /// The form the action opens instead of being sent; nil: it is sent.
        var form: String?
        /// The SF Symbol of the action's `icon`; nil: a text button. A name this app does not know is nil too.
        var symbol: String?
        /// What the app does itself on a tap (copy, a link, a live session), with no request to the module; nil: the
        /// action is posted, or opens its form.
        var kind: TabAction.Kind?
        /// The snapshot's copy of an action the app runs itself, without its payload: drawn where it was, it does
        /// nothing until the fresh document.
        var isHeld = false

        init(id: String, title: String, isDestructive: Bool, confirm: String?, form: String? = nil,
             symbol: String? = nil, kind: TabAction.Kind? = nil, isHeld: Bool = false) {
            self.isHeld = isHeld
            self.id = id
            self.title = title
            self.isDestructive = isDestructive
            self.confirm = confirm
            self.form = form
            self.symbol = symbol
            self.kind = kind
        }

        init(_ action: TabAction) {
            // A form is the question itself: an action that opens one asks nothing first, and neither does one the app
            // handles itself (the contract allows no `confirm` with `copy`, `url` or `live`).
            let kind = action.kind
            self.init(id: action.id, title: action.title, isDestructive: action.style == .destructive,
                      confirm: action.form == nil && kind == nil ? action.confirm : nil, form: action.form,
                      symbol: action.icon.flatMap(TabIcons.sfSymbol), kind: kind, isHeld: action.held)
        }
    }

    /// No section has a row.
    var isEmpty: Bool { sections.allSatisfy { $0.rows.isEmpty } }

    init(title: String, sections: [Section], empty: Empty?, actions: [Action] = []) {
        self.title = title
        self.sections = sections
        self.empty = empty
        self.actions = actions
    }

    /// `label` is the tab's label, the title when the document has none. `pages`: the hub serves rows' own pages
    /// (discovery's `tab_pages`); without it a row's `page` is ignored.
    init(_ document: TabDocument, label: String, pages: Bool = true) {
        title = document.title ?? label
        empty = document.empty.map { Empty(title: $0.title, text: $0.text) }
        actions = document.actions.prefix(TabDocument.maxActions).map(Action.init)
        attention = document.attention.map {
            var action = Action($0.action)
            // The card's button is never destructive (the hub refuses it; this guards).
            action.isDestructive = false
            return Attention(title: $0.title, subtitle: $0.subtitle, tone: $0.tone == .danger ? .danger : .warning,
                             action: action, isPlaceholder: $0.isPlaceholder)
        }
        // The app is a phone: a section's phone footer replaces its own (UI0 §1.4).
        sections = document.sections.map { section in
            Section(id: section.id, header: section.title, footer: section.phoneFooter, rows: section.rows.map { row in
                let actions = row.actions.map(Action.init)
                let page = pages && row.page
                let url = row.httpsURL
                // `tap` names one of the row's actions; never with a page or a link (the hub refuses it, this guards).
                let tap = (page || url != nil || row.linkHeld) ? nil : row.tap.flatMap { id in actions.first { $0.id == id } }
                return Row(id: row.id, section: section.id, emoji: row.emoji, title: row.title, subtitle: row.subtitle,
                           detail: row.detail, badge: row.badge.map { Badge(text: $0.text, tone: $0.tone) },
                           url: url, actions: actions, people: Array(row.people.prefix(TabLimits.maxPeople)),
                           page: page, lead: row.lead?.drawable, tap: tap, linkHeld: url == nil && row.linkHeld)
            }, preview: section.preview, search: section.search)
        }
    }

    func row(section: String, row: String) -> Row? {
        sections.first { $0.id == section }?.rows.first { $0.id == row }
    }
}
