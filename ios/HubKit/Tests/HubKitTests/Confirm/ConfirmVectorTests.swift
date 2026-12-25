import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// docs/snippets/confirm-vector.json, which Go's `confirm.TestVector` writes: the keys' ids and fingerprints, the tuple,
/// the device keys' proof, the bundle, its signature and its binding, the forged bundles, the receiver's key, the
/// request tuples and hashes, the envelope and its binding, the signed decisions and the tampered ones. Swift computes
/// every deterministic part itself and opens and verifies every ciphertext and signature.
@Suite("Confirm: Go's vector")
struct ConfirmVectorTests {
    let v: ConfirmVector

    init() throws {
        v = try ConfirmVector.load()
    }

    @Test func theKeysIdsAndFingerprintsAreSwifts() throws {
        #expect(v.suite == ["kem": 0x0010, "kdf": 0x0001, "aead": 0x0002])
        #expect(v.keys.count == 5)
        for (name, k) in v.keys {
            let pub = try ConfirmFormat.decodeKey(k.public)
            #expect(ConfirmFormat.kid(pub) == k.kid, "\(name)")
            #expect(ConfirmFormat.fingerprint(pub) == k.fingerprint, "\(name)")
            let priv = try #require(ConfirmFormat.decode(k.private))
            #expect(try P256.Signing.PrivateKey(rawRepresentation: priv).publicKey.x963Representation == pub, "\(name)")
        }
        #expect(v.keys["receiver_identity"]?.fingerprint == "YWKM KTLR HZN7 PWC2")
    }

    @Test func theTupleIsGos() {
        #expect(hexString(ConfirmFormat.tuple(v.tuple.fields)) == v.tuple.hex)
        #expect(v.tuple.hex == "00000002666800000000000000095a6fc3ab20f09f9491")
    }

    @Test func theDeviceKeysProofVerifiesAndBindsTheDevice() throws {
        let d = v.deviceKeys
        let sign = try ConfirmFormat.decodeKey(d.keys.sign)
        let agree = try ConfirmFormat.decodeKey(d.keys.agree)
        let statement = ConfirmCrypto.keysStatement(hub: v.hub, device: d.device, sign: sign, agree: agree)
        #expect(ConfirmFormat.encode(statement) == d.statement)
        let proof = try #require(ConfirmFormat.decode(d.keys.proof))
        try ConfirmFormat.verify(key: sign, message: statement, signature: proof)
        #expect(FakeHub.checkKeys(d.keys, hub: v.hub, device: d.device) != nil)
        #expect(FakeHub.checkKeys(d.keys, hub: v.hub, device: "dAlice-iPhone-000002") == nil, "the proof binds the device")
    }

