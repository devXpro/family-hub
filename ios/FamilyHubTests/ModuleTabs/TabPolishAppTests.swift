import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// What the polished rows draw and do (SPEC §1.1–§1.3, §2.1), from the document to `TabScreen`: a row's tap routing,
/// its «⋯», its swipes and menu order, a section's preview and its page's search, and the people's colours.
@Suite("Module screens: tap routing, previews, menus and colours")
struct TabPolishAppTests {
    private func screen(_ rows: [TabRow], preview: Int = 0, pages: Bool = true) -> TabScreen {
        TabScreen(TabDocument(sections: [TabSection(id: "s", title: "Logins", rows: rows, preview: preview)]),
                  label: "Tab", pages: pages)
    }

    private let done = TabAction(id: "done", title: "Done", icon: "checkmark")
    private let pair = TabAction(id: "pair", title: "Connect", icon: "link")
    private let delete = TabAction(id: "delete", title: "Delete", style: .destructive, confirm: "Delete?", icon: "trash")
    private let edit = TabAction(id: "edit", title: "Edit", form: "f")

    // MARK: Tap routing

    @Test func aRowsTapFollowsItsPageLinkTapOrMenu() throws {
        let rows = screen([
            TabRow(id: "page", title: "P", actions: [done], page: true),
            TabRow(id: "link", title: "L", url: "https://example.com/x", actions: [done]),
            TabRow(id: "tap", title: "T", actions: [pair], lead: .symbol("link", tone: .accent), tap: "pair"),
            TabRow(id: "menu", title: "M", actions: [done, delete]),
            TabRow(id: "none", title: "N"),
        ]).sections[0].rows
        #expect(rows[0].routing == .page && rows[1].routing == .link && rows[3].routing == .menu && rows[4].routing == .none)
        #expect(rows[2].routing == .tap(TabScreen.Action(pair)))
    }

    @Test func aTapNeverGoesWithAPageOrALinkAndMustNameAnAction() throws {
        let rows = screen([
            TabRow(id: "a", title: "A", actions: [pair], page: true, tap: "pair"),
            TabRow(id: "b", title: "B", url: "https://example.com", actions: [pair], tap: "pair"),
            TabRow(id: "c", title: "C", actions: [pair], tap: "missing"),
        ]).sections[0].rows
        #expect(rows.allSatisfy { $0.tap == nil })
        #expect(rows[2].routing == .menu, "an unknown tap falls back to the menu")
        // Without the hub's pages, the page is ignored and the tap stands.
        let noPages = screen([TabRow(id: "a", title: "A", actions: [pair], page: true, tap: "pair")], pages: false)
        #expect(noPages.sections[0].rows[0].tap?.id == "pair")
    }

    @Test func theMoreButtonShowsOnlyWhereItAddsSomething() throws {
        let rows = screen([
            TabRow(id: "menu", title: "M", actions: [done, delete]),
            TabRow(id: "soleTap", title: "T", actions: [pair], tap: "pair"),
            TabRow(id: "tapAndMore", title: "T2", actions: [pair, delete], tap: "pair"),
            TabRow(id: "page", title: "P", actions: [done], page: true),
            TabRow(id: "link", title: "L", url: "https://example.com", actions: [done]),
            TabRow(id: "bare", title: "B"),
        ]).sections[0].rows
        #expect(rows.map(\.showsMore) == [true, false, true, false, false, false])
    }

    @Test func aCallToActionIsATapWithAnAccentLead() throws {
        let rows = screen([
            TabRow(id: "cta", title: "Connect", actions: [pair], lead: .symbol("link", tone: .accent), tap: "pair"),
            TabRow(id: "plain", title: "Connect", actions: [pair], lead: .symbol("link"), tap: "pair"),
            TabRow(id: "noTap", title: "Connect", actions: [pair], lead: .symbol("link", tone: .accent)),
        ]).sections[0].rows
        #expect(rows.map(\.isCallToAction) == [true, false, false])
    }

    // MARK: Swipes and menus

