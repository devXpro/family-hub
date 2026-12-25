import CryptoKit
import Foundation
@testable import HubKit
import Testing

/// Go's vectors of a mint: docs/snippets/generate-vector.json (`confirm.TestGenerateVector`: the generator from a
/// known byte stream) and the `mint` case of docs/snippets/confirm-vector.json (`confirm.TestVector`: the item's
/// request tuple and hash, the bundle the phone made and its binding, the envelope, the v2 decisions and the answers a
/// module refuses). Swift makes every deterministic part itself and opens and verifies the rest.
@Suite("Confirm: Go's vectors of a mint")
struct ConfirmMintVectorTests {
    // MARK: The generator

    struct GenerateVector: Decodable {
        struct Case: Decodable {
            let name: String
            let rule: GenerateRule
            let rng: String?
            let length: Int?
            let password: String?
            let used: Int?
            let error: String?
        }

        let version: Int
        let alphabets: [String: String]
        let cases: [Case]
    }

    @Test func theGeneratorMakesGosValuesFromGosStreams() throws {
        let v = try JSONDecoder().decode(GenerateVector.self,
                                         from: Data(contentsOf: Repo.url("docs/snippets/generate-vector.json")))
        #expect(v.version == 1)
        #expect(v.alphabets["lower"].map { Array($0.utf8) } == PasswordGenerator.lower)
        #expect(v.alphabets["upper"].map { Array($0.utf8) } == PasswordGenerator.upper)
        #expect(v.alphabets["digit"].map { Array($0.utf8) } == PasswordGenerator.digit)
        #expect(v.alphabets["symbol"].map { Array($0.utf8) } == PasswordGenerator.symbol)
        #expect(v.cases.count >= 10)
        #expect(v.cases.contains { $0.error == "rules" })
        for c in v.cases {
            if c.error != nil {
                #expect(c.error == "rules", "\(c.name)")
                #expect(throws: PasswordGeneratorError.rules, "\(c.name)") { try PasswordGenerator.length(c.rule) }
                continue
            }
            let hex = try #require(c.rng, "\(c.name)")
            let random = try #require(StreamRandom(hex: hex), "\(c.name)")
            #expect(try PasswordGenerator.length(c.rule) == c.length, "\(c.name)")
            let value = try PasswordGenerator.generate(c.rule, random: random, match: nil)
            #expect(value == c.password, "\(c.name)")
            #expect(random.used == c.used, "\(c.name)")
        }
    }

    // MARK: The confirmation

    struct Decision: Decodable {
        let statement: String
        let result: ConfirmVector.Result
    }

    struct Mint: Decodable {
        let item: ConfirmItem
        let requestTuple: String
        let requestHash: String
        let plain: DeviceBundle
        let bundleInfo: String
        let bundleStatement: String
        let bundle: String
        let envelope: ConfirmVector.Envelope
        /// The same envelope with the mark removed and the phone's signature kept: it must not verify.
        let unmarkedEnvelope: String
        let approval: Decision
        let denial: Decision
        let rules: Decision
        let refusals: [ConfirmVector.Result]

        enum CodingKeys: String, CodingKey {
            case item, plain, bundle, envelope, approval, denial, rules, refusals
            case requestTuple = "request_tuple"
            case unmarkedEnvelope = "unmarked_envelope"
            case requestHash = "request_hash"
            case bundleInfo = "bundle_info"
            case bundleStatement = "bundle_statement"
        }
    }

    struct File: Decodable {
        let mint: Mint
    }

    let v: ConfirmVector
    let m: Mint

    init() throws {
        v = try ConfirmVector.load()
        m = try JSONDecoder().decode(File.self, from: Data(contentsOf: Repo.url("docs/snippets/confirm-vector.json"))).mint
    }

