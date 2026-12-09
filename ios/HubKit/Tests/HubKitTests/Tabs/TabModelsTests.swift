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
        #expect(snippet.icons.mapValues(\.sf_symbol) == TabIcons.sfSymbols)
        #expect(TabIcons.names == snippet.icons.keys.sorted())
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

    @Test func aModuleWithoutATabOrWithABrokenOneHasNone() throws {
        let base = #""id":"school","name":"School","enabled":true,"configured":true,"healthy":true"#
        #expect(try HubJSON.decoder().decode(AccountModule.self, from: Data("{\(base)}".utf8)).tab == nil)
        #expect(try HubJSON.decoder().decode(AccountModule.self, from: Data(#"{\#(base),"tab":null}"#.utf8)).tab == nil)
        #expect(try HubJSON.decoder().decode(AccountModule.self, from: Data(#"{\#(base),"tab":"list"}"#.utf8)).tab == nil,
                "a tab this app cannot read does not break the module")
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