    @Test func theBundleOpensOnlyWithItsSignatureAndBindingAndItsExpectChecks() throws {
        let b = v.bundle
        let agree = try v.agreeKey()
        let pub = agree.publicKey.x963Representation
        let bundleKey = try v.bundleKey().publicKey.x963Representation
        #expect(ConfirmFormat.encode(DeviceBundle.info(hub: v.hub, module: v.module, account: b.acc, person: b.person,
                                                       form: b.form, kid: ConfirmFormat.kid(pub))) == b.info)
        #expect(DeviceBundle.kid(of: b.value) == ConfirmFormat.kid(pub))
        let (kid, ct, _) = try DeviceBundle.parse(b.value)
        #expect(ConfirmFormat.encode(DeviceBundle.statement(hub: v.hub, module: v.module, account: b.acc,
                                                            person: b.person, form: b.form, kid: kid, ciphertext: ct))
                == b.statement)
        try DeviceBundle.verify(b.value, bundleKey: bundleKey, hub: v.hub, module: v.module, account: b.acc,
                                person: b.person, form: b.form)
        let opened = try DeviceBundle.open(b.value, agree: pub, bundleKey: bundleKey, hub: v.hub, module: v.module,
                                           account: b.acc, person: b.person, form: b.form, with: Self.opener(agree))
        #expect(opened == b.plain)
        #expect(opened.holds(try #require(v.login.item.bundle?.expect)))
        #expect(v.expectRefusals.count == 3)
        for e in v.expectRefusals { #expect(!opened.holds(e), "\(e)") }
        // Another binding: the signature does not verify, and the HPKE info does not open either.
        #expect(v.bundleRefusals.count == 5)
        for r in v.bundleRefusals {
            let (hub, module) = (r.hub ?? v.hub, r.module ?? v.module)
            let (acc, person, form) = (r.acc ?? b.acc, r.person ?? b.person, r.form ?? b.form)
            #expect(throws: ConfirmFormatError.signature, "\(r.name)") {
                try DeviceBundle.open(b.value, agree: pub, bundleKey: bundleKey, hub: hub, module: module,
                                      account: acc, person: person, form: form, with: Self.opener(agree))
            }
            #expect(throws: ConfirmFormatError.open, "\(r.name)") {
                try ConfirmFormat.open(ct, with: agree, info: DeviceBundle.info(
                    hub: hub, module: module, account: acc, person: person, form: form, kid: kid))
            }
        }
        let other = try v.shortLivedKey()
        #expect(throws: ConfirmFormatError.unknownKey) {
            try DeviceBundle.open(b.value, agree: other.publicKey.x963Representation, bundleKey: bundleKey,
                                  hub: v.hub, module: v.module, account: b.acc, person: b.person, form: b.form,
                                  with: Self.opener(other))
        }
        #expect(throws: ConfirmFormatError.signature, "the bundle key, not the signing key") {
            try DeviceBundle.open(b.value, agree: pub, bundleKey: try v.signKey().publicKey.x963Representation,
                                  hub: v.hub, module: v.module, account: b.acc, person: b.person, form: b.form,
                                  with: Self.opener(agree))
        }
    }

    /// Bundles sealed to the right key with the right binding by someone without the bundle key: the phone refuses
    /// every one before it opens anything, though their ciphertext opens.
    @Test func forgedBundlesAreRefusedBeforeOpening() throws {
        let b = v.bundle
        let agree = try v.agreeKey()
        let pub = agree.publicKey.x963Representation
        let bundleKey = try v.bundleKey().publicKey.x963Representation
        #expect(v.forgedBundles.count == 6)
        for f in v.forgedBundles {
            let want: ConfirmFormatError = f.error == "format" ? .format : .signature
            #expect(throws: want, "\(f.name)") {
                try DeviceBundle.open(f.value, agree: pub, bundleKey: bundleKey, hub: v.hub, module: v.module,
                                      account: b.acc, person: b.person, form: b.form, with: Self.opener(agree))
            }
            guard want == .signature else {
                #expect(DeviceBundle.kid(of: f.value) == nil, "\(f.name)")
                continue
            }
            let (kid, ct, _) = try DeviceBundle.parse(f.value)
            _ = try ConfirmFormat.open(ct, with: agree, info: DeviceBundle.info(
                hub: v.hub, module: v.module, account: b.acc, person: b.person, form: b.form, kid: kid))
        }
    }

    @Test func theReceiversKeyChecksForItsModuleOnly() throws {
        let r = v.receiverKey.receiver
        let key = try ConfirmFormat.decodeKey(r.key)
        #expect(ConfirmFormat.encode(ConfirmCrypto.receiverKeyStatement(
            hub: v.hub, module: v.module, receiver: r.id, key: key, exp: r.keyExp, nonce: r.keyNonce))
            == v.receiverKey.statement)
        let now = Date(timeIntervalSince1970: TimeInterval(v.now))
        _ = try ConfirmCrypto.checkReceiverKey(hub: v.hub, module: v.module, r, now: now)
        #expect(throws: ConfirmFormatError.signature) {
            try ConfirmCrypto.checkReceiverKey(hub: v.hub, module: "notes", r, now: now)
        }
        // Expired at its key_exp; too long-lived more than an hour before it.
        #expect(throws: ConfirmFormatError.key) {
            try ConfirmCrypto.checkReceiverKey(hub: v.hub, module: v.module, r,
                                               now: Date(timeIntervalSince1970: TimeInterval(r.keyExp)))
        }
        #expect(throws: ConfirmFormatError.key) {
            try ConfirmCrypto.checkReceiverKey(hub: v.hub, module: v.module, r,
                                               now: Date(timeIntervalSince1970: TimeInterval(r.keyExp - 3601)))
        }
    }

    @Test func theRequestTuplesAndHashesAreGos() {
        for it in [v.login, v.show] {
            #expect(ConfirmFormat.encode(ConfirmCrypto.requestTuple(hub: v.hub, module: v.module, it.item))
                    == it.requestTuple, "\(it.item.id)")
            #expect(ConfirmFormat.encode(ConfirmCrypto.requestHash(hub: v.hub, module: v.module, it.item))
                    == it.requestHash, "\(it.item.id)")
        }
    }

    @Test func theEnvelopeOpensForItsReceiverAndConfirmationOnly() throws {
        let rkey = try v.shortLivedKey()
        let kid = ConfirmFormat.kid(rkey.publicKey.x963Representation)
        let login = v.login.item
        #expect(ConfirmFormat.encode(ConfirmEnvelope.info(hub: v.hub, module: v.module, receiver: "rcv_mac_1",
                                                          keyKID: kid, confirm: login.id)) == v.envelope.info)
        let e = try ConfirmEnvelope.open(v.envelope.value, with: rkey, hub: v.hub, module: v.module,
                                         receiver: "rcv_mac_1", confirm: login.id)
        #expect(e == v.envelope.plain)
        #expect(e.devicePub == v.keys["device_sign"]?.public)
        #expect(ConfirmFormat.encode(e.statement(hub: v.hub, module: v.module, receiver: "rcv_mac_1", keyKID: kid))
                == v.envelope.statement)
        #expect(e.context == login.bundle?.context)
        #expect(e.request == v.login.requestHash)
        #expect(v.envelopeRefusals.count == 4)
        for r in v.envelopeRefusals {
            #expect(throws: ConfirmFormatError.open, "\(r.name)") {
                try ConfirmEnvelope.open(v.envelope.value, with: rkey, hub: r.hub ?? v.hub, module: r.module ?? v.module,
                                         receiver: r.receiver ?? "rcv_mac_1", confirm: r.confirm ?? login.id)
            }
        }
    }

    @Test func theDecisionsVerifyAndTheTamperedOnesDoNot() throws {
        for (it, d) in [(v.login, v.approval), (v.show, v.showApproval), (v.login, v.mismatch)] {
            let a = try #require(d.result.confirm)
            let request = try #require(ConfirmFormat.decode(it.requestHash))
            let statement = ConfirmCrypto.decisionStatement(
                request: request, decision: try #require(ConfirmDecision(rawValue: d.result.state)),
                reason: d.result.reason ?? "", deviceKey: a.deviceKey, decidedAt: a.decidedAt, envelope: a.envelope)
            #expect(ConfirmFormat.encode(statement) == d.statement)
            #expect(ConfirmVector.verifies(d.result, item: it.item, hub: v.hub, module: v.module), "\(d.result.id)")
        }
        #expect(v.decisionRefusals.count == 5)
        for (i, r) in v.decisionRefusals.enumerated() {
            #expect(!ConfirmVector.verifies(r, item: v.login.item, hub: v.hub, module: v.module), "refusal \(i)")
        }
    }

    @Test func theItemsRoundTripThroughTheWireTypes() throws {
        // What the hub hands the phone decodes and encodes again to the same hash.
        let data = try HubJSON.encoder().encode(v.login.item)
        let again = try HubJSON.decoder().decode(ConfirmItem.self, from: data)
        #expect(again == v.login.item)
        #expect(ConfirmFormat.encode(ConfirmCrypto.requestHash(hub: v.hub, module: v.module, again)) == v.login.requestHash)
    }

    static func opener(_ key: P256.KeyAgreement.PrivateKey) -> (Data, Data) throws -> Data {
        { ct, info in try ConfirmFormat.open(ct, with: key, info: info) }
    }
}