    /// Go's `VerifyAnswer` for an item with a mint, written out: the device's key id, the request hash, an envelope
    /// exactly on an approval for a receiver and sealed to its key, a bundle exactly on an approval, and the v2
    /// signature.
    static func verifies(_ res: ConfirmVector.Result, item: ConfirmItem, hub: String, module: String) -> Bool {
        guard let a = res.confirm, a.via == "device", let decision = ConfirmDecision(rawValue: res.state),
              let pub = try? ConfirmFormat.decodeKey(a.devicePub), ConfirmFormat.kid(pub) == a.deviceKey,
              let mint = item.mint
        else { return false }
        let want = ConfirmCrypto.requestHash(hub: hub, module: module, item)
        guard ConfirmFormat.decode(a.request) == want else { return false }
        let approved = decision == .approved
        let envelope = a.envelope.map { !$0.isEmpty } ?? false
        let bundle = a.bundle.map { !$0.isEmpty } ?? false
        guard envelope == (approved && mint.receiver != nil), bundle == approved else { return false }
        if envelope {
            guard let value = a.envelope, let kid = try? ConfirmEnvelope.parse(value).kid,
                  let key = try? ConfirmFormat.decodeKey(mint.receiver?.key ?? ""), kid == ConfirmFormat.kid(key)
            else { return false }
        }
        if bundle {
            guard let value = a.bundle, (try? DeviceBundle.parse(value)) != nil else { return false }
        }
        guard let sig = ConfirmFormat.decode(a.sig) else { return false }
        let statement = ConfirmCrypto.decisionStatement(request: want, decision: decision, reason: res.reason ?? "",
                                                        deviceKey: a.deviceKey, decidedAt: a.decidedAt,
                                                        envelope: envelope ? a.envelope : nil, mint: true,
                                                        bundle: bundle ? a.bundle : nil)
        return (try? ConfirmFormat.verify(key: pub, message: statement, signature: sig)) != nil
    }

    @Test func theRequestTupleAndHashAreGos() throws {
        #expect(ConfirmFormat.encode(ConfirmCrypto.requestTuple(hub: v.hub, module: v.module, m.item)) == m.requestTuple)
        #expect(ConfirmFormat.encode(ConfirmCrypto.requestHash(hub: v.hub, module: v.module, m.item)) == m.requestHash)
        // What the hub hands the phone decodes and encodes again to the same hash.
        let again = try HubJSON.decoder().decode(ConfirmItem.self, from: try HubJSON.encoder().encode(m.item))
        #expect(again == m.item)
        #expect(ConfirmFormat.encode(ConfirmCrypto.requestHash(hub: v.hub, module: v.module, again)) == m.requestHash)
    }

    @Test func thePhoneTakesTheItem() throws {
        let origin = try #require(HubOrigin(v.hub))
        let ref = PushConfirmRef(origin: origin, id: "ntf_mintvector000001", device: "dAlice-iPhone-000001",
                                 cap: String(repeating: "c", count: 43), module: v.module)
        let r = try ConfirmRequest.make(ConfirmDocument(state: "open", hub: v.hub, id: ref.id, module: v.module,
                                                        moduleName: "Vault", item: m.item), ref: ref)
        let at = Date(timeIntervalSince1970: TimeInterval(v.now + 42))
        let facts = try #require(ConfirmEngine(pins: InMemoryReceiverPinStore(), now: { at }).mintFacts(r))
        // The bound site leads, as a website; then the other bound text, then the given login.
        #expect(facts.given.map(\.key) == ["site", "alias", "login"])
        #expect(facts.given.map(\.isWebsite) == [true, false, false])
        #expect(facts.made == [.init(key: "password", length: 20), .init(key: "recovery", length: 12)])
    }

