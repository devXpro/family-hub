import Foundation
@testable import HubKit
import Testing

/// The vectors of docs/snippets/push-vector.json, which the hub's Go sealer writes: every case opens to its plaintext
/// here, sealing it again with its nonce gives its `s`, and every refusal fails.
@Suite("Push: the sealed payload's vectors")
struct PushVectorTests {
    struct Vectors: Decodable {
        struct Case: Decodable {
            let name: String
            let key: String
            let nonce: String
            let bundle: String
            let device: String
            let aad: String
            let plaintext: String
            let s: String
        }

        struct Refusal: Decodable {
            let name: String
            let key: String
            let aad: String
            let s: String
        }

        let cases: [Case]
        let refuse: [Refusal]

        static func load() throws -> Vectors {
            try JSONDecoder().decode(Vectors.self, from: Data(contentsOf: Repo.url("docs/snippets/push-vector.json")))
        }
    }

    static func data(_ base64: String) throws -> Data { try #require(Data(base64Encoded: base64)) }

    @Test func thereAreCasesAndRefusals() throws {
        let v = try Vectors.load()
        #expect(v.cases.count >= 4)
        #expect(v.cases.contains { $0.name == "alert with a live session" })
        #expect(v.refuse.count >= 4)
    }

    @Test func everyCaseOpensToItsPlaintext() throws {
        for c in try Vectors.load().cases {
            #expect(PushSeal.associatedData(bundle: c.bundle, device: c.device) == Data(c.aad.utf8), "\(c.name)")
            let plaintext = try Self.data(c.plaintext)
            let opened = try PushSeal.open(c.s, key: Self.data(c.key), bundle: c.bundle, device: c.device)
            #expect(opened == PushSeal.strip(plaintext), "\(c.name)")
            #expect(plaintext.count % PushSeal.block == 0, "\(c.name): padded to the block")
            #expect(PushSeal.pad(opened) == plaintext, "\(c.name): the padding is the hub's")
        }
    }

    @Test func sealingACaseWithItsNonceGivesItsS() throws {
        for c in try Vectors.load().cases {
            let s = try PushSeal.seal(padded: Self.data(c.plaintext), key: Self.data(c.key),
                                      associatedData: Data(c.aad.utf8), nonce: Self.data(c.nonce))
            #expect(s == c.s, "\(c.name)")
        }
    }

    @Test func everyRefusalFailsToOpen() throws {
        for r in try Vectors.load().refuse {
            #expect(throws: PushOpenError.cannotOpen, "\(r.name)") {
                try PushSeal.open(r.s, key: Self.data(r.key), associatedData: Data(r.aad.utf8))
            }
        }
    }

    @Test func everyCaseReadsAsItsPayloadThroughTheOpener() throws {
        for c in try Vectors.load().cases {
            let entry = try #require(PushDeviceEntry(deviceID: c.device, origin: HubOrigin("https://hub.example.com")!,
                                                     personID: "per_alice", platform: c.bundle.hasSuffix("watchkitapp")
                                                         ? .watchos : .ios, sealKey: Self.data(c.key)))
            let opener = PushOpener(store: InMemoryPushKeyStore([entry]), bundle: c.bundle)
            let opened = try opener.open(["r": c.device, "s": c.s])
            #expect(opened.entry == entry)
            #expect(opened.payload.hub == "https://hub.example.com")
            #expect(opened.payload.v == 1)
            switch opened.payload.kind {
            case .call:
                let call = try #require(opened.call)
                #expect(opened.payload.title == "Таблетки 💊")
                #expect(opened.payload.spokenText == "Пора принять таблетки.")
                #expect(opened.payload.moduleName == "Hello notes")
                #expect(call.id == "ntf_k3v7q2m9x4b8c1d5")
                #expect(call.device == c.device)
                #expect(call.cap == "u8Vq0xKXh2l3eQ9mT1yZr7Wc4Bn6Ds5Fa0Gj2Hk8Lp_")
                #expect(call.t0 == Date(timeIntervalSince1970: 1_765_357_200))
                #expect(call.exp == Date(timeIntervalSince1970: 1_765_357_245))
                #expect(call.answerDeadline == Date(timeIntervalSince1970: 1_765_357_260))
                #expect(call.api.absoluteString == "https://hub.example.com/api/notify/public/v1")
                #expect(call.isRinging(at: Date(timeIntervalSince1970: 1_765_357_244)))
                #expect(!call.isRinging(at: Date(timeIntervalSince1970: 1_765_357_245)))
                #expect(!call.description.contains(call.cap))
            case .alert where opened.payload.live != nil:
                // An alert with a live session (UI0 §2.3): a tap opens /live/browser/l-0123456789abcdef.
                #expect(opened.call == nil)
                #expect(opened.payload.module == "browser" && opened.payload.moduleName == "Browser")
                #expect(opened.payload.title == "Браузер ждёт вас")
                #expect(opened.payload.live == "l-0123456789abcdef")
                #expect(opened.payload.url == nil && !opened.payload.urgent)
            case .alert:
                #expect(opened.call == nil)
                #expect(opened.payload.subtitle == "от Беллы")
                #expect(opened.payload.url == "https://maps.example.org/route?id=42&lang=ru")
                #expect(opened.payload.urgent)
                #expect(opened.payload.t0 == nil && opened.payload.cap == nil)
            case .test:
                let call = try #require(opened.call, "the watch's test call carries a call")
                #expect(opened.payload.module == nil && opened.payload.title == nil)
                #expect(opened.payload.spokenText == nil)
                #expect(call.cap == "Zx9Yw8Vu7Ts6Rq5Po4Nm3Lk2Ji1Hg0Fe_Dc-Ba9Zy8X")
            case .confirm:
                // The Go vector has no confirmation yet; ConfirmPushTests covers one.
                #expect(opened.confirm != nil)
            }
        }
    }

    @Test func theOpenerRefusesTheVectorsRefusalsToo() throws {
        let v = try Vectors.load()
        let phone = v.cases[0]
        let entry = try #require(PushDeviceEntry(deviceID: phone.device, origin: HubOrigin("https://hub.example.com")!,
                                                 personID: "per_alice", platform: .ios, sealKey: Self.data(phone.key)))
        let store = InMemoryPushKeyStore([entry])
        // The watch's bundle: the same bytes do not open in the watch app.
        #expect(throws: PushOpenError.cannotOpen) {
            try PushOpener(store: store, bundle: "com.devxpro.familyhub.watchkitapp").open(r: phone.device, s: phone.s)
        }
        // Another device's entry, with this one's key: the device id is bound.
        let other = try #require(PushDeviceEntry(deviceID: "dBella-iPhone-000002", origin: entry.origin,
                                                 personID: "per_bella", platform: .ios, sealKey: entry.sealKey))
        try store.save(other)
        #expect(throws: PushOpenError.cannotOpen) {
            try PushOpener(store: store, bundle: phone.bundle).open(r: other.deviceID, s: phone.s)
        }
        // A flipped bit.
        let flipped = try #require(v.refuse.first { $0.name.contains("flipped") })
        #expect(throws: PushOpenError.cannotOpen) {
            try PushOpener(store: store, bundle: phone.bundle).open(r: phone.device, s: flipped.s)
        }
    }
}
