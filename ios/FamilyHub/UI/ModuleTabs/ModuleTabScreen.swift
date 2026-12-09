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
    }

    /// No section has a row.
    var isEmpty: Bool { sections.allSatisfy { $0.rows.isEmpty } }

    init(title: String, sections: [Section], empty: Empty?) {
        self.title = title
        self.sections = sections
        self.empty = empty
    }

    /// `label` is the tab's label, the title when the document has none.
    init(_ document: TabDocument, label: String) {
        title = document.title ?? label
        empty = document.empty.map { Empty(title: $0.title, text: $0.text) }
        sections = document.sections.map { section in
            Section(id: section.id, header: section.title, footer: section.footer, rows: section.rows.map { row in
                Row(id: row.id, section: section.id, emoji: row.emoji, title: row.title, subtitle: row.subtitle,
                    detail: row.detail, badge: row.badge.map { Badge(text: $0.text, tone: $0.tone) },
                    url: row.httpsURL,
                    actions: row.actions.map {
                        Action(id: $0.id, title: $0.title, isDestructive: $0.style == .destructive,
                               confirm: $0.confirm)
                    })
            })
        }
    }

    func row(section: String, row: String) -> Row? {
        sections.first { $0.id == section }?.rows.first { $0.id == row }
    }
}
