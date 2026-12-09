import Foundation
@testable import HubKit
import Testing

@Suite("Push: opening and checking a payload")
struct PushOpenerTests {
    static let bundle = "com.devxpro.familyhub"
    static let hub = HubOrigin("https://hub.example.com")!
    static let entry = PushDeviceEntry.make(origin: hub, personID: "per_alice", platform: .ios)
    static let cap = String(repeating: "c", count: 43)

    static func opener(_ entries: [PushDeviceEntry] = [entry]) -> PushOpener {
        PushOpener(store: InMemoryPushKeyStore(entries), bundle: bundle)
    }

    /// Seals raw JSON for the test entry.
    static func seal(json: String, entry: PushDeviceEntry = entry) throws -> String {
        try PushSeal.seal(padded: PushSeal.pad(Data(json.utf8)), key: entry.sealKey,
                          associatedData: PushSeal.associatedData(bundle: bundle, device: entry.deviceID), nonce: nil)
    }

    static func open(json: String) throws(PushOpenError) -> OpenedPush {
        let s: String
        do { s = try seal(json: json) } catch { preconditionFailure("\(error)") }
        return try opener().open(r: entry.deviceID, s: s)
    }

    static func call(_ change: (inout [String: Any]) -> Void = { _ in }) -> String {
        var obj: [String: Any] = ["v": 1, "hub": "https://hub.example.com", "kind": "call", "id": "ntf_1",
                                  "module": "notes", "title": "Ring", "t0": 1_765_357_200_000,
                                  "exp": 1_765_357_245_000, "cap": cap,
                                  "api": "https://hub.example.com/api/notify/public/v1"]
        change(&obj)
        let data = try! JSONSerialization.data(withJSONObject: obj, options: [.sortedKeys, .withoutEscapingSlashes])
        return String(decoding: data, as: UTF8.self)
    }

    @Test func aPayloadTheAppSealsOpensAsItWas() throws {
        let payload = PushPayload(hub: "https://hub.example.com", kind: .alert, id: "ntf_2", module: "notes",
                                  moduleName: "Notes", title: "Hi", body: "Text", url: "https://example.com/x",
                                  urgent: true)
        let s = try PushSeal.seal(payload, key: Self.entry.sealKey, bundle: Self.bundle, device: Self.entry.deviceID)
        let opened = try Self.opener().open(r: Self.entry.deviceID, s: s)
        #expect(opened.payload == payload)
        #expect(opened.call == nil)
        #expect(opened.origin == Self.hub)
        // Padded to a multiple of 256, with at least one zero byte.
        let raw = try #require(Data(base64Encoded: s))
        #expect((raw.count - 28) % PushSeal.block == 0)
    }

    @Test func paddingAddsAtLeastOneZeroAndStripRemovesThemAll() {
        #expect(PushSeal.pad(Data(count: 0)).count == 256)
        #expect(PushSeal.pad(Data(repeating: 1, count: 255)).count == 256)
        #expect(PushSeal.pad(Data(repeating: 1, count: 256)).count == 512)
        let padded = PushSeal.pad(Data("{}".utf8))
        #expect(PushSeal.strip(padded) == Data("{}".utf8))
        #expect(PushSeal.strip(Data(count: 4)).isEmpty)
    }

    @Test func aCallOpensWithItsCall() throws {
        let opened = try Self.open(json: Self.call())
        let call = try #require(opened.call)
        #expect(call.origin == Self.hub)
        #expect(call.id == "ntf_1")
        #expect(call.device == Self.entry.deviceID)
        #expect(call.cap == Self.cap)
    }

    @Test func emptyAndUnknownFieldsAreIgnored() throws {
        let opened = try Self.open(json: Self.call { $0["subtitle"] = ""; $0["future"] = ["x": 1] })
        #expect(opened.payload.subtitle == nil)
        #expect(opened.payload.urgent == false)
    }