/// docs/snippets/confirm-vector.json.
struct ConfirmVector: Decodable {
    struct Key: Decodable {
        let `private`: String
        let `public`: String
        let kid: String
        let fingerprint: String
    }

    struct Tuple: Decodable {
        let fields: [String]
        let hex: String
    }

    struct DeviceKeys: Decodable {
        let device: String
        let statement: String
        let keys: DeviceKeysWire
    }

    struct Bundle: Decodable {
        let acc: String
        let person: String
        let form: String
        let plain: DeviceBundle
        let info: String
        let statement: String
        let value: String
    }

    struct ReceiverKey: Decodable {
        let receiver: ConfirmReceiver
        let statement: String
    }

    struct Item: Decodable {
        let item: ConfirmItem
        let requestTuple: String
        let requestHash: String

        enum CodingKeys: String, CodingKey {
            case item
            case requestTuple = "request_tuple"
            case requestHash = "request_hash"
        }
    }

    struct Envelope: Decodable {
        let info: String
        let statement: String
        let plain: ConfirmEnvelope
        let value: String
    }

    /// Go's `contract.NotifyResult` with a device's answer.
    struct Result: Codable {
        struct Answer: Codable {
            let via: String
            let decidedAt: Int64
            let deviceKey: String
            let devicePub: String
            let request: String
            let sig: String
            let envelope: String?
            /// The bundle the phone made, on the approval of a mint.
            var bundle: String? = nil