    @Test func aMintsFactsNameKeysPlainlyAndShowInvisibleJoiners() {
        #expect(MintFacts.plainKey("alias") == "Alias" && MintFacts.plainKey("new_login") == "New login")
        #expect(MintFacts.isWebAddress("https://example.com") && MintFacts.isWebAddress("http://127.0.0.1:8080/x"))
        #expect(!MintFacts.isWebAddress("example.com") && !MintFacts.isWebAddress("ftp://example.com")
            && !MintFacts.isWebAddress("https://"))
        let joined = MintFacts.Given(key: "login", value: "ali\u{200D}ce\u{200C}@example.com")
        #expect(joined.shown == "ali<U+200D>ce<U+200C>@example.com")
        #expect(MintFacts.Given(key: "alias", value: "caf\u{E9}").shown == "caf\u{E9}")
    }

    @Test func theBundleOpensWithThePhonesKeysForItsBinding() throws {
        let agree = try v.agreeKey()
        let pub = agree.publicKey.x963Representation
        let bundleKey = try v.bundleKey().publicKey.x963Representation
        let form = try #require(m.item.mint?.form)
        #expect(ConfirmFormat.encode(DeviceBundle.info(hub: v.hub, module: v.module, account: m.item.account,
                                                       person: m.item.person, form: form,
                                                       kid: ConfirmFormat.kid(pub))) == m.bundleInfo)
        let (kid, ct, _) = try DeviceBundle.parse(m.bundle)
        #expect(ConfirmFormat.encode(DeviceBundle.statement(hub: v.hub, module: v.module, account: m.item.account,
                                                            person: m.item.person, form: form, kid: kid,
                                                            ciphertext: ct)) == m.bundleStatement)
        let opened = try DeviceBundle.open(m.bundle, agree: pub, bundleKey: bundleKey, hub: v.hub, module: v.module,
                                           account: m.item.account, person: m.item.person, form: form,
                                           with: ConfirmVectorTests.opener(agree))
        #expect(opened == m.plain)
        // The given values and the bound texts as the item named them, a value for every generate rule.
        let mint = try #require(m.item.mint)
        #expect(opened.bound == mint.bound)
        for (k, value) in mint.values { #expect(opened.values[k] == value) }
        for (k, rule) in mint.generate {
            let made = try #require(opened.values[k])
            let n = try PasswordGenerator.length(rule)
            #expect(made.utf8.count == n, "\(k)")
        }
        #expect(m.approval.result.confirm?.bundle == m.bundle)
    }

    @Test func theEnvelopeCarriesTheSameValues() throws {
        let key = try v.shortLivedKey()
        let receiver = try #require(m.item.mint?.receiver)
        let kid = ConfirmFormat.kid(key.publicKey.x963Representation)
        #expect(ConfirmFormat.encode(ConfirmEnvelope.info(hub: v.hub, module: v.module, receiver: receiver.id,
                                                          keyKID: kid, confirm: m.item.id)) == m.envelope.info)
        let e = try ConfirmEnvelope.open(m.envelope.value, with: key, hub: v.hub, module: v.module,
                                         receiver: receiver.id, confirm: m.item.id)
        #expect(e == m.envelope.plain)
        #expect(ConfirmFormat.encode(e.statement(hub: v.hub, module: v.module, receiver: receiver.id, keyKID: kid))
                == m.envelope.statement)
        #expect(e.values == m.plain.values && e.bound == m.plain.bound)
        #expect(e.context == m.item.mint?.context)
        #expect(e.request == m.requestHash)
        #expect(e.mint && m.envelope.plain.mint)
        #expect(m.approval.result.confirm?.envelope == m.envelope.value)
        // The mark is signed: without it the phone's signature does not verify.
        #expect(throws: ConfirmFormatError.signature) {
            try ConfirmEnvelope.open(m.unmarkedEnvelope, with: key, hub: v.hub, module: v.module,
                                     receiver: receiver.id, confirm: m.item.id)
        }
    }

    @Test func theV2DecisionsAreGosAndVerify() throws {
        for d in [m.approval, m.denial, m.rules] {
            let a = try #require(d.result.confirm)
            let statement = ConfirmCrypto.decisionStatement(
                request: try #require(ConfirmFormat.decode(m.requestHash)),
                decision: try #require(ConfirmDecision(rawValue: d.result.state)), reason: d.result.reason ?? "",
                deviceKey: a.deviceKey, decidedAt: a.decidedAt, envelope: a.envelope, mint: true, bundle: a.bundle)
            #expect(ConfirmFormat.encode(statement) == d.statement, "\(d.result.state)")
            #expect(Self.verifies(d.result, item: m.item, hub: v.hub, module: v.module), "\(d.result.state)")
        }
        #expect(m.rules.result.reason == "rules")
        #expect(m.refusals.count >= 5)
        for (i, r) in m.refusals.enumerated() {
            #expect(!Self.verifies(r, item: m.item, hub: v.hub, module: v.module), "refusal \(i)")
        }
        // The v1 statement of the approval does not verify: a mint's decision is v2 only.
        let a = try #require(m.approval.result.confirm)
        let v1 = ConfirmCrypto.decisionStatement(request: try #require(ConfirmFormat.decode(m.requestHash)),
                                                 decision: .approved, reason: "", deviceKey: a.deviceKey,
                                                 decidedAt: a.decidedAt, envelope: a.envelope)
        let pub = try ConfirmFormat.decodeKey(a.devicePub)
        let sig = try #require(ConfirmFormat.decode(a.sig))
        #expect(throws: ConfirmFormatError.signature) { try ConfirmFormat.verify(key: pub, message: v1, signature: sig) }
    }
}
