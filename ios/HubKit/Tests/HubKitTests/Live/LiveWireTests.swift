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
