import HubKit
import SwiftUI

// A section's own page (the hub UX polish's SPEC §1.2): «Show all (N)» under a section whose `preview` folds it pushes
// this screen. It draws every row of the section from the tab's own document (so a refresh or an action of the tab
// shows here too), with the same rows, actions and pages, a search field on top that filters on the device by title,
// subtitle and detail, and the section's footer under them. Inline title: the section's title, else the tab's.

/// Where a pushed section page is: the section's id in the tab's document, and whether its search opens focused (the
/// header's magnifier; «Show all» opens it unfocused).
struct SectionPageRoute: Hashable {
    let section: String
    var focused = false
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
    /// The search field is in use: narrower, with its ✕. From the first frame on when the header's magnifier opened the page.
    @State private var searching: Bool
    /// It has the keyboard.
    @FocusState private var isTyping: Bool

    init(route: SectionPageRoute, model: ModuleTabModel) {
        self.route = route
        self.model = model
        _searching = State(initialValue: route.focused)
    }

    private var section: TabScreen.Section? { model.screen?.sections.first { $0.id == route.section } }

    var body: some View {
        content
            .navigationTitle(Text(verbatim: section?.header ?? model.screen?.title ?? model.label))
            .navigationBarTitleDisplayMode(.inline)
            .searchable(text: $query, isPresented: $searching, placement: .navigationBarDrawer(displayMode: .always),
                        prompt: section?.search?.placeholder.map { Text(verbatim: $0) } ?? Text(L.Tabs.search))
            .searchFocused($isTyping)
            // The title and the way back stay while the search is focused.
            .searchPresentationToolbarBehavior(.avoidHidingContent)
            .refreshable { await model.reload() }
            .moduleForms(model)
            .task {
                guard route.focused else { return }
                // The keyboard comes once the push has settled: before that the field takes no focus.
                try? await Task.sleep(for: .milliseconds(450))
                searching = true
                isTyping = true
            }
    }

    /// The tab's document is in memory, so the page is whole from its first frame; one list, whatever it holds.
    private var content: some View {
        let filtering = !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let rows = section?.rows(matching: query) ?? []
        return List {
            if let section {
                let column = LeadColumn(section)
                Section {
                    ForEach(rows) { row in
                        TabRowView(row: row, model: model, column: column)
                    }
                } footer: {
                    // While a filter is on, «Найдено N из M» stands in place of the footer.
                    if !filtering, let footer = section.footer {
                        Text(verbatim: footer).noHyphenation()
                    } else if filtering, !rows.isEmpty {
                        Text(L.Tabs.searchFound(rows.count, section.rows.count))
                            .accessibilityIdentifier("sectionPage.found")
                    }
                }
            } else if let error = model.loadError {
                ErrorStateView(error: error) { Task { await model.reload() } }
                    .listRowBackground(Color.clear)
            } else {
                // The module's new document dropped the section.
                ContentUnavailableView {
                    Label { Text(L.Tabs.emptyTitle) } icon: { Image(systemName: "tray") }
                }
                .listRowBackground(Color.clear)
            }
        }
        .listStyle(.insetGrouped)
        // The card starts right under the search field, not a section header's height below it.
        .contentMargins(.top, 6, for: .scrollContent)
        .overlay {
            if section != nil && rows.isEmpty && filtering {
                ContentUnavailableView {
                    Label { Text(L.Tabs.sectionNoMatches) } icon: { Image(systemName: "magnifyingglass") }
                }
            }
        }
        .accessibilityIdentifier("sectionPage.\(route.section)")
    }
}