    @Test func aMalformedPushIsRefused() throws {
        let s = try Self.seal(json: Self.call())
        let o = Self.opener()
        #expect(throws: PushOpenError.malformed) { try o.open(r: "short", s: s) }
        #expect(throws: PushOpenError.malformed) { try o.open(r: "has a space in it, so no", s: s) }
        #expect(throws: PushOpenError.malformed) { try o.open(r: Self.entry.deviceID, s: "not base64!") }
        #expect(throws: PushOpenError.malformed) { try o.open(r: Self.entry.deviceID, s: Data(count: 27).base64EncodedString()) }
        #expect(throws: PushOpenError.malformed) { try o.open(["r": Self.entry.deviceID]) }
        #expect(throws: PushOpenError.malformed) { try o.open(["r": 1, "s": s]) }
        #expect(throws: PushOpenError.malformed) {
            try o.open(r: Self.entry.deviceID, s: Data(count: 9000).base64EncodedString())
        }
    }

    @Test func anUnknownDeviceAndAKeychainFailureAreTheirOwn() throws {
        let s = try Self.seal(json: Self.call())
        #expect(throws: PushOpenError.unknownDevice) { try Self.opener([]).open(r: Self.entry.deviceID, s: s) }
        struct Broken: PushKeyStore {
            func entry(deviceID: String) throws -> PushDeviceEntry? { throw KeychainError(status: -25308) }
            func entries(origin: HubOrigin, personID: String) throws -> [PushDeviceEntry] { [] }
            func allEntries() throws -> [PushDeviceEntry] { [] }
            func save(_ entry: PushDeviceEntry) throws {}
            func delete(deviceID: String) throws {}
        }
        #expect(throws: PushOpenError.keychain(-25308)) {
            try PushOpener(store: Broken(), bundle: Self.bundle).open(r: Self.entry.deviceID, s: s)
        }
    }

    @Test func aPayloadOfAnotherEntryDoesNotOpen() throws {
        let other = PushDeviceEntry.make(origin: Self.hub, personID: "per_alice", platform: .ios)
        let s = try Self.seal(json: Self.call(), entry: other)
        // Filed under this entry's id: the key and the id both differ from what it was sealed for.
        #expect(throws: PushOpenError.cannotOpen) { try Self.opener([Self.entry, other]).open(r: Self.entry.deviceID, s: s) }
    }

    @Test func notJSONAndAnUnknownKindAreRefused() {
        #expect(throws: PushOpenError.notJSON) { try Self.open(json: "not json") }
        #expect(throws: PushOpenError.notJSON) { try Self.open(json: Self.call { $0["kind"] = "page" }) }
        #expect(throws: PushOpenError.notJSON) { try Self.open(json: Self.call { $0["id"] = nil }) }
        #expect(throws: PushOpenError.notJSON) { try Self.open(json: Self.call { $0["v"] = nil }) }
    }

    @Test func anotherVersionIsRefused() {
        #expect(throws: PushOpenError.unsupportedVersion(2)) { try Self.open(json: Self.call { $0["v"] = 2 }) }
        #expect(throws: PushOpenError.unsupportedVersion(2)) { try Self.open(json: #"{"v":2,"whatever":true}"#) }
    }

    @Test func aPayloadOfAnotherHubIsRefused() {
        #expect(throws: PushOpenError.wrongHub) {
            try Self.open(json: Self.call { $0["hub"] = "https://evil.example.net" })
        }
        #expect(throws: PushOpenError.wrongHub) { try Self.open(json: Self.call { $0["hub"] = "http://hub.example.com" }) }
        #expect(throws: PushOpenError.wrongHub) { try Self.open(json: Self.call { $0["hub"] = "" }) }
        // The same origin spelled differently is the same hub.
        #expect(throws: Never.self) { try Self.open(json: Self.call { $0["hub"] = "https://Hub.Example.com/" }) }
    }

    @Test func aCallMustCarryEveryCallField() {
        for key in ["api", "cap", "t0", "exp"] {
            #expect(throws: PushOpenError.badCall, "without \(key)") { try Self.open(json: Self.call { $0[key] = nil }) }
        }
        #expect(throws: PushOpenError.badCall, "a short cap") { try Self.open(json: Self.call { $0["cap"] = "abc" }) }
        #expect(throws: PushOpenError.badCall, "a cap outside base64url") {
            try Self.open(json: Self.call { $0["cap"] = String(repeating: "+", count: 43) })
        }
        #expect(throws: PushOpenError.badCall, "exp not after t0") {
            try Self.open(json: Self.call { $0["exp"] = 1_765_357_200_000 })
        }
        // An alert with only some call fields is refused too.
        #expect(throws: PushOpenError.badCall) {
            try Self.open(json: Self.call { $0["kind"] = "alert"; $0["api"] = nil })
        }
    }

    /// The hub stamps alerts with `t0` too: an alert with `t0` opens as an alert; any other call field refuses it.
    @Test func anAlertWithT0OpensAndOtherCallFieldsRefuseIt() throws {
        func alert(_ change: (inout [String: Any]) -> Void = { _ in }) -> String {
            Self.call {
                $0["kind"] = "alert"
                for key in ["exp", "cap", "api"] { $0[key] = nil }
                change(&$0)
            }
        }
        let opened = try Self.open(json: alert())
        #expect(opened.payload.kind == .alert && opened.payload.t0 == 1_765_357_200_000 && opened.call == nil)
        let callFields: [String: Any] = ["exp": 1_765_357_245_000, "cap": Self.cap,
                                         "api": "https://hub.example.com/api/notify/public/v1"]
        for (key, value) in callFields {
            #expect(throws: PushOpenError.badCall, "an alert with \(key)") {
                try Self.open(json: alert { $0[key] = value })
            }
        }
        // A test alert with `t0` opens as an alert; a test call with every call field rings.
        let testAlert = try Self.open(json: alert { $0["kind"] = "test" })
        #expect(testAlert.call == nil)
        #expect(try Self.open(json: Self.call { $0["kind"] = "test" }).call != nil)
    }

    @Test func aCallWithoutCapIsRefused() {
        #expect(throws: PushOpenError.badCall) { try Self.open(json: Self.call { $0["cap"] = nil }) }
        #expect(throws: PushOpenError.badCall) { try Self.open(json: Self.call { $0["kind"] = "test"; $0["cap"] = nil }) }
    }

    @Test func aCallsAPIMustBeItsHubs() {
        for api in ["https://evil.example.net/api/notify/public/v1", "https://hub.example.com/api/notify/public/v2",
                    "https://hub.example.com/x/api/notify/public/v1", "http://hub.example.com/api/notify/public/v1",
                    "https://hub.example.com:8443/api/notify/public/v1"] {
            #expect(throws: PushOpenError.wrongAPI, "\(api)") { try Self.open(json: Self.call { $0["api"] = api }) }
        }
    }

    @Test func aLinkMustBeHTTPS() {
        for url in ["http://example.com/x", "javascript:alert(1)", "familyhub://open", "https://", "not a url"] {
            #expect(throws: PushOpenError.badURL, "\(url)") { try Self.open(json: Self.call { $0["url"] = url }) }
        }
        #expect(throws: Never.self) { try Self.open(json: Self.call { $0["url"] = "HTTPS://example.com/ok" }) }
    }
}