    @Test func theLeadingSwipeHoldsTheFirstPlainActionAndTheMenuPutsDestructiveLast() throws {
        let row = try #require(screen([TabRow(id: "r", title: "R", actions: [delete, done, edit])]).sections[0].rows.first)
        #expect(row.leadingActions.map(\.id) == ["done"])
        #expect(row.leadingRunsOnFullSwipe, "Done asks nothing and opens no form")
        #expect(row.trailingActions.map(\.id) == ["delete"])
        #expect(row.menuActions.plain.map(\.id) == ["done", "edit"] && row.menuActions.destructive.map(\.id) == ["delete"])
        #expect(row.actions.first { $0.id == "done" }?.symbol == "checkmark")

        let asks = try #require(screen([TabRow(id: "r", title: "R", actions: [edit, done])]).sections[0].rows.first)
        #expect(asks.leadingActions.map(\.id) == ["edit"] && !asks.leadingRunsOnFullSwipe, "a form never runs on a full swipe")
    }

    // MARK: Preview and the section's page

    @Test(arguments: [(0, 9, 9, false), (4, 5, 5, false), (4, 6, 4, true), (3, 5, 3, true), (3, 4, 4, false)])
    func aSectionFoldsAfterItsPreview(preview: Int, count: Int, shown: Int, folds: Bool) {
        let rows = (0..<count).map { TabRow(id: "r\($0)", title: "Row \($0)") }
        let section = screen(rows, preview: preview).sections[0]
        #expect(section.shownRows.count == shown && section.foldsRows == folds)
        #expect(section.rows.count == count, "the section's page has them all")
    }

    @Test func theSectionsSearchMatchesTitleSubtitleAndDetail() {
        let section = screen([
            TabRow(id: "a", title: "greenmarket.example", subtitle: "shop.greenmarket.example"),
            TabRow(id: "b", title: "Bank", detail: "16 min ago"),
            TabRow(id: "c", title: "Café Crème", subtitle: "Paris"),
        ]).sections[0]
        #expect(section.rows(matching: "").map(\.id) == ["a", "b", "c"])
        #expect(section.rows(matching: "SHOP").map(\.id) == ["a"])
        #expect(section.rows(matching: "16 min").map(\.id) == ["b"])
        #expect(section.rows(matching: " cafe creme ").map(\.id) == ["c"], "case and accents do not matter")
        #expect(section.rows(matching: "nothing").isEmpty)
    }

    @Test func aLeadingColumnIsSizedByWhatItsRowsDraw() {
        let emoji = screen([TabRow(id: "a", title: "A", emoji: "🥛"), TabRow(id: "b", title: "B")]).sections[0]
        let lead = screen([TabRow(id: "a", title: "A", lead: .monogram("A")), TabRow(id: "b", title: "B")]).sections[0]
        let none = screen([TabRow(id: "a", title: "A")]).sections[0]
        #expect(LeadColumn(emoji) == .emoji && LeadColumn(lead) == .lead && LeadColumn(none) == nil)
        // A row with a lead draws the lead, not its fallback emoji.
        let both = screen([TabRow(id: "a", title: "A", emoji: "🔑", lead: .monogram("A"))]).sections[0]
        #expect(LeadColumn(both) == .lead)
    }

    // MARK: Colours

    @Test func aPersonsCircleTakesTheHubsColourElseTheHash() {
        #expect(PersonDisplay(TabPerson(id: "alice", name: "Alice", color: 4)).colorIndex == 4)
        #expect(PersonDisplay(TabPerson(id: "alice", name: "Alice")).colorIndex == PeoplePalette.index(for: "alice"))
    }

    @Test func aPeopleOptionTakesTheHubsColourElseTheHash() {
        #expect(PersonDisplay(FormOption(id: "alice", label: "Alice", color: 4)).colorIndex == 4)
        #expect(PersonDisplay(FormOption(id: "alice", label: "Alice")).colorIndex == PeoplePalette.index(for: "alice"))
    }

    // MARK: A page's first button (SPEC §2.2)

    @Test func onlyAPlainFirstActionIsTinted() {
        let reset = TabAction(id: "reset", title: "Forget", confirm: "Forget?", icon: "reset")
        func page(_ actions: [TabAction]) -> TabPage { TabPage(title: "P", actions: actions) }
        #expect(page([done, delete]).tintsFirstAction)
        #expect(!page([reset, done]).tintsFirstAction, "a careful first action: every button neutral")
        #expect(!page([delete, done]).tintsFirstAction, "a destructive first action: every button neutral")
        #expect(!page([]).tintsFirstAction)
    }
}