            enum CodingKeys: String, CodingKey {
                case via, request, sig, envelope, bundle
                case decidedAt = "decided_at"
                case deviceKey = "device_key"
                case devicePub = "device_pub"
            }
        }

        let id: String
        let state: String
        let reason: String?
        let device: String?
        let at: String?
        let confirm: Answer?
    }

    struct Decision: Decodable {
        let statement: String
        let result: Result
    }

    /// A bundle the phone must refuse, with the error: `format` or `signature`.
    struct Forged: Decodable {
        let name: String
        let value: String
        let error: String
    }

    struct Binding: Decodable {
        let name: String
        let hub: String?
        let module: String?
        let acc: String?
        let person: String?
        let form: String?
        let receiver: String?
        let confirm: String?
    }

    let hub: String
    let module: String
    let now: Int64
    let suite: [String: Int]
    let keys: [String: Key]
    let tuple: Tuple
    let deviceKeys: DeviceKeys
    let bundle: Bundle
    let receiverKey: ReceiverKey
    let login: Item
    let show: Item
    let envelope: Envelope
    let approval: Decision
    let showApproval: Decision
    let mismatch: Decision
    let expectRefusals: [[String: String]]
    let bundleRefusals: [Binding]
    let forgedBundles: [Forged]
    let envelopeRefusals: [Binding]
    let decisionRefusals: [Result]

    enum CodingKeys: String, CodingKey {
        case hub, module, now, suite, keys, tuple, bundle, login, show, envelope, approval, mismatch
        case deviceKeys = "device_keys"
        case receiverKey = "receiver_key"
        case showApproval = "show_approval"
        case expectRefusals = "expect_refusals"
        case bundleRefusals = "bundle_refusals"
        case forgedBundles = "forged_bundles"
        case envelopeRefusals = "envelope_refusals"
        case decisionRefusals = "decision_refusals"
    }

    static func load() throws -> ConfirmVector {
        try JSONDecoder().decode(ConfirmVector.self, from: Data(contentsOf: Repo.url("docs/snippets/confirm-vector.json")))
    }

    func scalar(_ name: String) throws -> Data {
        let key = try #require(keys[name])
        return try #require(ConfirmFormat.decode(key.private))
    }

    func signKey() throws -> P256.Signing.PrivateKey { try .init(rawRepresentation: scalar("device_sign")) }
    func agreeKey() throws -> P256.KeyAgreement.PrivateKey { try .init(rawRepresentation: scalar("device_agree")) }
    func bundleKey() throws -> P256.Signing.PrivateKey { try .init(rawRepresentation: scalar("device_bundle")) }
    func identityKey() throws -> P256.Signing.PrivateKey { try .init(rawRepresentation: scalar("receiver_identity")) }
    func shortLivedKey() throws -> P256.KeyAgreement.PrivateKey { try .init(rawRepresentation: scalar("receiver_key")) }

    /// Go's `VerifyAnswer`, written out: a device's answer whose key id is its key's, whose request hash is the
    /// item's, with an envelope to the receiver's key exactly on an approval for a receiver, whose signature verifies.
    static func verifies(_ res: Result, item: ConfirmItem, hub: String, module: String) -> Bool {
        guard let a = res.confirm, a.via == "device", let decision = ConfirmDecision(rawValue: res.state),
              let pub = try? ConfirmFormat.decodeKey(a.devicePub), ConfirmFormat.kid(pub) == a.deviceKey
        else { return false }
        let want = ConfirmCrypto.requestHash(hub: hub, module: module, item)
        guard ConfirmFormat.decode(a.request) == want else { return false }
        let envelope = decision == .approved && item.bundle?.receiver != nil
        let given = a.envelope.map { !$0.isEmpty } ?? false
        guard envelope == given else { return false }
        if envelope {
            guard let value = a.envelope, let kid = try? ConfirmEnvelope.parse(value).kid,
                  let key = try? ConfirmFormat.decodeKey(item.bundle?.receiver?.key ?? ""), kid == ConfirmFormat.kid(key)
            else { return false }
        }
        guard let sig = ConfirmFormat.decode(a.sig) else { return false }
        let statement = ConfirmCrypto.decisionStatement(request: want, decision: decision, reason: res.reason ?? "",
                                                        deviceKey: a.deviceKey, decidedAt: a.decidedAt,
                                                        envelope: given ? a.envelope : nil)
        return (try? ConfirmFormat.verify(key: pub, message: statement, signature: sig)) != nil
    }
}

/// Lowercase hex.
func hexString(_ data: Data) -> String { data.map { String(format: "%02x", $0) }.joined() }
