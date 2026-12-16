import HubKit
import SwiftUI

// A section's own page (the hub UX polish's SPEC §1.2): «Show all (N)» under a section whose `preview` folds it pushes
// this screen. It draws every row of the section from the tab's own document (so a refresh or an action of the tab
// shows here too), with the same rows, actions and pages, a search field on top that filters on the device by title,
// subtitle and detail, and the section's footer under them. Inline title: the section's title, else the tab's.

/// Where a pushed section page is: the section's id in the tab's document.
struct SectionPageRoute: Hashable {
    let section: String
}

struct SectionPageView: View {
    let route: SectionPageRoute
    let model: ModuleTabModel
    @State private var query: String = {
        #if DEBUG
        ModuleTabDebug.sectionSearch
        #else
        ""
        #endif
    }()

    private var section: TabScreen.Section? { model.screen?.sections.first { $0.id == route.section } }

    var body: some View {
        content
            .navigationTitle(Text(verbatim: section?.header ?? model.screen?.title ?? model.label))
            .navigationBarTitleDisplayMode(.inline)
            .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always))
            .refreshable { await model.load(force: true) }
    }

    @ViewBuilder private var content: some View {
        if let section {
            let rows = section.rows(matching: query)
            let column = LeadColumn(section)
            List {
                Section {
                    ForEach(rows) { row in
                        TabRowView(row: row, model: model, column: column)
                    }
                } footer: {
                    if query.isEmpty, let footer = section.footer { Text(verbatim: footer) }
                }
            }
            .listStyle(.insetGrouped)
            // The card starts right under the search field, not a section header's height below it.
            .contentMargins(.top, 6, for: .scrollContent)
            .overlay {
                if rows.isEmpty && !query.isEmpty {
                    ContentUnavailableView {
                        Label { Text(L.Tabs.sectionNoMatches) } icon: { Image(systemName: "magnifyingglass") }
                    }
                }
            }
            .accessibilityIdentifier("sectionPage.\(section.id)")
        } else if model.screen == nil {
            LoadingRows()
        } else {
            // The module's new document dropped the section.
            ContentUnavailableView {
                Label { Text(L.Tabs.emptyTitle) } icon: { Image(systemName: "tray") }
            }
        }
    }
}
