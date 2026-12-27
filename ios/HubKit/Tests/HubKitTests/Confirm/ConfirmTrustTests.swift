import CryptoKit
import Foundation
@testable import HubKit
import Testing

// Pairing a receiver (docs/CONTRACT.md "Pairing a receiver"): a confirmation with `trust` and no bundle, its request
// tuple (byte for byte Go's, through the Swift-written vector pkg/contract/confirm/testdata/swift_trust_vector.json,
// which Go's TestSwiftTrustVector reads), the codes a form with `pins: receiver` keeps, and the phone's steps: the
// key matches what the person entered, does not, or nothing was kept. To write the vector again, from the
// repository's root:
//
//     FH_WRITE_SWIFT_VECTOR=1 swift test --package-path ios/HubKit --filter writeTheSwiftTrustVector

@Suite("Confirm: pairing a receiver")
struct ConfirmTrustTests {
    static let path = "pkg/contract/confirm/testdata/swift_trust_vector.json"

    let v: ConfirmVector
    let origin: HubOrigin
    let ref: PushConfirmRef
    let now: Date

    init() throws {
        v = try ConfirmVector.load()
        origin = try #require(HubOrigin(v.hub))
        ref = PushConfirmRef(origin: origin, id: "ntf_p4r1n9q2m7x3c8d5", device: "dAlice-iPhone-000001",
                             cap: String(repeating: "c", count: 43), module: v.module)
        now = Date(timeIntervalSince1970: TimeInterval(v.now + 42))
    }

    /// The pairing of the vector's receiver identity (`YWKM KTLR HZN7 PWC2`), with a name that is not ASCII.
    func item() throws -> ConfirmItem {
        let identity = try #require(v.keys["receiver_identity"]).public
        return ConfirmItem(id: "vault:pair:rcv_k3v7q2m9", account: "acc_aaaaaaaaaaaaaaaa", person: "per_bbbbbbbbbbbbbbbb",
                           title: "Pair Zoë's MacBook?", lines: ["Code: YWKM KTLR HZN7 PWC2", "For: Paseo"],
                           code: "YWKM", requires: ConfirmRequires.device, createdAt: "2027-01-15T08:00:00Z",
                           expiresAt: "2027-01-15T08:05:00Z",
                           trust: ConfirmTrust(id: "rcv_k3v7q2m9", name: "Zoë's MacBook", identity: identity))
    }

    func request(_ item: ConfirmItem) throws -> ConfirmRequest {
        try ConfirmRequest.make(ConfirmDocument(state: "open", hub: v.hub, id: ref.id, module: v.module,
                                                moduleName: "Vault", item: item), ref: ref)
    }

    func engine(_ pins: any ReceiverPinStore) -> ConfirmEngine {
        let t = now
        return ConfirmEngine(pins: pins, now: { t })
    }

    func keys() async throws -> UnlockedDeviceKeys {
        let record = SoftwareDeviceKeyProvider.record(deviceID: ref.device, origin: origin, sign: try v.signKey(),
                                                      agree: try v.agreeKey(), bundle: try v.bundleKey(), now: now)
        return try await SoftwareDeviceKeyProvider(verifier: ApprovingVerifier()).unlock(record, reason: "test")
    }

    // MARK: The request tuple and the vector

