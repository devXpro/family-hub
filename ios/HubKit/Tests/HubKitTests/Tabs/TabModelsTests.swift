import Foundation
@testable import HubKit
import Testing

@Suite("Tabs: the manifest's tab, its icons, and discovery's push")
struct TabModelsTests {
    @Test func theIconMapEqualsTheContracts() throws {
        struct Snippet: Decodable {
            struct Icon: Decodable {
                let sf_symbol: String
            }

            let icons: [String: Icon]
        }
        let data = try Data(contentsOf: Repo.url("docs/snippets/tab-icons.json"))
        let snippet = try JSONDecoder().decode(Snippet.self, from: data)
        // The hub package adds "plus" to the snippet (tab redesign): until its branch is merged, it is expected here.
        var expected = snippet.icons.mapValues(\.sf_symbol)
        expected["plus"] = expected["plus"] ?? "plus"
        #expect(expected == TabIcons.sfSymbols)
        #expect(TabIcons.names == expected.keys.sorted())
        #expect(TabIcons.sfSymbol("school") == "graduationcap")
        #expect(TabIcons.sfSymbol("rocket") == nil)
    }

    @Test func anAccountModuleReadsItsTab() throws {
        let json = """
        {"id":"notes","name":"Notes","enabled":true,"configured":true,"healthy":true,
         "tab":{"title":{"en":"Notes","ru":"Заметки","pt-BR":"Notas"},"icon":"list"}}
        """
        let m = try HubJSON.decoder().decode(AccountModule.self, from: Data(json.utf8))
        let tab = try #require(m.tab)
        #expect(tab.icon == "list")
        #expect(tab.sfSymbol == "list.bullet")
        #expect(tab.label("ru") == "Заметки")
        #expect(tab.label("pt-BR") == "Notas")
        #expect(tab.label("pt") == "Notas", "the primary language finds a regional label")
        #expect(tab.label("ru-UA") == "Заметки", "a regional language finds the primary label")
        #expect(tab.label("de") == "Notes", "else English")
        #expect(ModuleTab(title: ["fr": "Notes FR"], icon: "x").label("de") == "Notes FR")
        #expect(ModuleTab(title: [:], icon: "x").label("de") == "")

        // It encodes back with its tab.
        let again = try HubJSON.decoder().decode(AccountModule.self, from: HubJSON.encoder().encode(m))
        #expect(again == m)
    }

    @Test func aTabsPinIsTheViewersAndMissingOnAnOlderHub() throws {
        let base = #""id":"notes","name":"Notes","enabled":true,"configured":true,"healthy":true"#
        func tab(_ extra: String) throws -> ModuleTab? {
            let json = #"{\#(base),"tab":{"title":{"en":"Notes"},"icon":"list"\#(extra)}}"#
            return try HubJSON.decoder().decode(AccountModule.self, from: Data(json.utf8)).tab
        }
        #expect(try tab("")?.pinned == nil, "an older hub says nothing")
        #expect(try tab(#","pinned":true"#)?.pinned == true)
        #expect(try tab(#","pinned":false"#)?.pinned == false)
        #expect(try tab(#","pinned":"yes""#)?.pinned == nil, "a pin this app cannot read does not break the tab")
        let pinned = ModuleTab(title: ["en": "Notes"], icon: "list", pinned: true)
        #expect(try HubJSON.decoder().decode(ModuleTab.self, from: HubJSON.encoder().encode(pinned)) == pinned)
        let unset = ModuleTab(title: ["en": "Notes"], icon: "list")
        #expect(try HubJSON.decoder().decode(ModuleTab.self, from: HubJSON.encoder().encode(unset)).pinned == nil)
    }

    @Test func aTabPinReadsItsFields() throws {
        let pin = try HubJSON.decoder().decode(TabPin.self, from: Data(#"{"id":"notes","name":"Hello notes","pinned":true}"#.utf8))
        #expect(pin == TabPin(id: "notes", name: "Hello notes", pinned: true))
        let bare = try HubJSON.decoder().decode(TabPin.self, from: Data(#"{"id":"notes"}"#.utf8))
        #expect(bare == TabPin(id: "notes", name: "", pinned: false), "a pin never set is off")
    }

    @Test func aModuleWithoutATabOrWithABrokenOneHasNone() throws {
        let base = #""id":"school","name":"School","enabled":true,"configured":true,"healthy":true"#
        #expect(try HubJSON.decoder().decode(AccountModule.self, from: Data("{\(base)}".utf8)).tab == nil)
        #expect(try HubJSON.decoder().decode(AccountModule.self, from: Data(#"{\#(base),"tab":null}"#.utf8)).tab == nil)
        #expect(try HubJSON.decoder().decode(AccountModule.self, from: Data(#"{\#(base),"tab":"list"}"#.utf8)).tab == nil,
                "a tab this app cannot read does not break the module")
    }

    @Test func discoverysTabPinsDefaultsToFalse() throws {
        let old = try DiscoveryTests.doc()
        #expect(old.tabPins == false)
        let on = try DiscoveryTests.doc(DiscoveryTests.native.replacingOccurrences(
            of: #""version": "1.5.0","#, with: #""version": "1.5.0", "tab_pins": true,"#))
        #expect(on.tabPins)
        let again = try HubJSON.decoder().decode(DiscoveryDocument.self, from: HubJSON.encoder().encode(on))
        #expect(again == on)
    }

    @Test func discoverysPushDefaultsToFalse() throws {
        let off = try DiscoveryTests.doc()
        #expect(off.push == false)
        let on = try DiscoveryTests.doc(DiscoveryTests.native.replacingOccurrences(
            of: #""version": "1.5.0","#, with: #""version": "1.5.0", "push": true,"#))
        #expect(on.push)
        let again = try HubJSON.decoder().decode(DiscoveryDocument.self, from: HubJSON.encoder().encode(on))
        #expect(again == on)
    }
}
