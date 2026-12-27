import CryptoKit
import Foundation
@testable import HubKit
import Testing

// The Swift-written vector, pkg/contract/confirm/testdata/swift-vector.json: what HubKit's own code makes with the
// throwaway keys of Go's vector (the device keys' proof, a bundle sealed to the device and signed with its bundle
// key, the same values signed with another key, which the phone refuses, and the engine's approval of
// the login confirmation with its envelope, plus a signed mismatch, and its approval of Go's mint with the bundle it
// made and the envelope), which Go's TestSwiftVector opens and verifies.
// To make it again, from the repository's root:
//
//     FH_WRITE_SWIFT_VECTOR=1 swift test --package-path ios/HubKit --filter writeTheSwiftConfirmVector

@Suite("Confirm: the Swift-written vector")
struct ConfirmSwiftVectorTests {
    static let device = "dAlice-iPhone-000001"
    static let path = "pkg/contract/confirm/testdata/swift-vector.json"
    static let plain = DeviceBundle(values: ["login": "bella@example.com", "password": "sealed in Swift: zażółć 🔑"],
                                    bound: ["site": "https://login.example.com", "alias": "example.com"])

    /// The vector as the Swift code makes it now.
    static func make() async throws -> SwiftConfirmVector {
        let v = try ConfirmVector.load()
        let origin = try #require(HubOrigin(v.hub))
        let record = SoftwareDeviceKeyProvider.record(deviceID: device, origin: origin, sign: try v.signKey(),
                                                      agree: try v.agreeKey(), bundle: try v.bundleKey(), now: Date())
        let provider = SoftwareDeviceKeyProvider(verifier: ApprovingVerifier())
        let keys = try await provider.unlock(record, reason: "test")
        let proof = try keys.sign(ConfirmCrypto.keysStatement(hub: v.hub, device: device, sign: record.signPublic,
                                                              agree: record.agreePublic))
        let b = v.bundle
        let value = try plain.seal(to: record.agreePublic, hub: v.hub, module: v.module, account: b.acc,
                                   person: b.person, form: b.form, sign: { try provider.signBundle(record, $0) })
        // A forgery: the same values sealed to the same key and binding, signed by the device signing key instead.
        let forged = try plain.seal(to: record.agreePublic, hub: v.hub, module: v.module, account: b.acc,
                                    person: b.person, form: b.form,
                                    sign: { try v.signKey().signature(for: $0).rawRepresentation })
        // Go's login confirmation, naming the Swift bundle.
        var item = v.login.item
        item.bundle?.value = value
        let at = Date(timeIntervalSince1970: TimeInterval(v.now + 42))
        let pins = InMemoryReceiverPinStore()
        let engine = ConfirmEngine(pins: pins, now: { at })
        let ref = PushConfirmRef(origin: origin, id: "ntf_swiftvector000001", device: device,
                                 cap: String(repeating: "c", count: 43), module: v.module)
        let document = ConfirmDocument(state: "open", hub: v.hub, id: ref.id, module: v.module, moduleName: "Vault",
                                       item: item)
        let request = try ConfirmRequest.make(document, ref: ref)
        #expect(engine.status(request) == .new(fingerprint: "YWKM KTLR HZN7 PWC2"))
        let approval = try engine.approve(request, keys: keys, trust: true)
        #expect(approval.answer.decision == .approved && approval.answer.envelope != nil)
        #expect(engine.status(request) == .pinned(fingerprint: "YWKM KTLR HZN7 PWC2", since: at))

        // A signed failure: the same request with an expect the bundle does not hold.
        var other = item
        other.bundle?.expect = ["site": "https://login.example.com.evil.example"]
        let mismatchRequest = try ConfirmRequest.make(
            ConfirmDocument(state: "open", hub: v.hub, id: ref.id, module: v.module, item: other), ref: ref)
        let mismatch = try engine.approve(mismatchRequest, keys: keys, trust: true)
        #expect(mismatch.answer.decision == .failed && mismatch.answer.reason == "mismatch")

        // The forgery is refused before anything opens: a signed failed/open, no envelope.
        var forgedItem = item
        forgedItem.bundle?.value = forged
        let forgedRequest = try ConfirmRequest.make(
            ConfirmDocument(state: "open", hub: v.hub, id: ref.id, module: v.module, item: forgedItem), ref: ref)
        #expect(!engine.bundleSigned(forgedRequest, by: record.bundlePublic))
        #expect(engine.bundleSigned(request, by: record.bundlePublic))
        let refused = try engine.approve(forgedRequest, keys: keys, trust: true)
        #expect(refused.answer.decision == .failed && refused.answer.reason == "open" && refused.answer.envelope == nil)

        // Go's mint, for the same receiver (pinned by the login above): a bundle made here and the envelope.
        let mintItem = try ConfirmMintVectorTests().m.item
        let mintRequest = try ConfirmRequest.make(
            ConfirmDocument(state: "open", hub: v.hub, id: ref.id, module: v.module, item: mintItem), ref: ref)
        let minted = try engine.approve(mintRequest, keys: keys, trust: false,
                                        signBundle: { try provider.signBundle(record, $0) })
        #expect(minted.answer.decision == .approved && minted.answer.bundle != nil && minted.answer.envelope != nil)

        func result(_ it: ConfirmItem, _ answer: ConfirmAnswerBody) -> ConfirmVector.Result {
            ConfirmVector.Result(
                id: it.id, state: answer.decision.rawValue, reason: answer.reason.isEmpty ? nil : answer.reason,
                device: "iPhone", at: HubJSON.formatTime(at),
                confirm: .init(via: "device", decidedAt: answer.decidedAt, deviceKey: answer.deviceKey ?? "",
                               devicePub: ConfirmFormat.encode(record.signPublic),
                               request: ConfirmFormat.encode(ConfirmCrypto.requestHash(hub: v.hub, module: v.module, it)),
                               sig: answer.sig ?? "", envelope: answer.envelope, bundle: answer.bundle))
        }
        return SwiftConfirmVector(
            comment: "Made by the iPhone app's HubKit (ios/HubKit/Tests/HubKitTests/Confirm/ConfirmSwiftVectorTests.swift) "
                + "with the throwaway keys of docs/snippets/confirm-vector.json: not secrets. Go's TestSwiftVector opens it.",
            hub: v.hub, module: v.module, device: device, acc: b.acc, person: b.person, form: b.form,
            keys: DeviceKeysWire(sign: ConfirmFormat.encode(record.signPublic),
                                 agree: ConfirmFormat.encode(record.agreePublic), proof: ConfirmFormat.encode(proof)),
            plain: plain, bundleKey: ConfirmFormat.encode(record.bundlePublic), bundle: value, forged: forged,
            login: item, approval: result(item, approval.answer),
            mismatchItem: other, mismatch: result(other, mismatch.answer),
            mintItem: mintItem, mintApproval: result(mintItem, minted.answer))
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["FH_WRITE_SWIFT_VECTOR"] == "1"))
    func writeTheSwiftConfirmVector() async throws {
        let vector = try await Self.make()
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        var data = try encoder.encode(vector)
        data.append(0x0a)
        try data.write(to: Repo.url(Self.path))
    }

    @Test func aFreshVectorChecksAsGoWould() async throws {
        try check(try await Self.make())
    }

    @Test func theCommittedVectorChecks() throws {
        let vector = try JSONDecoder().decode(SwiftConfirmVector.self, from: Data(contentsOf: Repo.url(Self.path)))
        try check(vector)
    }

    /// What Go's TestSwiftVector checks, in Swift: the proof, the bundle, the envelope, both decisions.
    func check(_ s: SwiftConfirmVector) throws {
        let v = try ConfirmVector.load()
        #expect(FakeHub.checkKeys(s.keys, hub: s.hub, device: s.device) != nil)
        let agree = try v.agreeKey()
        let bundleKey = try v.bundleKey().publicKey.x963Representation
        #expect(s.bundleKey == ConfirmFormat.encode(bundleKey))
        let opened = try DeviceBundle.open(s.bundle, agree: agree.publicKey.x963Representation, bundleKey: bundleKey,
                                           hub: s.hub, module: s.module, account: s.acc, person: s.person,
                                           form: s.form, with: ConfirmVectorTests.opener(agree))
        #expect(opened == s.plain && opened == Self.plain)
        #expect(throws: ConfirmFormatError.signature) {
            try DeviceBundle.open(s.forged, agree: agree.publicKey.x963Representation, bundleKey: bundleKey,
                                  hub: s.hub, module: s.module, account: s.acc, person: s.person, form: s.form,
                                  with: ConfirmVectorTests.opener(agree))
        }
        #expect(ConfirmVector.verifies(s.approval, item: s.login, hub: s.hub, module: s.module))
        #expect(ConfirmVector.verifies(s.mismatch, item: s.mismatchItem, hub: s.hub, module: s.module))
        let envelope = try #require(s.approval.confirm?.envelope)
        let e = try ConfirmEnvelope.open(envelope, with: try v.shortLivedKey(), hub: s.hub, module: s.module,
                                         receiver: "rcv_mac_1", confirm: s.login.id)
        #expect(e.values == Self.plain.values && e.bound == Self.plain.bound)
        #expect(e.context == s.login.bundle?.context)

        // The mint: the approval verifies v2, its bundle opens with the device's keys for the mint's binding and
        // holds the given values, the bound texts and a value of each rule's length; the envelope carries the same.
        #expect(ConfirmMintVectorTests.verifies(s.mintApproval, item: s.mintItem, hub: s.hub, module: s.module))
        let mint = try #require(s.mintItem.mint)
        let minted = try #require(s.mintApproval.confirm?.bundle)
        let made = try DeviceBundle.open(minted, agree: agree.publicKey.x963Representation, bundleKey: bundleKey,
                                         hub: s.hub, module: s.module, account: s.mintItem.account,
                                         person: s.mintItem.person, form: mint.form,
                                         with: ConfirmVectorTests.opener(agree))
        #expect(made.bound == mint.bound)
        for (k, value) in mint.values { #expect(made.values[k] == value) }
        for (k, rule) in mint.generate {
            let n = try PasswordGenerator.length(rule)
            #expect(made.values[k]?.utf8.count == n, "\(k)")
        }
        let mintEnvelope = try #require(s.mintApproval.confirm?.envelope)
        let me = try ConfirmEnvelope.open(mintEnvelope, with: try v.shortLivedKey(), hub: s.hub, module: s.module,
                                          receiver: "rcv_mac_1", confirm: s.mintItem.id)
        #expect(me.values == made.values && me.bound == made.bound && me.context == mint.context)
    }
}

/// pkg/contract/confirm/testdata/swift-vector.json.
struct SwiftConfirmVector: Codable {
    let comment: String
    let hub: String
    let module: String
    let device: String
    let acc: String
    let person: String
    let form: String
    let keys: DeviceKeysWire
    let plain: DeviceBundle
    /// The bundle key's public part, the key `bundle` is signed with.
    let bundleKey: String
    let bundle: String
    /// The same values sealed to the same key and binding, signed with another key: refused.
    let forged: String
    let login: ConfirmItem
    let approval: ConfirmVector.Result
    let mismatchItem: ConfirmItem
    let mismatch: ConfirmVector.Result
    /// Go's mint, and the engine's approval of it with the bundle it made.
    let mintItem: ConfirmItem
    let mintApproval: ConfirmVector.Result

    enum CodingKeys: String, CodingKey {
        case comment, hub, module, device, acc, person, form, keys, plain, bundle, forged, login, approval, mismatch
        case bundleKey = "bundle_key"
        case mismatchItem = "mismatch_item"
        case mintItem = "mint_item"
        case mintApproval = "mint_approval"
    }
}