    @Test func theTrustGoesAfterTheBundlesZeroAndOnlyWhenThereIsOne() throws {
        let it = try item()
        var plain = it
        plain.trust = nil
        let t = try #require(it.trust)
        let base = ConfirmCrypto.requestTuple(hub: v.hub, module: v.module, plain)
        #expect(ConfirmCrypto.requestTuple(hub: v.hub, module: v.module, it)
                == base + ConfirmFormat.tuple(["trust", t.id, t.name, t.identity]))
        // An item without trust hashes as before trust existed: Go's login and show vectors still hold.
        #expect(ConfirmFormat.encode(ConfirmCrypto.requestHash(hub: v.hub, module: v.module, v.login.item))
                == v.login.requestHash)
        #expect(ConfirmCrypto.requestHash(hub: v.hub, module: v.module, it)
                != ConfirmCrypto.requestHash(hub: v.hub, module: v.module, plain))
    }

    @Test func anItemWithTrustRoundTripsThroughTheWire() throws {
        let it = try item()
        let data = try JSONEncoder().encode(it)
        let json = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
        let trust = try #require(json["trust"] as? [String: String])
        #expect(trust == ["id": "rcv_k3v7q2m9", "name": "Zoë's MacBook", "identity": it.trust?.identity ?? ""])
        #expect(json["bundle"] == nil)
        #expect(try JSONDecoder().decode(ConfirmItem.self, from: data) == it)
    }

    /// The vector as the Swift code makes it now.
    func vector() throws -> SwiftTrustVector {
        let it = try item()
        return SwiftTrustVector(hub: v.hub, module: v.module, item: it,
                                requestHash: hexString(ConfirmCrypto.requestHash(hub: v.hub, module: v.module, it)))
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["FH_WRITE_SWIFT_VECTOR"] == "1"))
    func writeTheSwiftTrustVector() throws {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        var data = try encoder.encode(try vector())
        data.append(0x0a)
        try data.write(to: Repo.url(Self.path))
    }

    @Test func theCommittedVectorIsWhatTheCodeMakes() throws {
        let committed = try JSONDecoder().decode(SwiftTrustVector.self, from: Data(contentsOf: Repo.url(Self.path)))
        let fresh = try vector()
        #expect(committed.hub == fresh.hub && committed.module == fresh.module)
        #expect(committed.item == fresh.item)
        #expect(committed.requestHash == fresh.requestHash)
        #expect(committed.requestHash.count == 64)
    }

    // MARK: Kept codes

    @Test func codesAreNormalisedAsTheVaultDoes() {
        #expect(ReceiverCode.normalized("ywkm-ktlr hzn7\r\npwc2\t") == "YWKMKTLRHZN7PWC2")
        #expect(ReceiverCode.normalized("YWKM KTLR HZN7 PWC2") == "YWKMKTLRHZN7PWC2")
        #expect(ReceiverCode.grouped("YWKMKTLRHZN7PWC2") == "YWKM KTLR HZN7 PWC2")
        #expect(ReceiverCode.of(identity: v.keys["receiver_identity"]?.public ?? "") == "YWKMKTLRHZN7PWC2")
        #expect(ReceiverCode.of(identity: "not a key") == nil)
    }

    @Test func aKeptCodeLastsTenMinutesPerHubAndModule() throws {
        let suite = "hubkit.test.kept.\(UUID().uuidString)"
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let kept = KeptReceiverCodes(defaults: defaults)
        let other = try #require(HubOrigin("https://other.example.com"))
        kept.keep("ywkm ktlr-hzn7 pwc2", origin: origin, module: "vault", now: now)
        kept.keep("   ", origin: origin, module: "vault", now: now)
        #expect(kept.codes(origin: origin, module: "vault", now: now) == ["YWKMKTLRHZN7PWC2"])
        #expect(kept.codes(origin: origin, module: "notes", now: now).isEmpty)
        #expect(kept.codes(origin: other, module: "vault", now: now).isEmpty)
        // It survives the app: another instance on the same defaults reads it.
        #expect(KeptReceiverCodes(defaults: defaults).codes(origin: origin, module: "vault",
                                                            now: now.addingTimeInterval(599)) == ["YWKMKTLRHZN7PWC2"])
        #expect(kept.codes(origin: origin, module: "vault", now: now.addingTimeInterval(600)).isEmpty)

        kept.keep("AAAABBBBCCCCDDDD", origin: origin, module: "vault", now: now)
        kept.consume("YWKMKTLRHZN7PWC2", origin: origin, module: "vault", now: now)
        #expect(kept.codes(origin: origin, module: "vault", now: now) == ["AAAABBBBCCCCDDDD"])
        kept.deleteAll(origin: origin)
        #expect(kept.codes(origin: origin, module: "vault", now: now).isEmpty)

        for n in 0..<(KeptReceiverCodes.maxPerModule + 3) {
            kept.keep("CODE\(n)", origin: origin, module: "vault", now: now.addingTimeInterval(Double(n)))
        }
        let left = kept.codes(origin: origin, module: "vault", now: now)
        #expect(left.count == KeptReceiverCodes.maxPerModule && left.last == ReceiverCode.normalized("CODE\(KeptReceiverCodes.maxPerModule + 2)"))
        defaults.set(Data("not json".utf8), forKey: KeptReceiverCodes.key)
        #expect(kept.codes(origin: origin, module: "vault", now: now).isEmpty)
    }

    // MARK: The phone's steps

    @Test func theKeyIsCheckedAgainstTheKeptCodes() throws {
        let r = try request(try item())
        let e = engine(InMemoryReceiverPinStore())
        #expect(r.trust?.name == "Zoë's MacBook" && r.receiver == nil && r.receiverName == "Zoë's MacBook")
        #expect(e.trustCheck(r, kept: ["AAAABBBBCCCCDDDD", "YWKMKTLRHZN7PWC2"]) == .matches(code: "YWKMKTLRHZN7PWC2"))
        #expect(e.trustCheck(r, kept: ["AAAABBBBCCCCDDDD"]) == .mismatch(fingerprint: "YWKM KTLR HZN7 PWC2"))
        #expect(e.trustCheck(r, kept: []) == .needsCode)
        #expect(e.trustCheck(try request(v.login.item), kept: ["YWKMKTLRHZN7PWC2"]) == nil)
        #expect(e.status(r) == .new(fingerprint: "YWKM KTLR HZN7 PWC2"))
    }

    @Test func anApprovalPinsTheReceiverAndSignsWithNoEnvelope() async throws {
        let pins = InMemoryReceiverPinStore()
        let it = try item()
        let r = try request(it)
        let approval = try engine(pins).approve(r, keys: try await keys(), trust: true, kept: ["YWKMKTLRHZN7PWC2"])
        let a = approval.answer
        #expect(a.decision == .approved && a.envelope == nil && a.isSigned && approval.shown == nil)
        let result = ConfirmVector.Result(
            id: it.id, state: a.decision.rawValue, reason: nil, device: "iPhone", at: nil,
            confirm: .init(via: "device", decidedAt: a.decidedAt, deviceKey: try #require(a.deviceKey),
                           devicePub: try #require(v.keys["device_sign"]).public,
                           request: ConfirmFormat.encode(r.requestHash), sig: try #require(a.sig), envelope: nil))
        #expect(ConfirmVector.verifies(result, item: it, hub: v.hub, module: v.module))
        let pin = try #require(try pins.pin(origin: origin, module: v.module, receiver: "rcv_k3v7q2m9"))
        #expect(pin.identity == it.trust?.identity && pin.name == "Zoë's MacBook" && pin.pinnedAt == now)
        #expect(engine(pins).status(r) == .pinned(fingerprint: "YWKM KTLR HZN7 PWC2", since: now))

        // A later login for that receiver, with that identity, needs no trust step.
        var login = v.login.item
        login.bundle?.receiver?.id = "rcv_k3v7q2m9"
        let identity = try v.identityKey()
        let receiver = try #require(login.bundle?.receiver)
        let statement = ConfirmCrypto.receiverKeyStatement(hub: v.hub, module: v.module, receiver: receiver.id,
                                                           key: try ConfirmFormat.decodeKey(receiver.key),
                                                           exp: receiver.keyExp, nonce: receiver.keyNonce)
        login.bundle?.receiver?.keySig = ConfirmFormat.encode(try identity.signature(for: statement).rawRepresentation)
        #expect(engine(pins).status(try request(login)) == .pinned(fingerprint: "YWKM KTLR HZN7 PWC2", since: now))

        // The same pairing again (an approval elsewhere replayed here): a match is needed again; approved, the pin
        // kept as it was.
        let unlocked = try await keys()
        #expect(throws: ConfirmTrustError.needsCode) {
            _ = try engine(pins).approve(r, keys: unlocked, trust: true)
        }
        let again = try engine(pins).approve(r, keys: unlocked, trust: true, kept: ["YWKMKTLRHZN7PWC2"])
        #expect(again.answer.decision == .approved)
        #expect(try pins.pin(origin: origin, module: v.module, receiver: "rcv_k3v7q2m9")?.pinnedAt == now)
    }

    @Test func aKeyThatIsNotTheEnteredCodeIsNeverApproved() async throws {
        let pins = InMemoryReceiverPinStore()
        let r = try request(try item())
        let unlocked = try await keys()
        #expect(throws: ConfirmTrustError.mismatch) {
            _ = try engine(pins).approve(r, keys: unlocked, trust: true, kept: ["AAAABBBBCCCCDDDD"])
        }
        // Nothing entered (the form was sent elsewhere, or a hub kept it from being kept): never approved, whatever the
        // person saw; there is no comparison by eye.
        #expect(throws: ConfirmTrustError.needsCode) {
            _ = try engine(pins).approve(r, keys: unlocked, trust: true, kept: [])
        }
        #expect(try pins.pins(origin: origin).isEmpty)
        // The code scanned or typed on the sheet itself is a match like a kept one.
        let scanned = try engine(pins).approve(r, keys: unlocked, trust: true, kept: ["YWKMKTLRHZN7PWC2"])
        #expect(scanned.answer.decision == .approved)
        #expect(try pins.pins(origin: origin).count == 1)
    }

    @Test func aPairingListsTheModulesOtherTrustedReceivers() throws {
        let pins = InMemoryReceiverPinStore()
        let stranger = ConfirmFormat.encode(P256.Signing.PrivateKey().publicKey.x963Representation)
        try pins.save(ReceiverPin(origin: origin, module: v.module, receiver: "rcv_old", identity: stranger,
                                  name: "Zoë's MacBook", pinnedAt: now))
        try pins.save(ReceiverPin(origin: origin, module: "other", receiver: "rcv_other", identity: stranger,
                                  name: "Elsewhere", pinnedAt: now))
        let r = try request(try item())
        #expect(try engine(pins).trusted(r).map(\.receiver) == ["rcv_old"])
        // Its own receiver id is not "another" one.
        try pins.save(ReceiverPin(origin: origin, module: v.module, receiver: "rcv_k3v7q2m9", identity: stranger,
                                  name: "Zoë's MacBook", pinnedAt: now))
        #expect(try engine(pins).trusted(r).map(\.receiver) == ["rcv_old"])
    }

    @Test func aReceiverPinnedWithAnotherKeyIsRefusedAndABadKeyToo() async throws {
        let pins = InMemoryReceiverPinStore()
        let stranger = ConfirmFormat.encode(P256.Signing.PrivateKey().publicKey.x963Representation)
        try pins.save(ReceiverPin(origin: origin, module: v.module, receiver: "rcv_k3v7q2m9", identity: stranger,
                                  name: "Old Mac", pinnedAt: now))
        let r = try request(try item())
        guard case .changed = engine(pins).status(r) else {
            Issue.record("a pin of another key is a change")
            return
        }
        let refused = try engine(pins).approve(r, keys: try await keys(), trust: true, kept: ["YWKMKTLRHZN7PWC2"])
        #expect(refused.answer.decision == .failed && refused.answer.reason == "receiver_changed")
        #expect(try pins.pin(origin: origin, module: v.module, receiver: "rcv_k3v7q2m9")?.identity == stranger)

        var bad = try item()
        bad.trust?.identity = "AAAA"
        let badRequest = try request(bad)
        #expect(engine(pins).status(badRequest) == .badKey)
        #expect(engine(pins).trustCheck(badRequest, kept: []) == nil)
        let answer = try engine(InMemoryReceiverPinStore()).approve(badRequest, keys: try await keys(), trust: true)
        #expect(answer.answer.decision == .failed && answer.answer.reason == "receiver_key")
    }

    @Test func aPairingThePersonDidNotTrustIsDeniedUntrusted() async throws {
        let pins = InMemoryReceiverPinStore()
        let answer = try engine(pins).approve(try request(try item()), keys: try await keys(), trust: false,
                                            kept: ["YWKMKTLRHZN7PWC2"]).answer
        #expect(answer.decision == .denied && answer.reason == "untrusted")
        #expect(try pins.pins(origin: origin).isEmpty)
    }
}

/// pkg/contract/confirm/testdata/swift_trust_vector.json: a pairing confirmation (the outbox item as JSON) and its
/// request hash in hex, as HubKit computes it.
struct SwiftTrustVector: Codable {
    let hub: String
    let module: String
    let item: ConfirmItem
    let requestHash: String

    enum CodingKeys: String, CodingKey {
        case hub, module, item
        case requestHash = "request_hash"
    }
}
