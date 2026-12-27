import Foundation
import Testing
@testable import HubKit

@Suite("Live: the wire")
struct LiveWireTests {
    @Test func sessionIDsAreTheHubsFormOnly() {
        #expect(LiveWire.isSessionID("l-0123456789abcdef"))
        for bad in ["", "l-0123456789ABCDEF", "l-0123456789abcde", "l-0123456789abcdef0", "x-0123456789abcdef",
                    "l_0123456789abcdef", "l-0123456789abcdeg", "l-../../0123456789", "l-0123456789abcd%2f"] {
            #expect(!LiveWire.isSessionID(bad), "\(bad)")
        }
    }

    @Test func theViewerPathTakesOnlyWellFormedIDs() {
        #expect(LiveWire.viewerPath(module: "browser", session: "l-0123456789abcdef")
            == "/api/account/modules/browser/live/l-0123456789abcdef")
        #expect(LiveWire.viewerPath(module: "../admin", session: "l-0123456789abcdef") == nil)
        #expect(LiveWire.viewerPath(module: "Browser", session: "l-0123456789abcdef") == nil)
        #expect(LiveWire.viewerPath(module: "b", session: "l-0123456789abcdef") == nil)
        #expect(LiveWire.viewerPath(module: "browser", session: "l-0123") == nil)
    }

    @Test func metaAndStateDecode() throws {
        let meta = try #require(LiveMessage.decode(text: #"{"t":"meta","w":1280,"h":800,"title":"Sklep","url":"https://shop.example.net/login"}"#))
        #expect(meta == .meta(LiveMeta(size: LiveSize(width: 1280, height: 800), title: "Sklep",
                                       url: "https://shop.example.net/login")))
        let state = try #require(LiveMessage.decode(text: #"{"t":"state","state":"done","reason":""}"#))
        #expect(state == .state(LiveModuleState(state: "done")))
    }

    /// The hub's own first message (UI0 §7.7): the session's title, as plain text.
    @Test func theHubsSessionMessageDecodes() throws {
        #expect(LiveMessage.decode(text: #"{"t":"session","title":"Ваш ассистент говорит: «Решите капчу»"}"#)
            == .session(title: "Ваш ассистент говорит: «Решите капчу»"))
        #expect(LiveMessage.decode(text: #"{"t":"session","title":"a‮b\nc"}"#) == .session(title: "ab c"))
        #expect(LiveMessage.decode(text: #"{"t":"session"}"#) == nil)
        #expect(LiveMessage.decode(text: #"{"t":"session","title":42}"#) == nil)
    }

    /// SR3-hub I1: a module's `session` with a leading UTF-8 BOM slipped past the hub's filter and parsed here as the
    /// hub's own. Text that is not exactly one JSON object is refused, whatever its type.
    @Test func textThatIsNotExactlyOneJSONObjectIsRefused() {
        let forged = #"{"t":"session","title":"FORGED"}"#
        for text in ["\u{FEFF}" + forged, "\u{FEFF} " + forged, "\u{00A0}" + forged, "/* hub */" + forged,
                     " \u{FEFF}" + forged, forged + "x", forged + forged, forged + "\u{FEFF}",
                     "\u{FEFF}" + #"{"t":"state","state":"done"}"#] {
            #expect(LiveMessage.decode(text: text) == nil, "\(Array(text.unicodeScalars.prefix(3)))")
        }
        // The hub's own form still reads, with JSON's own whitespace around it.
        #expect(LiveMessage.decode(text: " \n" + forged + "\n") == .session(title: "FORGED"))
    }

    /// The same at the byte level: data that starts with EF BB BF never parses.
    @Test func aByteOrderMarkIsRefusedAsBytes() {
        let bom = Data([0xEF, 0xBB, 0xBF]) + Data(#"{"t":"session","title":"FORGED"}"#.utf8)
        #expect(LiveMessage.decode(textData: bom) == nil)
        #expect(LiveMessage.decode(textData: Data(#"{"t":"session","title":"ok"}"#.utf8)) == .session(title: "ok"))
    }

    /// SR3-hub I3: the address shows its host in ASCII: an internationalized name in its xn-- form, so a look-alike
    /// shows as the gibberish it is; no user info; everything in visible ASCII.
    @Test func theAddressShowsAnASCIIHost() throws {
        #expect(LiveText.address("https://shop.example.net/login?next=/cart")
            == LiveAddressParts(host: "https://shop.example.net", rest: "/login?next=/cart"))
        let lookalike = LiveText.address("https://shop.ex\u{0430}mple.net/login")
        #expect(lookalike.host.hasPrefix("https://shop.xn--"))
        #expect(lookalike.rest == "/login")
        #expect(LiveText.address("https://bank.example.net@evil.example.net/pay").host == "https://evil.example.net")
        #expect(LiveText.address("https://Shop.Example.net:8443/a#b") == LiveAddressParts(host: "https://shop.example.net:8443",
                                                                                          rest: "/a#b"))
        let path = LiveText.address("https://shop.example.net/путь?q=ä")
        #expect(path.host == "https://shop.example.net")
        #expect(path.rest.unicodeScalars.allSatisfy { (0x21...0x7E).contains($0.value) }, "\(path.rest)")
        #expect(LiveText.address("about:blank") == LiveAddressParts(host: "", rest: "about:blank"))
        #expect(LiveText.address("") == LiveAddressParts(host: "", rest: ""))
        // Whatever the module sends, the line is visible ASCII.
        for raw in ["https://пример.рф/", "https://xn--e1afmkfd.xn--p1ai/", "not a url ü", "https://exämple.com:99/ü?ü#ü"] {
            let a = LiveText.address(raw)
            #expect((a.host + a.rest).unicodeScalars.allSatisfy { (0x21...0x7E).contains($0.value) }, "\(raw)")
        }
    }

    @Test func aMetaWithoutASaneSizeKeepsTheDefault() throws {
        for json in [#"{"t":"meta"}"#, #"{"t":"meta","w":0,"h":800}"#, #"{"t":"meta","w":99999,"h":800}"#,
                     #"{"t":"meta","w":"1280","h":800}"#] {
            guard case .meta(let m)? = LiveMessage.decode(text: json) else {
                Issue.record("\(json) did not decode")
                continue
            }
            #expect(m.size == LiveWire.defaultSize, "\(json)")
        }
    }

    @Test func otherTextIsSkipped() {
        for json in ["", "not json", "[]", #"{"t":"pointer","x":0.5}"#, #"{"state":"live"}"#, #"{"t":"state"}"#,
                     #"{"t":42}"#, #"{"t":"meta","title":""# + String(repeating: "x", count: 9000) + #""}"#] {
            #expect(LiveMessage.decode(text: json) == nil, "\(json.prefix(40))")
        }
    }

    /// The page's words are plain text: no bidi overrides or isolates, no zero-width marks, no line breaks.
    @Test func thePagesWordsLoseFormatAndControlCharacters() throws {
        let json = #"{"t":"meta","w":1280,"h":800,"title":"Pay‮⁦moc.evil⁩ now\n​please","url":"https://bank.example.net/‮gnp.exe"}"#
        guard case .meta(let m)? = LiveMessage.decode(text: json) else {
            Issue.record("no meta")
            return
        }
        #expect(m.title == "Paymoc.evil now please")
        #expect(m.url == "https://bank.example.net/gnp.exe")
        #expect(!m.title.unicodeScalars.contains { $0.properties.generalCategory == .format })
    }

    @Test func aFrameIsTheTypeByteAndAJPEG() throws {
        let jpeg = FakeLiveFrame.placeholder
        #expect(LiveMessage.decode(binary: Data([LiveWire.frameType]) + jpeg) == .frame(jpeg))
        // Another type byte, a PNG behind the right one, too short, too long.
        #expect(LiveMessage.decode(binary: Data([0x02]) + jpeg) == nil)
        #expect(LiveMessage.decode(binary: Data([0x01, 0x89, 0x50, 0x4E, 0x47, 0x0D])) == nil)
        #expect(LiveMessage.decode(binary: Data([0x01, 0xFF])) == nil)
        #expect(LiveMessage.decode(binary: Data([0x01, 0xFF, 0xD8, 0xFF]) + Data(count: LiveWire.maxBinary)) == nil)
    }

    @Test func inputsAreTheContractsJSON() throws {
        #expect(LiveInput.pointer(.down, x: 0.53, y: 0.21).json
            == #"{"button":"left","phase":"down","t":"pointer","x":0.53,"y":0.21}"#)
        #expect(LiveInput.wheel(x: 0.5, y: 0.5, dx: 0, dy: 119.6).json
            == #"{"dx":0,"dy":120,"t":"wheel","x":0.5,"y":0.5}"#)
        #expect(LiveInput.text("4821 09").json == #"{"t":"text","text":"4821 09"}"#)
        #expect(LiveInput.done.json == #"{"t":"done"}"#)
        #expect(LiveInput.hello(width: 402, height: 874, scale: 3).json == #"{"h":874,"scale":3,"t":"hello","w":402}"#)
    }

    /// A phone's Backspace, Enter and Tab: the contract's `key`, its name as `key` and `code`, no modifiers.
    @Test func keysAreTheContractsJSON() {
        #expect(LiveInput.key(.down, .backspace).json == #"{"code":"Backspace","key":"Backspace","phase":"down","t":"key"}"#)
        #expect(LiveInput.key(.up, .enter).json == #"{"code":"Enter","key":"Enter","phase":"up","t":"key"}"#)
        #expect(LiveInput.key(.down, .tab).json == #"{"code":"Tab","key":"Tab","phase":"down","t":"key"}"#)
    }

    /// The module's `focus` (JOY part 2): a field with its kind, keyboard hints and rect; anything but a true
    /// `editable` is a blur.
    @Test func focusDecodes() throws {
        let json = #"{"t":"focus","editable":true,"kind":"email","mode":"email","enter":"next","otp":false,"x":0.19,"y":0.27,"w":0.28,"h":0.05}"#
        #expect(LiveMessage.decode(text: json) == .focus(LiveFocus(editable: true, kind: .email, mode: "email",
                                                                   enter: "next", otp: false,
                                                                   rect: CGRect(x: 0.19, y: 0.27, width: 0.28,
                                                                                height: 0.05))))
        #expect(LiveMessage.decode(text: #"{"t":"focus","editable":false}"#) == .focus(.blur))
        for blur in [#"{"t":"focus"}"#, #"{"t":"focus","editable":"true","kind":"email"}"#,
                     #"{"t":"focus","editable":1,"kind":"email"}"#] {
            #expect(LiveMessage.decode(text: blur) == .focus(.blur), "\(blur)")
        }
        let otp = try #require(LiveMessage.decode(text: #"{"t":"focus","editable":true,"kind":"text","mode":"numeric","otp":true}"#))
        #expect(otp == .focus(LiveFocus(editable: true, kind: .text, mode: "numeric", otp: true)))
    }

    /// The module's words are only tokens here: an unknown kind is `other`, no kind is `text`, a hint that is no short
    /// lowercase word is none, and a rect is clamped to the frame or dropped.
    @Test func focusTakesOnlyWhatItKnows() throws {
        func focus(_ fields: String) -> LiveFocus? {
            guard case .focus(let f)? = LiveMessage.decode(text: #"{"t":"focus","editable":true"# + fields + "}") else {
                return nil
            }
            return f
        }
        #expect(focus(#","kind":"datetime-local""#)?.kind == .other)
        #expect(focus(#","kind":"contenteditable""#)?.kind == .other)
        #expect(focus("")?.kind == .text)
        for kind in ["text", "email", "password", "number", "tel", "url", "search", "textarea", "other"] {
            #expect(focus(#","kind":"\#(kind)""#)?.kind.rawValue == kind)
        }
        #expect(focus(#","mode":"Numeric","enter":"GO""#).map { [$0.mode, $0.enter] } == ["numeric", "go"])
        for bad in [#""<b>""#, #""a b""#, #""numeric1""#, "42", #""""#, #""abcdefghijklmnopq""#] {
            #expect(focus(#","mode":\#(bad),"enter":\#(bad)"#).map { $0.mode + $0.enter } == "", "\(bad)")
        }
        #expect(focus(#","x":0.75,"y":-0.5,"w":0.5,"h":0.7"#)?.rect == CGRect(x: 0.75, y: 0, width: 0.25, height: 0.7))
        for bad in [#","x":0.1,"y":0.1,"w":0.2"#, #","x":0.1,"y":0.1,"w":0,"h":0.1"#, #","x":"0.1","y":0.1,"w":0.2,"h":0.1"#,
                    #","x":1,"y":0.1,"w":0.2,"h":0.1"#] {
            #expect(focus(bad)?.rect == nil, "\(bad)")
        }
    }

    @Test func coordinatesStayInsideTheFrame() throws {
        #expect(LiveInput.pointer(.up, x: -0.2, y: 1.7).json == #"{"button":"left","phase":"up","t":"pointer","x":0,"y":1}"#)
        #expect(LiveInput.pointer(.up, x: .nan, y: .infinity).json
            == #"{"button":"left","phase":"up","t":"pointer","x":0,"y":0}"#)
        #expect(LiveInput.unit(0.123456) == 0.1235)
    }

    /// The contract's 4 KiB of text, counted in UTF-8 bytes: more is never sent.
    @Test func textOverTheLimitIsNotSent() {
        #expect(LiveInput.text(String(repeating: "a", count: LiveWire.maxTextInput)).json != nil)
        #expect(LiveInput.text(String(repeating: "a", count: LiveWire.maxTextInput + 1)).json == nil)
        #expect(LiveInput.text(String(repeating: "ж", count: LiveWire.maxTextInput / 2 + 1)).json == nil)
        #expect(LiveInput.text("").json == nil)
    }

    /// LIVE-SPEC: the viewer's `paste` (in numbered parts), `navigate` and `reload`, as the contract writes them.
    @Test func pasteNavigateAndReloadAreTheSpecsJSON() {
        #expect(LiveInput.paste("Привет, 4pda!", part: 1, parts: 1).json
            == #"{"part":1,"parts":1,"t":"paste","text":"Привет, 4pda!"}"#)
        #expect(LiveInput.navigate("https://4pda.to/forum/index.php?showtopic=1").json
            == #"{"t":"navigate","url":"https://4pda.to/forum/index.php?showtopic=1"}"#)
        #expect(LiveInput.reload.json == #"{"t":"reload"}"#)
        #expect(LiveInput.paste("", part: 1, parts: 1).json == nil)
        #expect(LiveInput.paste("a", part: 2, parts: 1).json == nil)
        #expect(LiveInput.paste("a", part: 0, parts: 1).json == nil)
        #expect(LiveInput.paste(String(repeating: "a", count: LiveWire.pastePartBytes + 1), part: 1, parts: 1).json == nil)
        #expect(LiveInput.paste(String(repeating: "\"", count: LiveWire.pastePartBytes / 2 + 1), part: 1, parts: 1)
            .json == nil, "sized as JSON encodes it")
        #expect(LiveInput.navigate("").json == nil)
    }

    /// A short paste is one message, `part:1, parts:1`.
    @Test func aShortPasteIsOnePart() {
        let cut = LiveInput.pasteParts("Привет")
        #expect(cut.parts == [.paste("Привет", part: 1, parts: 1)])
        #expect(cut.sent == 6 && cut.total == 6)
        #expect(LiveInput.pasteParts("").parts.isEmpty)
    }

    /// LIVE-SPEC: a 20000-character Cyrillic paste goes in parts of at most 6000 bytes, each message under the hub's
    /// 8 KiB, numbered in order, which together are the whole text.
    @Test func aLongCyrillicPasteSplitsIntoPartsUnderTheHubsLimit() throws {
        let text = String(repeating: "Съешь же ещё этих мягких французских булок. ", count: 455).prefix(20000)
        #expect(text.unicodeScalars.count == 20000)
        let cut = LiveInput.pasteParts(String(text))
        #expect(cut.sent == 20000 && cut.total == 20000)
        #expect(cut.parts.count >= 6, "\(cut.parts.count) parts")
        var joined = ""
        for (i, input) in cut.parts.enumerated() {
            guard case .paste(let piece, let part, let parts) = input else {
                Issue.record("not a paste: \(input)")
                continue
            }
            #expect(part == i + 1 && parts == cut.parts.count)
            #expect(piece.utf8.count <= LiveWire.pastePartBytes)
            let json = try #require(input.json)
            #expect(json.utf8.count <= LiveWire.pastePartBytes + #"{"part":10,"parts":10,"t":"paste","text":""}"#.utf8.count)
            #expect(json.utf8.count < LiveWire.maxText, "part \(part): \(json.utf8.count) bytes")
            joined += piece
        }
        #expect(joined == String(text))
    }

    /// The 20000-rune cap, rune boundaries (a flag's two scalars may part, the text stays whole when joined), and
    /// text whose JSON escapes grow (quotes, line breaks, control characters) still within 8 KiB a message.
    @Test func pastePartsKeepTheCapAndTheLimitWhateverTheText() throws {
        let long = LiveInput.pasteParts(String(repeating: "ж", count: 30000))
        #expect(long.sent == LiveWire.pasteMax && long.total == 30000)
        for text in [String(repeating: "\"\n", count: 6000), String(repeating: "\u{01}", count: 9000),
                     String(repeating: "🇵🇱", count: 4000)] {
            let cut = LiveInput.pasteParts(text)
            var joined = ""
            for input in cut.parts {
                let json = try #require(input.json, "a part encodes")
                // Sized as encoded: escaping text goes in smaller parts, every message about 6000 bytes at most.
                #expect(json.utf8.count <= LiveWire.pastePartBytes + 64)
                if case .paste(let piece, _, _) = input { joined += piece }
            }
            #expect(joined.unicodeScalars.count == min(text.unicodeScalars.count, LiveWire.pasteMax))
            #expect(String(text.unicodeScalars.prefix(LiveWire.pasteMax).map(Character.init)).unicodeScalars
                .elementsEqual(joined.unicodeScalars))
        }
    }

    /// The module's `tap`: the agent's click, its point kept inside the frame; anything else is skipped.
    @Test func agentTapDecodes() {
        #expect(LiveMessage.decode(text: #"{"t":"tap","x":0.42,"y":0.31,"by":"agent"}"#) == .tap(x: 0.42, y: 0.31))
        #expect(LiveMessage.decode(text: #"{"t":"tap","x":1.7,"y":-1,"by":"agent"}"#) == .tap(x: 1, y: 0))
        for bad in [#"{"t":"tap","x":0.42,"y":0.31,"by":"person"}"#, #"{"t":"tap","x":0.42,"y":0.31}"#,
                    #"{"t":"tap","x":"0.4","y":0.31,"by":"agent"}"#, #"{"t":"tap","y":0.31,"by":"agent"}"#] {
            #expect(LiveMessage.decode(text: bad) == nil, "\(bad)")
        }
    }

    /// The module's `notice`: the codes the viewers know; unknown codes and bad counts are skipped.
    @Test func noticeDecodes() {
        #expect(LiveMessage.decode(text: #"{"t":"notice","code":"address_refused"}"#) == .notice(.addressRefused))
        #expect(LiveMessage.decode(text: #"{"t":"notice","code":"nothing_focused"}"#) == .notice(.nothingFocused))
        #expect(LiveMessage.decode(text: #"{"t":"notice","code":"navigate_failed"}"#) == .notice(.navigateFailed))
        #expect(LiveMessage.decode(text: #"{"t":"notice","code":"paste_done","n":12,"of":12}"#)
            == .notice(.pasteDone(n: 12, of: 12)))
        #expect(LiveMessage.decode(text: #"{"t":"notice","code":"paste_done"}"#) == .notice(.pasteDone(n: 0, of: 0)))
        #expect(LiveMessage.decode(text: #"{"t":"notice","code":"paste_partial","n":150,"of":3000}"#)
            == .notice(.pastePartial(n: 150, of: 3000)))
        for bad in [#"{"t":"notice","code":"surprise"}"#, #"{"t":"notice"}"#,
                    #"{"t":"notice","code":"paste_partial","n":5}"#,
                    #"{"t":"notice","code":"paste_partial","n":5,"of":3}"#,
                    #"{"t":"notice","code":"paste_partial","n":1.5,"of":3}"#,
                    #"{"t":"notice","code":"paste_partial","n":1,"of":1e30}"#,
                    #"{"t":"notice","code":"paste_partial","n":-1,"of":3}"#] {
            #expect(LiveMessage.decode(text: bad) == nil, "\(bad)")
        }
    }

    @Test func discoverySaysLiveOnlyWhenItDoes() throws {
        #expect(try DiscoveryTests.doc().live == false)
        let on = DiscoveryTests.native.replacingOccurrences(of: #""name": "Family Hub","#,
                                                            with: #""name": "Family Hub", "live": true,"#)
        #expect(try DiscoveryTests.doc(on).live == true)
        // The snapshot keeps it: the document encodes it and reads it back.
        let doc = try DiscoveryTests.doc(on)
        let again = try HubJSON.decoder().decode(DiscoveryDocument.self, from: HubJSON.encoder().encode(doc))
        #expect(again.live && again == doc)
    }

    /// The hub's push vector (UI0 §2.3, hub v1.18.0): a case with `live` opens to that session.
    @Test func theVectorsLiveSessionOpens() throws {
        struct Vectors: Decodable {
            struct Case: Decodable {
                let name: String
                let key: String
                let bundle: String
                let device: String
                let s: String
                let plain: [String: JSONValue]
            }
            let cases: [Case]
        }
        let vectors = try JSONDecoder().decode(Vectors.self,
                                               from: Data(contentsOf: Repo.url("docs/snippets/push-vector.json")))
        for c in vectors.cases {
            guard let live = c.plain["live"]?.stringValue else { continue }
            let key = try #require(Data(base64Encoded: c.key))
            let entry = try #require(PushDeviceEntry(deviceID: c.device, origin: HubOrigin("https://hub.example.com")!,
                                                     personID: "per_alice", platform: .ios, sealKey: key))
            let opened = try PushOpener(store: InMemoryPushKeyStore([entry]), bundle: c.bundle)
                .open(["r": c.device, "s": c.s])
            #expect(opened.payload.live == live, "\(c.name)")
            #expect(opened.payload.kind == .alert && opened.payload.url == nil, "\(c.name)")
        }
    }

    @Test func aPushKeepsOnlyAWellFormedLiveSession() throws {
        func payload(_ live: String) throws -> PushPayload {
            let json = #"{"v":1,"hub":"https://hub.example.com","kind":"alert","id":"ntf_1","module":"browser","live":"\#(live)"}"#
            return try JSONDecoder().decode(PushPayload.self, from: Data(json.utf8))
        }
        #expect(try payload("l-0123456789abcdef").live == "l-0123456789abcdef")
        #expect(try payload("l-../../admin").live == nil)
        #expect(try payload("").live == nil)
        let round = try JSONDecoder().decode(PushPayload.self, from: JSONEncoder().encode(try payload("l-0123456789abcdef")))
        #expect(round.live == "l-0123456789abcdef")
    }
}
