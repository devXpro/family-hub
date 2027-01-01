import Foundation
@testable import HubKit
import Testing

/// The generic tab elements of the UI-0 interface: the attention card, section search, phone variants, the `qr` and
/// `steps` blocks, mono facts, the `copy`/`url`/`live` actions and `TabActionResult.live`, the file-type tints, how a
/// tab's link opens (R9), what a snapshot keeps of them, the sessions admin's models, `lang` and a push's `live`.
@Suite("Tabs: the UI-0 elements")
struct TabElementsTests {
    static func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try HubJSON.decoder().decode(type, from: Data(json.utf8))
    }

    @Test func theAttentionCardReadsWithAnyActionKind() throws {
        let doc = try Self.decode(TabDocument.self, """
        {"version":1,"sections":[],"attention":{"title":"Solve the captcha","subtitle":"Your assistant's request · since 12:18",
         "tone":"warning","action":{"id":"screen","title":"Open browser screen","icon":"screen","live":"l-0123456789abcdef"}}}
        """)
        let attention = try #require(doc.attention)
        #expect(attention.title == "Solve the captcha")
        #expect(attention.subtitle == "Your assistant's request · since 12:18")
        #expect(attention.tone == .warning)
        #expect(attention.action.kind == .live("l-0123456789abcdef"))
        // An unknown tone is a warning; a danger stays one.
        let other = try Self.decode(TabAttention.self, #"{"title":"x","tone":"accent","action":{"id":"a","title":"A"}}"#)
        #expect(other.tone == .warning && other.action.kind == nil)
        let danger = try Self.decode(TabAttention.self, #"{"title":"x","tone":"danger","action":{"id":"a","title":"A"}}"#)
        #expect(danger.tone == .danger)
        // A card the app cannot read is left out, never the whole tab.
        let broken = try Self.decode(TabDocument.self, #"{"version":1,"sections":[],"attention":{"title":"x"}}"#)
        #expect(broken.attention == nil)
    }

    @Test func actionKindsAreHandledByTheApp() throws {
        func action(_ fields: String) throws -> TabAction {
            try Self.decode(TabAction.self, #"{"id":"a","title":"A"\#(fields)}"#)
        }
        #expect(try action(#","copy":"https://hub.example.net/x""#).kind == .copy("https://hub.example.net/x"))
        #expect(try action(#","url":"https://hub.example.net/x""#).kind == .url(URL(string: "https://hub.example.net/x")!))
        #expect(try action(#","url":"http://hub.example.net/x""#).kind == nil, "not https")
        #expect(try action(#","url":"https://user:pw@hub.example.net/x""#).kind == nil, "no credentials")
        #expect(try action(#","live":"l-0123456789abcdef""#).kind == .live("l-0123456789abcdef"))
        #expect(try action(#","live":"l-0123456789ABCDEF""#).kind == nil, "lowercase hex only")
        #expect(try action(#","live":"x-0123456789abcdef""#).kind == nil)
        #expect(try action(#","form":"f","copy":"x""#).kind == nil, "a form is not a local kind")
        #expect(try action("").kind == nil)
        // They round-trip (the snapshot drops them, the tests encode them).
        let a = TabAction(id: "c", title: "Copy", icon: "copy", copy: "text")
        let back = try HubJSON.decoder().decode(TabAction.self, from: HubJSON.encoder().encode(a))
        #expect(back == a)
    }

    @Test func anActionsAnswerMayNameALiveSession() throws {
        let r = try Self.decode(TabActionResult.self, #"{"toast":"Open it","live":"l-0123456789abcdef"}"#)
        #expect(r.live == "l-0123456789abcdef" && r.toast == "Open it")
        let bad = try Self.decode(TabActionResult.self, #"{"toast":"Open it","live":"l-xyz"}"#)
        #expect(bad.live == nil)
    }

    @Test func aSectionsSearchAndPhoneFooter() throws {
        let doc = try Self.decode(TabDocument.self, """
        {"version":1,"sections":[
         {"id":"files","title":"Files","search":"Search files","footer":"7 files","phone":{"footer":"Copy the code"},"rows":[]},
         {"id":"b","search":true,"rows":[]},
         {"id":"c","search":false,"rows":[]},
         {"id":"d","search":"","rows":[]},
         {"id":"e","search":7,"rows":[]}]}
        """)
        #expect(doc.sections[0].search == .placeholder("Search files"))
        #expect(doc.sections[0].phoneFooter == "Copy the code")
        #expect(doc.sections[1].search == .on && doc.sections[1].search?.placeholder == nil)
        #expect(doc.sections[2].search == nil && doc.sections[3].search == nil && doc.sections[4].search == nil)
        #expect(doc.sections[1].phoneFooter == nil)
        let encoded = try JSONSerialization.jsonObject(with: HubJSON.encoder().encode(doc)) as? [String: Any]
        let sections = encoded?["sections"] as? [[String: Any]]
        #expect(sections?[0]["search"] as? String == "Search files")
        #expect(sections?[1]["search"] as? Bool == true)
        #expect(sections?[2]["search"] == nil)
    }

    @Test func qrAndStepsBlocksAndMonoFacts() throws {
        let page = try Self.decode(TabPage.self, """
        {"version":1,"title":"Pairing","blocks":[
         {"type":"qr","title":"Scan","text":"K7QXM2PAR9TDW4HE","caption":"K7QX M2PA R9TD W4HE"},
         {"type":"steps","title":"How","steps":["One","Two"],"phone":{"steps":["Copy","Paste"]}},
         {"type":"steps","steps":["Only"]},
         {"type":"facts","facts":[{"label":"Key","value":"YWKM KTLR","mono":true},{"label":"Checked","value":"now"}]},
         {"type":"qr"}]}
        """)
        #expect(page.blocks[0].kind == .qr && page.blocks[0].caption == "K7QX M2PA R9TD W4HE" && page.blocks[0].isDrawable)
        #expect(page.blocks[1].phoneSteps == ["Copy", "Paste"], "a phone shows the phone's steps")
        #expect(page.blocks[2].phoneSteps == ["Only"])
        #expect(page.blocks[3].facts[0].mono && !page.blocks[3].facts[1].mono)
        #expect(!page.blocks[4].isDrawable, "a qr block without text is skipped")
    }

    @Test func fileTypesHaveTheTintsOfTheContract() throws {
        struct Snippet: Decodable {
            struct Tint: Decodable { let light: String; let dark: String }
            struct Icon: Decodable { let tint: Tint? }
            let icons: [String: Icon]
        }
        let snippet = try JSONDecoder().decode(Snippet.self, from: Data(contentsOf: Repo.url("docs/snippets/tab-icons.json")))
        let tints = snippet.icons.compactMapValues(\.tint)
        #expect(!tints.isEmpty)
        #expect(Set(tints.keys) == Set(TabIcons.tints.keys))
        for (name, tint) in tints {
            #expect(TabIcons.tints[name] == TabTint(light: try #require(TabTint.hex(tint.light)),
                                                    dark: try #require(TabTint.hex(tint.dark))), "\(name)")
        }
        // A tinted lead is drawn in its tint whatever its tone; the globe is a plain symbol.
        #expect(TabLead.symbol("file-pdf", tone: .danger).drawable == .tinted("doc.text", tint: TabTint(light: 0xFF3B30, dark: 0xFF453A)))
        #expect(TabLead.symbol("globe").drawable == .symbol("globe", tone: .neutral, status: false))
        #expect(TabTint.hex("#12345") == nil && TabTint.hex("123456") == nil)
    }

    @Test func aModulesPublicSubPathOpensAtOnce() throws {
        let origin = try #require(HubOrigin("https://hub.example.net"))
        func opens(_ s: String, _ module: String = "browser") -> Bool {
            TabLinks.opensAtOnce(URL(string: s)!, origin: origin, module: module)
        }
        #expect(opens("https://hub.example.net/api/browser/public/f/T0k3n/tickets.pdf"))
        #expect(opens("https://HUB.example.net:443/api/browser/public/f/x"))
        #expect(!opens("https://hub.example.net/api/browser/public/f/x", "vault"), "another module's path")
        #expect(!opens("https://hub.example.net/api/browser/publicx/f"))
        #expect(!opens("https://hub.example.net/api/browser/f/x"))
        #expect(!opens("https://other.example.net/api/browser/public/f/x"))
        #expect(!opens("https://hub.example.net:8443/api/browser/public/f/x"))
        #expect(!opens("http://hub.example.net/api/browser/public/f/x"))
        #expect(!opens("https://u:p@hub.example.net/api/browser/public/f/x"))
        #expect(!opens("https://hub.example.net/api/browser/public/../../api/me"))
        #expect(!opens("https://hub.example.net/api/browser/public/%2e%2e/api/me"))
        #expect(!opens("https://hub.example.net/api/browser/public/a%2Fb"))
    }

    @Test func aSnapshotKeepsNoLiveSessionLinkOrCopy() throws {
        var s = HubSnapshot(origin: HubOrigin("https://hub.example.net")!, personID: "per_alice")
        let doc = TabDocument(sections: [
            TabSection(id: "files", rows: [TabRow(id: "f1", title: "a.pdf", actions: [
                TabAction(id: "download", title: "Download", url: "https://hub.example.net/api/x/public/f"),
                TabAction(id: "copy", title: "Copy link", copy: "https://hub.example.net/api/x/public/f"),
                TabAction(id: "screen", title: "Screen", live: "l-0123456789abcdef"),
                TabAction(id: "delete", title: "Delete", style: .destructive),
            ])], search: .on),
        ], actions: [TabAction(id: "doc", title: "Doc", live: "l-0123456789abcdef")],
           attention: TabAttention(title: "Solve it", action: TabAction(id: "screen", title: "Screen",
                                                                        live: "l-0123456789abcdef")))
        s.setTab("x", language: "en", doc)
        let kept = s.tab("x", language: "en")
        // The shape stays (the next launch draws nothing that moves); no payload does.
        #expect(kept?.attention?.title == "xxxxx xx")
        #expect(kept?.attention?.action == TabAction(id: "placeholder", title: "xxxxxx", held: true))
        #expect(kept?.actions == [TabAction(id: "doc", title: "Doc", held: true)])
        let actions = kept?.sections[0].rows[0].actions ?? []
        #expect(actions.map(\.id) == ["download", "copy", "screen", "delete"])
        #expect(actions.allSatisfy { $0.copy == nil && $0.url == nil && $0.live == nil && $0.kind == nil })
        #expect(actions.map(\.held) == [true, true, true, false])
        #expect(kept?.sections[0].search == .on)
        let disk = String(decoding: try HubJSON.encoder().encode(kept), as: UTF8.self)
        #expect(!disk.contains("public/f") && !disk.contains("l-0123456789abcdef"), "no payload on disk")
    }

    /// The card quotes a module or an assistant: a pairing code, an account. None of it reaches the disk, and a tap on
    /// yesterday's card posts nothing, whatever its action was.
    @Test func ofTheAttentionCardASnapshotKeepsOnlyItsPlace() throws {
        var s = HubSnapshot(origin: HubOrigin("https://hub.example.net")!, personID: "per_alice")
        let card = TabAttention(title: "Type FAKE-1234 on the phone,\nthen wait", subtitle: "请输入 4417 · since 12:18",
                                tone: .danger, action: TabAction(id: "allow", title: "Allow Bella", icon: "check"))
        s.setTab("x", language: "en", TabDocument(sections: [], attention: card))
        let kept = try #require(s.tab("x", language: "en")?.attention)
        #expect(kept.title == "xxxx xxxxxxxxx xx xxx xxxxxx\nxxxx xxxx", "the same lines, in the same width")
        #expect(kept.subtitle == "\u{4E00}\u{4E00}\u{4E00} xxxx x xxxxx xxxxx")
        #expect(kept.tone == .danger && kept.isPlaceholder)
        #expect(kept.action == TabAction(id: "placeholder", title: "xxxxx xxxxx", icon: "check", held: true))
        let data = try HubJSON.encoder().encode(s)
        let disk = String(decoding: data, as: UTF8.self)
        for word in ["FAKE", "1234", "4417", "allow", "Allow", "Bella"] { #expect(!disk.contains(word), "\(word) on disk") }
        #expect(try HubJSON.decoder().decode(HubSnapshot.self, from: data).tab("x", language: "en")?.attention == kept)
        // A card as the hub sends it is the real one.
        #expect(!card.isPlaceholder)
    }

    @Test func theSessionsAdminReadsItsWorkers() throws {
        let w = try Self.decode(AdminWorkers.self, """
        {"limit":3,"max":4,"kinds":[],"workers":[
         {"id":"w-0123456789abcdef","worker":"browser","family":"Our family","person":"Alice","color":1,
          "since":"2026-12-22T11:10:00Z","state":"running","hold_until":"2026-12-22T12:00:00Z"},
         {"id":"w-1","worker":"browser","family":"","person":"","color":null,"since":"2026-12-22T11:16:00Z","state":"stopping","hold_until":null},
         {"id":"w-2","worker":"browser","family":"F","person":"P","color":99,"since":"2026-12-22T11:16:00Z","state":"paused"}]}
        """)
        #expect(w.limit == 3 && w.max == 4 && w.workers.count == 3)
        #expect(w.workers[0].color == 1 && w.workers[0].holdUntil != nil && w.workers[0].state == .running)
        #expect(w.workers[1].color == nil && w.workers[1].holdUntil == nil && w.workers[1].state == .stopping)
        #expect(w.workers[2].color == nil, "an index outside the palette is dropped")
        #expect(w.workers[2].state == .other)
        #expect(w.runningCount == 1, "only running sessions count")
    }

    @Test func theFakeHubsWorkersAskForTheStepUp() async throws {
        let hub = FakeHub(scenario: .default)
        await #expect(throws: HubError.self) { try await hub.adminWorkers(moduleID: "school") }
        await hub.offerWorkers(running: true)
        let w = try await hub.adminWorkers(moduleID: "school")
        #expect(w.workers.count == 3 && w.runningCount == 2)
        do {
            try await hub.stopWorker(moduleID: "school", id: w.workers[0].id)
            Issue.record("a stop needs the step-up")
        } catch let error as HubError {
            #expect(error.code == .stepUpRequired)
        }
    }

    @Test func aDeviceSendsItsLanguage() throws {
        #expect(DeviceRegistration.languageTag("ru") == "ru")
        #expect(DeviceRegistration.languageTag("pt-BR") == "pt-BR")
        #expect(DeviceRegistration.languageTag("zh-Hans") == "zh-Hans")
        #expect(DeviceRegistration.languageTag("x") == nil)
        #expect(DeviceRegistration.languageTag("ru_RU") == nil)
        #expect(DeviceRegistration.languageTag("en-a-b-c-d") == nil, "at most three subtags")
        #expect(DeviceRegistration.languageTag(String(repeating: "a", count: 36)) == nil)
        var r = DeviceRegistration(platform: .ios, bundle: "b", env: .sandbox, voipToken: nil, alertToken: "aa",
                                   sealKey: "k", name: "iPhone")
        r.lang = "ru"
        let json = try JSONSerialization.jsonObject(with: JSONEncoder().encode(r)) as? [String: Any]
        #expect(json?["lang"] as? String == "ru")
        r.lang = nil
        let none = try JSONSerialization.jsonObject(with: JSONEncoder().encode(r)) as? [String: Any]
        #expect(none?["lang"] == nil)
    }

    @Test func aTypedZeroOrOneIsTheLetterItLooksLike() {
        // Vault reads a typed 0 as O and 1 as I (R6 #27): base32 has neither digit, so the phone's own check agrees.
        #expect(ReceiverCode.normalized("k7qx-m2pa r9td w4he") == "K7QXM2PAR9TDW4HE")
        #expect(ReceiverCode.normalized("Y0KM 1TLR") == "YOKMITLR")
        #expect(ReceiverCode.normalized("YOKM ITLR") == ReceiverCode.normalized("Y0KM 1TLR"))
        #expect(ReceiverCode.normalized("2345 67AB") == "234567AB", "the base32 digits stay")
    }

    @Test func discoverySaysLive() throws {
        let base = #"{"name":"Family Hub","version":"1.18.0","api_level":1,"gatekeeper":{"version":"0.12.0","native_level":1,"public_url":"https://hub.example.net","rp_id":"hub.example.net","csrf_header":"X-CSRF","session_scheme":"Bearer"}"#
        let on = try Self.decode(DiscoveryDocument.self, base + #","live":true}"#)
        let off = try Self.decode(DiscoveryDocument.self, base + "}")
        #expect(on.live && !off.live)
    }
}
