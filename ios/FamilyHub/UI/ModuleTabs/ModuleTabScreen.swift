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

    struct Empty: Equatable {
        var title: String
        var text: String?
    }

    struct Section: Identifiable, Equatable {
        var id: String
        var header: String?
        var footer: String?
        var rows: [Row]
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

        /// The host the confirmation shows, in ASCII (punycode for an internationalized name).
        var host: String? { url.flatMap(LinkHost.ascii) }
        /// The actions the trailing swipe shows (destructive ones) and the leading one (the rest), in order.
        var trailingActions: [Action] { actions.filter(\.isDestructive) }
        var leadingActions: [Action] { actions.filter { !$0.isDestructive } }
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

        init(id: String, title: String, isDestructive: Bool, confirm: String?, form: String? = nil,
             symbol: String? = nil) {
            self.id = id
            self.title = title
            self.isDestructive = isDestructive
            self.confirm = confirm
            self.form = form
            self.symbol = symbol
        }

        init(_ action: TabAction) {
            // A form is the question itself: an action that opens one asks nothing first.
            self.init(id: action.id, title: action.title, isDestructive: action.style == .destructive,
                      confirm: action.form == nil ? action.confirm : nil, form: action.form,
                      symbol: action.icon.flatMap(TabIcons.sfSymbol))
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
        sections = document.sections.map { section in
            Section(id: section.id, header: section.title, footer: section.footer, rows: section.rows.map { row in
                Row(id: row.id, section: section.id, emoji: row.emoji, title: row.title, subtitle: row.subtitle,
                    detail: row.detail, badge: row.badge.map { Badge(text: $0.text, tone: $0.tone) },
                    url: row.httpsURL,
                    actions: row.actions.map(Action.init), people: Array(row.people.prefix(TabLimits.maxPeople)),
                    page: pages && row.page)
            })
        }
    }

    func row(section: String, row: String) -> Row? {
        sections.first { $0.id == section }?.rows.first { $0.id == row }
    }
}
