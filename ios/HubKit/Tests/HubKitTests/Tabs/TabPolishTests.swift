import Foundation
@testable import HubKit
import Testing

/// The hub UX polish's contract additions (docs/CONTRACT.md "Tabs"): `lead`, `preview`, `tap`, a person's `color`, an
/// action result's `confirm`, the palette's `dark_solid` and the status icons. All optional: an older document decodes
/// as it did.
@Suite("Tabs: lead, preview, tap, people colours and confirm")
struct TabPolishTests {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try HubJSON.decoder().decode(type, from: Data(json.utf8))
    }

    // MARK: Decoding

    @Test func aDocumentWithTheNewFieldsDecodes() throws {
        let doc = try decode(TabDocument.self, """
        {"version":1,"sections":[{"id":"logins","title":"Logins","preview":4,"rows":[
          {"id":"r1","title":"shop","lead":{"monogram":"s","key":"shop.example.com"}},
          {"id":"r2","title":"done","lead":{"symbol":"done","tone":"success"}},
          {"id":"r3","title":"Connect","lead":{"symbol":"link","tone":"accent"},"tap":"pair",
           "actions":[{"id":"pair","title":"Connect","icon":"link"}]},
          {"id":"r4","title":"Shared","people":[{"id":"p1","name":"Ann","color":4},{"id":"p2","name":"Bob"}]}
        ]}]}
        """)
        let section = try #require(doc.sections.first)
        #expect(section.preview == 4)
        let rows = section.rows
        #expect(rows[0].lead == TabLead(monogram: "s", key: "shop.example.com"))
        #expect(rows[0].lead?.drawable == .monogram("S", key: "shop.example.com"))
        #expect(rows[1].lead?.drawable == .symbol("checkmark.circle.fill", tone: .success, status: true))
        #expect(rows[2].tap == "pair" && rows[2].lead?.drawable == .symbol("link", tone: .accent, status: false))
        #expect(rows[3].people.map(\.color) == [4, nil])
        #expect(rows[3].people.map(\.colorIndex) == [4, PeoplePalette.index(for: "p2")])
    }

    @Test func anOlderDocumentDecodesAsBefore() throws {
        let json = """
        {"version":1,"sections":[{"id":"s","title":"Today","rows":[
          {"id":"r1","title":"Milk","emoji":"🥛","detail":"9:00","actions":[{"id":"done","title":"Done"}],
           "people":[{"id":"alice","name":"Alice"}]}]}]}
        """
        let doc = try decode(TabDocument.self, json)
        let row = try #require(doc.sections.first?.rows.first)
        #expect(doc.sections[0].preview == 0 && doc.sections[0].previewRows == nil)
        #expect(row.lead == nil && row.tap == nil && row.emoji == "🥛")
        #expect(row.people[0].color == nil && row.people[0].colorIndex == PeoplePalette.index(for: "alice"))
        // Encoded again, it carries no new keys.
        let again = String(decoding: try JSONEncoder().encode(doc), as: UTF8.self)
        for key in ["preview", "lead", "tap", "color", "confirm"] { #expect(!again.contains("\"\(key)\"")) }
    }

    @Test func aLeadTheAppCannotDrawFallsBack() throws {
        #expect(TabLead(symbol: "rocket-of-a-newer-hub").drawable == nil)
        #expect(TabLead().drawable == nil)
        // A monogram wins over a symbol (the hub allows one), and keeps at most two characters.
        #expect(TabLead(symbol: "key", monogram: "abc").drawable == .monogram("AB", key: nil))
        // An unknown tone is neutral; a malformed lead is dropped, not the row.
        let row = try decode(TabRow.self, #"{"id":"r","title":"t","lead":{"symbol":"key","tone":"sparkly"}}"#)
        #expect(row.lead?.tone == .neutral)
        let broken = try decode(TabRow.self, #"{"id":"r","title":"t","lead":"key","emoji":"🔑"}"#)
        #expect(broken.lead == nil && broken.emoji == "🔑")
    }

    @Test func aPageCarriesALead() throws {
        let page = try decode(TabPage.self, #"{"version":1,"title":"Mac","lead":{"symbol":"laptop"}}"#)
        #expect(page.lead?.drawable == .symbol("laptopcomputer", tone: .neutral, status: false))
    }

    @Test func anActionResultMayNameAConfirmation() throws {
        let result = try decode(TabActionResult.self, #"{"toast":"Saved","confirm":"cf_01"}"#)
        #expect(result.confirm == "cf_01" && result.toast == "Saved")
        #expect(try decode(TabActionResult.self, #"{"toast":"Saved"}"#).confirm == nil)
        #expect(try decode(TabActionResult.self, #"{"confirm":""}"#).confirm == nil)
    }

    // MARK: Preview

    @Test(arguments: [
        // (preview, rows, rows shown or nil for all)
        (0, 9, nil as Int?), (4, 3, nil), (4, 4, nil), (4, 5, nil), (4, 6, 4), (4, 8, 4), (1, 2, nil), (1, 3, 1),
    ])
    func previewFoldsOnlyWhenItSavesMoreThanOneRow(preview: Int, count: Int, shown: Int?) {
        let rows = (0..<count).map { TabRow(id: "r\($0)", title: "Row \($0)") }
        let section = TabSection(id: "s", rows: rows, preview: preview)
        #expect(section.previewRows?.count == shown)
        if let shown { #expect(section.previewRows?.map(\.id) == rows.prefix(shown).map(\.id)) }
    }

    @Test func aNegativePreviewIsNone() throws {
        let section = try decode(TabSection.self, #"{"id":"s","preview":-3,"rows":[]}"#)
        #expect(section.preview == 0)
    }

    // MARK: Colours

    @Test func aPersonsColourIsTheHubsElseTheHash() {
        #expect(TabPerson(id: "alice", name: "A", color: 4).colorIndex == 4)
        #expect(TabPerson(id: "alice", name: "A").colorIndex == PeoplePalette.index(for: "alice"))
        // Out of the palette: the hash.
        #expect(TabPerson(id: "alice", name: "A", color: 9).colorIndex == PeoplePalette.index(for: "alice"))
        #expect(PeoplePalette.familyOrder == [1, 4, 2, 3, 5, 0, 6, 7])
    }

    @Test func theMutedSolidsAreTheOwnersPicks() {
        let solids = PeoplePalette.entries.map { String(format: "#%06X", Int($0.darkSolid)) }
        #expect(solids == ["#2F6FC4", "#7F57AD", "#C7862E", "#C24E68", "#2A8698", "#3E9E5C", "#5B5AB8", "#8C7458"])
    }

    /// docs/snippets/people-palette.json carries `dark_solid` once the contract has it (the H1 package).
    @Test func theMutedSolidsMatchTheSnippet() throws {
        struct Snippet: Decodable {
            struct Color: Decodable { let dark_solid: String? }
            let palette: [Color]
            let family_order: [Int]?
        }
        let snippet = try JSONDecoder().decode(Snippet.self, from: Data(contentsOf: Repo.url("docs/snippets/people-palette.json")))
        let solids = PeoplePalette.entries.map { String(format: "#%06X", Int($0.darkSolid)) }
        #expect(snippet.palette.map { $0.dark_solid?.uppercased() } == solids)
        #expect(snippet.family_order == PeoplePalette.familyOrder)
    }

    // MARK: Icons

    @Test func theStatusIconsAreMarkedInTheSnippet() throws {
        struct Snippet: Decodable {
            struct Icon: Decodable { let status: Bool? }
            let icons: [String: Icon]
        }
        let snippet = try JSONDecoder().decode(Snippet.self, from: Data(contentsOf: Repo.url("docs/snippets/tab-icons.json")))
        #expect(Set(snippet.icons.filter { $0.value.status == true }.keys) == TabIcons.statusNames)
        #expect(TabIcons.statusNames.allSatisfy { TabIcons.sfSymbol($0) != nil })
        #expect(TabIcons.sfSymbol("reset") == "arrow.counterclockwise" && !TabIcons.isStatus("reset"))
    }
}

@Suite("Account: the family's colours")
struct AccountPeopleColorsTests {
    @Test func theAccountCarriesTheFamilysColours() throws {
        let json = #"{"id":"a","name":"F","members":[],"invites":[],"modules":[],"people_colors":{"p1":1,"p2":4,"p3":12}}"#
        let account = try HubJSON.decoder().decode(Account.self, from: Data(json.utf8))
        #expect(account.peopleColors == ["p1": 1, "p2": 4], "an index outside the palette is dropped")
        #expect(account.colorIndex(of: "p2") == 4 && account.colorIndex(of: "p3") == PeoplePalette.index(for: "p3"))
        let old = try HubJSON.decoder().decode(Account.self, from: Data(#"{"id":"a","name":"F"}"#.utf8))
        #expect(old.peopleColors == nil)
    }

    @Test func theFakeHubOrdersTheFamilyByJoining() async throws {
        let account = try await FakeHubDemoTests.hub().account()
        let colors = try #require(account.peopleColors)
        #expect(["per_alice", "per_sam", "per_bella", "per_riley", "per_dana"].map { colors[$0] } == [1, 4, 2, 3, 5])
    }
}
